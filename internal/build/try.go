package build

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// try is the work on one unit with one input.
type try struct {
	*Builder
	*source
	*plan.Unit

	given        map[string]bool // the outputs of this flow, for its later calls (CALLS-17)
	applications []any           // what this flow gives to an engine, for the `read` after it
	log          string          // of the last call, or of the first one that failed
	bad          bool            // that call failed
	cleans       bool            // it is an earlier try, whose removal makes room for the next one
	repeated     bool            // and the next one has the same input
	spares       bool            // of a workload, only the primary counts now: another member that does not answer is left out
	asRecorded   bool            // it goes, so of a workload only what has the UID of the record counts
	held         fail.List       // notes that only count when this try does not end well
	group        string          // of an engine: the group for whose root `read` and `remove` look, also on another member than the primary
}

func (b *Builder) try(s *source, u *plan.Unit) *try {
	return &try{Builder: b, source: s, Unit: u, given: map[string]bool{}}
}

// change writes the record of a unit. When it returns, the record is on the disk. After an error nothing has changed.
func (b *Builder) change(unit string, edit func(*store.Record)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.records[unit]
	r.Unit, r.Facts, r.Outputs, r.Secrets = unit, maps.Clone(r.Facts), maps.Clone(r.Outputs), slices.Clone(r.Secrets)
	if r.Outputs == nil {
		r.Outputs = map[string]any{}
	}
	if edit(&r); r.Built == (store.Source{}) {
		return fmt.Errorf("the record of %s was not begun", unit)
	}
	if err := b.Writer.Put(r); err != nil {
		return err
	}
	if r.Known == (store.Source{}) {
		r.Known = r.Built
	}
	b.records[unit] = r
	return nil
}

// changeRing changes the keyring in the same way.
func (b *Builder) changeRing(edit func(keyring.Ring) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var changed keyring.Ring
	err := b.Writer.ChangeKeyring(func(ring keyring.Ring) error {
		changed = ring
		return edit(ring)
	})
	if err == nil {
		b.ring = changed
	}
	return err
}

func (b *Builder) value(name string) keyring.Value {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ring[name]
}

// mark is the owner mark of a unit.
func (b *Builder) mark(unit string) string { return b.Context.ID + "/" + unit }

// logged keeps the name of the log that a failure needs (BUILD-13). Calls for members run at the same time.
func (t *try) logged(name string, failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.bad {
		t.log, t.bad = name, failed
	}
}

// build brings the unit to `done`, or leaves a record that says why it is not.
func (t *try) build(ctx context.Context) error {
	if err := t.stopped(); err != nil {
		return err
	}
	err := t.captured(ctx)
	if t.Action != plan.Connect {
		if err == nil {
			err = t.work(ctx)
		}
		if err = t.failed(ctx, err); err != nil {
			for _, note := range t.held {
				t.Show.Note(note)
			}
			return err
		}
	}
	if t.Action == plan.Connect { // or it was complete, and what it uses is new
		return t.connect(ctx, err)
	}
	return nil
}

// failed writes into the record why the work ended. After an interrupt the record stays as it is (BUILD-17).
func (t *try) failed(ctx context.Context, err error) error {
	if _, begun := t.record(t.ID); err == nil || ctx.Err() != nil || !begun {
		return err
	}
	e := reason(t.ID, err)
	return errors.Join(err, t.change(t.ID, func(r *store.Record) {
		r.State, r.Ended, r.Error, r.Log = store.Failed, now(), failure(e), t.log
	}))
}

func now() time.Time { return time.Now().UTC().Truncate(time.Second) }

func (t *try) work(ctx context.Context) error {
	switch t.Action {
	case plan.Build:
		if err := t.free(ctx); err != nil {
			return err
		}
		if t.Object.Kind.Name == "GitOpsEngine" { // the record of a former one can be forgotten
			if err := t.takenBack(false); err != nil {
				return err
			}
		}
	case plan.Extend:
		if _, err := t.left(ctx); err != nil { // SAFETY-1
			return err
		}
	case plan.Restart, plan.Complete:
		if finished, err := t.again(ctx); err != nil || finished {
			return err
		}
	}
	err := t.change(t.ID, func(r *store.Record) { // BUILD-11
		r.State, r.Removing, r.Destroying, r.Error, r.Owner, r.Needs, r.Places = store.Working, false, false, nil, t.mark(t.ID), t.Needs, t.Places()
		r.Built, r.Known = store.Source{Commit: t.commit, Digest: t.Digest}, store.Source{}
		r.Steps, r.Started, r.Ended, r.Log = nil, now(), time.Time{}, ""
		takeBack(r, false) // what is built again is handed over again
		if t.Action != plan.Extend {
			r.Made, r.Uses = made(), nil
		}
	})
	if err != nil {
		return err
	}
	if err := t.flow(ctx); err != nil {
		return err
	}
	if err := t.stands(ctx); err != nil {
		return err
	}
	return t.done(false)
}

// stands proves the end of a flow (BUILD-12).
func (t *try) stands(ctx context.Context) error {
	look := func() error {
		found, err := t.read(ctx)
		if err != nil {
			return err
		}
		if found.Answer != "present" {
			return notPresent(found)
		}
		return t.asDeclared(found)
	}
	if t.Object.Kind.Name != "GitOpsEngine" {
		return look()
	}
	if err := t.settled(ctx, t.ID, look); err != nil {
		return err
	}
	return t.takenOver(ctx)
}

// done writes the end of a try. One that was found complete keeps what it used, because that can be another one by now.
func (t *try) done(found bool) error {
	first := t.ID + "/temporaryCredentials" // CALLS-28
	if r, _ := t.record(t.ID); slices.Contains(r.Secrets, first) {
		if err := t.changeRing(func(ring keyring.Ring) error { delete(ring, first); return nil }); err != nil {
			return err
		}
	}
	return t.change(t.ID, func(r *store.Record) {
		r.Secrets = slices.DeleteFunc(r.Secrets, func(name string) bool { return name == first })
		r.State, r.Destroying, r.Error, r.Ended, r.Log = store.Done, false, nil, now(), t.log
		if !found {
			r.Uses = t.uses()
		}
		if t.Action == plan.Connect { // what uses this one follows
			r.Made, r.Needs = made(), t.Needs
		}
		if t.Object.Implementation("MachineOS") == nil { // OS-99
			delete(r.Outputs, "rootDisk")
		}
	})
}

func notPresent(found *call.Result) error {
	if found.Reason != nil {
		return found.Reason
	}
	return fail.New("build.failed", "`read` finds that it is %s.", found.Answer)
}

// look says what would stop the unit now, what gets lost, and why. It changes nothing (BUILD-2).
func (t *try) look(ctx context.Context) error {
	if ofOthers(t.model, t.Object) {
		found, err := t.read(ctx)
		if err == nil && found.Answer != "present" {
			err = notPresent(found)
		}
		return err
	}
	if t.Action == plan.Build {
		return t.free(ctx)
	}
	earlier, err := t.earlier(ctx)
	if err != nil {
		return err
	}
	found, err := earlier.left(ctx)
	if err != nil || t.Action == plan.Extend {
		return err
	}
	why := t.unfinished(earlier, found)
	if why == nil {
		t.Action, t.New, t.Loses = plan.Complete, t.renewed(), nil
		return nil
	}
	lost, err := t.goes(ctx, earlier)
	r, _ := t.record(t.ID)
	if t.Loses = append(t.Loses, lost...); len(t.Loses) > 0 || r.Destroying { // DESTROY-89
		e := reason(t.ID, why)
		if e.Code == "build.failed" { // its usual advice is for a unit that fails now
			e.Next = cmp.Or(e.Next, "When `bootwright plan` calls it complete, for example after a repair, nothing gets lost. Else `bootwright apply` builds it again.")
		}
		err = errors.Join(err, e)
	}
	return err
}

// unfinished says why the last try is not complete. When it gives nil, only the record is missing (BUILD-19).
func (t *try) unfinished(earlier *try, found *call.Result) error {
	r, _ := t.record(t.ID)
	switch {
	case r.Removing:
		e := fail.New("build.failed", "Its removal has begun.")
		e.Next = "`bootwright apply` builds it again."
		return e
	case earlier != t:
		return fail.New("build.failed", "Its input changed after its last try.")
	case found.Answer != "present":
		return notPresent(found)
	case !t.complete():
		return fail.New("build.failed", "Its record is not complete, so only a new build can finish it.")
	}
	return t.asDeclared(found)
}

// free proves that a new unit finds its place empty (SAFETY-2, SAFETY-83).
func (t *try) free(ctx context.Context) error {
	if t.Run != nil || ofOthers(t.model, t.Object) {
		return nil // the steps of an add-on look themselves (ADDONS-28)
	}
	found, err := t.read(ctx)
	switch {
	case err != nil || found.Answer == "absent":
		return err
	case found.Answer != "present" && found.Answer != "partial":
		return notPresent(found)
	case t.Object.Kind.Name == "GitServer", t.Object.Kind.Name == "GitRepository": // `destroy` leaves them (GIT-97)
		return nil
	case plan.Physical(t.Object):
		if err := t.elsewhere(t.Object, found.Outputs); err != nil {
			return err
		}
		return unused(t.Object, found)
	}
	e := fail.New("safety.foreign", "It is there already with the mark of this context, but no record knows it.")
	e.Next = "Declare another name or place. Or look whether a former export of this context knows it, and export what the context has now " +
		"before you import that one. Only when nobody needs the thing, remove it with the tools of its vendor."
	return e
}

// unused proves that nobody uses a physical machine (SAFETY-26, MACHINES-104). A medium of an earlier try is no reason to
// stop: `start` takes it out.
func unused(machine *input.Object, found *call.Result) error {
	if found.Outputs["power"] != "off" {
		return machineOn(machine, "The machine is on, so somebody may use it.")
	}
	if medium := found.Outputs["medium"]; medium != "empty" && medium != "ours" {
		return about(machine.ID(), fail.New("safety.foreign", "The medium device of the machine holds a medium of others."))
	}
	return nil
}

// earlier gives the last try with its own input, because only that one names what it made.
func (t *try) earlier(ctx context.Context) (*try, error) {
	r, _ := t.record(t.ID)
	if r.Known.Digest == t.Digest {
		return t, nil
	}
	s, err := t.former(ctx, r.Known.Commit)
	if err == nil {
		if u := t.Was(s.model, !r.HandedOver.IsZero()); u == t.Unit {
			return t, nil
		} else if u != nil {
			u.Needs = r.Needs
			return t.try(s, u), nil
		}
		err = errors.New("it does not name this unit")
	}
	e := fail.New("build.failed", "The input of the commit %s, from which the last try was built, cannot be used: %v.", r.Known.Commit, err)
	e.Next = "Bring this commit back into the input repository, or use the version of Bootwright that built it. Only when nobody needs what " +
		"it left, remove that by hand, then run `bootwright forget --name " + input.Short(t.ID) + "`."
	return nil, e
}

// left looks at what a try left. An error says that nothing may be changed (SAFETY-2, SAFETY-3). A cluster that gives no
// answer passes: right before each effect on a member, this one proves itself (CLUSTERS-22, CLUSTERS-35).
func (t *try) left(ctx context.Context) (*call.Result, error) {
	if err := t.service("MachineProvider", t.Object).alone(); err != nil {
		return nil, err
	}
	found, err := t.read(ctx)
	if err == nil && (found.Answer == "foreign" || found.Answer == "unknown" && t.Object.Kind.Name != "KubernetesCluster") {
		err = notPresent(found)
	}
	return found, err
}

// renewed gives what a complete unit uses that is another one by now, so that it has to be connected (BUILD-21).
func (t *try) renewed() []string {
	records := t.known()
	r := records[t.ID]
	r.Done = true
	records[t.ID] = r
	return plan.Connects(records, t.model)[t.ID]
}

// again handles what an earlier try left: it is finished after all (BUILD-19), or its removal makes room (BUILD-15).
func (t *try) again(ctx context.Context) (finished bool, err error) {
	earlier, err := t.earlier(ctx)
	if err != nil {
		return false, err
	}
	if ofOthers(earlier.model, earlier.Object) {
		return false, t.free(ctx)
	}
	found, err := earlier.left(ctx)
	if err != nil {
		return false, err
	}
	why := t.unfinished(earlier, found)
	if why == nil {
		if t.Object.Kind.Name == "KubernetesCluster" {
			err = t.change(t.ID, func(r *store.Record) { r.State, r.Destroying, r.Error = store.Working, false, nil }) // BUILD-11
			if err == nil {
				err = each(ctx, t.members(), service.ejected)
			}
			if err == nil {
				cluster := t.own()
				for name := range cluster.saved("read") { // it goes on with the flow of the last try
					t.given[name] = true
				}
				err = cluster.do(ctx, "create", nil)
				if err == nil { // last, because `wait` gives it only when nothing but `create` is missing
					err = cluster.save(map[string]any{"clusterID": found.Outputs["clusterID"]})
				}
			}
		}
		if err == nil {
			err = t.done(true)
		}
		if t.New = t.renewed(); err == nil && t.New != nil {
			t.Action = plan.Connect
		}
		return true, err
	}
	if t.Action == plan.Complete { // SAFETY-88, also when nothing gets lost
		e := fail.New("safety.no-consent", "The question said that it is complete, and now it is not: %s", reason(t.ID, why).Message)
		e.Next = "Run the command again."
		return false, e
	}
	r, _ := t.record(t.ID)
	lost, repeats := t.LostWith(earlier.model, earlier.Unit, r.Removing), t.Repeats(earlier.Unit)
	if !repeats {
		theirs, err := t.goes(ctx, earlier)
		if err != nil {
			return false, err
		}
		lost = append(lost, theirs...)
	}
	// The package plan can be wrong, and a thing can change after the question.
	if err := more(lost, t.Loses); err != nil || repeats { // the flow also brings back what a removal has half taken away
		return false, err
	}
	earlier.cleans, earlier.repeated = true, earlier == t
	err = earlier.remove(ctx, found)
	earlier.cleans = false // it can be this try too
	if err == nil {
		err = t.free(ctx)
	}
	return false, err
}

// goes names what others lose when a run starts again: what goes with each object of the last try that the new content
// does not have (ADDONS-41), or with all of them when that was another add-on.
func (t *try) goes(ctx context.Context, earlier *try) ([]string, error) {
	if t.Run == nil {
		return nil, nil
	}
	if !t.Repeats(earlier.Unit) {
		return earlier.theirs(ctx)
	}
	run, keeper, err := t.prepared(ctx)
	if err != nil {
		return nil, err
	}
	return run.Drops(ctx, keeper)
}

// more refuses to go on when more would be lost than the question showed (SAFETY-88).
func more(lost, shown []string) error {
	for _, text := range lost {
		if !slices.Contains(shown, text) {
			e := fail.New("safety.no-consent", "More would be lost than the question showed: %s.", text)
			e.Next = "Run the command again."
			return e
		}
	}
	return nil
}

// complete says whether the record has all that the thing gave (BUILD-12). What brings content looks itself at what is
// there, so it always runs again, but not when Git owns this content already (HANDOVER-9).
func (t *try) complete() bool {
	r, _ := t.record(t.ID)
	if t.Run != nil || t.Object.Kind.Name == "GitRepository" || t.Object.Kind.Name == "GitOpsEngine" {
		return !r.HandedOver.IsZero()
	}
	for _, s := range t.services(t.Object) {
		for _, o := range t.model.Definitions.Interfaces[s.name].Operations {
			for name, schema := range o.Outputs {
				// An install can end after its command. Then the first use of the cluster records its identity.
				late := s.name == "KubernetesCluster" && name == "clusterID"
				// An optional output can be lost too. Where `create` can repeat, it gives it again.
				optional := schema.Optional && !s.with.Repeatable
				if o.Pure || o.Name == "read" || o.Name == "project" || optional || late {
					continue
				}
				if key, _ := s.secret(name); r.Outputs[name] == nil && !slices.Contains(r.Secrets, key) {
					return false
				}
			}
		}
		for _, p := range s.with.Produces {
			if key, _ := s.secret(p.Name); strings.HasPrefix(key, keyring.Name("")) && t.value(key).Parts == nil {
				return false
			}
		}
	}
	return true
}

// asDeclared compares the real values with the input (CALLS-4). One that the input has and `read` leaves out is a
// difference too: nobody knows what it is.
func (t *try) asDeclared(found *call.Result) error {
	if ofOthers(t.model, t.Object) {
		return nil
	}
	var wrong []string
	told := map[string]int{} // how many values, by the field as `reads` names it
	for _, v := range t.real(found) {
		have := v.Object.Get(v.Path)
		if have == nil {
			continue
		}
		told[v.Object.Kind.Name+"."+general(v.Path)] += count(have, "")
		for _, d := range v.Object.Differences(v.Path, v.Value) {
			wrong = append(wrong, fmt.Sprintf("%s %s: it is %v, and declared is %v", v.Object.ID(), d.Path, d.New, d.Old))
		}
	}
	for _, s := range t.services(t.Object) {
		for _, field := range s.with.Reads {
			kind, path, _ := strings.Cut(field, ".spec.")
			if o := t.declares(kind); o != nil && told[field] < count(o.Spec, path) {
				wrong = append(wrong, fmt.Sprintf("%s spec.%s: `read` does not say what it is", o.ID(), path))
			}
		}
	}
	if wrong == nil {
		return nil
	}
	e := fail.New("calls.not-as-declared", "%s", wrong[0]+".")
	e.Detail = wrong
	return e
}

// general gives a path as `reads` has it: with `[]` for each entry of a list.
func general(path string) string {
	steps, _ := yamltext.Split(path)
	path = ""
	for _, s := range steps {
		if s.List {
			path += "[]"
		} else {
			path = yamltext.Key(path, s.Key)
		}
	}
	return path
}

// count says how many values a field of `reads` has below a value of the input. An empty map or list is none.
func count(value any, field string) int {
	at, rest, list := strings.Cut(field, "[]")
	found, _ := yamltext.Lookup(value, strings.TrimPrefix(at, "."))
	items, _ := found.([]any)
	if list {
		all := 0
		for _, one := range items {
			all += count(one, rest)
		}
		return all
	}
	if fields, _ := found.(in); found == nil || fields != nil && len(fields) == 0 || items != nil && len(items) == 0 {
		return 0
	}
	return 1
}

// remove takes away what the unit made, proves that it is gone (DESTROY-85), and drops what it gave (CALLS-28). found
// is what `read` said right before.
func (t *try) remove(ctx context.Context, found *call.Result) error {
	started := text(t.output("started")) != "" // `remove` itself empties it as soon as the machine is off
	err := t.change(t.ID, func(r *store.Record) {
		r.State, r.Removing, r.Destroying, r.Error, r.Steps = store.Working, true, !t.cleans, nil, nil
	})
	if err == nil {
		err = t.removal(ctx, found)
	}
	if err == nil {
		err = t.gone(ctx, started)
	}
	if err == nil {
		err = t.drop()
	}
	if err == nil && t.output("rootDisk") != nil { // OS-99
		why := "Its system was not removed"
		if found.Outputs[systemAnswer] == "unknown" {
			why = strings.TrimSuffix(found.Reason.Message, ".")
		}
		t.note(fail.New("os.left", "%s. So an entry that it has on a registration server stays there.", why))
		if plan.Physical(t.Object) {
			t.note(fail.New("destroy.not-cleared", "%s. So it stays on the root disk %s.", why, t.rootDisk()))
		}
	}
	return err
}

// drop takes what the unit gave out of the keyring and the record, but not what `keeps` names. The values go first:
// without them, no later call can take the thing for one that still stands.
func (t *try) drop() error {
	keeps := []string{"rootDisk"} // when it is still there, nobody removed the system on it (OS-99)
	for _, s := range t.services(t.Object) {
		for _, name := range s.with.Keeps {
			key, _ := s.secret(name)
			keeps = append(keeps, name, key)
		}
	}
	goes := func(name string) bool { return !slices.Contains(keeps, name) }
	if r, _ := t.record(t.ID); r.Secrets != nil {
		err := t.changeRing(func(ring keyring.Ring) error { ring.Drop(t.ID, r.Secrets, keeps...); return nil })
		if err != nil {
			return err
		}
	}
	return t.change(t.ID, func(r *store.Record) {
		maps.DeleteFunc(r.Outputs, func(name string, _ any) bool { return goes(name) })
		r.Facts, r.Secrets = nil, slices.DeleteFunc(r.Secrets, goes)
	})
}
