# Bindings

An `AddonBinding` puts one add-on, in one version, on a set of objects, with
inputs. This file says how a binding selects its targets and how each target
gets its own add-on run. It covers inputs, outputs of other bindings, overrides,
order between bindings, changes to a binding, and add-on runs on machines.

- **Area:** `bindings` (rules `BINDINGS-n`, codes `bindings.*`)
- **Owns:** the `AddonBinding` kind; targets and add-on runs; the identity of an
  add-on run; inputs, `inputs.from`, `overrides`, `afterRefs` and `afterAllRefs`; the change
  classes of binding values; machine targets
- **Related:** [packages](packages.md), [git](git.md), [engine](engine.md),
  [versions](versions.md), [fleet](fleet.md), [objects](../api/objects.md),
  [plan](../lifecycle/plan.md), [destroy](../lifecycle/destroy.md)

## Scope

- The `Addon` descriptor, its inputs and value types, `requires`, `delivers`,
  `repeatable`, and when an add-on run starts: [packages](packages.md).
- Folders and names in Git, the layouts of `gitOps.path`, a new package
  version in Git: [git](git.md).
- The bootstrap set, Application files, `GitOpsBinding` coverage:
  [engine](engine.md).
- Hops: [versions](versions.md). How a fleet target reaches its active hub:
  [fleet](fleet.md).
- Selectors, target sets, references and change classes:
  [objects](../api/objects.md).
- The step model, where order comes from, cycles: [plan](../lifecycle/plan.md).
  The order of checks in `validate`: [input](../lifecycle/input.md).
- The Secret types that an input accepts: [secrets](../trust/secrets.md).
- Removing an add-on run: [destroy](../lifecycle/destroy.md).

## Model

| Concept | Meaning |
| --- | --- |
| binding | One `AddonBinding` object in `foundation`. |
| target | An object that the binding selects, by `names` or by `selector`. |
| add-on run | The add-on on one target, from one binding. Each target gets its own. |
| selected add-on run | An add-on run whose target a binding selects, with the identity of BINDINGS-4. |
| inputs | `values`, `objects` and `secrets`, the three groups that the add-on declares, plus `from`: an output of another binding's add-on run on the same target. |
| override | Inputs for some of the targets. Later entries win. |
| `afterRefs` | Other bindings whose add-on runs on this target go first. |
| `afterAllRefs` | Other bindings whose entire target sets must finish first. |

The [data-foundation binding](../../examples/cloud-platform/input-files/addon-bindings/data-foundation.yaml)
selects the four OpenShift clusters. Each cluster gets its own add-on
run and block pool through a per-cluster override.

A change of labels or binding membership changes the next plan. It never
grants permission to remove anything. The plan lists every added and
departing target by kind, name and binding, including override changes.

## Rules

### Targets and add-on runs

- **BINDINGS-1** Bootwright MUST plan one add-on run for each object that a
  binding selects.
- **BINDINGS-2** Bootwright MUST resolve the targets of a binding from the
  names and labels in the pinned `foundation` commit.
- **BINDINGS-3** If `spec.targets.kind` differs from the target kind of the
  add-on, Bootwright MUST refuse the input before any change
  (`bindings.invalid`).
- **BINDINGS-4** Bootwright MUST identify an add-on run by the add-on name and
  the target, and for a `repeatable` add-on also by the binding name.
- **BINDINGS-5** If two bindings of an add-on that is not `repeatable` select
  the same object, Bootwright MUST refuse the input before any change
  (`bindings.invalid`).
- **BINDINGS-6** On deselection, `apply` MUST leave live effects alone and
  report `apply.undeclared-owned` with the [retirement choices](../lifecycle/destroy.md).
  Until the operator decides, Bootwright MUST block a rebuild that would
  silently omit or recreate the add-on run. A recorded `retain` keeps the last
  binding and its prerequisites for rebuild with the selected Git content.
  A recorded `detach` or `remove` excludes the add-on run. A later selector match
  cannot undo a disposition ([Git ownership](git.md)).

- **BINDINGS-7** Where `spec.targets.kind` is `Fleet`, Bootwright MUST plan one
  add-on run per selected fleet, and none per member cluster.
  Rests on DEC-82.

So a new object that matches a selector gets its add-on run at the next
`apply`, with no change to the binding. A selector that matches nothing is the
note `objects.empty-selection`. Renaming the binding of an add-on that is not
`repeatable` keeps its add-on runs. Renaming a `repeatable` binding changes its identity. Resolve the old
run and review the new identity before any potentially duplicate effect.

### Inputs

- **BINDINGS-8** Bootwright MUST refuse a binding before any change when it
  leaves out a required input, names an input that the add-on does not
  declare, puts an input in another group than the add-on declares, or gives
  one input twice (`bindings.invalid`).
- **BINDINGS-9** Bootwright MUST refuse a binding before any change when a
  value has another type than the add-on declares, or an object input names an
  object of another kind (`bindings.invalid`).
- **BINDINGS-10** Bootwright MUST start an add-on run only after its target
  and each object that it names in `inputs.objects` are ready.

A Secret input that names a Secret of another type is refused by
[secrets](../trust/secrets.md). An input given in `values` and also in `from`
counts as given twice. An optional input that a binding leaves out takes the
add-on's default. The type `addressRanges`, and which parts of a Secret may
reach Git, are rules of [packages](packages.md).

### Outputs of another binding

The [`git-server` binding](../../examples/cloud-platform/input-files/addon-bindings/git-server.yaml)
reads the block storage class that the `data-foundation` add-on run delivers
on `hub-east` through `inputs.from.storageClass`. Its `bindingRef` is
`data-foundation` and its `output` is `blockStorageClass`.

- **BINDINGS-11** Bootwright MUST fill an input named under `inputs.from` with
  the output of the add-on run of the `bindingRef` binding on the same target.
- **BINDINGS-12** If the `bindingRef` binding has no add-on run on that
  target, its add-on does not deliver that output, a Secret output names a
  value input, or a value output names a Secret input, Bootwright MUST refuse
  the input before any change (`bindings.invalid`).
- **BINDINGS-13** Bootwright MUST start an add-on run that reads an output
  only after the add-on run that delivers the output is done.

An output fills an input of the reading add-on: a value output a value input,
a Secret output a Secret input of the same type ([packages](packages.md)).

### Required capabilities

- **BINDINGS-14** If an add-on requires a capability on a target, or with
  `onInput` on the object bound to that input, and no add-on run there
  delivers it, Bootwright MUST refuse the input before any change
  (`bindings.not-delivered`).

A required capability that nothing delivers is always an input error. It never
makes an add-on run wait. When an add-on run starts is in
[packages](packages.md).

### Overrides

- **BINDINGS-15** Bootwright MUST refuse, before any change, an override whose
  `targets.names` lists an object that the binding does not select
  (`bindings.invalid`).
- **BINDINGS-16** Bootwright MUST apply the `targets.selector` of an override
  only to the objects that the binding selects.
- **BINDINGS-17** When several entries give the same input for one target,
  Bootwright MUST use the last one: `spec.inputs` first, then the overrides
  in their order.
- **BINDINGS-18** Bootwright MUST take an input from an override as a whole
  value and MUST NOT merge it with an earlier value of the same input.

An override has no `kind`: it selects among the binding's own targets.

### Order between bindings

- **BINDINGS-19** Bootwright MUST start an add-on run of a binding with
  `afterRefs` only after the add-on run of each named binding on the same
  target is done.
- **BINDINGS-20** For `afterAllRefs` Bootwright MUST wait for every selected
  run of each named binding, even where an add-on run exists on the same target.
  Bootwright MUST refuse an empty prerequisite set, a missing same-target run,
  or a repeated reference within or between the lists (`bindings.invalid`).
  A missing local run never expands to a wait on unrelated targets.

Use `afterRefs` to order hops ([versions](versions.md)). A capability the
consumer actually needs belongs in `requires`, with `onInput` for a bound
object. Both lists order Bootwright operations only. Once Git owns a step,
stage dependent changes in separate promotions or let the native controller
order them. A cycle gives `plan.cycle` and an unknown name gives
`input.unknown-reference`.

### Git

- **BINDINGS-21** Bootwright MUST refuse a binding before any change when its
  add-on has a step that the engine applies and `gitOps.repositoryRef` is
  missing (`bindings.invalid`).
- **BINDINGS-22** Bootwright MUST refuse a binding before any change when it
  has a `gitOps` block and nothing of its add-on goes to Git, or when
  `gitOps.repositoryRef` names `foundation` (`bindings.invalid`).
- **BINDINGS-23** Bootwright MUST refuse, before any change, `gitOps.path` for
  an add-on that has no step with `source: repository`
  ([packages](packages.md)), a binding of an add-on with such a step that has
  no `gitOps.path`, and `gitOps.perCluster` without `gitOps.path`
  (`bindings.invalid`).

The engine's own add-on (`applyBy: bootwright`) sends nothing to Git, so its
binding has no `gitOps` block. Folders and valid paths are in [git](git.md).
The `GitOpsBinding` that each target needs is in [engine](engine.md).

### Changes to a binding

Each input goes either to Git or to Bootwright, never to both. The add-on says
which, and `catalog addon info` shows it. Its change class follows from that.

- **BINDINGS-24** When an input that a `k8s` step reads changes after
  Bootwright wrote that step's folder for a target, Bootwright MUST NOT write
  the new value to Git.
- **BINDINGS-25** When such an input changes, Bootwright MUST report the note
  `apply.initial-field-changed`, with the target and the Git file that holds
  the value.
- **BINDINGS-26** When an input that a playbook step or a `placeSecrets` step
  reads changes, Bootwright MUST observe that step on each affected target and
  plan its change under the [retry rules](packages.md).

A value that goes to Git is a first value: Git owns it after the first write.
A new target gets the binding's current first values. A changed package
version requires a [reviewed migration](git.md) for
existing folders. A new Secret version changes the request of each consuming
step ([plan](../lifecycle/plan.md)).

### Machine targets

- **BINDINGS-27** Bootwright MUST start an add-on run on a Machine only after
  the operating system of the Machine is ready.
- **BINDINGS-28** Bootwright MUST start the install of a cluster that uses a
  Machine only after every add-on run on that Machine is done, unless that
  add-on run binds the cluster as an input object.
- **BINDINGS-29** Where the cluster installs the operating system of a
  Machine, Bootwright MUST NOT make the cluster's install wait for the add-on
  runs on that Machine.

An add-on on a Machine has only playbook steps ([packages](packages.md)). It
may also target a `provided` Machine ([machines](../base/machines.md)).

## Scenarios

### BINDINGS-S1 One binding on four clusters

Proves: BINDINGS-1, BINDINGS-2, BINDINGS-17.

- Given the `data-foundation` binding with the selector `role In [workload, hub]`
  and one `rbdPool` override per cluster
- When the operator runs `bootwright apply`
- Then the plan has four add-on runs of `fdf-external-ceph`, one per cluster
- And the add-on run on `ocp-east` reads `rbdPool: fdf-ocp-east-rbd`

### BINDINGS-S2 A new target joins

Proves: BINDINGS-1, BINDINGS-4.

- Given the `cert-manager` binding with `names: [hub-east]`, applied
- When the operator adds `hub-west` to `names` and runs `bootwright apply`
- Then the plan has one new add-on run on `hub-west`
- And the add-on run on `hub-east` is skipped

### BINDINGS-S3 A target leaves the selection

Proves: BINDINGS-6.

- Given the `cert-manager` binding with `names: [hub-east, hub-west]`, applied
- When the operator removes `hub-west` from `names` and runs `bootwright apply`
- Then nothing changes on `hub-west`
- And the plan reports the add-on run on `hub-west` with `apply.undeclared-owned`
  and the `retain`, `detach` and `remove` choices

### BINDINGS-S4 A value that Git owns

Proves: BINDINGS-24, BINDINGS-25.

- Given `data-foundation` applied, with `startingCSV: odf-operator.v4.22.8`
- When the operator sets `startingCSV: odf-operator.v4.22.9` and runs
  `bootwright apply`
- Then Bootwright writes nothing to `infra-basic`
- And it gives one note per cluster that names the Git file that holds the value

### BINDINGS-S5 A value that a playbook reads

Proves: BINDINGS-26.

- Given `data-foundation` applied
- When the operator changes the `rbdPool` override of `ocp-east` and runs
  `bootwright apply`
- Then the plan reevaluates the playbook step `ceph-details` on `ocp-east`
- And the add-on runs on the other three clusters are skipped

### BINDINGS-S6 A required capability that nothing delivers

Proves: BINDINGS-14.

- Given a binding of `gitlab` on `hub-west`, and `cert-manager` bound only to
  `hub-east`
- When the operator runs `bootwright validate`
- Then the command is refused with `bindings.not-delivered`, naming
  `certManager` and `hub-west`
- And nothing changes

### BINDINGS-S7 An output of another binding

Proves: BINDINGS-11, BINDINGS-13.

- Given the `git-server` binding that reads `blockStorageClass` from
  `data-foundation`
- When the operator runs `bootwright apply` on an empty environment
- Then the `gitlab` add-on run on `hub-east` starts after the
  `fdf-external-ceph` add-on run on `hub-east` is done
- And its `storageClass` input is `ocs-external-storagecluster-ceph-rbd`

### BINDINGS-S8 Add-ons on machines before their cluster

Proves: BINDINGS-27, BINDINGS-28.

- Given the `ceph-tuning` binding on the Machines with `role: ceph`
- When the operator runs `bootwright apply` on an empty environment
- Then the `tuned-profile` add-on run on each of the six data machines starts
  after its RHEL install, and the one on the `provided` arbiter as soon as
  Bootwright reaches it
- And the bootstrap of `ceph-stretch` starts after all seven add-on runs are
  done

### BINDINGS-S9 A local prerequisite disappears

Proves: BINDINGS-19, BINDINGS-20.

- Given a portal binding ordered after the storage binding by `afterRefs`
- When storage selects only hubs and the portal selects workload clusters
- Then `validate` refuses with `bindings.invalid` naming each uncovered cluster
- And only an explicit `afterAllRefs` would wait for all hubs

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `bindings.not-delivered` | refused | BINDINGS-14; a KubeVirt provider's `requires[]` on its host cluster ([providers](../base/providers.md)); a cluster that a `GitOpsBinding` reaches without an engine ([engine](engine.md)); a fleet hub without `fleetHub` or `gitOpsEngine` ([fleet](fleet.md)) | Bind an add-on that delivers the capability to that object (for a provider: to its host cluster), or take the object out of the binding or the destination. |
| `bindings.invalid` | refused | BINDINGS-3, BINDINGS-5, BINDINGS-8, BINDINGS-9, BINDINGS-12, BINDINGS-15, BINDINGS-20, BINDINGS-21, BINDINGS-22, BINDINGS-23. An `AddonBinding` does not fit its `Addon` or the other bindings: target kind, an object in two bindings, inputs and address ranges ([packages](packages.md)), overrides, or the `gitOps` block. | Correct the binding as the message says (`bootwright catalog addon info` lists the target kind and the inputs), then run `bootwright validate`. |

## Fields

### AddonBinding

One add-on, in one version, on a set of objects, with inputs. The envelope is
in [objects](../api/objects.md). An input has the class `initial` when it goes
to Git and `live` when it reaches Bootwright (see
[Changes to a binding](#changes-to-a-binding)).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.addon.name` | string | yes | | immutable | The add-on, by the name of a package in the catalog. |
| `spec.addon.version` | string | yes | | live | The exact version. The catalog must hold it (`packages.not-in-catalog`). |
| `spec.targets.kind` | string | yes | | immutable | The kind of the targets: `OpenShiftCluster`, `CephCluster`, `Machine` or `Fleet` (BINDINGS-7). It equals the add-on's target kind. |
| `spec.targets.names` | list of strings | one of `names`, `selector` | | live | The targets, by the names of objects of `spec.targets.kind`. |
| `spec.targets.selector` | selector | one of `names`, `selector` | | live | The targets by label. |
| `spec.gitOps` | object | when a step of the add-on goes to Git | | immutable | Where the content of the add-on goes in Git. |
| `spec.gitOps.repositoryRef` | string | yes | | immutable | The name of the `GitRepository` of the add-on's folders. Never `foundation`. |
| `spec.gitOps.path` | string | when the add-on has a step with `source: repository` | | immutable | A folder in the repository, only for an add-on that has a step with `source: repository` ([packages](packages.md)), such as `git-content`. Form: [git](git.md). |
| `spec.gitOps.perCluster` | boolean | no | `false` | immutable | With `path`: use the per-cluster layout under the path. |
| `spec.inputs.values` | map of input name to value | per add-on | | initial or live | Plain values, checked against the type that the add-on declares. |
| `spec.inputs.objects` | map of input name to object name | per add-on | | initial or live | Objects of the kind that the add-on declares for each input. |
| `spec.inputs.secrets` | map of input name to `Secret` name | per add-on | | initial or live | Secrets. Each one has the Secret type that the add-on declares for the input. |
| `spec.inputs.from` | map of input name to source | no | | initial or live | An input filled with an output of another binding's add-on run on the same target. |
| `spec.inputs.from.<input>.bindingRef` | string | yes | | initial or live | The name of the `AddonBinding` whose add-on run delivers the output. |
| `spec.inputs.from.<input>.output` | string | yes | | initial or live | An output that the other add-on delivers. |
| `spec.overrides[]` | list | no | | initial or live | Inputs for some targets. Later entries win. |
| `spec.overrides[].targets.names` | list of strings | one of `names`, `selector` | | live | Targets of the binding, by name. |
| `spec.overrides[].targets.selector` | selector | one of `names`, `selector` | | live | Applied only to the binding's own targets. |
| `spec.overrides[].inputs` | the form of `spec.inputs` | yes | | initial or live | Inputs that replace the binding's inputs of the same name for these targets. |
| `spec.afterRefs[]` | list of strings | no | | live | Names of `AddonBinding` objects whose add-on runs on the same target go first. |
| `spec.afterAllRefs[]` | list of strings | no | | live | Names of `AddonBinding` objects whose runs on **all** their targets go first. |
