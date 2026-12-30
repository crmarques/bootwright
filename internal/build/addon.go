package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// addon goes through the steps of an add-on on its target. The package `addon` does the work, and gets from here what
// only the build has: records, secret values and calls.
func (t *try) addon(ctx context.Context) error {
	return t.through(ctx, (*addon.Run).Apply)
}

// captured refuses to build or to connect a run whose input no longer says what Git has (GIT-89).
func (t *try) captured(ctx context.Context) error {
	if t.Run == nil || plan.Repository(t.model, t.Run) == nil {
		return nil
	}
	branch, err := t.behind(ctx, plan.Repository(t.model, t.Run))
	if err != nil {
		return err
	}
	notes, err := t.inBinding(branch, true) // the push of this command has the folder, or an earlier one
	for _, note := range notes {
		t.note(note)
	}
	return err
}

// through goes through the steps of an add-on, to apply it or to connect it again, and saves what it gives.
func (t *try) through(ctx context.Context, do func(*addon.Run, context.Context, addon.Keeper) (map[string]any, error)) error {
	run, keeper, err := t.prepared(ctx)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(run.Members)) {
		if err := run.Members[id].Administrator(ctx); err != nil { // CLUSTERS-29
			return about(id, err).Err()
		}
	}
	if err := t.agree(); err != nil {
		return err
	}
	if t.Action == plan.Connect {
		if err := t.news(run); err != nil {
			return err
		}
	}
	given, err := do(run, ctx, keeper)
	if err != nil {
		return err
	}
	return t.change(t.ID, func(r *store.Record) { r.Facts = given })
}

// inBinding tells which values the binding of a run lacks, because nobody captured them yet. A run that is only connected
// gets them already (BUILD-22). One that is built is refused: its programs would install the old ones. pushed says that the
// branch has the folders too. Until then, the first push makes one again that the input lacks (COPIES-10).
func (t *try) inBinding(branch fs.FS, pushed bool) (notes fail.List, err error) {
	newer, notes := t.fromGit(t.resolved(t.Run), branch)
	if len(newer) == 0 {
		return notes, nil
	}
	var said, folders []string
	for _, one := range newer {
		said = append(said, "`"+one.name+"` in "+quoted(one.files))
		for _, file := range one.files {
			folders = append(folders, filepath.Dir(file)+"/")
		}
	}
	e := fail.New("git.behind", "Git has another value than the binding for %s.", strings.Join(said, ", and for "))
	if t.Action == plan.Connect {
		e.Message += " The add-on is connected with that of Git."
		e.Next = "Run `bootwright capture`."
		return append(notes, e), nil
	}
	e.Next = "Run `bootwright capture`, then `apply` again. When the binding is right, correct Git before that."
	if !pushed {
		slices.Sort(folders)
		e.Next = "When Git is right, run `bootwright capture`. When the binding is right, delete " + quoted(slices.Compact(folders)) +
			" and commit that. Then run `apply` again."
	}
	return notes, e
}

func quoted(names []string) string { return "`" + strings.Join(names, "` and `") + "`" }

// gitValue is a value of a run that its folders in `gitops-repos/` have, and its binding does not.
type gitValue struct {
	name  string
	value any
	files []string
}

// fromGit compares the folders of a run with its values (CAPTURE-10). For one that `capture` cannot write into the binding
// there is only a note, and the value of the binding counts. For one of another run its new output counts (BUILD-22).
func (t *try) fromGit(run *addon.Run, branch fs.FS) (newer []gitValue, notes fail.List) {
	note := func(format string, args ...any) {
		e := fail.New("git.behind", format, args...)
		e.Next = "Correct it in Git or in the binding, then run `bootwright capture`."
		notes = append(notes, e)
	}
	held := run.Held(branch)
	for _, h := range held {
		if h.Err != nil {
			note("The values of the step `%s` cannot be compared with those of the binding: %s", h.Step.Name, fail.All(h.Err)[0].Error())
		}
	}
	for _, declared := range run.Addon.Inputs.Values {
		name, s, in, found := declared.Name, declared.Schema, run.Inputs[declared.Name], addon.Found(held, declared)
		given := in != nil && in.From != nil
		if len(found) == 0 || given && run.Values[name] == nil { // nobody knows the output yet
			continue
		}
		if len(found) == 1 && len(definition.Differences("", s.Canonical(s.Complete(run.Values[name])), s.Canonical(found[0]))) == 0 {
			continue
		}
		var files []string
		for _, h := range held {
			if _, there := h.Values[name]; there {
				files = append(files, h.File)
			}
		}
		if given {
			notes = append(notes, t.ofOther(name, in, found, files, run.Values[name]))
			continue
		}
		said := fmt.Sprintf("Git has another value than the binding for `%s` in %s", name, quoted(files))
		_, unknown := t.model.Known(s, found[0])
		switch {
		case len(found) > 1:
			note("%s. `capture` does not take it, because these files do not have the same.", said)
		case len(s.Check("", found[0]))+len(unknown) > 0:
			note("%s. `capture` does not take it, because it is no value for this input.", said)
		default:
			newer = append(newer, gitValue{name, found[0], files})
		}
	}
	return newer, notes
}

// ofOther notes that Git has another value than the run that gives it (BUILD-22). It shows both, but nothing of the keyring.
func (t *try) ofOther(name string, in *input.Input, found []any, files []string, now any) *fail.Error {
	was, _ := json.Marshal(found)
	is, _ := json.Marshal(now)
	e := fail.New("git.behind", "Git has %s for `%s` in %s, and %s gives %s now. The programs of the add-on get the new one.",
		was[1:len(was)-1], name, quoted(files), in.From.ID(), is)
	t.mu.Lock()
	secret := t.ring.FoundIn([]byte(e.Message))
	t.mu.Unlock()
	if secret != "" {
		e.Message = fmt.Sprintf("Git has another value for `%s` in %s than %s gives now. The programs of the add-on get the new one. It is not shown, because it holds the value of %s.",
			name, quoted(files), in.From.ID(), secret)
	}
	e.Next = "When the new one is right, change it in Git, then run `bootwright capture`."
	return e
}

// news notes, before the first effect of a connect, what `destroy` needs when this one is cut: the input with the members of
// now, and that what the record then names on a member that was built again is on the new one.
func (t *try) news(run *addon.Run) error {
	return t.change(t.ID, func(r *store.Record) {
		r.Known, r.Objects, r.Uses = store.Source{Commit: t.commit, Digest: t.Digest}, run.Last.Objects, used(r)
		for id := range run.Members {
			if r.Uses[id] != t.records[id].Made {
				r.Uses[id] = "" // so the next `apply` connects it again (BUILD-23)
			}
		}
	})
}

func (t *try) readAddon(ctx context.Context) (*call.Result, error) {
	run, keeper, err := t.prepared(ctx)
	if err != nil {
		return nil, err
	}
	return run.Read(ctx, keeper)
}

func (t *try) removeAddon(ctx context.Context) error {
	run, keeper, err := t.prepared(ctx)
	if err == nil && !t.cleans { // no engine has it any more, so Git does not own it from now on (GROUPS-10)
		err = t.change(t.ID, func(r *store.Record) { r.Objects, r.HandedOver, r.Offered = run.Last.Objects, time.Time{}, false })
	}
	if err != nil {
		return err
	}
	return run.Remove(ctx, keeper)
}

// theirs names what others have in the objects of an add-on that goes (ADDONS-45). One that cannot be removed is refused
// (ADDONS-44).
func (t *try) theirs(ctx context.Context) ([]string, error) {
	run, _, err := t.prepared(ctx)
	if err == nil {
		err = run.Removable()
	}
	if err == nil {
		err = t.remade(ctx, run)
	}
	if err != nil {
		return nil, err
	}
	return run.Losses(ctx)
}

// remade refuses to remove a workload of Git whose content has other UIDs on the primary than in the record: a person moved it
// away and back, or the engine made it again. Else it would stay there unseen (GROUPS-12). For `apply`, that alone is no work,
// so the record gets a note that connects the workload.
func (t *try) remade(ctx context.Context, run *addon.Run) error {
	last, _ := t.record(t.ID)
	if !owned(last) {
		return nil
	}
	primary := t.Run.Primary().ID()
	e := fail.New("groups.primary", "What %s has of this workload is not what its record names.", primary)
	for _, o := range last.Objects {
		if o.Existing || isSecret(t.Run, o) { // it stays, or is not from Git
			continue
		}
		there, err := addon.Follow(ctx, o, primary, run.Cluster)
		if err != nil {
			return err
		}
		if there.UID != "" && there.UID != o.UID {
			e.Detail = append(e.Detail, there.Title()+" has another UID")
		}
	}
	if e.Detail == nil {
		return nil
	}
	e.Object, e.Next = t.ID, "Run `bootwright apply`. It connects the workload again, and the record gets these objects. Then repeat this command. "+
		"When an object is made anew all the time, take it out of Git instead, until it is gone."
	return errors.Join(e, t.change(t.ID, func(r *store.Record) {
		if r.State == store.Done { // else the next `apply` starts it again
			r.Uses = used(r)
			r.Uses[primary] = ""
		}
	}))
}

// resolved gives a run with its values and the facts that it can use.
func (t *try) resolved(run *input.Run) *addon.Run {
	return addon.New(t.model, run, t.files, func(id string) map[string]any {
		if !strings.Contains(id, " on ") {
			return t.factsOf(plan.Object(t.model, id))
		}
		r, _ := t.record(id)
		return r.Facts
	})
}

// clustersOf gives the clusters that a run uses: its target, those that its inputs name, and the members of a group among
// them (GROUPS-4).
func clustersOf(run *input.Run) (used []*input.Object) {
	add := func(named *input.Object) {
		for _, o := range named.StandsFor() {
			if o.Kind.Name == "KubernetesCluster" && !slices.Contains(used, o) {
				used = append(used, o)
			}
		}
	}
	add(run.Target)
	for _, in := range run.Inputs {
		if in.Object != nil {
			add(in.Object)
		}
	}
	return used
}

// prepared gives the run with its last record.
func (t *try) prepared(ctx context.Context) (*addon.Run, addon.Keeper, error) {
	logins, clusters := map[string]*cluster{}, map[string]*kube.Cluster{}
	for _, o := range clustersOf(t.Run) {
		if o.Built() && !t.Builder.done(o.ID()) && t.Run.Spares(o.ID()) {
			continue // what was never done waits for all of them, so this one is only read or connected again
		}
		c, err := t.cluster(ctx, o) // it also gives the facts
		if err != nil && ctx.Err() == nil && t.spares && t.Run.Spares(o.ID()) {
			continue
		}
		if err != nil {
			return nil, addon.Keeper{}, err
		}
		if logins[o.ID()] = c; t.Run.On(o) {
			clusters[o.ID()] = c.api
		}
	}
	last, err := t.last(ctx, clusters)
	if err != nil {
		return nil, addon.Keeper{}, err
	}
	run := t.resolved(t.Run)
	run.Build, run.Mark, run.Tools, run.Last = t.Files, t.mark(t.ID), t.Render, last
	run.Cluster, run.Members = clusters[t.Run.Primary().ID()], clusters
	if last.State == store.Done { // its binding is locked since, so only Git can have changed them (BUILD-22)
		newer, _ := t.fromGit(run, nil)
		for _, one := range newer {
			run.Values[one.name] = one.value
		}
	}
	return run, addon.Keeper{
		Step: t.step,
		Objects: func(all []store.Object) error {
			if t.spares {
				return errors.New("the objects of a run with a member left out are no objects for its record")
			}
			return t.change(t.ID, func(r *store.Record) { r.Objects = all })
		},
		Lost: func(lost []string) error { return more(lost, t.Loses) },
		Done: func(step string) error {
			return t.change(t.ID, func(r *store.Record) { r.Steps = append(slices.Clone(r.Steps), step) })
		},
		Program: func(ctx context.Context, p addon.Program) (*call.Result, error) { return t.program(ctx, p, logins) },
		Secret: func(from definition.PlacedSecret) (map[string][]byte, error) {
			name := outputName(t.Run, from.Step, from.Output)
			if from.Input != "" {
				name = secretName(t.Run, from.Input)
			}
			if value := t.value(name); value.Parts != nil {
				return value.Parts, nil
			}
			return nil, fail.New("secrets.value-missing", "The keyring has no value `%s`.", name)
		},
		New: func(name, member string) bool {
			if now, _ := t.record(member); member != "" && last.Uses[member] != now.Made { // also one that it did not use yet
				return true
			}
			from, key := t.Run.Inputs[name].From, secretName(t.Run, name)
			return slices.ContainsFunc(t.New, func(unit string) bool {
				r, _ := t.record(unit)
				return from != nil && from.ID() == unit || slices.Contains(r.Secrets, key)
			})
		},
	}, nil
}

// last gives the last record of a run. What a workload had on a cluster that was lost, or built again since, went with it. The
// content that Git owns is on the primary of now, with the UIDs that it has there, but not for a removal (GROUPS-12). For what
// the run still has on a cluster that is no member any more, it gets this cluster too. What is on a cluster that was left out
// does not count.
func (t *try) last(ctx context.Context, clusters map[string]*kube.Cluster) (store.Record, error) {
	last, _ := t.record(t.ID)
	all, primary := []store.Object{}, t.Run.Primary().ID()
	for _, o := range last.Objects {
		member := plan.Object(t.model, o.Cluster)
		now, known := t.record(o.Cluster)
		made := last.Uses[o.Cluster]
		lost := (member == nil || member.Built()) && (!known || made != "" && made != now.Made)
		switch {
		case o.Cluster == "":
		case owned(last) && !isSecret(t.Run, o) && !t.asRecorded:
			var err error
			if o, err = addon.Follow(ctx, o, primary, clusters[primary]); err != nil {
				return last, err
			}
		case lost || t.spares && clusters[o.Cluster] == nil:
			continue
		}
		all = append(all, o)
	}
	last.Objects = all
	for _, o := range last.Objects {
		if o.Cluster == "" || clusters[o.Cluster] != nil || t.Action == plan.Connect { // this one takes nothing away
			continue
		}
		member := plan.Object(t.model, o.Cluster)
		if member == nil {
			e := fail.New("safety.unknown", "It has objects on %s, which the input does not declare any more.", o.Cluster)
			e.Next = "Declare this cluster again, so that Bootwright can take them away."
			return last, e
		}
		c, err := t.cluster(ctx, member)
		if err != nil {
			return last, err
		}
		clusters[o.Cluster] = c.api
	}
	return last, nil
}

// isSecret says whether an object is one of those that a workload has on each member (GROUPS-7).
func isSecret(run *input.Run, o store.Object) bool {
	return slices.ContainsFunc(run.Addon.Flow, func(s *definition.Step) bool { return s.Name == o.Step && s.Secrets != nil })
}

// agree refuses a workload that takes something which is not the same on each member (GROUPS-5). It never shows a secret.
func (t *try) agree() error {
	for _, name := range slices.Sorted(maps.Keys(t.Run.Inputs)) {
		in := t.Run.Inputs[name]
		if in.From == nil {
			continue
		}
		given := func(run *input.Run) (value any, shown string) {
			if in.Group == "secrets" {
				return t.value(delivered(run, in.Output)).Parts, "a secret value"
			}
			r, _ := t.record(run.ID())
			return r.Facts[in.Output], fmt.Sprintf("`%v`", r.Facts[in.Output])
		}
		first, shown := given(in.From)
		var others []string
		for _, run := range t.model.RunsFor(in.From.Binding, t.Target) {
			if value, shown := given(run); t.Builder.done(run.ID()) && !reflect.DeepEqual(value, first) { // what is not done was left out
				others = append(others, "on "+run.Target.ID()+": "+shown)
			}
		}
		if others != nil {
			e := fail.New("groups.differs", "The input `%s` takes `%s` of %s, and this is not the same on each member.", name, in.Output, in.From.Binding.ID())
			e.Detail = append([]string{"on " + in.From.Target.ID() + ": " + shown}, others...)
			e.Next = "Give the named members the same value, or give the input a value of its own."
			return e
		}
	}
	return nil
}

// outputName is the name in the keyring of what a program step gave (secrets.md).
func outputName(run *input.Run, step, output string) string {
	return run.Binding.Name + "@" + run.Target.Name + "/" + step + "/" + output
}

// secretName is the name in the keyring of a secret input: a declared Secret, or what another run delivers.
func secretName(run *input.Run, name string) string {
	in := run.Inputs[name]
	switch {
	case in == nil:
		return ""
	case in.Object != nil:
		return keyring.Name(in.Object.Name)
	}
	return delivered(in.From, in.Output)
}

// delivered is the name in the keyring of a secret that a run delivers.
func delivered(run *input.Run, output string) string {
	for _, capability := range run.Addon.Delivers {
		for _, o := range capability.Outputs {
			if o.Name == output && o.Input != "" {
				return secretName(run, o.Input)
			} else if o.Name == output {
				return outputName(run, o.Step, o.Output)
			}
		}
	}
	return ""
}

// asked is the call for a program of a step, without the logins of clusters and machines. It holds exactly what
// "What a program gets" in addons.md lists. own is the folder with the add-ons of the operator.
func (t *try) asked(p addon.Program, own string) *call.Call {
	module := call.Module{Folder: "addons/" + t.Run.Addon.Name, File: "programs/" + p.Step.Program.Path}
	if p.Step.Program.Extension != "" {
		module.Folder = "extensions/" + p.Step.Program.Extension
	} else if t.Run.Addon.Own {
		module.Folder = filepath.Join(own, module.Folder)
	}
	c := &call.Call{Unit: t.ID, Mark: t.mark(t.ID), Operation: call.Operation{Name: p.Operation}, Modules: []call.Module{module},
		Objects: in{}, Inputs: maps.Clone(p.Inputs), Secrets: map[string]map[string]call.Private{}, Limit: p.Limit}
	about := func(named *input.Object) {
		for _, o := range append(named.StandsFor(), named) {
			c.Objects[o.ID()] = t.describe(o)
		}
	}
	about(t.Target)
	objects, secrets := in{}, in{}
	for name, one := range t.Run.Inputs {
		switch {
		case one.Group == "secrets":
			c.Secrets[name], secrets[name] = private(t.value(secretName(t.Run, name))), one.Value
		case one.Group == "objects" && one.Object != nil:
			about(one.Object)
			objects[name] = one.Object.Name
		}
	}
	if group := t.Run.Places(); group != nil {
		c.Inputs["places"] = in{"name": group.Name, "mark": t.mark(group.ID()), "objects": t.inGitOf(group)}
	}
	binding, spec := t.describe(t.Object), maps.Clone(t.Object.Spec)
	delete(spec, "overrides")
	spec["inputs"] = in{"values": p.Inputs["values"], "objects": objects, "secrets": secrets}
	binding["spec"], c.Object = spec, binding
	return c
}

// inGitOf gives the objects that the workloads of a group have in Git, as their records name them.
func (t *try) inGitOf(group *input.Object) []any {
	all := []any{}
	for _, run := range t.model.RunsOn(group) {
		r, _ := t.record(run.ID())
		for _, o := range r.Objects {
			if !isSecret(run, o) {
				all = append(all, in{"apiVersion": o.APIVersion, "kind": o.Kind, "namespace": o.Namespace, "name": o.Name})
			}
		}
	}
	return all
}

// loggedIn gives the call of a program the login of each cluster by its ID, and that of the target alone (GROUPS-4). Of a
// workload that is the primary (GROUPS-7).
func (t *try) loggedIn(c *call.Call, logins map[string]any) {
	c.Inputs["clusters"] = logins
	if login := logins[t.Run.Primary().ID()]; login != nil {
		c.Inputs["cluster"] = login
	}
}

// program runs a program of a step.
func (t *try) program(ctx context.Context, p addon.Program, clusters map[string]*cluster) (*call.Result, error) {
	own := ""
	if t.Run.Addon.Own {
		files, err := call.Unpack(t.files, filepath.Dir(t.Calls.Files))
		if err != nil {
			return nil, err
		}
		own = files
	}
	c, machines := t.asked(p, own), []*input.Object{t.Target}
	for _, one := range t.Run.Inputs {
		if one.Object != nil && one.Object.Kind.Name == "StorageCluster" {
			machines = append(machines, plan.Members(t.model, one.Object)...)
		}
	}
	c.Hosts = map[string]call.Host{}
	for _, o := range machines {
		if o.Kind.Name == "Machine" {
			c.Hosts[o.Name] = t.host(o)
		}
	}
	logins := in{}
	c.Tools = map[string]string{}
	for id, one := range clusters {
		logins[id] = in{"kubeconfig": call.Private{Value: one.login}}
		maps.Copy(c.Tools, one.tools)
	}
	if target := clusters[t.Run.Primary().ID()]; target != nil {
		maps.Copy(c.Tools, target.tools) // CALLS-29: each cluster can want another version, and most of the work is on this one
	}
	t.loggedIn(c, logins)
	if p.Operation != "program" {
		return t.start(ctx, c, nil)
	}
	outputs, specs := stepOutputs(p.Step)
	c.Operation.Outputs = outputs
	return t.start(ctx, c, func(outputs map[string]any) error {
		return t.keep(t.ID, outputs, func(name string) (string, keyring.Spec) { return outputName(t.Run, p.Step.Name, name), specs[name] },
			func(r *store.Record, name string, value any) { r.Outputs[p.Step.Name+"/"+name] = value })
	})
}

// stepOutputs names what the program of a step gives, and says what each secret one must be.
func stepOutputs(s *definition.Step) (outputs []call.Output, specs map[string]keyring.Spec) {
	specs = map[string]keyring.Spec{}
	for _, o := range s.Program.Outputs {
		one, spec := call.Output{Name: o.Name}, keyring.Spec{Type: o.Type, Parts: o.Parts}
		if o.Type != "value" {
			one.Secret, one.Parts, specs[o.Name] = true, parts(spec), spec
		}
		outputs = append(outputs, one)
	}
	return outputs, specs
}

// repositoryFolder gives `gitops-repos/<name>/` of the input, or nil when it is not there.
func (t *try) repositoryFolder(o *input.Object) fs.FS {
	folder := "gitops-repos/" + o.Name
	if about, err := fs.Stat(t.files, folder); err != nil || !about.IsDir() {
		return nil
	}
	files, _ := fs.Sub(t.files, folder)
	return files
}
