package agentinstall

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// InstallCapability boots one cluster's nodes from the image its media block
// published and watches that cluster install. It owns what completion, replay
// and absence mean for the installation and nothing else: the image belongs to
// the media block, and each node's hardware to its own Machine block.
type InstallCapability struct {
	runner       Runner
	identities   Identities
	access       HostAccess
	hashPassword func([]byte) ([]byte, error)
	preflight    agentRootProof
}

func NewInstall(runner Runner) InstallCapability { return InstallCapability{runner: runner} }

// WithIdentities returns a copy that reads each physical node's pin through
// identities, which composition binds to the pin's own owner.
func (c InstallCapability) WithIdentities(identities Identities) InstallCapability {
	c.identities = identities
	return c
}

func (c InstallCapability) WithHostAccess(access HostAccess) InstallCapability {
	c.access = access
	return c
}

type agentRootProof func(lifecycle.Execution, string, string, string, []string, diskselection.DiskIdentity) (int64, int64, error)

func (c InstallCapability) WithLinuxPreflight(prove agentRootProof) InstallCapability {
	c.preflight = prove
	return c
}

const installVariablePrefix = "bootwright_cluster_install"

// Plan derives one block per selected cluster, waiting on that cluster's own
// media block. It reads no host, endpoint or Secret material.
func (c InstallCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, openshiftPlanStateMissing.Fail("lifecycle planning requires compiled desired state", "")
	}
	_, requests, requirements, err := plannedRequests(input)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := InstallContentDigest()
	for index, request := range requests {
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		definition := reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    installDescription(input.Verb, request),
			Stage:          reconciliation.StageClusters,
			Exclusive:      controllerMediaKeys(request),
			Requires:       append(installRequires(requirements[index]), reconciliation.ObjectRef{Kind: Kind, Object: request.Identity.Cluster, Family: MediaFamily}),
			Impacts:        installImpacts(input.Verb, request),
			Groups:         installGroups(input.Verb, request),
			Kind:           Kind,
			Object:         request.Identity.Cluster,
			Family:         InstallFamily,
			Implementation: InstallImplementation,
			ContentDigest:  digest,
			Request:        canonical,
		}
		// A node the substrate created holds nothing until this installs
		// something, and its disks are acknowledged when that substrate
		// destroys them. A physical node already holds whatever it holds, and
		// this installation is the moment that content is lost.
		if request.Physical() && input.Verb == reconciliation.Apply {
			definition.Consumes = []string{reconciliation.AuthorizationDataLoss}
		}
		plan.Definitions = append(plan.Definitions, definition)
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
		if keys := controllerMediaKeys(request); len(keys) > 0 {
			plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{
				Context: input.Context.Name, Kind: "cluster-install", Service: request.Identity.Cluster, ObjectKind: Kind, Keys: keys,
			})
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

// installRequires names the API objects this block waits for. Every node must
// be realized before it is booted, and the resolvers the nodes use must answer
// while they install.
func installRequires(needs Requirements) []reconciliation.ObjectRef {
	var references []reconciliation.ObjectRef
	for _, name := range needs.Machines {
		references = append(references, reconciliation.ObjectRef{Kind: "Machine", Object: name, Family: reconciliation.EveryBlock})
	}
	references = append(references, eraseRequires(needs)...)
	for _, name := range needs.DNSServers {
		references = append(references, reconciliation.ObjectRef{Kind: "DNSServer", Object: name, Family: infrastructureservices.ManagedServiceFamily})
	}
	for _, name := range needs.NTPServers {
		references = append(references, reconciliation.ObjectRef{Kind: "NTPServer", Object: name, Family: infrastructureservices.ManagedServiceFamily})
	}
	for _, name := range needs.Proxies {
		references = append(references, reconciliation.ObjectRef{Kind: "Proxy", Object: name, Family: infrastructureservices.ManagedServiceFamily})
	}
	return references
}

func eraseRequires(needs Requirements) []reconciliation.ObjectRef {
	var references []reconciliation.ObjectRef
	for _, name := range needs.ErasingMachines {
		references = append(references, reconciliation.ObjectRef{Kind: "Machine", Object: name, Family: reconciliation.PhysicalEraseFamily})
	}
	return references
}

func installDescription(verb reconciliation.Verb, request InstallRequest) string {
	if verb == reconciliation.Destroy {
		return "release the boot media of " + request.Identity.Cluster
	}
	return "install the cluster " + request.Identity.Cluster
}

func installImpacts(verb reconciliation.Verb, request InstallRequest) []string {
	var impacts []string
	for _, node := range request.Nodes {
		if verb == reconciliation.Destroy {
			impacts = append(impacts, "eject-media "+node.Machine)
			continue
		}
		impacts = append(impacts, "install-cluster "+node.Machine, "power-on "+node.Machine)
		if node.Hardware != nil && node.Hardware.RootSelector == linuxPreflightRoot {
			impacts = append(impacts, "install-after-linux-preflight "+node.Machine+" (native installer reopens disk after reboot)")
		}
		if node.Controller.VirtualMedia.EnableVerification {
			impacts = append(impacts, "enable-bmc-media-verification "+node.Machine+" (BMC-wide; retained)")
		}
		if node.Controller.VirtualMedia.Trust == substrate.TrustDisableVerification {
			impacts = append(impacts, "fetch-private-media-without-certificate-verification "+node.Machine)
			if node.Controller.VirtualMedia.RestoreVerification {
				impacts = append(impacts, "restore-bmc-media-verification-after-boot "+node.Machine)
			}
		}
		if node.Firmware.enforced() {
			impacts = append(impacts, "configure-firmware "+node.Machine)
		}
	}
	slices.Sort(impacts)
	return slices.Compact(impacts)
}

func controllerMediaKeys(request InstallRequest) []string {
	var keys []string
	for _, node := range request.Nodes {
		if node.Physical {
			keys = append(keys, infrastructureservices.ControllerMediaReservationKey(node.Controller.Endpoint).String())
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func installGroups(verb reconciliation.Verb, request InstallRequest) []reconciliation.Group {
	machines := request.Machines()
	steps := [][2]string{
		{"verify-resolution", "verify the controller resolves every name this cluster answers at"},
		{"boot-machines", "boot each node from the image its cluster published"},
		{"wait-bootstrap", "wait for the bootstrap control plane to hand over"},
		{"wait-install", "wait for the cluster to finish installing"},
		{"release-media", "eject the media and boot each node from its own disk"},
	}
	if verb == reconciliation.Destroy {
		steps = [][2]string{
			{"release-media", "eject the media every node still presents"},
			{"verify-absence", "verify no node presents this cluster's media"},
		}
	}
	return lifecycle.StepGroups(steps, machines)
}

// Removal reads a frozen installation block as the removal of what it opened:
// the media each node still presents. The installed cluster leaves with those
// nodes' own disks, so removing this block consumes nothing.
func (c InstallCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{
		Description: installDescription(reconciliation.Destroy, request),
		Impacts:     installImpacts(reconciliation.Destroy, request),
		Groups:      installGroups(reconciliation.Destroy, request),
		Effects:     installEffects(request),
		Reads:       true,
	}, nil
}

func installEffects(request InstallRequest) []reconciliation.LocatedEffect {
	cluster := request.Identity.Cluster
	effects := []reconciliation.LocatedEffect{reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationCluster+"/"+cluster, "the installed cluster "+cluster+" on its nodes' disks", reconciliation.RetainedOutlivesContext)}
	if request.Physical() {
		effects = effects[:0]
		for _, node := range request.Nodes {
			root := reconciliation.LocationMachine + "/" + node.Machine + "/" + reconciliation.MachineRoot
			effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectData, root, "the installed cluster "+cluster+" on the disks of "+node.Machine, reconciliation.RetainedOutlivesContext))
		}
	}
	for _, node := range request.Nodes {
		bmc := reconciliation.LocationMachine + "/" + node.Machine + "/" + reconciliation.MachineBMC
		effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectConfiguration, bmc, "the agent installer media attached to "+node.Machine))
		media := node.Controller.VirtualMedia
		effects = append(effects, substrate.KeptMediaTrust(node.Machine, media.Trust, media.EnableVerification, media.RemoveCertificate)...)
		if node.Firmware.enforced() {
			effects = append(effects, substrate.FirmwareSettings(node.Machine))
		}
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
}

// KeptHostsRefusal admits it on kept nodes while its apply recorded no boot,
// recorded before any node is handed the image, or where their roots are blanked.
func (InstallCapability) KeptHostsRefusal(_ reconciliation.Block, records lifecycle.RemovalRecords, fate lifecycle.HostFate) lifecycle.KeptHostAnswer {
	if len(records.Preparations) != 0 && fate == lifecycle.HostsKept {
		return lifecycle.RefusedOnKeptHosts("its installation recorded a boot, so a node may have been handed the image and hold the installed system on its disk")
	}
	return lifecycle.AdmittedOnKeptHosts()
}

func (c InstallCapability) KeptHostsRemoval(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.Removal(ctx, block)
}

const keepsHosts = "hosts"

func kept(block reconciliation.Block) bool {
	return block.Inverse != nil && len(block.Inverse.KeptHosts) != 0
}

func blanks(block reconciliation.Block) bool {
	return block.Inverse != nil && len(block.Inverse.Blanks) != 0
}

// refuseHandedKeptNodes stops a kept removal before the media's removal discards that proof.
func refuseHandedKeptNodes(execution lifecycle.Execution, request InstallRequest, evidence []byte) error {
	handed, err := handedOnKeptNodes(evidence, execution.Block.RequestDigest)
	if err != nil || handed == "" {
		return err
	}
	remedy := "take back the whole context with bootwright destroy --context " + execution.Context
	if !request.Physical() {
		remedy = "take back from the machines stage with bootwright destroy --dry-run --context " + execution.Context + " --from-stage machines, or " + remedy
	}
	return openshiftKeptNodeHanded.Fail("the staged destroy takes back the installation of "+request.Identity.Cluster+" while Machine/"+strings.Join(execution.Block.Inverse.KeptHosts, ", Machine/")+
		" stay, and "+handed+", so the work area proves a node was handed the image and may hold the installed system on its disk", remedy)
}

func (c InstallCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "apply")
}

func (c InstallCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "destroy")
}

// mutate offers the administrator access only from an apply whose evidence
// this run proved complete; a removal declares no output at all.
func (c InstallCapability) mutate(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.Result, error) {
	unknown := lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	var outputs []lifecycle.OutputFile
	if operation == "apply" {
		outputs = kubeconfigOutputs()
	}
	result, err := c.runWithOutputs(ctx, execution, operation, request, outputs, "")
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	if !usable {
		lifecycle.ClearProduced(result.Produced)
		return unknown, openshiftOutcomeUnusable.Fail("the installation adapter reported no usable outcome", "")
	}
	digest := execution.Block.RequestDigest
	switch {
	case operation == "apply":
		err = ValidateInstallPresence(result.Evidence, request, digest)
	case kept(execution.Block):
		if !blanks(execution.Block) {
			err = refuseHandedKeptNodes(execution, request, result.Evidence)
		}
		if err == nil {
			err = ValidateInstallKeptAbsence(result.Evidence, digest)
		}
	default:
		err = ValidateInstallAbsence(result.Evidence, digest)
	}
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		return unknown, err
	}
	produced, err := offered(result.Produced, operation == "apply")
	if err != nil {
		return unknown, err
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence, Produced: produced}, nil
}

func kubeconfigOutputs() []lifecycle.OutputFile {
	return []lifecycle.OutputFile{{Name: KubeconfigOutput, Variable: KubeconfigOutput}, {Name: ConsolePasswordOutput, Variable: ConsolePasswordOutput}}
}

// offered keeps the administrator access when the run proved completion and
// clears everything it discards.
func offered(produced []lifecycle.Produced, proved bool) ([]lifecycle.Produced, error) {
	var kept []lifecycle.Produced
	for _, output := range produced {
		if proved && (output.Name == KubeconfigOutput || output.Name == ConsolePasswordOutput) && !slices.ContainsFunc(kept, func(held lifecycle.Produced) bool { return held.Name == output.Name }) {
			kept = append(kept, output)
			continue
		}
		output.Material.Clear()
	}
	return identified(kept)
}

func identified(kept []lifecycle.Produced) ([]lifecycle.Produced, error) {
	if len(kept) == 0 {
		return nil, nil
	}
	at := slices.IndexFunc(kept, func(output lifecycle.Produced) bool { return output.Name == KubeconfigOutput })
	identity := ""
	if at >= 0 {
		value, _ := kept[at].Material.Part(secrets.ValuePart)
		var err error
		identity, err = kubeconfigIdentity(value)
		clear(value)
		if err != nil {
			lifecycle.ClearProduced(kept)
			return nil, err
		}
	}
	if identity == "" {
		lifecycle.ClearProduced(kept)
		return nil, openshiftKubeconfigUnnamed.Fail("the installation offered its console password without the kubeconfig that names the cluster it opens", "")
	}
	for index := range kept {
		kept[index].Identity = identity
	}
	return kept, nil
}

// Observe is read-only. The cluster this operation installed, answering at the
// declared release with every declared node and no media left inserted, is
// positive completion; nothing running and nothing answering, while no node
// was handed the image, is positive no effect;
// that same cluster answering with the completion not yet true is a
// positive partial realization the next attempt converges.
func (InstallCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	request, err := DecodeInstallRequest(definition.Request)
	return request.Bound(), err
}

func (c InstallCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Apply)
}

// observesRemoval scopes an observation to what a removal takes back: the
// adapter reads the media each node's controller presents, and not the
// cluster, whose physical disks the removal retains.
const observesRemoval = "removal"

// ObserveRemoval reads, for what a removal proves, an observation of the
// media each node presents. The removal ejects whatever each node presents,
// and a completed installation already presents none, so no node presenting
// media is its completion; one of this cluster's own nodes presenting any
// image, this cluster's or another, is a positive partial removal the next
// attempt converges; and a node that cannot be read fails the observation,
// which stays unknown.
func (c InstallCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Destroy)
}

// installEffect reads an installation observation for the verb the block was
// frozen for; a removal has no unremoved form. bootRecorded says the apply's
// records hold a boot of this block, and keeps that its removal keeps the nodes.
func installEffect(verb reconciliation.Verb, evidence []byte, request InstallRequest, digest string, bootRecorded, keeps bool) (reconciliation.EffectState, error) {
	reading := lifecycle.EffectReading{
		Presence:   func(evidence []byte) error { return ValidateInstallPresence(evidence, request, digest) },
		Absence:    func(evidence []byte) error { return ValidateInstallNoEffect(evidence, digest, bootRecorded) },
		Partial:    func(evidence []byte) error { return ValidateInstallPartial(evidence, digest) },
		Unfinished: func(evidence []byte) error { return ValidateInstallReleasePartial(evidence, request, digest) },
	}
	if verb == reconciliation.Destroy {
		reading.Absence = func(evidence []byte) error { return ValidateInstallReleased(evidence, digest) }
	}
	if verb == reconciliation.Destroy && keeps {
		reading.Absence = func(evidence []byte) error { return ValidateInstallKeptReleased(evidence, digest) }
		reading.Unfinished = func(evidence []byte) error { return ValidateInstallKeptReleasePartial(evidence, request, digest) }
	}
	return lifecycle.ReadEffect(reading, verb, evidence)
}

// observe runs the read-only observation operation, scoped to what the verb
// proves, and reads its evidence for the verb the block was frozen for. Only
// the apply's observation inside an operation declares the administrator
// access, and offers it only when it reads the installation complete.
func (c InstallCapability) observe(ctx context.Context, execution lifecycle.Execution, verb reconciliation.Verb) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return unknown, err
	}
	observes, outputs := "", kubeconfigOutputs()
	if verb == reconciliation.Destroy {
		observes, outputs = observesRemoval, nil
	} else if !lifecycle.Recorded(execution) {
		outputs = nil
	}
	result, err := c.runWithOutputs(ctx, execution, "observe", request, outputs, observes)
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		return unknown, err
	}
	if verb == reconciliation.Destroy && kept(execution.Block) && !blanks(execution.Block) {
		if err := refuseHandedKeptNodes(execution, request, result.Evidence); err != nil {
			return unknown, err
		}
	}
	effect, _ := installEffect(verb, result.Evidence, request, execution.Block.RequestDigest, len(execution.ApplyPreparations) != 0, kept(execution.Block))
	produced, err := offered(result.Produced, len(outputs) != 0 && effect == reconciliation.EffectCompleted)
	if err != nil {
		return unknown, err
	}
	observation := lifecycle.Observation{Effect: effect, Evidence: result.Evidence, Produced: produced}
	if verb == reconciliation.Apply && len(result.Produced) == 0 && (effect == reconciliation.EffectPartial || effect == reconciliation.EffectUnknown) {
		detail := installReadDetail(result.Evidence, request, execution.Block.RequestDigest)
		if effect == reconciliation.EffectPartial {
			observation.Shortfall = detail
		} else if detail != "" {
			observation.Unknown = &lifecycle.UnknownCause{
				Kind: lifecycle.UnknownDriftedFrozen, Subject: "the installation of OpenShiftCluster " + execution.Block.Object,
				Host: lifecycle.PlacedOn(request.Placement), Detail: detail,
			}
		}
	}
	return observation, nil
}

// Quiescent is derived rather than probed. This block owns the media each node
// presents and the controller-side state of the installation, which a running
// cluster no longer reads; a node still running is probed by its own Machine
// block in the same removal.
func (InstallCapability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its nodes are probed in this removal"}, nil
}

// Facts names the Machines this installation's nodes run on, so a removal
// can tell whether the cluster leaves with them.
func (InstallCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return lifecycle.Facts{}, err
	}
	machines := request.Machines()
	slices.Sort(machines)
	location := reconciliation.LocationCluster + "/" + request.Identity.Cluster
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Hosts: lifecycle.LinkHosts(lifecycle.NodeOf, slices.Compact(machines)),
		Outputs: []lifecycle.ProducedOutput{{Name: KubeconfigOutput, Location: location}, {Name: ConsolePasswordOutput, Location: location}}}, nil
}

// Unsupported refuses every selected cluster this capability cannot install,
// with its reason and remedy, so the operation refuses before registration.
func (InstallCapability) Unsupported(state *compilation.State) []lifecycle.Refusal {
	if state == nil {
		return nil
	}
	return Refusals(state.Effective())
}

func (c InstallCapability) prepare(ctx context.Context, execution lifecycle.Execution) (InstallRequest, error) {
	if err := ctx.Err(); err != nil {
		return InstallRequest{}, err
	}
	if c.runner == nil {
		return InstallRequest{}, openshiftAdapterUnconfigured.Fail("the installation adapter is not configured", "")
	}
	request, err := DecodeInstallRequest(execution.Block.Request)
	if err != nil {
		return InstallRequest{}, err
	}
	return request, nil
}

const ocExecutable = "oc"

type toolRow struct {
	executables []string
	portTools   bool
}

var operationTools = map[string]toolRow{
	"apply":           {executables: []string{installerTool, ocExecutable}, portTools: true},
	"destroy":         {executables: []string{ocExecutable}},
	"observe":         {executables: []string{ocExecutable}},
	"observe-removal": {executables: []string{}},
}

func toolOperation(operation, observes string) string {
	if operation == "observe" && observes == observesRemoval {
		return "observe-removal"
	}
	return operation
}

func (c InstallCapability) run(ctx context.Context, execution lifecycle.Execution, operation string, request InstallRequest) (lifecycle.RunResult, error) {
	return c.runWithOutputs(ctx, execution, operation, request, nil, "")
}

func (c InstallCapability) runWithOutputs(ctx context.Context, execution lifecycle.Execution, operation string, request InstallRequest, outputs []lifecycle.OutputFile, observes string) (lifecycle.RunResult, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	values := map[string]string{}
	if observes != "" {
		values["observes"] = observes
	}
	if kept(execution.Block) {
		values["keeps"] = keepsHosts
	}
	key := toolOperation(operation, observes)
	row, declared := operationTools[key]
	if !declared {
		return lifecycle.RunResult{}, openshiftAdapterUnconfigured.Fail("the installation adapter declares no tools for the operation "+key, "")
	}
	for _, executable := range row.executables {
		tool, nativeExecutable := request.Tool, request.Tool.Kind
		if executable != installerTool {
			tool, nativeExecutable = Tool{Compatibility: request.Release.Distribution, Kind: clientTool, Version: request.Release.Version}, executable
		}
		path, err := ToolPath(ctx, execution, tool, nativeExecutable)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		values[toolValue(executable)] = path
	}
	for _, tool := range request.PortTools {
		if !row.portTools {
			break
		}
		path, err := ToolPath(ctx, execution, tool, tool.Kind)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		values[toolValue(tool.Kind)] = path
	}
	refusals := runtimeRefusals(execution.Context, execution.Continuation, request)
	pins, err := c.pinValues(execution, operation, request)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	maps.Copy(values, pins)
	if operation == "apply" {
		maps.Copy(refusals, preBootRefusals(execution.Context, execution.Continuation, request))
		maps.Copy(refusals, rootVolumeRefusals(execution, request))
		maps.Copy(refusals, preflightRefusals(request))
		maps.Copy(refusals, waitRefusals(execution, request))
	}
	// The attempt adds the placement's identity and host key. The serving
	// certificate and each node's own credentials are lent here.
	var materials []lifecycle.MaterialFile
	if request.TLSCertificateRef != "" {
		materials = append(materials, lifecycle.MaterialFile{
			Name: "artifact-certificate", Part: secrets.CertificatePart,
			Secret: request.TLSCertificateRef, Variable: "artifactCertificate",
		})
	}
	hosted, release, err := c.lendHosted(ctx, &execution, request)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	defer release()
	for _, node := range request.Nodes {
		user, password := substrate.ControllerCredential(node.Substrate)
		credential := node.Controller.CredentialsRef
		if node.Controller.HostCluster != "" {
			credential = hosted[hostedKey(node.Controller)]
		}
		materials = append(materials, lifecycle.MaterialFile{
			Name: "bmc-user-" + node.Machine, Part: user,
			Secret: credential, Variable: node.MachinePort.UserVariable,
		})
		if password != "" {
			materials = append(materials, lifecycle.MaterialFile{
				Name: "bmc-password-" + node.Machine, Part: password,
				Secret: node.Controller.CredentialsRef, Variable: node.MachinePort.PasswordVariable,
			})
		}
		if node.MachinePort.CAVariable != "" {
			materials = append(materials, lifecycle.MaterialFile{
				Name: "bmc-ca-" + node.Machine, Part: secrets.CertificatePart,
				Secret: node.Controller.TrustBundleRef, Variable: node.MachinePort.CAVariable,
			})
		}
	}
	var preparation func(json.RawMessage) error
	if operation == "apply" {
		preparation = validBootPreparation
	}
	// The deadline follows the budgets and nodes this request froze, not this
	// build's.
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: InstallImplementation, Operation: operation, Variable: installVariablePrefix,
		Canonical: canonical, Placement: request.Placement, Materials: materials, Values: values,
		Outputs: outputs, GroupLog: installerLogGroupNote(operation, InstallImplementation, request.WorkRoot), Refusals: refusals, Deadline: request.Bound().Deadline(), Grace: request.Termination.Grace(),
		NodeCount: len(request.Nodes), Parallelism: request.Budgets.FanOut, Preparation: preparation,
	}))
}

func (c InstallCapability) lendHosted(ctx context.Context, execution *lifecycle.Execution, request InstallRequest) (map[string]string, func(), error) {
	names := map[string]string{}
	var returns []func()
	release := func() {
		for _, back := range returns {
			back()
		}
	}
	hosts := map[string]bool{}
	for _, node := range request.Nodes {
		if node.Controller.HostCluster != "" {
			hosts[hostedKey(node.Controller)] = true
		}
	}
	for _, node := range request.Nodes {
		key := hostedKey(node.Controller)
		if node.Controller.HostCluster == "" || names[key] != "" {
			continue
		}
		later := time.Duration(len(hosts)-len(names)-1) * substrate.KubeVirtLendBound
		if c.access == nil {
			release()
			return nil, func() {}, openshiftAdapterUnconfigured.Fail("the lender of host cluster "+node.Controller.HostCluster+"'s access is not configured", "")
		}
		material, back, err := c.access.LendHostAccess(ctx, *execution, node.Controller.HostCluster, substrate.KubeVirtNamespace(node.Controller.Endpoint), request.Placement, request.Deadline()+later)
		if err != nil {
			release()
			return nil, func() {}, err
		}
		returns = append(returns, back)
		names[key] = "lent:host-" + strconv.Itoa(len(names))
		execution.Material = maps.Clone(execution.Material)
		if execution.Material == nil {
			execution.Material = map[string]secrets.Material{}
		}
		execution.Material[names[key]] = material
	}
	return names, release, nil
}

func hostedKey(controller Controller) string {
	return controller.HostCluster + "/" + substrate.KubeVirtNamespace(controller.Endpoint)
}

func (c InstallCapability) ProducedInputs(block reconciliation.Block) ([]lifecycle.ProducedInput, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	var inputs []lifecycle.ProducedInput
	for _, node := range request.Nodes {
		input := lifecycle.ProducedInput{Kind: "OpenShiftCluster", Object: node.Controller.HostCluster, Output: KubeconfigOutput}
		if node.Controller.HostCluster != "" && !slices.Contains(inputs, input) {
			inputs = append(inputs, input)
		}
	}
	return inputs, nil
}

// preBootRefusals names what each node's pre-boot proof may refuse under that
// node's position, the one its boot names it by, so a refusal reports the
// Machine it refused, the commands of the context it runs in and the
// continuation of the refusing apply.
func preBootRefusals(contextName, continuation string, request InstallRequest) map[string]error {
	refusals := map[string]error{}
	for index, node := range request.Nodes {
		for reason, refused := range substrate.PreBootRefusals(node.Substrate, contextName, continuation, node.Machine, node.Controller.Endpoint) {
			refusals[nodeRefusal(reason, index)] = refused
		}
	}
	if continuation == "" {
		continuation = "the recorded apply command"
	}
	for _, vip := range request.VIPs {
		switch vip.Slot {
		case "api", "api-int", "ingress":
			cluster := request.Identity.Cluster
			message := "OpenShiftCluster/" + cluster + " " + vip.Slot + " VIP " + vip.Address + " answered before boot"
			remedy := "free the frozen VIP " + vip.Address
			if vip.Bridge != "" {
				message += " or the required ARP check on " + vip.Bridge + " could not complete"
				remedy += " or restore the controller bridge " + vip.Bridge
			}
			refusals["vip-answered-"+vip.Slot] = clusterBootVIPRefused.Fail(message, remedy+", then repeat "+continuation)
		}
	}
	return refusals
}

// nodeRefusal is the reason a node's boot names one pre-boot refusal by.
func nodeRefusal(reason string, index int) string { return reason + "-node-" + strconv.Itoa(index) }

// pinValues carries, under each node's position, the identity its Machine
// block proved, using the original apply proof during removal.
func (c InstallCapability) pinValues(execution lifecycle.Execution, operation string, request InstallRequest) (map[string]string, error) {
	values := map[string]string{}
	now := time.Now()
	used := slices.ContainsFunc(execution.ApplyPreparations, func(data json.RawMessage) bool { return validBootPreparation(data) == nil })
	var expired []string
	for index, node := range request.Nodes {
		pinnedPort := node.PortPinned
		if !pinnedPort && !node.Physical {
			continue
		}
		if c.identities == nil {
			return nil, openshiftAdapterUnconfigured.Fail("the reader of Machine/"+node.Machine+"'s pinned identity is not configured", "")
		}
		proved := execution.Proved
		if (pinnedPort || operation != "apply") && len(execution.ApplyProved) != 0 {
			proved = execution.ApplyProved
		}
		pin, pinned, err := c.identities.PinnedIdentity(node.Machine, proved)
		if err != nil {
			return nil, err
		}
		if operation == "apply" && node.Hardware != nil && node.Hardware.RootVolumeRef != nil && (!pinned || !node.Hardware.RootVolumeRef.Matches(pin.RootVolume)) {
			return nil, openshiftMachineProofMissing.Fail("the existing root volume has no matching durable Machine proof", "apply the Machine stage before building and installing")
		}
		if operation == "apply" && node.Hardware != nil && node.Hardware.RootSelector == linuxPreflightRoot {
			if c.preflight == nil || !pinned || pin.UUID == "" {
				return nil, openshiftMachineProofMissing.Fail("Machine/"+node.Machine+" has no pinned UUID or Linux root preflight reader", "")
			}
			var macs []string
			for _, nic := range node.Hardware.Interfaces {
				macs = append(macs, strings.ToLower(nic.MACAddress))
			}
			started, lifetime, err := c.preflight(execution, request.Identity.Cluster, node.Machine, pin.UUID, macs, diskselection.DiskIdentity(*node.Hardware.RootDisk))
			if err != nil {
				return nil, err
			}
			handoff := int64(request.Budgets.BootSeconds)
			if !used && lifetime < handoff {
				return nil, openshiftMachineProofMissing.Fail("the Linux root preflight of Machine/"+node.Machine+" stays valid for "+strconv.FormatInt(lifetime, 10)+
					" seconds, shorter than the "+strconv.FormatInt(handoff, 10)+"-second boot budget in which the installation hands every node its media", "")
			}
			deadline := started + lifetime
			if !used && (started > now.Unix() || deadline-now.Unix() < handoff) {
				expired = append(expired, node.Machine)
			}
			values["linuxPreflightUntil"+nodeVariable(index)] = strconv.FormatInt(deadline, 10)
		}
		if pinned {
			maps.Copy(values, pin.PinValues(nodeVariable(index)))
		} else if pinnedPort && operation == "apply" {
			return nil, openshiftMachineProofMissing.Fail("Machine/"+node.Machine+"'s machine block recorded no identity its port is pinned to in this operation, so no entry point of that port can prove it",
				"run bootwright apply --context "+execution.Context+" so the Machine's block records them")
		}
	}
	if len(expired) != 0 {
		return nil, lifecycle.ProofExpired{Objects: expired, Refusal: openshiftMachineProofMissing.Fail("the Linux root preflight expired for Machine/"+strings.Join(expired, ", Machine/")+" before Agent handoff",
			"run bootwright apply --context "+execution.Context+" again, which repeats the expired preflights before the installation")}
	}
	return values, nil
}

// nodeVariable names one node's material by its position in the frozen node
// order, so the adapter reads the credential of the node it is booting without
// a name the request would have to make safe for a variable.
func nodeVariable(index int) string { return "Node" + strconv.Itoa(index) }

func (InstallCapability) UsedServiceKinds(reconciliation.Block) ([]string, error) {
	return []string{"DNSServer", "NTPServer", "Proxy"}, nil
}

func (InstallCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	request, err := DecodeInstallRequest(block.Request)
	if err != nil {
		return nil, err
	}
	uses := make([]capability.HostUse, 0, len(request.Nodes))
	for _, node := range request.Nodes {
		if !slices.ContainsFunc(uses, func(use capability.HostUse) bool { return use.Machine == node.Machine }) {
			uses = append(uses, capability.HostUse{Machine: node.Machine, Use: capability.Boot})
		}
	}
	return uses, nil
}

func (InstallCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
