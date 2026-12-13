package plan

import (
	"errors"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// InstalledCluster reconstructs the original immutable identity independently
// of the candidate nodes. The only permitted difference is additive membership.
func InstalledCluster(objects []api.Object, step Step, initial []api.OpenShiftNode) (Step, error) {
	g := graph{index: map[string]api.Object{}}
	for _, o := range objects {
		g.index[o.Identity()] = o
	}
	o := g.index[step.Object]
	spec, ok := o.Spec.(*api.OpenShiftClusterSpec)
	if !ok || len(initial) == 0 {
		return step, errors.New("apply.immutable-field-changed")
	}
	cluster := *spec
	cluster.Nodes = slices.Clone(initial)
	o.Spec = &cluster
	fixed, err := g.immutable(o)
	if err != nil {
		return step, err
	}
	_, access := clusterMembers(&cluster)
	step.Immutable = fixed
	step.Request, err = stepRequest(step, []any{fixed, access})
	return step, err
}
