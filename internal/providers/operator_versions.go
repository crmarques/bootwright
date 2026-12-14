package providers

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
)

// Compare only pinned Git resources with their recorded destination. This
// path cannot approve or edit an InstallPlan, including an initial plan.
func (c cluster) operatorDifference(ctx context.Context, name string, want object) (string, error) {
	ref := resource(want)
	if ref.APIVersion != olmVersion || ref.Kind != "Subscription" {
		return "", nil
	}
	target := textField(want, "spec.startingCSV")
	if target == "" {
		return "", nil
	}
	got, err := c.get(ctx, ref)
	if err != nil {
		return "", err
	}
	installed := textField(got, "status.installedCSV")
	if installed == "" {
		installed = "none"
	}
	pending := ""
	if plan := textField(got, "status.installPlanRef.name"); plan != "" {
		ref.Kind, ref.Name = "InstallPlan", plan
		ip, err := c.get(ctx, ref)
		if err != nil || uid(ip) == "" || uid(ip) != textField(got, "status.installPlanRef.uid") {
			return "", approvalMismatch
		}
		if textField(ip, "status.phase") == "RequiresApproval" && pathValue(ip, "spec.approved") == false {
			pending = ". Approval pending for InstallPlan " + plan
		}
	}
	if installed == target && pending == "" {
		return "", nil
	}
	return fmt.Sprintf("%s %s/%s has installed CSV %s, Git requests %s%s", name, ref.Namespace, resource(want).Name, installed, target, pending), nil
}

func OperatorDifferences(ctx context.Context, run engine.Execution) []string {
	seen := map[string]bool{}
	var notes []string
	for _, s := range run.Operation.Plan.Steps {
		d, ok := run.Drivers[s.ID].(childStep)
		if !ok || s.Candidate == nil || !s.Candidate.Existing {
			continue
		}
		name := d.clusterName()
		if run.State.Records["OpenShiftCluster/"+name].Outcome != "done" {
			continue
		}
		set, err := d.resources(ctx, s, run.State.Records[s.ID])
		if err != nil {
			continue
		}
		for _, obj := range set.observedObjects() {
			key := name + "/" + keyOf(resource(obj))
			if seen[key] {
				continue
			}
			seen[key] = true
			note, err := set.c.operatorDifference(ctx, name, obj)
			if err != nil {
				notes = append(notes, "compatibility.source-unknown: "+key+" approval state unavailable")
			} else if note != "" {
				notes = append(notes, "versions.running-differs-from-git: "+strings.TrimSpace(note))
			}
		}
	}
	return notes
}

// Include subscriptions created from embedded specifications for read-only
// comparisons. These references must never enter the native write set.
func (set resources) observedObjects() []object {
	objects := slices.Clip(set.objects)
	for _, t := range set.approvals {
		ref := t.subscription
		if slices.ContainsFunc(objects, func(o object) bool { return resource(o) == ref }) {
			continue
		}
		objects = append(objects, object{"kind": ref.Kind, "apiVersion": ref.APIVersion, "metadata": object{"name": ref.Name, "namespace": ref.Namespace}, "spec": object{"startingCSV": t.csv}})
	}
	return objects
}
