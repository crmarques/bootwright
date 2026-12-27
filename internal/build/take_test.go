package build

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// forgotten takes every record away, as if nobody but a person had built the platform. It gives the file that the last
// step of a runbook would have filled. A page stores a value for its unit, but does not say when it ends.
func (w *world) forgotten() in {
	w.Helper()
	records, err := w.Store().Records()
	w.must(err)
	units := in{}
	for unit, r := range records {
		steps := in{}
		for _, o := range r.Objects {
			list, _ := steps[o.Step].([]in)
			steps[o.Step] = append(list, in{"cluster": o.Cluster, "apiVersion": o.APIVersion, "kind": o.Kind, "namespace": o.Namespace, "name": o.Name, "uid": o.UID})
		}
		for step, list := range steps {
			data, err := json.Marshal(list)
			w.must(err)
			steps[step] = string(data)
		}
		delete(r.Outputs, "differences")
		units[unit] = in{"outputs": r.Outputs, "objects": steps}
	}
	values, err := w.Store().Keyring()
	w.must(err)
	w.Write(func(writer *store.Writer) error {
		for unit := range records {
			if err := writer.Drop(unit); err != nil {
				return err
			}
		}
		return writer.ChangeKeyring(func(ring keyring.Ring) error {
			for name, value := range values {
				if ring[name].Parts == nil {
					value.Expires = time.Time{}
					ring[name] = value
				}
			}
			return nil
		})
	})
	return in{"units": units}
}

// takes runs `context take` with a changed copy of a file.
func (w *world) takes(file in, edit func(file, units in)) (r report) {
	w.Helper()
	data, err := json.Marshal(file)
	w.must(err)
	file = nil
	w.must(json.Unmarshal(data, &file))
	w.withBuilder("context take", func(b *Builder) {
		now, err := present(w.Context(), b)
		w.must(err)
		units := file["units"].(in)
		for _, one := range units {
			one.(in)["commit"] = now.commit
		}
		if file["commit"] = now.commit; edit != nil {
			edit(file, units)
		}
		data, err := json.Marshal(file)
		w.must(err)
		if r.Outcomes, err = b.Take(w.Context(), now.commit, now.files, now.model, data); err != nil {
			r.Error, r.Notes = err.Error(), fail.All(err)
		}
	})
	return r
}

// relabel gives an object of a cluster another owner, and gives back what undoes it.
func (w *world) relabel(cluster string, o store.Object, owner string) (undo func()) {
	ref := kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name}
	was, _ := w.APIs[cluster].Get(ref)["metadata"].(in)["labels"].(in)[call.OwnerLabelName].(string)
	set := func(owner string) {
		w.APIs[cluster].Put(kube.Object{"apiVersion": o.APIVersion, "kind": o.Kind,
			"metadata": in{"namespace": o.Namespace, "name": o.Name, "labels": in{call.OwnerLabelName: owner}}})
	}
	set(owner)
	return func() { set(was) }
}

// What a file of a person says is no proof. `context take` looks at each thing, and a unit without a proof gets no record.
//
// Proves: CONTEXT-21, SAFETY-1, SAFETY-83, SECRETS-117
func TestTakeBelievesNoFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.works("apply")
	known := func() []string { // by Bootwright
		return plainly(slices.DeleteFunc(w.state(), func(line string) bool {
			return !strings.HasPrefix(line, "record ") && !strings.HasPrefix(line, "keyring ")
		}))
	}
	want := known()
	records, err := w.Store().Records()
	w.must(err)
	values := func() keyring.Ring {
		all, err := w.Store().Keyring()
		w.must(err)
		return all
	}
	stored := values()
	file := w.forgotten()
	w.fresh("effects")
	writes := map[string]int{}
	for name, api := range w.APIs {
		writes[name] = len(api.Writes)
	}
	const west, consumer = "KubernetesCluster/west", "AddonBinding/consumer on KubernetesCluster/west"
	const elsewhere = "AddonBinding/elsewhere on KubernetesCluster/other"
	of := func(units in, unit, what string) in { return units[unit].(in)[what].(in) }
	left := func() (units []string) {
		t.Helper()
		all, err := w.Store().Records()
		w.must(err)
		for unit, r := range all {
			if r.State != store.Done {
				t.Errorf("%s is %s", unit, r.State)
			}
			units = append(units, unit)
		}
		return units
	}

	for name, one := range map[string]struct {
		edit func(file, units in)
		want []string
	}{
		"another commit":            {func(file, _ in) { file["commit"] = strings.Repeat("0", 40) }, []string{"0000", "commit"}},
		"no runbook":                {func(file, _ in) { delete(file, "units") }, []string{"not the file"}},
		"a unit is missing":         {func(_, units in) { delete(units, "Machine/store-01") }, []string{"Machine/store-01", "hostKey"}},
		"a value is missing":        {func(_, units in) { delete(of(units, west, "outputs"), "clusterID") }, []string{west, "clusterID"}},
		"an unknown value":          {func(_, units in) { of(units, west, "outputs")["other"] = "x" }, []string{west, "other"}},
		"a value of another form":   {func(_, units in) { of(units, "Machine/west-01", "outputs")["macAddresses"] = "x" }, []string{"Machine/west-01", "macAddresses"}},
		"no commit of a repository": {func(_, units in) { delete(of(units, "GitRepository/base", "outputs"), "commit") }, []string{"GitRepository/base", "commit"}},
		"an object without its UID": {func(_, units in) {
			of(units, consumer, "objects")["place"] = `[{"apiVersion":"v1","kind":"ConfigMap","name":"x"}]`
		}, []string{consumer, "UID"}},
		"two units have a mistake": {func(_, units in) { delete(units, west); delete(units, "Machine/west-01") }, []string{west, "Machine/west-01"}},
	} {
		r := w.takes(file, one.edit)
		if r.Error == "" || len(left()) > 0 {
			t.Errorf("%s: %+v, records of %v", name, r, left())
		}
		for _, text := range one.want {
			if !strings.Contains(r.Error, text) {
				t.Errorf("%s: no %q in %s", name, text, r.Error)
			}
		}
	}

	// The login of the engines is optional only because a repeated `project` can leave it out.
	const login = "GitRepository/base/readCredentials"
	var value keyring.Value
	ring := func(change func(keyring.Ring)) {
		w.Write(func(writer *store.Writer) error {
			return writer.ChangeKeyring(func(ring keyring.Ring) error { change(ring); return nil })
		})
	}
	ring(func(ring keyring.Ring) { value = ring[login]; delete(ring, login) })
	if r := w.takes(file, nil); value.Parts == nil || !strings.Contains(r.Error, login) || len(left()) > 0 {
		t.Errorf("without a login for the engines: %+v, records of %v", r, left())
	}
	ring(func(ring keyring.Ring) { ring[login] = value })

	// The first unit without a proof ends the command. Those before it are taken. The others keep their values as they are.
	refused := func(unit, reason string, edit func(file, units in)) {
		t.Helper()
		w.forgotten()
		want := values()
		r := w.takes(file, edit)
		var failed []string
		for _, one := range r.Outcomes {
			if one.Err != nil {
				failed = append(failed, one.Unit+": "+one.Err.Error())
			} else if !one.Done {
				t.Errorf("%s: neither done nor failed", one.Unit)
			}
		}
		if r.Error != "" || len(failed) != 1 || !strings.HasPrefix(failed[0], unit+": ") || !strings.Contains(failed[0], reason) || slices.Contains(left(), unit) {
			t.Errorf("want %s: %s, got %s %q, records of %q", unit, reason, r.Error, failed, left())
		}
		now, taken := values(), left()
		for name, value := range want {
			if !slices.Contains(taken, value.From) && !reflect.DeepEqual(now[name], value) {
				t.Errorf("%s: the refusal changes the value %s of %s", unit, name, value.From)
			}
		}
	}
	object := func(unit, name string) store.Object {
		all := records[unit].Objects
		return all[slices.IndexFunc(all, func(o store.Object) bool { return o.Name == name })]
	}
	place, token, class := object(consumer, "place"), object(consumer, "token"), object(elsewhere, "class")
	changed := func(name string, fields in) func() {
		was := w.Thing(name)
		w.Change(name, fields)
		return func() { w.Put(name, was) }
	}
	follows := func(objects ...string) func() { // what the engine says that it applied
		all := w.Thing("engine/west")["applications"].(in)
		all["consumer-place"].(in)["applied"] = objects
		return changed("engine/west", in{"applications": all})
	}
	for _, one := range []struct {
		unit, reason string
		change       func() (undo func())
	}{
		{"Machine/store-01", "foreign", func() func() { return changed("machine/host-store-01", in{"nativeID": buildtest.ID()}) }},
		{"StorageCluster/store", "foreign", func() func() { return changed("storage/store", in{"owner": "others"}) }},
		{"StorageCluster/store", "StorageCluster/store spec.config.release: it is 2, and declared is 1", func() func() {
			w.disturb(rule{Unit: "StorageCluster/store", Operation: "read", Answer: "present", Instead: "present",
				Outputs: in{"declared": in{"StorageCluster.spec.config.release": "2"}}})
			return func() { w.disturb() }
		}},
		{"GitRepository/base", "Its branch does not exist.", func() func() {
			folder := w.path("git/platform/base.git")
			buildtest.Git(w, folder, "branch", "--move", "main", "away")
			return func() { buildtest.Git(w, folder, "branch", "--move", "away", "main") }
		}},
		{elsewhere, "ConfigMap/class in storage does not have the mark", func() func() { return w.relabel("other", class, "others") }},
		{consumer, "Secret/token in consumer does not have the mark", func() func() { return w.relabel("west", token, "others") }}, // no part of Git
		{consumer, "The engine did not apply place", func() func() {
			undo, undone := w.relabel("west", place, "others"), follows("consumer")
			return func() { undo(); undone() }
		}},
	} {
		undo := one.change()
		refused(one.unit, one.reason, nil)
		undo()
	}
	refused(consumer, "ConfigMap/place in consumer", func(_, units in) {
		of(units, consumer, "objects")["place"] = strings.Replace(of(units, consumer, "objects")["place"].(string), place.UID, "uid-0", 1)
	})
	// `destroy` would leave what the file does not name.
	refused(elsewhere, "Namespace/storage, which the step `class` applies", func(_, units in) { of(units, elsewhere, "objects")["class"] = "[]" })
	refused(consumer, "Namespace/consumer, which the step `place` applies", func(_, units in) { delete(of(units, consumer, "objects"), "place") })
	for step, kind := range map[string]string{"place": "ConfigMap/place in consumer", "token": "Namespace/consumer"} {
		refused(consumer, kind+", which the step `"+step+"` applies", func(_, units in) {
			var list []in
			w.must(json.Unmarshal([]byte(of(units, consumer, "objects")[step].(string)), &list))
			kind, _, _ := strings.Cut(kind, "/")
			data, err := json.Marshal(slices.DeleteFunc(list, func(one in) bool { return one["kind"] == kind }))
			w.must(err)
			of(units, consumer, "objects")[step] = string(data)
		})
	}
	before := len(left())

	undo, undone := w.relabel("west", place, "the engine"), follows("consumer", "place")
	r := w.takes(file, nil)
	if r.failures() != "" || before == 0 || before+len(r.Outcomes) != len(records) {
		t.Errorf("%s: it had %d and took %d of %d", r.failures(), before, len(r.Outcomes), len(records))
	}
	undo()
	undone()
	w.same(known(), want)
	for name, value := range values() {
		if !value.Expires.Equal(stored[name].Expires) {
			t.Errorf("%s ends %v, and after `apply` it was %v", name, value.Expires, stored[name].Expires)
		}
	}
	if ends := stored["GitServer/forge/temporaryCredentials"].Expires; ends.IsZero() && stored[keyring.Name("forge-token")].Expires.IsZero() {
		t.Error("no value has a last day")
	}
	if r := w.takes(file, nil); r.failures() != "" || len(r.Outcomes) > 0 {
		t.Error("it looks at units that it has: ", r)
	}
	if effects := w.lines("effects"); len(effects) > 0 {
		t.Error("`context take` changes something: ", effects)
	}
	for name, api := range w.APIs {
		if len(api.Writes) != writes[name] {
			t.Errorf("`context take` changes the cluster %s: %q", name, api.Writes[writes[name]:])
		}
	}

	w.Write(func(writer *store.Writer) error {
		r := records["StoragePool/volumes"]
		r.State = store.Working
		return errors.Join(writer.Drop(consumer), writer.Put(r))
	})
	if r := w.takes(file, nil); !strings.Contains(r.Error, "StoragePool/volumes") || !strings.Contains(r.Error, "only `apply`") || len(r.Outcomes) > 0 {
		t.Error("it takes a unit that `apply` began: ", r)
	}
}

// A person can go on with the runbook of another commit. A page that was begun before counts only when its unit would be
// built from the same today, also from the same files.
//
// Proves: RUNBOOK-46, CONTEXT-21
func TestTakeComparesTheCommits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.works("apply")
	was, file := buildtest.Git(w, w.path("input"), "rev-parse", "HEAD"), w.forgotten()
	units := file["units"].(in)
	delete(units, "KubernetesCluster/other") // others run it, so it is no unit
	records := func() int {
		all, err := w.Store().Records()
		w.must(err)
		return len(all)
	}
	takes := func(commit string, edits ...edit) (report, []string) {
		t.Helper()
		w.input(edits...)
		r := w.takes(file, func(_, units in) {
			for _, one := range units {
				one.(in)["commit"] = commit
			}
		})
		var refused []string
		for _, one := range r.Notes {
			refused = append(refused, one.Object+": "+strings.Join(one.Detail, ", "))
		}
		slices.Sort(refused)
		return r, refused
	}
	for _, one := range []struct {
		edit edit
		want []string
	}{
		{edit{"input-files/storage/volumes.yaml", "size: 2", "size: 3"}, []string{"StoragePool/volumes: StoragePool/volumes spec.replicated.size: it was `2` and is `3`"}},
		{edit{"input-files/services/system.yaml", "WORLD/system.iso", "/other.iso"}, []string{
			"Machine/store-01: MachineOS/system spec.image.file: it was `" + w.path("system.iso") + "` and is `/other.iso`",
			"Machine/tools-01: MachineOS/system spec.image.file: it was `" + w.path("system.iso") + "` and is `/other.iso`"}},
		{edit{"addons/greeting/programs/greet.py", "Writes a text into a file.", "Writes a text."}, []string{
			"AddonBinding/welcome on Machine/controller: addons/greeting/programs/greet.py: the file is not the same"}},
		{edit{"gitops-repos/base/operator/namespace.yaml", "name: operator", "name: operators"}, []string{
			"AddonBinding/content on KubernetesCluster/hub: gitops-repos/base/operator/namespace.yaml: the file is not the same",
			"GitRepository/base: gitops-repos/base/operator/namespace.yaml: the file is not the same"}},
	} {
		if r, refused := takes(was, one.edit); !slices.Equal(refused, one.want) || records() > 0 {
			t.Errorf("%s: want %q, got %q, and %d records: %s", one.edit.file, one.want, refused, records(), r.Error)
		}
	}
	for _, commit := range []string{"", strings.Repeat("0", 40)} { // the page was not followed, or somebody wrote the history again
		if r, refused := takes(commit); len(refused) != len(units) || !strings.Contains(r.Error, "nobody can read this commit") || records() > 0 {
			t.Errorf("a page of the commit %q: %q, and %d records", commit, r.Error, records())
		}
	}
	if r, _ := takes(was, edit{"input-files/storage/volumes.yaml", "size: 2", "size: 2 # copies"}); r.failures() != "" || records() < len(units) {
		t.Errorf("another commit with equal input: %s, and %d records", r.failures(), records())
	}
}

// A Secret of the input that no page made is that of the operator, also when a unit can give such a one. Any other name is
// only for its unit.
//
// Proves: CONTEXT-21, SECRETS-114
func TestTakeLeavesASecretOfTheOperator(t *testing.T) {
	t.Parallel()
	w, name := newWorld(t), keyring.Name("forge-token")
	w.Set(map[string]map[string]string{"forge-token": {"token": "brought-by-the-operator"}})
	w.works("apply")
	if r := w.takes(w.forgotten(), nil); r.failures() != "" {
		t.Fatal(r.failures())
	}
	for name, from := range map[string]string{name: keyring.Operator, keyring.Name("user-key"): "ObjectUser/user", "KubernetesCluster/west/kubeconfig": "KubernetesCluster/west"} {
		if value := w.Value(name); value.From != from {
			t.Errorf("%s belongs to %q, not to %q", name, value.From, from)
		}
	}
	w.works("destroy")
	if ring, err := w.Store().Keyring(); err != nil || ring[name].Parts == nil {
		t.Error("`destroy` deletes the token of the operator: ", err)
	} else {
		for name, value := range ring {
			if value.From != keyring.Operator && value.From != keyring.Generated {
				t.Errorf("`destroy` leaves %s of %s", name, value.From)
			}
		}
	}
}

// Somebody followed a runbook up to its middle, and then removed everything by hand. The keyring still has what the pages
// stored for their units. No record names it, so `destroy` leaves it. `apply` replaces it, but no value of the operator.
//
// Proves: CONTEXT-21, SECRETS-114, SECRETS-115
func TestValuesOfAnAbandonedRunbook(t *testing.T) {
	t.Parallel()
	const login, user, pool = "KubernetesCluster/hub/kubeconfig", "ObjectUser/user", "StoragePool/volumes"
	w, key := newWorld(t), keyring.Name("user-key")
	b, end, err := w.open("runbook")
	w.must(err)
	in, err := present(t.Context(), b)
	end()
	w.must(err)
	gives, err := Gives(in.model)
	w.must(err)
	old := map[string][]byte{"username": []byte("old"), "password": []byte("old")}
	w.Ring(func(ring keyring.Ring) error {
		return errors.Join(ring.SetFor(user, key, gives[key].Spec, old),
			ring.SetFor("KubernetesCluster/hub", login, gives[login].Spec, map[string][]byte{"": []byte("old")}))
	})
	w.works("apply", pool)
	w.works("destroy")
	if string(w.Value(key).Parts["password"]) != "old" || string(w.Value(login).Parts["kubeconfig"]) != "old" {
		t.Error("`destroy` of other units deletes what a page stored")
	}
	w.works("apply", "KubernetesCluster/hub", user)
	if now := w.Value(key); now.From != user || string(now.Parts["password"]) == "old" || string(w.Value(login).Parts["kubeconfig"]) == "old" {
		t.Error("`apply` leaves a value of an abandoned runbook")
	}
	w.works("destroy")
	if w.Value(key).Parts != nil || w.Value(login).Parts != nil {
		t.Error("`destroy` leaves the values of its units")
	}

	w.Set(map[string]map[string]string{"user-key": {"username": "mine", "password": "of-the-operator"}})
	if r := w.run(t.Context(), "apply", user); r.Code != "secrets.value-invalid" || string(w.Value(key).Parts["password"]) != "of-the-operator" {
		t.Errorf("`apply` wants the place of a value of the operator: %+v", r)
	}
}
