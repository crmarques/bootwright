# Durable contexts

Workspace owns named contexts, Context configuration, immutable input revisions,
per-user selection and local publication. The private Linux/amd64 store reads
one registry format. Malformed root-store records, unsupported formats,
contradictory identity and unsafe filesystem objects fail with `context.state`.
There is no archive retention or staging directory.

## Identity and selection

A context's name is its identity. Names are lowercase DNS labels of at most 63
characters, and no separate identifier, allocation namespace or counter exists.
The registry reserves a name through `initializing`, `ready` and `deleting`.
Only ready contexts are usable; lack of an input revision is a valid ready state.

A name is free again once its deletion completes, and recreating it produces an
independent context: deletion removes that name's input revisions, keyring,
controller binding and other per-context state before the registry entry, so the
replacement starts with none of it. While a deletion remains incomplete the name
stays reserved and only `context delete --name <name> --purge` may finish it.
The consequence of name identity is that a reference another user or record
still holds resolves to whatever context now carries that name. Only a record
that carries the [recorded directory identity](#recorded-directory-identity), such
as a selection receipt or an execution receipt, detects that the name was
recreated; one that holds only the name cannot tell.

Not yet met: no random `ownershipId` is minted at context init and bound into
every ownership proof, so a context recreated under the same name can claim
what an earlier one left; the [direction](project.md#design-priorities-and-non-goals)
names that identity as the proof that an object is this context's own, with
old stores and marks refused by a named way out; tracked as
[B568](milestones/backlog.md#b568).

Import copies the admitted input into the store under the product's
[copied-input rule](project.md#design-priorities-and-non-goals). The recorded
original input and Environment directories are provenance for logical compiler
paths and diagnostics: they are never context identity, are not unique across
contexts and are never read again. Any number of contexts may import one
directory, a later import may come from any directory, and the recorded
directories follow the selected revision. Runtime state remains separate from
authored input. Context identity is not derived from a source directory.

Current selection belongs to the invoking user in `~/.bootwright/context`, a
bounded canonical JSON record containing `version` (`contexts.SelectionVersion`) and `name` (at most
4096 bytes). Its parent
is user-owned `0700`; the regular file is user-owned `0600`. Resolve the account
through the invocation identity, never `HOME`: an operator whose account comes
from a directory service resolves through NSS with a pinned, root-owned
`getent` under the same single-entry and clean-home checks, `/etc/passwd`
serving only where `getent` is absent, and a `sudo -i` root shell resolves as
direct root, as [local privilege and user identity](cli.md#local-privilege-and-user-identity)
states. Perform its filesystem effects with that user's credentials. Use verified
no-follow handles, exclusive temporary files and atomic replacement. A refusal
raised under that account reports that account's own bounded diagnosis and
its repair, so an elevated command names the same repair as an unelevated one
(`TestAnElevatedSelectionRefusalKeepsItsRepair`).

Unsafe ownership, permissions, object type (a symbolic link included) or link
count fail with `context.state`, naming the object and its repair: an unsafe
marker names `~/.bootwright/context` and its removal followed by
`bootwright context use --name <context>`, and an unsafe directory names
`~/.bootwright` and that it must be a directory the user owns with mode 0700.
Content the store cannot read as a supported record, including
a superseded format, an unknown or retired field, a non-canonical encoding and
an over-bound file, is the account's own superseded marker rather than an unsafe
object: report no current selection, hold its observed identity, and let the
next selecting command replace it. A superseded marker never requires manual
repair.

There is no global current selection. Explicit `--context` bypasses the user
file; an implicit selection must still name a ready registry entry. A selection
naming an absent context fails naming that context, with
`bootwright context use --name <context>` and
`bootwright context init --name <name>` guidance. List remains
usable without a current marker. Init selects only after store publication;
use changes only selection; update preserves it; delete clears only the
invoking user's matching name. Never enumerate other users' homes.

Store publication and user-file publication are separate durable effects. If
selection fails after creation, retain the context and report that creation
succeeded but selection failed, with the selection store's own diagnosis and
`bootwright context use --name <name>` guidance.
Never claim rollback. A post-rename sync failure reports uncertain durability.

### Controller relationship and host binding

An admitted Environment names its required controller Machine under
[the API contract](api/environment.md#controller-machine). Empty context
initialization remains valid without an Environment. Importing that
relationship does not bind the registry to a newly verified host, move local
state, change its root or infer a Machine from the invocation.

[Controller](controller.md) owns verified local-host evidence and setup
semantics. Workspace owns the setup subtree's receipt and the binding between context
name, admitted controller Machine identity and verified host. First binding is
published by the first `apply` that uses the host, under the root lock and
context lease it already holds, before that operation reserves anything or
performs any effect, and only once setup completed; on a host no context
bound yet it also creates the controller record. Setup claims no context, and context
import, preflight and inspection never publish it. Missing, contradictory or
different host evidence refuses without replacement. A changed Machine name
cannot silently transfer an existing binding. Ordinary same-host reboot must
remain distinguishable from relocation in the qualified identity
implementation.

A host whose [identity](controller.md#host-identity-and-shared-prerequisites)
changed, because its machine-id, DMI product UUID or root filesystem UUID
changed, strands every context bound to it. The refusal names its exits in
order: run on the host the binding names, or restore those identity values on
this one; if this host keeps the same state store under the changed values,
`bootwright rebind-host`; otherwise `bootwright context delete --name
<name> --purge --allow-orphans`, naming what it abandons. Destroying each
context from the original host is the only exit that needs no rebind, so it
precedes a planned change of any of those values
(`TestTheHostMismatchRemedyNamesItsExitsInOrder`).

`bootwright rebind-host` (D184) is that explicit rebind. It reads the
recorded identity under the shared root lock and refuses when it equals this
host's, then asks with no lock held, naming the recorded and the new
machine-id, DMI product UUID and root filesystem UUID and asking the operator
to affirm that the recorded host no longer runs this store; with `--yes` it
takes `--recorded-host-retired`, that affirmation, and `--machine-id`,
`--product-uuid` and `--root-uuid`, which must name this host's values and
which a repeated command names only by placeholder. It then takes the
exclusive root lock, verifies the store as every registry transaction does,
so a store whose controller or context directories are not the ones its
registry attributed, as a file-by-file copy's are not, refuses
`context.state`, and refuses when the record no longer holds the identity it
confirmed. That check cannot tell a byte-for-byte clone (a disk image, a
filesystem snapshot or a cloned VM) from the store, because a clone keeps the
inodes the registry attributed; only the operator's affirmation
rules out a recorded host still running its copy. It rewrites the record once through the controller
record's atomic publication: the host identity becomes this host's and each
binding's host digest follows it, while every binding's context, Machine and
tool closure and every reservation stay. A rebind stopped before its rename
changes nothing and its repetition rebinds; one whose publication is uncertain
names its repetition, which finds the record already naming this host and
changes nothing (`TestARebindKeepsEveryBindingAndReservation`,
`TestARebindRefusesAnotherStoreAndAChangedRecord`,
`TestAnInterruptedRebindIsRetried`,
`TestARebindAsksNamingBothIdentitiesOrTakesThemNamed`). This is the one place
the identity values reach output: the prompt shows them to the root operator,
and no result or diagnostic carries them, not even a refused run's remedy
(`TestARefusedRebindNeverRepeatsTheIdentityItNames`).

Workspace keeps that shared-host state, the Controller descriptor and record,
the tool areas and the setup subtree with its receipt and runtimes, in the
[controller record](contexts/controller-record.md).

After definitive setup completion, preserve existing lifecycle guards. A safe
input update retains binding identity; context deletion may drop disposable
context-specific references but never uninstalls shared packages or deletes
runtimes or host evidence; it retires only a
[tool area](contexts/controller-record.md#tool-areas) no remaining binding
names. Package failure or process death is not disposal
proof. Complete-store restore must preserve these relationships under the
[restore boundary](#format-and-restore-boundary); a changed host identity is
resolved by the explicit `bootwright rebind-host` this section defines.
[Architecture](architecture.md#controller-host-and-local-services) owns consumer
boundaries.

## Context configuration

A Context is a standalone setup document, separate from the Environment graph:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Context
metadata:
  name: example

spec:
  secretStore:
    type: local-keyring
```

The envelope and all records are closed. Exactly one document is accepted;
`metadata.name` must equal the command's required `--name`. The secret-store
type defaults to `local-keyring`; its current configuration has no additional
parameters. Unknown types/fields, duplicate keys, aliases, conflicting names,
and malformed values refuse before publication, under the file's path. An
unknown or duplicate field is named by its field path and YAML line; a
document offered as Context configuration that declares a different kind or
version is refused naming the apiVersion and kind it declares. The remedy
distinguishes the [accepted file and directory combinations](cli.md#parsing-and-input-conventions).
Configuration contains no
material, runtime identity, path override or user selection.

Store the canonical defaulted document as `context.yaml`. Context commands
admit it independently of desired-state compilation; it does not participate
in Environment resources, defaults, or effective rendering. Init without a
Context document synthesizes the default configuration. Current
configuration fields are immutable: an equivalent configuration-only update
succeeds without writes or confirmation; backend changes refuse.

## Frozen input and provenance

Context init and update compile all acquired desired state before creating or
changing runtime state. A directory import opens one directory and acquires
its candidates. A desired-state file import acquires only the named `.yaml`
or `.yml` stream under the invoking account. Bootwright uses the file's
parent as the input directory for provenance and containment checks without
scanning it or acquiring companion files. Omission of desired state at init
creates a context without desired state; omission at update preserves its
selected input revision. An input update preserves the context's name, secrets
and runtime state, and the
[mutation guard](state-reconciliation.md#context-mutation-evidence) refuses one
that would invalidate exact continuation. Once the guard admits it, an update
whose admitted manifest equals the selected revision's, its revision aside,
over frozen bytes that still verify, keeps that revision: it publishes
nothing, asks nothing and reports the context unchanged, so a completed apply
over that revision still
[settles](state-reconciliation.md#lifecycle-unit). Changed input over a
completed apply warns, before the prompt, with `input.changed-since-apply`. When an
[additive apply](state-reconciliation.md#additive-apply) would admit it, the
warning (`input.added-since-apply`) prints the sentence the `diff` [Input row](cli.md#comparison-header) prints for it,
`bootwright apply` adds it to that apply without running any of its blocks,
with the same caveat that this predicts the admission without proving the
custody of the material the added instances borrow, and names no destroy;
the update computes that prediction in a read of its own under the shared root
lock, before its own transactions. Otherwise it warns
that apply refuses the input until `bootwright destroy --context <name>` takes
back what that apply owns, and that importing the original files again does
not undo the update: they become a new revision, which apply refuses the same
way. Over a [trimmed](state-reconciliation.md#staged-destroy) context it warns
`input.changes-kept` when the restoring apply would refuse the input: for a
kept step, naming those steps and the destroy that takes them back, or for a
step none took back; `input.settles-trimmed` when the input drops steps the
staged destroy took back, naming them and whether the next apply settles
with no step or restores the rest beside their release;
and `input.restore-unchecked`, with the cause, when that comparison could not
plan the input.

Before directory discovery or file compilation, resolve the
state-root location read-only and reject a root within the input directory;
revalidate containment through held handles at publication. Freeze every
acquired YAML candidate and permitted marker, including streams excluded by
Environment selection. Copy exact bytes, never payloads or an effective-state serialization.
All ordinary acquisition, parser and semantic limits still apply.

Each immutable revision records the canonical original input directory,
Environment directory, canonical relative file names, file category, byte
length and SHA-256 digest. A manifest lists every frozen file exactly once.
Replay opens only those listed files through held revision handles. Extra
unlisted files never enter compilation. Paths must remain beneath the original
input root, satisfy acquisition path/exclusion rules, and use their correct
YAML or marker category. Lengths and digests are verified before compilation.
Manifest integrity failures never fall back to the original source directory.

Logical compiler paths are original input directory plus manifest-relative
path. This preserves selection, counts, diagnostics and field-level
provenance through recompilation. Import does not rebase typed payload
references or copy, inspect or expand the paths they name.

Code: [context admission](../internal/workspace/contexts/admission.go).
Held by: `TestContextFileImportsOnlyTheNamedYAMLStream`.

## Storage, locking and publication

The registry writes private format version `contexts.RegistryVersion`; its
[members](#registry) include the Controller
[descriptor](contexts/controller-record.md#descriptor), which a host's first
binding adds and setup never adds. The 4096-name bound applies to active or reserved contexts, not past creations.

A `registry.json` of any other format version than `RegistryVersion` is
refused rather than converted, as state this build cannot read, with the
other-build guidance below, and nothing in that store is rewritten. There is
no fallback from corrupt state to older metadata. Earlier development stores
are unsupported under the
[development policy](project.md#design-priorities-and-non-goals); a version
alone proves no layout compatibility.

### Store layout

The production root is `/var/lib/bootwright`. Its host-wide state lives in one
`controller/` directory: the Controller subtree `controller/record/` follows
the [controller record](contexts/controller-record.md) and exists only after a
first binding, and the setup subtree `controller/install/` exists after a
confirmed setup:

```text
/var/lib/bootwright/
  registry.json
  controller/
    install/
      lock
      state.json
      runtimes/<runtime-digest>/
      cache/wheels/<sha256>/<file>
    record/
      state.json
      tools/<tool-closure-digest>/
        sources/
        tools/
  media/
    <filename.iso>
    <filename.iso>.json
  contexts/<name>/
    context.yaml
    desired-state/
      revisions/<revision-id>/
        manifest.json
        file-0000
        ...
      selection-history/
        selection-0001.json
        ...
    state/
      reservation.json
      mutation.json
      operations/
        apply-invocations.json
      trust/
        hosts.json
        session-policy.yaml
    secrets/
      store.json
      keys/
      parts/
```

| Path | Purpose and retention |
| --- | --- |
| `registry.json` | One atomic map of context names to their selected inputs and status, plus the Controller descriptor once a first binding publishes it. |
| `media/` | Host-wide [installer media](managed-os.md#media-store), each image beside its canonical record. Contexts share the bytes read-only and freeze them through reservations. [Acquisition](#media-acquisition) stages, publishes and retains images here. Reservations guard deletion. |
| `controller/` | The host-wide state no context owns, in a plain container no descriptor attributes, created with the setup subtree and, if missing, by the first binding. It holds only `install/` and `record/`, each a private directory; any other entry, either of them of another type, or a `record/` no descriptor declares refuses the store (`TestTheStoreAdmitsControllerWithOnlyInstallAndRecord`). |
| `controller/record/` | The [Controller record](contexts/controller-record.md), its tool areas and its publication stages, in the directory the descriptor's inode names. |
| `controller/install/` | Setup's own [subtree](contexts/controller-record.md#the-setup-subtree), independently versioned and outside the registry: its lock, its `prerequisites.SetupStateFormat` record with the pending intent and receipt, the published runtimes and the locked wheel cache. |
| `contexts/<name>/context.yaml` | Canonical immutable Context configuration; keeps the authored configuration contract separate from runtime metadata. |
| `desired-state/revisions/<revision-id>/` | Immutable input snapshot, so publication and protected recovery can retain a complete selected revision. Collect unselected revisions only with disposal proof. |
| `manifest.json` | Original input provenance, blob mapping, sizes and hashes needed to verify and replay the snapshot. |
| `file-NNNN` | Exact acquired descriptor or marker bytes; authored filenames never become storage paths. |
| `desired-state/selection-history/selection-NNNN.json` | One [selection receipt](#desired-revision-selection-history) per changed selection. |
| `state/reservation.json` | Durable name-ownership evidence for interrupted creation and guarded deletion. |
| `state/mutation.json` | Lifecycle ownership and operation evidence; missing or unknown evidence prevents destructive cleanup. |
| `state/operations/` | [Reconciliation-owned operation records](state-reconciliation.md#operation-records). Workspace supplies the held area and its publication primitives; it never interprets their content. The operations' logs and every run's output lie under the [log root](#log-root), never in the store. |
| `state/operations/apply-invocations.json` | The [apply invocation ledger](state-reconciliation.md#reading-operation-history). |
| `state/trust/hosts.json` | Context-managed [SSH host trust](cli.md#host-key-trust), one public key per Machine and endpoint. `machine trust` or confirmed first use can replace an obsolete endpoint owner atomically against the exact prior content. |
| `state/trust/session-policy.yaml` | Active [session policy](api/session-access-policy.md), removed with the context. |
| `secrets/` | Context-bound encrypted custody with its own independently versioned [storage contract](secrets.md#local-keyring). |

Every directory is owned by `root:root` with mode `0700`; every file is owned
by `root:root` with mode `0600`, except the store's entries among the
[mode exceptions](security.md#filesystem-and-artifact-safety). All store access runs as root. No environment variable selects another
production root. Isolated test storage is injected at
composition. Reject unsafe existing objects without chmod/chown repair. A root
of another type, owner or mode refuses naming the type, the `uid:gid` owner and
the octal mode it holds and the `root:root` `0700` directory it must be, and
says that nothing repairs it, with the guidance below for a root another build
created. A root that is itself a symbolic link is such a root, refused the
same way except for its repair: replace that path with a directory, such as
the one the link names or a mount of that storage, then repeat the command
(`TestAStateRootThatIsALinkIsRefusedAsARootOfAnotherType`). An ancestor of the
root that is a symbolic link or not a directory refuses `context.state` naming
that absolute path and its type, that the store reaches its root only through
directories and never follows a link, and the repair: replace that path with a
directory, such as the one a link there names or a mount of that storage, then
repeat the command (`TestAStateRootBehindALinkNamesTheAncestorAndItsExit`).

A host whose `/var/lib/bootwright` holds a store another Bootwright build
created is not a supported controller for this build until that build's
environments are retired and its root archived. This build refuses that root
and never adopts or converts it, by what it lacks rather than by recognizing
another build's files. The refusal says that another Bootwright build may
manage live environments there, to run this build on another controller host
or to retire that build's environments before archiving its root, and that the
root is never moved aside while that build's services run. Once none of that
build's environments remains,
`bootwright uninstall --discard-unreadable` is the exit: it proves
no Bootwright-owned object remains and removes that store with every root this
build keeps on the host, under [the uninstall flow](controller.md#the-uninstall-flow).

### Locks and waits

Two advisory locks guard the store:

- the host-wide **root lock** on the verified, never-replaced root inode,
  shared for a read and exclusive for any command that may publish; and
- a context's **lease**, exclusive for mutation and shared for a bounded run,
  acquired on that context's directory while the root lock is held.

A media stage's own lock marks a live [acquisition](#media-acquisition) or the
add adopting a retained stage, and guards only that stage and the record
retained beside it.

| Class | Root lock | Lease | What it may do |
| --- | --- | --- | --- |
| read | shared | none | Publish and repair nothing. |
| short publication | exclusive | none | Publish one record; every other command that may publish is one. |
| leased publication | exclusive | held | Publish a context's state. |
| lease-holding effect | none between short root transactions | exclusive | Execute a lifecycle effect. |
| bounded run | shared during admission, none during effects | shared | Excludes lifecycle mutation of its context. |
| unlocked acquisition | none | none | Copy, hash, read or prompt between holds. |
| setup lock | none | none, or the caller's | Prepare the controller runtime under [`controller/install/lock`](contexts/controller-record.md#the-setup-subtree), which the controller stage and a launch's rebuild also take. |

A lease, a bundle lease and a media stage's lock are acquired only while the
root lock is held, and never wait; a lease holder later waits for the root lock
in short transactions. `uninstall` alone takes the setup lock under the root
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
| [bounded runs](cli/output.md#bounded-run-output), including Machine power and `diff --observe` | bounded run |
| the [acquisition](#media-acquisition) of `catalog media add` between its holds: its copy or download, or its re-read of a stage it adopts, its digest verification, and the record it retains beside a stage whose publication met another's lock | unlocked acquisition |
| the full read of each image by `catalog media list --checksums`, through the descriptor its shared hold opened | unlocked acquisition |
| the confirmation prompt of `catalog media add`, `catalog media delete`, `context update` and `context delete` | unlocked acquisition |
| the [read of standard input](secrets.md#acquisition-and-commands) by `secret set --value-stdin` or `--password-stdin`, including its terminal prompt | unlocked acquisition |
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
[replacement decision](secrets.md#acquisition-and-commands) there. Every
mutator except `uninstall` waits, unlocked, while anything holds
the root lock, shared or exclusive, up to the root lock wait or cancellation,
then refuses `context.busy`; uninstall, a read command taking its shared hold and
a lease refuse at once with a retry remedy; SSH session admission
(`HoldSessionAdmission`) takes its shared hold with the mutators' wait; no lock or lease is ever taken over.
Lifecycle admission and `status` use the same lease test as log following.
`status` makes it once under its shared root hold, and an exclusive lease is taken only
under the exclusive root lock, so none is acquired while it tests; its
answer holds at read time. A view that already holds the lease answers from
its own mode and never tests its own descriptor.
A `logs --follow` takes no lease,
and `logs --install` no root lock, so it lists the log `controller/` unlocked:
whether a writer still holds the operation, run or setup it follows is a
non-blocking lock test released at once. That probe of the setup lock is a
shared test, and `install` takes the setup lock without waiting, so
an install that starts at the instant of a probe is refused as busy with
`context.busy` and repeats at once. A lease is held
only once its stage collection, layout verification and reservation check
succeed; a lease that refuses is released at once. `install`
[selects no context](controller.md#the-setup-flow), so it
takes no lease and collects no stage in a context's `state/` subtree. Its
reads take no root lock beyond that admission, and its run holds none exclusively: it opens
one exclusive registry transaction only to create the root, `controller/` and its
setup subtree when missing, then holds only `controller/install/lock`
([controller](controller.md#host-identity-and-shared-prerequisites)).
Revalidate target, identity and evidence under those locks. Read-only
operations perform no repair, initialization or publication.

### Damaged contexts

Every read and every registry transaction verifies the mapping of every ready
context: its directory and recorded identity, its reservation, its
configuration and the manifest of its selected revision. The context is the
fault domain: a failure of one context's mapping refuses only the commands
that name that context, and every command naming another context runs beside
it. Damage to the registry, a root entry, the controller record or the
`contexts` container still refuses every command. A context's damage refuses
`context.state` naming the context, the entry relative to the state root and
the kernel's answer or the store's own refusal, with that damage's exit: a
context directory that is gone is abandoned with `bootwright context delete
--name <name> --purge --allow-orphans`; a missing or inconsistent
configuration or revision entry in a present directory is purged with
`bootwright context delete --name <name> --purge`; and a replaced directory, a
damaged reservation, a missing `contexts` container or an entry the store
refuses to open, for its type, owner, permissions or link count or a kernel
error, has no supported exit: the purge refuses each of them too, and
Bootwright supports no [restore](#format-and-restore-boundary) of its store, so
the refusal says that no supported command recovers it and asks the operator to
keep the state root as it is and report the refusal. A commit proves in full
every registry entry it rewrites, so one rewriting a damaged context's record
refuses with that damage. The catalog purge reads every context's references,
so it refuses beside any damaged context, naming each. `context list` and
`context current` show a damaged context as a row with its damage
([command results](#command-results-and-confirmation)). The purge of a context verifies every other ready context and
admits exactly that one: its transaction serves only the registry, that
context's mutation state and host reservations, and the deletion of its
record, so it runs beside another damaged context, which stays listed as
damaged. A damaged context's manifest counts at the 4 MiB manifest bound toward
the total that every read verifies, so near that total one damaged context
can make every context read refuse, `context list` included.

### Snapshots and init

A lifecycle operation snapshots its selected context and controller under the
exclusive root lock, then retains the context's exclusive lease throughout its
effects. Readers and other contexts may proceed. Context identity, inputs and
mutation evidence remain scoped to that lease; short root transactions refresh
the registry and shared controller state before reservation, binding, secret
or tool publication. Those transactions and its bundle reads also wait for the
root lock, each up to the bound below or cancellation; one
operation's waits queue, so its Nth concurrent wait may last N bounds. No root
holder waits for a lock, so none deadlocks. Past the bound they refuse
`context.busy`. The block it served then records `failed` when none of its
effect ran, and `unknown` once some may have, such as the custody publication
of what a proved effect produced, which keeps that material as
[produced material custody](state-reconciliation.md#produced-material-custody)
and D124 keep it: the next invocation of either verb observes the block again
and captures what that proves before any inverse runs.
Another context's bindings and reservations are preserved;
changes to this operation's own binding, reservations, host identity or retained
dependency sources refuse. Bundle reads take short shared root locks and retain
shared directory leases; publication holds an exclusive bundle lease until
sealing. Retirement refuses while any reader holds the bundle, and a later
retry completes it. Within this boundary, Workspace
supplies the operation area, the mutation-evidence replacement primitive and
the reservation publication; Reconciliation owns what they contain and when
they advance. It also lends a transaction-scoped secrets area, re-proving the
context's exact record, its layout and its secret directory as a secret
mutation does but under the lock and lease it already holds, fresh for each
caller, closed when that caller returns and serialized between an operation's
blocks. Only Secrets interprets it: the engine keeps
[produced material](secrets.md#produced-material) in custody through it.

Init validates supplied configuration/input before effects, records its
initializing name, and prepares and publishes its directory as below. It
creates default state, empty revision storage and the configured local keyring
through a transaction-scoped Secrets capability. Only after all required data
is durable may it publish ready. Secret initialization never reacquires the
store lock or needs an already-published input revision. No Secret values are
automatically generated.

Interrupted init reserves its name. Retry requires that exact pending name and
configuration and authenticated keyring recovery; input is supplied again from
any directory, which the resumed context records. Never adopt unrelated state.
Prepare the directory at `contexts/.init-<name>-<random>`, with a durable matching
reservation before no-replace rename to its final name. Exclusive init retry
and purge collect at most 16 private stages for that name, containing only
optional `state/reservation.json` within its record bound, including partial
reservation bytes. Foreign shapes refuse untouched; reads never collect.
Attribute an unrecorded final directory only by its valid matching reservation.
Preserve an older unattributable final directory and name restoration or
administrator isolation before retry or purge. Every initializing-name refusal
names both exits: `bootwright context init --name <name>` with its original
Context file, or `bootwright context delete --name <name> --purge` to discard it.

An input update commits in one order, under the exclusive root lock and the
context lease: blobs and manifest, written exclusively and flushed with their
directories; the [selection receipt](#desired-revision-selection-history),
flushed, verified and proved again before the rename; the atomic, synced
registry replacement. The selected revision and receipt reference change there. Readers observe
a complete old or new input; interrupted unpublished revisions are never
adopted by scanning. Atomic record stages stay beside their targets. A failed write removes its
file unless retry relies on it, as below. A write, sync or create the kernel
refuses for capacity (`ENOSPC`, `EDQUOT` or `EFBIG`) refuses as capacity,
naming only the kernel's answer, never a path, and the remedy of freeing space
or raising the quota on the filesystem that holds `/var/lib/bootwright`; any
other answer the kernel gives a write or sync is named the same way, with the
remedy of inspecting that filesystem. Only a failed integrity proof of the
store's own state reads as corruption: the secret area reports capacity and
I/O failures as `secret.store` with that cause and remedy, never as
`secret.store.corrupt`. Every record publication except the
initial registry's and the secret store's exclusive writes stages its bytes
beside its target, proves right before one rename that the destination still
holds what it replaces or renames without replacing anything, and removes its
stage on any failure before that rename, even when the command was cancelled.
Removal happens only while the containing directory still verifies; otherwise
the file stays and the original failure is reported. An operation or run area
removes a directory only once it is empty, and a record only while it is the
file that held exactly the bytes its caller expects, and each removal is
durable when it returns; an entry already absent counts as removed.

## Publication and collection

Registry and controller record writers hold the exclusive root lock during
publication; context `state/` writers hold the context's exclusive lease.
Collection takes the corresponding lock, so no collected stage has a live
writer: only a killed process,
or a failure whose directory no longer verified, leaves one. Every registry transaction first removes the root's registry stages and
the controller directory's stages and, when it takes the lease of a context whose directory identity the registry
records, the stages in that context's `state/` directory and in its operation,
run and trust areas; every secret mutation first removes the stages in its
context's `state/` directory; each does so before it verifies the layout. Only
a private regular file named as that directory's publication stage, on its
device and within its record bound, is removed; anything else is left to the
verification that already refuses it. An operation, run or trust area refuses
a record or directory named as a stage, so collection never removes one.
Reads never collect. Shared inspection verifies up to 16 such stages without collecting them.

The [secret store](secrets.md#local-keyring)'s exclusive writes keep what
they leave for its own recovery. Its replacement stages through the same
publication and removes its stage on any failure before the rename, keeping
its exact read expectation, its publication phase and its not-committed,
committed or uncertain outcome; what a killed write leaves follows
[Local keyring](secrets.md#local-keyring).
The context reservation write also keeps what it leaves: until the registry
records the context directory's identity, the reservation alone lets an init
retry attribute that directory and record the identity that deletion
requires. The initial registry's stage is the recovery artifact the
missing-registry rule below names; a replacement registry stage is removed on
failure like any other, and after a kill by the next registry transaction.
Media stages follow [Media acquisition](#media-acquisition), and tool area
stages follow the [controller record](contexts/controller-record.md#bounds).

After durable registry publication, a pristine context may collect verified
unselected revisions while holding the root lock and context lease. Pristine
means exact `operation: none` and `ownership: none` evidence; unknown or
protected evidence retains all revisions. Revalidate registry selection,
context identity and mutation evidence before removal, and sync the containing
directories. Cleanup reads filesystem metadata, not frozen payload bytes.
Failure after publication reports committed input with incomplete cleanup;
an uncertain publication performs no cleanup. An authorized update of a pristine
context can also collect old unselected revisions before allocating a new one,
after establishing the current selected registry's durability, so a full tree
can recover capacity; a non-pristine context already at 4096 revisions refuses
`context.state`, "retained revision count exceeds its limit"
(`TestAProtectedContextAtTheRevisionBoundRefusesTheUpdate`). Never collect the selected revision or infer disposal proof
from age. Future lifecycle consumers must define retention before their inputs
become collectible.

A lifecycle read may open a retained unselected revision under its shared
lock, through the same no-follow, bounded and digest-verified reads as the
selected one, with its manifest validated against its own context, revision
and Environment directory; it writes nothing, and a mutation transaction reads
only its selected revision. `bootwright diff` and the changed-input refusal
read the revision the owning apply froze, which non-pristine evidence keeps. A
collected revision reads as unknown there, never as a refusal of the command.

## Traversal and bounds

All traversal uses held no-follow handles. Inside the root reject mount
crossings, links, hardlinks, special files, wrong ownership/modes and path
substitution. A listing reads the directory through the handle it holds, never
a fresh resolution of its name, and refuses a directory that was replaced or
moved while it was held. Every publication revalidates location. The
production root `/var/lib/bootwright` must survive a reboot, because it holds
the only ownership evidence of what its contexts realized: it is qualified on
ext4, XFS and Btrfs. A production root on tmpfs or overlayfs, whose upper
layer the kernel does not name, refuses `context.state` before any
publication, and a missing root beneath a directory on one refuses before it
is created, so no empty root remains, naming the filesystem type and the remedy of placing
`/var/lib/bootwright` on a persistent local filesystem, and the
[setup dry run](controller.md#the-setup-flow)'s `state-root` check reports the
same refusal
(`TestAProductionRootOnATransientFilesystemRefusesBeforeAnyPublication`).
tmpfs and overlayfs serve only isolated test roots injected at composition
(`TestAnInjectedTestRootOnTmpfsIsUsed`). Linux must provide `openat2`.
Unsupported containment or durability primitives fail closed.

Bounds apply before allocation/traversal: registry 8 MiB; manifest 4 MiB and
32 MiB aggregate referenced manifests, where a context whose mapping cannot be
verified counts at the 4 MiB manifest bound and the refusal names each context
so counted with its exit; paths 4096 bytes; mutation records
64 KiB, with at most 16 abandoned publication stages beside a context's state
entries; media records 4 KiB; and the operator-visible bounds below. Input and
Secrets limits additionally bound their trees.

| Operator-visible bound | Value | Go constant | Owner of each entry | What frees one |
| --- | --- | --- | --- | --- |
| Blocks in one lifecycle plan | 654 | `MaxBlocks` in `internal/reconciliation/plan.go` | - | - |
| Groups in one lifecycle block | 32 | `MaxGroups` in `internal/reconciliation/plan.go` | - | - |
| Machines in one lifecycle group | 512 | `MaxMachines` in `internal/reconciliation/plan.go` | - | - |
| Impacts in one lifecycle block | 654 | `MaxImpacts` in `internal/reconciliation/plan.go` | - | - |
| Exclusive resources in one lifecycle block | 64 | `MaxExclusive` in `internal/reconciliation/plan.go` | - | - |
| Characters in a lifecycle identifier | 63 | `maxIdentifier` in `internal/reconciliation/plan.go` | - | - |
| Bytes in one canonical lifecycle request | 256 KiB | `MaxRequestBytes` in `internal/reconciliation/plan.go` | - | - |
| Canonical request bytes in one lifecycle plan | 8 MiB | `MaxPlanRequestBytes` in `internal/reconciliation/plan.go` | - | - |
| Encoded bytes in one stored lifecycle plan, including metadata | 10 MiB | `MaxPlanBytes` in `internal/reconciliation/operationstore/records.go` | - | - |
| Active or reserved context names | 4096 | `maxContexts` in `internal/workspace/contextfs/store.go` | the context | `bootwright context delete --name <name> --purge` |
| Revisions per context | 4096 | `maxRevisions` in `internal/workspace/contextfs/store.go` | the context | the next input update collects every revision no operation needs; one that owns objects keeps them until `bootwright destroy` takes those back |
| Host [reservation](contexts/controller-record.md#record) entries the controller record holds | 256 | `maxControllerReservations` in `internal/workspace/contextfs/controller_records.go` | the claiming context | the completed removal that releases the claim, or `bootwright context delete` |
| Retained [controller bundle namespaces](contexts/controller-record.md#bounds), the tool areas | 16 | `maxControllerBundles` in `internal/workspace/contextfs/controller_records.go` | a sealed area: each binding that names it; an unsealed one: none recorded | a successful controller stage or `bootwright context delete` retires a sealed area no binding names; nothing retires an unsealed one before a stage of its exact closure seals it |
| Identities one context's keyring ever issues | 32768 | `maxReservations` in `internal/secrets/localkeyring/format.go` | the context's keyring | only `bootwright context delete`; rekeying frees none |
| Lifecycle operations one context retains | 1024 | `MaxOperations` in `internal/reconciliation/operationstore/records.go` | the context | only `bootwright context delete`; a destroy takes back what they own and frees none |
| Apply invocations, continuation ceiling, ledger bytes | 256, 4096 and 2 MiB | `MaxApplyInvocations`, `MaxInvocationReceipts` and `MaxInvocationHistoryBytes` in `internal/reconciliation/operationstore/invocations.go` | the context | only `bootwright context delete`; a destroy frees no invocation |
| Entries in one context's lifecycle operation area, and in its SSH-trust area | 12288 | `MaxEntries` in `internal/reconciliation/operationstore/records.go` | the context | only `bootwright context delete` |
| Bytes in one context's lifecycle operation area, and in its SSH-trust area | 160 MiB | `MaxBytes` in `internal/reconciliation/operationstore/records.go` | the context | only `bootwright context delete` |
| Bytes in one lifecycle attempt log | 128 KiB | `AttemptLogBytes` in `internal/reconciliation/operationstore/logs.go` | - | - |
| Operation log directories the [log area](#log-root) keeps | fewer than 64 | `MaxOperationLogs` in `internal/reconciliation/operationstore/logs.go` | the context | each registration removes the oldest past the bound |
| Bytes one context's operation log area holds before an attempt's retained output is cut short | 256 MiB | `MaxContextLogBytes` in `internal/reconciliation/operationstore/logs.go` | - | - |
| One lifecycle adapter invocation whose request states no deadline | 2 hours | `invocationTimeout` in `internal/reconciliation/ansiblerunner/process_linux_amd64.go` | - | - |
| The longest deadline an add-on, networking or Ceph request derives, refusing more; a mirror fill caps at it; the runner clamps none | 6 hours | `MaxDeadline` in `internal/reconciliation/lifecycle/invocation.go` | - | - |
| One controller Ansible run: the base of a controller-stage tool publication | 10 minutes | `runTimeout` in `internal/controller/ansiblelocal/runner_linux_amd64.go` | - | - |
| The longest deadline a controller-stage client installation may run under | 2 hours | `clientStageCeiling` in `internal/controller/ansiblelocal/runner_linux_amd64.go` | - | - |
| Bytes one client source declares | 1 GiB | `maxToolSourceBytes` in `internal/controller/bundlelocal/tools.go` | - | - |
| Bytes in one installer media image | 32 GiB | `MaxMediaBytes` in `internal/managedos/media.go` | - | - |
| Installer media images one host holds | 64 | `MaxMediaEntries` in `internal/managedos/media.go` | the host's media store | `bootwright catalog media delete` once no operation freezes the image |
| Bytes in an installer media name | 250 | `MaxMediaName` in `internal/managedos/media.go` | - | - |
| Installer media stages at once, live, retained or abandoned | 16 | `maxStagedMedia` in `internal/workspace/contextfs/media_linux_amd64.go` | the `catalog media add` that holds its lock | its own end; the next `catalog media add` or `catalog media delete` removes an abandoned stage, and `catalog media delete` a retained one |
| [Setup outputs](#log-root) the log root keeps | 8 | `maxSetupRuns` in `internal/workspace/contextfs/setup_runs_linux_amd64.go` | the host | each setup run removes the oldest before it writes |
| [Bounded runs](cli/output.md#bounded-run-output) one context's runs area keeps | 16 | `maxBoundedRuns` in `internal/workspace/contextfs/runs_linux_amd64.go` | the context | each bounded run removes the oldest before it writes |
| Desired selection receipts per context | 4096 | `MaxSelectionReceipts` in `internal/workspace/contexts/selection_history.go` | the context | only `bootwright context delete`, which starts a new history |
| Bytes per desired selection receipt | 1 KiB | `maxSelectionReceipt` in `internal/workspace/contextfs/selection_history_linux_amd64.go` | - | - |
| Root lock wait of a mutator | 1 minute | `rootLockWait` in `internal/workspace/contextfs/files_linux_amd64.go` | - | - |

`TestDocumentedBoundsMatchCode` compares each value with its code, and each
deadline with the one its runner passes to `context.WithTimeout`: the lifecycle
runner passes a request's own deadline unclamped, or the default for a request
that states none. The controller runner passes the base alone for a run
without target clients, and otherwise the base plus each client source's
[acquisition deadline](controller.md#the-controller-stage)
clamped to the client-installation ceiling; a closure past that ceiling is
refused before Ansible starts, so the clamp never shortens a run it admits.

## Record schemas

A context's name is its durable identity, so nothing is allocated for it:
reserve the name durably before creating its directory. Revision IDs use `rev-`
plus 128 secure random bits and at
most 16 exclusive collision attempts. File blobs use four-digit manifest indices, never authored
path segments. Records use bounded closed canonical JSON, UTF-8, compact typed
field order, sorted collections and one final LF. Private JSON uses Go's
`encoding/json` escaping. Readers reject noncanonical or contradictory records.
Manifest integrity failures never fall back to external input.

Each table below lists a record's members in canonical order
(`TestEveryContextRecordMemberHasASchemaRow` reads them against the Go types).
A required member is always written; an optional one is omitted when it has no
value. Collections are present arrays, including empty ones. Contexts sort by
name and manifest entries by relative path. Empty input is encoded with empty
revision and Environment-directory strings; no input is invented. Reservation,
manifest and keyring formats are versioned independently. Mutation evidence
follows the Reconciliation-owned closed record contract, and the operation
records follow the [operation record schemas](state-reconciliation.md#operation-records).

### Context records

#### Registry

`registry.json`, version `contexts.RegistryVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `contexts.RegistryVersion`; any other value is another build's store, refused unread. |
| `contexts` | required | The Context records, sorted by name, an empty array for none. |
| `controller` | optional | The Controller [descriptor](contexts/controller-record.md#descriptor), present once a first binding has published it. |

#### Context record

One entry of `contexts`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `name` | required | The context's identity. |
| `environmentDirectory` | required | The Environment directory of the selected revision; empty with no input. |
| `revision` | required | The selected revision, `rev-` and 32 hexadecimal digits; empty with no input. |
| `mode` | required | `initializing`, `ready` or `deleting`. |
| `secretStoreType` | required | The configured secret-store type. |
| `directoryDevice` | required | The device of the [recorded directory identity](#recorded-directory-identity). |
| `directoryInode` | required | The inode of the recorded directory identity; zero, with a zero device, only while an initializing context's directory is unattributed. |
| `selectionSequence` | optional | The sequence of the latest [selection receipt](#selection-receipt); omitted until the first selection. |
| `selectionDigest` | optional | The SHA-256 of that receipt's bytes, written exactly when `selectionSequence` is. Required once `revision` is non-empty: an entry with a revision and no pointer decodes but refuses each command that names it ([selection history](#desired-revision-selection-history)). |

#### Reservation

`state/reservation.json`, version `contextfs.ReservationVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `contextfs.ReservationVersion`. |
| `name` | required | The reserved context name. |

#### Input manifest

`manifest.json` of one revision, version `contextfs.ManifestVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `contextfs.ManifestVersion`. |
| `context` | required | The owning context's name. |
| `revision` | required | The revision this manifest freezes. |
| `inputDirectory` | required | The input directory the revision was read from, provenance only. |
| `environmentDirectory` | required | The Environment directory, beneath `inputDirectory` and equal to the registry's. |
| `files` | required | The Manifest files, sorted by relative path, an empty array for none. |

#### Manifest file

One entry of `files`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `path` | required | The path relative to `inputDirectory`. |
| `category` | required | `yaml` or `marker`. |
| `size` | required | The frozen size in bytes. |
| `sha256` | required | The SHA-256 of the frozen bytes, 64 lowercase hexadecimal digits. |

#### User selection

The user's `~/.bootwright/context`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `contexts.SelectionVersion`. |
| `name` | required | The selected context's name. |

#### Selection receipt

`desired-state/selection-history/selection-NNNN.json`, version
`contextfs.SelectionReceiptVersion`.

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `contextfs.SelectionReceiptVersion`. |
| `incarnation` | required | The [recorded directory identity](#recorded-directory-identity) of the context directory: device, inode and birth time or inode generation. The member keeps its spelling. |
| `sequence` | required | The receipt's position, equal to its file number; the first is 1. |
| `previous` | required | The revision the selection replaced; empty on the first receipt. |
| `revision` | required | The revision the selection chose. |
| `previousDigest` | required | The SHA-256 of the previous receipt's bytes; empty on the first receipt. |
| `recorded` | required | The UTC recording time in RFC 3339 with nanoseconds. |
| `summary.compared` | required | Whether the admitted catalog was compared with the prior selected one; false on the first receipt, and false when the field delta between them stopped at its limit. |
| `summary.networkDescriptionsReplaced` | required | The count of replaced `Network.spec.description` values; zero when not compared. |

#### Media record

`media/<filename.iso>.json`, version `managedos.MediaRecordVersion`, written by
the [media store](managed-os.md#media-store).

| Member | Presence | Meaning |
| --- | --- | --- |
| `version` | required | `managedos.MediaRecordVersion`. |
| `name` | required | The image's file name. |
| `size` | required | The image's size in bytes. |
| `sha256` | required | The SHA-256 of the image's bytes. |
| `source` | required | The credential-free origin: a `file://` URL, or a URL's scheme, host and path. |
| `added` | required | The time of publication. |
| `release.family` | optional | The `family` of the image's release, written with the other two members when the image names one; empty for a release read from `/.discinfo`. |
| `release.version` | optional | The `version` of that release. |
| `release.arch` | optional | The `arch` of that release. |

## Operation-area admission

The area always keeps the room of the removal of everything the context owns
or plans to own and of one removal that replaces it. That set is what the
ownership fold of the index's apply lineage holds, every block each plan of
it froze included, whether or not it ran, and `RoomOf` in
`internal/reconciliation/operationstore` sizes its room. A claim or registration refuses
`operations.retention-full` at the retained-operation bound once the context
could not retain the operation directories the new operation needs, or once
the operation area could not hold what it needs. A fresh apply needs room
for its own directory and for those of the removals that take back what the
context would own: a staged destroy at each
[floor](state-reconciliation.md#staged-destroy), the removal that widens
them, and one removal that replaces it (`RemovalDirectories`). A removal
needs room for its own. So a fresh apply refuses six directories short of
the bound the table states, while that chain of removals of the last apply
admitted still registers and completes at that bound
(`TestAdmissionKeepsADirectoryForTheRemoval`,
`TestTheRemovalOfTheLastAdmittedApplyRegistersAtTheDirectoryBound`,
`TestAChainOfStagedDestroysAndAFailedWideningRegisterAtTheDirectoryBound`).
The entry and byte room below holds two removals only, since a staged
destroy and its widening take back disjoint parts of one removal. A first
pass is what an
[operation directory](state-reconciliation.md#operation-records) holds once
each block of its frozen plan ran one attempt: four entries of its own, its
directory, `blocks/`, `plan.json` and `operation.json`, and three for each
block, its record directory, block record and attempt record. Its logs lie
under the [log root](#log-root), which no admission counts. A fresh apply
needs its own first pass, the first passes of the removal of its whole
lineage and of one removal that replaces it, and must still keep 1024 entries free. A removal needs its own first
pass and one entry more. A write needs only the entries it creates and the
bytes it adds free, so an attempt at a bound completes, and no settle or
receipt write is refused, since its attempt was admitted with it. Operations
that ran their blocks therefore reach the bound while fewer directories are
retained, and the next fresh apply refuses at its claim,
before it raises evidence or binds anything, never at one of its block writes,
while the removal of the last apply admitted and its replacement still
register and complete
(`TestTheOperationAreaAdmitsEveryRetainedOperation`,
`TestTheRemovalOfTheLastAdmittedApplyRegistersAtTheLine`,
`TestAnApplyOfMaxBlocksIsAdmittedOnlyWithItsRemovalRoom`,
`TestApplyRetriesLeaveTheRoomOfARemovalAndOneThatReplacesIt`). A staged
destroy and a widening of it are such removals: a chain of staged destroys
and a failed widening fit beside an apply admitted at the entry line and at
the directory line. The free entries
hold the index and the later attempts and resolutions of the current apply and
of its removals, the only operations that write again. The first passes of the
removal and of its replacement at 32 KiB a block, each Machine block counted
twice since a removal may freeze one [stop step](state-reconciliation.md#stop-steps)
per Machine block beside it
(`TestTheRemovalOfTheLargestApplyFreezesItsGatesWithinItsRoom`), one entry more for each,
their registrations' bytes, and a resolution per apply block unknown, running or in flight are the room,
which only those removals write
(`TestARemovalResolvesWhatTheApplyLeftUnknownWithinTheReserve`). Before an
attempt, retry or resolution of the apply writes, it counts three
entries, what an attempt creates at most, and the bytes of its record,
started and done, for itself and for every other one
the same invocation runs beside it. One whose writes would cut into the
room refuses `operations.area-reserved` before its effect, naming
`bootwright destroy --context <name>`, which is then that apply's only way on,
and its result names no continuation beside it; the removal then
registers and completes (`TestApplyRetriesNeverTakeTheRemovalReserve`). An
attempt, retry or resolution of the removal, or the removal's observation of
the apply it takes back, counts the same three entries and bytes for itself and
for every one in flight, and one entry more, and keeps its
registration and first pass until registered; that room is read from the
apply the index names, so a resolution under an earlier apply of the lineage
keeps the room of the whole lineage's removal
(`TestAResolutionUnderAPredecessorKeepsTheLineageRemovalRoom`). One that would pass the
bound refuses before its effect and leaves its block as it was, naming the
deletion the guard admits (`TestAdmitAttemptKeepsTheRemovalReserve`).
A known limit: a removal's attempts keep no room for the removal that would
replace it, so a removal that retries often enough near the bound can use
that room, and its replacement then refuses at its registration.

The area's bytes are admitted the same way, as its byte bound counts them. A
fresh apply needs the frozen plan and the first pass of its removal and of
one removal that replaces it free, and beside them a fresh apply needs 24 MiB of them free, which hold
both removals' operation records and the index and the later records of the
apply and its removals, and a removal needs the bytes its
registration writes: its plan, its operation record and the index. An
attempt's log and retained adapter output lie under the
[log root](#log-root), so however much an adapter prints, only records use
those bytes, and the removal of the last apply admitted registers and
completes within the bound
(`TestTheRemovalOfTheLastAdmittedApplyRegistersAtTheByteBound`,
`TestTheOperationAreaKeepsTheReservedBytesForTheLastRemoval`). Those bytes
belong to the room above, so the apply's later records never use
them. A record write that would take the area past its entries or its 160 MiB
refuses `context.state`, naming the lifecycle operation or SSH trust storage
it would overfill. The operation area, which only its transaction writes, and
the SSH-trust area, which only its trust mutation writes, measure their
subtree at their first write and then count their own writes; a write that
fails may still have landed, so the next one measures again
(`TestTheOperationAreaMeasuresItsSubtreeOncePerTransaction`,
`TestAFailedOperationWriteMeasuresAgain`).

The plan's block limit is derived from those bounds, not chosen: it is the
largest count of blocks for which an apply whose every block is a Machine
block, the worst case since each may add a
[stop step](state-reconciliation.md#stop-steps) to its removal, fits an
empty area with its own first pass, the first passes of its removal and of
one removal that replaces it, each registration at its largest plan,
operation record and index, 32 KiB a block, and the 1024 entries and 24 MiB
kept beside them: 15 entries and 160 KiB a block over 1036 entries and
57.75 MiB, so 12288 entries admit 750 blocks and 160 MiB admit 654, the
limit. A block's impacts are bounded by the same count, since a stop step
states one impact for each Machine it stops. The area's bounds and the
plan's byte bounds were sized so that this limit plans 64 managed physical
Ceph hosts in one context, beside the other objects of the environment-ha
template, and one 11-host cluster more
([Plan and prerequisites](ceph.md#plan-and-prerequisites);
`TestTheBlockLimitIsTheLargestPlanTheAreaAdmits`,
`TestTheRemovalOfTheLargestAdmittedPlanFitsTheReserve`). The apply's own
admission still counts only its removal room; the derivation counts its own
first pass too, so the largest apply admitted also fits. A removal's stop
steps count apart from the block limit, each bounded by the Machine blocks
it stops, so the removal of every admitted apply plans: that template grown
to 110 hosts, the largest that plans, applies 652 blocks, and its removal
plans 664, 12 of them stop steps, encodes in 9024558 bytes of the plan's
10 MiB and fits the entries and bytes its apply kept for two removals
(`TestTheLargestAdmittedTemplatePlansAndFitsItsRemovalInLinearReads`).
The area reserves that room from the bare inverse of the lineage, but an
apply, an additive apply, a restoring apply and a preparation's addition each
plan the removal their whole lineage would freeze, as a destroy preview does,
and refuse `records.plan-too-large` before registration when its encoding
reaches the plan's byte bound, so no apply is admitted whose removal could not
register; a removal that cannot be planned is left to the destroy's own refusal
(`TestAnApplyWhoseRealRemovalOutgrowsThePlanLimitIsRefused`,
`TestAnAdditiveApplyWhoseMergedRemovalOutgrowsThePlanLimitIsRefused`,
`TestARestoringApplyWhoseMergedRemovalOutgrowsThePlanLimitIsRefused`). One
command plans that removal once for each distinct lineage plan it decides
(`TestOneCommandPlansTheRemovalOfEachDistinctAdmittedPlanOnce`).

No command prunes the operations a context retains, so a refusal at the
retained-operation bound names the exits that exist, from what a `destroy`
would still free and from the
[guard's](state-reconciliation.md#context-mutation-evidence) own reading of the
evidence. A fresh apply refused beside evidence the guard does not read as
pristine names `bootwright destroy --context <name>` and then the apply again:
that destroy removes or releases what the evidence protects, which a deletion
would have to abandon. A fresh apply under pristine or resting evidence
[reclaims](state-reconciliation.md#context-mutation-evidence) every claim
that holds nothing before it claims, under the same lock
(`TestAFreshApplyReclaimsBeforeItClaims`), so one refused beside pristine
evidence names
`bootwright context delete --name <name> --purge` and then
`bootwright context init --name <name>` from the context's original
configuration and input. An apply's own attempts keep the room of its
removals, so a removal refuses at its registration only over an area
something else filled, once removals beyond that room have used it (a
second replacement, or a staged destroy after the widening), or once a
removal's own retries have used its replacement's room
(`TestARemovalTheAreaCannotHoldRefusesAtItsRegistration`); it has no destroy
left to name, so it names the deletion the guard admits, with
`--allow-orphans`, which abandons what the context may still own. Over
evidence the guard cannot read, either refusal names that deletion, which
cannot list what the context may still own. Each refusal that names the
`--allow-orphans` deletion then names `bootwright context init` of another
name (`TestTheRetainedOperationRefusalsMatchTheirGolden`,
`TestEachRetainedOperationExitLeadsOutOfTheBound`).

## Missing registry and root admission

Missing registry in a nonempty root is
corruption, except that explicit init may finish publication when the root's
only entry is one private `pending-<32 lowercase hexadecimal digits>.json` file
whose bytes are exactly the canonical empty registry. Recovery holds
the exclusive root lock, revalidates the file and sole-entry layout, publishes
with a no-replace rename, verifies the result, and syncs the root before
proceeding. Inspection never performs this recovery; it directs the user to
repeat init with the original options. Every other missing-registry
shape is left unchanged and refuses as state this build did not publish, with
the other-build guidance [above](#storage-locking-and-publication): another
Bootwright build may manage live environments from that root, so this build
runs on another controller host or that build's environments are retired
before its root is archived, and the root is never moved aside while that
build's services run; a store this build created has the same exit, because
Bootwright supports no [restore](#format-and-restore-boundary) of its store.

The root admits only the store's own published objects: `registry.json`, the
`contexts` container, the `media` container once a `catalog media add` has created
it, the private `controller` container, which admits only the `install` directory once
setup creates it, whose content the root admission never reads, and the
`record` subtree once the registry declares it, and verified private, bounded
`pending-<32 lowercase hexadecimal digits>.json` files left by an interrupted registry replacement; reads ignore them, nothing
adopts them, and the next command that opens a registry transaction removes
them. Any other entry refuses with the same other-build and whole-store
guidance, whether or not the registry holds contexts. Bounds never authorize evidence
deletion to make room.

## Desired revision selection history

A changed input selection commits in the
[order of an input update](#snapshots-and-init): its receipt is durable before
the single registry replacement that publishes the revision and the receipt
reference. Init with desired input records its first selection. Init without input, user context selection, unchanged input,
checks and refusals publish no selection receipt. A failure writing the separate
user selection after initialization leaves the committed desired selection.

A context registry entry with a selected revision requires its latest selection
sequence and receipt digest. An entry that selected its input before selection
history refuses each command that names it, naming it and two exits: finish
or remove it with the build that selected its input, or `context delete --name
<name> --purge --allow-orphans`; the registry, every other context and
that deletion stay available (`TestSelectedRevisionRequiresASelectionReceiptPointer`,
`TestEveryCommandNamingAContextSelectedBeforeHistoryRefusesButDeletion`).
The context keeps its receipts in `desired-state/selection-history/`.

A receipt records the context's recorded directory identity, in its
`incarnation` member, sequence, previous and new
revision identities, previous receipt digest and UTC recording time. Sequence
orders receipts. The first receipt records a selection from an empty context.
A comparison of the admitted authored catalog with the prior
selected catalog records only the number of replacements of an existing
`Network.spec.description`. An unavailable comparison has no count. Receipt
digests cover the receipt metadata. Receipts carry no input bytes, field values,
object names, source paths or credential-derived hashes.

The writer verifies the prior head and checks capacity before freezing new
input, and confirms the registry expectation under the locks of the
order above. Retry
re-establishes registry durability before replacing an unpublished receipt.
A missing or damaged committed receipt refuses history and a changed selection
that would extend that head. Continuation and removal rely on the existing
operation and ownership evidence.

The selection history has an independent per-context bound. At the limit a
changed selection refuses before freezing input. Unchanged imports and
lifecycle recovery remain available. Revision collection leaves receipts
intact. Context purge removes them with the owning context. Recreating a name
starts a new history. The limit's refusal names the deletion.

Code: [selection history store](../internal/workspace/contextfs/selection_history_linux_amd64.go).
Held by: `TestSelectionHistorySurvivesRevisionCollection`,
`TestSelectionHistoryFollowsOnlyRegistryPublication`.

The receipt bounds are rows of the [bounds table](#traversal-and-bounds).

## Media acquisition

`catalog media add` takes the exclusive root lock twice and holds no root lock
between, because an image may take hours to arrive and every other store
command on the host would refuse for that long. The first hold admits the
request as the [media store](managed-os.md#media-store) requires and claims the
image's stage: the private file `media/staging-<32 lowercase hexadecimal digits>`,
named by the first 128 bits of the SHA-256 of the image name. The stage shares
the media directory's filesystem, so publication is one rename, and it is
created exclusively, so a second claim of the same name refuses while it
lives. Its owner holds an exclusive advisory lock on the stage from the claim
until it publishes or removes it, and copies or downloads the image into it,
computing the digest as it writes, with no root lock held. The second hold
re-proves the admission against the store as it then stands and proves the
stage unchanged since its bytes were measured: its status (inode, size, link
count, modification and change times) is the one its owner took when it
finished filling the stage or re-reading an adopted one, and the record states
the size and digest measured then. The proof compares that status and does not
read the bytes again. A stage or record that fails it refuses, publishing
nothing, before a replacement removes the image it supersedes. The hold then
renames the stage to the image name without replacing anything, proves the
renamed file is still that stage with that status, apart from the change time
the rename itself sets, and only then publishes the record.

Without `--yes`, a `catalog media add` and a `catalog media delete` first take a shared hold
that admits the request as the media store requires. A `catalog media add` that
replaces an image and a `catalog media delete` then ask for confirmation with no root
lock held, and the exclusive hold that claims the stage or deletes refuses,
changing nothing, when the name's occupancy, its published size and digest, its
freeze or, for a deletion, its retained stage changed meanwhile, whether or not
a prompt ran. With `--yes` the command takes the exclusive hold alone.

A deletion removes whatever occupies the image's name and its record's name
without following it: a file, link or other non-directory is unlinked and an
empty directory is removed. A directory that still holds entries is refused
with `media.store`, naming the entry relative to the state root and the remedy
of removing it and repeating the deletion, and nothing inside it is removed
(`TestAFailedNonRegularMediaEntryIsRemovedByMediaDelete`).

A command that cannot take the lock for the second hold refuses with
`context.busy` and publishes nothing. When the request pinned the digest with
`--sha256`, it first retains its stage: still holding the stage's lock and no
root lock, it writes exclusively beside the stage the canonical media record it
would have published, as
`media/staging-<32 lowercase hexadecimal digits>.json`, and its refusal,
`media.store-busy`, says that repeating the command publishes the image without acquiring it again. It
retains a stage it filled only when the stage passes the second hold's proof
that it is unchanged since its bytes were measured. A filled stage that fails
that proof, and an unpinned stage, are removed, and the refusal is the lock's
alone.

A stage and the record beside it are a retained pair while no process holds
the stage's lock, the record decodes as a canonical media record within its
bound, the stage is the one named by the record's image, and the opened stage
is a private regular file of exactly the size the record states. The next
`catalog media add` of that image whose `--sha256` equals the recorded digest adopts
the pair: its first hold takes the stage's lock, the add re-reads the stage in
full with no root lock held, and its second hold publishes it as a filled stage
with the retained source and its own publication time, then removes the
retained record. An adopted stage whose bytes no longer match the record is
removed and the add refuses; any other failure leaves it retained. An add of
that image with another digest or none removes the pair before it claims, and
`catalog media delete` of that image removes it; either refuses while another add holds
the stage's lock, and a frozen image's pair stays until its freeze ends.

A failed, refused or cancelled acquisition removes its own stage while it still
holds the stage's lock. A stage write or sync the filesystem refuses reads as
the media store's failure, never as the source's: a capacity answer names only
the kernel's answer and the remedy of freeing space or raising the quota on
the filesystem that holds `/var/lib/bootwright/media`, while a source that
fails mid-stream is still reported as the source's. A stage whose lock no process holds and that is not
retained, such as one a killed `catalog media add` left, is abandoned: it is never
listed or adopted, and the next `catalog media add` or `catalog media delete` removes it, after
the record beside it if any, under the exclusive root lock before it claims
anything, as it removes a retained record whose stage is gone and the record
temporary files named `pending-<32 lowercase hexadecimal digits>` that only an
exclusive holder writes. At most 16 stages exist at once, live, retained or
abandoned; a claim beyond them refuses until another `catalog media add` finishes or
`catalog media delete` removes a retained stage.

## Artifact catalog storage

The host-wide [artifact catalog](infrastructure-services.md#artifact-catalog)
holds private immutable entry directories beneath `artifacts/` in the state
root. Read operations inspect records under a shared root lock. A
mutation reserves a private stage under the exclusive root lock and holds its
own lock while copying a local file outside the root lock. It re-proves the
stage and publishes it by rename under the exclusive root lock. It synchronizes the entry and its parent
before reporting success. Deletion rechecks the confirmed record and its
reservations under the exclusive lock and withdraws the entry by rename
before cleaning the withdrawn directory.

## On-demand directories

The store's directory ensure, an operation, run or trust area's directory
ensure and the account's `~/.bootwright` creator let a writer proceed into a
directory only after its entry is durable in its parent: each syncs the parent
whether it created the directory, found it, or lost the creation to another
writer, so a directory a killed creator left unsynced is made durable by the
next writer that uses it. Reads never sync
(`TestEveryDirectoryEnsureSyncsTheParentBeforeReturningTheChild`,
`TestASelectionWriteSyncsTheHomeOnEveryPathToItsDirectory`).

Not yet met: the artifact, media, controller bundle and secret areas and the
state root's own creation sync the parent only of a directory they create, not
of one they find; tracked as [B2047](milestones/backlog.md#b2047).

## Recorded directory identity

A directory the registry, its Controller descriptor or the controller record's
tool areas attribute is identified by its inode, proved at each check: the
directory opened at its expected path, without following a link or crossing a
mount, is the recorded one only when it has the recorded inode and the device
of the directory that holds it, the parent's device being the one held when
the parent was opened and the child's the one read from its own held
descriptor.
Every other rule of [storage](#storage-locking-and-publication), its type,
owner, mode and link count, still applies,
and a directory with another inode refuses as replaced
(`TestADirectoryWithAnotherInodeStillRefusesAsReplaced`,
`TestARecordedDirectoryIsItsInodeOnItsParentsFilesystem`). The recorded
`directoryDevice` is written once, from the device the directory reports when
its identity is first recorded, and is informational: it is never compared
with the device a directory reports later, because btrfs gives each mounted
subvolume an anonymous device number at mount time, which a reboot changes
while every inode stays, so a store on btrfs would otherwise refuse as
replaced after each reboot. The field stays in each record, whose format
version does not move, and a context's recorded directory identity keeps naming the recorded
value, so a reboot changes neither
(`TestAStoreWhoseRecordedDevicesARebootRenumberedOpens`,
`TestEveryRecordedDirectorySiteOpensAfterARenumbering`). A device comparison
within one command, between two statuses of a held descriptor or between a
child and the directory holding it, stays: a mounted filesystem keeps its
device number while it is mounted.

A context's **recorded directory identity** is the recorded device and inode of its directory
with that directory's birth time, or its inode generation where the filesystem
reports no birth time, since a filesystem reuses a freed inode. It tells a
context directory from the one a recreated context of the same name replaced,
which execution and build receipts record, and it enters no ownership marker.

Not yet met: a block-level snapshot or rollback of the store that keeps every
inode, such as a btrfs snapshot renamed onto the path, an LVM snapshot or a
snapper rollback, opens as the store and its state, and a freed inode that a
recreated directory reuses on ext4 or xfs passes the registry's identity
check; tracked as [B1346](milestones/backlog.md#b1346) and
[B1341](milestones/backlog.md#b1341).

## Roots beside the store

Two roots beside the store hold what is no evidence of it: what a context
realizes on a host as a workload host, and troubleshooting output.

### Hosted root

What a context realizes on a host as a workload host, controller or SSH
placement host alike, lives in `/var/lib/bootwright-hosted/<context>/`:
`services/<kind>/<service>/` content roots, and `machines/<machine>/` `bmc/`,
`install/` and `erase/<op>/`, and `clusters/<cluster>/` work areas. The root
and every directory down to the one a capability owns is a root-owned `0700`
directory, never a link: automation proves each existing one by no-follow
descent before any effect, refuses one that is not without repair, and creates
a missing one `0700` beneath its proved parent, top-down. A destroy removes
each emptied directory up to the context's, never recursively and never the
root, which [the uninstall flow](controller.md#the-uninstall-flow) owns: on a
host that holds no context, `uninstall` removes it whole,
physical-erase receipts included, and an SSH placement host keeps its own.

### Log root

Troubleshooting output lives under the log root, `/var/log/bootwright`, never
in the store: operation logs, retained adapter output, bounded-run output and
setup output. Nothing there is evidence, ownership or a continuation cursor,
and losing it changes no outcome. No lifecycle decision reads it; `bootwright
logs` and `status` read it as the
[log root contract](contexts/log-root.md#writers-readers-and-bounds) states.
Its layout, modes, writers, bounds, retention and lifetime are that contract.

## Durable records

Every durable record Bootwright keeps is one of the kinds below. Each names who
owns its entries, the bound that counts them, what retires them, the exit its
bound's refusal names and the exit when it is damaged; the
[bounds table](#traversal-and-bounds) holds each bound's value and constant,
and no remedy names a backup ([restore boundary](#format-and-restore-boundary)).
Records Bootwright keeps on a managed host are the
[host-side records](managed-os.md#host-side-records)
(`TestTheRecordCatalogNamesEveryDurableRecordKind`).

| Record | Owner | Bound | Retired by | Exit at its bound | Exit when damaged |
| --- | --- | --- | --- | --- | --- |
| Registry, `registry.json` | the state root | 8 MiB; 4096 context names | a context's deletion drops its record | `bootwright context delete` of a context no longer needed | none: no supported command recovers it |
| Context record and directory identity | the context | 4096 contexts | `bootwright context delete --purge` | as the registry | a gone directory: `context delete --purge --allow-orphans`; a replaced directory or damaged reservation: none, and the refusal says so; each refuses only the context's own commands |
| Context configuration, `context.yaml` | the context | 64 KiB | written once by `context init`; the context's deletion removes it | - | as the context record |
| Mutation evidence, `state/mutation.json` | the context | 64 KiB | each lifecycle publication replaces it; the context's deletion removes it | - | the [unsafe-evidence](#permanent-deletion) exit, then `context delete --purge --allow-orphans` |
| Desired revisions | the context | 4096 revisions, 4 MiB a manifest | an input update collects every revision no operation needs | `bootwright destroy`, then the update again, or `context delete --purge` | a missing entry: `context delete --purge` |
| Desired selection receipts | the context | 4096 receipts, 1 KiB each | only the context's deletion | `context delete`, which starts a new history | the refusal's exits ([selection history](#desired-revision-selection-history)) |
| Operation records: index, operation, plan, block, attempt, resolution and sign-on suspension records | the context | 1024 operations, 12288 entries and 160 MiB in its operation area | only the context's deletion; a destroy takes back what they own and frees none | `operations.retention-full` and `operations.area-reserved` name `destroy`, then the context's deletion | the `abandon-context` stops: `context delete --purge`, adding `--allow-orphans` unless the evidence is pristine |
| Apply invocation ledger | the context | 256 invocations, 4096 continuations, 2 MiB | only the context's deletion | as the operation records | as the operation records |
| Host trust, `state/trust/hosts.json` | the context | 1 MiB | `machine trust` or a confirmed first use replaces an endpoint's key; the context's deletion removes it | - | the refusal names it; no command repairs it, and the context's deletion removes it |
| Session policy, `state/trust/session-policy.yaml` | the context | 1 MiB | each policy change replaces it; the context's deletion removes it | - | as the host trust |
| Controller descriptor | the context's host binding | one per context | the context's deletion | - | as the context record |
| [Controller record](contexts/controller-record.md): host, bindings, tool sources and host reservations | the host; each binding and reservation its context | 4 MiB; 4096 bindings and tool sources; 256 reservations | a binding and its reservations: the completed removal that releases them or the context's deletion; a tool source: nothing but a fresh store | `controller.conflict`, naming the [record's exits](contexts/controller-record.md#bounds) | another version: the fresh-install exit there |
| [Setup subtree](contexts/controller-record.md#the-setup-subtree), `controller/install/` and its `prerequisites.SetupStateFormat` record | the host | 8 MiB a record | each `install` replaces the record; nothing else retires it | - | the refusal names it; Bootwright restores none |
| [Tool areas](contexts/controller-record.md#tool-areas) | a sealed area: the bindings that name it; an unsealed one: none recorded | 16 areas, 8 GiB each | a successful controller stage or a context's deletion retires a sealed area no binding names; nothing retires an unsealed one before a stage of its exact closure seals it | `controller.conflict`: `context delete` of a context no longer needed, or another controller host | a refused area: the [record's exits](contexts/controller-record.md#tool-areas) |
| [Keyring](secrets.md#local-keyring), `secrets/store.json` and its parts | the context | 32768 identities ever issued | only the context's deletion; rekeying frees none | `secret.store.limit`: `destroy`, `context delete --purge`, then `context init` | `secret.store.corrupt` or a lost binding: `context delete --purge --allow-orphans`, then `context init` |
| [Installer media](#media-acquisition) records and images | the host's media store | 64 images, 32 GiB each; 16 stages | `bootwright catalog media delete` once no operation freezes the image | `catalog media delete` of an image no longer needed | the refusal names the entry; Bootwright restores none |
| [Artifact catalog](#artifact-catalog-storage) records | the host's artifact catalog | its own bounds | `bootwright catalog artifact delete` or `purge` | - | the refusal names the entry; Bootwright restores none |
| [Log root](#log-root): operation logs, setup outputs and bounded runs | the context, or the host for setup outputs | fewer than 64 log directories, 8 setup outputs, 16 runs a context | each registration or run removes the oldest past its bound | none: retention runs before each write | the refusal names the entry and its removal |

A record that a bound counts names its owner in that row, and a row whose
entries nothing retires says so: the tool sources, a keyring's identities, a
context's operations and its invocation ledger are freed only by the deletion
of the context or the store that holds them.

## Format and restore boundary

Under the [pre-1.0 format policy](project.md#design-priorities-and-non-goals),
no stored format is converted. A registry, [secret store](secrets.md#local-keyring),
[controller record](contexts/controller-record.md) or frozen request written in
any other format is refused, not upgraded, and unsupported past and future
formats refuse before effects. A format change states the refusal its
predecessor now meets.

Before 1.0 Bootwright supports no restore of its store, of a context's
records, of a keyring or of a catalog entry, and does not detect one. Inode
bindings deliberately reject ordinary directory-copy restoration, and
read-only commands never rebind them, but a store rolled back in place to an
older copy of itself, such as a snapshot restored within one boot, is read as
current: its contexts' records then claim what an older state held. There is
no backup, copy-restore or rollback command, and no remedy names a backup or a
restore as an exit (`TestNoOperatorStringOffersABackupRestore`,
`TestEveryCatalogedRemedyNamesASupportedExit`): damage a context's deletion
can run over is left with that deletion, which abandons what the context owns
when its records cannot list it, and damage it cannot run over has no
supported exit and says so. A restore command, if a milestone asks for one,
must validate one coherent complete store and its lineage, preserve live
context names, explicitly rebind verified filesystem objects, establish a
fresh encryption key before any new seal, and observe every block finished
after the copy was taken before it is trusted. Rollback detection is
[B1346](milestones/backlog.md#b1346) and the restore command
[B103](milestones/backlog.md#b103).

Not yet met: a keyring rolled back to older seal counters keeps sealing under
its old key with its usage counted from the older value, so its usage cap can
be passed unnoticed; the counters bound usage, not nonce uniqueness; tracked as
[B103](milestones/backlog.md#b103).

## Permanent deletion

The [Reconciliation guard](state-reconciliation.md#context-mutation-evidence)
owns positive disposal proof and the orphan acknowledgement's waiver of it;
this section owns every deletion case. Under the root lock and context lease, refuse
live resources, incomplete operations, retained ownership, unknown/corrupt
evidence, or any required recovery material. A default refusal over evidence
that still attributes objects to the context names
`bootwright status --context <name>` and `bootwright diff --context <name>` as
their inventory, `destroy` as the way to remove them before deletion, and the
acknowledged deletion. Where the current operation is interrupted, failed or
unknown, a completed operation's finalization is owed, a completed staged
destroy still marks host reservations releasing, or an apply had not
registered, each at read time, the refusal of an update or a default deletion
names that cause and the command that resolves it (the `status` step or
`destroy`, the operation's own verb, `status`, which tells whether the staged
destroy's finalization is owed, or the `destroy` that releases the
registration's reservations, and the orphan deletion where that destroy refuses
operation records no index names) before its exit. `diff` lists what the owning apply realized,
including what the selected input no longer declares; the deletion plan and
the orphan confirmation name those two commands as the listing of the
abandoned objects, with the keys they free and the native-side material the
objects retain on their hosts.

Each mode of the deletion is a row below; the paragraphs after it keep the
rules a row cannot hold.

| Mode | Precondition | Effect | Refusal (code) | Exit |
| --- | --- | --- | --- | --- |
| default `--purge`, a ready context | the lease is free and the guard reads the evidence as pristine | marks the context deleting, drops its claims, removes its tree and directory, then its registry entry | `context.unsafe-delete` while the evidence attributes objects; `context.busy` for a held lease | `status` and `diff` list the objects, `destroy` takes them back, then repeat; or `--allow-orphans` |
| no `--purge` | none | none | `context.unsafe-delete`, "context deletion requires --purge" | repeat with `--purge` |
| `--purge --allow-orphans`, evidence readable | the evidence attributes objects; a pristine context deletes as the default | as the default, abandoning the objects it names | none for ownership | the result reports the abandonment; remove the objects by hand |
| `--purge --allow-orphans`, a gone directory | the ready context's directory is absent from a `contexts` container that verifies | proves the directory still absent, marks the context deleting, syncs the container, drops its claims, removes its registry entry | `context.unsafe-delete` without `--allow-orphans`; `context.state` for a missing container, which no command recovers | `--purge --allow-orphans` |
| retry of a deleting context | the registry records it deleting; the guard does not run | resumes, accepting each verified missing child as removed | `context.state` for a replaced or unknown entry | remove that entry beneath the state root, then repeat `--purge` |
| an initializing name | the guard does not run | collects at most 16 private stages, removes its directory when one exists, then its registry entry | `context.state` for an entry that cannot be attributed | administrator isolation of the entry, then `context init --name <name>` with its original Context file, or `--purge` ([Snapshots and init](#snapshots-and-init)) |
| unsafe evidence: `mutation.json` the store will not open as its own | none | none | `context.state`, with or without `--allow-orphans` | remove `contexts/<name>/state/mutation.json` beneath the state root, then `--purge --allow-orphans` |
| unreadable evidence: missing, corrupt or unsupported, or an operation index the store cannot read | none | none by default; with `--allow-orphans` as above, its objects unlisted | `context.unsafe-delete` without `--allow-orphans` | `status`, then `--purge --allow-orphans` |
| an entry the walk cannot verify as the context's own | none | none | `context.state`, with or without `--allow-orphans` | remove it, or unmount a mount point, beneath the state root, then repeat |

Not yet met: `status` lists only the objects the selected input declares, so it
omits an object the owning apply realized that the input no longer declares;
tracked as [B578](milestones/backlog.md#b578).

A default `--purge` after a completed destroy reads pristine evidence and
abandons nothing, but the destroy may have left effects in place: released
bare-metal clusters, kept roots, disks cleared but not sanitized. Its deletion
plan therefore prints the
[Remains after this destroy](state-reconciliation.md#remains-after-this-destroy)
of the context's latest operation when that is a done destroy, read under the
root lock and the context lease the plan's digest binds, under the heading
`Remains left by the last destroy`, and its confirmation reads "delete, leaving on N Machines what
its last destroy kept". An operation area that cannot be read refuses nothing
beyond what the evidence rules above already decide; the plan then says under
that heading that what the last destroy left could not be read
(`TestTheContextDeletionPlanNamesWhatTheLastDestroyLeft`,
`TestTheDeletionReadsWhatTheLastDestroyLeftUnderItsLease`).

Only the explicit orphan acknowledgement defined by that guard waives the
disposal verdict. Over missing, corrupt or unsupported evidence in a present
context directory nothing proves what the context owns: an input update and a
default `--purge` refuse, naming `bootwright status --context <name>` and the
exit `bootwright context delete --name <name> --purge --allow-orphans`, and
that acknowledgement abandons the context, its confirmation saying that its
objects cannot be listed because its mutation evidence cannot be read; an
absent evidence file is read so, never as storage that cannot be accessed
(`TestMissingEvidenceIsRefusedAndAbandonedAsCorruptEvidenceIs`). An evidence
file the store refuses to open as its own, for its type, owner, permissions,
link count, size or a kernel error, refuses an input update, `--purge` with or
without `--allow-orphans`, `status` and every lifecycle command with
`context.state`. The refusal names the context, the entry
`contexts/<name>/state/mutation.json` and the store's answer, and gives the
exit: remove that entry beneath the state root, which leaves the evidence
missing, then `bootwright context delete --name <name> --purge
--allow-orphans`. The deletion never removes an
entry it cannot verify as its own
(`TestUnsafeEvidenceIsRefusedNamingItsContextEntryAndExit`). Any other entry
the deletion's walk cannot verify as its context's own, beneath `secrets/` or
`desired-state/` among others, refuses `--purge`, with or without
`--allow-orphans`, with `context.state` naming the context, the entry relative
to the state root and why: its type, another filesystem, a regular file's link
count, its owner and mode, a name outside the context's layout, or the
kernel's answer. Its exit is to remove that entry beneath the state root, then
repeat `bootwright context delete --name <name> --purge`, adding
`--allow-orphans` when the deletion abandons what the context owns
(`TestTheDeletionWalkNamesItsContextEntryAndExit`). A mount point the walk
never crosses has the same exit except that it is unmounted, never removed,
because its contents are not the context's
(`TestAMountPointInAContextTreeIsUnmountedNeverRemoved`). An entry the walk
reaches without crossing a mount but whose device is not its context's, as a
btrfs subvolume is, has the exit to unmount it when it is a mount point and
otherwise to remove it, never removing the contents of a mount
(`TestAnEntryOnAnotherFilesystemIsUnmountedNeverRemoved`). A live
lease refuses under it exactly as it does without it, before the guard reads
anything. A ready context whose directory is gone from a `contexts`
container that still verifies is lost: what it owned cannot be listed, so its
`--purge` refuses with `context.unsafe-delete`, naming the context, the entry
`contexts/<name>` and the kernel's answer, and the exit `bootwright context
delete --name <name> --purge --allow-orphans`. That acknowledgement abandons
it: its confirmation says that its objects cannot be listed, the deletion
proves the directory still absent, durably marks the context deleting, syncs
the container, drops its binding and host reservations and removes its
registry entry, and the result reports the abandonment. An acknowledged
deletion abandons the objects rather than removing them: it is otherwise the
same permanent local deletion, it needs `--purge` and ordinary confirmation
like any other, its confirmation names the abandonment with
`bootwright status --context <name>` and `bootwright diff --context <name>` as
the inventory of the objects it abandons, or says they cannot be listed, its
result reports it, and it has no
remote resource effect. There is no recovery-only mode or
archival. It still removes the keyring, and with it the
[produced material](secrets.md#produced-material) no completed removal
withdrew, such as the administrator kubeconfig of an installed cluster, which
nothing else keeps: export it first with `bootwright cluster kubeconfig --name
<cluster>`. The orphan confirmation names that custodied access and the
export command, with the context, beside the abandoned objects, whether status
lists them or the context's mutation evidence cannot be read; a lost context's
keyring went with its directory, so its confirmation names none
(`TestTheOrphanAcknowledgementAbandonsAContextWhoseEvidenceCannotBeRead`).

An abandoned object keeps the identity its context's name gave it, so a
context initialized again under that name, or a context of that name on
another controller that shares a provider host, reads it as its own and may
continue, reinstall or remove it, although a name never proves ownership under
[mutation safety](state-reconciliation.md#mutation-safety). The name of a
context deleted with objects abandoned is therefore never used for a context
again, on this controller or on another that shares a provider host. The orphan
confirmation and the deletion plan say so and say to remove the abandoned
objects by hand, and every exit that names an acknowledged deletion names
`bootwright context init` of another name
(`TestTheOrphanAcknowledgementAbandonsAContextWhoseEvidenceCannotBeRead`,
`TestTheRetainedOperationRefusalsMatchTheirGolden`).

Not yet met: no ownershipId enters an ownership marker, so a recreated
context cannot tell an abandoned object from its own; tracked as
[B568](milestones/backlog.md#b568).

An acknowledged deletion also leaves in place each
[installer work area](openshift-clusters.md#boot-media) its clusters'
installations keep on their artifact server's placement Machine, which holds
the material those installations were given, and the rest of the context's
[native-side retention](secrets.md#native-side-retention) on the hosts it lives
on. Its confirmation and its plan name each area that cluster media or a
controller-local managed-OS installation still claims in the controller record,
by the cluster or Machine whose installation keeps it and the Machine the
context is bound to, never by a path, which may carry a private value, and that
retention beside the custodied access (`TestADeletionNamesEachInstallerWorkAreaAndItsMachine`,
`TestTheOrphanedDeletionInventoryGolden`).

Deletion also drops what the controller record holds for the context: its
[host binding](#controller-relationship-and-host-binding) and every host
[reservation](infrastructure-services.md#host-reservations) it still holds,
which a completed removal would have released and an abandoning deletion
otherwise strands, because no context is left to release them. After the
context is durably marked deleting and before any file is removed,
`dropContextClaims` drops the binding and the reservations from the controller
record and begins the retirement of the tool area only that binding named; a
lost context's drop follows the sync of its container.
A retry finds a binding or reservation the record no longer holds for the
context already released and drops nothing more
(`TestADeletionRetryAfterItsClaimsWereDroppedFindsThemReleased`). The result
names the reservation keys the record held for the context when the deletion
began, so another context may reserve them, and a retry after the record
dropped them names none. It releases only the record's claims: an abandoned object that
still holds such a resource on the host is left in place, as abandonment
states. The orphan confirmation names the exclusive keys the deletion frees
and warns that another context may then claim a resource an abandoned object
still uses, such as the management controller of a powered-off Machine.

After proof and ordinary confirmation, durably mark the exact context deleting
before removing any file or claim. Remove only verified objects through bounded
held handles; preserve identifying state until the remaining children are
removed.
Permanently remove imported revisions, keyring and all other disposable local
content, then the directory. Sync its parent before removing the active
registry entry. The name stays reserved until completion.

An explicit delete retry resumes the recorded deletion, accepting verified
missing children as completed removal and refusing replacement or unknown
objects. A partially deleted context is never reactivated or reported rolled
back, and its name cannot be recreated until the deletion completes. Recovery
guidance names `context delete --name <name> --purge`. A deletion runs in a
transaction scoped to its context, which verifies every other ready context as
any transaction does and leaves the named one to the deletion, so a context
whose damage leaves its evidence readable is purged with `--purge` alone when
the guard reads that evidence as pristine.

## Command results and confirmation

Context commands support human, JSON and YAML results through the
[shared output contract](cli/output.md#json-output). Default text details include
name, initialization and
input readiness, and the invoking user's current marker. List sorts by name;
`current --short` emits only the name and LF. Human details show `Current` as
`yes` or `no`, `Input` as `imported` or `not imported`, and retain the context
`Mode`. Their `Next` names `status --context <name>` for a ready
context with imported input, input update with `--name <name>` otherwise,
`context init` to resume initialization, or `context delete` to resume
deletion. Input admission reports counts
and copied files; default creation does not invent compilation counts.
Human warnings appear once on stderr; structured warnings appear in envelope
diagnostics with empty stderr. No private paths, payloads or digests appear:
a refusal naming damaged store state names its entry relative to the state
root.

`context list` also reports, for each context whose current operation is not
finished, that operation's verb, its state and the build that registered it,
as `<version> (<commit>)`, so an operator sees what to finish before
installing another build. It never judges whether another build can continue
the operation; only that build's plan preview does. A context whose
operation cannot be read is listed as unreadable and never fails the listing
(`TestReadUnfinishedNamesTheRegisteringBuild`,
`TestContextListCarriesEachUnfinishedOperation`,
`TestContextListMarksAnUnreadableOperationAndListsTheRest`).

A [damaged context](#damaged-contexts) never fails `context list` or
`context current`: its entry carries the damage, with its code, entry,
message and exit, its current operation is not read, and human output adds a
"Damaged contexts" table naming each context, its entry and its exit; `context
current` shows the damage and names the exit as `Next`. A command that names
the damaged context, `context policy` included, still refuses with it
(`TestContextListShowsADamagedRow`, `TestContextCurrentShowsItsDamage`,
`TestHealthyContextsRunBesideADamagedOne`).

Fresh init and use need no confirmation. Init refuses an already-ready name
and directs the user to update. Input update and deletion require
[ordinary confirmation](cli.md#ordinary-confirmation) unless `--yes`;
equivalent configuration-only update and an input update that keeps the
selected revision do not. The prompt follows admission and safeguards, which
a shared hold reads, and runs with no lock held; a refused confirmation
publishes nothing. A confirmed update or deletion then takes the exclusive
root lock and the lease and proves again everything its plan presented, a
deletion also the context's mutation evidence and the operation index naming
its current operation, so an apply or destroy that ran between the prompt and
the lock refuses it; it refuses with no write, naming the repetition of the
command, when any of it changed meanwhile, as `catalog media delete` does
(`TestAStoreChangedWhileAPromptWasAnsweredRefusesWithNoWrite`,
`TestAnInspectionHoldsTheSharedLockAndWritesNothing`). With `--yes` the
command takes the exclusive lock and the lease alone.

An update's prompt follows its presented plan: the name, the admitted input
directory, the files it copies, the files seen and the objects decoded on
standard output, and every warning on standard error, the completed-apply
warning above included, which its result then does not repeat. A deletion's prompt follows a
plan naming the context, its selected input revision, the keyring with every
secret version it holds (or, for a lost context whose directory is gone, that
its keyring already went with it) and the host reservations it removes, and what it
abandons: nothing, the objects the `status` and `diff` commands list for the
context, or objects that cannot be listed and why. A command that would prompt without a
plan presenter refuses with `context.state` rather than ask.

Every context-backed command that needs desired state (validate, render,
declaration-dependent secret commands, status, apply, the
machine commands and `apply --dry-run`) rejects a missing input
revision with `context.input`, naming the context, and the remedy
`bootwright context update --name <name> --input-dir <dir>`. `destroy` reads
no input revision: over a context with none it settles as a context that owns
nothing ([lifecycle unit](state-reconciliation.md#lifecycle-unit)). An absent store or
an absent named context refuses with `context.state`, naming that context, with
`bootwright context init --name <name>` and
`bootwright context use --name <context>` guidance. Encryption init/status/rotate do not require input.
Effective output and compilation diagnostics retain their existing contracts.
