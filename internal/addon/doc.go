// Package addon does the work of one add-on on one target: it renders, applies, checks, reads and removes
// (specs/gitops/addons.md). It writes no record, starts no program of an add-on and opens no keyring. The caller does
// that with the functions of a Keeper.
//
//	run := addon.New(model, inputRun, repositories, facts) // the repository, its limits, the values and the facts
//	run.Mark, run.Cluster, run.Tools, run.Last = ...       // the last record of this run; empty before the first try
//
// # One try
//
//	lost, err := run.Drops(ctx, keeper)  // for the question: what goes when the run starts again (ADDONS-41, ADDONS-45)
//	given, err := run.Apply(ctx, keeper) // all steps from the first one (ADDONS-41); it can always be called again
//	record.Facts = given                 // the outputs that are no secret, by their names
//	result, err := run.Read(ctx, keeper) // one of the answers of `read` (ADDONS-40)
//
// A run is repeatable: after a cut, no removal is needed before the next Apply. It takes run.Last, proves with it what
// belongs to the run, and deletes what the new content does not have. Right before that, keeper.Lost gets what goes with it
// at this moment, and can refuse. An object that the record does not name is foreign, also one with the mark (SAFETY-83).
//
// An object with `fromRun` must not be there before the first write of the run. The record then names it without a UID, and
// what is there later under this name belongs to the run, also after a cut. Its UID follows as soon as it is seen
// (ADDONS-29).
//
// A Keeper gives the caller each effect before it happens. Objects gets the whole list for the record each time, so the
// caller only stores it. Done names one more step for the record, which the caller empties of steps before Apply. An
// error of a function ends the run at once.
//
// # Removal
//
//	err := run.Removable()               // before the question: `destroy.not-removable`
//	lost, err := run.Losses(ctx)         // for the question (ADDONS-45)
//	err = run.Remove(ctx, keeper)        // calls keeper.Objects with a shorter list after each step
//
// # The hand-over
//
//	for _, step := range run.InGit() {
//		files, err := run.Files(step, nil)     // its two folders, by path in the repository
//		objects, err := run.Applied(ctx, step) // what Apply applied, with the recorded UIDs
//	}
//
// # Errors
//
// Each error is a *fail.Error with a code of the specs, an error of the Keeper, or the cause of ctx.
package addon
