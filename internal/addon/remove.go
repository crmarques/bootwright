package addon

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/store"
)

// Applied renders a step again and gives its objects as they were applied, each with its recorded UID. One that the
// record names and that is not rendered any more has only its name, and one that was never applied is left out. So the
// comparison of the hand-over finds both.
func (r *Run) Applied(ctx context.Context, s *definition.Step) ([]kube.Object, error) {
	var rendered []kube.Object
	err := within(ctx, s, func(ctx context.Context) (err error) { rendered, err = r.content(ctx, s, nil); return err })
	if err != nil {
		return nil, err
	}
	applied := []kube.Object{}
	for _, o := range r.Last.Objects {
		if o.Step != s.Name || o.UID == "" {
			continue
		}
		metadata := map[string]any{"name": o.Name}
		if o.Namespace != "" {
			metadata["namespace"] = o.Namespace
		}
		found := kube.Object{"apiVersion": o.APIVersion, "kind": o.Kind, "metadata": metadata}
		if i := slices.IndexFunc(rendered, func(one kube.Object) bool { return kube.RefOf(one).Same(refOf(o)) }); i >= 0 {
			found = rendered[i]
		}
		found["metadata"].(map[string]any)["uid"] = o.UID
		applied = append(applied, found)
	}
	return applied, nil
}

// Misplaced names each object that the folders of a workload in Git give and that is not on the primary, or that is on another
// member. There, an `existing` object does not count, nor what a `secrets` step wrote, nor what the other records name
// (GROUPS-11). A volume claim counts: it can have the newer data.
func (r *Run) Misplaced(ctx context.Context, others []store.Object) (found []string, err error) {
	known := slices.Concat(others, r.Last.Objects)
	for _, s := range r.InGit() {
		err := within(ctx, s, func(ctx context.Context) error {
			objects, err := r.content(ctx, s, nil)
			for _, o := range objects {
				entry := existing(kube.RefOf(o), s)
				for _, member := range slices.Sorted(maps.Keys(r.Members)) {
					one, primary := recorded(s, member, kube.RefOf(o), nil), r.Members[member] == r.Cluster
					live, err := r.get(ctx, one)
					switch {
					case err != nil:
						return err
					case primary && live == nil:
						found = append(found, one.Title()+" is not there")
					case !primary && live != nil && (entry == nil || entry.FromRun) && !has(known, one):
						found = append(found, one.Title()+" is there")
					}
				}
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

// patience is the time in which a cluster must answer what a look asks. A program of the add-on does not count: it has a
// limit of its own.
var patience = time.Minute

// inTime limits the questions to a cluster, and says so when they take longer.
func inTime(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, limit, fail.New("safety.unknown", "The cluster did not answer within %s.", limit))
}

// Read looks whether everything of the last try stands (ADDONS-40). The answer is absent, present, partial or unknown,
// or that of a program.
func (r *Run) Read(ctx context.Context, k Keeper) (*call.Result, error) {
	var missing []string // what a finished run has, and this one has not
	left := false        // whether something of the run is there
	unknown := func(err error) (*call.Result, error) {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		reason := *fail.All(err)[0]
		reason.Code = "safety.unknown"
		return &call.Result{Answer: "unknown", Reason: &reason}, nil
	}
	short, cancel := inTime(ctx, patience)
	defer cancel()
	for _, o := range r.Last.Objects {
		live, err := r.get(short, o)
		if err != nil {
			return unknown(err)
		}
		if live == nil || !r.is(o, live) {
			missing = append(missing, o.Title()+" is gone")
		} else if !o.Existing {
			left = true
		}
	}
	for _, s := range r.Addon.Flow {
		if !slices.Contains(r.Last.Steps, s.Name) {
			missing = append(missing, "the step `"+s.Name+"` did not end")
		}
		if s.Program != nil && r.offers(s, "read") {
			result, err := k.Program(ctx, r.program(ctx, s, "read"))
			if err != nil {
				return unknown(err)
			}
			switch result.Answer {
			case "present":
				if left = true; !slices.Contains(r.Last.Steps, s.Name) {
					missing[len(missing)-1] += ", and its program finds something"
				}
			case "absent":
				missing = append(missing, "the program of the step `"+s.Name+"` finds nothing")
			case "partial":
				left, missing = true, append(missing, "the step `"+s.Name+"`: "+strings.TrimSuffix(result.Reason.Message, "."))
			default:
				return result, nil
			}
		}
	}
	if len(missing) > 0 && !left {
		return &call.Result{Answer: "absent"}, nil
	}
	if len(missing) == 0 {
		short, cancel := inTime(ctx, patience)
		defer cancel()
		for _, s := range r.Addon.Flow {
			var open []string
			err := kube.Retry(short, func() (err error) { open, err = r.open(short, r.checks(s)); return err })
			if err != nil {
				return unknown(refusal(theCluster, err))
			}
			missing = append(missing, open...)
		}
	}
	if len(missing) == 0 {
		return &call.Result{Answer: "present"}, nil
	}
	reason := fail.New("build.failed", "%s.", missing[0])
	reason.Object, reason.Detail = r.ID(), missing
	return &call.Result{Answer: "partial", Reason: reason}, nil
}

// is says whether a live object is the one of the record: by its UID, or, when its write was cut before the UID was
// known, by the mark. What a product makes has no mark: the record named it when it was proved absent.
func (r *Run) is(o store.Object, live kube.Object) bool {
	if o.UID != "" {
		return kube.Text(live, "metadata.uid") == o.UID
	}
	return hasMark(live, r.Mark) || r.fromRun(o)
}

// offers says whether the program of a step has an operation.
func (r *Run) offers(s *definition.Step, operation string) bool {
	files, name := r.Addon.Files, path.Join("programs", s.Program.Path)
	if s.Program.Extension != "" {
		files, name = r.Build, path.Join("extensions", s.Program.Extension, name)
	}
	text, _ := fs.ReadFile(files, name)
	return regexp.MustCompile(`(?m)^def ` + operation + `\(`).Match(text)
}

// Removable refuses an add-on with a program that cannot take its effect back (ADDONS-44).
func (r *Run) Removable() error {
	for _, s := range r.Addon.Flow {
		if s.Program != nil && !r.offers(s, "remove") {
			e := fail.New("destroy.not-removable", "The program of the step `%s` of the add-on `%s` cannot take back what it did.", s.Name, r.Addon.Name)
			e.Object = r.ID()
			return e
		}
	}
	return nil
}

// Remove deletes what the record names, from the last step to the first (ADDONS-43). It can be called again after a cut: so what
// stays with its data is in the record until the caller drops that.
func (r *Run) Remove(ctx context.Context, k Keeper) error {
	if err := r.Removable(); err != nil {
		return err
	}
	t := &try{Run: r, Keeper: k, objects: slices.Clone(r.Last.Objects)}
	if err := t.appeared(ctx); err != nil {
		return err
	}
	for _, s := range t.backward() {
		if s.Program != nil {
			t.Step(fmt.Sprintf("%s: takes back what `%s` did", s.Name, s.Program.Path))
			if _, err := t.Program(ctx, r.program(ctx, s, "remove")); err != nil {
				return err
			}
		}
		if err := t.clear(ctx, s, r.stays); err != nil {
			return err
		}
	}
	return nil
}

// drop deletes the objects that keep does not take, from the last step to the first (ADDONS-41). Right before, the caller
// hears what goes with them. The first time, it hears also that this is nothing.
func (t *try) drop(ctx context.Context, keep func(store.Object) bool, first bool) error {
	lost, err := t.losses(ctx, t.objects, outdated(t.objects, keep))
	if err == nil && (first || len(lost) > 0) {
		err = t.Lost(lost)
	}
	if err != nil {
		return err
	}
	for _, s := range t.backward() {
		if err := t.clear(ctx, s, keep); err != nil {
			return err
		}
	}
	return nil
}

// outdated gives the objects that go when keep says which entries of the record stay.
func outdated(all []store.Object, keep func(store.Object) bool) []store.Object {
	return slices.DeleteFunc(slices.Clone(all), func(o store.Object) bool {
		return o.Existing || slices.ContainsFunc(all, func(other store.Object) bool { return keep(other) && same(o, other) })
	})
}

// backward gives the steps from the last to the first. Those that only the record knows come before all others.
func (t *try) backward() []*definition.Step {
	steps := slices.Clone(t.Addon.Flow)
	for _, o := range t.objects {
		if !slices.ContainsFunc(steps, func(s *definition.Step) bool { return s.Name == o.Step }) {
			steps = append(steps, &definition.Step{Name: o.Step})
		}
	}
	slices.Reverse(steps)
	return steps
}

// clear deletes the objects of one step in reverse order, waits until all are gone, and takes them out of the record.
func (t *try) clear(ctx context.Context, s *definition.Step, keep func(store.Object) bool) error {
	stays := func(o store.Object) bool { return o.Step != s.Name || keep(o) }
	rest := slices.DeleteFunc(slices.Clone(t.objects), func(o store.Object) bool { return !stays(o) })
	if len(rest) == len(t.objects) {
		return nil
	}
	goes := outdated(t.objects, stays) // not one that another step has too, as a Namespace: it goes with the first of them
	t.Step(fmt.Sprintf("%s: deletes %d objects", s.Name, len(goes)))
	err := within(ctx, s, func(ctx context.Context) error {
		var last string
		err := kube.Retry(ctx, func() error {
			var open []string
			for _, o := range slices.Backward(goes) {
				last = o.Title()
				found, err := t.delete(ctx, o)
				if err != nil {
					return err
				}
				if found != "" {
					open = append(open, last+": "+found)
				}
			}
			return kube.NotYet(strings.Join(open, "; "))
		})
		return refusal(last, err)
	})
	if err != nil {
		return err
	}
	t.objects = rest
	return t.Objects(slices.Clone(rest))
}

// delete asks for the deletion of exactly the recorded object, and says what is still there.
func (t *try) delete(ctx context.Context, o store.Object) (string, error) {
	live, err := t.on(o).Get(ctx, refOf(o))
	if err != nil || live == nil || !t.is(o, live) {
		return "", err
	}
	if kube.Text(live, "metadata.deletionTimestamp") != "" {
		return finalizers(live), nil
	}
	return "it is still there", t.on(o).Delete(ctx, refOf(o), kube.Text(live, "metadata.uid"))
}

// stays says whether an object is a volume claim that the removal leaves: not one whose Namespace goes too, and not one that was
// perhaps never made.
func (r *Run) stays(o store.Object) bool {
	return o.Existing && o.UID != "" && isClaim(refOf(o)) && !slices.ContainsFunc(r.Last.Objects, func(one store.Object) bool {
		return !one.Existing && one.Kind == "Namespace" && one.Name == o.Namespace && one.Cluster == o.Cluster
	})
}

// Losses names what goes with the objects of the run when it is removed: each other object of its Namespaces, and each
// object of its CRDs (ADDONS-45). What Kubernetes puts into every Namespace, and what belongs to an object that is named,
// is left out. A volume claim is always named.
func (r *Run) Losses(ctx context.Context) ([]string, error) {
	return r.losses(ctx, r.Last.Objects, r.Last.Objects)
}

// Drops names in the same way what goes when the run starts again: with the objects of the last try that the new content
// does not have (ADDONS-41). It changes nothing. Of the Keeper it uses only Secret.
func (r *Run) Drops(ctx context.Context, k Keeper) ([]string, error) {
	if len(r.Last.Objects) == 0 {
		return nil, nil
	}
	t, err := r.start(ctx, k)
	if err != nil {
		return nil, err
	}
	return r.losses(ctx, t.objects, outdated(t.objects, t.wants))
}

// losses looks at the objects that go. all are those of the run.
func (r *Run) losses(ctx context.Context, all, gone []store.Object) ([]string, error) {
	ctx, cancel := inTime(ctx, 5*time.Minute)
	defer cancel()
	kinds := map[string][]*kube.Resource{} // by cluster
	var lost []string
	add := func(cluster string, objects []kube.Object) {
		for _, o := range objects {
			ref := store.Object{Cluster: cluster, APIVersion: kube.Text(o, "apiVersion"), Kind: kube.Text(o, "kind"),
				Namespace: kube.Text(o, "metadata.namespace"), Name: kube.Text(o, "metadata.name")}
			owners, _ := o["metadata"].(map[string]any)["ownerReferences"].([]any)
			ours := slices.ContainsFunc(all, func(one store.Object) bool { return same(one, ref) && r.is(one, o) })
			made := ref.Kind == "ConfigMap" && ref.Name == "kube-root-ca.crt" || ref.Kind == "ServiceAccount" && ref.Name == "default"
			if (!ours && !made && len(owners) == 0 || ref.Kind == "PersistentVolumeClaim") && !slices.Contains(lost, ref.Title()) {
				lost = append(lost, ref.Title())
			}
		}
	}
	for _, o := range gone {
		ref, cluster := refOf(o), r.on(o)
		if o.Existing || ref.Kind != "Namespace" && ref.Kind != "CustomResourceDefinition" {
			continue
		}
		live, err := r.get(ctx, o)
		if err != nil {
			return nil, err
		}
		if live == nil || !r.is(o, live) {
			continue
		}
		err = kube.Retry(ctx, func() (err error) {
			if ref.Kind == "CustomResourceDefinition" {
				served, err := cluster.Find(ctx, kube.Text(live, "spec.group")+"/"+kube.Text(live, "spec.versions[0].name"), kube.Text(live, "spec.names.kind"))
				if err != nil || served == nil {
					return err
				}
				objects, err := cluster.List(ctx, served, "")
				add(o.Cluster, objects)
				return err
			}
			if kinds[o.Cluster] == nil {
				all, err := cluster.Kinds(ctx)
				if err != nil {
					return err
				}
				kinds[o.Cluster] = slices.DeleteFunc(all, func(one *kube.Resource) bool { // what nobody can delete is only a view of something else
					return !one.Namespaced || one.Kind == "Event" || !slices.Contains(one.Verbs, "list") || !slices.Contains(one.Verbs, "delete")
				})
			}
			kinds := kinds[o.Cluster]
			found := make([][]kube.Object, len(kinds))
			err = parallel.Each(ctx, len(kinds), func(ctx context.Context, i int) (err error) {
				found[i], err = cluster.List(ctx, kinds[i], ref.Name)
				return err
			})
			if err == nil {
				add(o.Cluster, slices.Concat(found...))
			}
			return err
		})
		if err != nil {
			return nil, refusal(o.Title(), err)
		}
	}
	return lost, nil
}
