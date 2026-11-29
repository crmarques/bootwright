//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

type descriptionPolicyCapabilities struct {
	testLifecycleCapabilities
	definition reconciliation.BlockDefinition
}

func (c descriptionPolicyCapabilities) Resolve(string, string) (lifecycle.Capability, bool) {
	return descriptionPolicyPlanner{definition: c.definition}, true
}

type descriptionPolicyPlanner struct {
	lifecycle.Capability
	definition reconciliation.BlockDefinition
}

func (p descriptionPolicyPlanner) Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	return lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{p.definition}}, nil
}

func (descriptionPolicyPlanner) Claimed(catalog api.Catalog) []string {
	var identities []string
	for _, object := range catalog.Objects() {
		identities = append(identities, object.Identity())
	}
	return identities
}

func TestDescriptionSourceProofThroughCLI(t *testing.T) {
	t.Parallel()
	_, repository, input, root := contextFixture(t)
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	definition := exitPlan(t).Blocks[0].BlockDefinition
	definition.Family = string(api.ArtifactServer)
	deps.Lifecycle = lifecycleDependencies{
		Workspace: repository, Host: testLifecycleHost{}, Guard: testLifecycleGuard{},
		Selection: deps.Selection, Confirmer: deps.Confirmer, Capabilities: descriptionPolicyCapabilities{definition: definition},
	}
	services := assembleServices(deps)
	path := filepath.Join(input, "network.yaml")
	const network = "apiVersion: bootwright.io/v1alpha1\nkind: Network\nmetadata: {name: test-network}\nspec:\n  provided: true\n  ipv4: {cidr: 198.51.100.0/24}\n  description: "
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(network+text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("old-private-text\n")
	contextRun(t, services, 0, "context", "init", "--name", "alpha", "--input-dir", input)
	plan, err := reconciliation.NewPlan(reconciliation.Apply, []reconciliation.BlockDefinition{definition})
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.MutateLifecycle(t.Context(), "alpha", func(tx lifecycle.Transaction) error {
		store := operationstore.New(tx.Operations(), tx.Logs(), exitStamp)
		id := "op-" + strings.Repeat("01", 16)
		registerDoneUnder(t.Context(), t, store, tx.Identity().Revision, inputDigestOf(tx.Inputs()), id, "", plan, definition.ID)
		operation, err := store.ReadOperation(t.Context(), id)
		if err != nil {
			return err
		}
		operation.AutomationDigest = (automationDigest{}).CatalogDigest()
		if err := store.UpdateOperation(t.Context(), operation); err != nil {
			return err
		}
		return tx.PublishEvidence(t.Context(), []byte(`{"version":1,"operation":"applied","ownership":"retained"}`+"\n"))
	}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []struct {
		text   string
		proved bool
	}{
		{"new-private-text\n", true},
		{"new-private-text\n# another source edit\n", false},
	} {
		write(candidate.text)
		contextRun(t, services, 0, "context", "update", "--name", "alpha", "--input-dir", input, "--yes")
		before := stateFingerprint(t, root)
		out, stderr := contextRun(t, services, 0, "diff", "--context", "alpha", "--update-policy", "--output", "json")
		var envelope struct {
			Result struct {
				Proved  bool     `json:"descriptionSourceProved"`
				Verdict string   `json:"verdict"`
				Reasons []string `json:"reasons"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatal(err)
		}
		result := envelope.Result
		if result.Proved != candidate.proved || result.Verdict != "blocked" ||
			!slices.Contains(result.Reasons, "execution-disabled") ||
			slices.Contains(result.Reasons, "source-change-unproved") == candidate.proved {
			t.Fatalf("unexpected inspection, want proof %v: %s", candidate.proved, out)
		}
		if strings.Contains(out+stderr, "private-text") || !sameFingerprints(before, stateFingerprint(t, root)) {
			t.Fatal("inspection disclosed a description or changed the stored state")
		}
	}
}
