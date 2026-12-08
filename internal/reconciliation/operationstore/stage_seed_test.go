package operationstore

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A staged destroy freezes exactly one seed form: a floor with its optional
// clusters, or a bounded ordered set of Kind/name objects.
func TestTheStageRecordValidatesExactlyOneSeedForm(t *testing.T) {
	t.Parallel()
	taken := []string{"cluster-a"}
	for name, test := range map[string]struct {
		stage  Stage
		admits bool
	}{
		"a floor":                  {stage: Stage{Floor: reconciliation.StageClusters, TakenBack: taken}, admits: true},
		"objects":                  {stage: Stage{Objects: []string{"Machine/node-01", "OpenShiftCluster/a"}, TakenBack: taken}, admits: true},
		"a dotted object":          {stage: Stage{Objects: []string{"ClusterAddonBinding/a.gitops"}, TakenBack: taken}, admits: true},
		"a floor and objects":      {stage: Stage{Floor: reconciliation.StageClusters, Objects: []string{"OpenShiftCluster/a"}, TakenBack: taken}},
		"no seed":                  {stage: Stage{TakenBack: taken}},
		"unsorted objects":         {stage: Stage{Objects: []string{"OpenShiftCluster/a", "Machine/node-01"}, TakenBack: taken}},
		"repeated objects":         {stage: Stage{Objects: []string{"Machine/node-01", "Machine/node-01"}, TakenBack: taken}},
		"an object without a kind": {stage: Stage{Objects: []string{"node-01"}, TakenBack: taken}},
		"a lowercase kind":         {stage: Stage{Objects: []string{"machine/node-01"}, TakenBack: taken}},
		"clusters with objects":    {stage: Stage{Objects: []string{"OpenShiftCluster/a"}, Clusters: []string{"a"}, TakenBack: taken}},
		"a controller floor":       {stage: Stage{Floor: reconciliation.StageController, TakenBack: taken}},
	} {
		if err := validateStage(reconciliation.Destroy, &test.stage); (err == nil) != test.admits {
			t.Errorf("%s: validateStage returned %v", name, err)
		}
	}
}
