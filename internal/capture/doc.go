// Package capture brings the input files up to date with a platform that changed without Bootwright
// (specs/lifecycle/capture.md). It prints nothing and asks nothing.
//
// Look reads and compares. It gives everything that the command shows. Write then makes one commit, marks it as
// `captured`, and lets the records know the new input. Built stays, so it is clear what was only read back. The caller
// holds the lock from before Look to the end.
//
// # What must not happen
//
//	a value at the wrong place   Only place.go chooses the place, by Origin. A default or a shared object changes only when
//	                             each unit that uses it said the same. Then the new input is loaded, and must have the values.
//	silence taken as an answer   Only a unit that is answered() gives values, and only its record takes the new input.
//	`apply` builds something     prove refuses an input that changes a finished unit that did not answer.
//	a half written input         All changes are one commit of store.Writer. Before it, nothing is written.
//
// look.go asks the platform, values.go compares what Git has for the add-ons, compare.go sorts the answers, place.go makes
// the new files, write.go writes.
package capture
