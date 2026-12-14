package providers

import (
	"errors"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var membershipChanged = errors.New("apply.immutable-field-changed")

func joinID(cluster string, n api.OpenShiftNode) string { return cluster + "/join/" + n.Name }

// A join depends on a verified installation. Every downstream consumer
// depends on the last join as well, including on resumed operations.
func ExpandWorkers(c workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State) error {
	rt := newRuntime(c, b, op)
	var steps []plan.Step
	last := map[string]string{}
	for _, s := range op.Plan.Steps {
		for _, dep := range slices.Clone(s.Needs) {
			if after := last[dep]; after != "" {
				s.Needs = append(s.Needs, after)
			}
		}
		r := state.Records[s.ID]
		name, cluster := strings.CutPrefix(s.Object, "OpenShiftCluster/")
		if cluster && s.Action == "install" && s.Immutable == r.Immutable {
			for _, rec := range state.Records {
				if rec.Object == s.Object && rec.Action == "join" {
					return membershipChanged
				}
			}
		}
		if !cluster || s.Action != "install" || r.Outcome != "done" || s.Immutable == r.Immutable {
			steps = append(steps, s)
			continue
		}
		docs, err := rt.documents(name)
		if err != nil {
			return err
		}
		initial := map[string]bool{}
		for _, rec := range r.Receipts {
			if rec.Kind == "Node" {
				if rec.UID == "" || rec.Basis != r.Identity || initial[rec.Name] {
					return membershipChanged
				}
				initial[rec.Name] = true
			}
		}
		var original []api.OpenShiftNode
		joins := map[string]bool{}
		var extra []plan.Step
		prev := s.ID
		for _, n := range docs.nodes {
			if initial[n.host] {
				original = append(original, n.spec)
				delete(initial, n.host)
				continue
			}
			id := joinID(s.ID, n.spec)
			machine := "Machine/" + n.spec.MachineRef
			if slices.ContainsFunc(state.Replacements, func(x engine.Replacement) bool { return x.From != x.To && x.From == n.spec.MachineRef }) {
				return membershipChanged
			}
			if n.spec.Role != "worker" && n.spec.Role != "infra" || n.tpm || len(state.Retired[id]) > 0 || len(state.Retired[machine]) > 0 || rt.steps[machine].Request == "" {
				return membershipChanged
			}
			if state.Records[id].Creator == "" {
				for _, prior := range state.Records {
					if (prior.Action == "install" || prior.Action == "join") && slices.Contains(prior.Needs, machine) {
						return membershipChanged
					}
				}
			}
			pin := digest([]any{r.Identity, n.host, n.spec, n.net, rt.steps[machine].Request})
			extra = append(extra, plan.Step{ID: id, Object: s.Object, Action: "join", Source: s.Source, Target: machine, Needs: []string{prev, machine}, Request: pin, Immutable: pin, Timeout: "2h"})
			prev = id
			joins[id] = true
		}
		originalStep, err := plan.InstalledCluster(b.Objects, s, original)
		if err != nil || len(initial) > 0 || originalStep.Immutable != r.Immutable || originalStep.Request != r.Request || len(extra) == 0 {
			return membershipChanged
		}
		for id, rec := range state.Records {
			if rec.Object == s.Object && rec.Action == "join" && !joins[id] {
				return membershipChanged
			}
		}
		originalStep.Initial = r.Initial
		// Keep newly added machine dependencies on the join itself.
		originalStep.Needs = slices.DeleteFunc(slices.Clone(originalStep.Needs), func(id string) bool {
			return slices.ContainsFunc(extra, func(e plan.Step) bool { return e.Target == id })
		})
		steps = append(steps, originalStep)
		steps = append(steps, extra...)
		last[s.ID] = prev
	}
	op.Plan.Steps = steps
	return nil
}

// VerifiedMembership checks the same additive plan as apply. A pending or
// foreign join cannot extend a cluster grant. Unrelated clusters need not
// be ready for a session on this one.
func VerifiedMembership(c workspace.Context, b *blueprint.Admission, graph *plan.Plan, state *engine.State, install plan.Step) bool {
	r := state.Records[install.ID]
	if r.Action != "install" || r.Outcome != "done" || r.Identity == "" || r.Object != install.ID {
		return false
	}
	p := &plan.Plan{}
	for _, s := range graph.Steps {
		if strings.HasPrefix(s.ID, "Machine/") {
			p.Steps = append(p.Steps, s)
		}
	}
	p.Steps = append(p.Steps, install)
	if ExpandWorkers(c, b, &engine.Operation{Plan: p}, state) != nil {
		return false
	}
	if install.Immutable == r.Immutable && install.Request != r.Request {
		return false
	}
	hosts := map[string]string{}
	expected := map[string]bool{}
	for _, o := range b.Objects {
		if o.Identity() == install.ID {
			for _, n := range o.Spec.(*api.OpenShiftClusterSpec).Nodes {
				if n.FQDN == "" || expected[n.FQDN] {
					return false
				}
				hosts[joinID(install.ID, n)] = n.FQDN
				expected[n.FQDN] = true
			}
			break
		}
	}
	seen := map[string]bool{}
	accept := func(node engine.Receipt) bool {
		if node.Kind != "Node" || node.UID == "" || seen[node.UID] || node.Basis != r.Identity || !expected[node.Name] {
			return false
		}
		seen[node.UID] = true
		delete(expected, node.Name)
		return true
	}
	for _, node := range r.Receipts {
		if node.Kind == "Node" && !accept(node) {
			return false
		}
	}
	for _, s := range p.Steps {
		if s.Action != "join" {
			continue
		}
		j := state.Records[s.ID]
		if j.Action != s.Action || j.Object != install.ID || j.Creator == "" || j.Commit == "" || j.Outcome != "done" || j.Identity == "" ||
			j.Request != s.Request || j.Immutable != s.Immutable || len(j.Receipts) != 1 {
			return false
		}
		node := j.Receipts[0]
		if node.Name != hosts[s.ID] || node.UID != j.Identity || !accept(node) {
			return false
		}
	}
	return len(hosts) > 0 && len(expected) == 0
}

type workerJoin struct {
	*runtime
	name   string
	node   installNode
	config object
	host   *physical
}

func (rt *runtime) worker(s plan.Step, name string, drivers map[string]engine.Driver) (workerJoin, error) {
	docs, err := rt.documents(name)
	if err != nil {
		return workerJoin{}, err
	}
	host, ok := drivers[s.Target].(*physical)
	if !ok {
		return workerJoin{}, diskUnproved
	}
	for i, n := range docs.nodes {
		if s.ID == joinID(s.Object, n.spec) && s.Target == "Machine/"+n.spec.MachineRef && (n.spec.Role == "worker" || n.spec.Role == "infra") && !n.tpm {
			cfg := docs.agent["hosts"].([]object)[i]
			delete(cfg, "role")
			return workerJoin{rt, name, n, cfg, host}, nil
		}
	}
	return workerJoin{}, membershipChanged
}
