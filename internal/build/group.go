package build

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// This file finds the root of a group, whose workloads people can move without Bootwright (GROUPS-11).

// root is what the look for the root of a group decides.
type root struct {
	on    []string // the clusters that have it, or an application of it
	goes  []string // those of them that are deleting it, or an application of it
	stops error    // why nothing that names the group starts
	again bool     // nobody has it, and the engine of the primary gets it once more
}

func (r root) String() string {
	found := "on no member"
	if r.on != nil {
		found = "on " + strings.Join(r.on, " and on ")
	}
	if r.goes != nil {
		found += ", and " + strings.Join(r.goes, " and ") + " deletes it"
	}
	if r.stops != nil {
		found += ", and the group stops"
	}
	return found
}

// groups looks once for the root of each group that has a workload and that a unit with work names. Everything after it uses
// what it finds: a second workload beside the first one could destroy its data. The notes name each member that is silent.
func (b *Builder) groups(ctx context.Context, w *Work) (notes fail.List, err error) {
	m := w.source.model
	for _, group := range m.Objects("ClusterGroup") {
		workloads := slices.DeleteFunc(slices.Clone(m.Runs), func(run *input.Run) bool { return run.Target != group })
		named := func(u *plan.Unit) bool { return u.Action != plan.Skip && u.Groups(m)[group.ID()] != "" }
		if len(workloads) == 0 || !slices.ContainsFunc(w.Units, named) {
			continue
		}
		found, silent, err := b.rootOf(ctx, w.source, group)
		if err != nil {
			return nil, err
		}
		workloads = slices.DeleteFunc(workloads, func(run *input.Run) bool { r, _ := b.record(run.ID()); return !owned(r) })
		primary, placing := group.StandsFor()[0], plan.Placing(m, b.known(), group.ID())
		last, _ := b.record(placing)
		placed := b.done(placing) || last.Removing // so what it made knows where the root is, and nothing here does
		switch alone := len(found.on) == 1 && found.on[0] == primary.ID(); {
		case found.goes != nil || placing != "" && len(found.on) > 1:
			found.stops = moves(group.ID(), placing, found)
		case found.on != nil && !alone:
			e := fail.New("groups.primary", "The root of %s, or an application of it, is on %s, and `primaryRef` names `%s`.", group.ID(), strings.Join(found.on, " and on "), primary.Name)
			if e.Next = "Name in `primaryRef` the member that has the root."; len(found.on) > 1 {
				e.Next = "Delete the root and its applications on the wrong member, and name the other one in `primaryRef`."
			}
			found.stops = e
		case len(workloads) == 0 && !placed: // Git owns none yet, so nothing else counts
		case alone:
			notes = append(notes, silent...)
		case silent != nil:
			found.stops = inside("", silent)
		case placed && b.renewed(placing, group):
			found.stops = anew(group.ID(), placing)
		case placed:
			found.stops = moves(group.ID(), placing, found)
		default:
			found.stops = b.whole(ctx, w.source, primary, workloads)
			found.again = found.stops == nil
		}
		if err := caused(ctx, nil); err != nil {
			return nil, err
		}
		b.roots[group.ID()] = found
		for _, u := range w.Units {
			if !found.again || u.Object.Kind.Name != "GitOpsEngine" || u.Target != primary {
				continue
			}
			if u.Action == plan.Skip {
				u.Action = plan.Extend
			}
			u.Gets = append(u.Gets, slices.DeleteFunc(workloads, func(run *input.Run) bool { return slices.Contains(u.Gets, run) })...)
		}
	}
	return notes, nil
}

// moves says that something else works on the root of a group now. Nobody may help it: what a person deletes on a member can
// be deleted on the other one too, with its data (GROUPS-11).
func moves(group, placing string, found root) *fail.Error {
	e := fail.New("groups.primary", "The root of %s, or an application of it, is %s. So something moves the group now, or cleans up.", group, found)
	e.Next = "Wait until one member alone has it, and delete nothing on a member: the data can go with it. Then name this member in `primaryRef`."
	if _, on, _ := strings.Cut(placing, " on "); on != "" {
		e.Next = "Look at " + on + ": " + input.Short(placing) + " places this root. When a member is lost, a person moves the group from there. " + e.Next
	}
	return e
}

// renewed says that no member is one that this run was connected to: each was built again since, or was forgotten and will be.
// One that is not `done` was not asked for the root, so nobody knows it.
func (b *Builder) renewed(placing string, group *input.Object) bool {
	last, _ := b.record(placing)
	return !slices.ContainsFunc(group.StandsFor(), func(one *input.Object) bool {
		now, known := b.record(one.ID())
		return known && (now.State != store.Done || now.Made == last.Uses[one.ID()])
	})
}

// anew says how a placed group begins again when each of its members is a new one. One that was only forgotten can still run it.
func anew(group, placing string) *fail.Error {
	_, on, _ := strings.Cut(placing, " on ")
	e := fail.New("groups.primary", "The root of %s is on no member. Each member is new, or its record was forgotten.", group)
	e.Next = "First make sure that no forgotten member still runs. Then look at " + on + ": " + input.Short(placing) + " places this root, and " + on +
		" brings it as soon as it knows a new member. Then run `bootwright apply` again. " +
		"The workloads begin without their old data. That can still be in its storage, so delete nothing there. When the root does not come, name " + input.Short(placing) +
		" in `bootwright destroy`, together with the engine of its cluster when Git owns it. Then run `bootwright apply`."
	return e
}

// inside puts what an error is about into its message. The unit or the group that stops for it takes the place.
func inside(about string, err error) *fail.Error {
	e := reason(about, err)
	e.Message, e.Object = e.Object+": "+e.Message, ""
	return e
}

// unmoved looks once more, after the question of the command: a person can move a root while it waits (GROUPS-11).
func (b *Builder) unmoved(look func() error) error {
	before := maps.Clone(b.roots)
	if err := look(); err != nil {
		return err
	}
	var changed fail.List
	for _, name := range slices.Sorted(maps.Keys(b.roots)) {
		was, now := before[name], b.roots[name]
		if was.String() == now.String() {
			continue
		}
		e := fail.New("groups.primary", "Something changed while this command waited. Before, the root was found %s. Now it is found %s.", was, now)
		if e.Object, e.Next = name, "Nothing was changed. Run the command again."; now.stops != nil {
			e.Detail = append(e.Detail, now.stops.Error())
		}
		changed = append(changed, e)
	}
	return changed.Err()
}

// stopped says why a unit does not start because of a group that it names.
func (t *try) stopped() error {
	for name := range t.Groups(t.model) {
		if err := t.roots[name].stops; err != nil {
			return err
		}
	}
	return nil
}

// whole proves that the primary has each object of the workloads, and that no other member has one. It names those that are
// not as they must be.
func (b *Builder) whole(ctx context.Context, s *source, primary *input.Object, workloads []*input.Run) error {
	var wrong, names []string
	for _, run := range workloads {
		found := []string{"the cluster is not built"}
		if b.done(primary.ID()) {
			t := b.try(s, plan.Find(s.model, run.ID()))
			t.spares = true
			prepared, _, err := t.prepared(ctx)
			if err == nil {
				found, err = prepared.Misplaced(ctx, b.besides(run.ID()))
			}
			if err != nil {
				return inside(run.ID(), err)
			}
		}
		for _, one := range found {
			wrong = append(wrong, run.ID()+": "+one)
		}
		if found != nil {
			names = append(names, input.Short(run.ID()))
		}
	}
	if wrong == nil {
		return nil
	}
	e := fail.New("groups.primary", "No member has the root of %s, and %s does not have everything of its workloads, or another member has something too.", workloads[0].Target.ID(), primary.ID())
	e.Detail = wrong
	e.Next = "Finish the change to the primary with the tools of the vendor. Only when no member runs a workload any more, and its data is lost too, " +
		"run `bootwright forget --name " + strings.Join(names, ",") + "`: the next `apply` builds it on the primary."
	return e
}

// besides gives the objects in the records of all other units, each with its cluster.
func (b *Builder) besides(unit string) (all []store.Object) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, r := range b.records {
		_, target, _ := strings.Cut(id, " on ")
		for _, o := range r.Objects {
			if o.Cluster = cmp.Or(o.Cluster, target); id != unit {
				all = append(all, o)
			}
		}
	}
	return all
}

// rootOf finds the clusters that have the root of a group or an application of it. It asks each member, and each cluster that
// was one, when it is `done`. silent says which ones gave no answer, and why.
func (b *Builder) rootOf(ctx context.Context, s *source, group *input.Object) (found root, silent fail.List, err error) {
	var clusters []string
	for _, member := range group.StandsFor() {
		clusters = append(clusters, member.ID())
	}
	for id, r := range b.known() {
		if strings.HasSuffix(id, " on "+group.ID()) { // the members of its last `apply`, and where it has something
			_, members, _ := strings.Cut(r.Uses[group.ID()], " of ")
			for name := range strings.SplitSeq(members, ", ") {
				clusters = append(clusters, "KubernetesCluster/"+name)
			}
			clusters = append(clusters, r.On...)
		}
	}
	slices.Sort(clusters)
	clusters = slices.DeleteFunc(slices.Compact(clusters), func(cluster string) bool { return !b.done(cluster) })
	has, goes, notes := make([]bool, len(clusters)), make([]bool, len(clusters)), make([]*fail.Error, len(clusters))
	err = parallel.Each(ctx, len(clusters), func(ctx context.Context, i int) error {
		found, err := b.rootOn(ctx, s, group.ID(), clusters[i])
		if err == nil && found != nil && (found.Answer == "unknown" || found.Answer == "foreign") {
			err = notPresent(found)
		}
		switch {
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case err != nil:
			why := reason(clusters[i], err)
			notes[i] = fail.New("safety.unknown", "Nobody knows whether it has the root of %s: %s", group.ID(), why.Message)
			notes[i].Object, notes[i].Detail = clusters[i], why.Detail
			notes[i].Next = "When it is away, bring it back. When it is lost for good, run `bootwright forget` with everything that is lost, such as its machines."
			if found != nil && found.Answer == "foreign" {
				notes[i].Next = "Find out who made it. Something else, such as a hub, can place it there: then only that takes it away. " +
					"Else, when nobody needs it and what it applies, delete it."
			}
		case found != nil:
			there, _ := found.Outputs["group"].([]any)
			leaving, _ := found.Outputs["leaving"].([]any)
			has[i], goes[i] = len(there) > 0, len(leaving) > 0
		}
		return nil
	})
	for i, cluster := range clusters {
		if has[i] {
			found.on = append(found.on, cluster)
		} else if notes[i] != nil {
			silent = append(silent, notes[i])
		}
		if goes[i] {
			found.goes = append(found.goes, cluster)
		}
	}
	return found, silent, err
}

// rootFor is rootOf for `destroy`: with the input of the record of a workload. It fails when somebody may have it unseen, and
// when something moves the group now. It keeps what it finds for the second look.
func (b *Builder) rootFor(ctx context.Context, workload string) ([]string, error) {
	r, _ := b.record(workload)
	s, err := b.former(ctx, r.Known.Commit)
	if err != nil {
		return nil, err
	}
	group := plan.Find(s.model, workload).Target
	found, silent, err := b.rootOf(ctx, s, group)
	placing := plan.Placing(nil, b.known(), group.ID()) // it goes with the same command, or the workload would not (GROUPS-14)
	switch {
	case err != nil:
	case found.on == nil && silent != nil:
		err = silent.Err()
	case found.goes != nil || placing != "" && len(found.on) != 1:
		err = moves(group.ID(), placing, found)
	}
	b.roots[workload] = found
	return found.on, err
}

// rootOn asks the engine of a cluster for the root of a group. It gives nil when no engine can be there.
func (b *Builder) rootOn(ctx context.Context, s *source, group, cluster string) (*call.Result, error) {
	var engine *plan.Unit
	if o := plan.Object(s.model, cluster); o != nil {
		engine = engineOn(s.model, o)
	}
	if engine == nil { // the input of now does not give it one any more
		for id, r := range b.known() {
			if strings.HasPrefix(id, "GitOpsEngine/") && strings.HasSuffix(id, " on "+cluster) {
				var err error
				if s, err = b.former(ctx, r.Commit); err != nil {
					return nil, err
				}
				engine = plan.Find(s.model, id)
			}
		}
	}
	if engine == nil {
		return nil, nil
	}
	t := b.try(s, engine)
	if t.group = group; t.namespace(t.Target) == nil { // what installs it is not there
		return nil, nil
	}
	return t.readEngine(ctx)
}

// engineOn gives the engine of a cluster, or nil.
func engineOn(m *input.Model, cluster *input.Object) *plan.Unit {
	for _, o := range m.Objects("GitOpsEngine") {
		if u := plan.Find(m, input.UnitID(o, cluster)); u != nil {
			return u
		}
	}
	return nil
}
