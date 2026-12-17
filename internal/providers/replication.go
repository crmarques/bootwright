package providers

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

type replication struct {
	cephInstall
	spec *api.CephReplicationSpec
}

type replicationJob struct {
	pairs    []object
	material map[string][]byte
	pin      string
}

func (d replication) TrustSource() string {
	return "Enable journal mirroring from CephCluster/" + d.cluster + " to CephCluster/" + d.spec.PeerClusterRef
}

func (d storage) pairEndpoint(l cephLayout, ref string) (object, error) {
	pool, ok := d.index["CephPool/"+ref].Spec.(*api.CephPoolSpec)
	if !ok || pool.ClusterRef != d.cluster || pool.Role != "rbd" || pool.Erasure != nil {
		return nil, unverifiedCeph
	}
	unit, err := d.poolUnit(l, ref, pool)
	if err != nil {
		return nil, err
	}
	scope := maps.Clone(l.core)
	delete(scope, "action")
	delete(scope, "delegated")
	machines, provided := []string{}, []string{}
	refs := map[string]bool{}
	for _, h := range scope["hosts"].([]object) {
		name := textField(h, "machine")
		machines = append(machines, name)
		if h["provided"] == true {
			provided = append(provided, name)
		}
		for _, key := range []string{"sshKeyRef", "knownHostsRef", "hostKeyRef"} {
			if v := textField(h, key); v != "" {
				refs[v] = true
			}
		}
	}
	slices.Sort(machines)
	slices.Sort(provided)
	return object{"cluster": d.cluster, "scope": scope, "machines": machines, "providedMachines": provided, "hostSecretRefs": slices.Sorted(maps.Keys(refs)), "poolObject": ref, "pool": unit.request["pool"]}, nil
}

func (d replication) pairRequest(left, right cephLayout, pair api.CephPoolPair) (object, error) {
	primary, err := d.pairEndpoint(left, pair.PoolRef)
	if err != nil {
		return nil, err
	}
	peer := d.storage
	peer.cluster = d.spec.PeerClusterRef
	secondary, err := peer.pairEndpoint(right, pair.PeerPoolRef)
	if err != nil {
		return nil, err
	}
	if textField(primary, "pool.name") != textField(secondary, "pool.name") || left.core["fsid"] == right.core["fsid"] || left.core["owner"] != right.core["owner"] {
		return nil, unverifiedCeph
	}
	refs := slices.Clone(pair.ImageRefs)
	if pair.Mode == "pool" {
		for _, o := range d.index {
			if image, ok := o.Spec.(*api.CephRBDImageSpec); ok && image.ClusterRef == d.cluster && image.PoolRef == pair.PoolRef {
				refs = append(refs, o.Metadata.Name)
			}
		}
	}
	slices.Sort(refs)
	images := []object{}
	for i, ref := range refs {
		target := d.index["CephRBDImage/"+ref]
		image, ok := target.Spec.(*api.CephRBDImageSpec)
		if !ok || i > 0 && ref == refs[i-1] || image.ClusterRef != d.cluster || image.PoolRef != pair.PoolRef || image.SeparateDataPool() != "" || !slices.Contains(image.Features, "journaling") {
			return nil, changeNotPossible
		}
		unit, err := d.resourceUnit(left, target)
		if err != nil {
			return nil, err
		}
		images = append(images, unit.request["rbd"].(object))
	}
	return object{"version": "ceph-replication-v1", "object": d.resource.Metadata.Name, "controller": left.core["controller"], "mode": pair.Mode, "primary": primary, "secondary": secondary, "images": images}, nil
}

func (d replication) preparePairs(ctx context.Context) (replicationJob, error) {
	var j replicationJob
	left, err := d.prepareScope(ctx)
	if err != nil {
		return j, err
	}
	peer := d.cephInstall
	peer.cluster = d.spec.PeerClusterRef
	right, err := peer.prepareScope(ctx)
	if err != nil {
		return j, err
	}
	j.material = map[string][]byte{}
	for side, job := range map[string]cephJob{"primary": left, "secondary": right} {
		j.material[side+"KnownHosts"] = job.keys["knownHosts"]
		for i := range job.layout.core["hosts"].([]object) {
			key := strconv.Itoa(i)
			j.material[side+"SSHKey"+key] = job.keys["sshKey"+key]
		}
	}
	pairs := slices.Clone(d.spec.PoolPairs)
	slices.SortFunc(pairs, func(a, b api.CephPoolPair) int { return strings.Compare(a.PoolRef, b.PoolRef) })
	for _, pair := range pairs {
		request, err := d.pairRequest(left.layout, right.layout, pair)
		if err != nil {
			return j, err
		}
		j.pairs = append(j.pairs, request)
	}
	if len(j.pairs) == 0 {
		return j, unverifiedCeph
	}
	j.pin = digest(j.pairs)
	return j, nil
}

type mirrorEvidence struct {
	Version, Owner, Request, Object, PrimaryFSID, SecondaryFSID string
	Owned, Exists, Ready                                        *bool
	Images                                                      []struct {
		Name, GlobalID, PrimaryID, SecondaryID string
		Synced                                 bool
	}
}

func (e mirrorEvidence) validate(req object) ([]engine.Receipt, error) {
	images := req["images"].([]object)
	if e.Version != "ceph-replication-evidence-v1" || e.Request != digest(req) || e.Object != req["object"] || e.Owner != pathValue(req, "primary.scope.owner") || e.PrimaryFSID != pathValue(req, "primary.scope.fsid") || e.SecondaryFSID != pathValue(req, "secondary.scope.fsid") || e.Owned == nil || e.Exists == nil || e.Ready == nil || *e.Exists != *e.Owned || *e.Ready && !*e.Owned || e.Images == nil || len(e.Images) != len(images) {
		return nil, unverifiedCeph
	}
	pool := textField(req, "primary.poolObject")
	receipts := []engine.Receipt{{Kind: "CephMirrorPool", Name: pool, UID: textField(req, "secondary.poolObject"), Basis: e.PrimaryFSID + "/" + e.SecondaryFSID}}
	for i, image := range e.Images {
		if image.Name != images[i]["name"] || *e.Ready && (!image.Synced || image.GlobalID == "" || image.PrimaryID == "" || image.SecondaryID == "") {
			return nil, unverifiedCeph
		}
		receipts = append(receipts, engine.Receipt{Kind: "CephMirrorImage", Name: pool + "/" + image.Name, UID: image.GlobalID, Basis: image.PrimaryID + "/" + image.SecondaryID})
	}
	return receipts, nil
}

func (d replication) runPair(ctx context.Context, j replicationJob, req object, verb string) (mirrorEvidence, []engine.Receipt, error) {
	var result struct{ Evidence mirrorEvidence }
	paths, cleanup, err := runner.Lend(j.material)
	if err != nil {
		return result.Evidence, nil, err
	}
	defer cleanup()
	const prefix = "bootwright_ceph_replication_"
	book, err := runner.BookFor("storage/replication_" + verb + ".yml")
	if err != nil {
		return result.Evidence, nil, err
	}
	data, err := d.local.Local(ctx, book, object{prefix + "request": req, prefix + "digest": digest(req), prefix + "material": paths, "bootwright_run_scratch": filepath.Dir(paths["primaryKnownHosts"])})
	if err != nil {
		return result.Evidence, nil, err
	}
	if json.Unmarshal(data, &result) != nil {
		return result.Evidence, nil, unverifiedCeph
	}
	receipts, err := result.Evidence.validate(req)
	return result.Evidence, receipts, err
}

func (d replication) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var result engine.Observation
	j, err := d.preparePairs(ctx)
	if err != nil {
		return result, err
	}
	if r.ApprovedPin != "" && r.ApprovedPin != j.pin {
		return result, unverifiedCeph
	}
	ready, absent := true, true
	for _, req := range j.pairs {
		e, receipts, err := d.runPair(ctx, j, req, "observe")
		if err != nil {
			return result, err
		}
		ready = ready && *e.Ready
		absent = absent && !*e.Exists
		result.Receipts = append(result.Receipts, receipts...)
	}
	if r.Creator == "" && !absent {
		return engine.Observation{State: "foreign"}, nil
	}
	if withdrawing, ok := resumeWithdrawal(r, j, ready, absent); ok {
		return withdrawing, nil
	}
	if !ready {
		if r.Outcome == "done" || r.Identity != "" {
			return engine.Observation{}, unverifiedCeph
		}
		state := "partial"
		if absent {
			state = "absent"
		}
		return engine.Observation{State: state, Pin: j.pin, Stopped: true, RetrySafe: true}, nil
	}
	if len(r.Receipts) > 0 && !slices.Equal(r.Receipts, result.Receipts) {
		return engine.Observation{State: "foreign"}, nil
	}
	result.State, result.Verified, result.Identity, result.Pin = "present", true, digest(result.Receipts), j.pin
	return result, nil
}

func (d replication) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	j, err := d.preparePairs(ctx)
	if err != nil {
		return err
	}
	if attempt(r) == "" || r.ApprovedPin != j.pin {
		return unverifiedCeph
	}
	for _, req := range j.pairs {
		e, _, err := d.runPair(ctx, j, req, "observe")
		if err != nil {
			return err
		}
		if *e.Ready {
			continue
		}
		e, _, err = d.runPair(ctx, j, req, "apply")
		if err != nil {
			return err
		}
		if !*e.Ready {
			return unverifiedCeph
		}
	}
	return nil
}

// resumeWithdrawal: a relation whose withdrawal was approved stays resumable while any pair
// still holds its records, and is absent only when every pair has retracted them.
func resumeWithdrawal(r engine.Record, j replicationJob, ready, absent bool) (engine.Observation, bool) {
	if ready || r.Outcome != "retiring" || r.Identity == "" {
		return engine.Observation{}, false
	}
	if absent {
		return engine.Observation{State: "absent", Stopped: true}, true
	}
	return engine.Observation{State: "present", Verified: true, Identity: r.Identity, Pin: j.pin, Receipts: r.Receipts}, true
}

func (d replication) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if s.Action != "destroy" || r.Outcome != "retiring" || r.Identity == "" {
		return retirementBlocked
	}
	j, err := d.preparePairs(ctx)
	if err != nil {
		return err
	}
	return d.withdraw(ctx, j, r)
}

func (d replication) withdraw(ctx context.Context, j replicationJob, r engine.Record) error {
	if r.ApprovedPin != j.pin {
		return retirementBlocked
	}
	for i, pair := range j.pairs {
		req := maps.Clone(pair)
		if i == len(j.pairs)-1 {
			req["final"] = true
		}
		e, _, err := d.runPair(ctx, j, req, "destroy")
		if err != nil {
			return err
		}
		if *e.Exists {
			return unverifiedCeph
		}
	}
	return nil
}
