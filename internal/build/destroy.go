package build

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// LookAway works out what `destroy` takes away, and what is lost with it (DESTROY-80). It changes only the
// copies of the repositories.
func (b *Builder) LookAway(ctx context.Context, units []string) ([]*plan.Removal, error) {
	root := func(id string) ([]string, error) { return b.rootFor(ctx, id) }
	gone, err := plan.Remove(b.known(), units, func(commit string) (*input.Model, error) { return b.Former(ctx, commit) }, root)
	if err != nil {
		return nil, err
	}
	problems := make([]fail.List, len(gone))
	err = parallel.Each(ctx, len(gone), func(ctx context.Context, i int) error {
		lost, err := b.losses(ctx, gone, gone[i])
		gone[i].Loses, problems[i] = append(gone[i].Loses, lost...), about(gone[i].ID, err)
		return nil
	})
	if err != nil {
		return nil, caused(ctx, err)
	}
	return gone, slices.Concat(problems...).Err()
}

// losses names what goes with a unit that its input does not say: what others have in the objects of an add-on
// (ADDONS-45), the disk that an installer took, and a repository whose server goes too and whose copy could not move. It
// fetches this copy before the question, and again before the login goes (GIT-97).
func (b *Builder) losses(ctx context.Context, gone []*plan.Removal, g *plan.Removal) ([]string, error) {
	if g.Object == nil {
		return nil, nil
	}
	t, err := b.away(ctx, g)
	if err != nil {
		return nil, err
	}
	stays := ofOthers(t.model, g.Object)
	switch {
	case stays && g.Object.Kind.Name != "GitRepository":
		return nil, nil
	case g.Run != nil && g.With == nil:
		return t.theirs(ctx)
	case plan.Physical(g.Object) && g.Object.Get("spec.os.install") != nil:
		return []string{g.ID + ": root disk " + t.rootDisk()}, nil
	case g.Object.Kind.Name == "GitRepository":
		if r, _ := b.record(g.ID); !HasPush(r) {
			return nil, nil
		}
		why, server := t.lastFetch(ctx, g.Object), "GitServer/"+g.Object.Text("spec.serverRef")
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if why == nil || stays || !slices.ContainsFunc(gone, func(one *plan.Removal) bool { return one.ID == server }) {
			return nil, nil
		}
		return []string{g.ID + ": its content on the server, because the copy on this controller cannot move there now. " + strings.TrimSuffix(reason(g.ID, why).Message, ".")}, nil
	}
	return nil, nil
}

// rootDisk names the disk that the installer reported (DISKS-8), else the declared one.
func (t *try) rootDisk() string {
	for _, disk := range []any{t.output("rootDisk"), t.Object.Get("spec.hardware.rootDisk")} {
		if name := plan.DiskName(asMap(disk)); name != "" {
			return name
		}
	}
	return "that its installer took"
}

// away gives the work on a unit with the input that its record names.
func (b *Builder) away(ctx context.Context, g *plan.Removal) (*try, error) {
	r, _ := b.record(g.ID)
	s, err := b.former(ctx, r.Known.Commit)
	if err != nil {
		return nil, err
	}
	t := b.try(s, g.Unit)
	t.asRecorded = true
	for name := range r.Uses {
		if strings.HasPrefix(name, "ClusterGroup/") {
			t.group = name // ENGINE-77
		}
	}
	return t, nil
}

// Destroy removes the units that LookAway gave, each one after those that need it (DESTROY-82). When the root of a group is
// not where LookAway found it, it changes nothing (GROUPS-10).
func (b *Builder) Destroy(ctx context.Context, gone []*plan.Removal) ([]Outcome, error) {
	err := b.unmoved(func() error {
		for _, workload := range slices.Sorted(maps.Keys(b.roots)) {
			if _, err := b.rootFor(ctx, workload); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, caused(ctx, err)
	}
	r := &removing{Builder: b, all: gone, gone: map[string]bool{}}
	at, jobs := map[string]int{}, make([]job, len(gone))
	for i, g := range gone {
		at[g.ID], jobs[i] = i, job{unit: g.ID}
		jobs[i].Resources = g.Exclusive
		for _, id := range g.Behind {
			jobs[i].Needs = append(jobs[i].Needs, at[id])
		}
		if g.With == nil { // what goes with something else is gone with it (DESTROY-83)
			jobs[i].work = func(ctx context.Context) error { return r.remove(ctx, g) }
		}
	}
	outcomes, err := b.run(ctx, jobs, parallel.Independent)
	for i, g := range gone {
		o := &outcomes[i]
		if o.Done = r.dropped(g.ID); o.Done || o.Err != nil {
			continue
		}
		others := slices.DeleteFunc(slices.Concat(g.With, g.Behind), r.dropped)
		o.Err = fail.New("build.waits", "its record stays until %s is gone", strings.Join(others, ", "))
		o.Err.Object = g.ID
	}
	return outcomes, err
}

// removing is one `destroy`.
type removing struct {
	*Builder
	all []*plan.Removal // each one behind those that need it

	going    sync.Map // units with a holder that goes already. What gets lost with them was looked at before that
	settling sync.Mutex
	gone     map[string]bool // of these units nothing is left
}

func (r *removing) dropped(unit string) bool { _, known := r.record(unit); return !known }

func (r *removing) remove(ctx context.Context, g *plan.Removal) error {
	if g.Object == nil {
		return r.settle(g.ID) // a cluster that others run
	}
	t, err := r.away(ctx, g)
	if err != nil {
		return err
	}
	if ofOthers(t.model, g.Object) { // DESTROY-87
		return r.settle(g.ID)
	}
	found, err := t.left(ctx) // SAFETY-1
	if err != nil {
		return err
	}
	with := slices.DeleteFunc(slices.Clone(r.all), func(one *plan.Removal) bool { return !slices.Contains(one.With, g.ID) })
	for _, one := range append(with, g) { // SAFETY-88
		lost, err := r.losses(ctx, r.all, one)
		if _, goes := r.going.Load(one.ID); err == nil && !goes { // else its server can be gone, after the copy moved (GIT-97)
			err = more(lost, one.Loses)
		}
		if err != nil {
			return err
		}
	}
	for _, one := range with { // it is not `done` any more, and the next engine must get what this one has
		r.going.Store(one.ID, true)
		err := r.change(one.ID, func(r *store.Record) {
			r.State, r.Destroying, r.Error = store.Working, true, nil
			takeBack(r, r.Offered || !r.HandedOver.IsZero())
		})
		if err != nil {
			return err
		}
	}
	if err := t.failed(ctx, t.remove(ctx, found)); err != nil { // DESTROY-85
		return err
	}
	if data := r.data(g); data != nil {
		e := fail.New("addons.data-stays", "Its data is still there, in %s.", strings.Join(data, ", "))
		e.Next = "Nothing to do when it is built again there: it goes on with this data. Else save what you need, then delete what is named with the tools of the cluster."
		t.note(e)
	}
	for _, one := range with {
		if left, _ := r.record(one.ID); left.Outputs["rootDisk"] != nil { // DESTROY-83
			e := fail.New("os.left", "Its system went with %s. So an entry that it has on a registration server stays there.", g.ID)
			e.Object = one.ID
			t.note(e)
		}
	}
	for _, m := range t.members() {
		if g.Object.Kind.Name == "KubernetesCluster" && plan.Physical(m.object) {
			e := fail.New("destroy.not-cleared", "Its disks keep what the cluster `%s` wrote. It must not start from them again.", g.Object.Name)
			e.Object = m.unit
			t.note(e)
		}
	}
	return r.settle(g.ID)
}

// data names the volume claims that stay (ADDONS-48): the record of a removed add-on has only these. One whose cluster goes
// too, or whose Namespace is of another add-on that goes, does not stay.
func (r *removing) data(g *plan.Removal) (names []string) {
	left, _ := r.record(g.ID)
	for _, claim := range left.Objects {
		cluster := cmp.Or(claim.Cluster, g.Target.ID())
		if !slices.ContainsFunc(r.all, func(one *plan.Removal) bool {
			other, _ := r.record(one.ID)
			return one.ID == cluster && one.Object != nil || slices.ContainsFunc(other.Objects, func(o store.Object) bool {
				return o.Kind == "Namespace" && !o.Existing && o.Name == claim.Namespace && cmp.Or(o.Cluster, one.Target.ID()) == cluster
			})
		}) {
			names = append(names, claim.Title())
		}
	}
	return names
}

// settle notes that nothing is left of a unit, and drops every record that can go now: that of the unit, and before it
// those of what went with it. What goes with several units keeps their records until the last one is gone. So a `destroy`
// that is killed can go on.
func (r *removing) settle(id string) error {
	r.settling.Lock()
	defer r.settling.Unlock()
	r.gone[id] = true
	for _, g := range r.all { // each one behind those that need it
		out := r.gone[g.ID] || g.With != nil && !slices.ContainsFunc(g.With, func(id string) bool { return !r.gone[id] })
		holds := slices.ContainsFunc(r.all, func(one *plan.Removal) bool { return slices.Contains(one.With, g.ID) && !r.dropped(one.ID) })
		if r.dropped(g.ID) || !out || holds {
			continue
		}
		if err := r.forget(g.ID); err != nil {
			return err
		}
	}
	return nil
}

// forget drops a record, and before it the values that its unit gave.
func (b *Builder) forget(unit string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.Writer.Drop(unit); err != nil {
		return err
	}
	b.ring.Drop(unit, b.records[unit].Secrets)
	delete(b.records, unit)
	return nil
}
