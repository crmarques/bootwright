# Recovery: scenarios

Rules: [recovery](recovery.md) and [state](state.md).

### STATE-S4 Restore on a new controller

Proves: STATE-2, STATE-50, STATE-55, STATE-56, STATE-57, STATE-103.

- Given a backup of `lab` written after `op-40`, and a lost controller
- When the operator runs `bootwright recovery restore --from-file lab.bwbackup`
  on a new controller after `controller install`
- Then Bootwright shows the `trust` effect, which states that the old
  controller is retired, and asks for its acceptance id
- And the context has the same context id, and the catalog gains the packages
  that the bindings and the records name
- When the administrator wrote the fencing file and the operator runs
  `bootwright recovery activate --point <point-id>`
- Then Bootwright observes every step before any effect
- And offers to take back only marked objects from `op-41` whose native
  identity and provenance it verified

### STATE-S7 A pending change during a disaster

Proves: STATE-28, STATE-40, STATE-60, STATE-62, STATE-63, STATE-64, STATE-65,
STATE-104.

- Given a verified independent copy with an upgrade that was merged but not
  applied, and one cluster whose child reached a later commit than its peer
- When the operator restores it to a clean controller after the controller and
  the Git server were lost
- Then an ordinary `apply` refuses with `state.recovery-required`
- And `bootwright recovery activate --point <point-id> --dry-run` lists the
  pending upgrade, the commit of each child, the time of the last verified
  copy and the data gaps
- And no upgrade runs and no restored root follows a newer branch
- And a missing required image refuses the recovery before any effect

### STATE-S8 An interrupted backup after rotation

Proves: STATE-29, STATE-50, STATE-53, STATE-61.

- Given a tested point, a rotated credential and a later Git change
- When the new backup fails before it is published
- Then the tested point stays readable, the rehearsal still names that point,
  and `status` lists both changes as outstanding

### STATE-S9 The branch moves during recovery

Proves: STATE-56, STATE-62, STATE-63, STATE-64, STATE-108.

- Given `recovery activate --point <point-id>` stopped after it pinned a root
  and a child
- When the branch advances and the operator repeats the command for that point
- Then both pins hold, the transfer stays open, and the original operation id
  and the pending changes appear
- And neither the branch nor `blueprint` changes
- When the operator repaired the branch through review, repeats the command
  and approves the release
- Then the [hand-off](../gitops/engine.md) verifies both levels on the
  approved commits

### STATE-S11 A fencing file holds for one activation

Proves: STATE-55, STATE-57, STATE-63, STATE-101, STATE-105, SAFETY-79.

- Given an archive that was restored twice in isolation
- Then the fencing file of the first activation cannot authorize the second
- And a file with another successor or with a future `checked` counts as
  missing
- When the file is removed between the preview and the acceptance
- Then the recovery stays frozen, a new file needs a new acceptance, and a
  direct session stays blocked

### STATE-S12 A branch moves during capture

Proves: STATE-50, STATE-60, STATE-100, STATE-102.

- Given a completed child and a published head at the selected commit
- When the child is unhealthy or the branch differs on the second read
- Then the local archive is kept with a gap for the affected route
- And `gitOpsCheckedAt` is absent, and a passed rehearsal of that point is
  refused

### STATE-S14 A recovery outlasts its fencing file

Proves: STATE-73, STATE-74, STATE-105, SAFETY-51, SAFETY-81.

- Given a restored context under the recovery freeze and a fencing file that
  was admitted at acceptance
- When `bootwright recovery activate --point <point-id>` reaches its first Git
  publication 40 minutes later
- Then the check accepts the same file although its `expires` has passed
- When the administrator replaces the file before the next publication
- Then the activation stops with `safety.fencing-required`, and the freeze
  stays in place
- And `bootwright apply` refuses with `state.recovery-required`

### STATE-S30 The package of a recorded extension is missing

Proves: STATE-103, STATE-109, TRUST-55.

- Given an archive whose manifest lists version `1.0.0` of the extension that
  installed `store`, and whose package of it is missing
- And a catalog that has only version `1.1.0`
- When the operator runs
  `bootwright recovery activate --point <point-id> --dry-run`
- Then the plan blocks `store` with `trust.content-unavailable`, names the
  extension, its version and its SHA-256, and goes on with the other objects
- And no operation of version `1.1.0` runs until the operator makes it the
  active one with `extension add`
- Given instead a complete archive from a controller that had revoked version
  `1.0.0`, and a new controller that does not know that
- Then the plan blocks `store` in the same way, and also names
  `bootwright controller trust revoke --sha256 <hex>` for that digest

### STATE-S31 A Git server is rebuilt from a backup

Proves: STATE-75, STATE-106, SAFETY-79.

- Given the managed server `git` is lost, a new one runs, and its data was
  restored with the vendor's procedure
- When the operator runs `bootwright recovery activate --point <point-id>
  --dry-run` without a fencing file for `git-git`
- Then the pass refuses with `safety.fencing-required` before any effect
- When the file is there
- Then the plan shows per repository the project id, the selected commit and
  the empty base, per service the backup reference of the point, and the
  confirmation `data-restored`
- And with a root that already syncs, the pass is refused, whatever the
  operator confirms

### STATE-S37 The cluster of the Git server is given up

Proves: STATE-73, STATE-119, GIT-64, DESTROY-35.

- Given the managed server `git` on `hub`, whose virtual machines someone
  deleted, so the server is observed `absent` and recorded as `lost`, and
  `bootwright apply` refuses with `state.recovery-required`
- And no other cluster takes its content from `git`
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  hub --dry-run`
- Then the plan is shown and not refused, with a `data-loss` effect that names
  each repository of `git`, its last synced commit and whether an independent
  copy exists
- When the operator accepts the plan
- Then `hub` and the run of `git` are removed, and `git` is recorded as
  retired and no longer `lost`, and the freeze ends

### STATE-S38 A backup that is older than the platform

Proves: SAFETY-9, SAFETY-82, STATE-57, STATE-104.

- Given a restored backup that records `guest-01` with the native id `a1`, and
  `guest-01` was rebuilt after the backup with the native id `b2` and this
  context's owner mark
- When the operator previews `bootwright recovery activate --point <point-id>
  --dry-run`
- Then `a1` is proved absent, and the plan offers to take back `b2` in its
  place as a `trust` effect that names both ids and the operation in the mark
- And no message tells the operator to remove `b2`
- And a `destroy` of `guest-01` before that is blocked with `safety.foreign`,
  names `b2`, and does not record `guest-01` as removed
- Given instead that `a1` and `b2` both exist
- Then the object stays `foreign`, and the message names both

### STATE-S43 The first backup

Proves: STATE-53, STATE-40.

- Given a new context without a declared Git repository, and no backup
- When `secret generate` makes the key pair of a Machine
- Then `status` shows `state.backup-due` and says that no backup exists
- When `apply` ends, and `recovery backup` ran after it
- Then neither shows the note
- When a later `apply` adds a cluster
- Then both show the note again, with the time of the last backup

### STATE-S40 A restored context with a machine that is gone

Proves: STATE-104, STATE-119, STATE-73.

- Given a restored context whose fencing file is admitted, and the
  Machine `bastion-02` of no cluster, which burned and gives no answer
- When the operator previews `bootwright recovery activate --point <point-id>
  --dry-run`
- Then the plan names `bastion-02` as a target without an answer, and
  `bootwright forget --kind Machine --name bastion-02` as the way on
- When the operator accepts that `forget`
- Then it is not refused by the freeze, and the next activation can end the
  freeze
- Given instead that `store-04` burned, a member of `store`, and `store` answers
  with its recorded identity
- Then `store-04` stays blocked and does not keep the freeze, and after the
  freeze `bootwright maintenance replace member` or `destroy` handles it
