//go:build linux && amd64

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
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

func (descriptionPolicyPlanner) Contract() capability.Contract { return capability.Contract{} }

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

func TestInertUpdatePolicyThroughCLI(t *testing.T) {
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
	const network = "apiVersion: bootwright.io/v1alpha1\nkind: Network\nmetadata: {name: test-network}\nspec:\n  provided: true\n  sites: [west]\n  ipv4: {cidr: 198.51.100.0/24}\n  description: "
	const site = "  - name: west\n    description: old-private-text\n"
	const otherSite = "  - name: east\n    description: old-private-text\n"
	const changedSite = "  - name: west\n    description: new-private-text\n"
	write := func(file, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(input, file), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("environment.yaml", syntheticEnvironment+"  sites:\n"+site+otherSite)
	write("network.yaml", network+"old-private-text\n")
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
		name, networkValue, sites, rule string
	}{
		{"network", "new-private-text\n", site + otherSite, lifecycle.NetworkDescriptionRule},
		{"comment", "new-private-text\n# another source edit\n", site + otherSite, ""},
		{"site named west", "old-private-text\n", changedSite + otherSite, "environment.site-description"},
		{"reordered sites", "old-private-text\n", otherSite + changedSite, ""},
		{"two descriptions", "new-private-text\n", changedSite + otherSite, ""},
	} {
		write("environment.yaml", syntheticEnvironment+"  sites:\n"+candidate.sites)
		write("network.yaml", network+candidate.networkValue)
		contextRun(t, services, 0, "context", "update", "--name", "alpha", "--input-dir", input, "--yes")
		before := stateFingerprint(t, root)
		out, stderr := contextRun(t, services, 0, "diff", "--context", "alpha", "--update-policy", "--output", "json")
		var envelope struct {
			Result struct {
				Changes []struct{ Rule string } `json:"changes"`
				Verdict string                  `json:"verdict"`
				Reasons []string                `json:"reasons"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatal(err)
		}
		result := envelope.Result
		if result.Verdict != "inert" || len(result.Reasons) != 0 {
			t.Fatalf("%s: expected inert policy: %s", candidate.name, out)
		}
		for _, change := range result.Changes {
			if change.Rule == "" || candidate.rule != "" && change.Rule != candidate.rule {
				t.Fatalf("%s: unexpected rule: %s", candidate.name, out)
			}
		}
		if candidate.rule == "environment.site-description" {
			human, humanErr := contextRun(t, services, 0, "diff", "--context", "alpha", "--update-policy")
			if !strings.Contains(human, "environment.site-description") ||
				!strings.Contains(human, "spec.sites[west].description") || strings.Contains(human+humanErr, "private-text") {
				t.Fatalf("unexpected site inspection: %s%s", human, humanErr)
			}
		}
		diff, _ := contextRun(t, services, 0, "diff", "--context", "alpha")
		if !strings.Contains(diff, "records the selected revision with zero steps") || strings.Contains(diff, "bootwright destroy") {
			t.Fatalf("%s: ordinary diff reports the wrong admission: %s", candidate.name, diff)
		}
		if strings.Contains(out+stderr, "private-text") || !sameFingerprints(before, stateFingerprint(t, root)) {
			t.Fatal("inspection disclosed a description or changed the stored state")
		}
	}
}
