package build

import (
	"context"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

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
	if err := t.behind(ctx); err != nil {
		return err
	}
	return t.through(ctx, (*addon.Run).Apply)
}

// through goes through the steps of an add-on, to apply it or to connect it again, and saves what it gives.
func (t *try) through(ctx context.Context, do func(*addon.Run, context.Context, addon.Keeper) (map[string]any, error)) error {
	run, keeper, err := t.prepared(ctx)
	if err == nil && run.Cluster != nil {
		err = run.Cluster.Administrator(ctx) // CLUSTERS-29
	}
	if err != nil {
		return err
	}
	given, err := do(run, ctx, keeper)
	if err != nil {
		return err
	}
	return t.change(t.ID, func(r *store.Record) { r.Facts = given })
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
	if err != nil {
		return nil, err
	}
	lost, err := run.Losses(ctx)
	return texts(lost), err
}

func texts(refs []kube.Ref) []string {
	var all []string
	for _, ref := range refs {
		all = append(all, ref.String())
	}
	return all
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

// clustersOf gives the clusters that a run uses: its target, and those that its inputs name.
func clustersOf(run *input.Run) []*input.Object {
	used := []*input.Object{run.Target}
	for _, in := range run.Inputs {
		used = append(used, in.Object)
	}
	return slices.DeleteFunc(used, func(o *input.Object) bool { return o == nil || o.Kind.Name != "KubernetesCluster" })
}

// prepared gives the run with its last record.
func (t *try) prepared(ctx context.Context) (*addon.Run, addon.Keeper, error) {
	var target *cluster
	for _, o := range clustersOf(t.Run) {
		c, err := t.cluster(ctx, o) // it also gives the facts
		if err != nil {
			return nil, addon.Keeper{}, err
		}
		if o == t.Target {
			target = c
		}
	}
	run := t.resolved(t.Run)
	run.Build, run.Mark, run.Tools = t.Files, t.mark(t.ID), t.Render
	run.Last, _ = t.record(t.ID)
	if target != nil {
		run.Cluster = target.api
	}
	return run, addon.Keeper{
		Step:    t.step,
		Objects: func(all []store.Object) error { return t.change(t.ID, func(r *store.Record) { r.Objects = all }) },
		Lost:    func(lost []kube.Ref) error { return more(texts(lost), t.Loses) },
		Done: func(step string) error {
			return t.change(t.ID, func(r *store.Record) { r.Steps = append(slices.Clone(r.Steps), step) })
		},
		Program: func(ctx context.Context, p addon.Program) (*call.Result, error) { return t.program(ctx, p, target) },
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
	}, nil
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
	for _, capability := range in.From.Addon.Delivers {
		for _, o := range capability.Outputs {
			if o.Name == in.Output && o.Input != "" {
				return secretName(in.From, o.Input)
			} else if o.Name == in.Output {
				return outputName(in.From, o.Step, o.Output)
			}
		}
	}
	return ""
}

// asked is the call for a program of a step, without the login of its target and those of machines. It holds exactly what
// "What a program gets" in addons.md lists. own is the folder with the add-ons of the operator.
func (t *try) asked(p addon.Program, own string) *call.Call {
	module := call.Module{Folder: "addons/" + t.Run.Addon.Name, File: "programs/" + p.Step.Program.Path}
	if p.Step.Program.Extension != "" {
		module.Folder = "extensions/" + p.Step.Program.Extension
	} else if t.Run.Addon.Own {
		module.Folder = filepath.Join(own, module.Folder)
	}
	c := &call.Call{Unit: t.ID, Mark: t.mark(t.ID), Operation: call.Operation{Name: p.Operation}, Modules: []call.Module{module},
		Objects: in{t.Target.ID(): t.describe(t.Target)}, Inputs: maps.Clone(p.Inputs), Secrets: map[string]map[string]call.Private{}, Limit: p.Limit}
	objects, secrets := in{}, in{}
	for name, one := range t.Run.Inputs {
		switch {
		case one.Group == "secrets":
			c.Secrets[name], secrets[name] = private(t.value(secretName(t.Run, name))), one.Value
		case one.Group == "objects" && one.Object != nil:
			c.Objects[one.Object.ID()], objects[name] = t.describe(one.Object), one.Object.Name
		}
	}
	binding, spec := t.describe(t.Object), maps.Clone(t.Object.Spec)
	delete(spec, "overrides")
	spec["inputs"] = in{"values": p.Inputs["values"], "objects": objects, "secrets": secrets}
	binding["spec"], c.Object = spec, binding
	return c
}

// program runs a program of a step.
func (t *try) program(ctx context.Context, p addon.Program, target *cluster) (*call.Result, error) {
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
	if target != nil {
		c.Inputs["cluster"], c.Tools = in{"kubeconfig": call.Private{Value: target.login}}, target.tools
	}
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

// behind refuses a run while the branch of its repository is one that somebody else moved: `gitops-repos/` no longer says
// what the platform has (GIT-89).
func (t *try) behind(ctx context.Context) error {
	repository := plan.Repository(t.model, t.Run)
	if repository == nil {
		return nil
	}
	r, _ := t.record(repository.ID())
	if r.Outputs["commit"] == nil {
		return nil // nothing was pushed yet
	}
	commit, _, err := t.branch(ctx, repository)
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case err != nil: // a server that does not answer only gives a note
		t.note(reason(t.ID, err))
		return nil
	case slices.Contains(Pushed(r), commit):
		return nil
	}
	e := fail.New("git.behind", "Somebody else moved the branch of %s since Bootwright pushed to it.", repository.ID())
	e.Next = "Run `bootwright capture --name " + repository.ID() + "`, then `apply` again."
	return e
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
