# Command-line Interface

`bootwright` exposes the [desired-state API](api.md) to operators and automation.
Equivalent logical input produces the same ordered result facts regardless of
TTY, locale, map iteration or discovery order. Human presentation may vary with
explicit flags and injected terminal capabilities; structured JSON and YAML
retain their documented DTOs. Prompts, explicit sensitive exports, and the
elapsed times, terminal redraw and interleaving of concurrent steps' [progress
rows](cli/output.md#long-running-progress) follow their named stream contracts.
Progress is presentation: the plan, the result rows and the receipt that follow
it are ordered by the frozen plan whatever ran together.

Read this page with the [command and flag catalog](cli/commands.md) and
[output contract](cli/output.md). Together they define the CLI. Unlisted
commands, aliases, flags, shorthands, modes and operands are usage errors. An
available command reads every flag it lists, in its request or its
presentation, and never accepts one only to ignore it;
`TestEveryRequestFieldIsRead` refuses a request field no production code reads.

Choose CLI dependencies under the
[dependency selection rule](architecture.md#dependency-selection-and-reuse).
Use the framework for parsing, command resolution, help, and completion where
supported. Add a completion dependency only if needed. Configure defaults to
the closed catalog and reject unowned hidden handlers after resolution and
before output or ambient access.

## Command tree

The [catalog](cli/commands.md#command-and-flag-catalog) is the sole list of
command paths. With no arguments, the root prints root help and succeeds.
Bare `help` prints root help. A command group without a subcommand prints its
own help and succeeds. A command missing a required flag, a required choice
of input, or a positional operand also prints its own help and succeeds
after validating supplied input; a required flag spelled among the payload
tokens of a [payload-bearing command](#parsing-and-input-conventions) is the
one exception, and refuses.

`example` and `container-cluster` are not commands: their paths, including
explicit help requests, fail command resolution with `cli.usage` and exit `2`.
Repository examples are desired-state inputs; the CLI does not generate them.

Private completion entries are fixed by the implementation and generated
scripts. They are absent from public help and candidates and are outside the
public closed-tree compatibility promise.

## Recognized but unavailable commands

At the process boundary, the [sudo-entry environment guard](security.md#local-context-privilege)
runs first for every root invocation started by qualified sudo, including
help, version, completion and an over-bound argument vector. It can refuse
`runtime.privilege` with exit 1 before command parsing; the command's
no-effect guarantees below do not suppress this guard.

Every invocation admitted by that boundary follows this precedence:

1. enforce the raw-argument bounds below;
2. resolve exact command and flag tokens and their syntactic values;
3. honor an explicit help request;
4. validate supplied operands and flags, including cardinality, enums, formats
   and flag relationships, and identify missing required inputs;
5. show help for an incomplete command.

Explicit help therefore outranks required-value, enum, cardinality, and
relationship validation only after the raw bounds and command/flag syntax are
valid. It continues to follow the no-effect contract under
[Global flags](cli/commands.md#global-flags). Root help, explicit help requests,
completion scripts and the private completion protocol retain their defined
behavior. Implicit help follows the same stream and no-effect contract.
Unknown tokens, flags supplied without a value, invalid values, invalid
operands, and invalid flag combinations remain `cli.usage` with exit status
`2`. The live SSH output restriction applies once the command has all required
inputs.

A syntactically complete application invocation whose use case is unavailable
calls its injected, typed application stub. The stub accepts the validated
request and returns the shared unavailable error without performing work. The
CLI owns its temporary message and exit status. Such an invocation:

- performs no input discovery, context or
  state-root resolution, standard-input read, prompt, privilege escalation,
  secret access, random generation, ambient-configuration read, filesystem
  stat, open, read, or write, process launch, network access, or remote effect;
- in human mode, writes no standard output, emits one LF-terminated error
  group on standard error with code `cli.not-implemented` and message
  `bootwright <command> is not implemented`, and exits `1`; and
- when JSON or YAML output is selected, emits the normal single
  selected-format envelope on standard output with `ok: false`, `exitCode: 1`,
  `result: null`, one `cli.not-implemented` diagnostic, and empty `logs`, emits
  nothing on standard error, and exits `1`.

`<command>` is the resolved canonical command path without arguments. Human
wording may evolve under the [compatibility rule](cli/output.md#compatibility),
but the code, command identity, streams, result absence, exit meaning, and
no-effect boundary are stable. An unavailable `apply` or `destroy`
emits no lifecycle receipt because no trustworthy lifecycle result exists.

## Parsing and input conventions

Before command resolution or flag parsing, Bootwright enforces these inclusive
bounds on the raw argument vector, excluding the executable name:

| Resource | Maximum |
| --- | --- |
| Argument count | 1,024 |
| Bytes in one argument | 16,384 |
| Bytes across all arguments | 1,048,576 |

The byte measures are the lengths of the raw argument strings and do not count
the executable name or any conceptual separators. Bootwright checks argument
count first. When it is within bounds, it scans arguments from left to right,
checks each argument's byte length before adding it to the aggregate, and then
checks the new aggregate. A value equal to a maximum is valid; the next unit is
not.

After the sudo-entry guard admits the process, a raw-bound violation always
emits one source-free `cli.usage` diagnostic plus
concise root help on standard error, emits nothing on standard output, and exits
`2`. It never establishes a structured output mode, and neither `--help` nor argument order can
bypass it. The diagnostic does not echo an argument or its contents. Rejection
invokes no command or unavailable handler and performs no standard-input,
ambient-configuration, filesystem, state, secret, random, prompt, privilege,
process, network, or remote I/O.

Command and flag names are case-sensitive and may not be abbreviated. A long
value flag accepts `--flag <value>` or `--flag=<value>`; `-f` and `-o` additionally
accept attached values such as `-f<value>` and `-ojson`. A Boolean flag accepts
its bare form as `true` or an
attached value such as `--yes=false` or `-h=false`; a separated token is a
positional operand, not its value. Boolean values use Go's case-sensitive
`strconv.ParseBool` spellings: `1`, `t`, `T`, `TRUE`, `true`, `True`, `0`, `f`,
`F`, `FALSE`, `false`, and `False`. The only shorthands are `-h`, `-f` and inherited `-o`.

A command's full path precedes its flags, including inherited global flags.
An explicit help target also precedes its flags.
A command-local flag belongs to its exact command. A flag before the path or
between path words produces a `cli.usage` refusal. When moving the flags after
the path resolves, the diagnostic prints that path and the long flag names,
using `<value>` for each supplied flag value. Standalone root help and
presentation flags remain valid.
A non-flag token that is not a declared subcommand of an incomplete parent
fails command resolution. An explicit `help` path still requires exact
subcommands.

An unknown flag, command or help subcommand is named in its `cli.usage`
diagnostic as a quoted string with control characters escaped. Flag diagnostics
name only the long spelling before `=` or the single short option; attached
values and subsequent arguments are omitted. These errors retain exit `2`,
the selected output format and the no-effect boundary.

Scalar flags follow command-line order and the last occurrence wins, including
every flag the [catalog](cli/commands.md#command-and-flag-catalog) writes as a
`<list>`. Collection flags aggregate in command-line order only where the
catalog writes them as `repeatable`: `validate --input-dir`, `--authorize` and
`destroy --unregistered`. Each occurrence of the last two may also contain
commas, and `--authorize` carries `erase=<machine>:<method>` and
`abandon=<machine>` once per Machine on `destroy` and `destroy --dry-run`.
Supplying an empty required value is a usage error.

An explicitly supplied empty scalar value is also a usage error unless this
contract names one of these exceptions: `--context=` is omission and selects
the current context; an optional `--sha256=` is absence; and a list flag uses
its rule below.

Empty-value rejection is occurrence-local: a later scalar occurrence does not
erase an earlier explicitly empty occurrence. The named empty exceptions remain
valid occurrences; enum and format validation otherwise applies to the final
resolved scalar value under the last-occurrence-wins rule.

A flag the catalog writes as a `<list>` is a comma-separated list.
Whitespace around a member is ignored, empty members are ignored, and duplicate
members collapse to their first occurrence. Omission selects all eligible
objects only where the command row says “default all.” A supplied value that
resolves to no member, a comma-only value for one, is a `cli.usage` refusal with
exit `2`, and so is a member outside a closed set such as the stage names,
unless one of these rules names the command:

- `apply --clusters` and `--machines` follow the
  [apply rule](cli/commands.md#flag-relationships-and-safeguards), which also
  refuses an empty or whitespace-only value;
- `machine list --clusters` treats an empty or whitespace-only value as
  omission and a comma-only value as an empty result, and a member naming no
  OpenShiftCluster or CephCluster the context selects fails
  `access.target`, naming every such member and the clusters it can select;
- `render installer --clusters` and `render storage --clusters` treat an empty
  or whitespace-only value as omission and refuse a comma-only one;
- `machine trust --name` treats an empty or comma-only value as omission, and
  an empty or comma-only `--replace` selects no replacement;
- `machine rsh` and `cluster rsh` open one interactive session and keep a
  single `--name` (and `--node`): a value containing a comma is a usage error;
- `machine info` and `secret info` omit `--name` to select all metadata rows,
  and a member naming no Machine or Secret the context holds fails
  `access.target` with exit status 1, naming every such member and the list
  command that shows the resources the context selects, as `cluster info`
  does ([D165](milestones/backlog.md#d165)); and
- `cluster info --secrets` requires `--name` to name exactly one cluster after
  normalization, so a list of several is a usage error.

A selector is applied only after the complete Environment-selected graph has
been loaded, normalized, and validated. It filters presentation, checks,
artifacts, trust-store maintenance, or explicit access; it never changes
effective state, dependency closure, ownership, lifecycle scope, the frozen
plan, or continuation.

`validate --input-dir` accepts a YAML file or directory and may be repeated.
The set is compiled as one ordered desired-state input universe under
[the API contract](api.md). Supplying `--input-dir` makes validation
context-free. Omission uses the selected context input. For `context init`
and `context update`, `-f/--file` reads one file. The file contains either a
standalone [Context configuration](contexts.md#context-configuration) or a
complete desired-state YAML stream with one or more documents for
[immutable import](contexts.md#frozen-input-and-provenance). Bootwright does
not merge a Context document with desired state in one stream. `--input-dir`
imports one desired-state directory. When both flags are supplied, `--file`
must contain a standalone Context. Both flags are optional at init. Update
requires at least one. Omission never discovers the working directory.
`context init --dry-run` requires an unused name,
including when the store does not exist. `context update --dry-run` requires a ready
name and applies the same read-only admission decision and lifecycle guards
as update. Both forms inspect the supplied files without selecting a
context, copying input, creating keys or publishing a revision. They validate
the declared controller relationship without preparing the host.

This document owns public input acquisition and flag cardinality. Each
`validate --input-dir` occurrence is one path. Commas are filename
characters. Cleaned path strings are deduplicated and discovered files are
globally sorted by cleaned path. The combined universe undergoes one
Environment selection, and its selected documents are decoded and validated
as one graph without staging, copying, override, or flag-order precedence.
Discovery, Environment selection, duplicate-object rules, and source
provenance remain API-owned.

Commands accept no positional operands except those shown in the catalog.
`machine exec`, `cluster exec`, `cluster oc` and `cluster kubectl` accept a
non-empty command argument vector and share one rule, as `oc` and `kubectl`
do. They accept global and local flags until the first positional payload
token. Parsing then stops and every remaining token is payload verbatim,
flag-shaped or not, including a token that spells a Bootwright flag such as
`--name` or `--context`, so a remote `kubectl --context prod get pods` never
retargets the session. A flag-shaped first payload token therefore requires
`--`; for example, `--name c -- --help` treats `--help` as payload, while
`--name c --help` requests Bootwright help, and `--name c ls -la` runs `ls -la`.
A required Bootwright flag spelled among the payload tokens refuses `cli.usage`
with exit `2`, adding that Bootwright flags go before the remote command
(`TestAFlagWrittenAfterThePayloadIsRefusedWithWhereFlagsGo`); one that is
absent shows help. The `--`
separator is syntax only for these four payload-bearing commands and is a usage
error on every other command.

Standard input is read only for an ordinary confirmation, the host-key
confirmation, a single session of [`machine rsh` or `machine exec`](#machine-ssh-sessions)
or of [`cluster rsh` or `cluster exec`](cli/cluster-access.md#sessions), an
explicitly requested sudo-password prompt, `secret set --password-stdin`,
or `secret set --value-stdin`. The [Secrets contract](secrets.md) requires yes
before stdin-backed replacement. No command reads an ambient desired-state configuration file. The invoking
user's explicit current-context selection is defined by [Contexts](contexts.md).

The fixed state root is defined by
[Contexts](contexts.md#storage-locking-and-publication).

### Usage failures under a structured output

After raw bounds pass, a valid final inherited `--output json` or `--output
yaml` selects the corresponding single-document envelope for usage failures,
including command-resolution failures. It carries `ok: false`, `exitCode: 2`,
`result: null`, one source-free `cli.usage` diagnostic and empty `logs`, and
writes nothing on standard error. The selector may precede or follow the
command path. Invalid selectors remain human failures, and flag-shaped remote
payload never selects Bootwright's mode. Explicit help retains precedence over
semantic validation and uses the selected human or structured representation.

### Ordinary confirmation

Every command that confirms uses one prompt, after the plan it confirms and
every safeguard decidable from durable local state. A proof that needs the
exclusive lock or a remote observation (a removal's resolution of every effect
it takes back and its quiescence gate, the reopened Secret binding, a power
command's controller identity) follows the prompt and still refuses before
registration or any effect. Every prompt names the object it acts on and, for
an object of a context, the context it acts in; `install`, `uninstall` and `media` act on the
host and name none. Each prompt is one typed question of a closed kind,
asked on the terminal its answer is read from
([streams](cli/output.md#streams-and-exit-status)). An `apply` or `destroy`
question names the `Plan digest` its plan prints last (the `plan` member's
first 12 hex characters), its steps, a staged destroy's floor and kept steps,
the `data-loss` steps with the Machines and disks they affect, any
widening, and for a destroy how many Machines keep effects named under its
[Remains](state-reconciliation.md#remains-after-this-destroy). A service with no confirmer refuses every question
(`runtime.internal`), with a remedy to report the build. Only `y` or `yes`, case-insensitive with surrounding
whitespace ignored, accepts. Read one answer of at most 64 bytes including LF
without read-ahead. Decline, non-interactive input, cancellation or an I/O
failure refuses, and the command performs none of the effects it asked about.
A declined, non-interactive or unanswerable confirmation refuses under the
confirming command's own code (`controller.install`, `controller.uninstall`, `media.store`,
`machine.power`, `command.unconfirmed`, `trust.identity`, `context.state` or
`secret.store.conflict`), with the reason in its message and the command
repeated with `--yes` in `next:`, except over a plan an unattended run refuses (a
widening with no `data-loss` digest to bind, or `--authorize
abandon=<machine>`), whose remedy repeats the command in a terminal to be
asked again and never names `--yes`; a cancellation refuses under the same code and
names no command (`TestACanceledConfirmationKeepsItsCodeAndNamesNoYesRemedy`). The
repeated command is the invocation's own: its command path and every flag it
set, so a stage, Machine or source selection, an authorization, every
`erase=<machine>:<method>` relaxation and every other choice stay. It runs the verb afresh, so its plan is the one the records then
current freeze; a bare authorization names no plan, and under that `--yes` an
`apply` or `destroy` refuses a `data-loss` authorization that does not carry
the digest of the steps it authorizes
([authorization](state-reconciliation.md#confirmation-and-authorization)), so
the repeated command writes a bare `data-loss` as
`data-loss=<digest apply|destroy --dry-run prints>` and never authorizes steps nobody
reviewed. Every other remedy that names a command consuming `data-loss` writes
the bound form too: the digest where the command authorizes exactly the plan
the code holds (the continuation of a frozen plan), else that placeholder, so a
remedy followed literally is never refused for the token's form. A command that acts in a
context names it with `--context <name>` whether or not the invocation did, and a value no output repeats, a `--from-url`,
is named by a placeholder such as `<from-url>`. A Secret's `--username` is
identity metadata rather than secret material
([secrets](secrets.md#acquisition-and-commands)), so it is repeated as given. The host-key confirmation of an [SSH session](#machine-ssh-sessions) reads its
answer the same way. `--yes` suppresses only this prompt, under
[its flag rule](cli/commands.md#flag-relationships-and-safeguards).

## Local privilege and user identity

#### Re-execution through sudo

Classify and validate arguments before privilege effects. Help, completion,
version, invalid invocations, unavailable commands and explicit-input
`validate` never elevate. The install preview can elevate for private host
setup and runtime evidence. The same classification selects, from the
parsed flags, invocations reading the
[context-free acquisition route](controller.md#the-context-free-acquisition-route)
before `sudo` can prompt. [Controller](controller.md#the-setup-flow) owns host setup effects.
Available commands requiring context state run as root; a
non-root invocation keeps an unprivileged supervisor and launches one exact
Bootwright child as UID 0 through the qualified absolute sudo executable. Pin
reexecution to the supervisor's verified executable so a pathname replacement
during authentication cannot substitute code. Re-execution names the proved
root-owned absolute path ([local context privilege](security.md#local-context-privilege)),
so a sudoers rule naming the installed binary matches it; only the invoking
account's own build output re-executes through `/proc/<pid>/exe`, which a
sudoers rule must then match, because sudo compares a command's base name
before its path. Sudo policies that refuse the executable path fail closed.
Sudo owns terminal password handling; Bootwright never captures it. Every output
format permits authentication with terminal stdin; otherwise sudo is
noninteractive and requires cached or passwordless authorization. Preserve argv,
stdin, outputs and status.
A human invocation with terminal stdin hands sudo each terminal stream
unchanged, so sudo's terminal relay carries prompts and answers
to the child. A confirmation read whose terminal belongs to another
foreground process group requests the terminal through job control instead of
waiting for input that cannot arrive.

#### Sudo output and signals

Sudo and the elevated child share one standard error, and sudo exits 1 for its
own refusals, so a noninteractive supervisor learns that the child started only
from the child. When the child runs as root, its standard error is not a
terminal, and the process above its one or two sudo processes runs the same
executable, the child first writes one fixed start line, which the supervisor
removes. Every later byte passes unchanged. In a human noninteractive
invocation, lines beginning with `sudo:` and a space that arrive before the
start line are held, at most 16 of at most 4096 bytes each, and reach standard
error once the child starts; any other line releases the held lines in order
and ends the holding. An interactive invocation passes them at once. Structured mode
forwards nothing that arrives before the start line, whatever it begins with,
such as a sudoers denial, so its standard error stays empty: it holds every
such line within the same bounds, drops any beyond them, and discards what it
held unless the `runtime.privilege` report below carries it. When sudo
cannot be run or waited for and no
result was written, the supervisor reports `runtime.interrupted` after an
interrupt and `runtime.privilege` otherwise. An interactive invocation whose
sudo ran ends with the child's status and no report of the supervisor's own,
since sudo's refusals and the child's own diagnostics, an interrupt's included,
already reached standard error. A structured child that exits nonzero without writing
its document reports `runtime.interrupted` after an interrupt,
`runtime.internal` naming its status once it started, and `runtime.privilege`
otherwise. In a human noninteractive invocation, when the child never started
and nothing but held lines reached standard error, the supervisor reports
`runtime.interrupted` after an interrupt, and `runtime.privilege` only when sudo
exited 1 having held a line. That `runtime.privilege` report, and a structured
invocation's, carries the held lines, each without sudo's prefix, as the reason
sudo refused. The first held line that names a cause decides its remedy: a
required password points to `sudo -v` in that terminal, or running as root; a
sudoers policy refusal points to the rule naming the installed binary and says a
`/proc/[0-9]*/exe` rule is `ALL` unless a `sha256:` digest pins a
build (`TestElevationOutcomes`); a failure to execute points to a local copy of the executable that root can
execute; and the sudoers policy refusing to set the forwarded
[acquisition route](controller.md#the-context-free-acquisition-route)'s
variables points to the `SETENV` tag on the sudoers rule that runs Bootwright,
or running as root. Any other held line keeps the remedy to authenticate to sudo
or run as root. A report the supervisor writes replaces the held
lines and exits `130` after an interrupt, `4` for an `apply`, `destroy` or
`diff` whose child never started, and `1` otherwise, as
[streams and exit status](cli/output.md#streams-and-exit-status) requires (an
interactive sudo refusal keeps sudo's `1`);
every other ending forwards a human invocation's held lines and exits with the
child's status, never `0` when sudo could not be waited for. A `Sorry, user <account> is not
allowed to execute '<executable>` line adds that report and remedy. A child that
ends after the supervisor relayed an interrupt to it chose that status, so it
stands, `0` included; output still open five seconds after sudo exits counts
as sudo not being waited for. After relaying, the supervisor waits for the
child with no deadline of its own, because the child bounds its own
cancellation. A second `SIGINT` or `SIGTERM` the supervisor receives kills
sudo, which ends the child through its parent-death guard and can leave its
operation for the next command to resolve. A hangup never does: one terminal
hangup reaches the foreground job twice, from the shell that resends it to its
jobs and from the kernel when that shell exits. The child escalates on its own
second `SIGINT` or `SIGTERM` only where it proves, at that signal, that it is
the foreground process group of a pseudo-terminal other than the supervisor's
terminal, as sudo's `use_pty`, its default since sudo 1.9.14, leaves an
interactive invocation; there each Ctrl-C reaches only the child, once, and
the second ends it at once with status `130`, which can leave its operation
for the next command to resolve. Without a pseudo-terminal, or with one in the
background, sudo can hand the child one interrupt twice, the kernel's signal
beside the relay or both forwarded, so there the child never escalates on its
own and the supervisor's second signal kills sudo.

#### Credential refresh

The supervisor owns bounded `sudo -n -v` refresh subprocesses during that child.
Keep the same parent and terminal identity. An unambiguous positive effective
timeout refreshes at half its duration, including fractional minutes. Zero and
negative timeouts never refresh. Unknown policy uses a 30-second
best-effort interval, never an assumed 5-minute timeout. Refresh failure or
timeout ends refresh, never the elevated command; one after a success warns
once on standard error after the child exits, except in structured mode.
Completion or cancellation stops and reaps every refresh process. Never leave
a daemon or invalidate the user's wider sudo cache. The same `sudo -n -ll`
listing decides whether a standard-input `secret set` refuses before sudo
starts it because the policy logs input
([secret custody](secrets.md)).

#### Invoking account

Capture the real invoking account before elevation, resolved through the
name service with the pinned, root-owned `/usr/bin/getent`: `passwd` by UID and
by name, and `initgroups` by name, each with a fixed environment, within ten
seconds and 64 KiB of output. The answers must name exactly one account, agree
on its name, UID, GID and home, give a clean absolute home, and list at most
1024 groups, its primary group included. `/etc/passwd` and `/etc/group` serve
only where `/usr/bin/getent` does not exist; one that exists but is not a
root-owned system executable refuses. Validate sudo-provided UID, GID and name
against that answer on manual sudo. Direct root uses root. So does a root
process whose sudo metadata no verified sudo parent supplied, such as a
`sudo -i` or `sudo -s` shell: it is root already, so this grants nothing and
only selects root's own context selection and files. Its `SUDO_COMMAND`
running `/proc/<pid>/exe`, or the very file the process runs, instead marks an
elevated child whose sudo is gone, which refuses. Ignore spoofed sudo metadata on a non-root launch. Resolve
account homes without `HOME`. An unverifiable account refuses
`runtime.privilege`, naming why, and names a local account or a clean root
login (`su -`, `sudo su -` or a root SSH session) with `--context` as the
remedy. A process resolves it once, a refusal included.
The input directory and named Context or desired-state YAML file, a media source file, secret
files, a key offered with `--ssh-id-file` and the selection files are opened
with the invoking account's credentials: a bounded helper passes each
descriptor to root, which keeps every type, stability and ownership proof.
Each helper request is bounded by `invokerfs.requestDeadline`; a helper that
fails, exits early or passes the deadline fails the command before root opens
that name, with the message `the invoking account's file helper failed`
(`TestAStalledOrCancelledHelperEndsTheSession`).

#### Executable trust

Root identity governs only root-owned runtime storage and the Bootwright
executable, which root must be able to execute. Sudo runs the executable by its
proved root-owned path, which the elevated child confirms is the file it runs,
or through `/proc/<pid>/exe`, whose path the child never resolves. A
root-squashed home would refuse that resolution, so only the unprivileged
supervisor resolves the path, before it elevates: an invoking
account that cannot search a directory on it refuses `runtime.privilege`
naming the path and that account, with the remedy of a local copy both that
account and root can read, such as one in `/usr/local/bin`. Since root runs
that file, the supervisor refuses `runtime.privilege` before sudo when another
account could replace it: when the resolved file or any directory above it is
owned by a UID other than 0 or the invoking account's, or is writable by group
or others, except a root-owned sticky directory such as `/tmp`, which lets no
account replace another's entry. The report says sudo would run that path as
root and names the file or directory and its owner or write bits, with the
remedy `sudo install -m 0755 <path> /usr/local/bin/bootwright`. The invoking
account's own build output, such as `bin/bootwright` at mode `0755` beneath its
home, stays allowed.

## Context and setup behavior

A context is one self-contained lifecycle unit, and its name, a lowercase DNS
label, is its identity. [Contexts](contexts.md) defines storage, selection,
initialization, input replacement, [permanent deletion](contexts.md#permanent-deletion)
and successful context command results; `context init --name <name>` requires
no desired state.

Media, secret, add-on, and context writes use verified roots, safe
single path segments, exclusive creation, restrictive permissions, bounded
input, and atomic publication. A confirmation cannot authorize overwriting an
unrelated path. Network media import follows the endpoint and supply-chain
rules in [security](security.md). The `media` commands manage the host-wide
[media store](managed-os.md#media-store).

### Controller declaration and command applicability

A complete Environment requires its
[controller Machine](api/environment.md#controller-machine). This admission
requirement does not make desired state a prerequisite for help, version,
completion, or context initialization without input. Context-free validation
can run away from the declared controller; it checks input relationships and
never verifies the invoking host.

`install` and its dry run follow the
[Controller journeys](controller.md#the-setup-flow), including
preparation before context creation or Environment import. The setup flow also
owns the explicit context selection of `install --verify`.
`apply --dry-run --stage controller` previews the controller stage’s work.
Which invocations read the invoking environment's proxy route is
owned by the [context-free acquisition route](controller.md#the-context-free-acquisition-route).
Controller selection alone does not cause setup, install a container runtime or
start services.

The local-access controller is not an SSH target. The SSH session and trust
commands must not silently turn its selection into a local shell, privileged
command or fabricated host-key operation: they refuse it with an actionable
diagnostic naming direct execution on that host, and no schema change extends
their execution authority.

## Validation, preflight, and rendering

`validate` performs discovery, strict decoding, normalization, complete graph
validation, and deterministic diagnostics. It opens no declared payload,
secret material, process, or network endpoint. A context-free invocation opens
no context store; a context-backed invocation reads only the selected immutable
input view and performs no write. Warnings and advisories do not change a
successful exit; an invalid input set exits `1`. After the CLI has resolved the
input universe, discovery and Environment selection are defined by
[the API contract](api.md).

`apply --dry-run` reports current readiness, stage by stage, as
[its report](cli/output.md#preflight) assigns checks to stages, but grants no
mutation authority and never replaces a fresh lifecycle operation's
effect-boundary probes. A live
preflight may perform bounded read-only observation through
qualified adapters but allocates no lifecycle identity or log. Its controller
stage reads the network only to size a declared
[artifact mirror](api/environment.md#artifact-mirror)'s files, through the
controller stage's own HTTPS transport and route and never their bodies. Failed,
unavailable, forbidden, malformed, or contradictory observation is an explicit
failed or unknown check, never success or absence.

The path flags of `render effective` follow their
[relationships](cli/commands.md#flag-relationships-and-safeguards).

With `--output-dir`, `render effective` writes `effective-state.yaml`, the
canonical YAML it otherwise prints, into that directory instead of standard output and
reports `inputDir` (context-free only), `outputDir`, `effectiveStatePath` and
the `objects` count. Context-free it reads `--input-dir`, a file or directory
as `validate --input-dir` does; context-backed it reads the selected context's input and
requires `--sensitive`. A compile failure writes nothing. Publication runs
with the invoking account's credentials, including when a
context-backed read needs root. Context-free `render effective --input-dir` does not
elevate. The output directory may exist, including as a link to a directory.
When it is absent, it and its missing parents are created, owned by the
invoking account, mode `0755`, or `0700` with `--sensitive`. Every later step works through one held handle on that
directory, never a path walked again: the file is published atomically, a
synced temporary file created exclusively beside it and renamed, mode `0644`,
or `0600` with `--sensitive`, and replaces an earlier regular file of that name;
the directory is synced and a failed sync is a failure. The effective state
holds no secret value (printing it gives the same bytes), so
`--sensitive` sets the modes `0700` and `0600` and requires the output directory
to be owned by the invoking account and not be group- or other-writable
unless sticky. An existing `effective-state.yaml` that is a link or any other
non-regular file, an output path that exists and is not a directory, an output directory that is or lies inside
`--input-dir` (compared after resolving links) and an input that is the file
render would write are `render.publish` refusals before any write. A failure
after the directory was created removes the directories render made, if still
empty, and names the operating-system error
(`TestPublishRefusesWhatItWouldReplaceThroughALink`,
`TestPublishRefusesASensitiveArtifactInADirectoryOthersCanChangeOrNotOwnedHere`,
`TestPublishLeavesNothingBehindWhenTheContextEndsBeforeTheRename`,
`TestRenderRefusesAnOutputInsideTheInput`,
`TestRenderRefusesAnInputThatIsTheFileItWouldWrite`). What `render installer` and
`render storage` write, and the Environment
preflight families' dry-run and host-key detail, are
[deferred](deferred/cli-access-and-rendering.md); the
[catalog](cli/commands.md#inspect-and-lifecycle-commands) states their availability.
Without `--output-dir`, `render effective` is read-only: text mode emits canonical
effective YAML, and either structured mode places the complete canonical effective-state
array in `result.effectiveState`, alongside admission `counts`; neither mode
writes an artifact.

#### Effective field origins

`render effective --origins` marks where each leaf of every effective object's
`spec` came from: `authored` (the object's own document, including a value
normalization only respelled), `defaults.<Kind>` (the Environment's
[kind defaults](api/environment.md#kind-defaults)), `built-in` (a schema
default) or `derived` (normalization, from the object's own fields or other
objects). A leaf is a scalar, an empty map or an empty list, named by its
field path with authored list positions. Text mode prints, instead of the
YAML, each object's identity followed by one indented `<field>: <origin>` line
per leaf in document order; either structured mode keeps `effectiveState` and
adds `result.origins`, one `{object, field, origin}` entry per leaf in the same
order (`TestRenderEffectiveOriginsMarkEachLeaf`).

#### Acquisition list

`bootwright render acquisitions` lists every artifact the selected desired
state acquires or hands a Machine to acquire, from the selected context's
input or, with `--input-dir`, a context-free input as `validate --input-dir` reads
it; `--input-dir` conflicts with `--context`. It registers nothing, contacts
nothing and reads no host. Each row names its kind, the artifact, its
version, its origin and that origin's
[class](security.md#acquisition-origins) (`vendor`, `vendor delivery`,
`public`, `declared`, `host repositories`, `media store` or `artifact catalog`), its route
(`direct`, `image mirror`, `artifact mirror` or `host repositories`), how its
content is verified (`digest`, `publisher checksum`, `publisher signature`,
`package signer` or `tls`), the SHA-256 and size the build or the
desired state pins, the Machines that read it and the object that selects it.
Each row is an `acquisition.Fact` from the same selection the step that
fetches it reads, and one classifier sets the class and route
([acquisition origins](security.md#acquisition-origins)).
The rows, sorted by kind, artifact and selecting object, cover:

- the controller stage's host packages and clients, each client from its
  publisher or its declared download mirror, and for a release the build does
  not pin, each publisher host its metadata is read from; and the catalog name (for a catalog-backed mirror fill), and the redirect
  hosts a `github.com` or `dl.k8s.io` download follows
  ([the controller stage](controller.md#the-controller-stage));
- each managed service's image as it selects it, and the emulated BMC's image
  for each libvirt provider's realized Machines, once for each reference their
  emulated BMCs pull; an OS-provided Machine adds no BMC image;
- each container cluster's release repositories, which the installer of its
  release names whether or not a `release.image` is authored, read by the
  controller and the cluster's nodes; and each declared `imageDigestSources`
  mirror;
- each storage cluster's image and auxiliary images, read by the controller
  and its hosts, and its package repository;
- each MachineImage and hosted installation DVD of the media store;
- each add-on binding's catalog image, which the add-on's `catalogSource`
  authors for a package or a `ClusterAddon`, read by the bound cluster's
  nodes and named alone: the operator images the catalog's index names are
  not in the desired state, so the list leaves them, and the catalog's
  contents, to the cluster's own mirror tooling (`oc-mirror`);
- for an `openshift` cluster, its default OperatorHub catalogs, one image for
  each name `addons.DefaultCatalogs` holds, at the repository
  `listing.DefaultCatalogRepository` maps it to on `registry.redhat.io`,
  tagged with the release's minor, and its
  update service,
  `https://api.openshift.com/api/upgrades_info/v1/graph`, because Bootwright
  never changes `OperatorHub` or the cluster's update server
  ([OLM installation](add-ons.md#olm-installation)); a cluster's GitOps that
  disables them removes what the nodes reach, which the list does not read.
  A cluster that selects its release by `release.image` alone has no
  `release.version`, so its catalog rows carry no tag and its update service
  row no channel;
- each registry's own token and delivery hosts, as host-only rows beside the
  image that reaches the registry: `docker.io`'s endpoint
  (`registry-1.docker.io`), token service (`auth.docker.io`) and blob host
  (`production.cloudfront.docker.com`); the `cdn.quay.io` and
  `cdn01.quay.io` to `cdn06.quay.io` blob hosts of `quay.io`,
  `registry.redhat.io` and `registry.access.redhat.com`, and the
  `access.redhat.com` signature store of the last; and `dd2.icr.io`, the
  blob host of `icr.io`, for every row whose fact names that registry, the
  mirror host's own copies included. A row merges every consumer and Machine that reaches
  the host and class. A vendor registry's shared blob-host edge is
  `vendor delivery`, kept separate from a public registry's `public` edge
  to the same host. A registry that serves its own token service names none,
  and a declared registry, a mirror among them, names none the list could verify;
- each installed Machine's own package repositories: for a Machine whose
  install profile selects a managed `redhatRhel` Entitlement, its registration
  with `subscription.rhsm.redhat.com` and its subscription repositories on
  `cdn.redhat.com`, or the Satellite or Capsule `hostname` and the
  `contentBaseURL` the Entitlement declares; and each enabled
  `spec.customizations.repositories.configure` entry's `baseURL`, with its
  `gpgKeyURL` when it checks signatures with a remote key
  ([registration](managed-os.md#registration)).

A registry row names the registry's authority; its token service and blob
delivery hosts are the host-only rows above. A row names the origin a Machine
reads, and a Machine with a declared proxy reaches it through that proxy.
`TestTheAcquisitionListNamesWhatEachOwnerAcquiresWithItsOrigin` holds the
list to an example, and
`TestAnInstalledMachineNamesItsHostedSubscriptionAndItsConfiguredRepositories`,
`TestAMachineRegisteringWithASatelliteNamesTheSatelliteAndItsContentRoot` and
`TestAnAuthoredAddOnNamesItsCatalogImageAloneOnTheRegistryItsAuthorChose` to
the add-on and Machine rows. The text mode writes one table; either structured
mode places the rows in `result.acquisitions`.

Not yet met: the list names no delivery host for `cp.icr.io`, which answers
only an entitled client; tracked as
[B1300](milestones/backlog.md#b1300).

#### Schema export

`bootwright catalog schema --format json-schema` writes one advisory JSON Schema
(draft 2020-12) document: a `oneOf` over every registered kind, each stating
the envelope, field types, closed field sets, enum values and numeric bounds of
its `spec`, with Environment kind defaults as partial specs (the `Environment`
entry without `defaults`). A required field is stated only inside a list
element or open-map value, which kind defaults copy whole; a record field a
kind default can supply is not required in the authored document
(`TestTheAdvisoryJSONSchemaAdmitsAFieldAKindDefaultSupplies`).
It reads no context and contacts nothing. `validate` stays the authority:
lexical grammars, references, unions and cross-field rules are not in the
export, and every tracked example validates alike under both
(`TestEveryExampleValidatesAlikeUnderTheAdvisoryJSONSchema`). Text mode writes
the schema document; either structured mode places it in `result.schema` beside
`result.format`. Rendering contacts no host, management controller, cluster,
or provider, launches no managed
operation, and creates no ownership evidence. Generated native scripts are
artifacts only and are never executed by render.

#### Bill of materials

`bootwright sbom --format cyclonedx-json` writes one CycloneDX 1.6 JSON
document that this executable composes from what it embeds, so it reads no
context, contacts nothing and is the same for every run of one build. Its
metadata names `bootwright` with the version, commit and source state
`version` reports. The checkout build records a modified source when Git
reports edits or untracked files. A clean checkout built at a tag uses that
tag. Other checkout builds use `devel+<commit>` and append `.dirty` for a
modified source. Its components, sorted by `bom-ref`, name what the
executable carries with scope `required`: the Go standard library of its
toolchain and each Go module its build stamp names, with the `go.sum` hash;
each wheel of the [runtime lock](controller.md#the-runtime-lock) the
executable carries, with its SHA-256 and URL; and the embedded collection,
with the automation digest. A locked wheel a build does not carry is named
with scope `optional` and says so. They name what it pins and acquires at use
with scope `optional`: each default client of the
[tool table](controller.md#the-tool-table), with its SHA-256, publisher URL
and minimum, and each managed service's and the emulated BMC's compiled image,
by its digest, one component per image. Every component but the first-party
collection, whose license the project has not declared, names its
license, as one SPDX `license.id` or, for a compound license, an `expression`:
a Go module's and the standard library's from the license file in its module,
matched against known texts, a wheel's from the `License-Expression` of its
own metadata, else its one unambiguous license classifier, else an entry a
person reviewed, which is its declared top-level license while the notices carry
every license file the wheel holds, a tool's from its publisher's
repository, and an image's from the project it runs, each from a table the
executable embeds, so composing it reads no file. A tool's license and an
image's are those of the program the pin names, not of every package an image
contains. Its `vulnerabilities` carry each
reviewed exception of the [vulnerability gate](security.md#the-vulnerability-gate)
as a VEX statement on its component, and its metadata the build's verdict. An
executable with no build stamp, a
local module replacement or an image pinned other than by digest alone
composes none and refuses, and so does a Go module, wheel or image with no
license in its table. It carries no timestamp or serial number, and
`TestTheBillOfMaterialsNamesEveryCarriedAndPinnedArtifact` holds it to the
lock, the table, the image pins and `go.sum`, and
`TestEveryThirdPartyComponentNamesAReviewedSPDXLicense` holds every component
but the first-party collection to a reviewed SPDX license. `make build` writes
it beside the executable as `bin/bootwright.cdx.json`, and `make container-build`
beside its executable; each also writes `bootwright.notices.txt`, the
third-party notices of every component the executable embeds, scope `required`,
naming, in the line `Bill of materials: sha256:<digest>`, the document they
were composed from, which `make release` checks,
with the license text its authors published and each module's `NOTICE`. The
notices are composed from the document and fail the build when a component names
no license or has no text, so a release cannot omit them. They carry nothing for
a component a build only names, since the executable does not redistribute it.
Text mode writes the document; either structured mode places it in
`result.bom` beside `result.format`.

## Lifecycle behavior

`apply --dry-run`, `destroy --dry-run`, `apply` and `destroy` act on the complete
selected lifecycle unit. They accept only the selectors the
[catalog](cli/commands.md#command-and-flag-catalog) lists for them and no
positional operand, range, mode, reconciliation, adoption, reclaim, force or
resource-specific subcommand. Apply's `--stage`, `--clusters`, `--machines` and
`--until` flags only gate which blocks of the complete plan an invocation may
start, as
[selecting apply targets](state-reconciliation.md#selecting-apply-targets)
states; destroy's `--from-stage` and `--clusters` name the floor a
[staged destroy](state-reconciliation.md#staged-destroy) takes back from.

Each preview uses the decision of the verb the operator names. `apply --dry-run`
previews a fresh or additive apply, the exact continuation of an unfinished
apply, or a settled apply over unchanged input. Changed input that apply
cannot admit refuses with apply's diagnostic. `destroy --dry-run` previews the
removal the ownership records support. This includes a replacement after a
failed destroy or removal of the owned effects of an unfinished apply.
A settled verb previews no steps. An interrupted finalization is identified
when the selected verb would finish it. Previews allocate no identity,
create no log, and consume no authorization. Previews include available read-only prerequisite checks for the verb. Execution still performs its own required proofs.

`bootwright destroy --keep-going --dry-run` previews the same owned removal
as the effectful command. It shows the order of cleanup, names previous
failures as retry history and identifies the proofs deferred to execution.
The dependencies show what would remain if a retry fails again. A failed
global check identifies the refusal and exits `4`. A successful preview
exits `0` and execution makes its own proofs. `--keep-going` uses the
[removal admission policy](state-reconciliation.md#keep-going-removal)
and leaves the existing confirmation and token requirements in force. A
partial run reports the remaining cleanup and the retry command. An
operator who removes a target by hand can repeat destroy so its capability
proves the removal. An operator who accepts that a Machine's remaining effects
stay where they are names it with `--authorize abandon=<machine>`, which lets
the destroy complete without that proof
([abandoned removal](state-reconciliation.md#abandoned-removal)); a refusal
whose unproved effects can be abandoned names that command and its preview.

An invocation whose work durable state already proves settles before any of
that: it presents no plan, asks for no confirmation, requires and refuses no
authorization, and reports `done` with the blocks its completed operation
finished, under the [settled-verb rule](state-reconciliation.md#lifecycle-unit).
Its result says in one line that nothing is left for the verb to do and names
`bootwright diff --observe` as the comparison with the hosts, because settling
attests only that the context's own records are complete. When it first
completed an interrupted finalization or a `destroy` first released what an
interrupted registration left, the line says it did only that, so a table of
completed blocks is never read as work this invocation performed.

`apply` and `destroy` present the frozen plan, which marks each step that
consumes an authorization and closes with the tokens it requires; a `destroy`,
and a `destroy --dry-run --authorize erase=<machine>:<method>` that previews it, also marks
each step an erase relaxation changes, naming the Machine and the method in the
step's description, so the relaxation is reviewed in the plan and bound by its
`data-loss` digest. A step an abandonment leaves in place carries the
description and impacts its capability gives, which name what stays on the
host, and consumes no authorization. A `destroy` plan, and its result once
done, then name under `Remains after this destroy` what stays on each Machine
and elsewhere ([Remains](state-reconciliation.md#remains-after-this-destroy));
a partial or keep-going result names `Remaining cleanup` instead. Then they check the authorizations, then ask the ordinary
confirmation. A required token not
supplied, or a supplied one the frozen plan holds no step for, then
refuses `authorize.missing` or `authorize.unneeded`, naming the consuming steps by their number
in that plan and their description and the exact command that passes, before
the ordinary confirmation and before registration. A new apply or destroy requires its managed Machines stopped or absent
under the [initial power check](state-reconciliation.md#power-before-a-new-apply-or-destroy).
The plan names Machines under `Power off before running`. Before confirmation
and password prompts, apply and destroy may read power under a shared context lease
using credentials already available from custody. A target proved live
refuses with `lifecycle.start-power`. The full gate and the resolution of
every effect the removal takes back need the exclusive lock, so they follow
the prompt and still refuse before registration. The
[finalization](state-reconciliation.md#lifecycle-unit) of an interrupted
operation precedes them and presents nothing, as does a `destroy`'s release of
what an interrupted registration left. During execution they report
[progress](cli/output.md#long-running-progress) per block, with its
[presentation groups](cli/output.md#multi-machine-presentation) as sub-steps,
and they close with the ordered result, the safe log reference with its
`Follow` command, `Next` (the
exact command, with `--context`, that continues a `paused`, `failed`,
`unknown` or `running` operation) and the [receipt](#lifecycle-receipt). An
apply paused under a selection or `--until`, a stop the operator chose, names
the plain continuation, and above `Next` a `Remaining` line counts its frozen
steps not `done` and names their stages in plan order (`remainingSteps` in
JSON). An apply that failed, went unknown or was cut under a selection names
that same selection without `--dry-run`, whose continuation still resolves
every unproved block first, inside the selection or not. An
interrupt after registration writes that result and receipt, then
`runtime.interrupted` naming the same command, and exits `130`. A refusal
before registration reports its diagnostics and no receipt. A root lock or
context lease that cannot be acquired fails `context.busy`, naming the
[holder](contexts/locks.md#holder-records) and the safe retry. A lifecycle command
that detects an active mutation at its initial decision refuses before it shows
a confirmation. If another command acquires the lease afterward, execution
still requires its own lease. A lease refusal names the context's `status` and
the retry.

`apply` and `destroy` follow the state owner's
[transitions](state-reconciliation.md#state-machine),
[execution rules](state-reconciliation.md#plan-and-execution) and
[authorization gates](state-reconciliation.md#confirmation-and-authorization).
The CLI presents the frozen plan and required authorizations, each bound to
the digest of the steps that consume it, then obtains ordinary confirmation
unless `--yes` was supplied. Input that cannot answer a prompt follows the
authorization gates, including the
[abandoned removal](state-reconciliation.md#abandoned-removal)'s refusal of an
unattended abandonment. A flag bypasses no state or safety gate; the `erase=`
and `abandon=` tokens relax only what the [erase
relaxation](state-reconciliation.md#erase-relaxation) and the
[abandoned removal](state-reconciliation.md#abandoned-removal) state.

The add-on journey runs these commands in order: `catalog add-ons list` and `catalog add-ons info
--name <package>` choose a package and give its binding skeleton, `validate`
admits the binding, `apply --dry-run` previews the `add-ons` stage, `apply` installs it
(`apply --until <cluster>.<package>` pauses after one
[instance](state-reconciliation.md#stopping-after-an-add-on-instance)), `status`
reports its readiness and `destroy` [retires](add-ons.md#retirement) it. The
[operator guide](../docs/operator-guide.md#add-ons) routes it.

### Recovering an interrupted lifecycle operation

On the controller, `bootwright status --context <name>` reports `Active mutation`
from the context's exclusive lease. A saved operation can still read `running`
after its controller process exits. While the lease is held,
`bootwright logs --context <name> --follow` follows a registered operation.
If the operator needs to interrupt a still-running invocation, the original
terminal's interrupt or `SIGTERM` to its verified Bootwright supervisor starts
[normal cancellation](#sudo-output-and-signals). Wait for lease release, then use
the continuation `status` names, with any required authorizations; it carries
the selectors of the invocation that left the apply running. The continuation uses
the frozen operation and observes uncertain effects before retrying them.
The kernel releases the lease when its holder exits. Keep the context's state
intact for continuation.

### Apply selection

`apply` and `apply --dry-run` accept [target, stage and add-on selectors](cli/commands.md#flag-relationships-and-safeguards).
For example, `bootwright apply --dry-run --clusters guest` previews the guest's
work and the prerequisites it needs. `bootwright apply --machines node-a
--stage machines` admits Machine work once its external prerequisites are
done. The [selection contract](state-reconciliation.md#stages-and-the-pause-boundary)
defines admission, pauses and refusals. The preview identifies immediately
ready work, work that can follow it, blocked work and work outside the
selection. An apply's [authorization](state-reconciliation.md#confirmation-and-authorization)
covers the destructive effects that invocation could execute.

### Outdated clients

Over an apply, `status` and [`diff`](#desired-and-realized-state-comparison)
also report each client the apply's controller stage proved at a release below
this build's [minimum](controller.md#the-tool-table), which a settling apply
and a removal keep running. They read it from that stage block's completed
proof alone, contacting no host, and report each such client as an
`outdatedClients` row of their [results](cli/output.md#lifecycle-and-status-results)
and a `controller.outdated-client` warning naming the client, the proved
release and the minimum, whose remedy is a destroy and a fresh apply, which
install this build's default, or keeping the build that applied it. A client
at or above the minimum, or one the table gives no minimum, adds nothing.

## Lifecycle next steps and exits

An `apply` or `destroy` result, its terminal diagnostic, its receipt and the
steps `status` offers name one next command, built by one map over the
operation's records and the invocation's selection.

### Lifecycle receipt

Every resolved `apply` or `destroy` invocation ends its text result
with this stable machine-readable receipt unless no trustworthy lifecycle
result exists:

```text
operation: <operation-id|none>
verb: <plan|apply|destroy>
state: <preview|running|paused|failed|unknown|done>
next: <apply|continue-apply|destroy|continue-destroy|resolve|none>
```

The receipt's `next:` holds an action token, not a command, and `bootwright
resolve` is no verb. An `apply` or `destroy` result's `Next` field and
the steps `status` offers name the command the token maps to:

| Token | Command |
| --- | --- |
| `apply`, `continue-apply` | `bootwright apply --context <name>`, with the selection of the invocation that left the operation failed, unknown or running |
| `destroy`, `continue-destroy` | `bootwright destroy --context <name>`, with `--from-stage <floor>` when the operation froze one ([staged destroy](state-reconciliation.md#staged-destroy)) |
| `resolve` | the operation's own verb: `bootwright apply --context <name>` or `bootwright destroy --context <name>` |
| `install` | `bootwright install` (status only, where the controller setup gates the step) |
| `delete-context` | `bootwright context delete --name <name> --purge`, with `--allow-orphans` unless the evidence reads pristine (status only) |
| `none` | no step |

The labels, order, enum values, escaping, and final LF are stable. Every lifecycle preview
receipt has state `preview`, a CLI-only marker that is never persisted as an
operation state. Its `operation` names the incomplete operation the plan would
continue, or `none` when it previews a fresh operation, and its `next` follows
the rule below. An `apply` or `destroy` receipt
carries the exact durable `running`, `paused`, `failed`, `unknown`, or `done`
state owned by state reconciliation. A refusal before registration has no
trustworthy lifecycle result and emits no receipt. A `paused` apply is a
successful result: it exits zero and its next action is `continue-apply`. The
receipt and `status --output json` derive from the same trustworthy state. A
`running`, `failed` or `unknown` result's diagnostic and its `Next` field name
the exact command its records call for, the one the receipt's `next:` token
maps to above, with the `--context` and `--authorize` flags a next step carries
below: a failed destroy
names the `destroy` that replaces it with a fresh removal, and an unknown apply
names beside its resolution the `destroy` that takes back what it started. A
resolution that proves an effect never performed or only partly realized names,
for an apply, that continuation with the frozen plan's tokens; for a destroy it
names no command of its own and defers to the result's last diagnostic, because
the tokens of the `destroy` that follows are those of every block still not
proved gone once the whole run settles. A
failed attempt's adapter diagnostic names its block and the
`blocks/<block-id>/attempt-NNNNNN.output` file to read in the operation's
[log directory](cli/output.md#private-operation-logs).

`status`'s `lifecycle.next` is the token of the first step it offers, so it
always names the command `nextSteps` lists first, and `none` when it offers
none; an executed verb's receipt keeps the rule below.

`next` names what the operation's own records call for, by one rule the
receipt, lifecycle preview and `status` share over the operation the result reports, for a preview
the one it continues: `none` once the operation is `done`, but once a
[staged destroy](state-reconciliation.md#staged-destroy) is, `apply`, which the
[restoring apply](state-reconciliation.md#restoring-apply) follows, where the
preview and `status` name `destroy` instead when that restore's admission
refuses the selected input;
`destroy` for a destroy whose block records give it `failed`, because
`destroy` replaces it with a fresh removal of what it has not removed rather
than continuing or resolving it; `resolve` while a block of any other
operation reads `unknown`, or `running` with no live invocation holding it,
whatever state the operation records, because that block is resolved before
anything else starts; and
otherwise the continuation of the operation's own verb,
which is also how that verb completes a
[finalization](state-reconciliation.md#lifecycle-unit). A settled verb reports
`done` and `none` too, over the completed operation it proved, or over `none`
when the context owns no operation at all. A completed apply never names its
destroy next, which would invite undoing what just succeeded; the preview reports
the verbs a context admits. `apply`
appears only as the previewed verb of a pure plan or after a staged destroy, and `destroy` only as that,
as what a failed destroy calls for, or after a staged destroy under a changed input. Where `status` offers a next step it
offers the command the token maps to in the table above, a command this
executable runs: a continuation, a resolution and a replacement are all offered
as the operation's own verb repeated, and `none` as no step at all. Every step that names a context-backed command carries
`--context <name>` for the context `status` read
([context identity](cli/output.md#context-identity)). A continuation, a
resolution or a replacement also carries `--authorize <token>` for each token
its decision requires: the frozen plan's, or, for a failed destroy's
replacement, those of the blocks it retains. A finalization carries none, and
neither does `bootwright destroy --context <name>` offered beside an incomplete
apply, since its presented plan names them.

### Status next steps

While a mutation holds the lease, these recorded next steps are for after
the mutation ends. See [recovery](#recovering-an-interrupted-lifecycle-operation).

`status` considers, in order, the current operation's verb (`apply --dry-run` and
`apply` when idle), `destroy` over an incomplete apply, `install`,
and `context delete --name <name> --purge`. A candidate verb is
offered only where its decision would pass over the records `status` read, so
`status` never offers a command those records refuse; where the decision
refuses, the exit its refusal names (`install` or the deletion) is offered in its
place when `status` can run it, else no step. The decisions belong to
[state reconciliation](state-reconciliation.md#continuation-and-removal); the
cases below apply that rule and restate no decision, and a change of a decision
changes the case it governs
(`TestStatusStepsAreExactlyWhatTheVerbsDecisionsDerive` derives each candidate
by running its verb over the records and holds the steps to exactly them):

- beside no operation, `install` alone while the host's controller
  setup has not completed, because an apply claims the host only after it
  ([host identity](controller.md#host-identity-and-shared-prerequisites)), and
  otherwise `bootwright apply --dry-run --context <name>` and
  `bootwright apply --context <name>`; but where it names
  records or evidence no index accounts for, which both verbs refuse, only the
  deletion their refusal names,
  `bootwright context delete --name <name> --purge`, with `--allow-orphans`
  unless the evidence reads pristine, which over evidence the guard cannot
  read abandons what it cannot list; where the context holds what an apply
  interrupted before registration leaves (the `registration` member), also
  `bootwright destroy --context <name>`, which releases it;
- over an apply that has not completed, its continuation, which only
  [finalizes](state-reconciliation.md#lifecycle-unit) an apply whose blocks are
  all `done`, a `failed` one included, unless a lost block record refuses it,
  which offers the deletion that refusal's exit names in its place,
  or its re-proof refuses on what `status` reads,
  and `bootwright destroy --context <name>`, unless `status` names a
  contradiction of the apply's
  records, each of which refuses that removal
  ([continuation and removal](state-reconciliation.md#continuation-and-removal));
- over a destroy that has not completed, the `destroy` that continues,
  resolves, finalizes or replaces it, unless a lost block record refuses a
  continuation or its re-proof refuses on what `status` reads; a replacement
  reads no such record, so `status` names no lost record of a destroy it
  replaces as a contradiction;
- over either incomplete operation whose continuation or resolution still has
  a block to run, no continuation when the input revision or digest or the
  frozen execution closure differs from what the operation registered with,
  when another build registered it and this executable does not freeze the
  same blocks ([dependency safety](state-reconciliation.md#dependency-safety-during-recovery)),
  or when the controller state records no binding for the context; the
  destroy that supersedes an incomplete apply stays
  offered, and the deletion is offered where that refusal's typed exits name
  `delete-context` (an unbound context whose operation no removal supersedes),
  and otherwise no step. `status`
  probes no host, so a binding recorded for another host is left to the
  continuation's own refusal;
- over either incomplete operation, `install` in place of a
  continuation or resolution that still has a block to run while the host's
  controller setup has not completed or while its retained receipt holds no
  execution definition, because that continuation re-proves the setup and
  refuses either; the removal beside an incomplete apply and the replacement
  of a failed removal, which prove the setup before they resolve or register
  anything, are replaced by it too, and a finalization is not held to it
  and stays offered;
- over a completed staged destroy, `apply --dry-run`, `apply` and `destroy`,
  or `destroy --dry-run` and `destroy` where the restoring apply's admission
  refuses the selected input; where that refusal names a lower floor
  (`apply.kept-block-changed` over a kept step a staged destroy takes back),
  `apply --dry-run`, which shows the refusal, then
  `destroy --dry-run --from-stage <floor>`, `destroy --from-stage <floor>`
  and only then the whole `destroy`; the result's `lifecycle.restore` names
  the verdict;
- over a completed operation whose finalization is owed and whose blocks are
  all `done`, its own verb alone, which finalizes it without effects;
- over a completed whole destroy, what `status` offers beside no operation
  (`apply --dry-run` and `apply`, the readiness remedies before them, or
  `install` or the deletion where those gate the apply);
- over another completed operation, nothing, except over a completed destroy holding
  a block that is not `done`, which both verbs refuse: there the deletion of
  the context, as beside unindexed records, which abandons what the operation
  owns; and over a completed apply holding such a block, whose repeated
  `apply` refuses: there `bootwright destroy --context <name>`, which takes
  back its frozen plan, or `install` in its place while setup
  gates it, then that deletion;
- over an operation whose continuation or removal reopens a Secret binding the
  context's keyring no longer lists, whose keyring listing fails reporting
  the material corrupt or undecryptable, as the reopen would, or whose
  keyring cannot be listed for any other reason, such as
  `secret.store.key-unavailable`, in place of any step above,
  `bootwright context delete --name <name> --purge --allow-orphans`, because
  no verb can reopen that binding and nothing stands in for it; over a keyring
  that cannot be listed, the secret store's own remedy comes first and the
  deletion second
  ([continuation and removal](state-reconciliation.md#continuation-and-removal)),
  preceded by `bootwright apply --context <name>` over an apply whose blocks
  are all `done`,
  which that apply finalizes without reopening the binding; a destroy whose
  blocks are all `done` reopens none, because the `destroy` offered above
  finalizes it.

Beside no operation, where the first `apply --dry-run` and `apply` are offered, `status`
also reads what they would stop on from the selected input and the host,
without an effect, an exclusive lock or a flag: each declared Secret whose
material is missing or stale as `secret check` decides it, and each installer
image the input names that the media store `catalog media list` reads does not hold.
It names each in the `readiness` member of its
[result](cli/output.md#lifecycle-and-status-results) and, ahead of the
preview step, offers each one's remedy, `bootwright secret set` or
`generate` for a Secret and `bootwright catalog media add --name <image>` for an
image, in the order of the rows. These steps are the one place a next step
carries a placeholder the operator fills, because the material or file is the
operator's. They are omitted when nothing is missing, over an operation, where
the frozen plan and its Secret binding decide, and when the only step is
`install` or a deletion. A read that fails adds no row, because
`secret check` and `catalog media list` report it when run.

An apply that has not completed owns every block it started, whichever state
it stopped in, so taking them back is as legitimate a way forward as
continuing. A completed apply is the exception, for the reason above. These are
next steps only; the receipt's `next` still names what the operation's own
records call for.

### Status over damaged records

Over a selected revision this build no longer compiles, `status` still reads
the operation and derives its steps by the same rule, leaving out every step
that compiles the input (an `apply` and a preparation), which would refuse with
the compiler's diagnostics; idle, it offers the input update
`context update --name <name> --input-dir <dir>` in place of `apply --dry-run`
and `apply`, and otherwise keeps the idle steps (the `destroy` that releases an
unregistered apply's reservations, which the update would refuse, or the
deletion), and the damage's exit names the first of them. Over operation
records status reads past as damaged, every verb refuses as those records do,
so the one step is the deletion the damage names, and a revision's damage
names that deletion as its exit too.

### The receipt's stop

An `apply` or `destroy` that registered its operation and then failed ends its
receipt with a fifth line, `stop: <code>`, when its first error diagnostic is a
[stop](cli/stops.md) of the catalog the executable composes, and the structured
receipt carries it as `stop`. A failed apply or destroy keeps the engine's
diagnostic order, so the first error names the first cause. A script reads the
first four receipt lines as before. `bootwright explain --code <code>` prints
the stop's meaning and recovery.

### Lifecycle exit status

`apply`, `destroy` and `diff` number their ending by one function
(`exitFor`): `0` for a done, settled or previewed result and a pause the
operator chose; `1` once the invocation registered or ran work that failed,
went unknown, is still running or waits on the operator, and for a
cancellation, a deadline, an internal failure or an output failure; `2` for
usage; `3` for a `diff --exit-code` that found a difference or drift and `5`
for one that could not read an object and found no difference
([observation and exit status](#observation-and-exit-status)); `4` for a
refusal before anything started, a declined confirmation and a refused preview
included, so nothing changed; `130` for an interrupt. A
stop's `certainty` names the worst a firing of its code may leave; the exit
status names what this firing did, so a `context.busy` before registration
exits `4` with certainty `possible`. Every other command keeps `1` for a
refusal and an SSH session `255`.

Each ending's receipt, exit status and next step
(`TestTheExitTableIsTheExitFunction`); the next step is the command the
receipt's token maps to in the [token table](#lifecycle-receipt):

| Ending | Receipt `state` | Receipt `next` | Exit | Next step |
| --- | --- | --- | --- | --- |
| successful preview | `preview` | by the operation it would continue | `0` | the previewed command |
| apply or destroy done | `done` | `none` | `0` | none |
| settled (nothing to do) | `done` | `none` | `0` | none |
| apply paused at a chosen stop (`--stage`, `--until`, a selection) | `paused` | `continue-apply` | `0` | the plain continuation; `Remaining` counts what is left |
| destroy paused awaiting the operator (stop gate) | `paused` | `continue-destroy` | `1` | the stop's remedy, then the continuation |
| apply failed | `failed` | `continue-apply` | `1` | the continuation, with the invocation's selection |
| destroy failed | `failed` | `destroy` | `1` | a fresh removal |
| unknown | `unknown` | `resolve` | `1` | the operation's own verb, which observes first |
| interrupted while running | `running` | `continue-<verb>` | `130` | the continuation |
| canceled or past a deadline | as recorded | as recorded | `1` | as the receipt's token maps |
| refused before start, a declined confirmation included | no receipt | no receipt | `4` | the refusal's remedy |
| diff rendered | no receipt | no receipt | `0` | none |
| diff `--exit-code`, a difference or drift | no receipt | no receipt | `3` | an apply that converges it |
| diff `--exit-code`, only unread objects | no receipt | no receipt | `5` | each unknown object's remedy |

## Desired and realized state comparison

`diff` sets the context's desired state beside what its apply realized, object
by object, by the [comparison rules](state-reconciliation.md#comparing-desired-and-real-state).
It accepts no positional operand, input path or mode, and it reads the
selected context's immutable input revision, which is exactly what `apply`
reads. It reads durable records under the shared lock, so it contacts no host,
registers no operation, allocates no identity, writes no record, binds no
Secret and creates no log. `--output-dir` and `--tool` write files outside the
store, and `--observe` may also make the
[cache-only rebuild](controller.md#the-controller-runtime) of this build's
runtime. Without `--observe` it re-checks the records it read once and reads
again if they moved; if they moved again it renders that reading with a
`diff.basis-moving` warning, never a refusal. Without `--observe` it is a read of the
[lock table](contexts.md#storage-locking-and-publication), holding the shared
root lock and no lease, so it runs beside an apply or destroy and refuses
`context.busy` only once another command held the root lock exclusively for the
whole [read wait](contexts/locks.md#read-waits);
`--observe` takes the bounded-run shared lease and refuses `context.busy`,
naming the apply or destroy holding the lease, while one executes. Every other refusal is a lifecycle read's own
(`TestALifecycleReadRunsBesideAHeldLeaseAndRefusesBusyOnlyOnTheRootLock`).

### Observation and exit status

`--observe` also reads each block the context's apply realized through that
block's bounded read-only observation, on the host that block froze, by the
[live comparison rules](state-reconciliation.md#reading-the-real-side-live).
It still registers no operation, writes no record and binds no Secret: it
reopens the binding the apply froze, read-only, and adds only the refusals
those rules name. A long `--observe` holds the context's shared lock while it
observes, so an `apply` or `destroy` started meanwhile refuses
`context.busy`. What it cannot read, such as a collected input revision
or an object whose blocks failed, is shown as unknown beside the object and is
never a refusal. It exits `0` whenever it renders a comparison, whatever the
comparison found, unless `--exit-code` is set, and writes no
[lifecycle receipt](#lifecycle-receipt).

`--exit-code` changes nothing about the comparison or what it writes. It makes
the exit status say whether the comparison found anything: `3` when any object
is `changed`, `added`, `removed` or `unmanaged`, or its real side is
`partial`; otherwise `5` when any object is `unknown`, since the comparison
could not read it; and `0` when none is, so a script can tell drift from what
it could not read. A found difference wins over an unread object. Neither
status is a failure: standard error holds only the
[outdated client](#outdated-clients) warnings it holds without the flag,
the result is the one the command writes without the flag, and a structured
result carries `ok` `false` and `exitCode` `3` or `5` with no other
diagnostic.

### Comparison header

The text result opens with these header lines, each value starting at column 11:

| Line | Value |
| --- | --- |
| `Context` | `<name> at input revision <selected revision>` |
| `Against` | `nothing; this context holds no operation, so nothing is realized`, or `apply <id> (<state>) of input revision <revision>, as its records prove; no host was contacted`, or `destroy <id> (<state>) of apply <id>, as its records prove; no host was contacted`, or, with `--observe`, `what apply <id> (<apply state>) realized, read live: <n> blocks observed, <u> unknown, <p> not projected`, or, when it has no block to observe, `what apply <id> (<apply state>) realized: nothing to observe, so no host was contacted`, where `<apply state>` is that apply's own state, not a removal's |
| `Input` | `not applied yet`; `unchanged since <apply>`, `unchanged since <apply>, which the removal in progress takes back`, or, after a finished staged destroy, `unchanged since <apply>, trimmed by staged destroy <id>`; each ends with `; bootwright status --context <name> names the next step`. Or `changed since <apply>; bootwright apply refuses it until bootwright destroy --context <name> takes back what that apply owns`, or `changed since <apply>; bootwright apply records the selected revision with zero steps` for an [inert edit](state-reconciliation.md#change-after-apply), or, when an [additive apply](state-reconciliation.md#additive-apply) admits it, `changed since <apply>; bootwright apply adds it to that apply without running any of its blocks`; `diff` without `--observe` predicts that admission without proving the custody of the material the added instances borrow, which `--observe` and the apply prove |
| `Plan` | `this executable plans the same blocks`; `this executable plans <c> blocks differently, <a> more and <r> fewer`; `this executable no longer plans the input: <message>`; or `no apply froze a plan to compare with` |
| `Build` | Only when another build than the one that registered the apply plans some of its blocks differently: `this executable plans <k> blocks of <apply> differently from the build that froze them`, followed with `--observe` by `; --observe does not read them` |

No `Input` value says that `apply` continues, settles or realizes the input,
because only `status` decides which command passes over the records.

### Files and patches

The comparison is shown file by file. Each side is a set of files, the input
files that declare its objects, by their path relative to the input
directory: `desired/<path>` holds the canonical YAML of the objects the
selected revision's file declares, and `<source>/<path>` the same for the
other side, where `<source>` is `applied` without `--observe` and `real` with
it. A file's YAML is its objects in API kind order and then name, each as its
side states it by the
[comparison rules](state-reconciliation.md#comparing-desired-and-real-state),
with no comment, separated by `---` lines. A real side that is absent leaves
the object out of its file, and the patch compares an unknown real side as
the desired object, so it adds no difference line.

Each file holding an object whose difference is not `none`, or whose real side
is `partial` or `unknown`, follows after a blank line, in path order:

```text
diff desired/<path> <source>/<path>
# <Kind>/<name>: plan: <same|changed|added|removed> (<block ids>); realized: <realization>
# <Kind>/<name>: not compared by design: <path>, ...
# <Kind>/<name>: not observed: <reason>: <path>, ...
# <Kind>/<name>: drift, real against what was applied, not this edit: <path>, ...
# <Kind>/<name>: <note>
# <Kind>/<name>: <reason>
# <Kind>/<name>: remedy: <remedy>
--- desired/<path>
+++ <source>/<path>
@@ -<line>,<count> +<line>,<count> @@
```

The `#` lines appear for each such object of the file, in the file's object
order. The real side groups uncompared paths by class and reason. Schema-inert
fields read `not compared by design`; other fields read `not observed` with
their reason. Each line names at most 12 paths and then `and <n> more`. These
fields read as applied and never create a difference. A `# drift` line names, for a `real`
side only, the paths the live read moved away from the applied object, apart
from the edit the patch shows, at most 12 and then `and <n> more`. The plan line reads
`# plan: added` for an added instance that additive apply admits, `# plan: none` for an object no block realizes, and `realized` reads `none`
for an object the operation does not name. A `#` line carries a note, then the reason and remedy of an absent or
unknown real side. The `---` side is `/dev/null` when the selected revision
has no such file, and the `+++` side is `/dev/null` when the other side holds
no object of it. The hunks are a unified line difference of the two files,
with three lines of context, adjacent hunks merged, and every line shown with
the display escaping of the [output contract](cli/output.md#json-output).
Counts are always written, even when `1`, and an empty side starts at line `0`.
A pair of sides so large that their line comparison would exceed four million
line pairs shows the changed region between their common first and last lines
as one replacement. An object moved to another file leaves the one and joins
the other.

### Differences and summary

Whether an object differs is decided from the encoded bytes of its two sides:
unknown beats everything, an absent real side beside a declared object is
`added`, an undeclared object whose real side is present is `removed` when the
applied revision declares it and `unmanaged` otherwise, equal bytes are
`none`, and the rest are `changed`. A line the object's hunks do not hold is
never a difference.

A partial realization is separate from an encoded field difference: its
compared fields can be equal while its real state is `partial`. When the
encoded fields are equal, the object has difference `none`; its partial state
still counts as drift for `--exit-code`.

The result closes after a blank line with
`<d> objects differ: <c> changed, <a> added, <r> removed, <m> unmanaged, <u> unknown; <n> unchanged`,
or, when nothing differs, `No differences: <n> objects compared.` A count of
one is singular: `1 object differs: ...` and `No differences: 1 object
compared.` With
`--observe` the line adds `; <k> compared as applied`, or `, <k> as applied`
before the closing period, counting the present or partial objects whose
real side is the applied object. The
[JSON result](cli/output.md#diff-results) carries the same membership and the
same patch lines.

When any normalized real side is `partial`, the human summary appends
`; <p> objects partially realized.` (`1 object partially realized.` for one),
counted independently of its field differences. If no encoded field differs,
the line begins `No differences in compared fields` instead of `No differences`;
the object and as-applied counts stay the same. With no partial real side,
the summary is unchanged. JSON keeps its existing fields and counts; each
object's `real.state` carries its realization state.

### Color, trees and comparison programs

When the global [`--color`](cli/commands.md#global-flags) styles human
output, a `diff`, `---` and `+++` line is bold, an `@@` line cyan, a removed
line red, an added line green and a `#` line dim.

`--output-dir <dir>` also writes both sides as files, so a directory
comparison tool can show them side by side: `<dir>/desired/<path>` and
`<dir>/<source>/<path>` for every file of either side, differing or not, and
`<dir>/notes.txt` holding the header lines and every `#` line of the text
result in its order. The `<source>` tree leaves out each object whose real
side is unknown, and `<dir>/<source>/UNREAD` names each, one
`<Kind>/<name>: <reason>` line in result order, so the trees differ; `--tool`
also opens it beside an empty `desired/UNREAD`. Each tree is then a complete input directory of that
side's objects, beside a copy of that revision's other input files byte for
byte. The directory must not exist or be an empty directory the invoking account
owns, opened without following a link and left with its mode; what it creates
has mode `0700`, its files `0600`, and a failure removes only what it created, with the invoking account's credentials as
every operator-named path is ([local privilege](#local-privilege-and-user-identity)),
and the result names it on its last line, `Wrote <dir>`. No Secret material is written, because no side holds
any.

`--tool <program>` runs a comparison program over each listed file pair in
path order, after the result is written: the two trees are written as
`--output-dir` writes them, to a private directory removed when the last
program exits, and `<program> <dir>/desired/<path> <dir>/<source>/<path>` runs
with the terminal's standard streams, an empty file standing for a missing
side. The trees and the program run with the invoking account's credentials,
never root's, so `--tool` grants nothing the account does not hold; the
program receives only `TERM`, `LANG`, that account's `HOME` and the `PATH`
`/usr/local/bin:/usr/bin:/bin`. `<program>` is a name looked up on that `PATH` or a
path, run without a shell and with no other argument; its exit status is not
the command's. A program
that cannot be started refuses `runtime.tool`, naming it, and so does `--tool`
when the invoking account is root, as a direct root launch or one through
another elevator is, with the remedy of writing the trees with `--output-dir`
and running the program on them. Either refusal follows the written comparison
and exits `1` (`TestDiffToolThatCannotBeStartedRefusesAfterTheResult`). `--tool` needs a
terminal and the text output, and conflicts with `--output-dir`.

## Machine file copies

File transfer follows [Machine file copies](cli/machine-copy.md).

## Resource inspection and explicit access

List and info commands derive their result from validated desired state,
context-owned artifacts, and durable ownership evidence. A name can locate an
entry but never proves identity or ownership. `cluster list` and `cluster info`
report each selected cluster under the
[cluster discovery contract](cli/output.md#cluster-discovery). Access to a
cluster follows these contracts: the
[administrator access export](#administrator-access-export) of a
OpenShiftCluster, the [client handoffs](#cluster-client-handoffs), the
[cluster sessions](#cluster-sessions) of an OpenShiftCluster or managed Ceph
cluster, that cluster's [storage dashboard access](#storage-dashboard-access),
and the [client keyring export](#client-keyring-export) of one of its
CephClients.

`secret show`, `cluster kubeconfig` and `cluster keyring` are raw
sensitive-byte exports.
They require an exact context and object, perform no implicit fallback, emit
only the requested material, and add no status prefix or suffix. A
`cluster info --secrets` result is instead structured and explicitly sensitive
over its exact resolved selection; in JSON, values occur only in the
[revealed fields](cli/output.md#revealed-fields). Neither form copies a sensitive value to a diagnostic,
log, history, cache, terminal title, or second stream, and an elevated reveal
starts only under the [sudo I/O-log proof](secrets.md#sudo-io-log-proof) that
sudo's I/O log records no output. Callers are responsible
for a restrictive destination if they redirect an explicit reveal. Help and
completion never reveal.

`machine info [--name <list>]` reads the same local inventory service as
`machine list`, with power reads disabled. It filters exact names at the CLI
boundary after the service returns, retaining an independent copy of selected
rows, and refuses a name the listing lacks before showing any row. Its
[machine results](cli/output.md#machine-results) own the human groups and the
structured fields. No host, management controller, trust probe or credential is
contacted or read.

`secret info [--name <list>]` similarly filters the existing metadata listing
and refuses a name it lacks.
It groups Identity and Custody facts without checking availability, decrypting
material, invoking reveal, or inventing usage metadata. The
[Secrets contract](secrets.md#acquisition-and-commands) owns its metadata scope.

`machine list` reads the [lifecycle position](cli/output.md#machine-results)
from this context's current lineage. A Machine whose own effects remain
appears even after its declaration is dropped. Live power reads skip that
row, and `machine info`, sessions, copy and power commands require a current
declaration.

A Machine's contact and its addresses are separate facts, and the listing
reports both, as the `CONTACT` and `ADDRESSES` columns and the `contact` and
`addresses` fields of its [JSON row](cli/output.md#machine-results). The
contact is the one address its SSH access resolves, which is
commonly a DNS name; the addresses are every IP the Machine declares, in the order declared and without repetition. A DNS contact
is not an address, a Machine may declare several, and one whose addresses are
assigned at runtime declares none and reports none: an inspection contacts no
host, so it never reports an address desired state does not carry.

`--power-status` additionally reads each selected Machine's power state from
[its own management controller](substrates.md#identity-and-power-operations),
reporting `on`, `off`, or `unknown` when the management controller gave no usable answer.
It is the only part of this command that contacts a host: without it the
command compiles local state alone and opens nothing. The reading registers no
operation, publishes no evidence and changes nothing, so it neither claims nor
releases ownership and never becomes durable. One bounded run answers for every
Machine reachable through the same host, and one management controller that
does not answer leaves its own Machine `unknown` rather than denying the
readings that run already has. A Machine this context resolves no reachable
management controller for — one declaring no management controller, or one
whose emulated management controller this context does not currently own —
reports no reading at all, which is distinct from `unknown`. The result states
separately whether management controllers were asked, so a reading nobody requested is never mistaken for one that came back
without an answer.

A reading names no retained output. It is an inspection, not an operation: it
either succeeds into a listing or refuses with its own diagnostic, so there is
nothing for an operator to resume or read afterwards, no log location is
reported for it and no refusal of it points at retained output. It therefore
[keeps none](cli/output.md#bounded-run-output): what its adapter printed is
discarded rather than left where nothing names it.

### Administrator access export

`cluster kubeconfig --name <cluster>` reveals the administrator kubeconfig a
[completed installation](openshift-clusters.md#installation) left in
the context's [custody](secrets.md#produced-material), or the copy a removal
kept there unproved from an installation whose completion was never proved. It resolves the explicit
`--context`, or the current context, once; compiles that context's effective
state; and resolves `--name` in the selected graph's shared
OpenShiftCluster/CephCluster name namespace. It never searches outside the
selected graph and never selects another cluster. Every OpenShiftCluster is
OpenShift or OKD, so every selected OpenShiftCluster is applicable. The checks
run in this order, each before the next:

| Condition | Diagnostic, exit `1` | Next action |
| --- | --- | --- |
| No selected OpenShiftCluster or CephCluster has the name, including one the cluster lists exclude | `access.target`, naming the context and the name | name an OpenShiftCluster the context selects; `bootwright cluster info --context <context>` lists them |
| The name is a managed or external CephCluster | `cluster.not-applicable`, naming `bootwright cluster kubeconfig`, the cluster, its kind and the applicable targets, OpenShiftClusters | `bootwright cluster info --context <context>` lists the clusters the context selects and their kinds |
| The context's custody holds no kubeconfig for the OpenShiftCluster | `access.unavailable`, naming the cluster | `bootwright apply --context <context>` |

The target and its applicability are settled from the compiled graph before
any custody read, so a name that selects nothing, or selects a CephCluster,
reads no credential bytes. A store this build cannot open refuses with its own
[`secret.store.*` diagnostic](secrets.md#local-keyring). The discovery
action is `cluster info`. In default text mode, successful standard output is
exactly the custodied bytes with no added LF, and standard error is empty, or, for a copy custody
holds unproved, holds exactly one `access.unproved` warning naming the cluster and saying its
access was not proved, as the copy was kept from an installation whose
completion was never proved; on any failure, standard output is empty
and standard error holds exactly one diagnostic. The entry exists from the
apply that proves the installation complete, or from the removal that kept the
unproved copy before deleting the installer's work area
([produced material custody](state-reconciliation.md#produced-material-custody)),
until the destroy that completes the context's removal withdraws it, and
`context delete --purge --allow-orphans` removes it with the keyring. A destroy
that withdraws it while the effect it opens stays names the withdrawal, warns
and consumes `data-loss`
([custody follows its effect](state-reconciliation.md#custody-follows-its-effect)). Explicit
JSON or YAML output wraps the same sensitive bytes in the
[structured export envelope](cli/output.md#streams-and-exit-status), places any
unproved-access warning in envelope diagnostics, and leaves standard error
empty.

### Cluster client handoffs

The [cluster access contract](cli/cluster-access.md#client-handoffs) owns
`oc` and `kubectl` descriptors, prerequisites and arguments.

### Delegated session access

The [session access policy](api/session-access-policy.md) governs admission for
the delegated sudo entry to Machine and cluster sessions.

### Machine SSH sessions

`machine rsh` and `machine exec` open one SSH session on the exact Machine as
the identity that Machine's desired state authorizes, using one pinned SSH
client. They register no lifecycle operation, freeze no plan and change no
ownership, continuation or desired state.

The account and its credential resolve together. Bootwright-installed Machines
use `bootwright` with the fleet
[`remoteMachinesAccessKey`](api/environment.md#remote-machine-access-and-install-defaults);
OpenShift nodes use their [cluster identity](cli/cluster-access.md#sessions);
other Machines use `access.ssh.user` with its declared `auth` arm.
A `privateKeyRef` arm opens the named `Secret` for the session alone, a
`passwordRef` arm lets the client prompt on the terminal and names the
`secret show` that reveals the password, and an `operatorIdentity` arm offers
the default identities of the account the client runs as. Confidential
material is never written to a named path, an argument, the environment or any
durable state, and the operator is never asked to export it.

On the ordinary entry, `--ssh-user` reaches any account on any Machine,
including one Bootwright installed; the
[delegated entry](api/session-access-policy.md#delegated-execution) refuses
it. Naming the Machine's declared account uses that account's own credential.
Naming another offers none, because a credential opens only the account it was
authored for. Supply `--ssh-id-file` for it, or select `--ssh-ask-password`.
`--ssh-id-file` is offered ahead of the declared credential, which remains the
fallback; a leading `~` resolves from the invoking account database, the file
is opened with the invoking account's credentials and must satisfy the
private-file rules in [security](security.md), and the key reaches the client
as a private copy. Neither flag alters desired state or the managed identity
Bootwright installs.

`--ssh-ask-password` requires an explicit `--ssh-user` and one target at an
interactive terminal. It conflicts with `--ssh-id-file`. After host-key
verification, OpenSSH handles the prompt for the named account. This choice
uses no password Secret and produces no Secret-reveal advisory. When
Bootwright elevates through sudo, the [sudo I/O-log proof](secrets.md#sudo-io-log-proof)
admits the prompt.

The host key is proved before any credential is offered, from the one source
the Machine's declaration selects; nothing falls through to another
(`TestADeclaredHostKeySecretWithoutMaterialRefusesInsteadOfFallingThrough`). A
`access.ssh.knownHostsRef` `Secret` that is unavailable or empty refuses
`access.unavailable`. A Bootwright-installed Machine uses the host key its
[installation evidence](substrates.md#identity-and-power-operations) proves,
which requires that this context currently owns that installation. When a
destroy is current, the key comes from the apply it takes back while the
context still holds both the Machine and its installation step. The proof
refuses during an active lifecycle mutation. An unowned
installation or one that proved no key refuses `access.target`
(`TestAnInstallationThisContextDoesNotOwnProvesNothing`), and the session must
dial the address that installation proved, or it refuses `trust.identity`
naming the proved one. Any other SSH Machine uses the
[context trust store](contexts.md#storage-locking-and-publication) and
finally, on an interactive terminal alone, one observation of the endpoint
confirmed against its displayed fingerprint and recorded as context trust. The
prompt names the context, and when a record of a Machine the context no longer
declares, or of a declared Machine that no longer uses context trust (reached
locally, installed by Bootwright, declaring no SSH access or declaring a
`knownHostsRef`), holds the endpoint, the confirmed write replaces that record,
which standard error names, with why, before the prompt; a record of a Machine
that still uses context trust and pins the endpoint to another key fails
`trust.identity` before anything is asked; a stored file that already pins an
endpoint to two keys fails `trust.identity` naming the repair of
[host-key trust](#host-key-trust). Without a terminal an unproved key fails `trust.identity` and names
`machine trust`. Recording requires that explicit confirmation, so an
observation by itself trusts nothing. The session pins exactly the proved key
and its algorithm, so a Machine presenting another key fails to connect; a
changed key is never recorded by a session, and is superseded only by
`machine trust --replace`. The proved key is then admitted against this host's
SSH crypto policy: the session pins only the key's algorithms that policy
admits, and a key whose type it excludes fails `access.unavailable` naming the
Machine, the type and the remedy, before any credential is offered.

The session is the operator's. Standard input, output and error belong to the
client for its whole duration, its exit status is the result, and Bootwright
writes only diagnostics and the host-key confirmation, on standard error,
before the connection opens. `machine exec` runs the exact argument vector its
[remote command](cli/remote-commands.md) builds and reports the remote command's
exit status; `machine rsh` accepts no command tail. The client
reads no ambient SSH configuration, inherits no agent, receives only
terminal-identifying environment values, and reads anonymous session material
through descriptors the launcher holds until the client exits.

Resolution follows explicit access: an unknown or excluded name fails
`access.target`, a Machine reached locally fails `access.unavailable` naming
direct execution on that host, and a Machine declaring no resolvable SSH
access fails `access.unavailable`. Each is exit `255` with empty standard
output, no connection attempt and no trust record. Every refusal Bootwright
reports before the session opens, `trust.identity` and its refusals at the
privilege boundary included, exits `255`, the SSH client's own failure status,
and so does a noninteractive invocation whose sudo exits `1` before the
child's start line, whatever sudo wrote, a sudoers denial included, which
reaches standard error as it came; a usage refusal keeps `2` and an interrupt
before the session keeps `130`. A status from `0` to `254` is therefore the
remote command's, except at an interactive terminal: sudo writes its own
refusal there and exits `1`, and the child writes no start line to a terminal,
so the supervisor cannot tell that refusal from a remote command's `1` and
keeps it. Once the session
opened, its status is the result even after an interrupt.

#### Several Machines

`machine exec` accepts a comma-separated `--name` under the
[list rules](#parsing-and-input-conventions); `machine rsh` names one Machine.
One member after normalization is the session above, unchanged. Two or more
members run the same argument vector on every Machine concurrently, each as its own
session under the rules above, except where the rules below replace them.
Canonical order is ascending bytewise Machine name, and it orders refusals,
warnings and the sessions of the result.

Every member is resolved in the context's effective graph, with its identity,
before anything is lent, proved or opened. Unknown or excluded members fail
`access.target` in one diagnostic naming each of them, and any other refusal is
reported for the first refusing Machine in canonical order. A Machine whose
resolved identity is the `password` arm uses only an explicitly offered
`--ssh-id-file` key in a batch. If there is no offered key, or the operator
explicitly requested a prompt, the invocation fails `access.unavailable`
before opening any session. One credential lend
covers every session. Host keys are proved, and admitted against this host's
SSH crypto policy, one Machine at a time in canonical order before any session
opens, so an interactive first-use confirmation asks about one Machine
at a time, and each recorded write re-reads the trust store before it writes.
Any refusal exits `255`, opens no session and runs nothing. `--ssh-user` and
`--ssh-id-file` apply to every Machine alike.

Every session of several runs non-interactively: it has no standard input and
its client is told never to prompt, so none can ask for a password, a
passphrase or a host key. Sessions start in canonical order and run
concurrently, at most as the lifecycle engine's
[bound on running blocks](state-reconciliation.md#stages-and-the-pause-boundary)
allows, as the runs of a [power batch](#machine-power-operations) do; a session
past the bound waits for a slot, and an interrupt or cancellation stops a
waiting session from starting. When it kept any from starting, the invocation
exits `130`, never `0`, whatever the started sessions returned. Each client's standard output and standard error reach
Bootwright's own, line by line, each line prefixed `<machine>: `; a line is
written whole, so lines of different sessions are interleaved but never mixed
within a line. An unterminated final line is completed when its session ends,
and a line that reaches 64 KiB without an end is written as a line of its own.

After every session ended, each session that returned a nonzero status, in
canonical order, writes one `access.exit` warning on standard error naming the
Machine and the status; a client that could not start counts as status `255`
and its warning says so. The invocation's status is the highest status any
session returned, `0` only when all returned `0`. An interrupt after sessions
opened signals each client as it does a single session, and the statuses that
result stand and aggregate the same way. A session an interrupt kept from
starting returned no status and writes no warning.

### Cluster sessions

The [cluster access contract](cli/cluster-access.md#sessions) owns node
selection, identity, host-key proof and several-node sessions.

#### Several clusters and nodes

The [several-node session contract](cli/cluster-access.md#several-clusters-and-nodes)
owns comma-separated selection and concurrent execution.

### Storage dashboard access

The [administrator credential contract](cli/cluster-admin-credentials.md) owns
console and dashboard disclosure, object-user disclosure and explicit password
updates for OpenShift, OKD and managed Ceph.

### Client keyring export

`cluster keyring --name <cluster> --client <client>` reveals the Ceph keyring
of one CephClient that an apply left in the context's
[custody](secrets.md#produced-material) as the produced output `client` of the
client's block. It resolves the explicit `--context`, or the current context,
once; compiles that context's effective state; and resolves `--name` in the
selected graph's shared OpenShiftCluster/CephCluster name namespace and
`--client` among the selected CephClients. It reveals one client of one
cluster, never searches outside the selected graph and never selects another
cluster or client. An explicitly empty value is a `cli.usage` refusal before
these checks, which run in this order, each before the next:

| Condition | Diagnostic, exit `1` | Next action |
| --- | --- | --- |
| `--name` holds only whitespace | `access.target`, saying the command requires one cluster name | `bootwright cluster info --context <context>` lists the clusters the context selects |
| `--client` holds only whitespace | `access.target`, saying the command requires one CephClient name | `bootwright cluster info --context <context> --name <cluster>` lists the CephClients of the cluster |
| No selected OpenShiftCluster or CephCluster has the name | `access.target`, naming the context and the name | name a managed CephCluster the context selects; `bootwright cluster info --context <context>` lists them |
| The name is an OpenShiftCluster | `cluster.not-applicable`, naming `bootwright cluster keyring`, the cluster, its kind and the applicable targets, managed CephClusters | `bootwright cluster info --context <context>` lists the clusters the context selects and their kinds |
| The name is an external CephCluster | `cluster.not-applicable`, as above | as above |
| No selected CephClient has the client name | `access.target`, naming the context and the client | `bootwright cluster info --context <context> --name <cluster>` lists the CephClients of the cluster |
| The CephClient's `spec.clusterRef` names another cluster | `access.target`, naming the client, the cluster it belongs to and the named cluster | as above |
| The context's custody holds no keyring for the client | `access.unavailable`, naming the client and the cluster | `bootwright apply --context <context> --stage clusters` |
| The custodied entry is not exactly one credential of `client.<client>` | `secret.store.corrupt`, naming the client | read it natively with the administrator command `cluster info --context <context> --name <cluster>` prints, followed by `auth get client.<client>` |

The target, its applicability and the client's cluster are settled from the
compiled graph before any custody read, so a refusal of the first seven kinds
reads no credential bytes. A store this build cannot open refuses with its own
[`secret.store.*` diagnostic](secrets.md#local-keyring). In default text
mode, successful standard output is exactly the native keyring form
`[client.<client>]`, LF, a tab, `key = <key>` and one final LF, as
`ceph auth get-or-create` prints it without its caps lines, and nothing else.
Standard error is empty, or, for a copy custody holds unproved, holds exactly
one `access.unproved` warning naming the client and the cluster and saying its
access was not proved; on any failure, standard output is empty and standard
error holds exactly one diagnostic. Explicit JSON or YAML output wraps the same
bytes in the [structured export envelope](cli/output.md#streams-and-exit-status)
with media type `text/plain`, places any unproved-access warning in envelope
diagnostics, and leaves standard error empty. The entry exists from the apply
that creates the client
([produced material custody](state-reconciliation.md#produced-material-custody))
until the destroy that completes the context's removal withdraws it, and
`context delete --purge --allow-orphans` removes it with the keyring. A destroy
that withdraws it while the effect it opens stays names the withdrawal, warns
and consumes `data-loss`
([custody follows its effect](state-reconciliation.md#custody-follows-its-effect)).

### Host-key trust

By default, `machine trust` records in the
[context trust store](contexts.md#storage-locking-and-publication) the host key
each selected Machine that uses context trust presents: one reached over SSH
that declares no `access.ssh.knownHostsRef` and that Bootwright did not install.
It observes each such endpoint exactly once, offering no credential; a
[delegated session](api/session-access-policy.md#delegated-execution) records no
trust, so this is how a context administrator enrolls a key for it. It reports one action for every selected Machine: `add` for a key the context
does not trust yet, `reuse` for the key it already trusts at that endpoint,
`replace` for a supersede, and `skip`, with its reason, for every other
Machine, which it never contacts. An `add` or `replace` whose endpoint is held
by a record of a Machine the context no longer declares, or of a declared
Machine that no longer uses context trust (reached locally, installed by
Bootwright, declaring no SSH access or declaring a `knownHostsRef`), removes
that record in the same write, reported after the selected Machines as a
`remove` row naming the Machine, the endpoint, the key removed, why nothing
reads the record any more and which Machine now uses the address; it counts as
pending, but not as a Machine checked. The confirmed (or `--yes`) write records
it in every lifecycle state, with no input edit (D117). One endpoint that cannot be
read fails the whole enrollment, which records nothing.

A changed key fails `trust.identity` naming both fingerprints. An unchanged key
observed at another endpoint fails `trust.identity` naming the endpoint the
context trusts it at, since the store trusts a key at one address. Either is
superseded only by `--replace` naming that Machine. A plan that would still pin
one endpoint to two keys, because a Machine that still uses this context's
trust holds it with another, fails `trust.identity` before it is shown, in a
dry run too, naming both Machines, the endpoint and the re-trust of the other
Machine with `--replace`, after its new fingerprint is verified out of band.

A stored trust file that already pins one endpoint to two keys, which only a
hand edit produces, is refused by every reader, an SSH session included, with
`trust.identity` naming both Machines, the endpoint and the repair: `machine
trust` with `--name` naming each of the two Machines that still uses
context trust, or plain `machine trust` when neither does. That repair never
names `--replace`: a named Machine whose observed key differs from its record
refuses it as a changed key, writing nothing, until its new fingerprint is
verified out of band and named in `--replace`. Only
`machine trust` reads such a file: at each endpoint pinned to two keys, its
plan removes the record of every Machine the context no longer declares or
that no longer uses context trust, as a `remove` row naming why and that the
store pinned the endpoint to divergent keys, and the plan must leave every
endpoint pinned to one key or it refuses as above and writes nothing.

With pending writes and no `--yes`, the plan is written to standard output
before the one [ordinary confirmation](#ordinary-confirmation): every Machine's
action, key and fingerprint, what a replacement supersedes, the earlier
fingerprint and, when it moved, the earlier endpoint, and every record a
`remove` row drops. The plan is the same observation the command records.
After recording, the result repeats only its headline; a declined,
non-interactive or canceled confirmation records nothing. A plan that cannot
be written to standard output asks nothing and records nothing, and fails
`trust.identity` naming the context and the repeat of `machine trust` with
`--context`.
Under `--yes` or `--dry-run`, and in either structured format, which
[requires one of them](cli/commands.md#flag-relationships-and-safeguards),
nothing precedes the result, which carries every Machine's row once.

A fingerprint the operator names, with `--expect <machine>=SHA256:<fingerprint>`
or a `--replace` member of that form, after verifying it out of band, must equal
the observed key's, or the enrollment fails `trust.identity` naming both
fingerprints and records nothing, interactive or not; an expectation for a
Machine the enrollment does not observe through context trust refuses before
any observation. Under `--yes`, and so in either structured format, no person
compares the plan, so an `add` or `replace` whose fingerprint is not named fails
`trust.identity` naming those Machines, records nothing, and names the dry run
that lists the fingerprints and the `--expect` that records them (D183, Q97).

[Enrollment into a host-key Secret](#enrollment-into-a-host-key-secret)
serves Machines that declare a pin.

### Machine power operations

`machine start`, `machine stop` and `machine restart` converge one exact
Machine to a power state, `machine media eject` converges its virtual-media
device to presenting nothing, and `machine bmc restart` restarts its BMC. They
are bounded operations, not desired state: they
register no lifecycle operation and change no ownership, continuation or
plan, so a machine an operator stopped is still a machine this context owns
and will reconcile. [An eject](#machine-media-eject) otherwise follows a stop.

`--name` is a comma-separated list under the
[list rules](#parsing-and-input-conventions). One member after normalization
is the single-Machine operation described below, unchanged. Two or more
members run that same operation for every Machine concurrently as one batch,
under the rules that follow; the sections below state the single-Machine
operation. Canonical order is
ascending bytewise Machine name, and it orders refusals, progress positions,
the confirmation's object list, the result rows, the logs and the diagnostics.

Every member is resolved first, before anything is confirmed, lent or run.
Unknown or excluded members fail `access.target` in one diagnostic naming each
of them, and any other refusal of resolution is reported for the first
refusing Machine in canonical order; no Machine then runs. Stopping and
restarting ask the ordinary confirmation once for the whole batch, after every
resolution and pin read, naming every Machine in canonical order, and a
declined or unanswerable one refuses `machine.power` and runs nothing; the
command that repeats it with `--yes` names the whole list.

Each run keeps its own bounded runtime under the context's shared lock, its
own [retained output](cli/output.md#bounded-run-output), its own pin check and
its own request naming that one Machine. The runs execute concurrently, at most
as the lifecycle engine's [bound on running blocks](state-reconciliation.md#stages-and-the-pause-boundary)
allows, started in canonical order, inside one invocation scope so that the
runs of one batch are each other's live siblings
([security](security.md#process-boundary)); a run past the bound waits for a
slot. One Machine's failure never cancels another run, and an interrupt or
cancellation of the invocation cancels all of them. Each run is one progress
step at its canonical position of the batch total. The batch reports no single
log location: each Machine's result row names its own.

Every Machine whose run started has a result row, settled or not; a run still
waiting for a slot when an interrupt cancels the invocation never started and
has none. The invocation exits `0` only when every Machine settled; otherwise it
exits `1` with the diagnostics of every Machine that failed, a run that ended on
its own deadline included, each naming its `Machine/<name>`, and still presents
the rows. An interrupt exits `130`, as
[streams and exit status](cli/output.md#streams-and-exit-status) requires, and
presents the rows of the runs that started
(`TestCancelingABatchStopsEveryRun`).

#### Single-Machine power operation

Resolution follows explicit access: an unknown or excluded name fails
`access.target`, and a Machine this executable cannot reach a management
controller for fails `access.unavailable`, both with exit `1`, empty standard
output and no effect. Power uses the same lifecycle progress rule restricted
to proved realization steps of Machine bindings that declare a deletion face.
A Machine its substrate creates is reachable through that arm's management
controller while the provider's Machine block stands, from when the block
completed under the current apply, whatever the installation reached, until a
removal proves it gone. A stop of one the
current destroy [removed](substrates.md#identity-and-power-operations) exits
`0`, `off` and unchanged; a start or restart refuses `access.unavailable`
naming the removal. If the destroy has completed, the remedy names apply.
While the destroy is unfinished, the remedy names the destroy first. An
unfinished apply names the apply that can continue it. For an unfinished
explicit preparation, status names its recorded command. A Machine that authors
its own management controller is reachable while it answers. A power command
still refuses the controller
Machine and the controller host's identity, as below.

Stopping and restarting ask the
[ordinary confirmation](#ordinary-confirmation), whose prompt names the
Machine and its context; a declined or unanswerable one refuses
`machine.power` naming the command that repeats it with `--yes`. The
management controller's identity check against the pin follows the prompt and
still refuses before any power request.

Every power request crosses [the Machine's management controller](substrates.md#identity-and-power-operations)
over the one adapter boundary, under the context's shared lock, so a power
operation and a lifecycle mutation never run against the same host at once.
A request is not evidence: the result reports the state the management
controller proved once the operation settled, together with the state before it and whether
anything changed. A state that never arrived within the bounded window is
`power.unproved` with exit `1`. Its remedy names the exact
commands: a management controller that proved no usable state is read again with
`bootwright machine list --context <context> --power-status` once it answers,
and the same request repeated if the Machine is not in the state it asked for;
a Machine that did not reach that state repeats the same request, and a
graceful stop or restart also names it with `--force` for a guest that does not
answer (`TestPowerEvidenceRemediesNameTheExactCommand`). What the adapter printed is
[retained and named for the run](cli/output.md#bounded-run-output). Stopping
asks the operating system to shut down and polls it to off; `--force` cuts the
power instead, and is a separate request rather than a fallback. Restarting
proves the stop before it starts, so an interrupted restart is never reported
as settled.

A physical Machine whose [pin](substrates.md#physical-machine-realization) the
apply behind the current operation recorded is held to it: a management controller
reporting another identity refuses `power.identity-changed` with exit `1` before any power request. The
adapter names that refusal to its runner before it fails, so the diagnostic's
object is the Machine, its message names the management controller endpoint and
that it answers as another system. Its remedy names the command the recorded
operation admits. When the context stands applied, the operator can correct the
Machine's BMC address or provider, or destroy and apply the context to prove its
identity again. The diagnostic points at the retained output for the Machine
and both reported identities. Each identity is printed with every character
its [evidence](substrates.md#physical-machine-realization) refuses as not
printable removed, then cut to its 128-character bound. A
record of that Machine that cannot be read refuses with its
[stop](cli/stops.md#operation-record-stops), and a pin with
`baremetal.identity-unproved`, before any confirmation or run.

A power command never acts on the host that runs Bootwright. One naming the
environment's controller Machine refuses `machine.power` before any request, and
so does one whose management controller reports a system UUID or MAC address
that is the controller host's own, read locally; `--force` and `--yes` lift
neither, nor the `controller.conflict` of
[another context's hold](substrates.md#identity-and-power-operations). A
command on a physical Machine also refuses when this host cannot
read its own DMI product UUID and MAC addresses, since nothing then shows the
request misses it. A physical Machine with no recorded pin is proved by the
[target proof](substrates.md#physical-machine-realization), a complete
inventory that reports exactly its declared MAC set, before a power request, and
refuses when it declares none, so no request is compared with nothing.

[`machine list --power-status`](#resource-inspection-and-explicit-access)
reads the same management controllers over the same boundary and under the same
lock, and follows the same reachability rules, but drives nothing: it asks each
management controller what state it is in and reports the answer. Because it
observes rather than converges, an unreachable management controller leaves its
own Machine `unknown` instead of refusing, and a Machine no management
controller resolves for is omitted from the reading instead of failing `access.unavailable`.

### Machine media status

`machine media status` reads the same virtual-media device that
[`machine media eject`](#machine-media-eject) targets. It requires `--name`
and resolves each exact Machine before contacting any controller. It follows
the live observation path of `machine list --power-status` and reports one
row per named Machine in ascending bytewise name order. A device that
presents an image reports `present` and an empty device reports `none`.
A Machine with no resolved controller or whose probe gives no usable answer
reports `unknown`.
A reported `unknown` is a successful observation result. Image identities and
addresses stay private. The command asks for no confirmation and changes no
machine or lifecycle state.

### Machine media eject

`machine media eject` releases whatever image the virtual-media device that
Bootwright inserts through presents, whichever operation, context or operator
attached it, except where the arm requires ownership as stated below, so an insert that refused a device presenting other media can run
again; another device of the same management controller is neither read nor
ejected. It reads what the device
presents, ejects it through the arm's `media_eject`
[entry point](substrates.md#adapter-boundary), and reads it back; a read-back
showing no media settles the run, and the result reports `media`
`none`, what the device presented before, `present`, `none` or `unknown`, and
the power state, which the eject leaves as it was. It never reports which image
was presented, because an image address can carry a credential. A device
already empty settles unchanged. It takes the ordinary confirmation of a stop,
naming the media eject, and no `--force`. A Machine whose realization the
current destroy removed reports `none` and unchanged, as a stop reports it
`off`. On the KubeVirt arm the eject removes the `media` volume from the
VirtualMachine and deletes this context's upload DataVolume, which is this Machine's only through
its owner reference to the pinned VirtualMachine
([KubeVirt realization](substrates.md#kubevirt-machine-realization)); it
refuses a DataVolume of that name without it, touching nothing. Its read back is
of the VirtualMachine, so a running instance still presents the image until it
next stops, while `none` is already reported.

## Managed Machine enrollment

`machine enroll --name <machine>` prepares the account declared by the
[Machine's bootstrap record](api/machines.md#managed-lifecycle-enrollment).
It registers the same hardware claim and enrollment blocks as apply and
keeps their receipts in the current apply lineage. Repeat an interrupted
explicit enrollment with the same target. A later apply starts dependent
work under the verified account; under an edited input it is judged by the
[change admission](state-reconciliation.md#change-after-apply), which refuses
`prepare.refused` only when an enrolled block would change, and plans the
rest as a first apply. `--dry-run` previews without obtaining
bootstrap credentials or connecting to the Machine. `--ssh-id-file` supplies
one key for this Machine's operator-identity bootstrap. Password prompts
name the Machine, remote account and purpose. They require an interactive
text terminal and either a root login or the
[sudo I/O-log proof](secrets.md#sudo-io-log-proof) of the controller's sudo
policy. An elevated enrollment whose sudo policy that proof does not admit
prompts for no password and still proceeds when its bootstrap uses the
[bootstrap record's](api/machines.md#managed-lifecycle-enrollment) declared
credentials or a key.

## Enrollment into a host-key Secret

With `--referenced-secret`, `machine trust` takes exactly one `--name` of
a provided Machine reached over SSH. Its `access.ssh.knownHostsRef` names a
declared opaque contextStore Secret, and the `knownHostsRef` of a dedicated
lifecycle login, when declared, names that same Secret. The Secret must belong
exclusively to this Machine's SSH endpoint and may also serve that Machine's
provided Ceph tiebreaker role. Enrollment refuses these conditions, the first
four before contacting the endpoint:

| Condition | Diagnostic, exit `1` unless stated | Next action |
| --- | --- | --- |
| `--name` selects other than one Machine, or `--expect` or `--replace` names another Machine | `cli.usage`, exit `2` | select one Machine and name it in `--expect` |
| The Machine is no provided Machine reached over SSH | `trust.identity` | select a provided Machine with SSH access |
| `knownHostsRef` is missing, or differs from the lifecycle login's | `trust.identity` | set both to one Secret |
| Another object references the Secret | `trust.identity`, naming the object and path | give the Machine its own `knownHostsRef` |
| `--expect` and the key of `--host-public-key-file` disagree | `trust.identity` | verify both out of band |
| The observed key is not the expected one | `trust.identity`, recording nothing | verify the fingerprint independently |
| The Secret holds another key, an old endpoint or invalid material, and `--replace` is absent | `trust.identity` | verify the key, then repeat with `--replace <machine>` |
| An unattended addition or replacement has neither `--expect` nor `--host-public-key-file` | `trust.identity` | repeat with one |
| The Secret's version changed before confirmation or at publication | `secret.store.conflict`, writing nothing | review the current version and repeat the command |
| A live effect holds the Secret before confirmation or at publication | `secret.held`, writing nothing | run `bootwright destroy --context <context>` to release the binding, then repeat the command |

`TestReferencedEnrollmentRejectsMissingOrAmbiguousSelections`,
`TestReferencedEnrollmentRefusesAnOpaqueSecretUsedByAnotherConsumer`,
`TestReferencedEnrollmentWritesOneCanonicalHostPin` and
`TestHostPinPublicationRechecksCurrentVersionAndEffectHolds` hold the table.

Bootwright observes that address and port without offering a login credential
or issuing a remote command. An operator compares the displayed fingerprint
with a trusted source before confirming. Unattended additions and replacements
require either an independently verified `--expect` fingerprint or an ordinary
server host public key in `--host-public-key-file`, which selects a permitted
host-key algorithm for the observation. When both are supplied they must
agree. The observed key must equal the file's key and match any `--expect`
fingerprint; a mismatch fails `trust.identity` and records nothing. The file follows
the [public-key acquisition rules](secrets.md#acquisition-and-commands).
The client pins the verified key for subsequent authenticated connections.

Bootwright renders the canonical endpoint entry and publishes it through
[Secret custody](secrets.md#acquisition-and-commands). An equal valid key for
the same endpoint reuses the observed custody snapshot. Replacing a different
key, an old endpoint or invalid material requires `--replace` and the same
verification as initial enrollment. A write checks the context revision,
current version and live effect holds before confirmation and at publication.
The report names the destination Secret and, on publication or reuse, the
version. A dry run writes nothing. The operation's existing bindings and
effect-owned copies keep their original versions.

```sh
bootwright machine trust --context demo --name relay --referenced-secret \
  --host-public-key-file ./relay-ssh_host_ed25519_key.pub --yes
```
