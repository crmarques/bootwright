# Command line

- **Area:** `cli` (rules `CLI-n`, codes `cli.*`)
- **Owns:** Commands, flags, output, exit codes
- **Related:** [build](../lifecycle/build.md), [context](../lifecycle/context.md),
  [safety](../lifecycle/safety.md)
- **Background:** `knowledge_base/controller/sudo-environment-assignments.md`,
  `knowledge_base/controller/terminal-output.md`

## Model

`bootwright [<noun>] <verb> [flags]`. Every value is a flag. A list is one value with
commas. The words after `--` go to a remote command unchanged.

**R** only reads. **C** changes something and asks. **D** can lose data and asks for
the name of the context ([consent](../lifecycle/safety.md#consent)).

| Command | Does | Mark |
| --- | --- | --- |
| `validate [--repository <path>] [--effective]` | Checks the input files on the disk. | R |
| `plan [--only <units>]` | Shows what `apply` would do, what gets lost and why. Contacts the platform. | R |
| `apply [--only <units>] [--parallel <n>]` | Builds what does not stand yet, and hands over to Git. | C, D |
| `capture [--name <units>] [--check]` | Brings the input files up to date with the platform. | C |
| `destroy (--all \| --name <units>)` | Removes what this context made. | D |
| `forget (--all \| --name <units>)` | Drops records of what is gone or cannot be reached any more. | D |
| `status` | Shows what stands, what failed, and the next command. | R |
| `logs [--name <unit>]` | Shows the logs of the calls. | R |
| `state list`, `state show --state <n>` | Shows the states of the input and what each one proves. | R |
| `runbook --to <dir>` | Writes how a person does the first build. | R |
| `export --to <file>` | Writes the context into one encrypted file. | R |
| `import --from <file> --repository <path> [--rebuild [--state <n>]]` | Makes a context from such a file. | C |
| `context fetch` | Brings the [copies of the repositories](../lifecycle/copies.md) up to date. | R |
| `context init --name <n> --repository <path>`, `context list`, `context use --name <n>`, `context take --from <file>`, `context delete --name <n> [--abandon]` | Manages contexts. `list` shows their ids. | C, R, C, C, D |
| `secret set --name <s> [--part <p>] [--from-file <f>] [--from-runbook]`, `secret generate [--name <s>]`, `secret list`, `secret reveal --name <s> [--part <p>]` | Manages the keyring. | C, C, R, R |
| `machine inspect --name <m>` | Reads identity, disks, power and media through the hardware controller. | R |
| `machine power --name <m> (--on \| --off)`, `machine eject --name <m>` | Turns a machine on or off, takes a medium out. | C |
| `ssh --name <m> [-- <command>]` | Opens a login on a machine. | R |
| `extension list`, `extension show --name <x>`, `addon list`, `addon show --name <a>` | Shows what can be used, with the README. | R |
| `controller install`, `controller check`, `controller uninstall` | Prepares this host, checks it, and removes Bootwright from it. | C, R, C |
| `explain (--code <c> \| --kind <k>)`, `version` | Help. | R |

| Flag | Meaning |
| --- | --- |
| `--context <name>` | The context. Default: the one that `context use` chose. |
| `-o text\|json` | The form of the output. Default `text`. |
| `--yes`, `--confirm <context>` | Answer the question ([consent](../lifecycle/safety.md#consent)). |
| `-h`, `--help` | Help of the command. |

A `<unit>` is `<Kind>/<name>`, or `<binding>@<cluster>` for an add-on.

## Rules

### Grammar

- **CLI-1** An unknown command, flag or value, a flag that is given twice, and a
  positional word MUST be refused before any effect (`cli.usage`).
- **CLI-7** No flag MUST take a secret value. It comes from a file, from standard
  input or from a question without echo.
- **CLI-21** A name that nothing has MUST be refused with the nearest names
  (`cli.unknown`). `destroy` and `forget` name no other one: it can be the machine next
  to the one that was meant.
- **CLI-35** A command that needs a context and has none MUST be refused
  (`cli.no-context`).

### Rights

- **CLI-52** A command that reads or changes a context, or looks into the folder of the
  contexts as `controller check` does, MUST run as `root`. When a person starts it
  without that right, Bootwright starts itself again through `sudo` and passes only the
  arguments and the variables of CLI-38.
- **CLI-38** An outside connection from the controller MUST use the proxy variables
  `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` of the environment for a command without
  a context, and the `EgressProfile` of the controller's `Machine` for one with a
  context.

### Output

- **OUTPUT-1** Results go to standard output. Questions, progress and errors go to
  standard error.
- **OUTPUT-2** With `-o json`, standard output MUST hold exactly one document with
  `command`, `exitCode`, `result` and `diagnostics`, also after an error.
- **OUTPUT-32** While units run, `apply` and `destroy` MUST show each running unit
  with its present step and time, and how many are done, wait and failed. On a
  terminal the lines refresh. Elsewhere each change is one line, and a sign of life
  comes each minute. A program of a vendor that any command downloads MUST be shown
  too, because no unit runs then.
- **OUTPUT-46** An error MUST give the code, the object, one sentence with the
  cause, and the next command. This advice never costs more than the problem: it first
  names the way that keeps everything, and what removes something only with the
  condition "when nobody needs it". Where it says to run a command again, that is the
  one that ran, but `apply` after `plan`.
- **OUTPUT-26** Text from a product or a file MUST be shown without control
  characters and with secret values replaced (SECRETS-12).
- **OUTPUT-10** Each command that changes something MUST end with the next command, or
  say that nothing is left to do.
- **OUTPUT-12** The exit code MUST follow this table.

| Exit code | Meaning |
| --- | --- |
| 0 | Done. |
| 1 | Something failed, or gave no answer. Some of it may stand. |
| 2 | Refused before any effect. |
| 3 | A check found a difference (`capture --check`), or a problem (`validate`, `controller check`). |
| 130 | Interrupted. |

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `cli.usage` | CLI-1 | Run the command with `--help`. |
| `cli.unknown` | CLI-21 | Use one of the named names. |
| `cli.no-context` | CLI-35 | Run `bootwright context use --name <name>`. For a platform of another controller, use `import`, and `context init` only for a new one. |
