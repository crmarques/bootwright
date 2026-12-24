# Recovery

- **Area:** `state` (rules `STATE-n`, codes `state.*`)
- **Owns:** Backup, restore, independent copies, repository export, disaster
  recovery
- **Related:** [state](state.md), [evidence](evidence.md),
  [safety](safety.md), [git servers](../gitops/git-servers.md)

## Model

A **recovery point** is one consistent selection of commits, credential
versions and effect records. A backup writes it to an archive. A restore
brings it to a controller. An activation lets that controller act again.

| Step after the loss of a controller | Command or person |
| --- | --- |
| 1. Authenticate the archive and read its manifest. | `recovery inspect --from-file <file>` |
| 2. Check the packages, Git history and selected commits in it. Exit 3 means coverage gaps; the result keeps the manifest. | `recovery verify --from-file <file>` |
| 3. Rebuild the context locally. The recovery freeze starts. | `recovery restore --from-file <file>` |
| 4. Read the activation id, and the path and values of the fencing file. | `recovery status` |
| 5. Cut off the old controller, or for a rehearsal every production route, and write the [fencing file](evidence.md#fencing-file). | The controller administrator |
| 6. Preview, accept, and repeat until all is verified and the freeze ends. | `recovery activate --point <point-id>` |

Steps 1 and 2 write no context and test no restore of external data. Git
history restores tracked content only: accounts, review history, secrets of a
service, hub data and workload data need a separate vendor backup.

Only a backup brings a context back (DEC-85). Git holds the desired state, but no
login, record or proof of ownership. Without an archive and its passphrase:

- **What stands goes on running. Do not remove it.** No context manages it any
  more. People run it with the vendor's tools ([handover](handover.md)).
- To a new context it is `foreign`. That context can name a cluster or a service
  of it as `managed: false`, and a machine as `provided`. It cannot name a
  `StorageCluster`, which has no such form.
- A fresh installation needs other machines, disks, names and addresses. Its input
  comes from clones of the Git repositories, and goes to new projects.

### Recovery selection

A completed full `apply` keeps the selected commits, the credential pins, the
operation evidence and a digest of the observed records. A full pass without
a change can advance the selection after a second observation, through records
publication (STATE-72). A scoped command keeps the selection.

An interrupted operation, a changed receipt, a pending replacement or an
incomplete rotation is a coverage **gap**. A verified copy keeps the gaps of
its point. Keep the last independent archive until a new one is verified.

## Rules

### Backup

- **STATE-50** `recovery backup --output-file <f>` MUST write one
  authenticated, encrypted archive from a consistent snapshot, and bind the
  [manifest](#recovery-manifest) to its contents. A torn local snapshot is
  rejected. An earlier backup is never changed.
- **STATE-100** A backup MUST prove the published state read-only, with the
  recorded routes and credentials: the heads, before and after it observes
  the selected roots and children, and for each of these its identity,
  tracking, health and exact synced commit. A failed observation or a missing
  object is reported as a gap, and the archive is kept for diagnosis. When
  the local selection is incomplete or the context is under the freeze
  (STATE-73), it MUST skip the remote reads and mark the published commits as
  unverified.
- **STATE-51** Bootwright MUST take the passphrase of the backup at the prompt
  or on standard input. The operator keeps independent access to it, away from
  the archive and the platform.
- **STATE-52** The archive MUST NOT hold logs, retained output, historical
  operations that recovery does not need, the
  [delegated access policy](../trust/access.md) or large catalog artifacts. A
  reference alone never proves that an external artifact or a vendor backup
  can be retrieved.
- **STATE-103** The manifest MUST list the name, version and SHA-256 of each
  extension that a record, an unfinished operation or an object of a selected
  `blueprint` commit uses. It MUST say which version was active and whether an
  operator had added it, and list each digest that is revoked at the capture.
  The packages are catalog content and are archived like add-on packages.
- **STATE-109** When a listed package is in neither the archive nor the catalog,
  is revoked on this controller or in the manifest (TRUST-55), or cannot become
  active here because of a conflict (EXTENSIONS-3), the recovery plan MUST name
  it, block each object that needs it (`trust.content-unavailable`) and go on
  with the others. Such an object continues when the catalog holds the package
  and no conflict keeps it inactive, when a later `blueprint` commit selects
  another version of the add-on, which the plan shows as a `trust` effect, or
  when an operator, after the restore, adds another version of the extension or
  makes one active again (EXTENSIONS-2). The plan also names each revocation of
  the manifest that this controller lacks, with the command that adds it.
- **STATE-53** Bootwright MUST mark the backup as due (`state.backup-due`)
  as soon as the keyring has a value or a record names a native object, and after
  each later change of recovery inputs: the records, the keyring, the host-key
  trust, a sync back, a hand-off, a retirement, and a change of data backups that
  the operator reports. `apply`, `destroy` and `status` show the note, and say so
  when no backup exists. A failed copy or fetch never advances the verified time.

### Restore

- **STATE-54** Before it changes local state, `recovery restore` MUST
  authenticate and verify the archive, the manifest and the content. It MUST
  refuse (`state.backup-unreadable`) an unreadable file, an unsupported
  contract, and other catalog bytes under the same package name and version.
- **STATE-55** The `trust` effect of a restore MUST name the context, the
  point, the new controller and each archived package that the build does not
  ship, as TRUST-54 states; that acceptance is also the one of the new
  controller. Before any act on a target, Bootwright MUST have evidence that the
  previous controller cannot act: verified isolation or revoked access. Two
  controllers never have authority at the same time. A rehearsal isolates all
  routes to production instead.
- **STATE-101** Bootwright MUST give each activation of a restore a fresh
  random id, also for the same archive on the same host. Before the fencing
  file is admitted (STATE-74), a restored context MUST NOT observe a target or
  recover. After that and until its freeze (STATE-73) ends, it MUST NOT start
  a session, run discovery, enroll trust or do another remote operation
  (`state.recovery-required`), except those of `recovery activate --point`,
  those of STATE-119, and `machine power` and `machine trust` for a Machine
  that the plan of the activation names.
- **STATE-56** A restore MUST install the archived packages that the catalog
  lacks. Of an extension, the version that was active at the capture becomes
  active when this controller has none of that name, or when an operator had
  added it there and no operator has added one here. Otherwise the active
  version of this controller stays, and the recovery plan names both. The
  restore MUST activate the restored context with its recovery manifest in one
  atomic step. It MUST NOT contact a target or publish a branch. The next plan
  lists missing external material.
- **STATE-57** After a restore, Bootwright MUST treat every target as
  `unknown` until it is observed again, also what was created after the
  snapshot and survived.
- **STATE-58** With `--replace`, a restore MUST refuse an existing name with
  another context id (`state.context-exists`).
- **STATE-59** For an existing context with the same id, `--replace` MUST keep
  the current copies, the logs, the retained output and the later evidence
  when it restores the keyring and the records. Archived refs stay separate.
  Displaced credentials and records are shown for explicit acceptance. An
  observed transfer or retirement is never rolled back silently.

### Independent copies and rehearsals

- **STATE-60** Bootwright MUST show a local backup and a verified independent
  copy as different things. The operator stores the archive outside the
  controller and the managed platform, tests retrieval and decryption with
  independent access, and gives the receipt to the next `recovery backup` with
  `--evidence <f>` ([file](#backup-evidence-file)). The latest verified point
  and its own rehearsal are shown apart and never count for a newer snapshot.
- **STATE-102** Bootwright MUST bind each receipt to its own point, and MUST
  refuse the evidence file (`state.recovery-incomplete`) in each of these
  cases.

  | Refused |
  | --- |
  | Another context, an unknown point or a wrong archive identity. |
  | Two receipts that differ at the same time, or a service named twice. |
  | A failed rehearsal given as a success, or a passed one with open gaps. A pending operation, a pending rotation or a changed checkpoint is a gap, also when nothing has to survive in place. |

- **STATE-61** Bootwright MUST NOT show a point as rehearsed unless the
  evidence records a passed `rehearsal` of exactly that point without open
  gaps. It MUST show that as the operator's attestation, never as proof that
  the rehearsal was isolated.

A rehearsal runs on an isolated blank controller without a route to
production, with only the independent archive, the keys and the declared
external backups. It tests the whole deployment, the restored identities, a
known data sample, access to services, release versions, and a later change
through each owner: a scoped `blueprint` edit for infrastructure, a merge in
Git for transferred content. Without published dependencies it needs no
remote Git call. The operator records the elapsed time, the latest recovered
change and the failures.

### Fencing of the former controller

- **STATE-74** Before remote observation or recovery of a restored context,
  Bootwright MUST admit the fencing file with the subject `controller`
  (SAFETY-79). A missing or invalid file refuses before any effect
  (`safety.fencing-required`).
- **STATE-105** When that file, or the one of STATE-75, is missing or changed
  at a later check (SAFETY-81), the work MUST stop
  (`safety.fencing-required`).

The administrator keeps the isolation report outside the restored state and
answers for its truth: the file proves no network condition.

### Repository export

- **STATE-78** `recovery export-git --name <repository> --output-file <file>`
  MUST verify the recorded publication receipt and the branch, then write a
  private, unencrypted Git bundle of that commit and its reachable history.
  `--synced` selects the last confirmed remote tip, only when it descends from
  the publication. Under the freeze, `--synced` MUST be refused and the
  matching selected commit is required. The bundle MUST leave out local
  drafts, other refs, credentials, remotes and hooks.

A bundle proves no service identity and permits no replacement of the server.

### Freeze and activation

- **STATE-73** Bootwright MUST set the **recovery freeze** of a context when a
  restore activates it, and when one of its Git servers becomes
  [lost](../gitops/git.md). Under the freeze it MUST refuse every new
  lifecycle effect except those that STATE-101 names
  (`state.recovery-required`), and MUST keep the restored roots and children
  pinned (STATE-64). Only that command releases the freeze, after it verified
  the point and released both levels (STATE-108). When only Git was lost, the
  completed `destroy` of the run of that server ends it too (GIT-64). No age,
  timeout, ended process, consent or other command does. The freeze is no
  [hold](safety.md).
- **STATE-119** The freeze MUST NOT stop `destroy` or `forget`. After a
  restore, they first need the fencing file of STATE-74, like any contact with
  a target, and their plan names the point and its time. They work from
  recorded evidence (DESTROY-59), and a thing that is newer than its record
  stops them (SAFETY-82). A step that must write to a lost Git server is
  blocked, unless the same removal retires the cluster or the run that its
  content serves.
- **STATE-62** After a restore, or while a Git server is lost, Bootwright MUST
  require `recovery activate --point <point-id>` before new lifecycle effects
  (`state.recovery-required`), except those that STATE-101 names. The point is
  held by this context or comes from its archive. When only Git was lost, the
  surviving controller can validate a new point from its copies and effect
  records. Actual coverage is reported apart from independent verification.
  After a successful [planned teardown](destroy.md), an ordinary rebuild is
  allowed.
- **STATE-63** Before the first effect, the recovery plan MUST validate the
  whole point as one coherent set, with all needed dependencies: effective
  requests, child commits, dependency graph, compatibility, release paths,
  keys, extensions, artifact availability and data references. A missing part
  or an inconsistent set refuses recovery (`state.recovery-incomplete`). For a
  package, STATE-109 holds.
- **STATE-104** The recovery plan MUST list stale or missing evidence, changes
  observed later, merges that were not applied, unknown gaps, and the actual
  exposure since each last verified copy. The operator MUST accept the
  selected set and its losses. A target without an answer keeps the freeze
  until it answers or `forget` gives it up. A silent member of a cluster that
  itself answers with its recorded identity does not: it stays blocked, and
  after the freeze it is replaced or removed like any lost member. An object
  that only its package blocks (STATE-109) does not: it stays blocked after
  the freeze.
- **STATE-64** Bootwright MUST keep the affected roots and children pinned to
  the commits of the point through verification, and compare them with newer
  branches. While they differ, they stay pinned and the recovery stays
  unfinished; Bootwright shows the original operation id and the affected
  children. The operator brings the branches to the wanted commits through
  review and repeats the command with the same point. Healthy surviving
  children stay under Git. Pending `blueprint` changes stay separate until
  they are approved.
- **STATE-108** Before it lets either level, the root or its children, follow
  its branch, Bootwright MUST verify the chosen commits and get
  [consent](consent.md).
- **STATE-65** Bootwright MUST follow the row of this table that applies.
  Before any effect it observes ownership again, and it MUST NOT overwrite a
  live newer identity or data set. Data is restored or connected again by its
  vendor's procedure before its consumers are released. Gaps are reported per
  service, and a consumer whose recovery is not proved stays blocked.

  | What failed | Recovery steps |
  | --- | --- |
  | Controller | Fence its previous instance. Restore the context. Verify the surviving native identities and Git heads. Keep transferred resources, and prove credentials before use. |
  | Git service, external | Wait until its operator restored it. Verify identity and access again. |
  | Git service, managed | Prove the loss and fence the former writer before a replacement. Build its dependencies from the selected copies. Restore repository history and access rules, renew invalid tokens, and verify authenticated access by every surviving engine before it may follow a branch. |
  | Controller and Git service | Both paths, from independent material. Verify that each needed external service and key can be reached without the lost platform. |
  | Network only | Follow the [outage rules](apply.md). A timeout never promotes another writer. |

When only the controller was lost, `verifyInPlace` in the manifest lists the
objects to verify live. The `selected` commits come from a completed `apply`
of the whole graph; newer drafts in an archived branch head stay separate.
Each `backups[].service` must be the full `<Kind>/<name>` of a managed
`GitServer` or cluster; it does not prove that the data survived. A missing
service or a changed native receipt is `state.recovery-incomplete`. A
successful check changes no running resource or branch. This path never
permits a new installation.

### Loss of the controller and of Git

First restore the metadata and secrets of each managed Git server by its
vendor's procedure and verify a data sample. Keep the former writers fenced
and both levels suspended. The plan of the pass then shows everything that it
rests on: per repository the actual project id, the selected commit and the
empty base; per service the backup reference of the point.

- **STATE-75** Before the one create-only pass of `recovery activate --point`
  after this loss, Bootwright MUST admit the fencing file with the subject
  `git-<name>` of each lost server, observe that every root and child is held,
  prove from the records an independent copy of the point
  (`state.recovery-incomplete`), and ask for the confirmation `data-restored`
  per service. Without the file or a proof it refuses before any effect.
- **STATE-106** The pass MUST check every repository before it writes, record
  the approved intent, and create only missing managed branches, each under an
  empty lease. An existing branch MUST match the selected commit. A retry MUST
  observe every branch again. A missing external branch, a changed project, an
  advanced branch or a server that does not answer MUST stop the pass
  (`state.recovery-blocked`).

After the pass the operator repeats the activation, which verifies all
surviving effects and engine access before the freeze ends.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `state.recovery-required` | refused | STATE-62, STATE-73, STATE-101 | After a restore, get the fencing file written. Then preview `bootwright recovery activate --point <point-id> --dry-run`; `bootwright status` names the point. |
| `state.recovery-incomplete` | refused | STATE-63, STATE-75, STATE-102 | Correct the evidence, restore the missing material or select a complete point, then retry. |
| `state.recovery-blocked` | blocked | STATE-106: after effects, a branch or project is not the expected one, or its server does not answer. | Inspect the partial effects with `bootwright recovery status`, repair the named branch or access, then preview the activation again with `--dry-run`. |
| `state.backup-unreadable` | refused | STATE-54 | Give the right passphrase. Or restore the file with the Bootwright version that wrote it, which the message names when it can read that much. |
| `state.backup-due` | note | STATE-53 | Run `bootwright recovery backup --output-file <f>` and store the file away from the controller. |

## Fields

Times are RFC 3339 in UTC.

### Recovery manifest

| Section | Required evidence and archive content |
| --- | --- |
| Identity | Unique point id, snapshot time, context name and id, trust and hardware records, native identities and ownership proofs. |
| Times | `verifiedAt` of the completed operation, `capturedAt` of the local capture, and `gitOpsCheckedAt` of the successful observation of the published commits: absent without publications or when that check failed. |
| Intent | Full Git objects and refs with the pinned commits. Desired heads are separate from effective `blueprint` requests and observed child commits. |
| Effects | Unfinished operations with pins and attempt history, step records with their outputs and `state` (STATE-91), hand-offs, seeded paths, dispositions, generated outputs and completed release transitions. Credential values only in the encrypted keyring. |
| Dependencies | Exact extension (STATE-103) and add-on packages with their identities, artifact and release identities, [member selections and digests](../trust/trust.md), tool versions, revoked digests, independent retrieval locations and access requirements. |
| Secrets | Keyring and key, required versions, expiry and rotation status. Never the passphrase of the archive. |
| Data | References of external backups, covered services, recovery times and known gaps for Git service metadata, hub state, storage and workloads. |

### Backup evidence file

The file is YAML that the operator writes, not a
[protected file](evidence.md). Each section is optional. Locations and
references hold no credential.

| Section | Content |
| --- | --- |
| `backups[]` | External `service`, `reference`, `capturedAt` and `location` for the new snapshot. |
| `copy` | Receipt for an earlier archive: `pointId`, `location`, `copiedAt`, `verifiedAt` and `file`, an archive that was retrieved independently. Bootwright compares its bytes with the recorded identity and verifies decryption. |
| `rehearsal` | Earlier `pointId`, `testedAt`, `durationSeconds`, `result` (`passed` or `failed`), `lastRecoveredChange` and `gaps`. |

`file` is a local file to read, never something to upload or run. A receipt
never certifies the archive that is written now.
