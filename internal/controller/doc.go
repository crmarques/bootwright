/*
Package controller prepares and checks the host that runs Bootwright, and brings the programs of vendors.
specs/infra/controller.md and specs/infra/downloads.md say what must hold. The package prints nothing and asks nothing.

	host := controller.Host{}                      // the real one; a test gives a folder as Root

	points := host.Check(ctx, definitions)         // `controller check`: each point with its remedy
	err := host.Ready()                            // before each command with a context

	work, err := host.Prepare(ctx, definitions)    // `controller install`: what is missing; refuses a wrong host
	err = host.Install(ctx, work, proxy)           // after the consent

	folders, err := host.Leftovers()               // `controller uninstall`: refuses while a context exists
	err = host.Uninstall(ctx)

	err := host.KeepTimer(ctx, context, wanted)    // the timer that fetches the copies; an error is a note

# The programs of a unit

One Programs serves a whole command. It checks each kept file once, and can be used by units in parallel.

	programs := &controller.Programs{Host: host, Proxy: place.Proxy}

	missing := programs.Missing(object, implementation)      // for `plan`: what `apply` would download
	paths, err := programs.Get(ctx, object, implementation)  // for `apply`, before the first effect: downloads and verifies
	paths, err := programs.Kept(ctx, object, implementation) // for `plan` and `destroy`: verifies, and downloads nothing

The paths are those of call.Call.Tools, by the name in `tools`. A program with `fips: true` is there only for an object
with FIPS, and refuses a controller whose kernel is not in FIPS mode.

# Helm and Kustomize

They are part of the build: `make build` compiles and embeds them.

	path, err := controller.Unpacked(bootwright.Render, "helm", host.Base()+"/runtime") // compares it each time
*/
package controller
