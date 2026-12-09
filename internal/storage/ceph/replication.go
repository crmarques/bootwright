package ceph

import (
	"context"
	"encoding/json"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

const ReplicationVersion = "ceph-replication-v1"
const ReplicationImplementation = "storage-ceph-replication-v1"
const ReplicationEvidenceVersion = "ceph-replication-evidence-v1"

func ReplicationContentDigest() string {
	return reconciliation.ContentDigestOf(ReplicationImplementation, ReplicationVersion, ReplicationEvidenceVersion, PhysicalRetirementImplementation, "disjoint-ceph-journal-keys-v1", "remote-run-lease-v1")
}
func ReplicationBlockID(name string) string {
	return reconciliation.BlockIdentity("ceph-replication-", name)
}

type ReplicationEndpoint struct {
	Cluster        string          `json:"cluster"`
	HostSecretRefs []string        `json:"hostSecretRefs"`
	Machines       []string        `json:"machines"`
	Pool           Pool            `json:"pool"`
	PoolObject     string          `json:"poolObject"`
	Provided       []string        `json:"providedMachines"`
	Scope          json.RawMessage `json:"scope,omitempty"`
}
type ReplicationRequest struct {
	Budgets    CallBudgets         `json:"budgets"`
	Controller string              `json:"controller"`
	Images     []RBDImage          `json:"images"`
	Mode       string              `json:"mode"`
	Object     string              `json:"object"`
	Primary    ReplicationEndpoint `json:"primary"`
	Secondary  ReplicationEndpoint `json:"secondary"`
	Version    string              `json:"version"`
}

func (r ReplicationRequest) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "Ceph replication")
}
func (r ReplicationRequest) SecretReferences() []string {
	return lifecycle.SecretNames(append(slices.Clone(r.Primary.HostSecretRefs), r.Secondary.HostSecretRefs...)...)
}
func DecodeReplicationRequest(data []byte) (ReplicationRequest, error) {
	r, err := reconciliation.ThawVersion[ReplicationRequest](data, "Ceph replication", ReplicationVersion)
	if err != nil {
		return r, err
	}
	if r.Controller == "" || !reconciliation.ValidSegment(r.Object) || r.Primary.Cluster == "" || r.Secondary.Cluster == "" || r.Primary.Cluster == r.Secondary.Cluster || r.Mode != "image" && r.Mode != "pool" || len(r.Images) < 1 || len(r.Images) > 3 {
		return r, cephRequestInvalid.Fail("the frozen Ceph replication request is inconsistent", "")
	}
	for _, end := range []ReplicationEndpoint{r.Primary, r.Secondary} {
		if len(end.Scope) != 0 || !strictlySorted(end.HostSecretRefs) || !strictlySorted(end.Machines) || !validProvided(end.Machines, end.Provided) || end.Pool.Name != r.Primary.Pool.Name || end.Pool.Type != "replicated" || end.Pool.Role != "rbd" || end.PoolObject == "" || end.Pool.Object != "" && end.Pool.Object != end.PoolObject || end.Pool.Object == "" && end.Pool.Name != end.PoolObject {
			return r, cephRequestInvalid.Fail("the frozen replication endpoint is inconsistent", "")
		}
	}
	for _, machine := range r.Primary.Machines {
		if slices.Contains(r.Secondary.Machines, machine) {
			return r, cephRequestInvalid.Fail("replication endpoints must use disjoint Machines", "")
		}
	}
	for i, image := range r.Images {
		if image.Pool != r.Primary.Pool.Name || image.DataPool != "" || !slices.Contains(image.Features, "journaling") || image.SizeBytes < 1 || image.Name == "" || i > 0 && r.Images[i-1].Name >= image.Name {
			return r, cephRequestInvalid.Fail("the frozen replicated image is inconsistent", "")
		}
	}
	return r, nil
}

type ReplicationCapability struct {
	runner Runner
	proofs DependencyProofs
}

func NewReplication(runner Runner) ReplicationCapability {
	return ReplicationCapability{runner: runner}
}
func (c ReplicationCapability) WithProofs(proofs DependencyProofs) ReplicationCapability {
	c.proofs = proofs
	return c
}
func (c ReplicationCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("replication planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.CephReplication) {
		if issues := cephcluster.Validate(object, catalog); len(issues) != 0 {
			return plan, failure("api.invariant", issues[0].Message, issues[0].Remediation)
		}
		r := ReplicationRequest{Version: ReplicationVersion, Budgets: coreBudgets.calls(), Controller: input.Controller, Object: object.Name(), Images: []RBDImage{}}
		requirements := []reconciliation.ObjectRef{}
		dependencies := []string{}
		exclusive := []string{}
		for i, fields := range [][2]string{{"clusterRef", "poolRef"}, {"peerClusterRef", "peerPoolRef"}} {
			pool, _ := catalog.Find(api.CephPool, object.Spec().Get(fields[1]).Text())
			base, err := poolRequest(catalog, pool, planDerivation(input))
			if err != nil {
				return plan, err
			}
			endpoint := ReplicationEndpoint{Cluster: base.Cluster, HostSecretRefs: hostSecretRefs(base.Hosts), Machines: requestMachines(base), Pool: *base.Pool, PoolObject: pool.Name(), Provided: providedMachines(base)}
			if i == 0 {
				r.Primary = endpoint
				r.Mode = pool.Spec().Get("mirroring", "mode").Text()
			} else {
				r.Secondary = endpoint
			}
			requirements = append(requirements, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: pool.Name(), Family: CoreFamily})
			requirements = append(requirements, clusterNeed(base.Cluster, RootFacet), clusterNeed(base.Cluster, ImageFamily))
			exclusive = append(exclusive, exclusiveFor("replication", Request{Cluster: base.Cluster})...)
			plan.Secrets = append(plan.Secrets, endpoint.HostSecretRefs...)
		}
		for _, image := range cephcluster.ReplicationImages(catalog, object) {
			request, err := rbdImageRequest(catalog, image, planDerivation(input))
			if err != nil {
				return plan, err
			}
			r.Images = append(r.Images, *request.RBD)
			requirements = append(requirements, reconciliation.ObjectRef{Kind: string(api.CephRBDImage), Object: image.Name(), Family: CoreFamily})
		}
		requirements = append(requirements, clusterNeed(r.Secondary.Cluster, UnitFacet(ServiceUnit{Type: "rbd-mirror"})))
		slices.Sort(exclusive)
		canonical, err := r.Canonical()
		if err != nil {
			return plan, err
		}
		if _, err = DecodeReplicationRequest(canonical); err != nil {
			return plan, err
		}
		removal := replicationRemoval(input.Verb, r)
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: ReplicationBlockID(r.Object), Kind: string(api.CephReplication), Object: r.Object, Implementation: ReplicationImplementation, ContentDigest: ReplicationContentDigest(), Request: canonical, Stage: reconciliation.StageClusters, Requires: requirements, Dependencies: dependencies, Exclusive: exclusive, Throttle: ThrottleKey(r.Primary.Cluster), Description: removal.Description, Impacts: removal.Impacts})
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}
func replicationRemoval(verb reconciliation.Verb, r ReplicationRequest) lifecycle.Removal {
	if verb == reconciliation.Destroy {
		return retiringRemoval(replicationRetiring(r))
	}
	description := "realize RBD replication " + r.Object + " from " + r.Primary.Cluster + " to " + r.Secondary.Cluster
	return lifecycle.Removal{Reads: false, Description: description, Impacts: []string{description}}
}

func replicationRetiring(r ReplicationRequest) cephRetiring {
	clusters := []string{r.Primary.Cluster, r.Secondary.Cluster}
	return cephRetiring{subject: "RBD replication " + r.Object, clusters: clusters, machines: replicationMachines(r), class: reconciliation.EffectData, object: "the RBD replication " + r.Object,
		pending:         pendingOf(clusters, replicationMachines(r)),
		access:          "the rbd-mirror peer credential of " + r.Primary.Cluster + " to " + r.Secondary.Cluster,
		keptDescription: "take back RBD replication " + r.Object + " from " + r.Primary.Cluster + " to " + r.Secondary.Cluster + " with both clusters' teardowns from their kept hosts",
		keptImpacts:     []string{"take back replication " + r.Object + " with both clusters, each of which this staged destroy takes back", keptWithCluster}}
}

func (c ReplicationCapability) removal() cephRemoval {
	retire, observe := recordedRetirement(c.retirement)
	return cephRemoval{retiring: func(block reconciliation.Block) (cephRetiring, error) {
		r, err := DecodeReplicationRequest(block.Request)
		return replicationRetiring(r), err
	}, identity: identityOf(c.identity), retire: retire, observe: observe}
}

func (c ReplicationCapability) Removal(ctx context.Context, b reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().Removal(ctx, b)
}
func (ReplicationCapability) identity(ctx context.Context, e lifecycle.Execution) (ReplicationRequest, error) {
	if err := ctx.Err(); err != nil {
		return ReplicationRequest{}, err
	}
	r, err := DecodeReplicationRequest(e.Block.Request)
	if err != nil {
		return r, err
	}
	if e.Block.Kind != string(api.CephReplication) || e.Block.Object != r.Object || e.Block.ID != ReplicationBlockID(r.Object) || e.ApplyOperation == "" {
		return r, cephRecordsMissing.Fail("replication requires its frozen resource and original apply identity", "")
	}
	return r, nil
}
func (c ReplicationCapability) prepare(ctx context.Context, e lifecycle.Execution) (ReplicationRequest, []ClusterScope, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return r, nil, err
	}
	scopes := []ClusterScope{}
	for _, end := range []*ReplicationEndpoint{&r.Primary, &r.Secondary} {
		proof, err := ProvedCluster(provedFor(e), end.Cluster, e.ApplyOperation)
		if err != nil {
			return r, nil, err
		}
		if !slices.Equal(proof.Machines, end.Machines) || !slices.Equal(proof.Provided, end.Provided) || !slices.Equal(end.HostSecretRefs, hostSecretRefs(proof.Scope.Hosts)) {
			return r, nil, cephProofMismatch.Fail("replication machines or their host keys do not match original cluster creation evidence", "")
		}
		if err := bindPhysicalHosts(proof.Scope.Hosts, e, c.proofs); err != nil {
			return r, nil, err
		}
		end.Scope, err = reconciliation.Freeze(proof.Scope, "Ceph replication scope")
		if err != nil {
			return r, nil, err
		}
		scopes = append(scopes, proof.Scope)
	}
	return r, scopes, nil
}
func replicationMaterial(e lifecycle.Execution, scopes []ClusterScope, readers DependencyProofs) (lifecycle.Execution, []lifecycle.MaterialFile, func(), error) {
	files := []lifecycle.MaterialFile{}
	known := knownHostsLines{gap: "\n"}
	for i, scope := range scopes {
		prefix := []string{"primary", "secondary"}[i]
		bootstrap := slices.IndexFunc(scope.Hosts, func(host Host) bool { return host.Name == scope.Bootstrap })
		if bootstrap < 0 {
			return e, nil, func() {}, cephProofMismatch.Fail("replication bootstrap host is absent from its proved cluster scope", "")
		}
		files = append(files, lifecycle.MaterialFile{Name: prefix + "-key", Secret: scope.Hosts[bootstrap].SSHKeyRef, Part: secrets.PrivateKeyPart, Variable: prefix + "SSHKey"})
		if err := known.add(e, scope.Hosts, scope.Security, readers); err != nil {
			return e, nil, func() {}, err
		}
	}
	bound, knownFile, cleanup := known.bind(e)
	return bound, append(files, knownFile), cleanup, nil
}
func replicationBound(r ReplicationRequest, operation string) (lifecycle.Bound, error) {
	if !r.Budgets.valid() {
		return lifecycle.Bound{}, budgetsInvalid("CephReplication " + r.Object)
	}
	if operation == "apply" {
		return r.Budgets.boundWith(8+3*len(r.Images), 0, r.Budgets.BootstrapCallSeconds), nil
	}
	return r.Budgets.bound(2+2*len(r.Images), 0), nil
}

func (ReplicationCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeReplicationRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	return largestBound(func(operation string) (lifecycle.Bound, error) { return replicationBound(r, operation) }, "apply", "observe")
}
func (c ReplicationCapability) run(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.RunResult, ReplicationRequest, error) {
	r, scopes, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, r, cephUnconfigured.Fail("replication runner is not configured", "")
	}
	bound, err := replicationBound(r, operation)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	canonical, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	execution, files, cleanup, err := replicationMaterial(e, scopes, c.proofs)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	defer cleanup()
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: ReplicationImplementation, Operation: operation, Variable: "bootwright_ceph_replication", Canonical: canonical, Placement: machine.Placement{Connection: machine.ConnectionLocal, Machine: r.Controller}, Materials: files, Refusals: replicationRefusals(), NativeErrors: true, Deadline: bound.Deadline()}))
	return result, r, err
}
func (c ReplicationCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	result, r, err := c.run(ctx, e, "apply")
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	effect, err := EvaluateReplicationEvidence(result.Evidence, r, e.ApplyOperation, e.Block.RequestDigest)
	if err != nil || effect != reconciliation.EffectCompleted || len(result.Produced) != 0 {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("replication did not prove both endpoints and initial synchronization", "")
	}
	outcome, known := result.Outcome, result.Outcome.Settled()
	if !known {
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephResultInvalid.Fail("replication returned no known outcome", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence}, nil
}
func (c ReplicationCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, "")(c.observeApplied(ctx, e))
}

func (c ReplicationCapability) observeApplied(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	result, r, err := c.run(ctx, e, "observe")
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	if len(result.Produced) != 0 {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, cephResultInvalid.Fail("replication returned unexpected private material", "")
	}
	effect, err := EvaluateReplicationEvidence(result.Evidence, r, e.ApplyOperation, e.Block.RequestDigest)
	if err != nil {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: result.Evidence, Unknown: replicationUnread(r, result.Evidence)}, nil
	}
	return lifecycle.Observation{Effect: effect, Evidence: result.Evidence}, nil
}

func (ReplicationCapability) Facts(b reconciliation.Block) (lifecycle.Facts, error) {
	facts := lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Bound: true, OnlineRemoval: true, KeptOnline: true}
	r, err := DecodeReplicationRequest(b.Request)
	facts.OnlineKept = append(append([]string{}, r.Primary.Machines...), r.Secondary.Machines...)
	if err != nil {
		return facts, err
	}
	facts.Hosts = lifecycle.LinkHosts(lifecycle.RunsOn, boundMachines(replicationMachines(r), append(slices.Clone(r.Primary.Provided), r.Secondary.Provided...)))
	return facts, nil
}
func replicationMachines(r ReplicationRequest) []string {
	names := append(slices.Clone(r.Primary.Machines), r.Secondary.Machines...)
	slices.Sort(names)
	return slices.Compact(names)
}
func (c ReplicationCapability) retirement(ctx context.Context, e lifecycle.Execution) (json.RawMessage, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return nil, err
	}
	if !e.RetiredWithHosts {
		return nil, cephHostsSurvive.Fail(survivingReason, survivingRemedy)
	}
	machines := replicationMachines(r)
	pending, err := pendingPhysicalClusters(e, []string{r.Primary.Cluster, r.Secondary.Cluster}, machines)
	if err != nil {
		return nil, err
	}
	return reconciliation.Freeze(replicationRetirement{r.Object, e.ApplyOperation, pending, FSIDFor(e.ApplyOperation, r.Primary.Cluster), machines, FSIDFor(e.ApplyOperation, r.Secondary.Cluster)}, "Ceph replication retirement")
}

type replicationRetirement struct {
	Object       string   `json:"object"`
	Owner        string   `json:"owner"`
	PendingErase []string `json:"pendingErase,omitempty"`
	Primary      string   `json:"primary"`
	RetiredWith  []string `json:"retiredWith"`
	Secondary    string   `json:"secondary"`
}

func (c ReplicationCapability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.removal().Destroy(ctx, e)
}
func (c ReplicationCapability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.removal().ObserveRemoval(ctx, e)
}
func (c ReplicationCapability) Quiescent(ctx context.Context, p lifecycle.Probe) (lifecycle.Quiescence, error) {
	return c.removal().Quiescent(ctx, p)
}

func (ReplicationCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodeReplicationRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostUses(append(slices.Clone(r.Primary.Machines), r.Secondary.Machines...), capability.Placed), nil
}

func (ReplicationCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
