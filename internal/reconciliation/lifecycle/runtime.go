package lifecycle

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
)

// RuntimeRequest names the context whose controller runtime a bounded operation runs inside, and the
// Secret declarations that operation reads. Retain holds output until the caller finishes presenting it.
// A reading with no hold discards what its adapter prints.
type RuntimeRequest struct {
	ContextName        string
	ContextOwnershipID string
	Secrets            []string
	Retain             *RunHold
	Drives             []Drive
	Journal            *BoundedJournal
}

// RunHold keeps the shared locks on an invocation's retained output files
// until the invocation's result has been written.
type RunHold struct {
	mutex    sync.Mutex
	releases []func() error
	released bool
}

func NewRunHold() *RunHold { return &RunHold{} }

var ErrRunHoldClosed = errors.New("bounded run output hold has closed")

// Keep opens an output while the hold is live and retains it until release.
// The hold owns the newly opened file once open returns it successfully.
func (h *RunHold) Keep(open func() (func() error, error)) error {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if h.released {
		return ErrRunHoldClosed
	}
	release, err := open()
	if err != nil {
		return err
	}
	h.releases = append(h.releases, release)
	return nil
}

func (h *RunHold) Release() {
	if h == nil {
		return
	}
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.released = true
	for _, release := range h.releases {
		_ = release()
	}
	h.releases = nil
}

type Drive struct {
	Kind   string
	Object string
	Keys   []string
	Shared bool
}

func RefuseHeldDrives(contextName string, held []infrastructureservices.HostReservation, drives []Drive) error {
	var found []diagnostics.Diagnostic
	for _, drive := range drives {
		use := infrastructureservices.HostReservation{Context: contextName, Kind: drive.Kind, Service: drive.Object, Keys: drive.Keys, Shared: drive.Shared}
		for _, conflict := range infrastructureservices.UseConflicts(held, use) {
			found = append(found, infrastructureservices.UseDiagnostic(conflict))
		}
	}
	if len(found) == 0 {
		return nil
	}
	return &diagnostics.Failure{Diagnostics: found}
}

// Runtime is the private execution boundary one bounded adapter call runs in.
// Material is bounded memory owned by the lender and cleared when the call
// returns, so nothing it carries outlives the operation that asked for it.
type Runtime struct {
	Context  ContextIdentity
	Launch   prerequisites.PythonLaunch
	Material map[string]secrets.Material
	// Output retains what this run's adapter prints. LogLocation names the
	// file holding it on this host, and Logs names the same file relative to
	// the log root. A caller hands Output to the adapter and names both in
	// its result; nothing reads them back, and a retention fault never changes
	// what the run reports. OutputRemediation is what an adapter failure its
	// output explains tells an operator to read, for a caller that names the
	// file; one that names none leaves it out of its request. All four are
	// empty for a run whose request retains nothing. Run is its name, such as
	// run-000003.
	Output            prerequisites.RunOutput
	LogLocation       string
	Logs              []string
	OutputRemediation string
	Run               string
}

// ContextOwnershipID resolves the durable identity that bounded calls use to
// derive native targets. The runtime checks it again under its shared hold.
func (s Service) ContextOwnershipID(ctx context.Context, name string) (string, error) {
	if err := s.available(ctx); err != nil {
		return "", err
	}
	var owner string
	err := s.workspace.ReadLifecycle(ctx, name, func(view View) error {
		owner = view.Identity().OwnershipID
		return nil
	})
	return owner, err
}

// WithRuntime lends the controller's approved execution boundary to one
// bounded operation outside the lifecycle. It registers no operation, freezes
// no plan and publishes no evidence: an operation that proves nothing about
// desired state must not be able to claim, release or continue ownership.
// The context is read under its shared lock for the whole call, so a lifecycle
// mutation cannot run against the same host at the same time.
func (s Service) WithRuntime(ctx context.Context, request RuntimeRequest, call func(context.Context, Runtime) error) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	if call == nil {
		return engineRequestDefect.Fail("a bounded runtime request carries no operation", "")
	}
	name, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return err
	}
	// The material is read first, in a keyring session that ends before the
	// run takes the context, so no keyring session stays open while the
	// adapter runs.
	material, err := s.lend(ctx, name, request.Secrets)
	if err != nil {
		return err
	}
	defer clearMaterial(material)
	return s.workspace.RunLifecycle(ctx, name, func(view RunView) error {
		if request.ContextOwnershipID != "" && view.Identity().OwnershipID != request.ContextOwnershipID {
			return enginePlanMoved.Fail("the context was reinitialized after the operation resolved its targets",
				"repeat the command to resolve the targets of the current context")
		}
		if err := RefuseHeldDrives(view.Identity().Name, view.Controller().State.Reservations, request.Drives); err != nil {
			return err
		}
		located, err := s.approvedRuntime(ctx)
		if err != nil {
			return err
		}
		// The file is kept only once the runtime is admitted, which is where a
		// caller first names it, so a run refused before then leaves no unnamed
		// file behind.
		return s.withPython(ctx, located, func(launch prerequisites.PythonLaunch) error {
			runtime := Runtime{Context: view.Identity(), Launch: launch, Material: material}
			if request.Retain == nil {
				request.Journal.admit(ctx, view)
				return call(ctx, runtime)
			}
			output, logs, directory, run, err := s.retain(ctx, view, request.Retain)
			if err != nil {
				return err
			}
			defer func() { _ = output.Close(ctx) }()
			runtime.Output, runtime.LogLocation, runtime.Logs, runtime.Run = output, directory, logs, run
			if command := logview.Command(operationstore.OutputRef{Kind: operationstore.OutputRun, Run: run}, view.Identity().Name); command != "" {
				runtime.OutputRemediation = "run " + command
			}
			request.Journal.admit(ctx, view)
			return call(ctx, runtime)
		})
	})
}

// retain opens the file this run's adapter output is kept in, the next one its
// run area numbers, and names it relative to the log root. The run view
// creates the file, making room among the runs the area keeps, so the path a
// result names is one an operator can open while the run is still going.
func (s Service) retain(ctx context.Context, view RunView, hold *RunHold) (*operationstore.AdapterOutput, []string, string, string, error) {
	area := view.Runs()
	target, err := view.OpenRun(ctx, hold)
	if err != nil {
		return nil, nil, "", "", err
	}
	location := area.Location()
	if location != "" {
		location = path.Join(location, target)
	}
	logs := []string{}
	if reference := area.Reference(); reference != "" {
		logs = append(logs, path.Join(reference, target))
	}
	return operationstore.OpenRunOutput(ctx, area, target), logs, location, strings.TrimSuffix(path.Base(target), ".output"), nil
}

// MaterialRequest names the context whose Secret declarations one bounded
// consumer needs opened, and nothing else: a consumer that runs no adapter
// needs neither the controller runtime nor a run identity.
type MaterialRequest struct {
	ContextName        string
	ContextOwnershipID string
	Secrets            []string
}

// WithMaterial opens the declared Secrets, attributes the command and calls
// the consumer without a context lease. It clears the material on return.
func (s Service) WithMaterial(ctx context.Context, request MaterialRequest, use func(context.Context, map[string]secrets.Material) error) error {
	if err := s.available(ctx); err != nil {
		return err
	}
	if use == nil {
		return engineRequestDefect.Fail("a bounded material request carries no consumer", "")
	}
	name, err := s.resolve(ctx, request.ContextName)
	if err != nil {
		return err
	}
	material, err := s.lend(ctx, name, request.Secrets)
	if err != nil {
		return err
	}
	defer clearMaterial(material)
	if admitter, ok := s.workspace.(commandAdmitter); ok {
		_ = admitter.AdmitCommand(ctx, name)
	}
	return use(ctx, material)
}

// lend reads the current version of exactly the Secrets one bounded call
// needs, in one keyring session, and binds nothing: a bounded call publishes
// no binding and reserves no identity, so a loop of them leaves the keyring as
// it found it and a registration's collection has nothing of it to release.
// The caller clears what it was lent when the call returns, a call ended by
// cancellation included.
func (s Service) lend(ctx context.Context, name string, references []string) (map[string]secrets.Material, error) {
	if len(references) == 0 {
		return map[string]secrets.Material{}, nil
	}
	current, err := s.binder.ReadCurrent(ctx, custody.ReadCurrentRequest{ContextName: name, Names: references})
	if err != nil {
		return nil, err
	}
	material := make(map[string]secrets.Material, len(current))
	for _, item := range current {
		material[item.Version.Declaration.Name] = item.Material
	}
	return material, nil
}

// approved is the runtime one operation runs inside and the closure it
// carries; an operation locates it once and every attempt shares it.
type approved struct {
	runtime prerequisites.Runtime
	closure operationstore.Closure
}

// approvedRuntime is this build's lock's runtime on the interpreter the setup
// receipt names. No receipt, an interrupted or foreign setup record, or no
// published runtime that the wheel cache alone can rebuild refuses before
// anything runs.
func (s Service) approvedRuntime(ctx context.Context) (approved, error) {
	return s.locateRuntime(ctx, true)
}

// locateRuntime without rebuild is for readers, such as status, that change
// nothing.
func (s Service) locateRuntime(ctx context.Context, rebuild bool) (approved, error) {
	located, err := s.receiptRuntime(ctx)
	if err != nil {
		return approved{}, err
	}
	lock, abi := s.options.Lock, located.runtime.Interpreter.ABI
	return located, s.present(ctx, located, rebuild, func(error) error { return runtimeUnprepared(lock, abi) }, "")
}

func (s Service) continuationRuntime(ctx context.Context, name string, operation operationstore.Operation, takesBack bool) (approved, error) {
	located, frozen, err := s.frozenLocation(ctx, operation.Closure)
	if err != nil || !frozen {
		if err == nil {
			return s.locateRuntime(ctx, true)
		}
		return approved{}, err
	}
	exit := frozenExit(name, takesBack)
	return located, s.present(ctx, located, true, func(cause error) error {
		return frozenUnprepared(located, cause, exit)
	}, exit)
}

func (s Service) frozenLocation(ctx context.Context, closure *operationstore.Closure) (approved, bool, error) {
	located, err := s.receiptRuntime(ctx)
	if err != nil || closure == nil || *closure == located.closure {
		return located, false, err
	}
	lock := s.options.Lock
	if closure.Ansible != lock.AnsibleCore || closure.Digest != prerequisites.RuntimeClosureDigest(lock.Digest, closure.Python) {
		return located, false, nil
	}
	path := "/usr/bin/python" + closure.Python
	return approved{
		runtime: prerequisites.Runtime{
			Digest: prerequisites.RuntimeDigest(lock.Digest, closure.Python, path), LockDigest: lock.Digest,
			Interpreter: prerequisites.PythonInterpreter{Path: path, ABI: closure.Python}, AnsibleCore: lock.AnsibleCore,
		},
		closure: *closure,
	}, true, nil
}

func (s Service) operationRuntime(ctx context.Context, name string, decided operationPlan) (approved, error) {
	if decided.fresh {
		return s.approvedRuntime(ctx)
	}
	return s.continuationRuntime(ctx, name, decided.operation, decided.executionProof.takesBack)
}

func frozenExit(name string, takesBack bool) string {
	if takesBack {
		return "take back what it owns with " + contextCommand(name, string(reconciliation.Destroy))
	}
	return "only " + lostBindingExit(name) + " remains, which abandons what it owns"
}

func frozenUnprepared(located approved, cause error, exit string) error {
	interpreter := located.runtime.Interpreter
	reason := "whose interpreter " + interpreter.Path + " no longer qualifies on this host"
	if errors.Is(cause, prerequisites.ErrRuntimeWheelMissing) {
		reason = "whose locked wheels are no longer all in the wheel cache"
	}
	return engineRuntimeUnprepared.Fail("this operation registered with Python "+interpreter.ABI+" (ansible-core "+located.closure.Ansible+"), "+reason+
		", so its runtime cannot be rebuilt", exit)
}

func (s Service) present(ctx context.Context, located approved, rebuild bool, unprepared func(error) error, remedy string) error {
	if presence, reports := s.guard.(RuntimePresence); reports {
		published, err := presence.Published(ctx, located.runtime)
		if err != nil {
			return err
		}
		if !published {
			return s.rebuild(ctx, located, rebuild, unprepared, remedy)
		}
	}
	return nil
}

func (s Service) receiptRuntime(ctx context.Context) (approved, error) {
	lock := s.options.Lock
	if s.options.Setup == nil || len(lock.Digest) != 64 {
		return approved{}, runtimeUnprepared(lock, "")
	}
	view, err := s.options.Setup.ReadSetup(ctx)
	if err != nil {
		return approved{}, err
	}
	if err := prerequisites.SetupLaunchRefusal(view); err != nil {
		return approved{}, err
	}
	receipt := view.State.Receipt
	if receipt == nil {
		return approved{}, runtimeUnprepared(lock, "")
	}
	abi := receipt.Runtime.ABI
	located := approved{
		runtime: prerequisites.Runtime{
			Digest: prerequisites.RuntimeDigest(lock.Digest, abi, receipt.Runtime.Interpreter), LockDigest: lock.Digest,
			Interpreter: prerequisites.PythonInterpreter{Path: receipt.Runtime.Interpreter, ABI: abi}, AnsibleCore: lock.AnsibleCore,
		},
		closure: operationstore.Closure{Digest: prerequisites.RuntimeClosureDigest(lock.Digest, abi), Python: abi, Ansible: lock.AnsibleCore},
	}
	return located, nil
}

func (s Service) rebuild(ctx context.Context, located approved, rebuild bool, unprepared func(error) error, remedy string) error {
	lock, abi := s.options.Lock, located.runtime.Interpreter.ABI
	if !rebuild || s.options.Rebuild == nil {
		return unprepared(prerequisites.ErrRuntimeUnavailable)
	}
	err := s.options.Rebuild.Rebuild(ctx, located.runtime)
	reported := diagnostics.Of(err)
	switch {
	case err == nil, ctx.Err() != nil:
		return err
	case errors.Is(err, prerequisites.ErrRuntimeUnavailable):
		return unprepared(err)
	case len(reported) != 0 && !errors.Is(err, prerequisites.ErrRuntimeRebuildFailed):
		return err
	}
	cause := err.Error()
	if len(reported) != 0 {
		cause = reported[0].Message
	}
	return engineRuntimeUnprepared.Fail("the controller runtime for this build ("+runtimeIdentity(lock, abi)+") could not be rebuilt from the wheel cache: "+cause, remedy)
}

// withPython launches the approved runtime; one retired since it was located
// refuses with the setup that prepares it.
func (s Service) withPython(ctx context.Context, runtime approved, use func(prerequisites.PythonLaunch) error) error {
	entered := false
	err := s.guard.WithPython(ctx, runtime.runtime, func(launch prerequisites.PythonLaunch) error {
		entered = true
		return use(launch)
	})
	if !entered && errors.Is(err, prerequisites.ErrRuntimeUnavailable) {
		return runtimeUnprepared(s.options.Lock, runtime.runtime.Interpreter.ABI)
	}
	return err
}

func runtimeUnprepared(lock RuntimeLock, abi string) error {
	return engineRuntimeUnprepared.Fail("the controller runtime for this build ("+runtimeIdentity(lock, abi)+") is not prepared", "")
}

func runtimeIdentity(lock RuntimeLock, abi string) string {
	identity := "lock " + lock.Digest[:min(12, len(lock.Digest))]
	if abi != "" {
		identity += ", Python " + abi
	}
	return identity
}
