# State

- **Area:** `state` (rules `STATE-n`, codes `state.*`)
- **Owns:** Contexts, `blueprint` and its commits, marks, records, `status`,
  `get`, deleting a context
- **Related:** [operations](operations.md), [storage](storage.md),
  [plan](plan.md), [safety](safety.md),
  [recovery](recovery.md), [git](../gitops/git.md),
  [secrets](../trust/secrets.md)

## Model

A **context** isolates one environment on a controller. Its name is a DNS
label that is unique on that controller. Its id identifies it across
restores. Only a backup brings a lost context back
([recovery](recovery.md)): a name or an id alone grants nothing.

A context holds the local Git **copies** of `blueprint` and of each GitOps
repository, the **records** (what each step asked for, did and proved), the
**operations** with their logs, the [keyring](../trust/secrets.md) and the
host-key trust. All contexts of a controller share the catalog and the
hardware claim ledger.

## Rules

### The context

- **STATE-1** `context init` MUST generate a random id: `ctx-` followed by 32
  lower-case hexadecimal digits.
- **STATE-2** The context id MUST survive every operation, a restore included.
- **STATE-3** Before any change, `context init`, and `recovery restore`
  without `--replace`, MUST refuse a name or id that exists on the controller
  (`state.context-exists`).
- **STATE-4** Bootwright MUST keep the context id, records, operations,
  keyring and host-key trust outside Git.
- **STATE-5** `context use` and `context init --default` MUST select the
  context by name and id, for the invoking account alone. The preview of the
  creation shows the selection. Bootwright selects only after the creation
  succeeded. Without the flag the selection does not change. When it fails,
  the created context stays, and the message says how to select it
  (`state.selection-failed`).
- **STATE-6** `context list` MUST show for each context its name, its id,
  whether this account selected it, and whether its keyring and copies are
  readable.
- **STATE-7** An unreadable keyring or copy MUST NOT block another context.

### `blueprint` and its commits

- **STATE-8** With `--from-dir`, `context init` MUST create `blueprint` with
  one commit that matches the folder.
- **STATE-9** Without `--from-dir`, it MUST create `blueprint` with one empty
  commit.
- **STATE-10** `context init` MUST leave input checks to `validate` and the
  lifecycle commands ([input](input.md)).
- **STATE-22** Bootwright MUST make commits in `blueprint` only in
  `context init` and `git update`.
- **STATE-127** Where the folder asks for a [runbook](runbook.md), a commit of
  `git update` MUST hold it for exactly this input (RUNBOOK-16).
- **STATE-21** Bootwright MUST publish `blueprint` only when its
  `GitRepository` is declared.
- **STATE-11** For a changed tree, `git update --from-dir` MUST commit the
  folder as one change on the branch of the copy. A changed comment changes
  the tree, although no object changes.
- **STATE-12** Before it commits, `git update` MUST show each added, changed
  and removed object. For an added or changed Machine whose physical target
  for an operating system can be decoded, it MUST also show the proposed
  policy for the root disk. This preview is no permission to erase a disk.
- **STATE-13** If the tree of the folder equals the head of the copy,
  `git update` MUST end without a commit and say that nothing changed.
- **STATE-14** `git update` MUST record the operator's local account as the
  author of the commit, and `--message` as its message when given.
- **STATE-15** When `--name` names a GitOps repository and `--local` is
  absent, `git update` MUST refuse before any change
  (`state.local-required`). Before that it resolves the name in the selected
  context: an undeclared repository MUST be refused
  (`state.unknown-repository`), with how to select a context and list its
  repositories. `--name` is never permission to replace another tree.
- **STATE-71** For an unpublished repository that the pinned `blueprint`
  declares, `git update --name <name> --from-dir <dir> --local` MUST be able
  to fill its empty copy before the first plan. The operator reviews the
  whole tree, and the plan pins its commit. Generated content added later
  keeps existing files; a conflict is refused before publication.

A published `blueprint`, without `--local`:

- **STATE-16** `git update` MUST sync back first and commit on that head,
  after the check of STATE-77. A `diverged` copy is refused before any change
  (`git.diverged`).
- **STATE-77** After the sync back and before any change, `git update` MUST
  refuse (`state.base-moved`) when a commit after the folder's base (STATE-95)
  changes a file in which the folder differs from the synced head. Else an
  old folder would revert what others merged since. Below `runbook/` only the
  notes that the folder has count, as Bootwright writes the rest (RUNBOOK-25).
- **STATE-95** The base of a folder MUST be the commit that `--base` names,
  else the head that the context last recorded for the absolute, cleaned path
  of that folder. `context init --from-dir`, `git clone` and `git update`
  record it, never inside the folder. A record of another folder never serves.
  With no base, `git update` MUST refuse (`state.base-moved`). A `--base` that
  is no ancestor of the synced head is refused with `cli.usage`.
- **STATE-18** `git update` MUST push the commit before it returns.
- **STATE-19** If the server does not answer or refuses the push, the command
  MUST leave the copy unchanged and refuse (`git.server-required`).

With `--local`:

- **STATE-20** `git update` MUST commit only to the copy and MUST NOT contact
  the server. A local commit never bypasses the checks before
  [publication](../gitops/git.md) of a published branch.

### The marks

The **applied mark** of a repository is its last complete `apply`. A later
scoped `apply` or a change by the GitOps engine shows on the single targets.
[Compatibility](../gitops/compatibility.md) says when the **compatible mark**
moves.

- **STATE-23** When an ordinary `apply` without a scope ends with every
  object `done` or `unchanged`, Bootwright MUST move each applied mark to the
  last commit that the operation made in that repository, or to the pinned
  commit when it made none. No other operation moves it.
- **STATE-25** Bootwright MUST NOT read the applied mark to make a decision.
- **STATE-26** Bootwright MUST keep both marks as Git refs in the copy and
  MUST NOT push them to a Git server.

### What a record holds

- **STATE-28** Bootwright MUST keep, per target, the effective request and its
  `blueprint` commit for each completed step, also of a partial or scoped
  operation. For a transferred child it MUST keep the observed Git commit,
  the identity, the sync and readiness result and the time of the
  observation. A missing record never proves absence, hand-off or permission.
- **STATE-91** The record of a step MUST also hold the parts of this table.
  They come from the last verified attempt, and the next call of the
  implementation gets them ([protocol](../core/protocol.md)).

  | Part | Content |
  | --- | --- |
  | Extension | Name, version and SHA-256 of the package that did the step. An add-on step names its add-on package in the same way. |
  | Implementation | Its name, and the `stateVersion` that it wrote. |
  | Identity | The native identity and the owner mark that it reported. |
  | Facts | The facts of the object (STATE-81). |
  | Outputs | Each checked output. A secret output is only the name and version of its Secret in the keyring. |
  | State | The `state` document of the implementation, unchanged. |

- **STATE-92** The core MUST take the outputs and facts that a later step uses
  as inputs from these records, in the same or in a later operation. It MUST
  NOT interpret `state` or decide by it (EXTENSIONS-11 covers a version that
  cannot read it).
- **STATE-93** Bootwright MUST publish what a `prepared` record gives (its
  `preparation`, its `point`, its checked outputs, its `release`) with the
  attempt before it answers that call. So what finds started work is on disk
  before the work starts. Beside these parts, the attempt holds the `state` and
  the outputs of each operation that ended. Until an attempt is verified, the
  next call gets each `preparation` and `state` as `unverified`, and each
  produced value in `secrets` ([protocol](../core/protocol.md)).

### How records are written

- **STATE-29** Bootwright MUST publish each durable transition atomically. The
  file and its directory MUST reach the disk before the transition counts as
  done. An interrupted write MUST leave the complete old state or the
  complete new state. A stale snapshot is refused before anything is
  published. A record holds only the version id of a Secret value. An
  unresolved intent is observed before more effects.
- **STATE-72** Concurrent operations of one context MUST publish records by
  compare-and-swap on the digest of the predecessor (**records publication**)
  and MUST NOT wait for each other. A publication whose predecessor no longer
  matches MUST read the current records again and decide on them.
- **STATE-94** Bootwright MUST write the durable `records.pending` intent with
  the operation snapshot and its predecessor digest together. A reader uses
  the matching pending version and repairs nothing. The next publisher
  completes both projections, the snapshot and the current records, of a
  pending intent before it checks its own predecessor. A corrupt or unrelated
  projection MUST block publication and MUST be kept for inspection.
- **STATE-83** Bootwright MUST write the records format of its build into the
  current records, each operation snapshot and the `records.pending` intent,
  and MUST check it on every read. A record with another format or none, or
  with a field that the build does not define, MUST be refused with
  `state.store-format` and MUST NOT be read in part. Before 1.0 no format is
  converted. The exits are `context delete --abandon` (STATE-84) and
  `controller uninstall --discard-unreadable`
  ([CONTROLLER-46](../infra/controller-uninstall.md)).
- **STATE-86** The keyring and the hardware claim ledger MUST carry the format
  of their build, the keyring outside its encrypted part. A command that uses
  one of them MUST check the format before its first managed effect and
  before it opens the keyring. With another format or none, or an undefined
  field, it MUST refuse (`state.store-format`), name the file and leave it
  unchanged.
- **STATE-27** When the current records, the matching operation snapshot or
  the `records.pending` intent disagree, or cannot be decoded for a reason
  other than STATE-83, Bootwright MUST stop (`state.records-damaged`), name
  each such file and change none. The exits are those of STATE-83.
  Missing current records beside surviving snapshots are damage, not a new
  context.
- **STATE-89** A command that uses the hardware claim ledger MUST refuse one
  that it cannot read or decode for a reason other than STATE-86
  (`state.claims-damaged`), name the file and leave it unchanged.

After damage, rehearse [recovery](recovery.md) from a verified archive on a
blank controller before that controller gets authority.

### Leftovers

A **leftover** is what a command that was cut left in the store of the
[controller](../infra/controller.md) or in the policy store
([ACCESS-29](../trust/access.md)). Only two things are leftovers:

- a file or folder whose name starts with `.pending-`, `.new-`, `.build-`,
  `.archive-`, `.restore-`, `.replace-` or `.delete-`, and that is no content
  of a package, an artifact or a copy;
- a key that belongs to no keyring of its context.

- **STATE-85** Bootwright MUST NOT treat a leftover as state or as an entry of
  the store, and a leftover MUST NOT make a later command fail.
- **STATE-87** Bootwright MUST remove each leftover as this table says, with
  any keyring and key in it, and MUST NOT remove what a running command still
  writes.

  | Leftover | Removed |
  | --- | --- |
  | Among the contexts: the folder of a deleted or replaced context, or the unfinished folder of a creation or a restore. | By each command that creates, replaces or deletes a context, before it resolves a context name. |
  | In a context: a key that belongs neither to the keyring nor to a keyring that `recovery restore --replace` displaced (STATE-59). | By the next command that writes that keyring. |
  | In the catalog: a partly written package or artifact. | By the next command that adds to the catalog. |
  | Anywhere else. | By the next command that writes the folder that holds it. |

### `status` and `get`

- **STATE-35** `status`, `logs` and `get` MUST read only the state of the
  context on the controller. They MUST NOT contact a Git server, a host or a
  native object, and MUST NOT wait for a hold or an operation. `diff
  --observe` ([plan](plan.md)) compares records with the world.
- **STATE-37** `status` MUST show the context name and id, the running
  operations and the last finished one with the account that ran each, the
  outcome of each object that is not done, whether the hand-off of each
  cluster and repository happened, and the next command.
- **STATE-38** `status` MUST show for each repository its state at the last
  sync back and the time of it, its head, its applied mark with the number of
  commits after it, and its compatible mark.
- **STATE-40** `status` MUST show the time of the last `recovery backup`, the
  known changes since then, and the [status views](#status-views). It shows
  `unknown` where evidence is missing, and labels every cached observation
  with its time.
- **STATE-43** `get` MUST list the selected objects of the kind from the head
  of the copy of `blueprint`, each with its outcome from the records. A
  selector that matches nothing gives an empty list. `get --kind Secret`
  never shows a value.
- **STATE-44** With `-o yaml`, `get` MUST print each declared object with its
  outcome, its native ids and the last operation that acted on it.
- **STATE-81** When a step verifies an owned object, it MUST record the
  [facts](#access-facts) that the verification observed or that the
  declaration fixes, in the `access` member of the object's record. Their
  names are the `facts` with `access: true` of the kind's
  [definition](../api/definitions.md). A fact MUST NOT hold a secret value; it
  names the Secret instead. A later verification of the object replaces the
  facts. A step that observes nothing to reach leaves none.
- **STATE-82** `get` MUST show the `access` facts of each object: in text with
  `--detailed`, one labelled line per fact; in JSON and YAML always, as the
  member `access`. An object without a record shows no fact.

### Deleting a context

- **STATE-45** While a context has a record of a native object that it owns,
  `context delete` MUST refuse before any change (`destroy.in-use`). The only
  exception is `--abandon` (STATE-84).
- **STATE-46** `context delete` MUST list, in its `data-loss` effect, each
  repository whose copy holds commits that the Git server lacks. A
  repository that was never published counts.
- **STATE-47** When `context delete` ends, Bootwright MUST have removed the
  copies, keyring, records, operations, host-key trust, sync timer and
  `SessionAccessPolicy` ([access](../trust/access.md)) of the context. The
  preview lists hardware reservations made before an installation, and only
  the reviewed ones of this context are released. If a reservation became an
  installation claim, STATE-45 refuses the deletion.
- **STATE-49** `context delete` MUST NOT change anything on a Git server, in
  the catalog or on a native object.
- **STATE-88** `context delete` MUST first remove or release everything of the
  context that lies outside its folder (STATE-47, STATE-84), then make the
  name of the context stop resolving in one atomic step, and only then remove
  the folder.
- **STATE-84** `context delete --abandon` MUST be attended only. Its one
  `data-loss` effect, bound to the acceptance id, MUST list the recorded
  objects, installation claims, reservations, unfinished operation and
  repository copies that Bootwright can read, and name each part that it
  cannot read. It MUST release every claim and reservation of the context and
  remove what STATE-47 names. STATE-49 still holds: what the context owned
  stays, and no context manages it any more.
- **STATE-99** Bootwright MUST decide on `--abandon` as this table says.

  | Condition | Answer |
  | --- | --- |
  | The records are unreadable, disagree with the operation history, have another format or none, or hold an unfinished operation. | Admitted. |
  | The keyring is damaged, or has another format or none. | Admitted. |
  | The hardware claim ledger cannot be read. | Admitted. The ledger stays unchanged and is named as a part that cannot be read (DEC-143). |
  | The recovery freeze is set (STATE-73). | Admitted. |
  | A process holds a lock of the context. | Refused (`safety.object-busy`). |

The way out of `destroy.in-use` is `destroy --all`, or `forget` for an object
that cannot be reached ([destroy](destroy.md)). `--abandon` is for records
that cannot be read, or when neither can finish. A new context with the same
name inherits no session grant.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.selection-failed` | blocked | STATE-5 | Check controller storage and account access, then retry `context use --name <name>`. |
| `state.context-exists` | refused | STATE-3, STATE-58 | Choose another name, or use the context that exists. For `recovery restore`, delete the other context first, or add `--replace` when the ids are equal. |
| `state.unknown-repository` | refused | STATE-15 | Use `--context` to select the context. Omit `--name` for the blueprint or choose a repository from `bootwright git list`. |
| `state.local-required` | refused | STATE-15 | Use the Git server for published changes. For the local copy, preview with `--local --dry-run`. |
| `state.base-moved` | refused | STATE-77, STATE-95 | Make a fresh folder with `bootwright git clone`, repeat your edits there and run the command again. If the recorded base is wrong, name the right one with `--base <commit>`. |
| `state.store-format` | refused | STATE-83, STATE-86 | Use the build that wrote the named file. To give up a context with such records or keyring, preview `bootwright context delete --name <name> --abandon --dry-run`. To remove Bootwright with unreadable records or claims, preview `bootwright controller uninstall --discard-unreadable --dry-run`. |
| `state.records-damaged` | blocked | STATE-27 | Keep the named files. To rebuild the context, restore a verified backup on a blank controller with `bootwright recovery restore --from-file <f>`. To give it up, preview `bootwright context delete --name <name> --abandon --dry-run`. |
| `state.claims-damaged` | blocked | STATE-89 | Keep the named file. To give up a context beside it, preview `bootwright context delete --name <name> --abandon --dry-run`; to remove Bootwright, `bootwright controller uninstall --discard-unreadable --dry-run`. |

## Fields

### Access facts

Each fact is `{name, value, detail, fingerprint, secret}`. Only `name` and
`value` are always present. A name can occur more than once, for example one
`node` per member. `detail` is a short addition, such as a role or
`unreachable`. `fingerprint` is the SHA-256 of a public certificate. `secret`
names the Secret that holds the login, or the object that produced it.

### Status views

| View | Evidence |
| --- | --- |
| Desired | Local heads, last fetched heads, fetch failures and pending differences. |
| Applied | Evidence per target and per child (STATE-28), partial work included. |
| Independent | What stops or ends without this controller ([PRODUCT-19](handover.md)). |
| Recoverable | Point id, copied and verified times, last rehearsal and result, gaps, and changes since the last verified independent copy. |
