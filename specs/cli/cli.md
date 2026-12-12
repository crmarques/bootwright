# Command line

This file governs how an operator writes a Bootwright command: the grammar,
the global flags, the selection flags, how a command asks, and the flags
`--yes`, `--accept` and `--dry-run`. It also governs the context and the proxy
of a command, and the commands that only give information: `version`, `help`,
`completion`, `explain` and `schema`.

- **Area:** `cli` (rules `CLI-n`, codes `cli.*`)
- **Owns:** The grammar; global and selection flags; the question and the consent flags; the context of a command; the proxy of a command; the information commands.
- **Related:** [commands](commands.md), [output](output.md), [safety](../lifecycle/safety.md), [state](../lifecycle/state.md), [objects](../api/objects.md), [plan](../lifecycle/plan.md), [access](../trust/access.md), [services](../base/services.md), [machines](../base/machines.md), [kinds](../api/kinds.md)

## Scope

- The command tree, the own flags and the mark of each command: [commands](commands.md).
- What each command does: the file that [commands](commands.md) names for it.
- Text output, the JSON document, outcomes, exit codes, diagnostic classes: [output](output.md).
- Sensitive effects, the acceptance id and how it is checked, holds: [safety](../lifecycle/safety.md).
- What a context holds and what the `context` commands do: [state](../lifecycle/state.md).
- What a scope adds to a plan: [plan](../lifecycle/plan.md).
- Selectors inside objects, names, labels: [objects](../api/objects.md).
- The sessions, the session policy and the commands that pass a command on: [access](../trust/access.md).
- The declared `Proxy` object: [services](../base/services.md).

## Model

A command line has one of two forms:

- `bootwright <noun> [<noun>] <verb> [flags]`, for example `bootwright git repo sync`;
- `bootwright <verb> [flags]`, for example `bootwright apply`.

Every value is a flag. There are no positional words, except the payload after
`--` of the commands that pass a command on. A list is one value with commas
and no spaces: `--name a,b`. Desired state declares. A flag only overrides a
declared value for one command.

The [command table](commands.md) marks reads **R**, changes **C** and
potentially sensitive effects **S**. **X** covers utilities and direct
sessions outside the lifecycle plan. Commands passed to a remote shell or
vendor client can change the platform. Commands marked C or S have `--dry-run` and
`--yes`. Every command marked S also has `--accept`, except `forget` and
`context init --from-git`. [commands](commands.md) does not repeat these
three flags.

Retrying the same scope resumes pinned work. Use `--replan <operation>`
to review a new plan against current intent. Use `apply --recover <point-id>`
to restore the effective state of a [recovery point](../lifecycle/state.md).
The options are mutually exclusive. Neither authorizes a sensitive effect.

A command is **attended** when standard input and standard output are
terminals and the output is `text`. Otherwise it is **unattended**. A command
with `-o json` or `-o yaml` is always unattended.

A command **belongs to no context** when it is one of: `install`,
`uninstall`, every `catalog` command, `version`, `help`, `completion`,
`explain`, `schema`, `context init`, `context use`, `context list`,
`context delete` and `context restore`. Every other command belongs to a
context. A `policy` command acts on the session policy of its context
([access](../trust/access.md)).

`validate --from-dir` needs no context: it uses the named or current context
when there is one, and runs without one otherwise ([input](../lifecycle/input.md)).

| Flag | Values | Meaning |
| --- | --- | --- |
| `--context <name>` | a context name | The context of a command that belongs to a context. Default: the current context. |
| `-o, --output` | `text`, `json`, `yaml` | The form of the output. Default `text`. |
| `--color` | `auto`, `always`, `never` | Default `auto`: color only when standard output is a terminal. JSON and YAML never have color. |
| `-h, --help` | | Prints the help of the command. |
| `--kind <Kind>` | an API kind | The kind of the objects that the command selects. |
| `--name <a,b>` | names | The objects, by name. |
| `-l, --selector <expr>` | a Kubernetes label selector | The objects, by label. |
| `--dry-run` | | Shows what the command would do and changes nothing. |
| `--yes` | | Answers the ordinary question. |
| `--accept <id>` | 12 hex digits | Accepts the sensitive effects of the plan with its acceptance id. |

`-o`, `--color` and `-h` are global: every command takes them. `--context` is
taken by every command that belongs to a context. `--name` also names other
things where [commands](commands.md) says so, for example a context or a
catalog entry. Only the selection flags select objects. A selection flag that
the syntax of a command in [commands](commands.md) does not show is refused by
CLI-1.

## Rules

### Grammar

- **CLI-1** If a command line names a command, a flag or a fixed flag value
  that this file or [commands](commands.md) does not list, Bootwright MUST
  refuse it with `cli.usage` before any change. The delegated entry
  `__bootwright_delegate` of [access](../trust/access.md) is the one unlisted
  command: only `sudo` runs it, and help and completion never show it.
- **CLI-2** Bootwright MUST refuse a positional word with `cli.usage`, except
  the words after `--` of `machine exec`, `cluster exec`, `cluster oc` and
  `cluster kubectl`.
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
  verbs and the nouns, each with its one-line summary and mark. The help of
  one command is `bootwright <command> --help`.
- **CLI-12** If a command line names no command, or names a noun without a
  verb, Bootwright MUST refuse it with `cli.usage` and print the help of that
  level.
- **CLI-13** `version`, `help`, `completion`, `explain` and `schema` MUST NOT
  read a context or contact the network.
- **CLI-14** `bootwright version` MUST print the version and the build id of
  Bootwright and the API version that it reads (`bootwright.io/v1alpha1`).
- **CLI-15** `bootwright completion --shell <shell>` MUST print on standard
  output a script for `bash`, `zsh`, `fish` or `powershell` that completes
  commands, flags and fixed flag values.
- **CLI-16** `bootwright explain --code <code>` MUST print the row of that
  code from the diagnostics table of the file that owns it: class, when, and
  what the operator does.
- **CLI-17** If `explain` names a code that no file lists, Bootwright MUST
  refuse it with `cli.usage`.
- **CLI-18** `bootwright schema` MUST print one JSON Schema document (draft
  2020-12) with the envelope, the types, the allowed values and the closed
  field sets of all kinds, or of the one kind that `--kind` names.

The schema does not state rules between objects, such as references and
capabilities. Only `validate` decides whether input is valid.

### Selection

- **CLI-19** If a command line gives both `--name` and `--selector`,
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
  `cli.not-confirmed` before any change.
- **CLI-30** Bootwright MUST NOT take `--yes` as the acceptance of a sensitive
  effect (`SAFETY-4`), as the choice of a target or of a `--release-rebuild`
  way, or as the acceptance of a changed host key.
- **CLI-31** On `forget` and `context init --from-git`, Bootwright MUST take
  the acceptance id only from the operator's answer at the question.
- **CLI-32** If `forget` or `context init --from-git` is unattended,
  Bootwright MUST refuse it with `cli.not-confirmed` before any change.
- **CLI-33** When `--dry-run` is given, Bootwright MUST show what the command
  would do, with the acceptance id when there are sensitive effects, ignore
  `--yes` and `--accept`, ask no question, and change no native object,
  record, copy, keyring or Git server.

An unattended command with sensitive effects and no matching `--accept` is
refused by [safety](../lifecycle/safety.md), which also checks the id against
the plan. The id that `--dry-run` shows is the id that the same command
accepts while its plan stays the same.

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
  environment.
- **CLI-39** A command that belongs to a context MUST make each outside HTTP
  or HTTPS connection from the controller through the `Proxy` that
  `spec.proxy.proxyRef` of the controller Machine names, except a connection
  that the file of its kind makes directly, such as a connection to a BMC
  ([machines](../base/machines.md)). It MUST connect directly to a destination
  in the `spec.proxy.noProxy` of that Machine or when no proxy is declared,
  and MUST NOT read `HTTPS_PROXY` or `NO_PROXY`.

The proxy of a context is part of its desired state, so a shell variable
cannot change the result of a command for the platform. An SSH connection
never goes through the proxy.

### Failure of Bootwright

- **CLI-40** If Bootwright reaches a state that its own design excludes, it
  MUST end the command with `cli.defect` and name the operation id when there
  is one.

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
- When it runs `bootwright git repo publish --name governance --force --dry-run`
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

Proves: CLI-13, CLI-35.

- Given a controller with no current context
- When the operator runs `bootwright status`
- Then Bootwright refuses the command with `cli.no-context`
- And `bootwright validate --from-dir input-files` checks the folder without a context
- And `bootwright version` prints the version, the build id and `bootwright.io/v1alpha1`

### CLI-S7 Two proxy rules

Proves: CLI-38, CLI-39.

- Given `HTTPS_PROXY` set in the shell, and the Machine `controller` whose `spec.proxy.proxyRef` names the `Proxy` `default`
- When the operator runs `bootwright catalog artifact add --name rhel-media --from-url <url>`
- Then Bootwright fetches the file through `HTTPS_PROXY`
- And `bootwright apply` in the context ignores `HTTPS_PROXY` and uses the `Proxy` `default`

### CLI-S8 Explain a code

Proves: CLI-13, CLI-16.

- Given any controller, with or without a context
- When the operator runs `bootwright explain --code cli.empty-selection`
- Then Bootwright prints the class `refused`, the situation and the next step

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `cli.usage` | usage | CLI-1 to CLI-6, CLI-12, CLI-17, CLI-19, CLI-20, CLI-36: an unknown command or flag, or a wrong value. Also, in other files: words after `--` of `cluster oc` or `cluster kubectl` that name a credential or an endpoint or start with `login`, `logout`, `config` or `plugin`, a delegated command without `--context` or with an `--ssh-*` flag ([access](../trust/access.md)), and an output folder that is not empty for `git repo clone` or `catalog addon export` ([git](../gitops/git.md), [packages](../gitops/packages.md)). | Run `bootwright <command> --help` and correct the command line. |
| `cli.defect` | defect | CLI-40: Bootwright hit a bug. | Run `bootwright logs --operation <id>` and report the defect with the operation id. |
| `cli.empty-selection` | refused | CLI-22: a selector on a command marked C, S or X matches no object. | Run `bootwright get --kind <Kind> -l <selector>` to see what matches, then correct the selector or the labels. |
| `cli.unknown-object` | refused | CLI-21 and [access](../trust/access.md): a `--name` or selector names no declared object (or, for `destroy` and `forget`, no declared or recorded object). | Run `bootwright get --kind <Kind>` for the declared names and correct `--name`. |
| `cli.no-context` | refused | CLI-35: no context is named or current, or the named one does not exist. | Run `bootwright context list`, then `bootwright context use --name <name>` or pass `--context`. When none exists, run `bootwright context init --name <name>`. |
| `cli.not-confirmed` | refused | CLI-28, CLI-29, CLI-32: the operator answered no or typed a wrong acceptance id at the question, an unattended command has neither `--yes` nor `--accept`, or an attended-only command runs unattended. | Run the command at a terminal with text output and answer `yes` or type the acceptance id. In a script, add `--yes` or `--accept <id>` where the command accepts it; `forget` and `context init --from-git` never run unattended. |
