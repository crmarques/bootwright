# Controller record

Workspace owns the durable shared-host state on this page: the Controller
descriptor, the Controller record with its host identity, bindings, tool
sources and reservations, the tool areas with their bound and retirement, and the setup
subtree beside them.
[Controller](../controller.md) owns what setup and the controller stage record
in it, and [Contexts](../contexts.md#controller-relationship-and-host-binding)
owns the relationship between a context and its host.

## Location and file modes

Shared host state belongs under `/var/lib/bootwright/controller/record/`, with each
tool area in `controller/record/tools/<digest>/`, beside
[the setup subtree](#the-setup-subtree) in the same
[`controller/` container](../contexts.md#storage-locking-and-publication). Host
identity, every context binding and every reservation share one atomic
`state.json` publication; there is no independently published per-context
binding record, so a binding and the host it names cannot disagree after an
interruption. Records contain no Secret values, and opaque private host
evidence is never emitted by inspection. Tool files that must execute are a
narrow root-owned `0700` exception to the regular-file `0600` rule; metadata
and other files remain `0600`. A setup runtime's content is the second
exception ([setup subtree](#the-setup-subtree)).

## Descriptor

The registry carries the independently versioned Controller descriptor once a
controller record exists; the member is absent until then, and a controller
subtree without it refuses. The first [binding](../contexts.md#controller-relationship-and-host-binding)
on a host whose [setup completed](#the-setup-subtree) creates it: an apply that
binds a context and finds no record publishes the descriptor, attributes the
directory and publishes the record holding this host's identity before it
records the binding. Setup itself writes no controller record. Ordinary
context commands never infer ownership or remove shared host state. A read
never introduces Controller state, and ordinary context publications preserve
an existing descriptor.

The `contexts.ControllerDescriptor` fixes a private version, mode
`initializing` or `ready`, and the
inode of the Controller directory, `controller/record/`, with the device it
reported when recorded, which is
[never compared](../contexts.md#recorded-directory-identity). Its reservation
precedes directory creation; a second publication records the actual
directory identity, and the mode becomes `ready` once the first record is
durable. An unattributable directory after a crash is preserved and refuses
adoption with `context.state`, "existing controller directory cannot be
adopted"; an
attributable initialization that stopped before `ready` is finished by the
next binding, which publishes the record only when none is there.

## Record

The private Controller record version is `contextfs.ControllerRecordVersion`. Its fields are `version`,
`host`, `bindings`, `toolSources`, `toolAreas` and optional `reservations`,
encoded as compact JSON in schema order followed by LF. It holds nothing of a
setup: the setup receipt, the pending intent and the runtimes live in the
[setup subtree](#the-setup-subtree). Unknown fields, duplicate keys,
noncanonical records and every other version refuse. A record is proved canonical by re-encoding
what was read and comparing it byte for byte, so a field added to any value
this record contains must encode to nothing when it is unset. The host
contains the confidential
[`linux-installed-v1` tuple](../controller.md#host-identity-and-shared-prerequisites).

Bindings contain the context name, Machine name and the private host digest,
ordered by context name, and `tools`, present once that context's
[controller stage](../controller.md#the-controller-stage) proved a tool area:
the digest of the area its last successful stage proved, which the record must
hold sealed; a stage that selects no tool clears it.
Tool sources bind a stable ID to its original credential-free URL, SHA-256 and
exact byte count, ordered by ID; reusing an ID with different bytes or origin
refuses. A tool area entry is `reserved` while its area is being published,
`attributed` once the store owns the directory, with its inode and recorded
device under the same [rule](../contexts.md#recorded-directory-identity),
`sealed` once its content is immutable, and `retiring` once its
[retirement](#tool-areas) began; a `reserved` entry records no directory
identity, and a `retiring` one keeps the identity its directory had.

Reservations record the host resources that locally hosted services claim,
under the
[Infrastructure services conflict contract](../infrastructure-services.md#host-reservations),
which owns the key grammar, the SSH and host-key qualifiers, the conflict
relation of each key class, the exclusive and shared rule and the release
paths. Each entry contains the context name, capability kind, service name and a sorted
unique key list, plus `objectKind`, the API kind of the object the claim
reserves for, present on a claim whose capability kind does not name it (a
`cluster-media` claim records its cluster family kind), which a
[conflict diagnostic](../infrastructure-services.md#host-reservations) names
the claim's object by. A claim that records none is named by its capability
kind and service (`TestAClaimIsNamedByTheAPIKindItRecords`); a value that is
not an API kind name, an upper-case letter then at most 62 letters and
digits, refuses the record, and so does a claim whose capability kind already
names its object (a `proxy` claim, say) holding the member
(`TestARecordHoldsTheAPIKindAClaimReservesFor`). Each entry also holds
a shared marker present only on a shared claim and a
releasing marker present only on a claim whose removal re-proved its release
before an effect (B839): it stays until the claim is released, by the
completed removal or the holder's deletion, and while it stands a claim another context makes on a
key that release guards refuses
([host reservations](../infrastructure-services.md#host-reservations)). Entries are
ordered by context name then kind then service. A record holds keys with or
without a qualifier, side by side
(`TestARecordHoldsUnqualifiedAndSSHQualifiedKeys`). A record of any other
version is not read, and no build converts one. A controller read and every
context transaction refuse with `context.state`, "controller evidence version
N is unsupported: this build reads version M only and converts none", M being
`ControllerRecordVersion`, and the fresh-install remedy: with a build that reads the
record, destroy each environment, delete each context and delete each stored
image (`bootwright catalog media delete --name <image>`), then run this
build's `bootwright uninstall --discard-unreadable` and
`bootwright install`. Uninstall never reads the controller record,
so one of another version does not stop it, and the discard is accepted
because the store is readable and holds no context
([uninstall flow](../controller.md#the-uninstall-flow)). The discard removes no
package, so every host package stays installed; the later install's receipt
marks each setup requirement already installed as present before Bootwright and
its added set names none, so no later uninstall removes any of them
(`TestASetupOverInstalledPackagesRecordsThemAsPresentBeforeBootwright`). No command rebuilds the record alone: it is
published by the first binding of an apply on a root that holds none, and a
root holding one never gets a second. Recreate the contexts and media
afterwards with `bootwright context init` and `bootwright catalog media add`
from the input directories and images; the refusal says so and leaves the
record unchanged (`TestAControllerRecordOfAnotherVersionNamesTheFreshInstall`).
Workspace applies that contract's conflict relation before it publishes a
context's entries, and a context replaces only its own. The record is absent
when empty, so a store that never hosted a service is unchanged.

## Bounds

The state record is bounded to 4 MiB, with at most 4096 tool source
identities, 4096 bindings and 256 reservations of at most 128 keys of 256 bytes
each: a claim holds at most 64 keys, and an SSH-placed claim publishes each in
both its address and its host-key form (D188). The 4 MiB state bound is reached
before 256 reservations of 128 maximal keys, and a publication past it
refuses `controller.conflict` before it writes anything, naming the bytes it
would need and the part it grew (host reservations, bindings, tool sources or
tool areas) with that part's exit below, and for reservations and bindings the
contexts holding the most entries
(`TestAReservationSetPastTheRecordByteBoundRefusesWritingNothing`). Only
reservations and tool sources reach the byte bound alone; 4096 bindings and 16
tool areas at their longest fit with room
(`TestEachCountedBoundAtItsWorstCaseFitsOrRefusesWithItsPartsExit`). The
initialization and rebind publications stay `context.state`. Controller records allow nesting depth 16 and 32 fields per object;
other durable records keep their own bounds. An apply whose reservations would
take the record past 256 entries refuses with `controller.conflict` before it
publishes them, naming that bound, the entries it needs and those other
contexts hold, with the remedy to take back a context this host no longer
needs with `bootwright destroy --context <name>` or
`bootwright context delete --name <name> --purge`
(`TestReservationsPastTheRecordBoundRefuseBeforePublication`).

There are at most 16 tool areas, a bound of their own that nothing else
counts toward, each named by the 64-character content digest of the closure
it holds. Their entries record their mode and physical directory identity.
A new reservation first retires the current owner's unused unsealed areas and
unsealed areas whose owners are gone. At the bound it also retires unused
sealed areas. If all 16 are still held, `controller.conflict` names the areas
and the contexts that hold them. The remedy is to complete or replace an
unfinished area in its owner's controller stage, delete an owner that this
host no longer needs with `bootwright context delete --name <name> --purge`,
or run the stage on another controller host (`TestAClientAreaAtTheBoundNamesItsRemedy`,
`TestAClientAreaAtTheBoundRetiresUnnamedAreasFirst`). One whose tool sources
would pass 4096 refuses with `controller.conflict`, saying that no command of
this build frees a retained tool source, and names the two exits: run this
context's controller stage on another controller host, or start this host
afresh by destroying every environment, deleting every context and deleting
every stored image (`bootwright catalog media delete --name <image>`) on it,
then running `bootwright uninstall --keep-packages`, which leaves every host
package installed as the discard above does, and `bootwright install`
(`TestToolSourcesPastTheBoundNameTheFreshStoreExit`). The
[uninstall flow](../controller.md#the-uninstall-flow) owns what uninstall
refuses.

A tool area is bounded to 8 GiB total,
1 GiB per file, 32768 entries and depth 32. Symlinks, hard links, nested
mounts, unsafe modes, unexpected entries and replacement refuse. Sealing
verifies and syncs the complete tree; sealed contents cannot be rewritten.
Each published file is written to a private stage named
`pending-<32 lowercase hexadecimal digits>` in its final directory, made
durable, and renamed to its final name without replacing anything, so a final
name only ever holds complete, durable bytes; no area path may use a stage's
name. A write that fails or is cancelled before its rename removes its stage.
A stage a killed write or a crash leaves in an unsealed area is not area
content: reads skip it and leave it, and the area's next writer, such as the
exact replay, removes it before it writes, as sealing does; a sealed area
holding one refuses.

## Tool areas

A **tool area** is named by the digest of one exact target client closure and
writable only inside a lifecycle mutation, which holds the context lease and
an exclusive lease on the tool directory. Before the directory exists, the
`reserved` entry publishes the reserving context's name and `ownershipId`.
The area is content-addressed,
so every context selecting the same clients proves the same files and a
different closure never disturbs them. A second publication records the actual
directory identity, and an unattributed directory beside a reservation this
store published is its own interrupted attempt, adoptable only while empty.
Taking over an attributed area publishes the new writer's context and
`ownershipId` under the directory lease before giving it a writable handle.
Sealing verifies and syncs the complete tree, clears the owner, makes the closure immutable and
records its digest on the binding of the context that sealed it; a sealed area
reopens read-only for every later operation and context. An unsealed
attributed area is completed by an exact replay of the same closure, whose
publication verifies existing bytes rather than overwriting them.

The closure is shared host state that outlives the context that published it
for as long as a binding names it. Every successful controller stage ends by
naming on its context's binding the area it proved, whether it published that
area or found it published, sealing first an area an earlier attempt
published whole but never sealed, or by naming none when it selects no tool.
In the same lifecycle mutation, under a short exclusive root transaction, it then
retires every sealed area no binding names, except one the operation itself
holds open; a context deletion does the same once it drops the context's
binding. An unused `reserved` or `attributed` area retires when its owner
finishes a stage, reserves a different area, or is deleted. A missing owner
or a different `ownershipId` for the same name also permits retirement.
An area held by another live owner stays. Retirement
publishes the areas' entries as `retiring`, removes each directory after
proving it is still the attributed one and taking its exclusive directory
lease, syncs the tools directory, then
publishes the record without those entries. A `retiring` area is no longer
held: no read opens it and the view omits it, and a read accepts its directory
present, partly removed or gone. An interrupted reservation can retire only
as an empty directory, and its `emptyOnly` flag preserves that restriction
across a retry. The next retirement, or a stage whose closure
names it, finishes it before anything else
(`TestAStageRetiresTheAreaNoBindingNames`,
`TestAnAreaAnotherBindingNamesStaysUntilItsContextIsDeleted`,
`TestAStageWithoutToolsReleasesItsSealedAndUnfinishedAreas`,
`TestInterruptedToolAreaRetirementNeverRemovesNewContents`,
`TestAnAreaTheOperationHoldsOpenStays`,
`TestAnInterruptedRetirementIsFinishedByTheNext`).

A controller stage also extends the retained tool sources it acquires under.
Before acquisition it publishes the exact source identities it will fetch into
the same atomic record, append-only: reusing an ID with different bytes or
origin refuses.

## The setup subtree

`/var/lib/bootwright/controller/install/` is setup's own, independently versioned and
outside the registry: the Controller descriptor never names it, no registry
verification decodes it, and it stays root `0700` like the rest of the store.
Setup creates it, and the `controller/` container it lies in, under one exclusive
registry transaction when either is missing.
`controller/install/lock` is the exclusive lock of setup and of runtime publication, which
the controller stage's host-package install takes too. Setup and the stage
never wait for it and refuse a held lock as busy; a launch's
[cache-only rebuild](../controller.md#the-controller-runtime) waits for it,
polling so that cancellation ends the wait.

`state.json` is the canonical record whose version is `prerequisites.SetupStateFormat`
(in `internal/controller/prerequisites/setupstore.go`), at most 8 MiB. Its
`pending` member, `{id, planDigest, actions, startedAt, requested, added}` and,
while a package transaction is open, `transaction`, is
written and synchronized before setup's first effect and cleared with the
receipt it writes last. The `receipt` holds the platform (`id`, `versionId`,
`like`, `architecture`, `glibc`, `tested`), the lock digest, the runtime
(`digest`, `interpreter`, `python`, `abi`, `ansibleCore`), the closure digest
and the packages, each with its requirement, what requires it, the provider's
NEVRA, its repository and `installedBy`, a setup run ID or
`present before bootwright`, and `added`, the
[packages its install transactions added](../controller.md#host-packages),
each `{nevra, installTime}`, sorted by NEVRA and at most 1024, which alone
decides what uninstall removes; past 1024 the set is empty and the optional
`addedOverflow` member, true, is present on the receipt and on the pending
intent, and uninstall then removes no package; `pending.added` holds the set of a package
step that completed before the receipt. `pending.transaction`,
`{start, held}`, is written before dnf runs: the transaction's start in Unix
seconds and the sorted, distinct `name.arch` of every package held before it,
at most 16384; the step that records its added set clears it, and an install
that finds it records that set first. `requested` freezes the requirements absent before
this setup's package transaction. A resumed setup retains that intent and its
original ID until it writes the receipt, attributing newly present requested
providers to that ID. A subsequent setup carries forward every still-installed
provider attributed to an earlier setup, including its Python interpreter,
matching the requirement and package name across NEVRA updates. If no log run
can be retained, the durable setup ID instead uses `install-` followed by a
random 32-digit hexadecimal token; it names no output file.
`runtimes` names the current and the previous
runtime digest. A receipt is **complete** for a runtime when the record
decodes as `SetupStateFormat`, holds no pending intent, and its receipt names
this build's lock digest and that runtime's digest (`settleSetupState`); a
[cache-only rebuild](../controller.md#the-controller-runtime) also requires the
receipt to name the runtime's interpreter path and ABI
(`TestInstallCheckReportsReadinessWithoutPlanningOrEffects`,
`TestARebuildIsRefusedWhereOnlySetupCanPrepareTheRuntime`). A record or subtree that cannot be read for an I/O, bound or
permission reason is refused as a storage failure and kept, never taken as
another build's. A record whose content does not decode as this build's
format, or a subtree holding a name this build does not list, is another
build's: a launch refuses `controller.state`, "the controller setup
record was written by another Bootwright build", and one that finds `pending`
refuses `controller.state`, "a controller setup (`<id>`) was interrupted
before it finished", each with the remedy `run bootwright install`. Setup
discards another build's subtree after confirmation and re-inspects an
interrupted one ([setup flow](../controller.md#the-setup-flow)).

A runtime is built in `runtimes/.stage-<32 hex>`, a directory setup creates
exclusively, and published at `runtimes/<runtime-digest>/` only with its
`runtime.json` and its `.lock`: one `syncfs` of the store filesystem, a
`renameat2(RENAME_NOREPLACE)` and a synchronized parent, so a directory under
a runtime digest always holds a whole runtime. A publisher that finds the
runtime already published discards its stage, and setup removes the stages a
killed run left under `controller/install/lock`, however many entries `runtimes/` holds. A
launch holds the runtime's `.lock` shared for its whole Ansible block, and only
while the runtime's `runtime.json` names its own digest; retirement takes the
lock exclusively without waiting, so a runtime in use is skipped, and retires a
runtime whose `.lock` is gone, which no launch can hold. Retirement renames
the runtime to a stage name, synchronizes the parent and then removes it.
Its contents hold the modes a Python virtual environment creates, and the
`requirements.lock` its build installed from, which names each wheel's SHA-256.
Before each launch the runtime's `bin/` directory and every directory above
it, its `.lock`, `bin/python`, the interpreter it leads to and the
interpreter's standard library directories must be owned by root and writable
by no group or other, or the launch refuses
(`TestTheGuardRefusesARuntimeThatNoLongerVerifies`); the launch checks no file
beneath `site-packages`, which only the store's root-owned `0700` directories
above the runtime protect. Locked wheels are cached at `cache/wheels/<sha256>/<filename>`, each
verified for size and digest before it is renamed into place.

Which runtimes and cached wheels a setup keeps and retires follows its
[retention](../controller.md#publication-and-interrupted-setup).

What setup's dnf prints is kept outside this subtree, under the log root, as
its [setup output](log-root.md#setup-output), which owns its name, bound,
numbering, retention and refusals.

## Publication and recovery

Publication writes and syncs an exclusive private staging file, revalidates
the held directory and previous record identity, then renames and syncs its
parent. A pre-rename failure is uncommitted and removes its staging file; a
staging file a killed publication leaves is removed by the next command that
opens a registry transaction
([storage and publication](../contexts.md#storage-locking-and-publication)).
An uncertain rename or durability closes the transaction capability and
permits no further mutation, and its refusal names the command that met it
([controller stage](../controller.md#the-controller-stage)). The root lock
precedes acquisition of the selected context lease. Lifecycle effects retain
that context lease and their opened bundle leases, taking short root locks
for shared-state reads and publications. Read-only area capabilities expire
with their callback, and all
mutation capabilities expire with their transaction. Reads never bootstrap,
upgrade, repair or write these records.
