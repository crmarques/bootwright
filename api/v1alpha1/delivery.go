package v1alpha1

import "fmt"

// BindingPlan reports the intended delivery of a run's Kubernetes steps.
// Ansible and private secret placement always remain controller operations.
type BindingPlan struct {
	BindingGoal
	RunName       string `json:"runName,omitempty"`
	Delivery      string `json:"delivery"`
	RepositoryRef string `json:"repositoryRef,omitempty"`
}

// ID identifies the durable run. BindingRef remains the authoring name.
func (p BindingPlan) ID() string {
	goal := p.BindingGoal
	if p.RunName != "" {
		goal.BindingRef = p.RunName
	}
	return goal.ID()
}

// RunID resolves a reference written in the blueprint to its durable key.
func (d *Dependencies) RunID(goal BindingGoal) string {
	for _, b := range d.Bindings {
		if b.BindingGoal == goal {
			return b.ID()
		}
	}
	return ""
}

func (r *bindingRun) plan() BindingPlan {
	name := r.spec.Addon.Name
	if r.addon.Repeatable != nil && *r.addon.Repeatable {
		name += ":" + r.name
	}
	return BindingPlan{BindingGoal: BindingGoal{r.name, r.target.Kind, r.target.Metadata.Name}, RunName: name, Delivery: "controller"}
}

// Follow the exact dependency edges used for cycle detection. A binding
// covering two clusters can require bootstrap on only one of them.
func (g *bindingGraph) deliveryOrder() ([]BindingPlan, error) {
	bootstrap := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if bootstrap[id] {
			return
		}
		bootstrap[id] = true
		for _, dep := range g.edges[id] {
			visit(dep)
		}
	}
	for _, o := range g.objects {
		if server, ok := o.Spec.(*GitServerSpec); ok && server.Managed != nil {
			for _, r := range g.byName[server.Managed.AddonBindingRef] {
				visit(r.id())
			}
		}
	}
	runs := map[string]*bindingRun{}
	for _, r := range g.runs {
		runs[r.id()] = r
	}
	var plans []BindingPlan
	for _, id := range g.order {
		r := runs[id]
		if r == nil {
			continue
		}
		plan := r.plan()
		if r.spec.Direct != nil {
			plan.Delivery = "direct"
		}
		if git := r.spec.GitOps; git != nil {
			plan.RepositoryRef = git.RepositoryRef
			plan.Delivery = "gitOps"
			if bootstrap[id] {
				for _, s := range r.addon.Flow {
					if s.K8s != nil && s.K8s.Source == "repository" {
						return nil, fmt.Errorf("dependency cycle: %s requires repository content before managed Git is available", id)
					}
				}
				plan.Delivery = "bootstrap"
			}
		}
		plans = append(plans, plan)
	}
	return plans, nil
}
