package workspace

import (
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

// These declarations require surviving native state. A backup is offline.
// It can establish which checks must run, never their result.
func Survivors(objects []api.Object) []string {
	var names []string
	for _, o := range objects {
		switch spec := o.Spec.(type) {
		case *api.GitRepositorySpec, *api.GitOpsEngineSpec, *api.OpenShiftClusterSpec, *api.CephClusterSpec:
		case *api.GitServerSpec:
			if spec.Managed == nil {
				continue
			}
		case *api.MachineSpec:
			if spec.OS.Provided != nil {
				continue
			}
		default:
			continue
		}
		names = append(names, o.Identity())
	}
	slices.Sort(names)
	return names
}

func (p *Point) coverage(objects []api.Object, state *engine.State) {
	p.Survivors = Survivors(objects)
	if len(p.Survivors) == 0 {
		return
	}
	op := state.Last
	if op == nil || op.Command != "apply" || !op.Complete || op.Commit != p.Selected[api.Blueprint] ||
		!maps.Equal(op.Commits, p.Selected) || len(state.Records) == 0 {
		p.Gaps = append(p.Gaps, "no completed apply at the archived revisions")
	}
	for _, o := range objects {
		switch spec := o.Spec.(type) {
		case *api.GitRepositorySpec:
			rec := state.Records[o.Identity()]
			if rec.Outcome != "done" || len(rec.Receipts) != 1 || rec.Receipts[0].Kind != "GitBranch" ||
				rec.Receipts[0].UID == "" || rec.Receipts[0].Basis == "" || rec.Receipts[0].Basis != p.Selected[o.Metadata.Name] {
				p.Gaps = append(p.Gaps, o.Identity()+": missing publication receipt for archived head")
			}
			continue
		case *api.GitServerSpec:
			if spec.Managed == nil {
				continue
			}
		case *api.OpenShiftClusterSpec, *api.CephClusterSpec:
		default:
			continue
		}
		if !slices.ContainsFunc(p.Backups, func(b ExternalBackup) bool { return b.Service == o.Identity() }) {
			p.Gaps = append(p.Gaps, o.Identity()+": missing external backup reference")
		}
	}
	slices.Sort(p.Gaps)
}
