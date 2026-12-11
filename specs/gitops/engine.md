# GitOps engine

This file covers the GitOps engine on a cluster and how a GitOps repository
is wired to it. It says which add-on runs Bootwright applies itself before
the Git server can serve, how the hand-off from Bootwright to Git happens, and
what Bootwright still does on a cluster after the hand-off.

- **Area:** `engine` (rules `ENGINE-n`, codes `engine.*`)
- **Owns:** `GitOpsEngine` and `GitOpsBinding`; the engine package and the
  engine's rights; the bootstrap set; how Bootwright builds and applies a step
  folder itself; the form of an Application file and its first sync policy;
  the project and the engine's Git credential; the hand-off and the root
  Application; what Bootwright does after the hand-off (`ENGINE-1`).
- **Related:** [packages](packages.md), [bindings](bindings.md),
  [git](git.md), [compatibility](compatibility.md), [fleet](fleet.md),
  [input](../lifecycle/input.md), [plan](../lifecycle/plan.md),
  [apply](../lifecycle/apply.md), [destroy](../lifecycle/destroy.md),
  [safety](../lifecycle/safety.md), [secrets](../trust/secrets.md),
  [trust](../trust/trust.md)

## Scope

- The package format, `applyBy`, `approve`, the checks, when a step is
  `done`, and the default add-ons: [packages](packages.md).
- What Bootwright writes to Git and when, the names in Git, publish and sync
  back: [git](git.md).
- A difference between a binding value and Git: [bindings](bindings.md).
- The check for sync waves and hooks in Git: [compatibility](compatibility.md).
- A Git server that does not answer or is lost: [apply](../lifecycle/apply.md).
- Removing an add-on run and the objects of the hand-off:
  [destroy](../lifecycle/destroy.md).
- Placed Secrets: [secrets](../trust/secrets.md). Sensitive effects:
  [safety](../lifecycle/safety.md).
- Building a step folder offline, and who administers what:
  [trust](../trust/trust.md).
- The hand-off of each pair in `status`: [state](../lifecycle/state.md).
- Fleets and the active hub: [fleet](fleet.md).

## Model

| Thing | What it is | Who owns it |
| --- | --- | --- |
| `GitOpsEngine` | The engines on a set of clusters: one engine on each cluster that its binding selects. | The operator, in `foundation`. |
| `GitOpsBinding` | Which engine applies which repository to which clusters, with the first sync policy. | The operator, in `foundation`. |
| engine package | The add-on that delivers the capability `gitOpsEngine`. It declares `applyBy: bootwright`. | Bootwright, on every cluster. |
| bootstrap set | The add-on runs that Bootwright applies itself, because something that it builds needs them before the Git server can serve. | Bootwright until the hand-off, then Git. |
| project | One Argo CD project per cluster and repository. | Bootwright. Not in Git. |
| engine's Git credential | One Argo CD credential template per cluster and Git server. | Bootwright. Not in Git. |
| Application file | One Argo CD Application per step folder, under `argocd/clusters/<cluster>/`. | Bootwright writes it once. Then Git owns it. |
| root Application | `root-<repository>`: one per cluster and repository. It applies the Application files of that cluster. | Bootwright. Not in Git. |
| hand-off | The moment the root Application of a cluster and a repository exists and has synced. | Bootwright makes it. Then Git owns the content of the pair. |

A pair is one cluster and one repository. The hand-off happens pair by pair.
Before it, Bootwright starts each step itself. After it, Git owns the content
of that pair, and Bootwright only adds steps that it never wrote.

```yaml
# excerpt of examples/cloud-platform/input-files/gitops/engines/argocd.yaml
apiVersion: bootwright.io/v1alpha1
kind: GitOpsEngine
metadata:
  name: argocd
spec:
  managed:
    addonBindingRef: gitops-engine
---
# excerpt of examples/cloud-platform/input-files/gitops/bindings/infra-basic.yaml
apiVersion: bootwright.io/v1alpha1
kind: GitOpsBinding
metadata:
  name: infra-basic
spec:
  repositoryRef: infra-basic
  engineRef: argocd
  destination:
    kind: OpenShiftCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values: [workload, hub]
  syncPolicy:
    selfHeal: true
    prune: false
```

The binding `gitops-engine` gives each of the four clusters one engine.

**An Application file.** This is the file of the `operator` step of the
`metallb` add-on run on `ocp-east`:

```yaml
# examples/cloud-platform/gitops-repos/infra-basic/argocd/clusters/ocp-east/metallb-operator.yaml
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: metallb-operator
  namespace: openshift-gitops
spec:
  project: infra-basic
  source:
    repoURL: https://git.example.test/platform/infra-basic.git
    path: metallb/clusters/ocp-east/operator
    targetRevision: main
  destination:
    server: https://kubernetes.default.svc
  syncPolicy:
    automated:
      selfHeal: true
      prune: false
```

| Part of the file | Value |
| --- | --- |
| `metadata.name` | The name of the file without `.yaml`; [git](git.md) gives the name. |
| `metadata.namespace` | The engine's namespace ([ENGINE-4](#engines-and-wiring)). |
| `spec.project` | The name of the repository. |
| `spec.source.repoURL` | The Git server's `managed.url`, `/`, the repository's `project`, and `.git`. |
| `spec.source.path` | The step folder of this target, for example `<add-on>/clusters/<cluster>/<step>`. |
| `spec.source.targetRevision` | The repository's branch. |
| `spec.destination.server` | `https://kubernetes.default.svc`: the engine's own cluster. |
| `spec.syncPolicy.automated` | `selfHeal` and `prune` of the first sync policy ([ENGINE-28](#application-files)). |
| `spec.syncPolicy.syncOptions` | `ServerSideApply=true` when the step's `sync` block asks for server-side apply. Absent otherwise. |

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install the engine | The engine package. In the default add-on `openshift-gitops`: the Red Hat OpenShift GitOps OLM operator and its `ArgoCD` resource. |
| Limit what one repository may do on a cluster | Argo CD `AppProject`. |
| Give the engine read access to the Git server | An Argo CD credential template: a Kubernetes Secret with the label `argocd.argoproj.io/secret-type: repo-creds`. |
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
| Root Application | The owner mark. | The next `apply` creates it again ([ENGINE-33](#the-hand-off)). |
| Application that Bootwright creates before the hand-off | None of its own. It is made exactly from its Application file and is content of an owned cluster. It is never `foreign`. | The step is created again, as the plan decides. |
| A Kubernetes resource of a step folder | None of its own. It is content of an owned cluster. | The step is created again, as the plan decides. |

## Rules

### Engines and wiring

- **ENGINE-2** Bootwright MUST install exactly one engine on each cluster that
  the binding named by `GitOpsEngine.spec.managed.addonBindingRef` selects.
  Rests on DEC-88.
- **ENGINE-3** The package of an add-on that delivers `gitOpsEngine` MUST give
  the engine cluster-admin on its own cluster only, an Argo CD `default`
  project that allows nothing, and the Git server's CA bundle as an input.
- **ENGINE-4** Bootwright MUST use as the engine's namespace on a cluster the
  output `namespace` of the capability `gitOpsEngine` that the engine's add-on
  run delivers there ([packages](packages.md)).
- **ENGINE-5** If the binding that a `GitOpsEngine` names is of an add-on that
  does not deliver `gitOpsEngine`, Bootwright MUST refuse the input before any
  change (`engine.invalid`).
  Rests on DEC-88.
- **ENGINE-6** If two `GitOpsEngine` objects put an engine on the same
  cluster, a `GitOpsBinding` names `foundation` as its repository, or two
  `GitOpsBinding` objects cover the same repository on the same cluster,
  Bootwright MUST refuse the input before any change (`engine.invalid`).
  Rests on DEC-88.
- **ENGINE-7** If a `GitOpsBinding` reaches a cluster where its `engineRef`
  installs no engine, Bootwright MUST refuse the input before any change
  (`bindings.not-delivered`, [bindings](bindings.md)).
  Rests on DEC-88.
- **ENGINE-8** If a `k8s` step that is written to Git, of the bootstrap set or
  not, has no `GitOpsBinding` that covers its repository on its cluster (for a
  Fleet target, the active hub), Bootwright MUST refuse the input before any
  change (`engine.not-bound`).
  Rests on DEC-88.
- **ENGINE-9** Where `spec.destination.kind` of a `GitOpsBinding` is `Fleet`,
  Bootwright MUST wire the repository only to the engine of the cluster that
  `spec.hubs.activeClusterRef` of each named or selected Fleet names.
  Rests on DEC-82.

`validate` and every operation check these rules
([input](../lifecycle/input.md)). A cluster that a new label puts into a
destination is wired at the next `apply`. If a cluster leaves a destination
while an add-on binding still puts a `k8s` step of that repository on it,
`ENGINE-8` refuses the input. The operator then narrows the add-on binding,
and [destroy](../lifecycle/destroy.md) removes the add-on run.

### The engine's own add-on run

An `applyBy: bootwright` step ([packages](packages.md)) is never in Git. The
engine's add-on run is not part of the bootstrap set and needs no
`GitOpsBinding`.

- **ENGINE-10** Bootwright MUST apply every step of an `applyBy: bootwright`
  add-on run itself on its cluster, also after the hand-off, and MUST NOT
  write it to a Git repository.
  Rests on DEC-97.
- **ENGINE-11** When the binding of an `applyBy: bootwright` add-on names a new
  package version, Bootwright MUST approve the install plan whose CSV equals
  the `startingCSV` of that version, and no other.
  Rests on DEC-97.

### The bootstrap set

- **ENGINE-12** Bootwright MUST put into the bootstrap set the add-on run that
  a `GitServer` names in `spec.managed.addonBindingRef`, and every add-on run
  that an add-on run of the set needs on the same target through `requires`,
  `inputs.from` or `afterRefs`, transitively.
- **ENGINE-13** Bootwright MUST put into the bootstrap set every add-on run
  that delivers a capability which an `InfraProvider` lists in
  `spec.kubevirt.requires[]` on its host cluster, with what that add-on run
  needs, as in `ENGINE-12`.
  Rests on DEC-72.
- **ENGINE-14** Bootwright MUST apply every step of an add-on run in the
  bootstrap set itself, without the engine, from its copy. Such a step MUST
  NOT wait for the Git server, unless its folder is missing in a published
  repository whose server does not answer: writing the folder needs the
  server, as for every step ([git](git.md)).
- **ENGINE-15** Bootwright MUST build each step folder of the bootstrap set on
  the controller from its copy, at the commit that holds the step's folder:
  the pinned commit, or the commit that this operation wrote for the step
  ([git](git.md)).
- **ENGINE-16** If a package of an add-on run in the bootstrap set, or a
  package that declares `applyBy: bootwright`, has a template with an Argo CD
  sync wave or hook, Bootwright MUST refuse the binding before any change
  (`engine.invalid`).

This check reads `foundation` and the catalog, never a GitOps repository. A
folder in Git that gains a sync wave or a hook later is blocked by the
[compatibility](compatibility.md) check.

In the example, the KubeVirt providers of the hubs put `nmstate`,
`secondary-networks`, `data-foundation` and `virtualization` on `ocp-east`
and `ocp-west` into the bootstrap set.

A Git server that does not answer, or is lost, is handled by
[apply](../lifecycle/apply.md). [git](git.md) says how the copies reach a
server that was built again.

### Building and applying a step folder

These rules hold wherever Bootwright builds or applies a step folder itself:
for the bootstrap set, for `applyBy: bootwright`, for each version of a
replay ([versions](versions.md)) and for a removal.

- **ENGINE-17** When Bootwright builds a step folder, it MUST use the
  kustomize and Helm that ship with the Bootwright build, or the versions
  that [environment](../api/environment.md) declares instead.
  Rests on DEC-81.
- **ENGINE-18** When Bootwright builds a Helm step folder, it MUST pass the
  step's Application name as the release name, the namespace of the
  Application's destination, and the cluster's Kubernetes version and API
  list.
- **ENGINE-19** When Bootwright applies a built step folder, it MUST use
  server-side apply when the step's `sync` block asks for it, and client-side
  apply otherwise.
- **ENGINE-20** When Bootwright applies a built step folder, it MUST add no
  label and no annotation of its own to the resources.

The aim is the same result as the engine's own build. A difference shows as an
Application that is out of sync after the hand-off.

### The project and the Git credential

- **ENGINE-21** Bootwright MUST create the project of a cluster and a
  repository before the first Application of that pair, the root Application
  included.
- **ENGINE-22** Bootwright MUST create the project with the name of the
  repository, that repository's address as its only source, this cluster as
  its only destination, and every kind allowed, cluster-scoped kinds included.
- **ENGINE-23** Before the first Application on a cluster that reads a
  repository of a Git server, Bootwright MUST place one engine's Git
  credential for that server: a credential template for its `managed.url`
  with the `readCredentials` output of the Git server's add-on run.
- **ENGINE-24** Bootwright MUST put the owner mark on each project, engine's
  Git credential and root Application.
- **ENGINE-25** Bootwright MUST list as a `trust` effect each engine's Git
  credential that it places on a cluster where it was not placed before
  ([safety](../lifecycle/safety.md)).
- **ENGINE-26** Bootwright MUST NOT write a project, an engine's Git
  credential or a root Application to a Git repository.

So a layer cannot widen its own rights in Git. The engine's Git credential
is a placed Secret: [secrets](../trust/secrets.md) says when it is placed
again.

### Application files

- **ENGINE-27** When Bootwright writes an Application file, it MUST write the
  form that the table in [Model](#model) gives.
- **ENGINE-28** Bootwright MUST take each of `selfHeal` and `prune` of an
  Application file from the first of these that sets it: the step's `sync`
  block in its package; `selfHeal: false` for the Git server's add-on run and
  the add-on runs it needs on the same cluster; the `GitOpsBinding` policy.

With `selfHeal: false` on the Git server's cluster, a person can repair the
Git server by hand while Git cannot be reached, and the repair stays. A later
change of the `GitOpsBinding` policy does not change a file that Git owns.

### Before the hand-off

- **ENGINE-29** Before the hand-off of a pair, when a step of that pair that
  the engine applies is due, Bootwright MUST create the step's Application
  from its Application file, with `targetRevision` set to the commit that
  holds the step's folder, as in ENGINE-15.

[packages](packages.md) says when such a step is `done`, and when Bootwright
approves its first install plan. Playbook steps and placed Secrets come
between the steps, in plan order.

### The hand-off

- **ENGINE-30** When the repository of a pair is published, the pair has a
  step, and every planned step of it is `done`, Bootwright MUST create the
  root Application of that pair. A pair without a step has no hand-off.
- **ENGINE-31** Bootwright MUST create the root Application with the name
  `root-<repository>`, in the engine's namespace and the project of the pair,
  with the source `argocd/clusters/<cluster>` on the repository's branch, and
  with automated sync, `selfHeal: true` and `prune: false`.
- **ENGINE-32** Bootwright MUST count the hand-off of a pair as done only when
  its root Application has synced at the last commit that holds a step folder
  of the pair (ENGINE-15), or a commit that descends from it.
- **ENGINE-33** When an observation finds the root Application of a
  handed-off pair `absent`, Bootwright MUST create it again.

The root Application does not prune: when a person deletes a file in Git, the
Application stays. It moves every Application of the pair to the branch, and
creates the Applications of the bootstrap set, which then track the resources
that Bootwright applied.

### After the hand-off

- **ENGINE-1** After the hand-off of a cluster and a repository, Bootwright
  MUST NOT change the Kubernetes resources that the engine applies from that
  repository on that cluster.
- **ENGINE-34** After the hand-off of a pair, Bootwright MUST write an
  Application file to that repository only for a step that it never wrote,
  and only when that step is due.
- **ENGINE-35** After the hand-off of a pair, Bootwright MUST plan a `k8s`
  step of that pair again only when its cluster was built again.
- **ENGINE-36** After the hand-off of a pair, Bootwright MUST NOT delete an
  Application file or an Application of that pair, except when `destroy`
  removes the add-on run that owns it, the `GitOpsBinding` that wires the
  pair, or the cluster ([destroy](../lifecycle/destroy.md)), or when the
  active hub of a Fleet changes ([fleet](fleet.md)).
  Rests on DEC-73.
  Rests on DEC-96.
- **ENGINE-37** When Bootwright finds an Application file that belongs to no
  step it wrote, it MUST keep the file and report it
  (`engine.application-file-added`).

Git owns the step folders, the common templates, the values and the
Application files. Because Bootwright adds an Application file only when its
step is due, the root Application starts the steps in plan order without sync
waves.

A cluster that is built again gets a new engine. Its pairs go through the
steps before the hand-off again, with the folders that Git holds.

## Scenarios

### ENGINE-S1 First hand-off of a workload cluster

Proves: ENGINE-21, ENGINE-23, ENGINE-25, ENGINE-29, ENGINE-30, ENGINE-31,
ENGINE-32.

- Given `ocp-east` with its engine, and `infra-basic` published on `gitlab`
- And the `load-balancer` add-on run on `ocp-east` is due
- When the operator runs `bootwright apply`
- Then the plan lists the engine's Git credential on `ocp-east` as a `trust`
  effect
- And Bootwright creates the project `infra-basic` and places that credential
- And it creates the Application `metallb-operator`, pinned to the commit
  that holds its folder, and waits until the step is `done`
- And when every step of `ocp-east` and `infra-basic` is `done`, it creates
  `root-infra-basic`, which syncs on `main`

### ENGINE-S2 The Git server's add-on runs on `hub-east`

Proves: ENGINE-12, ENGINE-14, ENGINE-15, ENGINE-20, ENGINE-28.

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

Proves: ENGINE-34.

- Given `ocp-east` and `infra-basic` handed off
- When the binding `cert-manager` also selects `ocp-east` and the operator
  runs `bootwright apply`
- Then Bootwright writes `argocd/clusters/ocp-east/cert-manager-operator.yaml`
  when the step is due, and `root-infra-basic` creates the Application
- And Bootwright records the step `done` as [packages](packages.md) says

### ENGINE-S5 A person changes a step folder

Proves: ENGINE-1, ENGINE-35.

- Given `ocp-east` and `infra-basic` handed off
- When a person changes the MetalLB pool of `ocp-east` in Git, and the
  operator runs `bootwright apply`
- Then the engine applies the change
- And Bootwright plans no step of that folder again and changes none of its
  resources

### ENGINE-S6 One pair fails

Proves: ENGINE-30.

- Given the `load-balancer` add-on run failed on `ocp-west`
- When the operation ends
- Then `root-infra-basic` does not exist on `ocp-west`
- And `root-cluster-base` on `ocp-west` and `root-infra-basic` on `ocp-east`
  are created

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `engine.not-bound` | refused | ENGINE-8 | Add a `GitOpsBinding` that covers the repository on the cluster, or narrow the add-on binding. |
| `engine.invalid` | refused | ENGINE-5, ENGINE-6, ENGINE-16: a `GitOpsEngine` or `GitOpsBinding` breaks a wiring rule, or a bootstrap package has a sync wave or hook | Correct the bindings or the package version as the message says, then run `bootwright validate`. |
| `engine.application-file-added` | note | ENGINE-37 | Nothing: the engine applies the file as it is. |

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
| `spec.repositoryRef` | string | yes | | immutable | The `GitRepository` that the engines apply. Not `foundation`. |
| `spec.engineRef` | string | yes | | immutable | The `GitOpsEngine` whose engines apply the repository. |
| `spec.destination.kind` | `OpenShiftCluster` or `Fleet` | yes | | immutable | The kind of the destination. A `Fleet` resolves to its active hub (ENGINE-9). |
| `spec.destination.names` | list of strings | one of | | live | The destination objects by name. |
| `spec.destination.selector` | selector | one of | | live | The destination objects by label. |
| `spec.syncPolicy.selfHeal` | boolean | yes | | initial | First `selfHeal` of the Application files, unless the step's package or the Git server rule sets it. |
| `spec.syncPolicy.prune` | boolean | yes | | initial | First `prune` of the Application files, unless the step's package sets it. |
