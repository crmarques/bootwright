package ceph

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	SMBImplementation  = "storage-ceph-smb-v1"
	SMBVersion         = "ceph-smb-v1"
	SMBEvidenceVersion = "ceph-smb-evidence-v1"
	SMBManagerModule   = "smb"
)

func SMBContentDigest() string {
	return reconciliation.ContentDigestOf(SMBImplementation, SMBVersion, SMBEvidenceVersion, PhysicalRetirementImplementation, "disjoint-ceph-journal-keys-v1", RegistryRefreshRule, "remote-run-lease-v1")
}

func SMBBlockID(object string) string { return reconciliation.BlockIdentity("ceph-smb-", object) }

type SMBBinding struct {
	Path      string `json:"path"`
	SecretRef string `json:"secretRef"`
}

type SMBImage struct {
	Image string `json:"image"`
	Name  string `json:"name"`
}

type SMBService struct {
	Clustered bool     `json:"clustered"`
	Hosts     []string `json:"hosts"`
	Name      string   `json:"name"`
}

type SMBRequest struct {
	Bindings       []SMBBinding    `json:"bindings"`
	Budgets        CallBudgets     `json:"budgets"`
	Cluster        string          `json:"cluster"`
	ClusterIDs     []string        `json:"clusterIDs,omitempty"`
	Controller     string          `json:"controller"`
	HostSecretRefs []string        `json:"hostSecretRefs"`
	ID             string          `json:"id"`
	Images         []SMBImage      `json:"images,omitempty"`
	Machines       []string        `json:"machines"`
	Native         json.RawMessage `json:"native"`
	Object         string          `json:"object"`
	RegistryRef    string          `json:"registryRef"`
	ResourceType   string          `json:"resourceType"`
	Scope          json.RawMessage `json:"scope,omitempty"`
	Service        *SMBService     `json:"service,omitempty"`
	Version        string          `json:"version"`
}

var smbIdentityLeaves = map[string]string{api.SMBCluster: "cluster_id", api.SMBShare: "share_id", api.SMBJoinAuth: "auth_id", api.SMBUsersGroups: "users_groups_id"}

var smbSubjects = map[string]string{api.SMBCluster: "SMB cluster", api.SMBShare: "SMB share", api.SMBJoinAuth: "SMB join auth", api.SMBUsersGroups: "SMB users and groups"}

var smbUserPassword = regexp.MustCompile(`\A/values/users/(?:0|[1-9][0-9]{0,3})/password\z`)

func (r SMBRequest) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "Ceph SMB") }

func (r SMBRequest) SecretReferences() []string {
	references := append(slices.Clone(r.HostSecretRefs), r.RegistryRef)
	for _, binding := range r.Bindings {
		references = append(references, binding.SecretRef)
	}
	return lifecycle.SecretNames(references...)
}

func DecodeSMBRequest(data []byte) (SMBRequest, error) {
	r, err := reconciliation.ThawVersion[SMBRequest](data, "Ceph SMB", SMBVersion)
	if err != nil {
		return SMBRequest{}, err
	}
	if !r.consistent() {
		return SMBRequest{}, cephRequestInvalid.Fail("the frozen Ceph SMB request is inconsistent", "")
	}
	return r, nil
}

func strictlySorted(values []string) bool {
	for i, value := range values {
		if value == "" || i > 0 && values[i-1] >= value {
			return false
		}
	}
	return len(values) != 0
}

func (r SMBRequest) nativeLeaf(name string) string {
	members, err := reconciliation.Thaw[map[string]json.RawMessage](r.Native, "Ceph SMB native")
	if err != nil {
		return ""
	}
	value, err := reconciliation.Thaw[string](members[name], "Ceph SMB native member")
	if err != nil {
		return ""
	}
	return value
}

func (r SMBRequest) consistent() bool {
	leaf, known := smbIdentityLeaves[r.ResourceType]
	if !known || r.Cluster == "" || r.Controller == "" || r.Object == "" || r.ID == "" || r.RegistryRef == "" || len(r.Scope) != 0 || !reconciliation.ValidSegment(r.Object) ||
		!strictlySorted(r.Machines) || !strictlySorted(r.HostSecretRefs) || r.Bindings == nil || canonicaljson.ProveObject(r.Native) != nil || r.nativeLeaf("resource_type") != r.ResourceType || r.nativeLeaf(leaf) != r.ID {
		return false
	}
	switch r.ResourceType {
	case api.SMBCluster, api.SMBShare:
		return len(r.Bindings) == 0 && r.serviceConsistent() && r.imagesConsistent()
	case api.SMBJoinAuth:
		return r.Service == nil && len(r.ClusterIDs) == 0 && len(r.Images) == 0 && len(r.Bindings) == 1 && r.Bindings[0].Path == "/auth/password" && r.Bindings[0].SecretRef != ""
	}
	return r.Service == nil && len(r.ClusterIDs) == 0 && len(r.Images) == 0 && r.usersBindings()
}

func (r SMBRequest) serviceConsistent() bool {
	if r.Service == nil || !strictlySorted(r.ClusterIDs) || !strictlySorted(r.Service.Hosts) {
		return false
	}
	id, named := strings.CutPrefix(r.Service.Name, "smb.")
	own := r.ID
	if r.ResourceType == api.SMBShare {
		own = r.nativeLeaf("cluster_id")
	}
	return named && slices.Contains(r.ClusterIDs, id) && id == own
}

func (r SMBRequest) imagesConsistent() bool {
	if len(r.Images) == 0 {
		return true
	}
	return len(r.Images) == 2 && r.Images[0].Name == "samba" && r.Images[1].Name == "samba_metrics" && r.Images[0].Image != "" && r.Images[1].Image != ""
}

func (r SMBRequest) usersBindings() bool {
	for i, b := range r.Bindings {
		if b.SecretRef == "" || !smbUserPassword.MatchString(b.Path) || i > 0 && r.Bindings[i-1].Path >= b.Path {
			return false
		}
	}
	return len(r.Bindings) != 0
}

func smbSubject(r SMBRequest) string {
	return smbSubjects[r.ResourceType] + " " + r.ID + " of " + r.Object
}

func smbRemoval(verb reconciliation.Verb, r SMBRequest) lifecycle.Removal {
	if verb == reconciliation.Destroy {
		return retiringRemoval(smbRetiring(r))
	}
	return lifecycle.Removal{Description: "realize Ceph " + smbSubject(r), Impacts: []string{"realize Ceph " + smbSubject(r)}, Reads: true}
}

func smbRetiring(r SMBRequest) cephRetiring {
	return cephRetiring{subject: smbSubject(r), clusters: []string{r.Cluster}, machines: r.Machines, class: reconciliation.EffectData, object: "Ceph " + smbSubject(r),
		pending: pendingOf([]string{r.Cluster}, r.Machines), access: "SMB resource " + r.Object + ", whose shares and logins serve SMB clients", reads: true,
		keptDescription: "take back Ceph SMB resource " + r.Object + " of " + r.Cluster + " with its cluster's teardown from its kept hosts",
		keptImpacts:     []string{"take back SMB resource " + r.Object + " with the cluster", keptWithCluster}}
}

func (c SMBCapability) removal() cephRemoval {
	retire, observe := recordedRetirement(c.retirement)
	return cephRemoval{retiring: func(block reconciliation.Block) (cephRetiring, error) {
		r, err := DecodeSMBRequest(block.Request)
		return smbRetiring(r), err
	}, identity: identityOf(c.identity), retire: retire, observe: observe}
}

var smbNativeOptions = api.NativeOptions{Numbers: api.NumberInteger, RefuseAbsent: true}

func smbNative(c api.Catalog, cluster, object api.Object) (json.RawMessage, error) {
	native := object.Spec().Get("native")
	value, err := native.NativeChecked(smbNativeOptions)
	document, mapped := value.(map[string]any)
	if err != nil || !mapped {
		return nil, cephUnsupportedService.Fail("CephSMBResource "+object.Name()+" holds a native value Bootwright cannot freeze", "write spec.native as a mapping holding only strings, integers, booleans, lists and mappings")
	}
	switch native.Get("resource_type").Text() {
	case api.SMBCluster:
		hosts, err := serviceHosts(cluster, native)
		if err != nil {
			return nil, err
		}
		slices.Sort(hosts)
		placement := map[string]any{"hosts": hosts}
		if n, ok := native.Get("placement", "count").Int64(); ok {
			placement["count"] = n
		}
		if n, ok := native.Get("placement", "count_per_host").Int64(); ok {
			placement["count_per_host"] = n
		}
		document["placement"] = placement
	case api.SMBShare:
		cephfs, _ := document["cephfs"].(map[string]any)
		if cephfs == nil {
			cephfs = map[string]any{}
		}
		cephfs["volume"] = object.Spec().Get("filesystemRef").Text()
		if ref := object.Spec().Get("subvolumeRef").Text(); ref != "" {
			subvolume, _ := c.Find(api.CephSubvolume, ref)
			cephfs["volume"], cephfs["subvolume"] = subvolume.Spec().Get("filesystemRef").Text(), subvolume.Name()
			if group := subvolume.Spec().Get("group").Text(); group != "" {
				cephfs["subvolumegroup"] = group
			}
		}
		document["cephfs"] = cephfs
	}
	return json.Marshal(document)
}

func smbClustered(native api.Value) bool {
	switch native.Get("clustering").Text() {
	case "always":
		return true
	case "never":
		return false
	}
	count, ok := native.Get("placement", "count").Int64()
	return !ok || count != 1
}

func smbServiceOf(cluster, smbCluster api.Object) (*SMBService, error) {
	native := smbCluster.Spec().Get("native")
	hosts, err := serviceHosts(cluster, native)
	if err != nil {
		return nil, err
	}
	slices.Sort(hosts)
	return &SMBService{Clustered: smbClustered(native), Hosts: hosts, Name: "smb." + native.Get("cluster_id").Text()}, nil
}

func smbClusterIDs(c api.Catalog, cluster string) []string {
	ids := []string{}
	for _, object := range clusterSMBResources(c, cluster) {
		if object.Spec().Get("native", "resource_type").Text() == api.SMBCluster {
			ids = append(ids, object.Spec().Get("native", "cluster_id").Text())
		}
	}
	slices.Sort(ids)
	return ids
}

func smbDelegated(c api.Catalog, cluster api.Object) ([]DelegatedService, error) {
	var out []DelegatedService
	for _, object := range clusterSMBResources(c, cluster.Name()) {
		if object.Spec().Get("native", "resource_type").Text() != api.SMBCluster {
			continue
		}
		service, err := smbServiceOf(cluster, object)
		if err != nil {
			return nil, err
		}
		out = append(out, DelegatedService{Name: service.Name, Hosts: service.Hosts})
	}
	return out, nil
}

func smbImages(auxiliary []AuxiliaryReference) []SMBImage {
	var images []SMBImage
	for _, a := range auxiliary {
		if a.Name == "samba" || a.Name == "samba_metrics" {
			images = append(images, SMBImage{Image: a.Image, Name: a.Name})
		}
	}
	return images
}

func smbRequest(c api.Catalog, object api.Object, base Request, controller string) (SMBRequest, error) {
	spec := object.Spec()
	rt := spec.Get("native", "resource_type").Text()
	cluster, _ := c.Find(api.CephCluster, base.Cluster)
	r := SMBRequest{Version: SMBVersion, Budgets: coreBudgets.calls(), Object: object.Name(), Cluster: base.Cluster, Controller: controller, ResourceType: rt, ID: spec.Get("native", smbIdentityLeaves[rt]).Text(),
		HostSecretRefs: hostSecretRefs(base.Hosts), Machines: requestMachines(base), RegistryRef: base.RegistryRef, Bindings: []SMBBinding{}}
	native, err := smbNative(c, cluster, object)
	if err != nil {
		return SMBRequest{}, err
	}
	r.Native = native
	switch rt {
	case api.SMBJoinAuth, api.SMBUsersGroups:
		for _, binding := range spec.Get("secrets").Items() {
			r.Bindings = append(r.Bindings, SMBBinding{Path: binding.Get("path").Text(), SecretRef: binding.Get("secretRef").Text()})
		}
		slices.SortFunc(r.Bindings, func(a, b SMBBinding) int { return strings.Compare(a.Path, b.Path) })
	case api.SMBCluster, api.SMBShare:
		smbCluster := object
		if rt == api.SMBShare {
			smbCluster, _ = c.Find(api.CephSMBResource, spec.Get("smbClusterRef").Text())
		}
		if r.Service, err = smbServiceOf(cluster, smbCluster); err != nil {
			return SMBRequest{}, err
		}
		r.ClusterIDs, r.Images = smbClusterIDs(c, base.Cluster), smbImages(base.Auxiliary)
	}
	return r, nil
}

func smbRequires(spec api.Value, rt string) []reconciliation.ObjectRef {
	requires := []reconciliation.ObjectRef{}
	switch rt {
	case api.SMBShare:
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephSMBResource), Object: spec.Get("smbClusterRef").Text(), Family: SMBFamily})
		if ref := spec.Get("subvolumeRef").Text(); ref != "" {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephSubvolume), Object: ref, Family: CoreFamily})
		} else {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephFilesystem), Object: spec.Get("filesystemRef").Text(), Family: CoreFamily})
		}
	case api.SMBCluster:
		for _, member := range spec.Get("resourceRefs").Strings() {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephSMBResource), Object: member, Family: SMBFamily})
		}
	}
	slices.SortFunc(requires, func(a, b reconciliation.ObjectRef) int {
		return strings.Compare(a.Kind+"/"+a.Object, b.Kind+"/"+b.Object)
	})
	return slices.Compact(requires)
}

type SMBCapability struct {
	runner Runner
	proofs DependencyProofs
}

func NewSMB(runner Runner) SMBCapability { return SMBCapability{runner: runner} }

func (c SMBCapability) WithProofs(proofs DependencyProofs) SMBCapability {
	c.proofs = proofs
	return c
}

func (c SMBCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("Ceph planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.CephSMBResource) {
		definition, secrets, err := smbDefinition(catalog, object, input)
		if err != nil {
			return plan, err
		}
		plan.Definitions = append(plan.Definitions, definition)
		plan.Secrets = append(plan.Secrets, secrets...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func smbDefinition(c api.Catalog, object api.Object, input lifecycle.PlanInput) (reconciliation.BlockDefinition, []string, error) {
	cluster, _ := c.Find(api.CephCluster, object.Spec().Get("clusterRef").Text())
	base, err := planDerivation(input).base(c, cluster)
	if err != nil {
		return reconciliation.BlockDefinition{}, nil, err
	}
	r, err := smbRequest(c, object, base, input.Controller)
	if err != nil {
		return reconciliation.BlockDefinition{}, nil, err
	}
	canonical, err := r.Canonical()
	if err != nil {
		return reconciliation.BlockDefinition{}, nil, err
	}
	if _, err := DecodeSMBRequest(canonical); err != nil {
		return reconciliation.BlockDefinition{}, nil, err
	}
	removal := smbRemoval(input.Verb, r)
	requires := append(smbRequires(object.Spec(), r.ResourceType), clusterNeed(r.Cluster, RootFacet), clusterNeed(r.Cluster, ImageFamily), clusterNeed(r.Cluster, SettingsFacet))
	secrets := r.SecretReferences()
	return reconciliation.BlockDefinition{ID: SMBBlockID(object.Name()), Description: removal.Description, Stage: reconciliation.StageClusters, Requires: requires,
		Dependencies: []string{}, Exclusive: exclusiveFor("smb", Request{Cluster: r.Cluster}), Throttle: ThrottleKey(r.Cluster), Impacts: removal.Impacts, Kind: string(api.CephSMBResource), Object: object.Name(),
		Implementation: SMBImplementation, ContentDigest: SMBContentDigest(), Request: canonical}, secrets, nil
}

func (c SMBCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().Removal(ctx, block)
}

func (SMBCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	r, err := DecodeSMBRequest(block.Request)
	facts := lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Bound: true, OnlineRemoval: true, KeptOnline: true, OnlineKept: r.Machines}
	if err != nil {
		return facts, err
	}
	facts.Hosts = lifecycle.LinkHosts(lifecycle.RunsOn, slices.Clone(r.Machines))
	return facts, nil
}

func (SMBCapability) identity(ctx context.Context, e lifecycle.Execution) (SMBRequest, error) {
	if err := ctx.Err(); err != nil {
		return SMBRequest{}, err
	}
	r, err := DecodeSMBRequest(e.Block.Request)
	if err != nil {
		return SMBRequest{}, err
	}
	if e.Block.Kind != string(api.CephSMBResource) || e.Block.Object != r.Object || e.Block.ID != SMBBlockID(r.Object) {
		return SMBRequest{}, cephRequestInvalid.Fail("Ceph SMB request does not match its frozen resource identity", "")
	}
	if e.ApplyOperation == "" {
		return SMBRequest{}, cephRecordsMissing.Fail("Ceph SMB requires the immutable original apply identity", "")
	}
	return r, nil
}

func (c SMBCapability) prepare(ctx context.Context, e lifecycle.Execution) (SMBRequest, ProvedClusterScope, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return SMBRequest{}, ProvedClusterScope{}, err
	}
	scope, err := ProvedCluster(provedFor(e), r.Cluster, e.ApplyOperation)
	if err != nil {
		return SMBRequest{}, ProvedClusterScope{}, err
	}
	if !slices.Equal(r.Machines, scope.Machines) || !slices.Equal(r.HostSecretRefs, hostSecretRefs(scope.Scope.Hosts)) || r.RegistryRef != scope.Scope.RegistryRef {
		return SMBRequest{}, ProvedClusterScope{}, cephProofMismatch.Fail("CephSMBResource "+r.Object+" froze another Machine set, host keys or registry login than the creation proof of CephCluster "+r.Cluster, "")
	}
	if r.Service != nil && len(r.Images) == 0 {
		return SMBRequest{}, ProvedClusterScope{}, cephRecordsMissing.Fail("CephSMBResource "+r.Object+" froze no samba image", "")
	}
	for i, image := range r.Images {
		authored := slices.IndexFunc(scope.Authored, func(a AuxiliaryReference) bool { return a.Name == image.Name })
		completed := slices.IndexFunc(scope.Scope.Auxiliary, func(a AuxiliaryReference) bool { return a.Name == image.Name })
		if authored < 0 || completed < 0 || scope.Authored[authored].Image != image.Image {
			return SMBRequest{}, ProvedClusterScope{}, cephProofMismatch.Fail("CephSMBResource "+r.Object+" froze a samba image its CephCluster's settings did not freeze", "")
		}
		r.Images[i].Image = scope.Scope.Auxiliary[completed].Image
	}
	if err := bindPhysicalHosts(scope.Scope.Hosts, e, c.proofs); err != nil {
		return SMBRequest{}, ProvedClusterScope{}, err
	}
	if r.Scope, err = reconciliation.Freeze(scope.Scope, "Ceph SMB cluster scope"); err != nil {
		return SMBRequest{}, ProvedClusterScope{}, err
	}
	return r, scope, nil
}

func smbBound(r SMBRequest, operation string) (lifecycle.Bound, error) {
	if !r.Budgets.valid() {
		return lifecycle.Bound{}, budgetsInvalid("CephSMBResource " + r.Object)
	}
	calls, waits := 0, 0
	switch operation {
	case "apply":
		calls = 3 + registryRefreshCalls
		if r.ResourceType == api.SMBShare {
			calls, waits = 4+registryRefreshCalls, 1
		}
	case "observe":
		calls = 1
		if r.ResourceType == api.SMBShare {
			calls = 2
		}
	default:
		return lifecycle.Bound{}, cephRequestInvalid.Fail("the Ceph SMB adapter runs no "+operation+" operation", "")
	}
	return r.Budgets.bound(calls, waits), nil
}

func (SMBCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeSMBRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	return largestBound(func(operation string) (lifecycle.Bound, error) { return smbBound(r, operation) }, "apply", "observe")
}

func (c SMBCapability) run(ctx context.Context, e lifecycle.Execution, operation string, r SMBRequest, scope ProvedClusterScope) (lifecycle.RunResult, error) {
	if c.runner == nil {
		return lifecycle.RunResult{}, cephUnconfigured.Fail("the Ceph SMB adapter is not configured", "")
	}
	canonical, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	bound, err := smbBound(r, operation)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	execution, files, cleanup, err := smbMaterial(e, r, scope.Scope, operation, c.proofs)
	if err != nil {
		return lifecycle.RunResult{}, err
	}
	defer cleanup()
	if operation == "apply" {
		login, clearLogin, err := lendRegistry(e, execution, r.RegistryRef, scope.Scope.Registry)
		if err != nil {
			return lifecycle.RunResult{}, err
		}
		defer clearLogin()
		files = append(files, login)
	}
	return c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: SMBImplementation, Operation: operation, Variable: "bootwright_ceph_smb", Canonical: canonical,
		Placement: machine.Placement{Connection: machine.ConnectionLocal, Machine: r.Controller}, Materials: files, Refusals: smbRefusals(), NativeErrors: true, Deadline: bound.Deadline()}))
}

func (c SMBCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	r, scope, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	result, err := c.run(ctx, e, "apply", r, scope)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	effect, err := EvaluateSMBEvidence(result.Evidence, r, e.ApplyOperation, FSIDFor(e.ApplyOperation, r.Cluster), e.Block.RequestDigest, false)
	if err != nil || effect != reconciliation.EffectCompleted || len(result.Produced) != 0 {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("Ceph SMB did not prove the requested postcondition", "")
	}
	outcome, known := result.Outcome, result.Outcome.Settled()
	if !known {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephResultInvalid.Fail("Ceph SMB returned an unknown outcome", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}

func (c SMBCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, "")(c.observeApplied(ctx, e))
}

func (c SMBCapability) observeApplied(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	r, scope, err := c.prepare(ctx, e)
	if err != nil {
		return unknown, err
	}
	result, err := c.run(ctx, e, "observe", r, scope)
	if err != nil {
		return unknown, err
	}
	if len(result.Produced) != 0 {
		lifecycle.ClearProduced(result.Produced)
		return unknown, cephResultInvalid.Fail("Ceph SMB returned a value it never produces", "")
	}
	effect, err := EvaluateSMBEvidence(result.Evidence, r, e.ApplyOperation, FSIDFor(e.ApplyOperation, r.Cluster), e.Block.RequestDigest, false)
	if err != nil {
		unknown.Evidence, unknown.Unknown = result.Evidence, smbUnread(r, result.Evidence)
		return unknown, nil
	}
	return lifecycle.Observation{Effect: effect, Evidence: result.Evidence}, nil
}

func (c SMBCapability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.removal().Destroy(ctx, e)
}

func (c SMBCapability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.removal().ObserveRemoval(ctx, e)
}

func (c SMBCapability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	return c.removal().Quiescent(ctx, probe)
}

func (SMBCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodeSMBRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostUses(r.Machines, capability.Listens), nil
}

func (SMBCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
