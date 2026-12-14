package providers

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

var unsafeSwap = errors.New("safety.unknown-state: replacement requires one verified member change, prepared hardware and matching cluster evidence")

// Replacement never invokes an installer, a removal driver or an upgrade.
// The independent operator owns the vendor procedure between the two reviews.
type ReplacementReview struct {
	Intent    engine.Replacement
	Phase     string
	File      string
	Required  []string
	Evidence  string
	preserved bool
	archive   []string
	records   map[string]engine.Record
}
type replacementEvidence struct {
	Intent     string            `json:"intent"`
	Phase      string            `json:"phase"`
	Generation string            `json:"generation"`
	Version    string            `json:"version"`
	Image      string            `json:"image"`
	Checked    time.Time         `json:"checked"`
	Expires    time.Time         `json:"expires"`
	Checks     map[string]string `json:"checks"`
}

func (v ReplacementReview) checks() []string {
	keys := []string{"vendorProcedure", "generation", "stableRelease", "quorum", "failureDomains", "capacity", "backup", "hardware", "exclusiveAccess"}
	switch v.Intent.Role {
	case "tiebreaker":
		keys = append(keys, "thirdSite", "monitorOnly", "monitorMap", "stretchHealth", "oldOSPreserved", "clientAccess")
	case "disk":
		keys = append(keys, "deviceMapping", "affectedOSDs", "dbAndWal", "driveGroup", "keys", "safeToDestroy", "clientAccess")
	case "storage":
		keys = append(keys, "osdInventory", "keys", "daemonPlacement", "adminAccess", "clientAccess")
	case "controlPlane":
		keys = append(keys, "etcdSnapshot", "etcdMembership", "poolConfig")
	default:
		keys = append(keys, "workloads", "localVolumes", "disruptionBudgets", "poolConfig")
	}
	if v.Phase == "cancel" {
		return append(keys, "maintenanceStopped", "originalIdentity", "successorAbsent", "devicesUnchanged", "healthy")
	}
	if v.Phase == "verify" {
		keys = append(keys, "oldIdentityFenced", "healthy", "gitOps", "successorIdentity")
		switch v.Intent.Role {
		case "tiebreaker":
			keys = append(keys, "newMonitorInQuorum", "designation", "oldMonitorRetired")
		case "storage", "disk":
			keys = append(keys, "placementGroups", "recoveryComplete")
		default:
			keys = append(keys, "nodeUID", "csrKeys", "poolConverged", "placement")
		}
	}
	return keys
}
func (v ReplacementReview) accepts(p replacementEvidence, now time.Time) bool {
	x := v.Intent
	if p.Intent != x.ID || p.Phase != v.Phase || p.Generation != x.Generation || p.Version != x.Version || p.Image != x.Image || p.Checked.Before(x.Prepared) || p.Checked.After(now) || !now.Before(p.Expires) || p.Expires.Sub(p.Checked) > 15*time.Minute {
		return false
	}
	for _, key := range v.checks() {
		value := p.Checks[key]
		if key == "nodeUID" {
			if !resourceSegment.MatchString(value) {
				return false
			}
			continue
		}
		if len(value) != 64 || strings.Trim(value, "0123456789abcdef") != "" {
			return false
		}
	}
	return true
}

func diskDelta(a, b *api.MachineSpec, from, to string) bool {
	if from == "" || to == "" || from == to || a.Hardware == nil || b.Hardware == nil {
		return false
	}
	before, after := *a.Hardware, *b.Hardware
	before.DataDisks = slices.Clone(before.DataDisks)
	found := false
	for i, old := range before.DataDisks {
		if old.SerialNumber == to {
			return false
		}
		if old.SerialNumber != from {
			continue
		}
		if found || i >= len(after.DataDisks) {
			return false
		}
		next := after.DataDisks[i]
		if next.SerialNumber != to || next.SizeBytes < old.SizeBytes || old.WWN != "" && (next.WWN == "" || next.WWN == old.WWN) || next.OnInstall != old.OnInstall || next.OnRemoval != old.OnRemoval {
			return false
		}
		before.DataDisks[i] = next
		found = true
	}
	old := *a
	old.Hardware = &before
	return found && reflect.DeepEqual(old, *b)
}

func cephDelta(a, b *api.CephClusterSpec, x *engine.Replacement) error {
	before := *a
	// The service specifications are included in the review digest. They can
	// contain explicit daemon placements and physical device paths.
	before.Orchestration.Services = b.Orchestration.Services
	before.Topology.Hosts = slices.Clone(a.Topology.Hosts)
	found := false
	for i, h := range before.Topology.Hosts {
		if h.MachineRef == x.To && x.From != x.To {
			return unsafeSwap
		}
		if h.MachineRef == x.From {
			if found {
				return unsafeSwap
			}
			found = true
			before.Topology.Hosts[i].MachineRef = x.To
		}
	}
	x.Role = "storage"
	if before.Topology.BootstrapMachineRef == x.From {
		before.Topology.BootstrapMachineRef = x.To
	}
	if st := a.Topology.Stretch; st != nil && st.TiebreakerMachineRef == x.From {
		if x.Disk != "" {
			return unsafeSwap
		}
		x.Role = "tiebreaker"
		next := *st
		next.TiebreakerMachineRef = x.To
		before.Topology.Stretch = &next
	}
	if x.Disk != "" {
		x.Role = "disk"
	}
	if !found || !reflect.DeepEqual(before, *b) {
		return unsafeSwap
	}
	return nil
}
func ocpDelta(a, b *api.OpenShiftClusterSpec, x *engine.Replacement) error {
	if x.Disk != "" || len(a.Nodes) != len(b.Nodes) {
		return unsafeSwap
	}
	before := *a
	before.Nodes = slices.Clone(a.Nodes)
	for i, n := range a.Nodes {
		if n.MachineRef == x.To {
			return unsafeSwap
		}
		if n.MachineRef != x.From {
			continue
		}
		next := b.Nodes[i]
		if x.Role != "" || next.MachineRef != x.To {
			return unsafeSwap
		}
		x.Role = n.Role
		n.MachineRef, n.Name, n.FQDN = next.MachineRef, next.Name, next.FQDN
		before.Nodes[i] = n
	}
	if x.Role == "" || !reflect.DeepEqual(before, *b) {
		return unsafeSwap
	}
	return nil
}

type ReplacementAction uint8

const (
	ReviewSwap ReplacementAction = iota
	ResumeSwap
	CancelSwap
)

func ReviewReplacement(ctx context.Context, store workspace.Store, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State, local services.LocalRunner, x engine.Replacement, action ReplacementAction) (ReplacementReview, error) {
	var v ReplacementReview
	old := state.Records[x.Cluster]
	if old.Outcome != "done" || old.Identity == "" || old.Creator == "" || x.From == "" || x.To == "" || (x.From == x.To) != (x.Disk != "") || (x.Disk == "") != (x.NewDisk == "") {
		return v, unsafeSwap
	}
	drivers, err := Bind(ctx, store, active, b, op, local, false)
	if err != nil {
		return v, err
	}
	rt := newRuntime(active, b, op)
	rt.sealed = true
	rt.store = store
	prior, joins, err := rt.membershipSource(ctx, state, x.Cluster)
	if err != nil {
		return v, err
	}
	step := rt.steps[x.Cluster]
	if step.ID == "" {
		return v, unsafeSwap
	}
	from, to := "Machine/"+x.From, "Machine/"+x.To
	earlier, next := state.Records[from], state.Records[to]
	target := rt.steps[to]
	a, ok := prior.index[from].Spec.(*api.MachineSpec)
	if !ok {
		return v, unsafeSwap
	}
	m, ok := rt.index[to].Spec.(*api.MachineSpec)
	if !ok || earlier.Outcome != "done" || earlier.Identity == "" || next.Outcome != "done" || next.Identity == "" || target.ID == "" || drivers[to] == nil || m.SiteRef != a.SiteRef {
		return v, unsafeSwap
	}
	if x.Disk != "" {
		if !diskDelta(a, m, x.Disk, x.NewDisk) || earlier.Immutable != prior.steps[from].Immutable {
			return v, unsafeSwap
		}
	} else if earlier.Identity == next.Identity || target.Immutable != next.Immutable || target.Request != next.Request || len(state.Retired[to]) != 0 {
		return v, unsafeSwap
	}
	x.Before, x.After, x.Generation, x.Previous = prior.op.Commit, op.Commit, old.Identity, slices.Clone(old.Receipts)
	for _, key := range joins {
		x.Previous = append(x.Previous, state.Records[key].Receipts...)
	}
	var host string
	switch spec := rt.index[x.Cluster].Spec.(type) {
	case *api.CephClusterSpec:
		original, ok := prior.index[x.Cluster].Spec.(*api.CephClusterSpec)
		if !ok || cephDelta(original, spec, &x) != nil {
			return v, unsafeSwap
		}
		if x.Role == "tiebreaker" && m.OS.Install == nil && m.OS.Provided == nil {
			return v, unsafeSwap
		}
		chain, e := rt.completed(ctx, x.Cluster, state)
		if e != nil {
			return v, e
		}
		release, image := observedCephRelease(original.Release, old, chain)
		x.Version, x.Image = release.HostPackageVersion, image
	case *api.OpenShiftClusterSpec:
		original, ok := prior.index[x.Cluster].Spec.(*api.OpenShiftClusterSpec)
		if !ok || ocpDelta(original, spec, &x) != nil || m.Hardware == nil || m.Hardware.HostRef == "" {
			return v, unsafeSwap
		}
		name := strings.TrimPrefix(x.Cluster, "OpenShiftCluster/")
		c, e := rt.access(ctx, name)
		if e != nil || c.id != old.Identity {
			return v, unsafeSwap
		}
		cv, e := c.get(ctx, api.ResourceCheck{Kind: "ClusterVersion", APIVersion: "config.openshift.io/v1", Name: "version"})
		if e != nil || !slices.Contains(old.Receipts, engine.Receipt{Kind: "ClusterVersion", Name: "version", UID: uid(cv), Basis: c.id}) || !condition(cv, "Available", "True", "") || !condition(cv, "Failing", "False", "") || !condition(cv, "Progressing", "False", "") || textField(cv, "status.history[0].state") != "Completed" {
			return v, unsafeSwap
		}
		x.Version, x.Image = textField(cv, "status.history[0].version"), textField(cv, "status.history[0].image")
		docs, e := prior.documents(name)
		if e != nil {
			return v, e
		}
		for _, n := range docs.nodes {
			if n.spec.MachineRef == x.From {
				host = n.host
			}
		}
		if host == "" {
			return v, unsafeSwap
		}
	default:
		return v, unsafeSwap
	}
	for _, prev := range state.Replacements {
		if x.From != x.To && prev.From == x.To && prev.From != prev.To {
			return v, unsafeSwap
		}
	}
	if x.Version == "" || !strings.Contains(x.Image, "@sha256:") {
		return v, unsafeSwap
	}
	x.SourceIdentity, x.SuccessorIdentity = earlier.Identity, next.Identity
	x.ID = digest([]any{active.ID, x, earlier, next, step, target, op.SecretVersions, op.Commits, op.Tools, len(state.CancelledReplacements)})
	v.Phase = "prepare"
	if pending := state.Replacement; pending != nil {
		if pending.ID != x.ID {
			return v, unsafeSwap
		}
		x.Prepared = pending.Prepared
		x.PrepareProof = pending.PrepareProof
		v.Phase = "verify"
		if action == CancelSwap {
			v.Phase = "cancel"
		}
	} else if action != ReviewSwap {
		return v, unsafeSwap
	}
	v.Intent = x
	v.Required = v.checks()
	v.File = filepath.Join("/etc/bootwright/replacements", active.ID, x.ID+"."+v.Phase+".json")
	var proof replacementEvidence
	if protectedDocument(v.File, &proof) != nil || !v.accepts(proof, time.Now()) {
		return v, nil
	}
	v.Evidence = digest(proof)
	if v.Phase == "prepare" {
		return v, nil
	}
	if v.Phase == "cancel" {
		// Re-observe the original inventory. The successor draft cannot prove
		// that a maintenance procedure left the original cluster intact.
		drivers, err := Bind(ctx, store, active, prior.b, prior.op, local, false)
		if err != nil {
			return v, err
		}
		for _, id := range []string{from, x.Cluster} {
			r := state.Records[id]
			if drivers[id] == nil || prior.steps[id].ID != id {
				return v, unsafeSwap
			}
			observed, err := drivers[id].Observe(ctx, prior.steps[id], r)
			if err != nil || !observed.Verified || observed.State != "present" || observed.Identity != r.Identity {
				return v, unsafeSwap
			}
			if id == x.Cluster && !v.originalMembership(observed.Receipts) {
				return v, unsafeSwap
			}
		}
		v.preserved = true
		return v, nil
	}
	if x.Disk != "" {
		next = replacementRecord(next, target, op.Commit)
	}
	hardware, e := drivers[to].Observe(ctx, target, next)
	if e != nil || !hardware.Verified || hardware.State != "present" || hardware.Identity != next.Identity {
		return v, unsafeSwap
	}
	if drivers[x.Cluster] == nil {
		return v, unsafeSwap
	}
	check := old
	check.Receipts = nil
	if x.Role == "storage" || x.Role == "disk" || x.Role == "tiebreaker" {
		check.ApprovedPin = ""
	} else {
		check.Receipts = []engine.Receipt{{Kind: "OpenShiftRelease", Name: x.Version, UID: x.Image, Basis: old.Identity}}
	}
	var result engine.Observation
	if d, ok := drivers[x.Cluster].(clusterInstall); ok {
		c, accessErr := rt.access(ctx, d.name)
		if accessErr != nil {
			return v, accessErr
		}
		machine, ok := drivers[to].(*physical)
		docs, err := rt.documents(d.name)
		if err != nil || !ok || machine.proof.UUID == "" {
			return v, unsafeSwap
		}
		verified := false
		for _, n := range docs.nodes {
			if n.spec.MachineRef != x.To {
				continue
			}
			join := workerJoin{host: machine, node: n}
			node, err := join.nodeState(ctx, c)
			if err != nil || uid(node) != proof.Checks["nodeUID"] {
				return v, unsafeSwap
			}
			verified = true
		}
		if !verified {
			return v, unsafeSwap
		}
		result, e = d.verifyRoster(ctx, c, check, false, true)
	} else {
		result, e = drivers[x.Cluster].Observe(ctx, step, check)
	}
	if e != nil || !result.Verified || result.State != "present" || result.Identity != old.Identity || !v.confirmed(result.Receipts, host, proof.Checks) {
		return v, unsafeSwap
	}
	if x.From != x.To && rt.steps[from].ID == "" {
		for id, r := range state.Records {
			if id != x.Cluster && !slices.Contains(joins, id) && slices.Contains(r.Needs, from) {
				return v, unsafeSwap
			}
		}
		v.archive = append(v.archive, from)
	}
	old.Receipts, old.ApprovedPin = result.Receipts, result.Pin
	v.records = map[string]engine.Record{x.Cluster: replacementRecord(old, step, op.Commit)}
	if x.Disk != "" {
		v.records[to] = next
	}
	if err = v.absorbJoins(state, joins); err != nil {
		return ReplacementReview{}, err
	}
	return v, nil
}

func replacementRecord(r engine.Record, s plan.Step, head string) engine.Record {
	if r.InstallRequest == "" {
		r.InstallRequest = r.Request
	}
	r.Immutable, r.Request, r.Needs, r.Commit = s.Immutable, s.Request, s.Needs, head
	return r
}
func (v ReplacementReview) confirmed(after []engine.Receipt, oldHost string, checks map[string]string) bool {
	x := v.Intent
	matched, release, successor := false, false, false
	oldUID := ""
	nodes := map[string]bool{}
	oldMember := func(host string) bool { return host == x.From || strings.HasPrefix(host, x.From+".") }
	for _, r := range x.Previous {
		if r.Basis != x.Generation {
			return false
		}
		switch r.Kind {
		case "Node":
			if r.Name == oldHost {
				if oldUID != "" || r.UID == "" || r.UID == checks["nodeUID"] || slices.Contains(after, r) {
					return false
				}
				oldUID = r.UID
				matched = true
				continue
			}
		case "OpenShiftRelease", "KubernetesAPI", "CephImage", "CephRelease":
			continue
		case "CephCluster":
			matched = true
		case "CephDaemon", "CephAuxiliary":
			if x.Role != "disk" && oldMember(r.UID) {
				continue
			}
		}
		if !slices.Contains(after, r) {
			return false
		}
	}
	for _, r := range after {
		if r.Basis != x.Generation {
			return false
		}
		switch r.Kind {
		case "OpenShiftRelease":
			if release || oldUID == "" || r.Name != x.Version || r.UID != x.Image {
				return false
			}
			release = true
		case "CephImage":
			if release || oldUID != "" || r.UID != x.Image {
				return false
			}
			release = true
		case "Node":
			if r.UID == "" || nodes[r.UID] || r.UID == oldUID {
				return false
			}
			nodes[r.UID] = true
			if !slices.Contains(x.Previous, r) {
				if r.UID != checks["nodeUID"] || successor {
					return false
				}
				successor = true
			}
		case "CephDaemon", "CephAuxiliary":
			if x.Role != "disk" && oldMember(r.UID) {
				return false
			}
			if r.Kind != "CephDaemon" {
				continue
			}
			if r.UID == x.To || strings.HasPrefix(r.UID, x.To+".") {
				successor = true
			}
		}
	}
	return matched && release && successor
}

func (v ReplacementReview) originalMembership(after []engine.Receipt) bool {
	x := v.Intent
	if len(x.Previous) == 0 || len(after) != len(x.Previous) {
		return false
	}
	seen := make(map[engine.Receipt]bool, len(after))
	for _, r := range x.Previous {
		if seen[r] || r.Basis != x.Generation || !slices.Contains(after, r) {
			return false
		}
		seen[r] = true
	}
	return true
}

func (v ReplacementReview) Record(state *engine.State, now time.Time) error {
	x := v.Intent
	if v.Evidence == "" || x.ID == "" {
		return unsafeSwap
	}
	x.Proof = v.Evidence
	if v.Phase == "prepare" && state.Replacement == nil {
		x.Prepared = now
		x.PrepareProof = v.Evidence
		state.Replacement = &x
		return nil
	}
	if v.Phase == "cancel" && v.preserved && state.Replacement != nil && state.Replacement.ID == x.ID {
		x.Verified = now
		state.CancelledReplacements = append(state.CancelledReplacements, x)
		state.Replacement = nil
		return nil
	}
	if v.Phase != "verify" || state.Replacement == nil || state.Replacement.ID != x.ID || len(v.records) == 0 {
		return unsafeSwap
	}
	for _, key := range v.archive {
		r := state.Records[key]
		if r.Identity == "" || r.Outcome != "done" {
			return unsafeSwap
		}
	}
	for _, key := range v.archive {
		prior := state.Records[key]
		if state.Retired == nil {
			state.Retired = map[string][]engine.Record{}
		}
		prior.Disposition = "retain"
		state.Retired[key] = append(state.Retired[key], prior)
		delete(state.Records, key)
	}
	x.Verified = now
	for id, r := range v.records {
		if id == x.Cluster || id == "Machine/"+x.To {
			r.ObservedAt = now
		}
		state.Records[id] = r
	}
	state.Replacements = append(state.Replacements, x)
	state.Replacement = nil
	return nil
}

// A later worker can have a newer inventory than the installation record.
// Use one complete revision that independently reproduces all recorded joins.
func (rt *runtime) membershipSource(ctx context.Context, state *engine.State, id string) (*runtime, []string, error) {
	old := state.Records[id]
	var joins []string
	for key, r := range state.Records {
		if r.Object == id && r.Action == "join" {
			joins = append(joins, key)
		}
	}
	slices.Sort(joins)
	commits := []string{old.Commit}
	for _, key := range joins {
		if commit := state.Records[key].Commit; commit != "" && !slices.Contains(commits, commit) {
			commits = append(commits, commit)
		}
	}
	for _, commit := range commits {
		prior, err := rt.historical(ctx, commit, old.Pins)
		if err != nil {
			return nil, nil, err
		}
		s := prior.steps[id]
		if s.ID == "" {
			continue
		}
		if len(joins) == 0 {
			if s.Immutable == old.Immutable && s.Request == old.Request {
				return prior, nil, nil
			}
		} else if strings.HasPrefix(id, "OpenShiftCluster/") && VerifiedMembership(rt.active, prior.b, prior.op.Plan, state, s) {
			return prior, joins, nil
		}
	}
	return nil, nil, unsafeSwap
}

// The final native roster now covers the joined nodes too. Remove only the
// extra ordering edges that ExpandWorkers added alongside the cluster edge.
func (v *ReplacementReview) absorbJoins(state *engine.State, joins []string) error {
	if len(joins) == 0 {
		return nil
	}
	joined := func(key string) bool { return slices.Contains(joins, key) }
	for key, r := range state.Records {
		if joined(key) || !slices.ContainsFunc(r.Needs, joined) {
			continue
		}
		if key == v.Intent.Cluster || !slices.Contains(r.Needs, v.Intent.Cluster) {
			return unsafeSwap
		}
		r.Needs = slices.DeleteFunc(slices.Clone(r.Needs), joined)
		v.records[key] = r
	}
	v.archive = append(v.archive, joins...)
	return nil
}
