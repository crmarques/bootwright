// Package plan works out what a command does: which units there are, what each one waits for, which ones are locked, what
// `destroy` takes along and what is lost. specs/lifecycle/build.md and destroy.md say what must hold. The package is
// pure: it gets the input and what the records say, reads no file and contacts nothing.
//
// Make is for `plan` and `apply`, Remove for `destroy`, Forget for `forget`, and Order is stage 8 of INPUT-8. A finished
// unit is compared with the input that it was built from, and `destroy` works from it: Old gives the input of a former
// commit.
//
// # What a unit waits for
//
// Connects in connect.go says which finished units use something that is new since. `status` asks it too.
//
// needs.go has one function for each row of the table "Order" in build.md, and a need comes only from there. Unit.Needs
// are the things without which the unit cannot be built. They go into its record, because `destroy` takes them in the
// opposite order. What goes with a unit is only what stands in it: place in remove.go is the table "What a removal takes"
// of destroy.md. The other two are only for the hand-over. Unit.Awaits: an engine takes over when every add-on of its
// cluster is done, but it stands without them. Unit.After: a repository gets its content when all add-ons have ended, and an
// engine comes after all repositories. One that failed there holds up nobody who does not need it.
package plan
