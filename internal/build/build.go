package build

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Settings are what a command gives to its Builder.
type Settings struct {
	Context *store.Context
	Writer  *store.Writer // nil for a command that changes nothing
	Command string
	Check   bool  // it writes nothing, not even a copy of a repository (CAPTURE-5)
	Files   fs.FS // of the build
	Calls   *call.Place
	// Authority signs what the proxy of the controller opens, as PEM (TRUST-58). It is empty when that opens no TLS.
	Authority []byte
	// Tools gives the path of each program that an implementation lists, in the version that the object names.
	Tools    func(ctx context.Context, object *input.Object, i *definition.Implementation) (map[string]string, error)
	Render   addon.Tools
	Services string // the folder of this context for artifact servers
	Show     Show
}

// Show gets what happens, from several goroutines. Each function may be nil.
type Show struct {
	Started func(unit string)
	Step    func(unit, text string)
	Ended   func(unit string, err error)
	Note    func(note *fail.Error) // what the operator should know, and no failure
}

// Builder does the work of one command.
type Builder struct {
	Settings
	logs *store.Logs

	mu       sync.Mutex
	records  map[string]store.Record
	ring     keyring.Ring
	clusters map[string]*cluster
	begun    bool            // the operator has agreed, and the commit has a state
	roots    map[string]root // by group, for `destroy` by workload: where the last look found them

	reading    sync.Mutex
	inputs     map[string]*source // by commit
	publishing sync.Mutex         // the folders of an artifact server change
	drives     sync.Map           // a *sync.Mutex for each hardware controller
}

// source is an input that was read.
type source struct {
	commit string
	files  fs.FS
	model  *input.Model
}

// New reads what the context knows. With a Writer it removes what a command left that was killed, first of all its
// publications: a machine could still start from one.
func New(s Settings) (*Builder, error) {
	b := &Builder{Settings: s, logs: s.Context.Logs(s.Command), inputs: map[string]*source{}, clusters: map[string]*cluster{}, roots: map[string]root{}}
	var err error
	if s.Writer != nil {
		err = b.servers(withdrawn)
	}
	if err = errors.Join(err, s.Calls.CleanUp()); err != nil {
		return b, err
	}
	if b.records, err = s.Context.Records(); err != nil {
		return b, err
	}
	if b.ring, err = s.Context.Keyring(); err != nil {
		return b, err
	}
	for unit, r := range b.records { // a command can be killed when the keyring is written and the record is not
		r.Secrets = slices.DeleteFunc(r.Secrets, func(name string) bool { return b.ring[name].Parts == nil })
		for name, value := range b.ring {
			if value.From == unit && !slices.Contains(r.Secrets, name) {
				r.Secrets = append(r.Secrets, name)
			}
		}
		b.records[unit] = r
	}
	if s.Writer != nil {
		err = b.tidy()
	}
	return b, err
}

// Close ends the logs of the command.
func (b *Builder) Close() { b.logs.Close() }

// Drop is Close for a command that only read, and ended well: its logs go (CONTEXT-20).
func (b *Builder) Drop() { b.logs.Drop() }

func (b *Builder) record(unit string) (store.Record, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.records[unit]
	return r, ok
}

func (b *Builder) done(unit string) bool {
	r, _ := b.record(unit)
	return r.State == store.Done
}

func (b *Builder) known() map[string]plan.Record {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Known(b.records)
}

// Known gives records as `plan` needs them.
func Known(records map[string]store.Record) map[string]plan.Record {
	known := map[string]plan.Record{}
	for id, r := range records {
		one := plan.Record{Done: r.State == store.Done, Commit: r.Known.Commit, Digest: r.Known.Digest, Needs: r.Needs,
			Removing: r.Removing, HandedOver: !r.HandedOver.IsZero(), Offered: r.Offered, Made: r.Made, Uses: r.Uses, Places: r.Places}
		for _, o := range r.Objects {
			one.On = append(one.On, o.Cluster)
		}
		known[id] = one
	}
	return known
}

// former is Former with the files.
func (b *Builder) former(ctx context.Context, commit string) (*source, error) {
	return b.load(ctx, commit, b.Context.Files)
}

func (b *Builder) load(ctx context.Context, commit string, read func(context.Context, string) (fs.FS, error)) (*source, error) {
	b.reading.Lock()
	defer b.reading.Unlock()
	if b.inputs[commit] == nil {
		files, err := read(ctx, commit)
		if err != nil {
			return nil, err
		}
		set, err := definition.Load(b.Files, files)
		if err != nil {
			return nil, err
		}
		model, err := input.Load(files, set)
		if err != nil {
			return nil, err
		}
		b.inputs[commit] = &source{commit, files, model}
	}
	return b.inputs[commit], nil
}

// Work is what `apply` will do.
type Work struct {
	*plan.Plan
	Generates []string  // the Secrets that get a value
	Notes     fail.List // what stops a unit already now, and what the operator should know

	source *source
	had    map[string][]*input.Object // by workload: the clusters on which its last try left something
}

// Look works out what `apply` does, and looks at each unit that is not done (BUILD-2). It changes only the copies.
func (b *Builder) Look(ctx context.Context, commit string, files fs.FS, model *input.Model, only []string) (*Work, error) {
	p, err := plan.Make(model, b.known(), func(commit string) (*input.Model, error) { return b.Former(ctx, commit) })
	if err != nil {
		return nil, err
	}
	if len(only) > 0 {
		p.Only(only)
	}
	w := &Work{Plan: p, source: &source{commit, files, model}, had: map[string][]*input.Object{}}
	for _, u := range p.Units {
		r, _ := b.record(u.ID)
		for _, o := range r.Objects {
			if had := plan.Object(model, o.Cluster); had != nil && !slices.Contains(w.had[u.ID], had) {
				w.had[u.ID] = append(w.had[u.ID], had)
			}
		}
	}
	for _, id := range p.Undeclared {
		e := fail.New("build.undeclared", "it was built, and the input does not declare it any more")
		e.Object, e.Next = id, "Declare it again. Run `bootwright destroy --name "+input.Short(id)+"` only when nobody needs it."
		w.Notes = append(w.Notes, e)
	}
	rooted, err := b.groups(ctx, w)
	if err != nil {
		return nil, err
	}
	older, moved := b.stale(ctx, w)
	taken, kept := b.overwrites(w)
	problems := slices.Concat(b.values(w), taken, b.images(ctx, w), b.duplicates(w), older)
	services, refused := b.outside(ctx, w)
	if refused {
		problems = append(problems, services...)
	}
	if err := caused(ctx, problems.Err()); err != nil {
		return nil, err
	}
	w.Notes = slices.Concat(w.Notes, rooted, kept, services, moved)
	notes := make([]fail.List, len(p.Units))
	err = parallel.Each(ctx, len(p.Units), func(ctx context.Context, i int) error {
		u := p.Units[i]
		if u.Action == plan.Skip {
			return nil
		}
		err := b.try(w.source, u).stopped()
		if err == nil && u.Action != plan.Connect && b.answers(u) {
			err = b.try(w.source, u).look(ctx)
		}
		if ctx.Err() == nil {
			notes[i] = about(u.ID, err)
		}
		return caused(ctx, nil)
	})
	w.Notes = append(w.Notes, slices.Concat(notes...)...)
	return w, err
}

// caused gives the reason of an interrupt instead of what it led to.
func caused(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// about gives every reason inside err, also of joined errors, and names the unit in each one that names nothing. Other
// goroutines can hold the same error, so it changes a copy.
func about(unit string, err error) fail.List {
	var list fail.List
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, one := range joined.Unwrap() {
			list = append(list, about(unit, one)...)
		}
		return list
	}
	for _, e := range fail.All(err) {
		named := *e
		if named.Object == "" {
			named.Object = unit
		}
		list = append(list, &named)
	}
	return list
}

// reason is about as one error: the first, with the others in its detail.
func reason(unit string, err error) *fail.Error {
	all := about(unit, err)
	e := all[0]
	e.Detail = slices.Clone(e.Detail)
	for _, other := range all[1:] {
		e.Detail = append(e.Detail, other.Error())
	}
	return e
}

// answers says whether a unit can be looked at before anything changes: everything through which it answers is done. The
// provider of a machine answers also while its artifact server is not there yet.
func (b *Builder) answers(u *plan.Unit) bool {
	for _, id := range u.Needs {
		kind, _, _ := strings.Cut(id, "/")
		r, known := b.record(id)
		first := !known && kind == "KubernetesCluster" // others run it, and its first use makes the record
		if r.State != store.Done && !first && (u.Object.Kind.Name != "Machine" || kind != "ArtifactServer") {
			return false
		}
	}
	return true
}

// values checks that each needed Secret has a value (SECRETS-28, SECRETS-32).
func (b *Builder) values(w *Work) fail.List {
	needed := map[string][]string{}
	for _, u := range w.Units {
		for _, v := range u.Secrets {
			if u.Action != plan.Skip && v.From != u.ID && (v.From == "" || b.done(v.From)) { // SECRETS-116
				needed[v.Secret.Name] = append(needed[v.Secret.Name], u.ID)
			}
		}
	}
	var problems fail.List
	for _, name := range slices.Sorted(maps.Keys(needed)) {
		o := w.source.model.Object("Secret", name)
		spec, err := keyring.ParseSpec(o.Spec)
		missing := b.ring.Missing(keyring.Name(name), spec)
		ends := b.ring[keyring.Name(name)].Expires
		by := strings.Join(needed[name], ", ")
		switch {
		case err != nil:
			problems = append(problems, fail.All(err)...)
		case len(missing) > 0 && spec.Generate != nil:
			w.Generates = append(w.Generates, name)
		case len(missing) > 0:
			e := o.Wrong("spec", "secrets.value-missing", "the keyring lacks %s, which %s needs", strings.Join(missing, ", "), by)
			e.Next = "Run `bootwright secret set --name " + name + "`."
			problems = append(problems, e)
		case !ends.IsZero() && time.Now().After(ends):
			problems = append(problems, o.Wrong("spec", "secrets.expired", "the value that %s needs ended on %s", by, ends.Format(time.DateOnly)))
		}
	}
	return problems
}

// Specs gives how each Secret of the input is declared, by its name.
func Specs(model *input.Model) (map[string]keyring.Spec, error) {
	specs := map[string]keyring.Spec{}
	for _, o := range model.Objects("Secret") {
		spec, err := keyring.ParseSpec(o.Spec)
		if err != nil {
			return nil, err
		}
		specs[o.Name] = spec
	}
	return specs, nil
}

// overwrites refuses a unit that would give a value that is there already from somebody else (SECRETS-114). One that is only
// connected again stands, and leaves that value as it is: see keep. So this is only a note.
func (b *Builder) overwrites(w *Work) (problems, notes fail.List) {
	for _, u := range w.Units {
		if u.Action == plan.Skip || u.Action == plan.Extend {
			continue
		}
		r, _ := b.record(u.ID)
		gives := map[string]bool{}
		for _, name := range r.Secrets { // in an earlier try
			gives[name] = true
		}
		for _, one := range b.try(w.source, u).gives() {
			gives[one.key] = !one.free
		}
		for _, name := range slices.Sorted(maps.Keys(gives)) {
			v := b.ring[name]
			if !gives[name] || v.Parts == nil || v.From == u.ID {
				continue
			}
			if u.Action == plan.Connect {
				e := fail.New("secrets.value-invalid", "it gives the value `%s`, but the keyring has another one since (from: %s). That one stays", name, v.From)
				e.Object, e.Next = u.ID, "When that one does not work any more, store a good one with `bootwright secret set --name "+name+"`."
				notes = append(notes, e)
			} else {
				e := fail.New("secrets.value-invalid", "it gives the value `%s`, but the keyring has one already (from: %s)", name, v.From)
				e.Object = u.ID
				e.Next = "Declare another Secret in the input, and name that one in " + u.ID + "."
				if slices.Contains(r.Secrets, name) { // the operator has replaced what an earlier try gave
					e.Next = "When nobody needs this unit, run `bootwright destroy --name " + input.Short(u.ID) + "`: it deletes the value too."
				}
				problems = append(problems, e)
			}
		}
	}
	return problems, notes
}

// used gives the objects of these kinds that describe something for a unit with work to do.
func (w *Work) used(kinds ...string) []*input.Object {
	return slices.DeleteFunc(w.source.model.Objects(kinds...), func(o *input.Object) bool {
		return !slices.ContainsFunc(w.Units, func(u *plan.Unit) bool { return u.Action != plan.Skip && u.Input[o.ID()] != nil })
	})
}

// images proves that each image of an operating system is the declared one (OS-59).
func (b *Builder) images(ctx context.Context, w *Work) fail.List {
	systems := w.used("MachineOS")
	found := make([]fail.List, len(systems))
	_ = parallel.Each(ctx, len(systems), func(ctx context.Context, i int) error {
		o := systems[i]
		sum, err := digest(ctx, o.Text("spec.image.file"))
		if err != nil {
			found[i] = fail.List{o.Wrong("spec.image.file", "os.image", "the image cannot be read: %v", err)}
		} else if sum != o.Text("spec.image.sha256") {
			found[i] = fail.List{o.Wrong("spec.image.sha256", "os.image", "the SHA-256 of the image is %s", sum)}
		}
		return nil
	})
	return slices.Concat(found...)
}

// duplicates refuses each physical machine that somebody else has recorded, by its declared MAC addresses.
func (b *Builder) duplicates(w *Work) fail.List {
	var problems fail.List
	for _, u := range w.Units {
		if u.Action == plan.Skip || !plan.Physical(u.Object) {
			continue
		}
		var macs []any
		nics, _ := w.source.model.Object("BareMetalHost", u.Object.Text("spec.hardware.hostRef")).Get("spec.nics").([]any)
		for _, nic := range nics {
			macs = append(macs, asMap(nic)["macAddress"])
		}
		problems = append(problems, fail.All(b.elsewhere(u.Object, in{"macAddresses": macs}))...)
	}
	return problems
}

// elsewhere refuses a physical machine when another context on this controller, or another Machine of this one, has
// recorded one of these MAC addresses or this native id (SAFETY-12). They show it also when this input names the hardware
// controller in another way.
func (b *Builder) elsewhere(machine *input.Object, outputs in) error {
	ids := func(outputs in) []any {
		macs, _ := outputs["macAddresses"].([]any)
		return append(slices.Clone(macs), outputs["nativeID"])
	}
	others, err := b.Context.Others()
	if err != nil {
		return err
	}
	for _, other := range append(others, b.Context) {
		records, err := other.Records()
		if err != nil {
			return err
		}
		own := other == b.Context
		for unit, r := range records {
			known := ids(r.Outputs)
			same := slices.ContainsFunc(ids(outputs), func(id any) bool { return id != nil && slices.Contains(known, id) })
			if !same || !strings.HasPrefix(unit, "Machine/") || own && unit == machine.ID() {
				continue
			}
			if own {
				e := machine.Wrong("spec.hardware.hostRef", "safety.duplicate", "this context has recorded this machine as %s", unit)
				e.Next = "When only its name changed, take the old name back. When nobody needs " + unit + ", first run `bootwright destroy --name " + unit +
					"`. When only one of the two is this machine, run `bootwright forget --name` with the other one."
				return e
			}
			e := machine.Wrong("spec.hardware.hostRef", "safety.duplicate", "the context `%s` has recorded this machine as %s", other.Name, unit)
			e.Next = "Only one context can have it. When it is this one, first run `bootwright forget --context " + other.Name + " --name " + unit +
				"`. Else declare another machine here, after `bootwright forget --name " + machine.ID() + "` when this context has begun with it."
			return e
		}
	}
	return nil
}

func digest(ctx context.Context, file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	defer context.AfterFunc(ctx, func() { f.Close() })()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// Outcome is how a unit ended.
type Outcome struct {
	Unit string
	Done bool // for `destroy`: it is gone
	Err  *fail.Error
	Log  string // the last one
}

// Apply builds each unit as soon as those before it are done (BUILD-9). It changes nothing before every needed program
// is there (CONTROLLER-84) and every value is generated (SECRETS-27).
func (b *Builder) Apply(ctx context.Context, w *Work) ([]Outcome, error) {
	if err := b.programs(ctx, w); err != nil {
		return nil, err
	}
	err := b.unmoved(func() error {
		notes, err := b.groups(ctx, w)
		for _, note := range notes { // a member that is silent only now
			if b.Show.Note != nil && !slices.ContainsFunc(w.Notes, func(n *fail.Error) bool { return n.Object == note.Object && n.Code == note.Code }) {
				b.Show.Note(note)
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := b.marks(ctx, w); err != nil {
		return nil, err
	}
	if len(w.Generates) > 0 {
		err := b.changeRing(func(ring keyring.Ring) error {
			specs, err := Specs(w.source.model)
			if err == nil {
				_, err = ring.Generate(specs, w.Generates...)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	at := map[string]int{}
	for i, u := range w.Units {
		at[u.ID] = i
	}
	those := func(ids []string) (found []int) {
		for _, id := range ids {
			if n, ok := at[id]; ok { // it is none when others run it, or when `--only` leaves it out
				found = append(found, n)
			}
		}
		return found
	}
	jobs := make([]job, len(w.Units))
	for i, u := range w.Units {
		if jobs[i].unit = u.ID; u.Action != plan.Skip {
			needs, after := slices.Clone(u.Must()), slices.Concat(u.After, u.Awaits)
			for _, id := range u.Needs {
				if !slices.Contains(needs, id) {
					after = append(after, id)
				}
			}
			jobs[i].Task = parallel.Task{Needs: those(needs), After: those(after), Resources: u.Exclusive}
			jobs[i].awaits = u.Awaits
			jobs[i].work = b.try(w.source, u).build
		}
	}
	outcomes, err := b.run(ctx, jobs, parallel.Independent)
	return outcomes, errors.Join(err, b.marks(context.WithoutCancel(ctx), w))
}

// marks gives the commit its state (CONTEXT-11). A run with content for Git is complete only when Git owns it.
func (b *Builder) marks(ctx context.Context, w *Work) error {
	digests := maps.Clone(w.Digests)
	for _, run := range w.source.model.Runs {
		if r, _ := b.record(run.ID()); plan.Repository(w.source.model, run) != nil && !inGit(r) {
			digests[run.ID()] = ""
		}
	}
	_, err := b.Writer.MarkApply(ctx, w.source.commit, digests)
	return err
}

// User is an object whose extension uses programs on the controller.
type User struct {
	Object *input.Object
	With   *definition.Implementation
}

// Users gives everything whose programs the units can call: that of the unit, of its target and of what it needs, of the
// target of a run that it needs, of the clusters of a run that it gets, of those that its last try used, and of the cluster in
// which a virtual machine runs.
func (w *Work) Users() []User {
	var users []User
	add := func(o *input.Object) {
		if o == nil {
			return
		}
		for _, service := range o.Kind.ServedBy {
			one := User{o, o.Implementation(service.Interface)}
			if one.With != nil && len(one.With.Tools) > 0 && !slices.Contains(users, one) {
				users = append(users, one)
			}
		}
	}
	m := w.source.model
	for _, u := range w.Units {
		if u.Action == plan.Skip {
			continue
		}
		called := append([]*input.Object{u.Object, u.Target}, w.had[u.ID]...)
		for _, id := range u.Needs { // also the members of a cluster
			run, target, _ := strings.Cut(id, " on ")
			called = append(called, plan.Object(m, cmp.Or(target, run)))
		}
		for _, run := range u.Gets {
			called = append(called, clustersOf(run)...)
		}
		for _, o := range called {
			add(o)
			if o != nil && o.Kind.Name == "Machine" {
				add(plan.Host(m, o))
			}
		}
	}
	return users
}

// programs gets every program that the units need, before the first effect (CONTROLLER-84).
func (b *Builder) programs(ctx context.Context, w *Work) error {
	users := w.Users()
	return parallel.Each(ctx, len(users), func(ctx context.Context, i int) error {
		_, err := b.Tools(ctx, users[i].Object, users[i].With)
		return err
	})
}

// job is the work on one unit. One without work is done already.
type job struct {
	parallel.Task
	unit   string
	awaits []string // of these, the record must say `done`. One can be that also when its links fail now (BUILD-23)
	work   func(ctx context.Context) error
}

// waits says why a unit was not started.
func waits(unit, need string) *fail.Error {
	e := fail.New("build.waits", "it needs %s, which is not done", need)
	e.Object = unit
	return e
}

// run does all jobs, each one as soon as those that it needs are done. With the policy of `apply` and `destroy`, a failure
// stops only what needs it (BUILD-9). An interrupt starts nothing more, and the error is its cause (BUILD-17). The
// question of the command can be hours old, so each cluster proves itself again.
func (b *Builder) run(ctx context.Context, jobs []job, policy parallel.Policy) ([]Outcome, error) {
	b.begun, b.clusters = true, map[string]*cluster{}
	tasks, outcomes := make([]parallel.Task, len(jobs)), make([]Outcome, len(jobs))
	for i, j := range jobs {
		tasks[i], outcomes[i] = j.Task, Outcome{Unit: j.unit}
	}
	err := parallel.Run(ctx, tasks, policy, func(ctx context.Context, i int) error {
		if jobs[i].work == nil {
			outcomes[i].Done = true
			return nil
		}
		if n := slices.IndexFunc(jobs[i].awaits, func(id string) bool { return !b.done(id) }); n >= 0 {
			outcomes[i].Err = waits(jobs[i].unit, jobs[i].awaits[n])
			return outcomes[i].Err
		}
		if b.Show.Started != nil {
			b.Show.Started(jobs[i].unit)
		}
		err := jobs[i].work(ctx)
		if outcomes[i].Done = err == nil; err != nil {
			outcomes[i].Err = reason(jobs[i].unit, err)
			err = outcomes[i].Err
		}
		if b.Show.Ended != nil {
			b.Show.Ended(jobs[i].unit, err)
		}
		r, _ := b.record(jobs[i].unit)
		outcomes[i].Log = r.Log
		return err
	})
	for i := range outcomes {
		if o := &outcomes[i]; !o.Done && o.Err == nil {
			if n := slices.IndexFunc(jobs[i].Needs, func(n int) bool { return !outcomes[n].Done }); n >= 0 {
				o.Err = waits(o.Unit, outcomes[jobs[i].Needs[n]].Unit)
			} else {
				o.Err = fail.New("build.waits", "it was not started")
				o.Err.Object = o.Unit
			}
		}
	}
	if ctx.Err() == nil { // what a unit says is in its outcome
		err = nil
	}
	return outcomes, caused(ctx, err)
}
