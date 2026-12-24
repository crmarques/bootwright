# Interfaces

- **Area:** `interfaces` (rules `INTERFACES-n`, codes `interfaces.*`)
- **Owns:** What the core asks of an implementation: the interfaces, their
  versions, and the flows that connect their operations
- **Related:** [dataflow](../lifecycle/dataflow.md),
  [extensions](extensions.md), [protocol](protocol.md),
  [plan](../lifecycle/plan.md), [safety](../lifecycle/safety.md)

## Model

An **interface** is a contract that the core owns. One file per interface
defines it as data: each operation with its class, its typed inputs and
outputs, and the core codes that it may answer with. The core, the SDK, the
conformance suites and `bootwright schema` read these files. No text repeats
them.

An **implementation** is what one extension has for one interface: the folder
with the name of that interface. The name of the extension and the interface
find it, so it has no name of its own.

| Interface | Serves | The object that names the extension |
| --- | --- | --- |
| [MachineProvider](../../apis/core/interfaces/MachineProvider.yaml) | `MachineProvider`, and the `Machine`, `BareMetalHost` and `Network` objects that name it | the `MachineProvider` |
| [MachineOS](../../apis/core/interfaces/MachineOS.yaml) | `MachineOS`, the `Machine` that it is installed on, and work on disks without an installed system (MACHINES-48) | the `MachineOS` |
| [KubernetesCluster](../../apis/core/interfaces/KubernetesCluster.yaml), [StorageCluster](../../apis/core/interfaces/StorageCluster.yaml) | The kind of the same name | the cluster |
| [StorageObject](../../apis/core/interfaces/StorageObject.yaml) | `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket` and `StorageResource`, as far as the `kinds` of the implementation list them | the `StorageCluster` |
| [ArtifactServer](../../apis/core/interfaces/ArtifactServer.yaml), [DNSServer](../../apis/core/interfaces/DNSServer.yaml), [LoadBalancer](../../apis/core/interfaces/LoadBalancer.yaml), [NTPServer](../../apis/core/interfaces/NTPServer.yaml), [Proxy](../../apis/core/interfaces/Proxy.yaml), [Registry](../../apis/core/interfaces/Registry.yaml) | The service kind of the same name | the service |
| [Network](../../apis/core/interfaces/Network.yaml) | A `Network` that no provider makes | the `Network` |
| [GitServer](../../apis/core/interfaces/GitServer.yaml) | `GitServer` and `GitRepository` | the `GitServer` |
| [GitOpsEngine](../../apis/core/interfaces/GitOpsEngine.yaml) | `GitOpsEngine` and `GitOpsBinding` | the `GitOpsEngine` |
| [Gate](../../apis/core/interfaces/Gate.yaml) | One gate of an add-on step | `flow[].gates[]` of the `Addon` |

[Object](../../apis/core/interfaces/Object.yaml) and
[Cluster](../../apis/core/interfaces/Cluster.yaml) only hold what several of
them have in common. No extension implements them by themselves.

Each kind definition states this in `servedBy`: the interface, and the path of
references to the object that names the extension
([definitions](../api/definitions.md)).

### Reading an interface file

| Member | Meaning |
| --- | --- |
| `extends`, `without` | It also has the operations, codes, facts and features of that interface, except the named operations. An operation that both list adds its inputs and outputs, and its class replaces the other. |
| `hosts` | The group of machines that a call can get a login for, with the right of the same name (PROTOCOL-12, PROTOCOL-15). |
| `optional: true` | An implementation has the operation only when its `features` lists it. |
| `points` | What a call reaches on its way (PROTOCOL-17). |
| `pure: true` | INTERFACES-5. |
| `inputsOf: act` | It also gets each input of `act`, as far as it is known. So `validate` can check them early, and `observe` can compare the thing with them (PLAN-78). |
| `x-optional: true` | The input or output can be absent. |
| `x-secret` | The output is a secret value of one of these types. |
| `runbook` | The operation with which an implementation says how a person does another of its operations ([runbook](../lifecycle/runbook.md)). |
| `$ref` | Leads to `$defs` of the file, to [types](../../apis/core/interfaces/types.yaml) for a shape of several interfaces, or to the [protocol](../../apis/core/interfaces/protocol.yaml). |

[One call, whole](../../apis/core/interfaces/examples/boot.yaml), shows the
request, the outputs and the records of one operation.

A **step** has a durable result, such as "this operating system is
installed". Its `act` is one operation, or a **flow**: operations of several
interfaces in an order that the core fixes. The core passes the outputs of
one operation to the inputs of the next. [Dataflow](../lifecycle/dataflow.md)
says where each input comes from, how outputs are checked and kept
(INTERFACES-3, INTERFACES-4), and what a call that ends early leaves.

## Rules

- **INTERFACES-1** The core MUST change or read a product only through an
  operation of an interface, or through an add-on step.
- **INTERFACES-2** An implementation MUST have every operation of its
  interface that is not optional. An optional one, or an ability of the
  interface's `features`, counts only when the implementation lists it.
  A plan that needs one that the selected implementation lacks is refused
  before any change (`interfaces.unsupported`), with the object, the extension
  and the feature. When only a changed `live` field needs it, only that
  object is blocked (PLAN-70).
- **INTERFACES-15** A native field means the same for every product. Where a
  product cannot do what a declared native field asks, `validate` of its
  implementation MUST refuse the object and name the field: with the code of the
  rule about that field, else with `interfaces.unsupported`. An implementation
  never ignores a field, and never gives it another meaning.
- **INTERFACES-5** A `pure` operation MUST work from its request alone: no
  network, no secret value, no file outside the work folder, and the same
  result for the same input ([PROTOCOL-14](protocol.md)). An operation of the
  class `read` MUST change nothing.
- **INTERFACES-6** The `class` of an operation is the lowest class of its
  effects. An implementation may name a stricter one for an effect. An
  effect that no operation covers is `data-loss` when it removes something,
  else a change.
- **INTERFACES-7** An implementation MUST report the native identity, where the
  thing has one, and the owner mark that it read, never the one of its request.
  The core decides from them whether the object is this context's, and turns
  `present` and `partial` into `foreign` when the proof fails
  ([safety](../lifecycle/safety.md)). An implementation answers `foreign`
  itself only for what one mark cannot show: a thing that cannot carry it, such
  as a port that another program holds, or a thing of which one part lacks its
  proof (SERVICES-13). How the mark is written in the product is its own
  choice, which its spec states: the core never reads it there.
- **INTERFACES-8** The core MUST record intent before each changing operation
  of a flow, and its result after it. An interrupted flow continues after an
  observation, as APPLY-28 says.
- **INTERFACES-9** A new interface, operation, input or output MUST be needed
  by two products, and MUST have a case in the conformance suite that a fake
  product passes. A need of one product stays in its `config`.
- **INTERFACES-10** Every implementation MUST pass the conformance suite of
  its interface against a fake of its product, without the product
  ([harness](../harness.md)).
- **INTERFACES-11** The core derives a dependency from each field that a
  definition marks as a reference, and from each capability that it marks as
  required ([definitions](../api/definitions.md)). An implementation MUST NOT
  need an order that its definitions do not show.
- **INTERFACES-13** Beside the codes of the extension that holds its code, an
  operation MAY end only with a core code that `codes` of its interface lists
  ([PROTOCOL-10](protocol.md)).
- **INTERFACES-14** Each interface has a `version`. A new optional input keeps
  it. Any other change MUST take the next number, also a new optional
  operation, output or enum value: an older build does not know it. An
  implementation states in `interfaceVersion` the one that it was written for.
  A build can speak several, and MUST refuse a package that needs another one
  (EXTENSIONS-6).

## Flows

The core runs these. `P` is the provider of the machine, `A` the artifact
server, `I` the `MachineOS`, `C` the cluster, `G` the Git server, `E` the
engine.

| Flow | Operations in order |
| --- | --- |
| Start from a medium | `P.trustMedia` → `A.publish` → `P.observe`, before an overwrite of a physical host also `P.inventory` → `P.boot` → *proof* → `P.eject` → `P.power` on, for a machine that stays on (PROVIDERS-64) → `A.withdraw`. With `mediaBy: file`, the provider takes the medium itself: no `P.trustMedia`, and `A` gives only the private files. |
| Machine with an operating system | `P.act` → `I.prepare` → `P.trustMedia` → `A.publish` → `P.firmware` → `P.observe`, for a physical host also `P.inventory` → `P.boot` → the installer powers off → `P.eject` → `P.power` on → `I.act` → `I.observe` → `A.withdraw` |
| Machine from a template | `P.clone` → `P.power` on, which with `startsOnCreation` only sets what PROVIDERS-64 asks → `I.act` → `I.observe` → `P.eject` |
| Disks of an empty physical host | `I.inventoryMedium` → `P.trustMedia` → `A.publish` → `P.observe` → `P.boot` → `I.inventoryReport` → `P.power` off → `P.eject` → `A.withdraw` |
| Erase of a physical host | The same flow. `I.inventoryMedium` gets the disks to clear, and the proof is `erased` of `I.inventoryReport`. |
| Cluster that boots its members | `C.prepare` → for each member `P.firmware` and *start from a medium*, proof is `C.act` |
| Cluster on running machines | `C.prepare` → `C.act` |
| New member | `C.prepare` for it → `P.firmware` and *start from a medium*, proof is `C.join`. With `startedBy: operator`, the operator starts the machine from the file. A running machine needs only `C.join`. |
| One transition of a [replay](../gitops/versions.md) | `C.act` with the releases `from` and `to` and the folder that holds the route → `C.observe` |
| Removal of a cluster | `C.undo`. With `bootsMembers`, then for each member whose system the installer of the cluster wrote, or may have written, `P.power` off → `P.eject` → `A.withdraw`; the proof is that all of them are off. When the cluster does not answer, that part comes before `C.undo` (DESTROY-18). The disks of its members are cleared by the removal of each Machine. |
| Removal of a machine | `I.undo` → `P.power` off → *erase*, when the Machine asks for it → `P.eject` → `P.undo` |
| Fill of a registry `R` | `R.fill` open → `C.mirror` for each cluster that routes to it → `R.fill` close → read each needed image through `R` |
| Kubernetes step, direct | build the folder → apply → [gates](../gitops/packages.md#gates) → `ready` checks |
| Kubernetes step, through Git | publish the folder → `G.grant` → `E.act` → `E.stage` held → `E.rendered` → compare → `E.stage` → gates → `ready` checks → publish the engine file → `E.activate` → `E.verify` |
| Playbook step of an add-on | observer → gates → playbook → observer |

Members start in parallel, except where two share a thing (SAFETY-38). An
operation that a flow does not need is skipped, not faked. Two parts of a
machine flow are steps of their own: `allocate` ends after `P.act` or
`P.clone` (MACHINES-74), and `inventory` reads the disks of a host before an
overwrite (MACHINES-79).

## Extending an implementation

`extends` names another extension, and the `operations` that the new one has
itself. Every other operation comes from the implementation that the named
extension has for the same interface, with the same inputs. This is how a
hardware vendor is added: one folder with `boot.yaml`, when only `boot` differs
from the generic hardware controller. Without any operation of its own, an
extension only adds fields of `config`, for example for another edition of one
storage product.

- **INTERFACES-12** `extends` MUST have one level. The implementation that
  serves an object is the one of the extension that the object names, and
  messages name that extension. It takes over what this table says:

  | Member | The new implementation |
  | --- | --- |
  | An operation from the named one | Runs its code, with its codes, `rights`, `limits`, `provesStop`, `exclusive`, `tools` and `hostPackages`. |
  | `runbook` | Describes the operations that it has itself. For the others the core asks the named one, with the feature of the named one. |
  | `config` | Takes the fields and rules of both, each with its own change class. A field in both is refused (`extensions.invalid`). |
  | `resources`, `facts` | Has those of both. |
  | `kinds` | States its own. |
  | `state` | One document for both. The new one keeps each member that the named one needs, and adds its own. Its `stateVersion` counts. |
  | `produces` | Has the values of both. |
  | `features`, `emulated`, `stateVersion`, `readsState` | States its own. A feature that it does not list is not there. |
  | `machines`, `mediaBy` | States the same. `mediaBy` can differ when it has its own `boot` and `eject`. |

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `interfaces.unsupported` | refused | EXTENSIONS-1, INTERFACES-2, INTERFACES-15 | Choose an extension that has the named feature, or remove the field that needs it. |
