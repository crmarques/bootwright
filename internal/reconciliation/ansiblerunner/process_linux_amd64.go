//go:build linux && amd64

package ansiblerunner

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets"
)

const (
	// invocationTimeout bounds a run whose request states no deadline of its
	// own: every block but the ones whose requests freeze the waits they
	// perform, which derive a deadline from those budgets instead.
	invocationTimeout = 2 * time.Hour
	resultDrain       = 5 * time.Second
	maxVariableBytes  = 4 << 20
)

// Runner performs one authorized lifecycle operation through the fixed entrypoint
// inside the controller's private Ansible runtime.
type Runner struct {
	jobParent     string
	scratchParent string
	stagingParent string
	statfs        func(string, *syscall.Statfs_t) error
	// owner is the only identity whose run directories a sweep considers:
	// root, which every lifecycle adapter runs as.
	owner uint32
	// treeEntries bounds the entries a sweep reads from one run directory
	// tree; zero is maxRunTreeEntries.
	treeEntries int
	command     func(string, ...string) *exec.Cmd
	drain       time.Duration
	playbooks   map[string]string
	readOnly    map[string]bool
	invocation  *invocationScope
	stager      prerequisites.AutomationStager

	adapter func(block, operation string, arguments []string) *exec.Cmd
}

// New binds the entrypoints composition authorizes, keyed by implementation
// identity and operation, and their automation stager; anything else refuses.
func New(playbooks map[string]string, stager prerequisites.AutomationStager) Runner {
	// The job holds bound material and must not survive a reboot, so it lives
	// on the runtime filesystem; the scratch is the adapters' TMPDIR.
	return Runner{jobParent: "/run", scratchParent: scratchParent, stagingParent: stagingParent, owner: 0, command: exec.Command, playbooks: maps.Clone(playbooks), stager: stager}
}

func checkRequest(request lifecycle.RunRequest) (string, error) {
	if request.Grace < 0 || request.Grace > 0 && request.Deadline <= 0 || request.Grace >= runDeadline(request.Deadline) {
		return "", runnerRequestInvalid.Fail("the adapter run's stop grace is not within its deadline", "")
	}
	if err := checkOutputs(request); err != nil {
		return "", err
	}
	if err := checkMaterials(request); err != nil {
		return "", err
	}
	if place := request.Placement; place.Privilege != "" {
		key := slices.ContainsFunc(request.Materials, func(file lifecycle.MaterialFile) bool {
			return file.Name == "id" && file.Secret == place.PrivateKeyRef && file.Part == secrets.PrivateKeyPart
		})
		if !place.PinnedSSH() || !key {
			return "", runnerRequestInvalid.Fail("the lifecycle placement's login, privilege, and key binding disagree", "plan the operation again")
		}
	}
	pinned, err := checkHostKey(request)
	if err != nil {
		return "", err
	}
	return pinned, checkIdentity(request)
}

func (r Runner) Run(ctx context.Context, request lifecycle.RunRequest) (result lifecycle.RunResult, err error) {
	launched := false
	if adapter := r.adapter; adapter != nil {
		r.command = func(_ string, arguments ...string) *exec.Cmd {
			return adapter(request.Block, request.Operation, arguments)
		}
	}
	defer func() {
		if err != nil && !launched {
			result.NotStarted = true
		}
	}()
	if err := r.checkReadOnly(request); err != nil {
		return lifecycle.RunResult{}, err
	}
	playbook, ok := r.playbookFor(request)
	if !ok {
		return lifecycle.RunResult{}, runnerRequestInvalid.Fail("the lifecycle adapter operation is not recognized", "")
	}
	if r.command == nil || r.stager == nil || !filepath.IsAbs(request.Launch.Program) || !filepath.IsAbs(request.Launch.Shim) {
		return lifecycle.RunResult{}, runnerBoundaryUnavailable.Fail("the authorized adapter execution boundary is unavailable", setupRemediation)
	}
	if err := ctx.Err(); err != nil {
		return lifecycle.RunResult{}, err
	}
	pinned, err := checkRequest(request)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	r.invocation, _ = ctx.Value(invocationKey{}).(*invocationScope)
	var automation stagedAutomation
	if !request.Admission {
		automation, err = r.stage(ctx)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		defer automation.release()
	}
	job, lock, holder, err := r.claimRun(request)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	// Operation-scoped material never outlives the adapter processes that
	// hold the job lock.
	scratch := ""
	defer func() { r.release(job, scratch, lock, holder) }()
	if request.Admission {
		if automation, err = r.admissionAutomation(ctx, job, &request); err != nil {
			return lifecycle.RunResult{}, err
		}
		defer automation.release()
	}
	scratch, err = os.MkdirTemp(r.scratchParent, scratchPrefix+strings.TrimPrefix(filepath.Base(job), jobPrefix)+"-")
	if err != nil {
		return lifecycle.RunResult{}, runnerStorage.Fail("private adapter staging storage is unavailable", "")
	}
	paths, err := r.materialize(job, request, pinned)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	if err := writeSSHConfig(job, request, paths); err != nil {
		return lifecycle.RunResult{}, err
	}
	if err := writeRunInputs(job, scratch, request, paths); err != nil {
		return lifecycle.RunResult{}, err
	}
	if request.Placement.Sudo() {
		if err := r.proveSudo(ctx, job, scratch, lock, automation, request); err != nil {
			return lifecycle.RunResult{}, err
		}
	}
	launched = true
	result, err = r.execute(ctx, job, scratch, lock, automation, playbook, request)
	if err != nil || len(request.Outputs) == 0 {
		return result, err
	}
	// What a completed run left is read before the deferred release removes
	// the job, and with it every output.
	produced, err := r.readOutputs(job, request.Outputs, request.OutputRemediation)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	result.Produced = produced
	return result, nil
}

func writeRunInputs(job, scratch string, request lifecycle.RunRequest, paths map[string]string) error {
	values, err := variables(request, paths)
	if err != nil {
		return err
	}
	values["bootwright_run_scratch"] = scratch
	outputs, err := prepareOutputs(job, request)
	if err != nil {
		return err
	}
	if outputs != nil {
		values[request.Variable+"_output"] = outputs
	}
	if request.Placement.Sudo() {
		values["bootwright_machine_privilege_request"] = map[string]any{"version": "machine-privilege-v1"}
	}
	hosts, err := phaseInventory(request, paths)
	if err != nil {
		return err
	}
	if err := writeJSON(job, inventoryName, hosts); err != nil {
		return err
	}
	return writeVariables(job, values)
}

func (r Runner) proveSudo(ctx context.Context, job, scratch string, lock *os.File, automation stagedAutomation, request lifecycle.RunRequest) error {
	proof := lifecycle.RunRequest{Deadline: 30 * time.Second, Launch: request.Launch, ReadOnly: true, Parallelism: 1}
	result, err := r.execute(ctx, job, scratch, lock, automation, "machine/privilege_observe.yml", proof)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var evidence struct {
		UID *int `json:"uid"`
	}
	if err == nil && result.Outcome == reconciliation.OutcomeUnchanged &&
		json.Unmarshal(result.Evidence, &evidence) == nil && evidence.UID != nil && *evidence.UID == 0 {
		return nil
	}
	return runnerPrivilegeUnproved.Fail("Machine/"+request.Placement.Machine+" did not prove noninteractive root sudo as "+request.Placement.User,
		"check the SSH pin, key and account, and allow noninteractive sudo to root for the lifecycle role, then repeat the operation")
}

// The entries the runner writes into a job beside its lock, its record and its
// outputs directory, and the longest name one Linux path segment takes.
const (
	inventoryName   = "inventory.json"
	requestName     = "request.json"
	localTemp       = "local"
	sshConfigName   = "ssh_config"
	maxMaterialName = 255
	// cryptoPolicyConfig is the host crypto-policy backend the SSH arm's
	// generated client configuration includes, and the only one it reads.
	cryptoPolicyConfig = "/etc/crypto-policies/back-ends/openssh.config"
)

// jobEntries are every name the runner itself gives an entry of a job. A
// material file is written into the job too, so it may take none of them.
var jobEntries = []string{lockName, holderName, recordName, outputsDirectory, inventoryName, requestName, localTemp, legacyRemoteTemp, sshConfigName}

// checkMaterials refuses a material list before anything is written: each file
// is written once and its value cleared, so a name listed twice would be
// rewritten with the cleared bytes, and a variable bound twice would name only
// one of its files. A file is written at its name joined to the job, so the
// name must be one safe segment the runner does not write itself; and the
// adapter finds the files' paths and the material values in one variable map,
// where a value named as a file's variable would replace that file's path.
func checkMaterials(request lifecycle.RunRequest) error {
	names := make(map[string]bool, len(request.Materials))
	bound := make(map[string]bool, len(request.Materials))
	for _, file := range request.Materials {
		if !materialName(file.Name) {
			return runnerRequestInvalid.Fail("a material file is named by an unsafe name, or by one the runner's job already uses", "")
		}
		if names[file.Name] || bound[file.Variable] {
			return runnerRequestInvalid.Fail("a material file is named twice, or two material files bind one variable", "")
		}
		names[file.Name], bound[file.Variable] = true, true
	}
	for name, value := range request.MaterialValues {
		if bound[name] {
			return runnerRequestInvalid.Fail("a material value is named as a material file's variable", "")
		}
		if confidentialValue(request.Material, value) {
			return runnerRequestInvalid.Fail("material value "+name+" carries bound secret material, whole or within it, which reaches an adapter only as a lent file", "")
		}
	}
	if len(request.PublicFiles) > 128 || len(request.PublicFiles) != 0 && request.ReadOnly {
		return runnerRequestInvalid.Fail("a read-only or oversized adapter invocation cannot carry public file inputs", "")
	}
	for name, path := range request.PublicFiles {
		if !materialName(name) || !filepath.IsAbs(path) || filepath.Clean(path) != path || confidentialValue(request.Material, path) {
			return runnerRequestInvalid.Fail("the adapter names an invalid public file input", "")
		}
	}
	return nil
}

func confidentialValue(lent map[string]secrets.Material, value string) bool {
	for _, material := range lent {
		for _, part := range []secrets.Part{secrets.ValuePart, secrets.PasswordPart, secrets.PrivateKeyPart} {
			bytes, ok := material.Part(part)
			equal := ok && len(bytes) != 0 && strings.Contains(value, string(bytes))
			clear(bytes)
			if equal {
				return true
			}
		}
	}
	return false
}

// materialName admits one segment of lowercase letters, digits, dots,
// underscores and hyphens that does not begin with a dot: never a separator, a
// dot segment or a hidden name, and never a name in jobEntries.
func materialName(name string) bool {
	if name == "" || len(name) > maxMaterialName || name[0] == '.' || slices.Contains(jobEntries, name) {
		return false
	}
	for _, c := range []byte(name) {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (r Runner) materialize(job string, request lifecycle.RunRequest, pinned string) (map[string]string, error) {
	contents := map[string][]byte{}
	defer clearMaterial(contents)
	if err := materialBytes(request, contents); err != nil {
		return nil, err
	}
	if pinned != "" {
		clear(contents["known_hosts"])
		contents["known_hosts"] = []byte(pinned)
	}
	paths := map[string]string{}
	for _, file := range request.Materials {
		value, ok := contents[file.Name]
		if !ok {
			continue
		}
		target := filepath.Join(job, file.Name)
		// Every bound part is private to this invocation and to root alone.
		if err := os.WriteFile(target, value, 0600); err != nil {
			for _, written := range paths {
				_ = os.Remove(written)
			}
			_ = os.Remove(target)
			return nil, runnerMaterialUnprepared.Fail("bound Secret material could not be prepared for the adapter", lifecycle.ReopenBindings(request.Context, request.Repeat))
		}
		clear(value)
		paths[file.Name] = target
	}
	return paths, nil
}

// writeSSHConfig gives the SSH arm a client configuration of its own, so ssh
// reads neither the system nor a personal configuration and keeps only the
// host crypto policy. A local placement runs no ssh and gets none.
func writeSSHConfig(job string, request lifecycle.RunRequest, paths map[string]string) error {
	if request.Placement.Local() {
		return nil
	}
	target := filepath.Join(job, sshConfigName)
	if err := os.WriteFile(target, []byte("Include "+cryptoPolicyConfig+"\n"), 0600); err != nil {
		return runnerStorage.Fail("the frozen adapter invocation could not be materialized", "")
	}
	paths[sshConfigName] = target
	return nil
}

func writeJSON(job, name string, value any) error {
	encoded, err := json.Marshal(value)
	return writeEncoded(job, name, encoded, err)
}

// writeVariables writes the adapter's variables with every string marked as
// data, because ansible-core reads an --extra-vars file as trusted templates.
func writeVariables(job string, values map[string]any) error {
	encoded, err := ansible.ExtraVariables(values)
	return writeEncoded(job, requestName, encoded, err)
}

func writeEncoded(job, name string, encoded []byte, err error) error {
	if err != nil || len(encoded) > maxVariableBytes {
		return runnerStorage.Fail("the frozen adapter invocation could not be materialized", "")
	}
	if err := os.WriteFile(filepath.Join(job, name), encoded, 0600); err != nil {
		return runnerStorage.Fail("the frozen adapter invocation could not be materialized", "")
	}
	return nil
}

func (r Runner) execute(ctx context.Context, job, scratch string, lock *os.File, automation stagedAutomation, playbook string, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	ctx, cancel := context.WithTimeout(ctx, signalDeadline(request))
	defer cancel()
	grace := r.drain
	if grace <= 0 {
		grace = resultDrain
	}
	judge := &lifecycleJudge{request: request, grace: grace, deadline: runDeadline(request.Deadline)}
	// The adapter inherits the job and automation locks, and so does every
	// process its supervisor forks: the ansible-playbook child and each worker.
	// Its own streams are retained as they are produced, so a run that
	// completes is as readable afterwards as one that failed, and it dies with
	// this invocation: its supervisor ends the whole tree it owns on the
	// parent-death signal: no local process outlives cancellation (specs/security.md, Process boundary).
	output := request.Output
	redacted := newRedactor(output, request.Material)
	if redacted != nil {
		output = redacted
	}
	ending := adapterprotocol.Run(ctx, adapterprotocol.Invocation{
		Program: request.Launch.Program, Arguments: request.Launch.Arguments, Environment: request.Launch.Environment,
		Automation: automation.path, AutomationLock: automation.lock, Playbook: playbook,
		Inventory: filepath.Join(job, inventoryName), Variables: filepath.Join(job, requestName),
		LocalTemp: filepath.Join(job, localTemp), RemoteTemp: adapterprotocol.RemoteTempFor(remoteAccount(request.Placement)), Scratch: scratch,
		Forks: request.Parallelism, Check: request.Operation == lifecycle.ObserveOperation,
		Lifecycle: true, Grace: request.Grace, Lock: lock, Output: output, StopOnBreach: true,
		Admission: adapterprotocol.Lifecycle, Command: r.command,
	}, judge)
	if redacted != nil {
		_ = redacted.Close()
		if redacted.reported != "" {
			reportRedaction(context.WithoutCancel(ctx), request, redacted.reported)
		}
	}
	return judge.result(ctx, ending)
}

func reportRedaction(ctx context.Context, request lifecycle.RunRequest, message string) {
	if !request.Unrecorded && request.Warn != nil {
		request.Warn(ctx, []operationstore.Warning{{Code: lifecycle.OutputRedactedWarning, Message: message}})
	} else if request.Log != nil {
		_ = request.Log(ctx, operationstore.LogRecord{Event: lifecycle.OutputRedactedWarning, Block: request.Block, Detail: message})
	}
}

func signalDeadline(request lifecycle.RunRequest) time.Duration {
	if request.Deadline <= 0 {
		return invocationTimeout
	}
	return request.Deadline - request.Grace
}

// runDeadline is how long one run may take: the deadline its request states,
// which the capability derived from the waits that request froze.
func runDeadline(requested time.Duration) time.Duration {
	if requested <= 0 {
		return invocationTimeout
	}
	return requested
}

// lifecycleJudge is the lifecycle runner's reading of the protocol: what the
// adapter reported so far.
type lifecycleJudge struct {
	request   lifecycle.RunRequest
	grace     time.Duration
	deadline  time.Duration
	stop      *adapterprotocol.Stop
	step      string
	loaded    bool
	prepared  bool
	completed bool
	now       func() time.Time
	meters    map[string]*lifecycle.ByteMeter
}

func (j *lifecycleJudge) groupDetail(record adapterprotocol.Record, bytes lifecycle.ByteProgress) (string, bool) {
	group, status := record.Group, record.Status
	if bytes.Note != "" {
		return status + " " + bytes.Note, true
	}
	if record.Progress == nil {
		return status, true
	}
	if !bytes.Known() {
		return status, false
	}
	if j.meters == nil {
		j.meters = map[string]*lifecycle.ByteMeter{}
	}
	meter := j.meters[group]
	if meter == nil {
		meter = &lifecycle.ByteMeter{}
		j.meters[group] = meter
	}
	now := time.Now
	if j.now != nil {
		now = j.now
	}
	text, due := meter.Observe(now(), bytes)
	return status + " " + text, due
}

// Judge judges one record and applies what a valid one reports. A record read
// after the failed exit is judged as if it had been read first, but reports
// nothing. A valid one leaves that failure, except the named refusal, which
// replaces it.
func (j *lifecycleJudge) Judge(ctx context.Context, record adapterprotocol.Record, moment adapterprotocol.Moment) adapterprotocol.Verdict {
	valid := !j.completed && moment.Open
	verdict := adapterprotocol.Verdict{}
	switch record.Phase {
	case "loaded":
		valid = valid && !j.loaded
		j.loaded = valid
		verdict.Acknowledge = true
	case "group":
		return adapterprotocol.Verdict{Valid: j.judgeGroup(ctx, record, moment, valid)}
	case "prepared":
		valid = valid && j.loaded && !j.prepared && j.request.Prepare != nil && !j.request.ReadOnly
		if valid && !moment.Exited {
			verdict.Failure = j.unprepared(j.request.Prepare(ctx, record.Preparation))
		}
		j.prepared = j.prepared || valid
		verdict.Acknowledge = valid && verdict.Failure == nil
	case "completed":
		valid = valid && (len(record.Projection) == 0 ||
			j.request.Projecting && j.request.ReadOnly && j.request.Unrecorded && j.request.Operation == lifecycle.ObserveOperation)
		valid = valid && j.loaded && (j.prepared || !j.request.PrepareRequired || record.Outcome != string(reconciliation.OutcomeChanged))
		j.completed = j.completed || valid
	case "stopped":
		valid = j.keep(record.Stop, moment)
	case "refused":
		// The adapter names a refusal its caller remedies by name, then fails.
		// The caller's own failure for it replaces the adapter's.
		valid = valid && j.loaded
		if valid {
			verdict.Failure = adapterRefusal(j.request, record)
			valid = verdict.Failure != nil
		}
	default:
		valid = false
	}
	verdict.Valid = valid
	return verdict
}

func (j *lifecycleJudge) judgeGroup(ctx context.Context, record adapterprotocol.Record, moment adapterprotocol.Moment, valid bool) bool {
	valid = valid && j.loaded && (len(j.request.Groups) == 0 || slices.Contains(j.request.Groups, record.Group))
	bytes := lifecycle.ByteProgress{}
	if record.Progress != nil {
		bytes = lifecycle.ByteProgress{Completed: record.Progress.Completed, Total: record.Progress.Total}
	}
	if valid && record.Detail != "" {
		switch {
		case j.request.GroupToolProgress != nil:
			note, known := j.request.GroupToolProgress(record.Group, record.Detail)
			if known && !moment.Exited && j.request.Log != nil {
				_ = j.request.Log(ctx, operationstore.LogRecord{Event: "tool-progress", Group: record.Group, Detail: note})
			}
			return true
		case j.request.GroupLog != nil:
			bytes.ToolLog, valid = j.request.GroupLog(record.Group, record.Detail)
		case j.request.GroupNote != nil:
			bytes.Note, valid = j.request.GroupNote(record.Group, record.Detail)
		default:
			valid = false
		}
	}
	reported := valid && !moment.Exited
	if reported {
		j.track(record.Group, record.Status)
	}
	if reported && j.request.Progress != nil {
		j.request.Progress(ctx, record.Group, record.Status, bytes)
	}
	// A record the log could not keep is the engine's log fault: its
	// callback latches it and cancels this run, which then ends.
	if reported && j.request.Log != nil {
		if bytes.ToolLog != "" {
			_ = j.request.Log(ctx, operationstore.LogRecord{Event: "tool-log", Group: record.Group, Detail: bytes.ToolLog})
		} else if detail, logged := j.groupDetail(record, bytes); logged {
			_ = j.request.Log(ctx, operationstore.LogRecord{Event: "group", Group: record.Group, Detail: detail})
		}
	}
	return valid
}

func (j *lifecycleJudge) unprepared(err error) error {
	if err == nil || len(diagnostics.Of(err)) != 0 {
		return err
	}
	return runnerPreparationUnrecorded.Fail("the attempt's preparation could not be recorded", j.request.OutputRemediation)
}

func adapterRefusal(request lifecycle.RunRequest, record adapterprotocol.Record) error {
	named := request.Refusals[record.Reason]
	fault, classed := strings.CutPrefix(record.Detail, "fault:")
	transport := slices.Contains(request.TransportRefusals, record.Reason)
	if !classed && record.Reason != lifecycle.RefusalAdapterTransport {
		if named == nil || transport && record.Detail != "" || record.NativeError != nil && !request.NativeErrors {
			return nil
		}
		return refusalNative(refusalDetail(named, record.Detail), record.NativeError)
	}
	if !classed || !transport ||
		record.NativeError != nil && (!request.NativeErrors || record.Reason == lifecycle.RefusalAdapterTransport) {
		return nil
	}
	for _, stop := range transportStops {
		if string(stop.Fault) != fault {
			continue
		}
		classified := stop.Fail(stop.Meaning, "")
		if record.Reason == lifecycle.RefusalAdapterTransport {
			return classified
		}
		if diagnostics.ConfinementOf(named) != diagnostics.ConfinementNone || diagnostics.OnlyRetryBoundaries(named) {
			return nil
		}
		named = refusalNative(named, record.NativeError)
		found := diagnostics.Of(named)
		if len(found) == 0 {
			return nil
		}
		// Transport detail keeps the named proof refusal's certainty and error signals.
		return keepSignals(named, &diagnostics.Failure{
			Diagnostics: append(found, diagnostics.Of(classified)...), Usage: diagnostics.IsUsage(named),
		})
	}
	return nil
}

type completedRefusal interface{ WithDetail(detail string) error }

func refusalDetail(named error, detail string) error {
	if completed, ok := named.(completedRefusal); ok {
		return completed.WithDetail(detail)
	}
	found := diagnostics.Of(named)
	if detail == "" || len(found) == 0 {
		return named
	}
	found[0].Message += " (adapter detail: " + detail + ")"
	return keepSignals(named, &diagnostics.Failure{Diagnostics: found, Usage: diagnostics.IsUsage(named)})
}

func refusalNative(named error, native *adapterprotocol.NativeError) error {
	found := diagnostics.Of(named)
	if native == nil || len(found) == 0 {
		return named
	}
	found[0].Message += " (selected " + native.Coordinate.Render() + ": " + native.Cause.Render() + ")"
	return keepSignals(named, &diagnostics.Failure{Diagnostics: found, Usage: diagnostics.IsUsage(named)})
}

func keepSignals(named error, rewritten *diagnostics.Failure) error {
	if original, plain := named.(*diagnostics.Failure); plain {
		rewritten.Confinement = original.Confinement
		rewritten.RetryBoundary = original.RetryBoundary
		return rewritten
	}
	return errors.Join(rewritten, named)
}

func warnings(reported []adapterprotocol.Warning) []operationstore.Warning {
	recorded := make([]operationstore.Warning, 0, len(reported))
	for _, warning := range reported {
		entry := operationstore.Warning{Code: warning.Code, Message: warning.Message}
		if warning.Object != nil {
			entry.Object = &operationstore.WarningObject{Kind: warning.Object.Kind, Name: warning.Object.Name}
		}
		recorded = append(recorded, entry)
	}
	return recorded
}

func (j *lifecycleJudge) Spare() bool { return false }

// Acknowledged records nothing: a lifecycle acknowledgement authorizes no
// effect the runner tracks.
func (j *lifecycleJudge) Acknowledged(adapterprotocol.Record) {}

func (j *lifecycleJudge) Drain(bool) time.Duration { return j.grace }

func (j *lifecycleJudge) result(ctx context.Context, ending adapterprotocol.Ending) (lifecycle.RunResult, error) {
	remediation := j.request.OutputRemediation
	switch ending.Kind {
	case adapterprotocol.Completed:
		if j.request.Warn != nil && len(ending.Warnings) != 0 {
			j.request.Warn(ctx, warnings(ending.Warnings))
		}
		return lifecycle.RunResult{
			Outcome: reconciliation.Outcome(ending.Outcome), Evidence: slices.Clone(ending.Evidence),
			Projected: slices.Clone(ending.Projection),
		}, nil
	case adapterprotocol.Canceled:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return lifecycle.RunResult{}, j.expired()
		}
		return lifecycle.RunResult{}, ctx.Err()
	case adapterprotocol.Unended:
		return lifecycle.RunResult{}, runnerStopUnproved.Fail("the adapter run of block "+j.request.Block+" was stopped, but its supervisor did not prove that every process it started ended"+j.during()+", so an effect may still run", "")
	case adapterprotocol.Named:
		return lifecycle.RunResult{}, ending.Failure
	case adapterprotocol.ResultChannel:
		return lifecycle.RunResult{}, runnerResultChannel.Fail("the adapter result channel could not be opened", "")
	case adapterprotocol.AuthorizationChannel:
		return lifecycle.RunResult{}, runnerAuthorizationChannel.Fail("the adapter authorization channel could not be opened", "")
	case adapterprotocol.NotStarted:
		return lifecycle.RunResult{}, runnerNotStarted.Fail("the qualified adapter process could not start", "")
	case adapterprotocol.Retained:
		return lifecycle.RunResult{}, runnerChannelRetained.Fail("adapter descendants retained the result channel after completion", remediation)
	case adapterprotocol.RetainedOutput:
		return lifecycle.RunResult{}, runnerOutputRetained.Fail("adapter descendants retained the adapter's output after it exited", remediation)
	case adapterprotocol.FailedExit:
		return lifecycle.RunResult{}, j.failedExit(ending, remediation)
	case adapterprotocol.Incomplete:
		return lifecycle.RunResult{}, runnerResultIncomplete.Fail("the adapter structured result was incomplete"+reasonDetail(ending.Reason), remediation)
	case adapterprotocol.Invalid:
		return lifecycle.RunResult{}, runnerProtocolInvalid.Fail("the adapter capability protocol was invalid"+reasonDetail(ending.Reason), remediation)
	case adapterprotocol.Uncertain:
		return lifecycle.RunResult{}, runnerAuthorizationUncertain.Fail("adapter authorization delivery was uncertain", remediation)
	}
	return lifecycle.RunResult{}, runnerNoResult.Fail("the adapter operation has no complete result", remediation)
}

func (j *lifecycleJudge) failedExit(ending adapterprotocol.Ending, remediation string) error {
	if !j.loaded && j.stop == nil {
		return runnerExitedBeforeLoad.Fail("the adapter exited before it loaded its request"+exitDetail(ending.Exit)+", so it performed no effect", remediation)
	}
	if j.loaded && j.stop != nil && j.stop.Kind == "unreachable" {
		return runnerHostLost.Fail("the adapter operation did not complete"+exitDetail(ending.Exit)+j.stopped()+j.during()+
			", so an effect may still run there", remediation)
	}
	stop := runnerExited
	if j.stop != nil {
		stop = runnerTaskFailed
		if j.stop.Kind == "unreachable" {
			stop = runnerHostUnreachable
		}
	}
	return stop.Fail("the adapter operation did not complete"+exitDetail(ending.Exit)+j.stopped()+j.during(), remediation)
}

func (j *lifecycleJudge) track(group, status string) {
	switch {
	case status == "running" && stepName.MatchString(group):
		j.step = group
	case group == j.step:
		j.step = ""
	}
}

func (j *lifecycleJudge) during() string {
	if j.step == "" {
		return ""
	}
	return ", during step " + j.step
}

var stepName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63}$`)

func reasonDetail(reason string) string {
	if reason == "" {
		return ""
	}
	return ": " + reason
}

func exitDetail(exit string) string {
	if exit == "" {
		return ""
	}
	return " (" + exit + ")"
}

// keep holds the first stopped record read before completed; any other is ignored.
func (j *lifecycleJudge) keep(stop *adapterprotocol.Stop, moment adapterprotocol.Moment) bool {
	if moment.Open && !j.completed && j.stop == nil {
		j.stop = stop
	}
	return true
}

// stopped names the task whose failure ended the run, when the collection's
// callback recorded one.
func (j *lifecycleJudge) stopped() string {
	stop := j.stop
	if stop == nil {
		return ""
	}
	task := "task " + strconv.Quote(stop.Task)
	if stop.Role != "" {
		task += " of role " + stop.Role
	}
	if stop.Kind == "unreachable" {
		return ": host " + stop.Host + " did not answer " + task
	}
	return ": " + task + " failed on host " + stop.Host
}

// expired is the cause of a run its own deadline ended: the effect may have
// run part way, so its outcome is unknown and the repeat observes it first.
func (j *lifecycleJudge) expired() error {
	remedy := "read the block's output for the step that did not end, then repeat the operation, which observes the effect before anything else"
	if j.request.Repeat != "" {
		remedy = "read the block's output for the step that did not end, then run " + j.request.Repeat + ", which observes the effect before anything else"
	}
	return runnerDeadline.Fail("the adapter run of block "+j.request.Block+" reached its deadline of "+j.deadline.Round(time.Millisecond).String()+" before it ended"+j.during()+", so its effect is unproved", remedy)
}

// stagedAutomation is one run's extracted automation and the lock on it.
type stagedAutomation struct {
	path    string
	lock    *os.File
	release func()
}

// stage extracts the automation once per invocation, verified by the stager
// and against this executable's digest; a run outside one stages its own.
func (r Runner) stage(ctx context.Context) (stagedAutomation, error) {
	if r.invocation == nil {
		return r.extract(ctx)
	}
	r.invocation.mu.Lock()
	defer r.invocation.mu.Unlock()
	if !r.invocation.active {
		return stagedAutomation{}, runnerInvocationEnded.Fail("the lifecycle adapter invocation has ended", "")
	}
	if r.invocation.automation == nil {
		staged, err := r.extract(ctx)
		if err != nil {
			return stagedAutomation{}, err
		}
		r.invocation.automation = &staged
	}
	shared := *r.invocation.automation
	shared.release = func() {}
	return shared, nil
}

func (r Runner) extract(ctx context.Context) (stagedAutomation, error) {
	return verifiedAutomation(r.stager.Stage(ctx))
}

func verifiedAutomation(staged prerequisites.StagedAutomation, err error) (stagedAutomation, error) {
	if err != nil {
		return stagedAutomation{}, err
	}
	lock, held := staged.Lock.(*os.File)
	if !held || lock == nil || staged.Digest != ansible.Digest() || !filepath.IsAbs(staged.Path) {
		if staged.Release != nil {
			staged.Release()
		}
		return stagedAutomation{}, runnerAutomationMismatch.Fail("the staged automation does not match this executable's automation", "rerun the command")
	}
	return stagedAutomation{path: staged.Path, lock: lock, release: staged.Release}, nil
}

func remoteAccount(placement machineref.Placement) string {
	if placement.Local() {
		return ""
	}
	return placement.User
}
