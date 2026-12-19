package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

const (
	argoVersion      = "argoproj.io/v1alpha1"
	localAPI         = "https://kubernetes.default.svc"
	ownerMark        = "bootwright.io/owner"
	readerIDMark     = "bootwright.io/git-reader-id"
	readerExpiryMark = "bootwright.io/git-reader-expires-at"
)

type gitRoute struct {
	publication
	binding               *api.GitOpsBindingSpec
	target, namespace, id string
}
type routeAccess struct {
	cluster
	reviewedRepository
	mark      string
	projectID string
	watched   string
	instance  engine.Receipt
	active    workspace.Context
}

func (rt *runtime) route(s plan.Step, spec *api.GitOpsBindingSpec) (gitRoute, error) {
	if s.Object == "" || rt.b.GitOpsBindingID(s.Target, spec.RepositoryRef) != s.Object {
		return gitRoute{}, errors.New("engine.invalid: route differs from admission")
	}
	engineSpec, ok := rt.index["GitOpsEngine/"+spec.EngineRef].Spec.(*api.GitOpsEngineSpec)
	if !ok {
		return gitRoute{}, errors.New("engine.invalid: missing engine")
	}
	target, ok := rt.clusterObject(s.Target)
	if !ok {
		return gitRoute{}, errors.New("engine.invalid: missing cluster")
	}
	goal := api.BindingGoal{BindingRef: engineSpec.Managed.AddonBindingRef, TargetName: s.Target, TargetKind: target.Kind}
	ns, err := delivery.EngineNamespace(rt.b.Runs[rt.b.RunID(goal)])
	if err != nil || ns == "" {
		return gitRoute{}, errors.New("engine.invalid: missing namespace")
	}
	repo, ok := rt.index["GitRepository/"+spec.RepositoryRef].Spec.(*api.GitRepositorySpec)
	if !ok {
		return gitRoute{}, errors.New("engine.invalid: missing repository")
	}
	server, ok := rt.index["GitServer/"+repo.ServerRef].Spec.(*api.GitServerSpec)
	if !ok {
		return gitRoute{}, errors.New("engine.invalid: missing Git server")
	}
	pub := publication{gitServer{rt, server}, spec.RepositoryRef, repo}
	return gitRoute{pub, spec, s.Target, ns, strings.TrimSuffix(s.ID, "/activate")}, nil
}

func (d gitRoute) TrustSource() string {
	data, _ := json.Marshal(d.binding.Access)
	return d.target + "/" + d.namespace + " reads " + d.repo.Project + " with " + string(data)
}
func (d gitRoute) ExclusiveResource() string { return "cluster/" + d.target }

func (d gitRoute) open(ctx context.Context) (routeAccess, error) {
	var result routeAccess
	state, err := d.active.Records()
	if err != nil {
		return result, err
	}
	repoID := "GitRepository/" + d.name
	kind := "GitBranch"
	if _, ok := d.steps[repoID+"/stage"]; ok {
		repoID += "/stage"
		kind = "GitStage"
	}
	rec := state.Records[repoID]
	if rec.Outcome != "done" || rec.Request != d.steps[repoID].Request || len(rec.Receipts) != 1 || rec.Receipts[0].Basis != d.op.Commits[d.name] {
		return result, engine.AwaitingInput
	}
	reviewed, err := d.reviewStep(ctx, d.steps[repoID], rec)
	if err != nil {
		return result, err
	}
	watched, err := reviewed.copy.RemoteHead(ctx, reviewed.access.reader)
	if err != nil {
		return result, err
	}
	if watched != reviewed.target {
		if kind != "GitStage" || watched != *reviewed.proof.Base {
			return result, workspace.Diverged
		}
		staged := reviewed.access.reader
		staged.Branch = workspace.StagingBranch(reviewed.target)
		if remote, e := reviewed.copy.RemoteHead(ctx, staged); e != nil || remote != reviewed.target || rec.Receipts[0].Name != workspace.PublicationReceiptName(staged.URL, staged.Branch) {
			return result, workspace.Diverged
		}
		if ok, e := d.protectedStage(ctx, d.steps[repoID], reviewed, rec.Receipts[0].UID, false); e != nil || !ok {
			return result, grantRefused
		}
	}
	c, at, err := d.accessTarget(ctx, d.target)
	if err != nil {
		return result, err
	}
	if err = c.confirmScope(ctx, d.binding.Access); err != nil {
		return result, err
	}
	bindingID := d.b.GitOpsBindingID(d.target, d.name)
	for dest := range d.b.Destinations(bindingID) {
		if dest.Cluster == d.target {
			if err = d.verifyHub(ctx, dest.TargetID, c); err != nil {
				return result, err
			}
		}
	}
	engineID := "GitOpsEngine/" + d.binding.EngineRef + " on " + at.id
	eng := state.Records[engineID]
	if eng.Outcome != "done" || !strings.HasPrefix(eng.Identity, c.id+"/"+d.namespace+"/") {
		return result, engine.AwaitingInput
	}
	if len(eng.Receipts) != 1 || eng.Receipts[0].Kind != "ArgoCD" || eng.Receipts[0].Basis != c.id || rec.Receipts[0].Kind != kind || rec.Receipts[0].UID == "" {
		return result, grantRefused
	}
	return routeAccess{watched: watched, active: d.active, cluster: c, reviewedRepository: reviewed, mark: digest([]string{d.active.ID, c.id, d.namespace, d.name}), projectID: rec.Receipts[0].UID, instance: eng.Receipts[0]}, nil
}

func marked(kind, name, ns, mark string) object {
	return object{"apiVersion": argoVersion, "kind": kind, "metadata": object{"name": name, "namespace": ns, "annotations": object{ownerMark: mark}}}
}
func (d gitRoute) projects(a routeAccess) []object {
	makeProject := func(prefix string, namespaces []string, kinds []object, admin bool) object {
		project := marked("AppProject", prefix+d.name, d.namespace, a.mark)
		var dest []object
		for _, n := range namespaces {
			dest = append(dest, object{"namespace": n, "server": localAPI})
		}
		spec := object{"sourceRepos": []string{a.access.reader.URL}, "destinations": dest, "namespaceResourceWhitelist": kinds}
		if admin {
			spec["clusterResourceWhitelist"] = kinds
		}
		project["spec"] = spec
		return project
	}
	root := makeProject("root-", []string{d.namespace}, []object{{"group": "argoproj.io", "kind": "Application"}}, false)
	access := d.binding.Access
	admin := access.Admin != nil && *access.Admin
	ns := access.Namespaces
	var kinds []object
	if admin {
		ns = []string{"*"}
		kinds = []object{{"group": "*", "kind": "*"}}
	} else {
		for _, k := range access.Kinds {
			group := k.Group
			if group == "core" {
				group = ""
			}
			kinds = append(kinds, object{"group": group, "kind": k.Kind})
		}
	}
	return []object{root, makeProject("layer-", ns, kinds, admin)}
}

// Engine readers survive interrupted placement. A different engine,
// project or creation starts a separate custody record.
func (d gitRoute) readerKey(a routeAccess, r engine.Record) workspace.ReaderRepair {
	identity := digest([]string{a.mark, a.instance.UID, a.projectID, a.access.reader.URL, a.access.reader.Branch, d.id})
	return workspace.ReaderRepair{Object: d.id, Identity: identity, Secret: d.id + "/reader", Version: digest([]string{identity, r.Creator})}
}

func (m managedRepair) engineGrant(ctx context.Context, c workspace.Context, r engine.Record, write bool) (map[string][]byte, error) {
	state, err := m.inspect(ctx)
	if err != nil {
		return nil, err
	}
	parts, err := c.Outputs(m.key.Secret, m.key.Version)
	if err != nil {
		return nil, err
	}
	pending := state.Pending != 0 || len(parts) == 0
	if state.Pending > 1 || (state.ReaderID != 0) != (len(parts) > 0) || pending && (r.Outcome == "done" || len(r.Receipts) > 0) {
		return nil, grantRefused
	}
	if len(parts) > 0 && !m.validGrant(parts, state) {
		return nil, grantRefused
	}
	if len(parts) > 0 {
		if err = m.checkReader(ctx, parts); err != nil {
			return nil, err
		}
	}
	if !pending {
		return parts, nil
	}
	if !write {
		if state.Pending != 0 && r.Creator == "" {
			return nil, grantRefused
		}
		return nil, nil
	}
	if r.Creator == "" || r.ApprovedPin == "" {
		return nil, grantRefused
	}
	if err = m.restore(ctx, c, func() bool { return ctx.Err() == nil }); err != nil {
		return nil, err
	}
	parts, err = c.Outputs(m.key.Secret, m.key.Version)
	if err != nil {
		return nil, err
	}
	state, err = m.inspect(ctx)
	if err != nil || state.Pending != 0 || !m.validGrant(parts, state) {
		return nil, grantRefused
	}
	return parts, nil
}

func (m managedRepair) validGrant(parts map[string][]byte, state grantState) bool {
	grant, err := gitserver.DecodeReaderGrant(parts)
	return err == nil && grant.Expires.After(time.Now()) && grant.Expires.Equal(state.ReaderExpires) && grant.Identity == m.key.Identity && grant.Project == m.project.ProjectID && state.ReaderID > 0 && grant.ID == state.ReaderID
}

func (d gitRoute) credential(ctx context.Context, a routeAccess, r engine.Record, write bool) (object, string, error) {
	var parts map[string][]byte
	var err error
	var managed *gitserver.ReaderGrant
	grant := ""
	if ref := d.binding.ReadCredentialsRef; ref != "" {
		grant = d.op.SecretVersions[ref]
		if grant == "" || a.proof.EngineGrants[d.target] != grant {
			return nil, "", grantRefused
		}
		parts, err = d.secret(ref)
	} else {
		if d.spec.Managed == nil {
			return nil, "", grantRefused
		}
		remote, e := d.projectAPI(ctx, a.access, d.id)
		if e != nil {
			return nil, "", e
		}
		job := managedRepair{remote: remote, project: repairProject{ProjectID: a.projectID}, key: d.readerKey(a, r)}
		parts, err = job.engineGrant(ctx, d.active, r, write)
		if err != nil || parts == nil {
			return nil, "", err
		}
		held, e := gitserver.DecodeReaderGrant(parts)
		if e != nil {
			return nil, "", grantRefused
		}
		managed = &held
		grant = fmt.Sprint(held.ID)
	}
	if err != nil {
		return nil, "", err
	}
	login, err := gitLogin(parts, a.access.reader.CA)
	if err != nil || bytes.Equal(login.Password, a.access.reader.Password) || bytes.Equal(login.Password, a.access.writer.Password) {
		return nil, "", grantRefused
	}
	login.URL, login.Branch = a.access.reader.URL, d.repo.Branch
	if a.watched != a.target {
		login.Branch = workspace.StagingBranch(a.target)
		a.access.reader.Branch = login.Branch
	}
	if head, e := a.copy.RemoteHead(ctx, login); e != nil || head != a.target {
		return nil, "", grantRefused
	}
	if err = a.engineRead(ctx, d.namespace, login); err != nil {
		return nil, "", err
	}
	secret := d.readerSecret(a.mark, managed)
	secret["data"] = map[string][]byte{"type": []byte("git"), "url": []byte(login.URL), "username": login.User, "password": login.Password}
	return secret, grant, nil
}

func (d gitRoute) readerSecret(mark string, managed *gitserver.ReaderGrant) object {
	secret := marked("Secret", "bootwright-"+d.name, d.namespace, mark)
	if managed != nil {
		annotations := metadata(secret)["annotations"].(object)
		annotations[readerIDMark] = fmt.Sprint(managed.ID)
		annotations[readerExpiryMark] = managed.Expires.Format(time.RFC3339)
	}
	secret["apiVersion"] = "v1"
	secret["type"] = "Opaque"
	metadata(secret)["labels"] = object{"argocd.argoproj.io/secret-type": "repository"}
	return secret
}

func (a routeAccess) receiptKey(ref api.ResourceCheck, r engine.Record) (string, string) {
	return "route/" + a.mark + "/" + keyOf(ref), digest([]any{a.id, a.instance.UID, a.projectID, r.Creator, r.Request, r.Receipts})
}

func (a routeAccess) owns(ref api.ResourceCheck, id string, r engine.Record) bool {
	if id == "" {
		return false
	}
	if len(r.Receipts) > 0 {
		if slices.Contains(r.Receipts, engine.Receipt{Kind: ref.Kind, Name: keyOf(ref), UID: id, Basis: a.id}) {
			return true
		}
		if !a.recoverReader(ref, r) {
			return false
		}
	}
	if r.Creator == "" {
		return false
	}
	saved, err := a.active.Outputs(a.receiptKey(ref, r))
	return err == nil && string(saved["uid"]) == id
}

func (a routeAccess) recoverReader(ref api.ResourceCheck, r engine.Record) bool {
	if ref.Kind != "Secret" || r.Creator == "" || r.Identity != a.mark || len(r.Receipts) != 5 || r.Disposition == "detach" || r.Disposition == "remove" {
		return false
	}
	v := r.Receipts[2]
	return v.Kind == ref.Kind && v.Name == keyOf(ref) && v.Basis == a.id && v.UID != "" && r.Receipts[4].UID == a.instance.UID
}

// Recheck every field that could widen an existing grant. API defaults
// outside the desired spec require review rather than implicit adoption.
func (a routeAccess) ensure(ctx context.Context, want object, write bool, r engine.Record) (engine.Receipt, error) {
	var empty engine.Receipt
	ref := resource(want)
	got, err := a.get(ctx, ref)
	if err != nil {
		return empty, err
	}
	if got == nil {
		if !write {
			return empty, nil
		}
		if (r.Outcome == "done" || len(r.Receipts) > 0) && !a.recoverReader(ref, r) {
			return empty, errors.New("engine.invalid: existing wiring missing")
		}
		data, err := json.Marshal(want)
		if err != nil {
			return empty, err
		}
		key, version := a.receiptKey(ref, r)
		saved, err := a.active.Outputs(key, version)
		if err != nil || len(saved) != 0 || r.Creator == "" {
			return empty, grantRefused
		}
		reply, err := a.Command(ctx, data, "create", "-f", "-", "-o", "json")
		if err != nil {
			return empty, err
		}
		var created object
		if json.Unmarshal(reply, &created) != nil || resource(created) != ref || uid(created) == "" || !sameContent(created, want) || digest(created["spec"]) != digest(want["spec"]) {
			return empty, grantRefused
		}
		if err = a.active.SaveOutputs(key, version, map[string][]byte{"uid": []byte(uid(created))}); err != nil {
			return empty, err
		}
		got, err = a.get(ctx, ref)
		if err != nil || got == nil {
			return empty, errors.New("safety.unknown-state")
		}
	}
	if !sameContent(got, want) || digest(got["spec"]) != digest(want["spec"]) {
		return empty, diagnostics.ErrForeign
	}
	receipt := engine.Receipt{Kind: ref.Kind, Name: keyOf(ref), UID: uid(got), Basis: a.id}
	if !a.owns(ref, uid(got), r) {
		return empty, diagnostics.ErrIdentityMismatch
	}
	return receipt, nil
}

func (d gitRoute) wiring(ctx context.Context, r engine.Record, write bool) (engine.Observation, error) {
	var o engine.Observation
	a, err := d.open(ctx)
	if err != nil {
		return o, err
	}
	o.Pin = digest([]string{a.id, a.mark, a.instance.UID, a.projectID, digest(a.proof)})
	if write && o.Pin != r.ApprovedPin {
		return o, grantRefused
	}
	o.Identity = a.mark
	for _, project := range d.projects(a) {
		receipt, err := a.ensure(ctx, project, write, r)
		if err != nil {
			return o, err
		}
		if receipt.UID != "" {
			o.Receipts = append(o.Receipts, receipt)
		}
	}
	if d.binding.ReadCredentialsRef == "" && len(r.Receipts) == 0 {
		// Refuse an unrecorded Secret before issuing any native grant.
		ref := api.ResourceCheck{APIVersion: "v1", Kind: "Secret", Namespace: d.namespace, Name: "bootwright-" + d.name}
		existing, err := a.get(ctx, ref)
		if err != nil {
			return o, err
		}
		if existing != nil && !a.owns(ref, uid(existing), r) {
			return o, grantRefused
		}
	}
	secret, grant, err := d.credential(ctx, a, r, write)
	if err != nil {
		return o, err
	}
	if secret != nil {
		recovery := a.recoverReader(resource(secret), r)
		if len(r.Receipts) > 0 && (!recovery || !slices.Equal(r.Receipts[:2], o.Receipts) || r.Receipts[3] != (engine.Receipt{Kind: "RepositoryGrant", Name: d.id, UID: grant, Basis: a.id})) {
			return o, grantRefused
		}
		receipt, err := a.ensure(ctx, secret, write, r)
		if err != nil {
			return o, err
		}
		if receipt.UID == "" && recovery {
			if r.Outcome == "done" {
				o.State, o.LiveDrift = "present", true
			} else {
				o.State, o.RetrySafe, o.Stopped = "partial", true, true
			}
			return o, nil
		}
		if receipt.UID != "" {
			o.Receipts = append(o.Receipts, receipt, engine.Receipt{Kind: "RepositoryGrant", Name: d.id, UID: grant, Basis: a.id})
		}
	}
	if len(o.Receipts) != 4 {
		if r.Outcome == "done" {
			return o, errors.New("engine.invalid: missing established grant")
		}
		o.State, o.Stopped, o.RetrySafe = "absent", true, r.Creator != "" && len(r.Receipts) == 0
		return o, nil
	}
	if len(r.Receipts) > 0 && (len(r.Receipts) != 5 || r.Receipts[4].Kind != "EngineRead" || r.Receipts[4].UID != a.instance.UID || r.Receipts[4].Name != a.instance.Name) {
		return o, grantRefused
	}
	o.Receipts = append(o.Receipts, engine.Receipt{Kind: "EngineRead", Name: a.instance.Name, UID: a.instance.UID, Basis: a.target})
	o.Advanced = len(r.Receipts) > 0 && !slices.Equal(r.Receipts, o.Receipts)
	o.State, o.Verified, o.Refresh = "present", true, true
	return o, nil
}
func (d gitRoute) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	return d.wiring(ctx, r, false)
}
func (d gitRoute) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	_, err := d.wiring(ctx, r, true)
	return err
}
