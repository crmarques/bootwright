package call

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/fail"
)

var unpacked string

func TestMain(m *testing.M) {
	if os.Getenv(childName) != "" {
		child()
	}
	base, err := os.MkdirTemp("", "bootwright-call-")
	if err == nil {
		unpacked, err = Unpack(bootwright.Files, base)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(base)
	os.Exit(code)
}

// place gives a place with a private folder in memory. The test fails when a call leaves something in it.
func place(t *testing.T) *Place {
	t.Helper()
	private, err := os.MkdirTemp("/dev/shm", "bootwright-call-")
	if err != nil {
		t.Skip(err)
	}
	p := &Place{Context: "platform", Files: unpacked, Private: private + "/platform", Large: t.TempDir(), Python: python(), Grace: 2 * time.Second}
	t.Cleanup(func() {
		for _, folder := range []string{p.Private, p.Large} {
			if left, _ := os.ReadDir(folder); len(left) > 0 && !t.Failed() {
				t.Errorf("a call left %v in %s", left, folder)
			}
		}
		os.RemoveAll(private)
	})
	return p
}

// python is the one of the host. The path of the system has none on some build hosts.
func python() string {
	for _, path := range []string{"/usr/bin/python3", "/usr/local/bin/python3"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// module writes a module and gives a call of its operation.
func module(t *testing.T, operation, code string, outputs ...Output) *Call {
	t.Helper()
	folder := t.TempDir()
	if err := os.Mkdir(folder+"/Machine", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(folder+"/Machine/main.py", []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Call{
		Unit: "Machine/store-01", Mark: "0123456789abcdef/Machine/store-01", Operation: Operation{Name: operation, Outputs: outputs},
		Modules: []Module{{Folder: folder, File: "Machine/main.py"}}, Limit: time.Minute,
		Object: map[string]any{"kind": "Machine", "metadata": map[string]any{"name": "store-01"}, "spec": map[string]any{}},
	}
}

func run(t *testing.T, p *Place, c *Call) (*Result, string, error) {
	t.Helper()
	var log bytes.Buffer
	c.Log = &log
	result, err := p.Run(t.Context(), c)
	return result, log.String(), err
}

func failure(t *testing.T, err error, code, words string) *fail.Error {
	t.Helper()
	found, ok := errors.AsType[*fail.Error](err)
	if !ok || found.Code != code || !strings.Contains(found.Message+strings.Join(found.Detail, "\n"), words) {
		t.Fatalf("got the error %v, want %s with %q", err, code, words)
	}
	return found
}

// Proves: CALLS-10, CALLS-12, CALLS-13, CALLS-18.
func TestTheModuleGetsItsRequest(t *testing.T) {
	c := module(t, "create", `
import glob, os, stat, sys
def create(call):
    folder = os.path.dirname(call.private)
    files = {name: open(name).read() for name in glob.glob(folder + "/**", recursive=True) if os.path.isfile(name)}
    modes = {stat.S_IMODE(os.stat(name).st_mode) for name in files}
    return {"seen": {
        "fields": {name: getattr(call, name) for name in ("operation", "unit", "context", "mark", "object", "objects", "tools")},
        "remaining": call.remaining(), "modes": sorted(modes), "umask": os.umask(0), "stdin": sys.stdin.read(), "argv": sys.argv[1:] == [folder],
        "environment": dict(os.environ), "work": [call.work, os.getcwd(), os.listdir(call.work)],
        "login": call.secret("login", "password"), "key": open(call.hosts["b"]["keyFile"]).read(), "hosts": call.hosts,
        "kubeconfig": open(call.inputs["cluster"]["login"]).read(), "list": [open(one).read() for one in call.inputs["all"]],
        "admin": open(call.record["admin"]["password"]).read(), "size": call.record["size"],
        "leaks": [name for name, text in files.items() if "/secrets/" not in name and "fixture-" in text],
    }}
`, Output{Name: "seen"})
	c.Objects = map[string]any{"Network/a": map[string]any{"spec": map[string]any{"mtu": 9000}}}
	c.Inputs = map[string]any{"cluster": map[string]any{"login": secret("fixture-kubeconfig")}, "all": []any{secret("fixture-1"), secret("fixture-2")}}
	c.Record = map[string]any{"admin": map[string]Private{"password": secret("fixture-admin")}, "size": 3}
	c.Secrets = map[string]map[string]Private{"login": {"username": {Value: []byte("ops"), Hide: Shown}, "password": secret("fixture-password")}}
	c.Hosts = map[string]Host{"a": {Local: true}, "b": {Address: "192.0.2.10", Port: 22, User: "core", Key: secret("fixture-key\n"), HostKey: "ssh-ed25519 AAAA", Sudo: true}}
	c.Tools = map[string]string{"oc": "/opt/oc"}
	p := place(t)
	p.Proxy = Proxy{HTTPS: "http://ops:p%40ss@proxy.example.test:3128", Exceptions: ".example.test"}
	result, _, err := run(t, p, c)
	if err != nil {
		t.Fatal(err)
	}
	seen := result.Outputs["seen"].(map[string]any)
	hosts := seen["hosts"].(map[string]any)
	delete(hosts["b"].(map[string]any), "keyFile")
	work := seen["work"].([]any)
	environment := seen["environment"].(map[string]any)
	for name, want := range map[string]any{
		"PATH": "/usr/sbin:/usr/bin", "LANG": "C.UTF-8", "HOME": filepath.Dir(work[0].(string)) + "/home",
		"https_proxy": p.Proxy.HTTPS, "HTTPS_PROXY": p.Proxy.HTTPS, "NO_PROXY": ".example.test", "http_proxy": nil, "USER": nil,
	} {
		if environment[name] != want {
			t.Errorf("%s is %v, want %v", name, environment[name], want)
		}
	}
	if remaining := seen["remaining"].(float64); remaining < 45 || remaining > 56 {
		t.Errorf("the module has %v seconds, want a little less than a minute", remaining)
	}
	if work[0] != work[1] || !strings.HasPrefix(work[0].(string), p.Large) || !reflect.DeepEqual(work[2], []any{}) {
		t.Errorf("the work folder is %v", work)
	}
	for _, name := range []string{"environment", "remaining", "work"} {
		delete(seen, name)
	}
	want := map[string]any{
		"fields": map[string]any{
			"operation": "create", "unit": "Machine/store-01", "context": "platform", "mark": "0123456789abcdef/Machine/store-01", "object": c.Object,
			"objects": map[string]any{"Network/a": map[string]any{"spec": map[string]any{"mtu": int64(9000)}}}, "tools": map[string]any{"oc": "/opt/oc"},
		},
		"modes": []any{int64(0o600)}, "umask": int64(0o077), "stdin": "", "argv": true,
		"login": "fixture-password", "key": "fixture-key\n", "kubeconfig": "fixture-kubeconfig", "list": []any{"fixture-1", "fixture-2"},
		"admin": "fixture-admin", "size": int64(3), "leaks": []any{},
		"hosts": map[string]any{"a": map[string]any{"local": true}, "b": map[string]any{
			"address": "192.0.2.10", "port": int64(22), "user": "core", "hostKey": "ssh-ed25519 AAAA", "sudo": true}},
	}
	for name := range want {
		if !reflect.DeepEqual(seen[name], want[name]) {
			t.Errorf("%s is %#v, want %#v", name, seen[name], want[name])
		}
	}
}

// Proves: CALLS-17: the effect comes only after its record.
func TestKeepComesBeforeTheEffect(t *testing.T) {
	effect := t.TempDir() + "/effect"
	c := module(t, "start", fmt.Sprintf(`
import pathlib
def start(call):
    call.output_secret("medium", "fixture-medium")
    call.keep(started=True)
    pathlib.Path(%q).touch()
    return {"number": 1.5}
`, effect), Output{Name: "medium", Secret: true}, Output{Name: "started"}, Output{Name: "number"}, Output{Name: "more", Optional: true})
	var kept []string
	c.Keep = func(outputs map[string]any) error {
		time.Sleep(100 * time.Millisecond)
		if _, err := os.Stat(effect); err == nil {
			t.Error("the effect came before its record")
		}
		if medium, ok := outputs["medium"].(map[string]Private); ok && string(medium[""].Value) != "fixture-medium" {
			t.Errorf("Keep got %q", medium[""].Value)
		}
		for name := range outputs {
			kept = append(kept, name)
		}
		return nil
	}
	p := place(t)
	result, _, err := run(t, p, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(effect); err != nil || !slices.Equal(kept, []string{"medium", "started"}) {
		t.Errorf("Keep got %v: %v", kept, err)
	}
	want := map[string]any{"medium": map[string]Private{"": secret("fixture-medium")}, "started": true, "number": 1.5}
	if !reflect.DeepEqual(result.Outputs, want) {
		t.Errorf("got %#v", result.Outputs)
	}

	_ = os.Remove(effect)
	full := errors.New("the disk is full")
	c.Keep = func(outputs map[string]any) error {
		if outputs["started"] != nil {
			return full
		}
		return nil
	}
	if _, _, err := run(t, p, c); !errors.Is(err, full) {
		t.Errorf("got %v", err)
	}
	c.Keep = nil
	_, _, err = run(t, p, c)
	failure(t, err, "calls.no-result", "gave an output before its end")
	if _, err := os.Stat(effect); err == nil {
		t.Error("the module went on without a record")
	}
}

// Proves: CALLS-17: a new value in the same file is a new output.
func TestTheSecondValueOfAnOutput(t *testing.T) {
	c := module(t, "create", `
def create(call):
    call.output_secret("password", "fixture-first")
    call.output_secret("password", "fixture-second")
    print("now it is fixture-second")
`, Output{Name: "password", Secret: true})
	var kept []string
	c.Keep = func(outputs map[string]any) error {
		kept = append(kept, string(outputs["password"].(map[string]Private)[""].Value))
		return nil
	}
	result, log, err := run(t, place(t), c)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, strings.Join(kept, " "), "fixture-first fixture-second")
	expect(t, string(result.Outputs["password"].(map[string]Private)[""].Value), "fixture-second")
	if !strings.Contains(log, "now it is ***\n") {
		t.Errorf("the log shows it:\n%s", log)
	}
}

// Proves: CALLS-13, CALLS-15.
func TestSecretOutputs(t *testing.T) {
	login := Output{Name: "x", Secret: true, Parts: map[string]Hide{"username": Shown, "password": Always}}
	token := Output{Name: "x", Secret: true, Parts: map[string]Hide{"token": Always}}
	plainOutput := Output{Name: "x", Secret: true}
	for _, test := range []struct {
		name, code string
		output     Output
		want       any
	}{
		{"one part", `return {"x": write(call.work + "/a", "v")}`, token, map[string]Private{"token": {Value: []byte("v"), Hide: Always}}},
		{"below work", `write(call.work + "/a", "v"); return {"x": "a"}`, plainOutput, map[string]Private{"": secret("v")}},
		{"parts", `return {"x": {"username": write(call.work + "/a", "u"), "password": write(call.private + "/b", "p")}}`, login,
			map[string]Private{"username": {Value: []byte("u"), Hide: Shown}, "password": {Value: []byte("p"), Hide: Always}}},
		{"the value itself", `return {"x": "fixture-value"}`, plainOutput, "no such file"},
		{"several parts in one file", `return {"x": write(call.work + "/a", "v")}`, login, "several parts"},
		{"another part", `return {"x": {"key": write(call.work + "/a", "v")}}`, login, "no part `key`"},
		{"outside", `return {"x": "/etc/hostname"}`, plainOutput, "not in the folder"},
		{"up", `return {"x": call.work + "/../../a"}`, plainOutput, "not in the folder"},
		{"a link", `import os; os.symlink("/etc/hostname", call.work + "/a"); return {"x": "a"}`, plainOutput, "escapes"},
		{"a pipe", `import os; os.mkfifo(call.work + "/a"); return {"x": "a"}`, plainOutput, "is no file"},
		{"a number", `return {"x": 3}`, plainOutput, "is no file"},
		{"none", `return {}`, plainOutput, "`x` is missing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := module(t, "create", "def write(path, text):\n    open(path, 'w').write(text)\n    return path\ndef create(call):\n    "+test.code+"\n", test.output)
			result, _, err := run(t, place(t), c)
			if words, ok := test.want.(string); ok {
				failure(t, err, "calls.no-result", words)
			} else if err != nil || !reflect.DeepEqual(result.Outputs["x"], test.want) {
				t.Errorf("got %v: %v", result, err)
			}
		})
	}
}

// Proves: CALLS-15.
func TestResultsThatDoNotFit(t *testing.T) {
	outputs := []Output{{Name: "a"}, {Name: "b", Optional: true, Check: func(value any) error {
		if _, ok := value.(int64); !ok {
			return fmt.Errorf("%v is no number", value)
		}
		return nil
	}}}
	for _, test := range []struct{ operation, text, words string }{
		{"create", `{"ok": true, "outputs": {"a": 1}}`, ""},
		{"create", `{"ok": true, "outputs": {"a": 1, "b": 2}}`, ""},
		{"create", `{"ok": true, "outputs": {"a": 1, "b": "2"}}`, "the output `b`: 2 is no number"},
		{"create", `{"ok": true, "outputs": {"a": 1, "c": 1}}`, "declares its output `c`"},
		{"create", `{"ok": true}`, "its output `a` is missing"},
		{"create", ``, "EOF"},
		{"create", `{"ok": true, "outputs"`, "EOF"},
		{"create", `[]`, "cannot unmarshal"},
		{"create", `{}`, "does not say `ok`"},
		{"create", `{"ok": true, "outputs": {"a": 1}} {}`, "something follows"},
		{"create", `{"ok": true, "outputs": {"a": 1, "a": 2}}`, "`a` is there twice"},
		{"create", `{"ok": true, "outputs": {"a": [{"x": 1}, {"x": 2, "x": 3}]}}`, "`x` is there twice"},
		{"create", `{"ok": true, "output": {"a": 1}}`, "unknown field"},
		{"create", `{"ok": true, "outputs": {"a": 1}, "error": {"code": "a.b", "message": "c"}}`, "only when it is not `ok`"},
		{"create", `{"ok": false}`, "only when it is not `ok`"},
		{"create", `{"ok": false, "error": {"code": "wrong", "message": "c"}}`, "no code"},
		{"create", `{"ok": false, "error": {"code": "a.b", "message": " "}}`, "no message"},
		{"create", `{"ok": true, "answer": "present", "outputs": {"a": 1}}`, "the answer `present`"},
		{"create", `{"ok": true, "findings": []}`, "no `validate`"},
		{"read", `{"ok": true, "outputs": {"a": 1}}`, "the answer ``"},
		{"read", `{"ok": true, "answer": "gone"}`, "the answer `gone`"},
		{"read", `{"ok": true, "answer": "present"}`, "its output `a` is missing"},
		{"validate", `{"ok": true, "findings": [{"path": "a", "message": "b"}]}`, "no object"},
		{"validate", `{"ok": true, "findings": [{"object": "a", "path": "a", "message": "b", "line": 1}]}`, "unknown field"},
	} {
		t.Run(test.operation+test.text, func(t *testing.T) {
			p, c := place(t), module(t, test.operation, "", outputs...)
			p.Files = launcher(t, fmt.Sprintf("open(sys.argv[1] + '/result.json', 'w').write(%q)", test.text))
			result, _, err := run(t, p, c)
			switch {
			case test.words == "" && err != nil:
				t.Error(err)
			case test.words == "":
			case test.operation == "read" && (err != nil || result.Answer != "unknown"):
				t.Errorf("got %v, %v", result, err)
			case test.operation == "read":
				failure(t, result.Reason, "calls.no-result", test.words)
			default:
				failure(t, err, "calls.no-result", test.words)
			}
		})
	}
}

// launcher makes a build whose launcher does what the code says.
func launcher(t *testing.T, code string) string {
	t.Helper()
	files := t.TempDir()
	if err := os.Mkdir(files+"/runtime", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files+"/runtime/launcher.py", []byte("import json, os, sys, time\n"+code+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return files
}

// Proves: CALLS-15.
func TestNoResult(t *testing.T) {
	for _, test := range []struct{ code, words string }{
		{"print('the cause', file=sys.stderr); sys.exit(3)", "the cause"},
		{"os.kill(os.getpid(), 9)", "signal: killed"},
		{"os.symlink('/etc/hostname', sys.argv[1] + '/result.json')", "without a result"},
		{"os.mkfifo(sys.argv[1] + '/result.json')", "without a result"},
		{"print('hello')", "it sent an event that is none"},
		{`print('{"step": "a", "output": {}}')`, "it sent an event that is none"},
		{`print('{"step": "a", "note": {"message": "b"}}')`, "it sent an event that is none"},
		{`print('{"note": "a"}')`, "it sent an event that is none"},
		{`print('{"note": {"message": "a", "level": "high"}}')`, "it sent an event that is none"},
		{`print('{"note": {"code": "a.b", "message": " "}}')`, "it gave a note without a message"},
		{`print('{"note": {"code": "Wrong", "message": "a"}}')`, "with no right code"},
		{`print('{"output": {"b": 1}}', flush=True); time.sleep(60)`, "declares its output `b`"},
		{"print('x' * (17 << 20)); time.sleep(60)", "cannot be read"},
	} {
		t.Run(test.code, func(t *testing.T) {
			p := place(t)
			p.Files = launcher(t, test.code)
			_, _, err := run(t, p, module(t, "create", ""))
			failure(t, err, "calls.no-result", test.words)
		})
	}
}

// Proves: SAFETY-2, SAFETY-3.
func TestRead(t *testing.T) {
	for _, test := range []struct{ code, answer, reason, words string }{
		{"return call.answer('absent')", "absent", "", ""},
		{"return call.answer('present', size=1)", "present", "", ""},
		{"return call.answer('partial', 'It has no disk')", "partial", "build.failed", "no disk"},
		{"return call.answer('partial')", "partial", "build.failed", "no reason"},
		{"return call.answer('foreign', 'It is not ours')", "foreign", "safety.foreign", "not ours"},
		{"raise ValueError('x')", "unknown", "build.failed", "A defect in `main.py`"},
		{"os.kill(os.getpid(), 9)", "unknown", "calls.no-result", "killed"},
		{"time.sleep(60)", "unknown", "calls.time-limit", "did not end within 1s."},
	} {
		t.Run(test.code, func(t *testing.T) {
			c := module(t, "read", "import os, time\ndef read(call):\n    "+test.code+"\n", Output{Name: "size"})
			c.Limit = time.Second
			result, _, err := run(t, place(t), c)
			if err != nil || result.Answer != test.answer || (result.Reason == nil) != (test.reason == "") {
				t.Fatalf("got %+v, %v", result, err)
			}
			if result.Reason != nil {
				failure(t, result.Reason, test.reason, test.words)
				expect(t, result.Reason.Object, "Machine/store-01")
			}
		})
	}
}

func TestValidateAndProgram(t *testing.T) {
	c := module(t, "validate", "def validate(call):\n    call.finding('spec.a', 'No')\n    call.finding('spec.b', 'Never', 'x.y', 'Machine/b')\n")
	result, _, err := run(t, place(t), c)
	if err != nil || len(result.Findings) != 2 {
		t.Fatal(result, err)
	}
	expect(t, result.Findings.Error(), "Machine/store-01 spec.a: No (input.invalid)\nMachine/b spec.b: Never (x.y)")
	result, _, err = run(t, place(t), module(t, "program", "def program(call):\n    return {'a': 1}\n", Output{Name: "a"}))
	if err != nil || result.Outputs["a"] != int64(1) {
		t.Fatal(result, err)
	}
}

// Proves: CALLS-14, SECRETS-12.
func TestNoSecretInLogStepOrMessage(t *testing.T) {
	c := module(t, "create", `
import subprocess, sys
from bootwright import run
from bootwright.call import Failure
def create(call):
    value = call.secret("login", "password")
    sys.stderr.write("in two " + value[:9]); sys.stderr.flush()
    call.pause = None
    sys.stderr.write(value[9:] + " pieces\n")
    sys.stdout.write("printed " + value + " " + repr(call.secret("login", "username")) + "\n") # one piece, so no step gets into it
    run.command(["cat"], input=value + " of a command\n")
    call.output_secret("made", "fixture-made-here")
    sys.stdout.write("made fixture-made-here\n")
    call.step("Uses " + value)
    raise Failure("x.y", "It refused " + value, "line 1\nline 2 " + value)
`, Output{Name: "made", Secret: true})
	c.Secrets = map[string]map[string]Private{"login": {"username": {Value: []byte("administrator"), Hide: Shown}, "password": secret("fixture-password")}}
	c.Keep = func(map[string]any) error { return nil }
	var steps []string
	c.Step = func(text string) { steps = append(steps, text) }
	_, log, err := run(t, place(t), c)
	found := failure(t, err, "x.y", "It refused ***")
	expect(t, strings.Join(found.Detail, "|"), "line 1|line 2 ***")
	expect(t, strings.Join(steps, "|"), "Uses ***")
	expect(t, found.Object, "Machine/store-01")
	if strings.Contains(log, "fixture-") {
		t.Errorf("the log shows a value:\n%s", log)
	}
	for _, line := range []string{"in two *** pieces\n", "printed *** 'administrator'\n", "*** of a command\n", "made ***\n", "Z saved: made\n", "Z Uses ***\n",
		"Z failed: It refused *** (x.y)\n", "Traceback"} {
		if !strings.Contains(log, line) {
			t.Errorf("the log lacks %q:\n%s", line, log)
		}
	}
}

// Proves: CALLS-14, SECRETS-12: the values are replaced before anything is joined or cut, and the log keeps the rest.
func TestWhatTheOperatorSeesOfALongText(t *testing.T) {
	c := module(t, "create", `
from bootwright import run
def create(call):
    value = call.secret("login", "password")
    call.step("Step one\n" + "s" * 170 + " " + value + " end of the step, cut")
    call.note("Note " + "n" * 980 + " " + value + " end of the note")
    run.command(["sh", "-c", "seq 100; cat; exit 1"], input="m" * 940 + " " + value + " end of the line\n")
`)
	const value = "fixture-one  two-fixture"
	c.Secrets = map[string]map[string]Private{"login": {"password": secret(value)}}
	var steps, notes []string
	c.Step = func(text string) { steps = append(steps, text) }
	c.Note = func(_, text string) { notes = append(notes, text) }
	_, log, err := run(t, place(t), c)
	found := failure(t, err, "build.failed", "")
	expect(t, strings.Join(steps, "|"), "Step one "+strings.Repeat("s", 170)+" *** end of the step, [...]")
	expect(t, strings.Join(notes, "|"), "Note "+strings.Repeat("n", 980)+" *** end of the [...]")
	expect(t, found.Message, "`sh` ended with exit code 1: "+strings.Repeat("m", 940)+" *** end of the line")
	if len(found.Detail) != 21 || found.Detail[0] != "(81 more lines are in the log)" || found.Detail[1] != "82" {
		t.Errorf("the detail is %q", found.Detail)
	}
	for _, line := range []string{" *** end of the step, cut\n", " *** end of the note (calls.note)\n", " detail: 1\n", " detail: " + strings.Repeat("m", 940) + " *** end of the line\n"} {
		if !strings.Contains(log, line) {
			t.Errorf("the log lacks %q", line)
		}
	}
	if all := err.Error() + strings.Join(append(append(steps, notes...), found.Detail...), "") + log; strings.Contains(all, "fixture") {
		t.Errorf("a part of the value is there:\n%s", all)
	}
	c = module(t, "create", `
from bootwright.call import Failure
def create(call):
    raise Failure("x.y", "z" * 2000 + "\nend", "d" * 2000)
`)
	_, log, err = run(t, place(t), c)
	found = failure(t, err, "x.y", "")
	expect(t, found.Message, strings.Repeat("z", 1000)+" [...]")
	expect(t, strings.Join(found.Detail, "|"), strings.Repeat("d", 1000)+" [...]")
	for _, line := range []string{" message: " + strings.Repeat("z", 2000) + " end\n", " detail: " + strings.Repeat("d", 2000) + "\n"} {
		if !strings.Contains(log, line) {
			t.Errorf("the log lacks %.20q", line)
		}
	}
}

// Proves: CALLS-14, CALLS-30: what a note says arrives without a secret, and also when the call fails later.
func TestNotes(t *testing.T) {
	c := module(t, "create", `
from bootwright.call import Failure
def create(call):
    call.step("Makes it")
    call.note("The clock of the machine\n was " + call.secret("login", "password") + " wrong.")
    call.note("The proof is weaker.", code="machines.weak-proof")
    if call.inputs["fails"]:
        raise Failure("x.y", "It broke")
`)
	c.Secrets = map[string]map[string]Private{"login": {"password": secret("fixture-password")}}
	want := "calls.note: The clock of the machine was *** wrong.|machines.weak-proof: The proof is weaker."
	for _, fails := range []bool{true, false} {
		c.Inputs = map[string]any{"fails": fails}
		var notes []string
		c.Note = func(code, message string) { notes = append(notes, code+": "+message) }
		_, log, err := run(t, place(t), c)
		if fails {
			failure(t, err, "x.y", "It broke")
		} else if err != nil {
			t.Error(err)
		}
		expect(t, strings.Join(notes, "|"), want)
		if !strings.Contains(log, "Z note: The clock of the machine was *** wrong. (calls.note)\n") || strings.Contains(log, "fixture-password") {
			t.Errorf("the log has:\n%s", log)
		}
	}
	c.Note = nil
	if _, log, err := run(t, place(t), c); err != nil || !strings.Contains(log, "note: The proof is weaker. (machines.weak-proof)\n") {
		t.Errorf("%v\n%s", err, log)
	}
}

func TestTheLoginOfAProxyIsHidden(t *testing.T) {
	p := place(t)
	p.Proxy.HTTP = "http://ops:p%40s@proxy.example.test:3128"
	_, log, err := run(t, p, module(t, "create", "import os\ndef create(call):\n    print(os.environ['http_proxy'], 'p@s')\n"))
	if err != nil || !strings.Contains(log, "http://ops:***@proxy.example.test:3128 ***\n") {
		t.Errorf("%v\n%s", err, log)
	}
}

func TestManyCallsAtTheSameTime(t *testing.T) {
	p := place(t)
	c := module(t, "create", "import time\ndef create(call):\n    call.keep(a=call.secret('s'))\n    time.sleep(0.2)\n    return {'b': call.secret('s')}\n",
		Output{Name: "a"}, Output{Name: "b"})
	var all sync.WaitGroup
	for i := range 30 {
		all.Go(func() {
			mine, value, kept := *c, fmt.Sprintf("fixture-%d", i), ""
			mine.Secrets = map[string]map[string]Private{"s": {"token": secret(value)}}
			mine.Keep = func(outputs map[string]any) error { kept = outputs["a"].(string); return nil }
			result, err := p.Run(t.Context(), &mine)
			if err != nil || result.Outputs["b"] != value || kept != value {
				t.Errorf("%s: %v, %v", value, result, err)
			}
			if err := p.CleanUp(); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
}

// Work that is no call has the same folders, as long as it lives.
//
// Proves: CONTROLLER-82
func TestRoom(t *testing.T) {
	p := place(t)
	p.Large = filepath.Join(p.Large, "context", "copies", "work")
	if _, _, _, err := p.Room(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a context that is gone comes back:", err)
	}
	if _, err := os.Stat(p.Private); !errors.Is(err, os.ErrNotExist) {
		t.Error("the folder in memory of a context that is gone stays:", err)
	}
	if err := os.Mkdir(filepath.Dir(filepath.Dir(p.Large)), 0o700); err != nil {
		t.Fatal(err)
	}
	private, large, remove, err := p.Room()
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{private, large} {
		if err := errors.Join(p.CleanUp(), os.WriteFile(filepath.Join(folder, "file"), nil, 0o600)); err != nil {
			t.Error("another command takes the folder away:", err)
		}
	}
	if err := remove(); err != nil {
		t.Error(err)
	}
	for _, folder := range []string{p.Private, p.Large} {
		if left, err := os.ReadDir(folder); err != nil || len(left) > 0 {
			t.Error("it stays:", left, err)
		}
	}
}

func TestWhatCannotRun(t *testing.T) {
	c := module(t, "create", "")
	p := place(t)
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Run(stopped, c); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	p.Python = "/nothing/python3"
	if _, err := p.Run(t.Context(), c); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	c.Inputs = map[string]any{"a": struct{ A Private }{secret("fixture-value")}}
	if _, err := p.Run(t.Context(), c); err == nil || strings.Contains(err.Error(), "fixture") {
		t.Error(err)
	}
	c.Limit = 0
	if _, err := p.Run(t.Context(), c); err == nil {
		t.Error("a call without a time limit ran")
	}
	c.Limit = time.Minute
	p = &Place{Private: "/proc", Large: t.TempDir()}
	if _, err := p.Run(t.Context(), c); err == nil || !strings.Contains(err.Error(), "not in memory") {
		t.Error(err)
	}
	if _, _, _, err := p.Room(); err == nil || !strings.Contains(err.Error(), "not in memory") {
		t.Error(err)
	}
}

func TestPrivateCannotBePrinted(t *testing.T) {
	value := secret("fixture-value")
	for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if text := fmt.Sprintf(form, map[string]any{"a": value}) + fmt.Sprintf(form, []*Private{&value}); strings.Contains(text, "fixture") || strings.Contains(text, "66697874") {
			t.Errorf("%s shows %s", form, text)
		}
	}
	if data, err := json.Marshal(value); err == nil {
		t.Errorf("JSON shows %s", data)
	}
}

// Proves: ADDONS-32.
func TestOwnerLabel(t *testing.T) {
	data, err := os.ReadFile("testdata/owner-labels.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors map[string]string
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for mark, label := range vectors {
		expect(t, OwnerLabel(mark), label)
	}
}
