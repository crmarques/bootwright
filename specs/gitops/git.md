# Git

This file covers the Git repositories that Bootwright keeps and publishes:
the Git server, the repositories, Bootwright's copy of each one on the
controller, and what Bootwright writes into a GitOps repository and when.
After the first write, Git owns that content. A missing file alone never
authorizes Bootwright to restore it.

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** `GitServer`, `GitRepository`, `AddonContent`; the copy, publish,
  sync back and its timer, import; the layout, the layers and the names in
  Git; what Bootwright writes and when; a new package version; a rebuilt
  server; the `git repo` commands
- **Related:** [engine](engine.md), [compatibility](compatibility.md),
  [bindings](bindings.md), [packages](packages.md), [fleet](fleet.md),
  [state](../lifecycle/state.md), [apply](../lifecycle/apply.md),
  [destroy](../lifecycle/destroy.md), [commands](../cli/commands.md)

## Model

An add-on installs the managed [GitServer](../../examples/cloud-platform/input-files/git/servers/gitlab.yaml).
Each [GitRepository](../../examples/cloud-platform/input-files/git/repositories/infra-basic.yaml)
has a declared branch at `<spec.managed.url>/<project>.git` and a local
copy with [marks](../lifecycle/state.md). After publication the protected
branch supplies desired state. A checked recovery point supplies restore
state. Publish `foundation` only if the operator declares it. Engines read
only the GitOps layers.

Each [layer](../../examples/cloud-platform/gitops-repos/) separates access.
The plan defines execution order. For each add-on the layout is:

| Path | Contents |
| --- | --- |
| `<add-on>/metadata.yaml` | [AddonContent](#addoncontent), naming package and steps. |
| `<add-on>/common/<step>/` | Shared Kubernetes templates. |
| `<add-on>/clusters/<cluster>/<step>/` | One cluster's overlay on those templates. |
| `argocd/clusters/<cluster>/` | Protected child Application files. |

Playbooks and placed Secrets have no folder. See the
[FDF example](../../examples/cloud-platform/gitops-repos/infra-basic/fdf-external-ceph/)
and the [path-based layout](#a-step-with-source-repository) for `git-content`.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Commit, fetch, push, compare two histories | The `git` client on the controller, over HTTPS, verified with the server's trust bundle. |
| The Git server | GitLab, installed by the `gitlab` add-on. |
| Create the project of a repository | GitLab project and protected branch APIs. Verify the owning group and project identity before the first push. |
| Push and fetch credentials | The write token and the read token that the `gitlab` add-on registers. |
| Sync back on a schedule | The systemd timer unit of the context, which runs `bootwright git repo sync --context <name> --yes`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A project on the Git server | Recorded server, group and project identity and branch history, or a verified creation request. An empty project alone proves no ownership. | On proved absence, create the managed project. Bootwright never deletes it. |

## Rules

### Ownership of Git content

- **GIT-1** Bootwright MUST preserve published history and operator edits.
  Only `git repo publish --force` with an acceptance id can replace
  published history. Tracked Application entries follow GIT-2.
- **GIT-2** Bootwright MUST seed only steps proved new by the operation
  history. It MUST preserve existing files, including edits to common
  templates. It MUST remove tracked Application entries only under an accepted
  [disposition](../lifecycle/destroy.md) or
  [hub change](fleet.md).
- **GIT-3** Bootwright MUST publish only the declared branch and temporary
  protected staging or [recovery](engine.md) refs of the operation. Roots
  and branch-tracking children MUST NOT watch a staging branch. Keep staged
  commits while a pin requires them. A recovery branch is read-only to
  engines and may serve only an approved recovery point.

Consult the recorded disposition before seeding. A retained run keeps its
recipe, content and active entries. Detach and remove take the verified
entries out of the watched directory, leaving the step folders in Git.
Record the prior identities and disposition through recovery. Never infer a
new run from missing files, a rename or a renewed label match. Reactivation
requires a reviewed [migration](#a-new-package-version) that explicitly
names the old disposition and the new run. Resolve conflicting live
identities first. A detached effect cannot be silently adopted.

The marks and context id stay in protected storage and recovery material
([state](../lifecycle/state.md)), and no secret value reaches Git
(`SECRETS-1`).

### The server

- **GIT-4** If the binding that `spec.managed.addonBindingRef` names does not
  select exactly one `OpenShiftCluster`, or its add-on does not deliver
  `gitServer`, `validate` MUST refuse (`git.invalid`).

- **GIT-5** For the managed GitLab package Bootwright MUST prove the declared
  PostgreSQL and Redis endpoints, object storage buckets, access credentials,
  DNS, routing and TLS for `managed.url` before depending on the service.
  These prerequisites need a named provider or operator and independent
  recovery procedures. Bootwright MUST verify the registered project policy
  and authenticated push and fetch from the controller before marking a
  publish done. Before hand-off the [engine](engine.md) also proves its own
  read access. A failing probe blocks dependents (`apply.step-failed`).

- **GIT-6** For project creation, branch policy management and token
  retirement Bootwright MUST use a separate short-lived group API credential
  issued internally for that operation. Keep it on the controller, revoke
  it on completion or interruption recovery and verify revocation. Never
  grant it to an engine, runner or ordinary Git writer. [Rotation](../trust/secrets.md)
  governs retirement by the recorded native token ids.

### The copy

- **GIT-7** When a GitOps repository is first declared at a pinned commit of
  `foundation`, Bootwright MUST create its copy with one commit that holds no
  file, on the declared branch, unless `context init --from-git` or
  `git repo import` made the copy.
- **GIT-8** Bootwright MUST read the content of a repository only from its
  copy, never from the server.
- **GIT-9** While a repository is not published, or its Git server is lost,
  Bootwright MUST commit only to the copy; so does `context update --local`
  at any time ([state](../lifecycle/state.md)).
- **GIT-10** While a repository is published and its server is not lost,
  Bootwright MUST advance the local branch for an operation or an online
  `context update` only after the server has accepted that change.
- **GIT-11** Bootwright MUST condition each branch update on the exact
  reviewed previous commit or proved absence of a new ref. If the branch
  moved, stop activation, retain the pins and report `apply.pending-object`.
  Check the changed files, consumers and dependencies with [an explicit
  replan](../lifecycle/apply.md) before a new attempt. Never rebase an
  active operation silently.
- **GIT-12** On a definite push refusal Bootwright MUST leave the copy
  unchanged and fail the step (`apply.step-failed`). On an uncertain result
  inspect the remote ref for the recorded commit before retry. If it already
  landed, recover the receipt and verify the hand-off. An unreadable outcome
  is `unknown`.

- **GIT-13** Bootwright MUST name the operation and the step in the message
  of every commit that an operation makes.

`context update` handles a refused push as [state](../lifecycle/state.md)
says. A branch update requires the [candidate checks](compatibility.md)
even for an automated writer. After authority loss, require a checked recovery point and fencing.
[Apply](../lifecycle/apply.md) governs an outage
and distinguishes planned teardown.

### Publish

- **GIT-14** Bootwright MUST plan one publish step for each declared
  repository, and that step MUST need the add-on run that its `GitServer`
  names.
- **GIT-15** If the `url` output of that add-on run is not `spec.managed.url`, the publish step MUST fail (`apply.step-failed`).
- **GIT-16** Before the first push Bootwright MUST prove the project identity
  and establish protected branch, review and credential policies. Push a
  reviewed initial commit only into an authorized empty branch. An existing
  project requires explicit proof of authority and history before use.
- **GIT-17** When the verified server branch equals the reviewed commit or
  is its expected ancestor, Bootwright MUST confirm equality or fast-forward
  under GIT-11.
- **GIT-18** If server and copy histories diverge, `apply` and `destroy` MUST
  refuse (`git.diverged`). An unexpected rewind of a recorded
  server branch also counts as divergence. Preserve pins for explicit
  recovery.

The engine needs the published repository to read pinned commits. The
[bootstrap set](engine.md) can start before first publish
or from a verified recovery point.

### Sync back

- **GIT-19** The context's timer MUST sync back each published repository at
  its `spec.syncBack.interval`.
- **GIT-20** When a repository is published, or its interval changes,
  Bootwright MUST enable the context's timer instance from the template units
  of [controller](../base/controller.md) with that interval.
- **GIT-21** When the context has no published repository, Bootwright MUST
  stop the context's timer instance.
- **GIT-22** A sync back MUST move the copy's branch only by a fast-forward.
- **GIT-23** If the server branch does not continue the copy branch, the
  recorded branch disappears or the copy has no commit, a sync
  back MUST leave the copy unchanged and report the discrepancy.
- **GIT-24** A sync back MUST only fetch: it applies nothing, pushes nothing
  and holds no object.
- **GIT-25** If a server does not answer, Bootwright MUST give the note
  `git.server-unreachable` and preserve the copy. A stale copy cannot
  authorize new work ([apply](../lifecycle/apply.md)).
- **GIT-26** A command that only reads MUST NOT sync back.
- **GIT-27** A command that reads a copy MUST show the time of its last sync
  back that succeeded, the last failed attempt if later, and the age of
  the last independent recovery copy ([state](../lifecycle/state.md)).
  The timer interval alone gives no bound on data loss.

New `apply` and `destroy` operations sync back published repositories first
([apply](../lifecycle/apply.md)). A sync back never moves a commit that an
operation pinned, so it never disturbs an operation and never waits for one.
It runs the compatibility check on each commit after the compatible mark, the
commits that operations pushed included ([compatibility](compatibility.md)).

### Import

- **GIT-28** When the operator runs `git repo import`, Bootwright MUST make
  the copy's branch equal to the server's branch.
- **GIT-29** If an import makes commits of the copy unreachable, Bootwright
  MUST show a `data-loss` effect that names each of those commits.
- **GIT-30** If the repository is not published, or its server does not
  answer, `git repo import` MUST refuse (`git.server-required`).

An import repairs Git history only. Check server identity and branch policy
before accepting it. Preserve operation pins and recheck compatibility.
Recover the keyring and ownership evidence independently on a replacement
controller ([state](../lifecycle/state.md)).

### What Bootwright writes

- **GIT-31** For a new step Bootwright MUST prepare the missing
  `<add-on>/metadata.yaml`, `<add-on>/common/<step>/` and
  `<add-on>/clusters/<cluster>/<step>/` outside all watched refs.
  Prepare its Application file separately for [activation](engine.md).
  Verify the complete candidate, including references from existing
  workloads, before making any new content visible on the watched branch.
- **GIT-32** Bootwright MUST use any existing folder as it is and reject
  ambiguous ownership or conflicting content.
- **GIT-33** Bootwright MUST NOT regenerate seeded content on
  absence. A pending activation resumes the recorded write.
- **GIT-34** Bootwright MUST use the exact prepared commit for new content.
  Advance the watched branch with the prepared entries only after the
  ordered steps pass, under GIT-11. First publication may include the
  directly applied prerequisite folders before a root exists.

The files of GIT-31 hold only what the plan computes from the pinned commits
and the catalog: the package's templates, the binding's inputs that feed Git,
with the public parts of a Secret input ([packages](packages.md)), and the
target facts. They are first values. A later difference between Git and the
binding is a note, and Git wins ([bindings](bindings.md)).

A folder that a person deleted stays deleted, and `diff` shows it. In a
rebuild it fails the compatibility check. The repair is in Git: restore the
folder, or record a retirement decision for the target.

### Names in Git

- **GIT-35** Bootwright MUST name an Application file
  `argocd/clusters/<cluster>/<add-on>-<step>.yaml`, and for a `repeatable`
  add-on the add-on folder `<add-on>-<binding>/` and the file
  `<add-on>-<binding>-<step>.yaml`.
- **GIT-36** Bootwright MUST give an Application the name of its file,
  without `.yaml`.
- **GIT-37** If two steps would get the same name on one cluster, or two
  repositories the same project on one server, `validate` MUST refuse
  (`git.invalid`).

For a binding that targets a Fleet, the step folder and the folder of its
Application file are those of [fleet](fleet.md).

### A step with `source: repository`

A step with `source: repository` ([packages](packages.md)) applies people's
content in the binding's `spec.gitOps.path`, not an add-on folder. GIT-38
and GIT-39 take the place of the folders of GIT-31; the Application file
follows GIT-35. Without `perCluster`, every selected cluster applies `<path>/`
as plain YAML, kustomize or Helm under the [project restrictions](engine.md).

- **GIT-38** Where a binding declares a path without `perCluster`, Bootwright
  MUST create the folder, with one empty file `.gitkeep`, only when it is
  missing and the step is new.
- **GIT-39** Where a binding declares `perCluster: true`, Bootwright MUST
  seed only missing files of a new step, including `<path>/metadata.yaml`,
  `<path>/common/<step>/` with a kustomize Component of no resources, and
  `<path>/clusters/<cluster>/<step>/` with a Kustomization that builds on it.
- **GIT-40** If a path leaves the repository, lies under `argocd/`, or equals
  or contains another binding's path or add-on folder in the same
  repository, `validate` MUST refuse (`git.invalid`).

### A new package version

- **GIT-41** For an existing folder Bootwright MUST preserve operator edits.
  Compare the previous admitted package, current Git tree and proposed
  package. Show conflicts, affected consumers, changed inputs, step
  identities, outputs, ownership and cleanup in the migration review.
  A person merges `catalog addon export` into the existing templates,
  overlays and `metadata.yaml`. Deleting a step requires a disposition.
- **GIT-42** Bootwright MUST block affected runs on a version mismatch
  (`compatibility.not-compatible`). Check the proposed `foundation` binding
  and layer commits together with [candidate validation](compatibility.md).
  First rehearse in an isolated cohort using a separate copy of shared
  templates. A change to `common/` affects every consumer. Approve that
  exact set before promotion.
- **GIT-43** Bootwright MUST record package identities in the operation and
  recovery material, without requiring a user-supplied digest in Git.
- **GIT-44** To reactivate a retired identity, Bootwright MUST require
  a reviewed selection, proof of the prior disposition and explicit
  approval of the named identity. Preserve existing content. If native
  ownership conflicts, block with `safety.foreign`.

For coordinated updates, merge the approved `foundation` intent first.
Hold affected operations until the matching layer is ready. Do not expose a
new layer while its prerequisites are pending. If the change cannot safely
pass through each intermediate state, split it into compatible changes or
keep it blocked.

### A rebuilt server

- **GIT-45** Bootwright MUST fence the old writer before republishing after
  loss. Restore the chosen commits and verify group, project and branch
  policies, DNS, TLS and renewed credentials before opening writes.
  Check authenticated fetch from every surviving engine and verify a fresh
  authorized reconciliation. Keep restored roots and children pinned until
  [recovery](../lifecycle/state.md) permits branch tracking.
  Any missing evidence blocks the affected transfer.

Recreating projects preserves the independently stored Git objects. It
cannot restore users, merge requests, unmirrored refs or changes after the
selected copy. Restoring those requires a separate GitLab backup and its
secrets. Report the missing interval and outstanding restores.

### The `git repo` commands

[commands](../cli/commands.md) lists the commands and their flags.
`git repo list` and `git repo sync` show the state of each repository, as of
the last sync back:

| State | Meaning |
| --- | --- |
| `in-sync` | The server's branch equals the copy's branch. |
| `behind` | The server has commits that the copy lacks, and a sync back takes them. |
| `ahead` | The copy has commits that the server lacks. A publish pushes them. |
| `diverged` | Neither branch continues the other, or a lost controller left the copy without commits. |
| `not-published` | The repository is not on the server yet. |
| `unreachable` | The server did not answer. |

- **GIT-46** `git repo list`, `git repo log` and `git repo clone` MUST read
  only the copy and the result of the last sync back.
- **GIT-47** `git repo log` MUST list the commits of the copy's branch,
  newest first, and only those that change `--path` when it is given, at
  most `--limit` of them (default 50).
- **GIT-48** `git repo sync` and `git repo publish` without `--name` MUST act
  on every declared repository.
- **GIT-49** If the folder of `git repo clone --output-dir` exists and is not
  empty, Bootwright MUST refuse before it writes (`cli.usage`).
- **GIT-50** When the repository is published, `git repo clone` MUST set the
  server's address as the remote of the clone.
- **GIT-51** When the operator runs `git repo publish --force`, Bootwright
  MUST make the server's branch equal to the copy's branch, as a `data-loss`
  effect that names each server commit that is lost. This requires a
  temporary administrator grant for the affected branch, an exact
  expected remote commit and the normal candidate checks. Restore and
  verify branch protections on every exit, including interruption recovery.
  Block further writes until protection is proved.
- **GIT-52** If the operator runs `git repo publish` without `--force` on a
  diverged repository, Bootwright MUST refuse (`git.diverged`).
- **GIT-53** If the server does not answer, `git repo publish` MUST refuse
  (`git.server-required`).
- **GIT-54** If the repository is still declared, `git repo delete` MUST
  refuse (`destroy.in-use`).
- **GIT-55** `git repo delete` MUST NOT change anything on the Git server.

`git repo publish`, `git repo import` and `git repo delete` are refused while
an operation runs in the context ([safety](../lifecycle/safety.md)).
`git repo delete` of a copy with commits that the server lacks is a
`data-loss` effect. While the server is lost, a person repairs a GitOps
repository with `context update --repository <name> --from-dir <dir> --local`
([state](../lifecycle/state.md)).

## Scenarios

### GIT-S1 First publication

Proves: GIT-7, GIT-9, GIT-10, GIT-14, GIT-16, GIT-31.

- Given a new context and an empty Git service
- When the operator runs `bootwright apply`
- Then Bootwright prepares the bootstrap folders locally, verifies the
  managed projects and publishes the initial commits
- And engine steps read protected staging branches before activation

### GIT-S2 A person changes a value in Git

Proves: GIT-1, GIT-19, GIT-22, GIT-33.

- Given a handed-off MetalLB address pool
- When a reviewed change to the address range reaches Git
- Then the engine applies it and sync back preserves it in the copy
- And `apply` leaves that folder alone

### GIT-S3 The server's history diverged

Proves: GIT-18, GIT-23, GIT-28, GIT-29.

- Given a person force-pushed `main` of `platform/governance`
- When the timer syncs back
- Then the copy stays on its last commit and the state is `diverged`
- And the next `apply` refuses with `git.diverged` and pushes nothing
- When the operator runs `bootwright git repo import --name governance`
- Then the plan shows a `data-loss` effect that names the commits of the
  copy that become unreachable, and asks for the acceptance id

### GIT-S4 A new version of a package

Proves: GIT-41, GIT-42, GIT-31.

- Given `fdf-external-ceph` 0.1.0 on all four clusters from `infra-basic`
- When the operator sets the `data-foundation` binding to 0.2.0 in
  `foundation` and runs `bootwright apply`
- Then the four add-on runs are blocked, because `metadata.yaml` still names
  0.1.0, and nothing changes on the clusters
- When a person checks both revisions, rehearses the migration and merges
  the reviewed 0.2.0 templates and `metadata.yaml` together
- Then the next `apply` unblocks the add-on runs and writes only the folders
  of steps that are new in 0.2.0

### GIT-S5 The Git server does not answer

Proves: GIT-25, GIT-27.

- Given `git.example.test` does not answer
- When the timer syncs back
- Then each published repository shows `unreachable`, and no copy changes
- And `bootwright apply` gives the note `git.server-unreachable` and uses the
  copies only for observation and already authorized independent work
- And `git repo list` shows the time of the last sync back that succeeded

### GIT-S6 A concurrent merge wins

Proves: GIT-11, GIT-12, GIT-34.

- Given a ready staged step and a root that tracks the existing branch
- When an unrelated merge moves that branch before activation
- Then the conditional push fails and the new child remains pinned
- And an explicit replan rechecks the merged content before activation

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `git.diverged` | refused | GIT-18, GIT-52, and `context update` of a published `foundation` ([state](../lifecycle/state.md)) | Choose: `bootwright git repo import --name <n>` keeps the server's history; `bootwright git repo publish --name <n> --force` keeps the copy. |
| `git.server-unreachable` | note | GIT-25 | Restore access and sync before starting new work. Check the last successful independent copy. |
| `git.server-required` | refused | GIT-30, GIT-53, and `context update` or `context init --from-git` ([state](../lifecycle/state.md)): the command must reach the Git server, and the repository is not published, or the server does not answer or refuses the push. | Read the server's message. Run the same command when the server answers. To publish first, run `bootwright apply`. For `context update` while the server is lost, run it with `--local`. |
| `git.invalid` | refused | GIT-4, GIT-37, GIT-40: a `GitServer`, a `GitRepository` or a binding path breaks a rule of this file: the server binding, a repository name, or a path inside `argocd/` or overlapping another. | Correct the field that the message names, then run `bootwright validate`. |

GIT-12 and GIT-15 raise `apply.step-failed` ([apply](../lifecycle/apply.md)), GIT-54
raises `destroy.in-use` ([destroy](../lifecycle/destroy.md)), and GIT-49
raises `cli.usage` ([cli](../cli/cli.md)).

## Fields

### GitServer

The managed Git server: the binding that installs it, and its address. All
fields are `initial`: a change is a note, and it takes effect when the server
is built again.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed` | object | yes | | initial | The managed form. It is the only form. |
| `spec.managed.addonBindingRef` | string | yes | | initial | The `AddonBinding` that installs the server. It selects exactly one `OpenShiftCluster`. Its add-on delivers `gitServer` with the outputs `url`, `writeCredentials`, `readCredentials` and `trustBundle`. |
| `spec.managed.url` | string | yes | | initial | The stable `https` address of the server, for Bootwright and the engines. The operator makes its DNS name point to the server. |

See the [managed server](../../examples/cloud-platform/input-files/git/servers/gitlab.yaml).

### GitRepository

One repository on a Git server. The example names each GitOps repository
after its layer.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.description` | string | no | | live | Text for people. `git repo list` and `get` show it. |
| `spec.serverRef` | string | yes | | initial | The `GitServer` that holds the repository. |
| `spec.project` | string | yes | | initial | The project path on the server, for example `platform/infra-basic`. Unique on one server (GIT-37). |
| `spec.branch` | string | no | `main` | initial | The branch that Bootwright writes and fetches, and that the engines follow. |
| `spec.syncBack.interval` | duration | no | `10m` | live | How often the context's timer syncs back the published repository (GIT-19). |

### AddonContent

The file `metadata.yaml` of an add-on folder, or of a path with `perCluster`.
Bootwright writes it once and never applies it to a cluster. After that, Git
owns it: Bootwright reads it at every plan, so every field is `live`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `metadata.name` | string | yes | | live | The name of the folder: the add-on, or `<add-on>-<binding>` for a `repeatable` add-on. |
| `spec.addon.name` | string | yes | | live | The add-on. |
| `spec.addon.version` | string | yes | | live | The package version that the folder's content follows. A person changes it (GIT-42). |
| `spec.steps[]` | list | yes | | live | The `k8s` steps that have a step folder. |
| `spec.steps[].name` | string | yes | | live | The name of the step and of its folder. |
| `spec.steps[].renderer` | string | yes | | live | How the step folder builds: `kustomize` or `helm`. |

See [FDF metadata](../../examples/cloud-platform/gitops-repos/infra-basic/fdf-external-ceph/metadata.yaml).
