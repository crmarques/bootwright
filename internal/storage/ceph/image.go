package ceph

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

const ImageImplementation = "storage-ceph-image-v1"
const ImageVersion = "ceph-image-v1"
const maxImageEvidence = 16384

type AuxiliaryImage struct {
	Base  string `json:"base"`
	Image string `json:"image"`
	Name  string `json:"name"`
	Tag   string `json:"tag"`
}

type AuxiliaryEvidence struct {
	Base     string `json:"base"`
	Digest   string `json:"digest"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Tag      string `json:"tag"`
}

type ImageRequest struct {
	Auxiliary              []AuxiliaryImage `json:"auxiliary,omitempty"`
	Base                   string           `json:"base"`
	Budgets                ImageBudgets     `json:"budgets"`
	Cluster                string           `json:"cluster"`
	Controller             string           `json:"controller"`
	Image                  string           `json:"image"`
	Registry               string           `json:"registry"`
	RegistryRef            string           `json:"registryRef"`
	RegistryTrustBundleRef string           `json:"registryTrustBundleRef,omitempty"`
	Release                string           `json:"release"`
	Tag                    string           `json:"tag"`
	Version                string           `json:"version"`
}

func (r ImageRequest) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "Ceph image") }

func (r ImageRequest) SecretReferences() []string {
	return lifecycle.SecretNames(r.RegistryRef, r.RegistryTrustBundleRef)
}
func DecodeImageRequest(data []byte) (ImageRequest, error) {
	r, err := reconciliation.ThawVersion[ImageRequest](data, "Ceph image", ImageVersion)
	if err != nil {
		return ImageRequest{}, err
	}
	if r.Cluster == "" || r.Controller == "" || r.RegistryRef == "" || !strings.HasPrefix(r.Base, r.Registry+"/") || !cephcluster.NativeVersion(r.Release) || r.Base == "" || !validSelection(r.Base, r.Tag, r.Image) || !validAuxiliary(r) {
		return ImageRequest{}, cephRequestInvalid.Fail("the frozen Ceph image request has inconsistent coordinates", "")
	}
	return r, nil
}

func validSelection(base, tag, image string) bool {
	return cephcluster.NativeVersion(tag) && image == base+":"+tag || tag == "" && strings.HasPrefix(image, base+"@") && ValidImageDigest(strings.TrimPrefix(image, base+"@"))
}

func resolvesAuthored(authored, image string) bool {
	if strings.Contains(authored, "@") {
		return image == authored
	}
	tag := strings.LastIndex(authored, ":")
	if tag <= strings.LastIndex(authored, "/") {
		return false
	}
	digest, pinned := strings.CutPrefix(image, authored[:tag]+"@")
	return pinned && ValidImageDigest(digest)
}

func validAuxiliary(r ImageRequest) bool {
	if len(r.Auxiliary) > len(AuxiliaryNames) {
		return false
	}
	previous := -1
	for _, a := range r.Auxiliary {
		at := slices.Index(AuxiliaryNames, a.Name)
		if at <= previous || !strings.HasPrefix(a.Base, r.Registry+"/") || !validSelection(a.Base, a.Tag, a.Image) {
			return false
		}
		previous = at
	}
	return true
}

func ImageContentDigest() string {
	d := sha256.Sum256([]byte(ImageImplementation + "\x00" + ImageVersion + "\x00" + "selected-artifact-manifest-v1"))
	return hex.EncodeToString(d[:])
}

func ImageBlockID(cluster string) string { return reconciliation.BlockIdentity("ceph-image-", cluster) }

type ImageEvidence struct {
	Absent        bool                `json:"absent,omitempty"`
	Auxiliary     []AuxiliaryEvidence `json:"auxiliary,omitempty"`
	Base          string              `json:"base,omitempty"`
	Digest        string              `json:"digest,omitempty"`
	Platform      string              `json:"platform,omitempty"`
	Postcondition bool                `json:"postcondition"`
	Release       string              `json:"release,omitempty"`
	Request       string              `json:"request"`
	Tag           string              `json:"tag,omitempty"`
}

func decodeImageEvidence(data []byte, digest string) (ImageEvidence, error) {
	evidence, err := reconciliation.DecodeEvidence[ImageEvidence](data, maxImageEvidence, "Ceph image")
	if err != nil {
		return ImageEvidence{}, err
	}
	if digest == "" || evidence.Request != digest {
		return ImageEvidence{}, cephEvidenceMismatch.Fail("Ceph image evidence names another request", "")
	}
	return evidence, nil
}

func imageDigestMismatch() error {
	return cephImageInvalid.Fail("the resolved Ceph image or an auxiliary image does not match its authored digest (image-digest-mismatch)", "select the digest of the intended linux/amd64 manifest")
}

func selectedResolution(e ImageEvidence, r ImageRequest) bool {
	if e.Absent || !e.Postcondition || e.Release != r.Release || e.Base != r.Base || e.Tag != r.Tag || e.Platform != PinnedPlatform || !ValidImageDigest(e.Digest) || len(e.Auxiliary) != len(r.Auxiliary) {
		return false
	}
	for i, a := range r.Auxiliary {
		child := e.Auxiliary[i]
		if child.Name != a.Name || child.Base != a.Base || child.Tag != a.Tag || child.Platform != PinnedPlatform || !ValidImageDigest(child.Digest) {
			return false
		}
	}
	return true
}

func authoredMatches(e ImageEvidence, r ImageRequest) bool {
	if authored, digest := strings.CutPrefix(r.Image, r.Base+"@"); digest && authored != e.Digest {
		return false
	}
	for i, a := range r.Auxiliary {
		if authored, digest := strings.CutPrefix(a.Image, a.Base+"@"); digest && authored != e.Auxiliary[i].Digest {
			return false
		}
	}
	return true
}

func resolution(e ImageEvidence, r ImageRequest) error {
	if !selectedResolution(e, r) {
		return cephEvidenceMismatch.Fail("the resolved image is not the linux/amd64 manifest of the selected artifact", "")
	}
	if !authoredMatches(e, r) {
		return imageDigestMismatch()
	}
	return nil
}

func imageEffect(e ImageEvidence, r ImageRequest, removal bool) reconciliation.EffectState {
	resolved := e.Base != "" || e.Digest != "" || e.Platform != "" || e.Release != "" || e.Tag != "" || len(e.Auxiliary) != 0
	switch {
	case e.Absent && (resolved || !e.Postcondition):
		return reconciliation.EffectUnknown
	case e.Absent && removal:
		return reconciliation.EffectCompleted
	case e.Absent:
		return reconciliation.EffectNoEffect
	case resolution(e, r) != nil:
		return reconciliation.EffectUnknown
	case removal:
		return reconciliation.EffectNoEffect
	}
	return reconciliation.EffectCompleted
}

type ImageRoute func(string, []lifecycle.BlockEvidence) (prerequisites.SetupEgress, error)

type ImageCapability struct {
	runner Runner
	route  ImageRoute
}

func NewImage(runner Runner) ImageCapability { return ImageCapability{runner: runner} }

func (c ImageCapability) WithRoute(route ImageRoute) ImageCapability {
	c.route = route
	return c
}

var _ lifecycle.NothingLive = ImageCapability{}

func imageDescription(verb reconciliation.Verb, cluster, image string) (string, []string) {
	if verb == reconciliation.Destroy {
		return "release the resolved Ceph image of " + cluster, []string{}
	}
	return "resolve the selected Ceph image of " + cluster, []string{"resolve-image " + image}
}

func (c ImageCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("Ceph planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.CephCluster) {
		r, err := planDerivation(input).base(catalog, object)
		if err != nil {
			return plan, err
		}
		base, tag := object.Spec().Get("image", "base").Text(), object.Spec().Get("image", "version").Text()
		if ValidImageDigest(tag) {
			tag = ""
		}
		request := ImageRequest{Version: ImageVersion, Budgets: imageBudgets, Cluster: r.Cluster, Controller: input.Controller, Release: r.Release, Base: base, Tag: tag, Image: r.Image, Registry: r.Registry, RegistryRef: r.RegistryRef, RegistryTrustBundleRef: r.RegistryTrustBundleRef}
		if request.Auxiliary, err = authoredAuxiliary(catalog, object); err != nil {
			return plan, err
		}
		canonical, err := request.Canonical()
		if err != nil {
			return plan, err
		}
		description, impacts := imageDescription(input.Verb, r.Cluster, r.Image)
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: ImageBlockID(r.Cluster), Description: description, Stage: reconciliation.StageClusters, Impacts: impacts,
			Kind: string(api.CephCluster), Object: r.Cluster, Implementation: ImageImplementation, ContentDigest: ImageContentDigest(), Request: canonical})
		plan.Secrets = append(plan.Secrets, r.RegistryRef)
		if r.RegistryTrustBundleRef != "" {
			plan.Secrets = append(plan.Secrets, r.RegistryTrustBundleRef)
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (ImageCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Removal{}, err
	}
	r, err := DecodeImageRequest(block.Request)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	description, impacts := imageDescription(reconciliation.Destroy, r.Cluster, r.Image)
	return lifecycle.Removal{Reads: false, Description: description, Impacts: impacts,
		TakesNoAction: true}, nil
}

func (ImageCapability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}, nil
}

func imageRefusals() map[string]error {
	out := map[string]error{"image-digest-mismatch": imageDigestMismatch()}
	for _, reason := range []string{"request", "artifact", "material", "discovery", "timeout", "unknown", "adapter-exception"} {
		out[reason] = cephBoundaryUnproved.Fail("the selected Ceph image resolution refused its "+reason+" boundary", "inspect the attempt's adapter output, then apply again; resolution changes nothing")
	}
	return out
}

func imageRegistryMaterial(e lifecycle.Execution, name, registry string) (secrets.Material, error) {
	user, err := materialPart(e.Material, name, secrets.UsernamePart)
	if err != nil {
		return secrets.Material{}, err
	}
	defer clear(user)
	password, err := materialPart(e.Material, name, secrets.PasswordPart)
	if err != nil {
		return secrets.Material{}, err
	}
	defer clear(password)
	data, err := json.Marshal(map[string]string{"url": registry, "username": string(user), "password": string(password)})
	if err != nil {
		return secrets.Material{}, err
	}
	defer clear(data)
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: data}), nil
}

func (c ImageCapability) run(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.RunResult, ImageRequest, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.RunResult{}, ImageRequest{}, err
	}
	r, err := DecodeImageRequest(e.Block.Request)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	if e.Block.Kind != string(api.CephCluster) || e.Block.Object != r.Cluster {
		return lifecycle.RunResult{}, r, cephRequestInvalid.Fail("Ceph image request does not match its frozen resource identity", "")
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, r, cephUnconfigured.Fail("the Ceph image adapter is not configured", "")
	}
	bound, err := imageBound(r)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	canonical, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	var files []lifecycle.MaterialFile
	var values map[string]string
	if operation == "apply" {
		if c.route == nil {
			return lifecycle.RunResult{}, r, cephUnconfigured.Fail("the Ceph image acquisition route proof is not configured", "use the composed controller capability")
		}
		route, err := c.route(r.Controller, e.ApplyProved)
		if err != nil {
			return lifecycle.RunResult{}, r, err
		}
		routeJSON, err := json.Marshal(route)
		if err != nil {
			return lifecycle.RunResult{}, r, err
		}
		values = map[string]string{"egress": string(routeJSON)}
		registry, err := imageRegistryMaterial(e, r.RegistryRef, r.Registry)
		if err != nil {
			return lifecycle.RunResult{}, r, err
		}
		defer registry.Clear()
		e.Material = maps.Clone(e.Material)
		e.Material[registryMaterial] = registry
		trust, err := registryTrustFile(e, r.RegistryTrustBundleRef)
		if err != nil {
			return lifecycle.RunResult{}, r, err
		}
		files = append([]lifecycle.MaterialFile{{Name: "registry", Secret: registryMaterial, Part: secrets.ValuePart, Variable: "registryJSON"}}, trust...)
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(e, lifecycle.Invocation{Implementation: ImageImplementation, Operation: operation, Variable: "bootwright_ceph_image", Canonical: canonical,
		Placement: machine.Placement{Connection: machine.ConnectionLocal, Machine: r.Controller}, Materials: files, Values: values, Refusals: imageRefusals(), TransportRefusals: []string{"discovery", "timeout"}, NativeErrors: true, Deadline: bound.Deadline()}))
	return result, r, err
}

func (c ImageCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, e, "apply")
}
func (ImageCapability) Destroy(_ context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, lifecycle.DeclaredRemovalDefect(e.Block)
}
func (c ImageCapability) mutate(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.Result, error) {
	result, r, err := c.run(ctx, e, operation)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	evidence, err := decodeImageEvidence(result.Evidence, e.Block.RequestDigest)
	if err == nil && operation == "apply" && selectedResolution(evidence, r) && !authoredMatches(evidence, r) {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, imageDigestMismatch()
	}
	if !usable || err != nil || !evidence.Postcondition || imageEffect(evidence, r, operation == "destroy") != reconciliation.EffectCompleted {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("the Ceph image resolution did not prove its postcondition", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}

const imageSubject = "the selected Ceph image resolution"

func (c ImageCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	result, r, err := c.run(ctx, e, "observe")
	if err != nil {
		return unknown, err
	}
	unknown.Evidence = result.Evidence
	evidence, err := decodeImageEvidence(result.Evidence, e.Block.RequestDigest)
	if err != nil {
		unknown.Unknown = lifecycle.Undecodable(imageSubject, err)
		return unknown, nil
	}
	return lifecycle.Observation{Effect: imageEffect(evidence, r, false), Evidence: result.Evidence}, nil
}

func (ImageCapability) ObserveRemoval(_ context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, lifecycle.DeclaredRemovalDefect(e.Block)
}

func (ImageCapability) RecordProves(record lifecycle.BlockEvidence) bool {
	block, data := record.Block, record.Evidence
	r, err := DecodeImageRequest(block.Request)
	if err != nil {
		return false
	}
	evidence, err := decodeImageEvidence(data, block.RequestDigest)
	return err == nil && evidence.Postcondition && imageEffect(evidence, r, false) == reconciliation.EffectCompleted
}

func (ImageCapability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "a resolved image reference holds nothing in use"}, nil
}

func (ImageCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeImageRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	evidence, err := decodeImageEvidence(data, block.RequestDigest)
	if err != nil && len(data) != 0 {
		return lifecycle.Undecodable(imageSubject, err).Unresolved(), true
	}
	if err != nil || imageEffect(evidence, r, verb == reconciliation.Destroy) != reconciliation.EffectUnknown {
		return lifecycle.Unresolved{}, false
	}
	refused := resolution(evidence, r)
	if refused == nil {
		refused = cephEvidenceMismatch.Fail("the resolution reported a partial or contradictory result", "")
	}
	return lifecycle.Drifted(verb, "the selected Ceph image resolution", "Machine "+r.Controller, refused)
}

func provedResolution(proofs []lifecycle.BlockEvidence, cluster string) (ImageRequest, ImageEvidence, error) {
	found := false
	var request ImageRequest
	var resolved ImageEvidence
	for _, proof := range proofs {
		if !completedApply(proof, string(api.CephCluster), cluster, ImageImplementation) {
			continue
		}
		if found {
			return ImageRequest{}, ImageEvidence{}, cephRecordsMissing.Fail("the Ceph image has ambiguous resolution proofs", "")
		}
		r, err := DecodeImageRequest(proof.Block.Request)
		if err != nil || r.Cluster != cluster {
			return ImageRequest{}, ImageEvidence{}, cephProofMismatch.Fail("the Ceph image resolution proof names another request", "")
		}
		evidence, err := decodeImageEvidence(proof.Evidence, proof.Block.RequestDigest)
		if err != nil {
			return ImageRequest{}, ImageEvidence{}, cephRecordsMissing.Fail("the Ceph image resolution proof is unreadable", "")
		}
		if err := resolution(evidence, r); err != nil {
			return ImageRequest{}, ImageEvidence{}, err
		}
		found, request, resolved = true, r, evidence
	}
	if !found {
		return ImageRequest{}, ImageEvidence{}, cephRecordsMissing.Fail("Ceph lacks its original apply's image resolution proof", "")
	}
	return request, resolved, nil
}

func ProvedImage(proofs []lifecycle.BlockEvidence, cluster, authored string) (string, error) {
	r, evidence, err := provedResolution(proofs, cluster)
	if err != nil {
		return "", err
	}
	if r.Image != authored {
		return "", cephProofMismatch.Fail("the Ceph image resolution proof was resolved for another authored image", "")
	}
	return r.Base + "@" + evidence.Digest, nil
}

func ProvedAuxiliaryImages(proofs []lifecycle.BlockEvidence, cluster string, authored []AuxiliaryReference) ([]AuxiliaryReference, error) {
	r, evidence, err := provedResolution(proofs, cluster)
	if err != nil {
		return nil, err
	}
	if len(r.Auxiliary) != len(authored) {
		return nil, auxiliarySetMismatch()
	}
	if len(authored) == 0 {
		return nil, nil
	}
	out := make([]AuxiliaryReference, 0, len(authored))
	for i, a := range r.Auxiliary {
		if a.Name != authored[i].Name || a.Image != authored[i].Image {
			return nil, auxiliarySetMismatch()
		}
		out = append(out, AuxiliaryReference{Name: a.Name, Image: a.Base + "@" + evidence.Auxiliary[i].Digest})
	}
	return out, nil
}

func auxiliarySetMismatch() error {
	return cephProofMismatch.Fail("the Ceph image resolution proof was resolved for another authored auxiliary image set", "")
}

func auxiliaryImage(name, base, version, registryURL string) (AuxiliaryImage, error) {
	if base != registryURL && !strings.HasPrefix(base, registryURL+"/") {
		return AuxiliaryImage{}, cephImageInvalid.Fail("the auxiliary image "+name+" is not beneath the Entitlement registry "+registryURL, "set spec.images."+name+".base to a repository beneath the Entitlement registry.url")
	}
	if ValidImageDigest(version) {
		return AuxiliaryImage{Name: name, Base: base, Image: base + "@" + version}, nil
	}
	if !cephcluster.NativeVersion(version) {
		return AuxiliaryImage{}, cephImageInvalid.Fail("the auxiliary image "+name+" names neither a tag nor a sha256 digest", "set spec.images."+name+".version to a tag or a sha256 digest")
	}
	return AuxiliaryImage{Name: name, Base: base, Image: base + ":" + version, Tag: version}, nil
}

func authoredAuxiliary(c api.Catalog, cluster api.Object) ([]AuxiliaryImage, error) {
	spec := cluster.Spec()
	ent, _ := c.Find(api.Entitlement, spec.Get("entitlementRef").Text())
	registryURL := ent.Spec().Get("registry", "url").Text()
	var out []AuxiliaryImage
	for _, name := range AuxiliaryNames {
		image := spec.Get("images", name)
		if !image.Present() {
			continue
		}
		a, err := auxiliaryImage(name, image.Get("base").Text(), image.Get("version").Text(), registryURL)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (ImageCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	if _, err := DecodeImageRequest(block.Request); err != nil {
		return nil, err
	}
	return []capability.HostUse{}, nil
}

func (ImageCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func (ImageCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephCluster)
}

func imageBound(r ImageRequest) (lifecycle.Bound, error) {
	if r.Budgets.RunSeconds <= 0 {
		return lifecycle.Bound{}, budgetsInvalid("the Ceph image request of CephCluster " + r.Cluster)
	}
	return lifecycle.Bound{Work: seconds(r.Budgets.RunSeconds), Ceiling: lifecycle.MaxDeadline, Count: 1, Unit: "image resolutions", Each: seconds(r.Budgets.RunSeconds)}, nil
}

func (ImageCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeImageRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	return imageBound(r)
}
