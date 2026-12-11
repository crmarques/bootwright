# Git

This file covers the Git repositories that Bootwright keeps and publishes:
the Git server, the repositories, Bootwright's copy of each one on the
controller, and what Bootwright writes into a GitOps repository and when.
After the first write, Git owns that content, and Bootwright only adds what
is missing.

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** `GitServer`, `GitRepository`, `AddonContent`; the copy, publish,
  sync back and its timer, import; the layout, the layers and the names in
  Git; what Bootwright writes and when; a new package version; a rebuilt
  server; the `git repo` commands
- **Related:** [engine](engine.md), [compatibility](compatibility.md),
  [bindings](bindings.md), [packages](packages.md), [fleet](fleet.md),
  [state](../lifecycle/state.md), [apply](../lifecycle/apply.md),
  [destroy](../lifecycle/destroy.md), [commands](../cli/commands.md)

## Scope

- `foundation`, `context update`, the marks: [state](../lifecycle/state.md).
- Application files, the bootstrap set, the hand-off: [engine](engine.md).
- The compatibility check, `git repo check`:
  [compatibility](compatibility.md).
- `spec.gitOps` of a binding: [bindings](bindings.md). Packages:
  [packages](packages.md). Release folders: [versions](versions.md).
- Waiting for Git: [apply](../lifecycle/apply.md). Removal:
  [destroy](../lifecycle/destroy.md). Tokens: [secrets](../trust/secrets.md).

## Model

| Thing | What it is |
| --- | --- |
| `GitServer` | The managed Git server. An add-on run installs it. It has one stable address. |
| `GitRepository` | One repository on that server. `foundation` and each GitOps repository are `GitRepository` objects. |
| copy | Bootwright's own clone of a repository, in the context on the controller. It is the home of the repository. |
| publish | Push a copy to the Git server. |
| sync back | Fetch a published repository into its copy, fast-forward only. |
| import | Take the server's history as the copy. |
| step folder | The Kubernetes content of one `k8s` step, under `common/` or for one cluster. |
| Application file | A file under `argocd/clusters/<cluster>/` that declares the Argo CD Application of one step folder. |
| `AddonContent` | The file `<add-on>/metadata.yaml`: the add-on, the package version that the folder follows, and its steps. |

The address of a repository is `<spec.managed.url>/<project>.git`. The copy
holds the declared branch, and the two marks as local refs
([state](../lifecycle/state.md)). `foundation` is published only when a
`GitRepository` named `foundation` is declared. It is not a layer, and no
engine applies it.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: GitRepository
metadata:
  name: infra-basic
spec:
  description: Storage, node networks, load balancer, virtualization, certificates.
  serverRef: gitlab
  project: platform/infra-basic
  branch: main
  syncBack:
    interval: 10m
```

**Layers.** Each GitOps repository is one layer. A layer says who may change
what. It does not set an order: only the plan orders steps.

| Layer | Holds, in the example |
| --- | --- |
| `cluster-base` | The clusters' own versions (`openshift-release`). |
| `infra-basic` | Storage, node networks, load balancer, virtualization, certificates. |
| `management` | The Git server and cluster management on the hubs. |
| `platform` | Platform services, such as a service mesh and a secrets vault, and the applications of the workload clusters. |
| `governance` | Quotas, policies, controls, roles and access, including the policies that the active hub places. |

**Repository layout.** There is one folder per add-on and one step folder per
`k8s` step. There is no version folder. An `ansible` or `placeSecrets` step
has no folder. This excerpt shows two repositories of the example, with one
cluster of each binding:

```
infra-basic/
  fdf-external-ceph/                     add-on folder (binding data-foundation)
    metadata.yaml                        AddonContent
    common/operator/                     the step's templates from the package
    common/ceph-connection/
    clusters/ocp-east/operator/          the first values of ocp-east
    clusters/ocp-east/ceph-connection/
  argocd/clusters/ocp-east/
    fdf-external-ceph-operator.yaml      Application file of one step folder
    fdf-external-ceph-ceph-connection.yaml
governance/
  quotas/                                binding governance-quotas: path, perCluster
    metadata.yaml
    common/content/
    clusters/ocp-east/content/
  policies/                              binding fleet-policies: path, applied as it is
    .gitkeep
  argocd/clusters/ocp-east/git-content-governance-quotas-content.yaml
  argocd/clusters/hub-east/git-content-fleet-policies-content.yaml
```

`clusters/<cluster>/<step>/` builds on `common/<step>/`.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Commit, fetch, push, compare two histories | The `git` client on the controller, over HTTPS, verified with the server's trust bundle. |
| The Git server | GitLab, installed by the `gitlab` add-on. |
| Create the project of a repository | GitLab: a push to a project path that does not exist yet. |
| Push and fetch credentials | The write token and the read token that the `gitlab` add-on registers. |
| Sync back on a schedule | The systemd timer unit of the context, which runs `bootwright git repo sync --context <name> --yes`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A project on the Git server | The history test of a publish: the project's branch is empty, or equal to or an ancestor of the copy's branch. Commit ids prove it, never the project's name. Bootwright never removes a project. | The project does not exist. The publish step pushes, and the server creates it. |

## Rules

### Ownership of Git content

- **GIT-1** Bootwright MUST NOT rewrite the history of a published
  repository, and MUST NOT write over a change that a person made in Git. The
  one exception is `git repo publish --force`, which the operator accepts
  with the acceptance id.
- **GIT-2** Bootwright MUST add a file to a GitOps repository only when the
  file is missing, and MUST NOT change or delete a file that exists. The
  deletions are the Application files of an add-on run that `destroy`
  removes ([destroy](../lifecycle/destroy.md)), and those under the old
  active hub when the operator declares another active hub of a Fleet
  ([fleet](fleet.md)).
  Rests on DEC-73.
  Rests on DEC-96.
- **GIT-3** Bootwright MUST push only the declared branch of a repository.

The marks and the context id stay on the controller
([state](../lifecycle/state.md)), and no secret value reaches Git
(`SECRETS-1`).

### The server

- **GIT-4** If the binding that `spec.managed.addonBindingRef` names does not
  select exactly one `OpenShiftCluster`, or its add-on does not deliver
  `gitServer`, `validate` MUST refuse (`git.invalid`).

### The copy

- **GIT-5** When a GitOps repository is first declared at a pinned commit of
  `foundation`, Bootwright MUST create its copy with one commit that holds no
  file, on the declared branch, unless `context init --from-git` or
  `git repo import` made the copy.
- **GIT-6** Bootwright MUST read the content of a repository only from its
  copy, never from the server.
- **GIT-7** While a repository is not published, or its Git server is lost,
  Bootwright MUST commit only to the copy; so does `context update --local`
  at any time ([state](../lifecycle/state.md)).
- **GIT-8** While a repository is published and its server is not lost,
  Bootwright MUST make each commit of an operation, and each
  `context update` without `--local`, only by a push to the server, and the
  copy MUST take the commit only after the server accepted it.
- **GIT-9** If the server refuses a push of a commit that an operation makes
  because its branch moved, Bootwright MUST make the commit again on the new
  head with only the files that are still missing there, and MUST NOT force
  the push.
- **GIT-10** If the server refuses a push of a commit that an operation makes
  for another reason, Bootwright MUST record the step as `failed`
  (`apply.step-failed`) and leave the copy as it was.
- **GIT-11** Bootwright MUST name the operation and the step in the message
  of every commit that an operation makes.

`context update` handles a refused push as [state](../lifecycle/state.md)
says. Bootwright writes to the branch directly, with no merge request. A
server counts as lost only on positive proof; one that does not answer is
not lost, and the steps that need it wait ([apply](../lifecycle/apply.md)).
The next publish pushes the commits made while the server was lost.

### Publish

- **GIT-12** Bootwright MUST plan one publish step for each declared
  repository, and that step MUST need the add-on run that its `GitServer`
  names.
- **GIT-13** If the `url` output of that add-on run is not `spec.managed.url`, the publish step MUST fail (`apply.step-failed`).
- **GIT-14** When a publish step finds the project missing or its branch
  empty, Bootwright MUST push the copy's branch.
- **GIT-15** When the server's branch equals the copy's branch, or is an
  ancestor of it, Bootwright MUST use the repository and push the later
  commits of the copy as a fast-forward.
- **GIT-16** If, after the sync back at its start, `apply` or `destroy` finds
  a server branch that neither equals the copy's branch nor is an ancestor of
  it, the command MUST refuse (`git.diverged`).

A project that existed before the first publish is used only when the copy
continues its history. Otherwise the operator chooses: `git repo import`
takes the server's history, and `git repo publish --force` puts the copy
over it.

A step that the engine applies waits for the publish of its repository. A
step of the bootstrap set reads its folder from the copy and does not wait,
unless its folder is missing in a published repository whose server does not
answer: writing the folder needs the server (GIT-8, [engine](engine.md)).

### Sync back

- **GIT-17** The context's timer MUST sync back each published repository at
  its `spec.syncBack.interval`.
- **GIT-18** When a repository is published, or its interval changes,
  Bootwright MUST enable the context's timer instance from the template units
  of [controller](../base/controller.md) with that interval.
- **GIT-19** When the context has no published repository, Bootwright MUST
  stop the context's timer instance.
- **GIT-20** A sync back MUST move the copy's branch only by a fast-forward.
- **GIT-21** If the server's branch does not continue the copy's branch, or
  the copy has no commit, a sync back MUST leave the copy unchanged.
- **GIT-22** A sync back MUST only fetch: it applies nothing, pushes nothing
  and holds no object.
- **GIT-23** If a server does not answer, Bootwright MUST give the note
  `git.server-unreachable` and use the copy as it is.
- **GIT-24** A command that only reads MUST NOT sync back.
- **GIT-25** A command that reads a copy MUST show the time of its last sync
  back.

`apply` and `destroy` sync back every published repository first
([apply](../lifecycle/apply.md)). A sync back never moves a commit that an
operation pinned, so it never disturbs an operation and never waits for one.
It runs the compatibility check on each commit after the compatible mark, the
commits that operations pushed included ([compatibility](compatibility.md)).

### Import

- **GIT-26** When the operator runs `git repo import`, Bootwright MUST make
  the copy's branch equal to the server's branch.
- **GIT-27** If an import makes commits of the copy unreachable, Bootwright
  MUST show a `data-loss` effect that names each of those commits.
- **GIT-28** If the repository is not published, or its server does not
  answer, `git repo import` MUST refuse (`git.server-required`).

Import is the way back for a copy that diverged, and for a copy that a lost
controller left without commits. Until the operator imports, `apply` and
`destroy` refuse such a repository with `git.diverged` (GIT-16).

### What Bootwright writes

- **GIT-29** When a `k8s` step that has no record is due, Bootwright MUST
  write, in one commit, the missing ones of: `<add-on>/metadata.yaml`,
  `<add-on>/common/<step>/`, `<add-on>/clusters/<cluster>/<step>/` and the
  step's Application file.
- **GIT-30** When a folder of a due step already exists, Bootwright MUST use
  it as it is.
- **GIT-31** Bootwright MUST NOT write a folder or a file of a step that has
  a record again.
- **GIT-32** Bootwright MUST read a folder that it wrote during an operation
  at the commit that wrote it.

The files of GIT-29 hold only what the plan computes from the pinned commits
and the catalog: the package's templates, the binding's inputs that feed Git,
with the public parts of a Secret input ([packages](packages.md)), and the
target facts. They are first values. A later difference between Git and the
binding is a note, and Git wins ([bindings](bindings.md)).

A folder that a person deleted stays deleted, and `diff` shows it. In a
rebuild it fails the compatibility check. The repair is in Git: restore the
folder, or take the target out of the binding.

### Names in Git

- **GIT-33** Bootwright MUST name an Application file
  `argocd/clusters/<cluster>/<add-on>-<step>.yaml`, and for a `repeatable`
  add-on the add-on folder `<add-on>-<binding>/` and the file
  `<add-on>-<binding>-<step>.yaml`.
- **GIT-34** Bootwright MUST give an Application the name of its file,
  without `.yaml`.
- **GIT-35** If two steps would get the same name on one cluster, or two
  repositories the same project on one server, `validate` MUST refuse
  (`git.invalid`).

For a binding that targets a Fleet, the step folder and the folder of its
Application file are those of [fleet](fleet.md).

### A step with `source: repository`

A step with `source: repository` ([packages](packages.md)) applies people's
content in the binding's `spec.gitOps.path`, not an add-on folder. GIT-36
and GIT-37 take the place of the folders of GIT-29; the Application file
follows GIT-33. Without `perCluster`, every selected cluster applies `<path>/`
as it is: plain YAML, kustomize, Helm, or Applications that point elsewhere.

- **GIT-36** Where a binding declares a path without `perCluster`, Bootwright
  MUST create the folder, with one empty file `.gitkeep`, only when it is
  missing.
- **GIT-37** Where a binding declares `perCluster: true`, Bootwright MUST
  write, each only when it is missing: `<path>/metadata.yaml`,
  `<path>/common/<step>/` with a kustomize Component of no resources, and
  `<path>/clusters/<cluster>/<step>/` with a Kustomization that builds on it.
- **GIT-38** If a path leaves the repository, lies under `argocd/`, or equals
  or contains another binding's path or add-on folder in the same
  repository, `validate` MUST refuse (`git.invalid`).

### A new package version

- **GIT-39** When a binding names a new package version, Bootwright MUST NOT
  write its templates into a folder that exists, and MUST NOT change the
  folder's `metadata.yaml`.
  Rests on DEC-76.
- **GIT-40** While `metadata.yaml` names another version than the binding,
  Bootwright MUST block the add-on runs of that add-on in that repository,
  with no change on their clusters.
  Rests on DEC-76.
- **GIT-41** Bootwright MUST NOT write a SHA-256 or any other digest of a
  package into Git.
  Rests on DEC-91.

A person brings a new version: in one commit, the templates of
`catalog addon export` merged into `common/<step>/`, values for new inputs
under `clusters/`, and `spec.addon.version` in `metadata.yaml`. The binding in
`foundation` names the same version. The block of GIT-40 is reported as
`compatibility.not-compatible`. A step that is new in the new version has no
record, so Bootwright writes its folders (GIT-29).

### A rebuilt server

A Git server that `apply` builds again is empty, so each publish step pushes
the copy (GIT-14) with the same commit ids. The server loses its users and
their tokens, merge requests, branches that were not merged, and commits made
after the last sync back. The declared tokens are registered again
([secrets](../trust/secrets.md)).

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

- **GIT-42** `git repo list`, `git repo log` and `git repo clone` MUST read
  only the copy and the result of the last sync back.
- **GIT-43** `git repo log` MUST list the commits of the copy's branch,
  newest first, and only those that change `--path` when it is given, at
  most `--limit` of them (default 50).
- **GIT-44** `git repo sync` and `git repo publish` without `--name` MUST act
  on every declared repository.
- **GIT-45** If the folder of `git repo clone --output-dir` exists and is not
  empty, Bootwright MUST refuse before it writes (`cli.usage`).
- **GIT-46** When the repository is published, `git repo clone` MUST set the
  server's address as the remote of the clone.
- **GIT-47** When the operator runs `git repo publish --force`, Bootwright
  MUST make the server's branch equal to the copy's branch, as a `data-loss`
  effect that names each server commit that is lost.
- **GIT-48** If the operator runs `git repo publish` without `--force` on a
  diverged repository, Bootwright MUST refuse (`git.diverged`).
- **GIT-49** If the server does not answer, `git repo publish` MUST refuse
  (`git.server-required`).
- **GIT-50** If the repository is still declared, `git repo delete` MUST
  refuse (`destroy.in-use`).
- **GIT-51** `git repo delete` MUST NOT change anything on the Git server.

`git repo publish`, `git repo import` and `git repo delete` are refused while
an operation runs in the context ([safety](../lifecycle/safety.md)).
`git repo delete` of a copy with commits that the server lacks is a
`data-loss` effect. While the server is lost, a person repairs a GitOps
repository with `context update --repository <name> --from-dir <dir> --local`
([state](../lifecycle/state.md)).

## Scenarios

### GIT-S1 The first publish of the example

Proves: GIT-5, GIT-7, GIT-8, GIT-12, GIT-14, GIT-29.

- Given a new context with the six repositories declared on `gitlab`
- When the operator runs `bootwright apply`
- Then each GitOps repository gets a copy with one empty commit
- And Bootwright writes the folders of the bootstrap set into the copy of
  `infra-basic`, for example `fdf-external-ceph/` for `ocp-east`
- And after the `git-server` add-on run on `hub-east` is done, each publish
  step pushes its copy to an empty project
- And the steps that wait for Git, such as `load-balancer`, then write their
  folders through the server

### GIT-S2 A person changes a value in Git

Proves: GIT-1, GIT-17, GIT-20, GIT-31.

- Given the hand-off of `infra-basic` on `ocp-east` is done
- And a person merges a new address range into
  `metallb/clusters/ocp-east/pool/`
- When the timer of the context syncs back
- Then the copy's branch moves forward to the person's commit
- And the next `apply` writes nothing into that folder, and the engine
  applies the person's value

### GIT-S3 The server's history diverged

Proves: GIT-16, GIT-21, GIT-26, GIT-27.

- Given a person force-pushed `main` of `platform/governance`
- When the timer syncs back
- Then the copy stays on its last commit and the state is `diverged`
- And the next `apply` refuses with `git.diverged` and pushes nothing
- When the operator runs `bootwright git repo import --name governance`
- Then the plan shows a `data-loss` effect that names the commits of the
  copy that become unreachable, and asks for the acceptance id

### GIT-S4 A new version of a package

Proves: GIT-39, GIT-40, GIT-29.

- Given `fdf-external-ceph` 0.1.0 on all four clusters from `infra-basic`
- When the operator sets the `data-foundation` binding to 0.2.0 in
  `foundation` and runs `bootwright apply`
- Then the four add-on runs are blocked, because `metadata.yaml` still names
  0.1.0, and nothing changes on the clusters
- When a person merges the 0.2.0 templates from `catalog addon export` and
  sets `metadata.yaml` to 0.2.0 in one commit
- Then the next `apply` unblocks the add-on runs and writes only the folders
  of steps that are new in 0.2.0

### GIT-S5 The Git server does not answer

Proves: GIT-23, GIT-25.

- Given `git.example.test` does not answer
- When the timer syncs back
- Then each published repository shows `unreachable`, and no copy changes
- And `bootwright apply` gives the note `git.server-unreachable` and uses the
  copies, and only the steps that need the server wait
- And `git repo list` shows the time of the last sync back that succeeded

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `git.diverged` | refused | GIT-16, GIT-48, and `context update` of a published `foundation` ([state](../lifecycle/state.md)) | Choose: `bootwright git repo import --name <n>` keeps the server's history; `bootwright git repo publish --name <n> --force` keeps the copy. |
| `git.server-unreachable` | note | GIT-23 | Nothing now. Steps that need the server wait; run the same command when it answers. |
| `git.server-required` | refused | GIT-28, GIT-49, and `context update` or `context init --from-git` ([state](../lifecycle/state.md)): the command must reach the Git server, and the repository is not published, or the server does not answer or refuses the push. | Read the server's message. Run the same command when the server answers. To publish first, run `bootwright apply`. For `context update` while the server is lost, run it with `--local`. |
| `git.invalid` | refused | GIT-4, GIT-35, GIT-38: a `GitServer`, a `GitRepository` or a binding path breaks a rule of this file: the server binding, a repository name, or a path inside `argocd/` or overlapping another. | Correct the field that the message names, then run `bootwright validate`. |

GIT-10 and GIT-13 raise `apply.step-failed` ([apply](../lifecycle/apply.md)), GIT-50
raises `destroy.in-use` ([destroy](../lifecycle/destroy.md)), and GIT-45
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

```yaml
apiVersion: bootwright.io/v1alpha1
kind: GitServer
metadata:
  name: gitlab
spec:
  managed:
    addonBindingRef: git-server
    url: https://git.example.test
```

### GitRepository

One repository on a Git server. The example names each GitOps repository
after its layer.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.description` | string | no | | live | Text for people. `git repo list` and `get` show it. |
| `spec.serverRef` | string | yes | | initial | The `GitServer` that holds the repository. |
| `spec.project` | string | yes | | initial | The project path on the server, for example `platform/infra-basic`. Unique on one server (GIT-35). |
| `spec.branch` | string | no | `main` | initial | The branch that Bootwright writes and fetches, and that the engines follow. |
| `spec.syncBack.interval` | duration | no | `10m` | live | How often the context's timer syncs back the published repository (GIT-17). |

### AddonContent

The file `metadata.yaml` of an add-on folder, or of a path with `perCluster`.
Bootwright writes it once and never applies it to a cluster. After that, Git
owns it: Bootwright reads it at every plan, so every field is `live`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `metadata.name` | string | yes | | live | The name of the folder: the add-on, or `<add-on>-<binding>` for a `repeatable` add-on. |
| `spec.addon.name` | string | yes | | live | The add-on. |
| `spec.addon.version` | string | yes | | live | The package version that the folder's content follows. A person changes it (GIT-40). |
| `spec.steps[]` | list | yes | | live | The `k8s` steps that have a step folder. |
| `spec.steps[].name` | string | yes | | live | The name of the step and of its folder. |
| `spec.steps[].renderer` | string | yes | | live | How the step folder builds: `kustomize` or `helm`. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonContent
metadata:
  name: fdf-external-ceph
spec:
  addon:
    name: fdf-external-ceph
    version: 0.1.0
  steps:
    - name: operator
      renderer: kustomize
    - name: ceph-connection
      renderer: helm
```
