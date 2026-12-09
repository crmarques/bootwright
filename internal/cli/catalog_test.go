package cli

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func TestOnlyTheTrustStoreCommandNamesAFlagForTrust(t *testing.T) {
	root, err := newCommandTree(New(Config{}))
	if err != nil {
		t.Fatal(err)
	}
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		path := strings.TrimPrefix(command.CommandPath(), "bootwright ")
		command.LocalFlags().VisitAll(func(flag *pflag.Flag) {
			if strings.Contains(flag.Name, "trust") && path != "machine trust" {
				t.Errorf("%s --%s names trust but does not write the trust store", path, flag.Name)
			}
		})
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(root)
}

func TestPublicCatalog(t *testing.T) {
	expected := map[string]string{
		"context init": "dry-run file input-dir name", "context update": "dry-run file input-dir name yes", "context use": "name", "context list": "", "context current": "short", "context delete": "allow-orphans name purge yes",
		"catalog add-ons list": "", "catalog add-ons info": "name",
		"secret set": "certificate-file name password-file password-stdin private-key-file public-key-file username value-file value-stdin yes", "secret generate": "name renew yes", "secret check": "", "secret list": "", "secret info": "name", "secret show": "name part", "secret delete": "name yes",
		"secret encryption init": "", "secret encryption status": "", "secret encryption rotate": "yes",
		"catalog artifact add": "from-file name origin-url sha256 size", "catalog artifact list": "", "catalog artifact show": "name", "catalog artifact delete": "name yes", "catalog artifact purge": "dry-run force yes",
		"catalog media add": "from-file from-url from-url-file name sha256 yes", "catalog media list": "checksums", "catalog media delete": "name yes", "catalog media purge": "dry-run force yes",
		"validate": "input-dir",
		"status":   "paths", "history": "cursor failed operation", "logs": "attempt follow install operation raw resolution run step", "diff": "exit-code observe output-dir tool update-policy", "render effective": "input-dir origins output-dir sensitive", "render acquisitions": "input-dir", "render installer": "clusters sensitive", "render storage": "clusters", "apply": "authorize clusters dry-run expect-plan keep-going machines parallelism stage until yes", "destroy": "authorize clusters dry-run expect-plan from-stage keep-going object parallelism unregistered yes",
		"machine check": "name", "machine disk-check": "serial-number size-bytes wwn", "machine list": "clusters power-status short", "machine info": "name", "machine rsh": "name", "machine cp": "name overwrite",
		"machine exec": "name shell sudo var", "machine discover": "dry-run name stage yes", "machine enroll": "dry-run name yes", "machine inventory": "name", "machine start": "name", "machine stop": "force name yes", "machine restart": "force name yes", "machine media eject": "name yes", "machine bmc restart": "name yes", "machine media status": "name", "machine trust": "dry-run expect host-public-key-file name referenced-secret replace yes", "install": "dry-run verify yes", "rebind-host": "machine-id product-uuid recorded-host-retired root-uuid yes", "uninstall": "discard-unreadable dry-run keep-packages yes",
		"cluster update-admin-creds": "login name yes", "cluster sign-on suspend": "name yes", "cluster sign-on resume": "name yes", "cluster list": "", "cluster info": "name object-user secrets", "cluster rsh": "name node", "cluster exec": "name node shell sudo var", "cluster oc": "name", "cluster kubectl": "name", "cluster kubeconfig": "name", "cluster keyring": "client name",
		"policy set": "dry-run file", "policy show": "", "policy delete": "yes", "policy permissions": "",
		"version": "", "catalog schema": "format", "sbom": "format", "explain": "code", "help": "", "completion bash": "no-descriptions", "completion zsh": "no-descriptions", "completion fish": "no-descriptions", "completion powershell": "no-descriptions",
	}
	root, err := newCommandTree(New(Config{}))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		if command.Hidden {
			return
		}
		if command.Runnable() {
			path := strings.TrimPrefix(command.CommandPath(), "bootwright ")
			var flags []string
			command.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
				flags = append(flags, flag.Name)
				wantShort := ""
				if flag.Name == "file" {
					wantShort = "f"
				}
				if flag.Shorthand != wantShort {
					t.Errorf("%s --%s shorthand %q", path, flag.Name, flag.Shorthand)
				}

			})
			slices.Sort(flags)
			found[path] = strings.Join(flags, " ")
		}
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(root)
	if !reflect.DeepEqual(found, expected) {
		t.Errorf("public catalog mismatch\ngot %#v\nwant %#v", found, expected)
	}
	var globals []string
	root.PersistentFlags().VisitAll(func(flag *pflag.Flag) { globals = append(globals, flag.Name) })
	if strings.Join(globals, " ") != "ascii color context detail help output progress ssh-ask-password ssh-ask-sudo-password ssh-id-file ssh-user ssh-user-for-provisioned width" {
		t.Errorf("global flags: %v", globals)
	}
	for short, name := range map[string]string{"h": "help", "o": "output"} {
		flag := root.PersistentFlags().ShorthandLookup(short)
		if flag == nil || flag.Name != name {
			t.Errorf("missing -%s shorthand for --%s", short, name)
		}
	}
	for _, expected := range []struct {
		name, initial string
		values        []string
	}{
		{"output", "text", []string{"text", "json", "yaml"}},
		{"color", "auto", []string{"auto", "always", "never"}},
		{"progress", "auto", []string{"auto", "always", "never"}},
		{"detail", "compact", []string{"compact", "full"}},
		{"width", "0", nil}, {"ascii", "false", nil},
	} {
		flag := root.PersistentFlags().Lookup(expected.name)
		if flag == nil || flag.DefValue != expected.initial || !slices.Equal(flag.Annotations["bootwright.enum"], expected.values) {
			t.Errorf("global --%s: %#v", expected.name, flag)
		}
	}
}

func TestCatalogFlagSpellingsFollowTheSelectorRules(t *testing.T) {
	checked := 0
	for _, spec := range commandCatalog() {
		own := strings.Fields(spec.path)[0]
		for _, flag := range spec.flags {
			checked++
			if flag.name == own+"s" {
				t.Errorf("%s has --%s, the plural of its own noun; --name selects its own instances", spec.path, flag.name)
			}
			names := strings.Contains(strings.ToLower(flag.help), "only") && strings.Contains(strings.ToLower(flag.help), "name")
			if names && flag.name != "short" {
				t.Errorf("%s has --%s printing names only; --short is the one flag that does", spec.path, flag.name)
			}
		}
	}
	if checked < 100 {
		t.Fatalf("read %d flags; the catalog has changed shape", checked)
	}
	for path, flags := range map[string][]string{"machine trust": {"name"}, "machine list": {"clusters", "short"}, "context current": {"short"}} {
		for _, want := range flags {
			if !slices.ContainsFunc(specFor(path).flags, func(flag flagSpec) bool { return flag.name == want }) {
				t.Errorf("%s lacks --%s", path, want)
			}
		}
	}
}

func TestRootHelpGroupsListEveryTopLevelCommandOnce(t *testing.T) {
	top := map[string]bool{}
	for _, spec := range commandCatalog() {
		top[strings.Fields(spec.path)[0]] = true
	}
	listed := map[string]int{}
	for _, group := range rootHelpGroups {
		for _, name := range group.names {
			listed[name]++
		}
	}
	for name := range top {
		if listed[name] != 1 {
			t.Errorf("top-level command %q is listed %d times in the root help groups", name, listed[name])
		}
	}
	for name := range listed {
		if !top[name] {
			t.Errorf("root help names %q, which the catalog does not list", name)
		}
	}
}

func TestPresentationCommandsCarryNoApplicationDispatch(t *testing.T) {
	for _, spec := range commandCatalog() {
		if spec.presentation && spec.invoke != nil {
			t.Errorf("%s: a presentation command carries an application dispatch", spec.path)
		}
	}
}
