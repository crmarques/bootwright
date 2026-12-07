package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/cli"
)

// The composition root supplies the linked runtime and the digest of the
// automation the executable embeds, which version prints as its dependency
// bundle (D100).
func TestCompositionSuppliesRuntimeBuildInformation(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("version exit = %d, stderr = %q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("version stderr = %q", stderr.String())
	}
	for _, line := range []string{
		"Go                   " + runtime.Version() + "\n",
		"Target               " + runtime.GOOS + "/" + runtime.GOARCH + "\n",
		"Dependency bundle    sha256:" + ansible.Digest() + "\n",
	} {
		if !strings.Contains(stdout.String(), line) {
			t.Fatalf("version %q does not contain linked runtime %q", stdout.String(), line)
		}
	}
}

// TestCompositionIdentifiesTheBuild proves the linked stamp only completes what
// the release build left empty, so an injected identity is never overwritten by
// the toolchain's view of the tree that produced it.
func TestCompositionIdentifiesTheBuild(t *testing.T) {
	t.Parallel()
	stamp := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.2.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "1111111111111111111111111111111111111111"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	tests := []struct {
		name     string
		injected cli.BuildInfo
		stamp    *debug.BuildInfo
		want     cli.BuildInfo
	}{
		{
			name:  "unstamped build takes the linked identity",
			stamp: stamp,
			want:  cli.BuildInfo{Version: "v0.2.0", Commit: "1111111111111111111111111111111111111111", Source: "modified"},
		},
		{
			name:     "injected identity wins",
			injected: cli.BuildInfo{Version: "v1.0.0", Commit: "2222222", Source: "clean"},
			stamp:    stamp,
			want:     cli.BuildInfo{Version: "v1.0.0", Commit: "2222222", Source: "clean"},
		},
		{
			name:  "unpublished module version and clean tree",
			stamp: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "false"}}},
			want:  cli.BuildInfo{Source: "clean"},
		},
		{
			name: "a local development build records the modified stamp",
			stamp: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "1111111111111111111111111111111111111111"},
				{Key: "vcs.modified", Value: "true"},
			}},
			want: cli.BuildInfo{Version: "devel+1111111111111111111111111111111111111111.dirty", Commit: "1111111111111111111111111111111111111111", Source: "modified"},
		},
		{
			name: "no linked stamp identifies nothing",
			want: cli.BuildInfo{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := stampedBuildInformation(test.injected, test.stamp); got != test.want {
				t.Fatalf("build information = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestCompositionWiresEveryApplicationCommand(t *testing.T) {
	t.Parallel()
	services := isolatedServices(t)
	commandsWithSyntheticInputs := [][]string{
		{"validate", "--input-dir", filepath.Join(t.TempDir(), "missing.yaml")},
		{"context", "init", "--name", "example", "--input-dir", "inputs"},
		{"context", "update", "--name", "example", "--input-dir", "inputs"},
		{"context", "use", "--name", "example"},
		{"context", "list"},
		{"context", "current"},
		{"context", "delete", "--name", "example", "--purge"},
		{"catalog", "add-ons", "list"},
		{"secret", "set", "--name", "example", "--value-file", "secret.bin"},
		{"secret", "generate"},
		{"secret", "check"},
		{"secret", "list"},
		{"secret", "info"},
		{"secret", "show", "--name", "example", "--part", "value"},
		{"secret", "delete", "--name", "example"},
		{"secret", "encryption", "init"},
		{"secret", "encryption", "status"},
		{"secret", "encryption", "rotate"},
		{"catalog", "media", "add", "--name", "example.iso", "--from-file", "source.iso"},
		{"catalog", "media", "list"},
		{"catalog", "media", "delete", "--name", "example.iso"},
		{"validate"},
		{"apply", "--dry-run"},
		{"apply", "--dry-run", "--stage", "clusters"},
		{"apply", "--dry-run", "--stage", "add-ons"},
		{"apply", "--dry-run"},
		{"destroy", "--dry-run"},
		{"status"},
		{"render", "effective", "--input-dir", "inputs", "--output-dir", "artifacts"},
		{"render", "effective"},
		{"render", "installer"},
		{"render", "storage"},
		{"apply"},
		{"destroy"},
		{"machine", "list"},
		{"machine", "info"},
		{"machine", "rsh", "--name", "example"},
		{"machine", "exec", "--name", "example", "--", "--help"},
		{"machine", "start", "--name", "example"},
		{"machine", "stop", "--name", "example", "--yes"},
		{"machine", "restart", "--name", "example", "--yes"},
		{"machine", "trust"},
		{"cluster", "list"},
		{"cluster", "info"},
		{"cluster", "rsh", "--name", "example"},
		{"cluster", "exec", "--name", "example", "--", "--help"},
		{"cluster", "oc", "--name", "example", "--", "--help"},
		{"cluster", "kubectl", "--name", "example", "--", "--help"},
		{"cluster", "kubeconfig", "--name", "example"},
	}
	for _, args := range commandsWithSyntheticInputs {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runServices(context.Background(), args, &stdout, &stderr, services)
			prefix := "  error  cli.not-implemented\n    bootwright "
			if strings.HasPrefix(strings.Join(args, " "), "validate") && len(args) > 2 || args[0] == "context" && (args[1] == "init" || args[1] == "update") || args[0] == "render" && args[1] == "effective" && len(args) > 2 && args[2] == "--input-dir" {
				prefix = "  error  input.not-found\n"
			} else if args[0] == "context" || args[0] == "secret" || strings.HasPrefix(strings.Join(args, " "), "validate") || strings.HasPrefix(strings.Join(args, " "), "apply --dry-run") && (len(args) == 2 || args[3] == "clusters") ||
				args[0] == "plan" || args[0] == "status" || args[0] == "apply" || args[0] == "destroy" ||
				args[0] == "machine" || args[0] == "cluster" && (args[1] == "kubeconfig" || args[1] == "oc" || args[1] == "kubectl" || args[1] == "rsh" || args[1] == "exec" || args[1] == "list" || args[1] == "info") ||
				args[0] == "render" && len(args) > 1 && args[1] == "effective" {
				prefix = "  error  context.state\n"
			}
			if args[0] == "context" && args[1] == "list" {
				if code != 0 || stderr.Len() != 0 {
					t.Fatalf("empty list: %d %s %s", code, stdout.String(), stderr.String())
				}
				return
			}
			if strings.Join(args, " ") == "catalog add-ons list" {
				if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "nmstate") {
					t.Fatalf("built-in list: %d %s %s", code, stdout.String(), stderr.String())
				}
				return
			}
			want := refusalStatus(args[0])
			if (args[0] == "machine" || args[0] == "cluster") && (args[1] == "rsh" || args[1] == "exec") {
				want = 255
			}
			if code != want || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), prefix) {
				t.Fatalf("composition result: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestComposedExplicitValidationIsContextFree(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("input admission is qualified for linux/amd64")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	input := filepath.Join(root, "environment.yaml")
	content := []byte(serviceEnvironment + "\n---\n" + serviceHost)
	if err := os.WriteFile(input, content, 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(home, "store")
	repository := testRepository(state)
	services := testServices(t, repository, state)
	for _, args := range [][]string{
		{"validate", "--input-dir", input, "--context", "missing"},
		{"validate", "--input-dir", input, "--context", "missing", "--output", "json"},
	} {
		var out, errOut bytes.Buffer
		if code := runServices(context.Background(), args, &out, &errOut, services); code != 0 || errOut.Len() != 0 {
			t.Fatalf("explicit validation: %d %s %s", code, out.String(), errOut.String())
		}
		if args[len(args)-1] == "json" {
			var envelope struct {
				OK     bool
				Result struct {
					Counts struct{ FilesSeen, ObjectsDecoded int }
				}
				Diagnostics []any
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || !envelope.OK || envelope.Result.Counts.FilesSeen != 1 || envelope.Result.Counts.ObjectsDecoded != 2 || len(envelope.Diagnostics) != 0 {
				t.Fatalf("complete compiler result %s: %v", out.String(), err)
			}
		} else if out.String() != "  ✓ Desired state is valid (files seen: 1, objects decoded: 2)\n" {
			t.Fatal(out.String())
		}
	}
	for _, args := range [][]string{{"validate", "--context", "missing"}, {"render", "effective", "--context", "missing"}} {
		var out, errOut bytes.Buffer
		if code := runServices(context.Background(), args, &out, &errOut, services); code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), "context.state") {
			t.Fatal("absent context failed without a typed state diagnostic", code, out.String(), errOut.String())
		}
	}
	for _, args := range [][]string{{"version"}, {"validate", "--input-dir", input, "--help"}, {"__bootwright_complete", "validate", ""}, {"validate", "--input-dir", input, "--unknown"}} {
		var out, errOut bytes.Buffer
		runServices(context.Background(), args, &out, &errOut, services)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatal("read-only composition created workspace state", entries, err)
	}
	got, err := os.ReadFile(input)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("validation modified input")
	}
}

func TestComposedValidationPreservesTypedInputFailures(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("input admission is qualified for linux/amd64")
	}
	var out, errOut bytes.Buffer
	path := filepath.Join(t.TempDir(), "missing.yaml")
	code := run(context.Background(), []string{"validate", "--input-dir", path, "--output", "json"}, &out, &errOut)
	var envelope struct {
		OK          bool
		Result      any
		Diagnostics []struct {
			Code   string
			Source struct{ Path string }
		}
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || code != 1 || errOut.Len() != 0 || envelope.OK || envelope.Result != nil || len(envelope.Diagnostics) != 1 || envelope.Diagnostics[0].Code != "input.not-found" || envelope.Diagnostics[0].Source.Path != path {
		t.Fatalf("typed input failure: %d %s %s %v", code, out.String(), errOut.String(), err)
	}
}

func refusalStatus(command string) int {
	if cli.RefusedBeforeStart(command) {
		return 4
	}
	return 1
}
