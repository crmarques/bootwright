package runner

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons"
)

func TestPackagePrivateOutputs(t *testing.T) {
	a := &Ansible{}
	defer a.Close()
	var pkg addons.Package
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog {
		if p.Ref.Name == "gitlab-services" {
			pkg = p
		}
	}
	objects := map[string]any{}
	for _, name := range []string{"artifacts", "lfs", "uploads", "packages", "diffs", "state", "proxy", "files", "agent", "bundles", "sessions", "backups", "restore"} {
		objects[name] = map[string]string{"name": "test-" + name}
	}
	payload := PackageJob{Package: pkg, Book: "ansible/connect.yaml", Values: map[string]any{"bucketPrefix": "test", "gateway": "example.test"}, Objects: objects, Secrets: map[string]map[string][]byte{
		"database": {"password": []byte("test")}, "storage": {"username": []byte("fake"), "password": []byte("test")},
		"redis": {"token": []byte("{{ 7 * 7 }}")}, "clientTLS": {"tls.crt": []byte("fake"), "tls.key": []byte("fake")}, "trust": {"ca.crt": []byte("fake")},
	}, Outputs: []string{"databasePassword", "redisPassword", "objectStorageConnection", "backupStorageConfig"}}
	result, err := a.Package(t.Context(), payload)
	if err != nil || string(result["redisPassword"]) != "{{ 7 * 7 }}" {
		t.Fatal("action did not export literal inputs", err)
	}
	payload.Book = "ansible/observe.yaml"
	payload.Recorded = result
	payload.Observe = true
	result, err = a.Package(t.Context(), payload)
	if err != nil || string(result["observation"]) != "present" {
		t.Fatal("missing verified outputs", err)
	}
	payload.Recorded = nil
	result, err = a.Package(t.Context(), payload)
	if err != nil || string(result["observation"]) != "absent" {
		t.Fatal("lost output mistaken for present", err)
	}
}

// Proves: OS-61, PACKAGES-19.
func TestRHELReleaseGuidance(t *testing.T) {
	values := map[string]any{"contentView": "sample-private-value"}
	current := addons.ObservationHint("rhel-update", "unknown:not-offered", values)
	values["lifecycleEnvironment"] = "sample-private-value"
	assigned := addons.ObservationHint("rhel-update", "unknown:not-offered", values)
	if !strings.Contains(current, "omits lifecycleEnvironment") || !strings.Contains(assigned, "subscription-manager release --list") || strings.Contains(current+assigned, "sample-private-value") {
		t.Fatal("expected separate safe release checks for each assignment mode")
	}
}

// Proves: OS-67, OS-61, PACKAGES-19
func TestRHELRegistrationGuidance(t *testing.T) {
	module, err := os.ReadFile(filepath.Join("..", "..", "addons", "rhel-update", "ansible", "library", "rhel_update.py"))
	if err != nil {
		t.Fatal(err)
	}
	// A check follows a message: a name, a call or a string holding a space.
	checks := regexp.MustCompile(`(?:[A-Za-z_)\]]|"[^"\n]* [^"\n]*"),\s+"([a-z][a-z-]*)"\)`).FindAllSubmatch(module, -1)
	if len(checks) < 20 {
		t.Fatal("too few checks found", len(checks))
	}
	found := map[string]bool{}
	for _, match := range checks {
		check := string(match[1])
		found[check] = true
		if addons.ObservationHint("rhel-update", "unknown:"+check, nil) == "" {
			t.Fatal("no operator hint for check", check)
		}
	}
	for _, check := range []string{"registration-left", "registration-precheck", "registration-refresh", "unregister", "receipt", "repo-host", "server-unreachable", "server-trust", "server-proxy", "login-refused", "login-permission", "login-prompt"} {
		if !found[check] {
			t.Fatal("the scan missed", check)
		}
	}
	for check, want := range map[string]string{"unregister": "subscription-manager clean", "registration-input": "reregisterFrom", "registration-server": "reregisterFrom"} {
		if next := addons.ObservationNext("rhel-update", "unknown:"+check); !strings.Contains(next, want) || !strings.Contains(next, "bootwright apply --context <context>") {
			t.Fatal(check, next)
		}
	}
	for check, want := range map[string]string{"server-unreachable": "DNS", "server-trust": "/etc/rhsm/ca", "server-proxy": "NO_PROXY", "login-permission": "edit_hosts", "login-prompt": "terminal"} {
		if hint := addons.ObservationHint("rhel-update", "unknown:"+check, nil); !strings.Contains(hint, want) || strings.Contains(hint, "credentials") {
			t.Fatal(check, hint)
		}
		if !strings.HasPrefix(check, "server-") {
			continue
		}
		if next := addons.ObservationNext("rhel-update", "unknown:"+check); !strings.Contains(next, "subscription-manager identity") || !strings.Contains(next, "bootwright operation resume --context <context>") || !strings.Contains(next, "bootwright apply --context <context>") {
			t.Fatal(check, next)
		}
	}
	if strings.Contains(addons.ObservationHint("rhel-update", "unknown:login", nil), "Verify its credentials") {
		t.Fatal("the unclassified login check must not blame the credentials")
	}
	// Proves: OS-68, SAFETY-62
	if !found["running"] || addons.ObservationNext("rhel-update", "unknown:running") != "bootwright operation resume --context <context> --id <operation>" ||
		!strings.Contains(addons.ObservationHint("rhel-update", "unknown:running", nil), "still runs on <machine>") {
		t.Fatal("an update lock held by an earlier module must name the machine and the resume")
	}
	if !strings.Contains(addons.ObservationHint("rhel-update", "unknown:unregister", nil), "subscription-manager clean") ||
		!strings.Contains(addons.ObservationHint("rhel-update", "unknown:registration-trust", nil), "/etc/rhsm/ca") {
		t.Fatal("recovery guidance missing")
	}
}

// Proves: OS-61, PACKAGES-19.
func TestRHELRepositoryOriginGuidance(t *testing.T) {
	state := "unknown:repo-host repository=rhel-9-for-x86_64-baseos-rpms found=https://capsule.example.com:8443 expected=https://satellite.example.com"
	hint := addons.ObservationHint("rhel-update", state, nil)
	for _, want := range []string{"rhel-9-for-x86_64-baseos-rpms", "https://capsule.example.com:8443", "https://satellite.example.com", "rhsm.baseurl", "subscription-manager config --list", "reregisterFrom", "satelliteTrust"} {
		if !strings.Contains(hint, want) {
			t.Fatal("missing", want, hint)
		}
	}
	next := addons.ObservationNext("rhel-update", state)
	if !strings.HasPrefix(next, "Set reregisterFrom of <binding>") || !strings.Contains(next, "contentBaseURL") ||
		!strings.Contains(next, "bootwright apply --context <context>") || strings.Contains(next, "preflight --observe") ||
		addons.ObservationNext("rhel-update", "unknown:view") != "" || addons.ObservationNext("other", state) != "" {
		t.Fatal(next)
	}
	for _, hostile := range []string{
		"unknown:repo-host repository=bad!id found=https://a.example.com expected=https://b.example.com",
		"unknown:repo-host repository=r found=https://a.example.com/path expected=https://b.example.com",
		"unknown:repo-host repository=r found=https://user@a.example.com expected=https://b.example.com",
		"unknown:repo-host repository=r found=https://A.example.com expected=https://b.example.com",
		"unknown:repo-host repository=r found=https://a.example.com:99999 expected=https://b.example.com",
		"unknown:repo-host repository=r found=http://a.example.com expected=https://b.example.com",
		"unknown:repo-host repository=r found=https://a.example.com expected=https://b.example.com extra=text",
	} {
		got := addons.ObservationHint("rhel-update", hostile, nil)
		if !strings.HasPrefix(got, "A selected repository uses a different hostname") || strings.Contains(got, "example.com") {
			t.Fatal("host text reached the operator", hostile, got)
		}
		if addons.ObservationNext("rhel-update", hostile) == "" {
			t.Fatal("remedy lost for", hostile)
		}
	}
	if addons.ObservationHint("rhel-update", "unknown:release extra=text", nil) != "" {
		t.Fatal("trailing text accepted on a fixed check")
	}
}

// Proves: OS-61, PACKAGES-19.
// Exercise the real module and observer with
// synthetic release evidence, without contacting a host or running DNF.
func TestRHELObservation(t *testing.T) {
	a := &Ansible{}
	defer a.Close()
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	books := map[string][]byte{}
	for _, p := range catalog {
		if p.Ref.Name == "rhel-update" {
			for k, file := range p.Tree("ansible") {
				books[k] = file.Data
			}
		}
	}
	book := string(books["observe.yaml"])
	book = strings.ReplaceAll(book, "hosts: machine", "hosts: localhost")
	book = strings.ReplaceAll(book, "become: true", "become: false")
	book = strings.ReplaceAll(book, "hostvars[groups['machine'][0]]", "hostvars['localhost']")
	books["observe.yaml"] = []byte(book)
	const module = "library/rhel_update.py"
	code, _, ok := strings.Cut(string(books[module]), "if __name__ ==")
	if !ok {
		t.Fatal("missing update module")
	}
	code += "\nLOCK = " + strconv.Quote(filepath.Join(t.TempDir(), "bootwright-rhel-update.lock")) + "\n"
	books[module] = []byte(code + `
def installed():
    return "9.7"
def rhsm(*args):
    raise Refusal("private detail", "registration")
main()
`)
	job := PackageJob{Book: "ansible/observe.yaml", Observe: true, RunID: strings.Repeat("a", 64),
		Values: map[string]any{"release": "9.8", "allowEarlierMinor": true, "contentBaseURL": "https://example.test/pulp/content", "contentView": "view"}}
	files, err := a.play(t.Context(), job, books)
	if err != nil || string(files["observation"]) != "unknown:registration" || len(files) != 1 {
		t.Fatal("missing safe registration diagnostic", err)
	}
	if !strings.Contains(addons.ObservationHint("rhel-update", string(files["observation"]), job.Values), "subscription-manager identity") ||
		addons.ObservationHint("rhel-update", "unknown:private detail", job.Values) != "" || addons.ObservationHint("unrelated", "unknown:registration", job.Values) != "" {
		t.Fatal("observer must select only fixed guidance for the matching package")
	}
	books[module] = []byte(code + `
def installed():
    return "9.7"
def rhsm(*args):
    raise Refusal("private detail", "repo-host", {"repository": "rhel-9-baseos", "found": "https://capsule.example.com", "expected": "https://satellite.example.com"})
main()
`)
	files, err = a.play(t.Context(), job, books)
	want := "unknown:repo-host repository=rhel-9-baseos found=https://capsule.example.com expected=https://satellite.example.com"
	if err != nil || string(files["observation"]) != want || len(files) != 1 ||
		!strings.Contains(addons.ObservationHint("rhel-update", string(files["observation"]), job.Values), "https://capsule.example.com") {
		t.Fatal("missing repository origin diagnostic", err, string(files["observation"]))
	}
	// Proves: OS-61, PACKAGES-15.
	// Exercise the real secret lookups and
	// module transport without running RHSM or persisting either field.
	books[module] = []byte(code + `
def update(operation, request, path, boot, login=None, registration=None, bound=False):
    assert registration is None and not bound
    if operation == "probe":
        assert login is None
        return {"needs_login": request["move"], "changed": False}
    if request["move"] and login is None:
        raise Refusal("test", "authorization")
    if request.get("refuse"):
        raise Refusal("test", "login-refused")
    expected = {"username": "test", "password": "private fixture"} if request["move"] else None
    assert login == expected
    return {"observation": "absent", "changed": False}
main()
`)
	job.Values["move"] = true
	files, err = a.play(t.Context(), job, books)
	if err != nil || string(files["observation"]) != "credentials:satellite" || len(files) != 1 {
		t.Fatal("missing credential request", err)
	}
	job.Secrets = map[string]map[string][]byte{"satellite": {"username": []byte("test"), "password": []byte("private fixture")}}
	for _, move := range []bool{true, false} {
		job.Values["move"] = move
		files, err = a.play(t.Context(), job, books)
		if err != nil || string(files["observation"]) != "absent" || len(files) != 1 {
			t.Fatal("unexpected Satellite login delivery", move, err)
		}
	}
	// Proves: SECRETS-73, PACKAGES-19.
	job.Values["move"], job.Values["refuse"] = true, true
	files, err = a.play(t.Context(), job, books)
	if err != nil || string(files["observation"]) != "credentials-refused:satellite" || len(files) != 1 {
		t.Fatal("a refused login must be reported", err, string(files["observation"]))
	}
}

// Proves: OS-67, PACKAGES-15.
// The real apply book sends the registration Secrets only to a pending move.
func TestRHELRegistrationTransport(t *testing.T) {
	a := &Ansible{}
	defer a.Close()
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	books := map[string][]byte{}
	for _, p := range catalog {
		if p.Ref.Name == "rhel-update" {
			for k, file := range p.Tree("ansible") {
				books[k] = file.Data
			}
		}
	}
	book := strings.ReplaceAll(string(books["apply.yaml"]), "hosts: machine", "hosts: localhost")
	books["apply.yaml"] = []byte(strings.ReplaceAll(book, "become: true", "become: false"))
	const module = "library/rhel_update.py"
	code, _, ok := strings.Cut(string(books[module]), "if __name__ ==")
	if !ok || !strings.Contains(code, `"/run/bootwright-rhel-update.lock"`) {
		t.Fatal("missing update module")
	}
	code = strings.ReplaceAll(code, `"/run/bootwright-rhel-update.lock"`, strconv.Quote(filepath.Join(t.TempDir(), "lock")))
	books[module] = []byte(code + `
def update(operation, request, path, boot, login=None, registration=None, bound=False):
    assert login is None and bound is (request["bound"] and operation != "verify")
    if operation == "probe":
        assert registration is None
        return {"changed": False, "needs_login": False, "needs_registration": request["move"]}
    assert registration == (request["expect"] if operation == "apply" else None)
    return {"changed": False, "reboot": False}
main()
`)
	trust := "-----BEGIN CERTIFICATE-----\nZmFrZQ==\n-----END CERTIFICATE-----\n"
	secrets := map[string]map[string][]byte{"organization": {"token": []byte("org-fixture")},
		"activationKey": {"token": []byte("key-fixture\n")}, "satelliteTrust": {"ca.crt": []byte(trust)}}
	for _, tc := range []struct {
		move, bound bool
	}{{true, true}, {false, true}, {true, false}} {
		values := map[string]any{"release": "9.8", "allowEarlierMinor": true, "contentBaseURL": "https://sat-b.example.com/pulp/content",
			"contentView": "view", "reregisterFrom": "sat-a.example.com", "move": tc.move, "bound": tc.bound, "expect": nil}
		if tc.move && tc.bound {
			values["expect"] = map[string]any{"organization": "org-fixture", "activationKey": "key-fixture\n", "trust": trust}
		}
		job := PackageJob{Book: "ansible/apply.yaml", RunID: strings.Repeat("a", 64), Values: values}
		if tc.bound {
			job.Secrets = secrets
		}
		if _, err := a.play(t.Context(), job, books); err != nil {
			t.Fatal("unexpected registration Secret delivery", tc, err)
		}
	}
}

// Proves: ARCHITECTURE-3
func TestPackageEmbeddedBooksRefuseUnnamedBook(t *testing.T) {
	a := &Ansible{}
	for _, job := range []PackageJob{
		{Book: "ansible/missing.yml", Books: map[string][]byte{"resource.yml": []byte("x")}},
		{Book: "resource.yml", Books: map[string][]byte{"resource.yml": []byte("x")}},
		{Book: "ansible/../resource.yml", Books: map[string][]byte{"resource.yml": []byte("x")}},
	} {
		if _, err := a.Package(t.Context(), job); err == nil || a.dir != "" {
			t.Fatal("unnamed embedded book accepted", job.Book, err)
		}
	}
}
