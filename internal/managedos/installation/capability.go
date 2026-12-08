package installation

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// Capability installs the operating system of a Bootwright-installed Machine.
// It owns what completion, replay and absence mean for that installation and
// nothing else: the Machine it installs onto is the substrate's.
type Capability struct {
	runner              Runner
	identities          Identities
	media               MediaRecords
	retirementPolicies  []RetirementPolicy
	discoveredRoots     DiscoveredRoots
	discoveredRootProof DiscoveredRootProof
}

func New(runner Runner) Capability { return Capability{runner: runner} }

// WithIdentities returns a copy that reads a physical target's pin through
// identities, which composition binds to the pin's own owner.
func (c Capability) WithIdentities(identities Identities) Capability {
	c.identities = identities
	return c
}

// WithMedia returns a copy that freezes each image an installation uses at the
// record the host media store publishes for it.
func (c Capability) WithMedia(records MediaRecords) Capability {
	c.media = records
	return c
}

func (c Capability) WithRetirementPolicies(policies ...RetirementPolicy) Capability {
	c.retirementPolicies = slices.Clone(policies)
	return c
}

const variablePrefix = "bootwright_os_install"

// Plan freezes installed Machines and pins the store images used by ISO installations.
func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, installUnconfigured.Fail("lifecycle planning requires compiled desired state", "")
	}
	catalog := input.State.Effective()
	requests, requirements, pending, err := ResolvedRequests(ctx, input, c.discoveredRoots)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if slices.ContainsFunc(requests, func(r Request) bool { return r.CloudInit == nil }) {
		if c.media == nil {
			return lifecycle.CapabilityPlan{}, installUnconfigured.Fail("this executable has no media store reader, so it cannot pin installation media", "")
		}
		records, err := c.media.MediaRecords(ctx)
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		for index, request := range requests {
			if requests[index], err = PinMedia(catalog, request, records); err != nil {
				return lifecycle.CapabilityPlan{}, err
			}
			if err := RefusedReleases(catalog, requests[index], records); err != nil {
				return lifecycle.CapabilityPlan{}, err
			}
		}
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	digest := ContentDigest()
	var media []string
	for index, request := range requests {
		canonical, err := request.Canonical()
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		definition := reconciliation.BlockDefinition{
			ID:             request.Identity.Block,
			Description:    description(input.Verb, request),
			Stage:          reconciliation.StageMachines,
			Requires:       installationRequires(requirements[index], request),
			Impacts:        impacts(input.Verb, request),
			Groups:         groups(input.Verb, request),
			Exclusive:      request.ExclusiveKeys(),
			Family:         InstallFamily,
			Kind:           Kind,
			Object:         request.Identity.Object,
			Implementation: Implementation,
			ContentDigest:  digest,
			Request:        canonical,
		}
		waits := slices.Contains(pending, request.Identity.Object)
		if request.DiscoveryProof != nil || waits {
			definition.Requires = append(definition.Requires, reconciliation.ObjectRef{Kind: Kind, Object: request.Identity.Object, Family: DiscoveryFamily})
		}
		retirement, err := c.retirementRequires(catalog, request)
		if err != nil {
			return lifecycle.CapabilityPlan{}, err
		}
		definition.Requires = append(definition.Requires, retirement...)
		// A machine its substrate created holds nothing until this installs
		// something, and its disks are acknowledged when that substrate
		// destroys them. A physical machine already holds whatever it holds,
		// and this installation is the moment that content is lost, so the
		// acknowledgement belongs to the apply that erases it.
		if request.Target.Physical && input.Verb == reconciliation.Apply {
			definition.Consumes = []string{reconciliation.AuthorizationDataLoss}
		}
		if waits {
			plan.Pending = append(plan.Pending, definition)
			continue
		}
		plan.Definitions = append(plan.Definitions, definition)
		plan.Secrets = append(plan.Secrets, request.SecretReferences()...)
		media = append(media, request.MediaNames()...)
		if !request.Placement.Local() || len(request.ReservationKeys()) == 0 {
			continue
		}
		plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{
			Context: input.Context.Name, Kind: infrastructureservices.OSInstallReservation, Service: request.Identity.Object, Keys: request.ReservationKeys(),
		})
	}
	if claim, held := MediaReservation(input.Context.Name, media); held {
		plan.Reservations = append(plan.Reservations, claim)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c Capability) retirementRequires(catalog api.Catalog, request Request) ([]reconciliation.ObjectRef, error) {
	if !request.Target.Physical {
		return nil, nil
	}
	return RetirementRequirements(c.retirementPolicies, catalog, request.Identity.Object)
}

func installationRequires(needs Requirements, request Request) []reconciliation.ObjectRef {
	references := RequiredObjects(needs)
	references[0].Family = substrate.MachineFamily
	if request.EraseOnRemoval {
		references = append(references, reconciliation.ObjectRef{Kind: "Machine", Object: needs.Machine, Family: EraseFamily})
	}
	if request.Tree != nil {
		references = append(references, reconciliation.ObjectRef{Kind: TreeKind, Object: request.Identity.Profile, Family: TreeFamily})
	}
	return references
}

// requires names the API objects this block waits for, never their block
// identities, so no capability learns another's naming.
func RequiredObjects(needs Requirements) []reconciliation.ObjectRef {
	references := []reconciliation.ObjectRef{{Kind: "Machine", Object: needs.Machine, Family: reconciliation.EveryBlock}}
	for _, name := range needs.ArtifactServers {
		references = append(references, reconciliation.ObjectRef{Kind: "ArtifactServer", Object: name, Family: reconciliation.EveryBlock})
	}
	for _, name := range needs.DNSServers {
		references = append(references, reconciliation.ObjectRef{Kind: "DNSServer", Object: name, Family: infrastructureservices.ManagedServiceFamily})
	}
	for _, name := range needs.NTPServers {
		references = append(references, reconciliation.ObjectRef{Kind: "NTPServer", Object: name, Family: infrastructureservices.ManagedServiceFamily})
	}
	return references
}

// MediaReservation freezes every store entry this context's installations name,
// as one claim carrying one key each: a reservation is identified by its
// context, kind and service, so the store entries are keys rather than
// services of their own. The claim is shared, so any number of contexts may
// hold it; it blocks only deletion and replacement of what it names.
func MediaReservation(contextName string, names []string) (infrastructureservices.HostReservation, bool) {
	keys := make([]string, 0, len(names))
	for _, name := range names {
		keys = append(keys, infrastructureservices.MediaReservationKey(name).String())
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	if len(keys) == 0 {
		return infrastructureservices.HostReservation{}, false
	}
	return infrastructureservices.HostReservation{
		Context: contextName, Kind: "media", Service: "media", Shared: true, Keys: keys,
	}, true
}

// SharedClaims is this frozen installation's share of the media claim: the
// store entries its own request names.
func (Capability) SharedClaims(block reconciliation.Block) ([]infrastructureservices.HostReservation, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	claim, held := MediaReservation("", request.MediaNames())
	if !held {
		return nil, nil
	}
	return []infrastructureservices.HostReservation{claim}, nil
}

// description states what the planned verb does to this installation. A
// removal takes back the media and the consumer this block left; the installed
// system itself leaves with the disks the machine block deletes.
func description(verb reconciliation.Verb, request Request) string {
	if verb == reconciliation.Destroy && request.Registration != nil {
		return "unregister " + request.Identity.Object + " from its subscription service and remove its installer media"
	}
	if verb == reconciliation.Destroy {
		return "remove the installer media of " + request.Identity.Object
	}
	description := "install the operating system of " + request.Identity.Object
	if request.linuxDiscoveredWWN() {
		disk := request.DiscoveryProof.Selected
		identity := disk.WWN
		if disk.SerialNumber != "" {
			identity += " serial:" + disk.SerialNumber
		}
		description += fmt.Sprintf(" on Linux-discovered disk %s (%d bytes, rechecked by Anaconda)", identity, disk.SizeBytes)
	}
	return description
}

func impacts(verb reconciliation.Verb, request Request) []string {
	var published []string
	if request.CloudInit == nil {
		published = []string{request.installerImage().Path}
	}

	var impacts []string
	for _, path := range published {
		if verb == reconciliation.Destroy {
			impacts = append(impacts, "remove-content "+path)
			continue
		}
		impacts = append(impacts, "publish-content "+path)
	}
	if verb != reconciliation.Destroy {
		if request.Target.Controller.VirtualMedia.EnableVerification {
			impacts = append(impacts, "enable-bmc-media-verification "+request.Identity.Object+" (BMC-wide; retained)")
		}
		if request.Target.Controller.VirtualMedia.Trust == substrate.TrustDisableVerification {
			impacts = append(impacts, "fetch-private-media-without-certificate-verification "+request.Identity.Object)
			if request.Target.Controller.VirtualMedia.RestoreVerification {
				impacts = append(impacts, "restore-bmc-media-verification-after-boot "+request.Identity.Object)
			}
		}
		impacts = append(impacts,
			"install-operating-system "+request.Identity.Object,
			"power-on "+request.Identity.Object,
			"configure-network "+request.Identity.Object,
			"restart "+request.Identity.Object)
		if request.Target.Firmware.enforced() {
			impacts = append(impacts, "configure-firmware "+request.Identity.Object)
		}
		if request.Target.Hardware != nil {
			for _, target := range request.Target.Hardware.ClearOnInstall {
				disk := target.WWN
				if disk == "" {
					disk = "serial:" + target.SerialNumber
				}
				impacts = append(impacts, "clear-disk "+request.Identity.Object+" "+disk)
			}
		}
	}
	if request.Registration != nil {
		action := "register-subscription "
		if verb == reconciliation.Destroy {
			action = "unregister-subscription "
			impacts = append(impacts, "power-on "+request.Identity.Object, "power-off "+request.Identity.Object)
		}
		impacts = append(impacts, action+request.Identity.Object)
	}
	slices.Sort(impacts)
	return slices.Compact(impacts)
}

func groups(verb reconciliation.Verb, request Request) []reconciliation.Group {
	machines := []string{request.Identity.Object}
	steps := [][2]string{
		{"check-tree", "prove the shared package tree the installer fetches"},
		{"build-image", "build the machine's own installer image"},
		{"boot-installer", "insert the image and boot the machine from it"},
		{"await-installation", "wait for the installer to write the disk and power the machine off"},
		{"await-machine", "wait for the installed machine to boot and answer through its own channel"},
		{"verify-installation", "prove the installed machine answers on the key it reported"},
		{"converge-network", "apply the declared network, restart the machine and prove its network"},
	}
	if request.CloudInit != nil {
		steps = [][2]string{{"await-machine", "seed the clone and verify cloud-init on its pinned SSH connection"},
			{"verify-installation", "withdraw the seed and verify the installed machine"},
			{"converge-network", "apply and verify the declared network after reboot"}}
	}
	if request.DiskEncryption != nil || slices.Contains(request.InstallerArguments, fipsArgument) {
		steps = append(steps, [2]string{"verify-security", "verify the requested security settings"})
	}
	if request.Registration != nil {
		steps = append(steps, [2]string{"register-subscription", "register the machine with its subscription service"})
	}
	if request.Update != nil {
		steps = append(steps, [2]string{"update-packages", "update packages " + managedos.UpdatePhrase(request.Update.Policy, "the declared") + ", restart if needed and verify the result"})
	}
	steps = append(steps, [2]string{"verify-completion", "collect final installation evidence"})
	if verb == reconciliation.Destroy {
		steps = [][2]string{
			{"remove-published", "remove the published installer image"},
			{"verify-absence", "verify every published file is gone"},
		}
		if request.Registration != nil {
			steps = append([][2]string{
				{"power-on", "start the installed guest if its subscription needs removal"},
				{"unregister-subscription", "remove the subscription consumer this installation registered the machine with"},
			}, steps...)
			steps = append(steps, [2]string{"power-off", "shut down the guest after its subscription cleanup"})
		}
	}
	return lifecycle.StepGroups(steps, machines)
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	request, err := DecodeRequest(block.Request)
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval), PreStopRemoval: err == nil && request.Registration != nil}.Of(lifecycle.Prepares, block.Object), err
}

// Removal reads a frozen installation block as the removal of what it
// published. The installed system is retained on every arm, and the erasure a
// physical installation performed was acknowledged by the apply that performed
// it, so removing this block consumes nothing.
func (Capability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	request, err := DecodeRequest(definition.Request)
	return request.Bound(), err
}

func (c Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return shapedRemoval(request, "", 0, nil, false), nil
}

func effects(request Request, answer string, wait int, interrupted bool) []reconciliation.LocatedEffect {
	machine := request.Identity.Object
	effects := []reconciliation.LocatedEffect{reconciliation.LeftEffect(reconciliation.EffectData, reconciliation.RootOf(machine), "the installed operating system of "+machine)}
	if request.CloudInit == nil {
		effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectRegenerable, request.Placement.Location(), "the published installer image of "+machine))
	}
	media := request.Target.Controller.VirtualMedia
	effects = append(effects, substrate.KeptMediaTrust(machine, media.Trust, media.EnableVerification, media.RemoveCertificate)...)
	if request.Target.Firmware.enforced() {
		effects = append(effects, substrate.FirmwareSettings(machine))
	}
	if request.Registration != nil {
		effects = append(effects, consumerEffect(request, answer, wait))
	}
	if request.Target.Physical {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectCredential, reconciliation.RootOf(machine), "the fleet SSH key and the NOPASSWD sudoers entry the installation wrote", reconciliation.RetainedReleasedMachine))
	}
	if interrupted {
		effects = append(effects, mediaEffects(request)...)
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return effects
}

// Unregistered is the removal of a registering installation whose consumer the operator removed with the subscription service's own tools.
func (c Capability) Unregistered(_ context.Context, block reconciliation.Block) (lifecycle.Removal, bool, error) {
	request, err := DecodeRequest(block.Request)
	if err != nil || request.Registration == nil {
		return lifecycle.Removal{}, false, err
	}
	removal := shapedRemoval(request, reconciliation.RecordedSkip, 0, []string{consumerEffect(request, reconciliation.RecordedGuest, 0).Key()}, false)
	removal.Description = "remove the installer media of " + request.Identity.Object + "; --unregistered states its consumer was unregistered with the subscription service's own tools, so its guest is not read"
	return removal, true, nil
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "apply")
}

func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.removeInstallation(ctx, execution)
}

func (c Capability) mutate(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.Result, error) {
	return lifecycle.MutateBlock(ctx, c.mutation(operation), execution, operation)
}

type prepared struct {
	request Request
	marker  []byte
}

func (c Capability) mutation(operation string) lifecycle.Mutation[prepared] {
	mutation := lifecycle.Mutation[prepared]{
		Prepare: func(ctx context.Context, execution lifecycle.Execution) (prepared, error) {
			request, marker, err := c.prepare(ctx, execution)
			return prepared{request, marker}, err
		},
		Run: func(ctx context.Context, execution lifecycle.Execution, _ string, call prepared) (lifecycle.RunResult, error) {
			result, err := c.run(ctx, execution, operation, call.request, call.marker, "")
			if err == nil && result.Outcome.Settled() && operation == "destroy" && readsInstallerMedia(execution, call.request) {
				if evidence, invalid := decodeEvidence(result.Evidence, execution.Block.RequestDigest); invalid == nil && evidence.Postcondition && evidence.RetiredMedia == "foreign" {
					message := "left foreign installer media and its BMC trust unchanged"
					if evidence.MediaOrigin != "" {
						message += " (" + evidence.MediaOrigin + ")"
					}
					lifecycle.ReportObjectWarning(context.WithoutCancel(ctx), execution, "install.foreign-media", message, string(api.Machine), call.request.Identity.Object)
				}
			}
			return result, err
		},
		Reading: func(call prepared, digest string) lifecycle.EffectReading {
			return lifecycle.EffectReading{
				Presence: func(evidence []byte) error {
					return ValidatePresence(evidence, call.request, digest, string(call.marker))
				},
				Absence: func(evidence []byte) error { return ValidateAbsence(evidence, digest) },
			}
		},
		Unusable: installNoOutcome.Fail("the installation adapter reported no usable outcome", ""),
	}
	if operation == string(reconciliation.Destroy) {
		mutation.Proved = func(execution lifecycle.Execution, call prepared, result lifecycle.RunResult) error {
			shape, _, err := removalShape(execution, call.request)
			if err != nil {
				return err
			}
			if err := ValidateReleased(result.Evidence, call.request, execution.Block.RequestDigest, shape); err != nil {
				return err
			}
			if readsInstallerMedia(execution, call.request) {
				evidence, err := decodeEvidence(result.Evidence, execution.Block.RequestDigest)
				if err != nil {
					return err
				}
				if evidence.RetiredMedia != "none" && evidence.RetiredMedia != "foreign" {
					return installPostconditionUnmet.Fail("the installation's BMC media removal was not proved", "")
				}
			}
			return nil
		}
	}
	return mutation
}

// Observe is read-only. A guest holding the frozen marker with its content
// published is positive completion; a powered-off guest with neither is
// positive no effect; published content on a guest that never installed, or
// the frozen marker with the completion incomplete, is positive partial;
// anything else stays unknown, including a guest that answers with a different
// marker and one powered on without any.
func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Apply)
}

// observesRemoval scopes an observation to what a removal takes back: the
// published content and, for a registering request, the guest's registration,
// never the controller, which a removal does not change.
const observesRemoval = "removal"

// ObserveRemoval reads the published content and a registering request's
// guest registration. Neither of this installation's left is completion; the
// whole completion is no effect; content or its own registration left is a
// positive partial removal; an unread registration is inconclusive (Q65).
func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, reconciliation.Destroy)
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeRequest(block.Request)
	if err != nil {
		return err
	}
	marker, err := MarkerFor(request, block.RequestDigest)
	if err != nil {
		return err
	}
	mismatch := installEvidenceInvalid.Fail("the installation evidence of Machine/"+block.Object+" names another request, marker or state than the block froze", "")
	evidence, err := decodeEvidence(data, block.RequestDigest)
	if err != nil || verb != reconciliation.Destroy && evidence.Marker != "" && evidence.Marker != string(marker) {
		return mismatch
	}
	return nil
}

// installationEffect is the one reading of an installation observation for
// the verb the block was frozen for: an apply's checks are its presence, no
// effect and partial forms, a removal's its withdrawn, presence and unfinished
// withdrawal forms, each in that order. When none accepts the evidence the
// effect is unknown, and the refusal that decided it comes back with it: the
// presence check's for an apply, the unfinished withdrawal's for a removal.
func installationEffect(verb reconciliation.Verb, evidence []byte, request Request, digest, marker string) (reconciliation.EffectState, error) {
	return decidedEffect(verb, evidence, request, digest, marker, reconciliation.RecordedGuest)
}

func decidedEffect(verb reconciliation.Verb, evidence []byte, request Request, digest, marker string, shape string) (reconciliation.EffectState, error) {
	if verb == reconciliation.Destroy {
		return removalEffect(evidence, request, digest, marker, shape)
	}
	effect, presence := lifecycle.ReadEffect(lifecycle.EffectReading{
		Presence: func(evidence []byte) error { return ValidatePresence(evidence, request, digest, marker) },
		Absence:  func(evidence []byte) error { return ValidateNoEffect(evidence, digest) },
		Partial:  func(evidence []byte) error { return ValidatePartial(evidence, digest, marker) },
	}, verb, evidence)
	if effect != reconciliation.EffectUnknown {
		return effect, nil
	}
	if decoded, err := decodeEvidence(evidence, digest); err == nil {
		if foreign := foreignRegistration(decoded); foreign != nil {
			return reconciliation.EffectUnknown, foreign
		}
		if foreign := foreignUpdate(decoded); foreign != nil {
			return reconciliation.EffectUnknown, foreign
		}
	}
	return reconciliation.EffectUnknown, presence
}

func removalEffect(evidence []byte, request Request, digest, marker string, shape string) (reconciliation.EffectState, error) {
	effect, unfinished := lifecycle.ReadEffect(lifecycle.EffectReading{
		Absence: func(evidence []byte) error {
			if err := ValidateWithdrawn(evidence, digest); err != nil {
				return err
			}
			return ValidateReleased(evidence, request, digest, shape)
		},
		Unremoved:  func(evidence []byte) error { return ValidatePresence(evidence, request, digest, marker) },
		Unfinished: func(evidence []byte) error { return ValidateWithdrawalUnfinished(evidence, digest) },
	}, reconciliation.Destroy, evidence)
	if effect != reconciliation.EffectUnknown {
		return effect, nil
	}
	if ValidateWithdrawn(evidence, digest) == nil {
		if decoded, err := decodeEvidence(evidence, digest); err == nil && ownRegistration(decoded) {
			return reconciliation.EffectPartial, nil
		}
		return reconciliation.EffectInconclusive, nil
	}
	return reconciliation.EffectUnknown, unfinished
}

// observe runs the read-only observation operation, scoped to what the verb
// proves, and reads its evidence for the verb the block was frozen for.
func (c Capability) observe(ctx context.Context, execution lifecycle.Execution, verb reconciliation.Verb) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	request, marker, err := c.prepare(ctx, execution)
	if err != nil {
		return unknown, err
	}
	observes, shape := "", ""
	if verb == reconciliation.Destroy {
		if shape, _, err = removalShape(execution, request); err != nil {
			return unknown, err
		}
		receipt, err := releasedReceipt(execution, request, shape)
		if err != nil {
			return unknown, err
		}
		if receipt != nil && !readsInstallerMedia(execution, request) {
			if execution.MachineStopped != nil {
				stopped, err := execution.MachineStopped(ctx, request.Identity.Object)
				if err != nil {
					return unknown, err
				}
				if stopped {
					return lifecycle.Observation{Effect: reconciliation.EffectCompleted, Evidence: receipt}, nil
				}
			}
			return lifecycle.Observation{Effect: reconciliation.EffectPartial, Evidence: receipt}, nil
		}
		observes = observesRemoval
	}
	result, err := c.run(ctx, execution, "observe", request, marker, observes)
	if err != nil {
		return unknown, err
	}
	effect, _ := decidedEffect(verb, result.Evidence, request, execution.Block.RequestDigest, string(marker), shape)
	if verb == reconciliation.Destroy && powersGuest(shape) && effect == reconciliation.EffectInconclusive {
		if observed, err := decodeEvidence(result.Evidence, execution.Block.RequestDigest); err == nil && (observed.Power == "Off" || observed.Power == "On") {
			// The owning registration still needs an online check. Only a
			// subsequent attempt can ensure the pinned guest is on and wait for it.
			effect = reconciliation.EffectPartial
		}
	}
	if verb == reconciliation.Destroy && (powersGuest(shape) || readsInstallerMedia(execution, request)) && effect == reconciliation.EffectCompleted {
		// The guest may have been released just before a crash prevented
		// publication of its cleanup receipt. Shutdown is still owed.
		effect = reconciliation.EffectPartial
	}
	if verb == reconciliation.Apply && effect == reconciliation.EffectNoEffect {
		proved, err := registeredBefore(execution.Context, request.Identity.Object, execution.ApplyPreparations, marker)
		if err != nil {
			return unknown, err
		}
		if proved {
			effect = reconciliation.EffectPartial
		}
	}
	return lifecycle.Observation{Effect: effect, Evidence: result.Evidence}, nil
}

// prepare decodes the frozen request and derives the exact marker bytes this
// attempt proves, which name the request digest the plan froze.
func (c Capability) prepare(ctx context.Context, execution lifecycle.Execution) (Request, []byte, error) {
	if err := ctx.Err(); err != nil {
		return Request{}, nil, err
	}
	if c.runner == nil {
		return Request{}, nil, installUnconfigured.Fail("the installation adapter is not configured", "")
	}
	request, err := DecodeRequest(execution.Block.Request)
	if err != nil {
		return Request{}, nil, err
	}
	marker, err := MarkerFor(request, execution.Block.RequestDigest)
	if err != nil {
		return Request{}, nil, err
	}
	return request, marker, nil
}

// deliveredKeyMatches refuses an apply whose bound host key is not of the type
// the operation froze. The Kickstart installs the key at the frozen type's path
// and proves that type, so a key regenerated as another type since planning
// would fail the installation only after the machine was erased. Observation
// and destroy read and take back, and never refuse on it.
func deliveredKeyMatches(request Request, publicLine string) error {
	bound := ""
	if fields := strings.Fields(publicLine); len(fields) != 0 {
		bound = fields[0]
	}
	if key, known := deliveredHostKeys[request.Target.HostKeyType]; known && bound == key.algorithm {
		return nil
	}
	return installHostKeyMismatch.Fail("the bound SSH host key of Secret/"+request.Target.HostKeyRef+" is "+bound+
		", not the "+request.Target.HostKeyType+" key this operation froze",
		"take this context back with bootwright destroy --context "+request.Identity.Context+", then plan and apply it again")
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation string, request Request, marker []byte, observes string) (lifecycle.RunResult, error) {
	if operation == "apply" {
		if err := c.proveDiscoveredRoot(execution, request); err != nil {
			return lifecycle.RunResult{}, err
		}
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	values := map[string]string{"marker": string(marker), "creator": execution.ApplyOperation}
	if err := guardedRootValues(execution, request, operation, observes, marker, values); err != nil {
		return lifecycle.RunResult{}, err
	}
	if observes != "" {
		values["observes"] = observes
	}
	var refusals map[string]error
	if operation == "apply" {
		if refusals, err = c.applyRefusals(execution, request, values, marker); err != nil {
			return lifecycle.RunResult{}, err
		}
	}
	if operation != "apply" && substrate.PortPinned(request.Target.Substrate) {
		pin, err := c.pinValues(execution, request)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		maps.Copy(values, pin)
	}
	if operation == "destroy" {
		refusals = unregistrationRefusals(execution.Context, request)
		if readsInstallerMedia(execution, request) {
			values["settleInstallerMedia"] = "true"
		}
	}
	if request.Registration != nil && (operation == "destroy" || observes == observesRemoval) {
		shape, wait, err := removalShape(execution, request)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		values["unregister"] = shape
		if shape == reconciliation.RecordedProbe {
			values["probeSeconds"] = strconv.Itoa(wait)
		}
	}
	if err := boundHostKey(execution, request, operation, values); err != nil {
		return lifecycle.RunResult{}, err
	}
	port := request.Target.MachinePort
	if port.UserVariable == "" || port.PasswordVariable == "" {
		return lifecycle.RunResult{}, installRequestInvalid.Fail("the frozen machine port names no controller account material", "")
	}
	materials := []lifecycle.MaterialFile{
		{Name: "bmc-user", Part: secrets.UsernamePart, Secret: request.Target.Controller.CredentialsRef, Variable: port.UserVariable},
		{Name: "bmc-password", Part: secrets.PasswordPart, Secret: request.Target.Controller.CredentialsRef, Variable: port.PasswordVariable},
		{Name: "fleet-id", Part: secrets.PrivateKeyPart, Secret: request.FleetKeyRef, Variable: "fleetIdentity"},
	}
	if port.CAVariable != "" {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "bmc-ca", Part: secrets.CertificatePart, Secret: request.Target.Controller.TrustBundleRef, Variable: port.CAVariable})
	}
	// The private publication carries the delivered key pair itself.
	if request.Target.Channel == substrate.ChannelDeliveredKey {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "host-key", Part: secrets.PrivateKeyPart, Secret: request.Target.HostKeyRef, Variable: "hostIdentity"},
			lifecycle.MaterialFile{Name: "host-key.pub", Part: secrets.PublicKeyPart, Secret: request.Target.HostKeyRef, Variable: "hostIdentityPublic"})
	}
	// The serving certificate is what the installing machine verifies the
	// private fetch against, and what a controller importing it trusts.
	if request.TLSCertificateRef != "" {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "artifact-ca", Part: secrets.CertificatePart, Secret: request.TLSCertificateRef, Variable: "artifactCertificate"})
	}
	// An apply fetches the image and the tree through their listener before
	// any machine is given them, verifying an https one against its serving
	// certificate; only the public half is bound.
	if operation == "apply" {
		materials = append(materials, publicationCertificates(request)...)
	}
	materials = append(materials, recoveryMaterial(operation, request)...)
	materials = append(materials, registrationMaterial(operation, request)...)
	if operation == "apply" {
		maps.Copy(refusals, keyPolicyRefusals(request, values))
	}
	var preparation func(json.RawMessage) error
	if operation == "apply" {
		preparation = markerPreparation(marker)
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: operation, Variable: variablePrefix,
		Canonical: canonical, Placement: request.Placement, Materials: materials, Values: values,
		Refusals: refusals, Deadline: request.Bound().Deadline(), Grace: request.Termination.Grace(), Preparation: preparation,
	}))
}

func boundHostKey(execution lifecycle.Execution, request Request, operation string, values map[string]string) error {
	// A machine proved by a delivered key is read over a connection pinned to
	// exactly that key, so the public half reaches every operation, not only
	// the one that installs it.
	if request.Target.HostKeyRef != "" {
		key, err := publicHalf(execution, request.Target.HostKeyRef, "SSH host key")
		if err != nil {
			return err
		}
		values["hostKey"] = key
		values["hostKeyType"] = strings.Fields(key)[0]
		if operation == "apply" && request.Target.Channel == substrate.ChannelDeliveredKey {
			if err := deliveredKeyMatches(request, key); err != nil {
				return err
			}
			if request.fips() {
				if err := fipsKey(execution.Context, request, key, request.Target.HostKeyRef, "host key"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (c Capability) applyRefusals(execution lifecycle.Execution, request Request, values map[string]string, marker []byte) (map[string]error, error) {
	// Only an apply proves its target before it boots it.
	refusals := substrate.PreBootRefusals(request.Target.Substrate, execution.Context, execution.Continuation, request.Identity.Object, request.Target.Controller.Endpoint)
	if refusals == nil {
		refusals = map[string]error{}
	}
	maps.Copy(refusals, mediaRefusals(execution.Context, request))
	maps.Copy(refusals, convergenceRefusals(execution, request))
	refusals["foreign-installation"] = foreignInstallation(execution.Context, request)
	refusals["installer-unfinished"] = installerUnfinished(execution.Context, execution.Continuation, request)
	key, err := AuthorizedKey(execution, request)
	if err != nil {
		return nil, err
	}
	values["authorizedKey"] = key
	values["fleetKeyType"] = strings.Fields(key)[0]
	proved, err := registeredBefore(execution.Context, request.Identity.Object, execution.ApplyPreparations, marker)
	if err != nil {
		return nil, err
	}
	values["installationProved"] = strconv.FormatBool(proved)
	if request.fips() {
		if err := fipsFleetKey(execution.Context, request, key); err != nil {
			return nil, err
		}
		refusals["fips-not-enabled"] = fipsNotEnabled(execution.Context, request)
	}
	if err := encryptionRefusals(execution, request, refusals); err != nil {
		return nil, err
	}
	if err := registrationValues(execution, request); err != nil {
		return nil, err
	}
	maps.Copy(refusals, registrationRefusals(execution.Context, request))
	maps.Copy(refusals, updateRefusals(execution.Context, request))
	if request.Target.Channel == substrate.ChannelGuestAgent {
		algorithm, err := generatedHostKeyType(execution.Context, request)
		if err != nil {
			return nil, err
		}
		values["generatedHostKeyType"] = algorithm
	}
	pin, err := c.pinValues(execution, request)
	if err != nil {
		return nil, err
	}
	maps.Copy(values, pin)
	return refusals, nil
}

func publicationCertificates(request Request) []lifecycle.MaterialFile {
	var materials []lifecycle.MaterialFile
	if request.Image != nil && request.Image.CertificateRef != "" {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "image-ca", Part: secrets.CertificatePart, Secret: request.Image.CertificateRef, Variable: "imageCertificate"})
	}
	if request.Tree != nil && request.Tree.CertificateRef != "" {
		materials = append(materials,
			lifecycle.MaterialFile{Name: "tree-ca", Part: secrets.CertificatePart, Secret: request.Tree.CertificateRef, Variable: "treeCertificate"})
	}
	return materials
}

// pinValues carries the durable Machine identity required by the frozen port.
func (c Capability) pinValues(execution lifecycle.Execution, request Request) (map[string]string, error) {
	if !request.Target.Physical && !substrate.PortPinned(request.Target.Substrate) {
		return nil, nil
	}
	if c.identities == nil {
		return nil, installUnconfigured.Fail(
			"the reader of Machine/"+request.Identity.Object+"'s pinned identity is not configured", "")
	}
	proofs := execution.Proved
	if substrate.PortPinned(request.Target.Substrate) {
		proofs = execution.ApplyProved
		if len(proofs) == 0 {
			proofs = execution.Proved
		}
	}
	pin, pinned, err := c.identities.PinnedIdentity(request.Identity.Object, proofs)
	if err != nil {
		return nil, err
	}
	if substrate.PortPinned(request.Target.Substrate) && (!pinned || pin.UUID == "" || pin.Serial == "") {
		return nil, installRecordsMissing.Fail("the virtual Machine has no complete durable identity", "")
	}
	if request.linuxDiscoveredWWN() && (!pinned || !validInstallerUUID(strings.ToLower(strings.TrimSpace(pin.UUID)))) {
		return nil, installRecordsMissing.Fail("the Linux-discovered disk has no durable Machine UUID to check in the installer", "")
	}
	if !pinned && (request.Target.Hardware == nil || request.Target.Hardware.RootVolumeRef == nil) {
		return nil, nil
	}
	if hardware := request.Target.Hardware; hardware != nil && hardware.RootVolumeRef != nil {
		if !pinned || !hardware.RootVolumeRef.Matches(pin.RootVolume) {
			return nil, installRecordsMissing.Fail("the existing root volume has no matching durable Machine proof", "apply the Machine stage before installing")
		}
		for _, target := range hardware.ClearOnInstall {
			if canonicalWWN(target.WWN) == canonicalWWN(pin.RootVolume.WWN) {
				return nil, refusal("api.invariant", "a data clear target is the resolved logical root volume", "set onInstall to retain on the spec.hardware.dataDisks entry that is the root volume")
			}
		}
	}
	values := pin.PinValues("")
	if request.linuxDiscoveredWWN() {
		values["installerUUID"] = strings.ToLower(strings.TrimSpace(pin.UUID))
	}
	if pin.RootVolume.Valid() {
		values["rootVolumeWWN"] = canonicalWWN(pin.RootVolume.WWN)
		values["rootVolumeSize"] = strconv.FormatInt(pin.RootVolume.SizeBytes, 10)
	}
	return values, nil
}

// AuthorizedKey reads the public half of the bound fleet key. Only that half
// ever reaches the Kickstart, the image, the tree, the evidence or the logs.
// The adapter substitutes it after rendering, so the renderer's guard never
// sees it: it is refused here unless it stays inside its quoted directive.
func AuthorizedKey(execution lifecycle.Execution, request Request) (string, error) {
	key, err := publicHalf(execution, request.FleetKeyRef, "fleet access key")
	if err != nil {
		return "", err
	}
	if !kickstartQuoted(key) {
		return "", refusal("api.value", "the fleet access key's public half holds a character a Kickstart directive cannot carry",
			"replace Secret "+request.FleetKeyRef+" with a key whose public line, its separators and comment included, has no control character (a tab included), line or paragraph separator, double quote or backslash")
	}
	return key, nil
}

// publicHalf reads the public half of one bound key pair. A private half never
// leaves its binding as a value: where one is needed it is written to an
// operation-scoped file the adapter removes.
func publicHalf(execution lifecycle.Execution, reference, subject string) (string, error) {
	material, ok := execution.Material[reference]
	if !ok {
		return "", refusal("secret.store", "the bound "+subject+" is not available to this attempt", lifecycle.ReopenBindings(execution.Context, execution.Continuation))
	}
	value, ok := material.Part(secrets.PublicKeyPart)
	if !ok || len(strings.Fields(string(value))) == 0 {
		return "", refusal("secret.part", "the bound "+subject+" carries no public half", lifecycle.ReopenBindings(execution.Context, execution.Continuation))
	}
	return strings.TrimRight(string(value), "\n"), nil
}

// Unsupported refuses every selected installation this capability cannot
// realize, with its reason and remedy, so the operation refuses before
// registration.
func (Capability) Unsupported(state *compilation.State) []lifecycle.Refusal {
	if state == nil {
		return nil
	}
	return Refusals(state.Effective())
}

// Quiescent is derived rather than probed. This block owns published installer
// content, which an installed Machine no longer reads; a Machine still reading
// it is one that is running, and its own block is probed in the same removal.
func (Capability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "its machine is probed in this removal"}, nil
}

func (c Capability) WithDiscoveredRoots(roots DiscoveredRoots) Capability {
	c.discoveredRoots = roots
	return c
}

func (Capability) UsedServiceKinds(reconciliation.Block) ([]string, error) {
	return []string{"DNSServer", "NTPServer"}, nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Boot}}, nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
