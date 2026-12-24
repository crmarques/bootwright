# Compatibility check: scenarios

Rules: [compatibility](compatibility.md).

The add-on `storage` has a gate of the type `demo-approval` that looks for a
rendered object `demo-operator`.

### COMPATIBILITY-S1 A person changes a folder in Git

Proves: COMPATIBILITY-18, COMPATIBILITY-19, COMPATIBILITY-20.

- Given `infra` with the compatible mark at `1c9e0aa`
- When a person merges a commit `7f3a2c1` that changes a value in
  `ingress/clusters/east/pool/`
- And the sync back timer fetches it
- Then Bootwright checks `7f3a2c1` at levels 1 and 2 against the bindings of
  the `blueprint` head
- And both pass, and the compatible mark moves to `7f3a2c1`

### COMPATIBILITY-S2 A commit removes what a gate looks at

Proves: COMPATIBILITY-8, COMPATIBILITY-21, COMPATIBILITY-25,
COMPATIBILITY-26, COMPATIBILITY-27.

- Given a commit `a41c9e2` in `infra` that renames the object
  `demo-operator` in `storage/common/operator/`
- When the sync back fetches it
- Then the note `compatibility.commit-not-compatible` names `a41c9e2`, the
  folder and level 2, and the compatible mark stays at `1c9e0aa`
- When `west` is lost and the operator runs `bootwright apply`
- Then the `storage` add-on run on `west` is blocked with
  `compatibility.not-compatible`, and the install of `west` does not start
- And the diagnostic names `a41c9e2`, the folder, level 2 and `1c9e0aa`
- And the done `storage` add-on runs on the other clusters stay as they are,
  and no effect starts

### COMPATIBILITY-S3 The binding moves before Git

Proves: COMPATIBILITY-7, COMPATIBILITY-22, COMPATIBILITY-25,
COMPATIBILITY-30.

- Given `infra/storage/metadata.yaml` names version `0.1.3`
- When the operator adds `storage` `0.2.0` to the catalog, sets the binding to
  `0.2.0` and runs `bootwright apply`
- Then every `storage` add-on run that the plan executes is blocked with
  `compatibility.not-compatible`, before the first effect
- And the diagnostic offers two repairs: bring the `0.2.0` templates to Git
  with `metadata.yaml` at `0.2.0`, or name a version that follows Git
  (`0.1.3`)
- When a person promotes both reviewed commits after a rehearsal
- Then the next `apply` passes level 2 and executes only the necessary new
  work

### COMPATIBILITY-S4 A rebuild finds a deleted folder

Proves: COMPATIBILITY-1, COMPATIBILITY-26, COMPATIBILITY-29.

- Given a person deleted `ingress/clusters/west/` in `infra`
- And `west` is lost
- When the operator runs `bootwright apply`
- Then the `ingress` add-on run on `west` fails level 1, and the install of
  `west` does not start
- And Bootwright does not take the folder from an older commit
- And no rebuild effect starts
- When a person reverts the deletion and the operator runs `apply` again
- Then `west` is installed

### COMPATIBILITY-S5 A version on the replay path has no source

Proves: COMPATIBILITY-14, COMPATIBILITY-23, COMPATIBILITY-26.

- Given the replay route of `west` goes from `1.4.2` through `1.4.4` to the
  Git target `1.4.7`
- And the declared mirror lacks the release `1.4.4`
- When `west` is lost and the operator runs
  `bootwright apply --release-rebuild replay`
- Then level 3 fails for `west` and names `1.4.4`, and the install of `west`
  does not start
- And no rebuild effect starts

### COMPATIBILITY-S6 A repair while the Git server is lost

Proves: COMPATIBILITY-4, COMPATIBILITY-26, COMPATIBILITY-31.

- Given `hub` is lost, so the Git server `git` is lost
- And `git-service/common/instance/` in `infra` fails level 2
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then the `git-service` add-on run is blocked, the install of `hub` does not
  start, and the `next` names
  `git update --name infra --from-dir <dir> --local`
- When the operator repairs the folder locally and approves a new checked
  point
- Then `recovery activate --point <point-id>` reads that point without the
  server and builds `hub` and the server again

### COMPATIBILITY-S7 A check on request

Proves: COMPATIBILITY-32, COMPATIBILITY-33, COMPATIBILITY-35.

- Given Git names `1.4.9` for `east`, and `east` runs `1.4.7`
- When the operator runs `bootwright git check --name infra`
- Then the note `versions.running-differs-from-git` shows both versions for
  `east`, and the note fails nothing
- And the copy and the compatible mark of `infra` do not change

### COMPATIBILITY-S8 The path stays the same

Proves: COMPATIBILITY-8, COMPATIBILITY-12, COMPATIBILITY-16,
COMPATIBILITY-17.

- Given a child whose source URL, branch, destination or project changes
  while its folder stays unchanged
- When a protected branch checks the candidate
- Then level 2 blocks publication and names the field that differs
- And an overlay that alters an object of a gate also fails
- And a concurrent merge ends the result for the former base

### COMPATIBILITY-S9 Interrupted promotion

Proves: COMPATIBILITY-16, COMPATIBILITY-17, COMPATIBILITY-37,
COMPATIBILITY-41.

- Given an approved package change in `blueprint` and an older active layer
- When a shared template changes while the matching layer is pending
- Then no child uses the incompatible pair, and the approval of the old base
  ends
- And the checks run again for every target of the template before promotion

### COMPATIBILITY-S10 The engine renders something else

Proves: COMPATIBILITY-16, COMPATIBILITY-17, COMPATIBILITY-48,
COMPATIBILITY-52, COMPATIBILITY-53, ENGINE-55.

- Given a child that exists at its exact commit and is held
- When the manifests that the engine renders differ in one field from those that
  Bootwright rendered
- Then the hand-off stops before the child applies anything, and the message
  names the resource and the field
- And a label that the engine says it sets itself is no difference
- When both are equal
- Then the child syncs, and the health checks follow
- When the renderer of the engine rolled out again before the promotion
- Then Bootwright compares again

### COMPATIBILITY-S11 Who protects the branch

Proves: COMPATIBILITY-51.

- Given `infra` on a managed Git server and `apps` on an external one
- When the operator runs `bootwright apply`
- Then Bootwright reads the protection of `infra` through the API of the server
  and asks nothing
- And for `apps`, whose server gives the controller no right to read it, the
  plan asks for the confirmation `branch-protected` with the URL and branch
- And a server that shows an unprotected branch blocks, whatever is confirmed

### COMPATIBILITY-S12 Who can change an administrative repository

Proves: COMPATIBILITY-38, COMPATIBILITY-54, COMPATIBILITY-55, COMPATIBILITY-56.

- Given `engines` exists on a managed Git server, where two accounts can merge
- When the operator runs `bootwright apply`
- Then the plan has a `trust` effect that names both accounts and each cluster
  whose engine reads `engines`
- When a third account gets that right through a group
- Then the next `bootwright apply` that writes there asks for a new acceptance
  that names it, and does the same when a new cluster reads `engines`
- Given instead a first installation, which creates the Git server and `engines`
- Then `apply` asks nothing about writers in the middle of the run
- And when the new project has one from its group, nothing is pushed to it, and the
  next plan lists that writer
- Given instead an external server
- Then the plan asks for the confirmation `administrators-only` with the URL and
  branch, and pushes nothing without it
