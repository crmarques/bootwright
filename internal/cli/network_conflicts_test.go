package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Proves: NETWORKS-35, NETWORKS-19
func TestLifecycleValidate(t *testing.T) {
	ctx := t.Context()
	g := newGoldenRun(t)
	for _, variant := range []string{"base", "installer", "external", "gateway"} {
		tmp := t.TempDir()
		if err := os.CopyFS(tmp, os.DirFS("../../examples/cloud-platform/input-files")); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(tmp, "clusters/hub-east/cluster.yaml")
		if variant == "gateway" {
			file = filepath.Join(tmp, "infra/network-configs/machine-east-virtual.yaml")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		input := string(b)
		if variant == "installer" || variant == "external" {
			input = strings.Replace(input, "address: 192.0.2.76", "address: 192.0.2.88", 1)
			if variant == "external" {
				input = strings.ReplaceAll(input, "        address: ", "        source:\n          type: external\n        address: ")
			}
		} else if variant == "gateway" {
			input = strings.Replace(input, "next-hop-address: 192.0.2.65", "next-hop-address: 203.0.113.1", 1)
		}
		if variant != "base" && string(b) == input {
			t.Fatal("no change")
		}
		if err = os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		g.out.Reset()
		code := g.app.Run(ctx, []string{"validate", "--from-dir", tmp, "-o", "json"})
		if (variant == "base" && code != 0) || (variant != "base" && code != 3) {
			t.Errorf("unexpected validation outcome for %s", variant)
		}
		t.Log("validate", variant, "exit", code, "address conflict", strings.Contains(g.out.String(), "address already assigned"))
	}
}
