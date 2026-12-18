# State

- **Area:** `state` (rules `STATE-n`, codes `state.*`)
- **Owns:** Contexts, blueprint history, operation evidence, status, backup, restore and
  reconstruction
- **Related:** [plan](plan.md), [safety](safety.md), [git](../gitops/git.md),
  [secrets](../trust/secrets.md)

## Model

A context isolates one environment on a controller. Its name is a DNS label
unique on that controller. Its id identifies it across restores. The catalog
and physical machine claims are shared across contexts. The
[manifest](#fields) lists what a context keeps for recovery.

## Rules

### The context

- **STATE-1** `context init` MUST generate a random id of `ctx-`
  followed by 32 lower-case hexadecimal digits.
- **STATE-2** The context id MUST survive every operation, including restore.
- **STATE-3** Before any change, `context init` and `recovery restore` without
  `--replace` MUST refuse a duplicate name or id (`state.context-exists`).
- **STATE-4** Bootwright MUST keep the context id, records, operations,
  keyring and host-key trust outside Git.
- **STATE-5** `context use` and `context init --default` MUST select the
  context by name and id for the invoking account alone. Preview the
  selection with creation. Only select after successful creation.
  Without the flag, leave the selection unchanged. If selection fails,
  keep the created context and explain how to select it (`state.selection-failed`).
- **STATE-6** `context list` MUST show each context's name, id, selection
  for this account and readability of its keyring and copies.
- **STATE-7** An unreadable keyring or copy MUST NOT block another context.

Keep a separate record of the id. Reusing a name alone grants no access.

### `blueprint` and its commits

- **STATE-8** With `--from-dir`, `context init` MUST create `blueprint`
  with one commit matching the folder.
- **STATE-9** Without `--from-dir`, `context init` MUST create
  `blueprint` with one empty commit.
- **STATE-10** `context init` MUST leave input checks to `validate` and
  the lifecycle commands ([input](input.md)).
- **STATE-11** For a changed tree, `git update --from-dir` MUST commit
  the folder as one change on the copy's branch.
- **STATE-12** Before committing, `git update` MUST show each added,
  changed and removed object. For a changed or added Machine with a
  decodable physical OS target, include its proposed root installation
  policy. This preview grants no permission to erase a disk.
- **STATE-13** If the folder's tree equals the head of the copy, `git
  update` MUST end without a commit and say that nothing changed.
- **STATE-14** `git update` MUST record the operator's local account as
  the author of the commit, and `--message` as its message when given.

A comment-only commit changes the tree without changing an object.

- **STATE-15** If `--name` names a GitOps repository and `--local` is
  not given, `git update` MUST refuse before any change
  (`state.local-required`). Resolve the repository against the selected
  context before suggesting `--local`. An undeclared repository MUST
  be refused (`state.unknown-repository`) with guidance on selecting
  the context and listing repositories. Never reinterpret `--name`
  as permission to replace a different tree.

- **STATE-16** For a published `blueprint` without `--local`, `git update`
  MUST sync back first and commit on that head after the base check of
  STATE-77.
- **STATE-17** If sync back finds a `diverged` copy, it MUST refuse before any change
  (`git.diverged`).
- **STATE-18** Without `--local`, `git update` MUST push a published
  `blueprint` commit before returning.
- **STATE-19** If the server is unreachable or refuses the push, the command
  MUST leave the copy unchanged and refuse (`git.server-required`).
- **STATE-20** With `--local`, `git update` MUST commit only to the copy
  and MUST NOT contact the server.
- **STATE-21** Bootwright MUST publish `blueprint` only if its `GitRepository`
  is declared.
- **STATE-22** Bootwright MUST limit commits to `blueprint` to `context init` and `git update`.

- **STATE-77** For a published `blueprint` without `--local`, after sync
  back and before any change, `git update` MUST refuse
  (`state.base-moved`) when a commit after the folder's base changes a
  file in which the folder differs from the synced head. The base is the
  commit that `--base <commit>` names. Without `--base` it is the head
  that the context recorded for that folder, keyed by the folder's
  absolute, cleaned path, when `context init --from-dir` or `git clone`
  last wrote the copy to that folder or `git update` last committed that
  folder. Bootwright MUST NOT write this record into the folder. A record
  kept for another folder MUST NOT serve as the base. Without `--base`
  and without a record for that folder, `git update` MUST refuse
  (`state.base-moved`). A `--base` that is not
  an ancestor of the synced head MUST refuse with `cli.usage`.

A folder made from an older head would otherwise revert the commits that
others merged since. Review and [publish](../gitops/git.md) local changes
against a fresh head. Merges and reverts wait for explicit `apply`.

- **STATE-71** For an unpublished layer declared by the pinned blueprint,
  Bootwright MUST allow `git update --name <name> --from-dir <dir> --local`
  to initialize its empty copy before the first plan. Review the complete
  tree and pin its commit. Preserve existing files when adding generated
  content. Refuse conflicts before publication. A local update cannot bypass
  freshness checks for a published branch.

### The marks

- **STATE-23** When an ordinary unscoped `apply` ends with every object
  `done` or `unchanged`, Bootwright MUST move each applied mark to the last
  commit the operation made in that repository, or to the pinned commit if
  it made none.
- **STATE-24** Bootwright MUST NOT move the applied mark at the end of any
  other operation.
- **STATE-25** Bootwright MUST NOT read the applied mark to make a decision.
- **STATE-26** Bootwright MUST keep the applied mark and the compatible mark
  as Git refs in the copy and MUST NOT push them to a Git server.

This applied mark is the last complete `apply`. Later scoped applies
and GitOps reconciliations are visible on the individual targets. [Compatibility](../gitops/compatibility.md)
says when the compatible mark moves.

### Records

- **STATE-27** When the current records, the matching operation snapshot or
  the `records.pending` intent cannot be decoded for a reason other than
  those of STATE-83, or disagree, Bootwright MUST stop the command with
  `state.records-damaged`, name each such file and change none of them. The
  exits are those of STATE-83. A missing current state with surviving
  operation snapshots is damage, not a new context.

- **STATE-28** Bootwright MUST preserve per target the effective request
  and its `blueprint` commit for each completed step, including partial
  and scoped operations. For a transferred child, preserve the observed
  Git revision, identity, sync and readiness result and observation time.
  A missing record never proves absence, hand-off or authorization.
- **STATE-29** Bootwright MUST publish each durable transition atomically.
  The write of a transition MUST reach the disk, both the file and its
  directory, before it counts as done, and an interrupted write MUST leave
  the prior complete state or the new complete state. Recovery observes any
  unresolved intent before more effects.
  Reject stale snapshots before publishing either operation history or
  current records. Retain only version ids for Secret values in records.
- **STATE-85** A leftover is what a command that ended without finishing a
  write or a deletion left in the store
  ([controller](../base/controller.md)) or the policy store
  ([ACCESS-29](../trust/access.md)) of the controller host. Only two things
  are leftovers: a file or folder whose name starts with `.pending-`,
  `.new-`, `.build-`, `.archive-`, `.restore-`, `.replace-` or `.delete-`
  and that is no content of a package, an artifact or a copy, and a key
  that belongs to no keyring of its context. A leftover is no state and no
  entry of the store, and it MUST NOT make a later command fail.
- **STATE-87** Bootwright MUST remove each leftover as its row of the table
  below says, with any keyring and key in it, and MUST NOT remove what a
  running command still writes.
- **STATE-88** `context delete` MUST first remove or release everything of
  the context that lies outside its folder (STATE-47, STATE-48, STATE-84),
  then make the name of the context stop resolving in one atomic step, and
  only then remove the folder.
- **STATE-72** Concurrent operations of one context MUST publish records
  by compare-and-swap on the predecessor digest (records publication) and
  MUST NOT wait on each other. A publication whose predecessor no longer
  matches MUST read the current records again and decide on them.
  Bootwright MUST write the durable `records.pending` intent with the
  operation snapshot and its predecessor digest together. Readers use the
  matching pending version without repairing it. The next publisher
  completes both projections of a pending intent before it checks its own
  predecessor. Corrupt or unrelated projections MUST block publication
  and MUST be preserved for independent inspection.
- **STATE-83** Bootwright MUST write the records format of its build with
  the current records, each operation snapshot and the `records.pending`
  intent, and MUST check it on every read of them. A record whose format
  differs or is missing, or that holds a field the build does not define,
  MUST refuse with `state.store-format` and MUST NOT be read in part.
  Before 1.0 the format changes without conversion; the exits are `context
  delete --abandon` (STATE-84) and `controller uninstall
  --discard-unreadable` ([CONTROLLER-46](../base/controller.md)).
- **STATE-86** The keyring and the hardware claim ledger MUST carry the
  format of their build, the keyring outside its encrypted part. A command
  that uses one of them MUST check the format before its first managed
  effect, and before it opens the keyring, and MUST refuse a file whose
  format differs or is missing, or that holds a field that the build does
  not define, with `state.store-format`, naming the file and leaving it
  unchanged.
- **STATE-89** A command that uses the hardware claim ledger MUST refuse a
  ledger that it cannot read or decode for a reason other than those of
  STATE-86 with `state.claims-damaged`, naming the file and leaving it
  unchanged.

| Leftover | Removed |
| --- | --- |
| Among the contexts: the folder of a deleted or replaced context, or the unfinished folder of a creation or a restore. | By each command that creates, replaces or deletes a context, before it resolves a context name. |
| In a context: a key that belongs neither to the keyring nor to a keyring that `recovery restore --replace` displaced (STATE-59). | By the next command that writes that keyring. |
| In the catalog: a partly written package or artifact. | By the next command that adds to the catalog. |
| Anywhere else: any other leftover. | By the next command that writes the folder that holds it. |

[Plan](plan.md) owns effect records and [destroy](destroy.md) their removal.
After damage (STATE-27), rehearse recovery on a blank controller with a
verified archive before returning authority
([rehearsals](#independent-copies-and-rehearsals)).

### Operations and logs

- **STATE-30** Bootwright MUST give every operation an id that is unique in
  its context, and MUST record the identities as `Operation identities`
  states.
- **STATE-31** Bootwright MUST record for each operation its command, the
  local account that ran it (the invoking account under `sudo`), its scope
  and flags, the commits it pinned, its acceptance id when it had one, its
  start and end times, and the outcome of each object. It MUST record each
  accepted credential rebind ([APPLY-26](apply.md), SECRETS-71) in `rebound`
  with the Secret, the replaced and the presented version, and the step
  for a removal, before the operation's first effect.
- **STATE-90** When a step that an operation creates, updates or verifies
  stops, Bootwright MUST record in the operation, while it runs, the step's
  outcome: `failed` when no effect of the step started in the operation or the
  observation after its failed effect proved it absent and stopped, and
  `unknown` when an effect may have run. A retirement step of `destroy` or of
  a removal keeps its own retirement record ([DESTROY-54](destroy.md)) and
  records no stop. Saving a stop is best effort: a failed save stops no other
  step and the progress names it. With it Bootwright MUST record the
  diagnostic code, the check, the last observation, the bounded cause of a
  failed effect and the next command. `operation show` MUST print them for
  each step that stopped. A step that did not start because a prerequisite
  stopped stays `blocked`. A continuation starts with no stops. Nothing
  decides by them (STATE-33).
- **STATE-32** Bootwright MUST write the log of each operation while the
  operation runs.
- **STATE-33** Bootwright MUST NOT read a log to make a decision, so a lost
  log changes no outcome.
- **STATE-34** Bootwright MUST keep every operation record until the context
  is deleted.
- **STATE-79** Bootwright MUST keep the retained output of each effect
  attempt ([OUTPUT-34](../cli/output.md)) in the log area of its operation,
  as `operations/<operation id>/<escaped step id>/attempt-<n>.output` in the
  context, numbering the attempts of a step within the operation from
  `000001`. The step's record MUST name the path of its last attempt's output
  in `output`. The output of an observation that stopped a step before its
  effect is an attempt file too, and the step's stop (STATE-90) names it;
  `logs --raw --step` reads it by default when the last operation stopped
  the step before its effect. The output files go with the context on `context delete`,
  stay through `destroy`, and never enter a recovery backup (STATE-52).

Several operations of one context may run at the same time on different
objects ([safety](safety.md)). Each has its own id and its own log, and each
publishes its records under STATE-72. A log never holds a secret value
(`SECRETS-1`).

#### Operation identities

Only the commands in the first row record an operation. Every other
command, `git update` and `secret set` included, records no operation.

| Identity | Given to | What it holds |
| --- | --- | --- |
| operation id | Each execution of `apply`, `destroy`, `forget`, `machine discover` with an inventory step ([MACHINES-58](../base/machines.md)), `operation resume`, an accepted `operation replan`, `recovery activate --point`, and a maintenance replacement that records its result | `op-` followed by 32 lower-case hexadecimal digits, unique in the context. `logs --operation` and `operation show --id` take it. |
| `continuedFrom` | An execution that continues an unfinished plan ([APPLY-4](apply.md)) | The operation id of the operation that pinned the plan. It stays the same across repeated interruptions. |
| `replannedFrom` | The execution of an accepted replacement plan ([APPLY-6](apply.md)) | The operation id of the operation that pinned the superseded plan. |
| acceptance id | A plan with sensitive effects ([safety](safety.md)) | Names the effects, not an execution. It is never an operation id. |
| activation id | Each restore activation (STATE-55) | A fresh random id that the controller review binds. It is never an operation id. |
| point id | Each recovery point | The point that `recovery activate --point` selects. |

### `status`, `logs`, `get`

- **STATE-35** `status`, `logs` and `get` MUST read only the state of the
  context on the controller and MUST NOT contact a Git server or a native
  object.
- **STATE-36** `status`, `logs` and `get` MUST NOT wait for a hold or for an
  operation.
- **STATE-37** `status` MUST show the context name and context id, the
  running operations and the last finished operation with the account that
  ran each, the outcome of each object that is not done, and the next command.
- **STATE-38** `status` MUST show for each repository its state at the last
  sync back, the time of that sync back, its head, its applied mark with the
  number of commits after it, and its compatible mark.
- **STATE-39** `status` MUST show for each cluster and repository whether the
  hand-off happened.
- **STATE-40** `status` MUST show the time of the last `recovery backup`, and
  the changes known since then, and the [status views](#fields). Use `unknown`
  when evidence is unavailable. Label every cached observation with its time.

- **STATE-41** `logs` MUST print the log of the operation that `--operation`
  names, or of the most recent operation when the flag is absent.
- **STATE-42** Where `--follow` is given, `logs` MUST keep printing the log
  of a running operation until that operation ends.
- **STATE-80** `logs --raw --step <id>` MUST print the retained output
  (STATE-79) of one effect attempt of the step: the attempt that
  `--attempt` names in the operation that `--operation` names, or by default
  the last attempt that the step's record names. In text mode escape each
  line under OUTPUT-26. A document holds `operation`, `step`, `attempt`,
  `path`, `bytes` and `output`. With `--follow` and a running operation,
  keep printing new lines until the operation ends; with `-o json` write
  each line as one JSON object with `operation`, `step`, `attempt` and
  `line`, then the document. `--step` and `--attempt` without `--raw` are a
  usage error. An attempt that kept no output refuses with
  `state.no-output`.
- **STATE-43** `get` MUST list the selected objects of the kind from the head
  of the copy of `blueprint`, each with its outcome from the records.
- **STATE-44** Where `-o yaml` is given, `get` MUST print each declared
  object with what Bootwright recorded about it: its outcome, its native ids
  and the last operation that acted on it.
- **STATE-81** When a step verifies an owned object, it MUST record the
  [access facts](#access-facts) that the verification observed or that the
  declaration fixes, in the `access` member of the object's record. A fact
  MUST NOT hold a secret value. It names the Secret that holds a login
  instead. A later verification of the same object replaces the facts, and a
  step that observes nothing to reach leaves none.
- **STATE-82** `get` MUST show the `access` facts of each object in text with
  `--detailed`, one labelled line per fact, and MUST give them as the
  `access` member of the object in JSON and YAML whether or not `--detailed`
  is given. An object with no record shows no fact. `get` MUST NOT contact a
  host to build the facts.

A selector of `get` that matches nothing gives an empty list. To compare the
records with the world, the operator uses `diff --observe` ([plan](plan.md)).
`get --kind Secret` never shows a value.

### Deleting a context

- **STATE-45** If a context still has a record of a native object that it
  owns, `context delete` MUST refuse before any change (`destroy.in-use`).
  `context delete --abandon` is the one exception (STATE-84).
- **STATE-46** `context delete` MUST list, in its `data-loss` effect, each
  repository whose copy holds commits that the Git server lacks, a repository
  that was never published included.
- **STATE-47** When `context delete` ends, Bootwright MUST have removed the
  context's copies, keyring, records, operations, host-key trust and sync
  timer. List pre-install hardware reservations in the deletion preview and
  release only those reviewed for this context. If a reservation becomes
  an installation claim, refuse deletion under STATE-45.
- **STATE-48** When `context delete` ends, Bootwright MUST have removed the
  `SessionAccessPolicy` of the context ([access](../trust/access.md)).
- **STATE-49** `context delete` MUST NOT change anything on a Git server, in
  the catalog or on a native object.

- **STATE-84** `context delete --abandon` MUST be attended only. Its one
  `data-loss` effect, bound to the acceptance id, MUST list the recorded
  objects, installation claims, reservations, unfinished operation and
  repository copies that Bootwright can read, and MUST name each part it
  cannot read. Bootwright MUST admit it when the records are unreadable,
  disagree with the operation history, have another format or none
  (STATE-83) or hold an unfinished operation, and when the keyring has
  another format or none (STATE-86). It MUST also admit a hardware claim
  ledger that it cannot read, leave that ledger unchanged and name it among
  the parts it cannot read (DEC-143). It MUST refuse with
  `safety.object-busy` while any process
  holds a lock of the context. It MUST release every
  claim and reservation of the context and remove what STATE-47 and
  STATE-48 name. STATE-49 still holds: what the context owned stays where
  it is, and no context manages it any more.

The ways out of that refusal are `destroy --all`, and `forget` for an object
that cannot be reached ([destroy](destroy.md)). When the records cannot be
read, or `destroy` and `forget` cannot finish, the exit is `context delete
--abandon`. A new context with the same name inherits no session grant.

### Backup and restore

- **STATE-50** `recovery backup --output-file <f>` MUST write a single
  authenticated encrypted archive from a consistent snapshot. Bind the
  [manifest](#fields) to its contents. Fetch current published heads and
  observe live child revisions read-only. Report failed observations or
  missing objects as gaps. Read heads before and after observing the
  selected roots and children. Use recorded routes and credentials.
  Verify application identity, tracking, health and exact synced revision.
  If the local selection is incomplete or the context is under the
  recovery freeze (STATE-73), skip remote reads and mark the published
  revisions unverified. Preserve a local archive with gaps for diagnosis. Reject a torn local snapshot and
  preserve prior backups.
- **STATE-51** Bootwright MUST take the backup passphrase at the prompt or
  on standard input. Store independent access to it away from both the
  archive and the platform.
- **STATE-52** Bootwright MUST exclude logs, historical operations unrelated
  to recovery, [delegated access policy](../trust/access.md) and large
  catalog artifacts from the archive. A reference alone cannot prove that
  an external artifact or vendor backup is retrievable.
- **STATE-53** Bootwright MUST mark the backup due (`state.backup-due`)
  after any change to recovery inputs, including Git sync, hand-off,
  retirement, credential rotation and data backup changes reported by the
  operator. A failed copy or fetch never advances the verified time.

- **STATE-54** Before changing local state, `recovery restore --from-file <f>`
  MUST authenticate and verify the archive, manifest and included content.
  Refuse unreadable files, unsupported contracts and conflicting catalog
  bytes under the same package name and version (`state.backup-unreadable`).
- **STATE-55** The `trust` effect of restore MUST identify the context,
  point and replacing controller. Before acting against any target, require
  evidence the previous controller cannot act, such as verified isolation
  or revoked access. Never grant two controllers concurrent authority.
  Give each activation a fresh random ID, including a repeat of the same
  archive on the same host. Require a [controller review](#controller-review)
  before remote observation or recovery. A restored context cannot initiate
  sessions, discovery, trust enrollment or ordinary remote operations.
  In a rehearsal, isolate all routes to production instead.
- **STATE-56** Restore MUST install missing archived packages and atomically
  activate the restored context with its recovery manifest. Do not contact
  targets or publish branches. The next plan lists any missing external
  material.
- **STATE-57** Restore MUST treat every target as `unknown` until freshly
  observed, including survivors created since the snapshot.
- **STATE-58** With `--replace`, restore MUST refuse an existing name with
  another context id (`state.context-exists`).
- **STATE-59** For an existing matching id, `--replace` MUST preserve current
  copies and later evidence when restoring the keyring and records. Keep
  archived refs separate. Show displaced credentials and records for
  explicit acceptance. Never roll back an observed transfer or retirement
  silently.

### Independent copies and rehearsals

- **STATE-60** Bootwright MUST distinguish a local backup from a verified
  independent copy. The operator stores the archive outside the controller and
  managed platform and tests retrieval and decryption with independent access.
  `recovery backup --evidence <f>` accepts the [optional YAML](#fields)
  evidence alongside the required output file. Bind receipts to their
  original point. Refuse mismatched contexts, unknown points and invalid
  archive identities (`state.recovery-incomplete`). Never show an earlier
  verified copy as verification of a new snapshot. Show the latest verified
  point and its own rehearsal separately. Reject conflicting receipts at
  equal timestamps, duplicate service references, failed rehearsals
  presented as success and a passing rehearsal with unresolved gaps.
  A pending operation, rotation or changed checkpoint is a gap even in a
  context without infrastructure that must survive in place.

- **STATE-61** Bootwright MUST NOT show a recovery point as rehearsed
  unless the evidence of `recovery backup --evidence` records a passing
  `rehearsal` of that exact point with no unresolved gaps. Bootwright MUST
  show that record as the operator's attestation, never as proof that the
  rehearsal was isolated.

The operator rehearses loss on an isolated blank controller without
connectivity to the production targets, with only the independent
archive, keys and declared external backups. The rehearsal tests the
complete deployment, restored identities, a known data sample, service
access, release versions and a later change through each active owner:
a scoped blueprint edit for infrastructure and a Git-only merge for
transferred content. With no published dependencies it verifies recovery
without any remote Git call. The operator records the elapsed time, the
latest recovered change and the failures, for the point actually tested.

### Controller review

Before restoring, use `recovery inspect --from-file <file>` to authenticate
the archive and read its manifest. `recovery verify --from-file <file>`
also checks packaged dependencies, Git history and selected revisions in
isolation. It exits 3 for coverage gaps and retains the manifest in the
result. Neither command writes a context or tests external data restores.

After local restore, inspect `recovery status` for the activation ID, destination
and required file. The independent administrator verifies the destination
and isolates the old writer, or isolates the exercise from all production
routes. They install the controller review and keep their report outside
the restored state. The verifier owns the truth of the isolation claim. A
report digest alone proves no network condition.

- **STATE-74** Before remote observation or recovery of a restored
  context, Bootwright MUST admit the controller review
  `/etc/bootwright/recoveries/<context-id>/<point-id>.controller.json`, a
  protected evidence file as [safety](safety.md#protected-evidence-files) states, with the fields of [Controller review file](#controller-review-file)
  and at most 15 minutes between `checked` and `expires`. A missing or
  invalid file refuses before any effect (`state.recovery-incomplete`).
  Bootwright MUST bind the file's digest to the acceptance of the
  activation. Its `expires` limits admission only. Before each Git
  publication and before releasing the recovery freeze, Bootwright MUST
  recheck that the file is present with the admitted digest; it MUST NOT
  require an unexpired time then. A missing or changed file at a recheck
  MUST stop progress (`state.recovery-blocked`). The file never authorizes
  automatic unfencing, promotion or a change of owner.

After `state.recovery-blocked`, inspect any partial effects before a new
preview.

### Repository export

- **STATE-78** `recovery export-git --name <repository> --output-file <file>`
  MUST verify the recorded publication receipt and branch, then write a
  private, unencrypted Git bundle of that commit and its reachable history.
  `--synced` MUST select the last confirmed remote tip only if it descends
  from the publication. Under the recovery freeze Bootwright MUST refuse
  `--synced` and MUST require the matching selected revision. The bundle
  MUST leave out local drafts, other refs, credentials, remotes and hooks.

A repository bundle alone cannot prove service identity or authorize a
replacement of the Git service.

### Disaster recovery

- **STATE-62** After restore, or while a Git server of the context is
  [lost](../gitops/git.md#git-server-loss), Bootwright MUST require
  `recovery activate --point <point-id>` before new lifecycle effects
  (`state.recovery-required`). Use a point held by this context or
  restored from its archive. If Git alone was lost, the surviving controller
  can validate a new point from its preserved copies and effect records.
  Report actual coverage separately from independent verification. A
  successful [planned teardown](destroy.md) permits ordinary rebuild.
- **STATE-63** Before the first effect, the recovery plan MUST validate one
  coherent set of effective requests, child revisions and recoverable
  dependencies. Check the dependency graph, compatibility, release paths,
  keys, artifact availability and data references together. List stale or
  missing evidence, later observed changes, unapplied merges and the actual
  exposure since each last verified copy. Report unknown gaps explicitly.
  Require acceptance of the selected set and its losses. For `recovery
  activate --point`, validate the entire point and include all required
  dependencies. Keep the recovery requirement for unresolved targets. A
  missing required component or inconsistent set refuses recovery
  (`state.recovery-incomplete`).
- **STATE-73** Bootwright MUST set the recovery freeze of a context when a
  restore activates it and when one of its Git servers becomes
  [lost](../gitops/git.md#git-server-loss). Under the freeze Bootwright
  MUST refuse every new lifecycle effect except those of `recovery activate
  --point` (`state.recovery-required`), MUST keep the restored roots and
  children pinned (STATE-64) and MUST skip the remote reads of `recovery
  backup` (STATE-50). Only `recovery activate --point`, after it has
  verified the selected point and released both levels under STATE-64,
  MUST release the freeze. No age, timeout, gone process, consent or other
  command releases it. The freeze is not a [hold](safety.md).
- **STATE-64** Bootwright MUST preserve pinned recovery revisions for the
  affected roots and children through verification. Compare against newer
  branches before enabling automatic reconciliation. Keep them pinned if
  they differ. A held transfer leaves recovery unfinished. Show the original
  operation id and the affected children. After restoring authority, either
  reconcile the branches through review and repeat `recovery activate --point` with
  the same point. An ordinary operation cannot bypass the recovery freeze.
  Verify the chosen commits and obtain [consent](safety.md) before releasing
  either level. Keep pending blueprint changes separate until approved.
  Preserve healthy surviving children under Git.
- **STATE-65** Bootwright MUST follow the applicable recovery path below.
  Reobserve ownership before any effect and refuse to overwrite a live
  newer identity or data set. Restore or reconnect data through its vendor
  before releasing consumers. Report gaps per service and block any
  consumer whose required recovery remains unproved.

| What failed | Recovery steps |
| --- | --- |
| Controller | Fence its previous instance. Restore the context. Verify surviving native identities and Git heads. Preserve transferred resources and prove credentials before use. |
| Git service | For external Git wait for the operator to restore it and reverify identity and access. For managed Git prove loss and fence the former writer before replacement. Bootstrap its dependencies from the selected copies. Restore repository history and access rules, renew invalid tokens and verify authenticated access by every surviving engine before releasing reconciliation. |
| Both | Combine the preceding paths from independent material. Verify each required external service and key can be reached without the lost platform. |
| Network only | Follow the [outage rules](apply.md). A timeout cannot promote another writer. |

For controller loss alone, `verifyInPlace` in a backup lists the objects
that require live verification. The `selected` commits come from a completed
apply of the whole graph. Archived branch heads may contain newer drafts.
Keep those drafts separate while verifying the selected commits. Match each `backups[].service` to the full `Kind/name`
of a managed Git server, Ceph cluster or OpenShift cluster. These references
describe the external copies. They do not establish that the data survived.
A successful check leaves the running resources and Git branches in place.
Report a missing service or changed native receipt as `state.recovery-incomplete`.
Do not authorize a new installation through this path.

For simultaneous loss, restore each managed Git service’s metadata and
secrets through its vendor procedure and verify a data sample. Keep the former writers fenced
and both levels of reconciliation suspended. The policy administrator
may then supply the recovery pass file and normal
[publication reviews](../gitops/compatibility.md#review-file) with the
actual project IDs and an empty base for each lost branch.

- **STATE-75** Before the one create-only pass of `recovery activate
  --point` after simultaneous loss, Bootwright MUST admit
  `/etc/bootwright/recoveries/<context-id>/<point-id>.json`, a protected
  evidence file as [safety](safety.md#protected-evidence-files) states,
  with the fields of [Recovery pass file](#recovery-pass-file) and at most
  15 minutes between `checked` and `expires`. A missing or invalid file
  refuses before any effect (`state.recovery-incomplete`). The pass MUST
  check every repository before writing, record the approved intent and
  create only missing managed branches under an empty lease. Existing
  branches MUST match the selected revision. A retry MUST observe every
  branch again. A missing external branch, changed project, advanced
  branch or unreachable server MUST stop the pass (`state.recovery-blocked`).
  Later rechecks require the admitted digest, not an unexpired time.

After the pass, the administrator removes the temporary file. The operator
repeats recovery to verify all surviving effects and engine access before
the recovery freeze is released.

Git history restores tracked content. Accounts, review history, service
secrets and other metadata require a separate vendor backup. The
same applies to hub and workload data. With no surviving copies or keys,
a fresh installation can only start from newly supplied inputs.

### A controller without a backup

- **STATE-66** `recovery reconstruct --name <name> --from-git <url> --owner-id <id>` MUST create a
  context with the given context id and `blueprint` from the URL only
  after verified isolation of the old controller. Require an independently
  known id. Reading a mark on a candidate object cannot establish that id.
  Rests on DEC-85.
- **STATE-67** If the Git server at the URL does not answer, `recovery
  reconstruct --from-git` MUST refuse before any change
  (`git.server-required`).
  Rests on DEC-85.
- **STATE-68** `recovery reconstruct --from-git` MUST import a copy of each GitOps
  repository that the head of `blueprint` declares and whose server answers.
  Rests on DEC-85.
- **STATE-69** The `trust` effect of `recovery reconstruct --from-git` MUST name the
  context id and show the proof of isolation. Consent MUST NOT substitute
  for that proof.
  Rests on DEC-85.
- **STATE-70** After `recovery reconstruct --from-git`, the context MUST have an empty
  keyring, no records, no operations and no host-key trust.
  Rests on DEC-85.

- **STATE-76** Before `recovery reconstruct --from-git` makes any change,
  Bootwright MUST admit `/etc/bootwright/reconstruction/<context-id>.json`,
  a protected evidence file as [safety](safety.md#protected-evidence-files) states, with the fields of [Reconstruction file](#reconstruction-file),
  at most 15 minutes between `checked` and `expires`, and a `context` equal
  to `--owner-id`. Bootwright MUST read the short-lived read credential of
  each listed repository from standard input at run time, in the form of
  [Reconstruction credentials](#reconstruction-credentials), use it only for
  that repository's `url`, and never store it in the keyring, the records,
  a copy, a Git configuration or the output. The received blueprint cannot
  choose a new destination for a credential. A missing or invalid file, or
  a missing, duplicate or unlisted credential, refuses before any change
  (`state.recovery-incomplete`).
  Rests on DEC-85.

For the DEC-85 rehearsal a controller administrator writes the file after
verifying that the old controller is isolated, and issues one read-only
credential per project. The administrator's attestation is a trust input.
Bootwright does not perform the fencing.

Preview with `--dry-run` and repeat from a terminal to confirm the exact
commits. No credential, server access grant, native ownership record or
publication receipt is imported. An unavailable layer is reported separately.
Import missing layers with `git import` once their server answers and
their identity and access have been proved.

| Thing | Without a backup |
| --- | --- |
| A thing with an owner mark | Eligible for verified take-back under [safety](safety.md), with its native id and proof of provenance. |
| An OpenShift cluster | Verify the mark and identity. Bootwright has no identity on it until the operator stores a saved administrator kubeconfig with `secret set --of OpenShiftCluster/<name>`. Until then it stays `unknown`. |
| A system that Bootwright installed on a physical machine | Reached only with the saved lifecycle key pair (`secret set`) and after `machine trust`. Without the key it stays `unknown`. The operator proves loss or fences the original before a separately authorized replacement. |
| A Ceph cluster | Verify the mark and identity. Bootwright reaches it through its hosts, as in the row above. The operator stores its saved admin keyring with `secret set --of CephCluster/<name>`. |
| A thing that cannot carry a mark (a registration, a Ceph user) | `foreign`: its object is blocked, and Bootwright never removes it. A person removes it with the vendor tool; then `apply` creates it again. |
| Secret values | Set again with `secret set`. A value that running things already use must be the saved one. Otherwise `secret generate` makes a new value, which takes effect by the change class of its field ([plan](plan.md)). |
| Hardware identities | Read again by `machine discover`. |
| Intents of effects that cannot be observed | Lost. Without evidence their effects stay `unknown`. |
| Local commits that the server never got, the marks, the operations | Lost. |

## Scenarios

### STATE-S1 A first context and a change of the input

Proves: STATE-1, STATE-5, STATE-8, STATE-11, STATE-12.

- Given a controller where `controller install` has run and no context exists
- When the operator runs `bootwright context init --name cloud-platform --from-dir ./input-files --default`
- Then this account selects the new context
- And the context gets a new `ctx-` id, and `blueprint` has one commit whose tree equals the folder
- When the operator edits `addon-bindings/load-balancer.yaml` and runs `bootwright git update --from-dir ./input-files`
- Then Bootwright shows `~ AddonBinding load-balancer`, asks once, and makes one commit
- And no Git server is contacted, because `blueprint` is not published yet

### STATE-S2 A change while the Git server is down

Proves: STATE-19, STATE-20.

- Given a published `blueprint`, and `hub-east`, which runs the Git server, is unreachable
- When the operator runs `bootwright git update --from-dir ./input-files`
- Then the command refuses with `git.server-required`, and the copy is unchanged
- When the operator runs the same command with `--local`
- Then the commit is made in the copy only, and no Git server is contacted

### STATE-S3 Status after a failed apply

Proves: STATE-23, STATE-24, STATE-35, STATE-37, STATE-38.

- Given an `apply` `op-41` where the `data-foundation` add-on run on `hub-east` failed
- When the operator runs `bootwright status`
- Then it shows `op-41` as failed, the failed and blocked objects, and `bootwright logs --operation op-41` as the next command
- And the applied mark of `blueprint` has not moved, so the pinned commit counts as a commit since the mark
- And `status` neither contacts the Git server nor observes `hub-east`

### STATE-S4 Restore on a new controller

Proves: STATE-2, STATE-50, STATE-55, STATE-56, STATE-57.

- Given a backup of `cloud-platform` written after `op-40`, and a lost controller
- When the operator runs `bootwright recovery restore --from-file cloud-platform.bwbackup` on a new controller after `controller install`
- Then Bootwright shows the `trust` effect, which states that the old controller is retired, and asks for its acceptance id
- And the context has the same context id, and the catalog gains the packages that the bindings name
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then Bootwright observes every step before any effect
- And offers to take back only marked objects from `op-41` whose native
  identity and provenance it verified

### STATE-S5 A lost controller without a backup

Proves: STATE-66, STATE-68, STATE-69, STATE-70.

- Given a lost controller, no backup, a Git server that answers and the
  context id saved independently of the platform
- And the operator can prove the old controller is isolated
- When the operator runs `bootwright recovery reconstruct --name cloud-platform --from-git https://git.example.test/platform/blueprint.git --owner-id ctx-5d0c3e9a1f7b4c2e8a6d0b9f3e1c7a24`
- Then Bootwright shows the isolation evidence and requests `trust` consent
- After acceptance the context has that id, an empty keyring and copies of
  `blueprint` and of the five layers
- When the operator runs `bootwright apply --dry-run`
- Then `ocp-east` stays `unknown` and is ineligible for take-back
- When the operator restores the saved administrator kubeconfig and repeats
  the preview, only verified marks, native ids and provenance allow the plan
  to propose a separate `trust` effect for take-back

### STATE-S6 Deleting a context that still owns things

Proves: STATE-45, STATE-49.

- Given the context `cloud-platform` with records of `ceph-stretch` and its Machines
- When the operator runs `bootwright context delete --name cloud-platform`
- Then the command refuses with `destroy.in-use` and names the objects
- And nothing on the Git server, in the catalog or on a native object changes

### STATE-S7 A pending change during a disaster

Proves: STATE-40, STATE-28, STATE-60, STATE-62, STATE-63, STATE-64, STATE-65.

- Given a verified independent copy with a merged but unapplied upgrade
  and one cluster whose Git child reached a later revision than its peer
- When the operator restores it to a clean controller after both services
  were lost
- Then ordinary `apply` refuses with `state.recovery-required`
- And `bootwright recovery activate --point <point-id> --dry-run` lists the pending
  upgrade, per-child revisions, last verified copy time and data gaps
- And no upgrade runs and no restored root follows a newer branch
- And a missing required image refuses recovery before any effect

### STATE-S8 An interrupted backup after rotation

Proves: STATE-50, STATE-53, STATE-29, STATE-61.

- Given a tested point, a rotated credential and a later Git change
- When the new backup fails before publication
- Then the tested point remains readable, the rehearsal still names that
  point and `status` lists both changes as outstanding

### STATE-S9 The deployment branch moves during recovery

Proves: STATE-56, STATE-62, STATE-63, STATE-64.

- Given `recovery activate --point <point-id>` stopped after pinning a root and child
- When the deployment branch advances and the operator retries that point
- Then both pins hold, the transfer stays open and the original operation
  id and pending changes appear. Neither branch nor `blueprint` changes.
- After branch review and repair, the operator retries and approves release
- Then [hand-off](../gitops/engine.md) verifies both levels on the approved commits

### STATE-S10 Preload content for the first install

Proves: STATE-8, STATE-15, STATE-21, STATE-71.

- Given an unpublished platform layer and a local blueprint
- When the operator loads a reviewed application folder through a local update
- Then the first plan names that commit, keeps the application files and
  blocks a conflicting generated file before publication

### STATE-S11 Restored authority expires

Proves: STATE-55, STATE-57, STATE-63.

- Restore an archive twice in isolation. The first activation's review
  cannot authorize the second. A wrong destination or a future check fails.
- Remove the approval between preview and acceptance. Recovery stays frozen.
  A new review requires a new acceptance. A direct session stays blocked.

### STATE-S12 A branch moves during capture

Proves: STATE-50, STATE-60.

- Given a completed application and published head at the selected commit
- When the child is unhealthy or the branch differs on the second read
- Then preserve a local archive with a gap for the affected route
- And omit `gitOpsCheckedAt` and refuse a passing rehearsal for that point.

### STATE-S13 A folder made from an older head

Proves: STATE-16, STATE-77.

- Given a published `blueprint` that the operator cloned at `c1` into `./draft`
- And a merged commit `c2` on the server changes `addon-bindings/load-balancer.yaml`
- When the operator edits `machines/srv-01.yaml` in `./draft` and runs `bootwright git update --from-dir ./draft`
- Then sync back brings `c2`, and the command refuses with `state.base-moved` and names `addon-bindings/load-balancer.yaml`
- And the copy has no new commit and nothing is pushed
- When the operator clones `c2`, repeats the edit and runs the command again
- Then Bootwright commits only the change to `machines/srv-01.yaml`

### STATE-S14 A recovery outlasts its controller review

Proves: STATE-73, STATE-74.

- Given a restored context under the recovery freeze and a controller review admitted at acceptance
- When `bootwright recovery activate --point <point-id>` reaches its first Git publication 40 minutes later
- Then the recheck accepts the same file although its `expires` has passed
- When the administrator replaces the file before the next publication
- Then the activation stops with `state.recovery-blocked`, and the freeze stays in place
- And `bootwright apply` refuses with `state.recovery-required`

### STATE-S15 Reconstruction credentials stay out of storage

Proves: STATE-70, STATE-76.

- Given an isolated old controller and a reconstruction file that lists `blueprint` and two layers
- When the file also holds a `password` member
- Then `bootwright recovery reconstruct` refuses with `state.recovery-incomplete` before any change
- When the operator removes it and pipes credentials for `blueprint` and one layer only to `--dry-run`
- Then the preview refuses with `state.recovery-incomplete` and names the other layer
- When the operator types one read credential per repository at the terminal prompts
- Then the copies are imported, and the keyring, the records and the copies hold no credential

### STATE-S16 Two applies publish records at once

Proves: STATE-29, STATE-72.

- Given two `apply` operations on disjoint objects of one context
- When both finish a step at the same moment
- Then one publication wins the predecessor digest, and the other reads the new records and publishes on them
- And neither operation waits for the other to end, and no record is lost

### STATE-S17 A newer folder does not vouch for an older one

Proves: STATE-77.

- Given a published `blueprint` that the operator cloned at `c1` into `./first`
- And a merged commit `c2` on the server changes `shared.yaml`
- When the operator runs `bootwright git sync` and clones `c2` into `./second`
- And edits `infra-basic.yaml` in `./first` and runs `bootwright git update --from-dir ./first`
- Then the command checks `./first` against `c1`, refuses with `state.base-moved` and names `shared.yaml`
- And nothing is pushed, so `c2` is not reverted
- When the operator copies `./first` to `./third` and runs the command on `./third`
- Then the command refuses with `state.base-moved` because no base is recorded for `./third`

### STATE-S18 A context name supplied as a repository

Proves: STATE-8, STATE-13, STATE-15, STATE-71.

- Given a context `lab` initialized from `./draft` with a GitOps repository `apps`
- When the operator runs `git update --context lab --name lab --from-dir ./draft` with or without `--local`
- Then Bootwright reports `state.unknown-repository` and changes no copy
- And `git update --context lab --from-dir ./draft` makes no new commit
- And updating `--name apps` still requires `--local`

### STATE-S19 Deleting an unused context after hardware control

Proves: STATE-45, STATE-47, STATE-49, SAFETY-13, DESTROY-3.

- Given a BMC restart reserved a Machine before installation
- When the operator runs `destroy --all`, there is no installation to remove
- Then `context delete --dry-run` lists the reservation and leaves it held
- And approved deletion releases it without touching the host or another context
- If the Machine becomes claimed before deletion, the command refuses with
  `destroy.in-use` and retains the claim

### STATE-S20 Read the output of a failed installation

Proves: STATE-79, STATE-80.

- Given `op-41` failed while the playbook of `OpenShiftCluster/ocp-east`
  installed it, and the installer's progress went to the play's output
- When the operator runs
  `bootwright logs --context cloud-platform --raw --step OpenShiftCluster/ocp-east/install`
- Then the output of the step's last attempt in `op-41` is printed, each
  line escaped, with lent values shown as `[redacted]`
- And the step's record names the file under `operations/op-41/`
- And with `--follow -o json` during a later run, each new line arrives as
  one JSON object, then the document
- And `--attempt 2` for an attempt that ran no playbook refuses with
  `state.no-output`

### STATE-S21 Reaching a built cluster

Proves: STATE-81, STATE-82, OPENSHIFT-61, CEPH-80.

- Given `ocp-east` and `ceph-stretch` are built and verified
- When the operator runs `bootwright get --kind OpenShiftCluster --name ocp-east --detailed`
- Then the block lists the `api`, `apiInternal` and `console` URLs, each node
  with its role, and the `kubeadmin` login with the Secret that holds it
- When the operator runs `bootwright get --kind CephCluster --name ceph-stretch -o yaml`
- Then the `access` member lists the dashboard URL with its certificate
  SHA-256 and whether it answered, each monitor, the administrator command
  prefix and the Secret of each login
- And no value of a password, key or token appears in either output

### STATE-S22 Abandoning a context that another build wrote

Proves: STATE-83, STATE-84.

- Given the context `lab` whose records another build wrote, and a claim
  on the Machine `srv-01`
- When the operator runs `bootwright context delete --name lab`
- Then the command refuses with `state.store-format` and reads no record
- When the operator runs `bootwright context delete --name lab --abandon --dry-run`
- Then the `data-loss` effect lists the claim on `srv-01` and the
  repository copies, and names the records as unreadable
- While an operation of `lab` holds its lock, the same command refuses with
  `safety.object-busy`
- After the operator types the acceptance id at the question, the context
  directory and the claim are gone, and nothing on a Git server, in the
  catalog or on a native object changes

### STATE-S23 A claim ledger with a field of another build

Proves: STATE-86.

- Given a context that declares a physical Machine, and a hardware claim
  ledger in which one claim holds a field that this build does not define
- When the operator runs `bootwright apply`
- Then the command refuses with `state.store-format` before its first effect
  and names the ledger
- And the bytes of the ledger are unchanged

### STATE-S24 A deletion that was killed

Proves: STATE-87, STATE-88.

- Given a `bootwright context delete --name lab` that was killed while it
  removed the folder of the context
- Then the name `lab` no longer resolves, whichever file the kill came at
- And no sync timer, `SessionAccessPolicy` or reservation of `lab` remains
- When the operator runs `bootwright context delete --name lab` again
- Then the command first removes what the earlier deletion left, and neither
  the keyring nor its key remains on the controller
- And it then answers `cli.no-context`, because `lab` no longer exists
- When the kill comes instead before the name stops resolving, `lab` still
  resolves and the same command deletes it

### STATE-S25 A write that was killed

Proves: STATE-85, STATE-87.

- Given no context, and a `bootwright catalog addon add` that was killed
  while it copied the package into the catalog
- When the operator runs `bootwright controller uninstall --dry-run`
- Then the partly written package does not refuse the command
- When the operator runs `bootwright catalog addon add` for the same package
- Then the command first removes the partly written package and then adds
  the package
- And it leaves in place the partly written package of a `bootwright catalog
  addon add` that still runs

### STATE-S26 Records that disagree

Proves: STATE-27.

- Given a context whose current records differ from the operation snapshot
  that they name
- When the operator runs `bootwright status`
- Then the command reports `state.records-damaged`, names both files and
  changes neither

### STATE-S27 Abandoning a context beside an unreadable claim ledger

Proves: STATE-84.

- Given a readable context `lab` and a hardware claim ledger that this build
  cannot decode
- When the operator runs `bootwright context delete --name lab --abandon`
  and accepts its `data-loss` effect
- Then the preview names the claim ledger as a part it cannot read
- And the context is given up while the bytes of the ledger are unchanged
- And `bootwright controller uninstall --discard-unreadable --dry-run` then
  lists the ledger for discarding instead of refusing

### STATE-S28 Why a step stopped

Proves: STATE-90, STATE-79, STATE-80.

- Given `op-42` in which the observation of `AddonBinding/patch` on
  `Machine/node` before its effect reported `secrets.login-refused`
- When the operator runs `bootwright operation show --id op-42`
- Then the step shows `failed`, the code `secrets.login-refused`, the
  observation's note and the next command `bootwright operation resume`
- Given instead that the step's playbook ran and failed
- Then the step shows `unknown` unless the observation after the attempt
  proved it stopped, with the playbook's bounded cause, and
  `bootwright logs --raw --step <step>` prints the play's output
- And a step that needs the stopped step stays `blocked` with no cause

## Diagnostics

`git.diverged`, `git.server-required` and `destroy.in-use` are listed in
[git](../gitops/git.md) and [destroy](destroy.md).

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.selection-failed` | blocked | STATE-5 | Check controller storage and account access, verify the id with `context list` and retry `context use --name <name>`. |
| `state.context-exists` | refused | STATE-3, STATE-58 | For `context init`, choose another name; if the context id is the same, the context already lives on this controller: use it. For `recovery restore`, delete the other context first, or run it with `--replace` when the context ids are equal. |
| `state.unknown-repository` | refused | STATE-15 | Use `--context` to select the context. Omit `--name` for the blueprint or choose a repository from `bootwright git list`. |
| `state.local-required` | refused | STATE-15 | Use the Git server for published changes. To initialize or edit the local copy, preview with `--local --dry-run`. |
| `state.recovery-required` | refused | STATE-62, STATE-73 | Run `bootwright status`, obtain the [controller review](#controller-review) after restore and preview `bootwright recovery activate --point <point-id> --dry-run`. |
| `state.recovery-incomplete` | refused | STATE-60, STATE-63, STATE-74, STATE-75, STATE-76 | Correct the evidence, restore the missing material or select a complete point, then retry the named command. |
| `state.recovery-blocked` | blocked | STATE-74, STATE-75: a recheck after effects found the evidence file missing or changed, or a branch moved. | Inspect the partial effects with `bootwright recovery status`, restore the admitted file or obtain a new review, then preview `bootwright recovery activate --point <point-id> --dry-run` again. |
| `state.base-moved` | refused | STATE-77 | Make a fresh folder with `bootwright git clone`, apply your edits to it and run the same command again. If the recorded base is wrong, name the commit the folder was made from with `--base <commit>`. |
| `state.backup-unreadable` | refused | STATE-54 | Give the right passphrase, or use a backup file that this Bootwright build can read. |
| `state.no-output` | refused | STATE-80 | Run `bootwright operation show --id <operation-id>` to find the step's attempts, then name an operation and attempt that ran a playbook. An effect that ran no playbook keeps no output. |
| `state.store-format` | refused | STATE-83, STATE-86: the records, an operation snapshot, the pending intent, the keyring or the hardware claim ledger carries another format, none or an unknown field. | Use the build that wrote it. When the records or the keyring of a context carry another format or none, preview `bootwright context delete --name <name> --abandon --dry-run` to give that context up. To remove Bootwright with records or a claim ledger that it cannot read, preview `bootwright controller uninstall --discard-unreadable --dry-run`. |
| `state.records-damaged` | blocked | STATE-27: the current records, their operation snapshot or the pending intent cannot be decoded for a reason other than those of STATE-83, or disagree. | Keep the named files. To give the context up, preview `bootwright context delete --name <name> --abandon --dry-run`. To rebuild it, restore a verified backup on a blank controller with `bootwright recovery restore --from-file <f>`. To remove Bootwright with it, preview `bootwright controller uninstall --discard-unreadable --dry-run`. |
| `state.claims-damaged` | blocked | STATE-89: the hardware claim ledger cannot be read or decoded for a reason other than its format. | Keep the named file. To give a context up beside it, preview `bootwright context delete --name <name> --abandon --dry-run`. To remove Bootwright with it, preview `bootwright controller uninstall --discard-unreadable --dry-run`. |
| `state.backup-due` | note | STATE-53 | Run `bootwright recovery backup --output-file <f>` and store the file away from the controller. |

## Fields

### Access facts

Each fact is `{name, value, detail, fingerprint, secret}`. Only `name` and
`value` are always present. `fingerprint` is the SHA-256 of a public
certificate. `secret` is the name of the Secret that holds the login, never a
value. The owner of each name is the kind's spec.

| Object | `name` | `value` | `detail` | `fingerprint` | `secret` |
| --- | --- | --- | --- | --- | --- |
| `OpenShiftCluster` | `api`, `apiInternal`, `console` | URL | | | |
| `OpenShiftCluster` | `node` | node host name | `controlPlane`, `worker` or `infra` | | |
| `OpenShiftCluster` | `login` | `kubeadmin` | the produced part, `kubeadmin-password` | | the object that produced it, `OpenShiftCluster/<name>` |
| `CephCluster` | `dashboard` | URL | `reachable` or `unreachable` | leaf certificate | `spec.access.dashboard.adminRef` |
| `CephCluster` | `monitor` | monitor address | host the monitor runs on | | |
| `CephCluster` | `adminCommand` | prefix of `cluster exec` that runs `ceph` as the administrator | | | |
| `CephCluster` | `monitoring` | management gateway URL | `reachable` or `unreachable` | leaf certificate | `spec.access.monitoringRef` |
| `CephObjectGateway` | `objectGateway` | endpoint URL | `reachable` or `unreachable` | leaf certificate | |
| `CephNFSExport` | `nfs` | `nfs://` endpoint of its service | the service | | |

### Status

| View | Evidence |
| --- | --- |
| Desired | Local heads, last fetched heads, fetch failures and pending differences. |
| Applied | Per-target and per-child evidence from STATE-28, including partial work. |
| Recoverable | Point id, copied and verified times, last rehearsal and result, missing coverage and changes since the last verified independent copy. |

### Recovery selection

A completed full apply retains the selected commits, credential pins,
operation evidence and a digest of the observed generation records.
A full pass with no resource changes can advance the selection after
a second observation, through records publication (STATE-72). A scoped command preserves it.
The manifest distinguishes `verifiedAt` for the completed operation,
`capturedAt` for local capture and `gitOpsCheckedAt` for successful
observation of the published revisions. Omit the last field if there
are no publications or verification failed. A verified copy preserves
the original point's gaps. Retrieval alone cannot clear them.
An interrupted operation, changed receipts, a pending replacement or
incomplete rotation leaves a coverage gap. Preserve the previous
independent archive until a new one is verified. Restoring Git alone
cannot restore controller credentials, native ownership or application data.

### Recovery manifest

| Manifest section | Required evidence and archive content |
| --- | --- |
| Identity | Unique point id, snapshot time, context name and id, trust and hardware records, native identities and ownership proofs. |
| Intent | Full Git objects and refs including pinned commits. Keep desired heads separate from effective blueprint requests and observed child revisions. |
| Effects | Unfinished operations with pins and attempt history, hand-offs, seeded paths, dispositions, generated outputs and completed release transitions. Store credential values only in the encrypted keyring. |
| Dependencies | Exact packages and identities, artifact and release identities, [member selections and digests](../trust/trust.md), tool versions, independent retrieval locations and access requirements. |
| Secrets | Keyring and key, required versions, expiry and rotation status. Exclude the archive passphrase. |
| Data | External backup references, covered services, recovery times and known gaps for Git service metadata, hub state, storage and workloads. |

### Controller review file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `pointId`, `activationId`, `controller` | The point, the activation and the destination controller that `recovery status` shows. |
| `mode` | `fenced` or `isolated-rehearsal`. |
| `evidenceSHA256` | SHA-256 of the independent isolation report, kept outside the restored state. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. `checked` is not before the activation. |

### Recovery pass file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `pointId` | The selected point. |
| `selected` | The selected commit of each repository. |
| `lossConfirmed`, `writersFenced`, `reconciliationHeld`, `independentCopyVerified`, `vendorRestoreVerified` | Each true. |
| `backups` | Map of each managed `GitServer` identity to its backup reference. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. |

### Reconstruction file

| Field | Required value |
| --- | --- |
| `context` | The independently known context id. |
| `name` | The name of the new context. |
| `isolationProof` | The identifier of the external fencing receipt. |
| `repositories.<name>.url`, `.branch`, `.commit` | The independently verified read grant of each repository, by repository name. |
| `repositories.<name>.ca` | Optional PEM bundle that verifies the server. |
| `checked`, `expires` | RFC 3339 UTC times at most 15 minutes apart. |

The file holds no username, password or token. A `username`, `password`
or other unknown member makes the file invalid.

### Reconstruction credentials

Standard input carries one read credential for each repository that the
[Reconstruction file](#reconstruction-file) lists, and nothing else.

| Input | Form |
| --- | --- |
| A terminal | One hidden prompt per listed repository, in name order. The answer is `<username>:<password>`. |
| A pipe | One line per listed repository, in any order: `<repository> <username>:<password>`. |

The username is the text before the first colon and holds no colon; the
password is the rest of the line and is not empty. A pipe is read whole,
at most 64 KiB, before any fetch.

### Backup evidence file

| Field | Meaning |
| --- | --- |
| `backups[]` | External `service`, `reference`, `capturedAt` and `location` for the new snapshot. |
| `copy` | Receipt for an earlier archive with `pointId`, `location`, `copiedAt`, `verifiedAt` and an independently retrieved archive `file`. Bootwright compares the bytes with the recorded identity and verifies decryption. |
| `rehearsal` | Earlier `pointId`, `testedAt`, `durationSeconds`, `result` (`passed` or `failed`), `lastRecoveredChange` and `gaps`. |

Times are UTC timestamps. Locations and references are credential-free.
Each section is optional. The file path identifies a local read source,
never an instruction to upload or run anything. A receipt supplied later
cannot certify the archive being written now.
