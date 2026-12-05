package lifecycle

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type realizingMachine struct{ machineBinding }

func (realizingMachine) hostRelation() HostRelation { return Realizes }

func (m realizingMachine) Facts(block reconciliation.Block) (Facts, error) {
	return doubleFacts(m, block)
}

type placedOnlyCapability struct{ *retiringTestCapability }

func (c placedOnlyCapability) Facts(block reconciliation.Block) (Facts, error) {
	facts, err := doubleFacts(c, block)
	facts.Hosts = slices.DeleteFunc(facts.Hosts, func(link HostLink) bool { return link.Relation == RunsOn })
	return facts, err
}

// A host a Machine block of the lineage realizes never survives a bound step,
// whether the removal deletes it or keeps it, so a kept installed host stays
// held to its own removal; a host outside the lineage that the step does not
// run on survives.
func TestAHostTheLineageRealizesNeverSurvives(t *testing.T) {
	t.Parallel()
	for name, removes := range map[string]bool{"a deleted host": true, "a kept host": false} {
		t.Run(name, func(t *testing.T) {
			c := &retiringTestCapability{
				onlineTestCapability: &onlineTestCapability{testCapability: &testCapability{}},
				hosts:                map[string][]string{"storage": {"rhel-01", "rhel-02"}},
				removes:              map[string]bool{"machine": removes},
			}
			s := NewForTest(TestConfig{Capabilities: boundResolver{
				{Kind: "ArtifactServer", Implementation: "artifact-server-nginx-v1"}: placedOnlyCapability{c},
				{Kind: "Machine", Implementation: "artifact-server-nginx-v1"}:        realizingMachine{machineBinding{c}},
			}})
			plan, err := reconciliation.NewPlan(reconciliation.Apply, hostedDefinitions())
			if err != nil {
				t.Fatal(err)
			}
			storage, _ := plan.Block("storage")
			survives := s.survivingHosts(storage, s.survivorRoles(plan))
			if survives["rhel-01"] || !survives["rhel-02"] {
				t.Fatalf("survivors = %v, want rhel-02 only", survives)
			}
		})
	}
}
