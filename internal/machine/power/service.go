package power

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/availability"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/fanout"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

const maxConcurrentMachines = lifecycle.MaxRunningBlocks

type Service struct {
	state        EffectiveState
	realization  Realization
	identities   Identities
	runtime      Runtime
	runner       Runner
	begin        lifecycle.BeginInvocation
	confirmer    confirm.Confirmer
	reporter     Reporter
	selection    CurrentSelection
	access       HostAccess
	standings    machine.Standings
	contextOwner func(context.Context, string) (string, error)
	journal      func(operationstore.JournalAdmission) *lifecycle.BoundedJournal
}

// New binds a power service. begin is the power runner's invocation scope,
// which lets several Machines of one context run at once.
func New(state EffectiveState, realization Realization, identities Identities, runtime Runtime, runner Runner,
	begin lifecycle.BeginInvocation, confirmer confirm.Confirmer, reporter Reporter, selection CurrentSelection) Service {
	return Service{
		state: state, realization: realization, identities: identities, runtime: runtime, runner: runner,
		begin: begin, confirmer: confirm.Required(confirmer), reporter: reporter, selection: selection,
	}
}

func (s Service) WithHostAccess(access HostAccess) Service {
	s.access = access
	return s
}

func (s Service) WithStandings(standings machine.Standings) Service {
	s.standings = standings
	return s
}

func (s Service) WithContextOwnership(read func(context.Context, string) (string, error)) Service {
	s.contextOwner = read
	return s
}

func (s Service) WithJournal(journal func(operationstore.JournalAdmission) *lifecycle.BoundedJournal) Service {
	s.journal = journal
	return s
}

func (s Service) targetIdentity(ctx context.Context, name string) (substrate.LibvirtIdentity, error) {
	identity := substrate.LibvirtIdentity{Context: name}
	if s.contextOwner == nil {
		return identity, nil
	}
	owner, err := s.contextOwner(ctx, name)
	identity.OwnershipID = owner
	return identity, err
}

// realized asks the Realization port about the Machines of one context, for
// as long as the invocation that asks lasts.
func (s Service) realized(ctx context.Context, contextName string) realizations {
	return func(name string) (machine.OwnershipState, bool, error) {
		return s.realization.Realization(ctx, contextName, name)
	}
}

// Start converges each named Machine to powered on.
func (s Service) Start(ctx context.Context, request PowerRequest) (*Results, error) {
	request.Verb = Start
	return s.converge(ctx, request)
}

// Stop converges each named Machine to powered off, by guest shutdown unless forced.
func (s Service) Stop(ctx context.Context, request PowerRequest) (*Results, error) {
	request.Verb = Stop
	return s.converge(ctx, request)
}

// Restart converges each named Machine to powered on through a proved stop.
func (s Service) Restart(ctx context.Context, request PowerRequest) (*Results, error) {
	request.Verb = Restart
	return s.converge(ctx, request)
}

func (s Service) EjectMedia(ctx context.Context, request PowerRequest) (*Results, error) {
	request.Verb = EjectMedia
	request.Force = false
	return s.converge(ctx, request)
}

func (s Service) RestartBMC(ctx context.Context, request PowerRequest) (*Results, error) {
	request.Verb = RestartBMC
	request.Force = false
	return s.converge(ctx, request)
}

// Read reports what each named Machine's own management controller answers
// about its power right now. It registers no operation and changes nothing: a
// reading is a live observation, so it is never evidence of ownership and
// never outlives the invocation that asked for it. A Machine this context
// resolves no reachable controller for is absent from the result rather than
// reported in a state nothing proved.
func (s Service) Read(ctx context.Context, contextName string, names []string) (map[string]string, []diagnostics.Diagnostic, error) {
	_, readings, reported, err := s.read(ctx, contextName, names, false)
	return readings, reported, err
}

// MediaStatus reports a live reading for each exact Machine in canonical order.
func (s Service) MediaStatus(ctx context.Context, request MediaStatusRequest) (*MediaStatusResult, error) {
	names, err := normalized(request.Names)
	if err != nil {
		return nil, err
	}
	name, readings, reported, err := s.read(ctx, request.ContextName, names, true)
	if err != nil {
		return nil, err
	}
	result := &MediaStatusResult{Context: name, Machines: make([]MediaStatusRow, 0, len(names)), Warnings: reported}
	for _, machine := range names {
		state, answered := readings[machine]
		if !answered {
			state = MediaUnknown
		}
		result.Machines = append(result.Machines, MediaStatusRow{Machine: machine, Media: state})
	}
	return result, nil
}

func (s Service) read(ctx context.Context, contextName string, names []string, media bool) (string, map[string]string, []diagnostics.Diagnostic, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, nil, err
	}
	if s.state == nil || s.realization == nil || s.runtime == nil || s.runner == nil {
		return "", nil, nil, availability.ErrNotImplemented
	}
	name, err := machine.SelectedContext(ctx, s.selection, contextName)
	if err != nil {
		return "", nil, nil, err
	}
	identity, err := s.targetIdentity(ctx, name)
	if err != nil {
		return "", nil, nil, err
	}
	effective, err := s.state.RenderEffective(ctx, compilation.EffectiveRequest{ContextName: name})
	if err != nil {
		return "", nil, nil, err
	}
	if media {
		if err := undeclared(effective.Effective, name, names); err != nil {
			return "", nil, nil, err
		}
	}
	surveys, err := readSurveysFor(effective.Effective, identity, names, s.realized(ctx, name), s.pinned(ctx, name))
	if err != nil {
		return "", nil, nil, err
	}
	for index := range surveys {
		surveys[index].Media = media
	}
	if err := refuseSurveyTemplateValues(name, readCommand(name, media, names), surveys); err != nil {
		return "", nil, nil, err
	}
	readings := map[string]string{}
	if len(surveys) == 0 {
		return name, readings, nil, nil
	}
	reported := &warnings{}
	var references []string
	for _, survey := range surveys {
		for _, reference := range readReferences(survey) {
			if !slices.Contains(references, reference) {
				references = append(references, reference)
			}
		}
	}
	// A reading is nothing an operator resumes or inspects, so it retains no
	// output and names no remediation pointing at one.
	scoped, limit := ctx, 1
	if s.begin != nil && len(surveys) > 1 {
		var release func()
		scoped, release = s.begin(ctx)
		defer release()
		limit = maxConcurrentMachines
	}
	positions := make([]int, len(surveys))
	for index := range positions {
		positions[index] = index
	}
	err = s.runtime.WithRuntime(scoped, lifecycle.RuntimeRequest{ContextName: name, ContextOwnershipID: identity.OwnershipID, Secrets: references}, func(inner context.Context, runtime lifecycle.Runtime) error {
		answers := fanout.Run(inner, fanout.Options[int, map[string]string]{Limit: limit}, positions, func(ctx context.Context, index int) (map[string]string, error) {
			survey := surveys[index]
			step := readStep(survey, index+1, len(surveys))
			s.progress(ctx, step, "running", "")
			answered, err := s.observe(ctx, runtime, survey, step, reported)
			if err != nil {
				s.progress(ctx, step, settlement(ctx, err), "")
				return nil, err
			}
			s.progress(ctx, step, "ok", strconv.Itoa(len(answered))+" of "+strconv.Itoa(len(survey.Targets))+" machines read")
			return answered, nil
		})
		if err := fanout.FirstError(answers); err != nil {
			return err
		}
		for _, answered := range answers {
			maps.Copy(readings, answered.Value)
		}
		return nil
	})
	if err != nil {
		return "", nil, nil, err
	}
	return name, readings, reported.list(), nil
}

func (s Service) pinned(ctx context.Context, contextName string) func(string) (machine.HardwareIdentity, error) {
	if s.identities == nil {
		return nil
	}
	return func(name string) (machine.HardwareIdentity, error) {
		proved, found, err := s.identities.ProvedIdentity(ctx, contextName, name)
		if err != nil || !found {
			return machine.HardwareIdentity{}, err
		}
		return proved, nil
	}
}

// observe runs one bounded reading against every controller a single host
// reaches; a hosted survey whose lend or run fails reads unknown alone.
func (s Service) observe(ctx context.Context, runtime lifecycle.Runtime, frozen ReadSurvey, step lifecycle.ProgressEvent, reported *warnings) (map[string]string, error) {
	canonical, err := frozen.Canonical()
	if err != nil {
		return nil, err
	}
	digest, err := reconciliation.RequestDigest(reconciliation.BlockDefinition{
		Kind: "Machine", Object: frozen.Placement.Machine, Implementation: ReadImplementation,
		ContentDigest: ReadContentDigest(), Request: canonical,
	})
	if err != nil {
		return nil, err
	}
	request := readInvocation(runtime, frozen, canonical, digest, s.readGroups(step))
	if access := frozen.Targets[0].Controller; access.HostCluster != "" {
		request.Deadline = readDeadline(frozen)
		material, release, err := s.lend(ctx, runtime, access, frozen.Targets[0].Object, frozen.Placement, digest, request.Deadline, reported)
		defer release()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return unanswered(frozen), nil
		}
		request.Material = material
	}
	run, err := s.runner.Run(ctx, request)
	if err != nil && ctx.Err() == nil && frozen.Targets[0].Controller.HostCluster != "" {
		return unanswered(frozen), nil
	}
	if err != nil {
		return nil, err
	}
	return validateReading(run.Evidence, frozen, digest)
}

// converge drives each named Machine to its verb's power state. It registers
// and owns nothing, and resolves every Machine before anything is asked or run.
func (s Service) converge(ctx context.Context, request PowerRequest) (*Results, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.state == nil || s.realization == nil || s.identities == nil || s.runtime == nil || s.runner == nil {
		return nil, availability.ErrNotImplemented
	}
	names, err := normalized(request.Names)
	if err != nil {
		return nil, err
	}
	name, err := machine.SelectedContext(ctx, s.selection, request.ContextName)
	if err != nil {
		return nil, err
	}
	identity, err := s.targetIdentity(ctx, name)
	if err != nil {
		return nil, err
	}
	effective, err := s.state.RenderEffective(ctx, compilation.EffectiveRequest{ContextName: name})
	if err != nil {
		return nil, err
	}
	targets, err := s.resolve(ctx, effective.Effective, identity, names, request)
	if err != nil {
		return nil, err
	}
	if err := s.confirm(ctx, name, request, targets); err != nil {
		return nil, err
	}
	if err := s.admitBatch(ctx, name, targets); err != nil {
		return nil, err
	}
	hold := request.Hold
	if hold == nil {
		hold = lifecycle.NewRunHold()
		defer hold.Release()
	}
	var journal *lifecycle.BoundedJournal
	if s.journal != nil {
		journal = s.journal(powerJournalAdmission(request, names))
	}
	results, err := s.executeAll(ctx, name, request.Verb, targets, hold, journal)
	journal.Finish(ctx, err)
	return results, err
}

func powerJournalAdmission(request PowerRequest, names []string) operationstore.JournalAdmission {
	verb := map[Verb]string{Start: "power-on", Stop: "power-off", Restart: "power-restart", EjectMedia: "media-eject", RestartBMC: "bmc-restart"}[request.Verb]
	confirmation := "interactive"
	if request.Verb == Start {
		confirmation = "not-required"
	} else if request.SkipConfirmation {
		confirmation = "unattended"
	}
	admission := operationstore.JournalAdmission{Verb: verb, Scope: operationstore.JournalScope{Machines: names}, Confirmation: confirmation}
	if request.Force {
		for _, name := range names {
			admission.Authorization = append(admission.Authorization, operationstore.JournalAuthorization{Kind: "force", Target: name})
		}
	}
	return admission
}

func (s Service) admitBatch(ctx context.Context, contextName string, targets []target) error {
	var drives []lifecycle.Drive
	for _, resolved := range targets {
		drives = append(drives, resolved.drives...)
	}
	if len(targets) < 2 || len(drives) == 0 {
		return nil
	}
	return s.runtime.WithRuntime(ctx, lifecycle.RuntimeRequest{ContextName: contextName, Drives: drives},
		func(context.Context, lifecycle.Runtime) error { return nil })
}

// refuseTemplateValues refuses a power request holding a template delimiter
// or a key ansible-core reserves before anything is confirmed, lent or bound.
// A bounded run is never planned, so the plan's own refusal never saw it, and
// its remedy ends with the command that carries it again.
func refuseTemplateValues(contextName, command string, frozen Request) error {
	canonical, err := frozen.Canonical()
	if err != nil {
		return err
	}
	return lifecycle.RefuseBoundedTemplateDelimiters(contextName, command,
		[]reconciliation.BlockDefinition{{Kind: string(api.Machine), Object: frozen.Identity.Object, Request: canonical}})
}

// refuseSurveyTemplateValues refuses a reading the same way, naming the
// Machine whose controller or placement host holds the value, so a field path
// reads relative to that Machine.
func refuseSurveyTemplateValues(contextName, command string, surveys []ReadSurvey) error {
	var definitions []reconciliation.BlockDefinition
	for _, survey := range surveys {
		for _, target := range survey.Targets {
			encoded, err := json.Marshal(target)
			if err != nil {
				return err
			}
			definitions = append(definitions, reconciliation.BlockDefinition{Kind: string(api.Machine), Object: target.Object, Request: encoded})
		}
		encoded, err := json.Marshal(survey.Placement)
		if err != nil {
			return err
		}
		definitions = append(definitions, reconciliation.BlockDefinition{Kind: string(api.Machine), Object: survey.Placement.Machine, Request: encoded})
	}
	return lifecycle.RefuseBoundedTemplateDelimiters(contextName, command, definitions)
}

// powerCommand is the command that repeats one power request in its context.
func powerCommand(contextName string, frozen Request) string {
	return batchCommand(contextName, frozen.Verb, []string{frozen.Identity.Object}, frozen.Force)
}

// batchCommand is the command that repeats a power request for every Machine.
func batchCommand(contextName string, verb Verb, names []string, force bool) string {
	path := string(verb)
	switch verb {
	case EjectMedia:
		path = "media eject"
	case RestartBMC:
		path = "bmc restart"
	}
	command := "bootwright machine " + path + " --context " + contextName + " --name " + strings.Join(names, ",")
	if force {
		command += " --force"
	}
	return command
}

// execute runs one Machine; only a lone run names its log location.
func (s Service) execute(ctx context.Context, name string, resolved target, position, total int, reported *warnings, hold *lifecycle.RunHold, journal *lifecycle.BoundedJournal) (*Result, error) {
	frozen := resolved.frozen
	if resolved.removed {
		removed := &Result{Context: name, Machine: frozen.Identity.Object, Verb: frozen.Verb, Power: machine.PowerOff}
		if frozen.Verb == EjectMedia {
			removed.Media, removed.PreviousMedia = MediaNone, MediaNone
		}
		s.progress(ctx, powerStep(frozen, position, total), "unchanged", settledDetail(frozen.Verb, Evidence{Power: removed.Power, Media: removed.Media}))
		return removed, nil
	}
	canonical, err := frozen.Canonical()
	if err != nil {
		return nil, err
	}
	digest, err := reconciliation.RequestDigest(reconciliation.BlockDefinition{
		Kind: "Machine", Object: frozen.Identity.Object, Implementation: Implementation,
		ContentDigest: ContentDigest(), Request: canonical,
	})
	if err != nil {
		return nil, err
	}
	references := append(credentialReferences(frozen.Controller), frozen.Placement.SecretReferences()...)
	var result, retained *Result
	err = s.runtime.WithRuntime(ctx, lifecycle.RuntimeRequest{ContextName: name, ContextOwnershipID: resolved.owner, Secrets: references, Retain: hold, Drives: resolved.drives, Journal: journal}, func(inner context.Context, runtime lifecycle.Runtime) error {
		retained = &Result{Machine: frozen.Identity.Object, LogLocation: runtime.LogLocation, Logs: slices.Clone(runtime.Logs), Run: runtime.Run}
		if s.reporter != nil && total == 1 {
			s.reporter.ReportLogLocation(inner, lifecycle.LogLocation{Path: runtime.LogLocation, Context: name, Run: runtime.Run})
		}
		step := powerStep(frozen, position, total)
		s.progress(inner, step, "running", "")
		evidence, err := s.run(inner, runtime, resolved, canonical, digest, step, reported)
		if err != nil {
			s.progress(inner, step, settlement(inner, err), "")
			return err
		}
		s.progress(inner, step, outcome(evidence), settledDetail(frozen.Verb, evidence))
		result = &Result{
			Context: name, Machine: frozen.Identity.Object, Verb: frozen.Verb,
			Power: evidence.Power, Previous: evidence.Previous, Changed: evidence.Changed,
			Media: evidence.Media, PreviousMedia: evidence.PreviousMedia,
			LogLocation: runtime.LogLocation, Logs: slices.Clone(runtime.Logs), Run: runtime.Run,
		}
		return nil
	})
	if err != nil {
		return retained, err
	}
	return result, nil
}

func (s Service) run(ctx context.Context, runtime lifecycle.Runtime, resolved target, canonical []byte, digest string,
	step lifecycle.ProgressEvent, reported *warnings) (Evidence, error) {
	frozen := resolved.frozen
	request := invocation(runtime, frozen, canonical, digest, resolved.pin, resolved.standing, s.groups(step, frozen.Force))
	physicalProofs(&request, resolved)
	if frozen.Controller.HostCluster != "" {
		request.Deadline = powerDeadline(frozen.Arm, frozen.Verb)
		material, release, err := s.lend(ctx, runtime, frozen.Controller, frozen.Identity.Object, frozen.Placement, digest, request.Deadline, reported)
		defer release()
		if err != nil {
			return Evidence{}, err
		}
		request.Material = material
	}
	run, err := s.runner.Run(ctx, request)
	if err != nil {
		return Evidence{}, err
	}
	return validate(run.Evidence, frozen, digest)
}

// groups reports each adapter group as a sub-step of the run's one step. The
// runner calls it from the goroutine that reads the adapter, so it shares
// nothing but the reporter, which serializes its own rows.
func (s Service) groups(step lifecycle.ProgressEvent, force bool) func(context.Context, string, string, lifecycle.ByteProgress) {
	return func(ctx context.Context, group, status string, bytes lifecycle.ByteProgress) {
		nested := step
		nested.Group, nested.Detail, nested.Status, nested.Bytes = group, groupDetail(group, force), status, bytes
		s.report(ctx, nested)
	}
}

// readGroups reports each group of a reading as a sub-step of its host's
// check, named as the role names it.
func (s Service) readGroups(step lifecycle.ProgressEvent) func(context.Context, string, string, lifecycle.ByteProgress) {
	return func(ctx context.Context, group, status string, bytes lifecycle.ByteProgress) {
		nested := step
		nested.Group, nested.Detail, nested.Status, nested.Bytes = group, group, status, bytes
		s.report(ctx, nested)
	}
}

// readStep is the check one host's reading reports. A reading proves no
// effect and registers no operation, so it is a check, numbered among the
// hosts the inspection reads through.
func readStep(survey ReadSurvey, position, total int) lifecycle.ProgressEvent {
	block, state := "power-read", "power state"
	if survey.Media {
		block, state = "media-status", "virtual media state"
	}
	return lifecycle.ProgressEvent{
		Phase: lifecycle.CheckPhase, Block: block,
		Description: "Read the " + state + " through " + string(api.Machine) + "/" + survey.Placement.Machine,
		Position:    position, Total: total,
	}
}

// powerStep is the one progress step a power run reports. The adapter's groups
// are its sub-steps; it declares no count of them, because a stop skips the
// shutdown of a Machine that is already off.
func powerStep(frozen Request, position, total int) lifecycle.ProgressEvent {
	action := map[Verb]string{Start: "Start", Stop: "Stop", Restart: "Restart", EjectMedia: "Eject the media of", RestartBMC: "Restart the management controller of"}[frozen.Verb]
	if frozen.Verb == Stop && frozen.Force {
		action = "Force off"
	}
	return lifecycle.ProgressEvent{
		Block: "power", Description: action + " " + string(api.Machine) + "/" + frozen.Identity.Object,
		Position: position, Total: total,
	}
}

// groupDetail names what one adapter group is doing in the operator's words.
func groupDetail(group string, force bool) string {
	switch group {
	case "read-state":
		return "read the power state"
	case "power-off":
		if force {
			return "power off"
		}
		return "shut down"
	case "power-on":
		return "power on"
	case "read-media":
		return "read the presented media"
	case "eject-media":
		return "eject the presented media"
	case "restart-controller":
		return "restart the management controller"
	}
	return group
}

func settledDetail(verb Verb, evidence Evidence) string {
	switch verb {
	case EjectMedia:
		return "media " + evidence.Media
	case RestartBMC:
		return "controller restarted, power " + evidence.Power
	}
	return evidence.Power
}

// outcome is what a settled run proved: a change, or a Machine that was
// already where its verb converges.
func outcome(evidence Evidence) string {
	if evidence.Changed {
		return "changed"
	}
	return "unchanged"
}

// settlement is what a run that did not settle proved: nothing once the
// invocation was canceled, an unproved state when the controller never
// confirmed one, and a failure otherwise.
func settlement(ctx context.Context, err error) string {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if diagnostics.Unproved(err) {
		return "unknown"
	}
	return "failed"
}

func (s Service) progress(ctx context.Context, step lifecycle.ProgressEvent, status, detail string) {
	step.Status, step.Detail = status, detail
	s.report(ctx, step)
}

func (s Service) report(ctx context.Context, event lifecycle.ProgressEvent) {
	if s.reporter != nil {
		s.reporter.ReportProgress(ctx, event)
	}
}

func readInvocation(runtime lifecycle.Runtime, frozen ReadSurvey, canonical []byte, digest string,
	progress func(context.Context, string, string, lifecycle.ByteProgress)) lifecycle.RunRequest {
	var names []string
	if frozen.Media {
		for _, target := range frozen.Targets {
			names = append(names, target.Object)
		}
	}
	return lifecycle.RunRequest{
		Context:        runtime.Context.Name,
		Repeat:         readCommand(runtime.Context.Name, frozen.Media, names),
		Description:    readStep(frozen, 1, 1).Description,
		Implementation: ReadImplementation,
		Operation:      ReadOperation,
		Variable:       ReadVariable,
		Digest:         digest,
		Canonical:      canonical,
		Placement:      frozen.Placement,
		Materials:      append(readMaterials(frozen), lifecycle.Materials(frozen.Placement)...),
		MaterialValues: readValues(frozen),
		Launch:         runtime.Launch,
		Material:       runtime.Material,
		Output:         runtime.Output,
		Progress:       progress,
	}
}

func driveMaterials(frozen Request) []lifecycle.MaterialFile {
	user, password := substrate.ControllerCredential(frozen.Arm)
	port := frozen.MachinePort
	materials := []lifecycle.MaterialFile{{Name: "bmc-user", Part: user, Secret: credentialSecret(frozen.Controller), Variable: port.UserVariable}}
	if password != "" {
		materials = append(materials, lifecycle.MaterialFile{Name: "bmc-password", Part: password, Secret: frozen.Controller.CredentialsRef, Variable: port.PasswordVariable})
	}
	if port.CAVariable != "" {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: frozen.Controller.TrustBundleRef, Variable: port.CAVariable})
	}
	return materials
}

func invocation(runtime lifecycle.Runtime, frozen Request, canonical []byte, digest string, pin machine.HardwareIdentity, standing machine.Standing,
	progress func(context.Context, string, string, lifecycle.ByteProgress)) lifecycle.RunRequest {
	request := lifecycle.RunRequest{
		Context:           runtime.Context.Name,
		Repeat:            powerCommand(runtime.Context.Name, frozen),
		Description:       powerStep(frozen, 1, 1).Description,
		Implementation:    Implementation,
		Operation:         Operation,
		Variable:          Variable,
		Digest:            digest,
		Canonical:         canonical,
		Placement:         frozen.Placement,
		Materials:         append(driveMaterials(frozen), lifecycle.Materials(frozen.Placement)...),
		MaterialValues:    pinValues(pin),
		Launch:            runtime.Launch,
		Material:          runtime.Material,
		Output:            runtime.Output,
		OutputRemediation: runtime.OutputRemediation,
		Progress:          progress,
	}
	if substrate.PhysicalController(frozen.Arm) {
		request.TransportRefusals = []string{lifecycle.RefusalAdapterTransport}
	}
	if request.MaterialValues == nil {
		request.MaterialValues = map[string]string{}
	}
	if pin.Present() {
		request.Refusals = map[string]error{identityMismatch: identityRefusal(frozen, runtime.OutputRemediation, standing, "")}
	}
	if frozen.Verb == RestartBMC {
		if request.Refusals == nil {
			request.Refusals = map[string]error{}
		}
		names := []string{frozen.Identity.Object}
		stop := batchCommand(request.Context, Stop, names, false)
		eject := batchCommand(request.Context, EjectMedia, names, false)
		request.Refusals["controller-media-held"] = powerControllerMediaHeld.Fail(
			"Machine/"+frozen.Identity.Object+": "+powerControllerMediaHeld.Meaning,
			"run "+stop+", or verify the host is not using virtual media before running "+eject+", then run "+request.Repeat)
	}
	return request
}

func physicalProofs(request *lifecycle.RunRequest, resolved target) {
	if !resolved.physical {
		return
	}
	encode := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	if resolved.host.UUID != "" {
		request.MaterialValues["controllerHostUUIDBase64"] = encode(resolved.host.UUID)
	}
	if len(resolved.host.MACs) != 0 {
		request.MaterialValues["controllerHostMACsBase64"] = encode(strings.Join(resolved.host.MACs, ","))
	}
	if request.Refusals == nil {
		request.Refusals = map[string]error{}
	}
	name := resolved.frozen.Identity.Object
	request.Refusals[controllerHost] = refusedOn(name, "the management controller at "+resolved.frozen.Controller.Endpoint+
		" answers with the system UUID or a MAC address of the host that runs Bootwright, so no power request was sent",
		"correct spec.hardware.bmc.address on Machine/"+name+" so it names that machine's own BMC")
	if len(resolved.expected) != 0 {
		request.MaterialValues["expectedMACsBase64"] = encode(strings.Join(resolved.expected, ","))
		request.Refusals[hardwareMismatch] = refusedOn(name, "the machine answering at "+resolved.frozen.Controller.Endpoint+
			" does not report exactly the hardware addresses Machine/"+name+" declares in a complete inventory, so no power request was sent",
			"correct spec.hardware.bmc.address or spec.hardware.nics on Machine/"+name+", or apply the context so its bare-metal block proves it")
		request.Refusals[identityUnproved] = refusedOn(name, "the machine answering at "+resolved.frozen.Controller.Endpoint+
			" reports the hardware addresses Machine/"+name+" declares but no system UUID or serial number a proof can carry, so no power request was sent",
			"make that management controller report the system's UUID or serial number, or correct spec.hardware.bmc.address on Machine/"+name)
	}
}

const (
	controllerHost   = "controller-host"
	hardwareMismatch = "hardware-mismatch"
	identityUnproved = "identity-unproved"
)

// identityMismatch is the refusal a power run names when the machine's
// controller answers as another system than the one its pin records, before
// any power request. Only a run that carries a pin can name it.
const identityMismatch = "identity-mismatch"

// identityRefusal is what that refusal reports: the Machine, that its
// controller answers as another system, and what to change. The identities are
// what a controller reported, so they are printed bounded and printable in the
// run's retained output alone, which the remedy points at.
func identityRefusal(frozen Request, output string, standing machine.Standing, continuation string) error {
	identity := string(api.Machine) + "/" + frozen.Identity.Object
	correct := substrate.MachineControllerRemedy(frozen.Arm, identity)
	exit, remediation := machine.NextStepForTarget(standing, machine.OwnershipState{Verb: machine.VerbApply, State: machine.BlockDone},
		string(frozen.Identity.Context), identity, correct)
	if continuation != "" {
		exit, remediation = diagnostics.Exit{Kind: diagnostics.ExitRepeat}, "repeat "+continuation
	}
	if output != "" {
		remediation += ", and " + output + " for both identities"
	}
	refused := powerIdentityChanged.FailWith("the management controller at "+frozen.Controller.Endpoint+
		" answers as another system than the identity the apply this context holds proved, so no power request was sent",
		remediation, []diagnostics.Exit{exit}).(*diagnostics.Failure)
	refused.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: frozen.Identity.Object}
	return refused
}

// pinValues carries a proved identity to the adapter encoded, under the keys a
// power run reads for its one machine.
func pinValues(pin machine.HardwareIdentity) map[string]string {
	return pin.PinValues("")
}

// ContentDigest binds a power request to this implementation.
func ContentDigest() string {
	return reconciliation.ContentDigestOf(
		"bootwright.machine.power-v1", Implementation, RequestVersion, Operation, Variable,
	)
}
