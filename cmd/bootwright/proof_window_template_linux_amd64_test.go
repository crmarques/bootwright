package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

var rootDiskBlock = regexp.MustCompile(`(?m)^    rootDisk:\n(?:      .*\n)+`)

// envHaShapeWithEastPreflights copies env-ha-shape with each east node's root
// proved by a Linux preflight under its declared identity.
func envHaShapeWithEastPreflights(t *testing.T) string {
	t.Helper()
	source, err := filepath.Abs(filepath.Join(planningCorpus, "env-ha-shape", "state"))
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	east := filepath.Join("infra", "machines", "ocp-01")
	err = filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(target, relative), 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if filepath.Dir(relative) == east {
			node := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(relative), "machine-"), ".yaml")
			proved := fmt.Sprintf("    rootDisk:\n      linuxPreflight:\n        imageRef: rhel-preflight-boot\n      wwn: \"0x50000000000000%s\"\n      serialNumber: \"EXAMPLE-EAST-%s-ROOT\"\n      sizeBytes: 480103981056\n", node, node)
			if !rootDiskBlock.Match(data) {
				t.Fatalf("%s declares no root disk", relative)
			}
			data = rootDiskBlock.ReplaceAll(data, []byte(proved))
		}
		return os.WriteFile(filepath.Join(target, relative), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	image := "apiVersion: bootwright.io/v1alpha1\nkind: MachineImage\nmetadata:\n  name: rhel-preflight-boot\n\nspec:\n  bootMedia: local-media:rhel-9.8-x86_64-boot.iso\n  checksum: '" + strings.Repeat("0123456789abcdef", 4) + "'\n"
	if err := os.WriteFile(filepath.Join(target, "infra", "os", "rhel-preflight-boot.yaml"), []byte(image), 0o644); err != nil {
		t.Fatal(err)
	}
	return target
}

// The ha-reference shape with the east cluster's nodes proved by Linux
// preflights freezes one proof window per east node, naming east's
// installation, whose BMC media keys the window spans, and no window on the
// west installation (specs/state-reconciliation.md, Proof windows).
func TestTheEnvHaShapeFreezesTheEastPreflightsIntoTheirInstallationsWindow(t *testing.T) {
	t.Parallel()
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{envHaShapeWithEastPreflights(t)})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _, err := compiledAcceptance(sources)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	frozen, err := lifecycle.PlanOffline(context.Background(), inventoriedCapabilities(t), offlineOptions(), lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: "env-ha-shape"}, state, nil)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	install, found := frozen.Plan.Block(agentinstall.InstallBlockID("ocp-east"))
	if !found || len(reconciliation.SpannedClaims(install.BlockDefinition)) == 0 {
		t.Fatalf("east's installation %+v spans no claim", install)
	}
	var group []string
	for _, block := range frozen.Plan.Blocks {
		window := block.ProofWindow
		if window == nil {
			continue
		}
		request, err := diskdiscovery.DecodeDiscoveryRequest(block.Request)
		if err != nil || request.Agent == nil || request.Agent.ProofLifetimeSeconds != diskdiscovery.AgentProofLifetimeSeconds || window.LifetimeSeconds != diskdiscovery.AgentProofLifetimeSeconds {
			t.Fatalf("preflight %s freezes the lifetime %d beside its request %+v (%v)", block.ID, window.LifetimeSeconds, request.Agent, err)
		}
		if window.Dependent != install.ID || !slices.Contains(install.Dependencies, block.ID) {
			t.Fatalf("preflight %s names %s, want east's installation %s", block.ID, window.Dependent, install.ID)
		}
		group = append(group, block.Object)
	}
	if !slices.Equal(group, []string{"ocp-east-01", "ocp-east-02", "ocp-east-03"}) {
		t.Fatalf("east's proof window group = %v", group)
	}
}
