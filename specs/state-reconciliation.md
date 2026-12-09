# State and Reconciliation Contract

This file owns mutation and durable state; [cli.md](cli.md) owns invocation
and presentation. The [lifecycle terms](glossary.md#lifecycle-terms) define
each word it uses for operations, attempts and staged destroys once.

## Lifecycle unit

One context's selected input revision, a complete validated Environment
selection, is one lifecycle unit; the context name is its identity
([contexts](contexts.md#identity-and-selection)). [API selection](api.md#environment-directory-and-selected-state)
owns graph membership. The complete plan stays frozen for each operation.
[Apply selection](#stages-and-the-pause-boundary) gates which blocks an
invocation may start. It allocates no new ownership unit or partial plan.

Every `apply` and `destroy` is one of these scenarios, and the
[state machine](#state-machine) row of the context's durable state decides
which; no other exists:

| Scenario | Admitted over | Registers |
| --- | --- | --- |
| Fresh apply | no operation, or a completed whole destroy | an apply of the whole selected input, optionally selecting targets, stages or a named add-on instance |
| Continuation | a running, paused, failed or unknown operation, by its own verb | nothing: it works the exact frozen plan; a failed removal is replaced, never continued |
| Finalization | an apply recorded failed whose blocks are all `done` | nothing: it records the apply `done` |
| Settle | a completed apply under its unchanged input or an [inert edit](#change-after-apply), or a context that owns nothing | only an inert edit registers an apply, with zero steps and the completed apply as its predecessor |
| [Additive apply](#additive-apply) | a completed apply under an input that only adds add-on instances or a CephSignOn, as its admission accounts for | an apply naming the completed one as `predecessor` |
| Apply after a preparation | a completed [preparation](managed-os.md#automatic-root-disk-discovery), explicit or automatic, whose new inventory adds steps; one that would change an owned step refuses `prepare.refused` | an apply of the added steps, the preparation its `predecessor`, which the preparation's owner admits |
| [Restoring apply](#restoring-apply) | a trimmed context, after a completed staged destroy | an apply of what that staged destroy took back |
| Whole destroy | any apply, or an unfinished removal or completed staged destroy it replaces | a removal of everything the context [owns](#continuation-and-removal) |
| [Staged destroy](#staged-destroy) | an apply whose kept steps are `done`, or a staged destroy it continues or widens | a removal of the steps at and above its floor, which keeps the rest |

There is no reconciliation of changed desired state or of drift beyond these
scenarios, and no partial planning, adoption, reclaim of ownership, or
force path. The one reclaim this
contract performs is the [housekeeping](#context-mutation-evidence) of
operation directories that hold nothing. Over a completed apply, the selected
input can record an [inert edit](#change-after-apply), start an
[additive apply](#additive-apply) of add-on instances or a CephSignOn, or
continue after a preparation. The change route for any other edit is to
take it back with a [staged destroy](#staged-destroy) at the stage that holds
it, or with the whole `destroy`, edit the input and apply again: the
[restoring apply](#restoring-apply) re-creates what the staged destroy took
back from the edited input ([D298](milestones/backlog.md#d298)).
The refusal names up to five objects the input adds, changes or removes,
including up to three field paths per changed object, and points to
`bootwright diff`. When the frozen revision cannot be read or compiled it
keeps the general message.
Unchanged input is the context's selected revision and its frozen bytes, which
a [update](contexts.md#frozen-input-and-provenance) of identical input
keeps, so that update leaves a completed apply settled. A settled apply attests
only that its own records are complete for the unchanged input; drift that
`bootwright diff --observe` [shows](#comparing-desired-and-real-state) is
reported, not repaired.

A verb whose work durable state already proves performs none of it and
succeeds: an `apply` repeated over the unchanged input its completed apply
froze, while every block of that apply's plan is `done`, and a `destroy` of a
context that owns nothing, which is one holding a completed whole destroy every
block of whose plan is `done` or holding no operation while nothing claims it,
below (a completed [staged destroy](#staged-destroy) still owns what it kept),
each report the completed
operation and `done` without registering an operation, opening a transaction,
binding a Secret, claiming a reservation or reaching a host; the one
transaction a settling `apply` opens is the one that
[restores](#converging-an-effect) a latched log fault, and the one a settling
`destroy` opens is the one that reclaims a claim that holds nothing, below. Such
an invocation requires no authorization and no confirmation, because it has no
consequence to acknowledge, and a `data-loss` token it is given authorizes
nothing and refuses nothing; a relaxation or rebind token refuses as
[erase relaxation](#erase-relaxation), [abandoned removal](#abandoned-removal)
and [access-credential rebind](#access-credential-rebind) state. Repeating a verb is therefore always safe, which is what lets
an operator or a script ask whether anything is left to do. A verb settles
only once its operation's finalization, below, is complete. A completed apply
whose records hold a block that is not `done` proves no such thing, so an
`apply` of its unchanged input refuses `apply.records-missing` rather than settling,
naming each such block with the state its record reads and two exits: the
destroy that [takes back its whole frozen plan](#continuation-and-removal),
resolving each such block first, and the deletion below. A
completed destroy whose records hold one proves nothing removed that block's
effect, so both verbs refuse `destroy.records-missing` over it, naming each such block
with the state its record reads, rather than settle or start a fresh apply
beside that effect. Over that completed destroy neither verb has a way on, so
deleting the context is its only exit. Each refusal names the deletion the
[guard](#context-mutation-evidence) admits, decided from the guard's own
reading of the evidence however its record is spelled:
`bootwright context delete --name <name> --purge`, adding `--allow-orphans`
unless the guard reads the context's evidence as pristine, because only
pristine evidence admits a [deletion](contexts.md#permanent-deletion) that
acknowledges no orphan. Over evidence the guard cannot read only the
acknowledgement deletes the context, so the refusal names it, saying that it
cannot list what the context may still own.

Before any verb, an operation whose blocks are all `done` but whose record,
[evidence](#context-mutation-evidence), reservations, Secret bindings or
[produced material](#produced-material-custody) do not yet say so is finalized
first; an invocation interrupted between its last outcome and its last write
leaves exactly that. The finalization runs under
the exclusive context lease after re-proving the state it was decided from, without
authorization, presentation or confirmation, because it performs only the
record, the releases and the implied evidence its records prove: it records the
operation `done`, then publishes an apply's implied evidence, or withdraws a
removal's produced material, releases its reservations and then its Secret
bindings, its own and its apply's, and only then publishes pristine evidence.
A running, unknown or failed operation is finalized only by its own verb,
because the other verb decides for itself: a `destroy` supersedes an
incomplete apply, removing every block it started, and an `apply` refuses an
incomplete destroy. One rule covers every such record: an operation whose
blocks are all `done` is finalized by its own verb whatever state it records,
because its record lags its blocks, as any invocation stopped between a
block's last durable write and its operation's write leaves it. A failed
apply's `apply` finalizes it, recording it `done` and publishing its
implied evidence, and its `destroy` replaces it with a removal of its whole frozen
plan, which is every block it started. A completed
operation is finalized under either verb. The verb then decides
again from what the finalization left and goes on as it would over it, and a
finalization that leaves another one due refuses `engine.finalization-incomplete` rather than
repeating. An operation holding a block that is not `done` proves no
completion and is never finalized. Once a removal's record reads `done`, the
releases and the pristine publication that follow it are made even when the
invocation is interrupted, whether it ran that removal or finalizes it. When
the Secret-binding releases or the pristine publication that follow a
removal's completion fail, the invocation fails `destroy.release-incomplete`, beside any
log fault it reports, naming the repeated `destroy` that finishes it, and an
invocation that completed the removal itself still reports it `done`. A
withdrawal that fails fails the invocation as a reservation release that fails
does, and leaves the evidence short of pristine, so the next verb's
finalization withdraws again.

A lost index reads as no operation, so what a context holding no operation
holds is proved before anything else about it. Evidence beside no operation
other than pristine evidence and the running evidence an interrupted
registration leaves, and an operation directory whose `blocks/` lists anything
while no index names it, is state no index accounts for: a `destroy` and a
fresh `apply` over it each refuse `engine.unindexed-records`, naming each such evidence
and directory, and write nothing, whatever else the context holds. Evidence
spelled otherwise than the record this build publishes, even with the same
members, is such evidence. Deleting the context is its only exit, so the
refusal names it as the refusal over a completed destroy holding a block that
is not `done` does: with `--allow-orphans` unless the guard reads the evidence
as pristine, which over evidence the guard cannot read cannot list what it
abandons.

Otherwise nothing claims a context holding no operation only while its
evidence is pristine and it holds no reservation. Running evidence, or a
reservation beside pristine evidence, is what a
[registration](#context-mutation-evidence) interrupted before its index named
its operation leaves, and the destroy releases it first, under the exclusive
context lease and without authorization, presentation or confirmation, because it
performs no effect: once it re-proves that the context still holds no
operation, the evidence it decided from and no state no index accounts for,
it releases the context's reservations and publishes pristine
evidence, and only then releases every Secret binding the context held before
it began; it then settles, reporting no operation and `done`. A destroy that
settles over pristine evidence and no reservation, beside no operation or a
completed destroy, opens no transaction unless the context holds a claim that
holds nothing, which it then [reclaims](#context-mutation-evidence) in a
transaction that does nothing else. No operation names a Secret binding there,
so it releases every binding it listed before it read that evidence and
reports only that it settled.

Plans remain complete and immutable; later artifact generation cannot append
blocks or expand the operation. Expansion requires destroy followed by fresh
apply, or a [staged destroy](#staged-destroy) followed by a
[restoring apply](#restoring-apply), except the additive apply and the apply
after a preparation of the [scenarios](#lifecycle-unit), each of which freezes
a plan of its own and changes none.

### Additive apply

An `apply` over a completed apply under a changed input is an additive apply
when the input only adds add-on instances, or a
[CephSignOn](ceph-resources.md#cephsignon), to clusters that apply installed,
as the admission list below defines. It
registers a new operation, an apply whose record names the completed apply as
its `predecessor` ([operation records](#operation-records)). No block of the
completed apply runs again and none of its records changes. An apply and the
applies it adds to are its lineage, oldest first.

The `apply` admits the addition only when all of these hold. A failed
condition refuses as its item states, and an input that is no addition keeps
the changed-input refusal `apply.input-changed` with its change list:

- the completed apply and every predecessor read `done`, every block of their
  plans `done`; an unfinished block refuses `apply.records-missing`;
- the frozen revision compiles and the objects it differs from the selected
  input by are only additions an added block's capability claims through
  its `AdditionAnswerer` port (an added `ClusterAddonBinding`, or the binding's
  `spec.packages` map and the member `spec.packages.<member>` its block
  installs; the management sign-on claims its `CephSignOn` and the
  `OIDCProvider` it names; every other capability answers never), or added
  `Secret` objects that an added block names for the first time and no lineage
  block references; an added Secret that fails this refuses `apply.not-an-addition`,
  naming it, and a changed or removed Secret, a changed OIDCProvider and an
  added one no added CephSignOn names keep the changed-input refusal
  (`TestAnAdditiveApplyAdmitsOnlyANewSecretAnAddedBlockNames`,
  `TestAnAdditiveApplyAdmitsACephSignOnWithTheProviderOnlyItNames`); a change
  list cut at its bound refuses;
- this executable plans the selected input and the
  [comparison](#comparing-desired-and-real-state) of the lineage's plan with
  that plan shows every lineage block the same and at least one block added. A
  lineage block it would freeze differently refuses `apply.not-an-addition`,
  naming the first, or `records.lineage-reshaped` when the merge of the added
  plan into the lineage finds one, and an existing instance that would wait for the added one
  refuses `apply.not-an-addition` too, as a cluster's
  [last package](add-ons.md#built-in-packages-and-selection) waits for its
  other instances;
- each added block's capability admits it through the optional `DeltaAdmitter`
  port, which the add-on instance and the
  [management sign-on](ceph.md#sign-on-addition) implement, for a cluster the
  lineage installed, and states that the block reads bound Secret material only
  in its own apply attempts; a command that lends such material outside the
  engine, [`cluster sign-on resume`](cli/cluster-sign-on.md#resume), reopens the
  binding that [presents](#removal-over-a-lineage) the block; the sign-on admits only its own block, beside the
  cluster's management gateway and frozen oauth2-proxy image that the lineage
  installed. A capability without either refuses `apply.not-an-addition`;
- each produced input an added block borrows has a producer in the lineage and
  a proved entry in the context's [custody](#produced-material-custody).

The registration is a fresh apply's, with these differences. Its plan holds
only the added blocks, and their edges into the lineage are frozen as
`prerequisites`, which scheduling never counts. It freezes the whole selected
revision as its input, so a repeated `apply` settles over it. It binds only the
Secrets its blocks place, in a binding of its own, and keeps every binding the
lineage holds. It reserves nothing and claims no host: it proves the host
binding as a continuation does. The ownership mark of an added block hashes
this operation's identity. A registration that provably did not happen restores
the completed apply's implied evidence, and that apply stays the current operation.

A continuation of an interrupted additive apply re-proves that every
prerequisite still reads `done` in its owner's records, and refuses
`apply.prerequisite-lost` naming one that does not. `apply --dry-run` previews the additive apply
with the line `adds to operation <id>; runs none of its blocks`, and no
`--authorize` token is demanded. One `destroy` takes the whole lineage back
([removal over a lineage](#removal-over-a-lineage)); no removal takes back an
additive apply alone. An addition never changes or removes a Machine,
cluster, network, storage or service block, of those kinds adds only a
CephSignOn's sign-on block, a storage child block whose effects cephadm carries to the
management gateway and monitoring daemons without changing their blocks, and
never reaches an imported cluster. A sign-on declared on day one and one added
later freeze the same block request for the same input, and the frozen
requests of the cluster's other blocks do not depend on whether a sign-on is
declared ([sign-on addition](ceph.md#sign-on-addition)).

Fresh apply planning takes prerequisite evidence from the current apply
lineage. A completed destroy's source lineage remains available to removal
and historical comparison.

### Restoring apply

An `apply` over a trimmed context is a restoring apply, one of the
[scenarios](#lifecycle-unit) (D288). It registers a new apply whose `predecessor` is the staged destroy's
source and whose `restores` names that staged destroy. It plans the whole
selected input with this build, planning reading the evidence of what the
context owns, and registers only the steps the context does not own, each
edge into an owned step frozen as a `prerequisite`.

- **Admission.** Any selected input is admitted while every owned step is in
  the fresh plan and compares the same, or moved only edges the keep-frozen
  claim admits; otherwise `apply.kept-block-changed`
  names the first and the floor whose staged destroy takes it back, or the
  whole destroy when none does, as for a DNS record, the controller's client
  selection or a mirror copy a cluster's values reach. Added steps freeze the
  new requests, and the restore freezes the selected revision as its input,
  so a repeated `apply` settles over it. [`status`](cli.md#status-next-steps)
  reports this verdict and the floor.
  An added step is only one the staged destroy's cumulative taken-back set
  holds or no member started; any other refuses `apply.restore-adds-new`,
  naming it, with the additive apply after the restore for what it admits, an
  add-on instance or a CephSignOn, and otherwise the whole destroy. The owned members' contracts are re-proved under this
  build, and an added step whose contract differs from one an owned member
  froze for its implementation refuses `engine.other-build`. Each produced
  input an added step borrows from an owned producer needs a proved custody
  entry; an added producer produces it in the run.
- **Settle (OD39).** The added set may be empty. A taken-back step the
  selected input no longer declares is claimed `taken-back`; when the input
  re-creates none of them, the restore is a settle: a zero-block apply with
  the same `predecessor` and `restores`, freezing the selected revision. Its
  lineage releases every holding the staged destroy took back that it does
  not hold again, so the trimmed state ends for good and the next `apply`
  over the same input settles; declaring a released object again later is an
  [additive apply](#additive-apply), never a restore. A mixed input, which
  re-creates some taken-back steps and drops the others, restores the first
  and releases the others in the same registration. A settle reserves the
  planned set, so the claims of dropped objects are released, and binds no
  Secret. Its preview and question name the steps it releases and that it
  ends the trimmed state for good, as a mixed restore's name what it
  releases. It is confirmed in a terminal only: an unattended `apply` refuses
  `engine.confirmation-required`. Before it registers, a dropped step that
  reads a produced output of a step the context keeps refuses
  `apply.settle-reads-kept-output`, naming both, whatever the output, since
  no settle revokes that output yet; declaring the step again or the whole
  destroy passes.
- **Registration.** It reserves the whole planned set, which clears the
  releasing mark a gone object's claim kept, and proves the host binding as
  an additive apply does. It binds, in a binding of its own, the current
  versions of the Secrets its added steps name and of the host keys its
  claims pin, and records that binding, which its continuation reopens;
  each kept step keeps the binding that presents it to a
  [removal](#removal-over-a-lineage), reopened for the claims, checks and
  Machine power the restore makes on it. A claim on a Machine an added step
  makes reads the restore's own host keys, and a claim on a Machine it keeps
  that Machine's binding. So a Secret only taken-back steps used, which the
  holds no longer keep while trimmed, may be rotated before the restore, which
  presents the new version. Its `--authorize rebind=` names only the access
  credential of a kept Machine it proves off or acts on, as a changed input's
  added step running on it makes it
  ([access-credential rebind](#access-credential-rebind)); the restore records
  that rebind as `rebound` and its issued binding beside its own, so its
  continuation and every later removal present the new version.
- **Preparation.** Where an automatic preparation would run, as the disk
  discovery of a released physical Machine does, the restore is that
  preparation, freezing its scope. Before any effect it admits the whole
  input, planned over the evidence the lineage held before the take-back. The
  apply after it adds the rest as one after a preparation does, admitted again
  over the new inventory under the restore's contract and custody proofs, and
  presents its steps its own binding.
- **Identity.** A re-created step takes the restoring apply's identity, its
  attempt records and ownership marks, as an added block does; a kept step
  keeps its creator's.
- **After.** It continues, settles and is taken back as any apply of a
  lineage: one `destroy` removes every step the context owns, and
  `destroy --from-stage` also takes back what the lineage never started. Its
  preview reads `restores what operation <id> took back`.
- **Before.** `diff` over a trimmed context compares what it owns with the
  fresh plan, so it counts the steps the restore adds and the kept steps it
  refuses. `context update` warns `input.changes-kept`, by the restore's own
  admission, naming each kept step a new input changes, that it declares
  nothing taken back, or each step none took back, with that remedy, and
  `input.restore-unchecked`, with the cause, when that admission could not
  plan the input.

An edit no re-created step carries out, such as one of a field no step reads,
refuses under [change admission](#change-after-apply). For changed input the
restore reads the earlier applied revision and verifies its digest before
judging the edit. A failed read or comparison refuses the restore.

## Change after apply

One judge, `admitChange` (`internal/reconciliation/lifecycle/admit_change.go`),
decides every input change the additive, restoring and post-preparation
applies meet. It compares the lineage's plan with the fresh plan, as
[`Compare`](#adding-an-apply-scenario) separates a request change from an edge
change, and gives each difference one claim of its flow:

- **add**: a block new to the lineage, in an additive or post-preparation
  apply; in an additive apply every added object and every added field must
  also be claimed by the addition answer of an added block's capability
  (`AdditionAnswerer`), and an added Secret by an added block that names it;
- **recreate**: a block a staged destroy took back, or no member started, in
  a restoring apply;
- **keep-frozen**: a started lineage step whose edges alone moved, in a new
  registration of any of the three: the step keeps the edges its apply froze
  and the apply warns `apply.edges-kept-frozen`, unless a new edge makes it
  wait for a step the lineage does not hold, which is unclaimed;
- **merged-edges**: a dependency-only change in a continuation, on a step it
  has not started, or on a started step that gains no dependency on a step
  not done; a fresh, dropped or changed exclusive key, prerequisite or
  throttle is never claimed.

The **inert** claim admits an unselected apply over a completed apply with
complete lineage records. When an automatic preparation is due, apply follows that preparation.
Otherwise both catalogs must change only [inert fields](api.md#field-classes). An empty field
comparison also qualifies, such as after changing a comment. The fresh plan
must match the folded plan digest and the original owners’ contracts.
The apply registers a zero-step member with the selected input revision and
the completed apply as its predecessor. The original members keep ownership
of their steps and bindings. Repeating apply on the recorded input settles.

An unclaimed difference refuses with the flow's stop:
`apply.not-an-addition`, `apply.input-changed`, `apply.kept-block-changed`,
`apply.restore-adds-new` or `prepare.refused`; `records.lineage-reshaped`
stays for a reshape the judge did not admit. An `apply.input-changed` refusal names a
change-input exit only when the edit holds at least one claimed addition and
every unclaimed block difference belongs to an object the unclaimed part of the
edit touches: it first names the edit that narrows the input to its claimed
additions (each unclaimed path to revert, remove or restore, and the claimed
objects it keeps), then the take-back. An edit that still has no claimed
change names only the take-back. A restoring apply whose selected input changes objects
against the revision its lineage froze, while no step the staged destroy
took back is planned differently in its request, or added, or planned no
more by an edit that only drops objects (an edge-only difference carries no
edit; which object each step carries waits for per-edit attribution), refuses
`apply.kept-block-changed` with the remedy to revert the edit or take back
the whole context, and `context update` warns `input.changes-kept` naming
the edit through the [change route](project.md#design-priorities-and-non-goals).
A continuation, of either verb, under another build compares its frozen plan
with the plan this build makes of the same input: for an apply, the selected
input planned again; for a destroy, the removal of the frozen requests. A
request change refuses `engine.other-build` for a destroy and leaves an apply
on its frozen plan, as does an apply input this build does not plan; so the
edge judgement below applies to an apply only when every request is equal. An
edge-only change is judged by the merged-edges claim: the scheduler, the
preview and the stage-boundary refusal then read one overlay of the frozen
plan whose steps not started also carry the fresh dependencies, so it adds
order and drops no frozen edge, and the frozen plan and its digest do not
move. An unclaimed change, any changed exclusive key, prerequisite or
throttle, or an overlay whose
dependencies make a cycle refuses [`engine.edges-moved`](cli/stops.md#execution-and-removal),
naming the step or the cycle and the build that registered the operation. A
destroy's dependencies are already held to its frozen removal order, which
refuses `destroy.inverse-moved` first.
The claims, the warning and the overlay are computed and never stored.

### Update member

An update member places a Secret's new version in the live steps that hold
it as [effect material](secrets.md#effect-material-under-a-live-binding),
in place, without taking them back. It is an operation of verb `update` that
rides the operation the index names current, a completed apply or a done
[staged destroy](#staged-destroy), as a side member: the index never names it
`current`, and no apply names it `predecessor` or `restores`. Every decision
this page describes therefore reads the current operation, its frozen plan and
its lineage exactly as it would without the member, and a trimmed context
stays trimmed and restorable
(`TestAnUpdateOverATrimmedContextLeavesItTrimmedAndRestorable`).

The index's `update` names the latest member, and each member names the one
before it as `prior`. `RegisterUpdate` admits a member only while it rides
the current operation and follows the latest member, compared under the
exclusive lock, so two members never fork the chain and none rides a head
that moved (`TestRegisterUpdateRefusesAMovedHeadOrTip`). A fresh apply with no
predecessor starts a new ownership epoch. Earlier updates stay in history
until compaction, but only affect the lineage they rode
(`TestAFreshApplyKeepsOldUpdatesOutsideItsLineage`).
Compaction includes completed updates in the checked side chain and refuses
to prune incomplete updates it cannot settle
(`TestCompactionIncludesTheCheckedUpdateSideChain`).

A member records one move per step: the binding presenting the step when it
registered (`from`) and the binding it issued (`to`), which is `from` with
only the step's updated Secrets pinned to their current versions. Its frozen
plan holds a copy of each step's frozen block, ordered among themselves as
the lineage orders them. A step's presenting binding moves to `to` once the
member's block record of that step reads `done`, and only for the
incarnation that presented `from`. The presenting fold applies, for each
lineage member in order, its rebinds and then the moves of the update
members riding it, so a later rebind of a moved binding reaches the step
(`TestTwoHoldersOfOneBindingMoveIndependently`,
`TestAMovedStepFollowsALaterAccessRebind`). Each binding a member issued is
held as its step's effect material from the moment it registers
(`TestAMovedBindingIsHeldAsEffectMaterial`), and every read of the bindings a
lineage holds, a restore's and a status read's included, names it, so it is
released with the lineage
(`TestEveryLineageBindingReadNamesTheUpdateBindings`,
`TestALineageHoldsTheBindingsOfAnUpdateRidingItsHead`,
`TestARestoreAndAStatusReadFoldTheUpdateMoves`).

One update runs at a time: `RegisterUpdate` refuses while a member riding
the current operation has a step not `done`, and an apply decision or a
Secret rebind refuses
[`engine.update-unfinished`](cli/stops.md#secret-updates), naming
it, because the fold reads moves in record order and completion from block
records. A destroy is not held back
(`TestAnUnfinishedUpdateHoldsBackEveryLaterMember`).

#### Planning and running held Secret updates

Nothing stores what is pending. A step has a pending update of a Secret when
it is live and done, its capability classes the Secret as effect material,
the binding presenting it pins a version that is no longer current, and either
custody would hold that version (a `caBundle` and a produced version never
are) or the capability declares the Secret a leaf it updates in place through
`SecretLeafUpdater` (`internal/reconciliation/lifecycle/contracts.go`). A
declared leaf must be effect material of its block, and the port is a face of
the capability's contract. A pending pair without a leaf refuses
[`apply.update-unleafed`](cli/stops.md#secret-updates) before anything is
issued or run
(`TestAHolderWhoseBuildDropsItsLeafRefusesThePlanBeforeAnyEffect`,
`TestRenewingANeverHeldSecretPlansNoUpdateAndRefusesNothing`).

An update step's `Execution.Material` lends its declared leaves at the version
its move pins (`to`), and its `Execution.Pinned` lends the same leaves, and
nothing else, at the version the move's `from` pins, so the capability can tell
a stored old value from a foreign one; a capability that also implements
`SecretUpdateReader` is lent the Secret parts its ownership re-proof reads
(`TestASharedSecretIsUpdatedThroughTwoHoldersInDAGOrder`,
`TestAnUpdateIsLentItsReproofReadsButPinsOnlyItsLeaves`).

An apply, its dry run included, plans updates first. The dry run lists them
under `updates` and registers nothing. The apply re-derives them under the
exclusive lock, issues one binding per presenting binding and set of Secrets,
checks the member's plan through the change admission (each step's block
claimed `update`, which no other flow claims), and registers the member; a
pending set or head that moved since it planned refuses
[`engine.update-moved`](cli/stops.md#secret-updates) and releases what it
issued (`TestAPendingLeafIsPlannedFirstAndRegisteredBesideTheHead`,
`TestAdmitChangeClaimsUpdateBlocksOnlyAsUpdate`). No apply registers while an
update is pending or unfinished: its registration re-derives them under the
exclusive lock (`TestAnApplyRegistersNothingOnceAHeldSecretMovedAfterItPlanned`).

The apply then presents the update's own plan, each holder in the order it
runs, under `Updates first`, and asks a question of its own kind
(`update-secrets`) naming the held Secrets and that plan's digest, unless
confirmation is skipped; continuing an unfinished member asks nothing
(`TestAnUpdateIsPresentedAndConfirmedOnItsOwnBeforeItRegisters`). It runs the
member before it decides anything else; only a done
member lets it go on, and an apply over an unfinished member continues that
member first; a build whose capability for a step declares no
`SecretLeafUpdater` refuses `engine.other-build` before it records anything,
leaving the step pending. A preview over an unfinished member reports
`engine.update-unfinished`. Each step runs through the ordinary attempt record: `Update`
places the leaves lent from the step's new binding, and a lost reply leaves the
step unknown, which the next run resolves with `ObserveUpdate`. A completed
observation finishes the step, an unperformed or partial one runs `Update`
again, forward only; nothing returns to the old version. A step's binding moves
only once its step is recorded done
(`TestASharedSecretIsUpdatedThroughTwoHoldersInDAGOrder`,
`TestALostUpdateReplyIsResolvedByObservationAndContinuesForward`,
`TestTheBindingMovesOnlyWhenTheUpdateStepIsRecordedDone`). A registration that
lands reclaims every claim that holds nothing and releases what an earlier,
interrupted registration issued, over a completed apply or a done staged
destroy alike, keeping every binding the ridden lineage and a staged destroy's
source name (`TestAnUpdateOverAStagedDestroyCollectsOnlyUnnamedBindings`), so a
kill at any of the member's writes
converges on the next apply (`TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry`,
journey `secret-update`).

A destroy is not held back by an unfinished member. It first resolves the
member's unknown steps with `ObserveUpdate` only, never `Update`, and each
holder presents what the fold gives it: the new version where its step is
done, the pinned one otherwise. A step still not done refuses
[`destroy.update-unresolved`](cli/stops.md#secret-updates) only when the
capability's `RemovalLeaves` reads one of its Secrets
(`TestADestroyWithAPendingUpdatePresentsEachHolderItsPinnedVersion`,
`TestADestroyRefusesAnUnresolvedUpdateOnlyWhenRemovalReadsTheLeaf`). A destroy
that read an unfinished member settles it and then decides again, so a step its
observation proved done presents the new version
(`TestADestroyDecidesFromTheUpdateItsObservationSettled`). Every decision also
reads the update tip and its step records, and its re-proof refuses
`engine.plan-moved` when an update registered or advanced since
(`TestATransitionDecidedBeforeAnUpdateRegisteredRefusesAtItsReproof`). A holder
whose capability cannot name or classify its Secrets refuses
`engine.request-defect`, naming its block, before any update registers
(`TestAHolderWhoseSecretsCannotBeClassifiedRefusesTheUpdate`). Once the
destroy registers, the member no longer rides the head and is never
continued; its done moves still fold, and the next apply derives a fresh member
for the holders still pending
(`TestAnUpdateLeftBehindByADestroyIsRederivedForSurvivors`).

### Adding an apply scenario

A scenario beyond those the [lifecycle unit](#lifecycle-unit) lists needs its
own owner decision and named slice ([D153](milestones/backlog.md#d153)); until one admits it, a
change goes through the [change route](project.md#design-priorities-and-non-goals).
A scenario plugs into these places and keeps the changed-input refusal as the
default:

- **Comparison.** `Compare` (`internal/reconciliation/delta.go`) classifies
  each block of a frozen plan against a freshly compiled one as same, added,
  removed or changed; `diff`, the other-build proof and the additive
  admission read it. The field delta
  (`internal/desiredstate/field_delta.go`) names what a changed input adds,
  changes or removes, a list member by its key, and says when it stopped at
  its limit: the changed-input refusal names objects through it, the
  additive admission reads it to decide that a change only adds objects (an
  overflow is no addition), and the update policy reads it too.
- **One changed-input decision.** The completed-apply decision
  (`internal/reconciliation/lifecycle/decision.go`) tries the inert and
  additive claims before refusing the changed input.
- **Admission ports.** An added Secret counts as an addition; any other added
  object or added field counts only where an added block's capability claims
  it through `AdditionAnswerer`, which every capability implements. An added
  block is admitted only where its capability implements `DeltaAdmitter`,
  `ApplyOnlyMaterial`, answering that the block reads bound material only in
  its apply, and `SecretReferencer`
  (`internal/reconciliation/lifecycle/contracts.go`); without them the input
  is no addition and refuses.
- **Lineage.** An admitted addition registers an apply whose plan holds only
  the added blocks, their edges into the lineage frozen as `prerequisites` and
  the completed apply named as its `predecessor`
  ([removal over a lineage](#removal-over-a-lineage)).
- **Guard.** `TestApplyAdmitsOnlyItsFiveScenarios` pins where each apply
  decision may appear; a new scenario edits it, its [state machine](#state-machine)
  row, the row's `stateMachineRows` case and the code in one commit, and
  `TestTransitionTablesMatchSpec` holds the row and the code together.

## Context mutation evidence

Reconciliation owns a closed version-1 mutation record
(`reconciliation.MutationRecord`), read only in its canonical encoding:
`version`, `generation`, `operationId`, `operation` and `ownership`, in that
order. `context init` writes generation 1 with `operation: none`,
`ownership: none` and no `operationId`. Recognized operation states are
`none`, `pending`, `failed`, `unknown` and `applied`; ownership is `none` or
`retained`. `operationId` names the operation whose intent or outcome the
record states, even before an index names that operation; only pristine
evidence (`none` and `none`) may name none, which a restoration or release
over no operation writes. Every publication, under the context lease,
advances the generation by exactly one from the record the transaction read,
restoring an earlier state included, and the store refuses any other record;
over bytes it cannot read as a record it admits only generation 2, the one
after the initial generation the engine restarts from,
so two publications of the same state never leave the same bytes. Neither
member permits lifecycle work. The record has three roles. It is the input the context guard grants
`context update` and deletion from ([evidence states](#evidence-states)); the
guard also reads the operation record the index names current, which never
changes a verdict and names why a refusal holds: an interrupted (running or
paused), failed or unknown operation, a completed one whose finalization is
owed, a completed staged destroy whose host reservations still read releasing,
a registration no index named at read time, or objects the context still owns. It
marks a [finalization](#lifecycle-unit) the next verb owes: evidence that is
not the implied evidence of the operation the index names is a finalization that did
not complete, or a fresh apply over it that has not registered, which the next
verb's finalization gives back the same way. It is the protection a fresh apply
raises before it binds, reserves or registers anything
([registration writes](#registration-writes)). Finalization, the refusal of
evidence no index accounts for, a reclaim and a fresh apply's re-proof decide
from it; it is never permission to run lifecycle work and proves no native
execution, readiness or ownership release.
A paused operation records `pending` and `retained`, exactly as a running one
does, because a pause leaves its [ownership](#continuation-and-removal) in
place. A completed removal's evidence becomes `none` and `none` only once its
[produced material](#produced-material-custody) is withdrawn and its
reservations and Secret bindings are released.
Lifecycle publication participates in the same context lease and updates this
evidence before any remote mutation. Missing or unknown evidence fails closed.
A live lease refuses every context mutation.

A fresh apply claims its [operation directory](#operation-records) and raises
its running evidence, naming the operation it claimed, in a transaction of its
own, so nothing it holds is ever covered by evidence that permits update or
deletion, and an interrupted registration is named by the evidence before any
index names it. Before it registers, it re-proves that exactly the record it
published still holds, one comparison of its bytes: a release that lowered
the evidence and a later claim that raised it again leave another generation
and operation. It also still re-proves that the operation directories are
exactly those it listed right after its own claim; a later change removes
that listing proof once this record is accepted live. A directory is reclaimed, below, only while the evidence reads
pristine or trimmed or once a registration has moved the index, which refuses
the apply on its own, and every raise over no operation, a completed destroy
or a trimmed context claims first, so the claim that raised the evidence again stays listed while that
evidence stands. The directories themselves are proved rather than their
number, because a reclaim of an older claim beside a newer one leaves the same
number. The claim precedes the evidence so that no running evidence, even from
an invocation interrupted between the two, lands without one. Each raise, and
each publication of an operation's implied evidence, is skipped when the
record already states that evidence for that operation, and a publication
over no operation when the record already states it.

A registration that provably did not happen, because it stopped before its
index write or its index does not name the operation it wrote, releases the
binding it created and restores the evidence the index then implies: the
implied evidence of the operation it names, read again, or pristine for none. The
evidence is its to restore once it may have published it, or once it claimed a
directory under running evidence it found, because every apply that claimed
before it then refuses. A claim that failed, interrupted or not, counts as one
unless a listing of the operation directories read after it proves its
directory absent, because a claim can fail after creating it; an older apply
that such a failure provably left alone keeps its evidence and registers. It
restores only while the record still is exactly the one it published, or the
one it read before a claim that published nothing, so it never gives back
another invocation's raise. The running evidence stays instead when a newer
claim or publication raised it since, which makes it that invocation's, and
when the index names no
operation or a completed destroy while the context holds a reservation no
operation owns, which keeps the context protected until a destroy or its next
apply releases it. A restoration that fails is reported beside the failure that
caused it. A registration that may have happened, because its index write
failed where it may have landed, keeps its running evidence and its binding,
which the operation it may have registered needs. A Secret binding no operation
names, which an interrupted registration or a release that failed leaves, is
released once the context's next fresh operation registers, after its pristine
evidence when that operation is a removal that completes, once a removal's
[finalization](#lifecycle-unit) publishes pristine evidence, by a destroy's
release of what an interrupted registration left, or by a destroy that
[settles](#lifecycle-unit) over pristine evidence and no reservation; a
continuation collects nothing, and a release that fails leaves the binding for
the next of them. Each reads the context's bindings before its first
transaction, or a settling destroy before its decision, and releases only what
it read and does not itself keep, so a binding issued since is never touched,
and each fresh apply still in flight that bound one of them refuses at its
re-proof rather than register it. The releases are made even once the
invocation is interrupted. A listing that fails collects nothing, because
collection is housekeeping no transition may be refused for.

A claim that holds nothing, only the empty `blocks/` a claim creates, is what a fresh apply that never registered leaves, as does a
registration stopped before its plan landed. Reclaiming such a claim removes
its directory and nothing else: it changes no evidence, reservation, Secret
binding or ownership, so it is not the reclaim of ownership the
[lifecycle unit](#lifecycle-unit) rules out. A transaction that gives back
pristine evidence, which is a restoration, a destroy's release of what an
interrupted registration left and a completed removal's pristine publication,
then reclaims each such directory other than the one its index names, once the
evidence reads pristine and before it releases the lock, children before their
directory, so one reclaimed part way still holds nothing and goes with the
next. An apply stopped after its claim and before its running evidence landed
leaves such a claim under pristine evidence that no restoration follows, so a
destroy that [settles](#lifecycle-unit) beside one reclaims it the same way, in
a transaction of its own that reclaims nothing unless the evidence still reads
pristine under its lock. A restoration beside a reservation no operation owns
keeps its running evidence, and with it its claim, so the transaction that
registers a fresh
operation reclaims the same way once its index names that operation: every
fresh apply planned before it then refuses at its re-proof whether or not its
claim is still listed, and none claims again before it decides from the new
operation. A refused retry's claim therefore lasts only until the next
pristine publication or registration, and a stopped one's until those or the
next settling destroy, so none is left to count toward the
[retained-operation bound](contexts.md#storage-locking-and-publication) or the
operation area's entry bound when a removal registers, and a destroy frees a
context whose claims that hold nothing fill that bound, where every fresh
apply refuses before it raises anything. A registration stopped before
its index write leaves a directory holding its plan, its operation record and
its status record and an empty `blocks/`, which no operation the index
reaches through its links names; a reclaim removes it the same way, its
records first, and keeps it while any operation the index reaches cannot be
read. A directory holding anything else, such as a block record or a record of
no registration, is kept and counts toward the retained-operation bound, and a reclaim that fails is housekeeping: it refuses
nothing and leaves the rest for the next pristine publication, settling
destroy or registration. A trimmed context's evidence, `{none, retained}`,
reads as pristine reads here: a restoration of it, a
[staged destroy](#staged-destroy)'s completion and a destroy that settles over
it reclaim the same way, so a restore stopped after its claim leaves none.

The guard admits `context update` and deletion as the
[evidence states](#evidence-states) table says. Protected contexts remain named and selectable for status, exact continuation
and destroy. Recreation never bypasses protected evidence.

[Permanent deletion](contexts.md#permanent-deletion) owns the deletion
verdicts, refusals and exits over protected, missing, corrupt, unsupported and
unopenable evidence. An explicit orphan acknowledgement waives only the
disposal verdict: the objects the evidence still attributes to the context are
abandoned in place, so they survive unmanaged and unreferenced, and no further
command can discover, continue or remove them through Bootwright. A live lease
still refuses under the acknowledgement. The acknowledgement replaces no other
deletion safeguard, performs no remote effect, and there is no recovery-only
archival mode. The deleted context's host reservations go with it, as
[permanent deletion](contexts.md#permanent-deletion) states, so the keys they
name no longer refuse another context, while the abandoned objects themselves
stay where they are.

The [Workspace context contract](contexts.md) defines publication and permanent
local deletion under this guard.

### Evidence states

Each pair of `operation` and `ownership`: who writes it, whether the guard
admits `context update` (Update) and deletion without an orphan
acknowledgement (Dispose), and what the next verb does over it. The execution
transaction is the one that registers an operation, runs its blocks and
records its outcome.

| `operation` | `ownership` | Written by | Update | Dispose | Next verb |
| --- | --- | --- | --- | --- | --- |
| `none` | `none` | `context init`; a completed removal's pristine publication, after its releases; a destroy's release of what an interrupted registration left; a restoration over no operation | yes | yes | `apply` starts fresh; `destroy` settles, or first releases a reservation no operation owns |
| `none` | `retained` | a staged destroy's completion, in its execution or finalization transaction; a restoration over it | yes | no | `apply` restores; `destroy` replaces the staged destroy |
| `pending` | `none` | nothing | no | no | beside no operation both verbs refuse it as evidence no index accounts for |
| `pending` | `retained` | each raise: a fresh apply's claiming transaction, a fresh removal's or a continuation's execution transaction; a paused outcome; a restoration over a running or paused operation | no | no | the operation's own verb continues it; beside no operation, `apply` registers over it and `destroy` releases what an interrupted registration left |
| `failed` | `none` | nothing | no | no | as `pending` and `none` |
| `failed` | `retained` | a failed outcome; a restoration over it | no | no | the operation's [state machine](#state-machine) row |
| `unknown` | `none` | nothing | no | no | as `pending` and `none` |
| `unknown` | `retained` | an unknown outcome; a restoration over it | no | no | the operation's state machine row |
| `applied` | `none` | nothing | yes | no | as `pending` and `none` |
| `applied` | `retained` | a completed apply's outcome or finalization; a restoration over it | yes | no | the completed apply's state machine row |

### Registration writes

A transition's registration is every write before its first block starts. A
fresh one is proved when the index names its operation: `replace index.json`
is its commit point, and a crash before it leaves no operation the index names.
A continuation's is proved once its operation reads `running` again. Every
write here is killed by
[the kill harness](../internal/reconciliation/lifecycle/kill_harness_test.go):
each row's kill point is the next write, so it judges what a crash after the
row's write leaves (`<journey>/<write>#<n>`).
`TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry` proves that
status, its history page and a plan preview read every such prefix, that one
invocation of the journey's own verb converges it, and that the steps status
offers converge it too.

Invariants:

- A fresh apply, once it claimed and raised as
  [above](#context-mutation-evidence), binds a Secret, then its controller
  host, then reserves, and only then writes its plan.
- A fresh removal that is not staged re-proves its reservations before it
  raises; every fresh removal raises before it claims its directory and writes
  its plan.
- A continuation restores its log and raises before it marks its operation
  running.

Claims are reclaimed only as [above](#context-mutation-evidence) says.

#### Fresh apply writes

Over no operation. Rows 1 and 2 run in the claiming transaction; row 3 under
custody's own lock between transactions; rows 4 to 8 in the execution
transaction.

| Step | Write | Store | A crash after it leaves | Next `apply`; `destroy` | Kill point |
| --- | --- | --- | --- | --- | --- |
| 1 | `ensure <op>`, `ensure <op>/blocks` | operation area | a claim that holds nothing under pristine evidence | `apply` claims another and its registration reclaims this one; `destroy` reclaims it in a transaction of its own | `a/ensure <op>/blocks#1`, `a/publish evidence#1` |
| 2 | `publish evidence`, `pending` and `retained` | context store | running evidence beside the claim | `apply` raises again naming its own claim, registers and reclaims the claim; `destroy` publishes pristine evidence and reclaims it | `a/publish secret binding#1` |
| 3 | `publish secret binding` | custody | also a Secret binding no operation names | `apply` releases it once it registers; `destroy` once its evidence is pristine | `a/publish binding#1` |
| 4 | `publish binding`, the controller host | controller state | also the context's controller binding | `apply` revalidates it; `destroy` keeps it | `a/publish reservations#1` |
| 5 | `publish reservations` | controller state | also reservations no operation owns | `apply` reserves again; `destroy` releases them before its pristine evidence | `a/write <op>/plan.json#1` |
| 6 | `write <op>/plan.json` | operation area | also a directory holding a plan no index names | as row 5; the directory stays | `a/write <op>/operation.json#1` |
| 7 | `write <op>/operation.json`, `write <op>/status.json` | operation area | the same with its record | as row 6 | `a/write <op>/status.json#1`, `a/replace index.json#1` |
| 8 | `replace index.json` | operation area | a running apply that started no block | `apply` continues it; `destroy` starts a fresh destroy of what it started | `a/ensure <op>#2` |

#### Additive and restoring apply writes

An [additive apply](#additive-apply) over a completed apply and a
[restoring apply](#restoring-apply) over a trimmed context write as the fresh
apply does, without row 4; an additive apply writes row 5 only when its
addition reserves. The index names an operation throughout, so their crashes
leave what these rows say, not the fresh apply's:

| Step | Write | A crash after it leaves | Next `apply`; `destroy` | Kill point |
| --- | --- | --- | --- | --- |
| 1 | `ensure <op>`, `ensure <op>/blocks` | a claim that holds nothing | the next registration reclaims it | `additive/publish evidence#1`, `restore/publish evidence#1` |
| 2 | `publish evidence` | running evidence that is not the implied evidence of the operation the index names | either verb finalizes that operation first, giving its evidence back, then decides | `additive/publish secret binding#1`, `restore/publish secret binding#1` |
| 3 | `publish secret binding` | also a Secret binding no operation names | the next fresh registration other than a staged destroy's releases it | `additive/write <op>/plan.json#1`, `restore/publish reservations#1` |
| 5 | `publish reservations` | also reservations no operation owns | as row 2: either verb finalizes first; `apply` then reserves again and `destroy` registers a removal | `restore/write <op>/plan.json#1` |
| 6 | `write <op>/plan.json` | also a directory holding a plan no index names | as row 2; the directory stays | `additive/write <op>/operation.json#1`, `restore/write <op>/operation.json#1` |
| 7 | `write <op>/operation.json`, `write <op>/status.json` | the same with its record | as row 6 | `additive/write <op>/status.json#1`, `restore/write <op>/status.json#1`, `additive/replace index.json#1`, `restore/replace index.json#1` |
| 8 | `replace index.json` | the transition running, no block started | `apply` continues it; `destroy` starts a fresh destroy of what the context owns | `additive/ensure <op>#2`, `restore/ensure <op>#2` |

#### Fresh removal writes

Over a completed apply, in the execution transaction. A removal that rebinds a
rotated credential is first admitted to the context journal in a transaction
of its own, then has custody issue a Secret binding under its own lock
(`TestARemovalsRebindIsIssuedOnlyAfterItsAdmission`), which leaves a binding no operation names when it crashes there, for the
next fresh registration other than a staged destroy's to release; no kill
journey covers that write. A [staged destroy](#staged-destroy) re-proves no
reservation, so its row 1 is absent. Its read-only resolution of the unproved
effects it would take back precedes its journal admission, unjournalled, because
it reaches no effect port (`TestARemovalReachesNoEffectPortBeforeItsAdmission`).

| Step | Write | Store | A crash after it leaves | Next `destroy` | Kill point |
| --- | --- | --- | --- | --- | --- |
| 1 | `reprove reservations` | controller state | the state the removal started from | starts it again | `b/publish evidence#1` |
| 2 | `publish evidence`, `pending` and `retained` | context store | running evidence over the completed apply | finalizes that apply first, then starts the removal | `b/ensure <op>#1` |
| 3 | `ensure <op>`, `ensure <op>/blocks` | operation area | also a claim that holds nothing | as row 2; its registration reclaims the claim | `b/ensure <op>/blocks#1`, `b/write <op>/plan.json#1` |
| 4 | `write <op>/plan.json`, `write <op>/operation.json`, `write <op>/status.json` | operation area | also a directory holding a plan no index names | as row 3; the directory stays | `b/write <op>/operation.json#1`, `b/write <op>/status.json#1`, `b/replace index.json#1` |
| 5 | `replace index.json` | operation area | a running destroy that removed nothing | continues it | `b/ensure <op>#2` |

#### Continuation writes

In the execution transaction, except a rebind's: it is admitted in a
transaction of its own and custody issues its Secret binding under its own
lock, both before it:

| Step | Write | Store | A crash after it leaves | Next `apply` | Kill point |
| --- | --- | --- | --- | --- | --- |
| 1 | `publish secret binding`, a rebind's only | custody | a binding no operation names, which a continuation does not release ([B2046](milestones/m1.md#b2046)) | issues another; the next fresh transition releases the first | `rebind-continuation/append <op>/operation.jsonl#1` |
| 2 | `append <op>/operation.jsonl`, its log boundary restored | operation area | the operation unchanged | continues it | `paused-continuation/replace <op>/status.json#1`, `rebind-continuation/publish evidence#1` |
| 3 | `publish evidence`, unless it reads so | context store | running evidence over the operation | continues it, its raise skipped | `rebind-continuation/replace <op>/status.json#1` |
| 4 | `replace <op>/status.json`, `running` | operation area | the operation running, no block of this attempt started | continues it | `paused-continuation/ensure <op>/blocks/c#1`, `rebind-continuation/append <op>/operation.jsonl#2` |

## Durable identities and private paths

[Contexts](contexts.md) owns the versioned registry, immutable input revisions,
selection transactions and permanent deletion.

Workspace owns selection and verification of `<state-root>` and reservation
of each context name. `<state-root>` is a canonical absolute Bootwright-owned
runtime state directory outside both the desired-state input root and selected
environment directory. It is never either directory, a descendant of either,
or a path derived by appending to either. Desired-state discovery never enters
it.

[Contexts](contexts.md#storage-locking-and-publication) owns the production
root path, its ownership and modes, the executable-file exception for immutable
controller bundles, and the rule that no ambient value selects runtime storage.
The [CLI privilege boundary](cli.md#local-privilege-and-user-identity)
provides root execution only for valid available commands that require it.

Context-free read-only commands do not access the root except available
[Controller inspection](controller.md#the-setup-flow), which
may read shared host metadata without selecting a context. Context-backed reads
acquire the existing store's shared root lock and never create, repair or migrate
state. A bounded run takes the same shared root lock and creates only
the file under the [log root](contexts.md#log-root) its own adapter output is
[retained](cli/output.md#bounded-run-output) in, with any private log
directory above it that is missing, once its private runtime is
admitted and only for a run whose result names it, so a reading creates
nothing. That file is troubleshooting material, never state, so a run still
repairs and migrates nothing. A bounded run or a bounded consumer binds no
Secret: it [reads](secrets.md#immutable-binding-and-contexts) the current
version of each Secret it names in one keyring session under the store's
shared root lock, publishes no binding or identity reservation, and clears that
material when its call returns, a call ended by cancellation included.
Workspace defines the narrow explicit retry of pending creation/deletion.

State reconciliation owns `<operation-id>`, `<block-id>`, and effect- and
resolution-attempt numbers. The identity contract is:

| Identity | Grammar and scope |
| --- | --- |
| `<name>` | The context name: unique within `<state-root>` for one lifecycle unit under the [context identity contract](contexts.md#identity-and-selection). |
| `<operation-id>` | Immutable and unique within one context; allocated before its operation record. |
| `<run-number>` | Sequential within one context's runs directory under the [log root](contexts.md#log-root), from `1` through `999999`, rendered as six decimal digits in `run-NNNNNN.output`; allocated as the bounded run's file is created, and never an operation identity. |
| `<block-id>` | Immutable and unique within one operation's frozen plan. |
| `<attempt-number>` | Monotonic within one block, from `1` through `999999`, never reused, and rendered as six decimal digits. |
| `<resolution-number>` | Monotonic within one effect attempt, from `1` through `999999`, never reused, and rendered as six decimal digits. |

Attempt- or resolution-number exhaustion refuses before observation or effects
and never wraps or reuses an earlier path.

Context names and operation and block IDs are canonical lowercase ASCII
segments matching `[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?`. They contain no
separator, dot segment, whitespace, encoding escape, or user-facing
description.

A block ID is a fixed prefix of at most 46 bytes, such as `os-install-` or
`ceph-service-`, followed by the tail its objects contribute, such as a Machine
name or `<cluster>-crash`. When prefix and tail fit 63 bytes the ID is exactly
their concatenation, so an ID of at most 63 bytes never moves. A longer one
keeps the first 46 bytes of that concatenation, which hold the whole prefix,
without a trailing hyphen, then a hyphen and the first 16 hex digits of the
SHA-256 of the whole concatenation. The ID depends only on the concatenated
bytes, so a planner that builds `ceph-` plus `cluster-<name>` and a builder
that builds `ceph-cluster-` plus `<name>` name the same block at every length;
two names that share a long head name different blocks, and
no [object name limit](api.md#object-names) depends on a prefix or on the
services a cluster declares. A short name can spell a long name's hashed ID;
the plan then refuses with `records.block-identity-clash`, naming both objects
and the block, and the remedy renames one of them. A native name keeps its own limit on its own
field; no block ID becomes a native host, service or Kubernetes object name. Each is validated before lookup or path construction and never
comes from an Ansible role, play, task, host alias, or vendor response.

A context is identified by its name alone, under the
[context identity contract](contexts.md#identity-and-selection); Workspace
reserves it at creation, before input or operations exist.
State reconciliation allocates operation IDs as `op-` followed by 32 lowercase
hexadecimal characters from 128 OS cryptographically secure random bits. A
bounded run is numbered instead, under `run-`, so no identity can be read as
the other's.

Reserve operation candidates exclusively, checking existing identities; a
collision retries with fresh entropy at most 16 times. Random failure has no
clock, process-ID, hash or weaker fallback. Pending operations remain
attributable to their original identity. Corruption or contradictory mapping
refuses rather than allocating a replacement. Context data resides beneath
`contexts/<name>`; runtime records reside beneath its `state/`.

### Operation records

Reconciliation owns one operation subtree per context, beside the mutation
evidence it maintains, at `contexts/<name>/state/operations/`; its tree and the
member table of every record are in [record schemas](#record-schemas).

Its logs lie outside the store, under the
[log root](contexts.md#log-root) at `contexts/<name>/operations/<operation-id>/`.
`suspensions/<block-id>.json` is the record of a
[sign-on suspension](cli/cluster-sign-on.md#suspension-record) of a block that
operation holds, written only by `cluster sign-on suspend` and `resume` under
the exclusive lease; it moves no block state and no apply reads it.

`index.json` names at most one current operation. An index that fails closed
decoding, is noncanonical or is of another version is unreadable evidence: every
lifecycle command refuses `operations.record-unsupported`, with the exit its
[stop](cli/stops.md#operation-record-stops) names. One its validation refuses
`operations.record-invalid`, whose exit is `context delete --purge`, or
`--purge --allow-orphans` as the abandoning fallback.
Every other
operation directory is kept for audit and never named by the index: a
completed operation and one a removal superseded. A later command reads
one again only as the current operation's `source`, or as a member of the
lineage of the current operation or of its `source`, or, for `status` and for
a removal block's proof of what its dependencies' removal proved, as the
removals the current one replaces, each through the next one's `replaces`, and each counts toward the
[retained-operation bound](contexts.md#storage-locking-and-publication). The
lineage of an apply is that apply and the predecessors its records name, read
back oldest first through each one's own `predecessor`; a record that is missing
refuses `operations.record-missing`, and one that is no apply, repeats one
already read, or lies beyond that bound refuses `engine.records-damaged`, so no
walk ever reads its head as a root. A
fresh apply's `<operation-id>/` exists, holding only its empty `blocks/`, from
the transaction that raises its
[evidence](#context-mutation-evidence); its identity is allocated against every
operation directory, and its registration fills that directory without
counting it against the bound a second time. A claim that never registered
holds nothing to audit, so the next pristine publication, registration or
destroy that settles beside it [reclaims](#context-mutation-evidence) it.
`operation.json` binds the operation to its verb, context
identity, input revision and digest, plan digest, selected implementation and
automation identities, executable identity, and the Python and Ansible
[execution closure and contract fingerprints](#dependency-safety-during-recovery) it registered with.
It is immutable after publication. `status.json` holds its secret bindings,
durable state, log-fault flag and most recent update time. The `operation.json` of a
removal that replaces or widens another removal also names that removal
(`replaces`),
and an apply that adds to a completed one names it (`predecessor`), each an
optional member, below.

#### Registration links

Registration checks those links against
`previousPublished` before writing the plan, record or index. A contradiction
refuses `operations.defect`.

| Registration | Required links |
| --- | --- |
| Fresh apply | No `predecessor`, `restores`, `source` or `replaces`. |
| Additive apply | `predecessor` names the previously published apply. |
| Restoring apply | `restores` names the previously published completed staged destroy, and `predecessor` is that destroy's `source`. |
| Fresh destroy | `source` names the previously published apply, with no `replaces`. |
| Replacement destroy | `replaces` names the previously published destroy and both name the same `source`. |

An apply has no `source` or `replaces`. After registration, an operation
update preserves its links.

#### Frozen plans and block records

`plan.json` is the
immutable frozen plan: every block with its
description, dependencies, impacts, presentation groups, resolved
implementation identity, content digest and canonical secret-free request, and
for a removal block the inverse it states.
A block's dependencies, impacts, consumed authorizations and groups are always
lists, `[]` when empty and never `null`. A block may carry `prerequisites`, an optional member: predecessor
blocks it waits for, which scheduling never counts and the plan digest covers
only when present; one beside a record naming no `predecessor` refuses
`operations.record-invalid`. A removal block may carry `inverse`, an optional
member whose [members](#frozen-requests-and-contract-guards) are each present
only when stated, which the plan digest covers and the request digest does not.
Block records carry the block state and the number of attempts started, one
less than the next attempt's number; attempt and
resolution records carry their block, attempt and resolution numbers, phase,
outcome, effect, bounded evidence and timestamps. An effect attempt that ended
`failed`, `canceled` or `unknown`, and a resolution whose observation could not
run, also carry `failure`, the first diagnostic that attempt or observation
reported, its code, message and remediation, each bounded, an optional member
no settled attempt carries. An attempt logs it as `cause` before its `outcome`;
`status` reports it as the `failure` of a block that is not `done`, and, for an
unknown block no resolution read, as the reason
`its attempt ended <outcome> (<code>: <message>) and no observation has read it yet`. A resolution a fresh removal records
against an apply's block carries `removal`, so `status` explains it for the
removal's reading first. Every attempt and
resolution also names the build it ran under, `build`: the automation digest
the executable embeds, which the run's staged extraction holds, the block's content
digest, the executable's version and commit, and `modified` when its own stamp
says so. A start that adopts an interrupted record names the build that adopts
it. These records never
restate the request: the request an attempt or resolution acted on is its
block's in `plan.json`, which the operation's plan digest names and nothing
replaces. A running attempt may additionally publish one bounded `preparation`
object, recorded durably while the attempt is still running and before it is
permitted to change the host: its capability's durable authorization to act
on the host, as [attempt preparations](#attempt-preparations) rules: through
`Execution.Prepare`, or as a removal receipt through
`Execution.PrepareRemoval` (held by
`TestRemovalReceiptIsDurableBeforeContinuationAndReadOnlyOnResolution`). It is written once and never
replaced, so a later recovery can tell an attempt that was authorized to
change the host from one that never reached that point. A
lifecycle attempt publishes it through the acknowledged `prepared` record of
[the adapter result protocol](architecture.md#the-adapter-result-protocol): its
capability validates it, the runner records it, and only then is the adapter
acknowledged. A resolution observation publishes none, because an observation
authorizes no effect. An attempt's
record may also carry `warnings`, the bounded advisories its adapter's
completed result reported, each a `code`, `message` and optional `object` of
`kind` and `name`; they are written in the same write as its outcome, left out
when they would not hold or fit the record's bound, and never on a
resolution's record. They are presentation:
the run reports them once and `status` reports the latest attempt's, and
neither moves the attempt's outcome or its block's state.
The [log root](contexts/log-root.md#layout) owns the log tree;
[the output contract](cli/output.md#private-operation-logs) owns what each log
holds.

An optional member of a [record schema](#record-schemas) means no such member
when it is absent, so adding one does not move its record's version. A member
whose omission would mean anything else is required; the [development policy](project.md#design-priorities-and-non-goals)
keeps its version fixed without promising older records remain readable. An optional member
is compatible one way only: a build that does not know it decodes records
closed and refuses one that carries it as unsupported, so that
build cannot continue or remove an operation a build that writes the member has
worked. Such a refusal names the writer: an operation by its `executable`
member, every other record by its `build` member, each only when exactly
one member is spelled so in any case and it holds a valid identity in its
canonical encoding. A record of an operation directory that names none is
named by that `operation.json`'s `executable`, as its registering build. The
remedy is to continue or remove the operation with that build. When the record
itself names the running executable by SHA-256, the refusal says so and offers
the report and deletion below instead.

The controller hashes the executable it is running. The operation keeps the
registering executable's digest, version, commit and source modification flag
for its lifetime. Each attempt or resolution names the executable that performed
it. The digest distinguishes builds with the same source stamp, and
compatibility still requires the frozen contract and request proofs.

## Reading operation history

`history` reports the selected desired revision and the frozen
revision of each operation reachable from the current index, alongside the
[desired selection receipts](contexts.md#desired-revision-selection-history).
A ready context without desired input has an empty selection history. The read takes
the shared root hold. Each registration records the operation previously
published by the index, including across a completed destroy and a fresh
apply. The first registration writes an empty `previousPublished`. After
registration, this link carries chronology. Ownership and removal read `source`, `predecessor`,
`replaces` and `restores` ([step life](#step-life)), never it. History walks published, source, predecessor, restore and replacement
links and reports linked operations before the ones that refer to them. The
result includes those links, the floor and cluster scope of each staged
destroy, the build that registered each operation, and its frozen plan digest.
Each block lists attempt and resolution builds and failure codes where
recorded. Attempts
and resolutions appear by number, including
failures beneath an eventually successful operation. A resolution
recorded during destroy names that fact, and one it settled without reading
the target, the only removal resolution recording outcome `failed` with
effect `unknown`, reads `(during destroy, not read)` with proof `declared`;
the proof is derived from those members, never stored. An attempt
record published ahead of its block cursor reads `start-uncommitted` only
when it proves an interrupted start before the effect.

The result gives attempt outcome and effect separately. In `history`, the
`--operation` flag selects one linked operation by ID. An absent ID gives an
empty operations list. `--failed` keeps attempts and resolutions with
`failed` or `unknown` outcomes or a `start-uncommitted` phase, and drops
blocks and operations left empty. Selection and journal rows stay complete.
Both filters apply after the full history walk and give
`linked-records-filtered` coverage. The default is `linked-records-only`.
History reports recorded evidence and carries no native field observations. Later
selections carry their own revision IDs while operations continue to identify
their frozen revision. Selection history
lists the latest 64 receipts on the first page. The returned
`--cursor` resumes at the next older sequence for the same context's
recorded directory identity and committed selection head. If either changes, the reader
refuses and directs the operator to restart at the first page. The operation
rows retain their existing scope on every page. The read opens no frozen input
blobs. No directory listing
supplies an operation independently of the index and its links. The reader
refuses damaged lineage links with `engine.records-damaged`. An
operation link with no record keeps `operations.record-missing`. The
operation-store retention bound includes the head for each apply or
replacement walk and applies to the linked operation history. The
operation-area entry bound limits the history result. A changed operation index or block cursor during
the read refuses with `operations.history-moved`. History reads no adapter logs, opens
no secret and runs no host probe.

Held by `TestHistoryIncludesFailedAttemptBeforeSuccessfulRetry`,
`TestHistoryRefusesARestoreOfAnotherApply`, `TestHistoryPagesProjectReceiptCoverage`,
and `TestTheHistoryResultTablesMatchTheirShapes`.

### Context journal

Every admitted `apply`, `prepare`, `destroy`, admin credential update,
sign-on suspension or resumption and Machine power, media or BMC command,
and every other command that changes the context or reaches its Machines
(`context update`, `secret set`, `generate` and `delete`, `secret encryption
init` and `rotate`, `policy set` and `delete`, `machine trust`, and the
`machine rsh`, `exec` and `cp` and `cluster rsh` and `exec` sessions) leaves
one admission event and, when it returns, one terminal event in the context's
private `state/journal/` area. `machine enroll` journals as `prepare`. The
[journal event](#journal-event) and [horizon](#journal-horizon) records carry
attribution in their own budget, outside the operation area. Operation
records carry effect and ownership evidence. An admission names the verb, the verified
invoking account (see [security](security.md)), the writing build, the
normalized scope, the kinds of authorization with their declared targets, and
the confirmation mode. It is written after the command's own admission checks
and before its first effect, under the command's context lease and the journal
directory's own lock, which no effect runs under and which a writer waits for
only briefly. A command with no lifecycle admission is admitted at its first
context step, under that step's own locks and before its effect: the
publication of an updated input, the first secret or trust mutation, or, for a
session, once its material is lent and before its client runs
(`TestACommandIsAdmittedAtItsFirstContextStepBeforeItsEffect`,
`TestEffectfulCommandsJournalTheirVerbAndOutcome`,
`TestASessionIsAdmittedBeforeItRuns`). A refusal at that step or later closes
it as failed. A session with a nonzero client exit also closes as failed, and
the CLI returns the client's exit code. A preview or a refusal before
admission leaves no event. A call that only
settles or releases what the records already prove records one with
confirmation `not-required`. An
apply that automatically prepares and installs is one admission. A
finalization a command performs before its own decision is attributed as a
separate admission with phase `finalization`, so it never implies that the
later flow was confirmed. A bounded Machine command records one admission once
its first runtime is admitted and one combined outcome after all its workers
return, on the same context incarnation.

History never refuses a command: an actor that cannot be verified, a busy,
unreadable or damaged journal, or an exhausted sequence leaves the command
unattributed and lets it proceed. Each admission takes the next sequence;
events are created exclusively and never rewritten, and a terminal event
binds the exact admission bytes it closes, so a lost and reused slot is never
closed by another command. The journal keeps the latest 256 admissions. The
horizon is replaced, compare-and-swap, before any older event is removed, so
a crash leaves only owned remnants that the next admission removes, never a
gap in the retained window. Each event also records its write position and
the digest of the exact event written before it, and the horizon, replaced
after every event, names the last one, so an event removed, altered or
inserted from outside breaks a link a reader lists. The horizon lives beside
the events rather than in the context registry, because a registry write
takes the exclusive root lock and journal writers hold the root shared. A
writer appends after the last event the horizon and the events prove, past
any it cannot read, so damage never stops attribution
(`TestAJournalListsAnAlteredOrRemovedEventAndStillAdmits`). A registration
and every attempt or resolution name the admission that performed it. An
admission below the horizon reads as compacted. A command holds a
shared lock on its admission event from admission until after it wrote, or
gave up writing, its terminal event. The reader tests that lock under the
journal lock, which also serializes terminal writes. An open admission no
process holds reads as interrupted. A held event or a failed lock test leaves
the outcome unrecorded. A terminal event takes precedence over the lock
(`TestAnOpenAdmissionReadsInterruptedOnlyOnceItsCommandLetsItGo`). An area
without event-lock support uses later lifecycle admissions as evidence. Any
later lifecycle admission proves an earlier exclusive lease ended, and only
a later exclusive one proves a shared-lease batch ended. Other command verbs
do not participate in this inference
(`TestAnOpenBatchBesideALaterBatchIsNotInterrupted`). A record or event
another build wrote reads as written by that build, never as damage. History reads the journal in full
on each page and links each retained admission to the operations it
registered, continued or ran attempts of. A journal it cannot read at all,
each contradiction the journal shows, and an operation naming an admission of
another verb (both verbs and the admission event named) are listed as
contradictions, never refused
(`TestHistoryListsAnOperationNamingAnAdmissionOfAnotherVerb`,
`TestHistoryListsAnUnreadableJournal`). Next-step
offers repeat the selection of the latest retained apply that registered or
continued an unfinished operation. When the journal's rolling horizon or an
unreadable journal hides it, the offered apply carries `--dry-run`, so an offer never widens
what the operator selected
(`TestACompactedSelectionIsNeverWidenedIntoTheOfferedApply`). Nothing about
history refuses or withholds an offered command. `TestApplyAdmissionNeverCountsEarlierCalls` and
`TestContextJournalRetainsOnlyItsRollingWindow` check thousands of calls;
`TestAJournalKilledBetweenItsWritesReadsWhatItProves` checks each journal
write's crash. History excludes raw arguments, authorization tokens,
manifest values and adapter output.

History reads at every interrupted publication boundary:
`TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry` reads the
history page at every durable write of every journey, whether the process is
killed there, the invocation is cancelled there, or that one write fails and
the invocation continues, and again after the retry or the exits status names.
Following the exits status names from a killed store reaches the uninterrupted
end within the journey's bound, or leaves no operation running and no step
offered; a step that refuses passes only when a command its remedy names is
admitted.
Its kill points are a reviewed list, and every operation-store function that
makes a durable write names the kill points that judge it, so a new durable
write with none fails `TestEveryDurableWriteHasAKillPoint`.

### Compacting history after a whole destroy

A fresh apply admitted over a completed whole destroy replaces the history
before it with one checked summary when the context provably owns nothing
(OD63). Its protecting transaction decides this after the reclaim of stale
claims and before it surveys the area, and compacts only when every proof
holds:

- the index names that destroy: `done`, unstaged, with no log fault and no
  pending block;
- the mutation evidence reads pristine, the context holds no host
  reservation, and no Secret binding was held before the apply began;
- every `lifecycle.HistoryHold` the engine is given answers that nothing
  outside the operation records still needs the history. The custody hold
  checks for bindings and produced entries, including unproved entries, in
  the secret area lent by the protecting transaction;
- the destroy's ownership lineage and its records prove, and its fold holds
  every holding `done` and `absent`, `retained`, `leaving` or `abandoned`;
- every operation directory is one the index reaches, none holds a sign-on
  suspension, and every one reads valid.

Any proof that cannot be completed keeps the history, writes nothing and
refuses nothing: the apply registers over the destroy as it would without
compaction.

The summary, `history-summary-<sha256>.json` at the area root, is named by the
SHA-256 of its bytes. It folds in the previous summary and records the cycle
and operation counts, the oldest creation time, the completed whole destroy,
the directories this compaction retires, and the newest lingering holding
for each block and object. The store writes the summary exclusively and
durably, then publishes an index that names the summary and clears the
current operation. That index commits the compaction. The store then removes
each retired directory, starting with its records, along with any previous
summary and the retired operations' logs. It keeps the last
destroy's log until the next operation registers and moves the current log
link. A compaction killed
before its commit leaves the whole history, which the next fresh apply
compacts again to the same bytes; one killed after it leaves retired
directories that no longer read as started, and each later reclaim finishes
their removal (`TestACompactionKilledAtAnyWriteConvergesOnTheNextRun`).

A fresh apply can trim [Secret identity reservations](secrets.md)
after the summary index is committed and every retired operation directory
is gone. Operation registrations, statuses, rebinds, and update moves can
name Secret bindings, with their versions reachable through keyring metadata.
Attempt and resolution records in those directories retire with them. The
retained summary, journal, revisions and log links name operations,
revisions or authored Secret names and do not reopen a bound identity. The
keyring keeps live version IDs and all binding ID reservations. The trim rewrites the
same authenticated `store.json` under the protecting transaction's exclusive
lock, before the new claim or binding. A failed or interrupted trim leaves
the original reservations or the complete trimmed record. A fresh apply over
the committed summary can retry after reclaim finishes removing residue
(`TestReservationTrimFollowsTheCompactionCommitAndDirectoryCleanup`,
`TestAnInterruptedReservationTrimKeepsTheEarlierStore`).

Every read holds the summary to the digest its index names: changed bytes
refuse `engine.records-damaged`, and a missing summary
`operations.record-missing`. The [context journal](#context-journal) retains
its events and sequence across operation compaction, subject to its own
rolling horizon. History reports the summary, the operations after it and
the journal. Journal entries link to operations that remain in the history
(`TestHistoryAfterACompactionReportsTheSummaryBesideTheOperationsAfterIt`).
The abandonment inventory includes the summary's abandoned holdings
(`TestAbandonmentInventoryIncludesCompactedHoldings`).
A lab context so cycles apply and destroy
without reaching an operation bound
(`TestFiftyApplyAndDestroyCyclesStayWithinTheOperationBounds`).

### Record encoding and versions

Records are closed, canonical, bounded JSON published atomically beneath held
verified handles, with the directory and file modes of
[the context store](contexts.md#storage-locking-and-publication). An operation
record is at most 1 MiB, a plan record at most 6 MiB, the stored-plan bound of
the [operator-visible bounds](contexts.md#storage-locking-and-publication), an
attempt or resolution record at most 64 KiB, and an index at most 256 KiB.
Unknown fields, duplicate keys, noncanonical encodings and unsupported versions
refuse; there is no repair, migration or scan-based adoption of an unpublished
record. Every record and
frozen request is encoded, read closed and proved canonical by one
canonical-JSON implementation; each format keeps its own byte bound,
pre-decode bounds, trailing line feed and failure words. Each record's [schema](#record-schemas) names the operation-store constant
that holds its version: 1, or the sign-on suspension's string. A registration writes no other
operation version; a record that decodes closed and canonical but carries any
other version refuses `operations.record-unsupported`. `plan.json`
has no version member: a read rebuilds it through `NewPlan` and refuses
`operations.plan-other-build` naming the registering build unless the rebuild succeeds and its digest equals the stored one.
Every read of a frozen plan holds it to its
operation's record, as the registration did: a
`plan.json` whose digest or verb is not the one that record carries refuses
`operations.plan-mismatch`, however valid a plan it is, and one beside no
operation record refuses `operations.record-missing`, so a replaced plan is
never continued, removed, previewed or reported.
An attempt record is created exclusively, so a reused attempt number refuses
rather than overwriting durable evidence. An exclusively created record is
staged and then renamed without replacement, so its name appears only with
complete, synchronized bytes.

A record that fails closed decoding, as one carrying an unknown member does, is
noncanonical or carries another version refuses `operations.record-unsupported`;
a sign-on suspension's refusal reaches the operator as
[`engine.sign-on-suspension-damaged`](cli/cluster-sign-on.md#selection-and-refusals)
with its message. The refusal names the writer identified as above and the
version found when it moved. That identity is a recovery hint only; it admits no
other format or evidence. The remedy names that build, or else the build that
writes the version found. A record at this build's own version with no writer
identified, or the running executable named by the record or, at an unmoved
version, as the operation's registering build, is remedied by a defect report
with the unreadable record, then the context's deletion with `--purge`, adding
`--allow-orphans` unless its evidence is pristine, since Bootwright supports no
[restore](contexts.md#format-and-restore-boundary) of its records. When such a
record decodes once its unknown members are ignored, a later build may have
added an optional member, so the remedy first offers to continue or remove the
operation with that build, if one wrote it, before the deletion; a record that is
noncanonical or lacks a required member is damage. None of these
refusals sends the operator back to `status`, which needs the same unreadable
record.

A record with trailing data after it, over its bound or failing validation
refuses `operations.record-invalid`, with context deletion as its exit.
`operations.plan-other-build` is not a decode failure: it reports a frozen plan
whose rebuilt digest differs.

## Record schemas

The member tables of every record the operation store keeps, read by
`TestEveryRecordMemberHasASchemaRow`. The store's tree:

```text
contexts/<name>/state/journal/
  horizon.json
  event-<slot>.json
contexts/<name>/state/operations/
  index.json
  history-summary-<sha256>.json
  <operation-id>/
    operation.json
    status.json
    plan.json
    blocks/<block-id>/state.json
    blocks/<block-id>/attempt-NNNNNN.json
    blocks/<block-id>/attempt-NNNNNN-resolution-NNNNNN.json
    blocks/<block-id>/root-reset-NNNNNN.json
    suspensions/<block-id>.json
```

The [context journal records](#journal-record-schemas) lie in their own
`state/journal/` area beside the operation area. The history summary
lies beside `index.json`. A member
is `required` when the record always writes it, an empty value included; one its
record type tags `omitempty` is `optional` and its absence means what the row
says. Each table names the member paths the reflection of
its Go type lists, a slice as `[]`, so a member no row names, or a row naming no
member, fails the test.

### Index

`index.json`, version `operationstore.IndexVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the index version |
| `.current` | required; empty means no current operation | the one operation the index names, see [operation records](#operation-records) |
| `.update` | optional: absent means no retained update | the latest [update member](#update-member), the tip of the chain its `.update.prior` links; never the current operation |
| `.summary` | optional: absent means no compaction ran | the SHA-256 of the [history summary](#history-summary) every read is held to |
| `.executable` | required | the build that last published the index |
| `.executable.version` | required | the executable version |
| `.executable.commit` | required | the source commit |
| `.executable.sha256` | required | the executable bytes' lowercase SHA-256 |
| `.executable.modified` | required | whether the build used a modified source tree |
| `.schemaDigest` | required | the lowercase SHA-256 of the store schema stamp. A valid stamp this build does not support refuses with the recorded writer as the recovery hint. A different executable with the same supported stamp is not rejected on its identity alone. |

Machine access and power read the engine's decision state through
`Service.Standing` under the shared workspace lock.

### Operation

`operation.json`, version `operationstore.OperationVersion`. The store
publishes it exclusively before the index can name it, and never replaces it.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the record version |
| `.id` | required | the operation identity |
| `.verb` | required | `apply`, `destroy` or `update` |
| `.context` | required | the context the operation registered under |
| `.ownershipId` | required | the registry owner of the operation, verified against the held context before using the record |
| `.revision` | required | the content address of the desired input revision it froze; the [context store](contexts.md#frozen-input-and-provenance) verifies the bytes against it before any read |
| `.planDigest` | required | the digest `plan.json` must reproduce, see [record encoding](#record-encoding-and-versions) |
| `.automationDigest` | required | the automation identity it registered with |
| `.contracts` | required | implementation to execution contract fingerprint, see [dependency safety](#dependency-safety-during-recovery) |
| `.executable` | required | the registering executable |
| `.executable.version` | required; may be empty | its version |
| `.executable.commit` | required; may be empty | its commit |
| `.executable.sha256` | required | the SHA-256 digest of the running executable |
| `.executable.modified` | required | whether the source stamp records a modified checkout |
| `.closure` | tagged `omitempty`, required by `validateClosure` | the controller runtime closure its effects run in |
| `.closure.digest` | required | its identity over the runtime lock and interpreter ABI |
| `.closure.python` | required | the interpreter ABI release |
| `.closure.ansible` | required | the ansible-core release |
| `.previousPublished` | required; may be empty, empty for the first registration | the operation the index published before this one, checked at [registration](#registration-links) and retained for chronology |
| `.invocation` | optional: absent means no journal admission attributes it | the [context journal](#context-journal) admission sequence that registered it, of any verb |
| `.source` | required; may be empty, a destroy names its source | the applied operation a destroy removes |
| `.replaces` | optional: absent means it replaces no removal | the failed removal a fresh removal replaces or widens |
| `.stage` | optional: absent means a whole destroy or an apply | the frozen scope of a [staged destroy](#staged-destroy) |
| `.stage.floor` | optional: absent means an object seed | the lowest stage it takes back; exactly one of `floor` and `objects` |
| `.stage.clusters` | optional: absent means no cluster narrowing | the clusters a clusters, add-ons or machines floor narrows to |
| `.stage.objects` | optional: absent means a floor seed | the ordered set of `Kind/name` objects it takes back, never with `clusters` |
| `.stage.takenBack` | required | the ordered set of steps it takes back |
| `.stage.keptPower` | optional: absent means no kept host | the power each kept Machine must prove |
| `.stage.keptPower[].block` | required | the Machine step |
| `.stage.keptPower[].machine` | required | the kept Machine |
| `.stage.keptPower[].power` | required | `off`, `on` or `reachable` |
| `.deferredSourceProofs` | optional: absent means no proof is deferred | the source steps whose proof a keep-going destroy deferred, see [keep-going removal](#keep-going-removal) |
| `.predecessor` | optional: absent means no completed apply is extended | the completed apply an [additive apply](#additive-apply) adds to |
| `.restores` | optional: absent means no staged destroy is restored | the staged destroy a [restoring apply](#restoring-apply) restores |
| `.update` | optional: absent means an apply or a destroy; an update carries it | the side link of an [update member](#update-member) |
| `.update.over` | required | the operation the index named current when it registered: a completed apply or a done staged destroy |
| `.update.prior` | optional: absent means the first retained update | the update the index named before it |
| `.update.moves` | required | one move per step, ordered by step |
| `.update.moves[].step` | required | the holder step it updates in place |
| `.update.moves[].from` | required | the binding presenting the step when it registered |
| `.update.moves[].to` | required | the binding it issued: `from` with only its Secrets pinned to their current versions |
| `.update.moves[].secrets` | required | the ordered leaves it re-pinned |
| `.created` | required | the canonical UTC registration time |

### Operation status

`status.json`, version `operationstore.operationStatusVersion`. The store
creates status before it publishes the index. A subsequent state or binding
change replaces exactly the last status bytes the command proved, and does
not write the registration. Readers require the status to name the digest
of the exact registration in the same directory.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the status record version |
| `.registrationDigest` | required | the SHA-256 of the complete canonical registration, including its line feed |
| `.bindings` | required | the ordered secret bindings it holds |
| `.rebound` | optional: absent means no rebind | replaced binding to issued binding, see [bindings of a removal](#bindings-of-a-removal) |
| `.state` | required | the [operation state](#operation-state-precedence) its writer derived; a reader takes from it only that the operation finished (`done`) or paused at a boundary (`paused`) |
| `.pauseCause` | required for a paused operation, absent otherwise | `boundary`, a clean stop at an invocation boundary |
| `.logFault` | required | the latched [required-log fault](#required-log-faults) |
| `.updated` | required | the canonical UTC time of its last state write |

### Plan

`plan.json` has no version member, see [record encoding and versions](#record-encoding-and-versions). A block embeds the members of its `BlockDefinition`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.preparation` | optional: absent means no preparation | the purpose and scope of an explicit preparation |
| `.preparation.command` | required | the command that prepared |
| `.preparation.kind` | required | what it prepared |
| `.preparation.targets` | required | the resources it selected |
| `.withdraws` | optional: absent means none; a destroy only | each custodied `<block>/<output>` entry a whole destroy froze that no step of it produces, sorted, which its completion withdraws ([custody follows its effect](#custody-follows-its-effect)) |
| `.preparation.preparePrerequisites` | required | whether it prepared the prerequisites too |
| `.verb` | required | `apply`, `destroy` or `update` |
| `.blocks` | required | the blocks, in the plan's one canonical order |
| `.blocks[].id` | required | the block identity |
| `.blocks[].description` | required | its single-line description |
| `.blocks[].stage` | required | the stage it belongs to |
| `.blocks[].declaredStage` | optional | the declared stage when prerequisites raise the effective stage |
| `.blocks[].dependencies` | required; `[]` when empty | the block identities it waits for; a removal's list is its frozen order |
| `.blocks[].prerequisites` | optional: absent means none | predecessor blocks it waits for, never counted by scheduling |
| `.blocks[].clusterOwners` | optional: absent means no cluster owns it | at most two owning clusters |
| `.blocks[].exclusive` | optional: absent means it shares every host resource | host resources it does not share while it runs |
| `.blocks[].throttle` | optional: absent means unthrottled | the key that bounds concurrent blocks |
| `.blocks[].impacts` | required; `[]` when empty | the effects it performs, in bounded single-line text |
| `.blocks[].consumes` | required; `[]` when empty | the authorizations it consumes |
| `.blocks[].groups` | required; `[]` when empty | its [presentation groups](#presentation-groups-and-implementation-identity) |
| `.blocks[].groups[].id` | required | the group identity |
| `.blocks[].groups[].description` | required | its description |
| `.blocks[].groups[].machines` | required | the ordered Machines it covers |
| `.blocks[].relaxation` | optional: absent means none | the removal-time relaxation method |
| `.blocks[].hosts` | required on an apply block, `[]` when empty; absent on a removal block | the step's [apply host column](#apply-host-column), ordered by Machine |
| `.blocks[].hosts[].machine` | required | a Machine the step lands on or reaches |
| `.blocks[].hosts[].power` | required | `off`, `on` or `none` |
| `.blocks[].hosts[].placed` | optional: absent means false | whether the step lands on it |

#### Removal inverse

| Member | Presence | Meaning |
| --- | --- | --- |
| `.blocks[].inverse` | optional: absent means none; only a removal carries it | what the removal states, see [frozen requests](#frozen-requests-and-contract-guards) |
| `.blocks[].inverse.leavesWith` | optional | the removal blocks its effect leaves with |
| `.blocks[].inverse.keptHosts` | optional | the kept Machines a staged removal is complete on |
| `.blocks[].inverse.blanks` | optional | the kept Machines whose root disks it blanks |
| `.blocks[].inverse.covers` | optional | a Machine step's host coverage |
| `.blocks[].inverse.needs` | optional | a host-bound step's [retirement need](#retirement-need-and-host-coverage) |
| `.blocks[].inverse.survivors` | optional | the provided hosts its effects survive on |
| `.blocks[].inverse.survivors[].machine` | required | the surviving host |
| `.blocks[].inverse.survivors[].removedBy` | optional: absent means left | the step that removes its effects there |
| `.blocks[].inverse.effects` | optional | the step's located effects, see [removal dispositions](#removal-dispositions) |
| `.blocks[].inverse.effects[].class` | required | the effect's class |
| `.blocks[].inverse.effects[].location` | required | where the effect lives |
| `.blocks[].inverse.effects[].object` | required | the object phrase |
| `.blocks[].inverse.effects[].disposition` | required | what the removal does about it |
| `.blocks[].inverse.effects[].disposition.kind` | required | `removed`, `leaves-with`, `retained`, `absent` or `taken-back-by` |
| `.blocks[].inverse.effects[].disposition.blocks` | `leaves-with` and `taken-back-by` only | the covering steps it leaves with, sorted: one for a Machine's location, each node's for a cluster; the one step that takes it back |
| `.blocks[].inverse.effects[].disposition.reason` | `retained` only | the reason code it is kept |
| `.blocks[].inverse.effects[].disposition.exit` | optional, `retained` only | what the operator does about a kept effect the capability names |
| `.blocks[].inverse.basis` | optional: absent means its removal runs | `declared`: the engine settles the step by declaration |
| `.blocks[].inverse.recorded` | optional | what the apply records decided at planning, see [frozen requests and contract guards](#frozen-requests-and-contract-guards) |
| `.blocks[].inverse.recorded.answer` | required | `no-action`, `guest`, `probe` or `skip` |
| `.blocks[].inverse.recorded.waitSeconds` | `probe` only | the frozen probe wait, 60 to 3600 seconds |
| `.blocks[].inverse.recorded.absent` | optional | sorted keys of the effects the records prove absent |
| `.blocks[].inverse.hosts` | optional: absent means no power need | the step's [removal power need](#power-before-a-new-apply-or-destroy) per Machine, ordered by Machine, off before on |
| `.blocks[].inverse.hosts[].machine` | required | the Machine |
| `.blocks[].inverse.hosts[].power` | required | `off` or `on` |
| `.blocks[].inverse.influence` | optional | the Machines the step's services can change |
| `.blocks[].inverse.unread` | optional: absent means its check reads its target | `true`: the step runs its removal, and its check reads nothing (`Removal.Reads` false); never beside `basis` |
| `.blocks[].inverse.phase` | optional: absent means an ordinary step | its [removal phase](#online-and-pre-stop-removal-order): `pre-stop`, `online` or `deferred-stop` |
| `.blocks[].inverse.inverted` | optional: absent means its dependencies are its inverted edges | the inverted edges its frozen order was derived from, `[]` when it had none |
| `.blocks[].inverse.replaySafe` | optional: absent means not | whether an inconclusive attempt of the step is retried once |
| `.blocks[].inverse.onKept` | required in a destroy plan this build freezes | what its removal does while its hosts stay: `untouched`, `records`, `blank`, `online`, `with-cluster` or `refuses`, derived from the [kept declaration](#capability-contract) |
| `.blocks[].inverse.onReleased` | required in a destroy plan this build freezes | what happens to its effect when its hosts are released: `leaves`, `erase` or `refuses` |
| `.blocks[].inverse.keptReason` | `refuses` kept mode only | the capability's one-line reason it refuses on kept hosts |
| `.blocks[].inverse.relaxed` | optional: absent means no part of the step is relaxed | ordered Machine parts relaxed on a step that still runs ([abandoned removal](#abandoned-removal)) |
| `.blocks[].inverse.relaxed[].machine` | required | the Machine of the relaxed part |
| `.blocks[].inverse.relaxed[].method` | required | `abandon`, `metadataClear`, `retain` or `powered-off` |

#### Block implementation and proof

| Member | Presence | Meaning |
| --- | --- | --- |
| `.blocks[].kind` | required | the object kind; `StopGate` names a removal's [stop step](#stop-steps), whose request lists its Machine blocks and Machines |
| `.blocks[].object` | required | the object name |
| `.blocks[].implementation` | required | the resolved implementation identity |
| `.blocks[].contentDigest` | required | the implementation content digest |
| `.blocks[].request` | required | the canonical secret-free request, a JSON object the table does not descend into |
| `.blocks[].proofWindow` | optional: absent means its proof does not expire; only an apply carries it | the [proof window](#proof-windows) the read-only block declares |
| `.blocks[].proofWindow.dependent` | required | the one direct dependent that uses the proof |
| `.blocks[].proofWindow.lifetimeSeconds` | required | how long the proof stays valid, 1 to `reconciliation.MaxProofLifetimeSeconds` seconds |
| `.blocks[].requestDigest` | required | the request's frozen digest |

### Block record

`blocks/<block-id>/state.json`, version `operationstore.BlockRecordVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the record version |
| `.block` | required | the block identity |
| `.state` | required | the [block state](#block-transitions) |
| `.attempts` | required | the attempts started, one less than the next attempt's number |

### Attempt and resolution

`attempt-NNNNNN.json` and its resolutions, version `operationstore.AttemptVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the record version |
| `.block` | required | the block identity |
| `.number` | required | the attempt number |
| `.resolution` | required | zero for an attempt, the resolution number for an observation |
| `.invocation` | required | the [context journal](#context-journal) admission sequence that ran it, of any verb; zero when no admission attributes it, as for a removal's resolution of its source's blocks, which runs before the removal is admitted |
| `.removal` | optional: absent means not a removal's observation | set on a resolution a fresh removal records against an apply's block; with outcome `failed` and effect `unknown` it is a declared resolution, which history marks (no stored proof member) |
| `.phase` | required | `running` before the effect, `observed` once an outcome exists |
| `.outcome` | required; empty while running | the [attempt outcome](#attempt-outcomes) |
| `.effect` | required; empty while running | the recorded effect state |
| `.evidence` | required; `null` while running | bounded evidence, an object the table does not descend into |
| `.preparation` | optional: absent means none published | the before-state or removal receipt published while running |
| `.failure` | optional: absent means no diagnostic | the first diagnostic of an unknown outcome or unrun observation |
| `.failure.code` | required | its code |
| `.failure.message` | required | its message |
| `.failure.remediation` | optional | its remedy |
| `.warnings` | optional: absent means none; never on a resolution | the adapter's bounded advisories |
| `.warnings[].code` | required | the advisory code |
| `.warnings[].message` | required | its message |
| `.warnings[].object` | optional | the object it concerns |
| `.warnings[].object.kind` | required | its kind |
| `.warnings[].object.name` | required | its name |
| `.renewed` | optional: absent means no renewal; only on an attempt | the sorted proof blocks a [renewal](#proof-windows) returned to pending; the attempt reads outcome `failed` and effect `no-effect`, and its block `pending` |
| `.build` | required | the build that ran it |
| `.build.automationDigest` | required | the automation digest the executable embeds |
| `.build.contentDigest` | required | the block's content digest |
| `.build.executable` | required | the executable identity |
| `.build.executable.version` | required; may be empty | its version |
| `.build.executable.commit` | required; may be empty | its commit |
| `.build.executable.sha256` | required | the SHA-256 digest of the running executable |
| `.build.executable.modified` | required | whether the source stamp records a modified checkout |
| `.started` | required | the canonical UTC start time |
| `.updated` | required | the canonical UTC time of its last write |

### History summary

`history-summary-<sha256>.json`, version `operationstore.HistorySummaryVersion`, written by a [compaction](#compacting-history-after-a-whole-destroy); 1 MiB.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the summary version |
| `.ownershipId` | required | the context owner it belongs to |
| `.cycles` | required | the compactions folded into it, at least one |
| `.operations` | required | the operations every compaction retired |
| `.since` | required | the canonical UTC creation time of the oldest retired operation |
| `.through` | required | the completed whole destroy this compaction was taken over |
| `.through.operation` | required | its operation |
| `.through.revision` | required | its input revision |
| `.through.updated` | required | the canonical UTC time of its last write |
| `.compacted` | required | the operation directories this compaction retired, sorted, at most 1024 |
| `.lingering` | required | the holdings still on a host, sorted by block, kind and object, at most 1024 |
| `.lingering[].operation` | required | the whole destroy that left it |
| `.lingering[].block` | required | the block that held it |
| `.lingering[].kind` | optional: absent means none | its object kind |
| `.lingering[].object` | optional: absent means none | its object |
| `.lingering[].life` | required | `retained`, `leaving` or `abandoned` |

### Sign-on suspension

`suspensions/<block-id>.json`, written only by `cluster sign-on`, see its [record](cli/cluster-sign-on.md#suspension-record). Its version is the string `operationstore.SuspensionVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.block` | required | the sign-on block |
| `.preparation` | required | the block's read-only before state, a bounded object the table does not descend into |
| `.request` | required | the block's request digest |
| `.state` | required | `suspending`, `suspended` or `resuming` |
| `.version` | required | the string `sign-on-suspension-v1` |

### Root reset

`blocks/<block-id>/root-reset-NNNNNN.json` in the operation that owns a kept
Machine block, version `operationstore.RootResetVersion`, written only by the
[staged destroy](#staged-destroy) step that blanked that Machine's root disk,
once that step proved the blank root. Numbers run from `000001` without a gap,
one record per removal and step; a repeat must carry the same evidence. The
last record's evidence is the block's evidence from then on, read in place of
the apply's settled evidence wherever the block's previous or dependency
evidence is read; the reset that writes a record reads the evidence before it.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the record version |
| `.block` | required | the kept Machine block |
| `.number` | required | its number in the block's root resets |
| `.removal` | required | the staged destroy that blanked the root |
| `.step` | required | the removal step whose plan froze the blanking |
| `.evidence` | required | the block's evidence after the reset, an object the table does not descend into |
| `.recorded` | required | the canonical UTC time it was written |

## Journal record schemas

### Journal event

`state/journal/event-<slot>.json`, version `operationstore.JournalVersion`,
read by [operation history](#reading-operation-history). Admission `n` is
slot `2n-1` and its terminal event slot `2n`; see the
[context journal](#context-journal).

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the journal version |
| `.owner` | required | the registry owner of the context the event belongs to |
| `.sequence` | required | the admission sequence the event belongs to |
| `.position` | required | the event's place among every journal write, from 1 |
| `.previous` | optional: absent means the first write | the SHA-256 of the exact bytes of the event written before it |
| `.executable` | required | the build that wrote the event, named when a reader cannot read it |
| `.executable.version` | required; may be empty | its version |
| `.executable.commit` | required; may be empty | its commit |
| `.executable.sha256` | required | the SHA-256 digest of the writing executable |
| `.executable.modified` | required | whether the source stamp records a modified checkout |
| `.recorded` | required | the canonical UTC time of the event |
| `.admitted` | optional: absent means a terminal event | what the admission admitted |
| `.admitted.verb` | required | `apply`, `prepare`, `destroy`, `credential-update`, `sign-on-suspend`, `sign-on-resume`, `power-on`, `power-off`, `power-restart`, `media-eject`, `bmc-restart`, `context-update`, `secret-set`, `secret-generate`, `secret-delete`, `secret-encryption-init`, `secret-encryption-rotate`, `policy-set`, `policy-delete`, `machine-trust`, `machine-rsh`, `machine-exec`, `machine-cp`, `cluster-rsh` or `cluster-exec` |
| `.admitted.operation` | optional: absent means none | the operation the admission registers, continues or finalizes |
| `.admitted.phase` | optional: absent means the command itself | `finalization`: a recovered finalization attributed apart from the command that found it |
| `.admitted.actor` | required | the verified invoking account |
| `.admitted.actor.uid` | required | its numeric user id |
| `.admitted.actor.login` | required | its login name |
| `.admitted.scope` | required | the normalized scope the command selected |
| `.admitted.scope.floor` | optional: absent means a whole destroy or no destroy | the floor of a staged destroy |
| `.admitted.scope.stages` | optional: absent means every stage | the stages an apply may start |
| `.admitted.scope.until` | optional: absent means no add-on stop | the add-on instance it stops after |
| `.admitted.scope.clusters` | optional: absent means every cluster | the clusters it targets |
| `.admitted.scope.machines` | optional: absent means every Machine | the Machines it targets |
| `.admitted.scope.preparation` | optional: absent means not a preparation | its purpose and scope |
| `.admitted.scope.preparation.command` | required | the command that prepares |
| `.admitted.scope.preparation.kind` | required | what it prepares |
| `.admitted.scope.preparation.targets` | required | the resources it selects |
| `.admitted.scope.preparation.preparePrerequisites` | required | whether it prepares the prerequisites too |
| `.admitted.authorization` | optional: absent means none | the kinds of authorization given, never a value |
| `.admitted.authorization[].kind` | required | `data-loss`, `abandon`, `erase`, `powered-off`, `rollback`, `rebind`, `unregistered` or `force` |
| `.admitted.authorization[].target` | optional: absent means the whole plan | the declared object it names |
| `.admitted.confirmation` | required | `interactive`, `unattended` or `not-required` |
| `.terminal` | optional: absent means an admission | the command's outcome as one digit, named as [history](#reading-operation-history) reads it |
| `.nonce` | optional: absent means a terminal event | the admission's random identity, so a lost and rewritten slot is never closed by an earlier command |
| `.admissionDigest` | optional: absent means an admission | the SHA-256 of the exact admission bytes the terminal event closes |

### Journal horizon

`state/journal/horizon.json`, version `operationstore.JournalVersion`,
written with the first event and replaced, compare-and-swap, after every
event, so it names the last event written.

| Member | Presence | Meaning |
| --- | --- | --- |
| `.version` | required | the journal version |
| `.owner` | required | the registry owner of the context |
| `.executable` | required | the build that last replaced the horizon |
| `.executable.version` | required; may be empty | its version |
| `.executable.commit` | required; may be empty | its commit |
| `.executable.sha256` | required | the SHA-256 digest of the writing executable |
| `.executable.modified` | required | whether the source stamp records a modified checkout |
| `.oldest` | required | the oldest retained admission; every earlier one reads as compacted |
| `.sequence` | required | the latest admission sequence written |
| `.position` | required | the position of the last event written, 0 before any |
| `.removed` | required | how many compacted events were removed, so a writer that finds every other event accounted for reads none |
| `.digest` | optional: absent before any event | the SHA-256 of that event's exact bytes |
| `.anchors` | optional: absent means none | the position and digest of each compacted event a retained event, or the next write, follows |
| `.anchors[].position` | required | the compacted event's position |
| `.anchors[].digest` | required | the SHA-256 of its exact bytes |

## State machine

| Durable state | Allowed lifecycle transition |
| --- | --- |
| no operation, or completed destroy | start a fresh apply; a `destroy`, with or without `--from-stage`, settles without effect, over no operation first releasing what an interrupted registration left |
| no operation beside evidence or records no index accounts for | none: `apply` and `destroy`, with or without `--stage` or `--from-stage`, refuse, naming `context delete --purge`, with `--allow-orphans` unless the evidence is pristine, which cannot list what it abandons over evidence the guard cannot read |
| completed destroy holding a block that is not `done` | none: `apply` and `destroy`, with or without `--stage` or `--from-stage`, refuse, naming `context delete --purge`, with `--allow-orphans` unless the evidence is pristine, which cannot list what it abandons over evidence the guard cannot read |
| apply running | continue that exact apply, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| apply failed | continue that exact apply, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| apply failed, every block `done` | an `apply` finalizes it, recording it `done` and publishing its implied evidence, or start a fresh destroy of its whole frozen plan; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| apply paused | continue that exact apply under any stage selection, or start a fresh destroy of the blocks it started; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| apply unknown | continue it, resolving every unproved block first and then retrying what resolution leaves `failed` (D146), or start a fresh destroy of the blocks it started, which resolves them first; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| apply done | start a fresh destroy of its whole frozen plan and its predecessors', which first resolves every unproved block; an `apply` of the unchanged input settles without effect, an [inert edit](#change-after-apply) settles with a zero-step record, an input that only adds add-on instances or a CephSignOn starts an [additive apply](#additive-apply), and apply refuses other changed input; it also refuses while a block of these plans is not `done`, naming that destroy and `context delete --purge`; `destroy --from-stage` starts a fresh [staged destroy](#staged-destroy) of its scope, settles without effect when the apply started no step in it, and refuses `destroy.stage-keeps-unfinished` while a step it would keep is not `done` |
| destroy running | continue that exact destroy, or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves every unproved block first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it |
| destroy paused | continue that exact destroy, or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves every unproved block first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it; one paused on a source proof a keep-going destroy deferred admits the blocks it holds only once that proof reads positive, and an [abandoned removal](#abandoned-removal) ends it without that proof |
| destroy failed | start a fresh destroy of what it has not removed; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it |
| staged destroy done (trimmed) | every block is `done`; `apply` starts a [restoring apply](#restoring-apply), which refuses an input or build that would change a step the context keeps, that declares a step no staged destroy took back, or that drops a taken-back step reading a kept step's produced output, and then the preview and next action name `destroy`; an input that declares none of the taken-back steps settles; `destroy` starts a fresh destroy of what the context still owns, which replaces the staged destroy; `destroy --from-stage` settles without effect when what the staged destroy froze covers it, at the same or a later stage naming the clusters it froze, a subset of them, or none when it froze none, and otherwise starts a fresh staged destroy of what the context still owns, which replaces it; `context update` is admitted, since the context guard allows an update over `{none, retained}` and refuses disposal over its retained ownership, which the staged destroy keeps for the steps the context keeps |
| staged destroy running, paused, unknown or failed | the row of that destroy's state, at the stage and clusters it froze: `destroy`, or `destroy --from-stage` at that stage with those clusters, continues it, or replaces a failed one with a fresh staged destroy of what it has not removed; `destroy --from-stage` at an earlier stage, or naming more clusters or none, replaces it with a fresh staged destroy of what the context still owns, [widening](#staged-destroy) it and resolving its unproved blocks first; at a later stage, or naming clusters that leave out one it froze, it refuses |
| restoring apply running, paused, unknown or failed | the row of that apply's state: `apply` continues it; `destroy` starts a fresh destroy of what the context owns, the steps it started and every step it keeps; `destroy --from-stage` starts a fresh staged destroy of what the context owns, which also takes back the steps it never started |
| destroy unknown | continue it, resolving every unproved block first and then retrying what resolution leaves `failed` (D146), or, under a relaxation its frozen plan does not hold, start a fresh destroy of what it has not removed, which resolves them first; `destroy --from-stage` refuses `destroy.stage-changed`, since any floor would narrow it |

For an apply that names a predecessor, every fresh destroy these rows start also takes back the whole frozen plan of each predecessor ([removal over a lineage](#removal-over-a-lineage)).

Before any row, an operation whose blocks are all `done` is
[finalized](#lifecycle-unit) first while its record, evidence, reservations or
Secret bindings do not yet say it completed; a running, unknown or failed one
only by its own verb. That finalization is a transition of this rule: the
decision marks it, and the verb performs it and then decides again from what
it left. A continuation refuses records that
contradict what its operation started before it restores, raises or marks
anything ([continuation and removal](#continuation-and-removal)). Beside any
row, a continuation or removal that reopens a Secret binding the context's
keyring no longer lists, or can no longer read, refuses, and the context's
only exit is an orphan-acknowledged deletion, because Bootwright supports no
[restore](contexts.md#format-and-restore-boundary) of a keyring
([continuation and removal](#continuation-and-removal)).

Changed desired state never turns continuation into reconciliation. A
continuation verifies, before doing work, the operation's verb, its context
identity and input revision, the plan digest its
record names, the block states and attempt counts it read (unchanged since the
command read them), that this executable supports the saved blocks'
[execution contracts](#dependency-safety-during-recovery), and the
host binding with completed setup. Only a fresh
apply binds, so a continuation whose context the controller state records no
binding for names the `destroy` that supersedes its operation where one may,
and otherwise the context's deletion, never an `apply` or a restoration of
the binding. Each block then runs the capability this executable offers under the
implementation identity the block froze. A block whose implementation this
executable does not offer refuses before its attempt or resolution starts. A
block's content digest travels with the block: a removal keeps the one its apply
froze, and execution checks it against the current implementation contract.

The durable state and outcome tables describe transition behavior.
`TestTransitionTablesMatchSpec` drives that code with their rows.

### Base transition rules

The classifier takes the first matching rule. Admission checks the selected
scope, authorizations, record integrity and recovered effects.

| Rule | Transition | When |
| --- | --- | --- |
| `empty-destroy` | `settle` | The context holds no operation and the requested verb is destroy. |
| `empty-start` | `fresh` | The context holds no operation. |
| `finish-settled-blocks` | `finalize` | Every block is done, and either finalization is due or the same verb resumes a running, unknown or failed record. |
| `replace-with-removal` | `replace-removal` | Destroy supersedes an incomplete apply or a failed destroy. |
| `unfinished-other-verb` | `refuse` | An incomplete operation holds the context and the verb differs. |
| `unfinished-unproved` | `resolve` | An incomplete operation still has an unproved block. |
| `unfinished-continuation` | `continue` | The current operation is incomplete. |
| `inconsistent-finished-removal` | `refuse` | A completed destroy still holds unsettled blocks. |
| `add-to-apply` | `add` | Apply requests an addition to a completed apply. |
| `repeat-completed` | `settle` | The requested verb matches the completed operation. |
| `start-other-verb` | `fresh` | The requested verb differs from the completed operation. |

### Base transition matrix

An incomplete operation has pending blocks unless the standing says its
blocks settled. An unknown operation with pending blocks has an unproved
block. The admitted transitions for staged destruction and restoring apply
also depend on the scope and retained-ownership checks above.

| Standing | Apply rule | Destroy rule |
| --- | --- | --- |
| empty | `empty-start` | `empty-destroy` |
| apply running | `unfinished-continuation` | `replace-with-removal` |
| apply paused | `unfinished-continuation` | `replace-with-removal` |
| apply failed | `unfinished-continuation` | `replace-with-removal` |
| apply unknown | `unfinished-unproved` | `replace-with-removal` |
| apply done | `repeat-completed` | `start-other-verb` |
| apply done, additive | `add-to-apply` | `start-other-verb` |
| apply running, blocks settled | `finish-settled-blocks` | `replace-with-removal` |
| apply unknown, blocks settled | `finish-settled-blocks` | `replace-with-removal` |
| apply failed, blocks settled | `finish-settled-blocks` | `replace-with-removal` |
| destroy running | `unfinished-other-verb` | `unfinished-continuation` |
| destroy paused | `unfinished-other-verb` | `unfinished-continuation` |
| destroy failed | `unfinished-other-verb` | `replace-with-removal` |
| destroy unknown | `unfinished-other-verb` | `unfinished-unproved` |
| destroy done | `start-other-verb` | `repeat-completed` |
| destroy running, blocks settled | `unfinished-other-verb` | `finish-settled-blocks` |
| destroy unknown, blocks settled | `unfinished-other-verb` | `finish-settled-blocks` |
| destroy failed, blocks settled | `unfinished-other-verb` | `finish-settled-blocks` |
| destroy done, pending blocks | `inconsistent-finished-removal` | `inconsistent-finished-removal` |
| destroy done, finalization owed | `finish-settled-blocks` | `finish-settled-blocks` |

Held by `TestTransitionTablesMatchSpec`.

## Recorded attempt and resolution outcomes

### Attempt outcomes

An attempt records the effect and block state its capability's outcome
justifies. An outcome outside this set, and `abandoned` from a capability, is
recorded as `unknown`, and an attempt
its invocation's cancellation interrupted as `canceled`, whatever it reported.
Only the engine records `abandoned`, for a removal step the operator
[leaves in place](#abandoned-removal), whose attempt runs no adapter.
An attempt whose required log failed before its outcome was logged records a
reported `failed` as `unknown`, because a typed failure proves less than
completion, and one whose log could not be created records `unknown` without
running its effect. The recorded outcome is the cautious join of the outcome
the attempt returned and the certainty of every [stop](cli/stops.md) in its
error, whether its capability or the engine's own effect inside the attempt
raised it (moving produced material into custody before a removal, the
readiness and power-off of a removal's stop step, block admission, the
power-on before an added block): a failure is recorded `failed` only when none
of its stops is of certainty `unproved`, and `unknown` otherwise. An attempt
that reports `changed` or `unchanged` with evidence its capability's own
validator rejects records `failed` with effect `unknown`, or `unknown` with
effect `unknown` for an apply of a block that produces material, the reported bytes kept,
and stops `engine.evidence-rejected` joined to any error its run returned
([capability contract](#capability-contract)). A
capability's refused proof of a finished run (its postcondition, its
`Proved` check or an unusable outcome) returns `unknown`, unless every stop it
raised is a declared retry boundary, which records `failed`
(`TestTransitionTablesMatchSpec`, the second table below). A retry boundary is
a stop of certainty `possible` that names why it is one and is raised only
once every effect of its run has returned and is journaled, so the retry
converges without an observation first: a listener presenting another
certificate than the one its run bound (`service.certificate-mismatch`,
`artifact.certificate-mismatch`). A Ceph readiness wait that reached its bound
(`ceph.readiness-timeout`) is not one: its wait may run a remedy inside its
window, so its attempt records `unknown` and the next apply observes the block
before it retries it. A refusal its adapter raises before its
block's first effect has its own stop of certainty `none`, such as
`ceph.precondition-unmet` and `vsphere.machine-refused`, so its attempt records
`failed` and the next apply retries it without observing it. The contract
suite holds every capability to the join: a stop a refused proof raises is
`unproved` unless it is a declared retry boundary
(`TestEveryCapabilityHonoursTheCapabilityContract`).
The adapter run's own endings are the stops of the catalog's
[adapter run section](cli/stops.md#adapter-run-stops). A run its own deadline
ended reports `runner.deadline`, naming its block and the deadline. A stop
whose supervisor did not prove its tree ended, past its termination bound, at
the runner's backstop or by any end but its proven status, reports `runner.stop-unproved` rather than a
cancellation or that deadline, because an effect may still run. A failed exit the runner did not cause
names how the adapter ended, `(exit status N)` or `(signal NAME)`, and, as a
deadline does, the step it was in: `, during step <group>`, the last
[group](architecture.md#adapter-warnings-and-group-progress) still running,
when its id is lowercase letters, digits, `.` and `-`. One before
the adapter loaded its request reads that it exited before it loaded its
request, so it performed no effect. One whose host stopped answering after the
adapter loaded its request reports `runner.host-lost`, of certainty
`unproved`, because an effect may still run there, so its attempt is
observed before any retry
(`TestAHostLostAfterTheLoadLeavesTheEffectUnproved`). A broken protocol names what broke it: a
record that is not canonical, names a phase the run does not admit, carries the
wrong members, passes the record or line bound, or arrives where the run does
not admit it.

| Adapter outcome | Effect state | Block |
| --- | --- | --- |
| `changed` | `completed` | `done` |
| `unchanged` | `completed` | `done` |
| `failed` | `unknown` | `failed` |
| `canceled` | `unknown` | `unknown` |
| `unknown` | `unknown` | `unknown` |
| `abandoned` | `no-effect` | `done` |

| Returned outcome | Its error carries | Recorded outcome |
| --- | --- | --- |
| `failed` | a stop of certainty `unproved` | `unknown` |
| `failed` | no stop of certainty `unproved` | `failed` |
| `unknown` | anything | `unknown` |
| a refused proof of a finished run | only declared retry boundaries | `failed` |
| a refused proof of a finished run | any stop but a declared retry boundary | `unknown` |

A typed failure proves nothing about the target, so its effect stays `unknown`,
yet its block is `failed` rather than `unknown`: the retry that follows
[converges](#converging-an-effect) whatever the attempt left. An adapter's
attempt never records `no-effect` or `partial`; only a resolution and an
abandonment do. A canceled attempt
stays `unknown` even when its adapter proves it performed no effect, because
the next verb's resolution reads it read-only.

The evidence an attempt records is its receipt. The engine records it as its
capability returned it and never interprets it, and only the capability that
wrote it decodes it again; no engine check holds a capability to evidence
naming the target or to an outcome the step proved. The enrollment account
capability records `changed` on every apply and destroy, whether its worker
created or removed the account or found it so, with evidence of the request
digest and `ready` or `absent` alone, so its receipt proves no fact about the
account beyond the postcondition its worker read.

### Run deadlines

A block's run deadline is derived from its frozen request alone: the work its
budgets allow and the stop grace it declares (`termination.graceSeconds`,
[process boundary](security.md#process-boundary)). A capability whose family
the engine bounds offers it through `lifecycle.Bounded`; at plan time the
engine reads each planned block's bound and refuses one past its family's
ceiling with `plan.deadline-exceeded`, naming the block, its deadline, the
count and unit that drove it, and the ceiling, so nothing is registered.
Nothing is clamped to fit. A held family's ceiling is `MaxDeadline`: the
add-on instance, cluster networking, the mirror fills, whose per-item
budgets their requests freeze, the Agent media build, and Ceph host and
service-unit calls that declare this ceiling. An installation's
ceiling is derived from the largest shape the build admits
([managed OS budgets](managed-os.md#budgets)). An Agent cluster
installation is uncapped: its deadline grows with its rounds of nodes and
no ceiling holds it ([D235](milestones/backlog.md#d235) (3)). The size-dependent
Ceph cluster, core and NVMe-oF calls also use their full frozen deadlines,
with each native call still bounded ([Ceph](ceph.md#cluster-execution-budget)). A bound that
names no ceiling and is not uncapped refuses. The runner signals the
adapter at the deadline less the grace, so the whole stop ends within the
deadline.

A capability that starts a native asynchronous task, such as a vCenter clone,
records its intent through the attempt's acknowledged prepared record before
its first native effect. A task still running at its bound is left to
finish and the attempt ends unknown; only a stop cancels it, within the
declared grace. A creation since that intent that the native task list or
event history shows has not ended reads unknown with cause `in-flight`, in
observation and in a quiescence probe alike, and no absence is proved while
it lasts
([vSphere media and removal](substrates.md#media-and-removal)).

### Resolution outcomes

A resolution is the read-only observation that
[converging an effect](#converging-an-effect) defines, and it is the only way
an unproved block moves. An operator starts one only by repeating the
operation's verb: a continuation observes every unproved block before it starts
anything else, and a fresh `destroy` over an incomplete apply observes them
before it registers. No command edits a block state. An observation that fails
or reports an effect outside this set is recorded as `unknown`. A read its
target did not answer, such as a command that failed or printed nothing, is
never the empty value an absent target reads as: the adapter fails the
observation or publishes evidence that says the read went unanswered, and
evidence that claims a postcondition from an unanswered read is refused, so no
absence or completion proof rests on a failed read.

A block is observed for the verb its operation froze, so each row below proves
that verb's effect. A destroy block's completion is its removal's own
postcondition, as its capability states it, so a target that still shows what
the removal takes back, and is this context's own, is positive no effect or a
positive partial realization, as its capability states which. What a removal
keeps by design proves nothing against it. A read that succeeds yet cannot
tell the removal's postcondition from a target it could not read proves
neither completion nor no effect: its capability reports it `inconclusive`, a
state distinct from `no-effect` (Q65, D183). It admits one retry only when the
capability declares its removal replay-safe (the removal's `ReplaySafe`), the
block's owning apply durably recorded an attempt of it, so its ownership comes
from durable records, and no earlier resolution of the block in this
operation was inconclusive; that retry reads the target again before any
effect, completing over a postcondition the read proves, removing over a
target the read shows, and otherwise performing no effect: when the read is
again inconclusive it records the attempt `unknown` with
`destroy.postcondition-unknown`, and when the read fails, `unknown` with that
failure (`rereadBeforeRemoval`,
`TestAnInconclusiveReplaySafeRemovalIsRetriedOnceAfterARead`). Only a
removal that can answer `inconclusive`, idempotent over an absent target and
reading it again before it acts, declares it
(`TestReplaySafeIsSetOnlyWhereARemovalCanBeInconclusive`). Any other
inconclusive observation stays `unknown`, as a failed, forbidden,
disconnected or malformed observation always does, which never reads as
`no-effect` and never admits a retry or a replacement operation.

| Observation proves | Effect state | Block |
| --- | --- | --- |
| Positive completion | `completed` | `done` |
| Positive no effect | `no-effect` | `failed` |
| Positive partial realization this context owns | `partial` | `failed` |
| Inconclusive removal observation that admits its one retry: a replay-safe removal, an owning apply that recorded an attempt, and no earlier inconclusive resolution in this operation | `inconclusive` | `failed` |
| Failed, forbidden, empty, malformed, contradictory, or foreign observation, or an inconclusive one that admits no retry | `unknown` | `unknown` |

The operation then takes the state its blocks give it under
[precedence](#operation-state-precedence), and a block resolved `failed` is
retried by a new attempt, which converges it. The continuation that resolved it
makes that attempt itself once every unproved effect is resolved, under the
rules of any retry; a
fresh `destroy`'s resolutions retry nothing of the apply they read. The
diagnostic of a block a
resolution leaves `unknown`, and the `unresolved` remedy `status` names for a
block no resolution observed, end with the exact command that observes it
again: the operation's continuation, or the fresh `destroy` that resolves an
apply's blocks, with `--context` and every `--authorize` token its plan
consumes.

A fresh `destroy` resolves each unproved block of the incomplete apply it
supersedes first with that block's apply observation, the capability's
read-only `Observe` (D123). One that proves the operation completed records
the block `done` and captures the material it produced into
[custody](#produced-material-custody) exactly as a completed apply's
finalization does, such as an agent installation's administrator kubeconfig,
before any inverse runs. Any other block it resolves with the removal's own
check, through the removal block that takes it back and keeps its identity,
implementation, content digest and frozen request, rather than with the
apply's exactness check (D119). That resolution proves that the object is this
context's own and can be taken back, or that it is absent, and never that the
apply's frozen request is realized, so a target that drifted from that request
yet reads as this context's own is removed rather than refused. It is recorded
against the apply's block by the answer and the basis the step froze, every
row `failed` for the removal to take back, and never proves the block `done`,
so it captures nothing (`removalResolution`). A positive absence of effect
needs a check that reads its target and a step that takes back everything it
froze. A target neither observation resolves stays `unknown`, and the removal
refuses, registering nothing. A continuation of the apply still resolves by
the apply's check alone. A step that retires offline with its cluster's hosts,
such as an add-on instance or the cluster networking, is no exception: its
apply observation runs first as well, and one that cannot read the cluster
falls to the removal's check
(`TestAFreshDestroyReadsAnOfflineRetirementsApplyObservationFirst`,
`TestNoResolutionReadsRetiresOffline`).

| Removal's check proves, after an apply observation that did not prove completion | Frozen basis | Apply effect state | Block |
| --- | --- | --- | --- |
| `completed`: the target is absent | its check reads, and the step takes back every effect it froze | `no-effect` | `failed` |
| `completed` | its check reads nothing (`unread`), or it retains, leaves with or is taken back by another step | `unknown` | `failed` |
| `no-effect`: the target shows everything the removal takes back, as this context's own | any | `partial` | `failed` |
| `partial`: part of it remains, as this context's own | any | `partial` | `failed` |
| `unknown` | any | `unknown` | `unknown` |
| `inconclusive`, or any other result | any | `unknown` | `unknown` |
| `declared`: the check is not asked | settled by declaration | `unknown` | `failed` |

A removal step settled by declaration
([removal dispositions](#removal-dispositions)) has no check to read. A
`destroy`'s own unknown attempt of it resolves `completed` and `done` with no
read, since it performs nothing. Where a fresh `destroy` resolves an apply's
block that such a step takes back, the apply observation still runs first
(D123); one that does not prove completion asks no check and records the
`declared` row with the outcome `failed`, read back as a `failed` block, and
the removal goes on. A step whose check reads nothing (`unread`) is still
asked, since its check runs no adapter and still refuses what it cannot
reach, and its `completed` claims no absence
(`TestAnInterruptedApplyThenFreshDestroyRecordsUnreadSteps`). Every
`unknown`-`failed` row carries outcome `failed`
(`TestAnInterruptedDeclaredRemovalResolvesWithoutARead`,
`TestAFreshDestroyOverAnInterruptedApplyOfADeclaredStepRecordsUnknownFailed`).
The row is a retry boundary ([declared retry boundary](#declared-retry-boundary)).

A resolution records an outcome beside that effect. A completed effect records
the outcome its capability proves the effect had, `changed` or `unchanged`, as
an observation that repeats its apply's own proof does, and `changed` when the
capability proves neither, because the attempt it completed may have changed
its target. Positive no effect and a positive partial realization record
`failed`, and an unproved observation `unknown`: an outcome the capability
states counts only beside a completion.

#### Declared retry boundary

A fresh `destroy` that stops after its resolutions and before it registers,
such as one refused at quiescence, leaves the apply operation current behind
its `declared` rows. Only a removal's reading of an apply writes that row, so
the boundary binds apply operations alone: a `destroy` retries its own
`failed` blocks unobserved, and never reads one it abandons.

A `failed` block of an apply operation waits on an observation while the last
resolution of its last attempt is the `declared` row, an observation that
never completed, one that recorded another state than the block holds, or one
that cannot be read. An apply that admits the block observes it with the
apply's own check before any attempt, at most once per invocation; a block a
cut left `unknown` behind the row first rolls forward to `failed`. An apply
whose selection leaves the block out only rolls it forward, and the
observation waits for the next apply that admits it. The apply retries only a
block that observation leaves `failed` and no longer waiting
(`TestAnApplyObservesADeclaredBlockBeforeItsRetryInTheSameOperation`,
`TestADeclaredRetryWaitsForAnObservationThatCompletes`).

The engine starts every attempt in one place, which reads those records again
first (`TestEveryAttemptStartsBehindTheRetryBoundary`,
`TestNoAttemptStartsWhileItsBlockWaitsOnAnObservation`). So a block still
waiting starts no attempt in that invocation, whichever earlier call failed,
and the apply stops with the failure of the roll-forward or observing step
that left it waiting, named as any [block's cause](#block-transitions) is,
with `engine.escaped` for one that carries no diagnostic, else
`engine.outcome-unknown`. A restoring apply plans the block in a new operation
and hands its attempt no evidence
(`TestARestoreRetriesADeclaredBlockInANewOperationWithNoEvidence`). No other
`failed` block is observed before its retry.

## Step life

One pure fold, `reconciliation.Fold`, answers what a context's operations own.
It reads operation records oldest first, the apply lineage by `predecessor`,
with before each restoring apply the staged destroy it `restores` as its
frozen taken-back set, each step `done` and `absent` even where its removal
retained residue, which no removal acts on, then a removal over it, each removal with the effect each block's settling
record names (its last resolution, else its last attempt; an apply's effect
moves no row), and answers for each step:

- its holder, the member whose record holds its latest request and state;
- its creating apply, the apply whose record created its effect after the last
  take-back, with the block that apply froze, which carries the effect's
  identity and its attempt records;
- its life, which each record moves by the first row of the table below that
  matches it. A step no record names is `absent`.

The fold's rules:

- A step is taken back when a removal holds it `done` and `absent`. A taken
  back step routes to no apply: it has no owner, prerequisite or evidence.
- An apply's record of a step another member holds is admitted only over a
  take-back, a [restoring apply](#restoring-apply)'s included: its staged
  destroy took back every step the lineage never started. Any other repeat is
  damaged records: the first holder keeps the step and the merged plan
  refuses.
- A prerequisite is held, and not taken back, by an earlier member.
- A removal holds `done` what it took back before its own plan: a staged
  destroy's frozen taken-back set, or else what the apply it removes covered,
  that its plan no longer names. A take-back leaves a
  removal's `retained`, `leaving` or `abandoned` step in that life.
- A `leaving` step turns `absent` once every step it leaves with, every
  step a `leaves-with` effect of it names, and every step it is taken back
  by, is taken back,
  settled before a removal of the whole lineage releases every step it
  neither holds nor took back.
- What a removal covers is every step of a completed apply, any other apply's
  started steps, and a removal's steps other than `done` ones.
- The merged plan holds every step not taken back, as its creating apply froze
  it, each prerequisite folded into a dependency. What a context owns, and a
  removal of its lineage takes back, is the merged plan of what it covers.

| Record | Block | Condition | Life after |
| --- | --- | --- | --- |
| `apply` or `destroy` | `pending` | any | the life before |
| `apply` | `running` | any | `realizing` |
| `apply` | `done` | any | `realized` |
| `apply` | `failed` or `unknown` | any | `unproved` |
| `destroy` | `running` | any | `removing` |
| `destroy` | `failed` | effect `partial` | `partial` |
| `destroy` | `failed` | effect `inconclusive` | `inconclusive` |
| `destroy` | `failed` | effect `no-effect` | `no-effect` |
| `destroy` | `failed` or `unknown` | any | `unproved` |
| `destroy` | `done` | effect `no-effect` | `abandoned` |
| `destroy` | `done` | its inverse retains an effect | `retained` |
| `destroy` | `done` | its inverse or an effect leaves with a step, or it is taken back by a step | `leaving` |
| `destroy` | `done` | any | `absent` |

`TestStepLifeMatchesSpec` drives the code with every row and folds every
sequence of up to four records of one step against this table and these rules.
Only an [abandoned removal](#abandoned-removal) records a step `done` with the
effect `no-effect`, so that row is the abandonment.

The fold also projects one owned inventory grouped by kind and object in
canonical order. Each object takes its least settled step's recorded state
and life. An unknown or running step outranks settled evidence. A taken-back
step beside a kept, started step leaves the object's overall ownership
unproved. Status and diff read the inventory, preserving the nearest
started removal's outcome while its replacement has not started the object.
A completed removal with an unfinished block record reads as unknown.

Every reader of what a lineage holds asks the fold: store admission and the
attempt reserve, block routing and the evidence, prerequisites, contracts and
controller stages it reaches, a lineage's merged plan and states, additive and
preparation admission, completeness checks, the steps a removal resolves, what
a removal covers, its survivors, which its plan inverting the merged plan
names, and the ownership report. `TestOwnershipIsFoldedOnlyByTheFold`
forbids any other read of a member's plan and any fold of bare plans. Three
read one record by design: a member's own plan for its attempts and operation
state, the bindings each member records, which the holds name, and the bindings a removal keeps and releases, which belong to
their records until the whole lineage is removed.

A removal's fold also holds the removals it replaces by `replaces`, oldest
first: a staged destroy takes back its frozen taken-back set and keeps every
other step held by its apply, so evidence, the machine power realization,
`status` and a replacement's covered set read a kept step as its holder's.

## Produced material and block transitions

This section owns the custody of material a block produces and the transitions
of a block and of its operation; [the state machine](#state-machine) owns the
durable states and the outcome tables.

### Produced material custody

Material a block's proved effect leaves, such as an installation's
administrator kubeconfig or a Ceph cluster's dashboard credential (the entry
`ceph-cluster-<name>`, `dashboard`, recaptured without rotation; explicit
[password updates](cli/cluster-admin-credentials.md#administrator-credential-updates)
are a separate bounded operation), enters the
context's [custody](secrets.md#produced-material) before its apply block is
recorded
`done`, whether an attempt or a resolution proves it, including a fresh
`destroy`'s resolution of an incomplete apply's block by its apply observation
([resolution outcomes](#resolution-outcomes)); one resolved by the removal's
own check proves no completion and captures nothing. The engine publishes
one block's outputs in one publication, inside the operation's transaction
through the secret area the Workspace lends it, and a capability offers them
only from a proved completion, except the copy a capability's read-only
observation hands over before a removal, which is published unproved (D124,
below). A publication that fails records the attempt
or the resolution `unknown`, never `failed`, because the effect it follows was
proved: it never leaves a block `done` whose material custody does not hold,
and the next invocation of either verb, including a `destroy` before it
registers, observes the block again by its apply observation and captures what
that proves before any effect or inverse follows. A `failed` block would be
retried by an `apply` but never observed by a `destroy`, whose inverses could
then delete the only copy.
A removal's attempt, and its resolution of its own block, capture nothing
proved. A completed removal withdraws exactly the entries it froze
([custody follows its effect](#custody-follows-its-effect)) in the transaction
that records or finalizes its completion, before it releases its reservations,
and a removal that stops part way keeps them, so a partly removed context never
first loses the access it holds. A destroy that resolved an installation by its
removal check, its completion unproved, captures nothing then, yet the
installer's own copy of the access is never deleted while custody holds none
for that cluster (D124). Before an inverse that deletes the copy a block's work
area keeps, such as the media block's inverse that deletes the installer's
work area, runs, the engine asks custody for the entry a proved capture of that
copy fills, keyed by the installation block and `kubeconfig`. When custody
holds none, proved or unproved, the capability's read-only observation hands
the copy over under the same output bounds, the engine publishes it in one
publication under that entry marked unproved, its completion never proved, and
only then does the inverse run. A kept copy that is present but is not a regular
file, a link included, or exceeds the output bound refuses
`destroy.keep-unreadable` naming its path, so the removal records `failed`
before its inverse and keeps the work area; an absent or empty copy holds
no access and hands over nothing. A crash between the publication and the
inverse leaves the copy in custody and the work area both, and the next
removal finds custody holding it and keeps nothing more; a crash before the
publication leaves it in the work area alone. An observation or publication
that fails records the removal attempt `failed` before its inverse ran, so the
copy is never in neither place. This holds whatever the nodes' power state, so
a destroy that waited on its `Power off before running` Machines loses nothing. An unproved
copy never replaces an entry custody holds, a proved capture of the same entry
clears the mark, and the entry is withdrawn as every entry is. No record, log,
evidence or adapter output carries
the material.

A block may name, as a *produced input*, an output another block of its plan,
or for an additive apply of its lineage, produces, by that block's kind and object and the output's name. Each
consumer names its closed set of admitted producers
([add-ons](add-ons.md#owned-secrets)). Planning resolves it to the producing block, depends on
that block, and freezes the reference, never the bytes. Each apply attempt and
observation of the consumer receives the custody entry as an operation-scoped
material file under the bounds, clearing and logging rules of a declared
Secret's, read from custody at that attempt; an entry marked unproved is lent
only to a removal that takes back its producer, and a missing one refuses with `apply.produced-input-missing` naming the
producer. A removal, its quiescence probe and its resolutions find a producer
among the blocks it takes back and, if staged, those the context keeps outside
its frozen taken-back set, over any lineage, and lend the entry while custody
holds it, which is until the removal completes. A consumer reaches the cluster only at the server the entry
names, verifies it against the entry's authority, and reads a foreign or
silent answer as `unknown`.

#### Recapture identity

Because a consumer reads the entry again at each
attempt, a producer's recapture keeps the identity of the effect it proved,
such as a cluster's authority or a principal, as the dashboard credential's
recapture without rotation does, and a recapture that presents another
identity refuses `engine.recapture-mismatch` rather than replacing the entry. An
installation's `kubeconfig` presents its cluster's server, the digest of its
decoded authority and its client certificate's subject as principal
(`TestARecaptureOfAnotherIdentityRefusesBetweenAttempts`,
`TestAKubeconfigsIdentityIsItsServerAuthorityAndPrincipal`). A Ceph output
(`client`, `object-user`, and the `dashboard` of a `ceph-cluster-<name>`
block) presents as authority its cluster's fsid, which its evidence holds to
the frozen request's, and the creation time of the cluster's monitor map, which
its evidence reports in one UTC form, and as principal the one
its frozen request names, which its validation holds every capture to; custody
records that identity with the entry, so a recapture of another cluster's
material under the same principal refuses, and the detection of a cluster
bootstrapped again under the same fsid relies on that creation time
(`TestEveryCephOutputPresentsItsClusterFSIDAndPrincipal`,
`TestARecordedRecaptureIdentityRefusesAnotherBetweenAttempts`). A Ceph
consumer's `external-details` present its cluster's fsid, the consumer's name
and, as principals, its sorted CephX entities and RGW user, each from its
proved evidence, and custody refuses details presenting another identity
(`TestCustodyRefusesCephConsumerDetailsOfAnotherIdentity`). Because the
consumer's evaluation reads unknown, and offers no details, over evidence
naming another fsid than the one its owner and cluster derive or another
principal set than its frozen request, that identity never differs between
its captures: it records which cluster the details are for, and detects no
cluster bootstrapped again under the same derived fsid. Every
output a capability's contract declares names an identity mode, `material`
(derived from the bytes, as a kubeconfig's) or `evidence` (derived from the
proved evidence, as a Ceph output's), and every proved capture presents a
non-empty identity: one that presents none, or names an output its contract
does not declare, refuses `engine.produced-name-invalid` before publication
and records the attempt `unknown`. A `console-password` presents its
installation's kubeconfig identity, so a recapture of another cluster's
password refuses. An entry custody marks unproved holds no identity and is
replaced by a proved capture whatever it presents.
Custody is the context's: a block of an additive apply borrows the entry a block
of its lineage captured, and never captures, copies or replaces it.

#### Custody follows its effect

Each output a block's [`Facts`](#capability-contract) names carries the location of the
effect it opens: an installation's `kubeconfig` and `console-password` its
cluster, a Ceph output its service. A producer's removal freezes, for each
output, a located effect `custody <block>/<output>` among its
[removal dispositions](#removal-dispositions). When the effect the output opens
leaves with this step or the steps it names, because the producer's own
effects at that location are removed or leave with them, or because the
cluster's Machines are deleted, the withdrawal is silent (class `credential`).
Otherwise, as for a released bare-metal cluster that stays bootable, it is a
loss of data (class `data`, disposition `removed`): the step gains the impact
`withdraw-access <block>/<output>` naming the complete export command its
contract's reveal builds, with `--context`, the cluster's `--name` and, for a
CephClient or CephObjectUser, `--client` or `--object-user` naming the object
(`TestEveryRevealIsACompleteCommandTheCatalogAdmits`), consumes
`data-loss`, and every invocation of the destroy warns
`plan.access-outlives-destroy` naming that command; the confirmation names
each withdrawal and each export command. It is never refused, except that a
held pending administrator candidate (`<login>-update`), which no command
reveals, refuses the destroy `engine.credential-update-pending` before
registration until its update is finished
(`TestAWithdrawalOfAPendingCredentialNoCommandExportsRefuses`); a keyring whose
listing cannot be read counts a frozen pending candidate held, and a pending
candidate the plan's `withdraws` names refuses the same way
(`TestAPendingCredentialRefusesUnlistedOrOrphaned`). A step settled by declaration still freezes its custody effects
and `withdraw-access` impacts, which are the engine's own withdrawal and no
effect of the step. Only the engine writes them: no capability claims an
object named `custody ...`, a frozen custody effect names an entry of its own
step, as a `credential` removed or leaving with steps or as `data` removed,
and the step's `withdraw-access` impacts name exactly its removed `data`
entries (`TestACustodyEffectAndItsWithdrawalBindToTheirOwnStep`).

A fresh whole destroy also freezes in the plan's `withdraws` every entry
custody holds that no step of it produces, such as one an earlier removal of
its producer left, and every entry a step of it keeps before its removal runs
whose producer it does not hold, and consumes `data-loss` and warns for it
(`TestAKeptEntryOfAProducerOutsideTheRemovalIsFrozen`). Freezing reads
custody metadata only, never material; a continuation never reads it again.
A keyring whose custody listing reports its material corrupt or undecryptable
freezes none and does not hold the teardown back: the preview and result warn
`plan.access-outlives-destroy`, naming the store's code, the keyring's path and
never its content, that the completion refuses until the keyring reads again,
and the completion, which lists custody again before withdrawing, then refuses
with the store's own `secret.store.corrupt` or `secret.store.crypto`
(`TestAnUnreadableKeyringWarnsAndTheCompletionRefuses`).
Completion withdraws the frozen entries of the steps it took back and the
plan's `withdraws`; a staged destroy withdraws its taken-back steps' alone,
and those of a step a destroy it replaced took back only as that destroy froze
them, refusing `engine.records-damaged` for any other
(`TestAReplacedStagedDestroyWithdrawsOnlyTheCarriedStepsFrozenCustody`).
A whole destroy that finds custody holding an entry outside its frozen set
refuses `engine.records-damaged` before withdrawing any, and after withdrawing
asserts custody empty.

#### Lent access

A capability whose runs must not hold a produced entry itself borrows it for
a *lend*: a run of operation `lend` that is handed the entry alone, mints from
it a narrower access for one later run of the same execution, and leaves that
access as its one output, which is lent to that run and cleared when it
returns, never published into custody. A lend creates only the one per-lend
object its access is bound to, and the `revoke` of the same request deletes
that object alone, by its UID, once the run returns. So a read-only or
unrecorded execution may run a lend and take its output, and run that
revoke, as the [read-only rule](#attempts-and-unknown-outcomes) admits. A lend deletes the expired leftovers of
earlier lends only inside a recorded attempt that may change its host, never
a read-only execution, a resolution included, or an unrecorded one
([lent access revocation](substrates.md#lent-kubevirt-access-revocation)). A
quiescence probe borrows produced entries as the removal it gates does. The KubeVirt arm on a host this context
builds is the one such consumer
([KubeVirt machine realization](substrates.md#kubevirt-machine-realization)),
and a [machine power command](cli.md#machine-power-operations), which
registers no operation, lends for its own run the same way from the proved
entry custody holds.

### Block transitions

| Block state | Step | Leads to |
| --- | --- | --- |
| `pending` | `attempt` | `running`, then `failed`, `unknown` or `done` |
| `failed` | `retry` | `running`, then `failed`, `unknown` or `done` |
| `running` | `observe` | `failed`, `unknown` or `done` |
| `unknown` | `observe` | `failed`, `unknown` or `done` |
| `done` | `none` | `done` |
| `running` | `renew` | `pending` |
| `done` | `renew` | `pending` |

A `renew` step is a [proof-window renewal](#proof-windows): it moves the
dependent whose attempt found its proofs expired and unused, and each proof it
renews, back to `pending`, and nothing else takes it.

An `attempt` starts once every dependency is `done` and the block's stage is
selected; a `retry` is a new attempt of a failed block the selection admits,
started under the same rules, so independent failed blocks are retried
together (D144). The one place the engine starts an attempt, behind the
[declared retry boundary](#declared-retry-boundary), reads the records of the
block and of its frozen dependencies and refuses `engine.dependency-unsettled`
unless the block is `pending` or `failed`, every frozen dependency is `done`
and no source of it was deferred; the scheduler admits by the same predicate
(`TestAStartWithAnUnsettledDependencyIsRefused`,
`TestReadyAndTheSchedulerAgreeWithAdmitStart`). Either records `running` before its first side effect and
then its [attempt outcome](#attempt-outcomes). An `observe` step is a
resolution and records its [resolution outcome](#resolution-outcomes);
unproved blocks are observed before any other step starts. A resolution is not
an attempt: an invocation observes a block at most once and never observes one
its own attempt left unproved, and a block its resolution leaves `failed` is
retried by the same invocation as any failed block is, so its dependents can
start there too (D146). Its progress row then stays running into that retry,
and is settled `failed` if the invocation stops before the retry starts.

An attempt that cannot start, because this executable lacks its implementation,
its start guard refuses it (`engine.dependency-unsettled`, which keeps its own
diagnostic) or the store refuses to allocate its number and record `running`, performs no
effect and records no outcome. The log-fault flag is unchanged. The invocation
re-reads the block's record and holds what it reads: the state it had,
`pending` or the `failed` it was retrying, or `running` when the start's final
publication landed and then reported a failure, which the next invocation
observes as it does any `running` block. The invocation that meets it admits
nothing further, never admits that block again, and waits for what is already
running. Its operation then takes the state its block records give it under
[precedence](#operation-state-precedence), and the stop is never a pause. The
result names that failure as its block's cause, and never in the failure's
own words. A failure that carries a diagnostic of its own keeps it. One whose
errno, raised by a write to the record or log stores, says the host refused is
the [engine stop](cli/stops.md#execution-and-removal) of that fault: a filesystem with
no room (`ENOSPC`, `EDQUOT`, `EFBIG`), a read-only one, a denied access or a
device error. Otherwise it is `engine.start-unrecorded` naming the block when
an attempt recorded no start, and `engine.escaped` for any other failure
without a diagnostic, a capability's own errno and the failure of a
roll-forward or observing step included
(`TestACapabilityFullDiskIsNotBlamedOnTheRecordStores`).

A block that an invocation finds `running` lost its executor mid-attempt.
Nothing recorded its outcome, so it is unproved exactly as an `unknown` block
is: the next continuation or removal observes it under the exclusive context lease, and
it becomes `unknown` only when that observation proves nothing. A completion
writes its attempt or resolution record before its block record, so one cut
between the two leaves that record observed beside a block record still
`running`, or, for a resolution, reading another state than the one it gives.
That record already proves the outcome, so the next continuation or removal
rolls the block forward to the state the [attempt](#attempt-outcomes) or
[resolution](#resolution-outcomes) table gives it, with no live observation,
and goes on from there; one that proves nothing, `unknown`, is observed as any
unproved block is. A resolution
that cannot start observes nothing, so the block stays `running` and its
operation keeps its state; an execution stopped with a block still `running` is
never a pause.

### Operation state precedence

Every write of an operation's state records the first row its durable block
records satisfy, read back from those records rather than from what the
invocation holds: after a start, a completion or a resolution whose
publication reports a failure, the invocation re-reads that block's record. A
reader derives the state the same way: it keeps a stored `done`, since a
completed operation stays done whatever a later resolution proves of its
blocks, and a stored `done` beside a block that is not `done` refuses as
[continuation and removal](#continuation-and-removal) says; it keeps the stored
state of one whose blocks are all `done`, whose finalization is due; and it
reads any other operation by this table over its block records, taking only
the pause from the stored state. Status, diff, lineage, a Secret hold and the
`engine.binding-lost` message show that derived state, while the decision, and
every remedy that offers or withholds a take-back, read it with each `running`
block ranked as `unknown`, as below. A crash after a step recorded its outcome
therefore never leaves an operation reading otherwise than its blocks: a
removal holding only `failed` steps reads `failed`, and is replaced. For the
decision a `running` block that no live invocation holds is unproved as an
`unknown` one is, so its operation is resolved first: a removal holding a
`failed` and a `running` step is continued, resolving that step, exactly as
one holding a `failed` and an `unknown` step is, and is not replaced.
Status reads the same records while an invocation runs, and cannot tell a
`running` step that invocation holds from one nothing holds: during a live
invocation it shows the state and next action those records give, so a
step that failed beside siblings still in flight reads `failed` with the
next action `resolve` until that invocation records its outcome.

| Operation state | Holds when |
| --- | --- |
| `unknown` | any block is `unknown` |
| `failed` | any block is `failed` |
| `done` | every block is `done` |
| `paused` | its execution paused: it stopped uncancelled with work left, no block `running`, no log fault and every start recorded |
| `running` | otherwise |

## Claim catalog

`reconciliation.ClaimCatalog` owns every class of key a block may hold while
it runs or a context may reserve on a host; this table is held to it, and each
class's constructor to its row, by `TestTheClaimCatalogTableMatchesTheCode`.
A class names the resource its key stands for and the families that write it.
No class serializes installs as such: a claim stands for a resource, never a
throughput policy. Held by: `TestNoInstallClassExists`.

| Class | Constructor | Resource | Scope | Writers | Throttle capacity | Removal | Lifetime |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `bmc` | `infrastructureservices.ControllerReservationKey` | one physical System behind its BMC | bmc | `os-disk-discovery` | none | kept | block and context reservation |
| `bmc-media` | `infrastructureservices.ControllerMediaReservationKey` | the virtual media and shared security settings of one BMC origin | bmc | `cluster-install`, `os-disk-discovery`, `os-install`, `physical-erase` | none | kept | block and context reservation |
| `bridge-use` | `infrastructureservices.BridgeUseReservationKey` | one existing host bridge a libvirt provider host proves present and its Machines attach to | host | `substrate-host`, `substrate-machine` | none | kept | context reservation |
| `ceph-mgr` | `ceph.ManagerRestartKey` | the manager modules of one Ceph cluster, which a change restarts | cluster | `storage-consumer`, `storage-core`, `storage-replication`, `storage-signon`, `storage-smb` | none | kept | block |
| `ceph-orchestrator` | `ceph.OrchestratorKey` | the orchestrator of one Ceph cluster | cluster | `storage-consumer`, `storage-core`, `storage-replication` | 8 | kept | block |
| `ceph-rgw` | `ceph.ObjectRootKey` | the object gateway root of one Ceph cluster | cluster | `storage-core` | none | kept | block |
| `host-config` | `reconciliation.HostConfigKey` | the host-wide configuration of one Machine: packages, daemons, firewall, time and reboots | host | `os-host-firewall`, `os-provided-hostname`, `os-provided-time`, `os-provided-update`, `os-selinux`, `substrate-host` | none | kept | block |
| `path` | `infrastructureservices.PathReservationKey` | one published directory on the host that serves it | host | `mirror-fill`, `os-package-tree` | none | kept | block and context reservation |
| `registry-push` | `reconciliation.RegistryPushKey` | the content pushed into one Registry | registry | `mirror-fill` | none | kept | block |
| `ssh-ingress` | `infrastructureservices.SSHIngressReservationKey` | the SSH source filter of one host, which is host-global | host | `os-host-firewall` | none | kept | context reservation |

Two blocks of one plan that write one Machine's host configuration or one
Registry's content, each of a family the class lists as a writer, share the
class's key, over the whole planning corpus: held by
`TestEveryClaimWriterHoldsItsClassKeyOverTheCorpus`, which also fails a
planted second Registry writer without `registry-push`. A `block` key orders
the blocks of one plan only and is no host reservation, so two contexts
whose providers share one host both plan and register
(`TestTwoContextsOnOneLibvirtHostBothPlan`).

Not yet met: serialize `host-config` blocks of different contexts on the
same host; tracked as [B2463](milestones/backlog.md#b2463).

## Plan and execution

[Secrets](secrets.md#immutable-binding-and-contexts) owns confidential immutable
binding; this contract is its lifecycle consumer, through the
[lifecycle ports](architecture.md#lifecycle-ports).

Planning is pure and read-only. It performs no downloads, remote mutations,
cache or registry writes, cleanup, lock takeover, or secret materialization.
A fresh mutation validates the complete graph (a targeted apply the closure
its [pending Machines](#selecting-apply-targets) do not hold), freezes input and non-secret
external content, binds each consumed secret to confidential immutable material
or an immutable external version, and durably publishes the immutable plan and
pending registry before its first platform side effect.

Every apply or destroy decision, and every plan preview, yields one in-memory
operation plan: the frozen block DAG with the bound selection, the decided
mode, the durable basis the executor re-proves, the capability bindings and the
[removal phases](#quiescence-before-removal). The executor acts only on that plan and the ports, after
re-proving its basis, and never plans again. A removal freezes each block's
`leavesWith` answer, its removal phase and the order edges that phase implies;
each later invocation recomputes the phases from the frozen plan only to prove
them equal, and computes the same phases with and without `--keep-going`.

Each invocation carries one command: what its operator asked beyond the
context and selection. The command line fixes `--keep-going`,
`--parallelism`, a destroy's floor and its clusters, and its relaxations and
acknowledged unregistrations once, before anything is decided; an explicit
preparation fixes its scope in the command the same way when it starts. A
decision reads the current operation's records once under the shared lock,
and nothing changes that command or those facts on the way.

A plan is a dependency DAG of stable blocks. Each block has an ID, description,
stage, dependencies, the host resources it will not share, an optional
throttle name, impacts, and execution kind. Operations are `running`, `paused`, `failed`, `unknown`, or
`done`; blocks are `pending`, `running`, `failed`, `unknown`, or `done`; the
effect an attempt or resolution records is `no-effect`, `partial`,
`completed`, or `unknown`.

A plan is written wave by wave. A block's *wave* is one past the deepest block
it waits for, and a block that waits for nothing is in the first wave. Blocks
are frozen in wave order and, within one wave, in identity order, so the
numbered plan gives each step a stable place for presentation and evidence. A
wave is never a barrier: a block starts once its own dependencies are done. Equal definitions in any input order
produce an identical plan and digest.

Composed end to end over the real runner, the three-node example starts its
services and Machines only after the controller prerequisites, its Machines
after their host, its tree publication after its artifact server, and each
installation after the publication or its own Machine, whichever ends last;
runs its independent services, Machines and installations side by side;
starts no dependent of a failed block while its running siblings finish;
continues a cancelled apply to the same end; and destroys in the frozen
removal order. Held by:
`TestComposedLifecycleHonoursFrozenDependenciesOverTheRealRunner`.

A plan past any of the
[operator-visible bounds](contexts.md#storage-locking-and-publication), which
own the numbers for blocks, groups, Machines, impacts, resources a block will
not share, identifiers and request bytes, refuses before registration, naming
the bound. The bounds keep a fresh apply's plan and its removal within the
bytes the store keeps free.

A definition may name host resources its block *will not share* while it runs.
Two blocks that name one resource never run at once, however independent the
graph says they are: the graph orders what one block needs from another, not
what two would write at once. The set is
bounded, unique, ordered and frozen with the plan. A removal keeps each key
its apply froze whose class's removal column says `kept`, because what must
not run together to create something is what must not run together to remove
it, and drops a `dropped` one, which guards only the creating write; it keeps
the throttle (`TestARemovalKeepsOnlyTheClassesItsRemovalColumnKeeps`). Each resource is a key
of a [claim class](#claim-catalog), made by that class's constructor; the plan
refuses before registration a key no class holds. Held by:
`TestNewPlanRefusesAKeyNoConstructorMade`.

A definition may also name one throttle, frozen with the plan and covered by
its digest: at most its class's throttle capacity of running blocks name one
throttle at once (`TestThrottleCapacityIsPerClass`). A throttle is a key of a
claim class with a throttle capacity; the plan refuses any other.

A block's description and impacts state what the planned verb does, never what
the opposite verb would do. A destroy block lists only the effects it
performs: a resource an apply creates, publishes or opens is one the destroy
removes or closes, and one a removal deliberately retains, such as shared host
software, appears in no impact; its description says that it retains.

A capability names what its blocks depend on in domain terms, not by block
identity: a definition may carry *requirements*, each the kind and name of an
API object whose realization must be done first, optionally narrowed to one
capability family, such as the substrate family that claims a Machine.
Reconciliation resolves every requirement to the blocks realizing that
object, or that family's, before it freezes the plan, and refuses before
registration when none does, so a capability never learns
another's block-identity grammar. A requirement is a row of the
[reference edges](#reference-edges) catalog, which domain pages link rather
than restate.

An apply attempt receives what each block it depends on durably proved in this
operation: that block's kind, object, implementation, verb and state, and the
evidence of the record that last settled it, handed over unread in frozen plan
order. That record is the block's last attempt, or, when a resolution observed
that attempt, the highest-numbered resolution allocated against it, because
only an unproved attempt is resolved and what the resolution observed is then
what the block proved. Its evidence is handed over once that record completed;
a block that never started, or whose settling record is still running, hands
over none rather than an earlier record's. It is read before the attempt
starts, so a record that cannot be read leaves the block as it was. A
removal's attempts, every resolution and every quiescence probe receive none.

The authorization tokens a block *consumes* are derived from its effects by
[the data-loss criterion](#the-data-loss-criterion), frozen with the plan and
covered by its digest; the
[authorization rules](#confirmation-and-authorization) require exactly the
union a plan consumes.

### Stages and the pause boundary

Every block carries one stage, frozen with the plan and covered by its digest,
naming its block's kind of platform work:

| Stage | Purpose |
| --- | --- |
| `controller` | The [context prerequisites](controller.md#the-controller-stage) this Environment's graph selects on its controller host. |
| `infrastructure-services` | Managed shared services: proxying, name resolution, time, artifact serving, registries and load balancing, and the host preparation they depend on. |
| `substrates` | [Provider host realization](substrates.md#provider-host-realization) for a declared `InfraProvider`: its virtualization runtime, managed networks and virtual-media pool. |
| `machines` | [Machine realization](substrates.md#machine-realization) with its management controller, the [claim and proof](substrates.md#physical-machine-realization) of a physical machine, [shared package-tree publication](managed-os.md#shared-package-tree-publication), and [managed operating-system installation](managed-os.md#installation). |
| `clusters` | Container and storage cluster installation. |
| `add-ons` | Add-on instances bound to a cluster, and the cluster configuration they enable. |

The capability declares each block's stage. The engine freezes its effective
stage at the latest of its declared stage and its prerequisites' effective
stages. A provider that needs an add-on runs in the add-ons stage. The preview
shows where a raised step came from. A saved plan keeps its frozen stages.

The `controller` stage is the one exception, owned by the engine.
A first apply may bind the context to this host when it registers any work.
That ownership proof runs even when the selected graph has no controller
prerequisites, or when an explicit selection excludes the controller stage.
The controller publishes `controller-packages` and `controller-clients` in one
block or two. `lifecycle.DependOnController` finds their providers by provision
and orders them by dependency. An upstream dependency must declare
`ControllerPrecursor`, such as an [artifact mirror](api/environment.md#artifact-mirror),
and must follow an earlier controller block if there is one. Otherwise the
plan refuses with [`plan.controller-order`](cli/stops.md#plans-preparations-and-authorizations).
Other blocks wait for packages by default. Blocks declaring client tools
also wait for clients. Each block's lookup checks its tool declarations
(`TestAnUndeclaredClientLookupRefusesBeforeAnyEffect`).
A context that selects no client or native closure beyond the host baseline
contributes no controller block, and a plan without one is ordered by its
capabilities alone.

A controller block's effects are shared host state, not this context's own, so
its closure outlives the context: its removal retains what it installed, and
a destroy proves, never deletes, the shared area it published into. Because it extends what
[controller setup](controller.md) prepared, the engine hands that block the
retained setup evidence, the shared publication area and its sealing, the
durable dependency record that precedes acquisition and the before-state
publication that precedes a host transaction. No other block receives them.
No block holds or hands over a native package lock: a launch holds only its
runtime's shared launch lock, which never blocks the host's package manager,
and `host-packages.lock` serializes only Bootwright's own transactions, each
of which the package manager still locks natively.

A stage selection is the set of stages an invocation may start; an omitted
selection admits every stage, and a selection that includes `controller` also
admits the blocks its controller blocks wait for.
A block is *ready* when it is `pending` and every dependency is `done`, and
*startable* when it is ready and admitted. Execution fills the bound from
startable blocks using [ready-work priority](#ready-work-priority),
re-evaluating as each settles. A block is admitted, its resolution included,
only while no running block holds a resource it will not share and fewer
running blocks name its throttle than its class's throttle capacity.

The executable defaults to sixteen running blocks (`lifecycle.MaxRunningBlocks`)
and takes each throttle's capacity from the [claim catalog](#claim-catalog).
`apply` and `destroy` accept [an invocation-only running-block override](cli/commands.md#command-and-flag-catalog).
Neither limit enters desired state or frozen plans. Each invocation, including
continuation, uses its supplied bound or this build's default. Dependencies,
resources a block will not share and throttles still constrain admission; increasing the
running-block bound changes no dependency, effect or evidence.

Production uses the invocation's running-block bound. Independent
services and machines are admitted together; a fast dependency chain advances
while unrelated work remains running. A hosted package tree is its own durable
block: installations require its completion and hold no resource they will not share
while they build images, boot or wait for guests. Replay and inverse dependency
ordering use that same ownership boundary.

The lifecycle opens a private invocation scope at its execution boundary and
closes it after every admitted adapter has joined. Runner copies share its
synchronized live-job registry. An adapter's held job is exempt from the
running-adapter refusal only while that exact job's original lock and holder
files belong to this live scope. Matching context, operation or attribution
bytes alone grants no exemption. Another invocation, an unattributed held job,
or a descendant holding a job after its owner released it still refuses.
Sweep and claim publication, and unregister and release, are synchronized;
adapter processes run concurrently outside that critical section.

Each adapter receives the runner's private scratch path as execution material,
outside its frozen request and digest. A role proves its own root-only child
before writing, and cleans only that child, including on a remote placement.
The remote temp an adapter names is one fixed base for the account it connects
as, outside every job directory and under no name a sweep counts, so a host a
run connects to keeps no directory that takes a job's name. Ansible creates it
as the connecting account before any privilege change, so root's base is
`/run/bootwright-remote-root`, and any other account's is `~/.ansible/tmp`,
Ansible's own default under that account's home, which only the account
writes; a shared directory such as `/tmp` never holds it, because a fixed name
there could be taken by another local user. A job-named directory an earlier
build left holds only that temp and is neither counted nor removed. A killed
run leaves its `ansible-tmp-*` child under the base until a reboot clears root's
base or the account removes its own; no sweep removes them.
Durable machine work and published artifacts remain beneath the disjoint paths
their capabilities freeze. Cancellation and cleanup never remove a sibling's
scratch or retained effects.

An operation is `paused` when execution stops because no block is startable,
nothing is still running, no block is failed or unknown, and pending blocks
remain. What holds those blocks back is not recorded, and is one of three
things: an apply's stage selection or `--until`; a removal phase gate, such as
a Machine still [in use](#quiescence-before-removal); or a source proof a
[keep-going](#keep-going-removal) destroy deferred. A pause is a resumable
stop, not an interruption: it needs no resolution, it allocates no new
identity, and the next invocation of the same verb continues the same
operation, an `apply` under whatever selection it is given. A destroy that
pauses still ends with the stop that held its work, `destroy.in-use` or the
deferred proof's refusal, and its continuation admits the held blocks only once
that stop no longer holds: a deferred proof must read positive, or an
[abandoned removal](#abandoned-removal) ends the operation without it.
Cancellation is never a pause.

#### Stopping after an add-on instance

`apply --until <cluster>.<package>` adds one more gate to the selection: a
block is startable only when it is also the named add-on instance or a block
that instance depends on, directly or through other blocks. The name is the
object of exactly one block of the `add-ons` stage in the plan the apply works
on, fresh or frozen, whose object has the `<cluster>.<package>` form; another
`add-ons` block, such as a cluster's network block named by the cluster alone,
is no candidate; it is resolved per invocation and recorded only in its
receipt, so the operation holds no selection. When that instance and its prerequisites are
done the operation pauses as above, and a later `apply`, with or without
another `--until`, continues the same operation. `--until` composes with
`--stage`, and `--dry-run` previews the same selection.

Before any effect, an apply refuses. The two `apply.until-unknown` rows decide
before the selection is evaluated; each other row applies only when the selection admits no block, and
the first matching row decides:

| Fault | Code | Message | Remedy |
| --- | --- | --- | --- |
| The plan has no add-on instance | `apply.until-unknown` | `the plan has no add-on instance for --until to name` | `repeat bootwright apply --context <context> without --until` |
| No add-on instance carries the name | `apply.until-unknown` | `the plan has no add-on instance named by --until` | `name one of: <objects>` (at most eight, then `and <n> more`) |
| The selected stages admit none of the ready blocks the instance requires | `apply.stage-empty` | `the selected stages have nothing to start` | the apply with `--stage` widened by the first such block's stage, keeping `--until` and the plan's authorizations |
| A failed block the instance requires lies outside the selected stages | `apply.stage-excludes-retry` | `the block this operation must retry is outside the selected stages` | as the row above |
| The instance and every block it requires are done, or every block to retry lies outside the selected stages | `apply.stage-empty` | `the add-on instance --until names and the blocks it requires have nothing to start under this selection` | `repeat bootwright apply --context <context> [--stage <list>] [--authorize <tokens>] without --until` |

Destroy accepts no apply selection.

#### Retrying under a selection

If an explicit selection excludes controller and a controller effect is
unproved, apply refuses and names its recovery invocation. Other read-only
resolutions may share exclusive claims but obey group throttles. Nothing
starts, retries or is removed beside them. Failed blocks are then retried
under the rules a first attempt follows: each whose stage is selected starts
once the bound and the resources it will not share admit it, beside the other retries
and beside every startable block, and what depends on a failed block waits
for its retry to complete, as it would for a first attempt. An invocation
retries a block at most once, and once a block it worked fails, it starts no
further first attempt, although the failed blocks still waiting are retried.
A failed block outside the selection is never retried, and when no failed
block's stage is selected the operation refuses `apply.stage-excludes-retry` before any
effect, naming the stage of the first. That refusal is decided over the block
states once no block is unproved: before any work, or after this invocation's
resolutions, which end the apply with the same refusal, their outcomes recorded
and no other block started. After it, which first attempts start depends on
what has settled: once a worked block fails, none start. A selection that admits no startable block also refuses
`apply.stage-empty` before registration, naming a stage that would unblock work.

### Previewing a decision

The operator selects `apply --dry-run` or `destroy --dry-run`. Each uses the decision
path of its named verb; no preview chooses a verb, and a decision asked for
none is refused as a defect. A fresh
apply's decision refuses, over no operation, state no index
accounts for, and over a completed destroy one holding a block that is not
`done` ([lifecycle unit](#lifecycle-unit)); it then compiles the frozen input,
refuses what this executable cannot realize, plans, refusing a block whose
request holds a template delimiter or a key ansible-core reserves and then two
of its own blocks' conflicting
[socket claims](infrastructure-services.md#host-reservations),
refuses `apply.nothing-declared` for a plan with no block, and refuses a selection
that admits no startable block; a continuation's refuses records that
contradict what its operation started, and a continued apply's then refuses a
selection as the rules above do; and a removal's refuses, as
[continuation and removal](#continuation-and-removal) requires, a completed
apply holding a block that is not `done`, records that leave nothing to remove,
and a frozen request this executable cannot read. A failed removal is previewed
as the fresh removal `destroy` starts over what it has not yet proved gone,
a `done` step still [`leaving`](#step-life) by its inverse or an effect
included
(`TestRemainingSubsetReopensADoneStepAnEffectOfWhichLeavesWithAPendingOne`),
unless its blocks are all `done`, when its finalization is due.
Over unfinished apply, `apply --dry-run` previews its continuation and
`destroy --dry-run` previews the removal of its owned effects. Where a
[finalization](#lifecycle-unit) is due, the preview decides as the verb does
once that finalization is done, without performing it, and where the verb then
settles, the preview says the verb only completes that finalization. The
preview and its verb report a refusal of that decision with the same code,
message and remedy, and a preview that succeeds shows the plan the verb then
presents. The preview stops at the decision: it finalizes nothing, binds no
secret, claims neither the controller host nor a host reservation, takes no
exclusive root lock or lease and registers nothing, so a refusal from those steps, like the
authorization and confirmation gates, a continuation's re-proof of its input,
automation, execution closure and host, and a removal's resolution and
quiescence proof, stays the verb's.

The review digest, when present, binds the chosen input, operation records,
build, scope and execution controls. Pass it to the same verb with
`--expect-plan` to refuse if that basis changed. The verb rechecks the basis
before admission. A preview that only finalizes a recorded operation reports
its frozen plan digest and omits the review digest.

Held by `TestEveryPreviewDecidesAsItsVerbDoes`,
`TestAStagePreviewMarksWhatTheNextApplyAdmits`,
`TestAReviewedPlanBindsItsScopeAndRecordedStanding`,
`TestReviewedContinuationRechecksRecordedProgressBeforeAdmission`,
and `TestADestroyWithoutAFloorFinalizesAStagedDestroyAtItsFrozenFloor`.

### Presentation groups and implementation identity

A domain capability may define ordered presentation groups within its block for
one operation performed across one or more Machines. The capability owns each
group's stable ID, non-empty safe single-line description, non-empty Machine
target set, and outcome meaning. A group ID is unique within its block and uses
the same safe-segment grammar as a block ID. The plan freezes group definitions
and order before effects. An adapter returns results keyed by those IDs and
cannot invent, rename, or reorder a group; Ansible play and task names remain
private adapter detail.

Each Bootwright-controlled executable block names a logical domain capability,
not an Ansible role or vendor operation. Before the plan is published, Go
deterministically resolves exactly one matching implementation and freezes its
identity, version, content digest and request digest in the plan and operation
registry, and the operation record freezes the Python and Ansible
[execution closure](#dependency-safety-during-recovery) every implementation
runs in and names the automation and build it registered under. That digest
covers the canonical
secret-free request and only non-sensitive immutable secret-binding
identifiers or versions; it never hashes secret material. Secret bytes and any
sensitive binding metadata remain solely in the confidential snapshot or
external-version mechanism above. A missing, ambiguous, unsupported, or
drifted implementation refuses before the affected side effect; continuation
never re-resolves to a different implementation.

## Proof windows

A read-only block whose proof expires declares a *proof window*: the one
direct dependent that uses the proof, and how long the proof stays valid. The
capability names the dependent as a requirement does, by the API object and
family it realizes, and reconciliation resolves it to that one block before it
freezes the plan, which carries the window as `.blocks[].proofWindow`. The
lifetime is a frozen budget of the block's request. The plan refuses a window
on a removal, on a block that consumes an authorization or states an inverse,
a lifetime outside its bound, a dependent that does not depend on the block
directly, declares a window itself or holds no claim, and a proof that any
other block depends on (`TestAProofWindowMustNameADirectDependentHoldingTheSpan`,
`TestOnlyAReadOnlyBlockDeclaresAProofWindow`). A changed window is a changed
block, not an edge change.

Every block whose window names one dependent forms that dependent's *group*.
The group and its dependent hold the dependent's own claims (its
`.exclusive` keys) as one span. The scheduler starts the group only when each
of its proofs is ready by itself, every other dependency of the dependent is
done, the selection admits the dependent, and every spanned claim and each
proof's own claims are free; the span is taken when the group starts and
released when the dependent settles, or when a proof of the group does not
complete. While a span is held, no block outside its group and dependent takes
a spanned claim, so no other installation starts between a preflight's start
and its installation's settlement
(`TestNoOtherInstallStartsBetweenAPreflightAndItsInstallSettle`,
`TestTheSpanHoldsFromTheGroupsStartUntilItsDependentSettles`,
`TestGroupAdmissionWaitsForTheInstallsOtherDependencies`). The proofs of one
group start together when their own claims allow
(`TestThreePreflightsOfOneClusterStartTogetherThenTheInstallWithNoStall`). On a
continuation, a dependent whose group is done and whose dependencies are all
done takes the spanned claims before any other ready block
(`TestAContinuationGivesTheInstallTheSpannedClaimsFirst`), considering the
dependents in frozen plan order (`TestContinuationsReserveInFrozenOrder`), and
only once no block is unproved. A span never holds back the observation of an
unproved block, which neither takes nor waits for a span, so a later apply
always resolves a block a scoped apply left unknown
(`TestASpanNeverHoldsBackAnObservation`). Every span opens through group
admission, the retry of a failed proof included
(`TestARetriedProofOpensItsSpanOnlyThroughGroupAdmission`). The span is
scheduling state only: it is never recorded, and a continuation rebuilds it.

A dependent that finds the proofs of named objects expired and unused before
its first effect returns `lifecycle.ProofExpired`. When each object names one
done proof of its group, the engine *renews* every proof of the group, so
they never expire one after another (`TestAnExpiryRenewsTheWholeGroup`), in
one store transition (`operationstore.Store.RenewProofWindow`). The engine
reserves one renewal from the budget shared by workers in the public apply
or prepare command (`TestConcurrentProofRenewalsShareOneApplyBudget`). It
commits the renewal by completing the dependent's attempt with outcome
`failed`, effect `no-effect` and the proofs in `.renewed`. It then returns
each renewed proof and the dependent to `pending` (the `renew` rows of
[block transitions](#block-transitions)). After a cut following the commit,
the next invocation rolls the dependent's running record forward. The
renewal keeps the span, and the same invocation runs the group and the
dependent again; a proof it re-runs counts under its dependent's reviewed
effects (`TestExpiredUnusedProofsReturnToPendingInOneTransaction`). Only a
proof whose window names the dependent and whose dependent's last attempt
lists it in `.renewed` returns from done to pending without a new observation
(`TestOnlyARenewedProofSkipsItsObservationHold`). An apply preview states,
under each proof step, that it may run again up to
`operationstore.MaxProofRenewals` times, repeating the effects it lists, as
the step's `proofRenewal` `{before, times}`
(`TestAnApplyPreviewNamesEachProofsRenewals`,
`TestAnApplyPreviewStatesEachProofsRenewals`). Only an
attempt finding a proof expired and unused renews it: a proof the dependent
used stays done. An invocation renews at most `operationstore.MaxProofRenewals`
times; a further expiry ends the dependent's attempt `failed` with no effect
and `lifecycle.proof-window-exhausted`, whose remedy, another apply, starts a
fresh budget (`TestAThirdExpiryInOneInvocationStopsAndANewInvocationRenews`).
An expiry naming an object outside the group renews nothing and fails with the
dependent's own refusal (`TestAnExpiryOutsideTheGroupRenewsNothing`). The kill
harness's `proof-renewal` journey kills each write of the renewal.

## Shared host footprint

Every block that leaves software, units, settings, packages or files on a host
it does not delete names each of them among its removal's effects: removed, or
retained with its reason. A retained setting that held a value before
Bootwright set it on a host Bootwright did not install also has that prior
value recorded on the host, and the removal reports it. Each apply impact verb
that leaves something on a host names one row below, and the block's removal
declares that row's disposition over the real frozen plan of every planning
corpus input (`TestEveryApplyHostImpactHasADispositionInEveryCorpusPlan`); the
table is `reconciliation.HostFootprint`
(`TestTheSharedHostFootprintTableMatchesTheDeclaration`). A row owed to another
item names that item, and its block plans no impact for it.

| Implementation | Item | Apply verb | Class | Disposition | Reason | Record | Owed to |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `substrate-host-libvirt-v1` | virtualization packages | `install-package` | configuration | retained | `shared-host-software` | added set under host-packages.lock | - |
| `substrate-host-libvirt-v1` | libvirt driver daemons enabled | `enable-service` | host-setting | retained | `shared-host-software` | - | - |
| `substrate-host-libvirt-v1` | net.ipv4.ip_forward | `set-sysctl` | host-setting | retained | `set-only-setting` | prior value | - |
| `substrate-host-libvirt-v1` | owned systemd units | `write-unit` | configuration | removed | - | removed by name through the ownership identity | - |
| `controller-prerequisites` | controller host packages | `install-host-package` | configuration | retained | `shared-host-software` | - | - |
| `mirror-files-v1` | mirror files | - | regenerable-content | removed | - | removed entry by entry | - |
| `storage-ceph-host-v1` | Ceph host packages | - | configuration | retained | `shared-host-software` | - | B1370 |
| `storage-ceph-host-v1` | Ceph podman drop-in | - | host-setting | removed | - | - | B1370 |

Owned systemd units go through one helper, `owned_unit` of the collection,
which publishes a unit and its enablement link atomically, reloads systemd
only when either changed or systemd reports `NeedDaemonReload`, refuses a unit
another ownership marked and removes its own by name. Every package
transaction on a host Bootwright does not own runs under the host-wide
`host-packages.lock` through `host_packages` of the collection, which records
the installed set before the transaction in a pending row and settles it with
exactly the packages the transaction added; a cut-off attempt is completed
from that row by the next apply.

## Dependency safety during recovery

A continuation executes its immutable saved plan through the current build's
implementations only while their execution contracts still match. Planning is
for new operations and for `diff`'s comparison: continuation never requires the
current planner to reproduce the saved requests, defaults, blocks or ordering.
An apply continuation under another build asks it only for the order of the
steps it has not started, and keeps the frozen plan when it does not answer
([change after apply](#change-after-apply)).
A fresh removal uses the saved ownership requests and current supported removal
contract. No invocation converts or interprets an earlier contract through a
historical reader. Required content that is unavailable, changed or unsafe to
use refuses before its observation or effect, preserving recovery evidence.

Every effect of an operation runs inside the controller runtime of the build
in hand: the venv its embedded runtime lock builds on the interpreter the setup
receipt names ([controller runtime](controller.md#host-identity-and-shared-prerequisites)).
An operation locates that runtime once, before it registers, as
[the controller runtime](controller.md#the-controller-runtime) states,
rebuilding a missing runtime directory from the cache and otherwise refusing
`controller.state` with `run bootwright install`. A registration freezes the
runtime's Python and Ansible *execution closure* in the operation record:
`prerequisites.RuntimeClosureFormat`, a SHA-256 over the runtime lock
digest and the interpreter's ABI, with that ABI (`python`) and the lock's
`ansible-core` release (`ansible`). The automation, the interpreter's path and
full release and the host's native packages are no part of it, so any rebuild
that keeps the lock, an OS Python update within the ABI and an OS upgrade that
keeps it all continue a live operation, and an automation-only fix needs no
setup.

Every operation records a bounded `contracts` map: exactly the implementations
its saved plan uses, plus a staged removal's kept-host contracts, each
identified by a SHA-256 fingerprint of its reviewed contract manifest. The
manifest includes the content digest, request and evidence schemas,
persisted-format and ownership identifiers, fixed places, request identity
fields, effect pins and the [capability contract](#capability-contract) record
of every binding that offers the implementation (reason strings enter only as
stated; an operation contract names the implementations whose record names
it). Composition embeds only the current manifest, generated
and checked by `TestEveryImplementationContractMatchesItsGolden`; `make build`
runs that guard before producing a binary. Missing metadata is unsupported
state under the [development policy](project.md#design-priorities-and-non-goals),
never an invitation to infer an older contract.

Before continuation restores logs, changes records, binds material or starts an
observation, it proves each saved block's fingerprint and content digest against
the current implementation and strictly reads its frozen request through that
capability. The proof applies even to the registering executable. The original
plan digest, input revision and bytes, dependencies, reservations, bindings and
authorizations remain authoritative and are re-proved under the exclusive context lease.
A continued removal also re-derives only its removal policy and refuses changed
authorizations or groups. A fresh removal proves the contracts of the blocks it
owns; evidence lent from its original apply is checked against its producing
implementation before use, including transitive dependencies already removed.
An additive apply or preparation also proves its predecessor contracts before
borrowing their evidence or produced material. Live diff observations and tool
lookups prove the producing contracts before interpreting evidence.

A new planner default or newly planned work affects a fresh operation and never
changes a saved operation. A changed required authorization, safety dependency,
reservation or trust/ownership rule is an execution-contract change: its owner
moves an effect pin even when request bytes and schemas are unchanged. Such a
change cannot be treated as a planning-only improvement. An
[erase relaxation](#erase-relaxation) is none: an input of one removal, frozen
in its block, it moves no request, content digest or effect pin. Effect pins are
Go-owned values outside the frozen request that fix an effect's semantics;
a value already frozen in the request needs no redundant default pin.

The runtime lock must also remain equal: a different runtime lock refuses
before effects, naming the registering build and the Python and Ansible
releases required. Under the same lock a continuation runs on the Python ABI
its closure froze, whatever the setup receipt selects now
([continuation runtime](controller.md#the-controller-runtime)). An implementation-contract refusal names its block
and the build that registered it. The unchanged contract admits current Go and
automation fixes without setup when their runtime lock remains equal. An
unknown block is observed first and, when observation leaves it failed, retried
in the same invocation. Each attempt records the build that actually ran it;
the operation continues naming its registering build. Completed bookkeeping
that interprets no implementation evidence needs no execution-contract match.

A removal keeps the content digest its apply froze and proves its execution contract, so every
value that fixes a removal's target identity, place, ownership mark or host
claim travels in the request that apply froze, and the removal reads it from
there, never from the build in hand. The automation values that are exceptions,
a host path, name prefix, mark or proof identifier the automation fixes outside
the request, are an exact list of the literals the
[contract guard](#continuation-and-removal) sees, which it holds to each
implementation's contract, and a changed fixed place updates that current contract golden. The
[development policy](project.md#design-priorities-and-non-goals) keeps request
versions fixed and promises no cross-build removal compatibility. An operator
finishes or removes existing development effects using the build that created
them before adopting an incompatible current build. Identity, ownership and
safe-removal proofs remain mandatory.

That re-proof, with the controller setup and host binding a continuation also
re-proves ([controller-host protection](#controller-host-protection)), runs
under the shared root lock before the plan is presented, authorized or confirmed,
and again under the exclusive context lease before registration, so no plan is
presented for a continuation or resolution that refuses. A fresh removal
proves its host the same way. An `apply` refused over an incomplete removal
names that removal's continuation, or the fresh removal that replaces a failed
one, only when its re-proof, or that replacement's host proof, admits it;
otherwise its remedy is the exit that proof's refusal names, and that refusal
follows it. That apply reads the running build's runtime from the setup
receipt and never rebuilds it; the continuation it names rebuilds a missing
runtime or refuses as the
[cache-only rebuild](controller.md#the-controller-runtime) says. A host whose
setup has not completed, or whose runtime for the running build is not
prepared, refuses every verb that runs a block or registers, naming
`run bootwright install`, and `status` offers it in their place.

**Borrowed readiness.** Before an apply attempt starts, the engine re-proves
each done step it borrows from (its frozen dependencies and lineage
prerequisites) whose binding declares that it serves dependants, once per
serving step per invocation, through that step's apply observation lent its
own binding, the one its apply bound. A serving step done in the same
invocation is proved by its attempt. An observation that answers anything but
completion, or that its runner or target fails, refuses
`apply.serving-unready`, naming the borrowing step, the serving object, the
Machine it runs on and what the observation read, with a remedy that repeats
the invocation's own stage and selection flags; a record the re-proof cannot
read, a binding it cannot reopen, an undeclared lend and a cancellation stop
with their own codes and remedies instead. Either way the refusal records nothing
and starts no step that borrows it, and the serving step's records are left
as they were. Nothing is repaired (B106 stays parked), no destroy, resolution
or abandonment re-proves, and the dry run shows no row for it, as it binds no
credential. A server that stops after its re-proof fails its dependant as
before, so the re-proof is a detection aid, not a promise
(`TestADoneServingStepThatStoppedRefusesItsDependentBeforeAnyEffect`,
`TestOneReadinessRunPerServingBlockPerInvocation`,
`TestAServingStepDoneInThisInvocationIsNotReproved`,
`TestAPredecessorServingStepIsReprovedWithItsOwnBinding`,
`TestAReproofThatCannotReadReturnsItsOwnCause`).

## Capability contract

A capability is one binding of an API kind and implementation. Beside the
mandatory `Capability` port in `internal/reconciliation/lifecycle/contracts.go`,
it states the rest of its lifecycle contract through its `Contract()` record,
its block definitions and the optional lifecycle ports it implements. The
engine finds each port by type assertion and reads it at one step; a
capability that lacks a port gets the engine's default for that facet. Each
row names one facet, its ports, the rule, and the engine step that reads it.

**Evidence validation.** Every capability validates its own evidence through
the required `ValidateEvidence(block, verb, evidence)`: it decodes it through
`reconciliation.DecodeEvidence` at its own bound and checks the closed values
it writes (version, request digest, states) for the half that wrote it,
`apply` for its apply and a completed apply observation, `destroy` for its
removal and a completed removal observation; it reads no target and no other
record. The engine calls it and never reads evidence fields: an attempt that
settles with evidence it rejects keeps the bytes, captures nothing and stops
`engine.evidence-rejected`. For a block that produces nothing it records the
typed-failure row (effect `unknown`, block `failed`), so the next verb retries
the block without an observation. For an apply of a block that produces
material (its capability names produced outputs for it, or the attempt offered
some) it records outcome and effect `unknown`, so the next verb observes the block
first and that observation decides it and recaptures the material, which a
blind retry of a once-only producer, such as a generated credential, could
not make again. A resolution whose observation reads completed with evidence it
rejects stays `unknown` (cause `undecodable`)
(`TestARejectedReceiptRecordsUnknownAndFailedAndIsRetried`,
`TestARejectedReceiptOfAProducerIsObservedNotRetried`,
`TestARejectedReceiptKeepsTheRunError`,
`TestARejectedDestroyReceiptOfAProducerIsRetried`,
`TestARejectedObservationStaysUnknown`,
`TestEveryCapabilityValidatesItsOwnFixtures`).

**Field coverage.** Each binding's `FieldCoverage` classifies its authored fields. An `observed`
leaf can be projected. A `proved` leaf names the diagnostic its presence
check raises if it differs. A scoped proof names the frozen selection that
picks one list entry. The Anaconda proof covers the address where the pinned
guest answers. Other addresses and the selector's name stay unobserved.
Bare-metal inventory proves the MAC address set while leaving the mapping
from authored NIC names to addresses unobserved.
An `unobserved` field or whole record names the
reason it cannot be compared. The schema supplies `inert` fields and takes
precedence. A completed live reading of the owning block covers its proved
fields without a projection. Completion means an answering read proved
the frozen request present. Readiness remains a note. A comparable reading
that proves a frozen field differs reads unknown with cause `drifted-frozen`.
The OpenShift installation proof checks the release and every declared node
name. An artifact server's proof covers the name, port and protocol of
each declared listener. The placement projection can use recorded node names to address labels and
taints once it repeats the applied list's complete key set. A partial reading
can name an answering cluster's reported release or the declared nodes the
read could not confirm.
Diff lists other uncompared paths by class and reason, shallowest first.
The composition checks enumerate the kinds each binding claims and pin the
rows in `cmd/bootwright/testdata/coverage/fields.golden`.

**Contract record.** `Contract()` returns one closed value per binding,
declared in `internal/reconciliation/capability`: its role (realizes-machine,
claims-machine, prepares-host, runs-on-host, cluster, service or
input-carrier), its constants (retirement need, entry power, probes
quiescence, carries removal preparation, decided at run, retires offline,
kept-hosts and root-reset contracts, the no-material-rule reason, the
records-no-unknown declaration, serves dependants and the
[preparation](#operation-records) reason, each with its spec section) and the
faces it
has (start power, root reset, deletion, release, relax, abandon, controller
independence, record proves, produced identity, carries). A per-block
judgment stays a port method; the record only names its face. The record is
a section of its implementation's execution-contract manifest, so a build that
changes a binding's role, faces, constants, convergible fields or whether an
exemption or preparation reason is stated refuses to continue an operation of
another build (`engine.other-build`); a reworded reason moves nothing. It is
never frozen into a plan or a content digest
(`TestEveryBindingContractIsInItsImplementationManifest`,
`TestAPlantedContractFactMovesTheFingerprint`). The
composition guard (`Agree` on the resolver, read before every verb) refuses
`engine.wiring-missing`, naming the binding, when the binding names no
family, when a face and its port's methods disagree, when a role that realizes a Machine lacks the start power,
one of deletion or release, or a root reset or the reason it has none, when
any other role has one of them, when relax or abandon sits outside a
host-bound role, when carries and the input-carrier role and its carried
kinds disagree, when a carried kind is not an API kind, when its entry power
is not `off` or `running`, when it decides its removal at run without the
recorded-removal methods, when it probes quiescence without realizing a
Machine, or when it serves dependants outside the runs-on-host and service
roles or with the record-proves face, or when it carries removal preparation
without the reason it publishes one. A kind no domain bears an effect for is carried by an input-carrier
binding or declares why it bears none.

A binding's role follows what its effect lives on, and
`TestEveryBindingHoldsItsPinnedRole` pins each one. realizes-machine creates or
powers the Machine its block names (the four substrate arms); claims-machine
claims the server behind a provided Machine and never powers it (the hardware
claim); prepares-host changes the operating system, disks or firewall of the
one Machine its block names (enrollment, discovery, the OS installation, erase, the
provided-host settings, the firewall); runs-on-host places a service or its
content on Machines it does not prepare (the managed services, mirrors, the
package tree, Ceph hosts and physical retirement); cluster acts on a cluster or its objects
through that cluster's API (the agent installation, media, networking, add-ons, Ceph
objects, exports, SMB, sign-on, replication); service lives on no Machine of
its own: the controller prerequisites and the Ceph image
resolution (records other steps serve or read), and the KubeVirt provider host, which
reads an existing hosting cluster; input-carrier realizes nothing and carries
the kinds that bear no effect of their own (the libvirt provider host carries
Network, which the KubeVirt host has none of).

Each binding also answers `Facts(block)`, a pure reading of one frozen block
(in a destroy, read under the plan's frozen [`retain` waivers](#erase-relaxation)):
its host links (each a Machine with a relation: `realizes`, `claims` or
`prepares` for the one Machine a Machine step belongs to, by the role of its
binding; `runs-on`, a Machine its effect leaves with; or `node-of`, a node of
the cluster it installs), whether
it is bound to those hosts, whether its removal runs online or before the stop,
the Machines its retirement waits for while they run, whether a staged
destroy takes it back from its kept hosts while they run, and its kept
declaration: what its removal does while its hosts stay, one of `untouched`,
`records`, `blank` or `refuses` with a one-line reason. A zero declaration, a
reason beside another mode, or `untouched` or `blank` beside a removal that
runs while its kept hosts run or retires offline refuses the removal plan with
`engine.request-defect` before registration. From it the engine derives each
step's frozen `onKept`: `refuses` as declared; else `online` when its kept
power need is on; else `with-cluster` when it retires offline; else the
declared mode. It derives `onReleased` from the step's need: `leaves` with no
need or when a deletion or waiver meets it, `erase` when only an erase meets
it, `refuses` when nothing of the plan meets it on one of its hosts. The facts record
itself is never frozen, but what a destroy derives from it is: the removal
plan's inverse freezes each step's `leavesWith`, covers, needs, survivors,
kept hosts, its [removal power need](#power-before-a-new-apply-or-destroy)
per Machine, its influence and its kept and released modes, which every later decision proves again
(`destroy.inverse-moved`), and a staged destroy freezes its kept power, the
projection of that power column. Each
step's removal phase (online or pre-stop), the order it implies and its
[stop steps](#stop-steps) are frozen and proved the same way. A block whose facts cannot be read refuses its
removal with `engine.other-build`, naming the block. It finds a
Machine's own steps, its power targets, a host's role and a staged destroy's
fleet only from these links, never from a block's kind or a binding's family;
`TestEveryCorpusBlockLinksItsMachineByItsRole` holds every corpus block to the
link its role gives, and the guard keeps realizes-machine to the
`substrate-machine` family other domains address a Machine by.

| Facet | Ports | Rule | Read by |
| --- | --- | --- | --- |
| Graph | block definition fields; `NeedDeclarer`, `StageTailConsumer`, `ControllerPackageConsumer`, `ClientToolConsumer`, `ControllerPrecursor`, `SharedClaimer` | A block names its waits as requirements, never block identities (a [reference edges](#reference-edges) row), its stage, the host resources it will not share and an optional throttle; host preparation adds the waits of [the table below](#host-preparation-relation). For a Machine the planning input names pendable and whose inventory is missing, an inventory capability returns a pending shape of each block it would plan, with the same identity, stage and requirements and never frozen. | planning, before the graph freezes |
| Host relations | `Hosts` (every capability), `RetainedRootRelease`, `SurvivorCleanup`, `HostedConsumer`, `HostRetirement` | Through the port's facts and these, a block names the Machines its effects live on and how, the Machines it runs on or is a node of, the object hosting it, whether it powers those Machines itself or needs them [running at entry](#power-before-a-new-apply-or-destroy), the power its removal needs on each and its influence (the [removal power column](#removal-power-column)), what each host must have for it to [retire with its hosts](#retirement-need-and-host-coverage), which surviving hosts its own removal cleans, and whether it retires with them. | removal phases and staged destroy |
| Machine power | `MachineStartPower`, `PowerContainment`, `MachineDeletion`, `MachineRelease`, `HostCoverage`, `RootDiskReset`, `ProvingClaimer` | A block that realizes its Machine is a [power target](#power-before-a-new-apply-or-destroy), read natively or by its host cluster's containment, whose node Machines its online removal needs `on`; it states whether its removal deletes or releases its host, what it [covers](#retirement-need-and-host-coverage) of it, and what root it resets. | power admission, quiescence, staged destroy |
| Run deadline | `Bounded` | A block's run deadline is its frozen request's derived bound, refused at plan time past its family's ceiling ([run deadlines](#run-deadlines)). | planning |
| Removal phase | `RemovalPrerequisites` | Through the port's facts, a removal opts into the [online or pre-stop order](#online-and-pre-stop-removal-order) only for its own blocks. | removal phases |
| Kept hosts | `KeptHostAnswerer`, `KeptHostRemoval`, `DiskRereading` | A step of a [staged destroy](#staged-destroy) that reaches a kept Machine states its removal there, offline or online; its record answer, `admitted` or `refused`, is read only where its kept mode asks and only narrows it. | staged destroy |
| Removal settlement | `RecordedRemoval`, `RemovalLoci`, `HostedAbandonment`, `RemovalUnregisterer`, `NothingLive`, `Keeper`, `Adopter` | A removal states what it decides from records, what it carries, relaxes or abandons, and what custody it hands over first; a step that keeps a [provided-host record](managed-os.md#provided-host-records) names the Machines an `apply --authorize rollback=<machine>` may adopt it on. | removal attempts and resolution; apply authorization |
| Produced output | `ProducedInputConsumer`, `ServiceConsumer`, `SignOnSuspender`, `ToolLocator`, `ProvedClientReader` | A contract declares each output once with its identity mode, whether other blocks may borrow it and its reveal command; a block's facts name the outputs it produces, each at the location of the effect it opens ([custody follows its effect](#custody-follows-its-effect)); a block names the [produced material](#produced-material-custody) it reads and the [service kinds](#consumer-edges) it keeps using. | custody and attempts |
| Material | `SecretReferencer`, `SecretClassifier`, `KeyRoleReferencer`, `ApplyOnlyMaterial`, `AdminCredentialUpdater`, `SecretLeafUpdater`, `SecretUpdateReader`, the binding proof | A block names every Secret it reads; one that reads material only in its apply is reopened leniently afterwards. A capability that updates a held leaf in place declares the leaves and what its re-proof reads ([update member](#update-member)). A capability whose block names a Secret proves its bound material on bind and rebind, or declares why it checks none ([bound material proof](secrets.md#bound-material-proof)). | binding, reopening, rebind, update |
| Remote run lease | `RemoteLeaseHolder` | A block whose remote worker may outlive its channel declares it, so its owned residue stays [in flight](#residue-of-a-run-in-flight) while its observation reads the lease held. | unknown resolution |
| Admission and explanation | `UnsupportedReporter`, `DeltaAdmitter`, `AdditionAnswerer`, the start checks and prompts | A capability refuses what it cannot realize before registration and explains each unknown it records through the port's `Unresolved` with a closed cause, or declares with its spec section that it records none. | admission, resolution, status |
| Inspection | `Projector`, `Discoverer`, `Carrier`, `AddonObjectInventory` | Each binding classifies its fields through the required `FieldCoverage` method. It projects observed fields and carries objects it realizes without a block. An add-on binding also reads [owned object identities](add-ons.md#gitops-handoff-evidence) from its apply completion evidence. | diff and status |

`TestEveryBindingFacetMatchesItsGolden` pins each binding's ports and
its record's constants in `cmd/bootwright/testdata/facets/bindings.golden`, and
`TestEveryBindingFacetIsAContractRow` fails on a port a binding holds that no
row names. `TestEveryCorpusPlanMatchesItsGolden` pins, per corpus input, each
block's facts as the engine reads them (the Machines it names and runs on,
power target, removal modes, produced outputs, apply-only material) and a
staged destroy's kept-host answer from every floor.

### Host preparation relation

The Machine domain declares ordered readiness steps with their referenced
inputs. `dependOnHostReadiness` orders direct firewall preparation and host
listeners by these steps and the listener's placement. `dependOnEnrollment`
and `dependOnProvidedUpdates` add the other waits and exclusive keys in
[provided block waits](managed-os.md#provided-block-waits).

## Reference edges

Each row is one requirement class a capability family emits: the block (its
family and block kinds), the API object it requires and the provision it
waits for, and the reference or rule that names that object.
`TestTheReferenceEdgesTablesAreGeneratedFromTheDeclarations` holds the
tables to the need classes the build composes. A provision is
the target block's family, a facet a capability declares on the blocks that
provide it, or `every-block`, which every block of the object provides. A
requirement resolves only to a block that realizes its target and provides its
provision, so an external service orders nothing; a need whose provision is
none of these fails `TestEveryCorpusNeedNamesABoundFamilyOrAPlannedProvision`.
A declaration can end in `/*` to describe facets qualified by one name.
Each need names a concrete provision.
A reference no row names orders
nothing; one that can name a realized object needs its family's own ordering
or a stated reason (`TestEveryReferenceFieldHasAnEdgeRowOrAReason`).

Destroy inverts every edge. A family
ordering its own blocks, as a storage child after its cluster, is not listed.
`TestEveryRequirementMatchesTheEdgeCatalog` plans every input of the planning
corpus through the engine's own planning entry, the unsupported check
included: every tracked example and every focused input under
[cmd/bootwright/testdata/planning](../cmd/bootwright/testdata/planning/README.md).
It also plans the disk-discovery fixtures with the inventory recorded by
their automatic preparation.
It fails on a requirement no row names, when a capability omits one a row's
field path names on its object while a block realizes the target, and on a row
no corpus input plans. A focused input witnesses a row no example needs, so a
row states every class the code emits.
`TestEveryCorpusPlanMatchesItsGolden` pins the frozen apply plan and plain
removal preview of every corpus input that plans, so a change to either is a
reviewed golden difference.

### Machine and service edges

| Block | Requires | Named by |
| --- | --- | --- |
| `controller-prerequisites` `Environment` | `ArtifactServer` from `managed-service` | `spec.mirror.artifacts.serverRef` |
| `controller-prerequisites` `Environment` | `ArtifactServer` from `mirror-fill` | `spec.mirror.artifacts.serverRef` |
| `controller-prerequisites` `Environment` | `Machine` from `host-firewall-direct` | the controller Machine, when its firewall is managed: its preparation and each grant that waits for no bridge provider |
| `machine-enrollment` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `InfraProvider` from `substrate-host` | the provider whose libvirt bridge carries the service's address |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `Machine` from `machine-hardware` | `spec.machineRef`, over SSH |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `Machine` from `os-host-firewall` | `spec.machineRef`, when that Machine's firewall is managed and the service answers on an address other than loopback |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `Machine` from `os-install` | `spec.machineRef`, if installed |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `Registry` from `managed-service` | the managed image mirror it pulls a public image through |
| `managed-service` `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `Registry` from `mirror-fill` | the managed image mirror it pulls a public image through |
| `mirror-fill` `ArtifactServer` | `ArtifactServer` from `managed-service` | the mirror it fills |
| `mirror-fill` `ArtifactServer` | `Machine` from `os-install` | `spec.machineRef`, if installed |
| `mirror-fill` `OpenShiftCluster`, `Registry` | `Machine` from `os-install` | the image mirror's `spec.machineRef`, if installed |
| `mirror-fill` `OpenShiftCluster`, `Registry` | `Registry` from `managed-service` | the image mirror it fills |
| `os-disk-discovery` `Machine` | `ArtifactServer` from `managed-service` | the discovery image's artifact endpoint |
| `os-disk-discovery` `Machine` | `DNSServer` from `managed-service` | the `dns` selections of the Machine's network configuration |
| `os-disk-discovery` `Machine` | `Machine` from `substrate-machine` | the Machine itself, realized by its substrate |
| `os-disk-discovery` `Machine` | `NTPServer` from `managed-service` | `spec.os.install.ntp[].serverRef` |
| `os-disk-discovery` `Machine` | `OpenShiftCluster` from `cluster-media` | the cluster whose discovery image the agent-installed node boots |
| `os-host-firewall` `Machine` | `InfraProvider` from `substrate-host` | each provider whose managed bridge carries an address a direct grant opens |
| `os-host-firewall` `Machine` | `Machine` from `os-install` | the Machine itself, whose installation its services' ports wait for |
| `os-install` `Machine` | `ArtifactServer` from `managed-service` | the install profile's and the Machine's artifact endpoints |
| `os-install` `Machine` | `CephCluster` from `storage-physical-retirement` | a storage cluster whose retirement releases this physical Machine first |
| `os-install` `Machine` | `DNSServer` from `managed-service` | the `dns` selections of the Machine's network configuration |
| `os-install` `Machine` | `Machine` from `os-disk-discovery` | the Machine itself, when its root disk is discovered before it installs |
| `os-install` `Machine` | `Machine` from `physical-erase` | the Machine itself, when a disk of `spec.hardware` declares an `onRemoval` other than `retain` |
| `os-install` `Machine` | `Machine` from `substrate-machine` | the Machine itself, realized by its substrate |
| `os-install` `Machine` | `MachineInstallProfile` from `os-package-tree` | `spec.os.install.profileRef`, realized when its package tree is hosted |
| `os-install` `Machine` | `NTPServer` from `managed-service` | `spec.os.install.ntp[].serverRef` |
| `os-package-tree` `MachineInstallProfile` | `ArtifactServer` from `managed-service` | `spec.installer.anaconda.packageSource.hostedTree.artifactServerEndpoint.serverRef`, `spec.installer.anaconda.redfishVirtualMedia.artifactServerEndpoint.serverRef` |
| `os-provided-hostname` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `os-provided-registration` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `os-provided-time` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `os-provided-time` `Machine` | `NTPServer` from `managed-service` | `spec.os.provided.ntp[].serverRef` |
| `os-provided-update` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `os-provided-update` `Machine` | `MachineInstallProfile` from `os-package-tree` | `spec.os.provided.updates.pin.packageTree.profileRef`, realized when its package tree is hosted |
| `os-selinux` `Machine` | `Machine` from `machine-hardware` | the Machine itself, reached over SSH |
| `physical-erase` `Machine` | `ArtifactServer` from `managed-service` | the erase image's artifact endpoint |
| `physical-erase` `Machine` | `CephCluster` from `storage-physical-retirement` | a storage cluster whose retirement releases this physical Machine first |
| `physical-erase` `Machine` | `DNSServer` from `managed-service` | the `dns` selections of the Machine's network configuration |
| `physical-erase` `Machine` | `Machine` from `substrate-machine` | the Machine itself, realized by its substrate |
| `physical-erase` `Machine` | `NTPServer` from `managed-service` | `spec.os.install.ntp[].serverRef` |
| `substrate-machine` `Machine` | `InfraProvider` from `substrate-host` | `spec.hardware.providerRef`, and each other provider whose managed bridge carries the emulated BMC's bind address |
| `substrate-machine` `Machine` | `Machine` from `host-firewall-port-grant/*` | the exact grant for an emulated BMC listener exposed on a managed firewall |
| `substrate-machine` `Machine` | `Registry` from `managed-service` | the managed image mirror its BMC pulls through |
| `substrate-machine` `Machine` | `Registry` from `mirror-fill` | the managed image mirror its BMC pulls through |

### Cluster and add-on edges

| Block | Requires | Named by |
| --- | --- | --- |
| `addon-instance` `ClusterAddonBinding` | `CephConsumer` from `storage-consumer` | `spec.packages.fdf.cephConsumerRef` |
| `addon-instance` `ClusterAddonBinding` | `ClusterAddonBinding` from `addon-instance` | each instance on the same cluster providing a capability the package requires |
| `addon-instance` `ClusterAddonBinding` | `OpenShiftCluster` from `every-block` | `spec.clusterRef` |
| `cluster-install` `OpenShiftCluster` | `DNSServer` from `managed-service` | the `dns` selections of the controller and each node's network configuration |
| `cluster-install` `OpenShiftCluster` | `Machine` from `host-present/*` | `spec.nodes[].machineRef`, each physical node's presence proof |
| `cluster-install` `OpenShiftCluster` | `Machine` from `os-disk-discovery` | the Linux preflight result of each node that declares it |
| `cluster-install` `OpenShiftCluster` | `Machine` from `physical-erase` | each bare-metal node Machine with a disk whose `onRemoval` is not `retain` |
| `cluster-install` `OpenShiftCluster` | `Machine` from `substrate-machine` | `spec.nodes[].machineRef`, each virtual node's realized substrate |
| `cluster-install` `OpenShiftCluster` | `NTPServer` from `managed-service` | `spec.install.ntp[].serverRef` |
| `cluster-install` `OpenShiftCluster` | `OpenShiftCluster` from `cluster-media` | the cluster's own discovery image |
| `cluster-install` `OpenShiftCluster` | `Proxy` from `managed-service` | `spec.install.proxy.proxyRef` |
| `cluster-media` `OpenShiftCluster` | `ArtifactServer` from `managed-service` | `spec.install.agent.redfishVirtualMedia.artifactServerEndpoint.serverRef` |
| `cluster-media` `OpenShiftCluster` | `Machine` from `physical-erase` | each bare-metal node Machine whose erase policy the media must respect |
| `cluster-media` `OpenShiftCluster` | `Machine` from `substrate-machine` | each node Machine whose root device hint names a volume its substrate creates |
| `cluster-media` `OpenShiftCluster` | `OpenShiftCluster` from `mirror-fill` | its release copy |
| `cluster-media` `OpenShiftCluster` | `Proxy` from `managed-service` | `spec.install.proxy.proxyRef` |
| `cluster-network` `OpenShiftClusterNetwork` | `ClusterAddonBinding` from `addon-instance` | the add-on instance on that cluster that provides `nmstate` |
| `cluster-network` `OpenShiftClusterNetwork` | `OpenShiftCluster` from `every-block` | the cluster whose secondary networks it configures |
| `substrate-host` `InfraProvider` | `ClusterAddonBinding` from `addon-instance` | non-last instances on that host |
| `substrate-host` `InfraProvider` | `Machine` from `host-firewall-prepared` | `spec.libvirt.machineRef`, when that Machine is provided and its firewall is managed |
| `substrate-host` `InfraProvider` | `Machine` from `machine-hardware` | `spec.libvirt.machineRef`, when that Machine is provided and reached over SSH |
| `substrate-host` `InfraProvider` | `OpenShiftCluster` from `every-block` | `spec.kubevirt.hostClusterRef` |
| `substrate-host` `InfraProvider` | `OpenShiftClusterNetwork` from `cluster-network` | that host's network block |

### Storage edges

| Block | Requires | Named by |
| --- | --- | --- |
| `storage-consumer` `CephConsumer` | `CephCluster` from `ceph-root` | `spec.clusterRef`, its cluster's proved identity |
| `storage-consumer` `CephConsumer` | `CephCluster` from `ceph-unit/monitoring` | the cluster's monitoring units |
| `storage-consumer` `CephConsumer` | `CephCluster` from `storage-image` | `spec.clusterRef`, its cluster's container image |
| `storage-consumer` `CephConsumer` | `CephFilesystem` from `storage-core` | `spec.dataFoundation.filesystemRef` |
| `storage-consumer` `CephConsumer` | `CephObjectGateway` from `storage-core` | `spec.dataFoundation.objectGatewayRef` |
| `storage-consumer` `CephConsumer` | `CephPool` from `storage-core` | `spec.dataFoundation.rbdPoolRef` |
| `storage-consumer` `CephConsumer` | `DNSServer` from `gateway-name/*` | each managed DNS server publishing the object gateway's endpoint name |
| `storage-core` `CephClient`, `CephCluster`, `CephFilesystem`, `CephNFSExport`, `CephNVMeoFSubsystem`, `CephObjectBucket`, `CephObjectGateway`, `CephObjectUser`, `CephPool`, `CephRBDImage`, `CephSubvolume` | `CephCluster` from `storage-image` | the cluster's container image, which every storage block but a placement policy runs |
| `storage-core` `CephClient`, `CephNFSExport`, `CephSubvolume` | `CephFilesystem` from `storage-core` | `spec.filesystemRef` |
| `storage-core` `CephClient` | `CephPool` from `storage-core` | `spec.poolRef` |
| `storage-core` `CephClient`, `CephNFSExport` | `CephSubvolume` from `storage-core` | `spec.subvolumeRef` |
| `storage-core` `CephCluster`, `CephObjectGateway` | `CephCluster` from `ingress-override` | the monitoring unit that prepares the ingress template, when monitoring is declared and the block includes an ingress or runs the management gateway |
| `storage-core` `CephCluster` | `CephCluster` from `storage-host` | the cluster's host blocks, which prepare its nodes first |
| `storage-core` `CephCluster` | `Machine` from `every-block` | `spec.topology.nodes[].machineRef` |
| `storage-core` `CephCluster` | `Machine` from `host-firewall-listener-restrictions` | each Machine serving a restricted sign-on listener |
| `storage-core` `CephCluster` | `Machine` from `machine-hardware` | each provided node Machine other than the controller, reached over SSH |
| `storage-core` `CephFilesystem` | `CephPool` from `storage-core` | `spec.dataPoolRefs[]`, `spec.metadataPoolRef` |
| `storage-core` `CephNFSExport` | `CephObjectUser` from `storage-core` | `spec.objectUserRef` |
| `storage-core` `CephNVMeoFSubsystem` | `CephRBDImage` from `storage-core` | `spec.namespaces[].imageRef` |
| `storage-core` `CephObjectBucket` | `CephObjectUser` from `storage-core` | `spec.ownerRef` |
| `storage-core` `CephObjectGateway` | `CephPool` from `storage-core` | `spec.pools.dataExtraPoolRef`, `spec.pools.dataPoolRef`, `spec.pools.indexPoolRef` |
| `storage-core` `CephObjectUser` | `CephObjectGateway` from `storage-core` | `spec.objectGatewayRef` |
| `storage-core` `CephPool` | `CephPlacementPolicy` from `storage-core` | `spec.placementPolicyRef` |
| `storage-core` `CephRBDImage` | `CephPool` from `storage-core` | `spec.dataPoolRef`, `spec.poolRef` |
| `storage-host` `CephCluster` | `CephCluster` from `storage-image` | the cluster's container image |
| `storage-host` `CephCluster` | `CephCluster` from `storage-physical-retirement` | the cluster's retirement record, when a node is physical |
| `storage-host` `CephCluster` | `Machine` from `every-block` | `spec.topology.nodes[].machineRef`, every block of its own node when Bootwright installs it |
| `storage-host` `CephCluster` | `Machine` from `host-present/*` | the presence proof of each physical peer and the SSH hardware claim of a provided peer |
| `storage-host` `CephCluster` | `Machine` from `machine-hardware` | each provided node Machine other than the controller, reached over SSH |
| `storage-host` `CephCluster` | `Machine` from `os-host-firewall` | each provided node Machine that declares an SSH firewall |
| `storage-host` `CephCluster` | `Machine` from `os-install` | each physical peer whose OS installation requires it off before Linux is ready |
| `storage-host` `CephCluster` | `MachineInstallProfile` from `os-package-tree` | each node Machine's `spec.os.install.profileRef` |
| `storage-physical-retirement` `CephCluster` | `Machine` from `os-disk-discovery` | each physical node whose declared discovery supplies retirement inventory |
| `storage-physical-retirement` `CephCluster` | `Machine` from `substrate-machine` | `spec.topology.nodes[].machineRef` |
| `storage-replication` `CephReplication` | `CephCluster` from `ceph-root` | the clusters of both of its pools |
| `storage-replication` `CephReplication` | `CephCluster` from `ceph-unit/rbd-mirror` | the secondary cluster's mirroring unit |
| `storage-replication` `CephReplication` | `CephCluster` from `storage-image` | both clusters' container images |
| `storage-replication` `CephReplication` | `CephPool` from `storage-core` | `spec.peerPoolRef`, `spec.poolRef` |
| `storage-replication` `CephReplication` | `CephRBDImage` from `storage-core` | `spec.imageRefs[]` |
| `storage-signon` `CephSignOn` | `CephCluster` from `ceph-root` | `spec.clusterRef` |
| `storage-signon` `CephSignOn` | `CephCluster` from `ceph-settings` | its cluster's settings, when it declares any |
| `storage-signon` `CephSignOn` | `CephCluster` from `ceph-unit/mgmt-gateway` | its cluster's management gateway unit |
| `storage-signon` `CephSignOn` | `CephCluster` from `storage-image` | its cluster's container image |
| `storage-signon` `CephSignOn` | `Machine` from `host-firewall-listener-restrictions` | each Machine serving a restricted listener of its cluster |
| `storage-smb` `CephSMBResource` | `CephCluster` from `ceph-root` | `spec.clusterRef` |
| `storage-smb` `CephSMBResource` | `CephCluster` from `ceph-settings` | its cluster's settings |
| `storage-smb` `CephSMBResource` | `CephCluster` from `storage-image` | its cluster's container image |
| `storage-smb` `CephSMBResource` | `CephFilesystem` from `storage-core` | `spec.filesystemRef` |
| `storage-smb` `CephSMBResource` | `CephSMBResource` from `storage-smb` | `spec.resourceRefs[]`, `spec.smbClusterRef` |
| `storage-smb` `CephSMBResource` | `CephSubvolume` from `storage-core` | `spec.subvolumeRef` |

### Unrealized targets

The engine decides a requirement no block of the plan realizes once: a target
whose `spec.management` is `external` gives no edge; any other refuses
`records.plan-invalid` before registration, naming the requiring block, the
field that names the target where the capability states it, and the target.

## Plan-time refusals

Each leaf below states one refusal of a fresh plan before registration.

### Unrealizable objects

A fresh `apply` and its `--dry-run` preview refuse, whatever stages are selected and
before registration, every selected object this executable cannot realize: an
effect-bearing object no implementation
[claims](architecture.md#implementation-selection), such as a managed
`LoadBalancer` or an enabled `CustomPlaybook`, and every shape a capability reports
unsupported. Each refused object is its own `plan.object-unsupported`
diagnostic, with the reason its capability gives, or that nothing claims it,
and the remedy; one refused for two reasons is two diagnostics. An object two implementations of one family both
plan blocks for is refused the same way after planning, naming both, because
binding order never decides which one realizes it. A frozen plan
requires a resolved implementation for every block; a removal planned from a
frozen plan is never refused this way.

Which add-on kinds select an effect is owned by
[add-ons](add-ons.md#built-in-packages-and-selection): the add-on capability
claims a `ClusterAddonBinding` and reports what it cannot realize as
[add-on refusals](add-ons.md#refusal-table).

The engine's own refusals, of objects nothing claims or refuses, are the rows
below, and `TestUnclaimedObjectTableMatchesTheEngine` holds
`Unrealizable` to them. An external service is an input, never refused. A
Machine whose operating system is provided is an input except for each
provided step it declares, `updates` or `subscription`, which bears an effect
a capability must claim; its hostname and time steps are selected only for a
claimed Machine, so they bear none of their own. Whether an
object bears an effect is its domain's predicate, which composition hands the
engine, so it names no domain kind or field. Each
reason and remedy is the diagnostic's message and remediation, in which
`<kind>` is the refused object's kind and `<object>` its identity;
`examples/machines/lab-rhel` is the supported shape the remedy names.

<!-- unclaimed objects -->
| Refusal | Path | Reason | Remedy |
| --- | --- | --- | --- |
| An unclaimed effect-bearing kind | an InfraProvider, OpenShiftCluster, storage or add-on object of a kind no capability claims | `no capability of this executable realizes the <kind> kind` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| An unclaimed managed service | a `management: managed` Proxy, DNSServer, NTPServer, Registry or ArtifactServer of a kind no capability claims | `no capability of this executable manages the <kind> kind` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| An unclaimed managed LoadBalancer | a `management: managed` LoadBalancer, which no capability claims | `no capability of this executable manages the <kind> kind` | `declare spec.management: external, without machineRef, implementation or image, on <object> to use a <kind> the operator runs, or remove it from the selected Environment` |
| A Machine to install with no capability | a Machine with `spec.os.install` or `spec.os.clusterInstalled`, its kind unbound | `no capability of this executable realizes a Machine whose operating system is not provided` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| A provided Machine's update with no capability | a Machine with `spec.os.provided.updates`, no capability claiming it | `no capability of this executable realizes the Machine's provided OS update` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| A provided Machine's registration with no capability | a Machine with `spec.os.provided.subscription`, no capability claiming it | `no capability of this executable realizes the Machine's provided registration` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| An enabled CustomPlaybook | a CustomPlaybook with `spec.enabled: true`, its kind unbound | `no capability of this executable runs an enabled CustomPlaybook` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |
| An unclaimed object of a claimed kind | an effect-bearing object of a bound kind none claims | `no implementation of this executable claims <object>` | `remove <object> from the selected Environment, or use an example within the supported shape such as examples/machines/lab-rhel` |

### Removal prerequisites

A removal prerequisite that a capability decides from the request a plan
freezes is an apply admission condition: a fresh `apply`, its `--dry-run`
preview, an [additive apply](#additive-apply), the apply that adds a
preparation's remaining blocks and a [restoring apply](#restoring-apply)
refuse before anything is bound, reserved or logged, and before a preparation
advances, when a planned block's later removal would refuse on that request.
Each unmet prerequisite is its own `plan.removal-unavailable` diagnostic naming
the Machine, the field to declare and the remedy; no acceptance admits it. A
block whose request its capability cannot read refuses
`plan.capability-defect`, naming the block. A removal plan and a continuation
are never refused this way; a continuation's preview shows each unmet
prerequisite of its blocks as a `plan.removal-unavailable` warning, never
stored. The prerequisites are physical Ceph retirement's
[erase coverage](ceph.md#devices-and-destructive-ownership) of every selected
data, DB and WAL disk, and a physical erase's frozen
[boot network](#erase-image) that the erase image cannot raise, which names
the Machine's `spec.network`. A consumer that would outlive a destroy stays the
`plan.consumer-outlives-destroy` warning, because it names a working exit.

### Needs and provisions

A fresh plan refuses `plan.capability-defect` before registration when a
capability plans a need that names no provision, or a dependency identity on a
block of another named family, which it must state as a need instead
(`TestPlanningRefusesAFamilyLessNeedAndACrossFamilyIdentity`); engine-added
edges are exempt (`TestTheEnginePassesStillJoinFamilies`). Each capability
declares the need classes its blocks emit, each a block kind, a target kind and
a provision; a fresh plan refuses `plan.capability-defect` when a capability
plans a need of a class it does not declare
(`TestPlanningRefusesAnUndeclaredNeedClass`), and every capability of the
build declares its classes
(`TestEveryProductionCapabilityDeclaresItsNeedClasses`). It refuses `records.plan-invalid` when two blocks provide a
provision one of them marks unique
(`TestNewPlanRefusesASecondProviderOfAUniqueProvision`).

### Unusable bound material

A fresh `apply` also refuses, once it has bound the Secrets
its plan names and before registration, any bound material a capability proves
unusable, naming the Secret, and it releases the binding it created
(`TestAFreshApplyRefusesMaterialItsCapabilityRefusesBeforeRegistration`).

### Template syntax in requests

Desired-state compilation refuses an authored string or mapping key that holds
`{{`, `{%` or `{#`, and a mapping key named exactly `__ansible_unsafe`,
`__ansible_vault` or `__ansible_type`. The `api.value` diagnostic names the
object, field and source location. For a multi-line value it also names the
line in the value. In native maps the path identifies an open key by position
and the source location points to the authored text. The check skips
Secret descriptors, metadata labels and fields the API classifies as inert.
Remove the delimiter or reserved key and import the corrected input with
`bootwright context update`.

A fresh `apply` and its preview check each composed request before registration,
including the controller prerequisites block. Composition can produce a
delimiter absent from any authored field. The runner hands each string to
Ansible as [data](security.md#process-boundary), and Ansible would interpret a
reserved key as type information. A request that holds either produces
`plan.template-value` for its block, naming the first request field and how
many other fields hold a delimiter or reserved key. Correct the source values,
import them, then run `bootwright apply --dry-run --context` with the context.
A removal or continuation planned from a frozen plan skips this check. A bounded run, which a
`machine start`, `stop` or `restart` and the power reading of
`machine list --power-status` each carry and which is never planned, refuses
the same way before its confirmation and before any runtime is lent or Secret
bound. It names the Machine whose value holds the delimiter or key and the
field, read from that Machine's request, and its remedy ends with that same
command, with `--context`.

## Checks before the first effect

One ordered list, `Options.Admissions`, holds the checks an apply runs before
its first effect that planning alone cannot decide. Each row has an id, a
guard over the blocks it reads, and a run point. An invocation row runs on
every apply invocation, fresh or continuing, over the blocks that invocation
may start, with ownership from their recorded states: before registration,
and again under the exclusive transaction before registration or any native
effect. An attempt row runs just before each block its guard names, and a
refusal there fails only that attempt, before its effect, so a later apply
retries it. `apply --dry-run` runs the invocation rows as the apply does, over
the same blocks in the same order, and lists each attempt row whose guard
names a starting block as `deferred`. A row refuses by returning its own stop, or
with [`engine.admission-failed` or
`engine.admission-unknown`](cli/stops.md#plans-preparations-and-authorizations)
when one of its rows is `failed` or `unknown`; nothing forces past a refusal.
A row's own stop comes first: `listener-firewall` shows each socket `open`,
`closed` or `unknown` and refuses a required socket that is not open with
`preflight.failed` or `preflight.unknown`, the stops the firewall check
names, and no production row ends in the two engine stops. A dry run binds no
credential and never elevates: a row that would needs either answers
`deferred` there and runs when apply starts. A row reads observations, never
writes, and never reopens the lifecycle while the engine holds its snapshot.
The composition root lists every row as a value of its own type and builds no
admission chain (`TestTheCompositionRootBuildsNoAdmissionClosure`). The
plan-time refusals above and the removal [gates](#gates) stay with the
engine; the [preflight](cli/output.md#preflight) shows these rows.

| Row | Run point | What it reads | In a dry run |
| --- | --- | --- | --- |
| `controller-fips` | invocation | the controller kernel FIPS flag when a selected cluster declares FIPS | runs |
| `listener-firewall` | invocation | the controller firewall's admission of each listener socket a starting block needs and no firewall block of the same invocation prepares | runs |
| `host-port` | invocation | the host ports each Machine must admit, from the desired state only | runs |
| `public-origin` | invocation | each host the desired state declares as its own origin that the [classifier](security.md#acquisition-origins) keeps public | runs |
| `capacity` | invocation, guarded by any starting step of a Machine the plan places on libvirt | [capacity admission](substrates.md#capacity-admission) of every provider host | runs while every declared libvirt guest is on the controller's host; deferred while any is on a remote provider host, whose observation needs its managed login and `sudo` |
| `block-firewall` | attempt, guarded by a block that needs a socket a managed host firewall publishes | the controller firewall's admission of those sockets | deferred |
| `vip-free` | invocation, guarded by a starting installer step without a completed record | a bounded TCP connect to each installer VIP and the local neighbour of an answering VIP | runs |
| `deferred-stages` | invocation | the starting cluster, machine and add-on steps and the recorded states of what they wait for | one `deferred` row per cluster that waits for an unfinished step, and one per machine or add-on stage it starts |
| `controller-prerequisites` | invocation, guarded by a starting controller step | the controller's own host and context prerequisites | runs; a context prerequisite apply prepares is `pending` |
| `artifact-mirror` | invocation, guarded by a starting controller step and a declared artifact mirror | the size of each file the mirror serves, over HTTPS | runs; deferred when the mirror's trust bundle is a Secret |
| `cluster-readiness` | invocation, guarded by a starting cluster step that waits for no unfinished step | name resolution of each such OpenShift cluster from the controller | runs; a storage cluster's host checks, which read each host over SSH, are deferred |

The last four rows are the dry run's: apply runs nothing for them, since the
steps they name prove the same prerequisites when they run, and a failed or
unknown one refuses the dry run with `preflight.failed` or
`preflight.unknown`. Each of the four is a family: the rows it returns carry
the ids of the checks they report, never the entry's own, such as `clusters`
and `add-ons` for `deferred-stages`, `controller.*` for
`controller-prerequisites` and `artifact-mirror`, and `resolution.*` and
`storage.guests` for `cluster-readiness`.

One exception to the `capacity` row's reach: an additive or restoring apply
that starts a kept libvirt Machine only to reach it for a later step, through
the [power](#power-before-a-new-apply-or-destroy) start of that step, starts
no block of that Machine, so the row does not run for it and capacity does
not gate that start.

The engine's own entry checks run at their own points:
[power](#power-before-a-new-apply-or-destroy) before a new apply or destroy
(the `initial-power` row of the dry run, which reads only a Machine whose
power reading binds no Secret, a libvirt guest on the controller's own host,
and shows `deferred`, naming every other Machine, which the apply proves
before its first effect), the removal [gates](#gates),
including start access on every destroy invocation, the
[borrowed-readiness](#dependency-safety-during-recovery) re-proof before each
borrowing apply attempt (no dry-run row), and the [operation-area
admission](contexts.md#operation-area-admission) before each durable write.

## Attempts and unknown outcomes

The executor allocates the next attempt number and durably records `running`
before a block's first side effect. Each attempt durably records the effect and block state the
[attempt outcomes](#attempt-outcomes) table assigns. A
Bootwright-controlled block reaches `done` only after its
effect plus required ownership and completion evidence are durable. It reaches
`failed` only with a typed failure whose evidence and capability contract
define a safe continuation or retry boundary. An idempotent
already-complete apply reports `completed` with completion evidence, and an
already-absent destroy reports `completed` with positive absence evidence.

Starting an attempt is one publication although it writes two records. The
store creates the attempt record exclusively and only then publishes the block
record that counts it and says `running`, so a block record never counts an
attempt that has no record. A block with no record first gains one that reads
exactly as its absence did, `pending` with no attempts, so no start leaves an
attempt record beside no block record. A start interrupted between the two
writes has performed nothing, because the executor begins an effect only once
its start returns. It leaves the block record as it was, as an
[attempt that cannot start](#block-transitions) does, beside a `running`
attempt record of the next number, and the next start of that block adopts that
record: it publishes the block record that counts it, and neither rewrites the
record nor allocates another number, so numbering stays monotonic and no path
is reused. The start takes its record only from the one path its block
record's count names, and lists the block's records only to refuse a
resolution allocated against that number, so this is not the scan-based
adoption [operation records](#operation-records) forbid, and it adopts only a
record that can be nothing but an interrupted
start: the block record exists, and the record is a canonical attempt record of
a supported version, is `running`, names that block and number and no
resolution, has published no `preparation`, and has no resolution allocated
against it. Anything else at that number refuses `operations.record-invalid` and writes
nothing, including an attempt record beside no block record, which is how a
lost block record reads: starting over an effect that may have begun would skip
the observation an unproved effect requires.

An execution that runs no attempt of its own is read-only: a resolution, a
keep, which is the observation handing over a
[kept copy](#produced-material-custody) before a removal, and an execution no
operation record names. There, before it creates a job, the runner refuses any adapter operation
but `observe`, a `lend`, and the read-only operations composition admits
(`readOnlyOperations`, held by `TestReadOnlyEntrypointsAreExplicit`): a lend's
[revoke](#produced-material-custody) and an
[administrator credential update](cli/cluster-admin-credentials.md#administrator-credential-updates)'s
preparation. An invocation no operation record names, a quiescence probe
or a comparison, may take over no produced material: the runner refuses one
whose request declares an output.

### Attempt preparations

Rule: a capability publishes an attempt's
[preparation](#operation-records) exactly when its attempt's effect cannot be
decided later by its own `Observe` or `ObserveRemoval`, such as an erase, a
power-off before a removal or an inventory bound to its attempt, or when a
later proof reads it; otherwise it publishes none. Its contract states that
reason (`Contract().Preparation`), and the composition guard refuses a binding
that reads its removal receipts without it. The first apply attempt whose
adapter run carries a preparation hook publishes it before a `changed`
completion; the runner judges such a completion without it invalid
(`runner.protocol-invalid`), so the attempt is `unknown` and observed before
any retry.

Exceptions: an `unchanged` completion, a retry after a recorded preparation
and a removal's run stay valid, since a converged retry and the physical
erase's withdrawal of a retained erase publish none. Disk discovery publishes
through `Execution.Prepare` before its run starts.

Held by: `TestAChangedCompletionWithoutAPreparationIsInvalid`,
`TestRunForRequiresAFirstApplyAttemptsPreparation`,
`TestEveryPreparationPublisherDeclaresIt`,
`TestTheContractGuardRefusesAReceiptReaderThatStatesNoPreparation`.

### Converging an effect

Every attempt converges rather than acts: it observes the target, proves what
is this context's own, and performs only the difference between that and its
frozen request. An absent target is created. A target that is ours and already
equals the request reports `unchanged` and changes nothing. A target that is
ours and differs is converged only where its capability declares that
difference convergible, and otherwise fails naming the difference rather than
replacing what it cannot safely replace. A target that is not ours is foreign
and fails without exception. Identities a capability derives are deterministic,
and an identity a target already holds is offered back to the provider rather
than allocated again, so a repeated attempt addresses the same object instead
of colliding with it.

This is what makes a retry safe, and every retry in this contract depends on
it: a failed block is retried by repeating its operation, and a block resolved
from a partial realization is retried the same way. Each capability owns which
of its own differences are convergible. Its contract names groups of frozen
request fields and cites the replay rule that admits each group.

Held by: `TestEveryConvergibleFieldIsAFrozenRequestPath` and
`TestEveryContractReasonCitesAnExistingSection`.

### Resolving an unknown outcome

A lost response, required-log failure, or contradictory
observation moves the attempt effect state, block, and operation to durable
`unknown` unless positive evidence already proves completion or no effect. A
cancellation records the attempt `canceled` with its effect and block `unknown`
whatever it reported ([attempt outcomes](#attempt-outcomes)), so completion or
no effect is proved only by an outcome already recorded or a later resolution. A
dead executor records nothing and leaves its block `running`, which every later
invocation treats as `unknown` ([block transitions](#block-transitions)). Once
an attempt's outcome is decided, the records that state it are written under a
boundary the cancellation does not reach, because an interruption that recorded
nothing would leave its block durably `running`: unproved, so no later
operation may continue past, remove, or delete it until a new observation
resolves it, although the attempt had already proved its outcome. Cancellation
stops the next attempt from starting; it never suppresses the record of the
attempt that already ran. Resolving `unknown` is a read-only, capability-owned
observation against the frozen request, the verb it was frozen for and the
exact target identity. Before any resolution
observation—including local process, network, or remote probing—Bootwright must
restore the required operation logging boundary as defined below, durably
allocate the next resolution number for the exact unknown effect attempt, and
securely create its separate required resolution-attempt log. The resolution
identity and log path
are durable before observation begins. Failure at any of those steps performs
no observation and leaves the effect state, block, and operation unchanged. A
logging-boundary restoration or resolution-log creation failure sets or
preserves the durable log fault; a resolution-number allocation failure leaves
its prior log-fault value unchanged.

Resolution permits only the evidence-backed transitions of the
[resolution outcomes](#resolution-outcomes).

A partial realization is the ordinary outcome of an interrupted effect, and
resolving it to `failed` is what lets the context move: an `unknown` block
starts no retry, no dependent block, no removal effect and no deletion, so a
target that is provably this context's own and provably incomplete must not be
left there. What a capability accepts as partial is its own, under the rule of
[converging an effect](#converging-an-effect), and it is never a target it
cannot prove is ours: a foreign or unreadable observation stays `unknown`.

Resolution-log failure requests cancellation, preserves its identity without
reuse, and sets or preserves the durable log fault. It permits a transition
only when independent positive completion, no-effect or partial evidence is
durable; otherwise the unknown states remain unchanged. The log fault blocks
later work even after an evidence-backed transition.

While a block is `unknown`, Bootwright starts no first attempt, retry,
dependent block, destroy effect, or replacement operation. Confirmation,
authorization, manual state editing, elapsed time, and a dead prior executor
cannot resolve it. The resolution evidence and resulting transition must be
durable before execution continues.

A removal may perform that resolution itself, as its first step. Planning a
removal needs no resolution, because resolving a block never changes the
[set the operation owns](#continuation-and-removal), so the plan an operator
confirms is the plan either outcome produces. Performing one does: a removal
resolves every unproved effect it would take back, read-only and against the
frozen request, before it proves quiescence and before it registers anything of
its own. It records each resolution on the operation it replaces, so what was
proved survives whether or not the removal then goes on to register. Before its
first resolution it records a `failed` apply it replaces in the state that
apply's blocks give it, as a retry first records its apply `running`, so a
removal stopped between a resolution and the record of what it proved never
leaves a `failed` apply beside no block that
[accounts for it](#continuation-and-removal). A removal that still cannot prove
an effect registers nothing and refuses, naming each block it could not prove,
because an effect no observation resolves says nothing about what it owns.

An observation that proves nothing names why. The block's capability reads the
evidence that observation recorded, or its absence when it returned none, and
names the foreign object at the target with its identity and host, the target
it could not read with its host or endpoint, or the listener with nothing of
the target behind it, together with the remedy an operator applies before
repeating the verb. Evidence it reads as this request's, which none of the
verb's checks accept, names the check that decided: for an apply the realized
target's first difference from the frozen request, for a removal what keeps the
target from reading as this context's own, and either way the remedy is to
restore the target. A removal that supersedes an apply reads the apply's
blocks by the apply's observation and then by its own check
([resolution outcomes](#resolution-outcomes)), so it takes back a target its
check reads as this context's own, however that target drifted from the
apply's request, and refuses only a block neither reading proves, naming what
keeps the target from reading as this context's own and the removal's remedy.
Every capability answers through its port's `Unresolved` with the unknown's
closed cause and subject; one whose observations record no evidence that can
stay unknown says so with the spec section that states it, and the contract
suite refuses that claim once it drives the binding unknown. An observation
that read evidence it refuses returns that evidence, never a failure, so its
capability explains it. A resolution left unknown records it only to explain
its block in the refusal, status and diff: no later execution or probe is
handed it, so a block's previous evidence is the last of a known effect.
Evidence the capability cannot explain gets the general
reason that the observation proved neither the effect nor its absence, and an
unproved block no resolution has observed yet says that no observation has
read it. A resolution that leaves its block unknown records that reason in its
resolution log as `unresolved` and reports it with its remedy as
`engine.outcome-unknown`, naming the block, unless its
observation could not run at all, which reports why it did not, so the refusal
of a removal names every block it could not prove with why. A capability
returns an observation it could not make as its failure; the engine logs each
diagnostic of it as `observation-failed` and records the first on the
resolution record. `status` reports the same reason and remedy for each
`unknown` or `running` block of the current operation, read from the last
resolution of that block's last attempt: one whose observation could not run
reports its recorded failure, with the reason
`its observation could not run: <message>` and its remediation as the remedy,
before any capability reads its evidence, so a refusal and a later `status` agree. An undiagnosed failure
records none and keeps the capability's or the general reason. A resolution
that proves completion but cannot place what the block produced in custody
records no failure, since its observation ran: it refuses with custody's
failure and its block stays `unknown`. The reason changes no state: an explained
block stays `unknown` and admits no effect, no capability proves an outcome
outside the [resolution outcomes](#resolution-outcomes), and a removal is never
admitted over it. Once the operator removes the foreign object or restores the
target, repeating the verb observes the block again and goes on from what that
observation proves. Deleting the context with `--allow-orphans` instead
abandons whatever the block may own, and releases the context's host
reservations with it ([permanent deletion](contexts.md#permanent-deletion)).

### Residue of a run in flight

A partial, inconclusive or no-effect reading settles the block only when the
run that left it is proved stopped: its local execute tree ended, no remote
worker of the block still holds its lease
([process boundary](security.md#process-boundary)), and its attempt holds no
open native task intent. The runner's adapter job lock proves the local
adapter of that context and block stopped once no job of theirs holds it,
since the adapter and every process that inherits the lock hold it; a held
job its record cannot attribute proves nothing. A run no proof covers is not
stopped. A capability whose workers hold remote leases
declares it, and its observation reports a held lease as in flight. Lacking a
proof, the effect stays `unknown` with the in-flight cause naming the proof
that failed, the resolution log records `residue-in-flight`, and the remedy is
to wait until that run ends, then repeat the operation; a cause the capability
reported itself, such as a foreign or unanswered target, is kept. The
same-invocation retry (D146) starts only from a block this rule let settle
`failed`.

### Required-log faults

A required-log write failure is a sticky, durable operation fault: it sets
the operation record's `logFault` flag, and no later effect or retry starts
until the required private logging boundary is safely restored, even if
positive evidence resolves the affected block to `done` or `failed`. The
required logs are the operation log and each effect or resolution attempt log,
and failing to create, append to or finalize one is the fault; retained
adapter output is not a required log. The invocation meeting it admits
nothing further, requests cancellation of what is in flight, appends nothing
more to the failed log, records the flag under the boundary cancellation
does not reach, and returns `engine.log-unmaintained`, which names the
errno class of the write, never its text, and that apply and destroy are
refused while the log tree is not writable
(`TestALogFaultNamesItsCauseAndTheCanceledSteps`).

Restoration is proved, never assumed. While the faulted operation is the
context's current one, exactly these invocations restore it: any later
invocation that would observe, probe, register or start anything, and an
`apply` that [settles](#lifecycle-unit) over the unchanged input of that
operation once it is a completed apply, after re-proving the apply it decided
from. Each first reopens that operation's operation log under the exclusive
context lease and durably writes its opening record, and only then durably clears the
flag; the settling `apply` reports only after that. Nothing else clears it:
not elapsed time, a read, `status`, a `destroy` that settles, or a write to any
other log. A failure at either step preserves the flag and starts nothing.
A continuation performs the same reopening before any work whether or not the
flag is set, and a removal performs it for the operation it replaces before
resolving any of its effects; that reopening is the restoration a resolution
requires. Restoration permits new logging but never repairs, appends to, or
replaces the failed attempt log. Missing or truncated log detail is never
reconstructed, treated as operation evidence, or used to weaken the resolution
rules above.

## Continuation and removal

Continuation retries what failed and a removal takes back what an operation
owns; each leaf below states one rule set.

### Retry and admission

Continuation skips done blocks and retries failed blocks under their frozen
capability contracts, concurrently and each once per invocation: an invocation
never retries a block it failed itself, because the condition that failed it
has not been shown to have changed. A block that its own resolution, not an
attempt, left `failed` is one the invocation has not yet retried (D146). Go
owns ordering and lifecycle state and invokes capability ports under the
[Go/Ansible boundary](architecture.md#go-and-ansible-responsibility-boundary).

By default a failed attempt admits no further first attempt, although the selected failed
blocks the invocation has not yet retried are still retried, and the blocks
already running are waited for rather than abandoned: each records the outcome it proved, and stopping one
mid-effect would turn a provable outcome into an unproved one. The result names
every block that did not complete, in frozen plan order, because blocks run
together and which of them failed first is a race rather than a fact about the
environment. An attempt that ends `unknown` admits nothing further, first
attempts and retries alike, and waits for what is in flight; the invocation
never observes it, because its own attempt left it unproved. Cancellation also
admits nothing further, but unlike a failure it does not let running blocks
finish: it stops every running adapter, and each attempt it interrupts records
`canceled`, which leaves its effect `unknown` for the next verb's observation
([attempt outcomes](#attempt-outcomes)). The first interrupt cancels; there is
no draining stage, and a step whose frozen request declares a stop grace
(`termination.graceSeconds`) gets that grace before its kill, inside its run
deadline ([process boundary](security.md#process-boundary)); its attempt still
records `canceled`. Cancellation is never a pause. See [keep-going removal](#keep-going-removal) for the opt-in
destroy policy.

`apply --keep-going` continues after a recorded failure whose stop
confines it to its target. It uses the same graph, claim and Machine
failure domain as [keep-going removal](#keep-going-removal). Initial
admission and the proof of every unproved effect still precede new work.
An incomplete invocation reports its recorded steps and retains the
operation for continuation.
A default apply that stops on a proved target-confined failure also reports
the unstarted roots that satisfy its selected graph and failure fences.

### Removal ownership

Destroy is planned from the plan its apply froze, not from desired state and
not from what current code would derive from it. Every block a removal carries
keeps the identity, implementation, content digest and canonical request its
apply wrote, so a removal describes exactly the effects that exist rather than
the effects this executable would create today. An operation owns every block
it started, whatever stopped it: an effect permitted to begin is proved absent
only by its own inverse, so a block that completed, one that failed, and one
whose outcome was lost are owned alike, and only a block that never started is
not. A removal covers exactly that set and nothing the operation never started.
A failed physical installation's erase step is still covered, but when every
attempt of that installation refused before its installer booted, it wrote
nothing to the disks and, unless an earlier erase attempt may have written
them, the step freezes nothing to erase
([unbooted installations](#unbooted-installations)).
Ownership therefore does not move as an unproved block is resolved, because
resolution leaves it `done` or `failed` and the set already held both. An
incomplete apply that started no block, which is one still `running` or
`paused`, owns no effect, yet it is still the context's operation, which only
the exact input it froze could continue; its removal is therefore not a settled
verb but a removal that carries no block: it registers, performs no effect and
completes, which releases what the apply claimed and leaves the context at
rest. No other operation can leave nothing to remove: a completed apply owns
its whole frozen plan, which its removal covers whatever its blocks read, and a
`failed` or `unknown` apply holds the block that made it so or, where its
record [lags](#lifecycle-unit) behind them, blocks that are all `done`. A failed removal holds a block it has not proved gone,
whether the one that failed or the `running` one a retry start that failed
left, unless a
removal superseding it resolved that block `done` and stopped before recording
what it proved; its blocks are then all `done`, and the removal is
[finalized](#lifecycle-unit) rather than superseded. Records that say
otherwise contradict themselves, so a removal over them refuses before it
registers, reaches a host, or releases a binding the effects still on the host
need.

A completed apply owns its whole frozen plan, because it completed only once
every block of it was `done`, so its removal covers that whole plan even while
a block of it reads anything else, rather than removing only the `done` rest. A
lost block record reads back as `pending`, and a removal that skipped that
block would leave its effect in place and then release the binding it needs.
The removal resolves each unproved block of the plan by observation before it
registers, as it does an incomplete apply's, and takes back every other block
not `done` by its inverse, as it does a failed block of an incomplete apply. The apply's own record stays `done` whatever those resolutions
prove, so a removal that stops before it registers leaves the next one the
same whole plan. Every view of what that apply owns, the ownership and
realization `status` reports and the objects a lost frozen binding names, reads
the same set. The context's deletion stays available as the other exit,
which the repeated `apply`'s refusal and `status` name beside this removal. A
completed removal holding a block that is not `done` is refused by both
verbs, as the [lifecycle unit](#lifecycle-unit) states. An incomplete apply
and a failed removal are not held to this, because blocks that are not `done`
are legitimate in both.

A whole removal through the real Service, after a whole apply of the same
input, refuses before any removal while a Machine it must prove stopped runs
or answers unknown, reads a deferred Machine's power after the online
removals and before its removal, stops at that boundary when the read
answers unknown and resumes the finished online removals as done, and ends
with every step of the removal plan done. Held by:
`TestEveryCorpusRemovalPassesItsGates`,
`TestRemovalRefusesBeforeAnyEffectOnAnUnknownEntryProof` and
`TestRemovalStopsAtTheBoundaryOnAnUnknownHost`. They do not hold that the
phases alone order that read after the online removals: on every walked
input the plan's dependencies already order it.

### Contradictory records

A removal of an incomplete apply refuses instead where the apply's records
contradict what it started, with the completed-apply refusal's code, remedy
and timing. The refusal names the apply and each contradiction, per block in
frozen plan order and then the apply's own:

- a block that reads anything but `done` while a block that depends on it
  directly reads anything but `pending`, because a block starts only once
  every dependency is `done` and a `done` block never changes;
- a block with no block record beside an attempt or resolution record of its
  own, because a start publishes a block's record before any attempt record of
  it, so only a lost record leaves one;
- an apply recorded `failed` that holds a block that is not `done`, yet no
  `failed` or `unknown` block, because an apply records `failed` only once a
  block's record reads `failed`, a `failed` block changes only through a retry, which first records
  the apply `running`, and a `running` or `unknown` block changes only through
  a resolution, before which a continuation records the apply `running` and a
  removal records it in the state its blocks give it, which is `failed` only
  while another block is.

Each shows the records no longer say what the apply started, and a started
block whose record was lost reads back as `pending`, which a removal planned
from them would skip. An apply recorded `failed` whose blocks are all `done`
is none of them: its record [lags](#lifecycle-unit) behind its blocks, and its
removal takes back its whole frozen plan. Records that leave nothing to remove
although the apply's own state says it started a block answer first, with the refusal
of records that contradict themselves above. Only a file named exactly as an
attempt or resolution record is published counts; a staged file and the
operation logs are never evidence. A block's records are listed only for a
block without a block record and only to refuse: nothing listed is read,
adopted or written. A retry whose start published the block's `running`
record and then reported a failure leaves the apply `running` beside that
`running` block, because the invocation re-reads the record before it records
the apply ([precedence](#operation-state-precedence)). A `running` or
`unknown` block started and its outcome is unproved, so the removal resolves it
before it registers and counting it skips no effect. An `unknown` apply need
not hold an `unknown` block: a removal interrupted after resolving that block
and before recording the apply's new state leaves it `done` or `failed`, and
still owned. A lost record that leaves none of the three cannot be told from a
block that never started.

A continuation refuses, with the same code and remedy and before it restores
its operation's log, raises evidence or marks its operation `running`, where
its operation's records contradict what it started: a block with no block
record beside an attempt or resolution record of its own, whose start would
otherwise refuse only after the operation was marked. It names the operation
and each contradiction in frozen plan order. An apply recorded `failed` whose
blocks are all `done` is [finalized](#lifecycle-unit) rather than continued.
A continuation is not held to the other
contradictions above, because it removes nothing: a started block whose whole
directory was lost is started again, and its attempt
[converges](#converging-an-effect) what the lost one left.

Every refusal of records that contradict themselves points at
`bootwright status`, except those that name deleting the context, beside no
operation and over a completed destroy holding a block that is not `done`,
whose only exit it is, and the repeated `apply` over a completed apply holding
one, which names that deletion beside the destroy of its whole frozen plan
([lifecycle unit](#lifecycle-unit)). The
[`contradictions`](cli/output.md#lifecycle-and-status-results) of `status`
name what each of those refusals names over the context's records: each block
a completed operation does not show `done`, each contradiction of an incomplete apply
above and an incomplete apply that records a state only a started block
explains beside no block that started, each lost record of an incomplete
removal, beside no operation, each state no index accounts for, and an
operation whose frozen Secret binding the keyring no longer lists, whose
keyring listing fails as its reopen would, or whose keyring cannot be listed,
as below.

### Bindings of a removal

A fresh removal uses the secret material its apply bound, by reopening that
operation's own binding, or over a lineage the binding
[removal over a lineage](#removal-over-a-lineage) names, rather than binding
what the current declarations name.
The material that created an effect is the material that proves it gone, and a
declaration edited or rotated afterwards never silently changes which version a
removal presents; only the recorded
[access-credential rebind](#access-credential-rebind) changes it, for an
access credential alone.

One derivation, the transition's binding ledger, names every binding set a
transition reads from its decided plan: the bindings it reopens, those nothing
stands in for, those it reopens leniently, those its record names and those a
completed removal gives back; the bind, the lost-binding refusals, the rebind
and the release all read it (`TestBindingLedgerDerivesEveryBindingSetOnce`).

Every reader of bound Secret material, in the Ansible runner or in Go, that
cannot read the Secret or the part it needs refuses naming the
exact command that repeats its operation and so reopens its bindings: the
continuation the lifecycle handed the attempt, with `--context` and every
`--authorize` token its frozen plan consumes, or, when the attempt carries
none, `bootwright status --context <name>` and the command it names
(`TestABindingRefusalNamesTheCommandThatReopensIt`). A Go reader reads it
through `lifecycle.BoundMaterial` or `lifecycle.BoundPart`, which refuse so, or
names that remedy itself; a controller client's mirror trust anchor its apply
never bound is refused with the take-back instead
(`TestEveryGoReaderOfBoundMaterialNamesTheReopen`). A fresh removal that
cannot prove what its effects left behind names, after each effect's own
diagnostic, `bootwright destroy --context <name>` with the removal plan's
`--authorize` tokens.

Nothing stands in for a frozen binding. A continuation, or a fresh removal,
whose operation names a binding the context's keyring no longer lists refuses
`engine.binding-lost` before it is authorized, presented or confirmed, and before
it registers, probes, or releases any reservation or binding; a `--dry-run`
previewing that verb refuses the same way. A binding whose material the keyring
cannot read, as a missing or damaged part file leaves it, refuses the same way
when the verb reopens it, after confirmation and still before any of those: a
reopen that fails is a lost binding when the keyring reports the material
corrupt or undecryptable (`secret.store.corrupt`, `secret.store.crypto`) or a
listing that answers no longer names the binding, and any other failure is
reported as it failed. The one diagnostic names the operation and the state it
records, the binding, why the binding cannot be reopened and every object that
operation owns, and its remedy names the only exit, because Bootwright
supports no [restore](contexts.md#format-and-restore-boundary) of a keyring:
run `bootwright context delete --name <name> --purge --allow-orphans`, which
abandons those objects where they are.
One reading of the keyring's listing decides a verb, its `--dry-run` and
`status` alike: a listing that answers loses each frozen binding it no longer
names; one that fails reporting the material corrupt or undecryptable loses
the binding as its reopen would; and any other failing listing, such as
`secret.store.key-unavailable`, leaves the keyring unavailable, so the verb and
its `--dry-run` refuse with that failure before they are authorized,
presented or confirmed and before registration, its remedy the secret store's
own exit or the deletion below. A finalization and a verb that settles
reopen no binding, so neither refuses on its account: a removal whose blocks
are all `done` is acted on only by the `destroy` that finalizes it, so `status`
names no lost binding over it and offers that `destroy`. A binding an
operation names is released only by an invocation that moved the context on,
so a refusal whose binding was released after its decision was read re-reads
the context and reports that change instead. No re-binding of the current declarations,
substitution of other material, removal without the binding or release of
ownership inside the context exists, because none of them proves that the
material a verb presents is the material that created the effects; the
[access-credential rebind](#access-credential-rebind) reopens the binding it
replaces, so it is no exit from a lost one. `status`
names such an operation among its `contradictions`, in the refusal's words. It
reads a keyring listing that fails reporting the material corrupt or
undecryptable (`secret.store.corrupt`, `secret.store.crypto`) as the reopen
will, since every keyring session reads the same metadata and artifacts, and
names any other failing listing by its code. Over an apply whose blocks are
all `done` it offers `bootwright apply` first, which finalizes that apply
without reopening the binding, and then the deletion; over any other such
operation it offers that deletion as its only next step, never a verb that
would refuse with the same cause
(`TestBindingHealthAgreesAcrossStatusPlanAndBothVerbs`).

### Removal order and supersession

Destroy removes dependents before dependencies, so a removal inverts the
apply's dependency graph and not merely its order: every edge turns around and
a block waits on its own dependents, because what it provided stays in use
until they are gone. Narrowing a removal to the owned set drops the edges to
blocks outside that set. Both results are ordered by the one canonical rule
every plan obeys, so a frozen removal is rebuilt from its own record exactly as
it was written; the one exception is the
[pre-stop phase](#online-and-pre-stop-removal-order), which runs the inverses of
the blocks that opted into it ahead of dependency order.

A fresh removal may supersede any apply that has not completed, and a failed
destroy, which is removed over what it has not yet proved gone and is never
continued. A replacement also counts as already removed each block that a removal of the
same `source`, which it replaces, recorded `done` and that no nearer removal
carries. An apply
qualifies however it stopped, because the set it owns is the same at a
boundary, at a failure, and at an interruption.
A removal resolves unproved effects first by the apply or removal
[check](#resolution-outcomes). It refuses if a proof fails unless
[keep-going removal](#keep-going-removal) permits deferral. A continuation of an apply still
resolves by the apply's check. A running, paused or unknown removal is
continued rather than replaced, because a removal that lost an outcome is
resolved by repeating itself, except under a relaxation its plan does not
hold, an [erase](#erase-relaxation) or an [abandonment](#abandoned-removal). A continuation runs a repaired adapter when the
repair leaves every frozen block the same; replacement is the road out of any
other repair, because a continuation stays frozen to its blocks and execution
closure while a fresh operation runs under the current ones.

### Re-proof under the lock

Every transition is decided from durable state read under the shared root lock and
performs its effects under the exclusive context lease. Under that lease, before
it does anything, it re-proves that the context still holds exactly the state
it was planned from: the same current operation, or still none; the same
operation record, every field of it; the same frozen plan, whose digest is the
one that record carries; and the same block records, state and attempt count
alike, since a retry that failed again leaves its block's state as it found
it. Anything else means another invocation advanced the context in between, so
the plan that was presented and confirmed may no longer describe what the
context owns, and the transition refuses `engine.plan-moved` rather than
applying it. A removal re-proves it before it resolves, proves quiescence or
registers; a continuation before it registers; a
[finalization](#lifecycle-unit) before it records, releases or projects; a
completed removal, against the records its completion left, before it
publishes pristine evidence; a destroy of a context holding no operation
before it releases what an interrupted registration left; and a fresh apply
both before it claims its operation directory, raises its evidence and binds a
Secret, and again before it claims a controller host, reserves anything or
registers. A continuation and a fresh apply each re-prove it together with the
input revision the context holds: a continuation against
those its operation froze, and a fresh apply against those its plan was
compiled from, so it never registers a plan under an input it was not compiled
from.

Destroy retains evidence until positive removal or positive absence is durable,
or until an [abandoned removal](#abandoned-removal) records the step abandoned.
A `destroy` takes no apply stage selection; its `--from-stage` names a
[floor](#staged-destroy).

### Removal over a lineage

An apply that names a predecessor is the head of a lineage, and one `destroy`
takes the whole lineage back. The owned set is what the
[ownership fold](#step-life) answers the lineage owns, which leaves out what a
restored staged destroy took back. The removal plan is the inverse of the
lineage's plan, each prerequisite folded into a dependency, so an added
instance or sign-on retires before the blocks of its cluster; the sign-on
block retires offline with its cluster's hosts in that one destroy. The
removal names the head as its source and resolves each unproved block into
the records of the apply that owns it before it registers. A failed removal is
replaced by a fresh one over what it has not removed, as for one apply, and
every apply of the lineage was admitted with the room of this removal and of
one such replacement ([operation-area admission](contexts.md#operation-area-admission)). No
whole removal is sourced at an apply other than the head. A staged destroy
at the `add-ons` floor takes back add-on instance steps while their cluster
keeps running only once its online removal is re-enabled
([add-on retirement](add-ons.md#retirement)); until then such a destroy
refuses, naming the holder. A predecessor record the store lost refuses
the removal, as a lost frozen plan does.

The removal presents each step one Secret binding: the one the apply that
created the step froze, the root, an [additive](#additive-apply) or
[restoring](#restoring-apply) apply or the apply after a preparation, and none
where that apply froze none; each as an [access-credential rebind](#access-credential-rebind) of a removal
or restore since replaced it, which that operation records as `rebound`, a
fresh removal beside the replacements of the removals it replaces. It
reopens only the lineage's binding and those presenting a step of its plan
or a Machine it keeps, so a binding that only steps taken back again present
is never reopened, and its `bindings` are those and every binding its
`rebound` issued. Each step's attempt, resolution and quiescence probe, the
host keys of its claims, `status`, `diff --observe`, the start-power reading
and the sign-on of a kept cluster read the binding that presents that step,
and every power reading or drive of a Machine, whichever step runs it,
presents that Machine's own. A step presented another binding than the
lineage's whose capability reads bound material only in its own apply
attempts, as every added step's does, gets that binding only while the keyring
still lists it: the removal neither freezes nor records it on that step's
account, a lost one refuses nothing and `status` names none, and the holds
still keep it. A rebind may name only Secrets those bindings
hold. Its completion releases the bindings of every member of the lineage.
An [administrator credential update](cli/cluster-admin-credentials.md#grafana-administrator-password)
reads the binding that presents its login step and replaces it in the record
that issued it: the `bindings` of the apply that froze it, or the `bindings`
and `rebound` of the removal or restore whose rebind issued it, so every
later reader and removal finds the new binding by the rule above.

## Dead ends

A stop either names a working exit or is one of the two kinds below.

### Accepted terminals

A stop whose every exit deletes the context leaves records that cannot
continue as they are, so deleting the context is its only exit. The table
lists every such stop of the [stop catalog](cli/stops.md); it is generated
from the composed catalog and held equal to it by
`TestTheDeadEndTablesAreTheCatalogs`, so a new such stop fails the build until
it is listed here. A state with no working exit
that is not a row here is a defect.

| Stop | The standing it leaves | Its exit |
| --- | --- | --- |
| `ceph.proof-mismatch` | the proof of an earlier Ceph block names another request, operation or host set than the block that reads it | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `ceph.records-missing` | a Ceph block holds no original apply, identity or proof that its operation needs, or holds an ambiguous one | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `destroy.records-missing` | a completed destroy records no completion for blocks it froze, so nothing proves their effects removed | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `discovery.records-missing` | the records a disk discovery builds on hold no inventory, proof or identity the block names | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.binding-lost` | a Secret binding the operation froze is lost, so its material cannot be lent again | delete the context with bootwright context delete --name <context> --purge --allow-orphans, which abandons what it named |
| `engine.records-contradict` | an incomplete operation holds records that contradict what it started | read the records with bootwright status --context <context>; a fresh destroy naming one --authorize relaxation or --unregistered acknowledgement that the unfinished steps of an incomplete destroy admit and its plan does not hold replaces it, and otherwise the only exit is to delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.records-damaged` | the context's operation records do not form the lineage or removal the operation needs | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `engine.unindexed-records` | the context holds operation records or evidence its index names no operation for | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `erase.evidence-mismatch` | an erase receipt or waiver names another machine, MAC set or preparation than the records froze | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `erase.records-missing` | the original apply or removal records the physical erase rests on are missing or do not prove it | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `firewall.records-missing` | the host firewall block names no apply its evidence came from | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `install.records-missing` | the apply records no longer prove the installation, publication or discovery a later step depends on | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `libvirt.records-missing` | the applied revision places no libvirt profile under a machine whose evidence it holds | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.plan-mismatch` | the frozen plan the context holds is not the plan its operation recorded | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.record-invalid` | an operation record of the context, or the record this build was to write, carries trailing data, is over its bound or is not valid | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |
| `operations.record-missing` | an operation the context names has no durable record to read | delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine |

### Defect stops

A stop with Recovery `none` has no recovery command and is never an
accepted terminal; its remedy names an external action or defect to report.

#### Defect codes A through M

| Stop | What stopped |
| --- | --- |
| `addon.addition-undecodable` | an add-on instance added to a completed apply froze a request this build cannot read, so nothing was added |
| `addon.facts-unavailable` | the add-on capability was built without the cluster facts its plan reads, so nothing was planned |
| `artifact.context-invalid` | the context identity the managed artifact servers are derived under is not usable, so nothing was planned |
| `baremetal.request-invalid` | a plan reached the physical Machine capability without compiled state, or a request it composed breaks its bounds or its shape, so no adapter ran |
| `baremetal.unconfigured` | the physical Machine capability runs without its adapter |
| `ceph.request-invalid` | a Ceph request, its frozen identity or its planning state breaks its bounds or its shape, so no adapter ran |
| `ceph.unconfigured` | a Ceph capability runs without an adapter, a proof reader or a bound Secret it needs |
| `ceph.unhealthy` | a warning: a read-only Ceph observation reported a health check naming a pool or filesystem |
| `ceph.unready` | a warning: a read-only Ceph observation completed with checks that kept the block from ready |
| `clients.evidence-unencodable` | the controller prerequisites evidence cannot be written within its bounds after the stage ran |
| `clients.plan-defect` | the controller prerequisites capability is planned without compiled desired state or without the Machine its block names, so nothing ran |
| `clients.publication-missing` | the controller prerequisites block runs without the stage capability that publishes its clients, so nothing ran |
| `clusterobjects.identity-unavailable` | the apply that owns the cluster objects named no ownership identity, so no adapter ran |
| `clusterobjects.operation-unsupported` | a cluster object run was asked for an operation other than apply, observe or destroy, so no adapter ran |
| `destroy.inverse-unstated` | a removal step declares an effect outside the closed sets or with no disposition, takes no action of its own while it leaves with the steps that remove its hosts, or takes no action beside an effect it performs or removes, so nothing was registered |
| `destroy.machines-left-running` | a warning that a destroy started Machines for a hosted removal and completed without stopping them again |
| `discovery.records-conflict` | more than one owned disk inventory competes for one Machine |
| `discovery.records-mismatch` | a recorded disk inventory or attempt names another Machine, request or execution than the block froze |
| `discovery.request-invalid` | the frozen disk discovery request names something its adapter cannot run, so no adapter ran |
| `discovery.unconfigured` | disk discovery runs without compiled state or one of the readers and sources it depends on |
| `engine.power-undeclared` | an engine path asked to start a machine its step's column does not need on |
| `engine.produced-name-invalid` | a block offered produced material under an invalid, repeated or undeclared name, or with no identity, so custody kept none of it |
| `engine.request-defect` | a capability declared or requested something the engine refuses to compose |
| `erase.unconfigured` | the physical erase capability runs without compiled state or a collaborator it needs |
| `firewall.request-invalid` | the host firewall request a plan composed breaks its bounds or its shape, so no adapter ran |
| `firewall.unconfigured` | the host firewall capability runs without its adapter |
| `hardware.desired-state-missing` | the machine hardware capability was asked to plan without compiled desired state |
| `hardware.removal-evidence-unencoded` | the evidence of the machine hardware removal could not be encoded |
| `hardware.request-mismatch` | the frozen machine hardware request names another Machine than its block, so no adapter ran |
| `hardware.unconfigured` | the machine hardware capability runs without its adapter |
| `install.unconfigured` | the installation capability runs without a compiled state, reader or adapter it needs |
| `kubevirt.access-uncustodied` | the access of a host cluster was asked for outside an operation that holds its custody, so none was lent |
| `kubevirt.evidence-unencodable` | evidence or a pin the KubeVirt capability composed cannot be encoded |
| `kubevirt.ownership-unavailable` | the operation that owns a KubeVirt machine's VirtualMachine is not known to its run, so no adapter ran |
| `kubevirt.plan-without-state` | the KubeVirt capability was asked to plan without compiled desired state |
| `kubevirt.unconfigured` | the KubeVirt capability runs without its adapter, so nothing ran |
| `lend.undeclared` | a capability reads bound material its block does not declare for that read, so the engine lends it nothing |
| `libvirt.network-shadowed` | a warning: a libvirt host apply admitted a main-table route broader than a managed network's |
| `libvirt.request-invalid` | a plan reached the libvirt capability without compiled state, or a request it composed breaks its shape or its bounds, so no adapter ran |
| `libvirt.unconfigured` | a libvirt capability runs without its adapter |
| `lifecycle.power-intent-taken-over` | a warning: a step needed on a machine another operation's open power intent names, read it off, and took the intent over, so this operation returns it off, or keeps it on when its step keeps that machine on |
| `logs.records-unreadable` | a warning: a record of the operation could not be read, so its logs are shown without the block order, verb or state the records give |
| `logs.truncated` | a warning: an attempt's retained output was cut short at its bound, so it holds less than the adapter printed |
| `mirror.planning-input-missing` | the mirror capability was built without an input its plan reads, so it planned nothing |
| `mirror.unconfigured` | the mirror capability runs without an adapter or helper it needs, so no adapter ran |

#### Defect codes N through Z

| Stop | What stopped |
| --- | --- |
| `openshift.adapter-unconfigured` | the OpenShift cluster capability runs without an adapter or reader it needs, so nothing began |
| `openshift.plan-state-missing` | an OpenShift cluster capability was asked to plan without the compiled desired state |
| `openshift.request-invalid` | the frozen request of an OpenShift cluster block breaks its bounds or its shape, so no adapter ran |
| `operations.defect` | the operation store was driven against a precondition its contract states, so the call recorded nothing |
| `oshostname.request-invalid` | the provided OS hostname request is invalid, so no adapter ran |
| `osregistration.request-invalid` | the provided registration request is invalid, so no adapter ran |
| `osselinux.request-invalid` | the SELinux request is invalid; nothing ran |
| `ostime.request-invalid` | the provided time synchronization request is invalid, so no adapter ran |
| `osupdate.request-invalid` | the provided OS update request is invalid, so no adapter ran |
| `plan.capability-defect` | a capability planned a block it may not plan |
| `plan.capability-missing` | no lifecycle capability of this build plans the selected state |
| `plan.power-conflict` | one step of a plan needs a Machine on and another needs it off in no frozen order, so nothing was registered |
| `prepare.unsupported` | this executable registers no preparation for the requested owner |
| `records.evidence-unreadable` | the evidence an adapter returned is empty, unbounded or not the one shape its capability declares |
| `records.plan-invalid` | a lifecycle plan, lineage or block breaks the shape or the bounds a plan holds, so nothing ran |
| `records.request-unwritable` | a request a plan composed cannot be frozen into its canonical bytes, so nothing ran |
| `records.state-unrecognized` | a lifecycle record, number or identity holds a value this build does not recognize |
| `runner.request-invalid` | the frozen adapter request names something the runner refuses to run, so no adapter ran |
| `runner.unsupported-platform` | lifecycle adapters run only on Linux on amd64 |
| `service.password-file-failed` | the password file a service authenticates its clients with could not be derived from its credential |
| `service.request-invalid` | the plan input a managed service is derived from is not usable, so nothing was planned |
| `service.unconfigured` | the managed service capability runs without an adapter or a certificate check it needs |

## Removal model

A removal is a `destroy`, whole or [staged](#staged-destroy). This section
states, as tables, what one removes, in what order, the gates it passes, which
kept Machines a staged destroy admits, where each end of it leads and how
each modifier of the command behaves; the sections it links own the rules
behind each row.

### What is removed

- **Owned set.** A removal covers what the context owns: the covered set
  [the fold](#step-life) gives every reader of the lineage, which holds each
  block an apply started, whatever its outcome, and no block that never
  started ([removal ownership](#removal-ownership)).
- **Scope.** A whole destroy's scope is the owned set; a staged destroy's is
  its floor's seeds closed under their dependents and consumers
  ([Scope and Clusters](#staged-destroy)).
- **Taken back.** A staged destroy takes back its scope, the never-started
  steps and what the staged destroys it `replaces` took back
  ([staged destroy](#staged-destroy)); a whole destroy leaves out what those
  proved gone ([Widening](#staged-destroy)).

### Order

The removal runs the inverse of the frozen apply graph, dependents before
dependencies, in the phases a capability opts its own blocks into: online and
pre-stop removals while their Machines run, then Machine quiescence and
power, then the rest
([online and pre-stop order](#online-and-pre-stop-removal-order),
[quiescence before removal](#quiescence-before-removal)). A replaced removal
is resolved and superseded in that order too
([removal order and supersession](#removal-order-and-supersession)).

### Gates

Each gate runs before the first effect it guards, in this order; a refusal
before registration registers nothing. Each stop's catalog row names its
remedy.

| Gate | When it runs | What it reads | Stop |
| --- | --- | --- | --- |
| Leaves-with containment | at the decision under the shared lock, preview included, for a fresh staged destroy or a widening to a floor | each frozen inverse's `leavesWith` against the staged plan | [`destroy.stage-keeps-host`](cli/stops.md#staged-destroy-decisions) |
| Frozen inverse | at every decision that removes something, preview included | the inverse this build plans against the frozen one: `leavesWith`, covers, needs, survivors, effects, basis and unread, phase, the frozen order and its inverted edges, replay safety and relaxed parts | [`destroy.inverse-moved`](cli/stops.md#decisions) |
| Kept contracts | at the decision of a continuation, preview included, and at each attempt before its effect | the kept-hosts and root-reset contract fingerprints against the operation's recorded contracts | [`engine.other-build`](cli/stops.md#decisions) |
| Binding reopen | after confirmation, before the exclusive lock; the preview only checks the listing | each Secret binding the removal presents ([bindings of a removal](#bindings-of-a-removal)) | [`engine.binding-lost`](cli/stops.md#decisions) |
| Surviving consumers | under the exclusive lock at the start of every invocation, continuation included, and again in each quiescence proof; in a `--keep-going` preview | the survivors each removal phase froze, [consumer edges](#consumer-edges) of both kinds included | [`destroy.consumer-survives`](cli/stops.md#execution-and-removal) |
| Kept power targets | every invocation of a staged destroy, under the exclusive lock, before the proofs below ([Kept power targets](#staged-destroy)) | `stage.keptPower` and each Machine's power through its holder's records | [`destroy.in-use`](cli/stops.md#execution-and-removal), [`destroy.kept-host-stopped`](cli/stops.md#staged-destroy-decisions) |
| Re-proof under the lock | under the exclusive lock, before the proofs below; a continuation at its registration ([re-proof under the lock](#re-proof-under-the-lock)) | the index, the operation, the frozen plan digest and block states | [`engine.plan-moved`](cli/stops.md#secret-updates) |
| Unproved-effects proof | under the exclusive lock, before registration, for a fresh destroy or a widening, and for a continuation whose record defers source proofs ([resolving an unknown outcome](#resolving-an-unknown-outcome), [keep-going removal](#keep-going-removal)) | each unproved block of the lineage, observed read-only | [`destroy.unproved-effects`](cli/stops.md#execution-and-removal) |
| Start access | under the exclusive lock after the proof above, for every invocation, continuation included | first access to each Machine an unfinished inverse connects to, but an abandoned one or one whose source proof is deferred | [`destroy.access-unproved`](cli/stops.md#execution-and-removal) |
| Quiescence | under the exclusive lock after start access, for a fresh destroy or a widening, and again during the run at the online and pre-stop boundaries ([quiescence before removal](#quiescence-before-removal)) | each capability's live quiescence probe | [`destroy.in-use`](cli/stops.md#execution-and-removal) or the capability's own stop |

A preview runs neither the proofs under the exclusive lock nor the quiescence
probes; it reports them deferred ([previewing a decision](#previewing-a-decision)).

### Kept-host admission

A staged destroy answers for each scoped or never-started step that runs on a
managed Machine it keeps, by the step's `onKept` mode and the first row that
matches. The mode is derived from the step's kept declaration and facts
([capability contract](#capability-contract)) and frozen in the plan; a
continuation whose executable derives another mode refuses
`destroy.inverse-moved`. Virtual is a Machine its own step deletes
(`lifecycle.MachineDeletion`); released is a physical Machine whose own step,
which only releases its claim (`lifecycle.MachineRelease`), is in the scope;
physical is any other Machine, physical, provided or bootstrap. A virtual
Machine the scope deletes is no kept Machine. The
[generated table of kept and released modes](deferred/staged-destroy.md#kept-and-released-modes)
lists the mode of every binding over the corpus.

| `onKept` | Machine kind | Other kept steps on it | Result | Stop |
| --- | --- | --- | --- | --- |
| `untouched` | any | any | taken back contacting no host, no power target | none |
| `records`, `blank` or `online` | released, every one | any | taken back as a whole destroy takes it back; the claim holds `releasing` | `destroy.stage-keeps-host` when its record answer for released hosts refuses |
| `online` | virtual or physical | the scope deletes or releases another of its hosts, or keeps a step it depends on whose mode is also `online` | refused | `destroy.stage-keeps-host` ([B1895](milestones/m2.md#b1895)) |
| `online` | virtual or physical | any | admitted when its records are complete, frozen as `keptHosts`, power `on`; refused when its record answer refuses | `destroy.stage-keeps-host` when refused |
| `records` | virtual or physical | any | admitted when its records are complete, frozen as `keptHosts`, power `off` | none |
| `blank`, or `records` whose record answer refuses kept hosts | virtual, each offering `lifecycle.RootDiskReset` | none but its own Machine step | admitted when its record answer admits them blanked, frozen as `blanks`, an impact each and `data-loss` | none |
| `blank`, or `records` whose record answer refuses kept hosts | virtual | one, no reset, or its record answer refuses them blanked too | refused | `destroy.stage-keeps-host` |
| `blank`, or `records` whose record answer refuses kept hosts | physical | any | refused | `destroy.stage-keeps-host` |
| `with-cluster`, or an `online` step whose contract retires offline when the scope takes back a step it depends on that shares its hosts and does not | each frozen in the `keptHosts` of a step it depends on | any | taken back with that step | none |
| `refuses`, a `with-cluster` step not frozen in a kept step it depends on, or a `records`, `blank` or `online` step that names not each such Machine | virtual or physical | any | refused, naming the holder or physical claim that keeps the Machine | `destroy.stage-keeps-host` |
| any other than `untouched`, `records`, `blank` or `online` | released, every one | any | taken back as a whole destroy takes it back, a `lifecycle.DiskRereading` step only when its records prove it read their disks | `destroy.stage-keeps-host` for a rereading step without that proof |

A record answer (`lifecycle.KeptHostAnswerer`, `admitted` or `refused`) is
asked only where the mode asks for it (`records`, `blank` and `online`, for
kept, blanked and released hosts) and only narrows: it never admits a step the
mode refuses.

`onReleased` is the plan's static coverage verdict for the step's effect on a
released host, not an admission rule: a staged destroy whose scope releases
every host of a step admits it from the record answer for released hosts
(`records`, `blank` and `online`) or the disk reread answer (any other mode),
whatever `onReleased` says. Over the whole removals of the corpus, the one table
row frozen `refuses` on release is the host firewall (`os-host-firewall-v1`) of
the physical hosts of the `env-ha-shape` and `physical-tiebreaker-signon`
inputs: it has no answer, so it settles on released hosts. A staged plan that
keeps a retiring step's hosts freezes `refuses` on release more widely, since
its subset holds no Machine block to meet the step's need. Reading `refuses` as a refusal
would be stricter than the table above, and is not delivered.

Its power is then frozen in `stage.keptPower`: a Machine needed both `off` and
`on` refuses `destroy.stage-keeps-host`, one needed `on` with no managed power
step is frozen `reachable`, and one needed `off` with none refuses
([Kept power targets](#staged-destroy)). Held by:
`TestAProvidedMachinesRetainOnlyStepsAreTakenBackUntouched`,
`TestARecordAnswerOnlyNarrowsTheKeptMode`,
`TestEachKeptModeConformsOnTheEmulatedArms`.

### Exits

Each end of a removal leads to the commands the row that owns it admits.

| End | Owning row |
| --- | --- |
| whole destroy done | [no operation, or completed destroy](#state-machine) |
| staged destroy done | [staged destroy done (trimmed)](#state-machine) |
| whole destroy running, paused, failed or unknown | [destroy running, destroy paused, destroy failed and destroy unknown](#state-machine), a deferred source proof [keep-going removal](#keep-going-removal) and [abandoned removal](#abandoned-removal) |
| staged destroy running, paused, unknown or failed | [staged destroy running, paused, unknown or failed](#state-machine) |
| stopped `engine.binding-lost` | [bindings of a removal](#bindings-of-a-removal) |
| records no index accounts for, or a completed destroy holding a block that is not `done` | [their rows](#state-machine) |

### Destroy modifiers

Each cell names every outcome a `destroy` carrying the modifier, and otherwise
plain, reaches over the durable states its column covers, through its
preview and the destroy alike: `admits` where the modifier refuses nothing
and the row decides as without it, `refuses` with the stop. An `erase=`,
`abandon=` or `--unregistered` token names the Machine of a step the destroy
removes; over no operation or a completed destroy, which remove nothing,
each refuses `authorize.unneeded`. A
`--from-stage` refusal follows from its [scope](#staged-destroy) and the state
machine row. The `--clusters` row reaches each column's states over two
clusters.

| Modifier | No operation or completed destroy | Apply unfinished | Apply done | Whole destroy unfinished | Staged destroy unfinished | Trimmed |
| --- | --- | --- | --- | --- | --- | --- |
| `--from-stage <floor>` | admits | admits or refuses `destroy.stage-keeps-unfinished` | admits or refuses `destroy.stage-keeps-unfinished` | refuses `destroy.stage-changed` | admits or refuses `destroy.stage-changed` | admits |
| `--from-stage <floor> --clusters <names>` | admits | admits or refuses `destroy.stage-keeps-unfinished` | admits or refuses `destroy.stage-keeps-unfinished` | refuses `destroy.stage-changed` | admits or refuses `destroy.stage-changed` | admits |
| `--object <Kind/name>` | admits | admits or refuses `engine.input-invalid` | admits | refuses `destroy.stage-changed` | refuses `destroy.stage-changed` | admits or refuses `engine.input-invalid` |
| `--keep-going` | admits | admits | admits | admits | admits | admits |
| `--authorize erase=<machine>:<method>` | refuses `authorize.unneeded` | admits | admits | admits | admits | admits |
| `--authorize abandon=<machine>` | refuses `authorize.unneeded` | admits | admits | admits | refuses `engine.input-invalid` | admits |
| `--unregistered <machines>` | refuses `authorize.unneeded` | admits | admits | admits | admits | admits |
| `--dry-run` | admits | admits | admits | admits | admits | admits |

An `--object` refusal follows from its [seeds](#staged-destroy): an object
with no owned step, unstarted or taken back, refuses `engine.input-invalid`.
Beside `--from-stage`: `--clusters` without it, `--object` with it or with
`--clusters`, and `abandon=` or `powered-off=` with either refuse
`engine.input-invalid` before any state is read, and `abandon=` or
`powered-off=` over an unfinished staged destroy refuse it before its
replacement is planned; `--keep-going` decides as the
stage alone; `erase=` and `--unregistered` refuse what the stage alone
refuses, refuse `authorize.unneeded` where the staged destroy removes
nothing, and otherwise admit. Held by:
`TestTheDestroyModifiersMatrixMatchesTheCode`,
`TestAModifierBesideAStageDecidesAsTheStage`.

## Staged destroy

`destroy --from-stage <floor>` takes back one stage, `substrates`, `machines`,
`clusters` or `add-ons`, and every stage built on it, and the context rests
trimmed. It is a destroy whose `source` is the lineage head apply, completed or
not, and whose record carries `stage`: the floor and the cumulative taken-back
set, its own scope with what every staged destroy it `replaces` took back.

- **Scope.** The seeds are the steps the context owns at or above the floor;
  the scope adds every owned step that depends on one or consumes its produced
  output. Before anything registers it refuses `destroy.stage-below-floor` when
  the scope reaches a step below the floor, naming the lower floor that takes it
  back, or the whole destroy at an infrastructure service;
  `destroy.stage-keeps-unfinished` when a kept step is not `done`; and
  `destroy.stage-keeps-host` when a scoped step, or one the lineage never
  started, which it also takes back, runs on a Machine the scope keeps (any
  Machine a step of this context names, a substrate machine or the hardware
  or enrollment step of a physical, provided or bootstrap Machine, whose
  deletion step is outside the scope) and the
  [kept-host admission](#kept-host-admission) refuses it. A step runs on (its
  placement) its own Machine when it is a Machine step, each Machine step it
  depends on, its `runs-on` and `node-of` hosts (`lifecycle.Facts`), and the placement of each cluster or add-on step
  it depends on that shares a cluster owner with it
  (`reconciliation.ClusterOwners`; a step with no owner shares every one). A
  cluster or add-on step of another cluster is one it uses: an add-on lands
  on its own cluster's nodes and uses the Ceph hosts of its consumer. Its
  reach follows every such dependency whatever its owner; reach decides
  [power](#power-before-a-new-apply-or-destroy), placement the kept-host
  proof. Both are frozen in the step's [apply host column](#apply-host-column)
  and read from it, never walked again. Any other dependency, an infrastructure service such as DNS, NTP, a
  proxy or an artifact server, or a substrate, and what a Machine it depends
  on depends on, such as a KubeVirt node's host cluster or a nested guest's
  host, is one it uses: its Machines stay kept, untouched and no power
  target. Every frozen leaves-with names a scoped step. Held by:
  `TestAnAddonOfAKeptInstallationRunsOnItsNodes`,
  `TestPlacementAndReachMatchTheirGolden`,
  `TestAStagedDestroyTakesBackAnInstallationWhateverItsServicesRunOn`.
- **Clusters.** `--clusters <list>`, only with the `machines`, `clusters` or
  `add-ons` floor, keeps as seeds only the steps whose frozen cluster
  ownership names a listed cluster; a step two clusters own, such as Ceph
  replication, is one when either is named, since removing either end takes
  it back. At the `machines` floor it also seeds each Machine step whose
  frozen owners are all listed, so the nodes only those clusters own are
  released or deleted with their installation, which is taken back on
  released nodes after a boot too (OD18, D293); a kept step that lands on
  such a Machine, as a Ceph host step on a converged node, refuses
  `destroy.stage-keeps-host` naming it
  (`TestOneClustersTakeBackReleasesTheNodesOnlyItOwns`,
  `TestOneClustersTakeBackRefusesARunningOrConvergedNode`).
- **Exits.** A `destroy.stage-keeps-host` refusal also names the least harmful
  take-back the records admit: the engine plans each floor, alone and narrowed
  to the clusters the refused seeds belong to, and the objects of the refused
  seeds together and each alone, keeps those whose scope holds every refused
  seed, and ranks them by impact (none, release, withdraw, erase, read
  from the removal plan the destroy would freeze over the same records and
  relaxations; a candidate whose removal cannot be planned is dropped), then
  an object seed before a floor
  (`TestTheExitSearchOffersObjectSeedsFirstWithinOneImpact`), then by step
  count, printing the `--dry-run` command, the count and the first
  three impacts. A step whose `data-loss` comes only from a
   [withdrawal of access](#custody-follows-its-effect) ranks withdraw and reads
   "the removal of <step> withdraws access to <block>/<output>; it needs
   data-loss" (`TestTheExitImpactNamesAWithdrawalOfAccess`). When none holds them all, a
  higher floor of the same clusters that is admitted is named first, then the
  refused command (B1895). The real destroy proves everything again
  (`TestAKeptPhysicalNodeRefusalNamesTheClustersOwnTakeBack`). The closure
  and every proof above then hold unchanged. A scoped step only unnamed
  clusters own, such as an add-on of a kept OpenShift cluster consuming a
  named Ceph cluster, refuses `destroy.stage-other-cluster`, naming it and the
  command that names its cluster too, and a kept unfinished step's
  `destroy.stage-keeps-unfinished` also offers naming its cluster. A name no
  apply of the lineage owns a step of, a name whose cluster holds no step at
  or above the floor, and a frozen plan holding a cluster child with no
  cluster ownership, which a scoped apply over it also refuses, each refuse
  `engine.input-invalid`. The kept-host proof checks only the never-started
  steps the named clusters' closure over the lineage plan reaches, so another
  cluster's never-started step freezes no power target; the taken-back set
  still holds every step the lineage never started, as the fold requires, so
  a restore re-creates it. Under the
  [power entry rule](#power-before-a-new-apply-or-destroy) that restore
  proves off each kept managed Machine a step it re-creates runs on, whether
  or not that step ever started and whichever staged destroy took it back,
  and refuses `lifecycle.start-power` naming a running one
  (`TestANarrowedStagedDestroyLeavesAnotherClustersNeverStartedSteps`). The
  record freezes them in
  `stage.clusters`, part of its floor
  (`TestAStagedDestroyNarrowedToAClusterKeepsTheOtherCluster`).
- **Objects.** `destroy --object <Kind/name>[,<Kind/name>...]`, beside
  neither `--from-stage` nor `--clusters`, seeds instead every step the
  context owns whose frozen kind and object are named, at or above the
  `infrastructure-services` stage, which only an object seed reaches; the
  scope, the closure and every proof above hold unchanged, and the
  below-floor rule reads the lowest stage among the seeded steps. The kind is
  the API kind the plan names before each step's object, such as
  `Machine/<name>` for a Machine's own steps, `OpenShiftCluster/<name>`,
  `CephCluster/<name>`, `ClusterAddonBinding/<cluster>.<package>` or
  `ArtifactServer/<name>`. An object refuses `engine.input-invalid`, naming
  it, when no step of it this context owns is at or above that stage, or
  when it names a `controller` step or a hardware claim or enrollment step,
  which no staged destroy takes back. A Machine seed takes back its install
  closure and keeps the cluster's other nodes as kept power targets
  (`TestAnObjectSeedTakesBackOneMachinesInstallClosure`); a Ceph host seed
  reaches its serving cluster and refuses `destroy.stage-keeps-host` with
  its teardown's reason, and a service seed takes back every consumer built
  on it, refusing `destroy.stage-below-floor` for a controller consumer
  (`TestAnObjectSeedOfACephHostRefusesWithTheServingClusterReason`,
  `TestAServiceSeedTakesBackEveryStepBuiltOnIt`). The record freezes them in
  `stage.objects` in place of `stage.floor`
  (`TestAnObjectSeedTakesBackItsStepsAndWhatDependsOnThem`,
  `TestTheStageRecordValidatesExactlyOneSeedForm`), and a restore re-creates
  the cumulative set
  (`TestARestoreAfterObjectSeedsRecreatesTheCumulativeSet`).
- **Kept power targets.** The record freezes in `stage.keptPower` each Machine
  a `keptHosts` names, by its managed Machine step, with the state its steps
  need: `off`, or `on` when a step's removal runs there while it runs
  (its frozen `onKept` is `online`, [kept-host admission](#kept-host-admission)), the projection of the rule g rows of
  its [removal power column](#removal-power-column), which every continuation
  proves again (`destroy.inverse-moved`); a Machine needed both ways refuses
  `destroy.stage-keeps-host`, and one needed on with no managed power step, a
  provided one, is frozen `reachable` and proved by the removal reaching it.
  Every invocation, fresh, replacing or continuing, proves each target in its
  state through its holder's records before any effect, `on` only by a
  positive running answer: an `off` one that runs refuses `destroy.in-use`
  with its stop command, an `on` one off or unreadable
  `destroy.kept-host-stopped`, naming `machine start` and any running `off` one, so a step taken back
  there may derive its quiescence from them, and ending in the orphan-acknowledged deletion when a Machine
  could not be read
  (`TestAKeptNodeThatIsOnRefusesEveryInvocationOfTheStagedDestroy`,
  `TestAKeptHostThatMustRunRefusesWhileItIsOff`,
  `TestAStagedDestroyOverAnUnreadKeptMachineNamesTheDeletionExit`).
  Every later decision reads the records again and refuses
  `destroy.inverse-moved` once they no longer admit a frozen `keptHosts`.
- **Root reset.** A step with `blanks` then resets each root disk in its
  attempt through the block its holder froze, marked with the staged destroy
  and step; a resolution reads it removed only with every mark
  (`TestALostRootDiskResetIsResolvedByItsMark`). A reset that cannot prove
  a disk blank stops the block `unknown` with `destroy.root-reset-unproved`,
  certainty `unproved`, naming the Machine and how many disks were proved;
  keep-going does not continue past it, and the repeat reads each reset by
  its mark (`TestAPartialRootResetOfTheSecondMachineStopsRootResetUnproved`).
  An empty scope settles keeping everything,
  and refuses an `--unregistered` acknowledgement `authorize.unneeded`.
- **Completion** releases no Secret binding and collects none on any path, and
  runs no context-wide release check at registration. In the transaction that
  records it `done`, its own run's or a resolution's, it discards the produced
  custody of the taken-back producers, re-reserves the context's claims and
  publishes `{none, retained}`, the implied evidence of a done staged destroy. A
  shared claim loses the keys only taken-back steps plan
  (`lifecycle.SharedClaimer`) and goes once no kept step plans it; a claim of
  an object only taken-back steps name holds the `releasing` mark, since that
  object is gone, even where a restore stopped before its index cleared it,
  and every other claim loses it. Its finalization repeats
  those writes and is complete once that evidence stands and only such claims
  hold a mark.
- **Afterwards** the [state machine](#state-machine) row of a trimmed
  context decides every verb over it. `apply` starts a [restoring apply](#restoring-apply),
  whose completion ends the trimmed state, a settle of an input that drops
  the taken-back steps included;
  `machine discover` and `machine enroll` refuse `prepare.refused`, naming
  the restore. A `destroy`
  without `--from-stage` removes what the context still owns, replacing the staged
  destroy, and ends pristine; a lower floor replaces it with a staged destroy
  of what is left. Either presents each step the binding a removal over the
  lineage would, a staged destroy's rebinds included, and the whole one
  releases every staged destroy's binding beside the lineage's.
- **Widening.** The [state machine](#state-machine) row of an unfinished
  staged destroy decides every verb over it. A `destroy` without
  `--from-stage`, or at its own floor and clusters, continues it, or replaces a
  failed one at that floor (`TestADestroyWithoutAFloorContinuesAnUnfinishedStagedDestroy`).
  Taking back more needs an explicit lower floor: it replaces it with a staged
  destroy whose cumulative taken-back set grows, as do the same or a lower floor
  naming its clusters and more, or none. No spelling widens it to the whole
  context: continue it to its end, after which a `destroy` without
  `--from-stage` removes what the context still owns, as the continuation's
  preview says under `Afterwards`. One that first completes the staged
  destroy's interrupted finalization, its record done or not, keeps that floor
  and settles, as its preview shows
  (`TestADestroyWithoutAFloorFinalizesAStagedDestroyAtItsFrozenFloor`); a later floor, or clusters leaving one
  of its own out, refuses `destroy.stage-changed`, naming the floor covering
  both. Over an object seed, a seed widens it only when it seeds every step
  the frozen seed seeds over the frozen plan: more objects, or a floor
  seeding them; any other seed, objects over a frozen floor included,
  refuses `destroy.stage-changed`, naming the objects covering both when both
  are objects, and a destroy without a seed continues it with its objects
  (`TestObjectSeedsWidenOnlyToASupersetOfSeededBlocks`,
  `TestAnInterruptedObjectSeedContinuesWithItsSeed`). Either names it by `replaces` and resolves its
  unproved blocks first, under a remedy that repeats the widening. The preview
  opens with `this destroy widens the unfinished staged destroy <id> from the
  <floor> stage to the <floor> stage`, each with
  ` of cluster <name>` or ` of clusters <names>` when narrowed, beside
  `widens`, and the confirmation states it. A digest reviewed for the staged
  destroy refuses with `authorize.stale` when the wider plan differs. An
  unattended widening requires the widened plan's digest. A widening that
  consumes no `data-loss` requires interactive confirmation
  (`TestAWideningIsNamedAndAuthorizedAgainstItsOwnPlan`,
  `TestUnattendedWideningWithoutAReviewDigestRefuses`).
- Every `destroy` command a remedy, receipt or status names over a staged
  destroy carries `--from-stage <floor>` and its `--clusters`, or its
  `--object`, the seed of the destroy it repeats. A done staged destroy's receipt names
  next `apply`, as does a `destroy` that settles over one, carrying its
  `scope` and naming the whole destroy instead of nothing to remove, and `status` offers the restore beside the whole destroy,
  which the preview then chooses, while the restore's own admission would
  admit the selected input; otherwise `status` and the preview name `destroy`
  and only the whole destroy. The plan and operation results carry `scope` (floor, clusters,
  objects, removed and kept steps, kept power targets) and `remains` (the
  [Remains](#remains-after-this-destroy)), `widens` its `from`,
  `fromClusters` and `fromObjects`, and status carries `stage` with its
  clusters and objects.

## Frozen requests and contract guards

A frozen block records what creating it did; removing it is the other half of
the same request. Each capability therefore reads its own frozen request and
states what removing that block does: the words it is planned and reported in,
the impacts it lists, its inverse, its groups and the authorization it consumes. Nothing
else of the block may change, so planning a removal can never alter what is
removed, and a removal acknowledges the consequences of removing rather than
the consequences its apply acknowledged. A relaxation, an
[erase](#erase-relaxation) or an [abandonment](#abandoned-removal), is the one
exception.

Every removal block states its inverse: its impacts are the effects it
performs, and its `inverse`, frozen with the plan and covered by its digest,
states the blocks of the same removal its effect leaves with (`leavesWith`), the kept Machines a staged removal is
complete on (`keptHosts`), a Machine step's host coverage (`covers`), a
host-bound step's [retirement need](#retirement-need-and-host-coverage)
(`needs`), the provided hosts its effects survive on (`survivors`), its
removal phase (`phase`), the inverted edges its frozen order was derived from
(`inverted`), whether an inconclusive attempt is retried (`replaySafe`), its located
effects and its basis ([removal dispositions](#removal-dispositions),
`effects`, `basis`), whether a step that runs its removal has a check that
reads nothing (`unread`, from `Removal.Reads`, held to the check's code by
`TestEveryRemovalDeclaresWhetherItsCheckReads`), the kept Machines whose root disks it blanks (`blanks`,
which does not count as stating) and its recorded answer (`recorded`). Only a
removal plan carries the member
(`TestOnlyARemovalFreezesAnInverseAndTheDigestCoversIt`). What a step keeps and
why it has nothing to take back are no free text: a kept effect is an effect
the engine freezes `retained`, and a plan step's `retains` and `nothing` lines
are written from the frozen effects and recorded answer. A removal step that
declares an effect with no disposition, or that takes no action of its own
(declared or recorded `no-action`) while it leaves with the steps that remove
its hosts, refuses `destroy.inverse-unstated` before registration
(`TestARemovalStepThatStatesNoInverseRefusesBeforeRegistration`,
`TestANoActionStepThatLeavesWithItsHostsRefusesBeforeRegistration`), and so
does a recorded `no-action` whose removal still carries an impact or removes
an effect (`TestARecordedNoActionThatStillActsRefusesTheFreeze`). A step
whose apply leaves nothing at any location states no effect.

A request field derived from the request's identity is recomputed and compared
on every decode: a managed service's or an artifact server's content root and
unit must be what its identity and kind derive, and its identity must name the
block read and, where one runs it, the executing context, or the decode refuses
`service.request-invalid`.

A step's identity is its content digest; the request version selects only the
decoder, so content derived differently under a fixed version is a changed step
for every comparison
(`TestAnOverrideAddedInterfaceReachesTheAgentConfig` pins one such derivation).

A step whose removal runs an effect on kept Machines that its block contract
does not cover names that effect's contract: a teardown on hosts that stay
running (the `Contract()` kept-hosts contract), or the root disk reset of each Machine
it blanks (`lifecycle.RootDiskReset`). A destroy freezing such a step records
each fingerprint in `contracts` beside the plan's. The composed store admits
an extra contract only when it names it (`Store.KeptContracts`), a teardown's
only beside `keptHosts` and a reset's only beside `blanks`, which must carry
one, and never an empty fingerprint; continuation, every attempt and every
resolution prove each against the current executable, refusing
`engine.other-build` once it moved
(`TestAStagedDestroyRecordsItsKeptHostContractAndRefusesItMoved`,
`TestAnAttemptOnKeptHostsProvesItsKeptHostContract`,
`TestARemovalThatBlanksRecordsItsResetContract`).

The engine alone decides `leavesWith`, once, as it freezes the removal plan,
by the retirement rule of [quiescence before removal](#quiescence-before-removal):
a host-bound block leaves with the first block whose coverage meets its
[need](#retirement-need-and-host-coverage) on each of its hosts, ordered and
unique, unless a surviving consumer or a deferral keeps it online, and it
freezes each Machine step's `covers` and each host-bound step's `needs` with
it, with each step's `phase`, its frozen dependencies, its `inverted` edges,
its `replaySafe` answer and its `onKept`, `onReleased` and `keptReason`. Every later invocation of that removal, its preview
included, computes the rule only to prove it equal, the order from the
inverted graph the frozen plan restores. A different `leavesWith`, `covers`,
`needs`, phase, order, replay safety or kept or released mode refuses
`destroy.inverse-moved` before any effect, naming the block, the frozen and the
computed answer, with the remedy to continue or replace the removal with the
build that registered it. Replacing a failed removal also proves the failed
removal's answer before resolving any of its unproved blocks
(`TestAReplacementRefusesBeforeResolvingARemovalWhoseRuleMoved`). `Execution.RetiredWithHosts` and
`Probe.RetiredWithHosts` are true exactly when the frozen `leavesWith` is
non-empty (`TestARemovalFreezesWhatEachStepLeavesWithAndHandsThatToItsCapability`,
`TestARecomputedLeavesWithThatDiffersRefusesBeforeAnyEffect`,
`TestAFailedRemovalWithoutTheFrozenMemberIsReplacedByOneThatFreezesIt`).

A step whose inverse its original apply's records decide reads them as the
removal plan freezes, through `lifecycle.RecordedRemoval`: `RecordedShape`
gives one closed answer, `reconciliation.Recorded`, or none, and
`ShapedRemoval` builds the step's removal from that answer alone, so a
continuation rebuilds it from the frozen `inverse.recorded` without the
records and a later build's constant never decides a frozen answer again. The
answer is `no-action` (the records prove the step has nothing to take back),
`guest`, `probe` with its frozen `waitSeconds` (60 to 3600) or `skip`, and
`absent` lists, sorted, the keys of the step's declared effects the records
prove gone or never made; each such effect freezes the disposition `absent`.
A registering installation answers `guest`, `probe` or `skip` by the
[registration removal rule](managed-os.md#registration-removal), and one that
boots installer media also lists its media effects `absent` when its apply is
done or never started ([inverse](managed-os.md#inverse)); one with no
registration answers `skip` for that list alone.
`NewPlan` refuses an empty or unknown answer, a wait outside a probe or its
bounds, and an `absent` key that names no effect of the step or an `absent`
effect it does not name. A physical erase whose installation never booted its
installer and that no removal attempted, and a disk discovery whose settled
apply record proves its boot completed and cleaned up, answer `no-action`, with
their unwritten disk contents or their cleaned-up boot media `absent`. Those
records include the stop code of every attempt that may have acted on the
step's frozen effect in this removal and the removals it replaces. A
`no-action` step consumes no authorization, and the retirement rule reads it as
neither leaving with a host nor removing one. Every later decision that
continues the removal, its preview included, and a replacement that resolves
its unproved blocks, reads the records again and refuses
`destroy.inverse-moved` before any effect when their answer or `absent` list
differs from the frozen one, or when a step whose capability answers nothing
froze one, unless the capability decides that step at run (the record's
decided at run) and froze no answer while the records now answer `no-action`:
then the continuation runs it, and a physical erase refuses it there with
`erase.install-unbooted` before any effect. A frozen probe wait is not compared.
A disk discovery whose apply record was running or unknown as the plan froze
keeps its effect and its run-time skip, because the check of that apply runs
after the plan freezes and can still prove the boot completed
(`TestARemovalFreezesWhatTheApplyRecordsProveAndEveryContinuationProvesIt`,
`TestARecordedAnswerThatMovedRefusesBeforeAnyEffect`,
`TestARecordedAnswerFreezesOnlyAClosedShapeOverDeclaredEffects`). The
capability still runs and refuses a frozen `no-action` its records contradict.

Reading a frozen request is what makes a context removable without re-deriving
it. A capability reads exactly the request version it writes; the frozen digest
identifies the bytes that were frozen. Changes to the current request shape follow the
[development policy](project.md#design-priorities-and-non-goals): keep its
version fixed, regenerate its golden and support only that shape. There is no
conversion or historical reader. Canonical decoding and digest checks still
refuse bytes the current shape cannot read. A decoder reads the version before
the shape and refuses an unsupported version without decoding it. A request of any other version, or one whose implementation this
executable no longer provides, refuses before anything is registered and names
the block, the version it holds and the executable identity its operation
recorded, so the remedy is the command to run rather than the obstacle that
stopped it.

A capability's current contract records what a block's effect is: the objects it creates, their
names and places, the mark that proves them this context's own, the host
resources it claims, or what its observation proves. An apply continuation compares execution-contract fingerprints and never automation bytes, so automation
that moves no content digest reaches the blocks a continuation still runs, and a
removal still reads the request its apply froze. A mechanical guard,
`TestEveryImplementationContractMatchesItsGolden`, pins each implementation's
current request and evidence schemas, persisted automation formats, fixed
marks, proofs and places, effect pins (whose recipe reproduces the content
digest), and request identity members. Intentional changes require explicit
review and golden regeneration, with versions fixed under the development
policy; no previous golden or build becomes a supported compatibility target.
`TestEveryAutomationVersionLiteralIsClassified` requires every quoted literal
ending in a version, every token naming a `bootwright.io` URI or key or a
Bootwright host path, name prefix or mark, and every capitalized `Bootwright`
token with up to three words after it, in every automation file of the
collection, to be classified with its reason: persisted, fixed, transient,
validated (it only bounds what a request may carry), mirrored, controller or
documentation; an automation file of an extension it does not read fails it.
A mirrored version, and a persisted literal Go also declares, is keyed by that
Go constant, not by a copy of its text, so a change made only on the Go side
leaves the plugin's literal unclassified and fails
(`TestEveryGoReadAutomationFormatIsKeyedByItsGoConstant`); a format only the
automation reads keeps its string key under its contract golden.
`TestEveryCollectionEvidenceGoldenDecodesStrictly` decodes every evidence
record of the collection's goldens with the closed decoder of its
implementation's evidence shape, and holds each golden that holds none to a
reviewed exclusion with its reason.
`TestEveryCephMarkerNameIsDeclared` holds the declared Ceph marker record
names, each a proof identifier of the Ceph implementations whose sources carry
it, to the quoted record names and name fragments those sources carry. The
guard fingerprints a
raw-JSON member, such as the cluster services the Ceph core and host requests
carry, as an opaque leaf, and sees no dynamically built value, no value naming
no Bootwright token, no marker name built only from values and no unversioned
format; the schema nested in such a
member, and what a record or mark means beyond its shape and declared version,
stay the author's to review and record in the current contract. A mark changed without moving the
digest fails closed: a removal under the new build reads the objects the old
mark proves as foreign and refuses, leaving them in place, so its cost is a
stuck or partial destroy. A change loosening what an observation accepts as
this context's own has no such backstop, so it requires explicit safety review
and updated current contract evidence under the development policy.

### Removal dispositions

Each capability declares, in `lifecycle.Removal.Effects`, the effects its
block's apply left, each a `reconciliation.LocatedEffect` built from the
frozen request: a class (`configuration`, `host-setting`,
`regenerable-content`, `data`, `credential`, `handed-out-credential`,
`disk-overwrite`), a location
of the closed grammar `machine/<m>/root`, `machine/<m>/disk/<id>`,
`machine/<m>/bmc`, `machine/<m>/firmware`, `cluster/<c>`,
`service/<kind>/<name>`, `controller`, `provider/<host>` or
`external/<ref>` (`reconciliation.ParseLocation` refuses any other), an
object phrase, and its own claim: removed, retained with a reason, taken
back by another step, or none.
Only a step's recorded answer may claim `absent`: its apply records prove the
effect gone or never made, and the engine keeps that disposition.
Needs stay declared in `Contract()`; an effect's location decides only its
disposition, never a [retirement need](#retirement-need-and-host-coverage).

#### External and cluster-created resources

The operator owns a supplied substrate, storage service or other external
target. Its `external/<ref>` location identifies where an effect lives.
A capability that creates a resource there may take back that resource
through its own frozen inverse and original identity proof. The target and
its pre-existing resources remain with the operator.

An object that a cluster controller creates is owned by the controller
unless the capability declares that object as its own effect and can prove
the registered incarnation. When the cluster stays, an inverse names which
such objects it removes and retains the rest. On a retired cluster, an
effect at the cluster location leaves only with the teardown proofs for
that location. Separate external data keeps its own disposition. The
[vSphere installation](milestones/m9.md#b733),
[GitLab external service](milestones/m4.md#b93) and
[cluster-hosted data service](milestones/backlog.md#b789) items carry the
remaining capability work.

#### Frozen dispositions

The engine gives each effect exactly one disposition as the removal plan
freezes. A location is gone through a covering step whose frozen `covers`
leaves it gone: a root gone for `machine/<m>/root`, `deleted`, `data-disks`
or `root-erased` for `machine/<m>/disk/*`, `deleted` for every location of
the Machine, and `cluster/<c>` once every Machine it has nodes on has its
root gone. A `service/<kind>/<name>` effect of a step that retires with its
hosts leaves with every step of the step's `leavesWith`, so the service
counts gone once every host the step retires with is
(`TestAServiceEffectLeavesWithEveryStepItsStepLeavesWith`; the
[Ceph steps](ceph.md#removal-and-concurrency)), and is retained
`operator-abandonment` or `operator-waiver` when one of those steps is
abandoned or its erase waived
(`TestAServiceEffectIsRetainedWhereItsHostsStepIsWaivedOrAbandoned`); else it takes the rules of a
location that stays. An effect on a gone location leaves with the covering step when
its step retires with its hosts or does not claim to remove it, and is removed when
its step is the covering step or removes it. `leaves-with` names one
covering step for a Machine's location and the covering step of every node
for a cluster, and the effect counts gone only once every step it names is
done; each named step of a step that retires with its hosts is in its
`leavesWith`, and a step that does not retire takes the first covering step
of the plan for each Machine. An effect
on a location that stays is removed when its step claims removed, under
`erase=<m>:retain` or `abandon=<m>` as elsewhere, since a step claims
removed only what its own removal takes. A step that retires with its hosts
claims removed only what its own removal takes while retiring (the Ceph
host's cleanup of a retained root, the Ceph core's teardown of a provided
tiebreaker); an effect it leaves unclaimed on a host that stays leaves with
that host's witness, the first step of its retirement proof, unless the host
is waived or abandoned. A bound step that does not retire refuses before any
effect, so an effect it leaves unclaimed there freezes removed. A `not-read`
claim at `machine/<m>/bmc` leaves with another step that acts and declares
`lifecycle.ReleasedMedia` there removed, unless the Machine is waived or
abandoned. Else an effect is retained, the engine's reason first: under
`abandon=<m>` `operator-abandonment`, under `erase=<m>:retain`
`operator-waiver`, on a released Machine (`lifecycle.MachineRelease`)
`released-machine`, on a provided Machine `operator-owned-host`; then the
capability's own reason, `shared-host-software`, `set-only-setting`,
`outlives-context`, `unproved-owner` (its apply records do not prove this
installation owns the effect, so the step does not take it) or `not-read` (the
removal never reads the place the effect lives, so it cannot prove it gone).
The engine alone writes `outlived-provider`, on a provided
[consumer edge](#consumer-edges)'s line; no capability claims it
(`TestTheOutlivedProviderReasonIsEngineOnly`). A
capability's retained claim may also name an `exit`, a bounded phrase of what
the operator does about the kept effect, which the plan freezes beside the
reason and the preview prints after it; any other disposition refuses one. A
claim that names an exit keeps its own reason and exit under `released-machine`
and `operator-owned-host`, which explain only why the Machine stays, and loses
them only to `operator-waiver` and `operator-abandonment`. A cluster takes the
reason all its node Machines share. What a destroy retains is named to the
operator as the [Remains after this destroy](#remains-after-this-destroy).
An effect claimed `taken-back-by` on a `service/<kind>/<name>` location is
taken back by the one other step of the removal of that kind and name that
takes action and depends on it, which the plan freezes as its block; none
refuses `destroy.inverse-unstated`. Such a step is `leaving` until its taker
is taken back, and is never retired with a host
(`TestAFillTakenBackByItsRegistryRecordsUnreadAndRunsNothing`,
`TestATakenBackStepMarksNothingRetired`).
An effect left with none, outside the closed sets, or a claim of another
kind refuses `destroy.inverse-unstated` before registration, naming the step
and the effect (`TestAnEffectWithNoDispositionRefusesBeforeRegistration`,
`TestAnEffectOnACoveredLocationLeavesWithItsCoveringStep`).

A capability whose removal takes no action of its own says so
(`Removal.TakesNoAction`); the step then freezes `basis` `declared`, which
needs no impacts, no relaxation and no removed effect, or the freeze refuses
`destroy.inverse-unstated` as a defect of the capability. The engine settles
such a step itself: its attempt starts no runtime, lends nothing, opens no
adapter output and calls no capability, and records `unchanged`, `completed`
and `done` with no evidence; preview, confirmation and `history`
name it `settled by declaration: runs no adapter, lends nothing`
(`TestADeclaredRemovalRunsNoAdapterAndLendsNothing`;
[resolution](#resolution-outcomes)). The plan freezes
`effects` and `basis` in the inverse, and every later decision that
continues the removal, its preview included, and a replacement that resolves
its unproved blocks, re-derives both through the same removal path under the
plan's frozen relaxations and kept hosts and compares them as structures; a
difference refuses `destroy.inverse-moved` before any effect
(`TestARecomputedEffectOrBasisThatDiffersRefusesBeforeAnyEffect`). One guard
holds every member of the frozen inverse to such a proof
(`TestProveInverseRefusesEveryFrozenMemberMoved`).

The removals that declare no action are the bare-metal Machine release, the
hardware release, the Ceph image, the provided time, update, registration
and hostname steps and the firewall preparation; their `Destroy` and
`ObserveRemoval`, which the engine never calls, refuse
`engine.request-defect`. The gates around such a step still run: its start
check, the quiescence probe and the Machine power gates read what they read
and may lend at those gates; only its attempt is lent nothing
(`TestDeclaredReleasesStartNoRunnerLendNothingAndSettleByDeclaration`). A
capability whose removal acts never declares no action
(`TestARemovalThatActsNeverDeclaresNoAction`). Every other removal
locates its effects from its frozen request
(`TestEveryEffectHasADisposition`,
`TestEveryEffectLocationNamesAReferenceOfItsRequest`): a step that acts claims
removed what it removes, and a step whose effect leaves with its Machine
claims nothing. Only the physical erase locates a disk: frozen coverage is one
answer per Machine, so it cannot say which disk another step's effect sits on;
the Ceph core locates its objects on the roots of the hosts it runs on, which
its retirement need already reads. A destroy plan an earlier
build froze without `effects` or `basis` refuses `destroy.inverse-moved`
naming the registering build
(`TestADestroyPlanTheA1BuildFrozeRefusesWithItsRegisteringBuild`).

## Keep-going removal

With `destroy --keep-going`, when the scheduler receives a recorded failed
attempt, it admits further work only when the stop confines the
failure to that removal target (its [confinement](cli/stops.md) is
`target`). Admission then holds back that failure's domain: every block
that waits on it in the frozen graph, every block that holds one of its
exclusive keys or shares its throttle, and every block on one of the Machines it names (its
direct Machine dependencies, the hosts it runs on and the nodes it binds); an
inverse whose Machines cannot be read is held back too. A Machine reached
only through a dependency that is no Machine does not widen this domain.
A pending inverse
outside every such domain starts only after its frozen prerequisites are
done and all the existing phase gates, exclusive claims and throttles admit
it. The scheduler settles queued completions before choosing another block.
An unclassified or shared failure, an
unstarted attempt, a required log or records fault, an unproved effect or
cancellation still closes admission and drains in-flight work. The policy
belongs to the invocation. All unfinished removals remain owned and only
complete removal enters normal finalization.

An incomplete source apply's enrollment can stay unproved when its
read-only removal observation reports a refusal of that Machine's own access:
a stop whose confinement is `target-access`, such as `machine.enrollment` and
`machine.enrollment-sudo-tty`.
With `--keep-going`, the enrollment and everything its inverse holds back
remain pending while independent steps can run. This applies when the
enrollment has no inverse prerequisites, the removal has no pre-stop,
online, or host-retirement phase to preserve, and it
[abandons](#abandoned-removal) no step. Before its first effect, the destroy
record lists the IDs of the source blocks whose proof it defers. Every retry, including a
plain destroy, requires readable positive proof before admitting those inverses.
Native power-off groups exclude Machines held behind an unresolved proof.
The source record retains the failed proof and its reason. A stopped or
interrupted destroy keeps ownership and custody until all inverses finish.
The way to finish without that proof is an [abandoned removal](#abandoned-removal).

## Abandoned removal

A `destroy` may name, with `--authorize abandon=<machine>`, a Machine whose
remaining effects the operator leaves in place unmanaged for that removal
([D283](milestones/backlog.md#d283), OD35). A capability declares, through its
removal loci, each Machine part of a step an operator may relax, the methods
it offers and whether that part guards other Machines. It offers `abandon`
only for a part whose effect lives on that Machine's host and whose next apply
reads what it leaves as foreign and refuses it rather than adopting it. The
token relaxes every non-guarding part on the Machine that offers `abandon`: a
step whose only part it relaxes freezes the relaxation `abandon` beside its
unchanged identity, request and digests, takes the description and impacts
its capability gives and consumes no authorization; a step with other parts
freezes the relaxed part (`relaxed` in its inverse) and runs without
contacting it, and every capability reads the plan-wide relaxed parts. Parts
offering `abandon` in this build: the [provided-Machine
enrollment](api/machines.md#managed-lifecycle-enrollment), the host firewall
rules of a provided Machine (its preparation step takes no action and offers
no part), the provided tiebreaker of a [stretch Ceph
cluster](ceph.md#a-provided-tiebreakers-removal), and the realizing step of a
libvirt, KubeVirt or vSphere Machine, whose leftover carries the context's
ownership ID and the original apply, and the libvirt provider-host step, whole,
on the remote Machine it prepares. Each admitted part's next apply under the
same context name writes a mark derived from its own apply operation (the
enrollment's login mark, the firewall service mark, the cluster FSID, the
libvirt domain and network owners, the KubeVirt object mark, the vSphere owner mark), which
its program refuses beside what an abandonment left; a virtual Machine's mark
also differs under a recreated context that reuses the operation ID
(`TestAbandoningOneLostMachinePassesTheReapplyRefusalOfEachAdmittedArm`). A
libvirt guest's domain lives on its provider host, whose networks and pools
refuse removal while a domain uses them: its abandonment refuses
`destroy.abandon-unsafe` unless the same destroy abandons that provider host
Machine (`TestAGuestAbandonedApartFromItsProviderHostRefuses`), and a guest or
provider step on the controller offers none. Before freezing, an abandoned
provider host expands to every guest the owned plan places on it and no token
names, and a guest whose placement does not decode refuses
`destroy.abandon-unsafe`. The frozen removal then holds an ordinary
abandonment per guest: the preview leaves each guest in place, the
confirmation names every Machine it leaves in place unmanaged with its disks,
data and ownership marks, and a running, paused or unknown removal continues
only under those frozen tokens, which its refusal and status name, never
re-deriving them from the provider token
(`TestAnAbandonedProviderHostAbandonsItsGuests`). The libvirt provider-host
step, whose every effect lives on the remote Machine it prepares, offers that
Machine's part whole: abandoning the Machine leaves its networks, bridges and
media pool in place instead of running the step against it, frozen as the
whole relaxation beside one relaxed part naming that Machine
(`TestAProviderHostStepIsAbandonedWholeOnlyBesideItsRemoteHost`).
Every declared part sits on a Machine of its step's frozen
[power column](#removal-power-column) or influence, or on the Machine the
step realizes or prepares, and a part guarding others on a step whose
influence names another Machine
(`TestEveryLocusIsAMachineOfItsRemovalColumn`).
Every other step of the Machine, and every step that reaches it, runs as
usual (`TestAnAbandonedProvidedMachineLetsEveryOtherStepRun`).
A guarding part may offer only `powered-off`, which leaves nothing in place:
`--authorize powered-off=<machine>` freezes that part in its step's inverse,
the step still runs and every other step of the Machine, its erase included,
runs as declared. It is attended like `abandon`, a staged destroy refuses it,
and the Ceph [manager retirement](ceph.md#manager-retirement) owns what it
changes (`TestAPoweredOffPartFreezesOnAGuardingLocusAndKeepsEveryStep`).

An abandoned step contacts nothing. The removal observes no unproved effect it
leaves, probes no quiescence and stops no Machine for it, and its attempt runs
no adapter and records `abandoned`, `no-effect` and `done`, so every step that
waits on it starts. An abandoned attempt that was interrupted before it
recorded its outcome resolves as never performed without contacting its host,
and its retry abandons it again. A removal whose every step is done completes,
releases what the context held and publishes pristine evidence, so
`context delete --purge` needs no orphan acknowledgement and
[uninstall](controller.md#the-uninstall-flow) may follow. What it abandoned
stays on its host, and once the context is deleted no record names it.

An abandonment refuses `destroy.abandon-unsafe` before registration, naming
the step, when the Machine holds a part that guards other Machines (a Ceph
data host); when it holds a declared erase (OD36: a Machine is never abandoned
with its data left on its disks, and its exit is the erase once the Machine
boots or `context delete --purge --allow-orphans`); and, for an installed
Machine (one a block of the removal plan realizes) whose root this destroy
keeps with no erase, while a step that is not abandoned and performs an
effect still reaches that Machine to take back what it placed there, naming
those steps: one its host's release retires
([need](#retirement-need-and-host-coverage) `host-released`), such as a Ceph
host's retained-root cleanup, or one that runs its own removal there, such
as a host firewall whose `root-gone` need the kept root misses. An
abandonment of a provided Machine never refuses this way. The remedy is the
destroy without the abandonment once the Machine can boot
(`TestAnAbandonmentOfAHostARetainedStepStillNeedsRefuses`).
A token naming a Machine that holds no step this destroy can abandon refuses
`authorize.unneeded` before registration, and naming one Machine in both an
`erase=` and an `abandon=` token is a usage error. An unattended `destroy`
naming one refuses `authorize.relaxation-unattended` before registration, because
no digest binds an abandonment to the steps an operator reviewed. Abandonment
follows the continuation rules of the [erase relaxation](#erase-relaxation):
a fresh removal abandons only what its own invocation names, a running, paused
or unknown removal continues only under the set its plan froze, and a destroy
naming one its plan does not hold supersedes that removal. A removal that
abandons a step defers no source proof under keep-going, so every record that
defers one holds every unproved source block it leaves. A refusal of
unproved effects names the abandonment and its `--dry-run` preview when the
capability of every step it cannot prove offers one, together with the
abandonments the plan already holds.

## Selecting apply targets

`--clusters` selects a cluster's realizing blocks and its cluster-owned
resources, networks and add-ons. `--machines` selects the named Machines'
realizing blocks. A name the plan the apply registers or continues holds no block for refuses
`apply.target-unknown`, naming it, before any effect
(`TestASelectedTargetThePlanHoldsNoBlockForRefusesNamingIt`).
The planner freezes generated and child blocks' cluster ownership alongside
their typed object identity. A Machine step's owners are every cluster the Machine
is a node of, so a converged node keeps both; a frozen desired state in which
more than two clusters name a Machine, which
[validation refuses](api/environment.md#aggregate-invariants-and-read-only-boundary),
refuses `plan.input-invalid`
(`TestClusterMachineOwnersFreezesEveryOwnerOfAConvergedNode`). A cluster selector refuses a frozen plan whose
child blocks lack that ownership with `apply.target-ownership-missing`
(`TestAClusterSelectionOverAPlanWithoutClusterOwnershipRefusesTargetOwnershipMissing`).
The operator can continue it by stage. A block with two cluster owners, such as Ceph
replication, requires both names when a target selection is supplied.

The selected goals bring the transitive closure of their frozen dependencies,
including shared services and the required blocks of another cluster. A
prerequisite brings only its own dependencies. An agent installation that
writes several physical OpenShift nodes remains one cluster block. A Machine
selection can require sibling hardware claims through a common retirement
policy. A shared block executes its full frozen request.

The stage gate and any add-on boundary intersect the target closure.
A selection that leaves out the controller stage while one of its effects is
unproved refuses `apply.controller-unproved`, naming the same selection
widened by `controller` with its authorizations and no `--dry-run`, which
observes that effect first
(`TestAnApplyExcludingAnUnprovedControllerStageNamesTheControllerContinuation`).
A completed block satisfies its edges. An unfinished excluded dependency
blocks its consumers. A selector leaves full-context validation, registration,
Secret binding, reservations and fleet power admission in force. The
operation can continue with a different selection. Destroy takes back the
effects the operation started.

During automatic disk preparation, a scoped apply can freeze discovery for
explicitly named Machines or direct members of explicitly named clusters.
Inventory missing outside that selection stays pending: the apply plans that
Machine's steps as pending shapes, freezes the graph without them, without
every step host-linked to the Machine and without their descendants, and warns
`apply.inventory-pending` with the count of waiting steps: the steps of the
resolved graph with nothing pending, less those left with that Machine's
shapes pending
(`TestTheEnvHaShapeScopedPlanInstallsBothClustersWithOneCephHostPending`).
Pendingness is never
stored; every plan recomputes it from the inventory records, and a Machine the
lineage owns is never pending. A selected target every one of whose steps
waits refuses `apply.target-before-preparation`, naming the Machines and
`machine discover`. Once a preparation completes that inventory, the apply
after it adds the waiting steps for review under their own authorization
(`TestAScopedApplyInstallsWhatNoMissingInventoryHolds`,
`TestASelectionWhoseEveryStepIsPendingNamesTheMissingInventory`,
`TestTheEnvHaShapeScopedPlanInstallsBothClustersWithOneCephHostPending`).
`diff` plans with every unowned Machine missing its inventory pending
(`TestDiffOverAPendingInstallDoesNotRefuse`).

## Ready-work priority

First attempts prefer the ready block heading the longest selected, unfinished
dependency chain, measured in blocks, with frozen plan order breaking ties.
This is a scheduling heuristic, not a duration estimate or an optimality
guarantee. Unselected or completed successors add no priority. A block waiting
for a claim or throttle never holds back another startable block.

Resolutions, retries and every removal containing a pre-stop phase, as
[quiescence before removal](#quiescence-before-removal) names it, retain
their admission order, including after that phase completes ahead of dependency
order. The frozen plan, dependencies, step numbers and digests stay unchanged
when admission chooses a later ready step first. Each invocation uses this
build's priority, including continuation of an operation another build froze.

## Comparing desired and real state

A comparison sets a context's desired state beside what its operations
realized, object by object. It is a read: it registers no operation, writes no
record, binds no Secret, reserves nothing and runs no effect. It runs under one
shared-lock read of the context, so it refuses `context.busy` as the
[lock table](contexts.md#storage-locking-and-publication) says of a read,
refuses a retired operation index and unreadable
or contradictory records as every lifecycle read does, and refuses with the
compiler's own diagnostics when the selected input revision does not compile.
Nothing else refuses it except as
[reading the real side live](#reading-the-real-side-live) adds: what it cannot
read is reported as unknown.

It compares three sides:

| Side | Source |
| --- | --- |
| desired | The authored catalog of the context's selected input revision, each object as its input file declares it before inheritance and defaults, with that file, compiled under the same lock, which is exactly what `apply` reads. |
| applied | The authored catalog, with each object's file, of the input revision the owning apply froze, compiled by this build, and used only while that revision's bytes still verify against its content address. Its effective catalog decides which observed value differs. |
| real | The applied object with what a read-only observation of each realized block proves [overlaid](#readings-and-their-fold) on it, [read live](#reading-the-real-side-live) and projected by its capability, and each object such a read found that no apply declared. It is not read from records; without an observation the applied side stands in for it. |

The owning apply is the current operation when it is an apply, the apply a
current removal takes back, and none when the context holds no operation or
its removal names no apply. When that apply names a predecessor, the realized
side is its [lineage](#additive-apply): the plans and block records of every
apply of it, each block read from the apply that holds it. The comparison
reads, in order: the operation
index, the current operation, its frozen plan and block records, what those
records prove about each object, the owning
apply's records, the revision it froze, both compilations, a fresh plan of the
desired side with `reconciliation.Compare` against the owning apply's plan,
and, when another build registered the owning apply, the blocks this build
plans differently from that frozen revision. Without a live read it re-checks
its records once, rereads if they moved, and warns `diff.basis-moving` if they
moved again.

Each object reads present, absent or unknown from records alone, contacting no
host. A block's state, not the absence of a record, decides absence:

| Condition | Real side | Reason |
| --- | --- | --- |
| No owning apply | absent | `no operation of this context realized it` |
| Its blocks are done | present: the applied object | — |
| Its blocks are pending under an apply | absent | `apply <op> has not realized it` |
| Every block of it the current destroy names is taken back | absent | `destroy <op> took it back` |
| Some blocks of it the current destroy names are taken back and others not yet | unknown | `destroy <op> has removed <blocks> and not yet <blocks>` |
| Its blocks read failed or unknown | unknown | `its blocks read <state>: <blocks>`, with the remedy of reviewing `bootwright status` |
| No block realizes it, under a completed destroy | absent | `destroy <op> took it back` |
| No block realizes it otherwise | present while the applied catalog declares it, else absent | `apply <op> did not declare it` |
| The applied revision is collected, its bytes moved, or it no longer compiles, where the applied object would be shown | unknown | `the input revision <rev> that apply <op> froze cannot be read: <message>` |
| Its blocks are done but the applied catalog does not declare it | unknown | `the input revision <rev> that apply <op> froze does not declare it`, with the remedy of reviewing `bootwright status` |

An object whose removal step was [abandoned](#abandoned-removal) reads
`unknown` with the reason `destroy <op> abandoned <blocks> in place on its host`.
This verdict covers abandonment inherited from a replaced removal.

An object both undeclared and absent is not listed. Objects are ordered by API
kind order, then name. The input reads `none` with no owning apply or after a
completed destroy, `unchanged` while the context holds exactly the revision and
bytes the owning apply froze, and `changed` otherwise, a bytes-only edit
included. The plan reads `none` with no owning apply, `same` or `differs` by
`reconciliation.Compare`, with the count of changed, added and removed blocks,
and `unplanned`, with the planner's message, when this executable no longer
plans the desired side; each object carries its blocks' change. A collected
revision reads as unknown under the [retention rule of
contexts](contexts.md#storage-locking-and-publication), never as a refusal.

Both sides are compared in canonical form: a field whose value is absent is
dropped, and a list the schema names by key is ordered by that key, so the
authored order of a named list is never shown as a difference. OpenShift node
taints are compared by key and effect in sorted order, keeping the first
occurrence of each pair on both desired and observed sides; values remain
significant, and other unnamed lists retain their order and repeats. Each side is
compared as authored, so a field its file leaves to inheritance or a default
is absent on both sides unless a live read proves a value other than the
applied effective one. A `Secret` object is shown as its declaration, never
its bytes.

Each object belongs to the file that declares it, by its path relative to the
input directory: the desired side's file in the selected revision and the
applied and real sides' file in the revision the owning apply froze. An
object found live that no apply declared belongs to
`<directory of the discovering block's object's file>/<kind in lower case>-<name>.yaml`,
and a [split](#readings-and-their-fold) copy to
`<directory of the file of the object it was split from>/<copy name>.yaml`,
each followed by `-<n>` from 2 before `.yaml` while that path belongs to
another object of either revision.

*Drift* is an owned object whose observed real side differs from the applied
side its records state. A live comparison names its paths apart from the
edit, and nothing repairs it; in an attempt, each capability's own rule
decides what a drifted target means for its block.

### Inspecting the field update policy

`diff --update-policy` classifies a proposal offline against the owning
apply's frozen input and shows the build's [inert field](api.md#field-classes) rules.
Authored and effective changes show apart. It
reports changed schema fields by path; an atomic mapping, or a container it cannot
key safely, changes as a unit. A named list names a changed
member by its key (`sites[west]`). Values from inputs and native
objects stay out of this result. It detects changed source bytes
and YAML paths beyond the compiled catalog. A comparison past its
limit says so and stays blocked.

The verdict is `unchanged` for the applied revision, `inert` when the
changed input meets the [inert admission rule](#change-after-apply), and
`blocked` for other changes. The result names the rule for each matching leaf.

| Rule | Inert field |
| --- | --- |
| `network.description` | `Network.spec.description` |
| `environment.site-description` | `Environment.spec.sites[].description` |

Blocked reasons are `baseline-unavailable` for unreadable frozen input,
`lifecycle-unsupported` for incomplete lineage or due preparation,
`effects-unproved` for plan mismatch, `build-unproved` for contract mismatch,
`comparison-limit` for an overflow, and `unsupported-change` for paths
without an inert declaration.

Held by: `TestInertUpdatePolicyThroughCLI` and
`TestDescriptionUpdatePolicyClassifiesBothCatalogs`.

### Reading the real side live

A comparison asked to observe (`bootwright diff --observe`) first reads
everything above, then the real side live. It registers no operation, writes no record, binds, reserves or
releases nothing and runs no lifecycle effect; the one store-internal effect
it may make is the [cache-only rebuild](controller.md#the-controller-runtime)
of this build's runtime.

**Observed set.** It observes what a removal of the owning apply would take
back: a completed apply's whole frozen plan, so a lost block record drops no
block, and an incomplete apply's blocks its records show started. Under an
apply or a trimmed context that is the whole set; under a removal, those it
names and has not recorded done. A block this executable plans differently from the build that
froze it is not observed: it reads unknown with
`this executable plans block <id> differently from the build that froze it, so its observation is not read`
and the remedy `install <build>, which froze it, to observe it`. An object with
no observed block keeps the reading its records give. With nothing to observe
it contacts no host and reopens nothing.

**Boundary.** Each block is read through its capability's `Observe` alone,
never `ObserveRemoval`, `Apply`, `Destroy`, `Quiescent` or `Keep`, under an
execution that names no operation, attempt or resolution, so `RunFor` marks its
run read-only and unrecorded and the runner runs only the observation and
takes over no material (see [Attempts and unknown
outcomes](#attempts-and-unknown-outcomes)). The execution carries the owning
apply as `ApplyOperation`, its dependencies' apply records as `ApplyProved`
and the tool locator of that apply's controller stage, and no log, adapter
output, progress or continuation. A controller-stage block receives a stage
whose every mutator refuses `engine.request-defect`
`an observation may not authorize a host effect`. No run directory or run
output is opened, and material an observation produces is cleared unread. An
observation declares an output it would take over only when an attempt or a
resolution records it (`lifecycle.Recorded`, which `RunFor`'s unrecorded mark
reads too), so here it declares none and reads present or absent: the agent
install block omits its administrator access, and the Ceph cluster, client and
object user blocks omit the dashboard credential, the client keyring and the
S3 key pair. Their adapter proves the same postcondition without
returning that material; the cluster's bootstrap host proves the dashboard
account against its retained password and answers presence alone. A
resolution's observation still declares and recaptures it. An observation
that still declares an output is refused by the runner and reads unknown with
`an invocation no operation records may take over no material, so this observation cannot run outside an operation`
and the remedy
`this observation needs an operation, so bootwright diff --context <name> reads this block from its records`.
A capability that implements `NothingLive` declares that its apply leaves no
live effect. Ceph image resolution, physical erase and physical Ceph retirement
prove their apply through the owning record
([readings](#readings-and-their-fold)).

**Material.** Each observed step reads the binding a removal would present
it ([removal over a lineage](#removal-over-a-lineage)), the rebinds of an
unfinished removal included, each reopened
read-only before the lock is taken, binding nothing, and cleared when the
comparison returns. A binding that cannot be reopened refuses
`engine.binding-lost`
`the Secret binding <binding> the lineage of apply <op> froze cannot be reopened, so diff cannot observe its effects: <message>`,
with the remedy of running `bootwright diff` without `--observe`, or
`bootwright context delete --name <name> --purge --allow-orphans`.

**Host proof and re-proof.** It then holds the context's shared lease as a
bounded run does. It re-reads the operation records and refuses
`diff.context-moved` `the context changed while diff read it`, with the remedy of
repeating the command, when they, the selected input revision or its bytes
moved since the first read. It proves this context is bound to this host as a
continuation does, refusing `controller.identity` or `controller.state` with
the remedy `run bootwright diff --context <name> without --observe` for an
unbound context, and locates this build's controller runtime, refusing
`controller.state` with `run bootwright install` when it is not prepared. It starts
observations in frozen plan order, each inside its own execution guard, at
most as many at once as an operation runs and at most a
[throttle's](#stages-and-the-pause-boundary) capacity of the blocks naming one
throttle, skipping a block whose throttle is full so it never holds back a
later one; an observation names no resource it will not share. Readings fold in frozen plan order, whatever order observations return in. It
reports one check row, `observation`, and holds the lock until every
observation returned, so an apply or destroy started meanwhile refuses
`context.busy`. Canceling it stops further observations, and a block not
yet observed reads unknown with `the observation was canceled`; a read-only
Ceph remote worker an observation already started may run on until its own
deadline.

**Shared readings.** Each block is still read by its own observation, but the
observations of one comparison may share a reading their capability keys by
everything it depends on (`lifecycle.SharedReadings`): the first observation
that asks for a key reads it inside its own execution guard and throttle slot,
and every other one that asks waits for that reading, or for its own
cancellation, and uses it in place of its own read. The store is created when
observations start and dropped when they return, so a shared reading is never
older than the comparison it serves and never reaches another comparison, an
apply, a destroy or a resolution, none of which carries one; and because its
key holds every input the reading depends on, no observation uses a reading
taken under a request it did not freeze. A failed shared reading stays failed
for that comparison and each observation that asked for it reads for itself,
so a failure reads as that observation's own. The Ceph resource blocks share
their cluster's host reads this way
([observation](ceph.md#shared-host-readings)).

### Readings and their fold

**Readings.** One block of a [live reading](#reading-the-real-side-live) reads:

| Observation | Reading |
| --- | --- |
| an error, a runner refusal or a cancellation | unknown |
| `unknown`, or an effect outside the four | unknown |
| `no-effect` | absent, with the note `<block>: its observation proves none of this effect exists` |
| `partial` | partial, with the note `<block>: part of this effect is realized as its frozen request states` and a safe diagnostic note from the presence check when available |
| `completed` | present |

A [suspended sign-on](cli/cluster-sign-on.md#while-suspended) block reads its
suspended state, never drift.

A present or partial reading also carries, as the note `<block>: <message>`,
each [warning](architecture.md#adapter-warnings-and-group-progress) its
observation's completed result reported, such as the checks a Ceph
observation names as `not ready: <entry>`; a warning that carries lent
material is left out. A text carries lent material when it contains, byte for
byte, a whole part of a Secret lent to the run whose length is at least
`minLentPart` (8 bytes); a shorter part is not matched
(`TestALentSecretInAProjectionRefusesBeforeOutput`). An unknown
reading carries none.
An unknown reading's reason is the capability's explanation of what it read
when it gives one, with its remedy; otherwise the error's first message, which
comes from a refusal's closed `detail` grammar or the redacted `nativeError` of
[the adapter result protocol](architecture.md#the-adapter-result-protocol) and
carries no lent value, or
the general reason of an observation that proved nothing, with the remedy
`restore what the reason names, then repeat bootwright diff --context <name> --observe`,
except the runner's refusal of an unrecorded output, whose remedy is named under
**Boundary**.
A `NothingLive` block reads present, with the note
`<block>: <implementation> holds nothing live, so it reads apply <op>'s record`,
when the apply owning it records it done and its `RecordProves` accepts the
recorded evidence, the proof its apply requires. Otherwise it reads unknown,
never absent, as a record not done, a lost one reading pending, or refused
evidence proves no absence:
`apply <op> records block <id> <state>, and <implementation> holds nothing live`
or
`the record apply <op> holds of block <id> does not prove its effect, and <implementation> holds nothing live`,
with the remedy of reviewing `bootwright status`.
The header counts the blocks read (`observed`), the blocks left unknown, and
the present or partial blocks no projection rendered (`not projected`).

**Fold.** An object folds its own observed blocks: any unknown reads unknown;
otherwise all absent read absent; otherwise any partial, or present beside
absent, reads partial; otherwise present. An object whose only observed
readings are other blocks' projections onto it folds those blocks. Unknown is
never absent: an observation that proved nothing never reads as an object
taken back. An absent object reads `its observation proves none of it exists`;
a partial one carries each absent block's note.

**Projection.** A capability that implements `Projector` turns the evidence
of a present or partial reading, with the catalog of the revision the apply
froze, into spec fragments of API objects, its own or another's. It is not
asked while that revision cannot be read; such objects read unknown with the
applied reason. A fragment is admitted only when it names a known kind other
than `Secret` and, by a valid object name, an object the applied revision
declares or one of a kind its capability
[discovers](#readings-and-their-fold), any holder it names is, by a valid
object name, an object the applied revision declares with a reference field to the
fragment's kind, its value is a spec mapping, every field it
claims is observed in its `FieldCoverage` and the [table below](#observable-fields-by-implementation),
and it carries at most 8 notes of at most 200 bytes without control characters
(C0, DEL or C1); otherwise its block
reads unknown, naming why. Before anything is admitted, any fragment, note or
name that carries lent material, as the [readings](#readings-and-their-fold)
define it, refuses the whole comparison with `plan.capability-defect`
`a projection of block <id> carries Secret material, so diff shows nothing`.
Fragments merge by field and named lists align by their key. A field two
fragments observe differently is resolved by **Attribution** below when both
name a holder; otherwise it is dropped from the merged fragments and named in
the note `<path>: <block> observes <value>, <block> observes <value>`.

**Overlay.** The real object is the applied object with the merged fragments
laid over it: a field whose observed value equals the applied effective value
at that path keeps its authored form, present or absent, and any other
observed value replaces it. Each observed item of a named list is laid over
its applied counterpart, and an observed item no apply declared is added. A
named list inside an observed item holds exactly the items the fragments
observe there, so an applied item they omit is not realized; a named list of
the object itself keeps each applied item no fragment observes, as applied,
because a projection observes the items its blocks realize and no others.
While a block with observed `FieldCoverage` for the kind reads unknown,
an applied item with no observed counterpart is kept in every
list, because that block may hold it. Uncompared fields read as applied and
create no difference. The [coverage rules](#capability-contract) explain
each path. A
present or partial object no fragment renders keeps the applied side, with
the note `observed <state>; <implementation> renders no field, so the fields shown are what apply <op> applied`,
naming each distinct implementation of its present or partial blocks, sorted
and joined by `, ` before `render` when several.

**Attribution.** A projection may name its *holder*, the object whose own
block read it, and the holder's field that names the projected object, as an
installation of `Machine/<m>` that reads the release of the
`MachineInstallProfile` its `spec.os.install.profileRef` names. When fragments
that name holders observe a field differently, their holders are grouped by
the values they observe at the fields in dispute; a holder that observes none
of them joins no group and keeps the object. The group observing the
applied effective values keeps the object; with none, the largest group keeps
it, and a tie goes to the group whose first holder in name order comes first.
Each other group's values form a copy of the object named
`<object>-<first holder of the group>`, followed by `-<n>` from 2 while the
applied revision declares that name or another copy or discovered object
holds it; a name over the kind's limit, or not a valid
name, is not split and its fields read as a conflict above. Each holder of
that group names the copy at its field, which is a difference of the holder,
and the copy carries the note `split from <Kind>/<object>: <holders> observe <path> <value>`.

**Discovery.** A capability that implements `Discoverer` names the kinds its
observation inventories inside the scope its own block owns, as the pools of
a Ceph cluster this context created. Its projection may name an object of
those kinds that the applied revision does not declare: the fragment is the
object's whole spec, admitted as any fragment is, and its notes name each
required field it could not read. Such an object's real side is present and
observed; it is `unmanaged` unless the desired side declares it, and then it
compares as any other object. Discovery never reads beyond a scope the
context owns, so what a host holds outside one is neither listed here nor
taken back by a removal. A comparison restores no data: an object's contents,
such as a pool's objects, are never part of either side.

The name-derived kinds [mutation safety](#mutation-safety) lists read as this
context's own when an abandoned context of the same name left them.

## Live comparison field projections

An unrecorded `diff --observe` invocation can return a separate `projection`
object on its completed adapter record. It shares the 64 KiB result-line
bound. Bootwright hands it to the projector separately from proof evidence,
checks it for bound Secret material, and omits it from operation records and
digests. If its shape cannot be read, the block's live comparison is unknown.

### Observable fields by implementation

Each row names the API fields one implementation's projection observes; a
projection claiming any other field is refused as above.

| Implementation | Object | Observed fields | Notes |
| --- | --- | --- | --- |
| `machine-libvirt-v1` | `Machine` | `spec.hardware.providerRef` | domain state; emulated BMC power |
| `machine-libvirt-v1` | `InfraProvider` | `spec.libvirt.machineProfiles[].name`, `[].diskGiB`, `[].dataDisks[].name`, `[].dataDisks[].sizeGiB`, `[].dataDisks[].media` | missing disks and data disks attached outside the frozen profile |
| `substrate-host-libvirt-v1` | `Network` | `spec.vlan`, `spec.libvirt.bridge` | a tagged leg the host holds on another VLAN or trunk than the frozen ones, and the device it holds ([trunks and VLAN legs](substrates.md#trunks-and-vlan-legs)) |
| `cluster-install-agent-v1` | `OpenShiftCluster` | `spec.nodes[].labels`, `[].taints` | declared labels and taints a node lacks |
| `os-install-anaconda-v1` | `MachineInstallProfile` | `spec.os.version`, held by the `Machine` whose `spec.os.install.profileRef` names it | `ID` and `VERSION_ID` of `/etc/os-release`, projected as the major alone with a note naming the minor under [`toLatest`](managed-os.md#to-latest); the running kernel |
| `storage-ceph-core-v1` | `CephPool` | `spec.replicated.size`, `spec.replicated.minSize`, `spec.application`, `spec.autoscale.mode`, `spec.quota.maxBytes`, `spec.quota.maxObjects` | a pool's own block |
| `storage-ceph-core-v1` | `CephPool`, discovered | `spec.clusterRef`, `spec.nativeName` and the fields above | the cluster block's pools that no applied object declares or derives, each named `<cluster>-<pool>` when the applied revision declares several clusters |
| `storage-ceph-core-v1` | `CephCluster` | `spec.services[]` of `service_type` `osd`, `spec.topology.nodes[].name`, `spec.topology.nodes[].fqdn`, `spec.topology.nodes[].labels`, `spec.topology.nodes[].location`, `spec.topology.nodes[].site`, `spec.image.base`, `spec.image.version` | unplaced OSDs and live orchestrator host settings, including undeclared hosts. Image fields depend on the running monitors and managers reporting one image. A digest cannot establish a tag |

A managed-service comparison uses the running container's image and settings
from a configuration bound to that container's startup digest. It leaves the
settings unread when it cannot establish that the container uses the file.
Probes prove the declared listener ports and the explicit bind address they
reach. A wildcard bind remains uncompared.

| Implementation | Object | Observed fields |
| --- | --- | --- |
| `dns-server-dnsmasq-v1` | `DNSServer` | `spec.image.local`, `spec.image.public`, `spec.forwarders`, `spec.forwardZones` |
| `ntp-server-chrony-v1` | `NTPServer` | `spec.image.local`, `spec.image.public`, `spec.upstreamSources` |
| `proxy-squid-v1` | `Proxy` | `spec.image.local`, `spec.image.public`, `spec.allowedDestinations` |
| `registry-distribution-v1` | `Registry` | `spec.image.local`, `spec.image.public`, `spec.tls.minVersion` |
| `artifact-server-nginx-v1` | `ArtifactServer` | `spec.image.local`, `spec.image.public`, `spec.tls.minVersion` |

With proved domain ownership, an attachment outside the frozen disk bindings projects as custody drift. Removal refuses until the disk bindings are reconciled.

## Bootstrap completion and GitOps readiness

State reconciliation owns the complete-environment GitOps-readiness predicate.
An apply is ready for handoff exactly when:

- the context's latest operation, the one its index names current, is an
  apply that is not a [preparation](managed-os.md#automatic-root-disk-discovery) alone, that apply is
  `done`, and every block in its immutable plan is `done`, which also
  discharges every completion, readiness, access, and ownership requirement
  frozen for that block (below);
- no effect attempt remains unresolved `unknown`;
- no latched required-log fault (`logFault`) still blocks work;
- that apply's [finalization](#state-machine) is complete;
- no cluster sign-on the apply realized is
  [suspended](cli/cluster-sign-on.md), or left suspending or resuming; and
- the context's selected input is the revision, with the bytes, that apply
  froze, so ready never describes an input the apply did not realize.

The predicate reads the latest apply's own plan. After an
[additive apply](#additive-apply), whose plan holds only the added blocks, that
suffices because its admission required every predecessor and every block of
their plans `done`.

Resolved earlier failures, retries, and `no-effect` attempts remain in the
audit history but do not independently make a completed apply unready. The
predicate is derived from authoritative operation state and evidence; it does
not perform another platform effect, transfer ownership, or authorize GitOps
to mutate Bootwright-owned resources, which stay as the
[project's handoff rule](project.md#lifecycle-and-handoff) states and the
[add-on handoff evidence](add-ons.md#gitops-handoff-evidence) lists. Add-on
drivers and other capabilities contribute typed readiness evidence, but cannot
declare the complete environment ready themselves.

A [GitOps bootstrap object](add-ons.md#the-gitops-bootstrap-object) is an
owned object of the apply, created after the blocks the
[last-package rule](add-ons.md#built-in-packages-and-selection) names. It hands that cluster to GitOps without waiting for the predicate
over the whole environment, as the
[project's handoff paragraph](project.md#lifecycle-and-handoff) states, and
transfers no ownership.

`status` reports the predicate as its handoff section: ready, or each reason it
is not, in this order: no apply recorded or a destroy as the latest operation,
an apply that only prepared its kind and targets, the apply not `done`, each
block not `done` in plan order, each `unknown` block once, a latched log fault,
an owed finalization naming the command that finishes it without effects (and,
as an apply over a changed input, then also plans the change), each
cluster whose sign-on reads suspended, suspending or resuming naming the
`bootwright cluster sign-on resume` that restores it (for suspending, after the
`suspend` that finishes the suspension), or unknown when its suspension record cannot be read, and a selected input
that is not the revision the apply froze, which names that revision and
`bootwright diff --context <name>`, whose comparison names what changed. A block
recorded `done` discharges the completion, readiness, access and ownership
requirements frozen for it, because the engine records `done` only after its
capability validated positive evidence and captured the material the block
produces. A latched log fault clears only through
[restoration](#converging-an-effect), which a settled `apply` over
unchanged input performs before it reports; `status` never clears it.

## Mutation safety

- Validate and plan the complete context before the first side effect.
- Admit one mutator per context through a durable lease.
- Immediately before every effect, revalidate exact target identity, ownership,
  authorization, [quiescence](#quiescence-before-removal), dependency integrity,
  and required positive absence.
- A name or controller record may locate a target but never proves ownership or
  identity.
- A Bootwright-created resource requires positive absence or exact agreement
  between recorded and live manager, context, resource, and immutable provider
  identity. A remote report proves only the reporting principal's own resources
  ([remote principals](security.md#remote-principals)).
- Failed, forbidden, unsupported, empty, malformed, or contradictory probes
  are unknown, never absence.
- Foreign, unowned, replacement, and unknown targets refuse without bypass.
- Every refusal identifies the target, evidence, safety reason, and safe next
  action. It never invents a force command.
- Human plan, confirmation, progress, status, and refusal views derive from the
  same immutable plan and registry.

The [safety rules](safety-rules.md) catalog states each rule here with its
risk, proof, stop, exit and the test that holds it.

Not yet met: a libvirt domain, an emulated BMC unit, a managed-service unit
and an artifact-server path derive their identity from the context and Machine
names, so an object an abandoned context of the same name left reads as this
context's own; tracked as [B568](milestones/backlog.md#b568).

Lost-reply recovery is the one case where something other than a recorded
identity proves an object, in two forms. A Ceph resource (placement rule,
profile, pool, image, filesystem, subvolume, export or client) whose create lost its
reply is adopted only beside the attempt record written before the create
and only at the exact frozen shape
([storage resources](ceph.md#resources-readiness-and-access)), each kind
adding its own proofs. Pool and filesystem recovery compare their native IDs
with the [bound read before creation](ceph.md#evidence-pools-images-cephfs).
A KubeVirt Machine
or an add-on cluster object is recovered by its owner mark and a
`creationTimestamp` bounded by the operation's registration
([KubeVirt realization](substrates.md#kubevirt-machine-realization),
[ownership receipts](add-ons.md#ownership-receipts)). The Ceph proof holds only because Bootwright is the one writer of such objects: one
block per native name, under the cluster's
[claims](ceph.md#claims-and-throttle); a writer outside Bootwright on a managed
cluster is outside the guarantee, and adoption never authorizes a removal.

### Power before a new apply or destroy

The operator stops every managed target Machine before starting either flow.
Under the exclusive context lease, the Machine implementation must identify
the target and observe it off, or prove the virtual Machine absent at its
provider. A physical Machine must answer even before its first installation.
Provided infrastructure and the controller stay available. A failed or
ambiguous reading refuses the complete flow with `lifecycle.start-power` before any registration,
credential issue, recovery write or cleanup. It leaves existing records,
logs, staged files and subscriptions intact. The refusal groups Machines by
site when that revision's compiled input is already available. For destroy,
site labels come from the frozen apply's revision. Repeating the command checks
again: the refusal names it with its floor, selection and the tokens its plan
requires, names the stop command of a target read running, and never asks to
stop a target that could not be read; for that one it names the
orphan-acknowledged context deletion as the exit left if it never answers,
and what that deletion abandons
(`TestTheStartPowerRemedyRepeatsTheRefusedCommandAndNamesTheDeletionExit`). Authorization and `--unregistered` leave this condition in force; a destroy
leaves out only a Machine that no step it does not
[abandon](#abandoned-removal) needs off ([power column](#removal-power-column)). It covers
every managed target Machine, those a destroy lists under `Bootwright starts
and stops again` included: they too must read off at entry, and only the
removal's own later stop proof of them, which [quiescence before
removal](#quiescence-before-removal) states, is deferred.
An
entry reading creates nothing on a provider host, no Secret and no token
(`TestStartPowerRequiresClusterAndVMIdentityAndNeverLendsHostedAccess`).

A Machine whose power its host cluster's node Machines contain is read by
containment, never natively, at entry. A KubeVirt Machine whose provider names
`hostClusterRef` declares that cluster (`PowerContainment`); the engine takes
its node Machines from the cluster's installation, in the full plan even when
an automatic preparation freezes fewer Machines
(`TestAnAutomaticPreparationSettlesAContainedMachineByTheFullPlan`), and reads
them first. The hosted Machine counts as off only when every one of them reads
off or absent in the same check; one that reads on leaves it unproved, naming
that node Machine, and nothing reaches the host. A node Machine that is not a
managed Machine of the context, such as a provided or undeclared one, refuses
it naming that node and the exit, declaring the node a managed Machine or
correcting the cluster's nodes
(`TestAContainedMachineIsOffOnlyWhenEveryHostNodeReadsOff`, B1622). Because
containment is a derived proof, the registered removal reads the hosted
Machine directly before its inverse, as
[quiescence before removal](#quiescence-before-removal) states. Two levels of
nesting stay unsupported ([B1181](milestones/backlog.md#b1181)).

Each reading reports one row under `Checks` while it runs and settles with
its outcome, so the wait for a management controller is visible; an apply
first collects the bootstrap passwords
[the Machine contract selects](api/machines.md#managed-lifecycle-enrollment)
before the first reading.

The engine runs entry readings concurrently up to the
[invocation limit](cli/commands.md#command-and-flag-catalog). It does not admit a
write until every target is proved. Cancellation stops further readings from
starting, and the engine waits for in-flight readings before releasing the
context lease. Refusal details list the targets in their planned check order
regardless of completion order.

A staged or additive apply checks its managed fleet. A
[restoring apply](#restoring-apply) checks the Machines it realizes and each
kept Machine an added step [reaches](#staged-destroy); any
other kept Machine reads in either state, as a continuation of its lineage
reads it. A staged destroy refuses a step it takes back, started or not, that
runs on a Machine it keeps unless its removal is complete there and that
Machine is a [kept power target](#staged-destroy), and a restore refuses a step
new to the lineage (`apply.restore-adds-new`,
`TestARestoreRefusesAStepNoStagedDestroyTookBack`), so only a step the restore
re-creates acts on a kept one, and the restore proves that Machine off first
(D288, `TestAStagedDestroyTakesBackAnInstallationNoNodeBootedOnItsKeptNodes`),
unless the staged destroy froze it `on` or `reachable`; after a boot a step is
taken back on a kept virtual Machine only where its removal blanks that
Machine's root disk (`blanks`). A destroy derives its
targets from the frozen work it takes back. Destroy over an incomplete apply
starts a new flow. Continuing the same registered flow, including replacing
a failed destroy over its remaining work, proceeds from the durable records
at either power state. If interrupted bookkeeping must finish before a different
new operation can start, the command checks the targets, finishes that bookkeeping
and names the next command. That command makes its own entry proof. A settled verb needs no reading.

#### Entry set

The decision computes the entry set once, and admission, the plan's
`Power off before running` field and an interrupted bookkeeping's guard all read
it (`TestThePreviewStopsTheEntrySetAdmissionReads`). Automatic preparation
proves off the managed Machines its following installation (which shares
that check) can realize: none pending outside a scoped selection, and none
whose realizing step the lineage started unless that installation, planned
with the targets still pending, adds a step over it (or cannot be planned
yet, when it reads them all). When it cannot prove off only its own
targets, the refusal also names `apply --clusters` of each cluster none of
them is a node of
(`TestAnAutomaticPreparationReadsOnlyTheMachinesItsInstallationCanRealize`,
`TestAnAutomaticPreparationReadsAnOwnedMachineOnlyWhenItsInstallationStepsOverIt`,
`TestAnUnreadablePreparationTargetNamesTheScopedInstall`). An explicit `machine discover` proves off the
Machines it names before it registers, refusing a running one with
`lifecycle.start-power` and leaving no record; the refusal names the same
`machine discover --name` command
(`TestExplicitDiscoveryRefusesARunningTargetBeforeRegistration`); its step
still refuses a target found running later. An explicit preparation reads only
the managed Machines it names, never the owned Machines its plan retains, so
a running owned Machine blocks neither `machine discover` of another Machine
nor `machine enroll`, whose provided targets need no reading
(`TestAnOwnedRunningMachineBlocksNoExplicitPreparation`). `machine inventory` reads saved
records, registers nothing and reads no power. The plan golden of every
corpus input pins the fresh apply and destroy entry sets
(`TestEveryCorpusPreviewStopsWhatAdmissionReads`); the preview of an
automatic preparation stops the fleet its admission reads
(`TestAnAutomaticPreparationPreviewStopsTheFleetItsAdmissionReads`).
The same entry proof admits OpenShift and Ceph Machines alike (D293). A
fresh destroy proves every managed target off at entry, and a destroy over a
destroy stops every managed target before its first effect
([quiescence before removal](#quiescence-before-removal)); nothing else
re-reads a released bare-metal node's power except the fresh off reading of
the [power session](#power-session).

#### Power session

Only the engine powers a Machine on: no capability holds a power port
(`TestNoCapabilityPackageCallsPowerMachine`), and the one narrow port a
capability holds, `ReleaseHosts`, only ends its own step's hold early. Each
invocation keeps one power session per Machine, shared by every step that
needs it on; a Machine is left as found on every exit (OD55, D306).

- A step that needs a Machine `on` (an `on` row of its frozen
  [removal power column](#removal-power-column), or a kept managed Machine an
  `on` row of a restoring or additive apply step's
  [apply host column](#apply-host-column) names) holds it before its
  capability runs (`TestAnAddedStepNeedsTheKeptMachinesItReachesOn`,
  `TestARestoredRunningStepStartsItsKeptNodesAndReturnsThemOff`). The
  restore's proof-off set and that set read one table
  (`TestRestoreAndAdditionShareOneReachTable`), which the preview of a fresh
  or continued apply lists as `powersOn` for its unfinished steps
  (`TestAContinuedRestoreListsTheKeptMachinesItStarts`). Any other power-on refuses
  `engine.power-undeclared` before that Machine is read, recorded or driven;
  a Machine the step's declared rows already hold is returned as found
  (`TestAnUndeclaredPowerOnRefusesPowerUndeclared`).
- The first holder reads the Machine fresh, identity re-proved. One read on
  stays on and is never powered off by the session. One read off gets a power
  intent, the Machine, its realizing block, the operation and the step, in the
  operation area's root record (`operationstore.PowerIntentsVersion`) under
  the recording boundary, and only once that intent is durable is it started
  through its registered power path with its own block's binding. A Machine a
  staged destroy keeps running is started with no intent and left on. A
  managed-OS Machine read off first has its media ejected and read empty, so
  an interrupted installation's installer never boots
  (`test_the_eject_and_the_second_read_precede_the_empty_device_proof`). An
  unproved reading refuses `destroy.in-use`; a start that fails refuses
  `lifecycle.start-power` and leaves the intent for the put-back.
- When no running step holds a Machine and no selected unfinished step of the
  invocation still needs it on, and only after the step's attempt recorded its
  outcome, the session puts it back: it reads the Machine, stops it if it
  reads on, reads it again and removes the intent only when that reading
  proves it off. The invocation's exit puts back every session still open,
  after every worker and adapter run has ended, under the recording boundary
  with a ten minute bound per Machine, on success, failure, cancellation and
  deadline alike. Each intent left open adds `lifecycle.power-left-on`, naming
  the Machine, the operation, the step, `machine stop` and, for a destroy, the
  attended abandon exit; `status` lists it under `powerIntents`.
- A stop step that proves a Machine off closes its intent. A step whose column
  needs a Machine `off` on behalf of another step (a retired consumer's nodes,
  a staged destroy's kept host) reads it fresh just before it runs, after any
  open session on it is put back; one read on refuses `destroy.in-use` before
  the step's capability runs (principle 5 of TC-W5).
- An invocation that starts no flow (a continuation, a destroy over a destroy)
  adopts every open intent with its recorded found power and puts it back at
  exit, and a step that needs the Machine reuses it with no second start. A
  fresh flow's entry set adds every Machine an open intent names, so a Machine
  that reads on refuses `lifecycle.start-power` before registration and one
  that reads off has its intent closed once the operation registers; an intent
  whose Machine the records no longer identify refuses the same stop, naming
  the orphan-acknowledged context deletion. An intent the entry did not read
  (one a scoped preparation leaves out) stays the other operation's, and the
  session never powers that Machine under it. A step of the fresh flow that
  needs it on reads it: read on refuses `lifecycle.start-power` naming that
  operation and step
  (`TestAForeignIntentOnAMachineReadOnRefusesAndIsNeverPutBack`); read off,
  the intent is taken over, rewritten under this operation and step before
  the start, named by the warning `lifecycle.power-intent-taken-over`, and
  put back and reported like the flow's own
  (`TestAForeignIntentOnAMachineReadOffIsTakenOverBeforeTheStart`). A
  destroy whose frozen relaxations abandon a Machine closes its intent
  without reading or driving it, in a fresh flow as in a continuation
  (`TestAFreshDestroyThatAbandonsAMachineClosesItsIntent`). Day-2
  `machine start` and `machine stop` never write intents.

The intent record is one root file of the operation area, never an operation
directory, and the removal reserve holds a full record
(`TestTheRemovalRoomHoldsThePowerIntents`); it is read and written only
through exact-bytes expectations and fails closed on any other shape
(`TestPowerIntentsRecordFailsClosed`). Cleanup revalidates identity, records
its release before the session shuts the Machine down, and proves the
required power state before destructive work continues. A power reading
supplies neither ownership nor authority to erase.

#### Apply host column

An apply freezes, on each block, its host column (`hosts`): one row per
Machine the step reaches, as the [staged destroy](#staged-destroy) defines
reach, marked `placed` when the step lands on it, with its apply power need:
`off` on the Machine a step realizes and, for a step whose capability
declares `off` entry power, on each Machine it boots (its own host and the
hosts its dependencies' own steps name, never one reached through a
cluster-stage dependency); `on` on every managed Machine (one a block of
the plan realizes) of a step that declares `running`; `none` otherwise, so
a provided Machine is never a start target and a step that powers its own
Machines starts none. The freeze reads the plan the step's
dependencies resolve in: the frozen plan, the merged lineage of an addition or
a restore, or, for a continuation that merges a fresh dependency into a
pending step, the merged order, which freezes that step's column again. The
column is part of the plan bytes and its digest; no request comparison and
no inert-update proof reads it. The kept-host proof reads
`placed` rows; the restore's proof-off set reads every row; the
[power session](#power-session)'s start set and `powersOn` read `on` rows,
and a step's own `power-on` and `power-off` impacts name only Machines its
column needs `off`, which it boots itself
(`TestEveryApplyPowerImpactIsTheStepsOwnBoot`). A first apply's entry set
includes every realizing Machine step. An additive apply proves off only the
Machines whose added blocks freeze an `off` row, so adding a step that only
needs hosts running requires no outage. A frozen apply block without a column refuses
`engine.other-build`. An `on` and an `off` need on one Machine that the
apply order puts neither way refuses the apply, or the merged
continuation, before registration with `plan.power-conflict`; two `on`
needs never conflict. Held by
`TestAnUnorderedOnAndOffApplyNeedRefusesPlanPowerConflict`,
`TestNoCorpusApplyPlanHasAPowerConflict`,
`TestEveryApplyColumnEqualsTodaysPlacementAndReach`,
`TestEveryMachineBlockDeclaresOffOnItselfInItsApplyColumn`,
`TestANestedStepNeedsOnlyItsBootHostsOff`,
`TestAMergedContinuationFreezesTheColumnOfAStepWhoseEdgesMerged`,
`TestAColumnAloneNeverUnprovesAnInertUpdate`.

#### Removal power column

A destroy freezes, in each removal step's inverse, the power it needs on each
Machine (`hosts`: `off` or `on`, sparse, so a Machine the step needs nothing
of has no row) and its influence, the Machines its services can change. One
derivation reads only the step's [facts](#capability-contract):

| Rule | Step | Need |
| --- | --- | --- |
| a | realizes its Machine | `off` on it |
| b | covers its own Machine, other than `waived` ([coverage](#retirement-need-and-host-coverage)) | `off` on it |
| c | pre-stop removal | `on` on its own Machine |
| d | does not retire, with an online removal | `on` on each Machine it runs on or effects live on, except one it realizes, and on each node of the cluster containing its power |
| d | does not retire, taken back online from kept hosts | `on` on each of those hosts |
| e | waits on an online retirement | `on` on each Machine named, retired or not |
| f | a retired provider whose consumers leave with their nodes | `off` on those nodes (D293) |
| g | a staged destroy's step with kept hosts | `on` on each when taken back online, else `off` |
| h | bound, or a node of a cluster (influence) | the union of the Machines it runs on, is a node of, retires online and keeps online |

A wholly [abandoned](#abandoned-removal) step keeps no row, and a step keeps
none on a Machine whose part on it is frozen `abandon` or `powered-off`, as
neither is ever powered for that step. A Machine the plan abandons through any
step keeps no `on` row in any step, so the session never boots it; its `off`
rows stay (`TestAMachineAbandonedThroughAnotherStepKeepsNoOnRow`); a Ceph
manager host is [never abandoned](ceph.md#manager-retirement). Influence is
unchanged. The order its
facts set stays, so a powered-off host's erase still follows its online
retirement
(`TestStartPowerAndQuiescenceSkipOnlyTheAbandonedMachine`,
`TestAPoweredOffDataHostFreezesInItsClusterStepAndKeepsItsEraseStep`).

An `on` row is a [power session](#power-session) start: the engine starts
the Machine for the step and returns it as found, and renders one `power-on`
and one `power-off` impact for it in the step's frozen impacts; no capability
writes a power impact of a removal. A step may hold an `off` and an `on` row on one Machine; across steps, an
`on` and an `off` need on one Machine that the frozen graph orders neither way
refuses the destroy before registration with `plan.power-conflict`, naming
both steps and the Machine, as does an `on` need ordered after a rule a or b
step; two `on` needs never conflict. Every later
decision recomputes the column and refuses `destroy.inverse-moved` when it
differs. A fresh destroy's entry set is the realizing steps of the Machines
its frozen column needs `off`, so it leaves out a Machine only abandoned
steps need off and still reads a powered-off one off; an apply keeps its
entry set.

## Removal quiescence and order

The [mutation safety](#mutation-safety) rules applied to removal: what must be
quiet before a step runs, and the order of the online and pre-stop steps.

### Quiescence before removal

The engine supports the online ordering below. The removal phases are the
pre-stop inverses, the online cleanup and the retirement of hosts.
[Ceph removal and concurrency](ceph.md#removal-and-concurrency) owns Ceph
removal while hosts survive it, retirement with virtual hosts, physical
retirement of bare-metal hosts, and the consumer-quiescence and cleanup
proofs.

A step a [staged destroy](#staged-destroy) takes back on kept Machines that
stay running derives its quiescence from its frozen `keptHosts` admission,
which every invocation proves again from the records, never from a stop
proof: its removal then runs online on those Machines, proved `on`, as
[a never-used Ceph cluster on kept hosts](ceph.md#a-never-used-cluster-on-kept-hosts)
does.

A storage effect whose every host meets its
[retirement need](#retirement-need-and-host-coverage), a Bootwright-owned
virtual Machine destroyed by the same removal or a physical host its
[physical retirement](ceph.md#devices-and-destructive-ownership) covers, is
retired with them, provided no
consumer of its produced output, or of an effect removed before it, survives
the removal on a kept managed Machine: each consumer's cluster must leave with node Machines the same
removal deletes (owned virtual, not only erased) or releases (bare-metal
[managed power targets](#power-before-a-new-apply-or-destroy), D293); otherwise,
as when the removal keeps a node it installed, or cannot read or locate the
consumer, it refuses before registration, before any quiescence probe and whatever a capability
would answer, naming the consumer and what it consumes. A consumer whose kept
Machines are all provided does not withhold retirement: it is warned and
frozen as a [consumer edge](#consumer-edges) states. The apply's `--dry-run` preview
warns of each such consumer with `plan.consumer-outlives-destroy`, from the
decision taken over the apply's inverse. It is not an
online effect, its Machines are `Power off before running`, its quiescence derives from
their stop proof, and its inverse and removal observation record retirement
from its request without contacting the hosts, as its image and host blocks'
local destroy runs do, except a physical cluster with a retained root or
provided tiebreaker, whose [retirement](ceph.md#manager-retirement) starts them.
The refusal holds for any host-bound provider whose output a surviving
consumer reads, whether or not it retires with its hosts
(`TestANonRetiringHostBoundProviderRefusesASurvivingConsumer`), and
[consumer edges](#consumer-edges) extend it to a declared service use.

Bootwright removes and replaces only what is out of use. Every quiescence
answer is read by a probe or derived by a stated rule: a Machine capability
(libvirt, KubeVirt, vSphere and bare metal, which reads power through its
management controller as at entry) and the libvirt provider host probe; any
other capability names the rule its own spec gives, and a managed service
follows [consumer edges](#consumer-edges)
(`TestEveryQuiescenceProbesOrNamesItsDerivation`). A probing Machine
capability proves its targets stopped from native state; a silent or
unreadable target is unproved and refuses. Beyond
the entry reading, a fresh removal proves every affected Machine that probes
quiescence stopped before registration, except a Machine whose proof follows
an online effect or a pre-stop block, and a contained hosted Machine, all below; a destroy over a destroy proves every managed target
stopped at its stop step before the first effect that needs it. It reports
`destroy.in-use` with the stop commands of the targets read
running (or the remedy a capability names when no stop settles its block),
and makes no effect when any target is live or unproved; a target it could
not read gets no stop command but the remedy its capability names or the
access to restore, each with the exact repeat, then the orphan-acknowledged
deletion left if it never answers, in the gate and in a stop step alike
(`TestTheRemovalGateNeverAsksToStopAnUnprovedMachine`,
`TestARemovalGateOverASilentProviderHostNamesTheDeletionExit`,
`TestAStopGroupNeverAsksToStopAnUnprovedMachine`). A capability that read the
target and refuses its removal by design keeps its own remedy alone
(`TestARemovalGateOverATargetRefusedByDesignKeepsOnlyItsOwnRemedy`). When
every finding is such a refusal naming one catalog stop, the gate reports it,
not `destroy.in-use`
(`TestARemovalGateRefusedOnlyByOneCapabilityStopReportsThatStop`). Each Machine inverse revalidates its target
just before removing it.

#### Online and pre-stop removal order

A block is online when it does not retire and row d of its
[power column](#removal-power-column) states `on` for a Machine: its effects
are removed while those Machines remain reachable. Only Machine blocks whose inverse dependency closure contains
such an effect defer the initial stop proof; like every managed Machine, they
are also `Power off before running`, because entry proves them off first. The
plan lists under `Bootwright starts and stops again` every Machine an `on` row
of an unfinished step names, in plan order, then a continuation's adopted
intents: the [power session](#power-session) starts each it finds off and
returns it off (`TestTheStartAgainLinesAreTheColumn`); a kept Machine a staged
destroy keeps running is listed under `Bootwright starts and keeps on` instead
(`TestTheDestroyPreviewWordsEachSessionStartTruthfully`). The
engine durably completes every required online effect before probing all
remaining deferred Machines. A deferred Machine still running is stopped
gracefully through its identified power path and proved stopped; an unproved
target blocks every deferred Machine inverse, and repeating destroy continues
the registered removal once the stop can be proved. It never repeats an
online effect already durably completed. Unknown or failed online cleanup
cannot admit Machine or substrate deletion.

An installed Machine a frozen online retirement needs stops at that
retirement's stop step, after the retirement is durably done
(`TestResumedOnlineRetirementProvesCleanupBeforeStoppingItsHost`).

A KubeVirt Machine whose provider names `hostClusterRef` is such an online
effect: its VirtualMachine is reached only
through the API of a host cluster the same removal takes down, so it is
removed while that host answers, and the host's own Machines, whose
inverse dependency closure contains it, are listed under `Bootwright starts
and stops again`. Entry proves those host Machines off and settles the hosted
Machine off by [containment](#power-before-a-new-apply-or-destroy); no
removal reads it before registration and no stop step holds it. Once
registered, before the inverse of a hosted Machine or of any block that
follows one, the [power session](#power-session) holds the host's node
Machines on, as the step's `on` rows, and returns them as found after the
last step that needs them, on failure too; no capability starts them
(`TestNoCapabilityPackageCallsPowerMachine`).
In a fresh or resumed destroy, each inverse begins with a new read of every
hosted Machine it acts on or follows, on access lent to the Machine's attempt
(`TestANestedVirtualMachineIsReadAgainBeforeEachInverseThatFollowsIt`).
A running VM with a proved apply identity is stopped once per invocation
through registered power, on access lent the same way, and read again
(`TestARegisteredHostedStopRunsOnlyOnAccessItsAttemptLends`). Registered
power only stops a hosted Machine. A stop failure names the Machine and
points to the inverse attempt that recorded the output
(`TestAFailedHostedStopNamesItsMachineAndTheAttemptThatLoggedIt`).
For a host this run started, the engine repeats unanswered reads, failed
lends and incomplete runs every 30 seconds for at most 45 minutes
(`TestANestedRemovalWaitsForTheHostItStartedToAnswer`).
One still running or unread, such as one whose apply never proved it, refuses
`destroy.in-use` before any of those inverses, naming the start of the host
Machines, the stop of the VirtualMachine and the repeat
(`TestANestedVirtualMachineRunningOnAnUndeclaredNodeIsStoppedBeforeAnyRemoval`,
`TestANestedVirtualMachineThatKeepsRunningRefusesBeforeAnyRemoval`). One its
host left unanswered names why the reading failed and, in place of the stop,
which needs the same host, waiting for the host to answer and the repeat
(`TestANestedRemovalWhoseStartedHostNeverAnswersNamesWhy`).
After the online effects, the stop step stops the host Machines and proves
them off before their own inverses, so a whole destroy with the host Machines
off at entry completes with no manual power step
(`TestANestedClusterIsAppliedOnAHostThisContextBuildsAndDestroyedFirst`).
A run that fails or is interrupted returns the host Machines the session
started off at its exit; one it cannot return keeps its power intent and
refuses `lifecycle.power-left-on` with its stop command
(`TestAFailedNestedRemovalReturnsTheHostMachinesOff`,
`TestANestedHostStartThatFailedLeavesNoOpenIntent`), as for released
bare-metal host Machines
(`TestANestedClusterOnABareMetalHostIsDestroyedInOneRemoval`). Its
inverse revalidates the instance immediately before deleting the
VirtualMachine, reading an instance already absent as absent. Its provider
proof's removal reads nothing and lends no access, so it mints no token and
needs no running host. A host on Machines that probe no quiescence, such as
bare metal, defers no Machine, and a provider naming an external host through
`kubeconfigRef` is no online effect.

The preview shows each step's frozen removal phase. Its human rows say
`before Machines stop`, `while hosts run`, or `after Machines stop`.
A capability opts a block into the pre-stop phase through its facts. It does so only for an inverse that touches its own Machine's guest
and its own published content and that no other block's inverse or retirement
reads, such as an installation's unregistration from its subscription service.
Machine blocks whose inverse dependency closure contains such a block, and
that no online effect already defers, skip the initial stop proof. The removal plan freezes
that order as edges: a pre-stop block waits on no step, each step that waited
on one waits on what it waited on instead, and every other step without
another wait waits on every pre-stop block, its original edges kept in
`inverted`, so no order between two other steps is lost
(`TestARemovalFreezesItsPhasesAndTheOrderTheRunFollows`). A block whose facts
state both an online and a pre-stop removal refuses `engine.request-defect`
before registration
(`TestABlockDeclaringOnlineAndPreStopRemovalIsRefusedAtFreeze`). Once the
removal registers and every unproved effect is resolved, the engine runs every
pre-stop inverse first and starts nothing else until each has durably
completed. It then proves those Machines stopped before any other inverse: a
live or unproved target pauses the registered removal with the stop commands,
and repeating destroy after the operator stops them continues it without
repeating a completed pre-stop inverse. A failed pre-stop inverse fails the
removal before any other inverse runs. Pre-stop deferral never defers a host
for retirement: a storage effect retired with its hosts stays retired and its
retirement runs after the stop proof. A destroy may name, with
`--unregistered`, Machines whose guest-side pre-stop removal the operator
performed outside Bootwright; the removal plan freezes that name, and the
pre-stop inverse of those Machines' blocks removes nothing from their guest
([managed OS](managed-os.md#rerun-after-manual-unregistration)).

#### Removal evidence and the initial stop

Every execution and quiescence probe carries its immutable owning apply
identity. `ApplyProved` supplies detached frozen blocks and durable completion
evidence only from the transitive dependency closure of that original apply.
Every invocation also receives `ApplyPreparations`: the preparations the
owning apply's own attempts of the same block recorded, in attempt order and
unread, or none when that apply never started the block. Every invocation of a
destroy block also receives `RemovalPreparations`: the preparations its own
removal's attempts of the block recorded, in attempt order and unread. When
they recorded none and its capability carries removal preparations
(its `Contract()` record), it receives instead every attempt's
preparations of the nearest same-source removal it replaces that froze the
block with the same request digest and recorded any. Removal reads both through the active operation store, without
reopening the workspace lock. Context renames and a new removal identity do not create a new
Ceph monitor-map incarnation or substitute a currently observed host key. Missing original
evidence refuses before dependent effects.

The operator supplies the initial stop under the [power entry rule](#power-before-a-new-apply-or-destroy). The [power session](#power-session) may subsequently start a Machine a cleanup needs on and return it as found before removal continues. `data-loss` acknowledges destruction; quiescence independently proves
nothing is using the data. A native daemon list alone proves neither consumer
quiescence nor the removal of OSD data, credentials and SSH authorization.
The [storage contract](ceph.md) owns those additional proofs.

#### Stop steps

A removal plan freezes each group of Machines it stops as a stop step, an
engine block of kind `StopGate`, whose members are the Machine blocks whose
[power column](#removal-power-column) states `off` for the Machine they
realize: `gate-managed` holds every managed one no other step stops (D293,
`TestTheTemplateDestroyFreezesTheConsumerStopGroup`) and every first step
waits on it; `gate-pre-stop`
waits on every pre-stop block and every later step waits on it; `gate-online`
waits on every online effect and on what its Machines wait on; and
`gate-retirement-<n>` waits on the online retirements of its hosts, the first
common step after them waiting on it. The preview lists them as steps, so its
order is the run order (`TestThePreviewOrderIsTheRunOrder`). A stop step's
attempt stops its Machines through their registered power path and proves them
off (proof `power`); one whose Machines this invocation's entry proof read off
and no step or capability started since settles from that proof (`entry`,
`TestAGateSettledByTheEntryProofReadsNoPower`,
`TestAFreshRetirementGateReadsPowerAfterItsRetirementStartedItsHosts`); one
whose Machines keep-going holds back records `held`; and a Machine that reads
no power is probed before the attempt, a live one pausing the removal. A
Machine that does not follow the retirement naming it refuses the plan
(`engine.records-damaged`), and a stop step states nothing its Machines do
not derive. No block is in two stop steps, so a plan holds at most one per
Machine block, and neither they nor their requests count against the plan's
block and request bounds. A stop step's content digest is a fixed version label, not a hash of its
run code, so a change to the stop step's run code moves no contract fingerprint. A continuation proves a done stop step again before its
next dependent
(`TestADestroyOverADestroyStopsEveryManagedTargetAtItsGate`), and resolves an
unknown one by reading its Machines' power, retrying it while one runs. A
stop step that finds running a Machine whose power session put-back failed
stops it before its removal and closes its intent
(`TestALostPutBackLeavesTheRetirementGateToStopTheHostsAndCloseTheirIntents`). Stop steps own nothing, and their
Machines and edges are proved like the phases (`destroy.inverse-moved`).

## Controller-host protection

The controller is an OS-ready provided Machine and remains outside selected
cluster node membership under
[the API relationship](api/environment.md#controller-machine). That declaration
alone does not prove live host identity or ownership.
[Controller setup](controller.md) defines prerequisite preparation and uses
[Workspace host binding](contexts.md#controller-relationship-and-host-binding).

A controller-hosted service effect runs only under verified host binding and
the stable conflict identities of the
[host reservations](infrastructure-services.md#host-reservations), which give
shared ports, paths, service instances and other exclusive host resources
cross-context ownership, conflict refusal and recovery evidence. Context-local
leases remain necessary but do not coordinate two contexts targeting the same
host. A managed network keeps off the host's own links and routes under the
probe of [provider host realization](substrates.md#provider-host-realization).

A fresh removal proves, before its plan is presented and again under the
exclusive context lease before it resolves an effect, probes quiescence or registers,
that controller setup completed on this host, that this host is the host the
controller state records, and that a binding the controller state records for
the context names this host. A fresh removal over a context the controller
state records no binding for proceeds once that host is proved: no apply can
bind a context that holds an incomplete operation, the removal is that
context's exit, and the apply after it binds the context again.

An apply, a destroy and a bounded run must preserve the controller OS, power,
Bootwright runtime, Workspace state, keyring and evidence needed to continue or
remove owned resources. A bounded
[power request](substrates.md#identity-and-power-operations) therefore refuses
the environment's controller Machine and any target whose reported system
identity is the controller host's own, and it acts on a physical Machine only
under a current pin or a fresh proof of its complete MAC set. An owned service
may be removed only through its frozen inverse when remaining operations no
longer depend on it. Selecting a Machine as the controller never grants ownership of
the host, its runtime or another context's services.

Controller setup, immutable execution dependencies and locally hosted services
have separate owners. Plans must model their actual readiness relationships
without converting every Machine address or service reference into a readiness
edge. Missing, changed or unprovable controller bindings refuse the affected
operation, except a missing binding beneath a fresh removal, which proceeds on
a proved host as above; continuation never silently substitutes the invoking host or moves
context state. Migration and complete-store restore require their own defined
recovery journey.

## Retirement need and host coverage

Every capability answers `lifecycle.Hosts`, the Machines its block's effects
live on and how, each a `capability.HostUse`: `boot` (reached through the
host's BMC, boot media or installer before its operating system exists),
`placed` (on its operating system) or `listens` (placed and publishing
listeners); an empty answer names no host, and a contract test fails a
binding that gives none (`TestEveryCapabilityAnswersItsHosts`). A capability
never says whether a host is installed or provided: the engine derives each
host's role from the removal plan. A host is installed when a block of the plan
realizes it (its `realizes` link); provided when a block holds instead
the host's hardware claim (its `claims` link), or
when the step's `runs-on` facts leave it out of the hosts that must leave
with it, as each Ceph step does for a tiebreaker its request marks provided;
otherwise its role is unknown. A host its `runs-on` facts name that its
`Hosts` answer omits is unknown too. A host-bound step retires with its hosts
only when some host is not provided and every such host, installed or
unknown, has a witness as below, so an installed host a narrowed destroy
keeps holds the step to its own removal and is never a survivor
(`TestAHostTheLineageRealizesNeverSurvives`). A host the plan deletes, or
whose Machine it releases, leaves with it, by the rule a consumer's nodes
follow in [consumer edges](#consumer-edges), and is never a survivor either. A provided host survives the
destroy and needs no witness
(`TestAnInstalledOrUnreportedHostNeedsAWitness`).

Each step's provided hosts, and only those, are frozen as the step's
`survivors`, each with the step that removes the step's effects there or
none, meaning they are left on the host: a step that runs its own removal
removes them; a step that leaves with its other hosts leaves them, unless
its own removal, or that of a later step it leads to, declares that it
cleans that host (`lifecycle.SurvivorCleanup`), as a stretch cluster's core
block does for its
[provided tiebreaker](ceph.md#a-provided-tiebreakers-removal)
(`TestAProvidedHostSurvivesAndNeedsNoWitness`,
`TestALaterCleanerRemovesARetiredStepsEffectsOnASurvivor`). The preview and the destroy
result list each step's survivors, so the operator sees what a destroy
leaves on a host it does not remove. A continuation whose build computes
another survivor set or another answer for what is left refuses
`destroy.inverse-moved` before any effect
(`TestAContinuationWithMovedSurvivorsRefusesBeforeAnyEffect`).

Whether a host-bound step retires with its hosts is matched between two
declared facts, never read from one yes-or-no answer. Each Machine-level
removal declares what it covers of its Machine (`lifecycle.HostCoverage`),
read from its frozen request and relaxation: `deleted` (a libvirt, KubeVirt
or vSphere Machine), `root-erased` or `root-cleared` (a physical erase that
targets the root, overwritten or with its metadata cleared, "cleared, not
sanitized"), `data-disks` (a physical erase of data disks alone, which keeps
the root) or `waived` (an erase waived with `erase=<machine>:retain`). A
deleted Machine and an erased or cleared root are gone; the other two keep
the root. Each host-bound step declares its need in its `Contract()` record:
`root-gone`, met only by a coverage that leaves its host's root gone, for an
effect that lives on the root (the managed host firewall, disk discovery); or
`host-released`, met by any coverage of the host or by a terminal release the
plan holds for it (`lifecycle.HostRetirement`), for an effect whose service
answer releases the host (every Ceph host-bound step, sign-on included,
whose [physical retirement](ceph.md#devices-and-destructive-ownership)
accepts erased, cleared or waived OSD disks). A step that declares
`host-released` but whose release covers only the roots its request keeps
(`lifecycle.RetainedRootRelease`), as a Ceph step whose request names a
physical host's root for erase, needs `root-gone` for that block; a
`waived` coverage meets it too, since such a step takes its own state off the
root the waiver keeps (B2066), while a data-only erase does not
(`TestAStepReleasingOnlyKeptRootsNeedsAnErasedRootGone`). A host-bound step with no known
need never retires with its hosts, and a contract test fails a binding that
declares none (`TestEveryHostBoundCapabilityDeclaresItsRetirementNeed`). A
step whose need is not met takes back its own effect: the host firewall of a
physical Machine whose root a data-only or waived erase keeps runs its
[online removal](managed-os.md#firewall-requests-and-removal) after the Ceph host cleanup,
and is never recorded removed without contact. The removal plan freezes each
coverage as the Machine step's `covers` and each need as the host-bound step's
`needs`, beside `leavesWith`.

In the [removal power column](#removal-power-column) a step that retires
with its hosts needs no power on them beyond its online retirement, and a
retired provider needs its leaving consumers' nodes `off` (D293); a covering
Machine step needs its Machine `off`
(`TestARetiredStepNeedsNoPowerAndItsMachineNeedsOff`).

A `leavesWith` record is final only once every step it leaves with is done.
A replacement of a removal takes over, besides every step not done, each done
step that leaves with a step that is not, and plans it again under the
replacement's coverage, so a waiver added after a failed root erase turns the
firewall's record into its online removal instead of leaving it recorded
removed (`TestAReplacementPlansAgainAStepWhoseCoveringEraseFailed`). Each
step the replacement takes over stays ordered behind every step it followed
through a done one, so under an unchanged coverage it leaves with its host
again (`TestAnUnchangedReplacementRetiresTheReopenedStepWithItsHostAgain`). A
continuation of the same removal runs nothing a done step already settled.

### Consumer edges

A block that owns no Machine is out of use only when each consumer edge leads
to a consumer the same removal deletes or releases off. An edge is a produced
input, a host-bound host, or a declared service use: a binding that answers
`lifecycle.ServiceConsumer` names the service kinds whose frozen dependencies
it keeps using at run time (provided time: `NTPServer`; an installation:
`DNSServer`, `NTPServer`; a cluster installation: `DNSServer`, `NTPServer`,
`Proxy`), and each such managed service its block depends on has an edge to
it. A consumer is located on its hosted home's node Machines, else on its own
hosts; a produced-input consumer leaves when every located Machine leaves
(deleted, or released and realized), and a service consumer when every one
not abandoned does. One fold over both edge kinds classifies each consumer
that stays. A consumer on a kept Machine the removal installed, or one whose
inputs, service use or location cannot be read
(`TestAnUnreadableServiceUseOrLocationCountsAsSurviving`), is a survivor: a
produced-input one withholds its provider's retirement as
[quiescence before removal](#quiescence-before-removal) states, and a service
one survives its own provider alone, retiring nothing less
(`TestAServiceEdgeJoinsTheFrozenRemoval`). Every survivor refuses
`destroy.consumer-survives` at every invocation, in the preview, the removal
preview and a continuation too, before registration or before any further
effect (`TestAKeptManagedServiceConsumerRefusesOnEveryInvocation`,
`TestAContinuedDestroyRefusesANewlyKeptManagedServiceConsumer`). A consumer
whose kept Machines are all provided, of either edge kind, is outside the
guarantee; a kept Machine a narrowed removal neither installs nor claims is no
provided host
(`TestAServiceConsumerOnAMachineANarrowedRemovalNeitherInstallsNorClaimsSurvives`): the apply warns of it with `plan.consumer-outlives-destroy`, and
the destroy freezes on the consumer's step one engine-written `retained` line
per kept Machine, class `configuration` at that Machine's root, reason
`outlived-provider`, naming the Machine, the consumer and the removed provider,
and shortened deterministically to fit an effect object by dropping the
Machine, which its location names, then the consumer, which its step names
(`TestAnOutlivedLineFitsAnEffectObjectAtMaximumNameLengths`);
every invocation's preview and result repeat it as that warning, and leave
that setting as it is (`TestAProvidedProducedInputConsumerIsRetainedAndWarned`,
`TestAProvidedServiceConsumerIsRetainedAndWarned`,
`TestAProvidedHostConsumerOfAManagedNTPServerIsWarnedAndNamed`). No
capability may claim that reason. A continuation derives the lines again
and refuses `destroy.inverse-moved` when they differ, as for every
[removal disposition](#removal-dispositions). The removal gate hands each
managed service the provided consumers that outlive it, and its quiescence
answer names them and stays quiescent
(`TestAManagedServiceQuiescenceNamesItsOutlivingConsumers`).

## Physical disk safety

Existing operator-owned bare metal is the explicit external-substrate
exception: Bootwright never claims ownership of or destroys the physical
machine. Before changing it, an implementation must durably hold an exclusive
context claim, prove the exact management controller/System identity, prove
the complete live MAC set matches the immutable `Machine`, select one whole
root disk by a durable identity of the
[root-disk rule](api/machines.md#root-disk). The selector resolves to exactly one whole
disk, never a kernel device name another boot may give another disk. The implementation must prove the
machine is off, and consume `data-loss`. The live MAC set matches when the MACs
the system reports for its own network ports, a management controller's host
interface excepted, are exactly those the `Machine` declares, no more and no
fewer; every proof of a physical machine, the installer's included, uses this
one predicate. The claim serializes use but cannot replace any live proof.
[Physical machine realization](substrates.md#physical-machine-realization)
holds the claim and the controller-side proof, and
[physical installation](managed-os.md#physical-installation) repeats that proof
immediately before it boots and again inside the installer itself. A declared
[firmware write](substrates.md#physical-firmware) is such a change: it runs
only after those proofs, inside the installation apply that consumes
`data-loss`, shows as that block's `configure-firmware <machine>` impact, and
is set-only: no removal reverts it. A declared
[install-time clear](managed-os.md#physical-data-disk-clear) of a Machine's data
disks is another: it runs only inside the installation apply that consumes
`data-loss`, after the in-installer proofs of every disk it names, shows as one
`clear-disk <machine> <wwn>` impact per disk, `serial:<serialNumber>` standing
for the WWN of a disk declared without one, and no removal reverts it.

The interval between the controller's last proof and the installer's first
write is a residual race, not an ownership proof. No MAC set, root-device hint,
power-off state, context claim or `data-loss` authorization closes it, and none
is described as closing it. The managed-OS installer narrows it with its
in-installer check without eliminating it; the agent installer binds a host by
declared MACs and root-device hints and offers no supported hook before disk
erasure. The physical Agent [Linux preflight](openshift-clusters.md#linux-root-preflight)
uses an earlier read-only RAM boot as the disk proof for an explicit single-disk
opt-in and retains the live controller, identity and power checks. Every
physical install fails closed at its declared proof boundary and passes
real-hardware qualification before it is called supported; firmware identity, hotplug and cache semantics are never inferred
from passing unit tests.

Omitting the opt-in physical erase policy retains the machine and its installed
system. Offline erase follows its separate
[safety contract](#opt-in-physical-logical-overwrite). A fresh physical
apply starts with the Machine proved off, so the
[install marker](managed-os.md#replay) of an installation another store left
on its disk cannot be read before the boot: the `data-loss` authorization its
installation consumes is the only guard against overwriting it. Two online writes
to a physical disk are outside these offline proofs, because each runs on a
host that is up: the [bounded owned clear](ceph.md#devices-and-destructive-ownership)
of an interrupted OSD creation and the
[erase-free cleanup](ceph.md#a-never-used-cluster-on-kept-hosts) zap of a kept
host; each follows the device identity and ownership proofs stated there.

An erase recognises the root disk under the
[disk action rules](api/machines.md#data-disks-and-disk-actions) at three points,
each comparing what it can see. Admission and the erase request compare each
data-disk target's declared identities with the root's declaration. The removal, before
any effect, also compares each target with the WWN a root declared by serial
number [reported at installation](managed-os.md#physical-removal), read from
that installation's original apply record, and refuses a target that names it
other than by the serial number alone; a record not completed names none,
and a completed record that proves no installation refuses
`install.records-missing`, and one that cannot be read refuses
`install.evidence-invalid`. Only the RAM worker sees the disk a target without
`deviceName` selects, so it is handed the root's WWN, the declared one or the
reported one, and its declared serial number: a target without `deviceName`
that does not name that serial number, but whose disk reports that WWN, is the
root unrecognised, and refuses `root-target-unrecognised` before any holder
release and again on the exclusively held disk before the first write. The root
target of a root declared by `wwn` is its derived by-id `deviceName` and `wwn`
pair, and that of a root declared by serial number is a target without
`deviceName`. A root whose WWN is unknown keeps the serial number and size
comparison, and the worker refuses `root-target-unrecognised`, at the same two
points, for a target with `deviceName` that names the root's serial number.

## Opt-in physical logical overwrite

The erase policy is an explicit removal policy derived from the `onRemoval` of
`Machine.spec.hardware.rootDisk` and each `hardware.dataDisks[]` entry
([disk actions](api/machines.md#data-disks-and-disk-actions)); a disk whose
`onRemoval` is `retain` or absent is retained. Each
target supplies `serialNumber` and exact `sizeBytes`, and either both
`deviceName` and `wwn` or neither, the pair derived from a declared `wwn`; a target without them is the one whole disk
the RAM worker finds reporting that serial number, which must be fixed,
writable and exactly that size, and none or several refuse before the first
write. A root selected by `discover` supplies the identity its installation
froze from the discovery proof, bound by the install request digest the erase
freezes, never a later discovery report; its original apply record must agree
before any effect: a missing record or another request digest refuses
`erase.records-missing`, and a completed record that proves no installation on
that disk refuses `install.records-missing`
(`TestAMissingOrContradictoryInstallRecordRefusesBeforeTheWorker`); a partition and a hidden NVMe path node (its `hidden` attribute reads
`1`) are not candidates, the node being its head node's own disk. A target's `method` is its disk's `onRemoval`; the frozen request records each
target's resolved method. The policy lists the root only when its `onRemoval`
is not `retain`, as the
[disk action rules](api/machines.md#data-disks-and-disk-actions) state; an
omitted root is retained, and data disks are individually listed.
The initial execution bound is 16 whole disks, each at most 64 TiB with a
4096-byte aligned logical size. These are implementation bounds, not hardware
sanitize capabilities. Each target's method is in
[erase methods and coverage](#erase-methods-and-coverage).

The erase block depends on the physical claim and publication services; the
installation depends on it. Reverse order unregisters and removes installation
content before erase, and releases the hardware claim only after erase. Removal
consumes `data-loss`, and its plan names a `boot-offline-erase <machine>`
impact and one `logical-overwrite <deviceName>` or `metadata-clear <deviceName>`
impact per target, `serial:<serialNumber>` standing for the `deviceName` of a
target without one, unless a [removal-time relaxation](#removal-time-relaxation)
changes them. It never chooses disks from authorization or discovery. The
request freezes the root's disposition, `erased`, `cleared` or `retained`, and
its target, and [host coverage](#retirement-need-and-host-coverage) reads that
disposition, never a re-derivation; a request whose disposition disagrees with
its targets never decodes. The erase publishes its image under its own
consumer segment, `private/os-erase/machines/<machine>/<ownershipId>`, never
inside the installation's, and reserves that path.
Immediately before media insertion the controller proves the original system
UUID, the exact complete physical MAC set and that the Machine is off, reading
no disk. In the RAM worker, before the first write, every target's declared
WWN, serial and exact size must agree, beside that UUID and MAC set. Missing
identity is unknown. The worker then
[releases holders](#device-mapper-holder-release) over the targets. All targets
are opened exclusively before the first write; held descriptors, Linux disk
sequence and live sysfs identity are rechecked throughout write and readback. A path replacement is not a new target.
Linux SCSI `naa.<hex>` and a declared canonical `0x<hex>` WWN compare by the
same complete 8- or 16-byte NAA identifier; other native forms remain exact.
This follows the
[kernel NAA formatter](https://github.com/torvalds/linux/blob/v6.12/drivers/scsi/scsi_lib.c)
and [sysfs attributes](https://github.com/torvalds/linux/blob/v6.12/drivers/scsi/scsi_sysfs.c).
Serial identity comes from the native serial attribute or a complete bounded
SCSI VPD page 0x80, never from a guessed path or stale udev text.

Original-attempt custody and a fresh erase-only SSH host key remain private on
the execution host, in
`/var/lib/bootwright-hosted/<context>/machines/<machine>/erase/<operation>/`
of the context's [hosted directory](contexts.md#hosted-root), beneath the
immutable original apply operation identity so reuse of a context name cannot
adopt an old receipt. Custody belongs to one removal: initial private custody is
atomically committed before boot, and its first erase attempt remains frozen across
retries of that removal. The request digest and the stored worker request bind
its targets, identities and network; its Kickstart renders them, the stored
erase host key and the current fleet key with the running build's worker, so
each boot rewrites it and a retry after an automation fix boots the fixed
worker under the same custody while the worker request version is unchanged.
A fresh removal always erases under its own custody. Custody whose request
digest or apply operation differs from this removal's refuses `foreign-custody`
and stays in place. Custody that matches both and names another removal's
attempt, whether that removal failed, was replaced or finished, is withdrawn:
the removal withdraws that custody's private publication and boot-private files, sets its receipt and any finalizing or completed record
aside as `superseded-<operation>-<record>.json` without adopting them, keeping
those of only the four removals set aside last, and then writes its own, and an
observation of it reads unprepared for this removal. An erase a removal it
replaces completed still counts as that removal's proof, never as custody
this removal adopts.
The path is unchanged. The installed OS's existing host key is never the erase
receipt identity. The RAM service accepts only receipt reads and receipt-hash
acknowledgement through pinned SSH. A complete receipt binds request, original
attempt, system UUID, MAC set and exact written/verified coverage of every disk.
It is durably recorded on the execution host and in the lifecycle attempt
before shutdown acknowledgement. Completion additionally proves the same
machine powered off, media ejected and private image withdrawn. The durable
receipt remains; boot-private material is removed. A durable finalization
checkpoint follows powered-off/eject proof and publication withdrawal. Cleanup
removes the private key and boot files and fsyncs their directory before the
completion record is published. Interrupted cleanup resumes without recreating
keys, booting or acknowledging another worker.

The worker has four hours to write and read back every target's regions. Once
the whole set is opened and proved, each target runs on its own thread; the
first refusal stops every other thread at its next 4 MiB chunk and no receipt
is written. Each chunk checks the deadline and the held disk's sequence, size
and sysfs identity. The system identity proof and the usage scan (holders,
mounts in every namespace, swap) run at most once a second across threads,
plus before the first write and after the last readback: the exclusive holds
already refuse a new mount or device-mapper or md claim of a target. A
`logicalOverwrite` target is at most `machine.MaxLogicalOverwriteBytes`
(896 GiB), which assumes a sustained 160 MB/s per disk and leaves about 14% of
the deadline to the per-chunk checks; admission, the frozen request and the worker each refuse a larger
one, and a disk that cannot sustain that rate cannot finish and should use
`metadataClear`. Erase-owned native
controller phases cap their entire discovery/retry/poll sequence; together with
the 900-second build and 900-second RAM startup allowance they fit within the
two-hour controller margin, keeping the invocation within six hours. Exhaustion
leaves a partial or unknown result and retains the claim.

### Unbooted installations

An installation proved never to have booted its installer is retained without
booting or writing disks: never attempted, or every attempt failed with a stop
raised only before any installer image is inserted
(`install.foreign-installation`, `install.source-changed`, or a `preboot.*`
refusal of a target that answered). The removal plan freezes that as the policy
step's recorded `no-action` answer ([frozen inverse](#frozen-requests-and-contract-guards)),
consuming no `data-loss`; its removal records retention, never an erase receipt.
Any other failed attempt, or an unanswered pre-boot read, counts as booted. So
does an erase this removal or one it replaces attempted, unless that attempt
proved no effect, ran under the `retain` waiver, or recorded no erase receipt
and ended in a stop of `physicalerase.RefusedBeforeErase`, raised before the
erase image is inserted; an attempt's own stop counts, never a resolution's.
Such disks may be written, so the erase is planned and run. Missing original
records refuse, never implying no installer booted. An erase an earlier build
froze over such an installation, no attempt having begun it, refuses with
`erase.install-unbooted` before any effect, and the repeated destroy replaces it
with one erasing nothing. A lost-outcome `erase.install-unbooted` attempt counts
as possibly written, so the next attempt runs the frozen erase under its
data-loss authorization.

### Erase image

An `os.install` Machine's erase boots its install profile's boot media from
the profile's artifact endpoint and binds the original `os-install` step by
its request digest. An `os.clusterInstalled` bare-metal node's erase boots the
[erase image](api/machines.md#data-disks-and-disk-actions) the Machine names,
pinned by checksum to an x86_64 RHEL boot image of the controller's media
store, from the cluster's Agent installer artifact endpoint, on the boot
network derived from the node's own network configuration. It binds the
cluster's `cluster-install` step by implementation, which carries no per-node
digest. That step records a preparation before it hands any node its image, so
a node whose cluster installation is not done, recorded no preparation in any
attempt, and holds no observation naming an insert, a marked work area, a
running node, presented media or an answering cluster is an
[unbooted installation](#unbooted-installations): its erase freezes nothing.
Any other record, a completed installation included, erases the node, since no
record names which nodes were handed the image. Its records missing or written
by another implementation refuse `erase.records-missing`
(`TestAClusterNodeEraseReadsItsClusterInstallationsRecords`,
`TestAClusterNodeWhoseInstallNeverInsertedMediaFreezesNothingToErase`). The request
freezes the original step it binds and the installer that wrote the root.

The private image contains only network configuration and a nonreturning
Anaconda `%pre` which launches a dedicated RAM service. The service masks and
stops installer frontends and refuses any remaining installer process before
starting the writer. It requires RAM-backed runtime/root filesystems; no
ordinary installation directives are present. The image selects `rd.live.ram=1`,
`rd.live.overlay.overlayfs=1`, `inst.zram=0` and `systemd.zram=0`, and the
service requires each of them; an overlay's upper and work directories must
both resolve to tmpfs. `inst.zram=0` stops only Anaconda's own swap: the
installer runtime also ships the
[systemd zram generator](https://github.com/systemd/zram-generator/blob/main/man/zram-generator.md),
which swaps on every boot unless `systemd.zram=0`, and the worker refuses any
active swap. The image drops the media's `quiet` and `rhgb`, so its console
shows the RAM copy and network bring-up, and once isolation empties the console
the service writes one line there for each state it reaches: its receipt
server started, every target erased, or stopped with its closed refusal code
and never a native value. It never takes the console as its terminal or waits
on it, so no keystroke or stopped console reaches the worker. The
[dracut 057 live-root implementation](https://github.com/dracutdevs/dracut/blob/057/modules.d/90dmsquash-live/dmsquash-live-root.sh)
defines the RAM copy and overlay selection, and
[RHEL 9's boot reference](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html-single/interactively_installing_rhel_from_installation_media/index)
documents the stage2 RAM copy. Installer isolation follows the
[RHEL 9 Anaconda startup order](https://github.com/rhinstaller/anaconda/blob/rhel-9/anaconda.py)
and [synchronous pre-script execution](https://github.com/rhinstaller/anaconda/blob/rhel-9/pyanaconda/kickstart.py),
also present in the
[RHEL 10 implementation](https://github.com/rhinstaller/anaconda/blob/rhel-10/pyanaconda/kickstart.py).
The image build runs `mkksiso` in its own mount namespace with private
propagation, so the EFI boot image Lorax rebuilds and mounts never outlives the
build. The boot media's frozen size and SHA-256 remain mandatory. Source review does
not qualify an image build or physical machine.

Anaconda applies Kickstart network only after `%pre` returns, which the erase
`%pre` never does, so the `%pre` raises the install network itself. The erase
request freezes it as a typed boot-network fact (`installation.BootNetwork`)
that Go derives from the same installer inputs the installation's Kickstart
line comes from: the static IPv4 address and prefix, the gateway, the
interface and its type, a VLAN's base and id and a bond's ports and options,
with no resolver or host name, because the worker resolves nothing and answers
by address. `installation.ValidateBootNetwork` is the one predicate of what
the erase image raises; a fact it refuses is an unmet
[removal prerequisite](#removal-prerequisites) at apply plan. The erase
controller automation renders the fact, never a Kickstart line, into
NetworkManager keyfiles: one per bond port, the bond with every option the
fact names, a VLAN under the fact's interface name, and the static address and
gateway on the interface that carries them, IPv6 off; the erase Kickstart's
own `network` line is rendered from the same fact. The `%pre`
writes them private under `/etc/NetworkManager/system-connections`, starts
NetworkManager, reloads its profiles and activates the bond or base interface,
then the VLAN, each with `nmcli --wait 120`; a network that does not come up
fails the `%pre` closed before any erase starts. The image carries no network
boot argument and strips the media's own `ip`, `bond`, `vlan` and
`rd.neednet`. Every network the installer writes is carried, a bond option such as
`xmit_hash_policy=layer3+4` or a comma-valued `arp_ip_target` included
(`TestEraseBootNetworkVectorsAreTheInstallersOwnFacts` and
`test_every_line_the_installer_writes_renders_its_profiles` share the
vectors, refused facts included); a frozen fact the renderer refuses still
refuses `install-network-unsupported` before the build. The
`%pre` and the RAM service run only shell builtins and commands the installer
runtime keeps: it decodes the payload with the runtime's `python3`, and
unlocks the root entry with `chpasswd -e`, because the
[Lorax runtime cleanup](https://github.com/weldr/lorax/blob/rhel9-branch/share/templates.d/99-generic/runtime-cleanup.tmpl)
removes `base64` and `usermod`.

### Erase cancellation and refusals

Cancellation never means erase finished. An authenticated partial status resumes
only while the independent RAM worker service is active. A stopped or failed
worker refuses promptly, one stopped before its first status included: it
reports failed, and only a worker still active before that status answers with
no report. A worker no session reaches refuses
`worker-unreachable` once none has answered within the 900-second RAM startup
allowance plus 300 seconds of the wait's start, or once an answering worker
stays unanswered for 600 seconds; both are timed within one wait, so a repeated
wait starts its own bound. A session answered with another host key than the
pinned erase-only key, as the installed system answers when the machine did not
boot its erase media, refuses `foreign-worker` at once. While it waits, the run
reports each target's written plus read-back bytes of twice its coverage as that
target's group [progress](architecture.md#adapter-warnings-and-group-progress),
from the worker's partial status at most every ten seconds and at most once a
minute per target, spaced further so every target reports across the whole
deadline within the runner's bound; on every target's group, a worker no
session reaches carries the detail `unanswered:<class>:<n>min`, which Go shows
as `waiting for the erase worker at <address>, no answer for <n> min
(<class>)`; a malformed count is ignored and no count is completion evidence. The operator powers off the Machine before
running the destroy again, whose fresh boot repeats every target's frozen method and
readback after rechecking every identity. A completed durable receipt is replayed.
Without a receipt, another boot must
reprove all identities and repeat every target's whole write and readback. A powered-off
machine, missing OS or zero prefix never proves completion. Identity drift,
short writes, failed readback and unavailable probes refuse without selecting
another disk.

An erase phase that refuses names one closed adapter code to the runner instead
of failing under `no_log`, and the play then stops outside `no_log` naming the
code and the controller's own printable line. Its detail carries only what the
controller or the session observed, such as a power state, the answering system
UUID, how many hardware addresses differ, an HTTP status or an unanswered
session's class and minutes, never a value derived from the private material.
`internal/managedos/physicalerase` maps each code to one [physical erase
stop](cli/stops.md#physical-erase-stops), whose remedy names the destroy to run
(`TestPhysicalEraseNamesEachRefusalWithItsCauseAndTheDestroyRemedy`). The remedies of `erase.target-mismatch`
for an identity mismatch, `erase.foreign-worker` and `erase.worker-unreachable`
also name releasing the
Machine without erasing through `--authorize erase=<machine>:retain`, and
`erase.install-network` names only that release. A foreign custody or a custody drift (both `erase.custody-mismatch`) never does,
because a retained erase reads the same custody and refuses it too: its remedy names the custody
directory
`/var/lib/bootwright-hosted/<context>/machines/<machine>/erase/<apply operation>`
and the private erase publication directory, for the operator to remove the
image its record names and then that custody by hand before the destroy runs
again.

### Erase methods and coverage

Each method writes zero over its regions and independently reads them back
after flush through direct I/O:

- `logicalOverwrite` covers every addressable byte of the disk; hidden,
  remapped and overprovisioned storage is outside this claim.
- `metadataClear` covers, on a disk of S bytes with W = 128 MiB, the head
  [0, min(W, S)), the tail [max(S - W, 0), S) and [p, min(p + W, S)) for each
  p of 1, 10, 100 and 1000 GiB below S, sorted and merged, every bound a
  multiple of 4096 (`installation.MetadataClearRegions`). BlueStore keeps its
  replica labels at those offsets of an OSD's LV, and the window covers the
  few MiB a ceph-volume LV starts into the disk. It makes the disk read as
  empty to native probes: wipefs signatures, LVM, LUKS, GPT and the BlueStore
  labels at those offsets. It is not sanitization: every other byte stays
  readable. When the OSDs were encrypted, the cleared LUKS header leaves their
  data unreadable only if the key held in the cluster's monitor store, on the
  root disks, is also destroyed, for example by the root target's
  `logicalOverwrite`.

A complete receipt records, per target, its method and written and verified
byte counts equal to that method's coverage: the size for `logicalOverwrite`,
the merged region total for `metadataClear`. Go and the worker compute the
same regions and refuse any other count.

### Removal-time relaxation

An [erase relaxation](#erase-relaxation) of one Machine,
`erase=<machine>:metadataClear` or `erase=<machine>:retain`, applies to all its
targets, root included, and only toward less. It is frozen in the removal
block: the apply's erase request, its digest, the content digest and every
effect pin stay what they were, so no request or evidence version moves, and
the run hands the adapter that frozen request unchanged with the method as the
`relaxationBase64` value; an unrelaxed run carries no such value. `metadataClear`
refuses for a Machine whose every target already clears only metadata.

Under `metadataClear` the removal runs as declared except that every target's
method is `metadataClear`. Its plan names `relax-erase <machine>
(--authorize erase=<machine>:metadataClear)` beside `boot-offline-erase
<machine>`, and `metadata-clear <deviceName> (relaxed from logical-overwrite)`
for a target the policy overwrites. The complete receipt records the method
used, and Go and every reader validate it against the relaxed targets: a
receipt of the declared `logicalOverwrite` coverage does not prove the relaxed
removal, and a relaxed receipt never proves an unrelaxed one.

`retain` waives the erase. Its plan names `retain-disks <machine> (erase
waived; data, installed OS and Ceph host state remain where no earlier
removal's erase overwrote them)` and
`unproved-power-and-media <machine> (power and media state unproved; an
earlier removal's erase worker may still be running)`, and its result says
the same. It never contacts the management controller or boots the worker: its
run is handed no controller, fleet or certificate material and no pinned
identity, only `relaxationBase64`, the original attempt and the apply operation.
On the execution host it acts only on the custody of its apply operation: it
withdraws the private erase publication and boot-private files that custody
left, and custody naming another removal's attempt serves no live removal, so
it is withdrawn too and its records set aside as superseded, never adopted;
custody whose request digest or apply operation differs from this removal's
refuses `foreign-custody` before it withdraws anything, as a booting removal's
does, and its observation reads it as partial;
custody it cannot read or decode, or naming no token or attempt, refuses as
drifted, and so does a publication entry that is not a directory; it never
moves or removes what it cannot attribute. It records retention,
`prepared`, `removed` and `retained` with no receipt. Its observation changes
nothing and reads that retention as completed only when no custody of another
removal, publication or boot-private file remains, and anything short of it
as partial, which the destroy repeats. It never stops an earlier removal's
worker or ejects its media. A waived
retention never reads as a never-started installation's retention, and
[physical Ceph retirement](ceph.md#devices-and-destructive-ownership) accepts
it.

### Device-mapper holder release

Before the exclusive opens, the worker proves every target's identity
through a read-only descriptor and then releases a device-mapper stack over
the targets, such as an auto-activated ceph-volume LV
or LUKS mapping: only when every holder, recursively, is a device-mapper node
each of whose slaves is a declared target, a partition of one or another such
node, none is mounted in any mount namespace, no swap is active and each
node's open count is 0, it records each holder by its device-mapper name and
device number. Deepest first, it reads each one again and refuses `disk-in-use`
when its name or device number changed or it gained a holder, requires
`dmsetup info` to report open count 0 and removes it with
`/usr/sbin/dmsetup remove`, addressing it by `-j <major> -m <minor>` alone,
each command under a bounded timeout. It then re-reads the holders.
Any remaining holder, any other holder (md, bcache, a device-mapper node with
an undeclared slave) or a failed command refuses `disk-in-use`, so nothing
spanning an undeclared disk is removed. `HolderReleaseTests` in `test_physical_erase_holders.py` holds
the release.

## Confirmation and authorization

Ordinary confirmation and any non-interactive suppression belong to the public
CLI contract that exposes an operation; neither is defined here, except that a
lifecycle confirmation is bound to the plan's own digest, never to a
`data-loss` authorization digest. Suppression
grants no permission. Irreversible authorization acknowledges already-planned
loss but does not select a target or relax validation, identity, ownership,
power, probe, or digest checks. This speaks of the `data-loss` token; `erase=`
and `abandon=` name a Machine already in the plan and relax only what their
sections state.

`data-loss` is the only authorization token a block consumes; `rebind=<secret>`
is the [access-credential rebind](#access-credential-rebind), which no block
consumes and which refuses when it does not apply, and `erase=<machine>:<method>`
is the [erase relaxation](#erase-relaxation), which no block consumes either,
nor does `abandon=<machine>`, the [abandoned removal](#abandoned-removal);
each of those three is inapplicable as its linked section states. `all`, unknown, duplicate,
empty, and inapplicable values are errors. An apply requires exactly the tokens [consumed](#plan-and-execution) by
unfinished blocks that could reach an attempt in this invocation. This
includes later waves and retries under the selected stages and targets.
The engine computes this set from the frozen DAG and durable states, assuming
admitted prerequisites succeed and unproved predecessors can resolve.
An observation outside the selection adds no data-loss authorization. The
engine re-proves the decision under the exclusive lease and checks dispatch
against the reviewed set. Each continuation computes its own set. Destroy
requires the tokens its frozen removal plan consumes. A `data-loss` token the
invocation does not require is inapplicable and refuses with
`authorize.unneeded` before registration,
so a habitual authorization cannot pre-authorize a future destructive plan; a
required token that is not supplied refuses `authorize.missing`, naming the blocks
that consume it. A `data-loss` token may carry the digest of the steps that
consume it, `data-loss=<digest>`: the first 16 lowercase hexadecimal digits of
a SHA-256 over the token and the authorized effects. An apply binds each
consuming step's identity, kind, object, implementation, content digest and
request digest in frozen order. A destroy binds its complete frozen removal
plan, including inverse targets, retained hosts and relaxations. A digest
reviewed for one [staged destroy](#staged-destroy) cannot approve a different
set of removal effects. The plan
prints the digest and the consuming steps beside the token. A digest the frozen plan does not give refuses
`authorize.stale` before registration, naming the steps the plan holds
now and the verb with `--dry-run` to review them. An invocation no reviewed prompt
precedes, under `--yes` or with input that cannot answer one, must carry it, and
a bare token there refuses the same way, so an unattended authorization is
always bound to the steps someone reviewed (D183, Q117). The
[finalization](#lifecycle-unit) of an operation whose
blocks are all `done` precedes planning, consumes no token and asks no
confirmation, because it performs only the record, releases and implied evidence its
records prove. An
enabled `CustomPlaybook` has no authorization bypass; it refuses under the
[unrealizable-kind rule](#unrealizable-objects).

### The data-loss criterion

A step consumes `data-loss` exactly when its frozen effects say it destroys,
erases or withdraws access to something that outlives the plan's own creation
(`reconciliation.ConsumedBy`, `TestConsumedByIsTheOneDataLossCriterion`):

- it removes an effect of class `data` (content the frozen input cannot
  reproduce, such as what clients pushed into a Registry, a Ceph pool's
  objects or a withdrawn [custody](#custody-follows-its-effect) entry whose
  effect stays) or `disk-overwrite` (an erase, a blanked root, a physical
  installation's root);
- or it ends a `handed-out-credential`, a credential handed to a holder the
  plan does not contain (a CephClient's key, a CephObjectUser's S3 keys, a
  CephConsumer's exported keys), whether it removes it, leaves with another
  step or another step takes it back (D306).

A retained or absent effect consumes nothing, whatever its reason: a waived
disk or root, an abandoned or released Machine, an operator-owned host. A
`data` or `disk-overwrite` effect that leaves with another step consumes
nothing at this step: the step that performs its loss consumes through its own
effect. Removing configuration, a host setting, regenerable content or the
plan's own credential consumes nothing.

The engine derives every step's `consumes` from its effects, for both verbs,
and no capability sets it. A removal freezes its effects and the consumption
they decide, and a frozen destroy whose `consumes` differs from what its
effects decide is invalid (`TestAFrozenDestroyWhoseConsumesDisagreesWithItsEffectsIsInvalid`).
An apply step declares what its apply performs in
`reconciliation.BlockDefinition.Applies`, which the plan does not freeze;
admission derives `consumes` from it and refuses `plan.capability-defect` a
contributed definition that sets `consumes` by hand
(`TestACapabilitySettingDataLossByHandIsADefect`).

### Erase relaxation

An erase relaxation and an [abandonment](#abandoned-removal) are the only
relaxations an `--authorize` token can name, a removal holding its
`--unregistered` names as a third by the same rules (below), and only a
`destroy` and the `destroy --dry-run` that previews it name one:
`erase=<machine>:metadataClear` or `erase=<machine>:retain`, in the
[grammar](cli/commands.md#flag-relationships-and-safeguards), relaxes the
declared [removal erase](#opt-in-physical-logical-overwrite) of every target
of that Machine for that one removal. The removal block whose capability offers
a relaxation for that Machine validates the method and states the relaxed
description, impacts and groups, and the block freezes the method as its
relaxation beside its unchanged identity, request and digests, the
[exception](#continuation-and-removal) a relaxation is to a removal planning
nothing of a block.
A relaxed block consumes what its relaxed effects decide under
[the data-loss criterion](#the-data-loss-criterion): `metadataClear` still
overwrites, so it consumes `data-loss`; `retain` and a waived disk keep their
data, so they consume nothing (`TestWaivedDisksConsumeNothing`). For a block an
erase relaxation changes, that relaxation is one more member of the `data-loss`
digest, so the relaxed removal is reviewed in its plan and bound by its digest
while every unrelaxed block's digest stays what it was. A token naming a
Machine that none of the removal's blocks relaxes, which is a Machine that
declares no `onRemoval` other than `retain`, one whose erase this removal no
longer performs, or any Machine of a `destroy` that settles, refuses
`authorize.unneeded` before registration, naming the token and the
command without it; the capability's own refusal of a method, such as for a
Machine that already clears only metadata on every target, is reported as it
refused. A relaxation waives only the erase it names: it never relaxes
identity, ownership, power, probe or digest checks of any effect it does not
waive. Every step's frozen statement and the facts its power column, influence,
retirement stop steps, [kept and released modes](#capability-contract),
[retirement need](#retirement-need-and-host-coverage)
and host retirement read are read under the plan's `retain` waivers, as its
run is, so they name what that run does even where the step relaxes no part:
under a waived root a physical Ceph cluster names its manager round, freezes
each manager host `on` and stops the data hosts after it, and the waived
host's Ceph host step names its kept-root FSID cleanup and, as for a declared
kept root, links its cluster's installed hosts `runs-on`, needs
`host-released` and retires with its hosts, which its quiescence requires;
the waived erase stays `waived` coverage, never a gone root
(`TestAPlanWideRootWaiverStatesTheManagerRoundAndTheKeptRootCleanup`,
`TestAPlanWideRootWaiverFreezesTheManagerRoundPowerAndOrdersTheHostsAfterIt`,
`TestAPlanWideRootWaiverRetiresTheWaivedHostStepAsADeclaredKeptRoot`).

`erase=<machine>:retain` also waives a physical Ceph host's part of its
cluster's [physical retirement](ceph.md#devices-and-destructive-ownership)
where a selected OSD disk has no declared erase, a context applied before
removal prerequisites refused it (OD37): that part freezes as
`{machine, retain}` among the retirement step's relaxed parts, several
Machines may waive one step together, its impacts name each disk that
keeps Ceph data, and its effects retain each uncovered disk's data with the
reason `operator-waiver`. Such a plan is attended, as an abandonment is: the
terminal question lists every such disk before the digest, and an
unattended run refuses `authorize.relaxation-unattended`
(`TestTheCephDiskWaiverAsksAtTheTerminalAndListsEachDisk`). The waiver skips
no contact: the host must answer for its FSID cleanup.

A fresh removal plans from the blocks it takes back with no relaxation,
whatever an earlier removal froze, and applies only the relaxations its own
invocation names. A failed removal's next command and `status` repeat the
`--authorize erase=` tokens its plan froze for the blocks it has not removed,
so the operator sees that choice again rather than having it carried over. A
running, paused or unknown removal's continuation carries exactly the
relaxations its plan froze: the identical set continues it, and any other set
refuses `authorize.relaxation-changed`, naming that continuation. The one exception
is a `destroy` naming a relaxation that removal's plan does not hold, which is
how an operator stops waiting for a long or stuck erase: it supersedes the
removal as a failed one is superseded, resolving every unproved block of it
first and refusing, registering nothing, when it cannot, and then removes what
that removal has not recorded removed under the relaxations it names
([state machine](#state-machine)). A `destroy --dry-run` naming no relaxation previews that
continuation. A removal holds its `--unregistered` names by the same rules, as
the relaxation `unregistered` of each named Machine's installation block
([managed OS](managed-os.md#rerun-after-manual-unregistration),
`TestAFrozenUnregisteredNameSelectsTheContinuationAsARelaxationDoes`).

### Access-credential rebind

An access credential rotated at its endpoint after an operation bound it, such
as a management controller's password, a provider's kubeconfig or a registry
login, would strand that operation's continuation and
removal, because both present the bound version, which the endpoint now
refuses. The access-credential rebind is the one recorded exit beside the two
a [lost binding](#continuation-and-removal) names (D37) and the rebind of an
[administrator credential update](cli/cluster-admin-credentials.md#grafana-administrator-password),
and it is not the
bounded run's rebind, which binds nothing and names no operation. An `apply`
or `destroy` that continues an operation or removes one names each such Secret
with `--authorize rebind=<secret>` (D183, Q70). Before anything is confirmed,
bound or registered, and after the plan's own tokens are authorized, each named
Secret must meet every condition below, or the invocation refuses
`authorize.rebind-invalid` naming the condition and the command without that
token:

- the transition reopens a frozen binding, so a fresh apply other than a
  [restoring apply](#restoring-apply) and a verb that settles or finalizes
  take no rebind;
- the steps it presents the Secret to are its plan's, or a restore's kept
  Machines it proves off or acts on, a continued restore's own steps with
  them, or, beside a staged destroy's plan steps, fresh, replacing or
  continuing, the kept Machines it proves off (its
  [kept power targets](#staged-destroy),
  `TestAStagedDestroyRebindsTheAccessCredentialOfAKeptNodeItProvesOff`); a binding presenting one of them pins
  a version of the Secret, and the Secret is refused as already presented at
  its current version only when every such binding pins the version current
  now, read and validated as a binding reads one;
- every such step whose frozen request names the Secret, and every kept step
  that a binding the rebind replaces also presents, reads it, through its
  capability, as an access credential it presents only to authenticate. A
  step that names it for any other reason, or whose capability reads no
  access credential, rests on the bound version as effect material and refuses
  the rebind, naming the step. The one exception is a step of a continued
  `apply` (not a destroy) whose own block record is pending with no registered
  attempt: the step never started, so nothing rests on the bound version and
  it takes the effect material rebound too, such as a corrected activation key
  for a registration step still pending behind an earlier step that failed
  (`TestARebindIsAdmittedForEffectMaterialNoStartedEffectUsed`). A step with
  any registered attempt still refuses, naming the step, even when its native
  side refused the key: a failed attempt's records do not prove that no
  effect rests on the version it read
  (`TestARebindIsRefusedForEffectMaterialAStartedAttemptUsed`); the block
  records are those of the plan's basis, which the exclusive lock re-proves.

Each capability reads the class from the
[classes its block's Secrets carry](secrets.md#immutable-binding-and-contexts),
which the code declares and `TestEveryReferencedSecretIsClassified` holds. An
emulated BMC's credentials are effect material its libvirt host gave the
emulator, and a trust anchor (`trustBundleRef`, `knownHostsRef`) is never
presented (`TestAHostRebindsNoTrustAnchor`), so neither is rebound.

The rebind issues a new binding version for each binding that presents the
Secret to one of those steps: one equal to it except that each named Secret is
pinned to its current version. A fresh removal or restore registers with them
and records each replacement as `rebound`; a continuation writes them into its
operation's record as it resumes, so every later attempt and the removal that
follows reopen them. A continued removal records the issued binding in place
of the one it replaced, which its `bindings` then no longer name, and a
continued apply replaces its own binding; the replaced binding is released
with the lineage, or collected once no operation names it. The
operation log records the binding it replaced, the one it issued and the
Secrets rebound. The replaced binding stays until the operation that names it
is released, and a rebind whose fresh removal provably did not register is
released at once. Every ownership proof the plan runs is unchanged: the
rebound credential only reaches the endpoint, and what the block proves it
owns is proved as before.

A rebound credential that an effect also keeps
[native-side](secrets.md#native-side-retention) reaches that copy before the
endpoint reads it. Every Ceph block whose apply has a row in the
[native pull route table](ceph.md#native-pull-route-table) writes the registry
login its binding holds into the retained `/etc/ceph/podman-auth.json` of each
host of its request, in one round before its first listed phase: a cluster
block in the round after its authorization round, or before stretch activation
when it resumes a cluster that is already bootstrapped; a service unit,
sign-on, object gateway or SMB block after its preparation proof. A host whose
authorization published no authfile is skipped, and gets the bound login from
that authorization. The rewrite replaces the file by a new inode under the
file's own custody proof, recorded before its rename and after it, so an
interrupted rewrite finishes on the next refresh from any block, or on removal,
and leaves no second credential file. Those blocks therefore reference the
registry Secret, so a continuation whose remaining steps include one admits its
rebind. `test_a_rebound_registry_login_is_written_again_into_the_retained_authfile`,
`test_a_resumed_cluster_writes_its_bound_registry_login_on_every_authorized_host_before_any_native_pull`,
`test_a_resumed_unit_or_gateway_writes_its_bound_registry_login_on_every_request_host_before_its_first_native_pull`,
`test_an_smb_apply_writes_its_bound_registry_login_on_every_scope_host_before_the_manager_can_deploy`
and `test_every_native_deploy_runs_in_a_phase_of_the_native_pull_route_table`
hold it.

### Remains after this destroy

A destroy's preview, its confirmation, its done result and the
[context deletion plan](contexts.md#permanent-deletion) after it name what the
destroy leaves in place under `Remains after this destroy`. The view is
derived from the frozen inverses of the removal lineage, the destroy's own plan
after the removals it replaces, a later step of the same identity winning, and
is never stored: no record, log line or evidence holds it
(`TestRemainsIsDerivedAndNeverStored`,
`TestARemovalThatReplacesAnotherNamesWhatBothLeave`). It names every effect
whose [disposition](#removal-dispositions) is `retained`, never one that is
`removed`, `leaves-with`, `absent` or `taken-back-by`, grouped by Machine for a
`machine/<m>/...` location and under every Machine whose Machine step freezes
the cluster among its cluster owners for `cluster/<c>`, and by place
otherwise. Each line carries the engine's phrase for its reason, never the
capability's text: `released-machine` "released, left as it is",
`operator-owned-host` "your host; Bootwright did not install it",
`shared-host-software` "shared host software", `set-only-setting` "a setting
no removal reverts",
`outlives-context` "outlives this context", `operator-waiver` "kept by
erase=<m>:retain", `operator-abandonment` "left by abandon=<m>",
`outlived-provider` "still uses a service this destroy removes",
`unproved-owner` and `not-read` each with its own phrase
(`TestEveryRemainsReasonHasOnePhrase`). A cluster object every node Machine of
which a staged destroy keeps reads "stays on <c>, which this destroy keeps"
(`TestAStagedDestroyNamesTheClusterItKeeps`). A Machine step's frozen
`metadata-clear <target>` impact, declared or relaxed from
`logical-overwrite`, adds the line "<target> (cleared, not sanitized)" at the
location of the step's disk-overwrite effect on that target, and a
`root-cleared` coverage the line "root disk (cleared, not sanitized)" in place
of its root target's line: a metadata clear counts a disk gone only where the
plan says so (`TestRemainsNameEveryClearedDiskOnceAtItsPlannedLocation`).
The confirmation adds how many Machines keep effects named under Remains; the
count is outside the plan digest. A partial or keep-going result names
`Remaining cleanup` instead. The environment-ha shape pins it
(`TestTheEnvHaShapeDestroyNamesWhatRemains`).
