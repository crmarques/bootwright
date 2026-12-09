package installation

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

const TreeKind = "MachineInstallProfile"
const TreeImplementation = "os-package-tree-v1"
const TreeEvidenceVersion = "os-package-tree-evidence-v1"

type TreeIdentity struct {
	Context     string `json:"context"`
	OwnershipID string `json:"ownershipId"`
	Profile     string `json:"profile"`
}

type TreeRequest struct {
	Area        []string             `json:"area"`
	Identity    TreeIdentity         `json:"identity"`
	Media       Media                `json:"media"`
	Placement   machineref.Placement `json:"placement"`
	Publication Publication          `json:"publication"`
	ServedRoot  string               `json:"servedRoot"`
	Server      string               `json:"server"`
	Version     string               `json:"version"`
}

func (r TreeRequest) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "package tree") }

func (r TreeRequest) SecretReferences() []string {
	return lifecycle.SecretNames(append(r.Placement.SecretReferences(), r.Publication.CertificateRef)...)
}
func DecodeTreeRequest(data []byte) (TreeRequest, error) {
	r, err := reconciliation.ThawVersion[TreeRequest](data, "package tree", TreeImplementation)
	if err != nil {
		return TreeRequest{}, err
	}
	server := path.Base(r.Server)
	consumer, owner, claimErr := artifactserver.TreePublication(r.Identity.Profile, r.Identity.OwnershipID)
	tail := "/" + consumer + "/" + owner + "/tree"
	endpoint, parseErr := url.Parse(r.Publication.URL)
	if !slices.Equal(r.Area, artifactserver.HostedArea()) || r.Server != artifactserver.ContentRoot(r.Identity.Context, server) ||
		r.ServedRoot != artifactserver.ServedRoot(r.Identity.Context, server) || claimErr != nil || r.Identity.OwnershipID == "" ||
		r.Publication.Path != r.ServedRoot+tail || parseErr != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		!strings.HasSuffix(endpoint.EscapedPath(), tail) {
		return TreeRequest{}, installRequestInvalid.Fail("the frozen package tree does not match its artifact server and context ownership", "")
	}
	return r, nil
}
func TreeContentDigest() string {
	return reconciliation.ContentDigestOf(TreeImplementation, TreeEvidenceVersion, "owned-tree-publication")
}

type TreeCapability struct {
	runner Runner
	media  MediaRecords
}

func NewTree(runner Runner) TreeCapability                             { return TreeCapability{runner: runner} }
func (c TreeCapability) WithMedia(records MediaRecords) TreeCapability { c.media = records; return c }

func (c TreeCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	if input.State == nil {
		return lifecycle.CapabilityPlan{}, installUnconfigured.Fail("package tree planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	trees, err := plannedTrees(input, catalog)
	if err != nil {
		return lifecycle.CapabilityPlan{}, err
	}
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	paths := map[string]Media{}
	var records map[string]MediaRecord
	for _, tree := range trees {
		if records == nil {
			if c.media == nil {
				return plan, installUnconfigured.Fail("package tree planning requires the media store reader", "")
			}
			if records, err = c.media.MediaRecords(ctx); err != nil {
				return plan, err
			}
		}
		request, server, err := treeRequest(catalog, input, tree, records)
		if err != nil {
			return plan, err
		}
		if other, exists := paths[request.Publication.Path]; exists && other != request.Media {
			return plan, installInputInvalid.Fail("one package tree path names conflicting source pins", "select one source per publication path")
		}
		paths[request.Publication.Path] = request.Media
		if err := appendTreePlan(&plan, catalog, input, request, server); err != nil {
			return plan, err
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

// plannedTree is one profile's hosted tree some consumer reads: an
// installation of a Machine, or a provided Machine whose RHEL minor the tree
// pins.
type plannedTree struct {
	profile     string
	media       Media
	publication Publication
}

func plannedTrees(input lifecycle.PlanInput, catalog api.Catalog) ([]plannedTree, error) {
	requests, _, err := plannedRequests(input, nil, nil, false)
	if err != nil {
		return nil, err
	}
	var trees []plannedTree
	seen := map[string]bool{}
	for _, install := range requests {
		if install.Tree == nil || seen[install.Identity.Profile] {
			continue
		}
		seen[install.Identity.Profile] = true
		trees = append(trees, plannedTree{profile: install.Identity.Profile, media: *install.TreeMedia, publication: *install.Tree})
	}
	for _, profile := range PinnedTreeProfiles(catalog) {
		if seen[profile.Name()] {
			continue
		}
		source := profile.Spec().Get("installer", "anaconda", "packageSource", "hostedTree")
		tree, err := treeFor(catalog, source, input.Context.Name, input.Context.OwnershipID, profile, &Requirements{})
		if err != nil {
			return nil, err
		}
		if server, _ := artifactserver.Selected(catalog, source.Get("artifactServerEndpoint"), profile.Identity()); server.Spec().Get("machineRef").Text() != input.Controller {
			return nil, installInputInvalid.Fail("a hosted DVD is extracted and published on the controller, and "+server.Identity()+" is placed on "+machineIdentity(server.Spec().Get("machineRef").Text()),
				"place "+server.Identity()+" on the controller Machine, or select a server placed there in spec.installer.anaconda.packageSource.hostedTree.artifactServerEndpoint on "+profile.Identity())
		}
		trees = append(trees, plannedTree{profile: profile.Name(), media: *tree.media, publication: *tree.publication})
	}
	return trees, nil
}

func treeRequest(catalog api.Catalog, input lifecycle.PlanInput, tree plannedTree, records map[string]MediaRecord) (TreeRequest, string, error) {
	profile, _ := catalog.Find(api.MachineInstallProfile, tree.profile)
	source := profile.Spec().Get("installer", "anaconda", "packageSource", "hostedTree")
	server, err := artifactserver.Selected(catalog, source.Get("artifactServerEndpoint"), profile.Identity())
	if err != nil {
		return TreeRequest{}, "", err
	}
	placement, err := artifactserver.PlacementFor(catalog, server, input.Controller)
	if err != nil {
		return TreeRequest{}, "", err
	}
	media, err := pinned(tree.media, records, profile.Identity(), "spec.installer.anaconda.packageSource.hostedTree.fromMedia", "")
	if err == nil {
		err = refusedReleaseOf(media.Name, records, profile, true, slices.ContainsFunc(PinnedTreeProfiles(catalog), func(pinned api.Object) bool { return pinned.Name() == profile.Name() }))
	}
	if err != nil {
		return TreeRequest{}, "", err
	}
	return TreeRequest{
		Area: artifactserver.HostedArea(), Identity: TreeIdentity{Context: input.Context.Name, OwnershipID: input.Context.OwnershipID, Profile: profile.Name()}, Media: media, Placement: placement, Publication: tree.publication,
		ServedRoot: artifactserver.ServedRoot(input.Context.Name, server.Name()), Server: artifactserver.ContentRoot(input.Context.Name, server.Name()), Version: TreeImplementation,
	}, server.Name(), nil
}

func appendTreePlan(plan *lifecycle.CapabilityPlan, catalog api.Catalog, input lifecycle.PlanInput, request TreeRequest, server string) error {
	canonical, err := request.Canonical()
	if err != nil {
		return err
	}
	environments := catalog.OfKind(api.Environment)
	if len(environments) != 1 {
		return installInputInvalid.Fail("package tree publication requires one Environment", "")
	}
	plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{
		ID: reconciliation.BlockIdentity("os-package-tree-", request.Identity.Profile), Description: treeDescription(input.Verb), Stage: reconciliation.StageMachines,
		Requires:  []reconciliation.ObjectRef{{Kind: "ArtifactServer", Object: server, Family: infrastructureservices.ManagedServiceFamily}},
		Exclusive: []string{infrastructureservices.PathReservationKey(request.Publication.Path).String()}, Kind: TreeKind, Object: request.Identity.Profile,
		Implementation: TreeImplementation, ContentDigest: TreeContentDigest(), Request: canonical,
		Impacts: treeImpacts(input.Verb, request),
	})
	plan.Secrets = append(plan.Secrets, request.Placement.SecretReferences()...)
	if request.Publication.CertificateRef != "" {
		plan.Secrets = append(plan.Secrets, request.Publication.CertificateRef)
	}
	if request.Placement.Local() {
		plan.Reservations = append(plan.Reservations, infrastructureservices.HostReservation{
			Context: input.Context.Name, Kind: "os-package-tree", Service: request.Identity.Profile, Keys: []string{infrastructureservices.PathReservationKey(request.Publication.Path).String()},
		})
	}
	return nil
}

func treeDescription(verb reconciliation.Verb) string {
	if verb == reconciliation.Destroy {
		return "remove the shared installation package tree"
	}
	return "publish the shared installation package tree"
}
func treeImpacts(verb reconciliation.Verb, request TreeRequest) []string {
	action := "publish-content "
	if verb == reconciliation.Destroy {
		action = "remove-content "
	}
	return []string{action + request.Publication.Path}
}
func (TreeCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	return lifecycle.Removal{Reads: true, Description: treeDescription(reconciliation.Destroy), Impacts: treeImpacts(reconciliation.Destroy, request),
		Effects: []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectRegenerable, request.Placement.Location(), "the published package tree of "+request.Identity.Profile)}}, nil
}

func (TreeCapability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}, nil
}
func (c TreeCapability) run(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.RunResult, TreeRequest, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.RunResult{}, TreeRequest{}, err
	}
	request, err := DecodeTreeRequest(execution.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, request, err
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, request, installUnconfigured.Fail("the package tree adapter is not configured", "")
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, request, err
	}
	var materials []lifecycle.MaterialFile
	var refusals map[string]error
	if operation == "apply" {
		refusals = treeRefusals(execution.Context, request)
		if request.Publication.CertificateRef != "" {
			materials = append(materials, lifecycle.MaterialFile{Name: "tree-ca", Secret: request.Publication.CertificateRef, Part: secrets.CertificatePart, Variable: "certificate"})
		}
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: TreeImplementation,
		Operation: operation, Variable: "bootwright_os_tree", Canonical: canonical, Placement: request.Placement,
		Materials: materials, Refusals: refusals, Deadline: time.Hour,
		Values: map[string]string{"creator": execution.ApplyOperation},
	}))
	return result, request, err
}

// treeRefusals are the diagnostics an apply names before it extracts anything:
// a source image that no longer has the size and SHA-256 the operation froze,
// a tree already published at the path from another image, and an artifact
// server that is not applied, whose content root the tree is published beneath.
func treeRefusals(contextName string, request TreeRequest) map[string]error {
	profile := diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.MachineInstallProfile), Name: request.Identity.Profile}
	return map[string]error{
		"media-changed-tree": changedMedia(contextName, request.Media.Name, profile),
		"tree-source-drift": failOn(installSourceChanged, profile,
			"the package tree at "+request.Publication.Path+" was extracted from another image than the "+request.Media.Name+
				" this operation froze, so it was left unchanged and nothing was published",
			"take this context back with bootwright destroy --context "+contextName+
				", which removes that tree, then run bootwright apply --context "+contextName),
		"artifact-server-not-applied": failOn(installArtifactServerNotApplied, profile,
			"the artifact server that serves the package tree at "+request.Publication.Path+
				" is not applied on this host: its private directories or its content root are missing, or the content root is not a root-owned directory only root may change, so nothing was published",
			"when the artifact server's step is not done, apply it with bootwright apply --context "+contextName+
				" --stage infrastructure-services; when it is done, its directories or content root were removed after it applied, so restore them by hand on the host as root; then repeat this apply"),
	}
}
func (c TreeCapability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "apply")
}
func (c TreeCapability) Destroy(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, execution, "destroy")
}
func (c TreeCapability) mutate(ctx context.Context, execution lifecycle.Execution, operation string) (lifecycle.Result, error) {
	result, request, err := c.run(ctx, execution, operation)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	evidence, err := decodeTreeEvidence(result.Evidence, execution.Block.RequestDigest)
	valid := err == nil && evidence.Postcondition && (operation != "destroy" || evidence.Absent) && treeEffect(evidence, request, operation == "destroy") == reconciliation.EffectCompleted
	if !usable || !valid {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, installPostconditionUnmet.Fail("the package tree adapter did not prove its postcondition", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}

const treeSubject = "the installation package tree"

func (c TreeCapability) Observe(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, false)
}
func (c TreeCapability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.observe(ctx, execution, true)
}
func (c TreeCapability) observe(ctx context.Context, execution lifecycle.Execution, removal bool) (lifecycle.Observation, error) {
	observation := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	result, request, err := c.run(ctx, execution, "observe")
	if err != nil {
		return observation, err
	}
	observation.Evidence = result.Evidence
	evidence, err := decodeTreeEvidence(result.Evidence, execution.Block.RequestDigest)
	if err != nil {
		observation.Unknown = lifecycle.Undecodable(treeSubject, err)
		return observation, nil
	}
	observation.Effect = treeEffect(evidence, request, removal)
	return observation, nil
}
func (TreeCapability) Quiescent(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "installation consumers precede their package tree in removal"}, nil
}
func (TreeCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	evidence, err := decodeTreeEvidence(data, block.RequestDigest)
	if err != nil && len(data) != 0 {
		return lifecycle.Undecodable(treeSubject, err).Unresolved(), true
	}
	if err != nil || treeEffect(evidence, request, verb == reconciliation.Destroy) != reconciliation.EffectUnknown {
		return lifecycle.Unresolved{}, false
	}
	return lifecycle.Drifted(verb, "the shared package tree", lifecycle.PlacedOn(request.Placement), installEvidenceInvalid.Fail("the tree identity differs from the frozen media source", ""))
}

func (TreeCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, data json.RawMessage) error {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return err
	}
	evidence, err := decodeTreeEvidence(data, block.RequestDigest)
	if err != nil || treeEffect(evidence, request, verb == reconciliation.Destroy) == reconciliation.EffectUnknown {
		return installEvidenceInvalid.Fail("the package tree evidence of "+request.Identity.Profile+" names another request, version or source than the block froze", "")
	}
	return nil
}

func (TreeCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	request, err := DecodeTreeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	if request.Placement.Local() || request.Placement.Machine == "" {
		return []capability.HostUse{}, nil
	}
	return []capability.HostUse{{Machine: request.Placement.Machine, Use: capability.Placed}}, nil
}

func (TreeCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (TreeCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.MachineInstallProfile)
}
