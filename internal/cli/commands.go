package cli

import (
	"fmt"

	"github.com/crmarques/bootwright/internal/parallel"
)

// command is one row of the table in specs/cli/cli.md.
type command struct {
	name  string // with its noun, for example `context init`
	does  string // one line for the list of commands
	more  string // what a newcomer also wants to know
	flags []flag
	asks  asks
	needs needs
	run   func(*session) error

	raw        bool // its output is no text of Bootwright, so it has no `-o`
	takesWords bool // it takes words behind `--`
}

// asks says which questions a command can have (specs/lifecycle/safety.md, consent).
type asks int

const (
	nothing asks = iota
	forYes       // it changes something
	forName      // it can lose data
	forBoth      // it depends on what it finds
)

// needs says what a command takes from the controller.
type needs int

const (
	noRights       needs = iota
	noRepository         // like theContext, unless `--repository` is given
	contextIfNamed       // like theContext, but only with `--context`
	rootOnly             // it prepares this controller
	allContexts          // it makes, lists or deletes contexts
	theContext           // it reads one context
	toWrite              // it changes one context
)

func (t *typed) usesContext() bool {
	switch t.needs {
	case theContext, toWrite:
		return true
	case noRepository:
		return !t.has("--repository")
	case contextIfNamed:
		return t.has("--context")
	}
	return false
}

// allFlags adds the flags that many commands have.
func (c *command) allFlags() []flag {
	flags := c.flags
	add := func(f flag) { flags = append(flags[:len(flags):len(flags)], f) }
	if c.needs >= theContext || c.needs == noRepository || c.needs == contextIfNamed {
		add(flag{name: "--context", value: "name", does: "The context. Default: the one that `context use` chose."})
	}
	if c.asks == forYes || c.asks == forBoth {
		add(flag{name: "--yes", does: "Answers the question with yes. It never allows a loss of data."})
	}
	if c.asks == forName || c.asks == forBoth {
		add(flag{name: "--confirm", value: "context", does: "Allows the loss of data that the command shows, for this context."})
	}
	if !c.raw {
		add(flag{name: "-o", value: "text|json", does: "The form of the output. Default: text."})
	}
	return flags
}

const unitHelp = "A unit is `<Kind>/<name>`, for example `Machine/store-01`, or `<binding>@<cluster>` for an add-on."

var (
	repositoryFlag = flag{name: "--repository", value: "path", does: "The folder of the input repository.", need: true}
	onlyFlag       = flag{name: "--only", value: "units", does: "Only these units and what they need, with commas between them."}
	partFlag       = flag{name: "--part", value: "part", does: "The part of the value, for example `password`. Not needed when there is only one."}
)

func name(what string) flag { return flag{name: "--name", value: "name", does: what, need: true} }

// commands gives every command, in the order of the help.
func commands() []*command {
	return []*command{
		{name: "validate", run: validate, needs: noRepository,
			does: "Checks the input files on the disk.",
			more: "It changes nothing, and needs no commit, no context and no platform.",
			flags: []flag{
				{name: "--repository", value: "path", does: "The folder of the input repository. Default: that of the context."},
				{name: "--effective", does: "Prints every object with its defaults filled in."},
			}},

		{name: "plan", run: planCommand, needs: theContext,
			does:  "Shows what `apply` would do.",
			more:  "It looks at the platform, and changes nothing. " + unitHelp + "\nbuild: it is not there yet. restart: its last try did not end well. complete: the same, but nothing is missing, so it only gets its record. extend: it stands, and gets what is new. connect: it stands, but something that it uses is new, so its links are made again. skip: it is done.",
			flags: []flag{onlyFlag}},
		{name: "apply", run: apply, needs: toWrite, asks: forBoth,
			does: "Builds what does not stand yet, and hands it over to Git.",
			more: "It takes the commit that is checked out in the input repository. After a failure or an interrupt, run it again:\n" +
				"it goes on with what is not done. " + unitHelp,
			flags: []flag{onlyFlag,
				{name: "--parallel", value: "number", does: fmt.Sprintf("How many units it builds at the same time. Default: %d.", parallel.Default)}}},

		{name: "capture", run: captureCommand, needs: toWrite, asks: forYes,
			does: "Brings the input files up to date with the platform.",
			more: "It reads the platform, shows each difference, and makes one commit with the real values. It changes nothing on the platform. " + unitHelp,
			flags: []flag{{name: "--name", value: "units", does: "Only these units, with commas between them."},
				{name: "--check", does: "Only shows the differences. The exit code is 3 when there is one."}}},
		{name: "runbook", run: runbookCommand, needs: theContext,
			does:  "Writes how a person does the first build by hand.",
			more:  "It writes one page for each unit, with commands to paste. It contacts nothing, and shows no secret value.",
			flags: []flag{{name: "--to", value: "folder", does: "The folder for the pages. It must be empty, or not exist yet.", need: true}}},

		{name: "context init", run: contextInit, needs: allContexts, asks: forYes,
			does:  "Makes a context: it joins an input repository with what is built from it.",
			flags: []flag{name("The name of the new context."), repositoryFlag}},
		{name: "context list", run: contextList, needs: allContexts, does: "Lists the contexts of this controller."},
		{name: "context use", run: contextUse, needs: allContexts, asks: forYes,
			does: "Chooses the context for your next commands.", flags: []flag{name("The context.")}},
		{name: "context take", run: contextTake, needs: toWrite, asks: forYes,
			does:  "Records what was built by hand with a runbook.",
			more:  "It is the last step of a runbook. It looks at each unit, and records it when it is as declared. It changes nothing on the platform.",
			flags: []flag{{name: "--from", value: "file", does: "The file `take.json` that the last step of the runbook made.", need: true}}},
		{name: "context delete", run: contextDelete, needs: allContexts, asks: forName,
			does: "Deletes a context with its records and secret values.",
			more: "It refuses while something stands that this context made.",
			flags: []flag{name("The context."),
				{name: "--abandon", does: "Deletes it although things still stand. Nobody owns them afterwards."}}},
		{name: "context fetch", run: contextFetch, needs: theContext,
			does: "Brings the copies of the platform repositories up to date.",
			more: "A timer of systemd does the same every 15 minutes. It changes nothing on the platform."},
		{name: "export", run: export, needs: toWrite,
			does:  "Writes the context into one encrypted file.",
			more:  "It asks for a passphrase, or reads it from standard input. Without the passphrase nobody can use the file.",
			flags: []flag{{name: "--to", value: "file", does: "The new file.", need: true}}},
		{name: "import", run: importContext, needs: allContexts, asks: forYes,
			does: "Makes a context from the file of an export.",
			more: "It asks for the passphrase, or reads it from standard input.",
			flags: []flag{{name: "--from", value: "file", does: "The file of the export.", need: true}, repositoryFlag,
				{name: "--rebuild", does: "Takes only the input and the secret values, to build everything anew on free machines."},
				{name: "--state", value: "number", does: "With `--rebuild`: the state whose input it takes. Default: the newest one."}}},

		{name: "secret set", run: secretSet, needs: toWrite, asks: forYes,
			does: "Stores a secret value.",
			more: "The value comes from a file, from standard input, or from a question that does not show what you type.\n" +
				"For a value with several parts, give one pair of `--part` and `--from-file` for each part.",
			flags: []flag{name("The Secret."), {name: "--part", value: "part", does: partFlag.does, pairs: true},
				{name: "--from-file", value: "file", does: "The file that holds the value.", pairs: true},
				{name: "--from-runbook", does: "Only for the pages of a runbook: the value is then one of the unit that they build."}}},
		{name: "secret generate", run: secretGenerate, needs: toWrite, asks: forYes,
			does: "Generates each missing value of a Secret that has `generate`.", more: "It never replaces a value.",
			flags: []flag{{name: "--name", value: "name", does: "Only this Secret."}}},
		{name: "secret list", run: secretList, needs: theContext, does: "Shows which values are there, and until when they are good."},
		{name: "secret reveal", run: secretReveal, needs: theContext, raw: true,
			does:  "Prints one part of a secret value.",
			flags: []flag{name("The Secret, or the name that `secret list` shows."), partFlag}},

		{name: "controller install", run: controllerInstall, needs: rootOnly, asks: forYes,
			does: "Prepares this host: missing packages and the folder for contexts."},
		{name: "controller check", run: controllerCheck, needs: rootOnly, does: "Says for each point of this host whether it is ready."},
		{name: "controller uninstall", run: controllerUninstall, needs: rootOnly, asks: forYes,
			does: "Removes the folders of Bootwright from this host.", more: "It refuses while a context exists."},

		{name: "destroy", run: destroy, needs: toWrite, asks: forName,
			does: "Removes what this context made.",
			more: "What stands in a named unit goes too, and beside it what cannot be without it. Other units only use it, and stay. " + unitHelp,
			flags: []flag{{name: "--all", does: "Everything that this context made.", one: true},
				{name: "--name", value: "units", does: "Only these units and what goes with them, with commas between them.", one: true}}},
		{name: "forget", run: forget, needs: toWrite, asks: forName,
			does: "Drops the records of what is gone or cannot be reached any more.",
			more: "It contacts nothing, and what stands stays. What stands in a named unit is forgotten too. " + unitHelp,
			flags: []flag{{name: "--all", does: "The records of everything.", one: true},
				{name: "--name", value: "units", does: "Only these units and what stands in them, with commas between them.", one: true}}},
		{name: "status", run: status, needs: theContext, does: "Shows what stands, what failed, and the next command."},
		{name: "logs", run: logs, needs: theContext,
			does: "Shows what the work on a unit printed.", more: "Without `--name` it lists the logs. " + unitHelp,
			flags: []flag{{name: "--name", value: "unit", does: "The unit."}}},
		{name: "machine inspect", run: machineInspect, needs: theContext,
			does:  "Shows what the hardware or the provider reports about a machine.",
			more:  "It puts MAC addresses, UUID, power, medium and disks beside what is declared. It works before the first `apply`.",
			flags: []flag{name("The Machine.")}},
		{name: "machine power", run: machinePower, needs: toWrite, asks: forYes,
			does:  "Turns a machine on or off.",
			more:  "For off it asks the operating system to stop. When the machine is still on after 5 minutes, it cuts the power.",
			flags: []flag{name("The Machine."), {name: "--on", does: "Turns it on.", one: true}, {name: "--off", does: "Turns it off.", one: true}}},
		{name: "machine eject", run: machineEject, needs: toWrite, asks: forYes,
			does: "Takes a medium of this context out of a machine.", flags: []flag{name("The Machine.")}},
		{name: "ssh", run: ssh, needs: theContext, raw: true, takesWords: true,
			does: "Opens a login on a machine, or runs one command there.",
			more: "It ends with the exit code of that command. The shell of the machine reads the command:\n" +
				"  bootwright ssh --name store-01 -- systemctl status chronyd",
			flags: []flag{name("The Machine.")}},
		{name: "state list", run: stateList, needs: theContext, does: "Shows each commit that was used, and what it proves."},
		{name: "state show", run: stateShow, needs: theContext, does: "Shows one state, and what was not built from it.",
			flags: []flag{{name: "--state", value: "number", does: "The number that `state list` shows.", need: true}}},

		{name: "extension list", run: extensions, does: "Lists the products that this build knows."},
		{name: "extension show", run: extensions, does: "Shows the README of an extension, and the fields of its `config`.", flags: []flag{name("The extension.")}},
		{name: "addon list", run: addons, needs: contextIfNamed, does: "Lists the add-ons.",
			more: "With `--context` it also lists those in `addons/` of the input repository."},
		{name: "addon show", run: addons, needs: contextIfNamed, does: "Shows the README of an add-on.",
			flags: []flag{name("The add-on.")}},
		{name: "explain", run: explain, does: "Explains an error code or a kind of object.",
			flags: []flag{{name: "--code", value: "code", does: "The code of an error, for example `build.locked`.", one: true},
				{name: "--kind", value: "kind", does: "A kind of the input files, for example `Machine`.", one: true}}},
		{name: "version", run: version, does: "Shows which build this is."},
	}
}
