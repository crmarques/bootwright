# GitOps engine

- **Area:** `engine` (rules `ENGINE-n`, codes `engine.*`)
- **Owns:** Engines and their wiring, direct delivery, the bootstrap set, the
  limits and the read login of an engine, engine files, the verified hand-off
- **Related:** [bindings](bindings.md), [git](git.md),
  [compatibility](compatibility.md), [fleet](fleet.md),
  [its interface](../../apis/core/interfaces/GitOpsEngine.yaml)
- **Background:** `knowledge_base/operations/renew-git-reader.md`

## Model

The hand-off is the purpose of a deployment: prepared content passes, with
proof, from Bootwright to a GitOps engine that applies it from Git. After the
[permanent handover](../lifecycle/handover.md) the platform team also owns the
objects that Bootwright placed, and the engine keeps applying the same content.

| Word | Meaning | Owner |
| --- | --- | --- |
| engine | One GitOps engine on each cluster that the binding of a `GitOpsEngine` selects. Its `extension` drives it. | The operator, in `blueprint`. |
| engine package | The add-on that delivers the capability `gitOpsEngine`. It declares `applyBy: bootwright`. | Bootwright. |
| pair | One cluster and one repository, wired by a `GitOpsBinding`. | The operator, in `blueprint`. |
| root limits, layer limits | What the root, and what the children, of one pair may read and apply. | Bootwright. Not in Git. |
| read login | One read-only grant for one cluster and one repository (ENGINE-57 has the exception). | Bootwright. Not in Git. |
| engine repository | The `GitRepository` that a `GitOpsEngine` names. It holds the engine files of all its pairs, and nothing else. | Administrators, in Git. |
| engine file | The file that makes the engine apply one step folder. It lies in the **engine folder** of its pair, in the engine repository. | Bootwright writes it once. Then Git. |
| child | The live object that an engine file defines. | Bootwright until its transfer. Then Git. |
| root | The live object that applies the engine folder of one pair. | Bootwright. Not in Git. |
| hand-off | The verified transfer of one child and its resources to Git. A pair is handed off when all its intended children are. | Recorded per child. |
| bootstrap set | The Git-bound steps that a managed Git server, or a cluster, needs before that server works. | Bootwright until the hand-off. Then Git. |
| direct delivery | An add-on binding with `direct.access` for a cluster. | Bootwright until an explicit transfer. |

The implementation states the layout: the engine folder, and the names of
roots, children, limits and login objects. The core uses these operations of
the [interface](../../apis/core/interfaces/GitOpsEngine.yaml):

| Moment | Operation |
| --- | --- |
| Write the engine file of a new step | `render` |
| Create the limits and place the read login | `act` |
| Start a child at a pinned commit | `stage` |
| Let the root and its children follow the branch | `activate` |
| Prove the transfer | `verify` |
| Remove a child or a root | `withdraw`, only for an accepted removal with `cascade` |

Proof of ownership, with the general rules in [safety](../lifecycle/safety.md):

| Native object | Proof | What absent means |
| --- | --- | --- |
| Limits, read login, root | The owner mark. | The next `apply` creates it again (root: ENGINE-34). |
| Child | Cluster id, namespace, name, UID, source, limits, destination, and after transfer the tracking identity of the root, as recorded. | Before transfer, observe the staged request. After it, the root restores the child. |
| Resource of a child | Cluster id, API group, kind, namespace, name, UID and its child, or its verified direct creation before transfer, as recorded. | The writer that owns it decides. An unknown or conflicting identity blocks transfer and removal. |

## Rules

### Engines and wiring

- **ENGINE-2** Bootwright MUST install exactly one engine on each cluster that
  the binding in `GitOpsEngine.spec.addonBindingRef` selects.
- **ENGINE-3** The engine package MUST confine its controller to its own
  cluster, accept the CA bundle of the Git server, and let nothing run outside
  declared limits. It keeps the vendor's permissions. Cluster administration
  for the engine needs an explicit request in the engine binding; the
  `access.admin` of a layer does not give it. The [limits](#limits-and-login)
  are enforced before delegated content is enabled.
- **ENGINE-4** The namespace of the engine on a cluster MUST be the output
  `namespace` of the capability `gitOpsEngine` that the engine's add-on run
  delivers there ([packages](packages.md)).
- **ENGINE-5** If the binding that a `GitOpsEngine` names is of an add-on that
  does not deliver `gitOpsEngine`, Bootwright MUST refuse the input
  (`engine.invalid`).
- **ENGINE-56** Engine files MUST lie only in the engine repository that
  `GitOpsEngine.spec.repositoryRef` names. Bootwright MUST refuse the input
  (`engine.invalid`) when that is `blueprint`, or when a `GitOpsBinding` or an
  `AddonBinding` names it too. So whoever may change an application cannot
  change what an engine applies (DEC-249). Several `GitOpsEngine` objects may
  name one.
- **ENGINE-6** Bootwright MUST refuse the input (`engine.invalid`) when two
  `GitOpsEngine` objects put an engine on one cluster, a `GitOpsBinding` names
  `blueprint` as its repository, or two `GitOpsBinding` objects cover the same
  repository on the same cluster.
- **ENGINE-7** If a `GitOpsBinding` reaches a cluster where its `engineRef`
  installs no engine, Bootwright MUST refuse the input
  (`bindings.not-delivered`).
- **ENGINE-8** If a `k8s` step that goes to Git, in the bootstrap set or not,
  has no `GitOpsBinding` for its repository on its cluster (for a Fleet, its
  active hub), Bootwright MUST refuse the input (`engine.not-bound`).
- **ENGINE-9** For the destination kind `Fleet`, Bootwright MUST wire the
  repository only to the engine of the cluster that
  `spec.hubs.activeClusterRef` of each selected Fleet names. See DEC-82.
- **ENGINE-42** The plan, the engine file and the read grant of one cluster and
  layer MUST use the same admitted `GitOpsBinding`. A missing or
  conflicting route blocks delivery. A resolved Fleet keeps its declared
  identity and the dependency on it.

These checks run in `validate` and before any change of an operation. A
cluster that a new label puts into a destination is wired at the next `apply`.
When a cluster leaves a destination while an add-on binding still puts a step
of that repository on it, ENGINE-8 refuses the input: narrow the add-on
binding too, and record a [disposition](../lifecycle/destroy.md).

### The add-on run of the engine

- **ENGINE-10** Bootwright MUST apply every step of an `applyBy: bootwright`
  add-on run itself, also after the hand-off, and MUST NOT write it to Git.
  Such a run is not in the bootstrap set and needs no `GitOpsBinding`.
- **ENGINE-11** For a new version of an `applyBy: bootwright` package,
  Bootwright MUST approve the upgrade only through the
  [gates](packages.md) of its steps. Before it resumes hand-offs it verifies on
  the upgraded engine: equal rendering (ENGINE-21), the limits, the scope of
  each read login, and the health of the children.
- **ENGINE-44** For every run of the engine package, Bootwright MUST call
  `observe` of the extension that the `GitOpsEngine` names before the first
  step and after the last one, whatever the name of the package. A
  renamed or changed copy gets the same checks. A place that is not fit for
  the engine blocks the run (`safety.foreign`).

### Direct delivery

A binding with `direct` ([bindings](bindings.md#direct-delivery)) needs no Git
server, engine, layer or engine file.

- **ENGINE-39** Bootwright MUST authorize each direct step under the
  `direct.access` grant of its binding, with the kinds and namespaces of its
  rendered objects (ENGINE-23). New targets and wider permissions need
  [trust consent](../lifecycle/consent.md). A resource with a conflicting owner,
  or that Git controls, is refused.
- **ENGINE-45** For a direct step Bootwright MUST verify native admission and
  the [package checks](packages.md), and record the pinned package, the
  effective render inputs, the cluster identity, the resource UIDs and the
  verified owner. It repeats the step only when the request or live evidence
  needs it.
- **ENGINE-40** For an approved change from `direct` to `gitOps`, Bootwright
  MUST freeze further direct changes, stage the last verified rendering in the
  layer, and compare it with the new candidate before it activates a child.
  ENGINE-21 and ENGINE-30 to ENGINE-34 apply. Unrelated changes are refused
  during the transfer. After an interruption it first inspects the pinned child
  and its resources. An unfinished transfer allows no competing update, and an
  outage never undoes a finished one.
- **ENGINE-41** Direct runs MUST follow the same
  [retirement rules](../lifecycle/destroy.md). A binding that disappears never
  deletes or detaches resources.

### The bootstrap set

- **ENGINE-12** Bootwright MUST compute the bootstrap set by following the
  [plan dependencies](../lifecycle/plan.md) back from a working managed Git
  endpoint: its cluster, machines and provider, infrastructure services,
  external prerequisites, and every add-on that these need on any target,
  through bound objects, capabilities and explicit order. An external server
  is only verified. The engine and direct dependencies have no transfer and no
  Git folder.
- **ENGINE-13** When a provider runs on another cluster, what it needs on that
  cluster MUST be in the set. For a cycle that remains, such as a prerequisite
  that needs Git to exist, Bootwright refuses with `plan.cycle` and lists the
  edges.
- **ENGINE-58** What any cluster needs, found as in ENGINE-12, MUST be in the
  set too until each managed Git server that holds the repository of the step or
  the engine repository of its pair has a publication of any repository, on
  record or found there (DEC-254). Its completed `destroy` starts this again.
- **ENGINE-59** The plan fixes the set, and `operation resume` keeps it. A step
  of the set that Bootwright began to apply MUST stay in it until its transfer.
- **ENGINE-14** Before transfer, Bootwright MUST apply a Git-bound step itself
  only when it is in the bootstrap set, from authorized pinned content. It
  never takes a step back from a live engine because Git does not answer.
  [Recovery](../lifecycle/recovery.md) governs replacement.
- **ENGINE-15** Bootwright MUST build each step folder of the bootstrap set on
  the controller from its copy, at the commit that holds the folder: the pinned
  commit, or the commit that this operation wrote for the step.
- **ENGINE-16** Bootwright MUST refuse a binding before any change
  (`engine.invalid`) when a template of its package has a Helm hook or an
  ordering mark that only the engine reads, and Bootwright applies the package:
  in the bootstrap set, under `direct`, or with `applyBy: bootwright`. The
  engine implementation lists those marks.

ENGINE-16 reads `blueprint` and the catalog for the set of a first build. The
[compatibility check](compatibility.md) finds a mark that a folder in Git gets.

### Building and applying a step folder

These rules cover each Kubernetes step that Bootwright applies.

- **ENGINE-17** Bootwright MUST build each step folder with the
  [client tools](../infra/downloads.md) that the controller selects, with the
  overrides of the [environment](../api/environment.md).
- **ENGINE-18** For a Helm step folder Bootwright MUST pass the
  [generated step name](git.md#names-in-git) as the release name, the
  Kubernetes version and API list of the cluster, and the destination namespace
  of the grant, or `default` for an administrator rendering. Templates of an
  administrator layer name every workload namespace themselves.
- **ENGINE-19** Bootwright MUST use server-side apply when the `sync` block of
  the step asks for it, else client-side apply.
- **ENGINE-20** Bootwright MUST NOT add a label or an annotation of its own to
  the applied resources.
- **ENGINE-21** For a step that Bootwright applies and that is destined for
  Git, controller and engine MUST render and apply the same content with the
  same options, proved by [render parity](compatibility.md#render-parity).
  Bootwright verifies the live engine profile before it creates a child,
  promotes and transfers, and refuses a difference in renderer or admission
  (`engine.invalid`).

### Limits and login

- **ENGINE-22** `act` MUST create both limits of a pair before any child or
  root. The root limits allow only children, from the engine repository, in the
  engine namespace of the local cluster. Only platform administrators control
  the engine repository, the limits, policies and logins (COMPATIBILITY-54).
  [Publication](compatibility.md) checks exact paths and rendered objects.
- **ENGINE-23** The layer limits MUST allow only that repository and the local
  cluster. `access.admin: true` allows administrative content, and only from a
  layer that administrators control. Otherwise the declared namespaces and
  kinds are enforced on every rendered object, also of direct steps. The group
  `core` means the empty Kubernetes API group. An incomplete, mixed or
  unsupported grant is refused (`engine.invalid`).
- **ENGINE-46** Limits without `access.admin` MUST NOT allow wildcards,
  cluster-scoped kinds, privileged namespaces, controller credentials, RBAC or
  controller configuration. Only the reviewed kinds of this table, at version
  `v1`, and those that the extension of the cluster names in `workloadKinds`
  are allowed.
  `Secret` is never one of them. The namespaces of an engine and of a managed
  Git server count as privileged. Before direct delivery or activation, the
  target itself MUST show that kind as namespaced, and native admission and
  workload security policies are verified.

  | Group | Kinds |
  | --- | --- |
  | `core` | `ConfigMap`, `LimitRange`, `PersistentVolumeClaim`, `Pod`, `ResourceQuota`, `Service` |
  | `apps` | `DaemonSet`, `Deployment`, `ReplicaSet`, `StatefulSet` |
  | `batch` | `CronJob`, `Job` |
  | `networking.k8s.io` | `Ingress`, `NetworkPolicy` |
  | `policy` | `PodDisruptionBudget` |

- **ENGINE-24** Before it activates a pair, Bootwright MUST place a read login
  for exactly that engine and repository. For managed Git it is a separate
  [grant](git-servers.md#managed-server-contract), and `readCredentialsRef` is
  refused. External Git needs `readCredentialsRef` on a binding of one named
  cluster. No engine gets a controller token.
- **ENGINE-57** Before it activates the first pair of an engine, Bootwright MUST
  also place one read login for the engine repository, which all pairs of that
  engine use. For managed Git it is a separate grant for each engine, and
  `GitOpsEngine.spec.readCredentialsRef` is refused. External Git needs that
  field, and the engines of that object share the login.
- **ENGINE-47** Bootwright MUST record the native id of the grant, and prove its
  scope and one authenticated read through that engine. It refuses a grant that
  can write, that reads another repository, `blueprint` included, or that pairs
  share, except as ENGINE-57 states.
- **ENGINE-48** A managed read login MUST carry its native grant id and its UTC
  renewal deadline in the cluster, checked against the live grant. The token
  value stays in private storage. So the operator can replace the login with
  the tools of the Git server and the engine after the
  [permanent handover](../lifecycle/handover.md).
- **ENGINE-25** Bootwright MUST put the owner mark on both limits, the read
  login and the root.
- **ENGINE-26** The first placement of a read login, and every new or wider
  grant, MUST be a [trust effect](../lifecycle/safety.md), also when only a
  target label changed. The binding names repository, engine, destination and
  access. The plan shows cluster, repository, and old and new permissions.
  Turning on cluster administration for the engine of a cluster, new or not, is
  a `trust` effect that names the cluster. The implementation says which bound
  inputs of the engine package do that.
- **ENGINE-49** Before it activates a new or changed grant, Bootwright MUST
  verify the current content, the limits, and who can change the source or the
  routing. A reduction names the affected consumers and keeps the [retirement
  rules](../lifecycle/destroy.md).
- **ENGINE-27** Bootwright MUST NOT write limits, a read login or a root to Git.
  So a layer cannot widen its own rights. [Secrets](../trust/secrets.md) says
  when the login is placed again.

### Engine files

- **ENGINE-28** `render` MUST give an engine file that states exactly this.
  Only the entries of ENGINE-50 differ.

  | Part | Value |
  | --- | --- |
  | Name and place | The [generated step name](git.md#names-in-git), in the engine namespace (ENGINE-4). |
  | Limits | The layer limits of the repository. |
  | Source | The recorded Git base URL, `/`, the `project` of the repository and `.git`; the step folder of this target; the active branch. |
  | Destination | The engine's own cluster. For restricted limits, their `defaultNamespace` or only namespace. Each rendered object stays in the allowed set. |
  | Sync policy | `selfHeal` and `prune` of ENGINE-29. |
  | Apply mode | Server-side apply, only when the `sync` block of the step asks for it. |

- **ENGINE-29** For each of `selfHeal` and `prune`, Bootwright MUST use the
  explicit `sync` value of the step first. Without one, `selfHeal` is `false`
  on the add-on run of the Git server and its prerequisites on the same
  cluster. Other values come from `GitOpsBinding.spec.initialSyncPolicy`.

A later change of the `GitOpsBinding` never rewrites a sync policy that Git
owns. Turning off `selfHeal` alone does not hold back future syncs.

### Before the hand-off

- **ENGINE-30** For each due step, also on a cluster with a live root,
  Bootwright MUST prepare the engine file outside the engine folder of the
  watched branch. `stage` creates the child at the exact
  [staged commit](git.md) only after its prerequisites pass and the engine can
  read that commit. For a step that Bootwright applied, it waits until Git is
  published. The child stays pinned until activation.
- **ENGINE-55** `stage` MUST first create the child held: it exists and the
  engine renders it, but applies nothing. `rendered` then gives those
  manifests. Only after the comparison of COMPATIBILITY-48 does a second
  `stage` let it sync. An engine that cannot hold a child has no transfer of
  content that Bootwright applied (`interfaces.unsupported`).
- **ENGINE-51** Before a child syncs content that Bootwright applied, Bootwright
  MUST compare the live resources with the rendered candidate. An unexpected
  change, replacement, deletion or ownership conflict blocks. Only the verified
  tracking metadata of the engine may change.

[Package checks](packages.md) gate each step. Existing children keep syncing
while new ones are staged.

### The hand-off

- **ENGINE-31** After every new step of a pair is ready, Bootwright MUST verify
  the complete candidate and publish the prepared engine files of the pair
  together in the engine repository, with the [conditional update](git.md). It
  never replaces a file of a person. A rebuilt cluster uses the verified files
  that are in Git. A pair without steps needs no root.
- **ENGINE-32** `activate` MUST create one root per pair, in the engine
  namespace and the root limits. The root reads only the engine folder of its
  pair from the active branch of the engine repository, syncs by itself, and
  corrects a changed child. It MUST NOT remove a child because its file is gone.
- **ENGINE-50** During [recovery](../lifecycle/recovery.md) root and children
  MUST both stay at the selected commits until release: a pinned root does not
  pin children whose files name a branch. Bootwright uses a separate protected
  recovery branch of the engine repository, whose files name content commits.
  For a new root it may create only pinned children and no root. For a surviving
  root it stops automatic writes before Git access returns, and proves both
  pins. It never overwrites the ordinary branch for this.
- **ENGINE-33** `verify` MUST prove that the root synced the approved commit and
  tracks each expected child. For each child it proves identity, source URL,
  path, commit, renderer, limits, destination, sync, health and native
  readiness. For each resource that Bootwright applied it proves the UID and
  that only allowed changes happened.
- **ENGINE-52** Bootwright MUST record the exact commits, identities and
  transfer before it reports success. A newer commit needs fresh validation. A
  synced root alone is never enough.
- **ENGINE-34** After an interruption Bootwright MUST inspect the accepted Git
  commit, root, child and live effects before a retry. It continues missing
  verification, and records a transfer that it observes without repeating it.
  Before it creates a proved absent root again, it verifies the accepted files
  and children. A transferred child never returns to a pin on an ordinary
  retry.

  | Found | Result |
  | --- | --- |
  | Unknown state | blocked, `safety.unknown-state` |
  | Conflicting identity | blocked, `safety.foreign` |
  | Failed readiness | `apply.step-failed` |

### After the hand-off

- **ENGINE-1** After transfer Bootwright MUST leave the Kubernetes resources of
  that child to Git. Not part of the hand-off are the engine wiring, every
  Secret that Bootwright placed, and explicit native operations outside Git.
- **ENGINE-35** On a live pair Bootwright MUST stage and activate additions by
  the same steps. An addition never opens the hand-off of a transferred child
  again, and a changed binding never overwrites an active file.
- **ENGINE-36** After transfer Bootwright MUST run an existing Git step again
  only for a verified replacement cluster. [Migrations](git.md) change existing
  content through Git. Day-2 changes that affect each other are ordered in the
  native controller or in separate reviewed merges.
- **ENGINE-37** Bootwright MUST remove a child or its engine file only for an
  authorized [retirement](../lifecycle/destroy.md) or a verified
  [fleet move](fleet.md), with `withdraw`. Removal of a whole cluster keeps the
  repository. Deleting the file alone leaves the child alive (ENGINE-32).
- **ENGINE-38** Bootwright MUST block an engine file without a binding in a
  watched engine folder (`engine.application-file-added`). It refuses content
  that makes the engine apply further sources, such as a child inside a step
  folder. Each additional source is bound explicitly, so that its access,
  dependencies and recovery can be checked.
- **ENGINE-53** A transferred inventory MUST record the key, UID and cluster id
  of each resource. When a publication removes or replaces such a resource, or
  adds one with administrative rights, the plan MUST list it by step, kind and
  name under the `trust` effect of COMPATIBILITY-38, and under `data-loss`
  when the resource holds data.
- **ENGINE-54** Bootwright MUST record its intent to create before the write. A
  matching name or an owned cluster is no proof of who owns a resource. For a
  singleton that a vendor owns, it records the exact approved fields and the
  native identity, and never claims the whole object.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `engine.not-bound` | refused | ENGINE-8 | Add a `GitOpsBinding` that covers the repository on the cluster, or narrow the add-on binding. |
| `engine.invalid` | refused | ENGINE-5, ENGINE-6, ENGINE-56, ENGINE-16, ENGINE-21, ENGINE-23, ENGINE-24, ENGINE-39, ENGINE-40, ENGINE-46, ENGINE-47, ENGINE-57: a wiring rule, a limit or a read login is broken, or Bootwright would apply a package with ordering marks | Correct the bindings or the package version as the message says, then run `bootwright validate`. |
| `engine.application-file-added` | blocked | ENGINE-38 | Remove the unbound file through review, or declare a binding and verify its ownership before activation. |

## Kinds

- [GitOpsEngine](../../apis/core/GitOpsEngine.yaml): the engines on a set of
  clusters.
- [GitOpsBinding](../../apis/core/GitOpsBinding.yaml): which engine applies
  which repository to which clusters, with which access and first sync policy.
  It chooses no folders: `AddonBinding` objects do that.
