# Bindings

- **Area:** `bindings` (rules `BINDINGS-n`, codes `bindings.*`)
- **Owns:** `AddonBinding`: targets, input values, delivery ownership and
  order between add-on runs
- **Related:** [packages](packages.md), [git](git.md), [engine](engine.md),
  [plan](../lifecycle/plan.md)

## Model

| Concept | Meaning |
| --- | --- |
| binding | One `AddonBinding` object in `blueprint`. |
| target | An object that the binding selects, by `names` or by `selector`. |
| add-on run | The add-on on one target, from one binding. Each target gets its own. |
| selected add-on run | An add-on run whose target a binding selects, with the identity of BINDINGS-4. |
| inputs | `values`, `objects` and `secrets`, the groups that the add-on declares, plus `from`: an output of another binding's add-on run on the same target. |
| override | Inputs for some of the targets. Later entries win. |
| `dependsOn.sameTargetRefs` | Bindings whose add-on runs on this target go first. |
| `dependsOn.allTargetRefs` | Bindings whose entire target sets must finish first. |

A change of labels or membership changes the next plan. It never permits a
removal. The plan lists every added and departing target by kind, name and
binding, including override changes.

Who writes an input after the first run depends on its reader:

| Reader | Change of the input |
| --- | --- |
| Git-delivered `k8s` step | A first value. Git owns it after the first write (BINDINGS-24). |
| Direct `k8s` step | `live` until the transfer to Git. |
| Playbook or `placeSecrets` step | `live`: Bootwright plans the change (BINDINGS-26). |

## Rules

### Targets and add-on runs

- **BINDINGS-1** Bootwright MUST plan one add-on run for each object that a
  binding selects.
- **BINDINGS-2** Bootwright MUST resolve the targets of a binding from the
  names and labels in the pinned `blueprint` commit.
- **BINDINGS-3** If `spec.targets.kind` is not the target kind of the add-on,
  Bootwright MUST refuse the input before any change (`bindings.invalid`). An
  add-on for `KubernetesCluster` fits every one of them, unless its target
  names an extension (PACKAGES-3).
- **BINDINGS-4** Bootwright MUST identify an add-on run by the add-on name and
  the target, and for a `repeatable` add-on also by the binding name.
- **BINDINGS-5** If two bindings of an add-on that is not `repeatable` select
  the same object, Bootwright MUST refuse the input before any change
  (`bindings.invalid`).
- **BINDINGS-6** On deselection, `apply` MUST leave live effects alone and
  report `apply.undeclared-owned` with the
  [retirement choices](../lifecycle/destroy.md). Until the operator decides,
  Bootwright MUST block a rebuild that would silently omit or recreate the
  add-on run.
- **BINDINGS-34** A recorded `retain` MUST keep the last binding and its
  prerequisites for a rebuild with the selected Git content. A recorded
  `detach` or `remove` excludes the add-on run, and a later selector match
  cannot undo that choice ([git](git.md)).
- **BINDINGS-7** Where `spec.targets.kind` is `Fleet`, Bootwright MUST plan one
  add-on run per selected fleet, and none per member cluster. See DEC-82.

A new object that matches a selector gets its add-on run at the next `apply`.
A selector that matches nothing gives the note `objects.empty-selection`.
Renaming the binding of an add-on that is not `repeatable` keeps its runs.
Renaming a `repeatable` binding changes their identity: resolve the old run
and review the new one before an effect that could happen twice.

### Inputs

- **BINDINGS-8** Bootwright MUST refuse a binding before any change when it
  leaves out a required input, names an undeclared input, puts an input in
  another group than the add-on declares, or gives one input twice
  (`bindings.invalid`). It checks keys, groups and literal types on every
  declaration and override, also when no target matches, and required inputs
  on each target after overrides.
- **BINDINGS-9** Bootwright MUST refuse a binding before any change when a
  value has another type than the add-on declares, or an object input names
  an object of another kind (`bindings.invalid`).
- **BINDINGS-10** Bootwright MUST start an add-on run only after its target
  and each object that it names in `inputs.objects` are ready.

An input in `values` and also in `from` counts as given twice. A Secret of
another type is refused by [secrets](../trust/secrets.md). An absent optional
input is left out of the step: the pinned renderer or playbook decides the
default. Bootwright shows the resulting value and its source when it can,
never a Secret value.

### Input values

An `addressRanges` value is a list of IP ranges, each a CIDR (`192.0.2.96/28`)
or `first-last` (`192.0.2.100-192.0.2.109`).

- **PACKAGES-7** When `validate` reads a value of type `addressRanges`,
  Bootwright MUST refuse it with `bindings.invalid` if a range is malformed,
  lies in no declared `Network`, or holds a Machine address, a virtual IP of
  a cluster, a range given to another run, or a pod or service network of a
  cluster.
- **PACKAGES-69** Bootwright MUST check each effective range after overrides,
  across the targets of the binding, and compare addresses within one routing
  domain. It verifies reachability on the target network for the selected
  advertisement method, and repeats the checks on rendered content before
  publication.
- **PACKAGES-53** Bootwright MUST refuse a value of type `addressPools` with
  `bindings.invalid` when it breaks this shape or names another field:

  | Part | Shape |
  | --- | --- |
  | the list | 1 to 16 layer-2 address pools |
  | `name` | A DNS label, unique in the list |
  | `addresses` | 1 to 16 entries in the form of `addressRanges` |
  | `autoAssign` | Optional boolean |
  | `networkRef` | Optional `Network` |
  | `interfaces` | Optional, 1 to 16 distinct node interface names. The pool is then advertised only there. |
  | `serviceAllocation` | Optional: `namespaces` (DNS labels), `namespaceSelectors` and `serviceSelectors` (each entry `{matchLabels}`, a nonempty map), each at most 16 entries, at least one entry in total |

- **PACKAGES-59** Bootwright MUST check the `addresses` of every pool under
  PACKAGES-7, inside the `networkRef` Network, or without one inside a machine
  network of the cluster. It MUST refuse the binding (`bindings.invalid`)
  when:
  - the `networkRef` Network is not available at the site of every node;
  - a pool in a Network that is no machine network of the cluster has no
    `interfaces`, or a node has no declared address in that Network;
  - a listed interface carries a node's default route or install address, or
    the cluster's implementation cannot serve it.
- **PACKAGES-47** For a `networkAttachments` input, Bootwright MUST resolve
  each `networkRef` to a reachable Network before planning. It MUST refuse the
  binding (`bindings.invalid`) unless network names are unique, the namespace
  selector is positive, the MTU is bounded and there is one tagging point. It
  projects the VLAN only for access tagging or host VLAN creation. It
  reserves enabled IPAM subnets against all address claims. A pinned overlay
  keeps the approved fabric references and allocation.
- **PACKAGES-45** During validation, Bootwright MUST check resolved string
  inputs against an explicit top-level property `enum` in the
  `values.schema.json` of the packaged chart, and name the binding, target
  and input on a mismatch. Helm checks the full schema when it renders.

### External requirements

- **PACKAGES-41** A package with an external requirement MUST declare a unique
  name, a required string input and a supported read-only check: `dnsTLS`,
  `postgresql`, `redis` or `s3`. The binding gives the input.
  The dependencies of a producer join the graph before planning. A required
  service cannot depend on the Git endpoint that it enables.
- **PACKAGES-42** During execution Bootwright MUST verify access from the
  consumer's network with the selected credentials before it relies on a
  service: DNS and TLS, authenticated database and cache access, and access
  to the required buckets ([git](git.md)). It checks the approved route again
  at activation, and never probes during offline validation. Missing proof
  blocks dependent work (`apply.step-failed`) and names the responsible
  operator or producer. Missing recovery material is reported separately.

### Outputs of another binding

For example, a binding of `git-service` reads the storage class that the
`storage` add-on run delivers on `hub`: `inputs.from.storageClass` has
`bindingRef: storage` and `outputRef: blockStorageClass`.

- **BINDINGS-11** Bootwright MUST fill an input named under `inputs.from` with
  the output of the add-on run of the `bindingRef` binding on the same target.
- **BINDINGS-12** If the `bindingRef` binding has no add-on run on that
  target, its add-on does not deliver that output, or its type or Secret
  parts do not match the consuming input, Bootwright MUST refuse the input
  before any change (`bindings.invalid`).
- **BINDINGS-13** Bootwright MUST start an add-on run that reads an output
  only after the add-on run that delivers the output is done.

A value output fills a value input, a Secret output a Secret input of the
same type.

### Required capabilities

- **BINDINGS-14** Bootwright MUST resolve each required capability on the
  target, the object of `onInput`, or the hub or members of `onFleet`. If any
  of them lacks a run that delivers it, Bootwright MUST refuse the input
  before any change (`bindings.not-delivered`). It never waits for a
  capability that nothing delivers.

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

### Order between bindings

- **BINDINGS-19** Bootwright MUST start an add-on run of a binding with
  `dependsOn.sameTargetRefs` only after the add-on run of each named binding
  on the same target is done.
- **BINDINGS-20** For `dependsOn.allTargetRefs` Bootwright MUST wait for every
  selected run of each named binding, also where one exists on the same
  target. It MUST refuse an empty prerequisite set, a missing same-target
  run, or a repeated reference within or between the lists
  (`bindings.invalid`). A missing local run never expands to a wait on
  other targets.

Use `dependsOn.sameTargetRefs` to order release hops
([versions](versions.md)). A capability that the consumer needs belongs in
`requires`. Both lists order only Bootwright operations. Once Git owns a step,
stage dependent changes in separate promotions or let the product's own
controller order them. A cycle gives `plan.cycle`, an unknown name
`input.unknown-reference`.

### Direct delivery

- **BINDINGS-30** For an add-on with ordinary Kubernetes steps, the binding
  MUST select exactly one of `gitOps` and `direct`. Only a package with
  `supportsDirect: true` that targets a `KubernetesCluster` permits `direct`.
  An engine package or a package without Kubernetes steps accepts neither.
  Other combinations are refused (`bindings.invalid`).
- **BINDINGS-31** The binding MUST declare the package, targets, placement and
  direct grant explicitly. The plan shows the owner, the winning input or
  override, the change class and the owning field or Git path for each step
  and target. A direct run reads its pinned package and effective inputs on
  each operation, and verifies its [access and readiness](engine.md) before
  completion.
- **BINDINGS-32** Changing `direct` to `gitOps` on an existing target MUST
  propose an explicit, reviewed [transfer](engine.md). Bootwright MUST block
  switching back, also by omission, outage or a changed selector. The last
  verified owner stays until the transfer is proved.
- **BINDINGS-33** For each [external requirement](#external-requirements)
  with a literal input, the binding MUST name the responsible operator and
  the recovery procedure in `externalServices` under the requirement name. An
  input from a producer uses that binding's recorded ownership and recovery
  chain instead. Missing, extra or conflicting declarations are refused
  (`bindings.invalid`), after overrides, for each target.

### Git

- **BINDINGS-21** Bootwright MUST refuse a binding before any change when its
  add-on has a Git-delivered step and `gitOps.repositoryRef` is missing
  (`bindings.invalid`).
- **BINDINGS-22** Bootwright MUST refuse a binding before any change when it
  has a `gitOps` block and nothing of its add-on goes to Git, or when
  `gitOps.repositoryRef` names `blueprint` (`bindings.invalid`).
- **BINDINGS-23** Before any change, Bootwright MUST refuse
  (`bindings.invalid`):
  - `gitOps.path` for an add-on without a step with `source: repository`;
  - a binding of an add-on with such a step and no `gitOps.path`;
  - `gitOps.perCluster` without `gitOps.path`.

The engine's own add-on (`applyBy: bootwright`) sends nothing to Git, so its
binding has no `gitOps` block. Folders and valid paths are in [git](git.md),
the `GitOpsBinding` that each target needs in [engine](engine.md).

### Changes to a binding

- **BINDINGS-24** When an input that a Git-delivered `k8s` step reads changes
  after Bootwright wrote that step's folder for a target, Bootwright MUST NOT
  write the new value to Git.
- **BINDINGS-25** When such an input changes, Bootwright MUST report the note
  `apply.initial-field-changed`, with the target and the Git file that holds
  the value.
- **BINDINGS-26** When an input that a playbook step or a `placeSecrets` step
  reads changes, Bootwright MUST observe that step on each affected target and
  plan its change under the [retry rules](packages.md). For a shared plain
  value it reports both the Git note and the playbook action, with their
  source paths. It never rewrites a layer to update a playbook.

A new target gets the binding's current first values. A changed package
version needs a reviewed [migration](git.md) for existing folders. A new
Secret version changes the request of each consuming step
([plan](../lifecycle/plan.md)).

### Machine targets

- **BINDINGS-27** Bootwright MUST start an add-on run on a Machine only after
  the operating system of the Machine is ready.
- **BINDINGS-28** Bootwright MUST start the install of a cluster that uses a
  Machine only after every add-on run on that Machine is done, unless that
  add-on run binds the cluster as an input object.
- **BINDINGS-29** Where the cluster installs the operating system of a
  Machine, Bootwright MUST NOT make the cluster's install wait for the add-on
  runs on that Machine.

An add-on may also target a `provided` Machine
([machines](../infra/machines.md)).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `bindings.not-delivered` | refused | BINDINGS-14; a capability that a provider requires on the cluster it runs on ([providers](../infra/providers.md)); a cluster that a `GitOpsBinding` reaches without an engine ([engine](engine.md)); a fleet hub without `fleetHub` or `gitOpsEngine` ([fleet](fleet.md)) | Bind an add-on that delivers the capability to that object (for a provider: to its host cluster), or take the object out of the binding or the destination. |
| `bindings.invalid` | refused | An `AddonBinding` does not fit its `Addon` or the other bindings: BINDINGS-3, BINDINGS-5, BINDINGS-8, BINDINGS-9, BINDINGS-12, BINDINGS-15, BINDINGS-20, BINDINGS-21, BINDINGS-22, BINDINGS-23, BINDINGS-30, BINDINGS-33, PACKAGES-3, PACKAGES-7, PACKAGES-45, PACKAGES-47, PACKAGES-53, PACKAGES-59, PACKAGES-69, FLEET-24 | Correct the binding as the message says (`bootwright addon show` lists the target kind and the inputs), then run `bootwright validate`. |

## Kinds

- [AddonBinding](../../apis/core/AddonBinding.yaml): one add-on, in one
  version, on a set of objects, with inputs.
