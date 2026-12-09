# CLI Output

Read with [CLI behavior](../cli.md) and the [command catalog](commands.md).

## Streams and exit status

Every invocation has one primary mode. Diagnostics never masquerade as primary
output.

| Condition | Standard output | Standard error | Exit status |
| --- | --- | --- | --- |
| Human success | result or help, LF-terminated | ordered warnings, and the prompt of an interactive confirmation or input | `0` |
| `diff --exit-code` that found a difference, or (`5`) only objects it could not read ([exit status](../cli.md#observation-and-exit-status)) | the comparison, as without the flag | only its outdated-client warnings | `3` or `5` |
| Human operational or validation failure | empty, except a complete negative secret check, controller readiness report, a `diff` comparison followed by a `runtime.tool` failure, or already presented setup plan/progress or lifecycle state | ordered diagnostics, each LF-terminated | `1`, or `4` for an `apply`, `destroy` or `diff` [refused before it started](../cli.md#lifecycle-exit-status) |
| Human usage failure | empty | usage diagnostic and concise help, LF-terminated | `2` |
| JSON or YAML success or failure | exactly one document in the selected format followed by one LF | empty | the document's required `exitCode` |
| Effective-state text | exact canonical effective YAML with its required final LF | empty | `0` |
| Human effectful outcome | ordered plan, progress, status and result | ordered warnings and diagnostics, and the prompt of an interactive confirmation or input | `0`, `1`, `4` or `130` |
| Explicit sensitive result in default text mode | exact requested bytes, with no added LF | diagnostics only on failure | `0` or `1` |
| Completion script in default text mode | exact script with its required final LF | empty | `0` |
| Access handoff | one bounded, escaped descriptor followed by one LF | ordered diagnostics only | `0` or `1` |
| [`logs`](#reading-and-following-logs) in text mode | event or output lines, each escaped and LF-terminated; a `--follow` writes them as they are written | ordered warnings, and diagnostics on failure | `0`, `1`, `2` or `130` |
| [SSH session](../cli.md#machine-ssh-sessions) | the remote process's own bytes | Bootwright diagnostics and the host-key confirmation before the connection, then the remote process's own bytes | the SSH client's exit status, even after an interrupt, or the [pre-session status](../cli.md#machine-ssh-sessions) |
| [Several SSH sessions](../cli.md#several-machines) | each session's standard output as whole lines prefixed `<machine>: ` | Bootwright diagnostics and the host-key confirmations before any connection, then each session's standard error as whole lines prefixed the same way, then one `access.exit` warning for each nonzero status | the highest status any session returned, `130` when an interrupt kept a session from starting, or the [pre-session status](../cli.md#machine-ssh-sessions) |
| [Machine file copy](../cli/machine-copy.md) | per-Machine outcomes, including an executed partial result; one document in structured mode | ordered human diagnostics; empty in structured mode | `0`, `1`, `2` or `130` |
| Interrupt-driven cancellation | as required by the selected structured mode | as required by that mode | `130` |

An operating-system interrupt reports `runtime.interrupted` and exits `130` for
a Bootwright-owned operation. Once an SSH session opened, the session owns its
streams and its status, so an interrupt adds nothing and the client's status
stands. An `apply` or `destroy` interrupted after it
registered its operation first writes that operation's
[result](#lifecycle-and-status-results) and receipt on standard output, and its
`runtime.interrupted` diagnostic names as `Next:` the command that continues
it; the diagnostics the cancellation made its blocks report are not repeated.
Another canceled context or expired deadline reports `runtime.canceled` or
`runtime.deadline` and exits `1`.

A write or flush failure on standard output exits `1` with best-effort cleanup
and never recursively emits a second representation or fallback on standard
error. If any sensitive bytes were written, it emits no diagnostic that could
be mistaken for part of that value. Human text, JSON, YAML, help, and completion
are UTF-8 with LF line endings;
default explicit sensitive results remain exact byte streams. Presentation may
adapt human output to explicitly selected flags and injected terminal
capabilities. JSON and YAML never contain streamed progress, color or cursor control.
Sudo may prompt directly on the controlling terminal when standard input is a
terminal, as [local privilege](../cli.md#local-privilege-and-user-identity)
defines; its authentication never enters the structured output streams.
Live SSH sessions require text output. A complete session invocation with a
structured output selector refuses with `cli.usage` before service dispatch,
privilege or session effects.
Structured secret input from a terminal also refuses with `cli.usage` before
privilege or any hidden read; provide it through a pipe or a file.
Default raw exports remain byte-exact. Explicit structured credential and
completion exports use `result.export` with `mediaType`, `encoding` (`utf-8`
or `base64`) and `content`, preserving every original byte when decoded.
Exported content is base64-encoded, in JSON and YAML alike, when it is not
valid UTF-8 or contains a C0 control other than tab, line feed or carriage
return, DEL, or a C1 control (U+0080-U+009F); every YAML string value is
double-quoted, and so is every mapping key that is not a letter followed by
letters, digits, `_`, `.`, `-` or `/`, or that a YAML 1.1 reader would read as
a boolean or null. A YAML string keeps every character the JSON string holds.

The `machine cp` result holds `context`, `source` (the explicit operand spelling)
and `machines`, an array ordered by Machine name. Each row holds `machine`,
`destination` (the resolved destination object), `status`, `files` and `bytes`.
All fields are required. Statuses and count semantics follow
[Machine file copies](../cli/machine-copy.md).

## Human output

Lifecycle previews explicitly state that no changes have been made; the plan
presented by a mutation before confirmation carries no such statement.

The shared renderer presents status meaning, resource identity, grouped facts,
and the next safe action. Successful headlines use `✓`, pending or unchanged
headlines use `○`, and failed or unknown headlines use `!`; `--ascii` selects
ASCII equivalents. An operation that paused and also failed, as a destroy that
pauses for its Machines to stop does, reads `○ <Verb> paused until the operator
acts on the error below`; only a pause the operator selected reads as success.
A failed or unknown result with unfinished steps names the first unfinished
step in plan order, its position and the total. A line below the headline
counts the recorded states.
Each lifecycle ending's exit status is in
[one table](../cli.md#lifecycle-exit-status). Diagnostics use explicit `error` or `warning` severity with the safe subject
and its detail group. Progress retains explicit state words such as `[RUNNING]`, `[DONE]`,
`[SKIPPED]`, `[FAIL]`, `[CANCELED]` and `[UNKNOWN]`.

Identity is bright white; field labels, table headers and explanatory notes
grey; values ordinary text; commands to run next bold; active work and stage
headings blue, verified completion green, attention or pending evidence amber,
and failure red. A plan step's authorization class is amber. Meaning remains
explicit in text when color is absent. Warnings
never change exit status. A resource's name remains identity text even when its
spelling is a status word. Commands provide explicit identity and state-column
metadata; the renderer never infers semantics from a header or a value.

### Shared human layout

Every command composes the same semantic blocks. Commands supply raw facts;
one renderer owns escaping, styling, spacing, wrapping and column widths.
Headlines, section headings and tables begin at two spaces; ordinary fields
begin at four spaces. Resource info uses a resource heading followed by
group headings at four spaces and details at six spaces;
[cluster info](#cluster-discovery) emphasizes access details. One blank line
separates top-level groups. Fields align values within their group. Tables use
three spaces between columns and switch to stacked resource records when the
available width cannot hold them; every identity, state and detail is retained,
and a stacked record keeps each state column's semantic color. A headerless
table whose leading columns fit half the width wraps its last column beneath
that column's start.
Plans group numbered changes by stage in frozen order and indent the effects
beneath the change that causes them.

Widths measure terminal cells after display escaping, accounting for combining
characters, wide glyphs and renderer-generated ANSI sequences. Untrusted values
are escaped exactly once before layout. Tables and long fields wrap without
losing facts. Paths, identifiers and commands are never split and may exceed the
width. An explicit width is capped by an injected terminal width; the
renderer leaves the final terminal cell unused to avoid an accidental wrap.
With no width or terminal capability, the default is 96 columns. No line ends
in padding. The composition root supplies terminal, no-color and dumb-terminal
facts; `internal/cli` performs no environment or descriptor discovery.
Standard output and standard error use their own injected terminal capabilities.
SSH streams retain their original descriptors without presentation wrappers.

Human output uses amber for pending work and warnings, and red for errors.
Resource lists emphasize each white identity and semantic states; descriptive
columns are ordinary text. Resource info groups only facts the existing service result
provides: machine Placement, Access and Evidence; secret Identity and Custody;
cluster Topology, Access, Evidence and Custody where meaningful. No view invents
roles, counts, usage, fingerprints, timestamps or readiness. Compact detail
keeps essential identity, state, access and remedies; full detail adds available
verbose evidence and access templates. Structured modes retain the complete DTO
regardless of detail, color, width or ASCII selection.

The [lifecycle receipt](../cli.md#lifecycle-receipt), including
[its stop line](../cli.md#the-receipts-stop), is unstyled and unwrapped. Name-only
text and default raw exports retain their defined bytes. Styling and wrapping
apply only to product presentation, never to exported content.

### Long-running progress

Progress reports events the application actually observed. The presentation
model copies the frozen plan and observes events; it never admits work,
schedules a block or changes domain state. Static previews show pending work
without an unknown percentage, fake pace, ETA or elapsed-time extrapolation.
During execution, the lifecycle meter has ten squares and counts durable done
blocks against **all** frozen blocks, including pending and deferred blocks.
A continued operation seeds its durable states from the frozen preview. ASCII
mode uses `#` and `-` for filled and empty squares. Full detail shows available
dependency waits; active rows show the actual stage, target and sub-step.

Managed OS installation reports its selected security checks, subscription
registration and package updates after network convergence, followed by final
evidence collection. The update step names its possible restart and result
verification. A step starts before its work and settles only after its own
failure checks; completion evidence remains the authority for block success.

RAM disk discovery streams fixed presentation phases from its controller-local
procedure while each native call runs. Phases distinguish the BMC drive
inventory, private media work, delivery, management-controller boot, waiting
for the RAM boot to answer, reading its authenticated inventory and cleanup. Reused work is skipped rather than reported as newly performed.
These updates contain no request values or private transport material and
never prove discovery success. When a long block description would hide its
active sub-step on a narrow terminal, the row prioritizes that phase and its
Machine identity; the full description remains in the plan and result.

An authorized step that can exceed the heartbeat interval opens a running row
before it starts. Effects appear under `Progress`, after the private `Logs`
location and its `Follow` command when one exists. Read-only proofs appear under `Checks`; a machine
power reading and a media checksum check retain no log. Plain local machine
and media listings report no progress. Setup and controller readiness retain
the headings their results define. `catalog media add` reports acquisition (or the
re-verification an interrupted add needs) and publication as two steps;
`catalog media list --checksums` reports one check per image and closes it with a
verified match, the computed mismatching digest, or the read failure. An
acquisition names its actual source and reports the bytes written when it
settles. `machine list --power-status` reports one read check per host through
which its selected management controllers are reached, with that role's
groups as its sub-steps; it settles with the proved number of machines read or a failure.

One row belongs to each running step; sub-steps update that row and never settle
as independent work. A known sub-step count may show the percentage actually
proved, and an unknown count shows none. A running sub-step that reports bytes
proved out of bytes to prove (the
[adapter result protocol](../architecture.md#the-adapter-result-protocol)'s
`group` `progress`) shows its percentage, both byte counts, the rate observed
on the presenter's own clock since it first saw the group, and
`about <time> left at the observed rate`; the rate and the time appear only
after ten seconds of observation and once bytes have moved, so an adapter's
claim of speed is never shown. The measure replaces the heartbeat note
while it is current. The log record of such a group carries the same text as its
detail at most once a minute per group and at each five percent step. A
preview, a settled sub-step and a sub-step without a byte count show none of
it. Every step settles with its observed
outcome and a duration only when at least one second elapsed. A running step
silent for ten seconds gets a heartbeat with its elapsed time and the time
since its last step or sub-step update. After five minutes without an update,
the heartbeat reads `no update for <duration>`.
Concurrent steps retain separate rows. Checks and work never masquerade as one
another, and only durable done events advance the lifecycle meter.

`--progress auto` updates in place on a capable terminal and appends through a
pipe. `always` requests cursor updates explicitly. `never` suppresses progress
while retaining results and log locations. A dumb terminal uses the static
form. JSON and YAML emit no progress. In human output a progress section has
no leading blank line when it is the first output. Exactly one blank line
separates it from an adjacent section that produces output.

On a terminal, a lifecycle effect reveals the frozen plan rows from the first
position through the largest position observed. Each row shows its recorded
state or the latest event for that step. Updates and retries keep the same
position. Other numbered progress sections keep each observed row at its
position. An unnumbered row follows event order. When a non-lifecycle section
has a known total of multiple steps, its meter counts steps or checks that have
reported an outcome.

The terminal renderer reserves the bottom row for the meter when it has a
total. It measures both dimensions and leaves the final column unused. When
steps exceed the available height, it gives active steps and failures priority
and keeps displayed rows in position order. If space permits it also shows the
number of folded rows. A terminal that cannot report its height uses a
single live line. Each refresh updates only changed rows while the geometry
stays fixed, and a refresh may shorten a label or detail to fit.

The renderer owns only the area below the transcript cursor and releases that
area for a prompt, log notice, heading change or result. Closing a terminal
section records its revealed rows in position order before proceeding. An
appended stream writes starts and heartbeats as they arrive. If a step settles
while an earlier-numbered step of the same total is still running, it waits to
write the outcome until the earlier step settles or the section closes.

While a live area is drawn, keyboard echo is off on its terminal. A prompt or
the end of the section restores echo. A process in the terminal's background
leaves echo alone, and an elevated relaunch restores the echo it found when
the child exits.

Apply and destroy read their [enrollment passwords](../api/machines.md#managed-lifecycle-enrollment)
directly after the plan and its confirmation, before any check. Destroy asks
for the removal steps it has not finished, never for a step already done or a
Machine it abandons; a password it cannot read then is asked for
again by the step that needs it, which refuses on its own, so a keep-going
removal still completes the cleanup that does not depend on it. Their prompts
form one `First access` group on
standard error: the heading, a grey note that typing stays hidden and that the
passwords are kept in memory for the invocation, then one prompt per password
at four spaces with any hint in grey. Every password is read before the first
check runs, so nothing waits on the operator once checks start. The
[power entry](../state-reconciliation.md#power-before-a-new-apply-or-destroy)
readings and each start check that names itself report one row under
`Checks`, so the wait for a host is visible. Every interactive prompt, a
hidden input or a confirmation, follows
its terminal: when standard error is not a terminal, the prompt is written to
the terminal its input is read from, so a redirected error stream never hides
it. If another flow prompts while showing progress, the presenter yields the
terminal and releases its echo hold. Other work can still report progress, and
the presenter draws the updated rows after the prompt ends.

Progress failures never change an effect, outcome or receipt. Cancellation
stops reporting.

#### First interrupt

On the first interrupt of a text apply or destroy, a notice
counts the observed running steps when available and explains what a second
interrupt does.
Timers and terminal
capabilities are injected, so tests exercise heartbeats, resize and cancellation
without ambient terminal or clock dependencies.

### Context identity

Context identity is presented by the commands that own it. `context init`,
`context update`, `context use`, `context current`, `context list`, and
`context delete` present the selected context's name, and its mode where
[their results](../contexts.md#command-results-and-confirmation) show one.
`status` reports on one context, so it opens with that context and its
`verdict` as its headline: `✓ Context <name>` when it is `ok`,
`○ Context <name>: <Verb> <state>` when it is `warn` (`paused`, or
`running at read time` while a process holds the context), and
`! Context <name>: <Verb> <state>` when it is `fail` (`failed`, `unknown`,
or `interrupted at read time` for a `running` record no process holds), or
`: its records contradict` or `: damaged` over an operation that is
otherwise sound; then its `Mode` and `Active mutation`, followed by a
`Held by` line for each verified exclusive holder.
Every other human result omits
the context block; the selected context is already addressable through
`context current`. JSON results keep their `context` field.

### Human diagnostics

Human diagnostics open with severity and a safe subject, followed by indented
context and the message. An object-bearing refusal uses its `Kind/name` as the
white subject and puts the diagnostic code beneath it; otherwise the code is
the subject. Source coordinates appear only when known. Optional field and
remedy lines are labelled `Field:` and `Next:`. For example:

```text
  error  Machine/node
    access.unavailable
    inputs.yaml:4:3
    The declared access is unavailable
    Field: $.spec.access
    Next: bootwright machine info --context lab --name node
```

Each raw value is deterministically escaped once before wrapping, so no
attacker-controlled terminal sequence or line break can create presentation
structure. A refusal names the object or block, observed or missing evidence,
safety reason and exact safe next action; it never invents a force command.
A product string names no decision, question, milestone or slice ID and no
vendor release or support status; a refusal of a feature Bootwright does not
realize says so and may name its backlog item.
`TestOperatorStringsNameNoDecisionOrQuestionID` and
`TestRefusalsNameNoVendorRelease` check the Go sources and the collection's
plugins.
A context-backed next action carries `--context <name>` for the context the
invocation resolved. The context-free commands (`install`, `catalog media`, `catalog artifact`, `version`, `catalog schema` and the
others [listed with the global flags](commands.md#global-flags)) take none and
refuse `--context`. No diagnostic carries confidential material.

## JSON output

Every command accepts inherited `--output json` or `-o json`. It returns one
compact object with the following envelope fields in this order. Live SSH
sessions refuse this representation before dispatch.

```json
{"schemaVersion":"v1alpha1","command":"context list","ok":true,"exitCode":0,"result":{"kind":"ContextList","contexts":[]},"diagnostics":[],"logs":[]}
```

| Field | Contract |
| --- | --- |
| `schemaVersion` | The envelope constructor uses the exact string `v1alpha1`. A new value changes the public output version. |
| `command` | Canonical resolved command path without the executable. |
| `ok` | `true` if and only if `exitCode` is `0`. |
| `exitCode` | Exact Bootwright process exit status: `0`, `1`, `2`, or `130`, `4` only for an `apply`, `destroy` or `diff` [refused before it started](../cli.md#lifecycle-exit-status), and `3` or `5` only for a `diff --exit-code` that found a difference or only objects it could not read, whose `result` is the comparison and whose `diagnostics` hold only its `controller.outdated-client` warnings. |
| `result` | Command-specific object with `kind` as its first member, or JSON `null` when no trustworthy result exists. |
| `diagnostics` | Ordered diagnostic objects; empty when none. |
| `logs` | Ordered safe paths relative to the [log root](../contexts/log-root.md) for private logs actually created; empty when none. |

The [result registry](#result-kinds-and-members) lists the fields of each kind.
[Structured result details](#structured-result-details) define nested members.

## Result kinds and members

`TestCommandResultFieldRegistryMatchesSpec` derives the required and optional
members of each kind from the CLI result types. The required column lists
members besides `kind`. Explicit `--help` yields `Help`. The
[CLI result types](../../internal/cli/json_results_test.go) and output goldens
pin nested shapes.

When a command declares flag constraints, `Help.constraints` includes each
pair as `flag`, `relation` (`conflicts` or `requires`), and `other`. Flag names
omit the leading dashes. `Help.examples` lists the same command invocations
as text help when the command has examples.

| Command | Result kind | Required members | Optional members |
| --- | --- | --- | --- |
| `apply`, `destroy`, `machine discover`, `machine enroll` | `LifecyclePlan` | `context`, `verb`, `steps`, `stages`, `waves`, `widest`, `bound`, `startable`, `deferred`, `continuation`, `finalizes`, `powerOff`, `powerOffAfterOnline`, `receipt` | `keepGoing`, `checks`, `clusters`, `machines`, `until`, `later`, `blocked`, `excluded`, `settled`, `addsTo`, `restores`, `releases`, `takesBack`, `powersOn`, `updates`, `scope`, `widens`, `anotherBuild`, `startsKeptOn`, `authorizationSteps`, `authorizations`, `remains`, `inputDigest`, `reviewDigest`, `plan` |
| `apply`, `destroy`, `machine enroll` | `LifecycleOperation` | `context`, `verb`, `steps`, `blocks`, `settled`, `recovered`, `nextCommand`, `receipt` | `keepGoing`, `remaining`, `unstartedBranches`, `retiringWithHosts`, `remainingSteps`, `scope`, `remains` |
| `catalog add-ons info` | `AddOnInfo` | `package` |  |
| `catalog add-ons list` | `AddOns` | `addOns` |  |
| `catalog artifact add`, `catalog artifact delete` | `ArtifactMutation` | `name`, `outcome`, `size`, `sha256` |  |
| `catalog artifact list`, `catalog artifact show` | `ArtifactList` | `artifacts` |  |
| `catalog artifact purge`, `catalog media purge` | `CatalogPurge` | `catalog`, `force`, `dryRun`, `entries` |  |
| `catalog media add`, `catalog media delete` | `MediaMutation` | `name`, `outcome`, `size` | `sha256` |
| `catalog media list` | `MediaList` | `media` |  |
| `catalog schema` | `APISchema` | `format`, `schema` |  |
| `cluster info` | `ClusterInfo` | `context`, `clusters`, `storage` |  |
| `cluster keyring`, `cluster kubeconfig`, `completion bash`, `completion fish`, `completion powershell`, `completion zsh`, `secret show` | `Export` | `export` |  |
| `cluster kubectl`, `cluster oc` | `ClusterHandoff` | `context`, `cluster`, `client`, `arguments`, `kubeconfigCommand`, `instructions` |  |
| `cluster list` | `ClusterList` | `context`, `clusters` |  |
| `cluster sign-on resume`, `cluster sign-on suspend` | `SignOn` | `context`, `cluster`, `signOn` |  |
| `cluster update-admin-creds` | `AdminCredentials` | `context`, `cluster`, `logins` |  |
| `context current`, `context use` | `ContextSelection` | `context` |  |
| `context delete` | `ContextDeletion` | `name`, `outcome`, `currentCleared`, `orphansAbandoned`, `abandoned`, `releasedReservations` |  |
| `context init`, `context update` | `ContextAdmission` | `context`, `counts`, `filesCopied`, `inputChanged` | `checked` |
| `context list` | `ContextList` | `contexts` |  |
| `diff` | `DesiredDiff` | `context`, `selectedRevision`, `operation`, `input`, `plan`, `observed`, `blocks`, `objects`, `files`, `summary` | `adds`, `outdatedClients` |
| `diff` | `UpdatePolicy` | `context`, `selectedRevision`, `baselineRevision`, `verdict`, `rules`, `changes`, `reasons` |  |
| `explain` | `StopExplanation` | `stops` |  |
| `help` | `Help` | `command`, `usage`, `description`, `commands`, `flags` | `constraints`, `examples` |
| `history` | `LifecycleHistory` | `context`, `selectedRevision`, `coverage`, `operations`, `desiredSelections`, `invocations`, `invocationHorizon` | `currentOperation`, `contradictions`, `compacted` |
| `install` | `ControllerSetup` | `dryRun`, `outcome`, `platform`, `checks`, `actions`, `requirements`, `files`, `progress`, `next` | `context`, `machine`, `route`, `preview`, `receipt` |
| `install` | `ControllerSetupPlan` | `dryRun`, `outcome`, `platform`, `actions`, `requirements`, `files` |  |
| `install` | `InstallCheck` | `outcome`, `platform`, `checks`, `next` | `context`, `machine`, `tools` |
| `logs` | `LogsEvents` | `context`, `operation`, `verb`, `state`, `events` |  |
| `logs` | `LogsOutput` | `source`, `path`, `bytes`, `output` | `truncated` |
| `machine bmc restart`, `machine media eject`, `machine restart`, `machine start`, `machine stop` | `MachinePower` | `context`, `verb`, `machines` |  |
| `machine check` | `MachineCheck` | `context`, `machine`, `checks` |  |
| `machine cp` | `MachineCopy` | `context`, `source`, `machines` |  |
| `machine discover` | `MachineDiscovery` | `operation`, `inventories` | `next` |
| `machine disk-check` | `DiskCheck` | `status`, `expectedBytes`, `wwnMatches`, `exactMatches`, `disks` | `serialMatches` |
| `machine info` | `MachineInfo` | `context`, `machines`, `powerRead` |  |
| `machine inventory` | `DiskInventories` | `inventories` |  |
| `machine list` | `MachineList` | `context`, `machines`, `powerRead` |  |
| `machine media status` | `MachineMediaStatus` | `context`, `machines` |  |
| `machine trust` | `Trust` | `context`, `dryRun`, `pending`, `recorded`, `hosts` |  |
| `policy delete` | `PolicyDeletion` | `context`, `deleted` |  |
| `policy permissions` | `PolicyPermissions` | `context`, `grants` |  |
| `policy set` | `PolicySet` | `context`, `checked`, `grants` |  |
| `policy show` | `Policy` | `context`, `installed` | `policy` |
| `rebind-host` | `ControllerRebind` | `outcome`, `bindings`, `reservations` |  |
| `render acquisitions` | `Acquisitions` | `acquisitions` |  |
| `render effective` | `EffectiveState` | `counts`, `effectiveState` | `origins` |
| `render effective` | `RenderedArtifacts` | `outputDir`, `effectiveStatePath`, `objects` | `inputDir` |
| `sbom` | `BillOfMaterials` | `format`, `bom` |  |
| `secret check` | `SecretCheck` | `context`, `secrets` |  |
| `secret delete`, `secret generate`, `secret set` | `SecretMutation` | `context`, `changed`, `unchanged`, `changedNames`, `unchangedNames`, `parts` | `name` |
| `secret encryption init`, `secret encryption rotate` | `EncryptionMutation` | `context`, `implementation`, `activeKey`, `changed`, `retiredKeys`, `reencryptedVersions`, `reencryptedParts` |  |
| `secret encryption status` | `EncryptionStatus` | `initialized`, `implementation`, `activeKey`, `keys`, `items` |  |
| `secret info` | `SecretInfo` | `context`, `secrets` |  |
| `secret list` | `SecretList` | `context`, `secrets` |  |
| `status` | `ContextStatus` | `context`, `mutationActive`, `setupChecks`, `desired`, `clusters`, `storageClusters`, `shared`, `secrets`, `readiness`, `nextSteps`, `lifecycle`, `handoff`, `contradictions` | `verdict`, `holders`, `machines`, `owned`, `addonObjects`, `powerIntents`, `registration`, `damaged`, `capacity`, `outdatedClients`, `paths` |
| `uninstall` | `Uninstall` | `outcome`, `packages`, `paths`, `kept` | `actions` |
| `validate` | `Validation` | `counts`, `excludedContainerClusters`, `excludedStorageClusters`, `advisories` |  |
| `version` | `Version` | `version`, `commit`, `source`, `go`, `target`, `dependencyBundle`, `vulnerabilityCheck` |  |

## Structured result details

A `contexts` entry of `context list` whose context holds an operation that has
not completed also carries `unfinished`, with the operation's `id`, `verb` and
`state` and `build`, the registering build as `<version> (<commit>) sha256:<digest>`.
The version fallback is `devel (<commit>)` for a source stamp without a
version. The member is omitted when the context holds no such
operation. An entry whose current operation could not be read, because its
directory is lost, its evidence is unreadable or its lock is busy, carries
`operationsUnreadable: true`. If the registering build is known, `unfinished`
names it with state `unreadable` and the verb if known. An earlier stamp may
identify its source without a digest. The read never fails the listing. An entry whose context is
[damaged](../contexts.md#damaged-contexts) carries `damage`, with its `code`,
`entry` (relative to the state root), `message` and `exit`, and no
`unfinished`; the member is omitted for a context with no damage. The listing says nothing
of whether another build can continue the operation, which only that build's
the lifecycle preview reports in its `Build` field. Human output adds an "Unfinished
operations" table after the contexts, naming each such context, verb, state,
build (`unrecorded` when the record names none) and operation, and each
unreadable context with state `unreadable` and `unknown` elsewhere
(`TestCommandOutputMatchesItsGoldens`, `cli-context-list-unfinished`,
`TestContextListMarksAnUnreadableOperationAndListsTheRest`). A "Damaged
contexts" table follows, naming each damaged context, its entry and its exit
(`cli-context-list-damaged`, `cli-context-current-damaged`).

A step is one frozen block as a preview or result presents it, numbered by its
place in plan order. In an `apply` or `destroy` result, `steps` lists the
frozen blocks in plan order, each with `id`, `description`, `kind`, `object`,
`stage`, `impacts`, `state`, `selection`, `waitsOn`, `after` (the places of the
steps it waits for), `wave` (the earliest round it can start in, counted from
one) and `consumes` (the authorizations its consequence needs). Executed
steps carry the recorded block state. A raised stage adds `declaredStage`.
Preview fields `selection` and
`waitsOn` are empty in executed results, where `blocks[].waitsFor` shows
runtime waits. A removal step with a frozen phase carries `phase` as
`pre-stop`, `online` or `deferred-stop`. Its plan row says when that
work runs. A stop gate already names its action in the description.
A `destroy` step also carries the [inverse](../state-reconciliation.md#frozen-requests-and-contract-guards)
its block froze, each member only when it states something: `retains` (the
object of each effect the plan freezes retained, engine-written), `leavesWith`
(the IDs of the steps the step or any of its effects leaves with, sorted,
`TestThePreviewNamesTheStepANonRetiringStepsEffectLeavesWith`), `nothing` (the engine's line for
a step whose recorded answer is `no-action`) and `survivors` (each provided
host the destroy leaves in place that holds the step's effects, as
`{machine, removedBy}`, `removedBy` naming the step that removes them there
and absent when they are left;
[survivors](../state-reconciliation.md#retirement-need-and-host-coverage)).
The human plan lists them under
the step's impacts as `keeps <retained>`, `leaves with <step>, <step>`,
`nothing to take back: <reason>` and `on surviving <machine> (left)` or
`on surviving <machine> (removed by <step>)`
(`TestADestroyPlanStatesEachStepsInverse`), and a step
[settled by declaration](../state-reconciliation.md#removal-dispositions)
as `settled by declaration: runs no adapter, lends nothing`, which the human
`history` also prints under that step
(`TestTheHistoryNamesAStepSettledByDeclaration`).
A `destroy` preview, and a `destroy` result whose receipt is `done`, also
carry `remains`, omitted when empty: the
[Remains after this destroy](../state-reconciliation.md#remains-after-this-destroy)
as `[{machine, place, lines: [{object, location, why}]}]`, `machine` set for a
Machine's section and `place` (`controller`, `provider/<h>`, `external/<ref>`,
`service/<kind>/<name>`, or `cluster/<c>` when no Machine step owns the
cluster) otherwise, derived at read time and never stored. A staged destroy's
`scope` carries `objects`, beside an empty `floor`, when objects seed it, and names no residue; its kept effects are under `remains`. The human
output prints them as the `Remains after this destroy` section, one field per
Machine and place, each line `<object> (<why>)` with `on cluster <c>` after a
cluster object's name.
`blocks` lists
what an `apply` or `destroy` reached for those blocks: `id`, `description`,
`stage`, `state`, `outcome`, `attempts`, for an unproved block `unresolved`, and
for a block that is not `done` whose latest attempt recorded a cause `failure`,
`{code, reason, remedy}`, the first diagnostic that attempt reported, its remedy
omitted when it had none, and for a `pending` block `waitsFor`, the unfinished
blocks it runs after, an apply's dependencies or a removal's dependents, in
plan order, which the human row adds as `, waiting for <block>, ...`. Each
diagnostic a block's cause reports that names no
object names the block's own, so the causes of several failed blocks pair with
their rows.
With `destroy --keep-going`, `keepGoing` identifies the policy in the
preview and the registered result. A step awaiting original enrollment evidence shows `resolve` in the
preview's `selection` field. In a partial result and in status, that pending
block carries the original proof's `unresolved` reason and remedy. A preview step's optional
`previousFailure` uses the same shape as `failure` and comes from the
removal being retried. Its effect still needs to be attempted. An apply preview step a
[proof window](../state-reconciliation.md#proof-windows) holds carries
`proofRenewal`, `{before, times}`, omitted otherwise: the dependent it proves
for and how many times its listed effects may run again; the human step adds
the line `may run again up to <times> times, repeating the effects above, if
its proof expires before <before> uses it`. A
`destroy-admission` check with status `failed` says no cleanup would start.
In an executed result, `remaining` lists the IDs of unfinished blocks in
frozen order. Under `--keep-going`, `retiringWithHosts` names each done step
that leaves with its hosts while one of those hosts has no finished step that
removes or retires it. A failed or
unproved block establishes unfinished cleanup and carries no inventory claim
about physical presence. The human result shows `Remaining cleanup` before
the retry command and receipt. Incomplete cleanup exits `1`, including a
pause awaiting an operator action, and interruption exits `130`.

A default apply stopped by a proved target-confined failure lists the
independent pending roots under `unstartedBranches`, in frozen plan order.
Text output shows them under **Unstarted independent branches**.

For these results and `status`, `outcome` is the latest attempt or resolution
outcome: `unknown` while unfinished, or the block state when never attempted.
`stages` names the stages the plan holds; `until` is the `--until` add-on
instance, as `<cluster>.<package>`, when one was given. `clusters` or
`machines` is the canonical target selection. `waves`, `widest`, `bound`,
`startable`, `later`, `blocked` and `excluded` give the concurrency
and selection counts. `deferred` is the sum of the latter three categories;
`continuation` and `finalizes` say whether a preview continues an operation or
only completes its finalization; `addsTo` names the apply an
[additive apply](../state-reconciliation.md#additive-apply) adds to,
`restores` the staged destroy a [restoring apply](../state-reconciliation.md#restoring-apply)
restores, `releases` the taken-back steps it drops for good, `widens` the `operation` and `from` floor, or `fromObjects`, of the unfinished staged destroy a
`destroy` [widens](../state-reconciliation.md#staged-destroy), and `takesBack` lists, oldest first, the applies a `destroy` takes back when that
apply has predecessors, and `powersOn` the kept Machines an apply over a
lineage, fresh or continued, starts and stops again for its unfinished steps, each omitted otherwise. `updates` names the `step` and `secrets` of each
[update](../state-reconciliation.md#update-member) the apply places before it
decides. The human view lists these under `Updates first`. `powerOff`,
`powerOffAfterOnline` and `startsKeptOn` name the Machines of `Power off before running`,
`Bootwright starts and stops again` and `Bootwright starts and keeps on`; `anotherBuild` carries
`registeredBy` and the `steps` places this build runs; `authorizations`, present
when the plan consumes one, lists each required token bound to the digest of
its steps, as `data-loss=<digest>`. `reviewDigest` binds the presented plan to
the context incarnation, selected input, recorded progress, build and requested
scope. Text previews print its full 64 hexadecimal digits. Run the same
`apply` or `destroy` with `--expect-plan <digest>` in place of `--dry-run` to
check that review before admission. A reviewed preparation ends at the plan
it displayed. Previews that need to settle a credential update, recover
finalization, or run no plan omit the review digest. A reviewed invocation
refuses explicit credential rebind and provided-host ledger rollback, which
its dry run cannot show.
`inputDigest` is the digest of the
selected input bytes read by the dry run and appears in text as
`Selected input digest`. A continuation still uses its frozen plan.
`plan` is the digest of the plan shown,
whose first 12 hex characters close the human plan as `Plan digest` and are
the digest its [confirmation](../cli.md#ordinary-confirmation) names; `settled` says the result
performed no work and `recovered` names what it first completed; and `nextCommand` holds
the command shown in the `Next` row.

YAML mode encodes the same tagged CLI-owned envelope and result DTO, using
JSON field names and preserving integer values, array order, explicit nulls and
omissions. It writes exactly one document and one final LF, with no progress or
diagnostics on standard error. Color, width, detail and ASCII never alter
structured values. Empty diagnostics and logs remain arrays. Default raw
exports are unchanged; an explicitly selected structured export is sensitive
under the same disclosure authority as its raw command.

Among the [plan checks](#preflight), read-only controller listener observations
and host port requirements add these statuses: `listener-firewall` status is `open`, `closed` or `unknown`, and `remedy` is empty
for an open socket; `host-port` status is `realized` or `manual`, and `remedy` is
empty for a realized one ([host firewall requirements](../managed-os.md#host-firewall-requirements));
`public-origin` status is `classed public`, or `warning` with a remedy for
content verified by TLS alone, one row for each acquisition read from a
declared origin the [classifier](../security.md#acquisition-origins) keeps
public.
Text output lists each kind under its own heading. These observations
never change the frozen plan or register an operation. An apply preview
also reports one `plan.consumer-outlives-destroy` warning for each consumer and
effect a destroy of the context would refuse over
([quiescence before removal](../state-reconciliation.md#quiescence-before-removal)),
in `diagnostics` and on standard error before the plan; an unmet
[removal prerequisite](../state-reconciliation.md#removal-prerequisites)
refuses the preview instead. Every destroy invocation's preview and result carry the
same warning for each retained line its frozen plan holds for a provided host
that keeps using what the destroy removes ([consumer edges](../state-reconciliation.md#consumer-edges)).

Both read-only install modes use the envelope's `command` value `install`.
When setup inspection yields a result, the preview reports `planned` when
actions remain, `unchanged` when no work is needed, or `not-ready` when
admission refuses. The check reports `ready` or `not-ready` and lists each
check as `{id, required, observed, status, scope}`. A status is `ready`,
`not-ready` or `unverified`. The `next` string names a Bootwright remedy
when available. A refusal sets `ok` to `false`, includes the reason in
`diagnostics`, and retains the plan or findings when inspection reached
them.

The `validate` result orders its fields as listed above and has this exact
shape:

```json
{"kind":"Validation","counts":{"filesSeen":2,"objectsDecoded":4},"excludedContainerClusters":[],"excludedStorageClusters":[],"advisories":[]}
```

`counts` contains only `filesSeen` and `objectsDecoded`, in that order, with
[the API loader's counting semantics](../api.md#yaml-streams-and-decoding).
The cluster-exclusion arrays contain unique names in ascending bytewise order.
Exclusion diagnostics carry the object identities and the selection list to
extend.

`advisories` contains the ordered `api.deferred` and `api.unrealized` warning
subset using the diagnostic shape below. Those warnings also remain in envelope `diagnostics`;
human output presents each diagnostic only once. All four arrays are always
present, including when empty. Every failed `validate` invocation returns
`result: null`; partial loader counts remain internal.

Each `secret check` entry carries both `version`, the durable identifier or
`null`, and `sequence`, its per-secret ordinal or `0` when no version applies.
Each `secret list` and `secret info` entry carries `currentVersion` and `currentSequence` on the
same terms. Human lists show `v<sequence>`, and `-` when none applies. Full
secret info also shows the available durable version identifier; machine
consumers must reference that identifier rather than the ordinal.

`render effective` returns admission `counts` and `effectiveState`, the canonical
ordered array of complete effective objects, and with `--origins` also
`origins`, one `{object, field, origin}` entry per effective leaf
([field origins](../cli.md#effective-field-origins)). Successful `diagnostics` and
`logs` are empty. Text mode emits the exact canonical YAML bytes, including
the final LF, with empty stderr, or with `--origins` the origin listing. Context commands also support their tagged
structured result presentations.

A successful human `validate` writes exactly one summary line to standard
output, substituting the decimal counts:

```text
  ✓ Desired state is valid (files seen: <N>, objects decoded: <M>)
```

Ordered exclusion and advisory warnings use the ordinary diagnostic lines on
standard error. Warnings do not change success or add duplicate summary groups.

An unavailable optional collection is an empty array, not `null`; an unavailable
optional scalar or object is omitted unless its command contract requires a
stable nullable field. Counts are non-negative integers. Paths are safe,
normalized paths in the command's declared path domain. Objects and arrays use
the same canonical ordering as human output. No command switches a successful
field between array, object, scalar, and `null`.

| Members | Meaning |
| --- | --- |
| `nextCommand` | Complete command to run, as shown in the operation's Next row. |
| `receipt.next`, `lifecycle.next` | Lifecycle transition token. |
| `selectedRevision`, `frozenRevision`, `baselineRevision` | Desired selection, revision pinned to the operation, and comparison baseline respectively. |
| `state`, `outcome`, `status` | Durable lifecycle state, attempt or resolution outcome, and a check or realization status respectively. |
| `powerOff`, `powerOffAfterOnline`, `startsKeptOn` | Machines to power off at entry; Machines the power session starts for an unfinished step's `on` row and returns off, with those of the open intents a continuation adopts; and kept Machines a staged destroy starts and leaves on. |
| `receipt.stop` | Diagnostic code for a catalogued stop. |

JSON uses no insignificant whitespace, does not HTML-escape strings, and ends
with one LF. A JSON-mode failure never emits a partial success document followed
by an error document. Help uses the selected human or structured representation
on standard output, leaves standard error empty and exits `0`. This includes
help shown for an [incomplete invocation](../cli.md#command-tree). No
application service is called.

A diagnostic object orders its fields as follows:

```json
{"severity":"error","code":"api.required","message":"metadata.name is required","source":{"path":"network.yaml","document":1,"line":4,"column":3},"object":{"apiVersion":"bootwright.io/v1alpha1","kind":"NetworkConfig","name":"management"},"field":"$.metadata.name","remediation":"set metadata.name to a unique DNS label"}
```

`severity`, `code`, and `message` are required. `severity` is `error` or
`warning` (`TestDiagnosticSeveritiesAreErrorOrWarning`), which human output
presents as explicit severity and subject groups; a warning never changes the
exit status.
`source`, `object`, `field`, and `remediation` are omitted when unavailable and
are never `null`, except that every `error` diagnostic other than `cli.usage`
carries `remediation`. When the remedy is a Bootwright command, `remediation` is
exactly that command, with `--context` for a context-backed one. An error
diagnostic raised from a [stop](stops.md) also carries, after `remediation`,
`cause`, `recovery` and `certainty`, its row's classes, so a script acts on
them without parsing the code; any other diagnostic, a warning included, omits
them. A present source orders `path`, `document`, `line`, and
`column`; positive coordinates are one-based and `0` means unavailable.
Sensitive explicit-result bytes never appear in this structure.

An emitter that gives a remediation of its own keeps it. One that gives none has
its code's default written, which `internal/diagnostics` holds for every
registered code that can be an error
(`TestEveryErrorCodeHasADefaultRemediation`,
`TestEveryErrorDiagnosticIsWrittenWithARemediation`); a `cli.usage` error and a
warning get none. A default that names a context-backed command carries
`--context`, the invoking invocation's context when it named a valid context
name, the context its lifecycle result resolved when it named none, and
`<context>` otherwise
(`TestEveryDefaultNamingAContextBackedCommandCarriesTheContext`,
`TestADefaultRemediationNamesTheInvokingContext`,
`TestADefaultRemediationKeepsThePlaceholderForAnInvalidContext`). A stop row's
own remedy, and any remedy an emitter gives, that names a context-backed command
writes `--context <context>`, which an invocation with a valid context fills with
that context, as it does a default's; a `<context>` that is not the value of
`--context`, such as the name `context use --name` takes, stays as written
(`TestEveryCatalogedRemedyNamingAContextBackedCommandCarriesTheContext`,
`TestADefaultRemediationNamesTheInvokingContext`).

Safe display text preserves printable UTF-8 and escapes backslash, control
characters, ESC, newline, and invalid UTF-8 bytes with deterministic `\\`,
`\n`, `\r`, `\t`, `\uNNNN`, or `\xNN` sequences before JSON encoding. Explicit `export.content` is a byte-preserving exception:
the serializer escapes its representation, while decoding the declared UTF-8
or base64 content recovers exactly the requested bytes.

## Machine results

`machine discover` and `machine inventory` show the source (`linux` or
`bmc`) and collecting operation with each completed inventory. The human
table includes exact bytes and both stable identifiers when present. In
structured output, each entry includes `machine` and `disks`. The
`operation` and `source` fields are present for a completed report. A name
requested with `machine inventory` that has no completed report in the
current apply lineage has an empty `disks` array and omits both fields.
A completed discovery with reports names the read-only `machine inventory`
command for the reported targets in its resolved context.
An inventory of an [Agent node](../managed-os.md#agent-node-inventory) whose
Linux report lists exactly one supported whole disk, with a WWN in the root
form and a valid serial number and capacity, adds `root` with that disk's
`wwn`, `serialNumber` and `sizeBytes`. The human form shows them as the
`rootDisk` fields to declare beside `linuxPreflight`; the installation's
preflight still proves them.

`machine info` extends the inventory row with optional `session` and
`lifecyclePlacement` records. Each reports its applicable `user`,
`credential`, `hostKey`, and `privilege` as local configuration facts.
Credential and host-key fields identify their sources. Human output groups
available Placement, Access and Evidence facts; full detail adds declared
addresses and provider identity. The command reads no
Secret material and makes no power or SSH observation.

`machine list` shows the least settled step in the current lineage whose
frozen host facts realize, claim or prepare the Machine. A provided Machine
moves with its own steps, including enrollment and firewall preparation.
A controller service, Ceph host step or cluster install that only runs on
the Machine or names it as a node leaves its position alone. When the recorded
binding is unavailable in this build, a frozen Machine step is attributed to
the Machine it names.

The lifecycle position is `applying` or `destroying` while the verb's own
steps are pending or running, `failed` when a step failed, and `unknown`
when the step's effects are unproved. A completed apply reads `applied`.
A completed removal can leave `retained` or `abandoned` effects. Only a
taken-back realization or claim reads `destroyed`, including one taken back
by a preceding removal. A Machine with no own steps, or with all its
preparations taken back, reads `not-applied`.

Each `machines` entry of `machine list` orders its fields as follows:

```json
{"name":"rhel-01","contact":"rhel-01.lab.example.test","addresses":["198.51.100.11"],"os":"installed","provider":"lab-libvirt","clusters":[],"lifecycle":"applied","power":"on","declared":true}
```

`name`, `os` and `lifecycle` are strings and always present. `declared` is
always present on `machine list` and records whether the selected input declares
the Machine. The human lifecycle cell appends `(no longer declared)` when
`declared` is false. That row shows `os: undeclared` with empty addresses and
clusters and omits contact, provider and power. `site` follows `declared` when
the Machine declares `spec.site`. The human table adds a `SITE` column when
any row has a site. `addresses` and
`clusters` are arrays, always present and empty when there are none:
`addresses` keeps the order the Machine declares, and `clusters` is sorted.
`contact`, `provider` and `power` are strings, each omitted when the Machine has
none. An absent `power` means no reading was taken, which `powerRead` reports,
or no management controller answers for the Machine, and is distinct from
`unknown`, a management controller that was asked and gave no usable answer. What the
contact, the addresses, the lifecycle position and the power reading mean is
owned by [resource inspection](../cli.md#resource-inspection-and-explicit-access).
When the width holds them, the human table shows the same columns, `NAME`,
`CONTACT`, `ADDRESSES`, `OS`, `PROVIDER`, `CLUSTERS`, `LIFECYCLE` and, only when
a reading was taken, `POWER`, with `-` for an absent value; otherwise it shows
stacked records with the same facts.

`machine start`, `machine stop`, `machine restart` and `machine media eject`
report `context`, `verb` and `machines`, whatever the number of Machines `--name` lists. `machines` holds
one row for each Machine whose run was admitted, in ascending bytewise Machine
name order, each with `machine`, its name; `power`, the `on` or `off` state the
management controller proved after the verb, omitted for a Machine whose run
did not settle; `previous`, the state it reported before the verb, omitted when
it reported none; for `machine media eject` alone, `media`, `none` once the
device was read back presenting nothing, and `previousMedia`, `present`, `none`
or `unknown` as read before the eject, both omitted for a row that did not
settle; `changed`, whether the verb changed it, `false` for a row
that did not settle; and `logs`, an array of the safe paths, relative to the
log root, of that run's retained output, in the form the envelope's
[`logs`](#private-operation-logs) uses. Envelope `logs` lists every row's files
in row order. When any Machine did not settle and the request named several,
the envelope has `ok` `false` and `exitCode` `1` and still carries the rows of
every admitted Machine, with the diagnostics of each failed Machine in row
order, each with the object `Machine/<name>`. A refusal before any run is
admitted, and the failure of a request that named one Machine, carry
diagnostics alone, with `result` `null`. The human result of several Machines is
a headline, `✓` when any changed and `○` when none changed, and a
table with the columns `MACHINE`, `POWER`, `PREVIOUS` and `LOGS`, where `LOGS`
is the run's directory and `-` stands for an absent value; for
`machine media eject` the headline says the machines were ejected and the
columns are `MACHINE`, `MEDIA`, `PREVIOUS`, `POWER` and `LOGS`, `PREVIOUS`
being the media before the eject. When any Machine did
not settle the headline is `!`, the table is still written to standard
output and the diagnostics go to standard error. One Machine's human result is
unchanged; one Machine's eject is headed `Machine presents no media`, with its
media, the media before it and its power.

A `machine disk-check` result reports the observations from the running Linux
boot. The command needs no context. Each candidate's `device`, `bytes`,
`wwn` and `serial` comparison states, `eligible` and `stable` mark what
was read with redacted identifiers. A matching report requires
one fixed, writable whole disk and exact byte capacity, plus unique matches
for each requested identifier. A complete observation with a different
result reports `mismatch`. Unavailable or unstable observations report
`unknown`. Exit zero means the command produced observations. Installation
authority is decided by the apply plan.

A `machine check` result identifies the context and Machine. Its ordered
`checks` array holds `id`, `status` and `summary`. An observation can report
`observed`, `mismatch`, `unknown` or `requires-exercise`. Exit zero means the
check returned its observations. Inspect the row statuses before making a
qualification decision. After direct drives, the logical-volume observation
reads the ComputerSystem's advertised `Storage` link, or `Storages` when only
that link is advertised. It reports counts and, for one candidate with a
reported NAA not duplicated in the inventory and an exact byte capacity, the
controller and volume IDs, WWN and byte capacity. It never selects a disk, and the `Storages` inspection cannot
satisfy an installation proof.

`machine media status` reports `context` and `machines`. Each row holds
`machine`, its name, and `media`, one of `present`, `none` or `unknown`.
The human output is a table with the columns `MACHINE` and `MEDIA`. Both
forms follow the same [ordering and observation rules](../cli.md#machine-media-status).

## Media results

Each `media` entry of `catalog media list` orders its fields as follows:

```json
{"name":"rhel-9.8-x86_64-dvd.iso","size":1045430272,"sha256":"e8b0f3a61d9c2e47b5a803f6d1c94e27a0b6d3f81c5e9a24d7b0e3f6a19c5d82","source":"file:///srv/images/rhel-9.8-x86_64-dvd.iso","added":"2026-09-20T08:15:00Z","release":{"family":"Red Hat Enterprise Linux","version":"9.8","arch":"x86_64"},"frozen":true,"reservedBy":["lab-rhel"],"verified":"ok","computed":"e8b0f3a61d9c2e47b5a803f6d1c94e27a0b6d3f81c5e9a24d7b0e3f6a19c5d82"}
```

`name`, `frozen` and `reservedBy` are always present. `size`, `sha256`,
`source` and `added` are present whenever the image's
[record](../managed-os.md#media-store) could be read, and are omitted
otherwise; with `name` they are that record: its name, its size in bytes, its
hexadecimal SHA-256, its credential-free origin and its time of publication.
`release` is the record's `{family, version, arch}` read from the image's
`.treeinfo` or `.discinfo` ([media store](../managed-os.md#media-store)),
present only when the record holds one; `family` is empty for a release read
from `.discinfo`. `reservedBy` is the array of contexts that reserve the image, sorted and empty
when none does, and `frozen` is `true` exactly when it is not empty. `verified`
is `mismatch` when the bytes the store holds no longer have the size the record
states and, with `--checksums`, also when their computed digest differs from
`sha256`; `failed` when the store could not read the image's record, its file
or its bytes, or the bytes changed, or were deleted or replaced, while
`--checksums` read them; it is `ok` only with `--checksums`, when both match,
and is otherwise omitted, never empty. `computed` is the hexadecimal SHA-256
that `--checksums` computed from the bytes, and is present only when it
computed one. `reason` names why an image failed, and is present exactly when
`verified` is `failed`. Whether a context reserves an image never hides
whether it verified.

The human table shows `NAME`, `SIZE` in binary units such as `997 MiB`,
`RELEASE`, `RESERVED`, `ADDED` (the date; the time too with `--detail full`)
and `STATE`. `RELEASE` is the release's version and arch, such as `9.8 x86_64`,
or `-`. `SIZE`, `ADDED` and `RELEASE` show `-` for an image whose record could
not be read. With `--checksums` or `--detail full` a `Digests` group follows:
under each name, `Recorded` and, with `--checksums`, `Computed`, red when it
differs, each `sha256:`-prefixed or `-`. `RESERVED` joins the reserving contexts with
commas, or shows `-`. `STATE` is `verified` for an `ok` image; `mismatch` for a
`mismatch` one, which `catalog media add` replaces or `catalog media delete` removes; `failed`
for a `failed` one; and `stored` for an image whose bytes were not read and
whose size matches its record. When any image failed, a `Failed` group follows
the table, naming each failed image and its reason, and then one remedy line:
remove the image with `catalog media delete`, replace it with `catalog media add`, or repeat
`catalog media list --checksums` for one that changed while it was read.

Before a replacing `catalog media add` or a `catalog media delete` prompts, standard output
shows the stored image under a `Media replacement` or `Media deletion` title:
its `Name`, then the `Size` (binary units and bytes), `Digest`, `Added` and `Source` of its record, or a
`Record` field reading `unreadable` when the name holds an image whose record
cannot be read. A replacement adds `New source`, the origin the new record
would carry: when its pin adopts the stage an interrupted add retained for that
name, that stage's source, and otherwise the origin of the source it names
(`TestAReplacementShowsTheSourceItsRecordWillCarry`); a deletion that also
removes the stage an interrupted add retained
adds `Retained`, and one that removes only such a stage shows its name and
`Retained` alone. A presentation that cannot be written refuses the command
before it prompts. The result of `catalog media delete` names the image and, when its
record could be read, the size and digest that record stated.

## Preflight

`apply --dry-run` and `destroy --dry-run` use the lifecycle plan result.
Each available prerequisite check has an identity, status, summary and
optional remedy. The result stays available when a check refuses the
operation. Successful checks describe observed conditions. Pending and
deferred checks identify conditions established by earlier planned work or
proved at execution. A failed or unknown prerequisite blocks the preview
with a diagnostic and a next action. Every check is one `lifecycle.PlanCheck`
row of the plan's `checks` list, with `id`, `status`, `summary` and `remedy`,
the last empty when the check needs none.

An apply preview's prerequisite rows all come from the [checks before the
first effect](../state-reconciliation.md#checks-before-the-first-effect), the
list the apply runs before registration, in its order; an attempt row shows as
`deferred`, and so does a row that needs a credential or elevation, which a
dry run never uses. The preview checks the controller setup only when the
selection starts a controller step. Capacity checks use planned substrate
work. Firewall checks follow the selected blocks and the listeners they use.
Cluster checks follow the selected clusters when their prerequisite blocks
are complete. Machines and add-ons have no separate stage preflight, so the
preview identifies those checks as deferred. A new apply or destroy proves Machine power
under [power before a new apply or
destroy](../state-reconciliation.md#power-before-a-new-apply-or-destroy). Destroy selects its
checks from recorded ownership. The execution re-proves required evidence at
the effect boundary.

## Cluster client handoffs

The `cluster oc` and `cluster kubectl` descriptor orders `context`, `cluster`,
`client`, `arguments`, `kubeconfigCommand`, and `instructions`. `client` orders
`executable` (an absolute path), `version`, and `distribution`. Both argument
members are arrays of separate strings, never shell commands. `instructions`
explains the private file, cache and environment required for independent
operator execution. Text output is the indented JSON descriptor with one LF;
structured output places the same object under `result`. No credential value
is a descriptor field. The [handoff contract](../cli.md#cluster-client-handoffs)
owns prerequisites and refusal behavior. Discovery checks those local
prerequisites for `oc` and `kubectl` before reporting either ready.

## Cluster discovery

`cluster list` and `cluster info` read only validated desired state, durable
block evidence, the current operation's frozen plan and custody presence. They
contact no host and read no credential bytes unless `--secrets` asks.

`cluster list` returns one `clusters` array containing both cluster kinds in
ascending bytewise order of cluster name. Every entry identifies `name` and
`kind`, with `kind` exactly `OpenShiftCluster` or `CephCluster`. Human output
shows the same names and kinds in the same order.

`cluster info` retains its `context`, `clusters`, and `storage` result fields.
`clusters` is the OpenShiftCluster array and `storage` is the CephCluster
array; each sorts by cluster name and is empty when its kind is not selected.
Each cluster entry includes `name`, `kind`, and `accessCommands` alongside its
endpoints and artifact metadata. Human output shows container clusters then
storage clusters with the same membership and ordering as JSON. An explicitly
selected unknown or excluded cluster fails `access.target` with exit `1` under
the selected human, JSON or YAML failure mode; it never yields a successful empty
selection. Without `--name`, the catalog's default-all selection applies.

An OpenShiftCluster entry adds these fields after `accessCommands`, for both
OpenShift and OKD. They describe validated desired state; the installation
status describes locally recorded completion, not current cluster health or
endpoint reachability. Missing installation evidence or SSH trust does not
hide configured URLs, nodes or networks.

| Field | Contract |
| --- | --- |
| `distribution`, `release` | The distribution type and requested release version. |
| `releaseImage` | The declared release image reference, omitted when absent. |
| `platform`, `installMode`, `baseDomain` | The effective install platform, connected or disconnected mode, and the Environment's container-cluster domain. |
| `fips` | Whether FIPS is enabled in the cluster declaration. |
| `ingressDomain` | The native `apps.<cluster>.<baseDomain>` domain, without its wildcard prefix. |
| `nodes` | `[{name, role, machine, fqdn, address}]`, sorted by node name. Roles retain `controlPlane`, `worker` and `infra`; `machine` is the Machine reference and `address` is its selected installation address. |
| `networking` | `{type, machineNetworks, clusterNetworks, serviceNetworks}`. `type` is the declared network type, empty when left to the installer default. Machine and service networks are CIDR arrays; cluster networks are `[{cidr, hostPrefix}]`. Network order follows the effective installation configuration. |
| `endpoints` | `[{service, url, address, source}]`, ordered by service: `api`, `api-int`, `console`. The API URLs use the native `api` and `api-int` names at HTTPS port 6443; the console URL is `https://console-openshift-console.apps.<cluster>.<baseDomain>`. The address and source come from the effective endpoint slot; the console uses ingress. Authored alternative endpoint DNS names do not replace these native installer names. |
| `console` | `{user, passwordValue}`. The user is `kubeadmin`; `passwordValue` is present only for explicit `--secrets`, under the [credential disclosure contract](cluster-admin-credentials.md#console-credentials). |
| `status`, `reason`, `remedy` | `ready` when local installation evidence records completion; otherwise `unavailable`, with a reason and `bootwright apply --context <context> --stage clusters` remedy. Reason and remedy are omitted for a ready entry. |

Default human output shows release, platform, install mode, base domain, FIPS
and node count in Topology. Access shows API, internal API and console URLs,
their addresses and sources, the wildcard ingress domain and command access.
Nodes shows each node's role, Machine, FQDN and installation address. Networking
shows machine, pod and service CIDRs and pod host prefixes; an absent network
type reads `installer default`. Evidence labels installation status as recorded
locally. Full detail also shows the release image when declared. JSON and YAML
retain all these fields regardless of detail, with empty collections as arrays.

A managed CephCluster entry adds these fields, in this order, after its
`name`, `kind` and `accessCommands`:

| Field | Contract |
| --- | --- |
| `management` | `managed`. |
| `release` | The declared Ceph release. |
| `fsid` | The cluster FSID its bootstrap evidence proves. |
| `image` | `{reference, digest, platform}` of the [frozen image](../ceph.md#frozen-release-and-trust), from the cluster's image evidence. |
| `specializations` | The sorted [version specialization](../../.agents/knowledge/version-specializations.md) ids that the cluster's bootstrap apply evidence and its ceph-host apply evidence name; omitted when none and on an unavailable entry. |
| `monitors` | `[{host, fqdn, address}]`, one per monitor in its cluster-block evidence, mapped to the declared node it runs on. |
| `adminNode` | The declared name of the bootstrap node, which holds the administrator keyring. |
| `cephCommand` | The exact prefix that runs the Ceph CLI as the administrator through `cluster exec`: `bootwright cluster exec --context <context> --name <cluster> --node <adminNode> -- sudo -n ceph --conf /var/lib/bootwright/ceph/<fsid>/ceph.conf --keyring /var/lib/bootwright/ceph/<fsid>/ceph.client.admin.keyring`. The operator appends the Ceph arguments. |
| `status` | `ready`, or `unavailable` with a `reason` and the remedy `bootwright apply --context <context> --stage clusters` when the evidence above is missing; an unavailable entry omits the fields that evidence would carry. |
| `dashboard` | `{status, user, urls, certificateSHA256}` for the administrator account. `status` is `ready` when the relevant endpoint was proved, else `unproved` with a `reason`. For a cluster with [restricted listeners](../ceph.md#dashboard-and-monitoring-listener-sources), only the gateway URL is listed and `certificateSHA256` is its proved leaf. Other clusters show the active manager at `https://<node hostname>:8443/` with role `active` when observed. A frozen management gateway leads with `{host: mgmt-gateway, role: gateway}` and suppresses standbys. Without a gateway the active manager leads and the standby rows follow with role `standby`. The fingerprint for those clusters belongs to the active manager. |
| `monitoring` | `[{service, url}]`, ordered by `service`: one row for each of `alertmanager`, `grafana` and `prometheus` that the frozen management gateway request lists, at the gateway's URL followed by `<service>/`; omitted without a management gateway or such a service and on an unavailable entry. Only `--secrets` adds secret members to a row. |
| `signOn` | `{state}` when a completed apply of the lineage realized a CephSignOn of the cluster: `active`, or the [suspension record](cluster-sign-on.md#suspension-record)'s `suspending`, `suspended` or `resuming`, read from local records with no host contact; omitted otherwise. Text output shows it as `Sign-on` and, while suspended, names `cluster info --secrets` for the local logins and the resume command. |
| `resources` | `[{kind, name, status, scope}]`: the rows `status` reports under this cluster, in the same order with the same `status`, on a ready and an unavailable entry alike. `scope` is a one-line redacted statement of the object in the spellings below, built from the request the current operation froze for it; it is omitted when no request of this build froze the object. For CephObjectGateway it is the gateway request, not the zone pools that object also freezes. CephConsumer takes it from its declaration, which holds references only. No `scope` carries a key, password, Secret reference or other Secret material. |
| `endpoints` | `[{service, urls, certificateSHA256, issuer, status, reason}]`: one row for each management gateway, NFS service and object gateway request the current operation froze for this cluster, ordered by `service`; always an array, empty on an unavailable entry. `service` is `mgmt-gateway`, `nfs.<service_id>` or `rgw.<service_id>`. Each URL derives from the frozen request and spells an IPv6 host in brackets. The management gateway is `https://<managementGateway.fqdn>:<port>/` when its frozen request carries that name, else `https://<virtual_ip>:<port>/`, else `https://<host>:<port>/` for each placement host. An NFS service behind an ingress is `nfs://<ingress virtual IP>:<port>/`, the port being the NFS `port` behind a keepalive-only ingress and otherwise the ingress `frontend_port`, default 2049; without an ingress it is the NFS `virtual_ip`, else each placement host, at the NFS `port`, default 2049. An object gateway is `https` when its terminating document, the ingress when one fronts it and otherwise the rgw service, sets `ssl`, else `http`, at the ingress `frontend_port`, else `rgw_frontend_port`, else 443 or 80, on its endpoint FQDN, else the ingress virtual IP, else each placement host. `status` is `ready` when the apply evidence of that block in the current operation, for the same frozen request, proves the endpoint ready (a management or object gateway also reached by that apply's probe from the cluster's bootstrap host; no connect from the controller is made or implied), else `unproved` with a `reason`; an NFS service without an ingress is always `unproved`, because the apply proves an NFS address only through the virtual IP of an ingress in front of it. `certificateSHA256` is the SHA-256 fingerprint of the leaf certificate that probe observed, present only on a `ready` TLS endpoint. `issuer` is `bound` when the request binds a stored certificate and `cephadm` when cephadm signs it, and is omitted for a plaintext endpoint. No endpoint carries Secret material. |

| Kind | `scope` |
| --- | --- |
| CephPlacementPolicy | `rule <rule>, failure domain <failureDomain>`, then `, device class <deviceClass>` when one is set |
| CephPool, replicated | `replicated size <size>/min <minSize>, application <application>` |
| CephPool, erasure | `erasure k=<dataChunks> m=<codingChunks>, application <application>`, then `, overwrites` when overwrites are enabled |
| CephRBDImage | `image <pool>/<name>, <sizeBytes> bytes`, then `, data pool <dataPool>` when one is set |
| CephClient | `client.<name> <access> on pool <pool>`, then `, data pools <dataPools separated by spaces>` when the frozen request derives any |
| CephFilesystem | `filesystem <name>, metadata <metadataPool>, data <dataPools separated by spaces>` |
| CephSubvolume | `subvolume <filesystem>/<group>/<name>`, with `_nogroup`, cephadm's default group, when no group is set |
| CephObjectGateway | `zone <realm>/<zoneGroup>/<zone>` |
| CephNVMeoFSubsystem | `subsystem <nqn> on nvmeof.<serviceID>` |
| CephNFSExport | `export <native.pseudo> on nfs.<serviceID>`, cephadm's service name |
| CephSMBResource | `smb cluster <cluster_id>, <auth_mode>`, `share <share_id> on smb cluster <cluster_id>`, `join auth <auth_id>` or `users and groups <users_groups_id>`, by `native.resource_type` |
| CephConsumer | `export of pool <rbdPoolRef>, filesystem <filesystemRef>`, then `, object gateway <objectGatewayRef>` when set, then its grant: `; grants consumer administrators every path of filesystem <filesystemRef>`, with a gateway `; grants consumer administrators every RGW user, bucket and key in the realm of object gateway <objectGatewayRef>`, and `; is not isolated from other exports that share its cluster, filesystem or gateway`; `export` without `dataFoundation` |

A CephConsumer that sets an object gateway or a filesystem also states, in
the `apply --dry-run` plan and in these resource rows, what it grants: consumer administrators hold
every RGW user, bucket and key of the gateway's realm and every path of the
filesystem, and consumers that share a cluster, filesystem or gateway are not
isolated from each other
([trust extent](../ceph-resources.md#cephconsumer)). In that plan the consumer's
apply step carries each grant clause above, without its leading `; `, as an
impact line after `create per-consumer Ceph principals for <consumer>`.

`--secrets --name <cluster>` adds `passwordValue` to `dashboard` and `user`
and `passwordValue` to each `monitoring` row, or `anonymous: true` to a
`grafana` row with no bound admin password. Text output lists them under Custody after the dashboard's
user and password, as `<Service> user` and `<Service> password`, Grafana's as
`Grafana password`, or `Grafana login anonymous access; no admin
password is bound`. Their contract, refusals and warnings are the
[storage dashboard access](../cli.md#storage-dashboard-access). Because a
monitoring `user` is secret, the
[`cluster update-admin-creds` result](cluster-admin-credentials.md#administrator-credential-updates)
omits a Prometheus or Alertmanager login's `user`, and its text shows
`<Service> login  updated` instead.

### Revealed fields

Only these result fields carry a revealed secret; each is present only with the
flag named, and no other field of a cluster result holds one:

| Path | Flag |
| --- | --- |
| `console.passwordValue` | `--secrets` |
| `dashboard.passwordValue` | `--secrets` |
| `monitoring[].user` | `--secrets` |
| `monitoring[].passwordValue` | `--secrets` |
| `objectUsers[].accessKey` | `--object-user` |
| `objectUsers[].secretKey` | `--object-user` |

`TestTheRevealedFieldsOfClusterInfoAreTheInventory` holds the table to the
result types. The [sensitive material boundary](../security.md#sensitive-material)
describes the transient copies created by an explicit reveal.

`accessCommands` contains exactly one entry for each canonical command, ordered
`cluster exec`, `cluster keyring`, `cluster kubeconfig`, `cluster kubectl`,
`cluster oc`, then `cluster rsh`. Each entry orders these fields:

| Field | Contract |
| --- | --- |
| `command` | Canonical command path without the executable. |
| `status` | Exactly `not-applicable`, `not-implemented`, `unavailable`, or `ready`, selected by the precedence below. |
| `node` | Default node's declared name for applicable `cluster rsh` and `cluster exec`; omitted for other entries. |
| `reason` | Required non-empty safe explanation when status is not `ready`; omitted when ready. |

Within an available `cluster info` result, evaluate each entry as follows:

1. `not-applicable`: the cluster fails the catalog's
   [applicability rule](commands.md#cluster-command-applicability).
2. `not-implemented`: the command applies but this executable does not implement
   the requested access use case.
3. `unavailable`: the command applies and is implemented, but local access
   metadata, credential-artifact availability, identity, ownership, or context
   state does not establish the prerequisites. The reason identifies the
   missing or blocking evidence and the safe next action.
4. `ready`: the prerequisites are established by local context-owned metadata
   and evidence. This means ready to open the session or request the explicit
   export; it does not assert live endpoint readiness or success of later
   execution.

SSH entries describe the default node selected under
[cluster sessions](../cli.md#cluster-sessions); readiness for that node makes no
claim about other nodes. Its Machine's host key counts as established when the
[session would prove it without first use](../cli.md#machine-ssh-sessions): a
declared `access.ssh.knownHostsRef` pin (opening no Secret), the installation
evidence of a Machine Bootwright installs, or a record of the context trust
store for the endpoint the session dials; an observation alone never counts.
Otherwise the entry is `unavailable`, and its reason names
`bootwright machine trust --context <context> --name <machine>` or declaring
`knownHostsRef` for a provided Machine, and
`bootwright apply --context <context> --stage machines` for an installed one. The `cluster keyring` entry of a managed Ceph cluster
derives from its CephClient resource rows and reads no custody: no
CephClient row is `unavailable`, saying the cluster declares no
CephClient; client rows none of which is `done` are `unavailable` with the
`bootwright apply --context <context> --stage clusters` remedy; otherwise it is
`ready`, with no node, and its template ends in `--client <client>`. Ready
says one client of the cluster completed an apply; it claims nothing about any
other client. Inspection opens no credential bytes by default and performs no live probes to populate these fields. Secret declarations alone do
not prove that access material is available. Sensitive `cluster info --secrets`
retains its separate explicit disclosure boundary.

Human `cluster info` groups available Topology, Access, Evidence, Resources
and Custody facts. Section headings, URL labels and credential labels use bold
neutral text; URLs use the blue accent, usernames and explicitly revealed credentials use
bold identity text, and applicable status values use semantic colors. Explanatory
notes, fingerprints, hidden-password guidance and verbose evidence remain muted.
Unimplemented command families and inapplicable access entries remain muted.
Ready access templates and the Ceph command are bold commands, and each
endpoint row is labeled with its service and shows its status.
Resources lists each row as `<Kind>/<name>` with its
status; full detail appends its scope. Full detail includes verbose frozen
evidence and access templates; compact detail retains statuses, actionable
reasons, ready access and the dashboard certificate fingerprint, the evidence
for the browser's certificate warning.
It identifies the default
SSH node, and gives context- and cluster-qualified invocation templates for
applicable commands, including `--node` for SSH and `-- <command>...` for a
required payload. A managed Ceph entry also shows its release, FSID, image
reference and digest, monitors, administrator command and dashboard URLs, user
and status. Behind a management gateway the first dashboard row reads
`Dashboard <url> (via management gateway)` and the active manager's reads
`Direct <url> (active MGR <host> at last observation)`. Each certificate
fingerprint follows the URL that presents it: under the gateway's row,
`Certificate SHA-256` is the ready `mgmt-gateway` endpoint's leaf, marked
`(bound certificate)` or `(cephadm-signed; compare before accepting the browser
warning)` by its issuer and omitted while that endpoint is unproved; under the
active manager's, `Direct SHA-256` is the dashboard's own self-signed leaf. The
`Dashboard status` row then closes the dashboard rows. Without a gateway the
active manager's row leads and `Certificate SHA-256` is the dashboard's
self-signed leaf after the status. Each monitoring row
follows as `Alertmanager`, `Grafana` or `Prometheus` with its URL. Full detail of a ready managed Ceph entry also shows a
`Specializations` line naming those ids, `none` when the evidence names none.
Access lists each endpoint after the dashboard with its service and
status, and its reason when unproved; a ready endpoint is marked as the apply
proved it, so a reader knows `diff --observe` reads it live; full detail adds
its URLs and, for a ready
TLS endpoint, its certificate SHA-256 and issuer. Unavailable and unimplemented
templates are visibly labeled;
inapplicable entries explain the restriction and offer no invocation template.
A template is guidance, never an executable handoff or a promise of readiness.

These inspection statuses do not alter invocation precedence: invoking an
unavailable command still follows the no-context-read
[unavailable-command gate](../cli.md#recognized-but-unavailable-commands).

The `oc` and `kubectl` commands follow the
[client handoff contract](../cli.md#cluster-client-handoffs).

## Lifecycle and status results

The human result of `apply` and `destroy` composes the
[shared layout](#shared-human-layout): an optional headline, a `Plan` section
whose steps are the frozen blocks in plan order, each naming its stage and
carrying its own impacts as indented lines, a `Checks` section for what the
operation proves before it registers, a `Progress` section while effects run, a
`Result` section of status rows, the `Logs` and `Follow` fields when an
operation log exists, a `Next` field naming the exact command, with `--context`, that
continues a `paused`, `failed`, `unknown` or `running` operation, and the
[receipt](../cli.md#lifecycle-receipt) as the final lines.

Known frozen kinds and implementations use a concise action followed by a separately
styled object identity in plan and effect progress rows. When metadata cannot
distinguish the action, the complete frozen description appears without an
appended object. Check progress retains the check description.
The human plan adds `site <name>` beside a step when all the Machines its
frozen host facts name share that declared site. A destroy reads site labels
from the apply's frozen revision when it can compile that revision.

Because the plan is frozen
[wave by wave](../state-reconciliation.md#plan-and-execution), the numbered
steps have stable identities for progress and evidence. The
[executor](../state-reconciliation.md#stages-and-the-pause-boundary) chooses
among ready steps by remaining chain length, so progress can start a later
numbered step first. Full detail names each dependency
wait by the predecessor's place in that
list; compact detail keeps the state and invocation selection. A step whose
consequence consumes an authorization always carries the token and its impacts,
including in compact detail. Stage headings may recur across waves so the
presentation never reorders the frozen plan merely to merge stage groups. A closing `Concurrency`
field reports the plan's own width, as `4 waves, widest 5 steps`, so a long
plan that is one chain reads differently from a long plan that is wide, and
when this invocation starts fewer blocks at a time than its widest wave holds it
adds that bound, as `; this invocation starts 1 block at a time`. A continuation
that another build than the one that registered the operation proved it freezes
the same blocks adds a `Build` field after it, naming that build as `version`
spells it and the steps this build runs, as `1.4.0 (9f2c1ab) registered this
operation; steps 2, 3 run under this build`, `step 2 runs under this build` for
one, and `another build registered this operation` first when no executable is
recorded. Steps that are done or not selected are left out, and a fresh plan, a
finalization, a continuation under the registering build and a continuation
with no step left to run under this build carry no such field. A new apply, destroy or `machine discover` plan adds a `Power off before running`
field naming exactly the managed Machines its admission checks on entry, as
`Power off before running  rhel-01, rhel-02`. A scoped apply labels it
`Power off before running (fleet)`.
A fresh or additive apply whose blocks require an
[external target](../state-reconciliation.md#unrealized-targets) closes with an
`External` field naming each, as `External  DNSServer/site-dns, run outside this
context; no step waits for them`; it is human output only, and no structured
result, frozen plan or record carries it.
The gate follows the prompt. A continuation is not gated again and carries none. An additive apply's plan
opens with `adds to operation <id>; runs none of its blocks`, a restoring
apply's with `restores what operation <id> took back; runs none of the steps
the context keeps` beside `restores`, followed by `; releases <steps> for good`
when it drops some, a settle's with `settles what operation <id> took back:
runs no step, releases <steps> and ends the trimmed state for good` beside
`releases`, a widening destroy's with `this destroy
widens the unfinished staged destroy <id> from the <floor> stage to the whole
context`, or `to the <floor> stage`, beside `widens`, a staged destroy's closes with a
`Restore` field counting the steps the next apply restores, and a `destroy`
of a lineage closes with `Takes back  <id>, then <id>` beside `takesBack`,
and an apply with `Bootwright starts and stops again  Machine/<m> for <step>` beside `powersOn`. Every
presentation of a plan that consumes an authorization closes with a `Requires`
field naming each token the invocation requires, bound to the digest of
the steps that consume it, and those steps, as
`--authorize data-loss=3f2a9c01b7e4d6a8 (step 3, 5)`; a finalization's preview
carries none, because the `apply` or `destroy` that completes it runs no block
and requires no authorization. `authorizationSteps` gives the consuming plan
positions in structured output. With an apply selection,
each pending step also says whether this invocation would start it, that it is
outside scope, or which block it waits on. A blocked step has an unfinished
prerequisite outside scope. Closing fields name the selector and report
ready, later, blocked and outside-scope counts. The concurrency summary
measures reachable attempts for a selected invocation. Row wave numbers
still describe the frozen DAG. While a block is unproved, the
blocks the next `apply` resolves are marked `resolve` and counted as started,
and every other ready step reads deferred, waiting on the first of them; that
`apply` then admits the rest by what the resolutions prove, retrying a block
one leaves failed. While
a block is failed, every failed block the next `apply` retries is marked
`retry` and every ready step that starts beside them `start`, all counted as
started, and a step that depends on a failed block reads deferred, waiting on
it. Plan markers distinguish done, failed or unknown, pending, and running
steps. Result rows show the state token, step number and description. Waits
refer to prerequisites by step number. It adds an
outcome when it differs from the state. Failed and unproved rows show their
recorded reason beneath the row when present. The
[presentation groups](#multi-machine-presentation) are never result rows. A
preview and a refusal have no progress, result rows or log reference.

A removal also names `Bootwright starts and stops again`: every Machine an
`on` row of an unfinished step names, which the
[power session](../state-reconciliation.md#power-session) starts when it finds
it off and returns off, then, for a continuation, every Machine of an open
intent it adopts and puts back. A Machine a staged destroy keeps running is
named instead under `Bootwright starts and keeps on`: the session starts it
when it finds it off and leaves it on. Each is absent when it names nothing.

## Status results

`status` reports the local durable state and samples the controller's local
mutation lease. The human result labels the retained output of blocks
recorded as running `Live` while the lease is held and `Recorded output` after
its release. Its `Last update` column shows the age when status read the latest
attempt log or retained output modification, or `none yet`. It offers to follow the current log while the record reads
`running` and the lease is held; when the record reads `running` and no process
holds the lease, its `Lifecycle` section adds the row `Process  interrupted at
read time: no process held the context; a command between its transactions
reads the same`, because a live command holds the lease only inside its
transactions. Before reporting, status rechecks the current operation's
record and block progress. A moved record causes one fresh read. Records
that move during both reads return `status.basis-moving`, so the command
offers no transition from a mixed snapshot. Its result orders these fields:

| Field | Contract |
| --- | --- |
| `context` | `name`, `mode` of the resolved context. `mode` is the context record's mode, which a lifecycle read admits only as `ready`. |
| `verdict` | `ok`, `warn` or `fail`, derived from the standing alone: `fail` over a contradiction, an unlistable keyring or a damage, a `failed` or `unknown` operation, or a `running` one no process holds; `warn` over a `paused` one or a `running` one a process holds; `ok` otherwise. History has its own result. |
| `mutationActive` | Boolean. An exclusive context lease was held when sampled, independently of the recorded lifecycle state. A shared lease held by a bounded run does not count. |
| `holders` | Present when the exclusive lease has verified [holder records](../contexts/locks.md#holder-records). Each member gives `command`, `pid`, `since` as an RFC 3339 UTC time, and `stopped` as a Boolean. |
| `setupChecks` | `{id, status}` rows derived from stored controller evidence alone, without host probes: `controller-binding`, the identity [controller readiness](../controller.md#results-and-qualification) gives the same prerequisite, then `execution-bundle` (shown to humans as "Controller setup"), a check only `status` reports. `execution-bundle` is `ready` when the setup subtree holds a receipt and no interrupted setup, which is what an apply needs before it claims the host, and `not-ready` otherwise. `controller-binding` is `ready` when that record binds this context, `pending` when it does not and the context holds no operation, because the first apply publishes it, and `not-ready` when it does not while an operation exists. Readiness itself never reports `pending`. |
| `desired` | `revision`, `environment` and admission `counts` of the selected immutable input. `counts` holds `filesSeen` and `objectsDecoded`, and `desired` is always an object. A selected revision this build no longer compiles keeps only its `revision`, with an empty `environment` and zero `counts`, and the clusters, storage clusters, shared services and declared Secrets it would summarize are empty; `damaged` names it. |
| `clusters` | Ordered `{name, kind, status}` rows for selected and still-owned OpenShiftCluster roots, with `undeclared: true` when the selected input no longer declares the cluster. |
| `storageClusters` | Ordered `{name, kind, status, resources}` rows for selected and still-owned CephClusters, with `undeclared: true` when the selected input no longer declares the cluster. `resources` holds one `{kind, name, status}` row for each selected storage child object (a kind whose `clusterRef` names a CephCluster) whose `clusterRef` names this cluster, ordered by API kind order then name, `status` in the realization vocabulary below; it is `[]` for an external CephCluster and for one with no such object. |
| `machines` | Ordered `{name, site, declared, lifecycle, blocking}` rows from the same progress that [machine list](#machine-results) reads. `site` is omitted when it is not declared. `blocking` lists unsettled own step IDs in lineage order. The array is empty for a Machine with no unsettled own step. Contradictory records or unreadable host facts give `unknown` progress. `declared` is omitted when the selected input cannot be read. `machines` is omitted when the listing has no rows. |
| `shared` | Ordered `{kind, name, machine, status}` rows for selected managed shared services, `status` in the realization vocabulary below. |
| `owned` | `{kind, name, life, declared}` for each object with a step whose recorded life is other than `absent`, sorted by kind and name. A pending step beside a held effect can leave the object's life `unproved`. `declared` reports membership in the readable compiled input and is omitted if the input cannot be read. `owned` is omitted when no rows can be shown. |
| `addonObjects` | The cluster objects proved by held add-on steps' apply completion evidence. Each row has `instance`, `step`, `group`, `kind`, `namespace`, `name` and `uid`, in instance, group, kind, namespace, name and step order. The core group and cluster-scoped namespace are empty strings. Status reads recorded identities, including owned Secret identities, without object bodies or cluster access. Contradictory or unreadable operation records can leave the list absent. Omitted when there are no rows. |
| `secrets` | `declared`, the Secret objects the selected input declares, and `bindings`, the Secret bindings the current operation's record holds: one per operation however many Secrets it covers, and 0 beside no operation and once a completed removal finalized, which its pristine evidence proves without reading the keyring. |
| `readiness` | Ordered `{kind, name, state, remedy}` rows for what the next `apply --dry-run` and `apply` read from the selected input and the host does not hold: each declared Secret whose material is `missing` or `stale` as [`secret check`](../secrets.md) reports it (`kind` `secret`, ordered by name), then each installer image a MachineImage's `bootMedia` or a MachineInstallProfile's `hostedTree.fromMedia` names that [`catalog media list`](../managed-os.md) does not show (`kind` `media`, `state` `missing`, ordered by name). `remedy` is the command that supplies it: `bootwright secret set --context <name> --name <secret> ...` or `bootwright secret generate ...` as `secret check` names it, and `bootwright catalog media add --name <image> --from-file <path>`, with `<path>` left for the operator. The rows come from the keyring's metadata and the media store's records alone, never from Secret material or image bytes, under the shared reads those commands take, and run no effect. `[]` beside an operation, where the frozen plan and its Secret binding decide, while a deletion or `bootwright install` is the only step, when nothing is missing, and when a read fails (`secret check` and `catalog media list` report the failure); a failed read leaves only its own rows out. Human output has a Recorded prerequisites section listing each row's state and `Kind/name`, omitted when empty. |
| `nextSteps` | Ordered command strings whose decision would pass over the records `status` read, as the [lifecycle receipt](../cli.md#lifecycle-receipt) states; empty when none would. Each `readiness` remedy, in row order, precedes the `apply --dry-run` step. Where the operation area would refuse a fresh `apply` at the retained-operation, entry or byte bound, `nextSteps` offers in its place the exit that refusal names: the `destroy` over evidence that is not pristine or a claim that holds nothing, when a removal still fits the area, and otherwise the deletion the context guard admits. |
| `powerIntents` | Present only when the context holds an open [power intent](../state-reconciliation.md#power-session): each `{machine, operation, step, found}`, a Machine a lifecycle command started from `found` power and did not return. `nextSteps` adds that Machine's `machine stop`, and the human result prints a `Left on` field per intent. |
| `lifecycle` | `null` when no operation exists, else `operation`, `verb`, `state`, `next` (the [action token](../cli.md#lifecycle-receipt) of the first step `nextSteps` lists, `none` when it lists none), `anotherBuild` (boolean: the build in hand is not the one that registered the operation, by the rule of [another build](../state-reconciliation.md#dependency-safety-during-recovery)), `lineage` (present only when the operation is an [additive apply](../state-reconciliation.md#additive-apply): the applies it adds to, root first and itself last, each `{operation, verb, state}`), ordered `blocks` of `{id, description, stage, state, outcome, attempts}` with the `failure` a result block carries, `logs` of safe paths relative to the log root, in the order and form the envelope's [`logs`](#private-operation-logs) list them, and `live`, each block the records hold `running` in plan order as `{block, attempt, resolution, output, present, bytes, lastUpdate}`, its newest output relative to the log root, `present` false and `bytes` 0 while that file is not yet written, and `lastUpdate` as the latest attempt log or retained output modification in RFC 3339 UTC, omitted when neither exists. `live` is `[]` when none runs. The `restore` field is present only over a completed staged destroy and gives the restoring apply's admission verdict `{admitted, refused, unchecked}`: `refused` `{code, message, remedy, floor}` where it refuses (`floor` only when the refusal names a lower staged destroy; the human Lifecycle section prints `Restore  refused (<code>): <message>` and its `Remedy`), `unchecked` `{reason}` where the input cannot be planned, `admitted` true otherwise; `finalization`, `owed` when the evidence is not what the completed operation implies, because its [finalization](../state-reconciliation.md#state-machine) did not complete or a later apply had not registered at read time, absent otherwise; `nextSteps` then names the operation's own verb, which finishes it without effects and, as an apply over a changed input, then also plans the change. A block that is `unknown` or `running` adds `unresolved`, `{reason, remedy}`: why its outcome is unproved and what the operator does, which for a block no resolution observed is the exact command, with `--context` and the frozen plan's `--authorize` tokens, that observes it, as its [resolution](../state-reconciliation.md#attempts-and-unknown-outcomes) names them; every other block omits it. |
| `registration` | Present only beside no operation when the context holds what an apply interrupted before its index named an operation leaves, the claim the [unclaimed destroy](../state-reconciliation.md#state-machine) releases: `{state, reservations}`, `state` `interrupted`, or `registering` while another process holds the lease (any exclusive holder, an apply that is registering among them), both at read time, since a command between its transactions reads the same, and `reservations` the host reservations the context holds. The human result adds a Registration section, and `nextSteps` adds `destroy`. |
| `handoff` | `{ready, reasons}` derived from the [handoff predicate](../state-reconciliation.md#bootstrap-completion-and-gitops-readiness), with a boolean `ready` and ordered reason strings; `reasons` is `[]` when ready. Human output has a Handoff section with `ready`, or `not ready` followed by each reason. A completed apply with a latched log fault over unchanged input offers the settled apply in `nextSteps` as the invocation that [restores](../state-reconciliation.md#converging-an-effect) that boundary. |
| `contradictions` | Ordered strings naming what the context's durable records contradict, each worded as the [refusal](../state-reconciliation.md#continuation-and-removal) over those records names it, and last an operation whose continuation or removal reopens a frozen Secret binding the context's keyring no longer lists, or whose keyring listing fails, by why the binding is lost or by the listing failure's code; empty when nothing does. |
| `damaged` | Omitted when nothing is damaged. Otherwise one `{scope, subject, code, message, exit}` per damage status read past: scope `revision` for a selected revision this build no longer compiles, its subject the revision, its code and message the compiler's first diagnostic, and its exit the removal, which plans from the frozen plan, and the build that registered the incomplete operation, or, when none is incomplete, the input update or the first idle step the update does not replace, and beside operation-record damage that damage's deletion; scope `operation-record` for operation records the realization rows, removal lineage or frozen Secret bindings need but cannot read (a refusal whose cause is records and whose recovery abandons the context), its subject the current operation, or the source operation of a removal whose own records read while its source's do not, its code the record refusal's, its message naming that operation, and its exit the refusal's, the rows it would explain `unknown`. Human output has a Damaged section of each message and its exit. |
| `capacity` | `{limits, warnings}`: `limits` holds one `{resource, unit, used, limit}` row per retained bound, in this order, `unit` `bytes` for the byte row and `count` otherwise: `selections`, `revisions`, `operations`, `operationEntries` and `operationBytes`. Limits are the [operator-visible bounds](../contexts.md#storage-locking-and-publication), except that the last two are the area bounds less what admission keeps free for a fresh apply, so a fresh apply is refused at or before a row's limit. `warnings` holds one sentence naming each row at 80 percent or more of its `limit` and its percentage, none for `revisions` while the evidence is pristine, where the next update collects them; `[]` when none is. It is omitted when a record it reads cannot be read, which never fails `status`. Human output has a Capacity section of `used of limit` rows, then the warnings. |
| `outdatedClients` | Present only over an apply whose controller stage proved a client below this build's minimum ([outdated clients](../cli.md#outdated-clients)): one `{kind, release, minimum, apply}` row for each such client in `kind` order, `apply` the operation whose stage proved it; each also adds a `controller.outdated-client` warning. |
| `paths` | Only with `--paths`: `{kind, path, present}` for `store`, `logs`, `hosted` and `libvirt-images` in that order, each the context's entry under that root on this host; `present` says an entry exists, examined without following a link or reading it, and a path the host will not answer reads absent with a `context.state` warning. |

The cluster, resource and shared rows read the owned inventory. Each named
object's realization reflects the recorded states of its steps.

- `unsupported`: no capability of this executable claims the kind, or its
  capability refuses the object;
- `pending`: this context has not realized it: nothing names it, its blocks
  have not started, or a removal took it back or released it; the next apply
  realizes it;
- `done`: an apply proved every block of it;
- `retained`: a removal's recorded inverse leaves an effect in place;
- `failed`: a block of it failed, under either verb; and
- `unknown`: a block of it is running or `unknown`, or no record proves what
  a removal did to it.

Unproved and failed steps take precedence over settled steps. If a completed
removal has an unfinished step record, the object reads `unknown` and status
lists the contradiction. A removal with done and pending steps of the same
object reads `unknown`. An abandoned effect also reads `unknown`.

When a replacement has yet to start an object, the nearest prior removal
that started one of its steps supplies the reading. An unproved step
gives `unknown`, a failure gives `failed`, and proof of removal gives
`pending` unless the inventory carries a retained effect. With no prior
removal evidence, the reading reflects the apply. The declaration supplies
`unsupported` or `pending` for an object no operation names.
Human status uses `[SKIPPED]`, `[PENDING]`, `[OK]`, `[RETAINED]`, `[FAIL]`,
and `[UNKNOWN]`.

Rows sort by their documented key: checks in the order above, blocks in frozen
order, contradictions in the order their refusal names them, resources in API
kind order then name, everything else in ascending bytewise name order. Human
`status` presents the same membership, omitting empty sections, in its own
order: the headline, `Mode` and `Active mutation`; the cause
(`Contradictions`, `Damaged`, then each `Failed <block>` and
`Unresolved <block>` section); `Next steps`; `Lifecycle`; `Registration`;
`Handoff`; and then the inventory (setup, desired state, clusters, Machines, shared
services, owned objects, Secrets, readiness, capacity, paths), each in JSON order. Its
Setup rows name each check by the label controller readiness gives it, and a
`pending` controller binding adds `bound by the first apply`. A `Storage
resources` section follows `Storage clusters`, with `State`, `Resource`
(`<Kind>/<name>`) and `Cluster` columns in JSON order, and is omitted when no
resource row exists. The `Owned objects` table shows life and object.
Rows with `undeclared: true` or `declared: false` add `(no longer declared)`
to the object name.
Its Lifecycle section also names the build that registered the operation, as
`version` spells it, `<version> (<commit>)`, or `devel (<commit>)` for a build
stamped with no version, followed by `, another build than this one` when
`anotherBuild` is true (alone, as `another build than this one`, when the
record names no executable), the host directory of its logs, which JSON
leaves out, and the `Follow` command that reads them, in the running form
while the operation is `running` and otherwise pinned to the operation, as the
[`Logs`](#private-operation-logs) field states. A `Live` section follows,
omitted when no block runs, with a row for each block the records hold
`running`, in plan order: `Block`, `Attempt` (`2`, or `2 resolution 1`),
`Output`, its newest output relative to the operation's log directory, and
`Written`, the bytes it holds floored to the largest whole unit, as `812 B`,
`184 KiB` or `3 MiB`, or `none yet` while the file is not written. A block an
interrupted invocation left running is listed too, because `status` probes no
process and says what the records hold. Where the width cannot hold the four
columns the section shows one stacked record per block, as every table does.
A `Failed <block>` section, part of the cause before `Next steps`, names each
block that carries `failure` and no `unresolved`, with its `Code`, `Reason`,
when one was recorded, `Remedy`, and `Explain`, `bootwright explain --code
<code>`. An `Unresolved <block>` section follows for each block that
carries `unresolved`, with its
`Reason` and `Remedy`. A `Lineage` section follows the Lifecycle fields when
`lineage` is present, one `Operation` row of the id, verb and state of each apply.

With `--paths`, a last `Paths` section closes the result: `Kind`, `Path` and
`State`, `present` or `absent`, for each root in JSON order. Each path is
examined with one no-follow existence test on this host, reading nothing and
contacting no managed target, so it is no probe; hosted content on an SSH
placement host lives on that host and is not examined. A path the host will not
answer for, other than by reporting it missing, reads `absent` and adds a
`context.state` warning naming the path and the kernel's answer.

An `apply` or `destroy` reports each warning its attempts' adapters returned
with a completed result ([adapter warnings](../architecture.md#adapter-warnings-and-group-progress))
once per attempt as `warning` diagnostics, in the
[diagnostic order](#diagnostic-taxonomy-and-order) beside any error: on
standard error with the human result, or in the envelope's `diagnostics`,
whether or not the operation completed. `status` reports those the latest
attempt of each block recorded the same way, on standard error in text and in
its envelope's `diagnostics` in JSON. A warning
never changes a block's state, the result or the exit status.

## Diff results

`diff` returns the comparison as one object whose fields are in this order,
its `files` holding the unified `patch` lines the text result prints:

```json
{"context":{"name":"lab","revision":"rev-8c41d07e"},"operation":{"id":"op-3f9a0c12","verb":"apply","state":"done","apply":"op-3f9a0c12","applyState":"done","revision":"rev-1b7e55a0","applied":"readable"},"input":"changed","plan":{"state":"differs","reason":"","changed":1,"added":0,"removed":0,"rebuilt":[]},"observed":false,"blocks":{"observed":0,"unknown":0,"unprojected":0},"objects":[{"kind":"CephPool","name":"rbd-data","path":"storage/pool.yaml","difference":"changed","plan":"changed","blocks":["ceph-pool-rbd-data"],"realization":"done","real":{"source":"applied","state":"present","path":"storage/pool.yaml","document":{},"notCompared":[],"drift":[],"notes":[],"reason":"","remedy":""},"desired":{"document":{}}}],"files":[{"desired":"storage/pool.yaml","real":"storage/pool.yaml","objects":["CephPool/rbd-data"],"patch":["--- desired/storage/pool.yaml","+++ applied/storage/pool.yaml"]}],"summary":{"none":0,"changed":1,"added":0,"removed":0,"unmanaged":0,"unknown":0,"applied":0}}
```

| Field | Contract |
| --- | --- |
| `context` | `name` of the resolved context and `revision` of its selected input. |
| `operation` | `id`, `verb` and `state` of the current operation, `apply` and `revision` of the apply the comparison reads (the current apply, or the apply a removal takes back), `applyState`, that apply's own state (`""` without one), and `applied`: `readable`, or the reason that apply's input revision cannot be read. Every value is `""` when the context holds no operation. |
| `input` | `none`, `unchanged` or `changed`, by the [comparison rules](../state-reconciliation.md#comparing-desired-and-real-state). |
| `adds` | `true`, and omitted otherwise, when `input` is `changed` and an [additive apply](../state-reconciliation.md#additive-apply) admits the change; `diff` without `--observe` predicts that admission without proving the custody of the produced material the added instances borrow. |
| `plan` | `state` (`none`, `same`, `differs` or `unplanned`), the planner's `reason` when `unplanned`, the counts of `changed`, `added` and `removed` blocks, and `rebuilt`, the ids of the blocks another build plans differently. |
| `observed`, `blocks` | Whether the comparison read a host, and the counts of blocks `observed`, left `unknown` and `unprojected`. Without a host read they are `false` and zeros. |
| `objects` | Every declared, applied, planned or discovered object in API kind order and then name, except one that is both undeclared and absent. |
| `objects[].path`, `real.path` | The input file of the desired and of the other side, relative to the input directory, or `""` where that side holds no object. |
| `objects[].difference` | `none`, `changed`, `added`, `removed`, `unmanaged` or `unknown`. |
| `objects[].plan`, `blocks`, `realization` | The object's plan change, its block ids in plan order and its [realization](#lifecycle-and-status-results), each `""` or empty when no block names the object. |
| `objects[].real` | `source` (`applied`, or `observed` for a side `--observe` read), `state` (`present`, `partial`, `absent` or `unknown`), `path`, `document`, `notCompared` (objects with `path`, `class` of `inert` or `unobserved`, and `reason` for authored fields a live read did not compare), `drift` (the paths a live read moved from the applied object, apart from the edit, only paths, past whose bound a note says more moved; `[]` for an `applied` source), `notes`, `reason` and `remedy`. |
| `objects[].desired` | `document` of the declared object as authored. |
| `document` | The effective-state encoder's canonical JSON of the one object as that side states it, set only when `difference` is `changed`, `added`, `removed` or `unmanaged` and that side exists; otherwise `null`. |
| `files` | Each file the text result lists, in path order: `desired` and `real`, its path on each side or `""` for `/dev/null`, `objects`, the `<Kind>/<name>` of its listed objects, and `patch`, its unified patch lines. |
| `summary` | The counts `none`, `changed`, `added`, `removed`, `unmanaged` and `unknown` of objects by difference, and `applied`, the objects compared with the applied side because no host read projected them, which is `0` without one. |
| `outdatedClients` | As in the [`status` result](#status-results), when the current operation is an apply. |

Every string passes through the display escaping above. The command adds
only the diagnostic code `runtime.tool` and the `controller.outdated-client`
warnings, which text output writes on standard error and a structured result
carries in its envelope's `diagnostics`.

A live comparison can include
`{"path":"spec.role","class":"unobserved","reason":"projector not built"}`
in `notCompared`. Applied-only comparisons use an empty array.

## History results

`history` reports recorded evidence only: it opens no frozen input
blob, reads no adapter log, opens no secret and runs no host probe. Its
result uses the history fields in the
[result registry](#json-output). The order of the rows, the links the walk
follows and the refusals belong to
[reading operation history](../state-reconciliation.md#reading-operation-history);
this section owns the shape of each row. A member a table calls optional is
omitted when it has no value; every other member is always written, an empty
array or string when there is nothing to say.

Diff and update-policy output share the context's `{name, mode}` object.
They name the selected input separately as `selectedRevision`.

### History object

| Member | Shape | Present |
| --- | --- | --- |
| `context` | object with the resolved context `name` and `mode` | always |
| `selectedRevision` | string | always; empty when the context has no input |
| `currentOperation` | string | when the index names a current operation |
| `coverage` | string | always; `linked-records-only` or `linked-records-filtered` |
| `operations` | array of [linked operation](#linked-operation) rows | always |
| `desiredSelections` | object, [desired selections](#desired-selections) | always |
| `invocations` | array of [journalled command](#journalled-command) rows, in sequence order | always |
| `invocationHorizon` | number, the oldest retained command; an earlier sequence reads as compacted | always |
| `contradictions` | array of strings, each a contradiction the [journal](../state-reconciliation.md#context-journal) or an operation's link to it shows, naming the events and verbs involved; the text result lists them under `Journal contradictions` | when any is found |
| `compacted` | object, [compacted history](#compacted-history) | when a [history compaction](../state-reconciliation.md#compacting-history-after-a-whole-destroy) replaced the operations before the linked ones |

### Compacted history

The checked summary of operations retired before the linked operations.
The text result prints it under "Compacted history" and reports retained
journal entries separately.

| Member | Shape | Present |
| --- | --- | --- |
| `cycles` | number of compactions folded into it | always |
| `operations` | number of operations it replaced | always |
| `since` | string, UTC RFC 3339 creation time of the oldest replaced operation | always |
| `through` | string, the completed whole destroy it was taken over | always |
| `updated` | string, UTC RFC 3339 time of that destroy's last write | always |
| `lingering` | array of [lingering holding](#lingering-holding) rows | always |

### Lingering holding

| Member | Shape | Present |
| --- | --- | --- |
| `block` | string, the block that held it | always |
| `kind` | string, its object kind | when it names one |
| `object` | string, its object | when it names one |
| `life` | string, `retained`, `leaving` or `abandoned` | always |
| `operation` | string, the whole destroy that left it | always |

### Desired selections

| Member | Shape | Present |
| --- | --- | --- |
| `coverage` | string, `selection-receipts` or `no-input` | always; `no-input` when the context has recorded no selection |
| `used` | number of receipts the context holds | always |
| `limit` | number, `contexts.MaxSelectionReceipts` | always |
| `selections` | array of [desired selection](#desired-selection) rows, newest first | always |
| `nextCursor` | string, the value of `--cursor` | when older receipts remain |

The page size, the cursor and its refusal belong to
[reading operation history](../state-reconciliation.md#reading-operation-history);
`--cursor` is a [`history` flag](commands.md#command-and-flag-catalog).
The text result prints the cursor as the command to repeat.

### Desired selection

| Member | Shape | Present |
| --- | --- | --- |
| `sequence` | number, the receipt's position | always |
| `previous` | string, the revision the selection replaced | always; empty on the first receipt |
| `revision` | string, the revision it chose | always |
| `recorded` | string, UTC RFC 3339 time | always |
| `hasLinkedOperation` | boolean, whether a listed operation froze `revision` | always |
| `networkDescriptionsReplaced` | number of replaced `Network.spec.description` values, or `null` when no comparison was recorded | always |

### Journalled command

One admission of the [context journal](../state-reconciliation.md#context-journal).

| Member | Shape | Present |
| --- | --- | --- |
| `sequence` | number, the admission's sequence | always |
| `verb` | string, the journalled verb | always |
| `phase` | string, `finalization` | on a recovered finalization attributed apart from its command |
| `actor` | `{uid, login}`, the verified invoking account | always |
| `build` | string, the build that admitted it, with `(modified)` when marked | always |
| `confirmation` | string, `interactive`, `unattended` or `not-required` | always |
| `floor` | string, the staged destroy floor | when one was selected |
| `stages` | array of the `--stage` names | when stages were selected |
| `until` | string, the `--until` add-on instance | when one was named |
| `clusters` | array of cluster names | when clusters were selected |
| `machines` | array of Machine names | when Machines were selected |
| `preparation` | object, [invocation preparation](#invocation-preparation) | when `verb` is `prepare` |
| `authorizations` | array of `{kind, target}`, `target` absent for the whole plan | when any was given; never a value |
| `outcome` | string, an [invocation outcome](#invocation-outcomes) | always |
| `started` | string, UTC RFC 3339 time of admission | always |
| `finished` | string, UTC RFC 3339 time of the terminal event | when one exists |
| `operations` | array of operation ids the command registered, continued, finalized or attempted | always |

### Invocation preparation

| Member | Shape | Present |
| --- | --- | --- |
| `command` | string, the preparing command | always |
| `targets` | array of target names | always |
| `preparePrerequisites` | boolean | always |

### Linked operation

| Member | Shape | Present |
| --- | --- | --- |
| `id` | string, the operation id | always |
| `verb` | string, `apply` or `destroy` | always |
| `state` | string: `running`, `paused`, `failed`, `unknown` or `done` | always |
| `frozenRevision` | string, the revision the operation froze | always |
| `created` | string, UTC RFC 3339 time | always |
| `updated` | string, UTC RFC 3339 time | always |
| `previousPublished` | string, the operation the index published before it | always; empty on the first registration |
| `source` | string, the operation being removed or used as a source | when recorded |
| `replaces` | string, the removal operation this one replaces | when recorded |
| `predecessor` | string, the previous apply this one extends | when recorded |
| `restores` | string, the staged destroy this apply restores | when recorded |
| `stage` | `{floor, clusters, objects}`, with `clusters` present for a cluster scope and `objects`, beside an empty `floor`, for an object seed | on a staged destroy |
| `build` | string, the build that registered the operation | when recorded |
| `planDigest` | string, the verified digest of the operation's frozen plan | always |
| `blocks` | array of [block history](#block-history) rows | always |

### Block history

| Member | Shape | Present |
| --- | --- | --- |
| `id` | string, the block id | always |
| `position` | integer, its one-based place in the frozen plan | always |
| `description` | string, the frozen step description | always |
| `state` | string: `pending`, `running`, `failed`, `unknown` or `done` | always |
| `attempts` | array of [attempt](#attempt) rows, attempts and resolutions as numbered | always |

### Attempt

| Member | Shape | Present |
| --- | --- | --- |
| `number` | number, the attempt's number | always |
| `resolution` | number, the resolution observation's number | on a resolution row |
| `duringRemoval` | boolean, `true` | when a destroy made the observation |
| `proof` | string, `declared` | when a destroy settled the step without reading its target |
| `invocation` | number, the [journalled command](#journalled-command) that ran it, printed `compacted` in text below `invocationHorizon` | when one is recorded |
| `phase` | string: `running`, `observed` or `start-uncommitted` | always |
| `outcome` | string: `changed`, `unchanged`, `failed`, `canceled`, `unknown` or `abandoned` | when `phase` is `observed` |
| `effect` | string: `no-effect`, `partial`, `completed`, `inconclusive` or `unknown` | when `phase` is `observed` |
| `failureCode` | string, the recorded failure's code | when recorded |
| `build` | string, the attempt or resolution build, with `(modified)` when marked | when recorded |
| `started` | string, UTC RFC 3339 time | always |
| `updated` | string, UTC RFC 3339 time | always |

`running` is a record published before its effect; `observed` holds the
durable outcome; `start-uncommitted` is a `running` record published ahead of
its block cursor, which proves only an interrupted start before the effect.

### Coverage values

| Value | Where | Meaning |
| --- | --- | --- |
| `linked-records-only` | `coverage` | The operations are those the walk reaches by links from the current operation; no native field is observed. |
| `linked-records-filtered` | `coverage` | The linked history was read and verified before applying the operation or failed-attempt filter. |
| `selection-receipts` | `desiredSelections.coverage` | The page lists recorded receipts. |
| `no-input` | `desiredSelections.coverage` | No input was ever selected. |

### Invocation outcomes

The text result prints each outcome as written.

| Outcome | Meaning |
| --- | --- |
| `outcome-unrecorded` | The command was admitted, no terminal event exists, and its admission was still held, or could not be tested, at read time: it is running, or its liveness is unknown. |
| `interrupted` | The command was admitted, no terminal event exists, and no process held its admission at read time. An area without event locks uses [later lifecycle admissions](../state-reconciliation.md#context-journal) as interruption evidence. |
| `succeeded` | The call ended with its operation done. |
| `paused` | The call ended with its operation paused. |
| `failed` | The call returned an error that was not a cancellation, with its operation not unknown. |
| `canceled` | An interrupt, cancellation or deadline ended the call. |
| `unknown` | The call ended with its operation unknown, or with no done operation to prove. |

## Diagnostic taxonomy and order

Diagnostic codes are stable machine identifiers. A code is registered in
exactly one place: the [stop catalog](stops.md#catalog) when a declared stop
raises it, such as `lifecycle.start-power` when initial machine power cannot be
proved, which fires with its row's remedy when its raiser gives none; otherwise
this table. `TestDiagnosticCodesMatchOutputSpec` holds the two lists together. Include an object identity
only when its kind and name form a valid API identity; malformed names are
reported through the source coordinates and `$.metadata.name` field without
repeating unbounded authored text. This table lists every code production code
emits outside a declared stop, and nothing else. A code is a literal or a value
the test can follow, or the test fails.

| Code | Meaning |
| --- | --- |
| `input.not-found` | A required input path does not exist. |
| `input.not-directory` | A required directory input is not a directory. |
| `input.symlink` | An input or managed path violates the link policy. |
| `input.read` | An input cannot be safely read. |
| `input.limit` | A documented resource limit was exceeded. |
| `input.secrets-directory` | A warning: a [skipped `secrets` directory](../api/input.md#discovery) holds YAML, which discovery never reads; its source names the directory. |
| `yaml.syntax` | YAML is malformed or is not valid UTF-8. |
| `yaml.duplicate-key` | A mapping repeats a key. |
| `yaml.alias` | An anchor, alias, or merge key is present, on a value or a mapping key. |
| `yaml.tag` | A YAML node, a mapping key included, uses an unsupported or forbidden tag. |
| `yaml.shape` | A document is not a mapping, or a mapping key that carries no anchor, alias, merge, or forbidden tag is not a string. |
| `api.version` | `apiVersion` is missing or unsupported. |
| `api.kind` | `kind` is missing or unsupported. |
| `api.field` | A field is unknown at its exact schema location. |
| `api.type` | A field has the wrong YAML scalar or collection type. |
| `api.required` | A required value other than `apiVersion` or `kind` is absent. |
| `api.value` | A scalar or collection value is invalid. |
| `api.duplicate` | An object or unique collection value is duplicated. |
| `api.reference` | A typed reference is unresolved or has the wrong target type. |
| `api.invariant` | A cross-field or cross-object rule is violated. |
| `api.selection` | Environment selection excludes an otherwise discovered authored object. |
| `api.deferred` | Valid authored state declares inactive operational semantics. |
| `api.unrealized` | A warning: valid authored state declares something this build admits but no capability realizes, so lifecycle planning refuses it with `plan.object-unsupported`; it names the path and the tracking item ([admitted but unrealized](../api.md#admitted-but-unrealized)). |
| `api.unverified` | A warning: an admitted name only the node confirms, an agent-path `ethernet` one that must be its [kernel name](../openshift-clusters.md#node-networking). |
| `cli.usage` | Arguments or flags do not match this contract. |
| `cli.not-implemented` | The command is defined but its application use case is not available. |
| `render.publish` | A rendered artifact could not be safely published: its directory or file is unusable, exists as a non-regular file, or overlaps the input. |
| `runtime.encode` | A trustworthy result could not be encoded. |
| `runtime.tool` | A comparison program `diff --tool` names could not be started. |
| `runtime.interrupted` | An operating-system interrupt canceled the command. |
| `runtime.canceled` | The supplied context was canceled without an interrupt. |
| `runtime.deadline` | The supplied context deadline expired. |
| `runtime.privilege` | Invoking identity, sudo authorization, or the elevated process boundary could not be verified. |
| `runtime.internal` | An unexpected failure escaped a typed boundary. Interactive and helper entry points catch a panic and return exit 1 with a fixed safe summary and a random `reference` in the message; the panic value and stack are discarded. Structured output keeps one diagnostic document. |
| `context.configuration` | Context setup is invalid or attempts an unsupported backend change. |
| `context.input` | The context has no desired-state revision; import one with update. |
| `context.state` | Context state does not permit the requested local transition. |
| `context.unsafe-delete` | Required ownership or recovery evidence prevents deletion. |
| `context.orphaned` | A completed deletion abandoned objects the context owned, which are no longer managed. |
| `secret.store` | Confidential material cannot be safely read, generated, written, rotated, or deleted. |
| `secret.declaration` | A secret name or declaration is invalid, unresolved or duplicated. |
| `secret.source` | The declared source or its parameters do not permit the operation, or stored material no longer matches the declaration. |
| `secret.part` | A secret part is missing, not applicable, out of bounds or unusable by its consumer. |
| `secret.input` | Secret input or material is invalid, or a requested secret, version or binding has no usable material. |
| `secret.key-shared` | Two distinct `sshKeyPair` Secrets a binding pins hold one key although their roles require different keys. |
| `secret.output` | An elevated reveal would write secret material to a standard output that sudo's I/O log records, or that log's policy is unproved. |
| `secret.store.uninitialized` | The configured secret store is not initialized. |
| `secret.store.implementation` | The secret store implementation is unconfigured, unavailable or incompatible. |
| `secret.store.key-unavailable` | The secret store key or unlock session is unavailable. |
| `secret.held` | A binding holds this Secret as effect material or an apply still registering may name the binding. The remedy names the destroy that releases the binding. |
| `secret.store.conflict` | Secret storage changed, a confirmation was declined or could not be asked, the context is not ready, or publication or cleanup failed. The [certainty and message](../secrets.md#results-and-failures) describe the outcome. |
| `secret.store.corrupt` | Stored secret state is invalid, incomplete or not attributable. |
| `secret.store.crypto` | Secret encryption randomness or key material is unusable. |
| `secret.store.limit` | A secret material, input, metadata or recovery bound was exceeded. |
| `artifact.catalog` | An artifact registration, its source, its pin or a reservation prevents the requested action. |
| `media.store` | Media identity, integrity, import, publication, or deletion failed. |
| `install.foreign-media` | Warning: installer removal left foreign media and its BMC trust unchanged. It names only the media origin when known. |
| `provided.kept` | Warning: a destroy released the [provided-host record](../managed-os.md#provided-host-records) of one provided Machine and kept the settings it names; it lists each setting key with its value before Bootwright and now, never restore bytes, and changes no block's state. |
| `preflight.failed` | One or more required readiness checks definitely failed. |
| `preflight.unknown` | Readiness includes unknown or pending checks and no definite failure. |
| `controller.unsupported` | The setup host, dependency combination or acquisition route is not qualified. |
| `controller.identity` | Required controller binding or verified host evidence is missing or contradictory. |
| `controller.state` | Retained setup evidence is incomplete, contradictory or no longer valid. |
| `controller.conflict` | Another setup or context protects a shared prerequisite or holds its coordination boundary. |
| `controller.install` | A local controller prerequisite action definitely failed. |
| `controller.uninstall` | Controller uninstall refused before an effect, or a removal it ran did not complete. |
| `controller.untested-release` | Informational: the host's release is outside the releases this build was tested on; setup checks its floors and continues. Never a refusal. |
| `controller.added-set-overflow` | Informational: the install record cannot hold the set of packages Bootwright added, so setup records none and uninstall keeps every host package. Never a refusal. |
| `controller.loader-preload` | Informational: `/etc/ld.so.preload` is not empty, so it loads libraries into every process, root dnf runs included; setup continues. Never a refusal. |
| `controller.runtime-retention` | Informational: after a setup, a controller runtime a running command holds was kept ("kept: 3 runtimes (1 in use)"), or older runtimes and wheels could not all be removed; the next setup retries. Never a refusal and never changes the setup's outcome. |
| `controller.unknown` | A local controller prerequisite action has an unresolved effect outcome. |
| `adapter.output-redacted` | The lifecycle runner removed lent Secret material from retained adapter output. A run reports the first match by Secret name as an attempt warning or an event in its available private log. |
| `kubevirt.access-unrevoked` | A warning a block's attempt, a power command or a power or media reading reports when the return of a KubeVirt host access it was lent could not delete the per-lend Secret its token is bound to; it names the host cluster, the Secret and the lifetime that still bounds the token, and a later lend sweeps the Secret once that lifetime has passed ([lent KubeVirt access revocation](../substrates.md#lent-kubevirt-access-revocation)). Never a refusal, and it changes no block's state. |
| `trust.identity` | SSH identity is missing, changed, contradictory, or not authorized. |
| `access.denied` | Delegated session admission could not prove a matching grant or the required access boundary. |
| `access.policy` | A session access policy failed validation, the installed document is invalid, or its deletion was not confirmed. |
| `access.unavailable` | An applicable access request lacks required local access metadata or an available credential artifact. |
| `access.unproved` | A revealed credential was kept from an effect never proved complete, so the access it grants was not proved; a warning. |
| `access.target` | Explicit access cannot resolve one exact authorized target. |
| `access.handoff` | An explicit access descriptor cannot be safely resolved or encoded. |
| `access.credential` | A Machine's SSH access names a password credential the operator reveals and types; written before the connection. |
| `access.copy` | A Machine copy failed preflight, streaming or publication; names the Machine, closed cause and recovery action. A lost publication acknowledgement reports unknown. |
| `access.exit` | One of several concurrent SSH sessions returned a nonzero status, or its client could not start (status `255`); a warning written after every session ended, naming the Machine and the status. |
| `cluster.not-applicable` | A cluster command does not apply to the selected cluster's kind. |
| `machine.power` | A power transition was refused before it ran, or its confirmation could not be answered. |

A command context that needs a narrower code adds its row with the code's
first emission. A namespace alone is not a fallback code. New codes may be
added; an existing code keeps its meaning.

Diagnostics are sorted by:

1. Normalized source path.
2. Document index, line, and column.
3. Code.
4. Object `apiVersion`, kind, and name.
5. Field path.
6. Message.
7. Severity and remediation.
8. Cause, recovery, and certainty.

Within a sort key, unavailable values sort first. Unsourced diagnostics follow
sourced ones in the same remaining order. An `apply` or `destroy` that
registered its operation and then failed is the exception: its diagnostics keep
the engine's order, its warnings, then each block's causes in frozen plan
order, then the operation's own, so the last one reads as the consequence of
those before it. JSON and human modes share membership and order. Two diagnostics are
duplicates only when every present or absent member is equal.

## Private operation logs

An invocation in the [catalog's run-nothing set](commands.md#command-and-flag-catalog)
leaves nothing behind, as [filesystem and artifact safety](../security.md#filesystem-and-artifact-safety)
states. Every `validate` and every lifecycle preview (`--dry-run`) creates no
cache, temporary file, state record or log. Other render commands create only their declared
artifacts. Preflight, local setup, sensitive export, and access handoff allocate
no lifecycle identity or log. Setup uses its
[private recovery receipt](../controller.md#publication-and-interrupted-setup),
separate from the lifecycle receipt and operation logs, and keeps what its
dnf printed in a [setup run](#setup-run-output) and nothing
else. Only lifecycle effects and unknown-effect resolution use the operation,
block, and attempt log tree of the log root; a
[bounded run](#bounded-run-output) retains what its own adapter printed and
nothing else.

Managed operations write their logs beneath the log root,
`/var/log/bootwright`, in the tree the [log root](../contexts/log-root.md#layout)
owns with its modes, how it is created, and the retention of operation logs;
the log root is never part of the store, so no path here is relative to the
state root. State reconciliation owns
`<operation-id>`, `<block-id>`, and attempt numbers, and Workspace owns
`<context-name>`. Their safe
grammar, allocation, collision, and crash-gap rules are defined by
[state reconciliation](../state-reconciliation.md#durable-identities-and-private-paths).
Creation is exclusive beneath a held, verified directory handle and never
follows a link or overwrites unrelated content.

`operation.jsonl` contains bounded normalized operation summaries. Each effect
or resolution attempt has one separately identified log. Raw callback bytes,
terminal escapes, environment dumps, command lines containing sensitive values,
secret values or digests, and content protected by an adapter's `no_log`
equivalent are forbidden. The log marks the first dropped event immediately and any further drops
when it closes. Each marker counts the events dropped since the previous
marker of that opening. A reopened log that already reached its byte bound
keeps its earlier markers.

An `attempt-NNNNNN.output` beside an attempt log retains what that adapter
process printed on its own standard output and error, raw and unparsed. It
exists for every run that printed anything, not only for one that ended without
a complete result: the structured events say which groups settled, never what
the adapter did inside them, so a run that succeeded is as worth reading as one
that failed. Keeping material out of a retained run is the adapter's own
obligation, discharged where the material is used under the
[`no_log` rule](../security.md#logs-output-and-diagnostics). The lifecycle runner
substitutes `[redacted:<secret>/<part>]` for matched lent material in newly
retained output. It uses an anonymous marker when the label could reproduce lent
material, including with adjacent output, and ends retention if a marker cannot
safely follow. When a write ends with a possible partial match, the runner holds that
suffix until the next bytes resolve it or the run ends. The file is appended to while the run produces it,
within a bounded delay, so a run that wedges is readable before it ends rather
than only once it stops. That
requires the adapter process to be launched so that it does not withhold its own
output, because a tool that buffers until it exits defeats the retention
whatever this side does. Output is published once 8 KiB is pending or one
second after the first byte still pending, whichever comes first, and a
publication that fails is retried a second later while the run lasts, so its
final bytes are visible within a second of the area accepting them even when
the adapter produces nothing more. The run's end, interrupted or not,
publishes what remains before its attempt log records the file. The file is bounded and truncated at its limit without an inline
marker, or sooner where the context's operation log area holds
`operationstore.MaxContextLogBytes`, which leaves no file once nothing fits
beneath it. It is troubleshooting material only: nothing reads it back for a
decision, only [`bootwright logs`](#reading-and-following-logs) presents it, it is never product output, ownership evidence or a continuation cursor, and its attempt log
records the file by name with the bytes it holds and whether the bound cut it
short. Neither retaining it nor failing to ever changes the outcome the
operation records.

The operation log and required attempt log exist before the corresponding
effect or resolution observation. A create, append, flush, or finalize failure
stops admission of new work, requests cancellation, and returns `engine.log-unmaintained`.
Its effect-state and log-fault transitions depend on the available positive
evidence and follow
[state reconciliation](../state-reconciliation.md#plan-and-execution) exactly.
Logs are troubleshooting material, never ownership evidence or a continuation
cursor.

Human output names the operation's own log directory as a `Logs` field, giving
its path on this host rather than one relative to the log root, because the
point of naming it is that an operator can open it. It is named twice: once
before the first effect runs and so before every row under `Progress`, so the
work can be followed while it happens, and once after the terminal summary, so
it survives in the scrollback. A check that precedes registration precedes the
field as well, because the directory belongs to an operation that does not
exist until the check admits it. Both name the same directory, which is where a
run still in flight is writing; that directory and its files are private to
`root`, so reading them is a privileged action. Each `Logs` field is followed by
a `Follow` field, aligned with it as one group, naming the
[`logs`](#reading-and-following-logs) command that reads what the field names:
`bootwright logs --context <name> --follow` while the operation is `running`,
and once it settled `bootwright logs --context <name> --operation <id>`,
pinned to that operation so old scrollback never names a newer one. No field
is named `Read`. JSON `logs` names safe paths
relative to the log root, such as
`contexts/<context-name>/operations/<operation-id>/operation.jsonl`, and lists
created paths once: operation log first, then blocks in frozen plan order, effect
attempts in numeric order, each attempt's retained adapter output directly
after its own log, and their resolution attempts in numeric order.

### Bounded run output

A [bounded operation](../cli.md#machine-power-operations) registers no lifecycle
operation, so it has no attempt log for its adapter's output to sit beside. It
keeps exactly one file, `contexts/<context-name>/runs/run-NNNNNN.output`
beneath the log root, holding what that adapter printed on its own standard
output and error, raw and unparsed. It writes no structured log, because it
publishes no events, and it publishes no evidence, ownership or continuation:
a run is never an operation, and nothing resumes, continues or is resolved
through one.

The file is created exclusively, under the log root's
[numbering, modes and retention](../contexts/log-root.md#bounded-runs), once
the controller admits the run's private Python runtime and before the adapter
runs, so the path an operator is given exists whether or not the run reaches
its result. Its content is retained while the run produces it, under the same
[`no_log` rule](../security.md#logs-output-and-diagnostics), so a retained run
carries no material. It is cut at
`operationstore.MaxAdapterOutputBytes` without a marker. Once the file exists,
neither retaining its content nor failing to changes what the run reports. An
adapter failure that its output explains points its remediation at the run's
`Logs` file, which `bootwright logs --context <name> --run run-NNNNNN` reads, as
an attempt's points at the output beside that attempt's log. A
[reading](../cli.md#resource-inspection-and-explicit-access) names no retained
output, so it keeps none: it creates no run file, discards what its adapter
printed and points no remediation at output.

Human output names the run's own file as the same `Logs` field, before the
adapter runs and again after the result, for the same reason an operation names
its log directory twice, each time with a `Follow` field of `bootwright logs
--context <name> --run run-NNNNNN`, plus `--follow` while the run is in flight.
A batch's table keeps its `LOGS` column alone, and `--run` reads each file.
Naming it first is what a refused run depends on, because a
run that fails reports a diagnostic instead of a result. JSON `logs` names the
retained file relative to the log root, as an operation's logs are named. A JSON invocation
reports no progress, so a run that fails once the controller admits its private
Python runtime, which is where human output first names the file, names
the file in its failure envelope: `result` is `null` and `logs` lists the file
beside the diagnostic, whether the adapter refused or the run was interrupted,
canceled or past its deadline. A batch of several Machines whose runs failed
with diagnostics keeps the [result](#machine-results) of the runs it admitted
beside them, but one interrupted, canceled or past its deadline has a `null`
`result` and lists every admitted run's file. A run that fails before that
admission lists none, as its human output names no file, and keeps none: the file is
created only once the runtime is admitted, so a refused admission, such as a
native package transaction holding its lock, or an interrupt, cancellation or
deadline that lands first leaves no unnamed file behind. A run whose file cannot be created, held or made durable fails before its
adapter runs, names no file and removes any file it created, even when
interrupted; [log root](../contexts/log-root.md#bounded-runs) owns the
mechanics.

### Setup run output

An executing `install` registers no lifecycle operation and selects no context, so the
dnf it runs has neither an attempt log nor a context's run area to sit beside.
A confirmed setup first creates an output of its own in the log root's `controller/`
directory and keeps exactly one file there:

```text
/var/log/bootwright/controller/install-NNNNNN.output
```

`NNNNNN` is six digits, numbered upward from `000001`. The
[log root](../contexts/log-root.md#setup-output) owns its numbering, modes,
byte bound, admission and retention: only the newest outputs are kept, and the
oldest is removed before a new one is created. The file is created
exclusively beneath the held `controller/` log directory handle, never through a link
and never over an existing name. It exists before dnf
starts and keeps dnf's standard output and error, raw and unparsed, while it
runs. It is truncated at its bound without a marker. Like every retained
output it is troubleshooting material only: the receipt never names it and
nothing reads it back for a decision; only `bootwright logs` presents it.

A dry run and a no-op setup create no output. Neither creating, writing nor
removing one ever changes a setup outcome or its receipt: an output that cannot
be created or written leaves dnf's output discarded, exactly as a setup kept
none; what an output's name admits, and the refusal of an unsafe entry, are the
[log root](../contexts/log-root.md#setup-output)'s.

Human setup output names the file on this host as the same `Logs`
field, once before dnf starts and once with the result, for the reason an
operation names its log directory twice, each time with a `Follow` field of
`bootwright logs --install=install-NNNNNN`, plus `--follow` before dnf finishes. A dry run's JSON output starts nothing, so
no `logs` member names it.

### Reading and following logs

`bootwright logs` is the one reader of the retained logs. It is privileged as
`status` is, reads what the [log root](../contexts/log-root.md) holds and
never writes. Its [flags and refusals](commands.md) select one of three things:
a context's operation, the current one unless `--operation` names another, as
events, or with `--raw --step` one step's newest retained output, `--attempt`
naming one attempt and `--resolution` selecting its resolution output; a context's bounded run, `--run`; or the host's
setup, `--install` for the newest or `--install=install-NNNNNN`. `--step <number|id>` keeps one step's
events. A number selects a one-based position in the frozen plan unless
it exactly names a frozen ID. Position selection requires a readable plan. The default text output writes a UTC date line before the
first timed event and whenever the date changes. Events with no usable stamp
print no date. `--detail full` prints each time as UTC RFC 3339 with fixed
millisecond precision. Structured output retains the stored stamp.

**Event lines.** An event is `HH:MM:SS  <block>  <event>  <detail>`: the
record's UTC time, its block or `-`, the event and its detail, separated by two
spaces, never wrapped. Block and event columns align to the widest shown, and a
follow aligns the block to the widest frozen block id and leaves the event
unpadded. The operation log's `opened` reads `opened`, detail `<verb> <id>`;
an attempt or resolution log's `opened` reads `started`, detail `attempt N` or
`attempt N resolution M`; a `group` event's detail starts with its group; a
truncation marker reads `truncated`, `N records dropped`; a line that is no
log record reads `unreadable`, `a line of <path> is not a log record`; both
print time `-`. Everything else prints as recorded. Log records carry UTC RFC 3339 stamps cut to milliseconds. A zero fraction
is omitted. The reader accepts canonical UTC stamps, including earlier
whole-second stamps. The merge compares each file's next event by parsed time.
Ties go to the operation log, then blocks in frozen plan order (by name when
no plan survives), attempt and resolution. Lines in one file keep their
written order. A missing attempt log adds nothing; a missing operation
log refuses `logs.not-found`.

**Following.** `--follow` pins the operation it resolved and never follows
`current`. It prints the merged history, then the last 10 complete lines of the
newest output of each block the records hold `running`, and then once a second
reads what was appended: the operation log's events, then each block in frozen
order, its events before its output, a new attempt or a block that starts
running picked up as it appears, and a block that started and settled between
two polls still has its output for that attempt streamed once, then flushed. A
`--run` or `--install` follow streams the whole file. It ends with exit `0`, after
draining what was written, when the operation leaves `running`; when it is no
longer the context's current operation, checked at every poll, with no
warning; or after two
polls in which no `apply` or `destroy` holds the context although the operation
still reads `running`, with the `logs.detached` warning on standard error and
the command that continues it. An operation that is not current, or was not
running, when the follow starts ends it after the history. A bounded run
follow ends once the command presents its result and releases the output lock.
A setup follow ends when its writer releases the file. The non-blocking lock
test releases at once: a follow takes no lease, and an
install starting at the instant a setup is probed is refused as
[busy](../contexts.md#storage-locking-and-publication).

When an operation, plan or block record cannot be read, event and raw
output readings use retained block directories in name order. They show
`-` for verb and state and include `logs.records-unreadable` with the
original record diagnostic. A follow requires the records to decide when
to end, so it returns the original diagnostic.

### Native tool logs

Installer image construction and milestone waits record
the controller path of the OpenShift installer's `.openshift_install.log` before
the native command. Ceph cluster apply and destroy name the bootstrap
Machine and the default host-wide `/var/log/ceph/cephadm.log` location.
Bootwright shows both locations as tool log notices in human progress and
records them as `tool-log` events.

Operation `--follow` includes both installers' supported live progress with
Bootwright events and adapter output. Use `--operation` and `--step` to
select the operation and step. A run or install
follow still reads only its own stream.

When the current attempt reports the OpenShift log, the reader opens the
controller path derived from that block's frozen plan. The reader follows no
symlink and admits only a singly linked, root-owned regular file beneath the
[private hosted root](../contexts.md#hosted-root). It pins the file and its
size, then rechecks the current operation before reading from it.
Each poll checks for a newly created or replaced file. The reader examines at
most the last 64 KiB of unread bytes each poll, outside the root lock. It
shows no more than the last ten matching lines on initial attachment. Each
update is prefixed `[<block>/openshift-install]`. The reader shows only fixed
descriptions of recognized progress, warnings and errors from the current
attempt's time window. An absent or unsafe file does not stop operation follow.

The active Ceph bootstrap adapter projects its own subprocess output into
fixed progress events over its existing pinned SSH call. The reader prints
those events as `[<block>/cephadm]` lines. A dropped progress frame does not
change the native result. The reader never uses a progress event as evidence
of completion. The reader does not open a network
session or read the host-wide Ceph file. Neither stream copies native text,
which can contain credentials. The underlying files remain available to
operators with access to their respective hosts.

**Busy polls.** Each read, initial or a poll, takes the shared root lock
without waiting, opens its files under it and reads their bytes after releasing
it, so a command that needs the exclusive root lock waits for that short hold
and a follow never makes another command fail, except `uninstall`,
which refuses at once while anything holds the store, and the setup probe's
instant above ([locking](../contexts.md#storage-locking-and-publication)). An initial read
that finds the lock busy refuses `context.busy`; a busy poll is skipped, and
60 consecutive busy polls refuse `context.busy`, exit `1`.

**Lines.** Lines split on LF and lose one trailing CR. A partial line waits for
its LF and is written when the follow ends; a followed line past 16 KiB is cut
there and its rest dropped.

**Text output.** Every line, event or output, passes through the safe display
escaper even into a pipe: backslash, tab, CR and LF print as `\\`, `\t`, `\r`
and `\n`, other control characters as `\uNNNN` and invalid UTF-8 as `\xNN`, so
output cannot drive the terminal. With `--raw`, `--run`, `--install` and a follow,
each output line is prefixed `[<block>] `, `[run-NNNNNN] ` or `[install-NNNNNN] `.
The exact bytes leave only through the structured export or the file itself.

**Structured output.** JSON and YAML write one document whose envelope `logs` is
`[]`. Events: `context`, `operation`, `verb`, `state` and `events`, each
`{time, block, attempt, resolution, event, group, detail}`, with block `""` and
attempt `0` for operation-log rows. Raw, run and install: `source` (`kind` of
`attempt`, `run` or `install`, with the operation, block, attempt, resolution, run
or install it names), `path` relative to the log root, `bytes`, `truncated` for
an attempt's output alone, and `output`, the export `{mediaType, encoding,
content}` of the exact bytes, encoded as the [export rule](#json-output) says. `--follow`
with either format is a `cli.usage` refusal, as is `--follow --raw`.

**Exit and diagnostics.** `0` when rendered or a follow ended; `1` for
`logs.not-found`, `context.busy`, an unsafe log file (`context.state`) or a
failed write to standard output; `2` for usage; `130` for an interrupt, which
stops only the reader. `logs.not-found`, `logs.detached` and `logs.truncated`
are in the [stop catalog](stops.md#catalog).

## Multi-machine presentation

Under the [Go/Ansible boundary](../architecture.md#go-and-ansible-responsibility-boundary),
Bootwright consumes bounded structured events and does not forward or parse
Ansible prose, banners, recap, color, callback formatting, play names, or task
names as managed-operation output.

A multi-machine presentation group is a domain-owned step frozen into a plan
block; its identity, description, Machine target set, order and outcome meaning
follow the [stage contract](../state-reconciliation.md#stages-and-the-pause-boundary).
It is presented as a [sub-step](#long-running-progress) of its block: its frozen
description is the detail of the block's running row, and only a group the
frozen block declares advances the block's completion when it settles. A group
never settles as a row of its own, adds no result row and appears in no JSON
result, so event arrival, parallelism, retry and callback batching cannot alter
the frozen order of the result that follows. Per-Machine group results, with
their exception rows, aggregate precedence and JSON `groups`, are
[deferred](../deferred/cli-access-and-rendering.md#multi-machine-group-results).

Grouping is presentation only. Concurrency, retry, stop, replay, durable
evidence, and continuation belong to
[state reconciliation](../state-reconciliation.md); an adapter cannot infer or
alter them.

## Compatibility

Command paths, positional grammar, global and local flag names, shorthands,
accepted values, defaults, precedence, conflicts, prompt boundaries, stream
assignments, exit meanings, status meaning, diagnostic codes, structured field names
and types, sensitive/raw boundaries, log references, and machine-grouping rules
are public contracts. A new optional field, enum value, warning, default, or
stricter validation can break an exhaustive consumer and requires compatibility
review.

Help and diagnostic wording may be clarified only when syntax, code, safe
location, object, field, meaning, and next action remain unchanged. Authored and
effective-state compatibility is governed by [the API contract](../api.md).

## Catalog purge

The purge report lists names in sorted order. Each entry has `name`, `action`,
`referencedBy` and `reservedBy`. The last two fields list the context names
in sorted order. Action is `would delete` for a selected dry-run entry,
`deleted` for a selected entry after success, or `retained` when its references
protect it. An empty catalog has an empty `entries` array. Text output warns
when `--force` includes entries that contexts may need again.
