// Package addon does the work of one add-on on one target: it renders, applies, checks, reads and removes
// (specs/gitops/addons.md). It writes no record, starts no program of an add-on and opens no keyring. The caller does
// that with the functions of a Keeper.
//
// A run is repeatable: after a cut, no removal is needed before the next Apply. It takes run.Last, proves with it what
// belongs to the run, and deletes what the new content does not have. Right before that, keeper.Lost gets what goes with it
// at this moment, and can refuse. An object that the record does not name is foreign, also one with the mark (SAFETY-83).
//
// Connect makes the links of a finished add-on once more, when something that it uses was built again. It deletes nothing,
// and applies nothing of a `k8s` step.
//
// An object with `fromRun` must not be there before the first write of the run. The record then names it without a UID, and
// what is there later under this name belongs to the run, also after a cut. Its UID follows as soon as it is seen
// (ADDONS-29).
//
// A Keeper gives the caller each effect before it happens. Objects gets the whole list for the record each time, so the
// caller only stores it. Done names one more step for the record, which the caller empties of steps before Apply. An
// error of a function ends the run at once.
//
// Drops, Removable and Losses are for the question to the operator, before Apply and Remove.
//
// Each error is a *fail.Error with a code of the specs, an error of the Keeper, or the cause of ctx.
package addon
