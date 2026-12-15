# Compatibility check

- **Area:** `compatibility` (rules `COMPATIBILITY-n`, codes `compatibility.*`)
- **Owns:** Checks on candidate and selected commits, publication reviews, compatibility
  evidence and repair
- **Related:** [input](../lifecycle/input.md), [git](git.md), [versions](versions.md),
  [engine](engine.md)

## Model

Each check fixes the exact `blueprint` and layer commits, admitted packages,
renderers, target set and release choices. Include every affected run and
its dependencies, including consumers of changed shared templates.

| Level | Passes when | Evidence |
| --- | --- | --- |
| 1. Whole | Files exist and step folders render offline. | Pinned trees and renderer profiles. |
| 2. Contract | Binding, package, resource identities, approvals, Application and project policy agree. | Level 1 plus `blueprint`, catalog and records. |
| 3. Plan | A rebuild has the required steps, routes and dependencies. | The complete set, trusted artifact sources and vendor evidence. |

| Trigger | Checks | Consequence |
| --- | --- | --- |
| Publication | All three on the complete candidate | Block deployment on missing or failed evidence. |
| Sync back | 1 and 2 on new commits | Report differences. |
| `apply` including preview | 1 and 2 on affected runs, 3 before reconstruction | Block failed dependencies, or the whole rebuild. |
| `git check` | All three on requested copies and dependencies | Report without mutation. |

The **compatible mark** is the newest commit of a GitOps repository that
passed levels 1 and 2 at a sync back. It is information for a person:
`git list` and `git log` show it. No operation builds from it.
`blueprint` holds no step folder, so it has no compatible mark.

First writes check the prospective tree. Staged steps check the prepared
Application files. Only activated entries must already exist in the watched
directory. Check retained runs against their recorded recipes and exclude
detached and removed runs. Include non-Git steps and the engine at level 3.
Only a live check of a matching installed engine step may use its pinned
[local trust input](packages.md#inputs). Report missing trust evidence
without disclosing a value or giving a candidate copy a credential.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Build a kustomize step folder offline | `kustomize build` |
| Build a Helm step folder offline | `helm template`, with `--kube-version` and `--api-versions` |
| Find a sync wave or a hook in built content | The Argo CD annotations `argocd.argoproj.io/sync-wave` and `argocd.argoproj.io/hook`; the Helm annotations `helm.sh/hook` and `helm.sh/hook-weight`, which Argo CD maps to its own hooks and waves |
| Find a forced update in a release folder | The `ClusterVersion` field `spec.desiredUpdate.force` |
| Resolve a replay route | The [ReleasePath](versions.md) beside the selected release folder |
| Find a release | `oc adm release info` against the declared registry or mirror |
| Read installed versions | `ClusterVersion` status and Subscription `status.installedCSV` |

## Rules

### Level 1: whole

- **COMPATIBILITY-1** Bootwright MUST fail an add-on run for a missing step folder
  or Application file required at its activation state.
- **COMPATIBILITY-2** A missing or invalid required `metadata.yaml` MUST
  fail every add-on run that reads that `AddonContent`.
- **COMPATIBILITY-3** Each step folder MUST build offline for each target.
- **COMPATIBILITY-4** Bootwright MUST check the selected trees without
  contacting the Git server.
- **COMPATIBILITY-5** A binding with `gitOps.path` MUST have a folder at
  that path that builds.
- **COMPATIBILITY-6** Bootwright MUST allow a plain path without `perCluster` to omit `metadata.yaml`.

### Level 2: contract

- **COMPATIBILITY-7** Bootwright MUST check `metadata.yaml` against the
  binding and package name, version, steps and renderers.
- **COMPATIBILITY-8** Bootwright MUST verify the rendered objects needed
  by checks or approvals that the templates declare. Compare effective
  Subscriptions, channels, catalogs, approval mode and expected CSVs with
  inputs, including changes from overlays and shared templates. Resolve
  a [packaged catalog](versions.md#olm-operators) by name and namespace
  in that same render and compare its image with the declared digest.
  Where an operator creates a Subscription, verify the rendered parent settings
  and expected subscription identity before publication. At execution,
  require the live Subscription, manual policy and matching InstallPlan
  before [approval](packages.md).
- **COMPATIBILITY-9** Bootwright MUST verify each namespace declared by the templates and
  required by `placeSecrets`.
- **COMPATIBILITY-10** A bootstrap step MUST render without sync waves or hooks.
- **COMPATIBILITY-11** A release folder MUST NOT force updates.
- **COMPATIBILITY-12** Bootwright MUST verify each [Application](engine.md)
  by name, namespace, repository URL, path, revision, renderer and parameters,
  project, cluster and destination namespace. Resolve approved sources to
  exact commits. Reject extra sources, unsupported overrides, nested
  Applications, unbound children and resources outside the access policy.
  Check conflicting ownership across rendered objects and engine wiring.

### Level 3: plan

- **COMPATIBILITY-13** Bootwright MUST compute the rebuild across targets
  and layers. Resolve the [bootstrap set](engine.md),
  package identities, Secret references, prerequisites, retained content,
  ordering and access. For a managed server prove its prerequisites can
  start before publication. For external Git verify the independent route.
  Omit layer, publication and engine checks for direct-only work. Check
  package identity, authority, rendering and native prerequisites in all cases.
  Reject a cycle, missing dependency or unproved recovery prerequisite.
- **COMPATIBILITY-14** Bootwright MUST verify the selected [release method](versions.md),
  installers, payloads, signatures and transition evidence, along with
  Ceph sources and operator catalogs. Missing material fails that route.
  Verify an explicit replay sequence and endpoint independent of commit order.
- **COMPATIBILITY-15** An unavailable required source MUST give
  `compatibility.source-unknown`. Unknown never passes. Checks requiring
  a future live cluster remain explicit execution prerequisites.

- **COMPATIBILITY-37** Bootwright MUST verify each resolved target of changed
  content, including address allocations under [the effective range checks](../lifecycle/input.md),
  shared templates, controller-owned objects and project boundaries. Reject
  a parent route or policy introduced by a delegated writer. Keep an approved
  blueprint-only migration pending until the matching layer is verified.
  Never let held intent authorize an incompatible deployment. Recheck every
  affected commit if a base moves.

### Evidence and scope

Report candidate compatibility, live state and release rebuild routes
separately. A missing observation leaves the affected check unknown.
A passing release route covers installer artifacts and the selected
path only. Check data, access and backups through the
[recovery manifest](../lifecycle/state.md#recovery-manifest).
A named repository check includes affected consumers and their
prerequisites. A changed blueprint requires full admission.
Recheck the enrolled destination and native recommendation before
publishing a release change. A candidate cannot redirect live access.

### Before publication

- **COMPATIBILITY-16** Bootwright MUST refuse to publish a candidate
  unless its admitted review (COMPATIBILITY-38) records that a protected
  merge or push check passed on the exact prospective result
  (`git.review-required`).
- **COMPATIBILITY-17** Bootwright MUST invalidate approval if a base or a
  checked input moves. Require administrator review of the watched directory,
  bootstrap dependencies and access changes. Block failing or unproved
  candidates before publication. Automated writers use the same checks.
- **COMPATIBILITY-38** Before each publication of a repository,
  Bootwright MUST admit `/etc/bootwright/reviews/<context-id>/<repository>.json`,
  a protected evidence file as [safety](../lifecycle/safety.md#protected-evidence-files)
  states, with the fields of [Review file](#review-file)
  and at most 15 minutes between `checked` and `expires`. The file MUST
  match the project identity, HTTPS URL, branch, observed base, exact
  candidate set, credential versions and packages of the transition. Each
  intermediate set needs its own file. Bootwright MUST NOT copy the file
  into the blueprint or the recovery archive. It MUST recheck the remote
  ref before and after writing, and MUST recover a lost response only at
  the approved result. A missing, expired or mismatched file grants no
  authority (`git.review-required`).

The operator establishes the protected merge or push check. A trusted
runner checks changed repositories together with dependency commits, with
checker, policy and renderers pinned independently of the proposal. It
never runs candidate playbooks, exposes private values or holds write
credentials. Only the trusted policy service or administrator installs the
review, after verifying all three levels, administrator approval, project
identity, exclusive grant scope, protected history and server enforcement
on the exact transition.

For each child step, `git check` reports `checks.renders` keyed by
step ID. The independent reviewer supplies the [render evidence](#render-evidence)
under `renders` in the same protected review.

Use an isolated, sync-disabled validation Application with the reviewed
source, destination and options when the child does not exist. Obtain
`argocd app manifests` at the exact revision in a trusted job. Pipe the
output to `./scripts/go run ./scripts/tools/renderdigest` in a trusted
checkout. Pass the grant JSON file as its sole argument for a restricted
project. The [digest](../../internal/renderer/digest.go) ignores document
order and preserves array order and values. Check tool configuration,
admission and engine identity independently. Invalidate review on any
change, including configuration mounted outside the Deployment.

Staging can precede the engine render. [ENGINE-21](engine.md) requires
matching evidence before child creation and promotion. Explicit pushes
and history replacements check the reviewed candidate without taking
credentials or connection details from its files. This review places
no ongoing dependency on Bootwright in the cluster.

For a [staged layer](git.md#what-bootwright-writes) whose candidate differs
from the reviewed base, include `stagingBranch` in the review. Its value
is `bootwright-stage-` followed by the complete candidate commit ID.
The `branch` and `base` fields still identify the watched branch and its
expected head. The review covers both refs. Verify protection on the
external server before approval. For managed Git, the [adapter](git.md#managed-server-contract)
sets and verifies the exact staging policy before the push.
A retry may reuse a staging ref only at that commit. Keep the ref while
a child or a recovery point needs it.

- **COMPATIBILITY-39** For [history replacement](git.md), Bootwright MUST
  require in the review a `force` exception with the fields of
  [Review file](#review-file), and MUST refuse ordinary publication with a
  review that holds one (`git.review-required`). Bootwright MUST NOT change
  branch protection or widen force-push rights for any writer. For managed
  Git it MUST verify through the adapter the project identity, ownership,
  branch policy and closure of temporary grants before and after the
  attempt. A managed installation that lacks an independent single-update
  mechanism MUST refuse the operation.
- **COMPATIBILITY-40** Bootwright MUST record the review digest before
  attempting a replacement push. After any outcome, including interruption,
  Bootwright MUST block further publication of that repository
  (`git.protection-required`) until it admits
  `/etc/bootwright/closures/<context-id>/<repository>.json`, a protected
  evidence file as [safety](../lifecycle/safety.md#protected-evidence-files) states, with the fields of [Closure file](#closure-file), even when the
  server already has the requested revision. A closure has no `expires`. It
  stays valid until the next approved replacement.

The external policy service keeps the protected branch policy active and
restricts its exception to the reviewed project, branch, current commit and
replacement commit, for one update. After the attempt it checks branch
protection, revokes the exception and writes the closure.

For an import, identify the actual server head in `commits` and verify the
recorded project, branch, reader grant and branch protection. Import reads
only. A history change that would discard local commits also requires
[sensitive consent](../lifecycle/safety.md). The controller reruns the
content checks against the imported copy before reporting compatibility.

A conditional push covers one branch. For a multi-repository migration
validate the proposed set and each deployable intermediate state under
the [migration rules](git.md). An independent runner
can check day-2 changes with Bootwright offline. A later sync can only
report differences.

### When the check runs

- **COMPATIBILITY-18** At sync back Bootwright MUST run levels 1 and 2 on
  new commits, including operation commits. Recheck dependents of changed
  bindings, packages or policies.
- **COMPATIBILITY-19** Bootwright MUST compare fetched trees with the `blueprint` copy head.
- **COMPATIBILITY-20** Bootwright MUST record the newest passing commit and checked inputs.
  Invalidate stale evidence.
- **COMPATIBILITY-21** Bootwright MUST report `compatibility.commit-not-compatible` with
  the failing commit, folder and level.
- **COMPATIBILITY-22** Before any `apply` effect, preview included,
  Bootwright MUST run levels 1 and 2 on affected runs and prerequisites.
- **COMPATIBILITY-23** Bootwright MUST run level 3 on the complete selected set before a rebuild.
  For disaster recovery check the entire selected [point](../lifecycle/state.md).
- **COMPATIBILITY-24** Bootwright MUST move the compatible mark only at sync back.

### What a failure blocks

- **COMPATIBILITY-25** If an add-on run fails a level in a plan, Bootwright
  MUST block it with `compatibility.not-compatible` and MUST NOT start any of
  its steps.
- **COMPATIBILITY-26** Any required check that fails during a rebuild MUST
  prevent the first effect of the entire rebuild ([apply](../lifecycle/apply.md)).

- **COMPATIBILITY-27** A `compatibility.not-compatible` diagnostic MUST name
  the repository, the commit, the folder, the level, what Bootwright expects,
  what Git holds, and the compatible mark.
- **COMPATIBILITY-28** Bootwright MUST NOT change a GitOps repository or its
  copy because of a check.

In ordinary operations dependents share the block. Independent work may
continue subject to [apply](../lifecycle/apply.md) and command-wide checks.

### The two repairs

For a disagreement between a package and Git, choose one repair.

1. Revert the commit in Git. History is not rewritten.
2. Migrate to a compatible package version. Review the binding,
   `metadata.yaml` and any required changes to templates together.

- **COMPATIBILITY-29** Bootwright MUST NOT build a folder that fails the
  check from an older commit, the compatible mark included.
- **COMPATIBILITY-30** A `compatibility.not-compatible` diagnostic MUST
  identify the failed check and applicable repairs. For package mismatch
  give both alternatives. Use `next` for inspection and `details.alternatives`
  for mutually exclusive commands.
- **COMPATIBILITY-31** While the Git server is [lost](git.md#git-server-loss),
  Bootwright MUST name `git update --name <name> --from-dir <dir> --local`
  as the local repair. Recheck the changed set and obtain fresh recovery approval
  before restoring it. A network outage alone never authorizes recovery.

### `git check`

- **COMPATIBILITY-32** `git check` MUST run all levels at the copied
  heads unless `--candidate <name>=<commit>` selects replacement commits.
  Repeat it once per proposed repository, including `blueprint` if needed.
  Use full commit ids available locally. Reject duplicate names, unknown
  repositories and unavailable commits (`cli.usage`). `--name` narrows the
  report but cannot omit affected dependencies.
- **COMPATIBILITY-33** Bootwright MUST leave copies and marks unchanged.
  Report all selected ids and sources. Candidate checks never access live
  cluster credentials.
- **COMPATIBILITY-34** Without a choice Bootwright MUST report direct installation
  and replay separately for differing releases. A missing optional route
  makes replay unavailable. At least one method must be verifiable, and a
  provided route must validate. Never select a method. [Apply](versions.md)
  requires an explicit choice.

- **COMPATIBILITY-35** Without `--candidate`, `git check` MUST report each cluster where a
  version that Git names differs from the installed version, the OpenShift
  release and each OLM operator, with the note
  `versions.running-differs-from-git` ([versions](versions.md)).
- **COMPATIBILITY-36** If a cluster gives no answer, `git check` MUST
  report its installed versions as `unknown`. Show failed checks ahead of
  detailed evidence. If a new context lacks installation or publication
  evidence, point the operator to offline preflight for initial provisioning.
  Missing evidence still blocks compatibility verification.

`git check` reports each failed level as `compatibility.not-compatible`;
a version difference is a note and fails nothing. It reads the copy as it is
and says when the copy was last synced.

## Scenarios

### COMPATIBILITY-S1 A person changes a folder in Git

Proves: COMPATIBILITY-18, COMPATIBILITY-19, COMPATIBILITY-20.

- Given `infra-basic` with the compatible mark at `1c9e0aa`
- When a person merges a commit `7f3a2c1` that changes a value in
  `metallb/clusters/ocp-east/pool/`
- And the sync back timer fetches it
- Then Bootwright checks `7f3a2c1` at levels 1 and 2 against the bindings of
  the `blueprint` head
- And both pass, and the compatible mark moves to `7f3a2c1`

### COMPATIBILITY-S2 A commit removes what `approve` looks at

Proves: COMPATIBILITY-8, COMPATIBILITY-21, COMPATIBILITY-25,
COMPATIBILITY-26, COMPATIBILITY-27.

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
  they are, and no effect starts

### COMPATIBILITY-S3 The binding moves before Git

Proves: COMPATIBILITY-7, COMPATIBILITY-22, COMPATIBILITY-25,
COMPATIBILITY-30.

- Given `infra-basic/fdf-external-ceph/metadata.yaml` names version `0.1.2`
- When the operator adds `fdf-external-ceph` `0.2.0` to the catalog, sets
  the `data-foundation` binding to `0.2.0`, and runs `bootwright apply`
- Then every `data-foundation` add-on run that the plan executes is blocked
  with `compatibility.not-compatible`, before the first effect
- And the diagnostic offers two repairs: bring the `0.2.0` templates to Git with
  `metadata.yaml` at `0.2.0`, or name a version that follows Git (`0.1.2`)
- When a person promotes both reviewed revisions after a rehearsal
- Then the next `apply` passes level 2 and executes only the necessary new work

### COMPATIBILITY-S4 A rebuild finds a deleted folder

Proves: COMPATIBILITY-1, COMPATIBILITY-26, COMPATIBILITY-29.

- Given a person deleted `metallb/clusters/ocp-west/` in `infra-basic`
- And `ocp-west` is lost
- When the operator runs `bootwright apply`
- Then the `load-balancer` add-on run on `ocp-west` fails level 1, and the
  install of `ocp-west` does not start
- And Bootwright does not take the folder from an older commit
- And no rebuild effect starts
- When a person reverts the deletion and the operator runs `apply` again
- Then `ocp-west` is installed

### COMPATIBILITY-S5 A version on the replay path is not in the mirror

Proves: COMPATIBILITY-14, COMPATIBILITY-23, COMPATIBILITY-26.

- Given the replay route of `ocp-west` advances from `4.22.22` through
  `4.22.24` to the Git target `4.22.27`
- And the declared mirror lacks the release of `4.22.24`
- When `ocp-west` is lost and the operator runs
  `bootwright apply --release-rebuild replay`
- Then level 3 fails for `ocp-west` and names `4.22.24`, and the install of
  `ocp-west` does not start
- And no rebuild effect starts

### COMPATIBILITY-S6 A repair while the Git server is lost

Proves: COMPATIBILITY-4, COMPATIBILITY-26, COMPATIBILITY-31.

- Given `hub-east` is lost, so the `gitlab` server is lost
- And `gitlab/common/instance/` in `management` fails level 2
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then the `git-server` add-on run is blocked, the install of `hub-east`
  does not start, and the `next` names
  `git update --name management --from-dir <dir> --local`
- When the operator repairs the folder locally and approves a new checked point
- Then `recovery activate --point <point-id>` reads that point without the server
  and builds `hub-east` and the server again

### COMPATIBILITY-S7 A check on request

Proves: COMPATIBILITY-32, COMPATIBILITY-33, COMPATIBILITY-35.

- Given Git names `4.22.30` for `ocp-east`, and `ocp-east` runs `4.22.27`
- When the operator runs `bootwright git check --name cluster-base`
- Then the note `versions.running-differs-from-git` shows both versions for
  `ocp-east`, and the note fails nothing
- And the copy and the compatible mark of `cluster-base` do not change

### COMPATIBILITY-S8 The path stays the same

Proves: COMPATIBILITY-8, COMPATIBILITY-12, COMPATIBILITY-16, COMPATIBILITY-17.

- Given an Application whose source URL, branch, destination or project
  changes while the folder stays unchanged
- When a protected branch checks the candidate
- Then level 2 blocks publication and names the mismatched field
- And an overlay that alters an approved Subscription also fails
- And a concurrent merge invalidates the result for the former base

### COMPATIBILITY-S9 Interrupted promotion

Proves: COMPATIBILITY-16, COMPATIBILITY-17, COMPATIBILITY-37.

- Given an approved package change in the blueprint and an older active layer
- When a shared template changes while the matching layer is pending
- Then no child uses the incompatible pair and approval of the old base expires
- And checks repeat for every target using the template before promotion

### COMPATIBILITY-S10 Independent renderer proof

Proves: COMPATIBILITY-16, COMPATIBILITY-17.

- Given a staged child and a protected review of its exact commit
- When the engine changes a field or the repo-server rolls out again
- Then handover stops before child creation or promotion
- And a fresh matching review permits the remaining identity and health checks

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `compatibility.not-compatible` | blocked | COMPATIBILITY-25 | Repair Git: revert the commit, or add a package version that follows Git and name it in the binding and in `metadata.yaml`. While the server is lost, commit the repair with `git update --name <name> --from-dir <dir> --local`. Then run the same command again. |
| `compatibility.source-unknown` | blocked | COMPATIBILITY-15, TRUST-42 | Make the declared source answer, then run the same command again. |
| `compatibility.commit-not-compatible` | note | COMPATIBILITY-21 | Repair Git before an `apply` needs the folder. `git check` shows the details. |

## Fields

### Review file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `repository`, `projectID`, `url`, `branch` | The repository name, its recorded project identity, HTTPS URL and watched branch. |
| `base` | The observed head of the branch, or empty for proved absence. |
| `commits` | The exact candidate commit of each repository in the set. |
| `credentials` | The version of each controller credential that the transition uses. |
| `packages` | The identity of each admitted package that the candidate uses. |
| `protected`, `administratorReviewed`, `compatible`, `scopedGrants` | Each true. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. |
| `stagingBranch` | For a staged layer whose candidate differs from the base: `bootwright-stage-` followed by the candidate commit ID. |
| `renders` | For each child step, the [render evidence](#render-evidence), keyed by step ID. |
| `inventory` | For removal, replacement or a sensitive addition in a transferred inventory: the digests of the previous and proposed Kubernetes resource lists in order, keyed by step ID ([engine](engine.md)). |
| `engineGrants` | For external Git: the version of each engine reader's `readCredentialsRef` Secret, keyed by target cluster. |
| `force` | Only for history replacement: a distinct keyring `secret` and `version`, `singleUpdate` true, and an RFC 3339 `expires` no later than the file's `expires` or 15 minutes after `checked`, whichever comes first. |

### Render evidence

| Field | Required value |
| --- | --- |
| `controller` | The checked `profile` and `resources` digests. The profile binds step, folder, grant, release name, target capabilities and exact tool pin. |
| `engine` | Digest of the engine's pre-sync manifests from the same commit and options. Never a copy of the controller digest. |
| `instanceUID` | Live ArgoCD instance UID. |
| `deployment`, `deploymentUID`, `generation` | Name, UID and observed generation of its serving repo-server Deployment. |

### Closure file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `review` | The digest of the review that the controller recorded before the attempt. |
| `protected`, `revoked` | Each true. |
| `checked` | RFC 3339 time of the verification, later than the start of the attempt. |
