package v1alpha1

import "errors"

// BindingGoal identifies one explicitly requested run in a pinned blueprint.
// The planner still has to add prerequisites, including runs on other targets.
type BindingGoal struct {
	BindingRef string `json:"bindingRef"`
	TargetKind Kind   `json:"targetKind"`
	TargetName string `json:"targetName"`
}

// BindingGoals resolves the add-on part of a request after whole-blueprint
// validation. A nil scope requests the complete tree. Only the operator's
// original selection can opt in to other bindings targeting an object.
func (d *Dependencies) BindingGoals(objects []Object, scope *TargetSet, withBindings bool) ([]BindingGoal, error) {
	if scope == nil && withBindings {
		return nil, errors.New("withBindings needs a scope")
	}
	var goals []BindingGoal
	var selectedNames map[string]bool
	if scope != nil {
		selected, err := selectTargets(objects, *scope)
		if err != nil {
			return nil, err
		}
		if len(selected) == 0 {
			return nil, errors.New("scope selects no objects")
		}
		if scope.Kind != AddonBinding && !withBindings {
			return nil, nil
		}
		selectedNames = make(map[string]bool, len(selected))
		for _, o := range selected {
			selectedNames[o.Metadata.Name] = true
		}
	}
	for _, b := range d.Bindings {
		if scope == nil || (scope.Kind == AddonBinding && selectedNames[b.BindingRef]) || (scope.Kind == b.TargetKind && selectedNames[b.TargetName]) {
			goals = append(goals, b.BindingGoal)
		}
	}
	return goals, nil
}
