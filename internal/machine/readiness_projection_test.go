package machine

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func TestHostReadinessOrdersPreparationsBeforeTheMainFirewall(t *testing.T) {
	machine := string(api.Machine)
	hold := reconciliation.ObjectRef{Kind: string(api.ArtifactServer), Object: "media", Family: "served"}
	definitions := []reconciliation.BlockDefinition{
		{ID: "firewall", Kind: machine, Object: "guest", Family: FirewallFamily},
		{ID: "install", Kind: machine, Object: "guest", Family: InstallFamily, Requires: []reconciliation.ObjectRef{hold}},
		{ID: "access-b", Kind: machine, Object: "guest", Family: EnrollmentFamily},
		{ID: "access-a", Kind: machine, Object: "guest", Family: EnrollmentFamily},
		{ID: "firewall-early", Kind: machine, Object: "guest", Family: "firewall-block", Provides: []reconciliation.Provision{
			{Kind: machine, Object: "guest", Name: FirewallPrepared},
		}},
		{ID: "other", Kind: machine, Object: "other", Family: ProvidedTimeFamily},
		{ID: "irrelevant", Kind: machine, Object: "guest", Family: "not-a-readiness-step"},
		{ID: "unrelated", Kind: string(api.ArtifactServer), Object: "media", Family: InstallFamily},
	}
	readiness := HostReadinessOf(definitions)
	steps := readiness["guest"].Steps
	var order []string
	for _, step := range steps {
		order = append(order, step.Block)
	}
	want := []string{"access-a", "access-b", "install", "firewall-early", "firewall"}
	if len(readiness) != 2 || readiness["guest"].Machine != "guest" || !slices.Equal(order, want) {
		t.Fatalf("readiness = %+v, want guest steps %v and a separate peer", readiness, want)
	}
	definitions[1].Requires[0].Object = "other"
	if steps[2].Sources[0] != hold || steps[3].Provision.Family != FirewallPrepared ||
		steps[3].Class != ReadinessMustPrecede || steps[4].Class != ReadinessMayFollow {
		t.Fatalf("step ownership, precedence or source changed: %+v", steps)
	}
}

func TestMACDifferenceCapsEachListAndRefusesUnprovedAddresses(t *testing.T) {
	wants := []string{"02:00:00:00:00:01", "02:00:00:00:00:02", "02:00:00:00:00:03", "02:00:00:00:00:04", "02:00:00:00:00:05", "02:00:00:00:00:06"}
	seen := []string{"02:00:00:00:00:06", "02:00:00:00:00:07"}
	got := DescribeMACDifference(wants, seen)
	if !strings.Contains(got, "and 1 more") || !strings.Contains(got, "extra "+seen[1]) ||
		strings.Contains(got, wants[4]) || strings.Contains(got, wants[5]) {
		t.Fatalf("unexpected MAC difference %q", got)
	}
	if DescribeMACDifference(wants, wants) != "" || DescribeMACDifference(wants, []string{"invalid\naddress"}) != "" {
		t.Fatal("matched or unproved inventory was presented as a difference")
	}
}
