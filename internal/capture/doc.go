// Package capture brings the input files up to date with a platform that changed without Bootwright
// (specs/lifecycle/capture.md). It prints nothing and asks nothing.
//
// Look reads and compares. It gives everything that the command shows. Write then makes one commit, marks it as
// `captured`, and lets the records know the new input. Built stays, so it is clear what was only read back.
//
//	commit, files, err := c.Input(ctx)      // the lock is held from here to the end
//	model, err := load(files)               // with the checks of the extensions, as `validate`
//	b, err := build.New(...)                // without a Writer: the look changes nothing
//	found, err := capture.Look(ctx, b, capture.Input{Commit: commit, Files: files, Model: model, Load: load}, only)
//	... show found when it is not nil, also beside an error; NoAnswer are notes ...
//	... `--check`: the exit code is 3 when found.Differs(). Nothing to ask without found.Writes() ...
//	state, err := found.Write(ctx, writer)  // refuses when the input changed while the question waited
//
// # What must not happen
//
//	a value at the wrong place   Only place.go chooses the place, by Origin. A default or a shared object changes only when
//	                             each unit that uses it said the same. Then the new input is loaded, and must have the values.
//	silence taken as an answer   Only a unit that is answered() gives values, and only its record takes the new input.
//	`apply` builds something     prove refuses an input that changes a finished unit that did not answer.
//	a half written input         All changes are one commit of store.Writer. Before it, nothing is written.
//
// look.go asks the platform, compare.go sorts the answers, place.go makes the new files, write.go writes.
package capture
