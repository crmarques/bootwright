package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

var rotationPending = errors.New("apply.pending-object: complete the full Git credential rotation with unchanged project identities and a verified backup")

func (p managedGrants) grantIDs(namespace int64) (map[string]int64, error) {
	ids := map[string]int64{}
	for _, role := range []string{"reader", "writer"} {
		parts, err := p.store.Outputs(p.key+"/"+role, p.version)
		if err != nil {
			return nil, err
		}
		grant, err := gitserver.DecodeControllerGrant(parts)
		if err != nil || grant.ID <= 0 || namespace <= 0 || grant.Namespace != namespace {
			return nil, grantRefused
		}
		ids[role] = grant.ID
	}
	if ids["reader"] == ids["writer"] {
		return nil, grantRefused
	}
	return ids, nil
}

type rotationReview struct {
	Context                string    `json:"context"`
	Server                 string    `json:"server"`
	Previous               string    `json:"previous"`
	Next                   string    `json:"next"`
	Copy                   string    `json:"copy"`
	ExternalHoldersCleared bool      `json:"externalHoldersCleared"`
	Checked                time.Time `json:"checked"`
	Expires                time.Time `json:"expires"`
}

func (p rotationReview) matches(owner string, g engine.GrantRotation, now time.Time) bool {
	return p.Context == owner && p.Server == g.Server && p.ExternalHoldersCleared && p.Next == g.Next && p.Previous == g.Previous && fresh(p.Checked, p.Expires, now)
}

type Rotation struct {
	Record       engine.GrantRotation
	server       gitServer
	adapter      managedServer
	publications map[string]publication
	run          *engine.Execution
}

func (g gitServer) generation(version string) managedGrants {
	m := g.spec.Managed
	ref, _ := g.adapter()
	id := digest([]string{g.active.ID, ref.Name, m.AddonBindingRef, m.URL, m.Namespace})
	return managedGrants{g.active, "git-server/" + id, digest([]string{id, m.ManagementTokenRef, version})}
}

func PlanRotation(ctx context.Context, run *engine.Execution, available bool) (*Rotation, error) {
	state := run.State
	var change *Rotation
	for _, step := range run.Operation.Plan.Steps {
		g, ok := run.Drivers[step.ID].(gitServer)
		if !ok || g.spec.Managed == nil {
			continue
		}
		server := strings.TrimPrefix(step.ID, "GitServer/")
		ref := g.spec.Managed.ManagementTokenRef
		prior := state.Records[step.ID]
		existing := state.Rotation
		if existing == nil || existing.Server != server {
			if prior.Outcome == "" || prior.Pins[ref] == g.op.SecretVersions[ref] {
				continue
			}
			if existing != nil {
				return nil, rotationPending
			}
		}
		if !available || change != nil || prior.Pins[ref] == "" || g.op.SecretVersions[ref] == "" || prior.Identity != g.spec.Managed.URL || prior.Request != step.Request {
			return nil, rotationPending
		}
		access, err := g.managedBase()
		if err != nil {
			return nil, err
		}
		adapter, err := g.management(access)
		if err != nil || adapter.namespaceID <= 0 {
			return nil, grantRefused
		}
		old := g.generation(prior.Pins[ref])
		next := g.grants()
		if existing != nil {
			old.version = existing.Previous
		}
		ids, err := old.grantIDs(adapter.namespaceID)
		if err != nil || old.version == next.version {
			return nil, grantRefused
		}
		rec := engine.GrantRotation{Server: server, Previous: old.version, Next: next.version, NamespaceID: adapter.namespaceID, OldIDs: ids}
		jobs := map[string]publication{}
		for id, driver := range run.Drivers {
			p, ok := driver.(publication)
			if !ok || p.repo.ServerRef != server || id != "GitRepository/"+p.name {
				continue
			}
			r := state.Records[id]
			if r.Outcome != "done" || len(r.Receipts) != 1 || r.Receipts[0].Kind != "GitBranch" || r.Receipts[0].Basis != run.Operation.Commits[p.name] {
				return nil, rotationPending
			}
			jobs[id] = p
		}
		rec.Consumers = slices.Sorted(maps.Keys(jobs))
		if len(jobs) == 0 || !allConsumers(g.runtime, state, step.ID) {
			return nil, rotationPending
		}
		if existing != nil {
			rec.NewIDs = existing.NewIDs
			rec.Retired = maps.Clone(existing.Retired)
			if !validRetirement(rec) {
				return nil, rotationPending
			}
			if digest(rec) != digest(existing) {
				return nil, rotationPending
			}
		}
		change = &Rotation{Record: rec, server: g, adapter: adapter, publications: jobs, run: run}
	}
	if change == nil && state.Rotation != nil {
		return nil, rotationPending
	}
	return change, nil
}

func (r *Rotation) Prepare(ctx context.Context) error {
	state := r.run.State
	state.Rotation = &r.Record
	if err := r.run.Save(state); err != nil {
		return err
	}
	p := r.server.grants()
	status, err := p.reconcile(ctx, r.adapter, true)
	if err != nil || !status.Ready {
		return errors.Join(rotationPending, err)
	}
	ids, err := p.grantIDs(r.Record.NamespaceID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == r.Record.OldIDs["reader"] || id == r.Record.OldIDs["writer"] {
			return grantRefused
		}
	}
	r.Record.NewIDs = ids
	if err = r.verify(ctx); err != nil {
		return err
	}
	return r.run.Save(state)
}
func (r *Rotation) verify(ctx context.Context) error {
	p := r.server.grants()
	ids, err := p.grantIDs(r.Record.NamespaceID)
	if err != nil || !maps.Equal(ids, r.Record.NewIDs) {
		return grantRefused
	}
	if status, err := p.reconcile(ctx, r.adapter, false); err != nil || !status.Ready {
		return grantRefused
	}
	for _, id := range r.Record.Consumers {
		d := r.publications[id]
		rec := r.run.State.Records[id]
		repo, err := d.review(ctx, rec)
		if err != nil {
			return err
		}
		remote, err := d.projectAPI(ctx, repo.access, id)
		if err != nil {
			return err
		}
		project, err := remote.Inspect(ctx)
		if err != nil || !project.Protected || project.NamespaceID != r.Record.NamespaceID || fmt.Sprint(project.Project) != rec.Receipts[0].UID || project.Pending != 0 {
			return grantRefused
		}
		if err = repo.copy.VerifyReader(ctx, repo.access.reader, repo.target); err != nil {
			return err
		}
		if err = repo.copy.VerifyWriter(ctx, repo.access.writer, repo.target); err != nil {
			return err
		}
	}
	return nil
}
func (r *Rotation) Review(ctx context.Context) (string, error) {
	c := r.server.active
	var proof rotationReview
	now := time.Now()
	if protectedDocument(filepath.Join("/etc/bootwright/rotations", c.ID, r.Record.Server+".json"), &proof) != nil || !proof.matches(c.ID, r.Record, now) || !c.VerifiedKeyring(ctx, proof.Copy) {
		return "", rotationPending
	}

	return digest(proof), nil
}
func validRetirement(g engine.GrantRotation) bool {
	for role, id := range g.Retired {
		if (role != "reader" && role != "writer") || id <= 0 || g.OldIDs[role] != id || len(g.NewIDs) != 2 || id == g.NewIDs["reader"] || id == g.NewIDs["writer"] {
			return false
		}
	}
	return true
}
func (r *Rotation) Retire(ctx context.Context, pin string) error {
	if !validRetirement(r.Record) {
		return grantRefused
	}
	if r.Record.Retired == nil {
		r.Record.Retired = map[string]int64{}
	}
	for _, role := range []string{"reader", "writer"} {
		if err := r.verify(ctx); err != nil {
			return err
		}
		if r.adapter.namespaceID != r.Record.NamespaceID {
			return grantRefused
		}
		if current, err := r.Review(ctx); err != nil || current != pin {
			return reviewRequired
		}
		if err := r.adapter.Retire(ctx, r.Record.Previous, role, r.Record.OldIDs[role]); err != nil {
			return err
		}
		// The adapter also verifies absence on replay. Never assume a
		// completed revoke merely because its checkpoint survived.
		if r.Record.Retired[role] == 0 {
			r.Record.Retired[role] = r.Record.OldIDs[role]
			r.run.State.Rotation = &r.Record
			if err := r.run.Save(r.run.State); err != nil {
				return err
			}
		}
	}
	r.run.State.Rotation = nil
	return r.run.Save(r.run.State)
}

// Include consumers from both inventories. Omitting a previously enrolled
// reader cannot authorize revocation of credentials still used by that reader.
func allConsumers(rt *runtime, state *engine.State, key string) bool {
	graph, err := plan.Build(rt.b, nil, false)
	if err != nil {
		return false
	}
	children := map[string][]string{}
	for _, s := range graph.Steps {
		for _, n := range s.Needs {
			children[n] = append(children[n], s.ID)
		}
	}
	for id, r := range state.Records {
		for _, n := range r.Needs {
			children[n] = append(children[n], id)
		}
	}
	return coveredConsumers(children, rt.steps, state.Records, key)
}
func coveredConsumers(edges map[string][]string, steps map[string]plan.Step, records map[string]engine.Record, key string) bool {
	seen := map[string]bool{}
	queue := []string{key}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		s, ok := steps[id]
		r := records[id]
		if !ok || r.Outcome != "done" || r.Request != s.Request || r.Immutable != s.Immutable || !slices.Equal(s.Needs, r.Needs) {
			return false
		}
		queue = append(queue, edges[id]...)
	}
	return true
}
