package definition

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/fail"
)

// Without its authority, Istio makes one of its own at its first start.
//
// Proves: CLUSTER-ADDONS-58
func TestTheMeshGetsItsAuthorityFirst(t *testing.T) {
	set, err := Load(bootwright.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	identity, start := -1, -1
	for i, step := range set.Addons["service-mesh"].Flow {
		if len(step.Secrets) == 1 && step.Secrets[0].Namespace == "istio-system" && step.Secrets[0].Name == "cacerts" {
			identity = i
		} else if step.Name == "mesh" {
			start = i
		}
	}
	if identity < 0 || start < identity {
		t.Errorf("the authority comes in step %d, and Istio in step %d", identity, start)
	}
}

// Proves: DEFINITIONS-29, DEFINITIONS-1, DEFINITIONS-3, EXTENSIONS-27, EXTENSIONS-30, ADDONS-21, SERVICES-2
func TestShippedDefinitions(t *testing.T) {
	set, err := Load(bootwright.Files, nil)
	for _, e := range fail.All(err) {
		t.Error(e)
	}
	if err != nil {
		return
	}
	if len(set.Kinds) == 0 || len(set.Interfaces) == 0 || len(set.Extensions) == 0 || len(set.Addons) == 0 || set.Calls["Result"] == nil {
		t.Fatal("definitions are missing")
	}
	// SERVICES-2: these only describe what others run, so no extension can build one.
	for _, name := range []string{"DNSServer", "LDAPServer", "NTPServer", "OIDCProvider", "Proxy", "Registry"} {
		if kind := set.Kinds[name]; kind.Built != "never" || len(kind.ServedBy) > 0 {
			t.Errorf("Bootwright builds %s", name)
		}
	}
	// DEFINITIONS-3: what is called a reference is one. An output of an add-on has no list of its own to look into.
	var visit func(of string, s *Schema)
	visit = func(of string, s *Schema) {
		if s == nil {
			return
		}
		for _, name := range s.Names {
			field := s.Properties[name]
			if (strings.HasSuffix(name, "Ref") || strings.HasSuffix(name, "Refs")) && field != nil && field.Type != "" && name != "outputRef" {
				if field.Type == "array" {
					field = field.Items
				}
				if field.Ref == "" && field.RefEntry == nil {
					t.Errorf("%s: `%s` has no `x-ref`", of, name)
				}
			}
			visit(of, s.Properties[name])
		}
		visit(of, s.Items)
		visit(of, s.Additional)
	}
	for _, kind := range set.Kinds {
		if kind.Location == "input" {
			visit(kind.Name, kind.Schema)
		}
	}
	for name, extension := range set.Extensions {
		for _, with := range extension.Implementations {
			for _, schema := range with.Config {
				visit(name, schema)
			}
		}
	}
	for name, addon := range set.Addons {
		for _, in := range addon.Inputs.Values {
			visit(name, in.Schema)
		}
	}
}

// A module gets the path of a program only when `tools` names it, and only then `controller install` brings its package.
//
// Proves: CONTROLLER-57, CONTROLLER-77
func TestToolsNamesEachProgramOfAModule(t *testing.T) {
	set, err := Load(bootwright.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(bootwright.Files, "extensions/*/*/*.py")
	calls, seen := regexp.MustCompile(`call\.tool\("([a-z-]+)"`), 0
	for _, file := range files {
		named := map[string]bool{}
		for _, with := range set.Extensions[strings.Split(file, "/")[1]].Implementations {
			for _, tool := range with.Tools {
				named[tool.Name] = true
			}
		}
		text, err := fs.ReadFile(bootwright.Files, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range calls.FindAllStringSubmatch(string(text), -1) {
			if seen++; !named[call[1]] {
				t.Errorf("%s: `tools` does not name `%s`", file, call[1])
			}
		}
	}
	if err != nil || seen < 10 {
		t.Error("only", seen, "programs", err)
	}
}

// No shipped file turns off a check of a tool. Each place that names such a setting is known here.
//
// Proves: TRUST-10
func TestNoCheckIsTurnedOff(t *testing.T) {
	setting := regexp.MustCompile(`(?i)insecure|gpg-?check|tls-?verify|ssl_?verify|skip.?verif|no-?signature`)
	good := regexp.MustCompile(`gpgcheck=1|--tls-verify=true|"server.insecure": "0"|insecureEdgeTerminationPolicy: Redirect` +
		`|"insecure\\n"` + // only with `tls.verification` of a hardware controller (TRUST-8)
		`|curl .* --insecure --noproxy`) // a host asks itself, and sends nothing
	seen := 0
	err := fs.WalkDir(bootwright.Files, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || strings.Contains(file, "/tests/") || strings.HasSuffix(file, ".md") {
			return err
		}
		text, err := fs.ReadFile(bootwright.Files, file)
		for line := range strings.Lines(string(text)) {
			if !setting.MatchString(line) {
				continue
			}
			if seen++; !good.MatchString(line) {
				t.Errorf("%s: %s", file, line)
			}
		}
		return err
	})
	if err != nil || seen < 6 {
		t.Error("only", seen, "places", err)
	}
}

// An image of an add-on has a name that always means the same content.
//
// Proves: TRUST-14
func TestTheImagesOfAddons(t *testing.T) {
	set, err := Load(bootwright.Files, bootwright.Files)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for name, addon := range set.Addons {
		for _, in := range addon.Inputs.Values {
			if !strings.HasSuffix(in.Name, "Image") {
				continue
			}
			seen++
			for image, good := range map[string]bool{
				"registry.example.com:5000/a/b@sha256:" + strings.Repeat("0a", 32): true, "docker.io/library/redis": false,
				"registry.example.com:5000/a/b": false, "docker.io/library/redis:latest": false,
			} {
				if in.Schema.Pattern == nil || in.Schema.Pattern.MatchString(image) != good {
					t.Errorf("%s: `%s` takes %s: %v", name, in.Name, image, !good)
				}
			}
		}
	}
	if seen < 3 {
		t.Error("only", seen, "images")
	}
}

// Whether a part says the right thing, only a person can judge.
//
// Proves: ADDONS-22, EXTENSIONS-31, HANDOVER-14
func TestThePartsOfEachReadme(t *testing.T) {
	for pattern, parts := range map[string][]string{
		"extensions/*/README.md": {"What it supports", "What it needs", "Owner mark", "Without Bootwright", "What `destroy` leaves", "Vendor tools and APIs", "Not proved yet"},
		"addons/*/README.md":     {"What must exist before", "Without Bootwright", "Owner mark and removal"},
	} {
		files, err := fs.Glob(bootwright.Files, pattern)
		if err != nil || len(files) < 9 {
			t.Fatal(files, err)
		}
		for _, file := range files {
			text, err := fs.ReadFile(bootwright.Files, file)
			for _, part := range parts {
				if err != nil || !strings.Contains(string(text), "\n## "+part+"\n") {
					t.Errorf("%s has no part `%s`, %v", file, part, err)
				}
			}
		}
	}
}
