//go:build linux && amd64

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

func TestAnObjectGatewayConsumerBesideAnExternalDNSServerPlans(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	copySources(t, exampleDirectory(t, "lab-compact-df"), root)
	external := "apiVersion: bootwright.io/v1alpha1\nkind: DNSServer\nmetadata:\n  name: site-dns\n\nspec:\n  management: external\n  address: 198.51.100.53\n"
	if err := os.WriteFile(filepath.Join(root, "infra", "components", "site-dns.yaml"), []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	sources, err := (inputfs.Reader{}).Read(context.Background(), []string{root})
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	state, _ := compileAcceptance(t, sources)
	definitions := productionDefinitions(t, state, "lab-compact-df")
	consumer := ceph.ConsumerBlockID("compact-storage")
	_, err = reconciliation.ResolveRequirements(definitions)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "records.plan-invalid" ||
		reported[0].Message != "lifecycle block "+consumer+" of CephConsumer/compact-storage requires DNSServer/site-dns from its managed-service family through spec.dataFoundation.objectGatewayRef, which no block in this plan realizes" {
		t.Fatalf("a missing target refuses %+v", reported)
	}
	resolved, outside, err := reconciliation.ResolveRequirementsBeside(definitions, lifecycle.ExternalTargets(state.Effective()))
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if !slices.Equal(outside, []reconciliation.ObjectRef{{Kind: "DNSServer", Object: "site-dns"}}) {
		t.Fatalf("the plan shows %v as external, want only DNSServer/site-dns", outside)
	}
	ordered, err := lifecycle.DependOnController(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}), resolved)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	plan, err := reconciliation.NewPlan(reconciliation.Apply, ordered)
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	block, found := plan.Block(consumer)
	if !found {
		t.Fatalf("the plan holds no %s", consumer)
	}
	managed := false
	for _, dependency := range block.Dependencies {
		if strings.Contains(dependency, "site-dns") {
			t.Fatalf("the consumer waits for the external DNSServer through %s", dependency)
		}
		if dependency, ok := plan.Block(dependency); ok && dependency.Kind == "DNSServer" && dependency.Object == "lab-dns" {
			managed = true
		}
	}
	if !managed {
		t.Fatalf("the consumer no longer waits for the managed DNSServer: %v", block.Dependencies)
	}
	if !slices.ContainsFunc(plan.Blocks, func(block reconciliation.Block) bool { return block.Kind == "CephObjectGateway" }) {
		t.Fatal("the fixture plans no object gateway")
	}
}

func TestAnApplyPreviewNamesTheExternalTargetsNoStepWaitsFor(t *testing.T) {
	t.Parallel()
	sources := exampleDirectory(t, "lab-compact-df")
	base, err := filepath.Abs(examplePath(t, "lab-compact-df"))
	if err != nil {
		t.Fatal(err)
	}
	external := "apiVersion: bootwright.io/v1alpha1\nkind: DNSServer\nmetadata:\n  name: site-dns\n\nspec:\n  management: external\n  address: 198.51.100.53\n"
	sources.Files = append(sources.Files, desiredstate.NewSourceFile(filepath.Join(base, "infra", "components", "site-dns.yaml"), []byte(external)))
	services, _ := productionSourcesContext(t, "lab-compact-df", "lab-compact-df", sources)
	out, errOut := contextRun(t, services, 4, "apply", "--dry-run", "--context", "lab-compact-df")
	if !strings.Contains(strings.Join(strings.Fields(out), " "), "DNSServer/site-dns, run outside this context; no step waits for them") {
		t.Fatalf("the preview does not name the external DNSServer:\n%s\n%s", out, errOut)
	}
	plain, _ := contextRun(t, services, 4, "apply", "--dry-run", "--context", "lab-compact-df", "--output", "json")
	if strings.Contains(plain, "site-dns") {
		t.Fatalf("the structured preview gained the external target:\n%s", plain)
	}
}
