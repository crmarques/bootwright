# Bindings

- **Area:** `bindings` (rules `BINDINGS-n`, codes `bindings.*`)
- **Owns:** `AddonBinding`: which targets get an add-on, with which inputs, after what,
  and whether its content goes to Git
- **Related:** [add-ons](addons.md), [repositories](git.md), [engine](engine.md),
  [objects](../api/objects.md), [build](../lifecycle/build.md)

## Model

A binding says: this add-on, on these objects, with these inputs. Each selected object
gets one **run**, which is a [unit](../lifecycle/build.md#what-gets-built) of its own.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: ingress

spec:
  addon: ingress

  targets:
    kind: KubernetesCluster
    selector:
      matchLabels:
        role: workload

  gitOps:
    repositoryRef: base

  inputs:
    values:
      replicas: 2

    secrets:
      certificate: ingress-tls

    from:
      storageClass:
        bindingRef: storage
        outputRef: blockStorageClass

  overrides:
    - targets:
        names:
          - west
      inputs:
        values:
          replicas: 3

  dependsOn:
    - network-policies
```

| Field | Says |
| --- | --- |
| `targets` | The objects, by name or by label. All have the kind that the add-on is for. One for a `KubernetesCluster` can also go to a [`ClusterGroup`](groups.md). |
| `spec.inputs.values` | Plain values. |
| `spec.inputs.objects` | Names of objects. The add-on declares the kind. |
| `spec.inputs.secrets` | Names of `Secret` objects. The add-on declares the type. |
| `spec.inputs.from` | A value or a Secret that another add-on delivers on the same target. |
| `overrides` | Other inputs for some of the targets. |
| `dependsOn` | Bindings whose add-on must be done on the same target before, when no input and no capability says so. |
| `gitOps` | The repository that gets the content at the [hand-over](../lifecycle/handover.md). |
| `gitOps.path`, `gitOps.perCluster` | Only for content of the operator ([repositories](git.md#content-of-the-operator)). |

### What one run gets

| It gets | From |
| --- | --- |
| Its target | The object with its `spec`, its facts and, for a cluster or a machine, its login |
| Each input by its name | The last override of this target that gives it, else `inputs`, else the `default` of the add-on |
| An input of `from` | The output of the run of that binding on the same target |
| Nothing else | No input of another target, and no Secret that no input names |

What the run delivers to others is the `outputs` of its capabilities. Outputs that are
no secret are its facts, by their names. Other runs, the Git server and the engine read
them there.

## Rules

### Targets

- **BINDINGS-1** Bootwright MUST make one unit for each object that a binding selects.
- **BINDINGS-3** `validate` MUST refuse a binding whose `targets.kind` is not the kind
  of the add-on, or that selects an object of another `extension` than the add-on names
  (`bindings.invalid`). A `ClusterGroup` also counts as a `KubernetesCluster` here, and
  stands for each member.
- **BINDINGS-35** A selector that selects nothing MUST give a note, not an error: the
  objects can come later.
- **BINDINGS-5** `validate` MUST refuse two bindings that put an add-on on the same
  object (`bindings.invalid`), unless the add-on is `repeatable`.
- **BINDINGS-36** The input of a run (BUILD-7) MUST be the name of the add-on, its
  inputs after the overrides, the objects without a unit that these name, also inside a
  value, and `gitOps`. A change of the selector, of another target or of the add-on's
  own files does not lock a run that is `done`.

### Inputs

- **BINDINGS-8** `validate` MUST refuse an input that the add-on does not declare, that
  stands in the wrong group, or that one block of inputs gives twice, and a run that
  lacks a required one (`bindings.invalid`). It checks an override also when it selects
  nothing.
- **BINDINGS-9** `validate` MUST refuse a value that does not fit the type or the schema
  of the add-on, an object of another kind or extension, and a Secret of another type or
  with other parts (`bindings.invalid`).
- **BINDINGS-11** An input of `from` MUST get the output of the named binding on the
  same target: a value output for a value input, a secret output for a secret input.
- **BINDINGS-12** `validate` MUST refuse `from` when the named binding does not select
  the same target, or its add-on does not deliver such an output with that type and
  those parts (`bindings.invalid`).
- **BINDINGS-15** `validate` MUST refuse an override that names an object which the
  binding does not select (`bindings.invalid`).
- **BINDINGS-17** When several entries give an input for one target, the last one MUST
  win: first `inputs`, then the overrides in their order. It wins by the name of the
  input, also when one is in `values` and the other in `from`.
- **BINDINGS-18** An override MUST replace an input as a whole. Bootwright never merges
  two lists or maps.

### Needs

- **BINDINGS-14** When an add-on requires a capability that no binding delivers on the
  same target, `validate` MUST refuse the binding (`bindings.not-delivered`). The
  message names the capability and the add-ons that deliver it. The same holds for what
  an object input `requires`, on the object that it names.
- **BINDINGS-37** `validate` MUST refuse `dependsOn` when a named binding does not
  select each target of this one (`bindings.invalid`).

### Git

- **BINDINGS-22** `validate` MUST refuse `gitOps` in a binding whose add-on has no step
  that goes to Git (`bindings.invalid`).
- **BINDINGS-23** An add-on with `source: repository` MUST have `gitOps.path`, and no
  other one has it. `perCluster` needs `path` (`bindings.invalid`).
- **BINDINGS-38** `validate` MUST refuse `gitOps` when a selected cluster gets no
  `GitOpsEngine`, or when `repositoryRef` names the repository of an engine
  (`bindings.invalid`).

A run without `gitOps` stays as it was built. It has no hand-over, and later changes are
made with the tools of the vendor.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `bindings.invalid` | Each rule above that names it | Correct the named field. `bootwright addon show --name <a>` shows the inputs and outputs of an add-on. |
| `bindings.not-delivered` | BINDINGS-14 | Bind one of the named add-ons to the same target, or take this one away. |
