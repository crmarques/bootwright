# Argo CD

- **Area:** `argocd` (rules `ARGOCD-n`, codes `argocd.*`)
- **Owns:** `GitOpsEngine` with Argo CD: its objects and their names, the held
  Application, the comparison, the checks after the hand-over
- **Related:** `specs/gitops/engine.md`, `specs/gitops/git.md`,
  `specs/lifecycle/handover.md`
- **Background:** `knowledge_base/gitops/argocd-applications.md`,
  `knowledge_base/gitops/openshift-gitops.md`

## Model

The add-on `openshift-gitops` installs Argo CD on each cluster. This extension gives it
its work.

| Word of the core | In Argo CD | Name | In Git |
| --- | --- | --- | --- |
| root | `Application` | `root`; of a [group](../../gitops/groups.md) `root-<group>-<cluster>` | no |
| limits of a root | `AppProject` | `root`; of a group `root-<group>` | no |
| application, engine file | `Application` | the name of the application | yes |
| limits of a content repository | `AppProject` | `content-<GitRepository>` | no |
| read login | `Secret` with the label `argocd.argoproj.io/secret-type: repository` | `repository-<GitRepository>` | no |

All of them are in the namespace of the engine. Except for the root of a group, the names
are the same on every cluster.

| Operation | What it does here |
| --- | --- |
| `validate` | ARGOCD-21 |
| `render` | One file per application, as in [the engine file](#the-engine-file) |
| `create` | Checks the rights, places the Secrets of the content and all projects, creates the held Applications, waits until each was compared at the commit |
| `compare` | Reads the status of the held Applications |
| `activate` | Places the Secret of the engine repository, creates the root, waits for it and for every Application. It never writes the root of a placed group. |
| `read` | Reads root and Applications. `present`: all exist, follow the branch with automatic sync, and are in sync and healthy. With `objects`, each one also holds as in ARGOCD-30. One that is gone although Git has it, or that Argo CD did not apply for its application, gives `partial`. |
| `remove` | ARGOCD-17 |

### The engine file

`retry` without a limit replaces an order between applications (ENGINE-75). `refresh`
lets a sync that fails take a newer commit, for example the one that repairs it.

```yaml
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: ingress-operator
  namespace: gitops

  labels:
    velero.io/exclude-from-backup: "true"

  annotations:
    argocd.argoproj.io/compare-options: ServerSideDiff=true

spec:
  project: content-base

  source:
    repoURL: https://git.example.test/platform/base.git
    path: ingress/clusters/west/operator
    targetRevision: main

  destination:
    server: https://kubernetes.default.svc

  syncPolicy:
    automated:
      selfHeal: true
      prune: false

    syncOptions:
      - ServerSideApply=true
      - FailOnSharedResource=true

    retry:
      limit: -1
      refresh: true

      backoff:
        duration: 30s
        factor: 2
        maxDuration: 10m
```

## Rules

### Objects

- **ARGOCD-21** `validate` MUST refuse an application that could have the name of a root, of
  a group on any of its members, and `access.kinds` with the group `argoproj.io`
  (`argocd.invalid`). Content with such an object could give itself more rights.
- **ARGOCD-7** The extension MUST use exactly the names of the first table. An object
  with such a name and without the mark is `safety.foreign`. The root of a group is the
  `Application` with the project `root-<group>`, whatever its name: a backup, or what
  places it, can bring it with the name of another member. When something else places it
  (GROUPS-13), the extension MUST NOT write it or its project, and they need no mark.
- **ARGOCD-8** `render` MUST give each application the file shown
  [above](#the-engine-file). Name, project, address, path, branch, `selfHeal` and
  `prune` come from the inputs. `destination.namespace` is set only when the application
  has a `namespace`.
- **ARGOCD-34** Each object MUST have the label `velero.io/exclude-from-backup: "true"`,
  also in an engine file. A backup of the cluster that is restored on another one would
  replace the root there, and Argo CD would then apply the content of the wrong cluster.
  An add-on that installs Argo CD gives its objects of `argoproj.io` this label too.
  Only the root of a group and its project have, in place of it,
  `cluster.open-cluster-management.io/backup: cluster-activation`: they belong to the
  member that takes over.
- **ARGOCD-35** The root of a group and its project MUST carry the mark of the group, not of
  one cluster, when this extension writes them. So the engine of another member knows them
  as ours.
- **ARGOCD-22** An `Application` MUST NOT have the finalizer
  `resources-finalizer.argocd.argoproj.io`. So its deletion never deletes what it
  applied. Only the engine files of a placed group MUST have it: whatever places the group
  waits until the content is gone from one member before it starts it on another one.
- **ARGOCD-10** A project `content-<GitRepository>` MUST have these fields:

  | Field | With `access.admin` | With `access.namespaces` |
  | --- | --- | --- |
  | `sourceRepos` | the address of this repository | the same |
  | `destinations` | server `https://kubernetes.default.svc`, namespace `*` | the same server, once per namespace |
  | `clusterResourceWhitelist` | group `*`, kind `*` | empty |
  | `namespaceResourceWhitelist` | group `*`, kind `*` | the listed kinds; `core` is the group `""` |

- **ARGOCD-11** A root MUST read `clusters/<cluster>` or `clusters/<group>` of the engine
  repository at its branch, with automatic sync, `selfHeal: true` and `prune: false`. Its
  project allows only this repository, the namespace of the engine, and the kind
  `Application`. It reads only files `*.yaml` directly in this folder
  (`directory.include`). Without this, Argo CD would also apply files that ENGINE-78 does
  not see. `render` MUST also give each of these folders a `README.md`: Git has no empty
  folders, and a root whose folder is missing never gets ready.
- **ARGOCD-12** The Secret of a read login MUST have the keys `type: git`, `url`,
  `username` and `password`, with exactly the `repoURL` of the Applications.
- **ARGOCD-23** Every object MUST be written as ADDONS-31 and ADDONS-32 say. An
  `Application` gets the field manager of the engine, so that the root takes over all of
  its fields and removes those that only a held one has. The others get `bootwright`.

### Create

- **ARGOCD-24** For ENGINE-64, `create` MUST ask the cluster (`SubjectAccessReview`) for
  the service account of the application controller: with `access.admin` for every verb
  on everything, else for each listed kind in each listed namespace. It finds the
  account in the workload with the label `app.kubernetes.io/component:
  application-controller`.
- **ARGOCD-25** A held Application MUST be the engine file with these changes:

  | Field | Value |
  | --- | --- |
  | `metadata.finalizers` | absent: the removal of a held one deletes nothing |
  | `syncPolicy.automated` | absent |
  | `source.targetRevision` | the commit of `commits` |
  | `ignoreDifferences` | only this entry, not those of the file: group `*`, kind `*`, JSON pointers `/metadata/annotations/argocd.argoproj.io~1tracking-id` and `/metadata/labels/bootwright.io~1owner`, and the expressions `.metadata.annotations \| select(length == 0)` and `.metadata.labels \| select(length == 0)`, because an empty map would count as a difference |

- **ARGOCD-33** An engine file from Git MUST have only fields that this implementation
  knows, and address, branch, path, project, destination and finalizer as `render` gives
  them. An own `operation`, several sources, a hook or `Replace=true` is a difference. One
  without a run (ENGINE-78) names the project, address and branch of one repository of the
  call, and can leave `automated` out.
- **ARGOCD-26** `create` MUST NOT write an `Application` that has automatic sync
  (ENGINE-71).
- **ARGOCD-27** An Application was compared when `status.sync` names this source and
  this commit. While it has the condition `ComparisonError` or `InvalidSpecError`,
  `create`, `compare` and `activate` ask for a new look with the annotation
  `argocd.argoproj.io/refresh: hard`: Argo CD also looks by itself at any time, and one
  look can fail. When the error stays for five minutes, they end (`engine.cannot-read`).
  One that went away and comes back is a new one.

### Compare

- **ARGOCD-28** `compare` MUST hold `status.resources` of each held Application against
  `objects`: the same set of group, kind, namespace and name, none with
  `requiresPruning`, and each one `Synced`.
- **ARGOCD-29** Argo CD names an object that differs, not its fields. For such an object
  `compare` MUST make a dry run of the server-side apply of `objects` and name the
  fields that this would change. When there are none, it says that Argo CD renders the
  object in another way than Bootwright, and names the version of Argo CD. The core adds
  its own versions of Helm and Kustomize.

### Activate

- **ARGOCD-30** `activate` MUST end only when all of this holds at the same time:

  | Object | Holds |
  | --- | --- |
  | root | `Synced` at the head of the branch, `Healthy`. That of a placed group also has the `spec` that this extension would give it; each other value is named. An empty field and `false` are the same as no field there. |
  | Each Application of a run | Follows the branch, has `automated`, no field of ARGOCD-25; `Synced` and `Healthy`; its last operation, when it has one, is `Succeeded`; no condition that is an error |
  | Each Application without a run (ENGINE-78) | Follows the branch, no field of ARGOCD-25; neither `ComparisonError` nor `InvalidSpecError` |
  | Each object of `objects` | The annotation `argocd.argoproj.io/tracking-id` is `<application>:<group>/<kind>:<namespace>/<name>` (without a namespace of its own: that of `destination`), and the UID is that of the comparison. Argo CD never marks a CRD: there the writer `argocd-controller` in its managed fields and `Synced` count instead. |

- **ARGOCD-31** When the time limit passes, `activate` MUST name each Application that
  is not ready, with its conditions and the message of its last operation
  (`handover.not-ready`).
- **ARGOCD-36** While `create` or `activate` waits and the application controller has no
  pod that is ready, the step and the error MUST name the pod and the reason that the
  cluster gives. Without this program Argo CD compares nothing.

### Remove

- **ARGOCD-17** `remove` MUST first read every `Application` that has the mark, or whose
  `argocd.argoproj.io/tracking-id` names one of our roots. When one has the finalizer of
  ARGOCD-22, it changes nothing and fails (`argocd.cascade`). Else
  it deletes the roots, these Applications, the projects and the Secrets, in this order.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `argocd.invalid` | ARGOCD-21 | Rename the binding or the add-on, or take the kind out of `access`. |
| `argocd.cascade` | ARGOCD-17 | Take the finalizer out of the engine file in Git when it has it there, else out of the named Application. With it, the objects would be deleted too. Then run the command again. |
