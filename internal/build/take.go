package build

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// This file is about what a person built with a runbook (CONTEXT-21). What the pages kept proves nothing: a unit gets
// its record only when `read` answers for it.

// Gift is a value that a unit gives to the keyring, and what it must be. When it is free, an operator can bring it instead.
type Gift struct {
	Unit string
	Spec keyring.Spec
	Free bool
}

// Gives names each value that a unit of the input gives (SECRETS-117).
func Gives(model *input.Model) (map[string]Gift, error) {
	p, err := plan.Make(model, nil, nil)
	if err != nil {
		return nil, err
	}
	all, b := map[string]Gift{}, &Builder{}
	for _, u := range p.Units {
		for _, one := range b.try(&source{model: model}, u).gives() {
			if one.key != "" {
				all[one.key] = Gift{u.ID, one.spec, one.free}
			}
		}
	}
	return all, nil
}

// gift is an output of a unit.
type gift struct {
	must   bool               // every such unit has it
	free   bool               // an operator can bring it, for example the token of a Git server
	schema *definition.Schema // of one that is no secret
	spec   keyring.Spec       // of a secret one
	key    string             // its name in the keyring
	ends   string             // the output with its last day
}

// gives names what the unit gives. An output of a program has the name of its step before it.
func (t *try) gives() map[string]gift {
	all, text := map[string]gift{}, &definition.Schema{Type: "string"}
	for _, s := range t.services(t.Object) {
		for _, fact := range slices.Concat(s.with.Facts, t.Object.Kind.Facts) {
			if fact.Kind == "" || fact.Kind == t.Object.Kind.Name {
				all[fact.Name] = gift{schema: &definition.Schema{Type: fact.Type}}
			}
		}
		named := map[string]bool{}
		for _, o := range t.model.Definitions.Interfaces[s.name].Operations {
			// Two kinds share the interface of a Git server.
			if o.Pure || o.Name == "read" || o.Name == "compare" || (o.Name == "project") != (t.Object.Kind.Name == "GitRepository") {
				continue
			}
			for name, schema := range o.Outputs {
				named[name], all[name] = true, gift{schema: schema, must: !schema.Optional}
				if len(schema.SecretTypes) > 0 {
					key, spec := s.secret(name)
					all[name] = gift{spec: spec, key: key, ends: "expires", must: !schema.Optional}
				}
			}
		}
		for _, p := range s.with.Produces { // only a repeated call can leave one out that an operation names (CALLS-17)
			key, spec := s.secret(p.Name)
			free := named[p.Name] && !all[p.Name].must // its operation calls it optional
			all[p.Name] = gift{spec: spec, key: key, ends: "expires", must: named[p.Name] || declared(key), free: free}
		}
	}
	for _, s := range t.runs() {
		_, specs := stepOutputs(s)
		for _, o := range s.Program.Outputs {
			one := gift{schema: text, must: true}
			if spec, secret := specs[o.Name]; secret {
				one = gift{spec: spec, key: outputName(t.Run, s.Name, o.Name), ends: s.Name + "/expires", must: true}
			}
			all[s.Name+"/"+o.Name] = one
		}
	}
	if t.Object.Kind.Name == "GitRepository" { // see push
		all["commit"], all["address"] = gift{schema: text, must: true}, gift{schema: text}
		all["commits"] = gift{schema: &definition.Schema{Type: "array", Items: text}}
	}
	return all
}

// declared says whether a name of the keyring is that of a Secret of the input.
func declared(key string) bool { return strings.HasPrefix(key, keyring.Name("")) }

// runs gives the steps of a run that have a program.
func (t *try) runs() []*definition.Step {
	if t.Run == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(t.Run.Addon.Flow), func(s *definition.Step) bool { return s.Program == nil })
}

// Take records each unit without a record that stands as declared, in the order of a build. The first one that does not
// ends the command. taken is the file of the last step of a runbook: its commit, and what its pages kept of each unit, with
// the commit of the runbook in which this page was begun. A refusal comes before the first record.
func (b *Builder) Take(ctx context.Context, commit string, files fs.FS, model *input.Model, taken []byte) ([]Outcome, error) {
	kept, err := definition.Decode(taken)
	file := asMap(kept)
	units, of := asMap(file["units"]), text(file["commit"])
	switch {
	case err != nil || units == nil:
		return nil, untaken("", "This is not the file that the last step of a runbook fills.")
	case of != commit:
		e := untaken("", "The file comes from a runbook for the commit %s, and the input files are those of the commit %s.", of, commit)
		e.Next = "Check out the commit " + of + " in the input repository. The runbook describes only what it declares."
		return nil, e
	}
	p, err := plan.Make(model, b.known(), func(commit string) (*input.Model, error) { return b.Former(ctx, commit) })
	if err != nil {
		return nil, err
	}
	w, at := &Work{Plan: p, source: &source{commit, files, model}}, map[string]int{}
	var jobs []job
	var problems fail.List
	for _, u := range p.Units {
		switch u.Action {
		case plan.Restart:
			problems = append(problems, untaken(u.ID, "`apply` has begun with it, so only `apply` can finish it."))
		case plan.Build:
			t, kept := b.try(w.source, u), asMap(units[u.ID])
			problems = append(problems, about(u.ID, errors.Join(t.believe(kept), t.unchanged(ctx, text(kept["commit"]))))...)
			j := job{unit: u.ID, work: t.take}
			for _, id := range slices.Concat(u.Needs, u.After) {
				if n, ok := at[id]; ok {
					j.Needs = append(j.Needs, n)
				}
			}
			at[u.ID], jobs = len(jobs), append(jobs, j)
		}
	}
	if err := problems.Err(); err != nil {
		return nil, err
	}
	if err := b.programs(ctx, w); err != nil {
		return nil, err
	}
	if err := b.marks(ctx, w); err != nil {
		return nil, err
	}
	outcomes, err := b.run(ctx, jobs, parallel.StopOnError)
	marked := b.marks(context.WithoutCancel(ctx), w)
	never := func(o Outcome) bool { return o.Err != nil && o.Err.Code == "build.waits" }
	return slices.DeleteFunc(outcomes, never), errors.Join(err, marked)
}

func untaken(unit, format string, args ...any) *fail.Error {
	e := fail.New("context.take", format, args...)
	e.Object = unit
	return e
}

// unchanged refuses a unit whose page a person began with the runbook of another commit, when what it is built from is not
// the same any more (RUNBOOK-46). That commit has no state, so only the input repository has it.
func (t *try) unchanged(ctx context.Context, begun string) error {
	if begun == t.commit {
		return nil
	}
	before, err := t.load(ctx, begun, t.Context.Past)
	if err != nil {
		e := untaken("", "Its page was begun with the runbook of the commit `%s`, and nobody can read this commit: %v", begun, err)
		e.Next = "Bring this commit back into the input repository, for example from another clone."
		return caused(ctx, e)
	}
	changes, folders := t.Changes(before.model, false), []string{}
	if t.Object.Kind.Name == "GitRepository" {
		folders = append(folders, "gitops-repos/"+t.Object.Name)
	} else if t.Run != nil {
		folders = append(folders, "addons/"+t.Run.Addon.Name)
		if git := plan.Repository(t.model, t.Run); git != nil {
			folders = append(folders, "gitops-repos/"+git.Name+"/"+t.Run.Folder())
		}
	}
	for _, folder := range folders { // what it brings to the platform as it is
		was, _ := fs.Sub(before.files, folder)
		is, _ := fs.Sub(t.files, folder)
		files, err := handover.Changes(was, is)
		if err != nil {
			return err
		}
		for _, one := range files {
			changes = append(changes, folder+"/"+one.Path+": the file is not the same")
		}
	}
	if changes == nil {
		return nil
	}
	e := untaken("", "Its page was begun with the runbook of the commit %s, and what it is built from has changed since.", begun)
	e.Detail = changes
	e.Next = "If this page made something with the old input, remove that by hand, and what later pages built on it. Then follow these pages again, each one from its first block. Or take the old values back, and write a new runbook."
	return e
}

// believe makes the record that the unit had after `apply`, from what the pages kept. It is only in memory. A Secret of the
// input that no page made stays that of the operator. Any other name is only for its unit, also when the operator has
// renewed the value since (SECRETS-115).
func (t *try) believe(kept in) error {
	from := store.Source{Commit: t.commit, Digest: t.Digest}
	r := store.Record{Unit: t.ID, State: store.Working, Owner: t.mark(t.ID), Needs: t.Needs, Made: made(), Outputs: in{}, Facts: in{}, Built: from, Known: from}
	gives, outputs, facts := t.gives(), asMap(kept["outputs"]), t.facts(t.Object)
	for name := range outputs {
		if gives[name].schema == nil {
			return untaken("", "The file has the output `%s`, which this unit does not give.", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(gives)) {
		one, value, secret := gives[name], outputs[name], t.value(gives[name].key)
		switch {
		case secret.Parts != nil:
			if secret.From == t.ID || !declared(one.key) {
				r.Secrets = append(r.Secrets, one.key)
			}
		case value != nil:
			if text, ok := value.(string); ok && one.schema.Type != "string" { // a variable of the shell is a text
				value, _ = definition.Decode([]byte(text))
			}
			for _, problem := range one.schema.Check(name, value) {
				return untaken("", "The file has a wrong output: %s %s.", problem.Path, problem.Message)
			}
			if r.Outputs[name] = value; slices.Contains(facts, name) {
				r.Facts[name] = value
			}
		case one.must:
			return untaken("", "The file and the keyring have no `%s`, which the pages keep of this unit.", cmp.Or(one.key, name))
		}
	}
	slices.Sort(r.Secrets)
	if commits, ok := r.Outputs["commits"].([]any); ok { // an engine can find nothing new to push
		r.Outputs["commits"] = slices.Compact(commits)
	}
	if t.Run != nil {
		if err := t.steps(&r, asMap(kept["objects"])); err != nil {
			return err
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.records[t.ID] = r
	return nil
}

// lastDays gives the values of the unit their end, which the pages have only as an output.
func (t *try) lastDays() error {
	r, _ := t.record(t.ID)
	for _, one := range t.gives() {
		value, day := t.value(one.key), text(r.Outputs[one.ends])
		end, err := time.Parse(time.DateOnly, day[:min(len(day), len(time.DateOnly))])
		if err != nil || value.From != t.ID {
			continue
		}
		if err := t.changeRing(func(ring keyring.Ring) error { return ring.Give(one.key, one.spec, t.ID, value.Parts, end) }); err != nil {
			return err
		}
	}
	return nil
}

// steps fills in what a run did. objects has a list in JSON for each step that applied some. What a list lacks is missed
// later: see ours.
func (t *try) steps(r *store.Record, objects in) error {
	outputs := map[string]map[string]any{}
	for _, s := range t.Run.Addon.Flow {
		r.Steps = append(r.Steps, s.Name)
		if s.Program != nil {
			outputs[s.Name] = map[string]any{}
			for _, o := range s.Program.Outputs {
				outputs[s.Name][o.Name] = r.Outputs[s.Name+"/"+o.Name]
			}
			continue
		}
		if s.K8s != nil && s.K8s.Source == "repository" {
			continue
		}
		list, _ := definition.Decode([]byte(text(objects[s.Name])))
		all, _ := list.([]any)
		for _, one := range all {
			ref := kube.Ref{APIVersion: text(asMap(one)["apiVersion"]), Kind: text(asMap(one)["kind"]), Namespace: text(asMap(one)["namespace"]), Name: text(asMap(one)["name"])}
			uid := text(asMap(one)["uid"])
			if ref.APIVersion == "" || ref.Kind == "" || ref.Name == "" || uid == "" {
				return untaken("", "The file has an object of the step `%s` without its name or its UID.", s.Name)
			}
			cluster := text(asMap(one)["cluster"])
			if !slices.Contains(addon.Places(t.Run, s), cluster) {
				return untaken("", "The file has an object of the step `%s` on `%s`, where this step applies nothing.", s.Name, cluster)
			}
			r.Objects = append(r.Objects, addon.Recorded(s, cluster, ref, uid))
		}
	}
	r.Facts = t.resolved(t.Run).Given(outputs)
	return nil
}

// take proves the unit, and then records it. Without a proof, nothing is written.
func (t *try) take(ctx context.Context) error {
	began := now()
	err := t.proves(ctx)
	if err == nil {
		err = t.lastDays()
	}
	if err == nil {
		return t.change(t.ID, func(r *store.Record) {
			r.State, r.Started, r.Ended, r.Log, r.Uses = store.Done, began, now(), t.log, t.uses()
		})
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.records[t.ID]
	r.Log = t.log // for the outcome
	t.records[t.ID] = r
	return err
}

func (t *try) proves(ctx context.Context) error {
	engine := t.Object.Kind.Name == "GitOpsEngine"
	if engine {
		_, runs, err := t.finished(ctx, func(run *input.Run, inGit bool) bool { return run.Target == t.Target && !inGit })
		if err != nil {
			return err
		}
		_, applications, added, err := t.offers(ctx, runs)
		if err != nil {
			return err
		}
		t.applications = slices.Concat(applications, added)
	}
	found, err := t.left(ctx)
	switch {
	case err != nil:
		return err
	case found.Answer != "present":
		return notPresent(found)
	}
	if err := t.asDeclared(found); err != nil {
		return err
	}
	switch {
	case engine:
		return t.takenOver(ctx)
	case t.Run != nil:
		return t.ours(ctx)
	case t.Object.Kind.Name == "GitRepository":
		commit, _, err := t.branch(ctx, t.Object)
		if err == nil && commit == "" {
			err = fail.New("build.failed", "Its branch does not exist.")
		}
		return err
	}
	return nil
}

// ours proves that the file names each object of the run, and that none belongs to others. An engine that took one over has
// replaced our mark. Then it must say that it applied this object for this run.
func (t *try) ours(ctx context.Context) error {
	run, keeper, err := t.prepared(ctx)
	if err == nil {
		err = t.agree()
	}
	if err != nil || run.Cluster == nil {
		return err
	}
	if lost, err := run.Unlisted(ctx, keeper); err != nil {
		return err
	} else if lost != nil { // `destroy` would leave it
		e := untaken("", "The file does not name %s, which the step `%s` applies.", lost.Title(), lost.Step)
		e.Next = "Paste the block of this step again, and then the last block of the start page."
		return e
	}
	bare, err := run.Unmarked(ctx)
	if err != nil || len(bare) == 0 {
		return err
	}
	var engine *try
	for _, o := range t.model.Objects("GitOpsEngine") {
		if u := plan.Find(t.model, input.UnitID(o, t.Target)); u != nil && run.Git != nil {
			engine = t.try(t.source, u)
		}
	}
	for _, o := range bare {
		if engine == nil || !slices.ContainsFunc(run.InGit(), func(s *definition.Step) bool { return s.Name == o.Step }) {
			return fail.New("safety.foreign", "%s does not have the mark of this context, so it can belong to somebody else.", o.Title())
		}
	}
	_, engine.applications, _, err = engine.offers(ctx, []*addon.Run{run})
	if err != nil {
		return err
	}
	found, err := engine.readEngine(ctx)
	if err == nil && found.Answer != "present" {
		err = notPresent(found)
	}
	return err
}
