# Command line

- **Area:** `cli` (rules `CLI-n`, codes `cli.*`)
- **Owns:** Command grammar, global flags, selection, context, proxy, preview
  and consent
- **Related:** [commands](commands.md), [output](output.md),
  [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md),
  [extensions](../core/extensions.md)
- **Background:** `knowledge_base/controller/sudo-environment-assignments.md`

## Model

A command line has one of two forms:

- `bootwright <noun> [<noun>] <verb> [flags]`, for example
  `bootwright git sync`;
- `bootwright <verb> [flags]`, for example `bootwright apply`.

`logs` is both: alone it reads a log, and `logs list` and `logs delete` manage
them.

Every value is a flag. There are no positional words, except the payload after
`--` of the commands that pass a command on. A list is one value with commas
and no spaces: `--name a,b`. Desired state declares. A flag only overrides a
declared value for one command.

The [command table](commands.md) marks each command: **R** reads, **C**
changes, **S** may have sensitive effects, **X** is a utility or a direct
session outside the lifecycle plan. It also says which of `--dry-run`,
`--yes` and `--accept` a command takes.

Commands are generic. They work on kinds, features and client programs, and
the [extensions](../core/extensions.md) of the context supply those. For
example, `maintenance replace disk` works for each kind whose implementation
has the feature `replaceDisk`.

A command is **attended** when standard input and standard output are
terminals and the output is `text`. Otherwise it is **unattended**. A command
with `-o json` or `-o yaml` is always unattended.

| Group | Commands |
| --- | --- |
| Belongs to no context | `runbook`, `controller install`, `controller uninstall`, `controller status`, every `controller trust` command, every `catalog` command, `logs --controller`, `logs list --controller`, `logs delete --controller`, `version`, `help`, `completion`, `context init`, `context use`, `context list`, `context current`, `context delete`, `recovery inspect`, `recovery verify`, `recovery reconstruct`, `recovery restore` |
| Uses the named or current context when there is one | `validate --from-dir` ([input](../lifecycle/input.md)), and `controller check`, which else checks only the host ([controller](../infra/controller.md)) |
| Uses a context only when `--context` names one | `explain`, `schema` (CLI-49) |
| Belongs to a context | Every other command. An `access` command acts on the session policy of its context ([access](../trust/access.md)). |

To continue work, run `apply` or `destroy` again: it takes the newest input
and goes on with each unfinished step. `operation list` and `operation show
--id <id>` inspect an operation. `operation resume --id <id>` continues one
with exactly its recorded scope and pins. `recovery activate --point <id>`
handles a restored [recovery point](../lifecycle/recovery.md). Each path needs
its own consent.

| Flag | Values | Meaning |
| --- | --- | --- |
| `--context <name>` | a context name | The context of the command. Default: the current context. |
| `-o, --output` | `text`, `json`, `yaml` | The form of the output. Default `text`. |
| `--color` | `auto`, `always`, `never` | Default `auto` colors terminal streams unless `NO_COLOR` is set or `TERM=dumb`. JSON and YAML never have color. |
| `-h, --help` | | Prints the help of the command. |
| `--kind <Kind>` | a kind | The kind of the objects that the command selects (CLI-48). |
| `--name <a,b>` | names | The objects, by name. `destroy` and `forget` without `--kind` take kind-qualified names, `<Kind>/<name>` (DESTROY-57 in [destroy](../lifecycle/destroy.md)). |
| `-l, --selector <expr>` | a Kubernetes label selector | The objects, by label. |
| `--dry-run` | | Shows what the command would do and changes nothing. |
| `--yes` | | Answers the ordinary question. |
| `--accept <id>` | 12 hex digits | Accepts the plan whose acceptance id is `<id>`, with its sensitive effects and confirmations. |
| `--leave-out <name>:<step>` | A confirmation of the plan, repeatable | Keeps that confirmation out of the plan. Its step waits (SAFETY-83). |

`-o`, `--color` and `-h` are global: every command takes them. `--name` also
names other things where [commands](commands.md) says so, for example a
context or a catalog entry. Only the selection flags select objects.

## Rules

### Grammar

- **CLI-1** If a command line names a command, a flag or a fixed flag value
  that this file or [commands](commands.md) does not list for it, Bootwright
  MUST refuse it with `cli.usage` before any change. The delegated entry
  `__bootwright_delegate` of [access](../trust/access.md) is the one unlisted
  command: only `sudo` runs it, and help and completion never show it.
- **CLI-47** An extension MUST NOT add a command, a flag or a fixed flag
  value. It adds features, `config` fields and clients that the generic
  commands use.
- **CLI-2** Bootwright MUST refuse a positional word with `cli.usage`, except
  the words after `--` of `machine exec`, `cluster exec` and
  `cluster client`, and the command after `--` that `access check` evaluates.
- **CLI-3** When a command line has `--` and the command is not refused,
  Bootwright MUST pass every word after it unchanged to the remote command or
  the client, a Bootwright flag included. ACCESS-27 states the words that
  `cluster client` refuses.
- **CLI-4** If a command line gives a single-value flag twice, gives an empty
  value or an empty list item, or lacks a flag that the command needs,
  Bootwright MUST refuse it with `cli.usage` and name the flag.
  `--candidate` is repeatable, with a distinct repository name per entry.
- **CLI-5** If a command line combines flags that the command does not allow
  together, Bootwright MUST refuse it with `cli.usage` and name the flags.
- **CLI-6** If `machine rsh`, `machine exec`, `cluster rsh`, `cluster exec`
  or `cluster client` is given `-o json` or `-o yaml`, Bootwright MUST refuse
  it with `cli.usage`.
- **CLI-7** Bootwright MUST NOT take a secret value as the value of any flag.
- **CLI-8** When a flag overrides a declared value, Bootwright MUST use it
  for that one command only and MUST NOT change desired state.

There are no aliases and no abbreviations. A command that stores a secret
value reads it from a file or from standard input, because arguments show in
process lists and in shell history.

### Selection

- **CLI-19** Every command that takes a comma-separated name list MUST also
  take `-l` or `--selector`. It matches Machine labels for machine commands,
  GitRepository labels for Git commands and Secret labels for generation. An
  ordered batch takes labels in lexical order of name; explicit names give
  another order. If a command line gives both `--name` and `--selector`,
  Bootwright MUST refuse it with `cli.usage`.
- **CLI-48** `--kind`, and the `<Kind>` of `<Kind>/<name>`, MUST accept every
  [kind](../api/kinds.md) that can be an input file. If the kind is unknown,
  Bootwright MUST refuse with `cli.usage` and name the kinds.
- **CLI-20** If a `--selector` value is empty or is not Kubernetes label
  selector syntax (`k=v`, `k!=v`, `k in (a,b)`, `k notin (a)`, `k`, `!k`),
  Bootwright MUST refuse it with `cli.usage`.
- **CLI-21** If `--name` lists a name that no object of that kind has,
  Bootwright MUST refuse the command with `cli.unknown-object` before any
  change. For `apply` and `get` a name counts only when it is declared at the
  commit that the command reads; for `destroy` and `forget` a name also counts
  when the context records it ([destroy](../lifecycle/destroy.md)).
- **CLI-22** If a selector on a command marked C, S or X matches no object,
  Bootwright MUST refuse the command with `cli.empty-selection` before any
  change.
- **CLI-23** When a selector on a command marked R matches no object,
  Bootwright MUST give an empty result and no diagnostic.
- **CLI-24** Bootwright MUST match `--name` and `--selector` against the
  objects at the commit of `blueprint` that the command pins (PLAN-1), or
  at the head of the copy when the command pins none.
- **CLI-41** Bootwright MUST allow `--with-bindings` only on `apply` and
  `preflight` with an explicit kind and a name list or selector, and refuse
  other uses with `cli.usage`. The [plan](../lifecycle/plan.md) expands the
  selection. The flag is part of the preview, the continuation and the
  acceptance id.

### Asking and consent

- **CLI-25** Before its first change, a command marked C or S MUST show what
  it will do and ask one question that names the context and the objects it
  changes. It MUST NOT ask when `--dry-run` or `--accept` is given, or when
  `--yes` is given and the plan has no sensitive effect and no confirmation.
- **CLI-26** For a plan without sensitive effects and confirmations,
  Bootwright MUST take only `y` or `yes` as the answer yes; every other answer
  and the end of input are the answer no.
- **CLI-27** For a plan with a sensitive effect or a confirmation, an attended
  command MUST take only the acceptance id of the plan, typed at the question,
  as the answer yes.
- **CLI-28** When the operator answers no, Bootwright MUST end the command
  with `cli.not-confirmed` and change nothing.
- **CLI-29** If an unattended command has changes to make, no sensitive
  effect, no confirmation, and neither `--yes` nor `--accept`, Bootwright MUST
  refuse it with `cli.not-confirmed` before any change. `--accept` with the
  plan's acceptance id (SAFETY-48) or `--yes` accepts such a plan.
- **CLI-30** Bootwright MUST NOT take `--yes` as the acceptance of a sensitive
  effect or a confirmation (SAFETY-4), as the choice of a target or of a
  `--release-rebuild` way, or as the acceptance of a changed host key.
- **CLI-31** On each command and flag of this list, Bootwright MUST take the
  acceptance id only from the operator's answer at the question:
  - `forget`
  - `recovery reconstruct --from-git`
  - `context delete --abandon`
  - `controller uninstall --discard-unreadable`
  - `controller trust signer add`
  - `controller trust approve --from-url`
  - `controller trust revoke --remove`
- **CLI-32** If a command or flag that CLI-31 names is unattended,
  Bootwright MUST refuse it with `cli.not-confirmed` before any change.
- **CLI-33** When `--dry-run` is given, Bootwright MUST show what the command
  would do, with the acceptance id when the command takes `--accept` and
  the plan changes something. It MUST ignore `--yes` and `--accept`, ask no
  question, and change no native object, record, copy, keyring or Git server.

[Consent](../lifecycle/consent.md) refuses an unattended command with sensitive
effects and no matching `--accept`, and defines the id (SAFETY-19). A commit
that is merged after the dry run changes the id.

### Continue and check

- **CLI-42** `operation resume --id` MUST use the recorded selection without
  expanding its scope. An unknown id, or an operation that cannot be resumed,
  refuses before any effect (`apply.not-resumable`).
- **CLI-43** `preflight` MUST keep local and native checks distinct. It checks
  the selected plan, local bindings and credential readiness; only
  `--observe` requests native observations. It reports each check as
  `passed`, `unverified` or `blocked`. A completed check with blockers has
  exit code 1. Exit code 0 with unverified checks leaves those checks
  outstanding. It never gives execution consent. Inspection and access checks
  never lend credentials.
- **CLI-45** Bootwright MUST apply to `recovery activate`, `secret rotate`
  and the `maintenance` commands the same evidence checks and the same
  consent (SAFETY-4) as to the `apply` or `destroy` whose steps they run.

### Contexts

- **CLI-34** A command that belongs to a context MUST use the context that
  `--context` names, or the current context when the flag is absent.
- **CLI-35** If no context is named and none is current, or the named
  context does not exist, Bootwright MUST refuse the command with
  `cli.no-context`. Without a context, the commands of the second row of the
  table in [Model](#model) run without one.
- **CLI-36** If a command that belongs to no context is given `--context`,
  Bootwright MUST refuse it with `cli.usage`.
- **CLI-37** A command that belongs to a context MUST NOT read or change the
  copies, the keyring or the records of another context.

### The proxy

- **CLI-38** A command that belongs to no context MUST make every outside
  connection through the proxy variables `HTTPS_PROXY` and `NO_PROXY` of its
  environment, each in either case. This covers `catalog artifact add
  --from-url` and `--from-url-file`, the `--from-url` of
  `controller trust signer add` and `controller trust approve`, and the
  `dnf` call of `controller install`. An unset `HTTPS_PROXY` means a direct
  connection, and `NO_PROXY` alone changes nothing. A dry run reads no
  variable.
- **CLI-50** Before it asks `sudo` for privilege, Bootwright MUST check both
  values. The proxy is an `http` or `https` URL with a host and an optional
  port, and no user, path, query or fragment. Each `NO_PROXY` entry is a host
  name, a `.domain` suffix, an IP address or a CIDR. A value outside this
  grammar, or two spellings of one name with different values, is refused
  with `cli.proxy-invalid`, naming the variable and never its value.
- **CLI-51** When the command elevates, Bootwright MUST pass the checked
  values as `NAME=value` arguments before the `--` of `sudo`, and MUST NOT
  pass any other variable. If the sudoers policy forbids setting them, `sudo`
  refuses the command and the operator adds the `SETENV` tag to the rule.
- **CLI-39** A command that belongs to a context MUST make each outside HTTP
  or HTTPS connection from the controller through the `Proxy` of the profile
  that `spec.egressProfileRef` selects. It MUST connect directly to a
  destination in `spec.noProxy` of that profile, when no proxy is declared,
  and where the file of a kind says so, such as for a hardware controller
  ([machines](../infra/machines.md)). It MUST NOT read `HTTPS_PROXY` or
  `NO_PROXY`.

The proxy of a context is part of its desired state, so a shell variable
cannot change the result for the platform. An SSH connection never goes
through the proxy.

### Help

- **CLI-9** When `-h` or `--help` is given, Bootwright MUST print the help of
  that command and nothing else, without checking its other flags.
- **CLI-10** The help of a command MUST list every flag of the command with
  its default, and the mark of the command. Switches default to off and
  optional values to unset, unless the help names another default.
- **CLI-11** `bootwright help` MUST print the lifecycle verbs and the nouns,
  each with its one-line summary and mark, in the groups and the order of the
  table below. The help of a noun groups its own commands by task. The help
  of one command is `bootwright <command> --help` or
  `bootwright help <command>`. The command paths of the
  [command tree](commands.md) MUST stay stable.
- **CLI-12** If a command line names no command, or names a noun without a
  verb, Bootwright MUST refuse it with `cli.usage` and print the help of that
  level on standard output, with the same text as explicit help and no extra
  error. Exit code 2 tells it from successful help. In document mode the
  plain help is in `result.help`.
- **CLI-52** For any other malformed or incomplete command, Bootwright MUST
  report the specific problem, the synopsis and a command that opens its help,
  before it accesses the controller.

| Group | Entries |
| --- | --- |
| Provisioning | `validate`, `preflight`, `diff`, `apply` |
| Inspection | `get`, `status`, `logs` |
| Environment | `context`, `git`, `secret`, `access` |
| Infrastructure | `machine`, `cluster` |
| Lifecycle | `operation`, `maintenance`, `recovery`, `destroy`, `forget` |
| Administration | `controller`, `catalog` |
| Reference | `explain`, `schema`, `completion`, `version`, `help` |

### Reference commands

- **CLI-13** `version`, `help`, `completion`, `explain` and `schema` MUST NOT
  contact the network. They MUST NOT read a context, except `explain` and
  `schema` with `--context`.
- **CLI-49** `explain` and `schema` MUST cover the core and the extensions that
  the build ships. With `--context` they MUST cover the core and the extensions
  that the head of the `blueprint` copy of that context lists, and read nothing
  else of it. A message that names `explain` for a code of an extension that the
  build does not ship MUST include `--context`. `explain` MUST answer a code of
  the core also when the context cannot be read.
- **CLI-14** `bootwright version` MUST print the version and the build id of
  Bootwright, the API version that it reads (`bootwright.io/v1alpha1`) and
  the extension protocol numbers that it speaks. It never inspects a checkout.
- **CLI-53** A native or container build from Git MUST record the full commit
  in `build` and the state of the working tree in `source` (`clean` or
  `modified`). A clean release tag at HEAD gives the version. Otherwise the
  version is `devel+<commit>`, with `.dirty` for local changes. A missing Git
  fact is `unknown`, and the build warns when it cannot read the checkout.
- **CLI-15** `bootwright completion --shell <shell>` MUST print on standard
  output a script for `bash`, `zsh`, `fish` or `powershell` that completes
  commands, flags and fixed flag values. It still offers unused flags and
  values after earlier flags. CLI-4 does not change.
- **CLI-16** `bootwright explain --code <code>` MUST print the row of that
  code from the diagnostics table of the file that owns it, in the core specs
  or in the `specs/` of an extension: class, when, and what the operator does.
- **CLI-17** If `explain` names a code that no covered file lists, Bootwright
  MUST refuse it with `cli.usage`.
- **CLI-18** `bootwright schema` MUST print one JSON Schema document (draft
  2020-12) with the envelope, the types, the allowed values and the closed
  field sets of all covered kinds, or of the one kind that `--kind` names. It
  comes from the [definitions](../api/definitions.md). `--view authored` is
  the default. Another view is refused with `cli.usage`.
- **CLI-54** The view `authored` MUST allow the omission of fields that an
  object can inherit. The view `effective` MUST require them. Both keep the
  required envelope fields, explicit choices, policy restrictions and
  conditional alternatives of the definitions, such as the access of a
  provided Machine, delegated kinds, repository transports and tool selectors.

The schema does not state rules between objects, such as references and
capabilities. Only `validate` decides whether input is valid.

### Failure of Bootwright

- **CLI-40** If Bootwright reaches a state that its own design excludes, it
  MUST end the command with `cli.defect` and name the operation id when there
  is one.
- **CLI-46** A panic that reaches Bootwright's own code, in any goroutine,
  MUST end the command as CLI-40 states, in the selected output mode, and no
  further step starts. The diagnostic names the source location of the panic
  in `details.location`. The stack trace goes to the operation log and
  nowhere else; a command without one keeps only the location.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `cli.usage` | usage | An unknown command or flag, or a wrong value: CLI-1, CLI-2, CLI-4, CLI-5, CLI-6, CLI-12, CLI-17, CLI-18, CLI-19, CLI-20, CLI-36, CLI-41, CLI-48, CLI-52. Also a refused word of `cluster client` (ACCESS-27), a delegated command without `--context` or with an `--ssh-*` flag (ACCESS-36, ACCESS-45), an output folder that is not empty for `git clone` or a `catalog` export, an output path that the invoking account cannot write or an output file that exists (CONTROLLER-55), `logs --follow -o yaml` (OUTPUT-29), and a selection that `logs delete` does not take (STATE-122, STATE-126). | Run `bootwright <command> --help` and correct the command line. |
| `cli.defect` | defect | CLI-40, CLI-46, OUTPUT-36: Bootwright hit a bug, panicked, or met an error that carries no code. | Run `bootwright logs --operation <id>` and report the defect with the operation id. When there is no operation, report it with the diagnostic and the output of `bootwright version`. |
| `cli.empty-selection` | refused | CLI-22: a selector on a command marked C, S or X matches no object. | Run `bootwright get --kind <Kind> -l <selector>` to see what matches, then correct the selector or the labels. |
| `cli.unknown-object` | refused | CLI-21, ACCESS-9: a `--name` or selector names no declared object (or, for `destroy` and `forget`, no declared or recorded object). | Run `bootwright get --kind <Kind>` for the declared names and correct `--name`. |
| `cli.no-context` | refused | CLI-35: no context is named or current, or the named one does not exist. | Run `bootwright context list`, then `bootwright context use --name <name>` or pass `--context`. When none exists, run `bootwright context init --name <name> --default`. |
| `cli.proxy-invalid` | refused | CLI-50: `HTTPS_PROXY` or `NO_PROXY` of a command that belongs to no context is outside the grammar, or the two spellings of one name differ. | Set the named variable to `http://host[:port]` or `https://host[:port]` without a user, or a comma-separated list of hosts, `.domain` suffixes, IP addresses and CIDRs, or unset it. Under `sudo`, add the `SETENV` tag to the rule when `sudo` refuses to set the variables. |
| `cli.not-confirmed` | refused | CLI-28, CLI-29, CLI-32: the operator answered no or typed a wrong acceptance id, an unattended command has neither `--yes` nor `--accept`, or an attended-only command runs unattended. | Run the command at a terminal with text output and answer `yes` or type the acceptance id. In a script, add `--yes` or `--accept <id>` where the command accepts it; the commands and flags of CLI-31 never run unattended. |
