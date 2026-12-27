// Package build does the work of `plan`, `apply` and `destroy`: it looks at the units, runs the flow of each one, and
// writes their records. specs/lifecycle/build.md, destroy.md and safety.md say what must hold, and the tables of flows
// and removals are in specs/core/calls.md. The package prints nothing and asks nothing.
//
// Look and LookAway find out what a command does and change nothing but the copies. Apply and Destroy then do it. A Builder
// without a Writer changes nothing on the platform.
//
// The Notes of Look hold what will stop a unit, such as a machine that is on, why an earlier try gets lost, each service of
// others that gives no answer, and each value of the operator that stays: `apply` still builds the others.
//
// # Inside
//
//	build.go    Look and Apply: the checks before the first effect, and all units in parallel
//	services.go the proxy of the controller, and a look at each service that others run
//	try.go      one try of one unit, from its first look to `done`; the only place that writes records
//	connect.go  the links of a finished unit, made once more after a loss
//	flow.go     one function per row of the two tables in calls.md
//	request.go  what one call gets, and how its outputs are saved
//	publish.go  the files of an install on the artifact server
//	machine.go  the commands `machine` and `ssh`
//	capture.go  what the package `capture` needs
//	cluster.go  the use of a cluster that stands
//	addon.go    the run of an add-on
//	handover.go repositories and engines
//	destroy.go  LookAway and Destroy
//	validate.go `validate` of the extensions, a stage of input.Load
//	byhand.go   the calls of a flow for a person, for the package `runbook`
//	probe/      whether a service of others answers as its object says
package build
