// Package plan works out what a command does: which units there are, what each one waits for, which ones are locked, what
// `destroy` takes along and what is lost. specs/lifecycle/build.md and destroy.md say what must hold. The package is
// pure: it gets the input and what the records say, reads no file and contacts nothing.
//
//	p, err := plan.Make(model, records, old) // `plan` and `apply`: each build.locked and clusters.machine-taken, or build.circle
//	p.Only(ids)                              // `--only`
//	for _, u := range p.Units { ... }        // each unit behind the ones that it waits for
//
//	gone, err := plan.Remove(records, ids, old) // `destroy`: what goes, why, and with what; or why it must not go
//	err = plan.Forget(records, ids)             // `forget`: destroy.needed
//
// `old` gives the input of a former commit: a finished unit is compared with the input that it was built from, and
// `destroy` works from it. Order is stage 8 of INPUT-8, for input.Load.
//
// # What a unit waits for
//
// needs.go has one function for each row of the table "Order" in build.md, and a need comes only from there. Unit.Needs
// are the things without which the unit cannot stand. They go into its record, because `destroy` takes them in the
// opposite order. The other two are only for the hand-over. Unit.Awaits: an engine takes over when every add-on of its
// cluster is done, but it stands without them. Unit.After: a repository gets its content when all add-ons have ended, and an
// engine comes after all repositories. One that failed there holds up nobody who does not need it.
package plan
