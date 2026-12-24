# Argo CD

- **Extension:** `argocd` (rules `ARGOCD-n`)
- **Implements:** `GitOpsEngine`
- **Add-ons:** `openshift-gitops`
- **Owns:** Argo CD as the engine: its package, names, Application files,
  projects, read login Secret and removal
- **Related:** `gitops/engine.md`, `gitops/git.md`,
  `gitops/compatibility.md`,
  `lifecycle/retirement.md`,
  `gitops/packages.md`
- **Background:** `knowledge_base/gitops/openshift-gitops.md`,
  `knowledge_base/gitops/argocd-applications.md`,
  `knowledge_base/operations/renew-git-reader.md`

## Model

The engine is Argo CD. A `GitOpsEngine` selects it with `extension: argocd`.
The add-on `openshift-gitops` installs it as Red Hat OpenShift GitOps, with an
OLM operator and the gate of the extension `openshift`.

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `openshift-gitops` | KubernetesCluster (openshift) | | `gitOpsEngine` | Install the retained engine and export its namespace. |

| Core word or operation | In Argo CD |
| --- | --- |
| Engine | The `ArgoCD` instance that the operator creates. |
| Engine file, child, root | An `Application`. |
| Root limits, layer limits | An `AppProject`. |
| Read login | A repository `Secret` in the engine namespace. |
| `verify` | Reads the live `Application` objects, with the tracking identity of the root on each child. |
| `withdraw` with `cascade` | The resources finalizer of Argo CD on the Application. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the engine | OLM `Subscription` of `openshift-gitops-operator`, `InstallPlan` approval, `ArgoCD` | [Installing GitOps](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.19/html-single/installing_gitops/index), [Argo CD instance](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.16/html-single/argo_cd_instance/index) |
| Configure the engine | `ArgoCD`, the `argocd-tls-certs-cm` `ConfigMap`, the `default` `AppProject`, on request a `ClusterRoleBinding` | [Argo CD instance](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.16/html-single/argo_cd_instance/index), [Declarative setup](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/) |
| Upgrade the engine (ARGOCD-4) | Approval of the reviewed `InstallPlan` | [OLM Subscription](https://olm.operatorframework.io/docs/concepts/crds/subscription/) |
| Declare children and the root | `Application` | [Declarative setup](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/) |
| Set root and layer limits | `AppProject` | [Projects](https://argo-cd.readthedocs.io/en/stable/user-guide/projects/) |
| Give the engine its read login | Repository `Secret` (`argocd.argoproj.io/secret-type: repository`) | [Declarative setup](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/) |
| Observe and compare | The live `Application` objects; `argocd app manifests --source git --revision` | [argocd app manifests](https://argo-cd.readthedocs.io/en/stable/user-guide/commands/argocd_app_manifests/) |
| Remove what an Application applied (ARGOCD-16) | `resources-finalizer.argocd.argoproj.io` | [App deletion](https://argo-cd.readthedocs.io/en/stable/user-guide/app_deletion/) |
| Remove the hand-off objects | Deletion of the root `Application`, the `AppProject` objects and the `Secret`, without cascade | [App deletion](https://argo-cd.readthedocs.io/en/stable/user-guide/app_deletion/) |

## Rules

### The engine package

- **ARGOCD-1** The add-on `openshift-gitops` MUST install the engine with the
  Red Hat OpenShift GitOps OLM operator and its `ArgoCD` resource. It keeps
  the vendor permissions unless the engine binding sets the input
  `grantClusterAdmin: true`, which is the explicit request of ENGINE-3. The
  service account of the engine may have cluster privileges for approved
  platform work. ENGINE-26 makes turning it on a `trust` effect.
- **ARGOCD-2** For every run of an engine package (ENGINE-44), the
  implementation MUST check that the operator's namespace is empty before the
  operator is installed, and MUST witness the defaults that the operator
  creates. The extension of the `GitOpsEngine` selects these checks, never the
  package name.
- **ARGOCD-3** The engine package MUST deny all use of the built-in project
  `default`.

### Engine upgrade

- **ARGOCD-4** The add-on `openshift-gitops` MUST set `reviewedUpgrades: true`
  in the gate of its operator. So a binding that names a new package version
  upgrades the engine only to the exact plan that the operator accepted
  (ENGINE-11).

Once a child owns the Subscription, Git owns the upgrade, and the gate only
observes.

### Folders and names

- **ARGOCD-6** The engine folder of a pair MUST be
  `clusters/<cluster>/<repository>/` in the engine repository, with the name of
  the layer as `<repository>`. For a Fleet target, `<cluster>` is the active hub
  (FLEET-8).
- **ARGOCD-7** The implementation MUST use the names of this table. They take
  part in the collision check of GIT-37. A repository with the name `default`
  gets `layer-default`, so the built-in project `default` is never touched.

  | Core word | Argo CD object | Name |
  | --- | --- | --- |
  | root | `Application` | `root-<repository>` |
  | root limits | `AppProject` | `root-<repository>` |
  | layer limits | `AppProject` | `layer-<repository>` |
  | child | `Application` | The generated step name (`gitops/git.md`). |
  | read login | `Secret`, one per repository | Derived from the repository, checked by GIT-37. |

### Application files

- **ARGOCD-8** For each Git-delivered `k8s` step, `render` MUST write a file
  that declares exactly one `Application` with the fields of this table
  (ENGINE-28). The `sync` block of the step seeds only its first settings.

  | Field | Value |
  | --- | --- |
  | `metadata.name` | The name of the file without `.yaml`. |
  | `metadata.namespace` | The engine's namespace (ENGINE-4). |
  | `Application.spec.project` | `layer-<repository>`. |
  | `Application.spec.source.repoURL` | The recorded Git base URL, `/`, the repository's `project`, and `.git`. |
  | `Application.spec.source.path` | The step folder of this target, for example `<add-on>/clusters/<cluster>/<step>`. |
  | `Application.spec.source.targetRevision` | The repository's active branch. While staged, the exact commit. |
  | `Application.spec.destination.server` | `https://kubernetes.default.svc`, the engine's own cluster. |
  | `Application.spec.destination.namespace` | The explicit default namespace of a restricted project, or its sole namespace. Every rendered object must be within the allowed set. |
  | `Application.spec.syncPolicy.automated` | `selfHeal` and `prune` of the first sync policy (ENGINE-29). |
  | `Application.spec.syncPolicy.syncOptions` | `ServerSideApply=true` when the step's `sync` block asks for server-side apply. Absent otherwise. |

- **ARGOCD-9** In content that is not an engine file, Bootwright MUST refuse a
  nested `Application` and an `ApplicationSet`: each makes the engine apply a
  further source (ENGINE-38, COMPATIBILITY-12).

### Projects and root

- **ARGOCD-10** The project `layer-<repository>` MUST carry the namespace and
  group/kind allowlists of `GitOpsBinding.spec.access`, for only that
  repository and the local cluster (ENGINE-23).
- **ARGOCD-11** The root MUST be one Application `root-<repository>`, in the
  engine namespace and in the project `root-<repository>`, which allows only the
  engine repository as a source and only the kind `Application`. It reads
  `clusters/<cluster>/<repository>` there from the active branch with automated
  sync, `selfHeal: true` and `prune: false` (ENGINE-32).

During `lifecycle/recovery.md`, root and children hold exact
commits in `targetRevision`, on both levels (ENGINE-50).

### The repository Secret

- **ARGOCD-12** The read login of a pair, and that of the engine repository,
  MUST each be one Secret with the label `argocd.argoproj.io/secret-type:
  repository` and the exact repository URL.
- **ARGOCD-13** For a managed reader, the Secret MUST carry the native grant ID
  and the UTC renewal deadline (ENGINE-48) as the annotations
  `bootwright.io/git-reader-id` and `bootwright.io/git-reader-expires-at`.

After the permanent handover (`lifecycle/handover.md`), the operator can
replace the reader with the Git service and this Secret directly.

### Rendering and comparison

- **ARGOCD-14** The implementation MUST name as ordering annotations
  `argocd.argoproj.io/sync-wave` and `argocd.argoproj.io/hook`. Argo CD also
  maps the Helm annotations `helm.sh/hook` and `helm.sh/hook-weight` to its own
  hooks and waves, so a bootstrap step renders without any of the four
  (COMPATIBILITY-10, ENGINE-16).
- **ARGOCD-15** `rendered` MUST run `argocd app manifests` with
  `--source git --revision <commit>` on the live child, also while it is held:
  its `Application` exists without automated sync. The outputs of `rendered`
  come from this table.

  | Output | Argo CD object |
  | --- | --- |
  | `commit` | The revision that the repo-server resolved. It equals the commit of the child, or the call fails. |
  | `engineMarks` | The tracking label or annotation that the live `ArgoCD` instance is configured to set. |
  | `renderer` | The UIDs of the `ArgoCD` instance and of its serving repo-server Deployment, and the observed generation of that Deployment. |

A new rollout of the repo-server gives another `renderer`, so the comparison
is done again (COMPATIBILITY-53).

### Removal

- **ARGOCD-16** To remove what an Application applied, Bootwright MUST use the
  resources finalizer `resources-finalizer.argocd.argoproj.io` on that
  Application, and only after the checks of DESTROY-24.
- **ARGOCD-17** `withdraw` without `cascade` MUST remove an Application without
  that finalizer, so its resources stay. Before a `detach` deletes an
  Application, Bootwright checks that no cascading finalizer is on it
  (DESTROY-63).
- **ARGOCD-18** With a cluster, the hand-off objects that go MUST be the root
  Applications, the projects and the engine's Git logins (DESTROY-14). With
  a `GitOpsBinding`, the root Application and both projects of each pair that
  it wires go.
- **ARGOCD-19** Bootwright MUST keep and report a resource with the sync option
  `Delete=false` (DESTROY-27).
- **ARGOCD-20** The extension MUST list `argoproj.io/Application` and
  `argoproj.io/ApplicationSet` in `protectedResources` (DESTROY-64), so that no
  cascade starts a second cascade outside the reviewed inventory.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The engine (`ArgoCD`) and its operator | The operator keeps it running | Nothing to renew | The new version in Git, then `InstallPlan.spec.approved: true` | `argocd admin import` of an export. Applications come again from Git. |
| The root Applications and the projects | `argocd app sync` | Nothing to renew | With the engine | `argocd admin import`: Git does not hold them (ENGINE-27) |
| The read login (repository `Secret`) | Nothing to start | A new token at the Git server, then this `Secret`, before `bootwright.io/git-reader-expires-at` (ARGOCD-13) | Nothing to upgrade | The same, or `argocd admin import` |

Run `argocd admin export` while the engine works. Vendor documents: [Disaster
recovery](https://argo-cd.readthedocs.io/en/stable/operator-manual/disaster_recovery/),
[Administrator tasks for
Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators).

## Kinds

- `GitOpsEngine`: the engines on a set of clusters
- `GitOpsEngine/implementation.yaml`: the implementation
