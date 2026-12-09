package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// A completed apply holds as effect material every Secret its blocks
// reference other than an access credential they present, under the binding
// its operation names, and a context at rest is no registration.
func TestSecretHoldsNameTheEffectMaterialACompletedApplyBound(t *testing.T) {
	t.Parallel()
	alpha := definition("alpha")
	alpha.Request = json.RawMessage(`{"credentialsRef":"bmc","name":"alpha","passphraseRef":"passphrase"}`)
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha})
	h.capability.secrets = []string{"bmc", "passphrase"}
	h.capability.access = map[string][]string{"alpha": {"bmc"}}
	h.binder.material = map[string]secrets.Material{"bmc": password("first"), "passphrase": password("disk")}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("%#v", diagnostics.Of(err))
	}
	applied, _ := durableOperation(t, h)
	holds, err := h.service.SecretHolds(context.Background(), testContextName)
	if err != nil {
		t.Fatal(err)
	}
	if holds.Registering || len(holds.Bindings) != 1 || holds.Bindings[0].Binding != applied.Bindings[0] || holds.Bindings[0].All ||
		!slices.Equal(holds.Bindings[0].Secrets, []string{"passphrase"}) || holds.Bindings[0].Operation != "the apply "+applied.ID+" (done)" {
		t.Fatalf("holds = %+v, want the passphrase alone under %v", holds, applied.Bindings)
	}
}

// A binding holds only what its blocks class as effect material: an access
// credential they present and a trust anchor they verify against renew and
// are replaced freely, and a reference a capability leaves unclassified is
// held as effect material.
func TestSecretHoldsCoverEffectMaterialAlone(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		unclassified []string
		held         []string
	}{
		"classified":   {held: []string{"passphrase"}},
		"unclassified": {unclassified: []string{"known-hosts"}, held: []string{"known-hosts", "passphrase"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			alpha := definition("alpha")
			alpha.Request = json.RawMessage(`{"knownHostsRef":"known-hosts","name":"alpha","passphraseRef":"passphrase","privateKeyRef":"host-key"}`)
			h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha})
			h.capability.secrets = []string{"host-key", "known-hosts", "passphrase"}
			h.capability.access = map[string][]string{"alpha": {"host-key"}}
			h.capability.anchors = map[string][]string{"alpha": {"known-hosts"}}
			h.capability.unclassified = map[string][]string{"alpha": tc.unclassified}
			h.binder.material = map[string]secrets.Material{"host-key": password("key"), "known-hosts": password("pin"), "passphrase": password("disk")}
			if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
				t.Fatalf("%#v", diagnostics.Of(err))
			}
			holds, err := h.service.SecretHolds(context.Background(), testContextName)
			if err != nil {
				t.Fatal(err)
			}
			if len(holds.Bindings) != 1 || holds.Bindings[0].All || !slices.Equal(holds.Bindings[0].Secrets, tc.held) {
				t.Fatalf("holds = %+v, want %v alone", holds, tc.held)
			}
		})
	}
}

// The holds of a lineage at rest name each presenting step whose capability
// declares no leaf for a Secret it holds, and the smallest take-back that
// frees it; an unfinished update leaves the lineage not at rest and names the
// apply that finishes it.
func TestSecretHoldsNameLeaflessStepsAndTheTakeBackThatFreesThem(t *testing.T) {
	t.Parallel()
	alpha, bravo := definition("alpha"), definition("bravo")
	alpha.Request = json.RawMessage(`{"name":"alpha","tlsRef":"` + updatedSecret + `"}`)
	bravo.Dependencies = []string{"alpha"}
	bravo.Request = json.RawMessage(`{"name":"bravo","tlsRef":"` + updatedSecret + `"}`)
	h := newPlannedHarness(t, []reconciliation.BlockDefinition{alpha, bravo})
	h.capability.secrets = []string{updatedSecret}
	trackVersions(h)
	script := &leafScript{outcome: map[string]reconciliation.Outcome{"alpha": reconciliation.OutcomeUnknown}}
	withScript(h, map[string][]string{"alpha": {updatedSecret}}, script)
	completeApply(t, h)
	holds, err := h.service.SecretHolds(context.Background(), testContextName)
	if err != nil {
		t.Fatal(err)
	}
	var leafless []string
	for _, hold := range holds.Bindings {
		leafless = append(leafless, hold.Unleafed[updatedSecret]...)
	}
	if !holds.AtRest || holds.Finish != "" || !slices.Equal(leafless, []string{"bravo"}) || !strings.Contains(holds.Exits[updatedSecret], "--object ArtifactServer/bravo") {
		t.Fatalf("holds at rest = %+v, want bravo leafless with a take-back", holds)
	}
	withScript(h, map[string][]string{"alpha": {updatedSecret}, "bravo": {updatedSecret}}, script)
	h.binder.versions[updatedSecret] = "ver-2"
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("the apply over a lost update reply succeeded")
	}
	if holds, err = h.service.SecretHolds(context.Background(), testContextName); err != nil || holds.AtRest || holds.Finish != "bootwright apply --context "+testContextName {
		t.Fatalf("holds over an unfinished update = %+v (%v), want the apply that finishes it", holds, err)
	}
}
