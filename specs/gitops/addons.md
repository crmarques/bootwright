# Add-ons

- **Area:** `addons` (rules `ADDONS-n`, codes `addons.*`)
- **Owns:** The folder and the descriptor of an add-on, what its steps get, how they are
  applied, checked, repeated and removed
- **Related:** [bindings](bindings.md), [repositories](git.md),
  [calls](../core/calls.md), [build](../lifecycle/build.md),
  [safety](../lifecycle/safety.md)

## Model

An **add-on** is content for a cluster, or work on a machine. A [binding](bindings.md)
puts it on its targets. One add-on on one target is a **run**, and a run is one
[unit](../lifecycle/build.md#what-gets-built).

Shipped add-ons are in the build. The operator can add own ones in `addons/` of the
input repository. Both have the same form:

```
addons/<name>/
  addon.yaml            what it is, its inputs, its steps
  README.md
  k8s/<step>/           a Kustomize component or a Helm chart
  programs/<file>.py
  tests/                tests of the programs; render.yaml: values, and what a chart gives
```

The steps of `flow` run one after the other. Each one is of one type:

| Type | Does | Goes to Git at the hand-over |
| --- | --- | --- |
| `k8s` | Renders the folder `k8s/<step>/` and applies the result | Yes, unless `keepOutOfGit` |
| `program` | Calls a Python program on the controller | No |
| `secrets` | Writes Kubernetes Secrets from Secrets of the input or outputs of a program | Never |

Each step can have `ready`: checks on the live cluster that must hold before the next
step starts. A `k8s` step with `source: repository` has no folder. Its content is the
operator's own, and only the engine applies it ([repositories](git.md)).

### From the add-on to the cluster

Bootwright first writes the source of a step in the form that Git gets later:

```
<add-on>/common/<step>/               the folder k8s/<step>/, unchanged
<add-on>/clusters/<cluster>/<step>/   the values of this cluster
```

| `k8s/<step>/` holds | Bootwright writes for each cluster |
| --- | --- |
| `kustomization.yaml` with `kind: Component` | `kustomization.yaml`, and `inputs.yaml` when the step takes a value or a fact |
| `Chart.yaml` | `Chart.yaml` and `values.yaml` |

```yaml
# kustomization.yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - inputs.yaml

components:
  - ../../../common/operator
---
# inputs.yaml: one key for each value and fact. The component reads
# `data.<name>` with `replacements`. It never reaches the cluster.
apiVersion: v1
kind: ConfigMap
metadata:
  name: inputs

  annotations:
    config.kubernetes.io/local-config: "true"

data:
  channel: stable
---
# Chart.yaml
apiVersion: v2
name: instance
version: 0.0.0

dependencies:
  - name: example-instance
    version: 0.2.0
    repository: file://../../../common/instance
---
# values.yaml: the values under the name of the chart, the facts under `target`.
example-instance:
  host: git.example.test

  target:
    appsDomain: apps.hub.example.test
```

The certificates of an input in `caBundles` are in `data` as `<input>.ca.crt`, and in
`values.yaml` as the map `<input>` with the key `ca.crt`.

### What a step places

A step whose content brings the [root of a group](groups.md#a-root-that-something-else-places)
names in `placesRootOf` the object input with this group. Its chart then gets what this
root reads, under the name of the input:

```yaml
example-instance:
  group:
    name: production
    repository: https://git.example.test/platform/engines.git
    branch: main
    path: clusters/production
```

### What a program gets

A program has the function `program(call)`, and can have `read(call)` and
`remove(call)`. All three get:

| Member of `call` | Holds |
| --- | --- |
| `object` | The binding, with the inputs of this target |
| `inputs`: `values` | Each value input, with its default, or the output that `from` names |
| `inputs`: `objects` | Per object input, `Kind/name` |
| `inputs`: `config` | `config` of the step |
| `inputs`: `target` | `Kind/name` of the target |
| `inputs`: `cluster` | Only on a cluster: `kubeconfig`, the path of a private file |
| `inputs`: `clusters` | The same, by `Kind/name`, for each cluster that is the target, an object of the inputs, or a member of a [group](groups.md) among them |
| `inputs`: `places` | Only of a run that places the root of a group: `name` of the group, `mark`, the owner mark for this root, and `objects`, what the workloads of the group have in Git |
| `objects` | The target, the objects of the inputs, and the members of a group among them, with `spec` and facts |
| `secrets` | Per secret input, by the name of the input, its parts as files |
| `hosts` | The Machine that is the target, or the members of a storage cluster that an input names |

## Rules

### The descriptor

- **ADDONS-21** Bootwright MUST check every add-on that a binding names, and refuse the
  input when one of these does not hold (`addons.invalid`):

  | Part | Must hold |
  | --- | --- |
  | Folder | It has the name of the add-on, a `README.md`, and no symbolic link. An own add-on has not the name of a shipped one. |
  | `k8s/<step>/` | Exists for each `k8s` step with `source: package`. Holds a `Chart.yaml`, or a `kustomization.yaml` with `kind: Component`, not both. |
  | Program | The file exists in `programs/` of the add-on, or of the `extension` that the step names. |
  | Names in a step | Each value, fact, input, step and output exists. A step names only earlier steps. No input is called `target`. The input of `nameFrom` is a text that is always there. |
  | Kustomize step | Takes no `object` and no `list`. Each value is required or has a default. |
  | `fromRun` | Is not in the first step. |
  | Target | A target that is no `KubernetesCluster` has only `program` steps. |
  | `requires` of an input | Its kind is `KubernetesCluster` or `ClusterGroup`. |
  | `source: repository` | It is the only step. |
  | `keepOutOfGit` | Only in the add-on that delivers `gitOpsEngine`. `caBundles` only together with it. |
  | `placesRootOf` | Names a required object input of the kind `ClusterGroup`, in only one step, and this one has a chart. |

- **ADDONS-22** The `README.md` MUST say what the add-on installs, what must exist
  before, what its removal leaves, and what HANDOVER-14 asks for.

### Rendering

- **ADDONS-23** Bootwright MUST write the files of a cluster exactly as shown
  [above](#from-the-add-on-to-the-cluster): only the values and facts that the step
  names, as text in `inputs.yaml` and with their type in `values.yaml`. An optional
  value without a value is left out.
- **ADDONS-47** A step with `placesRootOf` MUST get what the root of this group reads, as
  shown [above](#what-a-step-places): the name of the group, and the address, the branch
  and the folder of its engine files. What else this root holds is knowledge of the add-on.
- **ADDONS-24** When `gitops-repos/` holds the folder of a step, Bootwright MUST render
  that one and write nothing ([repositories](git.md)).
- **ADDONS-25** Rendering MUST need no network. A remote base, a chart from a
  repository, a plugin or a path outside of `common/<step>` and the folder of the
  cluster is refused (`addons.render`). It works on a copy, so files of the tools never
  enter Git.
- **ADDONS-26** The release name of a chart MUST be the [name of the
  application](git.md#names). The chart gets the live version and the live API list of
  the cluster, and its CRDs are included. So the engine later renders the same. A chart
  must not use the patch version of Kubernetes: some engines give it only `major.minor`.
- **ADDONS-27** Bootwright MUST refuse a rendered result (`addons.render`) that holds a
  `Secret`, a hook of Helm, one object twice, or a namespaced object without a
  namespace. The message names the step and the object.

### Applying

- **ADDONS-28** Before it applies the first object of a step, Bootwright MUST read all
  of them. When one exists without the mark of this run, or the record does not name it
  (SAFETY-83), nothing of the step is applied (`safety.foreign`).
- **ADDONS-29** An object that the cluster or a product makes by itself MUST be named in
  `existing` of the step. Bootwright waits until it exists, sets only the fields of the
  content, gives it no mark and never deletes it. With `fromRun: true` an earlier step
  of the run makes it, for example through an operator. One that is there before the
  first write of the run belongs to others (`safety.foreign`). Before this write, the
  record names each such object as absent. So one that is there later was made by the
  run, also after a cut, and the removal deletes it.
- **ADDONS-48** A `PersistentVolumeClaim` in the content of a step stands for data. So
  Bootwright MUST make only one that is missing, and take one that is there as it is, also
  when others made it. It gets no mark, and no removal deletes it. It goes only together
  with its Namespace (ADDONS-45) or its cluster. `destroy` names each one that stays after
  it (`addons.data-stays`), also when it goes on after a cut. When one that was there has
  another size or class, the comparison of the hand-over shows it (HANDOVER-7).
- **ADDONS-30** Bootwright MUST apply in this order: Namespaces; CRDs, and wait until
  each is `Established`; then the rest in the order of the rendered result.
- **ADDONS-31** Every write MUST be one server-side apply with force. Force is safe,
  because ADDONS-28 proved each object. For content that goes to Git, the field manager
  is the `fieldManager` that the implementation of the `GitOpsEngine` of this cluster
  names, else `bootwright`. So the engine later owns every field, and a field that Git
  no longer has goes away.
- **ADDONS-32** The mark MUST be the label `bootwright.io/owner`, in the write that
  creates the object. When a mark is no valid label, its first characters and a digest
  stand for it. The label is never in Git. So the engine takes it away when it takes the
  object over, and from then on only the UID of the record proves the object.
- **ADDONS-33** An answer that a kind is not known yet, that a webhook does not answer,
  or that the server is busy, and no answer at all, MUST be tried again until the time
  limit. Any other refusal ends the step (`addons.refused`) with the object and the words
  of the server.
- **ADDONS-34** Before the first write of a step, its record MUST name each object of
  it: API version, kind, namespace, name, and whether it is an `existing` one. The UID
  of each follows right after its write.

### Secrets

- **ADDONS-35** A `secrets` step MUST write each value as a Kubernetes Secret of the
  type that [secrets](../trust/secrets.md#types-and-parts) names, with the part names as
  keys. `key` renames the only part, and makes the type `Opaque`. It has the mark and
  the field manager `bootwright`.
- **ADDONS-46** With `nameFrom` instead of `name`, the Secret MUST get the value of this
  input as its name. So two runs of a `repeatable` add-on on one cluster can have one
  each in the same namespace.
- **ADDONS-36** When the namespace is missing, the step MUST create it with the mark.
  One that exists is used as it is.

### Programs

- **ADDONS-37** A program MUST look before each effect whether it is needed, and changes
  only its target and the objects of its inputs. It gives exactly the outputs that the
  step declares, a secret one never as a value.

### Ready

- **ADDONS-38** A step is done only when every check of `ready` holds at the same time
  on the live cluster. When `timeout` passes, it fails (`addons.not-ready`), and the
  message has each open check with what was found last.
- **ADDONS-39** A `condition` MUST have the expected status and not be older than the
  object: when it or `status` has an `observedGeneration`, that equals the `generation`.
  A `field` is compared as text.

### Starting again

- **ADDONS-40** `read` of a run MUST answer `present` only when each step of the last
  try ended well, each recorded object exists with its UID, each `ready` still holds,
  and each program with a `read` says `present`. It is `absent` when no recorded object
  exists and each such program says `absent`. An `existing` object does not count here.
- **ADDONS-41** A run that starts again MUST go through all its steps from the first.
  Before, it deletes each object of the last try that the new content does not have, as
  ADDONS-43 says. What would go with these objects is listed and asked for first, as in
  ADDONS-45.
- **ADDONS-42** A run whose only step has `source: repository` MUST apply nothing. It is
  `done` when the folder exists in `gitops-repos/`.

### Removal

- **ADDONS-43** The removal of one run MUST go through its steps from the last to the
  first, and through the objects of each in reverse order. Each delete names the
  recorded UID, so a new object with an old name stays. The next step waits until all
  are gone. An object of several steps goes with the last of them that is removed. An
  `existing` object stays, except one with `fromRun`. A volume claim stays (ADDONS-48).
- **ADDONS-44** A program with an effect needs `remove(call)`, and one without an effect
  has an empty one. When a program of the add-on has none, `destroy` MUST refuse the run
  before any effect (`destroy.not-removable`). It then goes only together with its
  cluster.
- **ADDONS-45** Before it asks, `destroy` MUST list what goes with the objects of the
  run: each volume claim and each other object of a Namespace, and each object of a CRD
  ([consent](../lifecycle/safety.md#consent)).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `addons.invalid` | ADDONS-21 | Correct the named part of the add-on. |
| `addons.render` | ADDONS-25, ADDONS-27 | Correct the named file, or the input that it uses. |
| `addons.refused` | ADDONS-33 | Read the answer of the server. Correct the input or the add-on, then run `apply` again. |
| `addons.data-stays` | ADDONS-48: a note | Nothing, when the add-on comes back: it goes on with this data. Else save what you need, then delete the named claim with the tools of the cluster. |
| `addons.not-ready` | ADDONS-38, or a removal that ran out of time or that something holds back | Look at the named object in the cluster. Correct the cause, then run the command again. |
