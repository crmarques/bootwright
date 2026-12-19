# GitOps engine

- **Area:** `engine` (rules `ENGINE-n`, codes `engine.*`)
- **Owns:** `GitOpsEngine` and `GitOpsBinding`, bootstrap dependencies, rendering,
  Application ownership and verified hand-off
- **Related:** [bindings](bindings.md), [git](git.md),
  [compatibility](compatibility.md), [fleet](fleet.md)

## Model

The table describes ownership during Bootwright operations. After
[permanent handover](../../HANDOVER.md), the platform team administers
the retained native objects and renews access. The engine continues to
reconcile the same Git content.

| Thing | What it is | Who owns it |
| --- | --- | --- |
| `GitOpsEngine` | The engines on a set of clusters: one engine on each cluster that its binding selects. | The operator, in `blueprint`. |
| `GitOpsBinding` | Which engine applies which repository to which clusters, with the first sync policy. | The operator, in `blueprint`. |
| engine package | The add-on that delivers the capability `gitOpsEngine`. It declares `applyBy: bootwright`. | Bootwright on each selected cluster. |
| direct delivery | An eligible add-on binding selects `direct.access` for a cluster. | Bootwright until an explicit verified transfer. |
| bootstrap set | Git-bound steps required to make the managed Git service available. | Bootwright until the hand-off, then Git. |
| project | Separate Argo CD projects for the root and its children per cluster and repository. | Bootwright. Not in Git. |
| engine's Git credential | One read-only, repository-specific grant per cluster and layer. | Bootwright. Not in Git. |
| Application file | One Argo CD Application per step folder, under `argocd/clusters/<cluster>/`. | Bootwright writes it once. Then Git owns it. |
| root Application | `root-<repository>`: one per cluster and repository. It applies the Application files of that cluster. | Bootwright. Not in Git. |
| hand-off | The verified transfer of a child and its managed resources to Git. | Bootwright records it per child. |

A pair is one cluster and one repository. A pair is handed off when all its
intended children have transferred. An addition never reopens the hand-off
of a transferred child.

The example [engine](../../examples/cloud-platform/input-files/gitops/engines/argocd.yaml)
uses the [infrastructure binding](../../examples/cloud-platform/input-files/gitops/bindings/infra-basic.yaml)
on four clusters. Each [child Application](../../examples/cloud-platform/gitops-repos/infra-basic/argocd/clusters/ocp-east/metallb-operator.yaml)
has these fields.

| Part of the file | Value |
| --- | --- |
| `metadata.name` | The name of the file without `.yaml`; [git](git.md) gives the name. |
| `metadata.namespace` | The engine's namespace ([ENGINE-4](#engines-and-wiring)). |
| `spec.project` | `layer-<repository>`. |
| `spec.source.repoURL` | The recorded Git base URL, `/`, the repository's `project`, and `.git`. |
| `spec.source.path` | The step folder of this target, for example `<add-on>/clusters/<cluster>/<step>`. |
| `spec.source.targetRevision` | The repository's active branch. |
| `spec.destination.server` | `https://kubernetes.default.svc`, the engine's own cluster. |
| `spec.destination.namespace` | The explicit default namespace of a restricted project or its sole namespace. Every rendered object must be within the allowed set. |
| `spec.syncPolicy.automated` | `selfHeal` and `prune` of the first sync policy ([ENGINE-29](#application-files)). |
| `spec.syncPolicy.syncOptions` | `ServerSideApply=true` when the step's `sync` block asks for server-side apply. Absent otherwise. |

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install the engine | The engine package. In the default add-on `openshift-gitops`: the Red Hat OpenShift GitOps OLM operator and its `ArgoCD` resource. |
| Limit what one repository may do on a cluster | Argo CD `AppProject`. |
| Give the engine read access to the Git server | A repository-specific Secret labelled `argocd.argoproj.io/secret-type: repository` with the exact repository URL. |
| Apply a step folder through the engine | Argo CD `Application`. |
| Apply the Application files of a pair | The root Application, an Argo CD `Application`. |
| Build a kustomize step folder on the controller | `kustomize build`. |
| Build a Helm step folder on the controller | `helm template`. |
| Apply a built step folder without the engine | The cluster's Kubernetes API: client-side apply, or server-side apply when the step asks for it. |
| Remove what the engine applied | Argo CD's resources finalizer on an Application ([destroy](../lifecycle/destroy.md)). |

## Ownership proof

The general rules are in [safety](../lifecycle/safety.md).

| Native object | Proof | What absent means |
| --- | --- | --- |
| Project of a pair | The owner mark. | The next `apply` creates it again. |
| Engine's Git credential | The owner mark. | The next `apply` places it again. |
| Root Application | The owner mark. | The next `apply` creates it again ([ENGINE-34](#the-hand-off)). |
| Child Application | Recorded cluster id, namespace, name, UID, source, project, destination and root tracking identity after transfer. | Before transfer, observe the staged request. After transfer the root reconciles it. |
| Managed resource | Recorded cluster id, API group, kind, namespace, name, UID and managing child, or verified direct creation before transfer. | The responsible writer decides. An unknown or conflicting identity blocks transfer or removal. |

The request records a creation intent before issuing a write. A matching
name or cluster ownership alone cannot prove who owns an existing resource.
For a vendor-owned singleton, record the exact approved fields and native
identity. Never claim ownership of the entire object.

## Rules

### Engines and wiring

- **ENGINE-2** Bootwright MUST install exactly one engine on each cluster that
  the binding named by `GitOpsEngine.spec.managed.addonBindingRef` selects.
- **ENGINE-3** The engine package MUST confine its controller to its own
  cluster, deny all use of the `default` project and accept the server CA
  bundle. Its service account may have cluster privileges for approved
  platform work. The supplied package MUST preserve vendor permissions
  unless the engine binding explicitly requests `grantClusterAdmin: true`.
  A layer's `access.admin` does not authorize that elevation.
  It MUST enforce [project restrictions](#the-project-and-the-git-credential)
  before any delegated content is enabled.

- **ENGINE-4** Bootwright MUST use as the engine's namespace on a cluster the
  output `namespace` of the capability `gitOpsEngine` that the engine's add-on
  run delivers there ([packages](packages.md)).
- **ENGINE-5** If the binding that a `GitOpsEngine` names is of an add-on that
  does not deliver `gitOpsEngine`, Bootwright MUST refuse the input before any
  change (`engine.invalid`).
- **ENGINE-6** If two `GitOpsEngine` objects put an engine on the same
  cluster, a `GitOpsBinding` names `blueprint` as its repository, or two
  `GitOpsBinding` objects cover the same repository on the same cluster,
  Bootwright MUST refuse the input before any change (`engine.invalid`).
- **ENGINE-7** If a `GitOpsBinding` reaches a cluster where its `engineRef`
  installs no engine, Bootwright MUST refuse the input before any change
  (`bindings.not-delivered`, [bindings](bindings.md)).
- **ENGINE-8** If a `k8s` step that is written to Git, of the bootstrap set or
  not, has no `GitOpsBinding` that covers its repository on its cluster (for a
  Fleet target, the active hub), Bootwright MUST refuse the input before any
  change (`engine.not-bound`).
- **ENGINE-9** Where `spec.destination.kind` of a `GitOpsBinding` is `Fleet`,
  Bootwright MUST wire the repository only to the engine of the cluster that
  `spec.hubs.activeClusterRef` of each named or selected Fleet names.
  See DEC-82.

- **ENGINE-42** Each consumer of a resolved cluster and repository MUST
  use the same admitted GitOpsBinding for the plan edge, Application and
  access grant. A missing or conflicting route blocks delivery. Resolving
  a Fleet preserves its declared identity and the dependency on that Fleet.

`validate` and every operation check these rules
([input](../lifecycle/input.md)). A cluster that a new label puts into a
destination is wired at the next `apply`. If a cluster leaves a destination
while an add-on binding still puts a `k8s` step of that repository on it,
`ENGINE-8` refuses the input. The operator then narrows the add-on binding,
and records an explicit [disposition](../lifecycle/destroy.md).

### The engine's own add-on run

An `applyBy: bootwright` step ([packages](packages.md)) is never in Git. The
engine's add-on run is not part of the bootstrap set and needs no
`GitOpsBinding`.

- **ENGINE-10** Bootwright MUST apply every step of an `applyBy: bootwright`
  add-on run itself on its cluster, also after the hand-off, and MUST NOT
  write it to a Git repository.
- **ENGINE-11** When the binding of an `applyBy: bootwright` add-on names a new
  package version, Bootwright MUST approve the install plan whose CSV equals
  the `startingCSV` of that version only after the catalog, channel and
  dependencies also pass the [approval checks](packages.md). Verify
  renderer parity, project restrictions, credential scope and child
  health on the upgraded engine before resuming hand-offs.

- **ENGINE-44** Bootwright MUST run the engine's install checks (the empty
  namespace before the operator, the witnessed operator defaults) for every
  add-on run of a package that delivers `gitOpsEngine`, and MUST select them
  by that capability, never by the package name. A renamed or modified copy
  of the engine package gets the same checks. Admission refuses an engine
  package that the build does not ship (TRUST-46, DEC-126), so the checks
  run only on shipped bytes.

- **ENGINE-43** Before approving the InstallPlan of an engine upgrade
  (ENGINE-11), Bootwright MUST admit
  `/etc/bootwright/engine-upgrades/<context-id>/<cluster>.json`, a
  protected evidence file as [safety](../lifecycle/safety.md#protected-evidence-files)
  states, with the fields of
  [Engine upgrade file](#engine-upgrade-file) and at most 15 minutes
  between `checked` and `expires`. It MUST compute `planDigest` over the
  JSON array of CSV names, generation and resolved `status.plan`, in that
  order, and MUST NOT use the file for a later generation. A missing,
  expired or mismatched file blocks the approval
  (`packages.approve-mismatch`). Once a child owns a Subscription,
  Bootwright MUST observe the installed CSV and pending plan without
  approving it.

The independent reviewer writes the file for one transition.

A transferred inventory records each resource key, UID and cluster ID.
Removal, replacement and sensitive additions require `inventory` in
the protected publication review. Key it by step ID and bind the
digest of the previous and proposed Kubernetes receipt lists in order.

### Direct delivery

The [binding](bindings.md#direct-delivery) selects this route for eligible
infrastructure packages. It needs no Git server, engine, layer or Application.

- **ENGINE-39** Bootwright MUST authorize each direct step under the binding's
  `direct.access` grant, including rendered kinds and namespaces (ENGINE-23).
  Require [trust consent](../lifecycle/safety.md) for new targets and wider
  permissions. Reject conflicting ownership or an attempt to override
  a resource already controlled by Git. Verify native admission and the
  [package checks](packages.md#steps). Record the pinned package, effective
  renderer inputs, cluster identity, live resource UIDs and verified owner.
  Repeat only when the request and live evidence require it.
- **ENGINE-40** For an approved change from direct delivery to `gitOps`,
  Bootwright MUST freeze further direct changes and stage the last verified
  rendering in the declared layer. Compare it with the new candidate
  before activating any child. Require ENGINE-21 and ENGINE-30 to 34,
  including native identity checks. Reject unrelated changes during
  the transfer. After interruption, inspect the pinned child and its resources
  before resuming. An incomplete transfer authorizes no competing update.
  Once transferred, ENGINE-1 applies. A future outage cannot undo it.
- **ENGINE-41** Bootwright MUST use the same [retirement rules](../lifecycle/destroy.md)
  for direct runs. Never delete or detach resources when a binding disappears.

### The bootstrap set

- **ENGINE-12** Bootwright MUST compute the bootstrap set by following
  [plan dependencies](../lifecycle/plan.md) back from a working managed
  Git endpoint. For an external server verify access instead. Include the
  managed endpoint's provider, cluster, machines, infrastructure
  services, external prerequisites and every transitive add-on dependency
  across targets, including bound objects, capabilities and explicit order.
  The engine and any explicitly direct dependencies stay separately managed.
  Include them in the plan without a transfer or a Git folder.
- **ENGINE-13** Include host dependencies of a KubeVirt provider in that
  closure. For any remaining cycle, including a prerequisite that requires
  Git to exist, Bootwright MUST refuse with `plan.cycle` and list the edges.
  An unrelated cluster's provider does not by itself require direct apply.
- **ENGINE-14** Before transfer Bootwright MUST apply Git-bound Kubernetes steps
  directly from authorized pinned content only for the bootstrap set. Never take an
  existing step back from a live engine just because Git is unreachable.
  [Recovery](../lifecycle/state.md) controls replacement.

- **ENGINE-15** Bootwright MUST build each step folder of the bootstrap set
  that will transfer to Git on the controller from its copy, at the commit that holds the step's folder:
  the pinned commit, or the commit that this operation wrote for the step
  ([git](git.md)).
- **ENGINE-16** If a package of an add-on run in the bootstrap set, or a
  package applied under `direct` or `applyBy: bootwright`, has a template with an Argo CD
  sync wave or hook, Bootwright MUST refuse the binding before any change
  (`engine.invalid`).

This check reads `blueprint` and the catalog, never a GitOps repository. A
folder in Git that gains a sync wave or a hook later is blocked by the
[compatibility](compatibility.md) check.

In the example, the provider of the active GitLab hub requires the host
cluster's virtualization, networking and storage before the hub can exist.
The passive hub's prerequisites can wait for GitOps.

A Git server that does not answer, or is lost, is handled by
[apply](../lifecycle/apply.md). [git](git.md) says how the copies reach a
server that was built again.

### Building and applying a step folder

These rules cover all Kubernetes steps that Bootwright executes directly. A
[release transition](versions.md) uses the vendor updater directly. Removal
uses the [recorded identities](../lifecycle/destroy.md).

- **ENGINE-17** Bootwright MUST use the [controller tool selection](../base/controller.md#client-tools)
  for each step folder, including [environment](../api/environment.md) overrides.

- **ENGINE-18** When Bootwright builds a Helm step folder, it MUST pass the
  [generated step name](git.md#names-in-git) as the release name even
  without an Application. Use the grant's destination namespace, or
  `default` for an administrator rendering. Administrative templates
  must name every actual workload namespace explicitly. Supply the
  cluster's Kubernetes version and API list.
- **ENGINE-19** When Bootwright applies a built step folder, it MUST use
  server-side apply when the step's `sync` block asks for it, and client-side
  apply otherwise.
- **ENGINE-20** When Bootwright applies a built step folder, it MUST add no
  label and no annotation of its own to the resources.

- **ENGINE-21** When a directly executed step is destined for Git,
  Bootwright MUST check that controller and engine profiles render and
  apply the same content with the same options, against the
  [render evidence](compatibility.md#render-evidence) of the protected
  review. Verify the live engine profile before child creation, promotion
  and transfer, and refuse unsupported renderer or admission differences
  (`engine.invalid`).

### The project and the Git credential

- **ENGINE-22** Bootwright MUST create both projects before any Application
  of a pair. The root project `root-<repository>` permits only Application
  objects from the protected repository into the engine namespace on the
  local cluster. Only platform administrators control the watched directory,
  project definitions, policies and credentials. Check exact paths and
  rendered objects at [publication](compatibility.md).
- **ENGINE-23** Bootwright MUST restrict the child project `layer-<repository>`
  to that repository and local cluster. `access.admin: true` permits
  administrative platform content only from an administrator-controlled
  layer. Otherwise enforce the declared namespace and group/kind allowlists
  on every rendered object, including direct steps. Map `core` to the empty
  Kubernetes API group. Forbid wildcards, cluster-scoped kinds, privileged
  namespaces, controller credentials,
  RBAC and controller configuration in delegated projects. Verify native
  admission and workload security policies before granting access.
  Require a reviewed namespaced kind and version for offline validation.
  Confirm that the target advertises that kind as namespaced before direct
  delivery or project activation. Reject incomplete, mixed or unsupported grants with `engine.invalid`.

- **ENGINE-24** Before activating a pair, Bootwright MUST place a read-only
  credential restricted to that engine and repository. Use a separate
  project grant issued under [the publication contract](git.md#the-server) for managed Git.
  For external Git require `readCredentialsRef` on a single-cluster binding.
  For managed Git forbid that override.
  Record the native grant identity and verify its scope and an authenticated
  read through that engine. Refuse grants shared across pairs, credentials
  with write access, and access to other repositories including `blueprint`.
  Never give an engine either controller token.
  For a managed reader place the native grant ID and UTC renewal deadline on
  the repository Secret as `bootwright.io/git-reader-id` and
  `bootwright.io/git-reader-expires-at`. Verify these against the
  live grant. Keep the token value only in private storage. The operator
  can replace the reader using the Git service and the Argo CD Secret directly
  after [permanent handover](../../HANDOVER.md).
- **ENGINE-25** Bootwright MUST put the owner mark on both projects, the engine's
  Git credential and root Application.
- **ENGINE-26** Bootwright MUST require [trust consent](../lifecycle/safety.md)
  for first credential placement and every new or expanded project grant.
  Require explicit repository, engine, destination and access in the same
  binding. Compare the resolved grant against the previous grant even
  when only target labels changed.
  Include new targets. Turning on `grantClusterAdmin` for a cluster, new
  or existing, is a `trust` effect that names the cluster. Show the
  cluster, repository and old and proposed permissions. Before activation verify current content, project policy
  and who can change the source or routing. A reduction must identify
  affected consumers and preserve the [retirement rules](../lifecycle/destroy.md).
- **ENGINE-27** Bootwright MUST NOT write a project, an engine's Git
  credential or a root Application to a Git repository.

So a layer cannot widen its own rights in Git. The engine's Git credential
is a placed Secret: [secrets](../trust/secrets.md) says when it is placed
again.

### Application files

- **ENGINE-28** When Bootwright writes an Application file, it MUST write the
  form that the table in [Model](#model) gives. Temporary recovery entries
  follow ENGINE-32.
- **ENGINE-29** For each of `selfHeal` and `prune` Bootwright MUST use
  the step's explicit `sync` value first. When `selfHeal` is absent on the
  Git server's add-on run or its same-cluster prerequisites, use `false`.
  Remaining values come from `GitOpsBinding.spec.initialSyncPolicy`.

Disabling self-heal alone cannot fence future syncs. A later
`GitOpsBinding` change never rewrites a sync policy owned by Git.

### Before the hand-off

- **ENGINE-30** For each due step, including on a cluster with a live root,
  Bootwright MUST prepare its Application outside the watched directory.
  Create the child at the exact [staged commit](git.md) only after its
  prerequisites pass and the engine can read that commit. For direct steps,
  defer creating the child until Git is published. Before the child syncs,
  compare the directly applied resources with the rendered candidate and
  block unexpected changes, replacements, deletion or ownership conflict.
  Permit only the verified tracking metadata change on transfer. Keep each
  child pinned until activation.

[Package checks](packages.md) gate each step. For example, the FDF
connection waits for the operator, Ceph export and placed Secret. Existing
children keep reconciling while new children are staged.

### The hand-off

- **ENGINE-31** After every new step of a pair is ready, Bootwright MUST
  verify the complete candidate and publish the prepared entries together
  using the [conditional update](git.md). Never replace an existing
  user file. For a rebuilt cluster use the verified files already in Git.
  A pair without steps needs no root.
- **ENGINE-32** Bootwright MUST create one root Application named
  `root-<repository>` in the engine namespace and its dedicated root project.
  The root reads `argocd/clusters/<cluster>` from the active branch with
  automated sync, `selfHeal: true` and `prune: false`. During [recovery](../lifecycle/state.md)
  hold both root and children at the selected commits until release.
  Pinning the root alone cannot pin children whose files specify a branch.
  Use an isolated protected recovery branch with child entries pinned
  to content commits. For a new root it is also safe to withhold the root
  and create only pinned children. For a surviving root, fence automatic
  writes before restoring Git access and prove both levels are pinned.
  Never overwrite the ordinary branch to perform this hold.
- **ENGINE-33** Bootwright MUST verify the root's successful sync at the
  approved revision and its tracking of each expected child. For each child
  verify identity, effective source URL, path, revision, renderer, project,
  destination, successful sync, health and native readiness. Verify each
  directly applied object's UID and allowed changes after transfer. Record
  the exact revisions, identities and transfer before reporting success.
  A newer head needs fresh validation. A synced root alone never suffices.
- **ENGINE-34** On interruption Bootwright MUST inspect the accepted Git
  commit, root, child and live effects before retrying. Resume missing
  verification and record an observed transfer without replaying it. For a
  proved absent root, verify the accepted files and children before
  recreating it. An unknown result blocks (`safety.unknown-state`), a
  conflicting identity blocks (`safety.foreign`), and failed readiness
  reports `apply.step-failed`. Never revert a transferred child to a pin on
  an ordinary retry.

### After the hand-off

- **ENGINE-1** After transfer Bootwright MUST leave that child's Kubernetes
  resources to Git. The hand-off excludes engine wiring, all Secrets
  placed by Bootwright and explicit native operations outside Git.
- **ENGINE-35** On a live pair Bootwright MUST stage and activate additions
  under the same ordering and transfer protocol. A changed binding cannot
  overwrite an active file.
- **ENGINE-36** After transfer Bootwright MUST execute an existing Git step
  again only for a verified replacement cluster. [Migrations](git.md)
  update existing content through Git. Order interacting day-2 changes in
  the native controller or separate reviewed promotions.
- **ENGINE-37** Bootwright MUST remove an Application or its file only for
  authorized [retirement](../lifecycle/destroy.md)
  or a verified [fleet move](fleet.md). Whole-cluster removal
  preserves the repository. A non-pruning root leaves the live child after
  a file deletion.
- **ENGINE-38** Bootwright MUST block an unbound Application in a watched
  directory (`engine.application-file-added`). Reject nested Applications
  and ApplicationSets in arbitrary content. Bind each additional source
  explicitly so its access, dependencies and recovery can be checked.

## Scenarios

### ENGINE-S1 First hand-off of a workload cluster

Proves: ENGINE-22, ENGINE-24, ENGINE-26, ENGINE-30, ENGINE-31, ENGINE-32,
ENGINE-33.

- Given `ocp-east` with its engine, and `infra-basic` published on `platform-git`
- And the `load-balancer` add-on run on `ocp-east` is due
- When the operator runs `bootwright apply`
- Then the plan lists the engine's Git credential on `ocp-east` as a `trust`
  effect
- And Bootwright creates `root-infra-basic` and `layer-infra-basic` projects and places that credential
- And it creates the Application `metallb-operator`, pinned to the commit
  that holds its folder, and waits until the step is `done`
- And when every step of `ocp-east` and `infra-basic` is `done`, it creates
  `root-infra-basic`, verifies the transfer and records each healthy child revision

### ENGINE-S2 The Git server's add-on runs on `hub-east`

Proves: ENGINE-12, ENGINE-14, ENGINE-15, ENGINE-20, ENGINE-29.

- Given `hub-east` installed with its engine, and no Git server yet
- When the operator runs `bootwright apply`
- Then Bootwright builds the folders of `data-foundation`, `cert-manager` and
  `git-server` from its copies and applies them to `hub-east` without the
  engine
- And the Application files of these add-on runs have `selfHeal: false`
- And at the hand-off the engine tracks those resources with no other change

### ENGINE-S3 A `k8s` step that no GitOpsBinding covers

Proves: ENGINE-8.

- Given the destination of the `GitOpsBinding` `infra-basic` selects only
  `role: workload`
- And the binding `data-foundation` still selects all four clusters
- When the operator runs `bootwright validate`
- Then it is refused with `engine.not-bound`, which names `data-foundation`,
  `hub-east` and `infra-basic`

### ENGINE-S4 A new binding after the hand-off

Proves: ENGINE-30, ENGINE-33, ENGINE-34, ENGINE-35.

- Given a live root and a new mixed FDF run on that cluster
- When the operator interrupts the operation after the native export
- Then no connection Application is active before Secret placement
- And continuation verifies the export, places the Secret and runs the pinned connection
- And if the publication succeeded before another interrupt, continuation
  verifies the live children and records the transfer without repeating the export

### ENGINE-S5 A person changes a step folder

Proves: ENGINE-1, ENGINE-36.

- Given `ocp-east` and `infra-basic` handed off
- When a person changes the MetalLB pool of `ocp-east` in Git, and the
  operator runs `bootwright apply`
- Then the engine applies the change
- And Bootwright plans no step of that folder again and changes none of its
  resources

### ENGINE-S6 One pair fails

Proves: ENGINE-31.

- Given a first installation without existing roots
- And the `load-balancer` add-on run failed on `ocp-west`
- When the operation ends
- Then `root-infra-basic` does not exist on `ocp-west`
- And `root-cluster-base` on `ocp-west` and `root-infra-basic` on `ocp-east`
  are created

### ENGINE-S7 Transfer after standalone installation

Proves: ENGINE-39, ENGINE-40, ENGINE-41.

- Given a healthy operator installed directly without a Git server
- When a reviewed binding change requests transfer to a prepared layer
- Then Bootwright blocks a rendering that replaces a resource
- And after a matching candidate syncs, a retry verifies the child and
  existing UIDs before recording Git ownership
- And removing the binding does not delete its resources

### ENGINE-S8 One engine cannot read another repository

Proves: ENGINE-24, ENGINE-26.

- Given two engines with different repository assignments and `blueprint` in the same group
- When the provider grants either engine access to both repositories
- Then the affected pair stays inactive until the grant is narrowed and proved
- And neither engine can read `blueprint`
- And a new selector match requires fresh review before activation

### ENGINE-S9 Controlled engine upgrade

Proves: ENGINE-2, ENGINE-6, ENGINE-10, ENGINE-11, ENGINE-21.

- Given an existing engine with healthy children on the target cluster
- When a second engine selects that cluster, validation refuses the overlap
- When the administrator instead changes the package of the existing engine
- Then Bootwright leaves a mismatched InstallPlan unapproved
- And after approving the verified plan it checks the running engine profile,
  grants and child health before resuming dependent transfers

### ENGINE-S10 A repository routed through a Fleet

Proves: ENGINE-6, ENGINE-8, ENGINE-9, ENGINE-42, ARCHITECTURE-10.

Under DEC-82 a Fleet resolves to the hub hosting a selected package.
A route through that Fleet supplies the same binding and permissions to
planning, rendering and execution. A second route for the same repository
directly on the hub fails admission. An unrelated hub gains no grant.

### ENGINE-S11 Cluster administrator rights for an engine

Proves: ENGINE-3, ENGINE-26.

- Given an engine binding that selects `hub-east` and `ocp-east` with vendor permissions
- When the operator sets `grantClusterAdmin: true` and runs `bootwright apply --dry-run`
- Then the plan shows one `trust` effect for each of `hub-east` and `ocp-east`, and an acceptance id
- When the operator runs `bootwright apply --yes` without that id
- Then the elevation is refused, and the engine's permissions do not change
- When a new cluster later matches the binding
- Then its elevation is a new `trust` effect that names that cluster

### ENGINE-S12 Delegated resource scope

Proves: ENGINE-23.

- Given a delegated project naming a StorageClass or an OpenShift Role
- When the operator validates the blueprint
- Then validation refuses it and a namespaced ConfigMap still needs target discovery

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `engine.not-bound` | refused | ENGINE-8 | Add a `GitOpsBinding` that covers the repository on the cluster, or narrow the add-on binding. |
| `engine.invalid` | refused | ENGINE-5, ENGINE-6, ENGINE-16, ENGINE-21, ENGINE-23, ENGINE-24, ENGINE-39, ENGINE-40: a `GitOpsEngine` or `GitOpsBinding` breaks a wiring rule, or a bootstrap package has a sync wave or hook | Correct the bindings or the package version as the message says, then run `bootwright validate`. |
| `engine.application-file-added` | blocked | ENGINE-38 | Remove the unbound entry through review or declare a binding and verify its ownership before activation. |

## Fields

### GitOpsEngine

The engines on a set of clusters.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed.addonBindingRef` | string | yes | | immutable | The `AddonBinding` of an add-on that delivers `gitOpsEngine`. Each object that it selects gets one engine. |

### GitOpsBinding

Which engine applies which repository to which clusters, with the first sync
policy. It chooses no folders: `AddonBinding` objects do that.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.repositoryRef` | string | yes | | immutable | The `GitRepository` that the engines apply. Not `blueprint`. |
| `spec.engineRef` | string | yes | | immutable | The `GitOpsEngine` whose engines apply the repository. |
| `spec.destination.kind` | `OpenShiftCluster` or `Fleet` | yes | | immutable | The kind of the destination. A `Fleet` resolves to its active hub (ENGINE-9). |
| `spec.destination.names` | list of strings | one of | | live | The destination objects by name. |
| `spec.destination.selector` | selector | one of | | live | The destination objects by label. |
| `spec.access` | object | yes | | live | Exactly one of administrator access or both nonempty allowlists. A change of rights requires review and fresh verification before activation. |
| `spec.access.admin` | boolean | one of | | live | Only `true`. The entire layer is restricted to platform administrators. |
| `spec.access.namespaces[]` | list of strings | with `kinds` | | live | Exact, unique workload namespaces. Ordering has no meaning. |
| `spec.access.defaultNamespace` | string | several namespaces | sole namespace | live | Must be in the namespace allowlist. Forbidden with `admin`. |
| `spec.access.kinds[].group` | string | with `namespaces` | | live | Exact API group, `core` for the Kubernetes core group. |
| `spec.access.kinds[].kind` | string | with `namespaces` | | live | Exact namespaced resource kind. |
| `spec.readCredentialsRef` | string | external Git only | | live | A `token` or `usernamePassword` Secret for this pair alone. Select one named OpenShift cluster. |
| `spec.initialSyncPolicy.selfHeal` | boolean | yes | | initial | First `selfHeal` of the Application files, unless the step's package or the Git server rule sets it. |
| `spec.initialSyncPolicy.prune` | boolean | yes | | initial | First `prune` of the Application files, unless the step's package sets it. |

### Engine upgrade file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `cluster` | The recorded cluster ID. |
| `fromPackage`, `toPackage` | The digests of the installed and the proposed engine package. |
| `fromCSV`, `toCSV` | The installed and the proposed CSV of the transition. |
| `subscriptionUID`, `planUID` | The UIDs of the live Subscription and InstallPlan. |
| `planDigest` | SHA-256 of the JSON array of CSV names, generation and resolved `status.plan`, in that order. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. |
