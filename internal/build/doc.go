// Package build does the work of `plan`, `apply` and `destroy`: it looks at the units, runs the flow of each one, and
// writes their records. specs/lifecycle/build.md, destroy.md and safety.md say what must hold, and the tables of flows
// and removals are in specs/core/calls.md. The package prints nothing and asks nothing.
//
//	b, err := build.New(build.Settings{
//		Context:   c,
//		Writer:    w,            // of Context.Lock; nil for `plan`, which then changes nothing
//		Command:   "apply",      // for the logs
//		Files:     bootwright.Files,
//		Calls:     &call.Place{...},
//		Authority: pem,          // of a proxy that opens TLS
//		Tools:     programs.Get, // of controller.Programs; `plan` and `destroy` take programs.Kept
//		Render:    addon.Tools{Kustomize: host.Program("kustomize"), Helm: host.Program("helm")},
//		Services:  host.Base() + "/services/" + c.Name,
//		Show:      build.Show{Started: display.started, ...},
//	}) // reads the records and the keyring; with a Writer it first removes what a killed command left
//	defer b.Close()
//
// # plan and apply
//
//	commit, files, err := c.Input(ctx)
//	model, err := input.Load(files, set, build.Validate(ctx, place), plan.Order) // also for `validate`
//	work, err := b.Look(ctx, commit, files, model, only)                         // refuses before any effect
//	... show work.Units with their Action and Loses, work.Generates and work.Notes; `plan` ends here; ask ...
//	outcomes, err := b.Apply(parallel.WithLimit(ctx, n), work)
//
// Notes hold what will stop a unit, such as a machine that is on, why an earlier try gets lost, and each service of others
// that gives no answer: `apply` still builds the others. work.Users names the extensions whose programs it needs. Apply
// gives one Outcome per unit. Its error is an interrupt, or a refusal before the first effect.
//
// # destroy
//
//	gone, err := b.LookAway(ctx, units) // the units with all that need them, each with Why and Loses
//	... show, ask for the name of the context ...
//	outcomes, err := b.Destroy(ctx, gone)
//
// `forget` needs only plan.Forget and store.Writer.Drop.
//
// # One machine
//
//	facts, err := b.Inspect(ctx, model, name)
//	err = b.Power(ctx, model, name, on)     // and b.Eject
//	host, err := b.Login(model, name)       // for `ssh`
//
// # Inside
//
//	build.go    Look and Apply: the checks before the first effect, and all units in parallel
//	services.go the proxy of the controller, and a look at each service that others run
//	try.go      one try of one unit, from its first look to `done`; the only place that writes records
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
