package providedupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type Capability struct {
	runner Runner
	trees  TreeProofs
}

func New(runner Runner) Capability { return Capability{runner: runner} }

func (c Capability) WithTreeProofs(trees TreeProofs) Capability { c.trees = trees; return c }

type Evidence struct {
	Packages      int                       `json:"packages"`
	PinnedRelease string                    `json:"pinnedRelease,omitempty"`
	Postcondition bool                      `json:"postcondition"`
	Recorded      *bool                     `json:"recorded,omitempty"`
	Rebooted      bool                      `json:"rebooted"`
	Release       string                    `json:"release"`
	Request       string                    `json:"request"`
	Settings      []providedledger.Reported `json:"settings,omitempty"`
	State         string                    `json:"state"`
	Target        string                    `json:"target,omitempty"`
	Version       string                    `json:"version"`
}

var settings = []providedledger.Setting{
	{Key: "dnf-release-policy", Class: providedledger.ClassFile, Shown: "the hosted-DVD DNF release policy plugin and its package list"},
	{Key: "release-lock", Class: providedledger.ClassSetting, Shown: "the Subscription Manager release lock"},
}

func validReleasedRecord(request Request, evidence Evidence, ledger string) bool {
	return (evidence.State == "released" || evidence.State == "absent") && evidence.Release == request.Release && evidence.Packages == 0 && !evidence.Rebooted &&
		providedledger.Settled(ledger, evidence.State, evidence.Postcondition) && evidence.Target == "" && evidence.PinnedRelease == "" && providedledger.ValidReported(evidence.Settings, settings)
}

func (Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	var plan lifecycle.CapabilityPlan
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.Preparation != nil {
		return plan, nil
	}
	if input.State == nil {
		return plan, requestInvalid.Fail("provided OS update planning requires compiled state", "")
	}
	for _, object := range input.State.Effective().OfKind(api.Machine) {
		release := machine.ProvidedUpdateRelease(object)
		if release == "" {
			continue
		}
		placement, err := machine.PlacementFor(object, input.Controller)
		if err != nil {
			return plan, err
		}
		id := Identity{Block: blockID(object.Name()), Context: input.Context.Name, Object: object.Name()}
		policy := machine.ProvidedUpdatePolicy(object)
		repositories := machine.ProvidedUpdateRepositories(object)
		slices.Sort(repositories)
		request := Request{Identity: id, Placement: placement, Policy: policy, Release: release, Repositories: repositories, Version: Version}
		if request.Pin, err = releasePin(input, object); err != nil {
			return plan, err
		}
		data, err := reconciliation.Freeze(request, "provided OS update")
		if err != nil {
			return plan, err
		}
		if _, err := decodeRequest(data); err != nil {
			return plan, err
		}
		description, impacts := planText(request)
		if input.Verb == reconciliation.Destroy {
			description, impacts = retentionDescription(id.Object), nil
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
			ID: id.Block, Description: description, Stage: reconciliation.StageMachines,
			Kind: string(api.Machine), Object: id.Object, Family: machine.ProvidedUpdateFamily,
			Implementation: Implementation, ContentDigest: ContentDigest(), Request: data,
			Requires: requires(request), Impacts: impacts,
		})
		plan.Secrets = append(plan.Secrets, request.secretReferences()...)
	}
	plan.Secrets = lifecycle.SecretNames(plan.Secrets...)
	return plan, nil
}

func (Capability) Claimed(catalog api.Catalog) []string {
	var objects []string
	for _, object := range catalog.OfKind(api.Machine) {
		if machine.ProvidedUpdateRelease(object) != "" {
			objects = append(objects, object.Identity())
		}
	}
	return objects
}

func (Capability) ProveBinding(_ context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	request, err := decodeBlock(block)
	if err != nil {
		return err
	}
	return request.Placement.ProveHostPin(contextName, material)
}

func (Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	request, err := decodeBlock(block)
	return request.secretReferences(), err
}

func (Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	request, err := decodeBlock(block)
	classes := request.Placement.SecretClasses()
	if err == nil && request.Pin != nil && request.Pin.PackageTree != nil {
		classes = classes.Add(secrets.TrustAnchor, request.Pin.PackageTree.CertificateRef)
	}
	return classes, err
}

func (c Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, state, err := c.run(ctx, execution, "apply", "", 45*time.Minute)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if state != reconciliation.EffectCompleted || !result.Outcome.Settled() {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, updateUnproved.Fail("Machine/"+execution.Block.Object+" did not prove its update", "")
	}
	return lifecycle.Result{Outcome: result.Outcome, Evidence: result.Evidence}, nil
}

func (c Capability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, state, err := c.run(ctx, execution, "observe", "", 2*time.Minute)
	return lifecycle.Observation{Effect: state, Outcome: reconciliation.OutcomeUnchanged, Evidence: result.Evidence}, err
}

func (c Capability) run(ctx context.Context, execution lifecycle.Execution, operation, ledger string, deadline time.Duration) (lifecycle.RunResult, reconciliation.EffectState, error) {
	unknown := reconciliation.EffectUnknown
	request, err := decodeBlock(execution.Block)
	if err != nil {
		return lifecycle.RunResult{}, unknown, err
	}
	if c.runner == nil || execution.ApplyOperation == "" {
		return lifecycle.RunResult{}, unknown, requestInvalid.Fail("provided OS update requires its adapter and original apply identity", "")
	}
	materials, err := c.treeMaterials(execution, request, operation)
	if err != nil {
		return lifecycle.RunResult{}, unknown, err
	}
	owner := reconciliation.ContentDigestOf(request.Version, request.Identity.Context, request.Identity.Block, execution.ApplyOperation)
	values, err := providedledger.Values(execution, request.Identity.Object, ledger, map[string]string{"owner": owner})
	if err != nil {
		return lifecycle.RunResult{}, unknown, requestInvalid.Fail("provided OS update of Machine/"+request.Identity.Object+": "+err.Error(), "")
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: Implementation, Operation: operation, Variable: "bootwright_provided_update",
		Canonical: execution.Block.Request, Placement: request.Placement, Deadline: deadline, Materials: materials,
		Values: values, Refusals: refusals(request),
	}))
	if err != nil {
		return result, unknown, err
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](result.Evidence, providedledger.MaxEvidence, "provided OS update")
	recorded := providedledger.Recorded[Evidence](execution.PreviousEvidence)
	if effect, removal := providedledger.Released(ledger, evidence.State, recorded); err == nil && removal {
		held := evidence.State == "held" && providedledger.ValidReported(evidence.Settings, settings) && evidence.Postcondition
		if evidence.Version != EvidenceVersion || evidence.Request != execution.Block.RequestDigest || !validReleasedRecord(request, evidence, ledger) && !held {
			return result, unknown, nil
		}
		if providedledger.Missing(ledger, evidence.State, recorded) {
			return result, unknown, providedledger.MissingRecord("update", request.Identity.Object, execution, updateRefused.Fail)
		}
		if ledger == providedledger.ReleaseOperation && effect == reconciliation.EffectCompleted {
			providedledger.Report(ctx, execution, request.Identity.Object, evidence.Settings)
		}
		return result, effect, nil
	}
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != execution.Block.RequestDigest || evidence.Settings != nil ||
		!validReleaseEvidence(request, evidence) || evidence.Packages < 0 || !validPinEvidence(request, evidence) {
		return result, unknown, nil
	}
	switch evidence.State {
	case "absent":
		if evidence.Packages == 0 && !evidence.Rebooted && !evidence.Postcondition {
			return result, reconciliation.EffectNoEffect, nil
		}
	case "pending", "upgraded":
		if (evidence.State == "upgraded") == (evidence.Packages > 0) && !evidence.Postcondition && !evidence.Rebooted {
			return result, reconciliation.EffectPartial, nil
		}
	case "complete":
		if evidence.Rebooted == (evidence.Packages > 0) {
			if evidence.Postcondition {
				return result, reconciliation.EffectCompleted, nil
			}
			return result, reconciliation.EffectPartial, nil
		}
	}
	return result, unknown, nil
}

func validReleaseEvidence(request Request, evidence Evidence) bool {
	if request.Policy != PolicyToLatest {
		return evidence.Target == "" && evidence.Release == request.Release
	}
	realized, minor := minorOf(request.Release, evidence.Release)
	if !minor {
		return false
	}
	if evidence.State != "upgraded" && evidence.State != "complete" {
		return evidence.Target == ""
	}
	target, ok := minorOf(request.Release, evidence.Target)
	return ok && realized >= target
}

func minorOf(major, release string) (uint64, bool) {
	number, found := strings.CutPrefix(release, major+".")
	if !found || !api.ValidLexical(api.LexicalOSRelease, release) {
		return 0, false
	}
	minor, err := strconv.ParseUint(number, 10, 64)
	return minor, err == nil
}

func validPinEvidence(request Request, evidence Evidence) bool {
	if request.Pin == nil || evidence.State == "absent" || request.Policy == PolicyToLatest {
		return evidence.PinnedRelease == ""
	}
	return evidence.PinnedRelease == request.Release ||
		evidence.State == "pending" && evidence.PinnedRelease == ""
}

func refusals(request Request) map[string]error {
	ledger := providedledger.Refusals("update", request.Identity.Object, updateRefused.Fail)
	if request.Policy == PolicyToLatest {
		maps.Copy(ledger, latestRefusals(request))
		return ledger
	}
	result := ledger
	major, _, _ := strings.Cut(request.Release, ".")
	mismatch := "the installed system must already run RHEL " + request.Release +
		"; set spec.os.provided.updates.policy to toRelease to update it from an earlier RHEL " + major + " minor release"
	if request.Policy == PolicyToRelease {
		mismatch = "the installed system must run RHEL " + request.Release + " or an earlier RHEL " + major + " minor release"
	}
	for reason, message := range map[string]string{
		"update-release-mismatch":    mismatch,
		"update-release-unavailable": "the update repositories offer no RHEL " + request.Release + " release package to update to",
		"update-release-drift":       "the resolved package transaction would leave RHEL " + request.Release + "; provide repositories or a Satellite content view that serve that minor without newer-minor content",
		"update-repository-missing":  "a repository selected by spec.os.provided.updates.repositories is not configured on the host",
		"update-repository-drift":    "the resolved package transaction includes a package outside spec.os.provided.updates.repositories; check the host's DNF repository configuration and plugins",
		"update-package-index":       "the hosted RHEL " + request.Release + " DVD could not be read as a complete package list with SHA-256 checksums and its own redhat-release; check the host's HTTPS route to the artifact server and the DVD the profile publishes",
		"update-package-policy":      "the persistent DNF release policy could not be installed, loaded or proved; check that DNF plugins are enabled, that no other plugin of the same name exists, and that the policy files in the native DNF plugin directory are Bootwright's",
		"update-pin-unavailable":     "Subscription Manager does not offer RHEL " + request.Release + "; make a minor-release source available to the host before retrying",
		"update-pin-unproved":        "the persistent Subscription Manager release lock to RHEL " + request.Release + " could not be proved; check subscription-manager release --show and the host's subscription service before retrying",
		"update-no-repository":       "no enabled update repository supplies packages",
		"update-foreign":             "the update receipt could not be attributed to this operation",
		"update-unavailable":         "the host could not read its enabled repositories or download the update",
		"update-failed":              "the package update did not settle",
		"update-reboot":              "the host did not prove that it rebooted after updating",
	} {
		result[reason] = updateRefused.Fail(fmt.Sprintf("Machine/%s: %s", request.Identity.Object, message), "")
	}
	return result
}

func (Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := decodeBlock(block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{Reads: true, Description: retentionDescription(request.Identity.Object), Effects: effects(request)}, nil
}

func (Capability) Adopts(block reconciliation.Block) []string {
	return []string{block.Object}
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c Capability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	if !lifecycle.OffersRelaxation(c, block, machine, method) {
		return lifecycle.Removal{}, requestInvalid.Fail("the update of Machine/"+block.Object+" offers no "+method+" relaxation for Machine/"+machine, "")
	}
	removal, err := c.Removal(ctx, block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	impacts := []string{"leave the provided-host update record on " + machine + " unreleased; a later apply needs --authorize rollback=" + machine}
	return lifecycle.Removal{Description: "leave the updates of " + machine + " and their record in place, contacting nothing", Impacts: impacts, Effects: removal.Effects, Reads: true}, nil
}

func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptUntouched)}.Of(lifecycle.Prepares, block.Object), nil
}

func retentionDescription(machine string) string {
	return "retain the installed updates on " + machine + " and release its provided-host record"
}

func (Capability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "removal retains the Machine and its installed packages"}, nil
}

func (c Capability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	result, state, err := c.run(ctx, execution, "destroy", providedledger.ReleaseOperation, 3*time.Minute)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	if state != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, updateUnproved.Fail("Machine/"+execution.Block.Object+" did not prove its provided-host record released", "")
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, nil
}

func (c Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	result, state, err := c.run(ctx, execution, "observe", providedledger.InspectOperation, 2*time.Minute)
	return lifecycle.Observation{Effect: state, Outcome: reconciliation.OutcomeChanged, Evidence: result.Evidence}, err
}

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := decodeBlock(block)
	if verb != reconciliation.Apply || err != nil || len(data) == 0 {
		return lifecycle.Unresolved{}, false
	}
	subject := "the release update on Machine " + block.Object
	if _, err := reconciliation.DecodeEvidence[Evidence](data, 4096, "provided OS update"); err != nil {
		cause := lifecycle.Undecodable(subject, err)
		cause.Host = lifecycle.PlacedOn(request.Placement)
		return cause.Unresolved(), true
	}
	return lifecycle.Drifted(verb, subject, lifecycle.PlacedOn(request.Placement),
		updateUnproved.Fail("Machine/"+block.Object+" did not prove its release-scoped update and any required reboot", "check the host's installed release and boot before repeating the operation"))
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := decodeBlock(block)
	if err != nil {
		return err
	}
	mismatch := updateUnproved.Fail("Machine/"+block.Object+" holds update evidence that does not match its request", "")
	if verb != reconciliation.Apply {
		if len(data) == 0 {
			return nil
		}
		evidence, err := reconciliation.DecodeEvidence[Evidence](data, providedledger.MaxEvidence, "provided OS update")
		if err != nil || evidence.Version != EvidenceVersion || evidence.Request != block.RequestDigest || !validReleasedRecord(request, evidence, providedledger.ReleaseOperation) {
			return mismatch
		}
		return nil
	}
	evidence, err := reconciliation.DecodeEvidence[Evidence](data, 4096, "provided OS update")
	if err != nil || evidence.Version != EvidenceVersion || evidence.Request != block.RequestDigest ||
		!validReleaseEvidence(request, evidence) || evidence.Packages < 0 || !validPinEvidence(request, evidence) ||
		evidence.State != "complete" || !evidence.Postcondition || evidence.Rebooted != (evidence.Packages > 0) {
		return mismatch
	}
	return nil
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	return []capability.HostUse{{Machine: block.Object, Use: capability.Placed}}, nil
}

func effects(request Request) []reconciliation.LocatedEffect {
	root := "machine/" + request.Identity.Object + "/root"
	effects := append(providedledger.Effects(request.Identity.Object, settings), reconciliation.LocatedEffect{Class: reconciliation.EffectData, Location: root, Object: "the installed updates and their receipts", Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}})
	if request.Pin != nil && request.Policy != PolicyToLatest {
		effects = append(effects, reconciliation.LocatedEffect{Class: reconciliation.EffectHostSetting, Location: root, Object: "the persistent RHEL release lock in /etc/dnf/vars", Disposition: reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}})
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return effects
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (Capability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.Machine)
}

func (e Evidence) RecordedFlag() *bool {
	return e.Recorded
}
