# Compatibility check

- **Area:** `compatibility` (rules `COMPATIBILITY-n`, codes `compatibility.*`)
- **Owns:** Checks of candidate and selected commits, the review and closure
  files of a publication, the compatible mark, repairs
- **Related:** [git](git.md), [engine](engine.md), [versions](versions.md),
  [input](../lifecycle/input.md), [evidence](../lifecycle/evidence.md)

## Model

A check answers one question: do these exact commits still agree with the
`blueprint`, the packages and the clusters? It fixes the `blueprint` commit,
the commit of each GitOps repository, the packages, the renderers, the
targets and the release choices. It covers every affected add-on run and its
dependencies, and every other user of a changed shared template.

| Level | Passes when | Reads |
| --- | --- | --- |
| 1. Whole | Files exist and step folders build offline. | The pinned trees and the renderer versions. |
| 2. Contract | Binding, package, rendered objects, gates, children and project limits agree. | Level 1, `blueprint`, catalog and records. |
| 3. Plan | A rebuild has all its steps, routes and dependencies. | The complete set, the declared sources and vendor evidence. |

| Trigger | Checks | A failure |
| --- | --- | --- |
| Publication | All three, on the complete candidate | Blocks the publication. |
| Sync back | 1 and 2, on new commits | Is reported. |
| `apply`, preview included | 1 and 2 on affected runs; 3 before a rebuild | Blocks the dependent runs, or the whole rebuild. |
| `git check` | All three, on the requested copies and their dependencies | Is reported. Nothing changes. |

What each check includes:

- A first write checks the prospective tree. A staged step checks the prepared
  engine file. Only the file of an activated child must already exist in the
  engine repository.
- A retained run is checked against its recorded recipe. Detached and removed
  runs are left out.
- Level 3 includes steps outside Git and the engine itself.

The **compatible mark** is the newest commit of a GitOps repository that
passed levels 1 and 2 at a sync back. It is information for a person:
`git list` and `git log` show it. `blueprint` and the engine repository hold no
step folder, so they have no compatible mark.

### Who answers what

| Question | Answered by |
| --- | --- |
| Does a folder build? | The core, with `kustomize build` or `helm template` with `--kube-version` and `--api-versions` |
| Does the engine render the same content? | The engine implementation: `render` gives the child, and `observe` gives the live instance and its renderer profile |
| Do the rendered objects fit a gate? | The gate implementation, with its pure `validate` |
| Is a release folder valid, and does its source have the release? | The cluster implementation |
| Which versions run now? | The `observe` of the cluster and the `check` of each gate |

[Interfaces](../core/interfaces.md) defines these operations.

## Rules

### Level 1: whole

- **COMPATIBILITY-1** Bootwright MUST fail an add-on run when a step folder or
  an engine file is missing that its activation state requires.
- **COMPATIBILITY-2** A missing or invalid required `metadata.yaml` MUST fail
  every add-on run that reads that `AddonContent`.
- **COMPATIBILITY-3** Each step folder MUST build offline for each target.
- **COMPATIBILITY-4** Bootwright MUST check the selected trees without
  contacting the Git server.
- **COMPATIBILITY-5** A binding with `gitOps.path` MUST have a folder at that
  path that builds.
- **COMPATIBILITY-6** Bootwright MUST allow a plain path without `perCluster`
  to omit `metadata.yaml`.

### Level 2: contract

- **COMPATIBILITY-7** Bootwright MUST check `metadata.yaml` against the
  binding and the package: name, version, steps and renderers.
- **COMPATIBILITY-8** Bootwright MUST verify in the rendered objects
  everything that a check or a [gate](packages.md) of the package needs,
  overlays and shared templates included. The gate implementation compares
  the effective objects with the inputs. Where an operator creates an object
  later, it checks the rendered parent and the expected identity. At
  execution the gate MUST find the matching live object before it approves.
- **COMPATIBILITY-9** Bootwright MUST verify each namespace that the templates
  declare and that `placeSecrets` needs.
- **COMPATIBILITY-10** A step that is in the [bootstrap set](engine.md) of a
  first build, when no managed Git server works yet, MUST render without a hook
  or an order that only Helm or the engine executes, also after such a server
  works: the same content must build it again. This covers the Helm annotations
  `helm.sh/hook` and `helm.sh/hook-weight`, and each annotation that the
  engine implementation names.
- **COMPATIBILITY-11** A release folder MUST NOT force an update past a check
  of the vendor. The cluster implementation names the field.
- **COMPATIBILITY-12** Bootwright MUST verify each [child](engine.md) by name,
  namespace, repository URL, path, branch or commit, renderer and its
  parameters, project, cluster and destination namespace. It MUST resolve an
  approved source to its exact commit. It MUST refuse an extra source, an
  unsupported override, a child that creates children, an unbound child, a
  resource outside the access policy, and two owners of one object.

### Level 3: plan

- **COMPATIBILITY-13** Bootwright MUST compute the rebuild across targets and
  layers, and check what this table names. It MUST fail on a cycle, a missing
  dependency or a recovery prerequisite without proof.

  | Case | Checked |
  | --- | --- |
  | Always | Package identity, authority, rendering, native prerequisites, Secret references, retained content, order and access |
  | Managed Git server | The [bootstrap set](engine.md) of a first build, and that its prerequisites can start before publication |
  | External Git server | The independent route to it |
  | Only direct delivery | No layer, publication or engine check |

- **COMPATIBILITY-14** Bootwright MUST verify the selected
  [release method](versions.md) with the cluster implementation: installers,
  payloads, signatures, sources of the packages and transition evidence.
  Missing material fails that route. A replay route is checked as a declared
  sequence with its end, whatever the order of the commits is.
- **COMPATIBILITY-15** A required source that is not available MUST give
  `compatibility.source-unknown`. Unknown never passes. A check that needs a
  cluster that does not exist yet stays listed as a prerequisite of the
  execution.
- **COMPATIBILITY-37** Bootwright MUST verify each resolved target of changed
  content, with its [address allocations](../lifecycle/input.md), shared
  templates, objects that a controller owns, and project limits. It MUST
  refuse a parent route or a policy that a delegated writer added.
- **COMPATIBILITY-41** An approved migration that has changed only the
  `blueprint` MUST stay pending until the matching layer passes. Intent that
  waits never permits an incompatible deployment.

### Evidence and scope

- **COMPATIBILITY-42** Bootwright MUST report candidate compatibility, live
  state and release rebuild routes separately. A missing observation leaves
  the affected check unknown. A passing release route covers only the
  installer artifacts and the selected path; data, access and backups are
  proved in [recovery](../lifecycle/recovery.md).
- **COMPATIBILITY-43** A check of a candidate MUST NOT use a credential, a
  connection detail or a destination that the candidate supplies. Before a
  release change is published, Bootwright MUST check the enrolled destination
  and the vendor's own recommendation again.
- **COMPATIBILITY-44** Only a live check of the matching installed engine step
  may use its pinned [local trust input](packages.md). Missing trust evidence
  MUST be reported without a value.

A check of one named repository includes its affected consumers and their
prerequisites. A changed `blueprint` needs full admission.

### Before publication

- **COMPATIBILITY-16** Before each publication, the plan MUST show the
  repository, its project identity, URL and branch, the observed base, the
  exact candidate commit, the changed folders, and each cluster whose engine
  follows the branch. The acceptance id covers them
  ([consent](../lifecycle/consent.md)).
- **COMPATIBILITY-17** Bootwright MUST run all three levels on a complete
  candidate, and MUST NOT publish one that fails a level or lacks its proof.
  When a base or a checked input moves, every affected commit is checked
  again. The plan lists a change of the engine folder, of bootstrap
  dependencies or of access under its own heading. Automated writers use the
  same checks.
- **COMPATIBILITY-38** To publish to a branch that an active engine already
  follows MUST be a `trust` effect. The first publication of a branch that no
  engine follows yet is an ordinary change. In the engine repository the engine
  folder of the pair counts, not the branch.
- **COMPATIBILITY-51** Before each push, Bootwright MUST know that the server
  protects the branch, from the first row that holds. Without it, it blocks
  the publication (`git.protection-required`).

  | Server | Proof |
  | --- | --- |
  | Managed | The server implementation reads the policy of the branch, and sets it when Bootwright owns the project. |
  | External, and its API shows the policy to the given login | What the API shows. |
  | External, otherwise | The confirmation `branch-protected`. Its record holds for that repository and branch until the login, the project or the branch changes. |

- **COMPATIBILITY-54** A repository is **administrative** when a `GitOpsEngine`
  names it, or a `GitOpsBinding` with `access.admin: true`: who changes it
  administers clusters. Before each push to one, and before it activates a pair
  that reads one, Bootwright MUST know who else can change its branch. Without
  that it blocks (`git.protection-required`).

  | Server | Proof |
  | --- | --- |
  | Managed | The server implementation reads the `writers`: each account, group, role and key that can push or merge, inherited ones too. The controller's own logins and the administrators of the server always can, and are not listed. |
  | External | The confirmation `administrators-only`. It lasts as `branch-protected` does. |

- **COMPATIBILITY-55** The first list of `writers`, and each added writer or
  cluster, MUST be a `trust` effect that names the repository, the writers and
  the clusters that they can administer through it. The next plan that writes
  there or activates a pair shows an addition. Nothing stops an engine that
  already follows the branch.
- **COMPATIBILITY-56** When a project that the operation creates has `writers`,
  for example from its group, Bootwright MUST block each push to it in that
  operation (`git.protection-required`). The next plan lists them like any other
  first list.
- **COMPATIBILITY-45** Bootwright MUST read the remote branch again before and
  after the write. It MUST recover a lost response only when the server holds
  the approved result.
- **COMPATIBILITY-46** For a [staged layer](git.md) whose candidate differs
  from the base, Bootwright MUST push the candidate to a staging branch
  `bootwright-stage-<commit>` first. COMPATIBILITY-51 holds for that branch
  too.
- **COMPATIBILITY-47** A retry MUST use an existing staging branch only at
  the candidate commit. The branch stays while a child or a recovery point
  needs it.

A conditional push covers one branch. For a migration over several
repositories, the proposed set and each deployable state between are checked
under the [migration rules](git.md).

A team that wants a second person before each publication turns on the
[second approver](../lifecycle/consent.md#second-approver), or protects the
branch with a merge check on the server. That check can run
`git check --candidate` on its own runner, offline and without a credential.

### Render parity

A cluster can get content from two renderers: the controller before the
transfer and the engine after it. Both must give the same objects.

- **COMPATIBILITY-48** Before a child applies anything, Bootwright MUST
  compare its own render of each step with the manifests that the engine
  itself rendered: from the live child, at the exact commit and options
  (`rendered` of the [engine](engine.md)). A copy of the controller's render,
  or the word "synced" of the engine, is no such proof.
- **COMPATIBILITY-52** The comparison MUST ignore only the order of documents
  and the labels and annotations that the implementation names as set by the
  engine itself. The order of arrays and every other value count. A
  difference blocks the step (`engine.invalid`) and names the object and the
  field, never a value.
- **COMPATIBILITY-53** Bootwright MUST repeat the comparison when the engine
  instance, its renderer process or the configuration of that process
  changed since.

### History replacement

- **COMPATIBILITY-39** `git publish --force` MUST be the only way to replace
  history ([git](git.md)). Bootwright MUST NOT change branch protection for it
  or widen the right to force a push for any writer. The administrator of the
  server opens the exception for that one update.
- **COMPATIBILITY-49** For managed Git, the server implementation MUST verify
  the project identity, ownership, branch policy and the end of temporary
  grants, before and after the attempt. If the server has no independent way
  to permit one single update, Bootwright MUST refuse the operation.
- **COMPATIBILITY-40** Bootwright MUST record the intent, with both commits,
  before it tries a replacement push. After any outcome, an interruption
  included, it MUST block further publication of that repository
  (`git.protection-required`) until COMPATIBILITY-51 holds again. A
  confirmation from before the attempt does not count.
- **COMPATIBILITY-50** An import only reads. The plan MUST name the actual
  head of the server, and Bootwright MUST verify the recorded project, branch,
  reader grant and branch protection. It MUST check the imported copy again
  before it reports compatibility. An import that would discard local commits
  also needs [acceptance](../lifecycle/consent.md).

### When the check runs

- **COMPATIBILITY-18** At sync back Bootwright MUST run levels 1 and 2 on new
  commits, commits of operations included, and check the dependents of
  changed bindings, packages or policies again.
- **COMPATIBILITY-19** Bootwright MUST compare fetched trees with the head of
  the `blueprint` copy.
- **COMPATIBILITY-20** Bootwright MUST record the newest passing commit with
  the inputs that it checked, and drop evidence whose inputs changed.
- **COMPATIBILITY-21** Bootwright MUST report
  `compatibility.commit-not-compatible` with the failing commit, folder and
  level.
- **COMPATIBILITY-22** Before any `apply` effect, preview included, Bootwright
  MUST run levels 1 and 2 on affected runs and their prerequisites.
- **COMPATIBILITY-23** Before a rebuild, Bootwright MUST run level 3 on the
  complete selected set. For disaster recovery that is the entire selected
  [recovery point](../lifecycle/recovery.md).
- **COMPATIBILITY-24** Bootwright MUST move the compatible mark only at sync
  back.

### What a failure blocks

- **COMPATIBILITY-25** If an add-on run fails a level in a plan, Bootwright
  MUST block it with `compatibility.not-compatible` and MUST NOT start any of
  its steps. Its dependents are blocked too. Independent work continues as
  [apply](../lifecycle/apply.md) states.
- **COMPATIBILITY-26** Any required check that fails during a rebuild MUST
  prevent the first effect of the entire rebuild.
- **COMPATIBILITY-27** A `compatibility.not-compatible` diagnostic MUST name
  the repository, the commit, the folder, the level, what Bootwright expects,
  what Git holds, and the compatible mark.
- **COMPATIBILITY-28** Bootwright MUST NOT change a GitOps repository or its
  copy because of a check.

### The two repairs

When a package and Git disagree, the operator chooses one:

1. Revert the commit in Git. History is not rewritten.
2. Move to a package version that fits. Review the binding, `metadata.yaml`
   and the changes of the templates together.

- **COMPATIBILITY-29** Bootwright MUST NOT build a folder that fails the check
  from an older commit, the compatible mark included.
- **COMPATIBILITY-30** A `compatibility.not-compatible` diagnostic MUST name
  the failed check and the repairs that apply. For a package mismatch it
  gives both. `next` holds a command to inspect, and `details.alternatives`
  the commands of which the operator runs one.
- **COMPATIBILITY-31** While the Git server is [lost](git.md), Bootwright MUST
  name `git update --name <name> --from-dir <dir> --local` as the local
  repair. It MUST check the changed set again, and needs a new recovery
  approval before it restores the set. A network outage alone never permits
  recovery.

### `git check`

- **COMPATIBILITY-32** `git check` MUST run all levels at the heads of the
  copies, unless `--candidate <name>=<commit>` selects another commit. The
  option is given once per proposed repository, `blueprint` included. It takes
  a full commit ID that exists locally. A duplicate name, an unknown
  repository or a missing commit is refused (`cli.usage`). `--name` narrows
  the report but never leaves out an affected dependency.
- **COMPATIBILITY-33** `git check` MUST leave copies and marks unchanged and
  report all selected commits and sources. A candidate check never uses a
  live cluster credential.
- **COMPATIBILITY-34** Without a choice, Bootwright MUST report direct
  installation and replay separately when the releases differ. At least one
  method must be verifiable. A missing optional route makes replay
  unavailable; a route that exists must validate. Bootwright never selects a
  method: [apply](versions.md) needs an explicit choice.
- **COMPATIBILITY-35** Without `--candidate`, `git check` MUST report each
  cluster where a version that Git names differs from the installed one: the
  release of the cluster and each version that a gate reads (`versions` of its
  `check`). The note is
  `versions.running-differs-from-git` ([versions](versions.md)), and it fails
  nothing.
- **COMPATIBILITY-36** If a cluster gives no answer, `git check` MUST report
  its installed versions as `unknown`. It shows failed checks before detailed
  evidence. When a new context lacks installation or publication evidence, it
  points to offline preflight for the first provisioning. Missing evidence
  still blocks compatibility.

`git check` reports each failed level as `compatibility.not-compatible`. It
reads the copy as it is and says when the copy was last synced.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `compatibility.not-compatible` | blocked | COMPATIBILITY-25 | Repair Git: revert the commit, or add a package version that follows Git and name it in the binding and in `metadata.yaml`. While the server is lost, commit the repair with `git update --name <name> --from-dir <dir> --local`. Then run the same command again. |
| `compatibility.source-unknown` | blocked | COMPATIBILITY-15, or a rule of the implementation | Make the declared source answer, then run the same command again. |
| `compatibility.commit-not-compatible` | note | COMPATIBILITY-21 | Repair Git before an `apply` needs the folder. `git check` shows the details. |
