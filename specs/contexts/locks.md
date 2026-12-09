# Locks and waits

Workspace owns the advisory locks that order every command on the state root:
which lock each command and phase takes, how long it waits and what it refuses.
The [store](../contexts.md#storage-locking-and-publication) owns what those
locks guard.

## Locks and classes

Two advisory locks guard the store:

- the host-wide **root lock** on the verified, never-replaced root inode,
  shared for a read and exclusive for any command that may publish; and
- a context's **lease**, exclusive for mutation and shared for a bounded run,
  acquired on that context's directory while the root lock is held.

A media stage's own lock marks a live [acquisition](../contexts.md#media-acquisition) or the
add adopting a retained stage, and guards only that stage and the record
retained beside it.

| Class | Root lock | Lease | What it may do |
| --- | --- | --- | --- |
| read | shared | none | Publish and repair nothing. |
| short publication | exclusive | none | Publish one record; every other command that may publish is one. |
| leased publication | exclusive | held | Publish a context's state. |
| lease-holding effect | none between short root transactions | exclusive | Execute a lifecycle effect. |
| bounded run | shared during admission and each bundle access, none otherwise during effects | shared | Excludes lifecycle mutation of its context. |
| unlocked acquisition | none | none | Copy, hash, read or prompt between holds. |
| setup lock | none | none, or the caller's | Prepare the controller runtime under [`controller/install/lock`](controller-record.md#the-setup-subtree), which the controller stage and a launch's rebuild also take. |

A lease, a bundle lease and a media stage's lock are acquired only while the
root lock is held, and never wait while it is held; a lease holder later waits
for the root lock in short transactions, and a transaction after effects
[waits for a lease](#lease-waits) only between whole tries, holding no lock. `uninstall` alone takes the setup lock under the root
lock, without waiting.

| Command or phase | Class |
| --- | --- |
| `context list` and `current`, `status`, `diff`; `apply --dry-run`; the reads that precede `apply` and `destroy`; SSH-trust and input reads | read |
| `logs`, at each operation poll and as it opens a run's output; `secret check`, `list` and `show`; `secret encryption status` | read |
| the state-root admission of an elevated `install --dry-run` and `install --check`; `catalog media list`, with each image `--checksums` opens | read |
| the admission a `catalog media add` or `catalog media delete` without `--yes` reviews, and the plan a `context update` or `context delete` without `--yes` presents, before its confirmation; the store check a `secret set` from standard input makes before it reads | read |
| `context use`; a `context update` that imports no input | short publication |
| `catalog media delete`; the admission and publication of `catalog media add` | short publication |
| the SSH trust that `machine trust` or a confirmed first use records | short publication |
| the registry transaction in which `install` creates a missing setup subtree | short publication |
| `context init`; a `context update` that imports input; `context delete` of a ready context | leased publication |
| `secret set` (from standard input, only to write what it read), `generate` and `delete`; `secret encryption init` and `rotate` | leased publication |
| the Secret binding `apply` and `destroy` take before they execute; their short shared-state publications | leased publication |
| the execution of `apply` and `destroy`, between short root transactions | lease-holding effect |
| [bounded runs](../cli/output.md#bounded-run-output), including Machine power and `diff --observe` | bounded run |
| the [acquisition](../contexts.md#media-acquisition) of `catalog media add` between its holds: its copy or download, or its re-read of a stage it adopts, its digest verification, and the record it retains beside a stage whose publication met another's lock | unlocked acquisition |
| the full read of each image by `catalog media list --checksums`, through the descriptor its shared hold opened | unlocked acquisition |
| the confirmation prompt of `catalog media add`, `catalog media delete`, `context update` and `context delete` | unlocked acquisition |
| the [read of standard input](../secrets.md#acquisition-and-commands) by `secret set --value-stdin` or `--password-stdin`, including its terminal prompt | unlocked acquisition |
| every other part of `install` | setup lock |

A read holds its lock until all stored input or secret-session files have been
consumed, and a mutator holds its locks until it finishes, except that
lifecycle effects and bounded runs release the root lock after admission
while retaining their context lease;
`catalog media add` releases the root lock while it acquires,
`catalog media list --checksums` releases its shared hold before it reads any image
in full, neither `catalog media add`, `catalog media delete`, `context update` nor
`context delete` holds one while it prompts, and a `secret set` from
standard input holds none while it reads, then takes the exclusive root lock
and the lease to write and re-proves its
[replacement decision](../secrets.md#acquisition-and-commands) there. Every
mutator except `uninstall` waits, unlocked, while anything holds
the root lock, shared or exclusive, up to the root lock wait or cancellation,
then refuses `context.busy`; a read and a bounded run's bundle access wait the
same way for their shared hold, up to the [read wait](#read-waits) or, for a
bundle access, the root lock wait; uninstall, a `logs` poll and a lease refuse
at once with a retry remedy, except the [lease waits](#lease-waits); SSH session admission
(`HoldSessionAdmission`) takes its shared hold with the mutators' wait; no lock or lease is ever taken over.
Lifecycle admission and `status` use the same lease test as log following.
`status` tests once while it holds the shared root lock. Acquiring an exclusive
lease requires the exclusive root lock, so the answer holds at read time.
A view that already holds the lease answers from its own mode. Alongside an
exclusive lease it shows only verified records for that context's exclusive
holders.
A `logs --follow` takes no lease,
and `logs --install` no root lock, so it lists the log `controller/` unlocked:
whether a writer still holds the operation, run or setup it follows is a
non-blocking lock test released at once. That probe of the setup lock is a
shared test, and `install` takes the setup lock without waiting, so
an install that starts at the instant of a probe is refused as busy with
`context.busy` and repeats at once. A lease is held
only once its stage collection, layout verification and reservation check
succeed; a lease that refuses is released at once. `install`
[selects no context](../controller.md#the-setup-flow), so it
takes no lease and collects no stage in a context's `state/` subtree. Its
reads take no root lock beyond that admission, and its run holds none exclusively: it opens
one exclusive registry transaction only to create the root, `controller/` and its
setup subtree when missing, then holds only `controller/install/lock`
([controller](../controller.md#host-identity-and-shared-prerequisites)).
Revalidate target, identity and evidence under those locks. Read-only
operations perform no repair, initialization or publication.

## Journal lock

The [context journal](../state-reconciliation.md#context-journal) directory
carries its own advisory lock, taken after the context lease a writer already
holds: exclusive to publish an event, shared to read. A writer or reader waits
for it at most `journalWait` in
`internal/workspace/contextfs/journal_linux_amd64.go`, then gives up without
failing the command. No effect, adapter or other lock acquisition runs under it.
A command's closing event takes no lease: it is published under a shared root
hold and the journal lock alone, once the context's incarnation and owner
match the admission's, so a command that holds the lease meanwhile never costs
it (`TestAJournalClosesBesideAnExclusiveLeaseHolder`).

## Lease waits

The transactions an `apply` or `destroy` opens after its effects released its
execution lease wait for a lease another command holds, up to the lease wait
(`leaseLockWait` in `internal/workspace/contextfs/files_linux_amd64.go`): the
one that gives back what a completed removal owned, and the one that
restores the evidence a registration that provably failed raised. Such a
transaction is `AwaitLifecycle` on the lifecycle workspace port.

A lease refused at once before the transaction's callback ran is the only
refusal it tries again. It then returns, releasing the root lock, sleeps with
the root lock wait's backoff while a [holder record](#holder-records) still
names a live holder of that lease, reading only that record and taking no store
lock, and then runs the whole transaction again, so each try
re-proves the root, the registry, the context's identity and the basis it
publishes against; no root holder ever waits for a lease. A callback that ran
is never repeated, whatever it returned. The bound is hard: a try's own root
lock wait ends with it. Past the bound it refuses `context.busy`.

An interrupt never adds the lease wait to the command's end: a transaction
whose command was interrupted before it began makes its one try, and an
interrupt during the wait ends it at once with the refusal of the last try. A
running callback is never interrupted. Each such transaction leaves what the
bound leaves: the running evidence a failed registration raised, or a
completed removal's finalization owed. Every other transaction is its own
verb's main one and refuses a held lease at once; the claim reclaim after a
settled destroy keeps that refusal too, because it refuses nothing and leaves
the claim for the next one. The journal's closing event waits for no lease
(see [journal lock](#journal-lock)).

## Read waits

A read takes its shared root hold waiting, unlocked, with the root lock wait's
backoff, up to the read wait (`readLockWait` in
`internal/workspace/contextfs/files_linux_amd64.go`), while a short exclusive
publication holds the root lock; past it, it refuses `context.busy`. This holds
for every read the class table names, the shared inspection a `context update`
or `context delete` presents its plan from, and the controller read. A read
holds no lease and no other lock while it waits.

Three holds keep refusing at once: each `logs` poll, which log following
skips and counts; `uninstall`, which takes the root lock itself; and every
lease and lease probe. A bounded run's bundle access takes the shared root
hold only for that access and waits for it as a mutator does, up to the root
lock wait, holding only its own shared lease and bundle leases meanwhile, so
no root holder waits for it.

## Holder records

A command that takes the root lock exclusively, or a context's lease, shared
or exclusive, records itself as that lock's holder. Uninstall uses an
unrecorded root lock and removes idle holder records after state removal
succeeds. Each holder has a strict JSON record of at
most 4 KiB naming the lock, its mode, the context, the locked directory's
inode, the command, its pid, process start time and boot id, and when it took
the lock. A read's shared root hold records nothing. Records live per boot in
the holder root `/run/bootwright-holders`, never in the store: a root-owned
`0700` directory the writer reaches by no-follow descent and creates `0700`
when missing; a root that is a link or not private is neither written nor
read. The writer stages `<pid>-<start>-<seq>.partial`, takes an exclusive
flock on it through a close-on-exec descriptor it keeps, writes it and renames
it to `.json` without replacing any name; on release it unlinks the record,
closes it, then unlocks the lock. Before writing it removes, bounded to 1024
entries of each kind, each final record and each stage whose flock is free;
a reader lists at most 1024 final records, counting no stage.

A record is advisory and never the lock: exclusion is only the kernel flock
on the root or the context directory, and a record that cannot be written is
skipped without a refusal or a warning. A refusal of a busy lock names each
holder whose record flock is held, whose pid has the recorded start time and
whose boot is this one: `held by bootwright apply (pid 4211, since 12:03:07)`,
adding `process stopped: resume it with kill -CONT 4211 or end it; the kernel
then frees the lock` for a stopped process. With none it says `holder unknown`,
or, past the root lock wait, `held by a read command or an unrecorded
holder`. [`uninstall`](../controller.md#the-uninstall-flow) removes the holder
root when no live record remains.

## Command pairs

Each pair below is a first command holding its lock and a second one started
meanwhile; `TestTheThirteenCommandPairs` pins every row. Each `context.busy`
names the first command as its [holder](#holder-records).

| Pair | Deciding lock | Second command |
| --- | --- | --- |
| `apply` + `apply` | context lease, exclusive | refuses `context.busy` at once |
| `apply` + `destroy` | context lease, exclusive | refuses `context.busy` at once |
| `apply` + `status` | shared root hold, no lease | runs; waits out a short root publication up to the read wait |
| `apply` + `status --history` | shared root hold, no lease | as `status`; a history moved meanwhile is the engine's retry |
| `apply` + `diff` | shared root hold; `--observe` takes the bounded-run lease | `diff` runs as `status`; `--observe` refuses at once, and once observing waits out a short root publication for each bundle access |
| `apply` + `logs --follow` | the lease probe; the shared root hold per poll | sees a writer while the lease is held; a poll refuses at once beside a root publication |
| `apply` + `context update` | root lock, then the lease | refuses `context.busy` at once on the lease |
| `apply` + `context delete` | root lock, then the lease | refuses `context.busy` at once on the lease |
| `apply` + `machine power` | context lease against the bounded-run lease | power refuses at once; in reverse, the apply's [post-effect transaction](#lease-waits) waits out power, and refuses past the lease wait |
| `apply` + `cluster update-admin-creds` | context lease, exclusive | refuses `context.busy` at once |
| `apply` + `secret set` | context lease, exclusive | refuses `context.busy` at once |
| `destroy` + `destroy` | context lease, exclusive | refuses `context.busy` at once |
| two contexts, one host | host-wide root lock | a read and a mutator of the other context wait out a short exclusive hold, and refuse past the read wait or the root lock wait |
