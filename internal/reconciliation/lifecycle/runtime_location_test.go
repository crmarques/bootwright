package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// launchRefused runs a fresh apply and a bounded run, each of which must
// refuse controller.state with message and run bootwright install as its remedy
// before it registers anything or launches the runtime.
func launchRefused(t *testing.T, h *harness, message string) {
	t.Helper()
	_, err := apply(h)
	requireSetupRefusal(t, err, message)
	if _, found, _ := h.workspace.area.Read(context.Background(), "index.json", 1<<20); found {
		t.Fatal("a refused launch registered an operation")
	}
	err = h.service.WithRuntime(context.Background(), RuntimeRequest{ContextName: testContextName}, func(context.Context, Runtime) error {
		t.Fatal("a refused launch reached its call")
		return nil
	})
	requireSetupRefusal(t, err, message)
	if len(h.capability.applies) != 0 {
		t.Fatalf("a refused launch reached the host: %v", h.capability.applies)
	}
}

func requireSetupRefusal(t *testing.T, err error, message string) {
	t.Helper()
	reported := diagnostics.Of(err)
	code := "engine.runtime-unprepared"
	if !strings.HasPrefix(message, "the controller runtime for this build") {
		code = "controller.state"
	}
	if len(reported) != 1 || reported[0].Code != code || reported[0].Message != message || !strings.HasPrefix(reported[0].Remediation, "run bootwright install") {
		t.Fatalf("the launch reported %+v (%v), want %s %q naming bootwright install", reported, err, code, message)
	}
}

// A setup interrupted before it finished leaves its outcome unknown, so it
// blocks every launch until setup runs again, whatever the receipt it may
// still hold says; the refusal names both exits.
func TestAPendingSetupBlocksALaunch(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	view := completedSetup("3.14", "3.14.8")
	view.State.Pending = &prerequisites.PendingSetup{ID: "install-000042", Actions: []string{"runtime"}}
	h.setup.set(view)
	launchRefused(t, h, "a controller setup (install-000042) was interrupted before it finished")
	_, err := apply(h)
	want := "run bootwright install, or run the install of the Bootwright build whose lock the receipt names (" + view.State.Receipt.Lock + ") to keep its runtime"
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Remediation != want {
		t.Fatalf("the launch reported %+v, want the remedy %q", reported, want)
	}
	if h.guard.entered() != 0 {
		t.Fatalf("a pending setup let %d launches through", h.guard.entered())
	}
}

// The receipt an interrupted setup still holds can name a runtime the host no
// longer publishes. The interruption refuses first, before any rebuild
// rewrites that runtime and before anything registers or launches.
func TestAPendingSetupWhoseReceiptRuntimeIsGoneRefusesBeforeAnyRebuild(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	view := completedSetup("3.14", "3.14.8")
	view.State.Pending = &prerequisites.PendingSetup{ID: "install-000042", Actions: []string{"runtime"}}
	h.setup.set(view)
	rebuilder := withRebuilder(h, nil)
	launchRefused(t, h, "a controller setup (install-000042) was interrupted before it finished")
	if len(rebuilder.rebuilds) != 0 || h.guard.entered() != 0 {
		t.Fatalf("a pending setup rebuilt %+v and launched %d times", rebuilder.rebuilds, h.guard.entered())
	}
}

// A setup record another build wrote, and a host no setup completed on, both
// refuse every launch with the setup that heals them.
func TestALaunchWithoutAReceiptRefusesWithSetup(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		view    prerequisites.SetupView
		message string
	}{
		"no setup record": {prerequisites.SetupView{}, "the controller runtime for this build (lock 444444444444) is not prepared"},
		"another build's record": {prerequisites.SetupView{Exists: true, Foreign: "bootwright.setup-state-v9"},
			"the controller setup record was written by another Bootwright build"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			h.setup.set(test.view)
			launchRefused(t, h, test.message)
		})
	}
}

// A build whose runtime this host never published, as a new lock leaves it
// until setup runs, refuses naming that lock and the receipt's ABI before it
// registers anything.
func TestAMissingRuntimeRefusesNamingTheBuildsLock(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.guard.unpublished = true
	launchRefused(t, h, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
	if h.guard.entered() != 0 {
		t.Fatalf("an unpublished runtime was launched %d times", h.guard.entered())
	}
}

// A runtime retired between its location and its launch refuses that launch
// with the same remedy, before the bounded run's call.
func TestARuntimeGoneAtLaunchRefusesWithSetup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	h.reconfigure(func(c *TestConfig) { c.Guard = vanishingGuard{} })
	err := h.service.WithRuntime(context.Background(), RuntimeRequest{ContextName: testContextName}, func(context.Context, Runtime) error {
		t.Fatal("a launch of a retired runtime reached its call")
		return nil
	})
	requireSetupRefusal(t, err, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
}

// vanishingGuard reports the runtime published and then finds it gone.
type vanishingGuard struct{}

func (vanishingGuard) Published(context.Context, prerequisites.Runtime) (bool, error) {
	return true, nil
}

func (vanishingGuard) WithPython(context.Context, prerequisites.Runtime, func(prerequisites.PythonLaunch) error) error {
	return prerequisites.ErrRuntimeUnavailable
}

// cacheRebuilder stands in for the rebuild from the wheel cache: with every
// wheel cached it publishes the runtime the guard then launches, and
// otherwise it reports the wheel it lacks.
type cacheRebuilder struct {
	guard    *testGuard
	refusal  error
	rebuilds []prerequisites.Runtime
}

func (r *cacheRebuilder) Rebuild(_ context.Context, runtime prerequisites.Runtime) error {
	r.rebuilds = append(r.rebuilds, runtime)
	if r.refusal != nil {
		return r.refusal
	}
	r.guard.mutex.Lock()
	defer r.guard.mutex.Unlock()
	r.guard.unpublished = false
	return nil
}

func withRebuilder(h *harness, refusal error) *cacheRebuilder {
	rebuilder := &cacheRebuilder{guard: h.guard, refusal: refusal}
	h.reconfigure(func(c *TestConfig) { c.Options.Rebuild = rebuilder })
	h.guard.unpublished = true
	return rebuilder
}

// A launch whose runtime directory is gone rebuilds it from the wheel cache,
// once and without asking, and then runs as if setup had never lost it.
func TestAMissingRuntimeIsRebuiltFromCachedWheels(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	rebuilder := withRebuilder(h, nil)
	if _, err := apply(h); err != nil {
		t.Fatalf("the apply did not run on the rebuilt runtime: %v", err)
	}
	if len(rebuilder.rebuilds) != 1 || rebuilder.rebuilds[0].Interpreter.Path != "/usr/bin/python3.14" || h.guard.entered() == 0 {
		t.Fatalf("rebuilt %+v, launched %d times", rebuilder.rebuilds, h.guard.entered())
	}
	h.guard.unpublished = true
	err := h.service.WithRuntime(context.Background(), RuntimeRequest{ContextName: testContextName}, func(context.Context, Runtime) error { return nil })
	if err != nil || len(rebuilder.rebuilds) != 2 {
		t.Fatalf("a bounded run did not rebuild its runtime: %v after %d rebuilds", err, len(rebuilder.rebuilds))
	}
}

// Only a wheel the cache lacks needs the network, which is setup's to use:
// the launch refuses naming setup before it registers anything.
func TestAMissingWheelRefusesWithRunSetup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	withRebuilder(h, prerequisites.ErrRuntimeWheelMissing)
	launchRefused(t, h, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
	if h.guard.entered() != 0 {
		t.Fatalf("a runtime missing a wheel was launched %d times", h.guard.entered())
	}
}

// A rebuild that fails once every wheel is cached names that failure and
// still points at setup, which repeats the build with its own diagnostics.
func TestAFailedRebuildRefusesWithRunSetup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	withRebuilder(h, errors.Join(prerequisites.ErrRuntimeRebuildFailed, &prerequisites.ScopedFailure{
		Message: "pip could not install the locked wheels from the cache", Correction: "Restore the host's Python interpreter and the locked controller wheels",
	}))
	_, err := apply(h)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "engine.runtime-unprepared" || reported[0].Remediation != "run bootwright install" ||
		!strings.Contains(reported[0].Message, "could not be rebuilt from the wheel cache: pip could not install") {
		t.Fatalf("a failed rebuild reported %+v (%v)", reported, err)
	}
}

// Status changes nothing, so it never rebuilds; it offers setup instead.
func TestStatusNeverRebuildsAMissingRuntime(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	rebuilder := withRebuilder(h, nil)
	if _, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName}); err != nil {
		t.Fatal(err)
	}
	if len(rebuilder.rebuilds) != 0 {
		t.Fatalf("status rebuilt the runtime %d times", len(rebuilder.rebuilds))
	}
}

// A continuation is a launch too: with only the runtime directory gone it
// rebuilds it from the cache once, before it presents its plan, and then
// continues the operation it registered.
func TestAContinuationRebuildsAMissingRuntime(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		verb  reconciliation.Verb
		start func(*testing.T, *harness)
	}{
		{reconciliation.Apply, failedApply},
		{reconciliation.Destroy, unknownRemoval},
	} {
		t.Run(string(test.verb), func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			test.start(t, h)
			registered, _ := durableOperation(t, h)
			rebuilder := withRebuilder(h, nil)
			status, err := h.service.Status(context.Background(), StatusRequest{ContextName: testContextName})
			if err != nil || len(rebuilder.rebuilds) != 0 {
				t.Fatalf("status over the incomplete operation = %v, rebuilt %d times", err, len(rebuilder.rebuilds))
			}
			if len(status.NextSteps) != 1 || status.NextSteps[0] != setupStep {
				t.Fatalf("status offered %v over a missing runtime", status.NextSteps)
			}
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
			result, err := continued(h, test.verb)
			if err != nil || result.Receipt.Operation != registered.ID || result.Receipt.State != string(reconciliation.OperationDone) {
				t.Fatalf("the continuation over a missing runtime = %+v (%v)", result, err)
			}
			if len(rebuilder.rebuilds) != 1 {
				t.Fatalf("the continuation rebuilt its runtime %d times", len(rebuilder.rebuilds))
			}
		})
	}
}

// An apply over an incomplete removal with a missing runtime names that
// removal's continuation, not setup, and rebuilds nothing, nor does the
// preview of that continuation: the continuation rebuilds it, or refuses with
// setup when the cache lacks a wheel.
func TestAnApplyOverARemovalWithAMissingRuntimeNamesItsContinuation(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		refusal error
	}{{"cached wheels", nil}, {"a missing wheel", prerequisites.ErrRuntimeWheelMissing}} {
		refusal := test.refusal
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			unknownRemoval(t, h)
			rebuilder := withRebuilder(h, refusal)
			_, err := apply(h)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Remediation != "continue it with bootwright destroy --context lab" {
				t.Fatalf("the apply over the removal reported %+v (%v)", reported, err)
			}
			preview, err := h.service.Plan(context.Background(), PlanRequest{Verb: reconciliation.Destroy, ContextName: testContextName})
			if err != nil || preview.Verb != string(reconciliation.Destroy) {
				t.Fatalf("the preview over the removal = %+v (%v)", preview, err)
			}
			if len(rebuilder.rebuilds) != 0 {
				t.Fatalf("the refused apply and the preview rebuilt the runtime %d times", len(rebuilder.rebuilds))
			}
			h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
			_, err = continued(h, reconciliation.Destroy)
			if len(rebuilder.rebuilds) != 1 {
				t.Fatalf("the continuation rebuilt its runtime %d times", len(rebuilder.rebuilds))
			}
			if refusal != nil {
				requireSetupRefusal(t, err, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
			} else if err != nil {
				t.Fatalf("the continuation over the rebuilt runtime refused: %v", err)
			}
		})
	}
}

// A continuation whose missing runtime the cache cannot rebuild refuses with
// setup before it presents anything.
func TestAContinuationMissingAWheelRefusesWithRunSetup(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	failedApply(t, h)
	withRebuilder(h, prerequisites.ErrRuntimeWheelMissing)
	_, err := continued(h, reconciliation.Apply)
	requireSetupRefusal(t, err, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
}

// A continuation under another closure refuses with that closure's exit
// without rebuilding this build's missing runtime, which it could not use.
func TestAContinuationUnderAnotherClosureRebuildsNothing(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	failedApply(t, h)
	h.reconfigure(func(c *TestConfig) { c.Options.Lock = movedLock })
	rebuilder := withRebuilder(h, nil)
	_, err := continued(h, reconciliation.Apply)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || !strings.HasPrefix(reported[0].Message, "this build's controller runtime carries another Python and Ansible closure") || len(rebuilder.rebuilds) != 0 {
		t.Fatalf("the continuation under another closure reported %+v (%v) after %d rebuilds", reported, err, len(rebuilder.rebuilds))
	}
}

// diff --observe launches the runtime like any verb that reads a host, so a
// missing runtime is rebuilt from the cache once before it observes, and one
// whose wheel the cache lacks refuses naming setup before it observes anything;
// status, which reads records only, rebuilds nothing.
func TestAnObservedDiffRebuildsAMissingRuntimeOrRefusesWithSetup(t *testing.T) {
	t.Parallel()
	t.Run("rebuilt", func(t *testing.T) {
		f, _, _ := observedFixture(t, "alpha")
		launched := f.guard.entered()
		rebuilder := withRebuilder(f.harness, nil)
		if _, err := f.service.Status(context.Background(), StatusRequest{ContextName: testContextName}); err != nil || len(rebuilder.rebuilds) != 0 {
			t.Fatalf("status = %v after %d rebuilds", err, len(rebuilder.rebuilds))
		}
		f.observe(t)
		if len(rebuilder.rebuilds) != 1 || f.guard.entered() == launched {
			t.Fatalf("diff --observe rebuilt %d times and launched %d times", len(rebuilder.rebuilds), f.guard.entered()-launched)
		}
	})
	t.Run("a missing wheel", func(t *testing.T) {
		f, _, _ := observedFixture(t, "alpha")
		observes, launched := len(f.capability.observes), f.guard.entered()
		withRebuilder(f.harness, prerequisites.ErrRuntimeWheelMissing)
		_, err := f.service.Diff(context.Background(), DiffRequest{ContextName: testContextName, Observe: true})
		requireSetupRefusal(t, err, "the controller runtime for this build (lock 444444444444, Python 3.14) is not prepared")
		if f.guard.entered() != launched || len(f.capability.observes) != observes {
			t.Fatalf("a runtime missing a wheel was launched %d times or observed %v", f.guard.entered()-launched, f.capability.observes)
		}
	})
}

// frozenOn registers a failed apply while setup selects Python 3.12, then
// moves the receipt to Python 3.14 under the same lock, as one install that
// replaces an interpreter leaves it.
func frozenOn(t *testing.T, h *harness) prerequisites.SetupView {
	t.Helper()
	h.setup.set(completedSetup("3.12", "3.12.1"))
	failedApply(t, h)
	moved := completedSetup("3.14", "3.14.8")
	h.setup.set(moved)
	return moved
}

// A continuation keeps the Python its operation froze: it locates the runtime
// of that closure, rebuilds it from the cache when only its directory is gone,
// and launches it, never the receipt's, and the receipt stays as it was.
func TestAContinuationRunsOnItsFrozenPython(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "artifact-server-lab")
	moved := frozenOn(t, h)
	registered, _ := durableOperation(t, h)
	rebuilder := withRebuilder(h, nil)
	launched := len(h.guard.launched)
	h.capability.observations = []Observation{{Effect: reconciliation.EffectCompleted}}
	result, err := continued(h, reconciliation.Apply)
	if err != nil || result.Receipt.Operation != registered.ID {
		t.Fatalf("the continuation on its frozen Python = %+v (%+v)", result, diagnostics.Of(err))
	}
	if len(rebuilder.rebuilds) != 1 || rebuilder.rebuilds[0].Interpreter.Path != "/usr/bin/python3.12" {
		t.Fatalf("the continuation rebuilt %+v", rebuilder.rebuilds)
	}
	for _, runtime := range h.guard.launched[launched:] {
		if runtime.Interpreter.ABI != "3.12" {
			t.Fatalf("the continuation launched the runtime of Python %s", runtime.Interpreter.ABI)
		}
	}
	if view, _ := h.setup.ReadSetup(context.Background()); view.State.Receipt.Runtime != moved.State.Receipt.Runtime {
		t.Fatalf("the continuation rewrote the receipt: %+v", view.State.Receipt.Runtime)
	}
}

// A continuation whose frozen interpreter no longer qualifies, or whose
// wheels the cache lost, names its Python and the exits that remain, never an
// install, which cannot restore another Python than the one setup selects.
func TestAContinuationWhoseFrozenInterpreterIsGoneNamesIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		refusal error
		reason  string
	}{
		"interpreter": {prerequisites.ErrRuntimeUnavailable, "whose interpreter /usr/bin/python3.12 no longer qualifies on this host"},
		"wheel":       {prerequisites.ErrRuntimeWheelMissing, "whose locked wheels are no longer all in the wheel cache"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "artifact-server-lab")
			frozenOn(t, h)
			withRebuilder(h, test.refusal)
			_, err := continued(h, reconciliation.Apply)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "engine.runtime-unprepared" ||
				!strings.HasPrefix(reported[0].Message, "this operation registered with Python 3.12") || !strings.Contains(reported[0].Message, test.reason) ||
				reported[0].Remediation != "take back what it owns with bootwright destroy --context lab" {
				t.Fatalf("the continuation reported %+v (%v)", reported, err)
			}
		})
	}
}
