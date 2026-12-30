package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
)

// The tests use the made-up product and the platform of the package build, which has every kind of unit.
const testdata = "../build/testdata/"

const (
	west   = " on KubernetesCluster/west"
	hub    = " on KubernetesCluster/hub"
	engine = "GitOpsEngine/engine"
)

// load reads the platform. Each edit is a file, an old text and a new one. Without an old text, the new one is the whole
// file. Without both, the file is not there.
func load(t *testing.T, edits ...[3]string) (*input.Model, error) {
	t.Helper()
	build, repository := fstest.MapFS{}, fstest.MapFS{}
	add := func(into fstest.MapFS, from fs.FS, folder string) {
		err := fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(from, name)
			into[name] = &fstest.MapFile{Data: []byte(strings.NewReplacer("WORLD", "/world", "PORT", "8443").Replace(string(data)))}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(build, bootwright.Files, "apis")
	add(build, os.DirFS(testdata+"build"), ".")
	add(repository, os.DirFS(testdata+"platform"), ".")
	for _, e := range edits {
		file := repository["input-files/"+e[0]]
		if delete(repository, "input-files/"+e[0]); e[1] == "" && e[2] == "" {
			continue
		}
		if e[1] == "" {
			file = &fstest.MapFile{Data: []byte(e[2])}
		} else if strings.Count(string(file.Data), e[1]) != 1 {
			t.Fatalf("%s has %q %d times", e[0], e[1], strings.Count(string(file.Data), e[1]))
		} else {
			file.Data = []byte(strings.Replace(string(file.Data), e[1], e[2], 1))
		}
		repository["input-files/"+e[0]] = file
	}
	set, err := definition.Load(build, repository)
	if err != nil {
		t.Fatal(err)
	}
	return input.Load(repository, set, Order)
}

func platform(t *testing.T, edits ...[3]string) *input.Model {
	t.Helper()
	m, err := load(t, edits...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// built gives the records of a platform on which `apply` ended well, and the function that knows its input.
func built(t *testing.T, m *input.Model) (map[string]Record, Old) {
	t.Helper()
	p, err := Make(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]Record{"KubernetesCluster/other": {Done: true, Commit: "first", Made: "KubernetesCluster/other"}}
	for _, u := range p.Units {
		records[u.ID] = Record{Done: true, Commit: "first", Digest: u.Digest, Needs: u.Needs, HandedOver: u.Run != nil && Repository(m, u.Run) != nil,
			Made: u.ID, Uses: u.Groups(m)}
		for _, need := range u.Needs {
			records[u.ID].Uses[need] = need
		}
	}
	return records, func(commit string) (*input.Model, error) {
		if commit != "first" {
			return nil, errors.New("there is no such commit")
		}
		return m, nil
	}
}

func change(records map[string]Record, id string, edit func(*Record)) {
	r := records[id]
	edit(&r)
	records[id] = r
}

// compare shows each line that only one of two texts has.
func compare(t *testing.T, got, want string) {
	t.Helper()
	have, need := strings.Split(strings.TrimSpace(got), "\n"), strings.Split(strings.TrimSpace(want), "\n")
	if slices.Equal(have, need) {
		return
	}
	t.Error("the lines or their order differ")
	for _, line := range need {
		if !slices.Contains(have, line) {
			t.Errorf("missing:  %s", line)
		}
	}
	for _, line := range have {
		if !slices.Contains(need, line) {
			t.Errorf("too much: %s", line)
		}
	}
	t.Logf("all of it:\n%s", got)
}

// The file testdata/units.txt has what each unit of the platform waits for, in the order of the plan. It can be compared
// with the table "Order" of build.md.
//
// Proves: BUILD-9, BUILD-10, SECRETS-116, CLUSTERS-27, HANDOVER-1, HANDOVER-2
func TestWhatEachUnitWaitsFor(t *testing.T) {
	m := platform(t)
	p, err := Make(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text, seen := "", map[string]bool{"KubernetesCluster/other": true} // others run it
	for _, u := range p.Units {
		for _, id := range slices.Concat(u.Needs, u.Awaits, u.After) {
			if !seen[id] {
				t.Errorf("%s comes before %s", u.ID, id)
			}
		}
		seen[u.ID] = true
		text += u.ID + "\n"
		for _, one := range []struct {
			name string
			ids  []string
		}{{"needs", u.Needs}, {"awaits", u.Awaits}, {"after", u.After}, {"alone with", u.Exclusive}} {
			if len(one.ids) > 0 {
				text += "  " + one.name + " " + strings.Join(one.ids, ", ") + "\n"
			}
		}
		for _, v := range u.Secrets {
			text += "  value of " + v.Secret.ID()
			if v.From != "" {
				text += " from " + v.From
			}
			text += "\n"
		}
	}
	want, err := os.ReadFile("testdata/units.txt")
	if err != nil {
		t.Fatal(err)
	}
	compare(t, text, string(want))
}

// Proves: DEFINITIONS-39
func TestAnAddonWaitsForWhatAValueNames(t *testing.T) {
	m := platform(t, [3]string{"addons/consumer.yaml", "  inputs:\n", "  inputs:\n    values:\n      guests:\n        - userRef: user\n\n"})
	p, err := Make(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range p.Units {
		if u.ID == "AddonBinding/consumer"+west && !slices.Contains(u.Needs, "ObjectUser/user") {
			t.Errorf("it only waits for %q", u.Needs)
		}
	}
}

// Proves: BUILD-3
func TestACircleIsNamed(t *testing.T) {
	_, err := load(t, [3]string{"addons/probe.yaml", "  inputs:\n", "  dependsOn:\n    - consumer\n\n  inputs:\n"})
	found := fail.All(err)
	if len(found) != 1 || found[0].Code != "build.circle" || found[0].Next == "" {
		t.Fatalf("it is not refused as one circle: %v", err)
	}
	const probe, consumer = "AddonBinding/probe" + west, "AddonBinding/consumer" + west
	compare(t, strings.Join(found[0].Detail, "\n"), consumer+" waits for "+probe+"\n"+probe+" waits for "+consumer)
}

func actions(p *Plan) string {
	var text strings.Builder
	for _, u := range p.Units {
		if u.Action != Skip {
			fmt.Fprintf(&text, "%s %s", u.Action, u.ID)
			for _, run := range u.Gets {
				text.WriteString(" with " + run.ID())
			}
			if len(u.New) > 0 {
				text.WriteString(" because of " + strings.Join(u.New, ", "))
			}
			text.WriteString("\n")
		}
	}
	return text.String()
}

// Proves: BUILD-4, BUILD-5, BUILD-14, BUILD-20, GIT-95, ENGINE-72
func TestWhatApplyDoes(t *testing.T) {
	m := platform(t)
	records, old := built(t, m)
	plan := func(want string, only ...string) *Plan {
		t.Helper()
		p, err := Make(m, records, old)
		if err != nil {
			t.Fatal(err)
		}
		if only != nil {
			p.Only(only)
		}
		compare(t, actions(p), want)
		return p
	}
	plan("")

	// An engine that is built again gets every add-on of its cluster.
	stands := records[engine+west]
	delete(records, engine+west)
	plan("build " + engine + west + " with AddonBinding/consumer" + west + " with AddonBinding/probe" + west + " with AddonBinding/storage" + west)
	records[engine+west] = stands

	// An add-on that comes later lets its repository and the engine of its cluster run again, and nothing else.
	delete(records, "AddonBinding/consumer"+west)
	plan("build AddonBinding/consumer" + west + "\nextend GitRepository/shared\nextend " + engine + west)
	change(records, "AddonBinding/storage"+hub, func(r *Record) { r.HandedOver = false })
	stood := " with AddonBinding/storage" + hub // the cluster must prove itself again for its content (CONTROLLER-84)
	plan("build AddonBinding/consumer" + west + "\nextend GitRepository/base" + stood + "\nextend GitRepository/shared\nextend " + engine + hub + stood + "\nextend " + engine + west)

	// One that starts again can be another one than Git has. What needs it is connected again.
	change(records, "AddonBinding/storage"+hub, func(r *Record) { r.Done, r.HandedOver = false, true })
	plan("restart AddonBinding/storage" + hub + "\nbuild AddonBinding/consumer" + west + "\nconnect AddonBinding/forge" + hub + " because of AddonBinding/storage" + hub +
		"\nextend GitRepository/base\nextend GitRepository/shared\nextend " + engine + hub + "\nextend " + engine + west)

	change(records, "Machine/store-01", func(r *Record) { r.Done, r.Digest = false, "of another input" })
	delete(records, "StorageCluster/store")
	p := plan("restart Machine/store-01\nbuild StorageCluster/store", "StoragePool/volumes")
	compare(t, names(p), "Machine/controller\nArtifactServer/media\nMachine/store-01\nStorageCluster/store\nStoragePool/volumes")
	if len(p.Digests) < 25 {
		t.Errorf("a state needs the digest of every declared unit, and there are only %d", len(p.Digests))
	}
}

// A thing is lost, and only its record goes. When it was built again, what uses it is connected again, and then what uses
// this. Everything else stays as it is. `plan` and `status` say the same.
//
// Proves: BUILD-4, BUILD-5, BUILD-21, CONTEXT-19
func TestWhatIsConnectedAgain(t *testing.T) {
	const storage, probe, consumer, forge = "AddonBinding/storage", "AddonBinding/probe" + west, "AddonBinding/consumer" + west, "AddonBinding/forge" + hub
	const content = "AddonBinding/content" + hub
	const connected = "\nconnect " + storage + hub + " because of StoragePool/volumes\nconnect " + storage + west + " because of StoragePool/volumes" +
		"\nconnect " + probe + " because of " + storage + west + ", ObjectUser/user, StorageCluster/store" +
		"\nconnect " + consumer + " because of " + probe + "\nconnect " + forge + " because of " + storage + hub
	m := platform(t)
	var records map[string]Record
	var old Old
	plan := func(want string, only ...string) {
		t.Helper()
		p, err := Make(m, records, old)
		if err != nil {
			t.Fatal(err)
		}
		status := ""
		for _, u := range p.Units {
			if found := Connects(records, m)[u.ID]; !slices.Equal(found, u.New) {
				status += u.ID + " because of " + strings.Join(found, ", ") + "\n"
			}
		}
		if status != "" {
			t.Errorf("the records alone say something else about\n%s", status)
		}
		if only != nil {
			p.Only(only)
		}
		compare(t, sorted(actions(p)), sorted(want))
	}
	anew := func(id string, made string) { change(records, id, func(r *Record) { r.Done, r.Made = true, made }) }

	records, old = built(t, m)
	lost := []string{"StorageCluster/store", "StoragePool/volumes", "ObjectGateway/objects", "ObjectUser/user"}
	was := map[string]Record{}
	for _, id := range lost {
		was[id] = records[id]
		delete(records, id)
	}
	plan("build StorageCluster/store\nbuild StoragePool/volumes\nbuild ObjectGateway/objects\nbuild ObjectUser/user" + connected)
	plan("build StorageCluster/store\nbuild StoragePool/volumes", "StoragePool/volumes") // the others wait for the next command

	// The command was cut after these were built, or it had only these.
	for _, id := range lost {
		records[id] = was[id]
		anew(id, "again")
	}
	plan(connected)
	change(records, storage+hub, func(r *Record) { r.Made, r.Uses = "again", map[string]string{"StoragePool/volumes": "again"} })
	plan(strings.Replace(connected, "\nconnect "+storage+hub+" because of StoragePool/volumes", "", 1))

	// One whose removal has begun, or whose last try failed, gets another try.
	records, old = built(t, m)
	change(records, "ObjectUser/user", func(r *Record) { r.Done, r.Removing = false, true })
	plan("restart ObjectUser/user\nconnect " + probe + " because of ObjectUser/user\nconnect " + consumer + " because of " + probe)

	// A member of a cluster, or of what stands in it, says nothing about the cluster.
	records, old = built(t, m)
	anew("Machine/west-01", "again")
	anew("Machine/store-01", "again")
	plan("")

	// An engine reads the login of a repository. A repository or a Git server is never connected itself.
	records, old = built(t, m)
	anew(forge, "again")
	plan("")
	delete(records, "GitRepository/base")
	const runs = " with " + content + " with " + forge + " with " + probe + " with " + storage + hub + " with " + storage + west
	plan("build GitRepository/base" + runs +
		"\nconnect " + engine + hub + " with " + content + " with " + forge + " with " + storage + hub + " because of GitRepository/base" +
		"\nconnect " + engine + west + " with " + consumer + " with " + probe + " with " + storage + west + " because of GitRepository/base")

	// The cluster of others was forgotten. Its next use shows whether it is the same.
	records, old = built(t, m)
	delete(records, "KubernetesCluster/other")
	plan("connect AddonBinding/elsewhere on KubernetesCluster/other because of KubernetesCluster/other")

	// Nobody knows with which ones this was built, so it counts as connected.
	records, old = built(t, m)
	change(records, probe, func(r *Record) { r.Uses = nil })
	anew("ObjectUser/user", "again")
	plan("")
}

func sorted(text string) string {
	return strings.Join(slices.Sorted(strings.Lines(strings.TrimSpace(text)+"\n")), "")
}

func names(p *Plan) string {
	var ids []string
	for _, u := range p.Units {
		ids = append(ids, u.ID)
	}
	return strings.Join(ids, "\n")
}

// The hand-over of one cluster takes the add-ons of this cluster and the repositories of its engine, and nothing of others.
//
// Proves: BUILD-5, HANDOVER-1
func TestOneEngineAlone(t *testing.T) {
	p, err := Make(platform(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Only([]string{engine + hub})
	compare(t, names(p), `
Machine/controller
ArtifactServer/media
Machine/hub-01
KubernetesCluster/hub
Machine/store-01
StorageCluster/store
StoragePool/volumes
AddonBinding/storage on KubernetesCluster/hub
AddonBinding/content on KubernetesCluster/hub
AddonBinding/engine-install on KubernetesCluster/hub
AddonBinding/forge on KubernetesCluster/hub
GitServer/forge
GitRepository/base
GitRepository/engines
GitOpsEngine/engine on KubernetesCluster/hub
`)
}

// Proves: BUILD-6
func TestTheLockSaysHowToGoOn(t *testing.T) {
	records, old := built(t, platform(t))
	m := platform(t, [3]string{"machines/west-01.yaml", "address: 192.0.2.22", "address: 192.0.2.24"})
	changed := "Machine/west-01"
	says := func(what, wanted, not string) {
		t.Helper()
		_, err := Make(m, records, old)
		all := fail.All(err)
		if len(all) != 1 || all[0].Object != changed || !strings.HasPrefix(all[0].Next, "Take the old values back.") ||
			!strings.Contains(all[0].Next, wanted) || strings.Contains(all[0].Next, not) {
			t.Errorf("%s: %v", what, all)
		}
	}
	const usual, anew = "Only when nobody needs it and its data, run `bootwright destroy --name Machine/west-01`, then `bootwright apply`.", "did not see finished"
	says("a finished cluster", usual, anew)
	change(records, "KubernetesCluster/west", func(r *Record) { r.Done = false })
	for _, removing := range []bool{false, true} {
		change(records, "KubernetesCluster/west", func(r *Record) { r.Removing = removing })
		says(fmt.Sprint("a cluster that is not finished, removing: ", removing), "only when nobody needs its cluster, which Bootwright did not see finished, build them anew: "+
			"run `bootwright destroy --name KubernetesCluster/west,Machine/west-01`, then `bootwright apply`.", usual)
	}
	if _, err := Remove(records, []string{"KubernetesCluster/west", "Machine/west-01"}, old, nil); err != nil {
		t.Errorf("the way that the message names is refused: %v", err)
	}
	_, err := Make(platform(t, [3]string{"machines/west-01.yaml", "address: 192.0.2.22", "address: 192.0.2.24"},
		[3]string{"machines/west-02.yaml", "address: 192.0.2.23", "address: 192.0.2.25"}), records, old)
	if all := fail.All(err); len(all) != 2 || !strings.Contains(all[0].Next, " KubernetesCluster/west,Machine/west-01,Machine/west-02`") || all[0].Next != all[1].Next {
		t.Errorf("two members of one cluster: %v", all)
	}
	// What only serves the cluster can serve others too.
	m, changed = platform(t, [3]string{"services/media.yaml", "port: 8443", "port: 9443"}), "ArtifactServer/media"
	says("a server of the cluster", strings.ReplaceAll(usual, "Machine/west-01", changed), anew)
	m, changed = platform(t, [3]string{"machines/west-01.yaml", "address: 192.0.2.22", "address: 192.0.2.24"}), "Machine/west-01"
	delete(records, "KubernetesCluster/west") // forgotten: nobody knows what is on it
	says("a forgotten cluster", usual, anew)

	// The first hand-over was cut. So `destroy` refuses the add-on.
	records, old = built(t, platform(t))
	m, changed = platform(t, [3]string{"addons/consumer.yaml", "repositoryRef: shared", "repositoryRef: base"}), "AddonBinding/consumer"+west
	change(records, changed, func(r *Record) { r.HandedOver, r.Offered = false, true })
	says("an engine that was not finished", "Then run `bootwright apply`: the engine of its cluster was not finished", "destroy")
}

// Proves: BUILD-6, BUILD-7, BUILD-8
func TestAFinishedUnitIsLocked(t *testing.T) {
	records, old := built(t, platform(t))
	m := platform(t,
		[3]string{"clusters/west.yaml", "labels: small", "labels: large"},
		[3]string{"storage/store.yaml", `release: "1"`, `release: "2"`},
		[3]string{"machines/tools-01.yaml", "address: 192.0.2.41", "address: 192.0.2.42"},
		[3]string{"addons/consumer.yaml", "", ""})
	change(records, "Machine/tools-01", func(r *Record) { r.Done = false }) // its input can still be corrected
	compare(t, refused(t, m, records, old), "build.locked KubernetesCluster/west: KubernetesCluster/west spec.config.labels: it was `small` and is `large`\n"+
		"build.locked StorageCluster/store: StorageCluster/store spec.config.release: it was `1` and is `2`")
	p, _ := Make(m, records, old)
	if want := []string{"AddonBinding/consumer" + west}; !slices.Equal(p.Undeclared, want) {
		t.Errorf("not declared any more: %v", p.Undeclared)
	}

	// Another build of Bootwright can give a digest another form. That alone locks nothing.
	records, old = built(t, platform(t))
	change(records, "Machine/store-01", func(r *Record) { r.Digest = "of another form" })
	if p, err := Make(platform(t), records, old); err != nil || p.Digests["Machine/store-01"] != "of another form" {
		t.Errorf("%v, and the state needs the digest of the record (CONTEXT-11), not %q", err, p.Digests["Machine/store-01"])
	}
	change(records, "Machine/store-01", func(r *Record) { r.Commit = "lost" })
	if _, err := Make(platform(t), records, old); fail.Code(err) != "build.locked" || !strings.Contains(fail.All(err)[0].Detail[0], "lost") {
		t.Errorf("an input that cannot be read: %v", err)
	}

	// A cluster that was built cannot become one that others run.
	records, old = built(t, platform(t))
	m = platform(t, [3]string{"machines/hub-01.yaml", "", ""}, [3]string{"clusters/hub.yaml", `
  nodes:
    - name: node-1
      machineRef: hub-01
      role: controlPlane

  artifactServer:
    serverRef: media
`, "  managed: false\n  kubeconfigRef: other-login\n"})
	if _, err := Make(m, records, old); fail.Code(err) != "build.locked" || fail.All(err)[0].Object != "KubernetesCluster/hub" {
		t.Errorf("a cluster that others run now: %v", err)
	}
}

// refused gives what stops `apply`, one line for each finding with its details.
func refused(t *testing.T, m *input.Model, records map[string]Record, old Old) string {
	t.Helper()
	_, err := Make(m, records, old)
	return refusals(t, err)
}

func refusals(t *testing.T, err error) string {
	t.Helper()
	var text string
	for _, e := range fail.All(err) {
		about := e.Detail
		if about == nil {
			about = []string{e.Message}
		}
		text += e.Code + " " + e.Object + ": " + strings.Join(about, "; ") + "\n"
		if e.Next == "" {
			t.Errorf("%s does not say what helps", e.Object)
		}
	}
	return text
}

// The operator corrects a cluster that failed, and gives it another name. The old record still names its machines.
//
// Proves: CLUSTERS-37
func TestAClusterOnTheMachinesOfAnother(t *testing.T) {
	const old, now = "KubernetesCluster/west", "KubernetesCluster/east"
	east := platform(t, [3]string{"clusters/west.yaml", "metadata:\n  name: west", "metadata:\n  name: east"}, [3]string{"addons/storage.yaml", "- west", "- east"},
		[3]string{"addons/engine.yaml", "- west", "- east"}, [3]string{"addons/probe.yaml", "- west", "- east"}, [3]string{"addons/consumer.yaml", "- west", "- east"})
	records, former := built(t, platform(t))
	for id := range records {
		if strings.HasSuffix(id, west) {
			delete(records, id)
		}
	}
	const taken = "clusters.machine-taken " + now + ": the record of " + old + " names Machine/west-01, Machine/west-02"
	compare(t, refused(t, east, records, former), taken) // it is done
	change(records, old, func(r *Record) { r.Done = false })
	compare(t, refused(t, east, records, former), taken)
	compare(t, refused(t, platform(t), records, former), "")
	records["StorageCluster/former"] = Record{Commit: "first", Needs: []string{"ArtifactServer/media", "Machine/hub-01", "Machine/west-02"}}
	compare(t, refused(t, platform(t), records, former), "clusters.machine-taken "+old+": the record of StorageCluster/former names Machine/west-02")
	delete(records, "StorageCluster/former")
	delete(records, old)
	compare(t, refused(t, east, records, former), "")
}

// The first try of a cluster failed. Then somebody gave one of its machines to another cluster, and `capture` took that
// into the record of this one. Nothing may switch the machine off: no `destroy` of either cluster, and no new try of the
// first one with other machines.
//
// Proves: BUILD-15, CLUSTERS-37
func TestAMemberThatAnotherClusterGot(t *testing.T) {
	const old, store = "KubernetesCluster/west", "StorageCluster/store"
	outside := [3]string{"machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes\n", "hostClusterRef: other\n"}
	records, former := built(t, platform(t, outside))
	change(records, old, func(r *Record) { r.Done = false })
	change(records, store, func(r *Record) { r.Needs = append(r.Needs, "Machine/west-01") })
	const taken = "clusters.machine-taken " + old + ": the record of " + store + " names Machine/west-01"
	other := platform(t, outside, [3]string{"machines/west-01.yaml", "name: west-01", "name: west-03"},
		[3]string{"clusters/west.yaml", "machineRef: west-01", "machineRef: west-03"})
	compare(t, refused(t, other, records, former), taken)

	removal := func(ids ...string) string {
		t.Helper()
		_, err := Remove(records, ids, former, nil)
		for _, e := range fail.All(err) {
			if !strings.Contains(e.Next, "`bootwright forget --name`") {
				t.Errorf("it does not say how to get rid of a record: %s", e.Next)
			}
		}
		return refusals(t, err)
	}
	compare(t, removal(old), taken)
	change(records, store, func(r *Record) { r.Needs = []string{"Machine/store-01"} })
	compare(t, refused(t, other, records, former)+removal(old), "")

	change(records, old, func(r *Record) { r.Needs = append(r.Needs, "Machine/store-01") })
	compare(t, removal(store), "clusters.machine-taken "+store+": the record of "+old+" names Machine/store-01")
}

// The last try of a repository and of an engine failed, for example one that had to add something. They stay locked as long
// as Git owns a run that uses them.
//
// Proves: BUILD-6
func TestWhatGitUsesStaysLocked(t *testing.T) {
	m := platform(t)
	records, old := built(t, m)
	for _, id := range []string{"GitRepository/base", "GitRepository/engines", engine + west, engine + hub} {
		change(records, id, func(r *Record) { r.Done, r.Commit, r.Digest = false, "lost", "of another input" })
	}
	const lost = ": This version of Bootwright cannot read the input of the commit lost: there is no such commit\n"
	const git = "build.locked " + engine + west + lost + "build.locked GitRepository/base" + lost + "build.locked GitRepository/engines" + lost
	compare(t, refused(t, m, records, old), "build.locked "+engine+hub+lost+git)
	back := func(on string) {
		for id := range records {
			if strings.HasSuffix(id, on) {
				change(records, id, func(r *Record) { r.HandedOver = false })
			}
		}
	}
	back(hub)
	compare(t, refused(t, m, records, old), git)
	back(west)
	compare(t, refused(t, m, records, old), "")
}

// Only `create` of a virtual machine gets the spread, so an input that changes a required one is another input.
//
// Proves: BUILD-7, PROVIDERS-70
func TestARequiredSpread(t *testing.T) {
	over := func(role, enforcement string) *input.Model {
		return platform(t, [3]string{"clusters/west.yaml", "\n  endpoints:\n", "\n  placement:\n    spread:\n      - role: " + role +
			"\n        across: host\n        enforcement: " + enforcement + "\n\n  endpoints:\n"})
	}
	const cluster = "build.locked KubernetesCluster/west: KubernetesCluster/west "
	records, old := built(t, over("controlPlane", "required"))
	compare(t, refused(t, over("controlPlane", "preferred"), records, old),
		cluster+"spec.placement.spread[role=controlPlane,across=host].enforcement: it was `required` and is `preferred`\n"+
			"build.locked Machine/west-01: the spread of Machine/west-01 spec: it was `{\"enforcement\":\"required\",\"group\":\"west/controlPlane\"}` and is not set")
	records, old = built(t, platform(t))
	compare(t, refused(t, over("worker", "required"), records, old),
		cluster+"spec.placement: it was not set and is `{\"spread\":{\"[role=worker,across=host]\":{\"across\":\"host\",\"enforcement\":\"required\",\"role\":\"worker\"}}}`\n"+
			"build.locked Machine/west-02: the spread of Machine/west-02 spec: it was not set and is `{\"enforcement\":\"required\",\"group\":\"west/worker\"}`")
	change(records, "KubernetesCluster/west", func(r *Record) { r.Done = false }) // the first try failed, and its input can be corrected
	compare(t, refused(t, over("worker", "preferred"), records, old), "")
}

// Proves: BUILD-15, SAFETY-86, SAFETY-89, DISKS-7, DISKS-9
func TestWhatIsLost(t *testing.T) {
	losses := func(records map[string]Record, edits ...[3]string) string {
		m := platform(t, edits...)
		p, err := Make(m, records, func(string) (*input.Model, error) { return m, nil })
		if err != nil {
			t.Fatal(err)
		}
		var text string
		for _, u := range p.Units {
			if len(u.Loses) > 0 {
				text += u.ID + ": " + strings.Join(u.Loses, "; ") + "\n"
			}
		}
		return text
	}
	const disk = "Machine/store-01: root disk serialNumber DISK-STORE-01, sizeBytes 480103981056, when it is blank or an earlier try of this context marked it"
	const data = "Machine/store-01: data disk serialNumber DATA-STORE-01, sizeBytes 1000000000000"
	const whole = "Machine/hub-01: every disk of the machine, also one that is not declared"
	compare(t, losses(nil), "KubernetesCluster/hub: "+whole+"\nMachine/store-01: "+disk+"\nStorageCluster/store: "+data)

	const file, named = "machines/store-01.yaml", "      serialNumber: DISK-STORE-01\n      sizeBytes: 480103981056\n"
	compare(t, losses(nil, [3]string{file, named, named + "      onInstall: overwrite\n"}, [3]string{file, "sizeBytes: 1000000000000", "sizeBytes: 1000000000000\n        onInstall: overwrite"}),
		"KubernetesCluster/hub: "+whole+"\nMachine/store-01: Machine/store-01: root disk serialNumber DISK-STORE-01, sizeBytes 480103981056, with all its data; "+data+
			"\nStorageCluster/store: "+data)
	compare(t, losses(nil, [3]string{file, named, "      discover: {}\n"}), "KubernetesCluster/hub: "+whole+
		"\nMachine/store-01: Machine/store-01: the one blank disk that `rootDisk.discover` finds, or the one that an earlier try of this context marked"+
		"\nStorageCluster/store: "+data)
	records := map[string]Record{}
	for _, id := range []string{"Machine/store-01", "Machine/tools-01", "Machine/hub-01", "KubernetesCluster/hub", "StorageCluster/store", "StoragePool/volumes", "ArtifactServer/media"} {
		records[id] = Record{}
	}
	const try = ", as far as an earlier try made it"
	const clusters = "KubernetesCluster/hub: KubernetesCluster/hub with everything on it" + try + "; " + whole +
		"\nMachine/store-01: the system on Machine/store-01" + try + "; " + disk +
		"\nStorageCluster/store: StorageCluster/store with its data" + try + "; " + data
	const machine = "\nMachine/tools-01: the virtual machine Machine/tools-01 with its disks" + try
	compare(t, losses(records), clusters+"\nStoragePool/volumes: StoragePool/volumes with its data"+try+machine)
	for id := range records { // with the same input, `create` alone completes the pool, and nothing of it is removed
		records[id] = Record{Digest: Find(platform(t), id).Digest}
	}
	compare(t, losses(records), clusters+machine)
	records["StoragePool/volumes"] = Record{Digest: records["StoragePool/volumes"].Digest, Removing: true}
	compare(t, losses(records), clusters+"\nStoragePool/volumes: StoragePool/volumes with its data"+try+machine)
}

// The last try of some units had another input. Its removal clears the disks of that one, and works on that storage cluster.
//
// Proves: BUILD-4, BUILD-10, BUILD-15, SAFETY-86
func TestWhatTheLastTryUsed(t *testing.T) {
	text := func(file string, old ...string) string {
		data, err := os.ReadFile(testdata + "platform/input-files/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.NewReplacer(old...).Replace(string(data))
	}
	second := [3]string{"machines/store-02.yaml", "", text("machines/store-01.yaml", "store-01", "store-02", "STORE-01", "STORE-02", "192.0.2.31", "192.0.2.32")}
	third := [3]string{"machines/store-03.yaml", "", text("machines/store-01.yaml", "name: store-01", "name: store-03", "192.0.2.31", "192.0.2.33", "host-store-01", "host-store-02", "STORE-01", "STORE-02")}
	spare := [3]string{"storage/spare.yaml", "", text("storage/store.yaml", "name: store", "name: spare", "store-01", "store-02")}

	restarts := func(before, now [][3]string, ids ...string) string {
		t.Helper()
		former, records := platform(t, before...), map[string]Record{}
		for _, id := range ids {
			records[id] = Record{Commit: "first", Digest: Find(former, id).Digest}
		}
		p, err := Make(platform(t, now...), records, func(string) (*input.Model, error) { return former, nil })
		if err != nil {
			t.Fatal(err)
		}
		var text string
		for _, u := range p.Units {
			if u.Action == Restart {
				text += u.ID + ": " + strings.Join(u.Loses, "; ") + " | " + strings.Join(u.Exclusive, ", ") + "\n"
			}
		}
		return text
	}
	const try, blank = ", as far as an earlier try made it; ", ", sizeBytes 480103981056, when it is blank or an earlier try of this context marked it"
	compare(t, restarts([][3]string{second, {"storage/store.yaml", "machineRef: store-01", "machineRef: store-02"}}, [][3]string{second}, "StorageCluster/store"),
		"StorageCluster/store: StorageCluster/store with its data"+try+"Machine/store-02: data disk serialNumber DATA-STORE-02, sizeBytes 1000000000000; "+
			"Machine/store-01: data disk serialNumber DATA-STORE-01, sizeBytes 1000000000000 | ")
	compare(t, restarts([][3]string{third, {"storage/store.yaml", "machineRef: store-01", "machineRef: store-03"}},
		[][3]string{{"machines/store-03.yaml", "", strings.NewReplacer("host-store-02", "host-store-01", "STORE-02", "STORE-01").Replace(third[2])},
			{"machines/store-01.yaml", "", ""}, {"storage/store.yaml", "machineRef: store-01", "machineRef: store-03"}}, "Machine/store-03"),
		"Machine/store-03: the system on Machine/store-03"+try+"Machine/store-03: root disk serialNumber DISK-STORE-02"+blank+
			"; Machine/store-03: root disk serialNumber DISK-STORE-01"+blank+" | ")
	compare(t, restarts([][3]string{second, spare, {"storage/volumes.yaml", "clusterRef: store", "clusterRef: spare"}}, [][3]string{second, spare}, "StoragePool/volumes"),
		"StoragePool/volumes: StoragePool/volumes with its data, as far as an earlier try made it | StorageCluster/store, StorageCluster/spare")
}

// Which units start again without the removal of their last try: with the same input, and after a change of it. The question
// and the work both ask this.
//
// Proves: BUILD-15, ADDONS-41
func TestWhatRepeats(t *testing.T) {
	now := platform(t)
	for _, one := range []struct {
		id            string
		same, changed bool
		edit          [3]string
	}{
		{"Machine/tools-01", false, false, [3]string{"machines/tools-01.yaml", "address: 192.0.2.41", "address: 192.0.2.42"}},
		{"StorageCluster/store", false, false, [3]string{"storage/store.yaml", `release: "1"`, `release: "2"`}},
		{"StoragePool/volumes", true, false, [3]string{"storage/volumes.yaml", "size: 2", "size: 3"}},
		{"GitRepository/base", true, true, [3]string{"git/base.yaml", "\nspec:\n", "\nspec:\n  description: A former text.\n"}},
		{"GitRepository/base", true, false, [3]string{"git/base.yaml", "project: platform/base", "project: platform/former"}},
		{"GitRepository/base", true, false, [3]string{"git/base.yaml", "serverRef: forge", "serverRef: outside"}},
		{"AddonBinding/probe" + west, true, true, [3]string{"addons/probe.yaml", "    from:\n      class:\n        bindingRef: storage\n        outputRef: className\n", "    values:\n      class: slow\n"}},
		{"AddonBinding/elsewhere on KubernetesCluster/other", true, false, [3]string{"addons/elsewhere.yaml", "addon: storage-class", "addon: engine"}},
	} {
		u := Find(now, one.id)
		if same, changed := u.Repeats(u), u.Repeats(Find(platform(t, one.edit), one.id)); same != one.same || changed != one.changed {
			t.Errorf("%s repeats with the same input: %v, and after a change of %q: %v", one.id, same, one.edit[1], changed)
		}
	}
}

func listed(gone []*Removal) string {
	var text string
	for _, g := range gone {
		text += g.ID
		if g.In != nil {
			text += " in " + strings.Join(g.In, ", ")
		}
		if g.Uses != "" {
			text += " beside " + g.Uses
		}
		if g.With != nil {
			text += " with " + strings.Join(g.With, ", ")
		}
		if len(g.Loses) > 0 {
			text += ": " + strings.Join(g.Loses, "; ")
		}
		text += "\n"
	}
	return text
}

// removed gives what `destroy` takes, and proves that each unit comes after those that must be gone before.
func removed(t *testing.T, records map[string]Record, old Old, ids ...string) []*Removal {
	t.Helper()
	gone, err := Remove(records, ids, old, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := map[string]int{}
	for i, g := range gone {
		at[g.ID] = i
	}
	for i, g := range gone {
		for _, id := range slices.Concat(g.Behind, []string{g.ID}) {
			if other, goes := at[id]; !goes || other > i {
				t.Errorf("%s must be gone before %s", id, g.ID)
			}
		}
	}
	return gone
}

// Proves: DESTROY-80, DESTROY-81, DESTROY-82, DESTROY-83, DESTROY-84, DESTROY-90
func TestWhatDestroyTakes(t *testing.T) {
	records, old := built(t, platform(t))
	remove := func(ids ...string) []*Removal { t.Helper(); return removed(t, records, old, ids...) }
	// The pool, the gateway and its user stand in the storage. Much on hub and on west only uses it.
	compare(t, listed(remove("StorageCluster/store")), `
ObjectUser/user in StorageCluster/store with StorageCluster/store: ObjectUser/user with its data
ObjectGateway/objects in StorageCluster/store with StorageCluster/store: ObjectGateway/objects with its data
StoragePool/volumes in StorageCluster/store with StorageCluster/store: StoragePool/volumes with its data
StorageCluster/store: StorageCluster/store with its data; Machine/store-01: data disk serialNumber DATA-STORE-01, sizeBytes 1000000000000
`)
	// A cluster stands in all of its members together.
	compare(t, listed(remove("Machine/west-02", "Machine/west-01")), `
AddonBinding/consumer on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
GitOpsEngine/engine on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
AddonBinding/engine-install on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
AddonBinding/probe on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
AddonBinding/storage on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
KubernetesCluster/west in Machine/west-01, Machine/west-02: KubernetesCluster/west with everything on it
Machine/west-01: the virtual machine Machine/west-01 with its disks
Machine/west-02: the virtual machine Machine/west-02 with its disks
`)
	// The storage of hub goes, and hub stays. So what needs this storage goes there too: the virtual machines, and with them
	// the whole cluster west. The engine of hub only reads the repositories, so it goes only because it is named here.
	compare(t, listed(remove("AddonBinding/storage"+hub, engine+hub)), `
AddonBinding/consumer on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
GitOpsEngine/engine on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
AddonBinding/engine-install on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
GitOpsEngine/engine on KubernetesCluster/hub
GitRepository/base in GitServer/forge with AddonBinding/forge on KubernetesCluster/hub
GitRepository/engines in GitServer/forge with AddonBinding/forge on KubernetesCluster/hub
GitServer/forge in AddonBinding/forge on KubernetesCluster/hub with AddonBinding/forge on KubernetesCluster/hub
AddonBinding/forge on KubernetesCluster/hub beside AddonBinding/storage on KubernetesCluster/hub
AddonBinding/probe on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
Machine/tools-01 beside AddonBinding/storage on KubernetesCluster/hub: the virtual machine Machine/tools-01 with its disks
AddonBinding/storage on KubernetesCluster/west in KubernetesCluster/west with KubernetesCluster/west
KubernetesCluster/west in Machine/west-01, Machine/west-02: KubernetesCluster/west with everything on it
Machine/west-01 beside AddonBinding/storage on KubernetesCluster/hub: the virtual machine Machine/west-01 with its disks
Machine/west-02 beside AddonBinding/storage on KubernetesCluster/hub: the virtual machine Machine/west-02 with its disks
AddonBinding/storage on KubernetesCluster/hub
`)
	compare(t, listed(remove("ObjectGateway/objects")), `
ObjectUser/user beside ObjectGateway/objects: ObjectUser/user with its data
ObjectGateway/objects: ObjectGateway/objects with its data
`)
	// These stand in something that `destroy` never changes itself, so each one has a removal of its own.
	compare(t, listed(remove("Machine/controller")), `
AddonBinding/welcome on Machine/controller in Machine/controller
ArtifactServer/media in Machine/controller
Machine/controller
`)
	compare(t, listed(remove("KubernetesCluster/other")), `
AddonBinding/elsewhere on KubernetesCluster/other in KubernetesCluster/other
KubernetesCluster/other
`)
	compare(t, listed(remove("GitServer/forge")), `
GitRepository/base in GitServer/forge
GitRepository/engines in GitServer/forge
GitServer/forge
`)

	code := func(want string, ids ...string) {
		t.Helper()
		if _, err := Remove(records, ids, old, nil); fail.Code(err) != want || fail.All(err)[0].Next == "" {
			t.Errorf("destroy of %v: %v", ids, err)
		}
	}
	code("destroy.member", "Machine/west-02")
	remove("Machine/west-02", "KubernetesCluster/west")
	if gone := listed(remove("Machine/store-01")); !strings.Contains(gone, "StorageCluster/store in Machine/store-01:") {
		t.Errorf("the only member goes, and its cluster stays:\n%s", gone)
	}
	code("destroy.in-git", "AddonBinding/consumer"+west)
	remove("AddonBinding/consumer"+west, engine+west) // without the engine nothing brings it back
	change(records, "AddonBinding/consumer"+west, func(r *Record) { r.HandedOver = false })
	change(records, engine+west, func(r *Record) { r.Done = false }) // its first calls only compare
	remove("AddonBinding/consumer" + west)
	change(records, "AddonBinding/consumer"+west, func(r *Record) { r.Offered = true }) // now it is in the middle of the hand-over
	code("destroy.in-git", "AddonBinding/consumer"+west)
	remove("AddonBinding/consumer"+west, engine+west)
	delete(records, engine+west) // `forget` takes no engine away
	code("destroy.in-git", "AddonBinding/consumer"+west)
	change(records, "Machine/tools-01", func(r *Record) { r.Commit = "lost" })
	code("destroy.not-removable", "Machine/tools-01")
	code("destroy.not-removable", "KubernetesCluster/hub") // nobody knows whether this machine runs there
	remove("StorageCluster/store")                         // it does not need that one
}

// Proves: DESTROY-81, DESTROY-86
func TestWhatForgetTakes(t *testing.T) {
	records, old := built(t, platform(t))
	forget := func(ids ...string) string {
		t.Helper()
		gone, unknown := Forget(records, ids, old)
		for i, g := range gone { // when `forget` is cut, the next one finds what is left by the same names
			for _, other := range gone[:i] {
				if slices.Contains(g.In, other.ID) {
					t.Errorf("%s goes before %s, which stands in it", other.ID, g.ID)
				}
			}
		}
		text := listed(gone)
		for _, id := range unknown {
			text += "unknown " + id + "\n"
		}
		return text
	}
	// Each machine of west is gone. Hub stays with all that it runs, also what builds on a forgotten add-on there.
	compare(t, forget("Machine/west-01", "Machine/west-02"), `
GitOpsEngine/engine on KubernetesCluster/west in KubernetesCluster/west
AddonBinding/storage on KubernetesCluster/west in KubernetesCluster/west
AddonBinding/probe on KubernetesCluster/west in KubernetesCluster/west
AddonBinding/engine-install on KubernetesCluster/west in KubernetesCluster/west
AddonBinding/consumer on KubernetesCluster/west in KubernetesCluster/west
KubernetesCluster/west in Machine/west-01, Machine/west-02
Machine/west-02
Machine/west-01
`)
	compare(t, forget("AddonBinding/storage"+hub), "AddonBinding/storage on KubernetesCluster/hub")
	compare(t, forget("Machine/west-01"), "Machine/west-01") // no refusal, and the cluster stays
	delete(records, "Machine/west-01")
	if all := forget("Machine/west-02"); !strings.Contains(all, "KubernetesCluster/west in Machine/west-01, Machine/west-02\n") {
		t.Errorf("the last member goes, and the cluster stays:\n%s", all)
	}
	change(records, "ObjectUser/user", func(r *Record) { r.Commit = "lost" })
	compare(t, forget("StorageCluster/store"), `
StoragePool/volumes in StorageCluster/store
ObjectGateway/objects in StorageCluster/store
StorageCluster/store
unknown ObjectUser/user
`)
	change(records, "StorageCluster/store", func(r *Record) { r.Commit = "lost" })
	compare(t, forget("ObjectUser/user"), "ObjectUser/user") // it was named, so nobody has to know more
}

// The loss of one cluster takes nothing that stands elsewhere. In this example, two physical clusters each run the virtual
// machines of another one, and the Git server is an add-on of one of these.
//
// Proves: DESTROY-81, DESTROY-86
func TestTheLossOfOneClusterOfAnExample(t *testing.T) {
	files := os.DirFS("../../examples/cloud-platform")
	set, err := definition.Load(bootwright.Files, files)
	if err != nil {
		t.Fatal(err)
	}
	m, err := input.Load(files, set, Order)
	if err != nil {
		t.Fatal(err)
	}
	records, old := built(t, m)
	delete(records, "KubernetesCluster/other")
	git := m.Targets(m.Object("AddonBinding", m.Objects("GitServer")[0].Text("spec.addonBindingRef")))[0]
	clusters := m.Objects("KubernetesCluster")
	if len(clusters) != 4 || len(records) != 127 {
		t.Fatalf("the example has %d clusters and %d units now", len(clusters), len(records))
	}
	for _, lost := range clusters {
		stood := map[string]bool{}
		for _, cluster := range clusters {
			members := Members(m, cluster)
			if cluster != lost && Host(m, members[0]) != lost {
				continue
			}
			for _, member := range members {
				stood[member.ID()] = true
			}
			for id := range records {
				if id == cluster.ID() || strings.HasSuffix(id, " on "+cluster.ID()) ||
					cluster == git && (strings.HasPrefix(id, "GitServer/") || strings.HasPrefix(id, "GitRepository/")) {
					stood[id] = true
				}
			}
		}
		var machines []string // the operator names no more than these
		for _, member := range Members(m, lost) {
			machines = append(machines, member.ID())
		}
		forgotten, unknown := Forget(records, machines, old)
		if unknown != nil {
			t.Error(unknown)
		}
		// Before `destroy`, a person takes the cluster out of its group (DESTROY-90).
		apart := maps.Clone(records)
		maps.DeleteFunc(apart, func(id string, _ Record) bool { return strings.Contains(id, " on ClusterGroup/") })
		for how, gone := range map[string][]*Removal{"destroy": removed(t, apart, old, machines...), "forget": forgotten} {
			t.Logf("%s of %s takes %d units", how, lost.Name, len(gone))
			goes := map[string]bool{}
			for _, g := range gone {
				if goes[g.ID] = true; !stood[g.ID] {
					t.Errorf("%s of %s also takes %s", how, lost.Name, g.ID)
				}
			}
			for id := range stood {
				if !goes[id] {
					t.Errorf("%s of %s leaves %s", how, lost.Name, id)
				}
			}
		}
	}
}

func TestHost(t *testing.T) {
	m := platform(t)
	for name, want := range map[string]string{"west-01": "KubernetesCluster/hub", "tools-01": "KubernetesCluster/hub", "store-01": "", "controller": ""} {
		got := ""
		if host := Host(m, m.Object("Machine", name)); host != nil {
			got = host.ID()
		}
		if got != want {
			t.Errorf("%s runs in %q", name, got)
		}
	}
}

func TestFind(t *testing.T) {
	m := platform(t)
	for _, id := range []string{"Machine/store-01", "AddonBinding/probe" + west, engine + hub} {
		if u := Find(m, id); u == nil || u.ID != id || u.Digest == "" {
			t.Errorf("%s: %+v", id, u)
		}
	}
	for _, id := range []string{"", "Machine", "Machine/none", "Secret/login", "KubernetesCluster/other", "AddonBinding/probe", "AddonBinding/probe" + hub,
		"Machine/store-01" + west, "AddonBinding/probe on Nothing/west"} {
		if u := Find(m, id); u != nil {
			t.Errorf("%q is found: %+v", id, u)
		}
	}
}
