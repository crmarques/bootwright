// Package handover gives the content of the add-ons to Git, once (specs/gitops/git.md, specs/lifecycle/handover.md).
// It pushes repositories, compares a branch with `gitops-repos/`, and collects what the engine of a cluster gets. It
// writes no record and calls no extension: the caller does.
//
// # A repository
//
//	r := handover.New(model, object)           // address and branch of a GitRepository
//	r.Read, r.Write, r.Trust = ...             // logins with private files, and the authority of the server
//
//	commit, err := r.Push(ctx, handover.Push{
//		Context: name, Commit: id, Date: date, // of the input
//		Runs:    ids,                          // that get their content now, and that need this repository
//		Base:    base,                         // `gitops-repos/<name>/` of the input commit
//		Parts:   parts,                        // of these runs, from Parts; for engine files one part per file
//		Known:   known,                        // each commit that the record has: announced, pushed or captured
//		Announce: func(commit string) error { ... }, // puts a commit into the record before it is pushed
//	})
//
// Push looks at the branch first. So it can always be called again, and then it gives the commit that is there.
//
//	commit, files, err := r.Look(ctx)          // the branch as it is now; `git.refused` when nobody answers (GIT-89)
//	changes, err := handover.Changes(base, files) // what makes `gitops-repos/<name>/` equal to it, for `capture`
//
// # The engine of a cluster
//
//	careful := handover.Careful(model, cluster, needs)               // runs without selfHeal and prune (ENGINE-74)
//	list, err := handover.Applications(runs, careful, files, objects) // `applications`; files is the engine branch
//	added, err := handover.Added(model, cluster, files)              // more of them: those that only Git has (ENGINE-78)
//	r.Input(engine)                                                  // one entry of `repositories`
//
// runs are those of the cluster that are done and not handed over, each with its last record.
package handover
