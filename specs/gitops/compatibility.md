# Compatibility check

The compatibility check tells whether Bootwright can still do its part of a
rebuild with what Git holds. It reads the copies of the GitOps repositories
and never changes them. It runs at each sync back, in each plan of `apply`,
and on request. A failure blocks only the add-on runs that read the failing
folder, and what needs them.

- **Area:** `compatibility` (rules `COMPATIBILITY-n`, codes `compatibility.*`)
- **Owns:** what "compatible" means, the three levels, when the check runs,
  the compatible mark, what a failure blocks, the two repairs,
  `git repo check`.
- **Related:** [git](git.md), [versions](versions.md), [engine](engine.md),
  [bindings](bindings.md), [plan](../lifecycle/plan.md),
  [apply](../lifecycle/apply.md), [state](../lifecycle/state.md),
  [output](../cli/output.md)

## Scope

- What `validate` refuses from `foundation` and the catalog (a capability
  that nothing delivers, a package that the catalog lacks, a package of the
  bootstrap set whose templates use a sync wave or a hook):
  [input](../lifecycle/input.md) and [engine](engine.md).
- The copy, sync back and its timer, publish, what Bootwright writes to Git,
  a folder that a person deleted, how a new package version reaches Git:
  [git](git.md).
- The release folder, the rebuild way, `replay` and `direct`:
  [versions](versions.md).
- How a step folder builds offline: [trust](../trust/trust.md). Which
  kustomize and Helm build it: [environment](../api/environment.md).
- Blocked objects, their dependents, and what the plan shows:
  [plan](../lifecycle/plan.md) and [apply](../lifecycle/apply.md).
- Where the compatible mark is kept: [state](../lifecycle/state.md).
- Diagnostic classes and exit codes: [output](../cli/output.md).

## Model

"Compatible" means: Bootwright can still do its part of a rebuild with what
Git holds. The check looks at one commit of one GitOps repository, add-on run
by add-on run, at three levels. An add-on run reads its add-on folder, its
step folders and its Application files, or the folder of its binding's
`gitOps.path`.

| Level | Name | Passes when | Reads |
| --- | --- | --- | --- |
| 1 | whole | The copy holds the step folder and the Application file of every recorded step. Each `metadata.yaml` reads. Each step folder builds offline. | The copy only. |
| 2 | contract | Each `metadata.yaml` names the package version of its binding. What the package's checks and `approve` look at is still in the built content. A folder of the bootstrap set has no sync wave and no hook. A release folder does not set `force`. | The copy, `foundation`, the catalog. |
| 3 | plan | The rebuild plan closes with what only Git knows: every version that the rebuild takes from Git can be read in Git's history, and its release is in the declared source. | The copy and the declared source. |

| When | Levels | Commit | A failure |
| --- | --- | --- | --- |
| At each sync back | 1 and 2 | Each commit after the compatible mark | The compatible mark stays. A note. |
| In each plan of `apply` | 1 and 2 for every add-on run that the plan executes; 3 for every cluster that the plan installs again | The pinned commit | Blocks the add-on run, what needs it, and the install of a rebuilt cluster. |
| `git repo check` | 1, 2 and 3 | The head of the copy | Reported. Nothing is blocked. |

The **compatible mark** is the newest commit of a GitOps repository that
passed levels 1 and 2 at a sync back. It is information for a person:
`git repo list` and `git repo log` show it. No operation builds from it.
`foundation` holds no step folder, so it has no compatible mark.

The check covers what an engine applies: step folders, `metadata.yaml`,
Application files, and the folder of a binding with a path. A folder that
the plan writes for the first time comes from the package and is not checked.
An add-on run with only `ansible` steps has nothing in Git to check. The
engine's own package is never in Git and is never checked. A cluster without
a release folder has nothing for level 3.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Build a kustomize step folder offline | `kustomize build` |
| Build a Helm step folder offline | `helm template`, with `--kube-version` and `--api-versions` |
| Find a sync wave or a hook in built content | The Argo CD annotations `argocd.argoproj.io/sync-wave` and `argocd.argoproj.io/hook`; the Helm annotations `helm.sh/hook` and `helm.sh/hook-weight`, which Argo CD maps to its own hooks and waves |
| Find a forced update in a release folder | The `ClusterVersion` field `spec.desiredUpdate.force` |
| Read the versions that Git named for a cluster | The Git history of the cluster's release folder, in the copy |
| Find a release in the declared source | The OpenShift release image of that version in the declared registry or mirror, read with `oc adm release info` |
| Read the installed versions (`git repo check`) | The `ClusterVersion` status; the `Subscription` field `status.installedCSV` |

## Rules

### Level 1: whole

- **COMPATIBILITY-1** If the copy lacks the step folder or the Application
  file of a recorded step, Bootwright MUST fail level 1 for the add-on run of
  that step.
- **COMPATIBILITY-2** If the `metadata.yaml` of an add-on folder that holds a
  recorded step is missing, or does not read as an `AddonContent` object,
  Bootwright MUST fail level 1 for every add-on run that reads that folder.
- **COMPATIBILITY-3** If a step folder does not build offline for one of its
  target clusters, Bootwright MUST fail level 1 for the add-on run of that
  step.
- **COMPATIBILITY-4** Bootwright MUST run level 1 from the copy alone,
  without any contact with the Git server.
- **COMPATIBILITY-5** Where a binding has a `gitOps.path`, Bootwright MUST
  fail level 1 for its add-on run when the folder at that path is missing or
  does not build.
- **COMPATIBILITY-6** Where a binding with a `gitOps.path` does not set
  `perCluster`, Bootwright MUST NOT fail a level because the folder has no
  `metadata.yaml`.

### Level 2: contract

- **COMPATIBILITY-7** If a `metadata.yaml` names another package version than
  the binding of its add-on run, Bootwright MUST fail level 2 for every
  add-on run that reads that folder.
  Rests on DEC-76.
- **COMPATIBILITY-8** If an object that a check or the `approve` of a step
  names is declared by the package's templates and is missing from the
  step's built content, Bootwright MUST fail level 2 for that add-on run.
- **COMPATIBILITY-9** If the namespace that a `placeSecrets` step writes into
  is declared by the package's templates and is missing from the built
  content of the add-on run, Bootwright MUST fail level 2 for that add-on run.
- **COMPATIBILITY-10** If a step folder of an add-on run of the bootstrap set
  uses a sync wave or a hook, Bootwright MUST fail level 2 for that add-on
  run.
- **COMPATIBILITY-11** If a release folder sets `force` on an update,
  Bootwright MUST fail level 2 for the add-on run that reads it.

Level 2 holds what Bootwright itself touches in the built content. Only a
rebuild, for example in a lab, proves that the content works on a cluster.

### Level 3: plan

The versions that a rebuild takes from Git are: with `replay`, each later
version that Git named for the cluster, in order; with `direct`, the version
that Git names now ([versions](versions.md)).

- **COMPATIBILITY-12** If a version that the rebuild of a cluster takes from
  Git cannot be read in the history of the cluster's release folder in the
  copy, Bootwright MUST fail level 3 for that cluster.
- **COMPATIBILITY-13** If the release of a version that the rebuild of a
  cluster takes from Git is not in the declared source, Bootwright MUST fail
  level 3 for that cluster.
- **COMPATIBILITY-14** If the declared source gives no answer, Bootwright
  MUST report level 3 of that cluster as `compatibility.source-unknown` and
  MUST NOT report it as passed.

### When the check runs

- **COMPATIBILITY-15** At each sync back, Bootwright MUST run levels 1 and 2
  on each commit of a GitOps repository's copy after its compatible mark (on
  every commit when it has no mark), the commits that operations pushed
  included.
- **COMPATIBILITY-16** At a sync back, Bootwright MUST compare the content
  with the bindings at the head of the `foundation` copy.
- **COMPATIBILITY-17** After the check of a sync back, Bootwright MUST move
  the compatible mark to the newest commit that passed levels 1 and 2.
- **COMPATIBILITY-18** If a checked commit fails at a sync back, Bootwright
  MUST give the note `compatibility.commit-not-compatible` with the commit,
  the folder and the level.
- **COMPATIBILITY-19** Before the first effect of an `apply`, `--dry-run`
  included, Bootwright MUST run levels 1 and 2 at the pinned commits for
  every add-on run that the plan executes.
- **COMPATIBILITY-20** When the plan of an `apply` installs a cluster again,
  Bootwright MUST run level 3 for that cluster before the first effect.
- **COMPATIBILITY-21** Bootwright MUST move the compatible mark only at a
  sync back.

The plan shows the result of the check. A done add-on run that the plan does
not execute is not checked in the plan; a sync back reports a failure in its
folder.

### What a failure blocks

- **COMPATIBILITY-22** If an add-on run fails a level in a plan, Bootwright
  MUST block it with `compatibility.not-compatible` and MUST NOT start any of
  its steps.
- **COMPATIBILITY-23** When a plan installs a cluster again and an add-on
  run on that cluster or level 3 of that cluster fails, Bootwright MUST NOT
  start the install of that cluster.
- **COMPATIBILITY-24** A `compatibility.not-compatible` diagnostic MUST name
  the repository, the commit, the folder, the level, what Bootwright expects,
  what Git holds, and the compatible mark.
- **COMPATIBILITY-25** Bootwright MUST NOT change a GitOps repository or its
  copy because of a check.

Everything that needs a blocked add-on run is blocked with it, and every
other branch of the plan continues ([apply](../lifecycle/apply.md)). A
rebuilt cluster that would miss part of its content is not started at all.

### The two repairs

The repair is in Git, in one of two ways:

1. Revert the commit in Git. History is not rewritten.
2. Make a package version that follows Git, add it to the catalog, and name
   it in the binding and in `metadata.yaml`.

- **COMPATIBILITY-26** Bootwright MUST NOT build a folder that fails the
  check from an older commit, the compatible mark included.
- **COMPATIBILITY-27** The `next` of `compatibility.not-compatible` MUST name
  both repairs.
- **COMPATIBILITY-28** While the Git server of the repository does not answer
  or is lost, the `next` of `compatibility.not-compatible` MUST name
  `context update --repository <name> --from-dir <dir> --local` as the way to
  commit the repair.

The next publish pushes a local commit ([git](git.md)). The repaired commit
passes at the next sync back or in the next plan.

### `git repo check`

- **COMPATIBILITY-29** `git repo check` MUST run levels 1, 2 and 3 on the
  head of each named copy, or of every GitOps repository when no name is
  given.
- **COMPATIBILITY-30** `git repo check` MUST leave the copies and their marks
  unchanged.
- **COMPATIBILITY-31** For level 3, `git repo check` MUST check every cluster
  that has a release folder as if `apply` installed it again with `replay`.
- **COMPATIBILITY-32** `git repo check` MUST report each cluster where a
  version that Git names differs from the installed version, the OpenShift
  release and each OLM operator, with the note
  `versions.running-differs-from-git` ([versions](versions.md)).
- **COMPATIBILITY-33** If a cluster gives no answer, `git repo check` MUST
  report its installed versions as `unknown`.

`git repo check` reports each failed level as `compatibility.not-compatible`;
a version difference is a note and fails nothing. It reads the copy as it is
and says when the copy was last synced.

## Scenarios

### COMPATIBILITY-S1 A person changes a folder in Git

Proves: COMPATIBILITY-15, COMPATIBILITY-16, COMPATIBILITY-17.

- Given `infra-basic` with the compatible mark at `1c9e0aa`
- When a person merges a commit `7f3a2c1` that changes a value in
  `metallb/clusters/ocp-east/pool/`
- And the sync back timer fetches it
- Then Bootwright checks `7f3a2c1` at levels 1 and 2 against the bindings of
  the `foundation` head
- And both pass, and the compatible mark moves to `7f3a2c1`

### COMPATIBILITY-S2 A commit removes what `approve` looks at

Proves: COMPATIBILITY-8, COMPATIBILITY-18, COMPATIBILITY-22,
COMPATIBILITY-23, COMPATIBILITY-24.

- Given a commit `a41c9e2` in `infra-basic` that renames the Subscription in
  `fdf-external-ceph/common/operator/`
- When the sync back fetches it
- Then the note `compatibility.commit-not-compatible` names `a41c9e2`, the
  folder and level 2, and the compatible mark stays at `1c9e0aa`
- When `hub-west` is lost and the operator runs `bootwright apply`
- Then the `data-foundation` add-on run on `hub-west` is blocked with
  `compatibility.not-compatible`, and the install of `hub-west` does not start
- And the diagnostic names `a41c9e2`, the folder, level 2 and `1c9e0aa`
- And the done `data-foundation` add-on runs on the other clusters stay as
  they are, and all other work continues

### COMPATIBILITY-S3 The binding moves before Git

Proves: COMPATIBILITY-7, COMPATIBILITY-19, COMPATIBILITY-22,
COMPATIBILITY-27.

- Given `infra-basic/fdf-external-ceph/metadata.yaml` names version `0.1.0`
- When the operator adds `fdf-external-ceph` `0.2.0` to the catalog, sets
  the `data-foundation` binding to `0.2.0`, and runs `bootwright apply`
- Then every `data-foundation` add-on run that the plan executes is blocked
  with `compatibility.not-compatible`, before the first effect
- And the `next` names both repairs: bring the `0.2.0` templates to Git with
  `metadata.yaml` at `0.2.0`, or name a version that follows Git (`0.1.0`)
- When a person commits the new templates and the new version to Git
- Then the next `apply` passes level 2 and the steps act

### COMPATIBILITY-S4 A rebuild finds a deleted folder

Proves: COMPATIBILITY-1, COMPATIBILITY-23, COMPATIBILITY-26.

- Given a person deleted `metallb/clusters/ocp-west/` in `infra-basic`
- And `ocp-west` is lost
- When the operator runs `bootwright apply`
- Then the `load-balancer` add-on run on `ocp-west` fails level 1, and the
  install of `ocp-west` does not start
- And Bootwright does not take the folder from an older commit
- And all work that does not need `ocp-west` continues
- When a person reverts the deletion and the operator runs `apply` again
- Then `ocp-west` is installed

### COMPATIBILITY-S5 A version on the replay path is not in the mirror

Proves: COMPATIBILITY-13, COMPATIBILITY-20, COMPATIBILITY-23.

- Given the release folder of `ocp-west` in `cluster-base` named `4.22.24`
  and then `4.22.27`, and the input file names `4.22.22`
- And the declared mirror lacks the release of `4.22.24`
- When `ocp-west` is lost and the operator runs
  `bootwright apply --release-rebuild replay`
- Then level 3 fails for `ocp-west` and names `4.22.24`, and the install of
  `ocp-west` does not start
- And every other cluster continues

### COMPATIBILITY-S6 A repair while the Git server is lost

Proves: COMPATIBILITY-4, COMPATIBILITY-23, COMPATIBILITY-28.

- Given `hub-east` is lost, so the `gitlab` server is lost
- And `gitlab/common/instance/` in `management` fails level 2
- When the operator runs `bootwright apply`
- Then the `git-server` add-on run is blocked, the install of `hub-east`
  does not start, and the `next` names
  `context update --repository management --from-dir <dir> --local`
- When the operator repairs the folder in a clone from `git repo clone` and
  commits it with that command
- Then the next `apply` passes the check from the copy, without the server,
  and builds `hub-east` and the server again

### COMPATIBILITY-S7 A check on request

Proves: COMPATIBILITY-29, COMPATIBILITY-30, COMPATIBILITY-32.

- Given Git names `4.22.30` for `ocp-east`, and `ocp-east` runs `4.22.27`
- When the operator runs `bootwright git repo check --name cluster-base`
- Then the note `versions.running-differs-from-git` shows both versions for
  `ocp-east`, and the note fails nothing
- And the copy and the compatible mark of `cluster-base` do not change

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `compatibility.not-compatible` | blocked | COMPATIBILITY-22 | Repair Git: revert the commit, or add a package version that follows Git and name it in the binding and in `metadata.yaml`. While the Git server is down, commit the repair with `context update --repository <name> --from-dir <dir> --local`. Then run the same command again. |
| `compatibility.source-unknown` | blocked | COMPATIBILITY-14 | Make the declared source answer, then run the same command again. |
| `compatibility.commit-not-compatible` | note | COMPATIBILITY-18 | Repair Git before an `apply` needs the folder. `git repo check` shows the details. |
