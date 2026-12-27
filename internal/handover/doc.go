// Package handover gives the content of the add-ons to Git, once (specs/gitops/git.md, specs/lifecycle/handover.md).
// It pushes repositories, compares a branch with `gitops-repos/`, and collects what the engine of a cluster gets. It
// writes no record and calls no extension: the caller does.
//
// Push looks at the branch first. So it can always be called again, and then it gives the commit that is there.
//
// The engine gets Applications, and Added ones that only Git has (ENGINE-78). The runs for them are those of the cluster,
// and the workloads whose primary it is, that are done and not handed over, each with its last record.
package handover
