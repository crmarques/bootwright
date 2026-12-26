package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Proves: CONTEXT-21, SECRETS-117, OUTPUT-12, RUNBOOK-4, SAFETY-12
func TestContextTake(t *testing.T) {
	p := newPlatform(t)
	p.start()
	p.values()
	commit := (&bench{t: t, repo: p.repo}).git("rev-parse", "HEAD")
	p.want("apply --confirm demo", 0)

	// The pages would install its machine anew.
	runbook := func(context, code, reason string) {
		t.Helper()
		p.want("runbook --context "+context+" --to "+p.world+"/runbook", 2, code, reason)
		if _, err := os.Stat(p.world + "/runbook"); err == nil {
			t.Error("a runbook for a machine that is there")
		}
	}
	runbook("demo", "runbook.recorded", "Machine/store-01: this context has recorded this machine, so it is there already")

	// What stands without a record is as after a runbook: with the mark of this context, and with what the pages kept.
	records, err := p.context().Records()
	ok(t, err)
	ring, err := p.context().Keyring()
	ok(t, err)
	kept, names := map[string]any{}, []string{}
	for unit, r := range records {
		kept[unit], names = map[string]any{"commit": commit, "outputs": r.Outputs}, append(names, unit)
	}
	file := func(name, commit string) string {
		data, err := json.Marshal(map[string]any{"commit": commit, "units": kept})
		ok(t, err)
		path := filepath.Join(p.world, name)
		write(t, path, string(data), 0o600)
		return path
	}
	good, other := file("take.json", commit), file("other.json", strings.Repeat("0", 40))
	write(t, p.world+"/empty.json", "{}", 0o600)
	write(t, p.repo+"/README.md", "Of no input file.\n", 0o644)
	(&bench{t: t, repo: p.repo}).commit()
	p.want("forget --confirm demo --name "+strings.Join(names, ","), 0)
	for name, value := range ring {
		if value.From == keyring.Operator || value.From == keyring.Generated {
			continue
		}
		line := "secret set --yes --from-runbook --name " + name
		for part, text := range value.Parts {
			from := filepath.Join(p.world, "part-"+part)
			write(t, from, string(text), 0o600)
			line += " --part " + part + " --from-file " + from
		}
		p.want(line, 0)
		if now, err := p.context().Keyring(); err != nil || now[name].From != value.From {
			t.Errorf("%s belongs to %q, not to %q: %v", name, now[name].From, value.From, err)
		}
	}

	p.want("context take --yes --from "+p.world+"/nothing.json", 2, "nothing.json cannot be used")
	p.want("context take --yes --from "+p.world+"/empty.json", 2, "context.take")
	p.want("context take --yes --from "+other, 2, "context.take", commit)
	p.want("context take --from "+good, 2, "Units without a record: 7.", "changes nothing on the platform", "safety.no-consent")
	if left, err := p.context().Records(); err != nil || len(left) > 0 {
		t.Fatal("a refusal left a record:", err, left)
	}
	effects := p.effects()
	p.save("disturb", []any{map[string]any{"unit": "StoragePool/volumes", "operation": "read", "answer": "absent"}})
	p.want("context take --yes --from "+good, 1, "StoragePool/volumes", "failed", "Next: Run the same command again")
	p.want("status", 0, "StoragePool/volumes   new")
	p.save("disturb", []any{})
	p.want("context take --yes --from "+good, 0, "StoragePool/volumes", "done", "Next: Run `bootwright status`.")
	p.want("context take --yes --from "+good, 0, "Units without a record: 0.", "Every unit has a record already.")
	if p.effects() != effects {
		t.Error("the look at the platform had an effect:", strings.TrimPrefix(p.effects(), effects))
	}
	p.want("apply", 0, "Every unit is done already.")
	p.want("status", 0, "(applied)", "Units: 7 done, 0 not done.")

	// The pages of another context would install a machine of this one again.
	p.want("context init --yes --name other --repository "+p.repo, 0)
	runbook("other", "safety.duplicate", "the context `demo` has recorded this machine as Machine/store-01")
}

// A page stores only what a unit of the input gives, and never in place of a value that somebody else gave.
//
// Proves: RUNBOOK-4, RUNBOOK-45, SECRETS-114, SECRETS-117
func TestAPageStoresWhatItsUnitGives(t *testing.T) {
	b := newBench(t)
	c := b.context()
	file := func(name, text string) string {
		path := filepath.Join(b.root, name)
		write(t, path, text, 0o600)
		return path
	}
	const login = "KubernetesCluster/hub/kubeconfig"
	from := " --from-file " + file("kubeconfig", "made-up: true\n")
	b.want("secret set --yes --name "+login+from, 2, "input.unknown-reference", "no unit gave a value with this name")
	b.want("secret set --yes --from-runbook --name KubernetesCluster/hubb/kubeconfig"+from, 2, "input.unknown-reference", "did you mean "+login+"?")
	b.want("secret set --yes --from-runbook --name forge-token"+from, 2, "input.unknown-reference", "no unit of the input gives a value with the name forge-token")
	b.want("secret set --yes --from-runbook --name "+login+from, 0, login)
	if out := b.want("secret reveal --name "+login, 0); out != "made-up: true\n" {
		t.Errorf("%q", out)
	}
	b.want("secret reveal --name KubernetesCluster/west/kubeconfig", 2, "cli.unknown")

	const key, mine, unit = "Secret/user-key", "hunter2-of-the-operator", "/input-files/storage/user.yaml"
	ring, err := c.Keyring()
	ok(t, err)
	if ring[login].From != "KubernetesCluster/hub" || ring[key].Parts != nil {
		t.Fatalf("%s is from %s, or this input has no value for %s", login, ring[login].From, key)
	}
	parts := func(password string) string {
		return " --part username --from-file " + file("user", "user") + " --part password --from-file " + file("password", password)
	}
	declared, err := os.ReadFile(b.repo + unit)
	ok(t, errors.Join(err, os.Remove(b.repo+unit))) // the operator stored it when no unit gave it
	b.want("secret set --yes --name "+key+parts(mine), 0)
	write(t, b.repo+unit, string(declared), 0o644)
	folder := filepath.Join(b.root, "runbook")
	b.want("runbook --to "+folder, 2, "secrets.value-invalid", "it gives the value `"+key+"`, but the keyring has one already (from: operator)",
		"next: Declare another Secret in the input, and name that one in ObjectUser/user.")
	b.want("secret set --yes --from-runbook --name "+key+parts("of-a-page"), 2, "secrets.value-invalid", "gives this value, but another one is there already (from: operator)",
		"next: When that one is right, go on with the next block. Else store the right one with `bootwright secret set --name "+key+"`")
	stays := func(password string) {
		t.Helper()
		b.want("secret set --yes --from-runbook --name "+key+parts(password), 0)
		if ring, err := c.Keyring(); err != nil || ring[key].From != keyring.Operator || string(ring[key].Parts["password"]) != password {
			t.Errorf("the value of the operator is now one of %s: %v", ring[key].From, err)
		}
	}
	stays(mine)
	b.want("secret set --yes --name "+key+parts("of-a-page"), 0) // the way that the message names
	stays("of-a-page")
	if _, err := os.Stat(folder); err == nil {
		t.Error("a runbook that wants the place of a value of the operator")
	}
}

// Until a unit is built, `apply` would refuse a value of the operator in the place of one that it gives. So `secret set`
// refuses it before. One that the unit can also take from the operator is free.
//
// Proves: SECRETS-114, SECRETS-117
func TestAValueThatAUnitGives(t *testing.T) {
	b := newBench(t)
	b.Files.(fstest.MapFS)["extensions/demo-git/GitServer/implementation.yaml"].Data = []byte("apiVersion: bootwright.io/v1alpha1\nkind: Implementation\n" +
		"metadata:\n  name: GitServer\nspec:\n  produces:\n    - name: writeCredentials\n      type: token\n      into: spec.managementTokenRef\n")
	c := b.context()
	const key, unit = "Secret/user-key", "ObjectUser/user"
	write(t, b.root+"/user", "user", 0o600)
	write(t, b.root+"/password", "of-the-operator", 0o600)
	line := "secret set --yes --name user-key --part username --from-file " + b.root + "/user --part password --from-file " + b.root + "/password"
	b.want("secret list", 0, "given by "+unit, "given by GitServer/forge")
	for _, state := range []string{"", store.Working, store.Failed, store.Done} {
		if state != "" { // `apply` has begun, and the unit gave the value
			w, err := c.Lock("apply")
			ok(t, err)
			ok(t, w.ChangeKeyring(func(ring keyring.Ring) error {
				given := map[string][]byte{"username": []byte("user"), "password": []byte("of-the-unit")}
				return ring.Give(key, keyring.Spec{Type: "usernamePassword"}, unit, given, time.Time{})
			}))
			r := store.Record{Unit: unit, State: state, Built: store.Source{Commit: b.git("rev-parse", "HEAD"), Digest: "x"}, Secrets: []string{key}}
			if state == store.Failed {
				r.Error = &store.Failure{Code: "demo.failed", Message: "The test ends it."}
			}
			ok(t, w.Put(r))
			w.Unlock()
		}
		if state == store.Done {
			b.want(line, 0, "It replaces the present value.")
			continue
		}
		b.want(line, 2, "secrets.value-invalid", key+": "+unit+" gives this value, but it is not built yet", "next: First build "+unit+". After that you can replace the value.")
	}
	if ring, err := c.Keyring(); err != nil || ring[key].From != keyring.Operator || string(ring[key].Parts["password"]) != "of-the-operator" {
		t.Errorf("the keyring has %+v: %v", ring[key], err)
	}
	b.in("a-token\n")
	b.want("secret set --yes --name forge-token", 0)
}
