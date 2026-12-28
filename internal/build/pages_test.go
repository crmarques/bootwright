package build

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/build/buildtest"
	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// begins gives the secrets their values, and starts a shell with the variables.
func (p *person) begins() {
	p.Helper()
	p.at(-1, 0)
	const generate = "bootwright secret generate --context \"$CONTEXT\" --yes\n" // the world has the values of the operator
	if !strings.Contains(p.secrets, generate) {
		p.Fatal("no generated secrets: ", p.secrets)
	}
	block := p.first
	if p.Value("Secret/login").Parts == nil {
		block += generate + p.first
	}
	if said, ok := p.pastes(block); !ok {
		p.Fatal("the start page: ", said)
	}
}

// walks follows every page. One of so many calls of a program fails, and then the person does what the pages say.
func (p *person) walks(share int) {
	p.Helper()
	p.begins()
	stopped := -1
	for i := 0; i < len(p.blocks); i++ {
		if i > stopped {
			p.lacks(i)
		}
		before := len(p.lines("unreliable/failed"))
		p.at(i, share)
		said, ok := p.pastes(p.blocks[i])
		failed := p.lines("unreliable/failed")[before:]
		stops := slices.ContainsFunc(failed, func(one string) bool { return strings.HasPrefix(one, "stopped: ") })
		if after := p.lines("unreliable/after"); stops && (ok || len(after) > 0) {
			p.Errorf("a block of %s goes on after Ctrl+C with %q: %s\n%s\n%s", p.names[i], after, failed, p.blocks[i], said)
		}
		switch {
		case ok && (len(failed) == 0 || strings.Contains(said, "  not yet: ")):
		case ok:
			p.Errorf("a block of %s does not notice this failure: %s\n%s\n%s", p.names[i], failed, p.blocks[i], said)
		case p.shell == nil && len(failed) > 0: // the person opens another terminal, and begins the page again
			p.begins()
			stopped = max(stopped, i)
			i = slices.Index(p.names, p.names[i]) - 1
		case len(failed) > 0: // the person pastes the block again
			stopped = max(stopped, i)
			i--
		case strings.Contains(said, "The installer was started before") && i < stopped:
			i = stopped - 1
		case strings.Contains(said, "The installer was started before") && p.installs(i)["disk"] == nil: // it never ran
			p.starts(said)
			i--
		case strings.Contains(said, "The installer was started before"): // it ran, so this block is done
		default:
			p.Fatalf("a block of %s failed by itself:\n%s\n%s", p.names[i], p.blocks[i], said)
		}
	}
}

// installs gives the machine that a block starts.
func (p *person) installs(i int) in {
	return p.Thing(regexp.MustCompile(`name="(machine/[^"]+)"`).FindStringSubmatch(p.blocks[i])[1])
}

// starts pastes the line that lets a block go on.
func (p *person) starts(said string) {
	p.Helper()
	line := regexp.MustCompile(`(?m)^  (rm -.*)$`).FindStringSubmatch(said)
	if line == nil {
		p.Fatal("no line to go on: ", said)
	}
	if said, ok := p.pastes(line[1] + "\n"); !ok {
		p.Fatal(line[1], ": ", said)
	}
}

var (
	line  = regexp.MustCompile(`(?m)^(begin|fill)\b((?:.*\\\n)*.*)$`)
	named = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)\}`)
)

// lacks pastes a block while one of its variables, or one of its files, has no value. It names the variable, and does
// nothing.
func (p *person) lacks(i int) {
	p.Helper()
	var names []string
	for _, found := range line.FindAllStringSubmatch(p.blocks[i], -1) {
		words := strings.Fields(strings.NewReplacer("\\", "", "'", "").Replace(found[2]))
		if found[1] == "begin" {
			names = append(names, words...)
			continue
		}
		for _, file := range words[1:] {
			data, err := os.ReadFile(filepath.Join(p.folder, words[0], file))
			p.must(err)
			for _, one := range named.FindAllStringSubmatch(string(data), -1) {
				if one[1] != "WORK" { // the values of the pages are there, so `begin` names one of these
					names = append(names, one[1])
				}
			}
		}
	}
	slices.Sort(names)
	if names = slices.Compact(names); len(names) == 0 {
		return
	}
	if !wide {
		names = names[i%len(names):][:1]
	}
	for _, name := range names {
		p.at(i, 0)
		kept, err := filepath.Glob(p.path("home/.local/state/runbook/*/values", name))
		p.must(err)
		for _, path := range kept {
			p.must(os.Rename(path, path+".away"))
		}
		secret := strings.TrimSuffix(name, "_FILE")
		said, ok := p.pastes(fmt.Sprintf("(\nif [ -n \"${runbook_secret[%[2]s]-}\" ]; then runbook_secret[%[2]s]=false; rm -f -- \"$PRIVATE/%[2]s\"; else %[1]s=; fi\n%[3]s)\n",
			name, secret, p.blocks[i]))
		if ok || !regexp.MustCompile(`These variables have no value:( \w+)* `+name+`[ .]`).MatchString(said) {
			p.Errorf("a block of %s goes on without %s:\n%s\n%s", p.names[i], name, p.blocks[i], said)
		}
		for _, call := range p.lines("unreliable/now") {
			if !strings.HasPrefix(call, "bootwright secret reveal ") {
				p.Errorf("a block of %s calls this without %s: %s", p.names[i], name, call)
			}
		}
		for _, path := range kept {
			p.must(os.Rename(path+".away", path))
		}
	}
}

// plainly gives a state without what a runbook does in another way: the login that `apply` only needs for a while, the
// empty answer of a comparison, and how a file in Git is written (its meaning is the same).
func plainly(state []string) []string {
	var all []string
	for _, line := range state {
		if strings.HasPrefix(line, "keyring GitServer/forge/temporaryCredentials") {
			continue
		}
		line = strings.NewReplacer(`"GitServer/forge/temporaryCredentials",`, "", `"outputs":{"differences":[]},`, "").Replace(line)
		if name, text, _ := strings.Cut(line, ": "); strings.HasPrefix(line, "git ") {
			var content any
			if yaml.Unmarshal([]byte(strings.ReplaceAll(text, "\\n", "\n")), &content) == nil {
				data, _ := json.Marshal(content)
				line = name + ": " + string(data)
			}
		}
		all = append(all, line)
	}
	seen := map[string]string{} // the numbers without those that are left out
	return strings.Split(regexp.MustCompile(`#[0-9]+`).ReplaceAllStringFunc(strings.Join(all, "\n"), func(one string) string {
		if seen[one] == "" {
			seen[one] = fmt.Sprintf("#%d", len(seen)+1)
		}
		return seen[one]
	}), "\n")
}

// The pages build the same as `apply`, although one of so many calls fails, and although the terminal goes. Then Bootwright
// takes it over: it finds nothing to do, and can remove it.
//
// Proves: RUNBOOK-3, RUNBOOK-5, RUNBOOK-7, RUNBOOK-12, RUNBOOK-14, RUNBOOK-29, RUNBOOK-38, RUNBOOK-40, RUNBOOK-41,
// RUNBOOK-43, RUNBOOK-45, CONTEXT-21, SECRETS-117
func TestByHandIsLikeApply(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	p := w.follows()
	share := 16
	if wide {
		share = 1
	}
	p.walks(share)
	if records, err := w.Store().Records(); err != nil || len(records) > 0 {
		t.Fatal("the pages made records: ", records, err)
	}
	p.erases()
	p.at(-1, 0)
	media, err := filepath.Glob(w.path("home/.local/state/runbook/*/media"))
	if err != nil || len(media) != 1 {
		t.Fatal(media, err)
	}
	w.must(os.WriteFile(media[0]+"/left", []byte("the person did not see the block that removes it"), 0o600)) // see hides
	if said, ok := p.pastes(p.last); !ok {
		t.Fatal("the last step: ", said)
	}
	if left, _ := filepath.Glob(filepath.Dir(media[0]) + "/*"); len(left) != 1 || filepath.Base(left[0]) != "commit" {
		t.Errorf("the last step leaves %v", left)
	}
	if broken := w.lines("broken"); len(broken) > 0 {
		t.Fatal(broken)
	}
	failed := strings.Join(w.lines("unreliable/failed"), "\n")
	t.Log(len(w.lines("unreliable/calls")), "calls, and these failed:", failed)
	for _, way := range []string{"before", "after", "gone", "stopped"} {
		if !strings.Contains("\n"+failed, "\n"+way+": ") {
			t.Errorf("no call failed in the way %q", way)
		}
	}
	p.hides()

	undisturbed(t)
	w.same(plainly(w.state()), plainly(reference.built))
	w.arrived()
	for _, one := range w.run(t.Context(), "plan").Outcomes {
		if !one.Done {
			t.Errorf("`plan` would do something for %s: %s", one.Unit, one.Log)
		}
	}
	w.fresh("requests")
	if r := w.run(t.Context(), "apply"); r.failures() != "" || len(w.lines("requests")) > 0 {
		t.Errorf("`apply` finds something to do: %s %v", r.failures(), w.lines("requests"))
	}
	if r := w.run(t.Context(), "destroy"); r.failures() != "" {
		t.Error(r.failures())
	}
	w.same(plainly(w.state()), plainly(reference.gone))

	// The same runbook builds the platform again, after the person removed what it had kept.
	said, ok := p.pastes(p.first)
	if ok || !strings.Contains(said, "Bootwright has recorded what these pages built.") {
		t.Fatal("after the last step: ", said)
	}
	if said, ok := p.pastes(p.blocks[0]); ok || !strings.Contains(said, "STOP. Bootwright has recorded") {
		t.Error("a block goes on after the last step: ", said)
	}
	p.starts(said)
	p.walks(0)
	p.at(-1, 0)
	if said, ok := p.pastes(p.last); !ok {
		t.Fatal("the last step of the second time: ", said)
	}
	w.same(plainly(w.state()), plainly(reference.built))
}

// installing has the blocks that lead to an installer. After the last one of a page, its machines have their system.
const installing = `
08-KubernetesCluster-hub.md: 1. Make a private folder for the install files
08-KubernetesCluster-hub.md: 2. Make the install media
08-KubernetesCluster-hub.md: 3. Put the files on the artifact server
08-KubernetesCluster-hub.md: 4. Put the medium into the machine (hub-01)
08-KubernetesCluster-hub.md: 5. Start the machine from the medium (hub-01)
09-Machine-store-01.md: 2. Make a private folder for the install files
09-Machine-store-01.md: 3. Make the install medium
09-Machine-store-01.md: 4. Put the files on the artifact server
09-Machine-store-01.md: 5. Put the medium into the machine
09-Machine-store-01.md: 6. Start the machine from the medium
18-Machine-tools-01.md: 2. Make a private folder for the install files
18-Machine-tools-01.md: 3. Make the install medium
18-Machine-tools-01.md: 4. Put the files on the artifact server
18-Machine-tools-01.md: 5. Put the medium into the machine
18-Machine-tools-01.md: 6. Start the machine from the medium
22-KubernetesCluster-west.md: 1. Make a private folder for the install files
22-KubernetesCluster-west.md: 2. Make the install media
22-KubernetesCluster-west.md: 3. Put the files on the artifact server
22-KubernetesCluster-west.md: 4. Put the medium into the machine (west-01)
22-KubernetesCluster-west.md: 5. Start the machine from the medium (west-01)
22-KubernetesCluster-west.md: 6. Put the medium into the machine (west-02)
22-KubernetesCluster-west.md: 7. Start the machine from the medium (west-02)
`

// erases pastes each block that leads to an installer once more, while the machines are off. None may do anything.
func (p *person) erases() {
	p.Helper()
	p.at(-1, 0)
	power := map[string]any{}
	machines, err := filepath.Glob(p.path(buildtest.File("machine/*")))
	p.must(err)
	for _, path := range machines {
		name := strings.Replace(filepath.Base(path), "_", "/", 1)
		power[name] = p.Thing(name)["power"]
		p.Change(name, in{"power": "off"})
	}
	before, left := p.state(), strings.Split(strings.Trim(installing, "\n"), "\n")
	for i, block := range p.blocks {
		if len(left) == 0 || left[0] != p.names[i]+": "+p.titles[i] {
			continue
		}
		left = left[1:]
		if said, ok := p.pastes(block); ok || !strings.Contains(said, "STOP. The installer was started before") {
			p.Errorf("a block of %s goes on:\n%s\n%s", p.names[i], block, said)
		}
	}
	if p.same(p.state(), before); len(left) > 0 || len(power) < 4 {
		p.Errorf("this block is not there: %q, or a machine: %v", left, power)
	}
	for name, was := range power {
		p.Change(name, in{"power": was})
	}
}

// Without the functions, with a login that may not do everything, or with a runbook for another input, no block goes on.
//
// Proves: RUNBOOK-3, RUNBOOK-14, CLUSTERS-29
func TestABlockInTheWrongPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	p := w.follows()
	before := w.state()
	for i, block := range append(slices.Clone(p.blocks), p.last) {
		if said, ok := p.pastes(block); ok || p.shell == nil || !strings.Contains(said, "begin: command not found") {
			t.Fatalf("block %d without the functions:\n%s\n%s", i, block, said)
		}
	}
	if calls := w.lines("unreliable/calls"); len(calls) > 0 {
		t.Error("without the functions, the blocks call ", calls)
	}
	w.same(w.state(), before)

	first, folder := p.first, p.folder
	p.begins()
	if said, ok := p.pastes(p.blocks[0]); !ok {
		t.Fatal(said)
	}
	rights := func() (pages []string) { // that ask what a login may do. Bootwright makes the logins of the other clusters itself.
		for i, block := range p.blocks {
			if strings.Contains(block, "/selfsubjectaccessreviews") {
				pages, before = append(pages, p.names[i]), []string{block}
			}
		}
		return pages
	}
	if pages := rights(); !slices.Equal(pages, []string{"02-KubernetesCluster-other.md"}) {
		t.Fatal("the rights of a login are checked on ", pages)
	}
	w.APIs["other"].Limited = true
	if said, ok := p.pastes(before[0]); ok || !strings.Contains(said, "STOP. This login does not have the rights of an administrator.") {
		t.Error("a login without the rights of an administrator: ", said)
	}
	w.APIs["other"].Limited = false
	if said, ok := p.pastes(before[0]); !ok {
		t.Error("the login of an administrator: ", said)
	}
	p.leaves()
	was := buildtest.Git(w, w.path("input"), "rev-parse", "HEAD")
	w.input(edit{"addons/greeting/addon.yaml", "default: hello", "default: goodbye"},
		edit{"input-files/addons/elsewhere.yaml", "", ""}, edit{"input-files/machines/cloud.yaml", "hostClusterRef: hub\n\n    requires:\n      - volumes", "hostClusterRef: other"})
	p.reads("another")
	if pages := rights(); len(pages) > 0 || !slices.Contains(p.names, "02-KubernetesCluster-other.md") {
		t.Errorf("only machines run in this cluster, and its login needs all rights on %q of %q", pages, slices.Compact(slices.Clone(p.names)))
	}
	before = w.state()
	said, ok := p.pastes(p.first)
	for _, text := range []string{was, buildtest.Git(w, w.path("input"), "rev-parse", "HEAD"), "Go on with the first one, up to its last step.", "NOT READY."} {
		if ok || !strings.Contains(said, text) {
			t.Errorf("no %q for a runbook of another commit: %s", text, said)
		}
	}
	for _, block := range []string{p.blocks[0], p.last} {
		if said, ok := p.pastes(block); ok || !strings.Contains(said, "STOP. You began to build with the runbook for the commit "+was) {
			t.Error("a block of another commit goes on: ", said)
		}
	}
	w.same(w.state(), before)
	p.leaves()
	p.folder = folder
	if said, ok := p.pastes(p.first); ok || !strings.Contains(said, "The start block does not come from the README.md in "+folder+".") {
		t.Error("the start block of another runbook takes the files of this folder: ", said)
	}
	if said, ok := p.pastes(first); !ok {
		t.Error("the person cannot go on with the first runbook: ", said)
	}

	// The context of this runbook was deleted, and made again with the same name.
	start, err := os.ReadFile(folder + "/README.md")
	w.must(err)
	id := w.Store().ID
	gone := func(text string) string { return strings.ReplaceAll(text, id, strings.Repeat("0", len(id))) }
	w.must(os.WriteFile(folder+"/README.md", []byte(gone(string(start))), 0o644))
	if said, ok := p.pastes(gone(first)); ok || !strings.Contains(said, "The context "+w.name+" of this runbook is gone.") || !strings.Contains(said, "NOT READY.") {
		t.Error("the runbook of a deleted context: ", said)
	}
}

// The input names the wrong login for a program and a project that does not exist. Two pages cannot end because of that. A
// size and a file in Git are wrong too, but their pages end. Each time the person corrects what they see, and goes on with a
// new runbook. The last step names the pages that they forgot. They remove by hand what these made, and follow them again.
//
// Proves: RUNBOOK-3, RUNBOOK-46, CONTEXT-21
func TestTheInputIsWrong(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	wrong := []edit{{"input-files/addons/probe.yaml", "login: user-key", "login: hardware"}, {"input-files/git/shared.yaml", "teams/shared", "teams/nowhere"},
		{"input-files/storage/volumes.yaml", "size: 2", "size: 3"}, {"gitops-repos/base/operator/namespace.yaml", "name: operator", "name: operators"}}
	w.input(wrong...)
	p, finished := w.follows(), map[string]bool{}
	name := func(i int) string { _, name, _ := strings.Cut(p.names[i], "-"); return name }
	follow := func(stopped, reason string) { // each page that is not finished, up to a block that stops
		t.Helper()
		for i, block := range p.blocks {
			if finished[name(i)] {
				continue
			}
			if said, ok := p.pastes(block); !ok {
				if name(i) != stopped || !strings.Contains(said, reason) {
					t.Fatalf("a block of %s, in place of one of %q: %s", name(i), stopped, said)
				}
				return
			}
			finished[name(i)] = i+1 == len(p.blocks) || name(i+1) != name(i)
		}
		if stopped != "" {
			t.Fatal("nothing stops with ", reason)
		}
	}
	correct := func(folder string, edits ...edit) {
		t.Helper()
		w.input(edits...)
		start, err := os.ReadFile(p.folder + "/README.md")
		w.must(err)
		if said, ok := p.pastes(regexp.MustCompile("`(bootwright runbook .*)`").FindStringSubmatch(string(start))[1] + "\n"); !ok {
			t.Fatal("no new runbook: ", said)
		}
		p.leaves()
		p.reads(folder)
		said, ok := p.pastes(p.first)
		line := regexp.MustCompile(`(?m)^  (echo .*)$`).FindStringSubmatch(said)
		if ok || line == nil {
			t.Fatal("no line keeps the finished pages: ", said)
		}
		if said, ok := p.pastes(line[1] + "\n"); !ok {
			t.Fatal(line[1], ": ", said)
		}
		p.begins()
	}
	p.begins()
	follow("AddonBinding-probe@west.md", "STOP. This is another login.")
	if w.APIs["west"].Get(kube.Ref{APIVersion: "v1", Kind: "Secret", Namespace: "probe", Name: "login"}) == nil {
		t.Fatal("this page made nothing before")
	}
	correct("second", wrong[1:]...)
	follow("GitRepository-shared.md", "teams/nowhere")
	correct("third")
	follow("", "")

	said, ok := p.pastes(p.last)
	var forgotten []string
	for _, found := range regexp.MustCompile(`(\S+/\S+(?: on \S+)?): Its page was begun with `).FindAllStringSubmatch(said, -1) {
		forgotten = append(forgotten, found[1])
	}
	slices.Sort(forgotten)
	if records, err := w.Store().Records(); err != nil || ok || len(records) > 0 ||
		!slices.Equal(forgotten, []string{"AddonBinding/content on KubernetesCluster/hub", "GitRepository/base", "StoragePool/volumes"}) ||
		!strings.Contains(said, "StoragePool/volumes spec.replicated.size: it was `3` and is `2`") {
		t.Fatalf("the last step does not name what is built from the wrong input: %q, %d records, %v\n%s", forgotten, len(records), err, said)
	}
	w.must(os.Remove(w.path(buildtest.File("object/store/StoragePool/volumes"))))
	buildtest.Git(w, w.path("git/platform/base.git"), "update-ref", "-d", "refs/heads/main")
	w.APIs["hub"].Remove(kube.Ref{APIVersion: "v1", Kind: "Namespace", Name: "operators"})
	for _, unit := range forgotten {
		finished[strings.NewReplacer("/", "-", " on KubernetesCluster/", "@").Replace(unit)+".md"] = false
	}
	follow("", "")
	if said, ok := p.pastes(p.last); !ok {
		t.Fatal("the last step: ", said)
	}

	undisturbed(t)
	w.same(plainly(w.state()), plainly(reference.built))
	w.arrived()
	w.fresh("requests")
	if r := w.run(t.Context(), "apply"); r.failures() != "" || len(w.lines("requests")) > 0 {
		t.Errorf("`apply` finds something to do: %s %v", r.failures(), w.lines("requests"))
	}
}

// until pastes the blocks of some pages from a number on, and gives that of the one with this title.
func (p *person) until(i int, title string, pages ...string) int {
	p.Helper()
	for ; i < len(p.blocks); i++ {
		if !slices.Contains(pages, p.names[i]) {
			continue
		}
		if strings.HasSuffix(p.titles[i], ". "+title) {
			return i
		}
		if said, ok := p.pastes(p.blocks[i]); !ok {
			p.Fatalf("a block of %s: %s", p.names[i], said)
		}
	}
	p.Fatal("no block: ", title)
	return 0
}

// A block can lose its first line on its way to the terminal. And after somebody wrote the pages, another context can get a
// machine, or the operator can store a secret. None of this may do harm.
//
// Proves: RUNBOOK-14, RUNBOOK-43, RUNBOOK-45, SAFETY-12, SECRETS-114
func TestWhatThePagesDoNotExpect(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	p := w.follows()
	p.begins()
	pages := []string{"03-Machine-controller.md", "07-ArtifactServer-media.md", "09-Machine-store-01.md", "12-StorageCluster-store.md", "16-ObjectUser-user.md"}

	// `publish` removes what is below a path. Without the bracket, this path would be empty.
	i := p.until(0, "Put the files on the artifact server", pages...)
	if said, ok := p.pastes(p.blocks[i]); !ok {
		t.Fatal(said)
	}
	for _, block := range []string{p.blocks[i], p.last} {
		p.at(i, 0)
		before := w.state()
		_, rest, _ := strings.Cut(block, "\n")
		said, ok := p.pastes(rest)
		if calls := w.lines("unreliable/now"); ok || p.shell != nil || len(calls) > 0 || !strings.Contains(said, "NOT OK. The bracket in the first line of the block is missing.") {
			t.Errorf("without its first line, a block calls %q: %s\n%s", calls, block, said)
		}
		w.same(w.state(), before)
		p.begins()
	}

	i = p.until(i, "Start the machine from the medium", pages...)
	another, err := w.store().Init(t.Context(), "another", w.path("input"))
	w.must(err)
	writer, err := another.Lock("test")
	w.must(err)
	defer writer.Unlock()
	of := store.Source{Commit: buildtest.Git(w, w.path("input"), "rev-parse", "HEAD"), Digest: "x"}
	w.must(writer.Put(store.Record{Unit: "Machine/theirs", State: store.Done, Owner: another.ID + "/Machine/theirs", Built: of, Known: of,
		Outputs: in{"macAddresses": []any{"02:00:00:00:01:01"}}}))
	said, ok := p.pastes(p.blocks[i])
	if ok || !strings.Contains(said, "safety.duplicate") || w.Thing("machine/host-store-01")["power"] != "off" {
		t.Errorf("a machine of another context is started: %s", said)
	}
	w.must(writer.Drop("Machine/theirs"))

	// The installer fails. The person turns the machine off, and begins its page again.
	i = p.until(i, "Wait for the end of the install", pages...)
	p.Change("machine/host-store-01", in{"power": "on", "disk": nil})
	i = p.until(slices.Index(p.names, p.names[i]), "Make a private folder for the install files", pages...)
	if said, ok = p.pastes(p.blocks[i]); ok || !strings.Contains(said, "turn the machine off, paste the next line, and then this block again.") {
		t.Error("nothing says how to go on after a failed installer: ", said)
	}
	p.Change("machine/host-store-01", in{"power": "off"})
	p.starts(said)
	i = p.until(i, "Create it in the storage cluster", pages...)
	if w.Thing("machine/host-store-01")["disk"] == nil {
		t.Error("the installer did not run again")
	}
	name := keyring.Name("user-key")
	w.Set(map[string]map[string]string{"user-key": {"username": "mine", "password": "of-the-operator"}})
	said, ok = p.pastes(p.blocks[i])
	if ok || !strings.Contains(said, "STOP. The secret "+name+" could not be saved.") || !strings.Contains(said, "another one is there already (from: operator)") {
		t.Error("a page wants the place of a value of the operator: ", said)
	}
	if v := w.Value(name); v.From != keyring.Operator || string(v.Parts["password"]) != "of-the-operator" {
		t.Error("a page replaced the value of the operator by one from ", v.From)
	}
	// The person gives the unit its place back.
	w.Ring(func(ring keyring.Ring) error { delete(ring, name); return nil })
	if said, ok = p.pastes(p.blocks[i]); !ok || w.Value(name).From != "ObjectUser/user" {
		t.Errorf("the value is from %q: %s", w.Value(name).From, said)
	}
}

// hides looks for secrets in the arguments of programs and on the disk, and for files that stay when the shell ends.
func (p *person) hides() {
	p.Helper()
	places := map[string]string{"an argument": strings.Join(p.lines("unreliable/calls"), "\n")}
	p.must(filepath.WalkDir(p.path("home"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		places[path] = string(data)
		if strings.Contains(path, "/media/") {
			p.Errorf("%s stays after the last step", path)
		}
		return err
	}))
	ring, err := p.Store().Keyring()
	p.must(err)
	for name, value := range ring {
		for part, text := range value.Parts {
			if part == "username" || strings.HasSuffix(part, ".crt") || part == "ssh-publickey" {
				continue // everybody may see it
			}
			longest := ""
			for line := range strings.Lines(string(text)) {
				if line = strings.TrimSpace(line); len(line) > len(longest) {
					longest = line
				}
			}
			for place, said := range places {
				if strings.Contains(said, longest) {
					p.Errorf("the part %s of %s is in %s", part, name, place)
				}
			}
		}
	}
	said, _ := p.pastes("echo \"its folder is $PRIVATE.\"\n")
	folder := regexp.MustCompile(`(?m)^its folder is (/.*)\.$`).FindStringSubmatch(said)
	if folder == nil {
		p.Fatal(said)
	}
	_, err = os.Stat(folder[1])
	p.must(err)
	_, err = p.terminal.WriteString("exit\n")
	p.must(err)
	<-p.over
	if _, err := os.Stat(folder[1]); !os.IsNotExist(err) {
		p.Error("the private files stay when the shell ends:", err)
	}
	p.leaves()
}

// Two inputs that differ in each value give the same pages. Only the values in the first block of the start page differ.
//
// Proves: RUNBOOK-4, RUNBOOK-37, RUNBOOK-38
func TestOtherValuesGiveTheSamePages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	one := w.pages()
	w.must(os.CopyFS(w.path("input/gitops-repos/base/other"), os.DirFS("testdata/platform/gitops-repos/base/operator")))
	w.input(
		edit{"addons/greeting/addon.yaml", "default: hello", "default: \"it's ${HOME}, \\\"9\\\"\""},
		edit{"input-files/addons/content.yaml", "path: operator", "path: other"},
		edit{"input-files/clusters/west.yaml", "labels: small", "labels: \"9\""},
		edit{"input-files/git/base.yaml", "project: platform/base", "project: teams/content\n  branch: trunk"},
		edit{"input-files/git/engines.yaml", "project: platform/engines", "project: teams/engines\n  branch: trunk"},
		edit{"input-files/git/shared.yaml", "project: teams/shared", "project: others/shared\n  branch: trunk"},
		edit{"input-files/git/forge.yaml", "https://127.0.0.1:PORT", "https://git.example.test"},
		edit{"input-files/git/forge.yaml", "namespace: platform", "namespace: teams"},
		edit{"input-files/git/outside.yaml", "https://localhost:PORT", "https://outside.example.test/git"},
		edit{"input-files/machines/controller.yaml", "127.0.0.1", "192.0.2.9"},
		edit{"input-files/machines/host-hub-01.yaml", "02:00:00:00:02:01", "02:00:00:00:12:01"},
		edit{"input-files/machines/host-store-01.yaml", "02:00:00:00:01:01", "02:00:00:00:11:01"},
		edit{"input-files/machines/store-01.yaml", "DISK-STORE-01", `"0123"`},
		edit{"input-files/machines/store-01.yaml", "480103981056", "960197124096"},
		edit{"input-files/machines/store-01.yaml", "192.0.2.31", "192.0.2.61"},
		edit{"input-files/machines/tools-01.yaml", "192.0.2.41", "192.0.2.62"},
		edit{"input-files/machines/west-01.yaml", "02:00:00:00:03:01", "02:00:00:00:13:01"},
		edit{"input-files/machines/west-02.yaml", "02:00:00:00:03:02", "02:00:00:00:13:02"},
		edit{"input-files/secrets.yaml", "- 127.0.0.1", "- 192.0.2.9"},
		edit{"input-files/services/media.yaml", "port: PORT", "port: 9"},
		edit{"input-files/storage/store.yaml", `release: "1"`, "release: two words"},
	)
	other := w.pages()
	const start = "README.md"
	about := map[string][2][]string{}
	for i, files := range []map[string][]byte{one, other} {
		text := string(files[start])
		block := shellBlock.FindStringSubmatchIndex(text)
		for _, line := range strings.Split(text[block[2]:block[3]], "\n") {
			words := strings.Fields(line)
			if len(words) < 3 || words[0] != "value" && words[0] != "context" && words[0] != "machine" || slices.Contains(words, "local") {
				about["the rest"] = both(about["the rest"], i, line)
				continue
			}
			comment := strings.LastIndex(line, "  # ")
			if comment < 0 {
				comment = len(line)
			}
			name := words[0] + " " + words[1] + line[comment:]
			about[name] = both(about[name], i, line)
		}
		files[start] = []byte(text[:block[2]] + text[block[3]:])
	}
	for name, lines := range about {
		same := slices.Equal(lines[0], lines[1])
		if name == "the rest" && !same || len(lines[0]) != len(lines[1]) {
			t.Errorf("the start block has other lines: %s: %q and %q", name, lines[0], lines[1])
		}
		if same && name != "the rest" && !strings.Contains(name, " REPOSITORY ") && !strings.Contains(name, " SERVICES ") {
			t.Errorf("this test should also change %s", lines[0])
		}
	}
	for name := range one {
		if string(one[name]) != string(other[name]) {
			t.Errorf("%s is another one:\n%s\n---\n%s", name, one[name], other[name])
		}
		delete(other, name)
	}
	if len(other) > 0 {
		t.Error("too many files: ", slices.Sorted(maps.Keys(other)))
	}
}

func both(lines [2][]string, i int, line string) [2][]string {
	lines[i] = append(lines[i], line)
	return lines
}

// A runbook with a gap, or with a secret in the wrong place, never exists.
//
// Proves: RUNBOOK-6, RUNBOOK-12
func TestAFaultOfAModuleRefusesTheRunbook(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	without := func(file, old, new string) string {
		t.Helper()
		said := ""
		w.withBuilder("runbook", func(b *Builder) {
			changed := w.path("changed")
			w.must(os.RemoveAll(changed))
			w.must(os.CopyFS(changed, os.DirFS(b.Calls.Files)))
			data, err := os.ReadFile(filepath.Join(changed, file))
			w.must(err)
			if strings.Count(string(data), old) != 1 {
				t.Fatalf("%s has %q %d times", file, old, strings.Count(string(data), old))
			}
			w.must(os.Chmod(filepath.Join(changed, file), 0o600))
			w.must(os.WriteFile(filepath.Join(changed, file), []byte(strings.Replace(string(data), old, new, 1)), 0o600))
			b.Calls.Files = changed
			in, err := present(w.Context(), b)
			w.must(err)
			files, err := MakeRunbook(w.Context(), b, in.commit, in.files, in.model)
			if err == nil || files != nil {
				t.Fatalf("%s without %q still gives a runbook", file, old)
			}
			said = err.Error()
		})
		return said
	}
	said := without("extensions/demo/StorageObject/main.py", "def runbook(", "def other(")
	for _, unit := range []string{"StoragePool/volumes", "ObjectGateway/objects", "ObjectUser/user"} {
		if !strings.Contains(said, unit+": ") {
			t.Errorf("no %s in %s", unit, said)
		}
	}
	if strings.Count(said, "runbook.unsupported") != 3 {
		t.Error(said)
	}
	const block = "extensions/demo/lib/byhand.py"
	said = without(block, "def git(call):\n", `def git(call):
    if call.inputs["operation"] == "project":
        return {"outputs": {"url": "https://git.example.test/x.git"}, "instructions": []}
`)
	if !strings.Contains(said, "GitRepository/base: ") || !strings.Contains(said, "the output `readCredentials` is missing") {
		t.Error("without the login of the engines: ", said)
	}
	said = without(block, `makes=[page.variable("STARTED", "started")]`, `makes=[page.variable("STARTED")]`)
	if !strings.Contains(said, "Machine/store-01: ") || !strings.Contains(said, "no block makes the variable of the output `started`") {
		t.Error("without the time of the start: ", said)
	}
	for new, want := range map[string]string{
		`democtl get "$(cat "%(login)s")"` + "\n":              "gives the secret `USER_PASSWORD` to a program as an argument",
		`democtl get "$USER_PASSWORD"` + "\n":                  "has the secret `USER_PASSWORD` in its commands",
		`democtl get "$OTHER_PASSWORD"` + "\n":                 "uses the unknown variable `OTHER_PASSWORD`",
		`PROBE_WEST_CHECK_TOKEN=x` + "\n" + `democtl` + "\t\n": "has a tab",
	} {
		said := without(block, "make \"%(name)s\" \"$FILES/probe.json\"\n", new)
		if !strings.Contains(said, want) || !strings.Contains(said, "AddonBinding/probe on KubernetesCluster/west") {
			t.Errorf("want %q: %s", want, said)
		}
	}
}
