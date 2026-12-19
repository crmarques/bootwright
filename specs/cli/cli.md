# Command line

- **Area:** `cli` (rules `CLI-n`, codes `cli.*`)
- **Owns:** Command grammar, global flags, selection, context, proxy, preview and
  consent
- **Related:** [commands](commands.md), [output](output.md),
  [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md)

## Model

A command line has one of two forms:

- `bootwright <noun> [<noun>] <verb> [flags]`, for example `bootwright git sync`;
- `bootwright <verb> [flags]`, for example `bootwright apply`.

Every value is a flag. There are no positional words, except the payload after
`--` of the commands that pass a command on. A list is one value with commas
and no spaces: `--name a,b`. Desired state declares. A flag only overrides a
declared value for one command.

The [command table](commands.md) marks reads **R**, changes **C** and
potentially sensitive effects **S**. **X** covers utilities and direct
sessions outside the lifecycle plan. Commands passed to a remote shell or
vendor client can change the platform. Commands marked C or S have `--dry-run` and
`--yes`. Every command marked S, or marked C with a condition for S, also has
`--accept`, except `forget`, `recovery reconstruct --from-git` and `controller uninstall`.
[commands](commands.md) does not repeat these three flags.

Use `operation list` and `operation show --id <id>` to inspect a run.
For an unfinished apply or destroy, `operation resume --id <id>` reuses
the recorded scope and pins. Repeating the same command and scope also
resumes the work. Use `operation replan --id <id> --dry-run` to review
current intent for that scope. The ID identifies the latest attempt.
`recovery activate --point <point-id>` handles a restored
[recovery point](../lifecycle/state.md). Each path requires its own consent.

A command is **attended** when standard input and standard output are
terminals and the output is `text`. Otherwise it is **unattended**. A command
with `-o json` or `-o yaml` is always unattended.

A command **belongs to no context** when it is one of: `controller install`,
`controller uninstall`, every `catalog` command, `version`, `help`, `completion`,
`explain`, `schema`, `context init`, `context use`, `context list`,
`context current`, `context delete`, `recovery inspect`, `recovery verify`,
`recovery reconstruct`, `controller status` and `recovery restore`. Every other command belongs to a
context. An `access` command acts on the session policy of its context
([access](../trust/access.md)).

`controller check` uses the named or current context. With neither it checks
only the host. See [controller readiness](../base/controller.md).

`validate --from-dir` needs no context: it uses the named or current context
when there is one, and runs without one otherwise ([input](../lifecycle/input.md)).

| Flag | Values | Meaning |
| --- | --- | --- |
| `--context <name>` | a context name | The context of a command that belongs to a context. Default: the current context. |
| `-o, --output` | `text`, `json`, `yaml` | The form of the output. Default `text`. |
| `--color` | `auto`, `always`, `never` | Default `auto` colors terminal streams unless `NO_COLOR` is set or `TERM=dumb`. JSON and YAML never have color. |
| `-h, --help` | | Prints the help of the command. |
| `--kind <Kind>` | an API kind | The kind of the objects that the command selects. |
| `--name <a,b>` | names | The objects, by name. `destroy` and `forget` without `--kind` take kind-qualified names, `<Kind>/<name>` ([DESTROY-57](../lifecycle/destroy.md#selection)). |
| `-l, --selector <expr>` | a Kubernetes label selector | The objects, by label. |
| `--dry-run` | | Shows what the command would do and changes nothing. |
| `--yes` | | Answers the ordinary question. |
| `--accept <id>` | 12 hex digits | Accepts the plan whose acceptance id is `<id>`, with its sensitive effects. |

`-o`, `--color` and `-h` are global: every command takes them. `--context` is
taken by every command that belongs to a context. `--name` also names other
things where [commands](commands.md) says so, for example a context or a
catalog entry. Only the selection flags select objects. A selection flag that
the syntax of a command in [commands](commands.md) does not show is refused by
CLI-1.

## Rules

### Workflow boundaries

- **CLI-42** Resuming or replanning by ID MUST recover the recorded
  selection without expanding its scope. A stale ID or different operation
  refuses before any effect.
- **CLI-43** Preflight MUST keep local and native checks distinct. Check
  the selected plan, local bindings and credential readiness. Only
  `--observe` requests native observations. Report checks as `passed`,
  `unverified` or `blocked`. A completed check with blockers exits 1. Exit 0 with unverified
  checks leaves those checks outstanding. Never issue execution consent
  from preflight. Inspection and access checks never lend credentials.
- **CLI-45** Bootwright MUST apply to `recovery activate`, `secret rotate`
  and the `maintenance` commands the same evidence checks and the same
  consent ([SAFETY-4](../lifecycle/safety.md)) as to the `apply` or
  `destroy` whose steps they run.

### Grammar

- **CLI-1** If a command line names a command, a flag or a fixed flag value
  that this file or [commands](commands.md) does not list, Bootwright MUST
  refuse it with `cli.usage` before any change. The delegated entry
  `__bootwright_delegate` of [access](../trust/access.md) is the one unlisted
  command: only `sudo` runs it, and help and completion never show it.
- **CLI-2** Bootwright MUST refuse a positional word with `cli.usage`, except
  the words after `--` of `machine exec`, `cluster exec`, `cluster oc` and
  `cluster kubectl`. `access check` accepts an exact command after `--` for evaluation.
- **CLI-3** When a command line has `--` and the command is not refused,
  Bootwright MUST pass every word after it unchanged to the remote command or
  the vendor client, a Bootwright flag included. [access](../trust/access.md)
  refuses the words after `--` of `cluster oc` and `cluster kubectl` that name
  a credential or an endpoint.
- **CLI-4** If a command line gives a single-value flag twice, gives an empty
  value or an empty list item, or lacks a flag that the command needs,
  Bootwright MUST refuse it with `cli.usage` and name the flag.
  `--candidate` is repeatable, with a distinct repository name per entry.
- **CLI-5** If a command line combines flags that the command does not allow
  together, Bootwright MUST refuse it with `cli.usage` and name the flags.
- **CLI-6** If `machine rsh`, `machine exec`, `cluster rsh`, `cluster exec`,
  `cluster oc` or `cluster kubectl` is given `-o json` or `-o yaml`,
  Bootwright MUST refuse it with `cli.usage`.
- **CLI-7** Bootwright MUST NOT take a secret value as the value of any flag.
- **CLI-8** When a flag overrides a declared value, Bootwright MUST use it
  for that one command only and MUST NOT change desired state.

There are no aliases and no abbreviations. A command that stores a secret
value reads it from a file or from standard input: the arguments of a command
show in process lists and in shell history.

### Information commands

- **CLI-9** When `-h` or `--help` is given, Bootwright MUST print the help of
  that command and nothing else, without checking its other flags.
- **CLI-10** The help of a command MUST list every flag of the command with
  its default, and the mark of the command.
- **CLI-11** `bootwright help` MUST print the top-level help: the lifecycle
  verbs and the nouns, each with its one-line summary and mark, in these
  groups and this order: Provisioning (`validate`, `preflight`, `diff`,
  `apply`), Inspection (`get`, `status`, `logs`), Environment (`context`,
  `git`, `secret`, `access`), Infrastructure (`machine`, `cluster`),
  Lifecycle (`operation`, `maintenance`, `recovery`, `destroy`, `forget`),
  Administration (`controller`, `catalog`) and Reference (`explain`,
  `schema`, `completion`, `version`, `help`). The help of a noun groups its
  own commands by task. The help of
  one command is `bootwright <command> --help` or `bootwright help <command>`.
  Keep the paths in the command table stable.
  Boolean switches default to off and optional values to unset unless their
  help names another default.
- **CLI-12** If a command line names no command, or names a noun without a
  verb, Bootwright MUST refuse it with `cli.usage` and print the help of that
  level. Text matches explicit help on stdout with no extra error. Exit 2
  distinguishes an incomplete invocation from successful help. In document
  mode return plain help in `result.help` with the corresponding status.
  A malformed or incomplete leaf reports the specific problem, its synopsis
  and a command to open its help before accessing the controller.
- **CLI-13** `version`, `help`, `completion`, `explain` and `schema` MUST NOT
  read a context or contact the network.
- **CLI-14** `bootwright version` MUST print the version and the build id of
  Bootwright and the API version that it reads (`bootwright.io/v1alpha1`).
  Native and container builds from Git MUST record the full commit in
  `build` and the working tree state in `source` (`clean` or `modified`).
  A clean release tag at HEAD supplies the version. Otherwise report
  `devel+<commit>` and append `.dirty` for local changes. Report missing
  Git facts as `unknown`. Warn at build time when a checkout cannot be
  read. Never inspect the checkout at runtime.
- **CLI-15** `bootwright completion --shell <shell>` MUST print on standard
  output a script for `bash`, `zsh`, `fish` or `powershell` that completes
  commands, flags and fixed flag values. Completion MUST still offer
  unused flags and values after previously supplied flags, without
  changing the duplicate-flag rules for command execution.
- **CLI-16** `bootwright explain --code <code>` MUST print the row of that
  code from the diagnostics table of the file that owns it: class, when, and
  what the operator does.
- **CLI-17** If `explain` names a code that no file lists, Bootwright MUST
  refuse it with `cli.usage`.
- **CLI-18** `bootwright schema` MUST print one JSON Schema document (draft
  2020-12) with the envelope, the types, the allowed values and the closed
  field sets of all kinds, or of the one kind that `--kind` names.
  Default to `--view authored` for editing. Allow omission of inheritable
  fields. `--view effective` enforces completeness after inheritance.
  Both views constrain provided Machine access, exclusive OpenShift platforms,
  reviewed delegated kinds, repository transports and tool selectors.
  Both preserve required envelope fields, explicit choices, policy restrictions
  and conditional alternatives. Reject other views with `cli.usage`.

The schema does not state rules between objects, such as references and
capabilities. Only `validate` decides whether input is valid.

### Selection

- **CLI-19** Every command accepting a comma-separated name list MUST also
  accept `-l` or `--selector`. Match Machine labels for machine commands,
  GitRepository labels for Git commands and Secret labels for generation.
  For ordered batches, resolve labels in lexical name order. Use explicit
  names when publication order matters. If a command line gives both `--name` and `--selector`,
  Bootwright MUST refuse it with `cli.usage`.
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
  objects at the commit of `blueprint` that the command pins (`PLAN-1`), or
  at the head of the copy when the command pins none.

The selector forms map to `matchLabels` and `matchExpressions` of
[objects](../api/objects.md). A selector inside an object that selects nothing
is a note that [objects](../api/objects.md) owns.

- **CLI-41** Bootwright MUST allow `--with-bindings` only on `apply` and `preflight` with
  an explicit kind and a name list or selector. Reject other uses with
  `cli.usage`. The [plan](../lifecycle/plan.md#scope) expands the selection.
  Include this flag in preview, continuation and acceptance identity.

### Asking and consent

- **CLI-25** Before its first change, a command marked C or S MUST show what
  it will do and ask one question that names the context and the objects it
  changes. It MUST NOT ask when `--dry-run` or `--accept` is given, or when
  `--yes` is given and the plan has no sensitive effect.
- **CLI-26** For a plan without sensitive effects, Bootwright MUST take only
  `y` or `yes` as the answer yes; every other answer and the end of input are
  the answer no.
- **CLI-27** For a plan with sensitive effects, an attended command MUST take
  only the acceptance id of the plan, typed at the question, as the answer
  yes.
- **CLI-28** When the operator answers no, Bootwright MUST end the command
  with `cli.not-confirmed` and change nothing.
- **CLI-29** If an unattended command has changes to make, no sensitive
  effect, and neither `--yes` nor `--accept`, Bootwright MUST refuse it with
  `cli.not-confirmed` before any change. `--accept` with the plan's
  acceptance id ([SAFETY-48](../lifecycle/safety.md)) or `--yes` accepts
  such a plan.
- **CLI-30** Bootwright MUST NOT take `--yes` as the acceptance of a sensitive
  effect (`SAFETY-4`), as the choice of a target or of a `--release-rebuild`
  way, or as the acceptance of a changed host key.
- **CLI-31** On `forget`, `recovery reconstruct --from-git`, `context delete
  --abandon`, `controller uninstall --discard-unreadable`,
  `controller trust signer add`, `controller trust approve --from-url` and
  `controller trust revoke --remove`, Bootwright MUST take the acceptance
  id only from the operator's answer at the question.
- **CLI-32** If a command or flag that CLI-31 names is unattended,
  Bootwright MUST refuse it with `cli.not-confirmed` before any change.
- **CLI-33** When `--dry-run` is given, Bootwright MUST show what the command
  would do, with the acceptance id when the command takes `--accept` and
  the plan changes something, ignore
  `--yes` and `--accept`, ask no question, and change no native object,
  record, copy, keyring or Git server.

An unattended command with sensitive effects and no matching `--accept` is
refused by [safety](../lifecycle/safety.md), which also checks the id against
the plan. The id that `--dry-run` shows is the id that the same command
accepts while its pinned commits, its resolved scope and its sensitive
effects stay the same ([SAFETY-19](../lifecycle/safety.md)). A commit merged
after the dry run changes the id.

### Contexts and the proxy

- **CLI-34** A command that belongs to a context MUST use the context that
  `--context` names, or the current context when the flag is absent.
- **CLI-35** If no context is named and none is current, or the named
  context does not exist, Bootwright MUST refuse the command with
  `cli.no-context`, except `validate --from-dir`.
- **CLI-36** If a command that belongs to no context is given `--context`,
  Bootwright MUST refuse it with `cli.usage`.
- **CLI-37** A command that belongs to a context MUST NOT read or change the
  copies, the keyring or the records of another context.
- **CLI-38** A command that belongs to no context MUST make every outside
  connection through the proxy variables `HTTPS_PROXY` and `NO_PROXY` of its
  environment, each in either case. This covers `catalog artifact add
  --from-url` and `--from-url-file`, the `--from-url` of
  `controller trust signer add` and `controller trust approve`, and the
  `dnf` call of `controller install`. A dry run reads no variable. Bootwright MUST check both values
  before it asks `sudo` for privilege: the proxy is an `http` or `https` URL
  with a host and an optional port, and no user, path, query or fragment; each
  `NO_PROXY` entry is a host name, a `.domain` suffix, an IP address or a
  CIDR. An unset `HTTPS_PROXY` means a direct connection, and `NO_PROXY` alone
  changes nothing. If one name is set in both cases to different values, or a
  value is outside this grammar, Bootwright MUST refuse the command with
  `cli.proxy-invalid`, naming the variable and never its value. When the
  command elevates, Bootwright MUST pass the checked values to the elevated
  process as `NAME=value` arguments before the `--` of `sudo`, and MUST NOT
  pass any other variable. If the sudoers policy forbids setting them, `sudo`
  refuses the command and the operator adds the `SETENV` tag to the rule.
- **CLI-39** A command that belongs to a context MUST make each outside HTTP
  or HTTPS connection from the controller through the `Proxy` that
  profile selected by `spec.egressProfileRef` names, except a connection
  that the file of its kind makes directly, such as a connection to a BMC
  ([machines](../base/machines.md)). It MUST connect directly to a destination
  in `spec.noProxy` of that profile or when no proxy is declared,
  and MUST NOT read `HTTPS_PROXY` or `NO_PROXY`.

The proxy of a context is part of its desired state, so a shell variable
cannot change the result of a command for the platform. An SSH connection
never goes through the proxy.

### Failure of Bootwright

- **CLI-40** If Bootwright reaches a state that its own design excludes, it
  MUST end the command with `cli.defect` and name the operation id when there
  is one.
- **CLI-46** A panic that reaches Bootwright's own code, in any goroutine,
  MUST end the command as CLI-40 states, in the selected output mode, and no
  further step starts. The diagnostic names the source location of the panic
  in `details.location`. The stack trace goes to the operation log and
  nowhere else; a command without one keeps only the location.

## Scenarios

### CLI-S1 An ordinary change at a terminal

Proves: CLI-25, CLI-26.

- Given a terminal and a changed input of the `nmstate` binding, which targets `role: workload`
- When the operator runs `bootwright apply --kind OpenShiftCluster --name ocp-east`
- Then Bootwright shows the plan and asks one question that names the context and `ocp-east`
- And the operator answers `yes`, and Bootwright starts the steps

### CLI-S2 A script without `--yes`

Proves: CLI-25, CLI-29.

- Given a script with no terminal and a plan with ordinary changes only
- When it runs `bootwright apply -o json` without `--yes` and without `--accept`
- Then Bootwright refuses the command with `cli.not-confirmed` and changes nothing
- And the same command with `--yes` starts without a question

### CLI-S3 Sensitive effects in automation

Proves: CLI-25, CLI-30, CLI-33.

- Given a script and a copy of `governance` that has diverged from the server
- When it runs `bootwright git publish --name governance --force --dry-run`
- Then Bootwright prints the plan and the acceptance id `3f9a1c0b2e7d` and changes nothing
- And the same command with `--dry-run --accept 3f9a1c0b2e7d` also changes nothing
- And the same command with `--yes` and no id is refused with `safety.acceptance-required`
- And the same command with `--accept 3f9a1c0b2e7d` asks no question and starts

### CLI-S4 Selections that are refused

Proves: CLI-19, CLI-22, CLI-23.

- Given no cluster with the label `role: archive`
- When the operator runs `bootwright apply --kind OpenShiftCluster -l role=archive`
- Then Bootwright refuses the command with `cli.empty-selection` and changes nothing
- And `bootwright get --kind OpenShiftCluster -l role=archive` prints an empty result and no diagnostic
- And `bootwright get --kind OpenShiftCluster --name ocp-east -l role=hub` is refused with `cli.usage`

### CLI-S5 Forget is attended only

Proves: CLI-1, CLI-31, CLI-32.

- Given the cluster `ocp-west` that can no longer be reached
- When a script runs `bootwright forget --kind OpenShiftCluster --name ocp-west --accept 3f9a1c0b2e7d`
- Then Bootwright refuses the command with `cli.usage`, because `forget` has no `--accept`
- And the same command without `--accept` in the script is refused with `cli.not-confirmed`
- And at a terminal, the operator types the acceptance id at the question

### CLI-S6 No current context

Proves: CLI-13, CLI-14, CLI-35.

- Given a controller with no current context
- When the operator runs `bootwright status`
- Then Bootwright refuses the command with `cli.no-context`
- And `bootwright validate --from-dir input-files` checks the folder without a context
- And `bootwright version` prints the version, the build id and `bootwright.io/v1alpha1`
- And a development binary copied outside its checkout still identifies the
  original commit and whether it included local changes, in text and JSON

### CLI-S7 Two proxy rules

Proves: CLI-38, CLI-39.

- Given `HTTPS_PROXY` set in the shell, and the Machine `controller` whose egress profile selects the `Proxy` `default`
- When the operator runs `bootwright catalog artifact add --name rhel-media --from-url <url>`
- Then Bootwright fetches the file through `HTTPS_PROXY`, except for a destination in `NO_PROXY`
- And the elevated process of the command receives `HTTPS_PROXY` and `NO_PROXY` as `sudo` arguments before `--`
- And `bootwright apply` in the context ignores `HTTPS_PROXY` and uses the `Proxy` `default`
- And `HTTPS_PROXY=ftp://proxy.example.com` is refused with `cli.proxy-invalid` before `sudo` runs

### CLI-S8 Explain a code

Proves: CLI-13, CLI-16.

- Given any controller, with or without a context
- When the operator runs `bootwright explain --code cli.empty-selection`
- Then Bootwright prints the class `refused`, the situation and the next step

### CLI-S9 A scoped request

Proves: CLI-18, CLI-41.

- Given a Machine field that a Machine may inherit from its defaults
- When the operator runs `bootwright schema --kind Machine`
- Then the field is optional in the printed schema
- And with `--view effective` the same field is required
- And `--view rendered` is refused with `cli.usage`
- When the operator runs `bootwright apply --with-bindings` with no selection
- Then Bootwright refuses it with `cli.usage`
- And it accepts `bootwright apply --kind Machine --name node --with-bindings`

### CLI-S10 Help at any depth

Proves: CLI-4, CLI-9, CLI-10, CLI-11, CLI-12.

- `machine` and `git` each print the same text as their `--help`.
- `machine check` names the missing `--name` or `--selector` and shows the usage.
- `machine exec --name example -- tool --help` passes `--help` to the tool.
- `--color always -o json machine --help` returns one uncolored document.

### CLI-S11 Inspect and resume

Proves: CLI-42.

- Given `bootwright apply --kind OpenShiftCluster --name ocp-east` was
  interrupted as operation `op-41`, and a newer commit was merged into
  `blueprint`
- When the operator runs `bootwright operation resume --id op-41 --dry-run`
- Then the plan covers only `ocp-east` and uses the pins of `op-41`
- When the operator runs `bootwright operation resume --id op-40` for an
  operation that is not the latest unfinished attempt
- Then Bootwright refuses it before any effect

### CLI-S12 Preflight reports and never consents

Proves: CLI-43.

- Given a plan for `ocp-east` whose pull secret is missing from the keyring
- When the operator runs `bootwright preflight --kind OpenShiftCluster --name ocp-east`
- Then the credential check is `blocked` and the native checks are not run
- And the report shows no acceptance id, and the exit code is 1
- When the pull secret is stored and the operator runs the same command
- Then the native checks are `unverified`, and the exit code is 0
- And `--observe` is needed to run them

### CLI-S13 A secret never on the command line

Proves: CLI-7, CLI-37.

- Given contexts `prod` and `lab` on one controller
- When the operator runs `bootwright secret set --name gitlab-root-password --from-file pw`
  in `lab`
- Then the value is read from the file and stored in the keyring of `lab`
  only
- And `bootwright secret describe --name gitlab-root-password --context prod`
  shows no new version
- And `bootwright secret set --name gitlab-root-password --value pw` is
  refused with `cli.usage`, because no flag takes a secret value

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `cli.usage` | usage | CLI-1, CLI-2, CLI-4, CLI-5, CLI-6, CLI-12, CLI-17, CLI-18, CLI-19, CLI-20, CLI-36, CLI-41: an unknown command or flag, or a wrong value. Also, in other files: words after `--` of `cluster oc` or `cluster kubectl` that name a credential or an endpoint or start with `login`, `logout`, `config` or `plugin`, a delegated command without `--context` or with an `--ssh-*` flag ([access](../trust/access.md)), an output folder that is not empty for `git clone` or `catalog addon export` ([git](../gitops/git.md), [packages](../gitops/packages.md)), an output path that the invoking account cannot write or an output file that already exists ([CONTROLLER-55](../base/controller.md)), and `logs --follow -o yaml` ([output](output.md)). | Run `bootwright <command> --help` and correct the command line. |
| `cli.defect` | defect | CLI-40, CLI-46, [OUTPUT-36](output.md): Bootwright hit a bug, panicked, or met an error that carries no code. | Run `bootwright logs --operation <id>` and report the defect with the operation id. When there is no operation, report it with the diagnostic and the output of `bootwright version`. |
| `cli.empty-selection` | refused | CLI-22: a selector on a command marked C, S or X matches no object. | Run `bootwright get --kind <Kind> -l <selector>` to see what matches, then correct the selector or the labels. |
| `cli.unknown-object` | refused | CLI-21 and [access](../trust/access.md): a `--name` or selector names no declared object (or, for `destroy` and `forget`, no declared or recorded object). | Run `bootwright get --kind <Kind>` for the declared names and correct `--name`. |
| `cli.no-context` | refused | CLI-35: no context is named or current, or the named one does not exist. | Run `bootwright context list`, then `bootwright context use --name <name>` or pass `--context`. When none exists, run `bootwright context init --name <name> --default`. |
| `cli.proxy-invalid` | refused | CLI-38: `HTTPS_PROXY` or `NO_PROXY` of a command that belongs to no context is outside the grammar, or the two spellings of one name differ. | Set the named variable to `http://host[:port]` or `https://host[:port]` without a user, or a comma-separated list of hosts, `.domain` suffixes, IP addresses and CIDRs, or unset it. Under `sudo`, add the `SETENV` tag to the rule when `sudo` refuses to set the variables. |
| `cli.not-confirmed` | refused | CLI-28, CLI-29, CLI-32: the operator answered no or typed a wrong acceptance id at the question, an unattended command has neither `--yes` nor `--accept`, or an attended-only command runs unattended. | Run the command at a terminal with text output and answer `yes` or type the acceptance id. In a script, add `--yes` or `--accept <id>` where the command accepts it; `forget`, `recovery reconstruct --from-git`, `context delete --abandon`, `controller uninstall --discard-unreadable`, `controller trust signer add`, `controller trust approve --from-url` and `controller trust revoke --remove` never run unattended. |
