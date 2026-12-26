// Package runbook writes how a person builds by hand what `apply` would build (specs/lifecycle/runbook.md): one page for
// each unit, a start page that sets the variables, and the shell functions that the blocks use. It contacts nothing and
// reads no secret.
//
//	err := build.Free(context, model)                  // no machine of this input is recorded, and no page replaces a value
//	book, err := runbook.Make(ctx, runbook.Input{...}) // the files; `runbook.unsupported` names each unit without a page
//	err = book.Write(folder)                           // only into an empty or a new folder: `runbook.folder`
//
// Write makes plain file calls on the thread of the caller, who can have given it the rights of another account. It starts
// no goroutine and no program.
//
// # How a page comes to be
//
// A page goes through the flow of its unit in calls.md, like `apply` does. Each operation of a module is a call of its
// operation `runbook`, made by build.Hands. This call has names of variables in the place of every value, and so has
// everything that it gives: names.go decides what is a value. What the core does itself in `apply` is written here:
//
//	flow.go    machines, clusters, the artifact server with its files
//	addon.go   the steps of an add-on and their checks
//	gitops.go  the first content of the repositories, and the hand-over to the engines
//
// ask.go checks what a module gives, page.go puts blocks around the commands, and block.go and start.go write the start
// page, the only one with values. The functions of a block are in functions.sh.
//
// # Content of add-ons
//
// The person renders it, with `kubectl kustomize` or `helm template`. So what lies beside a page has no value: the folder
// that a shipped add-on has in common for all clusters, unchanged, and the small files of one cluster with variables in
// them. What the input repository holds is not copied: a block takes it out of the commit of the runbook.
//
// # After the last page
//
// `take.json` names what the pages made. `context take` reads it, proves each unit and records it: build.Builder.Take.
package runbook
