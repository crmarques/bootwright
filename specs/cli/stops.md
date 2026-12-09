# Stop catalog

Read with [CLI output](output.md#diagnostic-taxonomy-and-order) and
[attempt outcomes](../state-reconciliation.md#attempt-outcomes).

A stop is a declared diagnostic of a Bootwright command, an error or a warning.
For an `apply` or `destroy` it is a way the verb ends without completing: a
refusal, a failed effect, an unproved outcome, a pause or an interruption. Each
is declared once, beside the code that raises it, as a
`diagnostics.Stop`, and is one row of this catalog. Its code is the
diagnostic's `code`; this catalog registers it, and the
[diagnostic registry](output.md#diagnostic-taxonomy-and-order) does not list it
again. [`bootwright explain`](commands.md#command-and-flag-catalog) prints
the catalog, or one row with `--code`. A row's certainty names the worst a
firing of its code may leave; an `apply`, `destroy` or `diff`
[exit status](../cli.md#lifecycle-exit-status) names what one firing did. A firing's message is composed where it is raised; its remedy defaults
to the row's when the raising code has none. The
[stop vocabulary](#stop-vocabulary) says what an attempt records when a stop
fires inside it. A stop's remedy follows the [remediation rule](output.md#json-output). Codes not yet moved onto a declared stop remain in the registry, and
`TestEveryLifecycleDiagnosticIsBuiltFromADeclaredStop` counts them in a ledger
that only shrinks.

A stop may also declare how far a failed removal reaches
(`diagnostics.Stop.Confinement`, with the reason it holds): `none`, `target`
or `target-access`. Every stop of certainty `none` and cause `target` raised
at the block, adapter-run or removal-phase level declares one, so each such
stop is reviewed rather than left unclassified. Only a stop of certainty
`none` and cause `target`, whose firing changed nothing outside its target and
leaves no shared state in doubt, declares `target`. `target-access` marks a
refusal of a Machine's own access, which a keep-going destroy may defer
([keep-going removal](../state-reconciliation.md#keep-going-removal)).
[Removal admission](../state-reconciliation.md#keep-going-removal)
uses that attestation after the failure is recorded. Other stop metadata
cannot establish that independent work may continue. These stops, and no
other, declare `target`:

- `erase.machine-running`
- `firewall.foreign-service`
- `firewall.inactive`
- `firewall.record-refused`

`TestEveryCatalogedStopIsComposedAndExplained` compares this list with the
declared stops.

## Stop vocabulary

| Field | Values |
| --- | --- |
| Level | where the stop ends the verb: `context`: the context as a whole, its records or its selection; `operation`: the whole operation, before any block runs or as it ends; `removal-phase`: one phase of a removal; `block`: one block; `attempt`: one attempt of a block; `resolution`: the observation that resolves an unknown attempt; `adapter-run`: one run of an adapter |
| Certainty | `none`: nothing began; `possible`: an effect may have begun and be partial, and the Recovery names what converges it; `unproved`: the effect must be observed before anything else starts; `owed`: the effect is complete and its bookkeeping is not; an adapter that ended without proving its postcondition is `unproved`, unless its capability's retry converges without observing first, which its remedy says |
| Cause | where the stop's reason lies, while the Recovery says what the operator changes: `input`: the authored input or the invocation; `environment`: the host, network or service Bootwright depends on, which the Fault names; `target`: the Machine, cluster or service acted on; `concurrency`: another command or process holds what this one needs; `build`: this executable, or the build that froze the records; `records`: the context's records are missing, unreadable or contradict one another; `bound`: a documented bound was exceeded; `interrupt`: an interrupt ended it; `deadline`: a deadline ended it; `defect`: a defect of Bootwright; `unclassified`: below |
| Fault | for an `environment` cause, what failed: `dns`: a name did not resolve; `unreachable`: nothing answered; `timeout`: no answer came within its bound; `certificate`: a TLS identity did not verify; `credential`: a credential was refused; `proxy`: a proxy refused or failed; `storage`: a store lacked space or refused a write; `host-key`: an SSH host key was unproved or changed |
| Recovery | the operator's next action, and whether the context's records survive it: `repeat`: run the same command again unchanged, and the records survive; `fix-then-repeat`: correct what the remedy names on a target, host or environment without changing the input, then run the command again, adjusted as the remedy names, and the records survive; `change-input`: change the input the remedy names, then run the command again, and the records survive; `other-verb`: first run the other command the remedy names, such as `destroy`, a continuation of another operation or a discovery stage, and the records survive for that command to read; `wait`: run the command again once the other command or process the message names ends, and the records survive; `authorize`: run the command again with the confirmation or authorization the remedy names, and the records survive; `registering-build`: run the command the remedy names with the build that registered or froze the records, and the records survive for that build alone; `abandon-context`: the records cannot continue as they are, so only deleting the context remains, because Bootwright supports no [restore](../contexts.md#format-and-restore-boundary) of its records; `none`: no Bootwright command recovers the stop, so the operator reports the defect or acts outside Bootwright as the remedy names, and the records survive |

`unclassified` is the cause of a stop the code that raises it cannot yet
attribute, such as a role task that failed without naming a declared reason.
A row's Recovery names the first step its Remedy asks. Every value of a catalog
column is defined here.

An engine stop also declares its typed exits, in order, each of a closed kind:
`repeat`, `run` (naming the command it starts), `observe`, `staged-destroy`,
`destroy`, `abandon`, `unregistered`, `wait`, `registering-build`,
`fix-target`, `change-input`, `authorize`, `delete-context` or `defect`. Its
Recovery is the projection of its first exit: `run`, `observe`,
`staged-destroy` and `destroy` project `other-verb`, `abandon` and
`unregistered` project `authorize`, `fix-target` projects `fix-then-repeat`,
`delete-context` projects `abandon-context` and `defect` projects `none`; every
other kind projects the Recovery of its name. A stop that changes nothing and
whose only exit repeats the same command has a cause that moves by itself
(concurrency, interrupt, deadline, environment or target), so no exit set
returns to the same stop (`TestEveryStopExitIsAdmitted`). A raise site replaces
an engine stop's declared Remedy only when the stop is a variable row
(`TestOnlyAVariableStopTakesARaiseSiteRemedy`), and a variable row whose remedy
names another exit raises it with that exit. A raised diagnostic carries its
exits, never in its JSON; `status` offers a refused verb's exit from them
alone, never from the remedy's words: `delete-context` as the deletion the
context guard admits, and no step for the others. The
[accepted terminals](../state-reconciliation.md#accepted-terminals) and
[defect stops](../state-reconciliation.md#defect-stops) tables list every
`abandon-context` and `none` row.

When a stop fires inside an apply or
destroy attempt, the attempt records the cautious join that
[attempt outcomes](../state-reconciliation.md#attempt-outcomes) defines: a
failure whose stops include one of certainty `unproved` records `unknown`,
whether its capability or the engine's own effect inside the attempt raised
it, any other failure `failed`, and an attempt the invocation's cancellation
interrupted `canceled`, whatever its stops say. A stop a capability raises when
the proof of a finished run refuses is `unproved`, unless it is a declared
retry boundary: a stop of certainty `possible`, raised only once every effect
of its run has returned and is journaled, whose attempt records `failed` so
its retry converges without an observation first. These stops, and no other,
are retry boundaries:

- `artifact.certificate-mismatch`
- `service.certificate-mismatch`

A stop raised both before an effect and after one is split into two codes,
the one raised before any effect of certainty `none`.

An adapter-run stop a declared reason raises is selected by that reason, and an
optional detail, a closed token, only fills its message; neither is the stop's
Cause. For managed-OS installation and the host firewall,
`installation.DetailRefusal` renders the detail.

## Code naming rule

A code is `<subject>.<situation>`. The subject is what the operator acts on:
`context`, `operation`, `apply`, `destroy`, `plan`, `input`, `adapter`, `host`,
or a capability noun such as `ceph`, `erase`, `libvirt`, `kubevirt` or
`vsphere`; never a Go layer such as `engine`, `records`, `operations`,
`runner` or `lifecycle`. The situation is an adjective or participle, optionally
after the noun it qualifies, ending in one suffix of a closed list, each with
one meaning, and names no mechanism:

| Suffix | Meaning |
| --- | --- |
| `-busy` | another command or process holds what the code's subject needs |
| `-changed` | a fact the records froze no longer holds |
| `-missing` | something the subject needs is absent |
| `-unproved` | an effect or identity could not be proved |
| `-refused` | the subject refused the request |
| `-damaged` | records or objects exist but cannot be read as they must |
| `-unsupported-build` | another build froze what this build cannot continue |
| `-unhealthy` | a native health check names an owned object |
| `-unready` | an observation completed and proved a declared readiness check failing |
| `-shadowed` | a broader route the host holds covers an owned network |
| `-unrevoked` | lent access outlived its return |
| `-redacted` | Bootwright removed secret material from retained output |

The relayed adapter warnings, whose codes a stored attempt keeps, follow the
rule now (`TestRelayedWarningCodesFollowTheNamingRule`); the rest of the
catalog moves to it in one rename. Under the
[development policy](../project.md#design-priorities-and-non-goals) a code is
renamed without an alias.

## Catalog

Each section below holds the stops one Go package declares.
`TestTheOperatorStopReferenceMatchesGoDeclarations` with `-update` refreshes
the rows and the operator stop reference from those declarations.

## Adapter run stops

The lifecycle runner's stops of one adapter run
(`internal/reconciliation/ansiblerunner`): the refusals that let no adapter
start, and the endings of one that ran. `runner.remote-run-active` is declared
in `internal/reconciliation/lifecycle`, so the remote workers' adapters raise it
too, and the runner lists it ([remote leases](../security.md#process-boundary)).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `runner.result-channel` | adapter-run | none | environment | - | repeat | the result channel the adapter reports on could not be opened, so no adapter ran | repeat the operation |
| `runner.authorization-channel` | adapter-run | none | environment | - | repeat | the channel the runner authorizes effects on could not be opened, so no adapter ran | repeat the operation |
| `runner.not-started` | adapter-run | none | build | - | fix-then-repeat | the qualified adapter process could not start | run bootwright install |
| `runner.channel-retained` | adapter-run | unproved | defect | - | repeat | processes the adapter left behind still held its result channel after it completed | repeat the operation, which observes the effect before anything else starts |
| `runner.output-retained` | adapter-run | unproved | defect | - | repeat | processes the adapter left behind still held its output after it exited | repeat the operation, which observes the effect before anything else starts |
| `runner.exited-before-load` | adapter-run | none | unclassified | - | fix-then-repeat | the adapter exited before it loaded its request, so it performed no effect | read the block's retained output with bootwright logs --raw, then repeat the operation |
| `runner.task-failed` | adapter-run | possible | unclassified | - | fix-then-repeat | a task of the adapter's role failed and no reason the run declares named the failure | read the block's retained output with bootwright logs --raw, then repeat the operation |
| `runner.host-unreachable` | adapter-run | possible | environment | `unreachable` | fix-then-repeat | a host the adapter's role works on did not answer | read the block's retained output with bootwright logs --raw, then repeat the operation |
| `runner.host-lost` | adapter-run | unproved | environment | `unreachable` | fix-then-repeat | a host the adapter's role works on stopped answering after the adapter loaded its request, so an effect may still run there | restore the controller's route to the host, then repeat the operation, which observes the effect before anything else starts |
| `runner.adapter-dns` | adapter-run | possible | environment | `dns` | fix-then-repeat | the adapter could not resolve the network endpoint | restore DNS resolution of the endpoint, then repeat the operation |
| `runner.adapter-unreachable` | adapter-run | possible | environment | `unreachable` | fix-then-repeat | the adapter could not establish or keep a connection to the network endpoint | restore the adapter's route to the endpoint, then repeat the operation |
| `runner.adapter-timeout` | adapter-run | possible | environment | `timeout` | fix-then-repeat | the network endpoint did not answer within the adapter's request budget | restore a timely response from the endpoint, then repeat the operation |
| `runner.adapter-certificate` | adapter-run | possible | environment | `certificate` | fix-then-repeat | the adapter could not verify the network endpoint's certificate | restore a certificate the declared trust verifies, then repeat the operation |
| `runner.adapter-credential` | adapter-run | possible | environment | `credential` | fix-then-repeat | the network endpoint refused the adapter's credential or its access | restore the declared credential and its required access, then repeat the operation |
| `runner.adapter-proxy` | adapter-run | possible | environment | `proxy` | fix-then-repeat | the adapter could not complete the declared proxy connection | restore access through the declared proxy, then repeat the operation |
| `runner.exited` | adapter-run | possible | unclassified | - | fix-then-repeat | the adapter exited with a failure after it loaded its request and named no task | read the block's retained output with bootwright logs --raw, then repeat the operation |
| `runner.result-incomplete` | adapter-run | unproved | defect | - | repeat | a record the adapter wrote broke the result protocol's shape | repeat the operation, which observes the effect before anything else starts |
| `runner.protocol-invalid` | adapter-run | unproved | defect | - | repeat | the adapter wrote a record where the result protocol does not admit it, such as a changed completion of a first apply attempt that published no preparation it must publish | repeat the operation, which observes the effect before anything else starts |
| `runner.authorization-uncertain` | adapter-run | unproved | environment | - | repeat | the runner could not tell whether the adapter received its authorization | repeat the operation, which observes the effect before anything else starts |
| `runner.deadline` | adapter-run | unproved | deadline | - | repeat | the adapter run reached its deadline before it ended | repeat the operation, which observes the effect before anything else starts |
| `runner.stop-unproved` | adapter-run | unproved | environment | - | fix-then-repeat | the adapter run was stopped, but its supervisor did not prove that every process it started ended, so an effect may still run | make sure no process the block's run started still runs on the controller, then repeat the operation, which observes the effect before anything else starts |
| `runner.no-result` | adapter-run | unproved | defect | - | repeat | the adapter ended without a complete result | repeat the operation, which observes the effect before anything else starts |
| `runner.request-invalid` | adapter-run | none | defect | - | none | the frozen adapter request names something the runner refuses to run, so no adapter ran | report the message; plan the operation again with this build |
| `runner.host-key-unbound` | adapter-run | none | input | - | change-input | an SSH placement names no host key its own access binds, so no adapter ran | bind the host's key through its access.ssh.knownHostsRef, then plan the operation again |
| `runner.privilege-unproved` | adapter-run | none | environment | - | fix-then-repeat | a provided lifecycle host did not prove passwordless sudo before the adapter ran | check the SSH connection and the bound account's sudo privileges, then repeat |
| `runner.boundary-unavailable` | adapter-run | none | build | - | fix-then-repeat | the authorized adapter execution boundary is not installed | run bootwright install |
| `runner.unsupported-platform` | adapter-run | none | build | - | none | lifecycle adapters run only on Linux on amd64 | run Bootwright on Linux on amd64 |
| `runner.storage` | adapter-run | none | environment | `storage` | fix-then-repeat | the runner's private storage for an adapter run could not be prepared or proved, so no adapter ran | restore the private directories under /var/lib/bootwright and the run scratch parent, then repeat the operation |
| `runner.scratch-unusable` | adapter-run | none | environment | `storage` | fix-then-repeat | the run scratch directory is not one an adapter may use, so no adapter ran | give the run scratch parent a filesystem that allows execution and is owned by the invoking user alone, then repeat the operation |
| `runner.stale-run` | adapter-run | none | environment | `storage` | fix-then-repeat | an earlier adapter run left a directory the runner could not remove safely | remove each bootwright-run-<n> directory under /run whose lock file no process holds an advisory lock on, such as one where flock -n <dir>/lock true succeeds, with its bootwright-scratch-<n>-* directories under /var/lib/bootwright-staging/runs, then repeat the operation |
| `runner.adapter-running` | adapter-run | none | concurrency | - | wait | another lifecycle adapter, or processes it left, still holds the job lock this run needs | wait for the adapter the message names to end and repeat the command |
| `runner.remote-run-active` | adapter-run | unproved | concurrency | - | wait | a remote worker of this block, or a process it left, still holds the block's lease on a host, so that remote phase could not start | wait for the remote worker on the host the message names to end, then repeat the command; restarting that host also ends it |
| `runner.material-unprepared` | adapter-run | none | records | - | fix-then-repeat | the bound Secret material the run lends could not be prepared, so no adapter ran | repair access to the context's keyring, then repeat the operation; a keyring that is lost or damaged leaves only bootwright context delete --name <context> --purge --allow-orphans |
| `runner.invocation-ended` | adapter-run | none | defect | - | repeat | a run was asked of an invocation that had already ended, so no adapter ran | repeat the operation |
| `runner.output-invalid` | adapter-run | possible | defect | - | repeat | a file the adapter was to produce is not the private regular file the run expects | read the block's retained output with bootwright logs --raw, then repeat the operation |
| `runner.preparation-unrecorded` | adapter-run | unproved | records | - | repeat | the preparation the adapter reported could not be recorded before its effect | repeat the operation, which observes the effect before anything else starts |
| `runner.binding-unavailable` | adapter-run | none | records | - | repeat | a bound Secret the run lends is not available to the attempt or lacks the part it needs, so no adapter ran | repeat the operation, which reopens its Secret bindings |
| `runner.host-key-invalid` | adapter-run | none | input | - | change-input | the SSH host key Secret of a placement is not one known-hosts entry for its host, so no adapter ran | author access.ssh.knownHostsRef on the Machine as one known-hosts entry for its SSH host |
| `runner.automation-mismatch` | adapter-run | none | build | - | repeat | the staged automation does not match this executable's automation, so no adapter ran | rerun the command |

## Engine stops

The lifecycle engine's stops (`internal/reconciliation/lifecycle`): a block
that stopped on its host or on a defect, an attempt that recorded no start, a
removal that would take back state in use, an operation that did not
complete, the consequence of the causes before it, and the refusals of a
decision and its plan before any effect.

### Execution and removal

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `engine.records-full` | block | possible | environment | `storage` | fix-then-repeat | a block stopped because a filesystem holding the context's records or logs had no room | free space, or raise the quota, on the filesystems that hold /var/lib/bootwright and /var/log/bootwright, then repeat the operation |
| `engine.records-read-only` | block | possible | environment | `storage` | fix-then-repeat | a block stopped because a filesystem holding the context's records or logs is read-only | make the filesystems that hold /var/lib/bootwright and /var/log/bootwright writable, then repeat the operation |
| `engine.records-denied` | block | possible | environment | `storage` | fix-then-repeat | a block stopped because a record or log of the context could not be accessed | run the command as the invoking user through its elevation, and check the ownership of the filesystems that hold /var/lib/bootwright and /var/log/bootwright, then repeat the operation |
| `engine.records-device` | block | possible | environment | `storage` | fix-then-repeat | a block stopped because a record or log write met a device error | inspect the filesystems that hold /var/lib/bootwright and /var/log/bootwright (the kernel log names the device), then repeat the operation |
| `engine.escaped` | block | possible | defect | - | repeat | a block stopped on a failure that escaped a typed boundary; its own words are never shown, since they may name a private path | repeat the operation; report the failure if it stops the same way |
| `engine.start-unrecorded` | attempt | none | records | - | repeat | an attempt could not record its start, so it performed no effect | repeat the operation |
| `engine.dependency-unsettled` | attempt | none | defect | - | repeat | an attempt's start was refused because its block is not pending or failed, or a frozen dependency is not done, so it performed no effect | repeat the operation; report it if it stops the same way |
| `lend.undeclared` | block | none | defect | - | none | a capability reads bound material its block does not declare for that read, so the engine lends it nothing | report the message as a defect |
| `apply.unresolved` | operation | unproved | unclassified | - | repeat | the apply ended with an effect whose outcome is unproved | repeat the apply, which observes that effect before anything else starts |
| `destroy.unresolved` | operation | unproved | unclassified | - | repeat | the destroy ended with an effect whose outcome is unproved | repeat the destroy, which observes that effect before anything else starts |
| `apply.incomplete` | operation | possible | unclassified | - | repeat | the apply ended with blocks not done; the diagnostics before it say why | continue the apply once each cause is fixed |
| `destroy.incomplete` | operation | possible | unclassified | - | repeat | the destroy ended with blocks not proved gone; the diagnostics before it say why | repeat the destroy once each cause is fixed |
| `lifecycle.start-power` | operation | possible | target | - | fix-then-repeat | a new apply or destroy could not prove every managed machine, or one an open power intent names, off or absent, or a step's power session could not start a machine | stop or start the named machines as the message says, or restore access to their power state, and repeat the command; for a machine that can never answer again, the orphan-acknowledged context deletion |
| `lifecycle.proof-window-exhausted` | attempt | none | deadline | - | repeat | a step found the proofs it uses expired and unused after this apply had renewed its proof windows twice, so it performed no effect | run bootwright apply --context <context> again; a new apply renews the expired proofs with a fresh budget, and no destroy is needed |
| `lifecycle.power-left-on` | operation | possible | target | - | fix-then-repeat | Bootwright started a machine it found off and could not return it off | stop it with bootwright machine stop --context <context> --name <machine>, or restore its power access and repeat; a destroy may abandon it attended |
| `engine.power-undeclared` | block | none | defect | - | none | an engine path asked to start a machine its step's column does not need on | report the message as a defect |
| `lifecycle.power-intent-taken-over` | operation | none | target | - | none | a warning: a step needed on a machine another operation's open power intent names, read it off, and took the intent over, so this operation returns it off, or keeps it on when its step keeps that machine on | nothing to do; a failed return names lifecycle.power-left-on |
| `destroy.in-use` | removal-phase | none | target | - | fix-then-repeat | a removal would take back state that is still in use, that it could not prove idle, or that its capability refuses by design, so it takes back nothing at that boundary | stop what the message names as in use, or restore access to what it could not read, then repeat the destroy; for a target that can never answer again, the orphan-acknowledged context deletion |
| `apply.serving-unready` | operation | none | target | - | fix-then-repeat | a step this apply would start borrows from a done service step that no longer proves it serves, so the apply started no step that borrows it | repair the named service on its Machine by hand so it serves as its apply left it, then repeat the apply |
| `destroy.access-unproved` | operation | none | target | - | fix-then-repeat | a destroy could not prove first access to a Machine its removal connects to, so it started no removal that needs that access | run the destroy as an operator who administers the named Machine, or abandon a Machine that is gone |
| `destroy.consumer-survives` | removal-phase | none | target | - | fix-then-repeat | a removal would retire what a consumer that outlives it on a kept managed Machine, or that cannot be read or located, still uses, through a produced input, a host-bound host, or a declared service use | keep this context while the consumer runs; a destroy takes back what a consumer uses only when the consumer leaves with owned virtual node Machines the same destroy deletes, or bare-metal Machines it releases after proving them powered off |

### Evidence and finalization

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `apply.produced-input-missing` | block | none | records | - | fix-then-repeat | a block borrows an output its producer has not proved, or no longer offers | complete the producer block, then repeat the operation |
| `engine.recapture-mismatch` | block | possible | target | - | fix-then-repeat | an output a block recaptured presents another identity than the one custody holds | find what replaced the effect the block proved; the context's records name the original |
| `engine.evidence-rejected` | block | possible | target | - | repeat | a block reported success with evidence its capability does not accept | repeat the operation, which observes or retries the block; report the evidence as a defect if it repeats |
| `engine.resolved-unperformed` | resolution | none | target | - | repeat | an observation proved a frozen effect never performed, so the block is failed and retried | repeat the operation, which retries the block |
| `engine.resolved-partial` | resolution | possible | target | - | repeat | an observation left a frozen effect partly realized or a removal's postcondition unreadable, so the block is failed and retried | repeat the operation, which retries the block |
| `destroy.root-reset-unproved` | block | unproved | target | - | repeat | a staged destroy's removal reset the root disks of kept Machines and could not prove one of them blank, so some disks may already be blank | repeat the destroy, which reads each reset again by its mark |
| `destroy.postcondition-unknown` | block | none | target | - | fix-then-repeat | a retried removal read its target again and still could not tell its postcondition, so it performed no effect | restore the target the removal reads, then repeat the destroy |
| `destroy.keep-unreadable` | block | none | target | - | fix-then-repeat | a kept copy of produced access cannot be read whole, so the removal that would delete it did not run | inspect the named path; replace it with a regular file within its bound to keep the access, or move it aside to accept losing it, then repeat the destroy |
| `engine.finalization-incomplete` | operation | owed | records | - | repeat | an operation's effects are complete and its finalization is not | repeat the command, which finishes the finalization |
| `destroy.release-incomplete` | operation | owed | records | - | repeat | the removal completed, and releasing what it owned did not | repeat the destroy to finish it |
| `destroy.unproved-effects` | operation | unproved | target | - | fix-then-repeat | a removal cannot prove what some effects left behind, so it registered nothing | do what each block's diagnostic reports, then repeat the destroy |
| `engine.outcome-unknown` | resolution | unproved | target | - | fix-then-repeat | a block's outcome is still unknown after an observation, for the reason the message names | do what the reason names, then repeat the command to observe the block again |
| `engine.log-unmaintained` | block | possible | environment | `storage` | fix-then-repeat | a required private operation log could not be maintained, so the invocation canceled any step in flight and recorded it unknown, and apply and destroy are refused while the log tree is not writable | make the context's private log tree under /var/log/bootwright writable before repeating the operation |
| `engine.produced-name-invalid` | block | possible | defect | - | none | a block offered produced material under an invalid, repeated or undeclared name, or with no identity, so custody kept none of it | report the message as a defect |
| `engine.edges-moved` | operation | none | build | - | registering-build | this executable orders the operation's steps otherwise than it froze them: a started step waits for a step not done, a step gains, drops or changes an exclusive key, a prerequisite or a throttle, or the fresh dependencies merged with the frozen order make a cycle | continue the operation with the build that registered it |

### Decisions

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `engine.records-contradict` | operation | none | records | - | abandon-context | an incomplete operation holds records that contradict what it started | read the records with bootwright status --context <context>; a fresh destroy naming one --authorize relaxation or --unregistered acknowledgement that the unfinished steps of an incomplete destroy admit and its plan does not hold replaces it, and otherwise the only exit is to delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.other-verb-incomplete` | operation | none | input | - | other-verb | an incomplete operation of the other verb must be continued before another operation | continue or replace the incomplete operation the message names |
| `apply.records-missing` | operation | none | records | - | abandon-context | a completed apply records no completion for blocks it froze, so nothing proves its input applied | take back its frozen plan with destroy, or delete the context with bootwright context delete --name <context> --purge |
| `destroy.records-missing` | operation | none | records | - | abandon-context | a completed destroy records no completion for blocks it froze, so nothing proves their effects removed | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `apply.input-changed` | operation | none | input | - | other-verb | the desired state changed after the apply completed, and it is no addition to it | take back what the context owns with destroy, then apply the changed input |
| `apply.not-an-addition` | operation | none | input | - | other-verb | a changed input over a completed apply adds something an additive apply cannot take | take back what the context owns with destroy, then apply the changed input |
| `apply.prerequisite-lost` | operation | none | records | - | other-verb | a block an addition needs, held by an earlier apply of its lineage, is gone or no longer done | take back what the lineage owns with destroy |
| `apply.nothing-declared` | operation | none | input | - | change-input | the selected Environment declares nothing this executable would create | declare a managed infrastructure service |
| `apply.stage-empty` | operation | none | input | - | fix-then-repeat | the selected stages or the --until instance have nothing to start | repeat the apply with a wider selection |
| `apply.controller-unproved` | operation | none | input | - | fix-then-repeat | the selected stages leave out the controller stage while one of its effects is unproved | repeat the apply with the controller stage added, which observes that effect |
| `apply.target-ownership-missing` | operation | none | input | - | fix-then-repeat | a cluster selection over a frozen plan that records no cluster ownership for one of its blocks | continue the recorded apply by stage, or destroy it and review a fresh apply with --clusters |
| `apply.target-unknown` | operation | none | input | - | fix-then-repeat | a selected target has no block in the plan | inspect the context with status and select a target with planned work |
| `apply.stage-excludes-retry` | operation | none | input | - | fix-then-repeat | the block the operation must retry first is outside the selected stages | repeat the apply with a selection that holds that block |
| `apply.until-unknown` | operation | none | input | - | fix-then-repeat | --until names no add-on instance of the plan | name an add-on instance the plan holds, or repeat without --until |
| `engine.unindexed-records` | context | none | records | - | abandon-context | the context holds operation records or evidence its index names no operation for | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.request-defect` | operation | none | defect | - | none | a capability declared or requested something the engine refuses to compose | report the message as a defect |
| `engine.other-build` | operation | none | build | - | registering-build | this executable cannot prove it would continue or remove the operation as the build that registered it | repeat the command with the build that registered the operation |
| `destroy.inverse-moved` | operation | none | build | - | registering-build | this executable computes another answer than the removal plan froze for which blocks a step's effect leaves with, what a Machine's removal covers, what a host-bound step needs, a step's power need per Machine or its influence, where a step's effects are and what becomes of each, or whether a step is settled by declaration or its check reads its target, for a step's removal phase, order, replay safety or stop step, or for what the original apply's records answer for the step, so it performed no effect | continue or replace the removal with the build that registered it |
| `destroy.inverse-unstated` | operation | none | defect | - | none | a removal step declares an effect outside the closed sets or with no disposition, takes no action of its own while it leaves with the steps that remove its hosts, or takes no action beside an effect it performs or removes, so nothing was registered | report this message as a defect of the build that planned the removal |
| `engine.plan-moved` | operation | none | concurrency | - | repeat | the context changed between the plan and the transition, so nothing was registered | repeat the command to plan from what the context holds now |
| `engine.input-moved` | operation | none | input | - | fix-then-repeat | the context's input is no longer the revision the operation froze | restore the exact input revision the operation froze |
| `engine.binding-lost` | operation | none | records | - | abandon-context | a Secret binding the operation froze is lost, so its material cannot be lent again | delete the context with bootwright context delete --name <context> --purge --allow-orphans, which abandons what it named |
| `apply.target-before-preparation` | operation | none | input | - | other-verb | every step of a selected target waits for the disk inventory of a Machine outside the selection | complete the named machine inventories, or select those Machines too, and review the scoped apply again |
| `apply.until-before-preparation` | operation | none | input | - | other-verb | the add-on boundary --until names cannot be planned before preparation completes | run apply without --until to complete preparation, then select --until |
| `engine.records-damaged` | operation | none | records | - | abandon-context | the context's operation records do not form the lineage or removal the operation needs | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.borrowed-ssh` | operation | none | input | - | fix-then-repeat | a lifecycle operation was given borrowed SSH credentials, which it never uses | remove the SSH override flags and declare Machine access, or use machine enroll for a single-Machine first-access key |
| `engine.confirmation-required` | operation | none | input | - | authorize | the operation needs a confirmation the invocation cannot ask for | repeat the command on a terminal, or with --yes once the plan is reviewed |
| `engine.input-invalid` | operation | none | input | - | fix-then-repeat | an invocation option holds a value the engine refuses | repeat the command with the value the message names |
| `engine.credential-moved` | operation | none | concurrency | - | repeat | a cluster administrator credential changed while its update was decided or pending | repeat the credential update against the current context |

### Staged destroy decisions

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `destroy.stage-selected` | operation | none | input | - | fix-then-repeat | the next operation is a destroy, which accepts no stage selection | repeat the command without --stage and --until |
| `destroy.stage-below-floor` | operation | none | input | - | fix-then-repeat | a step below the floor depends on what a staged destroy from it takes back, so nothing was registered | repeat with the lower stage the message names, or destroy without --from-stage |
| `destroy.stage-keeps-unfinished` | operation | none | records | - | other-verb | a step a staged destroy would keep is not done, so nothing was registered | finish it with apply, take it back with a lower stage, or destroy without --from-stage |
| `destroy.stage-keeps-host` | operation | none | input | - | fix-then-repeat | a step a staged destroy would take back runs on a Machine it keeps, which nothing yet takes such a step back from, so nothing was registered | repeat with the stage or the item the message names, or destroy without --from-stage |
| `destroy.kept-host-stopped` | removal-phase | none | target | - | fix-then-repeat | a staged destroy takes back steps on a kept Machine while it runs, and that Machine was not proved running, so it took back nothing | start the Machine the message names, then repeat the destroy; for a Machine that can never answer again, the orphan-acknowledged context deletion |
| `destroy.stage-other-cluster` | operation | none | input | - | fix-then-repeat | a step of a cluster a staged destroy does not name depends on what it takes back, so nothing was registered | repeat naming the clusters the message names, or destroy without --clusters |
| `destroy.stage-changed` | operation | none | input | - | fix-then-repeat | a later floor than an unfinished staged destroy froze, clusters that do not cover the ones it froze, or any floor over an unfinished whole destroy, would narrow it, so nothing was registered | finish it with the command the message names, or review and take back the whole context with the commands it names |

### Secret updates

An [update member](../state-reconciliation.md#update-member) places a held
Secret's new version in the steps that hold it.

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `engine.update-unfinished` | operation | none | input | - | other-verb | an update that places a held Secret's new version is unfinished, so no apply decision or Secret rebind started before it | run apply, which finishes the update first, then repeat the command |
| `engine.update-moved` | operation | none | concurrency | - | repeat | the context's operation, its updates or a held Secret's current version changed after an apply planned the update of a held Secret, so nothing was registered | repeat the apply, which plans the update again |
| `apply.update-unleafed` | operation | none | build | - | other-verb | a step holds a Secret at a version that is no longer current, and its capability declares no way to place the current one in it, so nothing ran | take back the step with destroy, which releases the version it holds, then apply |
| `destroy.update-unresolved` | operation | none | input | - | other-verb | an update step whose outcome is unresolved holds a Secret its removal reads, so the destroy did not start | run apply, which continues the update forward, then repeat the destroy |

## Engine plan stops

The lifecycle engine's refusals of a plan, a preparation or an authorization
(`internal/reconciliation/lifecycle`).

### Plans, preparations and authorizations

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `apply.kept-block-changed` | operation | none | input | - | other-verb | the selected input or this build would plan a kept step of a trimmed context otherwise | run the destroy the message names, then apply |
| `apply.settle-reads-kept-output` | operation | none | input | - | change-input | the selected input drops a step a staged destroy took back that reads a produced output of a step the context keeps, and no settle revokes that output yet | declare the dropped step again and apply, or take back the whole context with destroy |
| `apply.restore-adds-new` | operation | none | input | - | change-input | the selected input declares a step no staged destroy of the context took back, which a restoring apply never creates | restore without it, then add an add-on instance with the additive apply, or take back the whole context with destroy, then apply |
| `engine.admission-failed` | operation | none | target | - | fix-then-repeat | a check before the first effect found a prerequisite that does not hold | correct what the check names, then repeat the command |
| `engine.admission-unknown` | operation | none | target | - | fix-then-repeat | a check before the first effect could not prove a prerequisite, and an unknown fact never authorizes an effect | make the fact the check names observable, then repeat the command |
| `plan.input-uncompilable` | context | none | input | - | change-input | the context's frozen desired state could not be compiled | repair the input with validate and import it again |
| `plan.input-invalid` | context | none | input | - | change-input | the context's frozen desired state breaks a rule validation states | repair the input with validate and import it again |
| `plan.capability-missing` | context | none | build | - | none | no lifecycle capability of this build plans the selected state | use a build that carries the capability; report it if this build should |
| `plan.deadline-exceeded` | context | none | input | - | change-input | a block's run deadline, derived from its frozen budgets, is past the ceiling its family holds deadlines to, so nothing was registered | declare fewer of the items the message counts for that block, then repeat the command |
| `plan.capability-defect` | context | none | defect | - | none | a capability planned a block it may not plan | report the message as a defect |
| `plan.power-conflict` | context | none | defect | - | none | one step of a plan needs a Machine on and another needs it off in no frozen order, so nothing was registered | report the message as a defect |
| `plan.host-key-unbound` | context | none | input | - | change-input | an SSH placement binds no host key, or reaches the controller where its pinned key does not apply | author access.ssh.knownHostsRef on the Machine the message names |
| `api.host-key-shared` | context | none | input | - | change-input | distinct Machines bind the same SSH host public key | use one Machine per host or give each cloned host its own SSH host key |
| `plan.environment-invalid` | context | none | input | - | change-input | the selected state holds no single Environment naming its controller Machine | repair the input with validate |
| `authorize.unneeded` | operation | none | input | - | fix-then-repeat | --authorize names a token the plan does not require or a relaxation that changes nothing, or an --unregistered that acknowledges nothing | repeat the command without that --authorize |
| `authorize.missing` | operation | none | input | - | authorize | the plan has consequences no --authorize grants | review the plan, then repeat the command with the authorization it names |
| `authorize.stale` | operation | none | input | - | authorize | an --authorize digest names steps the plan no longer holds, or an unattended run binds none | review the plan, then repeat the command with the digest it prints |
| `authorize.rebind-invalid` | operation | none | input | - | fix-then-repeat | an --authorize rebind names a Secret the operation cannot rebind | repeat the command naming each rotated access credential once as --authorize rebind=<secret> |
| `prepare.refused` | operation | none | input | - | fix-then-repeat | a preparation cannot start or advance over the context's current operation or input | finish or take back the current operation, or restore the input the preparation recorded |
| `prepare.unsupported` | operation | none | build | - | none | this executable registers no preparation for the requested owner | use a build that registers the preparation |
| `authorize.relaxation-changed` | operation | none | input | - | fix-then-repeat | an operation continues only under the relaxations its plan froze, and the invocation names others | continue it naming the relaxations its plan froze, or replace it with a fresh destroy |
| `authorize.relaxation-unattended` | operation | none | input | - | authorize | an unattended destroy or apply names a relaxation only an operator's confirmation accepts (abandon=, powered-off=, erase=<machine>:retain waiving a Ceph disk no declared erase covers, or rollback= adopting another apply's provided-host records), so nothing was registered | run the command in a terminal without --yes and confirm the plan |
| `destroy.abandon-unsafe` | operation | none | input | - | fix-then-repeat | an abandonment names a Machine with a guarding part or a declared erase, or whose root disk this destroy keeps while steps that cannot be abandoned still take back what they placed on it, so nothing was registered | repeat the destroy without that abandonment once the Machine can boot |
| `status.basis-moving` | context | none | concurrency | - | repeat | status read the context twice and the current operation records moved during both reads | repeat status to read the current state |
| `diff.basis-moving` | context | none | concurrency | - | repeat | a warning: the context's records moved twice while a records-only diff read them, so the comparison may join two of their states | repeat the diff once the running operation settles |
| `diff.context-moved` | context | none | concurrency | - | repeat | the context changed while diff read it | repeat the diff |
| `plan.controller-order` | context | none | input | - | change-input | a block the controller stage waits for runs only after that stage | place the object the message names where the controller stage need not wait for it |
| `plan.removal-unavailable` | context | none | input | - | change-input | a destroy of what this apply would build would refuse on what its request freezes, so nothing was registered | declare the field the message names, then apply again |
| `plan.reservation-key-too-long` | context | none | input | - | change-input | a host reservation key would exceed its bound once keyed by the SSH host it is placed on | reach the Machine by a shorter address, or give the reserving service a shorter name |
| `plan.host-key-unreadable` | context | none | input | - | change-input | the SSH host key Secret of a Machine binds no readable host key, so the reservations placed there cannot name the host it pins | author access.ssh.knownHostsRef on the Machine as one known-hosts entry for its SSH host |
| `plan.socket-conflict` | context | none | input | - | change-input | two services of the context would listen on one socket of a host | give one of them another bind address or port |
| `plan.template-value` | context | none | input | - | change-input | a composed request holds a template delimiter or a key ansible-core reserves, which no adapter may take as data | remove it from the desired-state values, import them, then plan again |
| `plan.object-unsupported` | context | none | build | - | change-input | this executable cannot realize a selected object, for the reason the message names, so nothing was registered | remove the object this executable cannot realize, or use a build that supports it |

## Engine credential, controller and warning stops

The lifecycle engine's other stops (`internal/reconciliation/lifecycle`): the
refusals of a cluster credential or sign-on update and of the controller host,
and the warnings the engine reports.

### Credentials and the controller host

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `engine.credential-unapplied` | operation | none | input | - | other-verb | an administrator credential update names a cluster no completed apply installed and proved | complete the cluster's apply before updating its credentials |
| `engine.credential-cluster-unknown` | operation | none | input | - | change-input | an administrator credential update names a cluster the context does not select | bootwright cluster info --context <context> lists the selected clusters |
| `engine.credential-login-inapplicable` | operation | none | input | - | change-input | a credential update names a login the cluster does not have | bootwright cluster info --context <context> --name <cluster> shows its logins |
| `engine.credential-external-cluster` | operation | none | input | - | change-input | an administrator credential update names an external cluster, whose credentials its own administrator keeps | update the credentials through the external cluster's administrator |
| `engine.credential-custody-unproved` | operation | none | records | - | other-verb | the custody of a cluster administrator credential is missing, unproved or invalid, so its update changed nothing | leave the credential as it is: Bootwright supports no restore of its custody, so only bootwright destroy --context <context>, which takes back the entire context and not only this cluster, followed by a new apply issues a new one |
| `engine.credential-update-pending` | operation | none | records | - | other-verb | an administrator credential update was left pending, so custody holds no credential proved current | finish the retained update with bootwright cluster update-admin-creds --context <context> |
| `engine.credential-preparation-invalid` | operation | none | target | - | fix-then-repeat | the cluster's read-only preparation of an administrator credential update was not proved or returned no valid update, so nothing changed | check the cluster's original administrator account |
| `engine.credential-update-unproved` | operation | possible | target | - | repeat | the adapter that updates a cluster administrator credential ended without proving the update | repeat bootwright cluster update-admin-creds --context <context> to finish the retained update |
| `engine.sign-on-unapplied` | operation | none | input | - | other-verb | a sign-on suspend or resume names a cluster whose sign-on no completed current apply realized | complete the cluster's apply before suspending or resuming its sign-on |
| `engine.sign-on-cluster-unknown` | operation | none | input | - | change-input | a sign-on suspend or resume names a cluster the context does not select | bootwright cluster info --context <context> lists the selected clusters |
| `engine.sign-on-external-cluster` | operation | none | input | - | change-input | a sign-on suspend or resume names an external cluster, whose sign-on its own administrator keeps | change the sign-on through the external cluster's administrator |
| `engine.sign-on-absent` | operation | none | input | - | change-input | a sign-on suspend or resume names a cluster no apply of the context gave a single sign-on | bootwright cluster info --context <context> --name <cluster> shows the cluster's sign-on |
| `engine.sign-on-suspension-damaged` | operation | none | records | - | other-verb | the context's sign-on suspension record is unreadable or names another block or request, so nothing ran | run bootwright destroy --context <context>, which takes back the Ceph cluster with its data and leaves the damaged record with its operation, then apply again |
| `engine.sign-on-moved` | operation | none | concurrency | - | repeat | the context's operation, input or sign-on suspension changed while a suspend or resume was decided, so nothing ran | repeat the command against the current context |
| `engine.controller-unprepared` | operation | none | environment | - | fix-then-repeat | this host has no completed controller setup, so nothing ran | run bootwright install |
| `engine.controller-unbound` | operation | none | records | - | fix-then-repeat | the context is not bound to the controller host it runs on, so nothing ran | run bootwright install to record the controller binding and host evidence |
| `engine.controller-other-host` | operation | none | target | - | fix-then-repeat | this host is not the controller host the context is bound to, or the recorded binding does not match it, so nothing ran | run the command on the host the context is bound to |
| `engine.runtime-unprepared` | operation | none | environment | - | fix-then-repeat | the controller runtime for this build is not prepared on this host and could not be rebuilt, so nothing ran | run bootwright install |
| `engine.client-not-installed` | block | none | target | - | fix-then-repeat | a controller client the work needs is not installed by the context's controller stage, so nothing ran | apply the context's controller stage, then repeat the command |
| `engine.wiring-missing` | context | none | defect | - | repeat | this build was wired without a part the command needs, so nothing ran | repeat the command; a repeated failure is a Bootwright defect to report |

### Warnings

Warnings the engine reports, or relays from an adapter's completed result.
They carry the row's code and the raiser's remedy, end no verb and emit no
default remedy, `cause` or `recovery`; their Level, Certainty, Cause and
Recovery cells are shown by `explain` alone.

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `plan.consumer-outlives-destroy` | operation | none | target | - | change-input | a warning that a consumer runs on a managed Machine a destroy of this context will neither delete nor release, so that destroy will refuse before registration; or that a provided host keeps using what that destroy removes, which the destroy freezes as a retained line and every invocation's preview and result name again | run the consumer on Machines this context deletes or releases, or keep this context while the consumer runs |
| `plan.access-outlives-destroy` | operation | none | target | - | change-input | a warning that a destroy withdraws custodied access while the effect it opens stays, such as a released bare-metal cluster's kubeconfig and console password, or withdraws an entry whose producer it does not hold, the withdrawal consuming data-loss; or that the keyring cannot list custody, so the completion refuses until it reads again | export the access with the command the warning names before confirming, or keep this context while it is needed; for an unlisted keyring, restore it as the warning says before the completion |
| `destroy.machines-left-running` | operation | none | target | - | none | a warning that a destroy started Machines for a hosted removal and completed without stopping them again | stop the Machines the message names before a new apply or destroy |
| `ceph.unhealthy` | block | none | target | - | none | a warning: a read-only Ceph observation reported a health check naming a pool or filesystem | resolve the health check through the Ceph cluster |
| `ceph.unready` | block | none | target | - | none | a warning: a read-only Ceph observation completed with checks that kept the block from ready | resolve the checks the message names through the Ceph cluster |
| `libvirt.network-shadowed` | block | none | target | - | none | a warning: a libvirt host apply admitted a main-table route broader than a managed network's | narrow the route the message names on the libvirt host |
| `controller.outdated-client` | operation | none | build | - | other-verb | a warning: an apply's controller stage proved a client below this build's minimum, which a settling apply and a removal keep running | take the apply back with destroy and apply again to install this build's default client, or keep the build that applied it |
| `apply.inventory-pending` | operation | none | input | - | other-verb | a warning: a scoped apply freezes no step that waits for the disk inventory of a Machine outside its selection | none needed; a later apply adds those steps for review once machine discover or a plain apply completes the inventory |
| `apply.edges-kept-frozen` | operation | none | build | - | other-verb | a warning: this executable orders a started step of the lineage differently, and the step keeps the edges its apply froze | none needed; to take the new order, take the step back with destroy and apply again |

## Machine power stops

The Machine power and media eject capability's stops (`internal/machine/power`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `power.request-invalid` | adapter-run | none | input | - | fix-then-repeat | the power request names a verb or context the command does not take, so nothing was sent | repeat the command with a supported verb and context |
| `power.identity-changed` | adapter-run | none | target | - | fix-then-repeat | the management controller answers as another system than the identity the apply this context holds proved, so no power request was sent | the refusal names the recovery command the recorded operation admits |
| `power.evidence-mismatch` | adapter-run | possible | defect | - | repeat | the power or eject evidence names another request, Machine or survey, or a state the command cannot name | repeat the command; report the message if it stops the same way |
| `power.unproved` | adapter-run | unproved | target | - | repeat | the management controller did not prove the power or media state the command asked for | read the power state again with bootwright machine list --context <context> --power-status, then repeat the command |
| `power.controller-media-held` | adapter-run | none | target | - | other-verb | the host was not proved powered off or free of virtual media, so no management-controller restart was sent | stop the Machine or prove the media is unused before ejecting it, then repeat the controller restart |

## Disk discovery stops

The managed OS disk discovery capability's stops (`internal/managedos/diskdiscovery`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `discovery.unconfigured` | block | none | defect | - | none | disk discovery runs without compiled state or one of the readers and sources it depends on | report the message as a defect |
| `discovery.request-invalid` | block | none | defect | - | none | the frozen disk discovery request names something its adapter cannot run, so no adapter ran | report the message as a defect |
| `discovery.unsupported` | context | none | input | - | change-input | the Machine or the artifact server it names cannot host a disk discovery boot | use a controller-local HTTPS artifact server and full or certificate BMC verification |
| `discovery.machine-installed` | context | none | target | - | change-input | the Machine already has installation ownership, so booting it for discovery would disturb that installation | retain the existing installation or remove it through its recorded lifecycle first |
| `discovery.prerequisites-missing` | context | none | input | - | other-verb | the controller and infrastructure setup a discovery boot needs is not applied | bootwright machine discover --context <context> --name <list> --stage controller --dry-run |
| `discovery.refinement-refused` | context | none | input | - | change-input | a change after preparation reaches beyond the disk-selection fields that may follow it | keep prepared ownership unchanged and update only the disk-selection fields |
| `discovery.records-missing` | block | none | records | - | abandon-context | the records a disk discovery builds on hold no inventory, proof or identity the block names | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `discovery.records-mismatch` | block | none | records | - | none | a recorded disk inventory or attempt names another Machine, request or execution than the block froze | retain the original inventory and resolve its ownership before preparing another |
| `discovery.records-conflict` | block | none | records | - | none | more than one owned disk inventory competes for one Machine | retain one inventory and resolve the ownership of the others |
| `discovery.inventory-missing` | context | none | input | - | other-verb | the Machine has no completed disk discovery for its current policy and media | run bootwright machine discover --context <context> --name <machine> with --stage controller |
| `discovery.inventory-stale` | context | none | input | - | change-input | an owned inventory belongs to a different discovery request | declare the recorded discovery settings again or review removal of the current lifecycle ownership before discovering again |
| `discovery.root-unprovable` | context | none | input | - | change-input | the recorded inventory cannot prove the protected disks and exactly one eligible root | inspect the recorded inventory and correct the protected storage claim or root match named by the refusal, then update the context |
| `discovery.evidence-mismatch` | block | unproved | records | - | repeat | the disk discovery evidence names another contract or request than the block froze | repeat the operation, which observes the discovery again |
| `discovery.incomplete` | block | unproved | target | - | repeat | the disk discovery adapter ended without proving its inventory and the cleanup of its boot | repeat the operation, which converges the discovery boot |

## Physical erase stops

The physical erase capability's stops (`internal/managedos/physicalerase`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `erase.unconfigured` | block | none | defect | - | none | the physical erase capability runs without compiled state or a collaborator it needs | report the message as a defect |
| `erase.custody-unavailable` | block | none | defect | - | repeat | a physical erase was asked to run without durable removal receipt custody, so nothing began | continue the original destroy through the lifecycle engine |
| `erase.records-missing` | block | none | records | - | abandon-context | the original apply or removal records the physical erase rests on are missing or do not prove it | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `erase.evidence-mismatch` | block | possible | records | - | abandon-context | an erase receipt or waiver names another machine, MAC set or preparation than the records froze | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `erase.receipt-incomplete` | block | unproved | target | - | repeat | the erase evidence does not prove every byte its method erases or the withdrawal of its custody | continue the same removal |
| `erase.machine-running` | adapter-run | none | target | - | fix-then-repeat | the machine is running, so the offline erase inserted no media into it and did not boot it | stop the machine, then repeat the destroy |
| `erase.target-mismatch` | adapter-run | none | target | - | fix-then-repeat | the controller answers as another system, or the machine reports other hardware, than the apply proved, so the erase stopped before it acted | correct the controller or the hardware, then repeat the destroy |
| `erase.controller-unanswered` | adapter-run | none | environment | `unreachable` | fix-then-repeat | the management controller did not answer the system read, so the erase stopped before it acted | restore the controller's access, then repeat the destroy |
| `erase.controller-refused` | adapter-run | possible | target | - | fix-then-repeat | the management controller refused a virtual-media, boot or power request of the erase | correct its cause through the BMC, then repeat the destroy |
| `erase.controller-deadline` | adapter-run | possible | deadline | - | fix-then-repeat | the management controller did not complete a phase of the erase within its time bound | restore the controller's responsiveness, then repeat the destroy |
| `erase.poweroff-unproved` | adapter-run | possible | target | - | fix-then-repeat | the machine did not power off after its erase receipt was acknowledged, so its erase media was not ejected | stop the machine, then repeat the destroy |
| `erase.worker-failed` | adapter-run | possible | target | - | fix-then-repeat | the RAM erase worker stopped without a complete receipt, so no target is proved erased | stop the machine, then repeat the destroy |
| `erase.worker-unreachable` | adapter-run | possible | environment | `unreachable` | fix-then-repeat | the controller did not reach the RAM erase worker within its wait, so no target is proved erased | check that the controller reaches the worker's address, then repeat the destroy; when the worker never answers because the erase image's network did not come up, release the machine without erasing its disks |
| `erase.foreign-worker` | adapter-run | possible | target | - | fix-then-repeat | the host answering at the worker's address is not this removal's RAM erase worker, so its receipt was not accepted | look at the BMC console and boot order, then repeat the destroy |
| `erase.receipt-timeout` | adapter-run | possible | deadline | - | fix-then-repeat | the RAM erase worker did not report a complete receipt within the erase deadline | stop the machine, then repeat the destroy |
| `erase.custody-mismatch` | adapter-run | none | records | - | fix-then-repeat | the private erase custody on the execution host belongs to another request or differs from what the removal recorded, so it was not used | inspect the custody on the execution host, then repeat the destroy |
| `erase.boot-media-mismatch` | adapter-run | none | environment | - | fix-then-repeat | the installer image the apply pinned is missing from the media store or no longer matches, so no erase image was built | restore the image with bootwright catalog media add, then repeat the destroy |
| `erase.image-build-failed` | adapter-run | none | build | - | fix-then-repeat | the erase image could not be built from its pinned installer image within its time bound, so the machine was not booted | check the execution host's free space and tools, then repeat the destroy |
| `erase.install-network` | adapter-run | none | input | - | authorize | the frozen boot network is not one the erase image can raise, so no erase image was built and the machine was not booted | release the machine without erasing its disks |
| `erase.install-unbooted` | block | none | build | - | repeat | the removal plan froze an erase of a machine whose installation never booted its installer, so nothing was erased | repeat the destroy, which replaces the removal with one that erases nothing |
| `erase.relaxation-inapplicable` | operation | none | input | - | fix-then-repeat | an erase relaxation names a block that is no removal erase, a method other than metadataClear or retain, or one that changes nothing, so nothing was registered | repeat the destroy without that --authorize |

## Mirror fill stops

The mirror fill capability's stops (`internal/infrastructureservices/mirrorfill`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `mirror.planning-input-missing` | operation | none | defect | - | none | the mirror capability was built without an input its plan reads, so it planned nothing | report the message as a defect |
| `mirror.request-invalid` | block | none | build | - | registering-build | the frozen mirror request is not one this build can run, so no adapter ran | destroy it with the build that applied it |
| `mirror.unconfigured` | block | none | defect | - | none | the mirror capability runs without an adapter or helper it needs, so no adapter ran | report the message as a defect |
| `mirror.adapter-unproved` | block | unproved | target | - | repeat | the mirror adapter ended without proving its postcondition | repeat the operation, which observes the mirror again |
| `mirror.evidence-mismatch` | block | possible | records | - | repeat | the mirror evidence names another request or version than the block froze, or lies outside its bounds | repeat the operation, which observes the mirror again |
| `mirror.drift` | resolution | possible | target | - | fix-then-repeat | the mirror holds content its frozen request does not name in that place | restore the mirror to what its frozen request names, then repeat the operation |
| `mirror.client-unselected` | operation | none | input | - | change-input | the controller stage selects no oc client for the release the mirror host copies | set the cluster's release version to one this build installs |
| `mirror.skopeo-missing` | adapter-run | none | target | - | fix-then-repeat | the mirror host has no working skopeo, so its images were not copied | install the skopeo package on the mirror host, then repeat the apply |
| `mirror.digest-mismatch` | adapter-run | possible | target | - | fix-then-repeat | a digest the mirror host read is not the one this build pins, so the fill stopped | verify the origin and the route to it, then repeat the apply |
| `mirror.release-incomplete` | adapter-run | possible | target | - | fix-then-repeat | the image mirror lacks the release or one of its components after the copy | verify the free space of the mirror's storage, then repeat the apply |
| `mirror.origin-unreachable` | adapter-run | unproved | environment | `unreachable` | fix-then-repeat | the mirror host could not read content from its origin | give the mirror host a route to the origins, then repeat the apply |
| `mirror.signature-unverified` | adapter-run | none | target | - | fix-then-repeat | no signature of the release verified with a declared signer for its digest and identity, so the mirror host copied nothing | declare the release publisher's current key as a TrustedSigner the cluster names, or correct the release, then repeat the apply |
| `mirror.registry-configuration` | adapter-run | none | target | - | fix-then-repeat | a registries.conf.d drop-in on the mirror host configures the registry the release verification reads, which skopeo reads beside the run's own configuration, so the mirror host verified and copied nothing | remove the quay.io entries from the drop-in on the mirror host, then repeat the apply |
| `mirror.unreadable` | adapter-run | unproved | target | - | fix-then-repeat | the mirror host could not read the image mirror with its credential and trust anchor | verify the Registry is ready and answers its credential, then repeat the apply |
| `mirror.files-foreign` | adapter-run | none | target | - | fix-then-repeat | the artifact mirror holds an entry no recorded manifest names, so nothing in it was pruned or removed | move the entry the message names out of the mirror, then repeat the operation |

## vSphere substrate stops

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `vsphere.machine-unproved` | block | unproved | target | - | repeat | vCenter could not prove the requested Machine identity, devices or state | restore access to the original vCenter and Machine and repeat the operation |
| `vsphere.machine-refused` | block | none | records | - | fix-then-repeat | the recorded vCenter Machine receipt or its operation does not admit the operation, so no adapter ran | continue the operation that recorded the VM receipt; when none of this context can, delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `vsphere.machine-in-flight` | block | unproved | target | - | wait | a creation of the Machine's VM queued or begun since its apply recorded its intent has not ended in vCenter, so neither its absence nor a new creation is proved | wait for the vCenter creation task to end, then repeat the operation |
| `vsphere.machine-creation-unrecorded` | block | unproved | target | - | fix-then-repeat | vCenter no longer holds the creation event of the Machine's VM, so Bootwright cannot prove the VM and its disks are its own and removes nothing | review the VM in vCenter, remove or rename it there, then repeat the operation |
| `vsphere.machine-history-unread` | block | unproved | target | - | fix-then-repeat | vCenter did not list, within one bounded read, the creation events and tasks of the Machine's folder and template since its apply recorded its intent, so neither the VM's absence nor its ownership is proved | grant the principal System.View and System.Read on the VM folder and template, or wait until fewer tasks run there, then repeat the operation |

## KubeVirt substrate stops

The KubeVirt substrate's stops (`internal/substrate/kubevirt`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `kubevirt.context-invalid` | operation | none | input | - | change-input | the lifecycle context's name is not a valid identity, so no KubeVirt request was derived | name the context with a valid lowercase identifier |
| `kubevirt.name-unsafe` | operation | none | input | - | change-input | a Machine's name cannot be used as a host identifier, so no KubeVirt request was derived | rename the Machine |
| `kubevirt.nic-network-kind` | operation | none | input | - | change-input | a NIC names a segment that is not a Localnet or bridge network, so no KubeVirt request was derived | select a ClusterUserDefinedNetwork or NetworkAttachmentDefinition segment for the NIC |
| `kubevirt.plan-without-state` | operation | none | defect | - | none | the KubeVirt capability was asked to plan without compiled desired state | report the message as a defect |
| `kubevirt.unconfigured` | block | none | defect | - | none | the KubeVirt capability runs without its adapter, so nothing ran | report the message as a defect |
| `kubevirt.access-uncustodied` | block | none | defect | - | none | the access of a host cluster was asked for outside an operation that holds its custody, so none was lent | report the message as a defect |
| `kubevirt.ownership-unavailable` | block | none | defect | - | none | the operation that owns a KubeVirt machine's VirtualMachine is not known to its run, so no adapter ran | report the message as a defect |
| `kubevirt.evidence-unencodable` | block | none | defect | - | none | evidence or a pin the KubeVirt capability composed cannot be encoded | report the message as a defect |
| `kubevirt.proof-unrecorded` | block | none | records | - | fix-then-repeat | the proof of the host cluster a Machine is realized on is not recorded for the operation, so no adapter ran | run the apply again so the provider's proof precedes its Machines |
| `kubevirt.host-changed` | block | none | target | - | fix-then-repeat | the host cluster a provider now reaches is not the one its VirtualMachine was realized on, so no adapter ran | restore the host cluster the Machine was realized on, or destroy and apply again |
| `kubevirt.outcome-unusable` | adapter-run | unproved | defect | - | repeat | the KubeVirt adapter reported no outcome the capability can use | repeat the operation, which observes the effect again |
| `kubevirt.evidence-mismatch` | block | unproved | records | - | repeat | the KubeVirt evidence names another request, VirtualMachine or cluster than the block froze | repeat the operation, which observes the effect again |
| `kubevirt.lend-unproved` | block | possible | target | - | fix-then-repeat | the host access a run was lent did not prove its postcondition on the host cluster | repeat the operation, which lends the access again |
| `kubevirt.host-unproved` | block | unproved | target | - | fix-then-repeat | the KubeVirt provider's proof does not hold the host as OpenShift Virtualization ready for virtual machines | correct the host or spec.kubevirt of the provider, then run the apply again |
| `kubevirt.host-silent` | block | possible | environment | `unreachable` | fix-then-repeat | the host cluster did not answer for the VirtualMachine, so the evidence proves nothing | restore access to the host cluster, then repeat the operation |
| `kubevirt.machine-unproved` | block | possible | target | - | repeat | the KubeVirt machine evidence does not prove the VirtualMachine in the state the block asked for | repeat the operation, which observes the VirtualMachine again |
| `kubevirt.machine-foreign` | block | possible | target | - | fix-then-repeat | a VirtualMachine of the Machine's name exists on the host that this context does not own | remove or rename the VirtualMachine the message names, then repeat the operation |
| `kubevirt.removal-unproved` | block | possible | target | - | repeat | the KubeVirt removal evidence does not prove the VirtualMachine and what it owned gone, or still whole | repeat the operation, which observes the VirtualMachine again |
| `kubevirt.machine-drifted` | adapter-run | possible | target | - | fix-then-repeat | an owned VirtualMachine differs from a field of the frozen request | restore the field outside Bootwright and repeat the apply, or review the Machines-stage destroy preview |

## OpenShift agent install stops

The OpenShift agent-based installation capability's stops (`internal/containercluster/agentinstall`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `openshift.plan-state-missing` | context | none | defect | - | none | an OpenShift cluster capability was asked to plan without the compiled desired state | report the message as a defect |
| `openshift.input-unprojectable` | context | none | input | - | change-input | the declared cluster cannot be projected into an installer configuration, so no installation was planned | correct the cluster the message names and plan again |
| `openshift.selection-unsupported` | context | none | input | - | change-input | the declared cluster selects something this executable does not install, so no installation was planned | remove or change the selection the message names |
| `openshift.adapter-unconfigured` | block | none | defect | - | none | the OpenShift cluster capability runs without an adapter or reader it needs, so nothing began | report the message as a defect |
| `openshift.outcome-unusable` | block | unproved | defect | - | repeat | an OpenShift cluster adapter ended and reported no outcome the capability can use | repeat the operation, which observes the cluster again |
| `openshift.request-invalid` | block | none | defect | - | none | the frozen request of an OpenShift cluster block breaks its bounds or its shape, so no adapter ran | report the message as a defect |
| `openshift.machine-proof-missing` | block | none | records | - | fix-then-repeat | a Machine the cluster installs on has no recorded proof the installation needs, so nothing began | apply the Machine stage, then repeat the operation |
| `openshift.evidence-invalid` | block | unproved | records | - | repeat | the evidence of an OpenShift cluster adapter is incomplete or names another request | repeat the operation, which observes the cluster again |
| `openshift.evidence-unsettled` | block | unproved | target | - | repeat | the evidence of an OpenShift cluster adapter does not prove the state its block expects | repeat the operation, which observes the cluster again |
| `openshift.evidence-mismatch` | block | possible | target | - | fix-then-repeat | the evidence of an OpenShift cluster adapter names another cluster, release, image or node than its block froze | find what replaced the cluster the block installed, then repeat the operation |
| `openshift.node-refused` | adapter-run | possible | target | - | fix-then-repeat | the installation adapter stopped on a node whose management controller, boot image or network refused it | read the message, repair what it names, then repeat the operation |
| `cluster.root-volume-mismatch` | adapter-run | possible | target | - | fix-then-repeat | the published installer media and the pinned Machine proof name different logical root volumes | rebuild the boot media from the retained Machine proof, then repeat the apply |
| `cluster.vip-answered` | operation | none | target | - | fix-then-repeat | a host answered on an installer VIP before the cluster installation began | free the VIP or change the endpoint address the message names, then repeat the command |
| `cluster.preboot-vip-refused` | adapter-run | possible | target | - | fix-then-repeat | an installer VIP answered before boot or its required ARP check could not complete | free the frozen VIP or restore its controller bridge, then repeat the registered apply |
| `openshift.kubeconfig-unnamed` | block | possible | target | - | fix-then-repeat | an administrator kubeconfig the cluster produced names no single cluster authority and principal | repeat the operation, which reads the cluster's kubeconfig again |
| `openshift.kept-node-handed` | block | possible | target | - | other-verb | a staged destroy that keeps a cluster's nodes found its work area proving a node was handed the image, so it stopped before that work area is discarded | take back the nodes with the destroy the message names |
| `cluster.install-host-error` | adapter-run | possible | target | - | fix-then-repeat | the assisted service moved a declared node into error and stopped the installation | repair the node and preview taking back the failed installation before a fresh apply |
| `cluster.install-budget-spent` | adapter-run | unproved | environment | - | repeat | the Bootwright wait budget expired while the installer was still watching | repeat the apply to resume watching under a fresh budget |
| `cluster.install-timeout` | adapter-run | unproved | environment | - | repeat | the installer exhausted its own deadline before Bootwright could start another wait | repeat the apply to resume watching the installation |
| `cluster.install-stalled` | adapter-run | possible | target | - | fix-then-repeat | the installer reported a stall while preparing the installation | inspect the declared nodes and correct the boot or registration failure before repeating the apply |
| `cluster.install-unclassified` | adapter-run | unproved | target | - | fix-then-repeat | the installer stopped the wait with an unclassified outcome | read the installer log before repeating the apply |
| `cluster.install-restore-refused` | adapter-run | possible | records | - | other-verb | the work area holds no usable administrator kubeconfig naming the frozen installation | preview taking back the failed installation before rebuilding its boot media |
| `cluster.install-media-release-unproved` | adapter-run | unproved | target | - | fix-then-repeat | the cluster did not prove all declared nodes completed installation before media release | inspect the cluster before repeating the apply, using a removal preview if completion of the rendezvous node's installation is unproved |
| `cluster.media-tooling-not-installed` | adapter-run | possible | environment | - | other-verb | the published installer did not report the cluster's frozen release | apply the controller stage to install the frozen installer tooling, then repeat the apply |
| `cluster.media-build-source-unreachable` | adapter-run | possible | environment | - | fix-then-repeat | the installer could not extract the release's base image and fell back to a download | repair the release mirror or registry trust, then repeat the apply |
| `cluster.media-build-refused` | adapter-run | possible | target | - | fix-then-repeat | the installer failed while building the boot image | read the retained installer log before repeating the apply |
| `cluster.media-held` | adapter-run | possible | target | - | other-verb | a node may have been handed the boot image, so the work area cannot be rebuilt | preview taking back the installation before rebuilding the boot media |
| `cluster.media-foreign` | adapter-run | possible | target | - | fix-then-repeat | the work area belongs to an earlier context incarnation | verify the area is unused and preserve its administrator access before resolving the foreign work area |

## Managed service stops

The managed infrastructure service capability's stops (`internal/infrastructureservices/managedservice`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `service.request-invalid` | operation | none | defect | - | none | the plan input a managed service is derived from is not usable, so nothing was planned | report the message as a defect |
| `service.name-unsafe` | operation | none | input | - | change-input | a managed service's name cannot name its unit, container or directory on the host | rename the service the message names |
| `service.egress-unsupported` | operation | none | input | - | change-input | the placement host reaches the network through a proxy this build cannot pull a service image through | select direct access or an external proxy without authentication or private trust on the placement host |
| `service.unconfigured` | block | none | defect | - | none | the managed service capability runs without an adapter or a certificate check it needs | report the message as a defect |
| `service.password-file-failed` | block | none | defect | - | none | the password file a service authenticates its clients with could not be derived from its credential | report the message as a defect |
| `service.outcome-unusable` | block | unproved | defect | - | repeat | the managed service adapter ended without an outcome the block can settle on | repeat the operation, which observes the service again |
| `service.evidence-mismatch` | block | unproved | records | - | repeat | the evidence a managed service adapter returned names another request or is not a form it may take | repeat the operation, which observes the service again |
| `service.postcondition-unmet` | block | unproved | target | - | repeat | the observed managed service is not in the state the operation leaves it in | repeat the operation, which converges the service |
| `service.certificate-mismatch` | block | possible | target | - | fix-then-repeat | a listener presented a different certificate than the operation bound | restore the certificate the operation bound, then repeat the operation |
| `service.foreign-listener` | adapter-run | none | target | - | fix-then-repeat | something other than the service already holds a socket the service binds, so its unit was not started | stop what listens there, or choose another bind address |
| `service.container-runtime-missing` | adapter-run | none | target | - | fix-then-repeat | the placement host has no working container runtime, so nothing was pulled, published or started | install podman on the placement host, then repeat the operation |
| `service.bind-address-unassigned` | adapter-run | none | target | - | fix-then-repeat | the placement host holds no local address the service binds, so nothing was pulled, published or started | restore the declared address on the placement host, then repeat the operation |
| `service.listener-failed` | adapter-run | possible | target | - | fix-then-repeat | the listener refused or returned an invalid readiness answer | restore the declared service listener and retry the operation |
| `service.readiness-timeout` | adapter-run | unproved | deadline | - | repeat | the listener did not answer within its bounded readiness window | repeat the operation, which observes the listener before anything else starts |
| `service.readiness-unproved` | adapter-run | unproved | target | - | repeat | the listener supplied no usable readiness evidence | repeat the operation, which observes the listener before anything else starts |
| `service.socket-held` | adapter-run | possible | target | - | fix-then-repeat | a socket is still held where a removed service bound, so its removal is unproved and its host reservation is kept | stop the process that holds the socket, then repeat the destroy |
| `service.content-unpublished` | adapter-run | possible | target | - | fix-then-repeat | the managed service could not prove the files its unit would start from | restore the managed content files on the placement host, then repeat the apply |

## Bare-metal substrate stops

The bare-metal substrate's stops (`internal/substrate/baremetal`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `baremetal.request-invalid` | operation | none | defect | - | none | a plan reached the physical Machine capability without compiled state, or a request it composed breaks its bounds or its shape, so no adapter ran | report the message as a defect |
| `baremetal.name-unsafe` | operation | none | input | - | change-input | a physical Machine's name cannot name a host, so no adapter ran | rename the Machine |
| `baremetal.unconfigured` | block | none | defect | - | none | the physical Machine capability runs without its adapter | report the message as a defect |
| `baremetal.no-usable-outcome` | block | unproved | target | - | repeat | the machine adapter ended without an outcome the block can use | repeat the operation, which observes the machine again |
| `baremetal.postcondition-unproved` | block | unproved | target | - | repeat | the machine adapter ended without proving the postcondition of its verb | repeat the operation, which observes the machine again |
| `baremetal.controller-report-incomplete` | block | possible | target | - | fix-then-repeat | the management controller reported a fault, or reported no identity or no power state | check the management controller of the Machine, then repeat the operation |
| `baremetal.inventory-mismatch` | block | possible | target | - | fix-then-repeat | the machine reports an inventory other than the one its Machine declares | check that the machine behind the management controller is the one the Machine declares, then repeat the operation |
| `baremetal.addresses-undeclared` | block | possible | input | - | change-input | a physical Machine declares no hardware address to prove it by | declare the hardware addresses of the Machine in spec.hardware.nics |
| `baremetal.claim-unnameable` | block | none | input | - | change-input | what the machine reports and its Machine declares cannot name one host claim, so no adapter ran | correct the hardware the Machine declares |
| `baremetal.evidence-mismatch` | block | unproved | records | - | repeat | the machine evidence names another request or another Machine block than the block froze | repeat the operation, which observes the machine again |
| `baremetal.identity-unproved` | block | possible | records | - | repeat | the recorded machine evidence proves no identity the context may pin | repeat the operation, which observes the machine again |

## Libvirt substrate stops

The libvirt substrate's stops (`internal/substrate/libvirt`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `libvirt.declaration-invalid` | block | none | input | - | change-input | a libvirt provider, segment, Network or Machine declares a name or arm the host cannot realize, so no adapter ran | correct the declaration the message names |
| `libvirt.request-invalid` | block | none | defect | - | none | a plan reached the libvirt capability without compiled state, or a request it composed breaks its shape or its bounds, so no adapter ran | report the message as a defect |
| `libvirt.frozen-request-invalid` | block | none | records | - | registering-build | a frozen libvirt request holds a media presentation this build cannot run, so no adapter ran | destroy it with the build that applied it |
| `libvirt.unconfigured` | block | none | defect | - | none | a libvirt capability runs without its adapter | report the message as a defect |
| `libvirt.records-missing` | block | none | records | - | abandon-context | the applied revision places no libvirt profile under a machine whose evidence it holds | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `libvirt.outcome-unusable` | block | unproved | target | - | repeat | a libvirt adapter ended without a usable outcome | repeat the operation, which observes the host before anything else starts |
| `libvirt.postcondition-unproved` | block | unproved | target | - | repeat | a libvirt adapter ended without proving the postcondition of its apply or its removal | repeat the operation, which observes the host again |
| `libvirt.evidence-mismatch` | block | unproved | records | - | repeat | libvirt evidence names another request than the block froze, or reports a shape that request does not allow | repeat the operation, which observes the host again |
| `libvirt.host-drifted` | block | possible | target | - | repeat | the provider host or machine does not hold what the frozen libvirt request declares | repeat the apply, which restores what the request declares |
| `libvirt.host-silent` | block | possible | target | - | fix-then-repeat | the libvirt connection, a driver or NetworkManager did not answer for what the evidence asks about, so nothing is proved | restore the service the message names on the provider host, then repeat the operation |
| `libvirt.removal-incomplete` | block | possible | target | - | repeat | removal evidence still reports something the removal owns, or does not prove it gone | repeat the destroy, which takes back what remains |
| `libvirt.ownership-conflict` | block | possible | target | - | fix-then-repeat | an object of the name the provider uses exists without this context's ownership, so no repeat converges it | remove or rename the object the message names, then repeat the operation |
| `libvirt.content-unpublished` | adapter-run | possible | target | - | fix-then-repeat | the Machine could not prove the files its management controller would start from | restore the controller's managed content files on the provider host, then repeat the apply |
| `libvirt.guests-running` | adapter-run | possible | target | - | fix-then-repeat | domains still use the network or trunk whose change was refused | stop the context's named Machines and stop or detach foreign domains before repeating the operation |
| `libvirt.guests-unanswered` | adapter-run | unproved | environment | - | fix-then-repeat | the hypervisor did not prove the network or trunk is unused | restore the hypervisor connection, then repeat the operation |
| `libvirt.host-packages-busy` | adapter-run | possible | target | - | fix-then-repeat | another package transaction held the provider host's host-packages lock past its wait | let the other transaction finish, then repeat the apply |
| `libvirt.machine-not-shut-off` | adapter-run | possible | target | - | other-verb | the domain was not shut off at the libvirt removal guard | stop the Machine, then repeat the removal |
| `libvirt.machine-shutdown-unproved` | adapter-run | unproved | target | - | fix-then-repeat | the libvirt removal could not prove the owned domain shut off or gone | restore the hypervisor connection or verify ownership and shutdown, then repeat the removal |
| `libvirt.tooling-not-installed` | adapter-run | possible | environment | - | other-verb | the controller's libvirt prerequisites were not installed | apply the controller stage, then repeat the apply |

## Host firewall stops

The host firewall capability's stops (`internal/managedos/hostfirewall`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `firewall.request-invalid` | block | none | defect | - | none | the host firewall request a plan composed breaks its bounds or its shape, so no adapter ran | report the message as a defect |
| `firewall.unconfigured` | block | none | defect | - | none | the host firewall capability runs without its adapter | report the message as a defect |
| `firewall.records-missing` | block | none | records | - | abandon-context | the host firewall block names no apply its evidence came from | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `firewall.evidence-mismatch` | block | possible | records | - | repeat | the host firewall evidence names another request or version than the block froze | repeat the operation, which observes the firewall again |
| `firewall.unproved` | block | unproved | target | - | repeat | the host firewall adapter ended without proving its postcondition | repeat the operation, which observes the firewall before anything else starts |
| `firewall.listener-unenforceable` | operation | none | input | - | change-input | the plan needs to restrict a listener to its declared clients on a Machine whose firewall Bootwright does not manage, so nothing was registered | enable the Machine's managed firewall or remove the input that publishes the restricted listener |
| `firewall.foreign-service` | adapter-run | none | target | - | fix-then-repeat | the Machine holds a firewalld service of the same name this context did not write, so its firewall was left unchanged | remove the foreign firewalld service, then run the command again |
| `firewall.no-interface` | adapter-run | none | input | - | change-input | the Machine has no interface on a network a firewalld service admits traffic on, so its firewall was left unchanged | give the Machine the declared listener address or required network, then run the command again |
| `firewall.inactive` | adapter-run | none | target | - | fix-then-repeat | firewalld is not running on a Machine whose install profile enables it, so its firewall was left unchanged | start firewalld on the Machine, then run the command again |
| `firewall.change-refused` | adapter-run | possible | target | - | fix-then-repeat | firewalld refused a change on the Machine partway through its apply or removal | read the firewalld journal on the Machine, or for SSH admission its SSH ingress unit journal, correct it, then run the command again |
| `firewall.record-refused` | adapter-run | none | target | - | fix-then-repeat | the provided-host record of a firewall preparation belongs to another apply, is held by another step, is unreadable, or is missing at destroy, so nothing changed | follow the message's remedy: finish or adopt the other apply's record with --authorize rollback=<machine>, wait for the holder, or abandon the Machine, then run the command again |

## Provided OS update stops

Stops for [provided OS updates](../managed-os.md#provided-os-updates).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `osupdate.request-invalid` | block | none | defect | - | none | the provided OS update request is invalid, so no adapter ran | report the message as a defect |
| `osupdate.pin-source-unsupported` | block | none | input | - | change-input | the hosted DVD that pins the Machine's RHEL minor cannot be lent to the Machine over verified TLS, so nothing ran | correct the MachineInstallProfile or its artifact server as the message says, then repeat the command |
| `osupdate.pin-source-changed` | block | none | target | - | fix-then-repeat | the hosted DVD publication differs from the one the provided OS update froze, so no adapter ran | restore the frozen hosted DVD publication, or take the context back and apply it again |
| `osupdate.refused` | adapter-run | possible | target | - | fix-then-repeat | the Machine or its update source did not satisfy the provided OS update policy | check the Machine's OS release, update repositories and lifecycle access, then repeat the operation |
| `osupdate.unproved` | block | unproved | target | - | repeat | the provided OS update adapter ended without proving the update | repeat the operation to observe the Machine before resuming the update |

## Provided OS hostname stops

Stops for the [provided hostname](../managed-os.md#provided-hostname).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `oshostname.request-invalid` | block | none | defect | - | none | the provided OS hostname request is invalid, so no adapter ran | report the message as a defect |
| `oshostname.refused` | adapter-run | possible | target | - | fix-then-repeat | the Machine did not accept the declared hostname | check what manages the Machine's hostname and its lifecycle access, then repeat the operation |
| `oshostname.unproved` | block | unproved | target | - | repeat | the provided OS hostname adapter ended without proving the hostname | repeat the operation to observe the Machine before resuming the hostname |

## Provided registration stops

Stops for [provided registration](../managed-os.md#provided-registration).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `osregistration.request-invalid` | block | none | defect | - | none | the provided registration request is invalid, so no adapter ran | report the message as a defect |
| `osregistration.refused` | adapter-run | possible | target | - | fix-then-repeat | the Machine's registration or its Satellite did not satisfy the provided registration | check the Machine's registration, its route to the Satellite and the Entitlement's CA bundle, then repeat the operation |
| `osregistration.unproved` | block | unproved | target | - | repeat | the provided registration adapter ended without proving the registration | repeat the operation to observe the Machine before resuming the registration |

## Provided OS time stops

Stops for [provided time synchronization](../managed-os.md#provided-time-synchronization).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `ostime.request-invalid` | block | none | defect | - | none | the provided time synchronization request is invalid, so no adapter ran | report the message as a defect |
| `ostime.refused` | adapter-run | possible | target | - | fix-then-repeat | the Machine's time service or configuration did not satisfy the provided time synchronization | check the Machine's time service, its chrony configuration and its route to the declared servers, then repeat the operation |
| `ostime.unproved` | block | unproved | target | - | repeat | the provided time synchronization adapter ended without proving the clock synchronized | repeat the operation to observe the Machine before resuming the time synchronization |

## Host SELinux stops

Stops for [host SELinux](../managed-os.md#host-selinux).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `osselinux.request-invalid` | block | none | defect | - | none | the SELinux request is invalid; nothing ran | report the message as a defect |
| `osselinux.refused` | adapter-run | possible | target | - | fix-then-repeat | the Machine's SELinux policy, configuration or tools did not allow Bootwright to make it enforcing | check the Machine's SELinux policy packages, /etc/selinux/config and its boot, then repeat the operation |
| `osselinux.unproved` | block | unproved | target | - | repeat | the managed SELinux adapter ended without proving the Machine enforcing the targeted policy | repeat the operation to observe the Machine before resuming its SELinux preparation |

## Managed OS installation stops

The managed OS installation capability's stops (`internal/managedos/installation`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `install.unconfigured` | block | none | defect | - | none | the installation capability runs without a compiled state, reader or adapter it needs | report the message as a defect |
| `install.request-invalid` | block | none | records | - | fix-then-repeat | a frozen installation request holds values its own derivation or this build's Kickstart cannot carry, so nothing began | plan the installation again with this release |
| `install.input-invalid` | operation | none | input | - | change-input | the declared Machine, profile or package source cannot compose an installation | correct the declaration the message names |
| `install.media-unusable` | operation | none | input | - | fix-then-repeat | the host media store holds no usable image of the installation media a profile names | import the image again with bootwright catalog media add |
| `install.unsupported` | operation | none | input | - | change-input | the declared installation names a shape this build cannot install | change the declaration the message names |
| `install.records-missing` | block | none | records | - | abandon-context | the apply records no longer prove the installation, publication or discovery a later step depends on | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `install.evidence-invalid` | block | unproved | records | - | repeat | the installation evidence is malformed or names another request, address, marker or state than the block froze | repeat the operation, which observes the installation again |
| `install.postcondition-unmet` | block | unproved | target | - | repeat | the installation evidence does not show the state the check requires | repeat the operation, which observes the installation again |
| `install.foreign-state` | block | possible | target | - | other-verb | the installed machine holds an installation, registration or update record this installation did not create | take the context back with bootwright destroy --context <context> and apply again |
| `install.no-outcome` | block | unproved | defect | - | repeat | the installation adapter reported no usable outcome after it ran | repeat the operation, which observes the installation again |
| `install.host-key-mismatch` | block | none | records | - | other-verb | the host key type a request froze is not the one the bound Secret or this build delivers | take the context back with bootwright destroy --context <context>, then plan and apply it again |
| `install.foreign-installation` | adapter-run | none | target | - | change-input | the machine answered with another installation's marker, so no installer was booted | verify the declared Machine and its management controller |
| `install.installer-unfinished` | adapter-run | possible | environment | - | fix-then-repeat | the installer did not power the machine off within its budget, so the installation is not proved written | read the installer's stop on the machine's console, correct its cause, then repeat the operation |
| `install.source-changed` | adapter-run | none | target | - | other-verb | an image or package tree no longer has the size and digest the operation froze, so nothing was published | take the context back with bootwright destroy --context <context> and import the image again |
| `install.artifact-server-not-applied` | adapter-run | none | target | - | fix-then-repeat | the artifact server that serves the package tree is not applied on this host, so nothing was published | apply the artifact server when its step is not done, or restore its directories by hand as root when it is done, then repeat this apply |
| `install.guest-policy-unmet` | adapter-run | possible | target | - | other-verb | the installed machine lacks the root encryption or FIPS mode its installation set only at install time | take the context back with bootwright destroy --context <context>, then apply again |
| `install.registration-rejected` | adapter-run | possible | input | - | fix-then-repeat | the subscription service or Satellite did not accept the registration the installation declares | correct the registration declaration, then repeat the operation |
| `install.registration-trust-path` | adapter-run | possible | target | - | fix-then-repeat | the Satellite CA directory or CA file on the installed machine is not a safe root-owned path, so the registration wrote no trust | restore /etc/rhsm/ca as a root-owned directory writable by root alone, then repeat the operation |
| `install.service-unavailable` | adapter-run | possible | environment | `unreachable` | fix-then-repeat | the subscription service, an update repository or the machine's own tooling did not answer | restore the route from the machine to the service, then repeat the operation |
| `install.foreign-record` | adapter-run | possible | target | - | other-verb | the machine holds a subscription registration or update record of another installation | take the context back with bootwright destroy --context <context> and apply again |
| `install.update-refused` | adapter-run | possible | input | - | fix-then-repeat | the installation or its update cannot prove the release its profile declares | correct the install profile's package source or declared release, then follow the stated retry or destroy remedy |
| `install.update-failed` | adapter-run | possible | target | - | fix-then-repeat | the package transaction of the machine's update failed | repeat the operation once the update sources offer a consistent transaction |
| `install.network-unreadable` | adapter-run | unproved | target | - | repeat | the installed Machine did not report a readable network convergence state | repeat the apply so it reads the installed Machine again |
| `install.network-not-applicable` | adapter-run | possible | input | - | other-verb | the installed Machine has no nmstatectl and cannot apply its declared network | preview the Machines stage of destroy before taking it back, correct the install source so it carries nmstate, then apply again |
| `install.network-still-running` | adapter-run | possible | target | - | repeat | the network change was still running when its wait budget ended | repeat the apply so it reads the installed Machine again |
| `install.network-rollback-refused` | adapter-run | possible | target | - | repeat | NetworkManager refused to roll back an uncommitted network checkpoint | repeat the apply so it reads the installed Machine again |
| `install.network-refused` | adapter-run | possible | target | - | repeat | the Machine did not take, start or complete its declared network change | repeat the apply so it reads the installed Machine again |
| `install.network-uncommitted` | adapter-run | possible | target | - | repeat | the network change still held an uncommitted checkpoint when the connection returned | repeat the apply so it reads the installed Machine again |
| `install.network-cut-off` | adapter-run | possible | input | - | other-verb | the publishing host lost its connection during the network change or the Machine's checkpoint expired before commit | preview the Machines stage of destroy before taking it back, correct the network declaration, then apply again |
| `install.network-no-checkpoint` | adapter-run | possible | target | - | repeat | nmstatectl did not report a checkpoint the controller could commit | repeat the apply so it reads the installed Machine again |
| `install.network-unanswered` | adapter-run | unproved | environment | - | fix-then-repeat | the publishing host could not read the installed Machine after a network change or restart | restore the pinned route from the publishing host or use the Machine console, then repeat the apply |
| `install.network-commit-refused` | adapter-run | possible | target | - | repeat | NetworkManager did not confirm the commit of the declared network | repeat the apply so it reads the installed Machine again |
| `install.network-marker-refused` | adapter-run | possible | target | - | repeat | the publishing host could not record the committed network on the installed Machine | repeat the apply so it reads the installed Machine again |
| `install.network-differs` | adapter-run | possible | input | - | other-verb | the installed network differs from its declaration after restarting | preview the Machines stage of destroy before taking it back, correct the network declaration, then apply again |
| `install.network-drifted` | adapter-run | possible | target | - | fix-then-repeat | the running network differs from the declaration an earlier attempt proved | restore the committed network and repeat the apply |
| `install.restart-unanswered` | adapter-run | unproved | target | - | fix-then-repeat | the installed Machine or its management controller did not confirm a step of the restart | verify the Machine's power and pinned route, then repeat the apply |
| `install.restart-unproved` | adapter-run | unproved | target | - | fix-then-repeat | the installed Machine did not prove the power or boot identity the restart needs | verify the installed disk and the Machine's power at its management controller, then repeat the apply |
| `install.update-boot-unread` | adapter-run | unproved | target | - | fix-then-repeat | the publishing host could not read the Machine's boot identity before restarting for its update | restore the pinned route from the publishing host or use the Machine console, then repeat the apply |
| `install.update-restart-unanswered` | adapter-run | unproved | target | - | fix-then-repeat | the updated Machine did not answer after the restart | restore the pinned route from the publishing host or use the Machine console, then repeat the apply |
| `install.tooling-not-installed` | adapter-run | possible | environment | - | other-verb | the publishing host lacks tools that build the installer image or package tree | apply the controller stage of this context to provide the tooling, then repeat the apply |
| `install.marker-absent` | adapter-run | unproved | target | - | fix-then-repeat | the installed Machine did not prove the marker and identity required by the frozen installation | verify the installed disk and pinned identity, then repeat the apply |

## Ceph stops

The Ceph storage capability's stops (`internal/storage/ceph`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `ceph.request-invalid` | block | none | defect | - | none | a Ceph request, its frozen identity or its planning state breaks its bounds or its shape, so no adapter ran | report the message as a defect |
| `ceph.unconfigured` | block | none | defect | - | none | a Ceph capability runs without an adapter, a proof reader or a bound Secret it needs | report the message as a defect |
| `ceph.records-missing` | block | none | records | - | abandon-context | a Ceph block holds no original apply, identity or proof that its operation needs, or holds an ambiguous one | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `ceph.sign-on-suspension-damaged` | block | none | records | - | other-verb | the sign-on suspension record holds no before-state this build recorded, so nothing ran | run bootwright destroy --context <context>, which takes back the Ceph cluster with its data and leaves the damaged record with its operation, then apply again |
| `ceph.evidence-mismatch` | block | possible | records | - | repeat | the evidence a Ceph block holds names another request or does not prove what the block froze | repeat the operation, which observes the Ceph state again |
| `ceph.proof-mismatch` | block | none | records | - | abandon-context | the proof of an earlier Ceph block names another request, operation or host set than the block that reads it | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `ceph.other-build` | block | none | build | - | registering-build | a Ceph block froze values this build does not derive or read, so no adapter ran | destroy it with the build that applied it, then apply with this build |
| `ceph.host-key-invalid` | block | none | records | - | fix-then-repeat | the SSH host key a Ceph host delivered or its Secret pins is not one usable entry | bind the host's key through its access.ssh.knownHostsRef, then repeat the operation |
| `ceph.disks-shared` | block | none | target | - | change-input | physical Ceph hosts report one disk identity, so an OSD service would claim a disk shared by hosts | select independently owned local disks |
| `ceph.fips-unproved` | adapter-run | possible | target | - | fix-then-repeat | a Ceph host no longer proves the installed FIPS kernel and crypto policy the operation froze | restore the installed FIPS policy |
| `ceph.unsupported-release` | block | none | input | - | change-input | the selected Ceph coordinates or cluster SSH transport are incomplete or unsafe, so no adapter ran | declare bounded version strings, an image repository and verifiedTunnel transport |
| `ceph.license-unaccepted` | block | none | input | - | change-input | the IBM license of the Ceph entitlement has not been accepted, so no adapter ran | review the provider license and declare Entitlement.spec.license.accept |
| `ceph.image-invalid` | block | none | input | - | change-input | a Ceph image or its registry does not match the entitlement or the digest the input authored | select an image beneath the Entitlement registry by a tag or a sha256 digest |
| `ceph.unsupported-profile` | block | none | input | - | change-input | the requested distribution, trust profile or kind is one the core Ceph adapter does not realize | select the IBM Storage Ceph distribution and the core profile |
| `ceph.unsupported-topology` | block | none | input | - | change-input | the hosts, SSH keys, addresses or provided Machines a Ceph cluster selects are not a topology the core adapter realizes | declare a topology the core Ceph profile supports |
| `ceph.unsupported-service` | block | none | input | - | change-input | a native Ceph service selects a type, option, placement or binding the core adapter does not realize | declare only the services and options the core Ceph profile supports |
| `ceph.unsupported-disk` | block | none | input | - | change-input | an OSD service or disk selection is not one the core adapter allocates | select explicit owned data disks the core Ceph profile supports |
| `ceph.unsupported-pool` | block | none | input | - | change-input | a Ceph pool, placement policy or consumer names a setting or pool kind the core adapter does not realize | select a replicated pool and the settings the core Ceph profile supports |
| `ceph.package-source-unsupported` | block | none | input | - | change-input | the package source a Ceph host selects is not one the core adapter can acquire packages from | select the hosted DVD or subscription profile used to install each Ceph Machine |
| `ceph.retirement-refused` | removal-phase | none | input | - | authorize | a physical Ceph host holds no disk-erasure authority that covers every selected disk, so its retirement took nothing back | for a host that answers, waive its disks with --authorize erase=<machine>:retain in an attended destroy, which keeps their Ceph data; for one that cannot answer, only bootwright context delete --name <context> --purge --allow-orphans remains, which abandons what the context owns |
| `ceph.hosts-survive` | removal-phase | none | target | - | fix-then-repeat | a Ceph cluster, or a resource, consumer, replication, SMB service or sign-on of it, would be removed while hosts that outlive the destroy still run it: Bootwright-owned virtual hosts, physical hosts whose original erase policy and verified erase receipt are missing | remove the cluster in the same destroy as every Bootwright-owned virtual host Machine it runs on; for physical hosts, supply the original erase policy of every host and its terminal verified erase receipt |
| `ceph.secret-invalid` | block | none | input | - | change-input | a Secret a CephSMBResource binds, or a CephObjectGateway's authentication names directly or through its LDAPServer, is not a value the adapter can lend | bind a Secret holding what the refusal names: one line of 1 to 1024 bytes of UTF-8 text for an SMB password, one line of 1 to 1023 bytes without leading or trailing whitespace for an LDAP bind password, parsable PEM certificates for an LDAP trust bundle, or exactly 16 letters and digits for an STS key |
| `ceph.stretch-intent-changed` | adapter-run | none | input | - | change-input | the stretch topology the input declares differs from the intent the cluster was created with | restore the stretch topology the cluster was created with |
| `ceph.ssh-policy-excluded` | adapter-run | none | input | - | change-input | an SSH crypto policy admits none of the algorithms of a Ceph host's pinned host key, so no session opened | pin a host key the SSH crypto policy admits |
| `ceph.ssh-policy-unreadable` | adapter-run | none | environment | - | fix-then-repeat | the controller's SSH crypto policy could not be read or evaluated, so no Ceph session opened | restore the controller's SSH crypto policy files, then repeat the operation |
| `ceph.device-refused` | adapter-run | possible | target | - | fix-then-repeat | a disk a Ceph host selects for an OSD is not one the operation may allocate, so the adapter stopped | select empty disks that the host presents by their declared identity |
| `ceph.unqualified` | adapter-run | possible | build | - | fix-then-repeat | the selected Ceph build or host lacks a capability the operation needs, so the adapter stopped | select a Ceph build whose release qualification covers the operation |
| `ceph.identity-foreign` | adapter-run | unproved | target | - | fix-then-repeat | the cluster holds a resource of a declared name that this operation did not create | rename the declared resource, or remove the foreign one outside Bootwright, then apply again |
| `ceph.identity-drifted` | adapter-run | unproved | target | - | fix-then-repeat | a resource this operation created is gone or no longer matches what the operation froze | restore the resource to its declared state outside Bootwright, then apply again |
| `ceph.prerequisite` | adapter-run | unproved | target | - | fix-then-repeat | the cluster or its hosts lack a state the operation needs before it may continue | restore the state the message names, then apply again |
| `ceph.precondition-unmet` | adapter-run | none | target | - | fix-then-repeat | a Ceph host lacks a state the block reads before its first effect, so the block changed nothing | restore the state the message names, then apply again |
| `ceph.creation-busy` | adapter-run | none | concurrency | - | wait | another Bootwright worker holds the bootstrap host's creation lock for this Ceph resource, so the block changed nothing | apply again once the other command finishes |
| `ceph.host-packages-busy` | adapter-run | unproved | concurrency | - | wait | the Ceph preflight could not acquire the host's package lock within its wait | apply again once the current preflight finishes |
| `ceph.readiness-timeout` | adapter-run | unproved | deadline | - | repeat | the cluster did not reach readiness within the bound of its wait, which may run a remedy inside its window, so the block's effect is unproved | apply again, which observes the block and then continues the wait; the native error names the health checks that still blocked readiness |
| `ceph.not-ready` | adapter-run | unproved | target | - | fix-then-repeat | a native Ceph command refused the operation or its daemons did not reach readiness within the bound | correct the cause the native error names outside Bootwright, then apply again |
| `ceph.osd-unproved` | adapter-run | unproved | target | - | fix-then-repeat | an OSD disk this operation prepared or cleared did not prove its state | inspect the disk with wipefs --no-act and lvmdevices, then apply again |
| `ceph.cryptsetup-missing` | adapter-run | none | target | - | fix-then-repeat | a Ceph host that runs an encrypted OSD service lacks /usr/sbin/cryptsetup, which no Bootwright step installs yet, so its preparation refused before any package or OSD effect | install the cryptsetup package on that host by hand from its own repositories, then continue the apply or apply again |
| `ceph.cephadm-payload-bound` | adapter-run | possible | bound | - | change-input | the selected Ceph image's cephadm exceeds the build's 8 MiB payload bound | select a qualified Ceph image with a cephadm of at most 8 MiB or use a build that supports the selected payload size |
| `ceph.package-source-moved` | adapter-run | unproved | target | - | fix-then-repeat | the host's current Satellite repositories no longer serve a package URL frozen by the Ceph operation | restore the earlier Satellite release or content view on the host and repeat the apply, or take back the operation with bootwright destroy --context <context> |
| `ceph.package-unproved` | adapter-run | unproved | target | - | fix-then-repeat | the Ceph package preparation of a host refused its request, source or result, so the host's packages are unproved | inspect the host's package journal and the declared package sources, then apply again |
| `ceph.boundary-unproved` | adapter-run | unproved | target | - | repeat | an adapter could not prove one of its boundaries, so what it did is unproved | inspect the retained operation evidence, then repeat the operation |
| `ceph.partial-cluster` | adapter-run | unproved | target | - | wait | the cluster is not ready and its hosts or its bootstrap hold daemons or records that no completed stage explains, so the apply neither continues nor starts the cluster again | if cephadm was still converging the cluster's services, wait until it has finished, then apply again, which passes once it observes the cluster ready with every host stage complete; if that apply refuses partial-cluster again, waiting cannot clear it, so take back the cluster with its hosts with bootwright destroy --context <context>, then apply; a staged destroy that keeps the hosts refuses while the cluster step is unknown |
| `ceph.enrollment-budget` | adapter-run | unproved | bound | - | repeat | the enrollment worker had too little of its budget left to admit a host | apply again to continue the prepared cluster enrollment |
| `ceph.consumer-incomplete` | adapter-run | unproved | target | - | repeat | a Ceph consumer created nothing yet or began and did not complete | repeat the operation, which observes the consumer before anything else starts |
| `ceph.unproved` | block | unproved | target | - | repeat | a Ceph adapter ended without proving its postcondition | repeat the operation, which observes the Ceph state before anything else starts |
| `ceph.result-invalid` | block | unproved | defect | - | repeat | a Ceph adapter returned an outcome or a value it never produces | repeat the operation, which observes the Ceph state before anything else starts |
| `ceph.evidence-unproved` | block | unproved | target | - | repeat | the evidence of a Ceph block does not prove the ownership and resource scope the block froze | repeat the operation, which observes the Ceph state before anything else starts |
| `ceph.tiebreaker-unproved` | block | unproved | target | - | repeat | a provided stretch tiebreaker Machine did not prove its Ceph footprint, its transport boundary or its removal | repeat the operation, which observes the tiebreaker before anything else starts; a destroy may leave a lost tiebreaker's footprint in place with --authorize abandon=<machine> |
| `ceph.sign-on-firewall-unproved` | block | unproved | target | - | fix-then-repeat | the Ceph sign-on lacks a ready managed firewall restriction or could not confirm that a manager dashboard listener excludes the controller | verify the managed firewall restrictions and repeat the sign-on command |
| `ceph.sign-on-unaddable` | operation | none | input | - | change-input | a CephSignOn added to a completed apply names a cluster that apply did not install with a management gateway, an oauth2-proxy image and matching listener restrictions, or one whose lineage already holds a sign-on, so nothing was added | declare it on a cluster that apply installed with a mgmt-gateway service, spec.images.oauth2_proxy and managed listener firewalls, or take the apply back and apply again |

## Media store stops

The media store's stops (`internal/managedos/media`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `media.store-busy` | operation | possible | concurrency | - | wait | another Bootwright command holds the media store, so an image was verified and retained but not published | repeat the command once the other command finishes, which publishes the retained image |

## Artifact server stops

The managed artifact server's stops (`internal/infrastructureservices/artifactserver`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `artifact.context-invalid` | operation | none | defect | - | none | the context identity the managed artifact servers are derived under is not usable, so nothing was planned | report the message as a defect |
| `artifact.name-unsafe` | operation | none | input | - | change-input | an artifact server's name cannot name its unit, container or directory on the host | rename the artifact server the message names |
| `artifact.server-unmanaged` | operation | none | input | - | change-input | a consumer selected an artifact server that is not managed, and an external server is nobody's to publish into | select a managed artifact server |
| `artifact.private-unverified` | operation | none | input | - | change-input | material only one machine may read is published at an endpoint that is not served over a verified connection | select an https endpoint of the artifact server |
| `artifact.listeners-mismatch` | block | possible | records | - | repeat | the evidence an artifact server returned does not cover or match the listeners its request froze | repeat the operation, which observes the artifact server again |
| `artifact.listener-unanswered` | block | possible | target | - | repeat | an artifact server's listener did not answer with an HTTP status line | repeat the operation, which observes the artifact server again |
| `artifact.certificate-evidence-invalid` | block | possible | records | - | repeat | an artifact server's listener reported a certificate it should not have, or none it should have | repeat the operation, which observes the artifact server again |
| `artifact.certificate-mismatch` | block | possible | target | - | fix-then-repeat | an artifact server's listener presented a different certificate than the operation bound | restore the certificate the operation bound, then repeat the operation |
| `artifact.socket-held` | adapter-run | possible | target | - | fix-then-repeat | a socket is still held where a removed artifact server bound, so its removal is unproved and its host reservation is kept | stop the process that holds the socket, then repeat the destroy |

## Machine placement stops

The Machine placement and access checks' stops (`internal/machine`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `machine.enrollment` | block | possible | input | - | fix-then-repeat | a provided Machine's enrollment could not verify a credential, account, or grant | inspect the named Machine's first-access declaration and retry with its authorized administrator |
| `machine.enrollment-sudo-tty` | block | none | target | - | fix-then-repeat | remote sudo requires a terminal and did not start the enrollment command | have the host administrator authorize sudo without a terminal for this account, then repeat the operation |
| `machine.placement-no-access` | operation | none | input | - | change-input | a Machine that hosts lifecycle work is neither the controller nor declares SSH access, so no work was placed on it | place the work on the controller Machine, or author access.ssh on the Machine |
| `machine.placement-auth-unsupported` | operation | none | input | - | change-input | a Machine that hosts lifecycle work authenticates with an operator identity or a password, which a placement does not support | author access.ssh.auth.privateKeyRef on the Machine |
| `machine.placement-key-missing` | operation | none | input | - | change-input | a Machine that hosts lifecycle work declares no private key reference or, for access.lifecycle, no host pin | author the Machine's private key reference as its message names |
| `machine.placement-host-key-missing` | operation | none | input | - | change-input | a Machine that hosts lifecycle work declares no bound SSH host key | author access.ssh.knownHostsRef on the Machine |
| `machine.placement-escalates` | operation | none | input | - | change-input | a Machine that hosts lifecycle work declares a login whose account and privilege a placement does not admit: an access.ssh account other than root or an escalation Secret, or an access.lifecycle login other than root with direct privilege or a non-root account with sudo | author the Machine's login as its message names |
| `machine.installed-access-mismatch` | operation | none | input | - | change-input | a Machine Bootwright installs declares SSH access other than its installation's own, so no work was placed on it | remove spec.access.ssh from the Machine so its access is the installation's own |

## Machine hardware stops

The Machine hardware capability's stops (`internal/machine/hardware`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `hardware.desired-state-missing` | operation | none | defect | - | none | the machine hardware capability was asked to plan without compiled desired state | report the message as a defect |
| `hardware.request-invalid` | block | none | records | - | registering-build | the frozen machine hardware request names no Machine reached over SSH, so no adapter ran | destroy it with the build that applied it |
| `hardware.request-mismatch` | block | none | defect | - | none | the frozen machine hardware request names another Machine than its block, so no adapter ran | report the message as a defect |
| `hardware.unconfigured` | block | none | defect | - | none | the machine hardware capability runs without its adapter | report the message as a defect |
| `hardware.evidence-malformed` | block | unproved | records | - | repeat | the machine hardware evidence breaks its shape or its bounds | repeat the operation, which reads the Machine's hardware again |
| `hardware.evidence-incomplete` | block | unproved | target | - | repeat | the machine hardware evidence proves no complete read of its host's permanent hardware addresses | repeat the operation, which reads the Machine's hardware again |
| `hardware.unproved` | block | unproved | target | - | repeat | the machine hardware adapter ended without proving its postcondition | repeat the operation, which observes the effect before anything else starts |
| `hardware.removal-evidence-unencoded` | block | none | defect | - | none | the evidence of the machine hardware removal could not be encoded | report the message as a defect |
| `hardware.addresses-too-many` | block | possible | input | - | change-input | a Machine's host reports more permanent hardware addresses than one claim holds | place the work on a Machine whose host reports fewer physical network interfaces |
| `hardware.addresses-none` | block | possible | input | - | change-input | a Machine's host reports no permanent hardware address, so no claim serializes it against a context that drives it by its BMC | place the work on a Machine whose host has a device-backed Ethernet interface not on USB |

## Controller client stops

The controller's client tools capability's stops (`internal/controller/clients`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `clients.egress-unproved` | block | none | records | - | fix-then-repeat | the completed controller stage does not hold the records that prove the one route its downloads took, so nothing ran | complete the controller stage and retry apply without changing its route |
| `clients.evidence-unencodable` | block | possible | defect | - | none | the controller prerequisites evidence cannot be written within its bounds after the stage ran | use a compatible executable |
| `clients.plan-defect` | operation | none | defect | - | none | the controller prerequisites capability is planned without compiled desired state or without the Machine its block names, so nothing ran | use a compatible executable |
| `clients.publication-missing` | block | none | defect | - | none | the controller prerequisites block runs without the stage capability that publishes its clients, so nothing ran | use a compatible executable |
| `clients.request-unreadable` | block | none | records | - | registering-build | a frozen controller prerequisites request names packages, a part or a mirror trust anchor this build does not select, so no adapter ran | destroy it with the build that applied it |

## Shared substrate admission stops

Planning compares guest NIC and provider trunk addresses across substrate arms.

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `substrate.nic-mac-shared` | operation | none | input | - | change-input | two NICs or provider trunks share a MAC address at least one derives, so planning stopped | rename a Machine, NIC or libvirt trunk bridge that derives the shared address |

## Pre-boot stops

The substrate pre-boot checks' stops (`internal/substrate`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `preboot.unrealized-substrate` | operation | none | input | - | change-input | a Machine is placed on a provider whose substrate this executable does not realize, so nothing was planned | place the Machine on a libvirt, bare-metal or KubeVirt provider |
| `preboot.target-unanswered` | adapter-run | unproved | environment | `unreachable` | fix-then-repeat | the management controller did not answer the system read that proves a physical machine, so what it is stays unknown | restore access to the controller, then repeat the apply |
| `preboot.hardware-mismatch` | adapter-run | none | target | - | fix-then-repeat | a physical machine does not report exactly the hardware its Machine declares, its complete Storage inventory does not show exactly one drive matching its root proof, or its inventory could not be read in full, so no media was inserted | make the machine report the hardware its Machine declares, then continue the apply |
| `preboot.identity-mismatch` | adapter-run | none | target | - | change-input | the system answering for a Machine is not the one the operation proved for it, so no media was inserted | correct the declared address of the Machine, or restore the system it was realized on, then continue the apply |
| `preboot.machine-running` | adapter-run | none | target | - | fix-then-repeat | a machine is running while its installation would write its disk, so no media was inserted | stop the machine, then continue the apply |
| `preboot.tpm-absent` | adapter-run | none | target | - | fix-then-repeat | an encrypted installation has no positive proof of a TPM 2.0, so no encrypted installer was booted | provide a TPM 2.0 for the machine, then continue the apply |
| `preboot.firmware-mismatch` | adapter-run | none | target | - | fix-then-repeat | a machine does not report the firmware settings its Machine asks to prove, so no media was inserted | set the declared firmware values through the controller, then continue the apply |
| `preboot.firmware-not-applied` | adapter-run | possible | target | - | fix-then-repeat | the controller refused or did not apply the firmware settings its Machine asks to enforce, and a setup boot or settings it staged may remain | correct the cause through the controller, then continue the apply |

## Cluster object stops

The cluster objects add-on driver's stops (`internal/addons/clusterobjects/driver`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `clusterobjects.runtime-unavailable` | block | none | target | - | fix-then-repeat | the cluster object runtime or the custody of the cluster's produced input is not available, so no adapter ran | apply the controller and cluster stages first |
| `clusterobjects.identity-unavailable` | block | none | defect | - | none | the apply that owns the cluster objects named no ownership identity, so no adapter ran | report the message as a defect |
| `clusterobjects.operation-unsupported` | block | none | defect | - | none | a cluster object run was asked for an operation other than apply, observe or destroy, so no adapter ran | report the message as a defect |
| `clusterobjects.placement-unbound` | block | none | input | - | fix-then-repeat | the Secret a placement copies into the cluster is not bound to the operation, so no adapter ran | declare the Secret in the selected input so the apply binds it, or apply the export producer first |
| `clusterobjects.placement-unmapped` | block | none | input | - | change-input | a Secret placement does not map exactly the parts of the Secret it copies, so no adapter ran | correct the package part mapping |
| `clusterobjects.evidence-mismatch` | block | possible | records | - | repeat | the evidence a cluster object adapter returned names another request or version | repeat the operation, which observes the objects again |
| `clusterobjects.evidence-unsafe` | block | possible | defect | - | repeat | the evidence a cluster object adapter returned carries native values that may not be kept | repeat the operation, which observes the objects again |
| `clusterobjects.removal-unproved` | block | possible | target | - | repeat | an online removal did not prove absent every object its apply created | repeat the destroy, which reads each receipted object again |
| `clusterobjects.revert-unenacted` | block | possible | target | - | fix-then-repeat | a target reported a failure condition for the native revert an online removal applied, so the object was not deleted and the target keeps the state its tool left | read the failure condition of the enactment the message names, correct its cause on that target, then repeat the destroy, which has the target apply the revert again; or destroy the hosts with their cluster, which needs no revert |
| `clusterobjects.revert-unmatched` | block | possible | target | - | fix-then-repeat | the object an online removal reverts reports that no target matches it any more, because the target left the cluster or its labels moved, so the object was not deleted | if the target left the cluster, the state the object applied there left with it: delete the object yourself, then repeat the destroy, which reads it absent; otherwise give the target back the labels the object selects and repeat the destroy; or destroy the hosts with their cluster, which needs no revert |

## Add-on stops

The add-on instance capability's stops (`internal/addons/instance`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `addon.binding-invalid` | operation | none | input | - | change-input | an add-on binding, or the add-on it selects, cannot be realized or rendered as declared, so nothing was planned | correct the add-on binding |
| `addon.controller-differs` | operation | none | input | - | change-input | the controller an add-on selects is not the controller of the operation, so nothing was planned | correct the controller selection |
| `addon.facts-unavailable` | operation | none | defect | - | none | the add-on capability was built without the cluster facts its plan reads, so nothing was planned | report the message as a defect |
| `addon.placement-invalid` | operation | none | input | - | change-input | a Secret placement of an add-on names input that is undeclared or does not fit it, so nothing was planned | correct the Secret the add-on's placement names |
| `addon.frozen-other-build` | block | none | build | - | registering-build | the frozen authored add-on program reaches beyond its own namespace, so no adapter ran | destroy the operation with the build that froze it, or plan again with this build |
| `addon.completion-unproved` | block | unproved | target | - | repeat | the add-on adapter ended without evidence that its objects reached the declared state | repeat apply to observe its objects |
| `addon.outcome-unknown` | block | unproved | defect | - | repeat | the add-on adapter ended without an outcome the block can settle on | repeat apply to observe its objects |
| `addon.addition-undecodable` | operation | none | defect | - | none | an add-on instance added to a completed apply froze a request this build cannot read, so nothing was added | report the message as a defect |
| `addon.cluster-not-installed` | operation | none | input | - | change-input | an add-on added to a completed apply names a cluster that apply did not install, so nothing was added | declare it on a cluster that apply installed, or take the apply back and apply again |

## Command stops

The command line's stops (`internal/cli`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `command.unconfirmed` | operation | none | input | - | authorize | the confirmation an apply or destroy asks for was declined, canceled or could not be asked, so nothing began | after a decline or a non-interactive refusal, review the plan, then repeat the command with --yes; after a cancellation, repeat the command to be asked again |

## Context input stops

The context input checks' stops (`internal/workspace/contexts`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `input.added-since-apply` | context | none | input | - | repeat | a warning: imported input declares more than the completed apply froze, only add-on instances, and the next apply adds it without running its blocks | run bootwright apply --context <context> to add it to that apply |
| `input.changed-since-apply` | context | none | input | - | other-verb | a warning: the context holds a completed apply and imported input changed since it, which apply refuses until a destroy takes back what that apply owns | take the apply back with bootwright destroy --context <context>, then apply again |
| `input.changes-kept` | context | none | input | - | other-verb | a warning: the context rests trimmed and imported input would change a step its staged destroy kept or declares a step none took back, which the restoring apply refuses | follow the remedy the message names, then apply |
| `input.settles-trimmed` | context | none | input | - | repeat | a warning: the context rests trimmed and imported input drops steps its staged destroy took back, so the next apply releases them for good, a settle of none of them only once confirmed in a terminal | review it with bootwright apply --dry-run --context <context>, then run bootwright apply --context <context> |
| `input.restore-unchecked` | context | none | input | - | repeat | a warning: the context rests trimmed and the restoring apply's comparison of the imported input could not run | review the restore with bootwright apply --dry-run --context <context>, which names the cause |

## Context store stops

The context store's stops (`internal/workspace/contextfs`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `contextfs.runs-exhausted` | operation | none | bound | - | fix-then-repeat | the numbers a context's run logs are named by are used up, so no run was started | remove the run log directory the message names, then repeat the command |

## Record stops

The reconciliation records' and plans' stops (`internal/reconciliation`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `records.request-unwritable` | operation | none | defect | - | none | a request a plan composed cannot be frozen into its canonical bytes, so nothing ran | report the message as a defect |
| `records.request-unreadable` | block | none | records | - | registering-build | a frozen request is not one this build reads back as it was written, so no adapter ran | destroy it with the build that applied it |
| `records.version-unsupported` | block | none | build | - | registering-build | a frozen request names a version this build does not read, so no adapter ran | destroy it with the build that applied it |
| `records.evidence-unreadable` | block | possible | defect | - | none | the evidence an adapter returned is empty, unbounded or not the one shape its capability declares | report the message as a defect |
| `records.state-unrecognized` | block | possible | defect | - | none | a lifecycle record, number or identity holds a value this build does not recognize | report the message as a defect |
| `records.plan-invalid` | operation | none | defect | - | none | a lifecycle plan, lineage or block breaks the shape or the bounds a plan holds, so nothing ran | report the message as a defect |
| `records.lineage-reshaped` | operation | none | input | - | other-verb | an additive apply would freeze a block of the applied lineage differently, so nothing ran | take the apply back with bootwright destroy --context <context>, then apply the changed input |
| `records.plan-too-large` | operation | none | bound | - | change-input | a lifecycle plan exceeds its block count or its aggregate request size, or the removal an apply leaves exceeds the encoded plan limit, so nothing ran | declare fewer objects in the context, or split them across contexts; the Ceph hosts of one context are bounded by the supported context size in ceph.md |
| `records.block-identity-clash` | operation | none | input | - | change-input | two objects of different kinds name one block, so the plan cannot tell them apart and nothing ran | rename one of the two objects so their block identities differ |
| `records.dependency-cycle` | operation | none | input | - | change-input | the blocks of a plan wait for one another in a cycle, so no order exists and nothing ran | remove one of the references that order these blocks after one another |

## Operation record stops

The operation store's stops (`internal/reconciliation/operationstore`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `operations.record-invalid` | operation | possible | records | - | abandon-context | an operation record of the context, or the record this build was to write, carries trailing data, is over its bound or is not valid | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.defect` | block | none | defect | - | none | the operation store was driven against a precondition its contract states, so the call recorded nothing | report the message as a defect |
| `operations.bound` | operation | none | bound | - | change-input | a plan or record this build was to write exceeds its encoded size bound, so the call recorded nothing | declare fewer objects in the context, or split them across contexts, then repeat the command |
| `operations.record-missing` | operation | none | records | - | abandon-context | an operation the context names has no durable record to read | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.plan-mismatch` | operation | none | records | - | abandon-context | the frozen plan the context holds is not the plan its operation recorded | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.record-unsupported` | operation | none | build | - | registering-build | a record of the context is one this build cannot read: it fails closed decoding, is not canonical or carries another version | continue or remove the operation with the build that wrote the record, registered its operation or writes its version; when the record is at this build's version and names no other writer, continue or remove it with a later build if one added members this build does not know, and otherwise report the refusal and delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.plan-other-build` | operation | none | build | - | registering-build | the frozen plan of an operation is not one this build could have produced | destroy the context with the build that registered the operation |
| `operations.retention-full` | operation | none | bound | - | other-verb | the context has retained the most operations or apply invocations it keeps, or its operation area cannot hold a new one, so none was registered | take back what the context owns with destroy, which frees no apply invocation, then delete the context and create it again |
| `operations.area-reserved` | operation | none | bound | - | other-verb | the operation area keeps its remaining room for the removal of the apply, so it cannot hold another attempt | take back what the context owns with destroy, or delete the context and create it again |
| `operations.history-moved` | operation | none | concurrency | - | wait | the operation index, invocation history or block cursor changed during a history read | retry after the active operation pauses or completes |

## Context lock stops

The context root lock's and lease's stops (`internal/workspace/contextfs/kernel`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `context.busy` | context | possible | concurrency | - | wait | another Bootwright command, on this context or, for the host-wide root lock, on any context, holds the lock this command needed, so it stopped there | repeat the command once the other Bootwright command, on this context or, for the host-wide root lock, on any context, has finished |

## Log stops

The `bootwright logs` reader's stops and warnings (`internal/reconciliation/logview`).

| Code | Level | Certainty | Cause | Fault | Recovery | Meaning | Remedy |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `logs.not-found` | context | none | records | - | change-input | the logs a reading names, or every operation of the context, no longer exist in the records or retained logs | run bootwright status --context <context> to see the operation records that remain |
| `logs.detached` | context | none | concurrency | - | other-verb | a warning that ends a followed log: its operation still reads running, but no apply or destroy holds its context | continue the operation with the apply or destroy the message names |
| `logs.records-unreadable` | context | none | records | - | none | a warning: a record of the operation could not be read, so its logs are shown without the block order, verb or state the records give | run bootwright status --context <context> to see the refusal of the record |
| `logs.truncated` | context | none | bound | - | none | a warning: an attempt's retained output was cut short at its bound, so it holds less than the adapter printed | read the block's events with bootwright logs, which no bound cuts short |
| `logs.wiring-missing` | context | none | defect | - | repeat | the log reader was wired without a part the reading needs, so nothing was read | repeat the command; a repeated failure is a Bootwright defect to report |
| `logs.no-context-selected` | context | none | input | - | change-input | the reading names no context and none is selected | select one with bootwright context use --name <context>, or name it with --context <context> |
