# State

A context records what the operator requested, what actually ran and what
can be recovered. A Git head alone answers only the first question.

- **Area:** `state` (rules `STATE-n`, codes `state.*`)
- **Owns:** context identity, `foundation`, marks, records, operations,
  `status`, `logs`, `get`, backup, restore and recovery points
- **Related:** [plan](plan.md), [apply](apply.md), [safety](safety.md),
  [compatibility](../gitops/compatibility.md), [output](../cli/output.md)

## Scope

[Plan](plan.md) owns steps, [safety](safety.md) owns identity and holds,
[Git](../gitops/git.md) owns synchronization and publication, and
[secrets](../trust/secrets.md) owns credentials. [Destroy](destroy.md)
defines retirement. [CLI](../cli/cli.md) defines flags and consent.

## Model

A context isolates one environment on a controller. Its name is a DNS label
unique on that controller. Its id identifies it across restores. The catalog
and physical machine claims are shared across contexts. The
[manifest](#fields) lists what a context keeps for recovery.

## Rules

### The context

- **STATE-1** When `context init` runs without `--from-git`, Bootwright MUST
  make a new random context id of `ctx-` and 32 lower-case hex digits.
- **STATE-2** Bootwright MUST keep the context id of a context unchanged for
  the whole life of the context, `context backup` and `context restore`
  included.
- **STATE-3** If a context with the same name or the same context id already
  exists on the controller, Bootwright MUST refuse `context init`, and
  `context restore` without `--replace`, before any change
  (`state.context-exists`).
- **STATE-4** Bootwright MUST NOT write the records or the operations to a Git
  repository.

The context id, keyring and host-key trust stay outside Git. Keep a separate
record of the id. Reusing a name alone grants no access.

- **STATE-5** `context use` MUST set the current context for the operator's
  own account and MUST NOT change the current context of another account.
- **STATE-6** `context list` MUST show each context of the controller with
  its name, its context id, whether it is the current context of the
  operator's account, and whether its keyring and copies can be read.
- **STATE-7** If Bootwright cannot read the keyring or a copy of one context,
  it MUST NOT refuse a command of another context for that reason.

### `foundation` and its commits

- **STATE-8** When `context init` runs with `--from-dir`, Bootwright MUST
  create `foundation` with one commit whose tree equals the folder.
- **STATE-9** When `context init` runs without `--from-dir` and without
  `--from-git`, Bootwright MUST create `foundation` with one commit that holds
  no file.
- **STATE-10** `context init` MUST NOT validate the input files. `validate` and
  the lifecycle commands judge them ([input](input.md)).
- **STATE-11** When `context update --from-dir` runs, Bootwright MUST make the
  tree of the copy equal to the folder, as one commit on its branch.
- **STATE-12** Before it commits, `context update` MUST show the objects that
  the commit adds, changes and removes, compared object by object.
- **STATE-13** If the folder's tree equals the head of the copy, `context
  update` MUST end without a commit and say that nothing changed.
- **STATE-14** `context update` MUST record the operator's local account as
  the author of the commit, and `--message` as its message when given.

A comment-only commit changes the tree without changing an object.

- **STATE-15** If `--repository` names a GitOps repository and `--local` is
  not given, `context update` MUST refuse before any change
  (`state.local-required`).

Use the Git server to edit active GitOps layers.

- **STATE-16** While `foundation` is published and `--local` is not given,
  `context update` MUST sync back `foundation` first and make its commit on
  the synced head.
- **STATE-17** If that sync back finds `foundation` `diverged`, `context
  update` MUST refuse before any change (`git.diverged`).
- **STATE-18** While `foundation` is published and `--local` is not given,
  `context update` MUST push its commit to the Git server before it ends.
- **STATE-19** If the Git server does not answer, or refuses the push,
  `context update` MUST leave the copy unchanged and refuse
  (`git.server-required`).
- **STATE-20** Where `--local` is given, `context update` MUST commit to the
  copy only and MUST NOT contact the Git server.

A local commit makes the copy `ahead`. Review and publish it against a
fresh server head before using it for new work ([Git](../gitops/git.md)).
A local edit during an outage is a proposal only.

- **STATE-21** Bootwright MUST NOT publish `foundation` while no
  `GitRepository` named `foundation` is declared.
- **STATE-22** Bootwright MUST NOT make a commit in `foundation` except
  through `context init` and `context update`.

A merge into `foundation` waits for an explicit `apply`. Reverting a commit
requests a change subject to the same safety checks.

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

- **STATE-27** If Bootwright cannot read a record, it MUST treat the step as
  `unknown` until an observation answers.

- **STATE-28** Bootwright MUST preserve per target the effective request
  and its `foundation` commit for each completed step, including partial
  and scoped operations. For a transferred child, preserve the observed
  Git revision, identity, sync and readiness result and observation time.
  A missing record never proves absence, hand-off or authorization.
- **STATE-29** Bootwright MUST publish each durable transition atomically.
  Interrupted writes leave the prior complete state or the new complete
  state. Recovery observes any unresolved intent before more effects.
  Retain only version ids for Secret values in records.

[Plan](plan.md) owns effect records and [destroy](destroy.md) their removal.

### Operations and logs

- **STATE-30** Bootwright MUST give every operation an id that is unique in
  its context.
- **STATE-31** Bootwright MUST record for each operation its command, the
  local account that ran it (the invoking account under `sudo`), its scope
  and flags, the commits it pinned, its acceptance id when it had one, its
  start and end times, and the outcome of each object.
- **STATE-32** Bootwright MUST write the log of each operation while the
  operation runs.
- **STATE-33** Bootwright MUST NOT read a log to make a decision, so a lost
  log changes no outcome.
- **STATE-34** Bootwright MUST keep every operation record until the context
  is deleted.

Several operations of one context may run at the same time on different
objects ([safety](safety.md)). Each has its own id and its own log. A log never
holds a secret value (`SECRETS-1`).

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
- **STATE-40** `status` MUST show the time of the last `context backup`, and
  the changes known since then, and the [status views](#fields). Use `unknown`
  when evidence is unavailable. Label every cached observation with its time.

- **STATE-41** `logs` MUST print the log of the operation that `--operation`
  names, or of the most recent operation when the flag is absent.
- **STATE-42** Where `--follow` is given, `logs` MUST keep printing the log
  of a running operation until that operation ends.
- **STATE-43** `get` MUST list the selected objects of the kind from the head
  of the copy of `foundation`, each with its outcome from the records.
- **STATE-44** Where `-o yaml` is given, `get` MUST print each declared
  object with what Bootwright recorded about it: its outcome, its native ids
  and the last operation that acted on it.

A selector of `get` that matches nothing gives an empty list. To compare the
records with the world, the operator uses `diff --observe` ([plan](plan.md)).
`get --kind Secret` never shows a value.

### Deleting a context

- **STATE-45** If a context still has a record of a native object that it
  owns, `context delete` MUST refuse before any change (`destroy.in-use`).
- **STATE-46** `context delete` MUST list, in its `data-loss` effect, each
  repository whose copy holds commits that the Git server lacks, a repository
  that was never published included.
- **STATE-47** When `context delete` ends, Bootwright MUST have removed the
  context's copies, keyring, records, operations, host-key trust and sync
  timer.
- **STATE-48** When `context delete` ends, Bootwright MUST have removed the
  `SessionAccessPolicy` of the context ([access](../trust/access.md)).
  Rests on DEC-95.
- **STATE-49** `context delete` MUST NOT change anything on a Git server, in
  the catalog or on a native object.

The ways out of that refusal are `destroy --all`, and `forget` for an object
that cannot be reached ([destroy](destroy.md)). A new context with the same
name inherits no session grant.

### Backup and restore

- **STATE-50** `context backup --output-file <f>` MUST write a single
  authenticated encrypted archive from a consistent snapshot. Bind the
  [manifest](#fields) to its contents. Fetch current published heads and
  observe live child revisions read-only. Report failed observations or
  missing objects as gaps. Reject a torn snapshot and preserve prior backups.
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

- **STATE-54** Before changing local state, `context restore --from-file <f>`
  MUST authenticate and verify the archive, manifest and included content.
  Refuse unreadable files, unsupported contracts and conflicting catalog
  bytes under the same package name and version (`state.backup-unreadable`).
- **STATE-55** The `trust` effect of restore MUST identify the context,
  point and replacing controller. Before acting against any target, require
  evidence the previous controller cannot act, such as verified isolation
  or revoked access. Never grant two controllers concurrent authority.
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
  `context backup --evidence <f>` accepts the [optional YAML](#fields)
  evidence alongside the required output file. Bind receipts to their
  original point. Refuse mismatched contexts, unknown points and invalid
  archive identities (`state.recovery-incomplete`).

- **STATE-61** The operator MUST rehearse loss on an isolated blank
  controller without connectivity to the production targets. Use only the
  independent archive, keys and declared external backups. Test the complete
  deployment, restored identities, a known data sample, service access,
  release versions and a subsequent Git-only change. Record elapsed time,
  the latest recovered change and failures. Report a rehearsal only for
  the point actually tested.

### Disaster recovery

- **STATE-62** After restore or confirmed loss of the managed Git authority,
  Bootwright MUST require `apply --recover <point-id>` before new lifecycle
  effects (`state.recovery-required`). Use a point held by this context or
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
  Require acceptance of the selected set and its losses. A missing required
  component or inconsistent set refuses recovery
  (`state.recovery-incomplete`).
- **STATE-64** Bootwright MUST preserve pinned recovery revisions for the
  affected roots and children through verification. Compare against newer
  branches before enabling automatic reconciliation. Keep them pinned if
  they differ. A held transfer leaves recovery unfinished. Show the original
  operation id and the affected children. After restoring authority, either
  reconcile the branches through review and repeat `apply --recover` with
  the same point, or preview and approve `apply --replan <operation>`.
  Verify the chosen commits and obtain [consent](safety.md) before releasing
  either level. Keep pending foundation changes separate until approved.
  Preserve healthy surviving children under Git.
- **STATE-65** Bootwright MUST follow the applicable recovery path below.
  Reobserve ownership before any effect and refuse to overwrite a live
  newer identity or data set. Restore or reconnect data through its vendor
  before releasing consumers. Report gaps per service and block any
  consumer whose required recovery remains unproved.

| What failed | Recovery steps |
| --- | --- |
| Controller | Fence its previous instance. Restore the context. Verify surviving native identities and Git heads. Preserve transferred resources and prove credentials before use. |
| Git service | Prove loss and fence the former writer before replacement. Bootstrap its dependencies from the selected copies. Restore repository history and access rules, renew invalid tokens and verify authenticated access by every surviving engine before releasing reconciliation. |
| Both | Combine the preceding paths from independent material. Verify each required external service and key can be reached without the lost platform. |
| Network only | Follow the [outage rules](apply.md). A timeout cannot promote another writer. |

A Git repository restores its tracked content. GitLab users, merge requests,
service secrets and other metadata require their own vendor backup. The
same applies to hub and workload data. With no surviving copies or keys,
a fresh installation can only start from newly supplied inputs.

### A controller without a backup

- **STATE-66** `context init --from-git <url> --owner-id <id>` MUST create a
  context with the given context id and `foundation` from the URL only
  after verified isolation of the old controller.
  Rests on DEC-85.
- **STATE-67** If the Git server at the URL does not answer, `context init
  --from-git` MUST refuse before any change (`git.server-required`).
  Rests on DEC-85.
- **STATE-68** `context init --from-git` MUST import a copy of each GitOps
  repository that the head of `foundation` declares and whose server answers.
  Rests on DEC-85.
- **STATE-69** The `trust` effect of `context init --from-git` MUST name the
  context id and show the proof of isolation. Consent MUST NOT substitute
  for that proof.
  Rests on DEC-85.
- **STATE-70** After `context init --from-git`, the context MUST have an empty
  keyring, no records, no operations and no host-key trust.
  Rests on DEC-85.

This attended import requires isolation of the old controller. Import
missing layers with `git repo import` once their server answers.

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

Proves: STATE-1, STATE-8, STATE-11, STATE-12.

- Given a controller where `install` has run and no context exists
- When the operator runs `bootwright context init --name cloud-platform --from-dir ./input-files`
- Then the context gets a new `ctx-` id, and `foundation` has one commit whose tree equals the folder
- When the operator edits `addon-bindings/load-balancer.yaml` and runs `bootwright context update --from-dir ./input-files`
- Then Bootwright shows `~ AddonBinding load-balancer`, asks once, and makes one commit
- And no Git server is contacted, because `foundation` is not published yet

### STATE-S2 A change while the Git server is down

Proves: STATE-19, STATE-20.

- Given a published `foundation`, and `hub-east`, which runs the Git server, is unreachable
- When the operator runs `bootwright context update --from-dir ./input-files`
- Then the command refuses with `git.server-required`, and the copy is unchanged
- When the operator runs the same command with `--local`
- Then the commit is made in the copy only, and no Git server is contacted

### STATE-S3 Status after a failed apply

Proves: STATE-23, STATE-24, STATE-35, STATE-37, STATE-38.

- Given an `apply` `op-41` where the `data-foundation` add-on run on `hub-east` failed
- When the operator runs `bootwright status`
- Then it shows `op-41` as failed, the failed and blocked objects, and `bootwright logs --operation op-41` as the next command
- And the applied mark of `foundation` has not moved, so the pinned commit counts as a commit since the mark
- And `status` neither contacts the Git server nor observes `hub-east`

### STATE-S4 Restore on a new controller

Proves: STATE-2, STATE-50, STATE-55, STATE-56, STATE-57.

- Given a backup of `cloud-platform` written after `op-40`, and a lost controller
- When the operator runs `bootwright context restore --from-file cloud-platform.bwbackup` on a new controller after `install`
- Then Bootwright shows the `trust` effect, which states that the old controller is retired, and asks for its acceptance id
- And the context has the same context id, and the catalog gains the packages that the bindings name
- When the operator runs `bootwright apply --recover <point-id>`
- Then Bootwright observes every step before any effect, and offers to take back the marked things that `op-41` created after the backup

### STATE-S5 A lost controller without a backup

Proves: STATE-66, STATE-68, STATE-70.

- Given a lost controller, no backup, a Git server that answers, and the context id read from the owner mark of `ocp-east`
- When the operator runs `bootwright context init --name cloud-platform --from-git https://git.example.test/platform/foundation.git --owner-id ctx-5d0c3e9a1f7b4c2e8a6d0b9f3e1c7a24`
- Then the context has that context id, an empty keyring, and copies of `foundation` and of the five layers
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists each marked cluster and Machine as a `trust` effect to take back, with its native id
- And `ocp-east` stays `unknown` until the operator stores its saved administrator kubeconfig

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
- And `bootwright apply --recover <point-id> --dry-run` lists the pending
  upgrade, per-child revisions, last verified copy time and data gaps
- And no upgrade runs and no restored root follows a newer branch
- And a missing required image refuses recovery before any effect

### STATE-S8 An interrupted backup after rotation

Proves: STATE-50, STATE-53, STATE-29, STATE-61.

- Given a tested point, a rotated credential and a later Git change
- When the new backup fails before publication
- Then the tested point remains readable, the rehearsal still names that
  point and `status` lists both changes as outstanding

## Diagnostics

`git.diverged`, `git.server-required` and `destroy.in-use` are listed in
[git](../gitops/git.md) and [destroy](destroy.md).

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.context-exists` | refused | STATE-3, STATE-58 | For `context init`, choose another name; if the context id is the same, the context already lives on this controller: use it. For `context restore`, delete the other context first, or run it with `--replace` when the context ids are equal. |
| `state.local-required` | refused | STATE-15 | Change the GitOps repository through the Git server. While the server is lost, run the same command with `--local`. |
| `state.recovery-required` | refused | STATE-62 | Run `bootwright status` and preview `bootwright apply --recover <point-id> --dry-run`. |
| `state.recovery-incomplete` | refused | STATE-60, STATE-63 | Correct the evidence, restore the missing material or select a complete point, then retry the named command. |
| `state.backup-unreadable` | refused | STATE-54 | Give the right passphrase, or use a backup file that this Bootwright build can read. |
| `state.backup-due` | note | STATE-53 | Run `bootwright context backup --output-file <f>` and store the file away from the controller. |

## Fields

### Status

| View | Evidence |
| --- | --- |
| Desired | Local heads, last fetched heads, fetch failures and pending differences. |
| Applied | Per-target and per-child evidence from STATE-28, including partial work. |
| Recoverable | Point id, copied and verified times, last rehearsal and result, missing coverage and changes since the last verified independent copy. |

### Recovery manifest

| Manifest section | Required evidence and archive content |
| --- | --- |
| Identity | Unique point id, snapshot time, context name and id, trust and hardware records, native identities and ownership proofs. |
| Intent | Full Git objects and refs including pinned commits. Keep desired heads separate from effective foundation requests and observed child revisions. |
| Effects | Unfinished operations with pins and attempt history, hand-offs, seeded paths, dispositions, generated outputs and completed release transitions. Store credential values only in the encrypted keyring. |
| Dependencies | Exact packages and identities, artifact and release identities, tool versions, independent retrieval locations and access requirements. |
| Secrets | Keyring and key, required versions, expiry and rotation status. Exclude the archive passphrase. |
| Data | External backup references, covered services, recovery times and known gaps for Git service metadata, hub state, storage and workloads. |

### Evidence file

| Field | Meaning |
| --- | --- |
| `backups[]` | External `service`, `reference`, `capturedAt` and `location` for the new snapshot. |
| `copy` | Receipt for an earlier archive with `pointId`, `location`, `copiedAt`, `verifiedAt` and an independently retrieved archive `file`. Bootwright compares the bytes with the recorded identity and verifies decryption. |
| `rehearsal` | Earlier `pointId`, `testedAt`, `durationSeconds`, `result` (`passed` or `failed`), `lastRecoveredChange` and `gaps`. |

Times are UTC timestamps. Locations and references are credential-free.
Each section is optional. The file path identifies a local read source,
never an instruction to upload or run anything. A receipt supplied later
cannot certify the archive being written now.
