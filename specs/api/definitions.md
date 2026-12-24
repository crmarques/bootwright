# Definitions

- **Area:** `definitions` (rules `DEFINITIONS-n`)
- **Owns:** The files that define a kind, an interface, an implementation and
  an extension
- **Related:** [objects](objects.md), [kinds](kinds.md),
  [extensions](../core/extensions.md), [interfaces](../core/interfaces.md)

## Model

A definition is data. The core learns a kind from its definition: which
fields exist, which are references, what a change does, and which facts other
objects can read. An extension adds the rest as data too: the schema of its
`config`, its types of `StorageResource` and its facts. So both work in
`validate`, `plan`, `diff`, `get` and `schema` without code in the core.

The Go types of the kinds and these files are checked against each other.

| Kind of file | Defines | Place |
| --- | --- | --- |
| `KindDefinition` | One API kind. | `apis/core/` |
| `InterfaceDefinition` | One [interface](../core/interfaces.md): its operations with their inputs and outputs. | `apis/core/interfaces/` |
| `Implementation` | What one extension has for one interface. | `<Interface>/implementation.yaml` in an extension |
| `Extension` | The package. | `extension.yaml` |

### A kind

```yaml
apiVersion: bootwright.io/v1alpha1
kind: KindDefinition
metadata:
  name: Registry

spec:
  version: v1alpha1
  description: A container image registry.
  location: input
  step: managed

  servedBy:
    - interface: Registry

  schema:
    type: object

    properties:
      extension:
        type: string
        description: Who runs it. Without it, others do.
        x-change: immutable

      url:
        type: string
        description: The address of a registry that others run.
        x-change: live

      machineRef:
        type: string
        description: The Machine that it runs on.
        x-ref: Machine
        x-change: immutable

      config:
        type: object
        description: What only the product of the extension has.
        x-config: true

    if:
      required:
        - extension

    then:
      required:
        - machineRef

      properties:
        url: false

    else:
      required:
        - url

      properties:
        machineRef: false
        config: false
```

`servedBy` says how an object of the kind finds its extension (OBJECTS-34):
the interface, and with `from` the path of references to the object that names
the extension. A `StoragePool` has `from: clusterRef`. `step` says when an
object is a step of its own ([PLAN-79](../lifecycle/plan.md)).

`if`, `then` and `else` give a kind its two forms, by the field `managed`
(OBJECTS-35).

`schema` is JSON Schema 2020-12 for `spec`. It holds for the
[effective object](objects.md), so a default of the environment can give a
required field. A `$ref` has one of three forms:
`#/$defs/<name>` in the same schema, `common.yaml#/$defs/<name>` for the
shapes in `apis/core/common.yaml`, or `shared/<file>#/$defs/<name>` for a file
of the extension. A `pattern` keeps to the syntax of RE2, so it has no
look-around and no back reference. These keywords are added:

| Keyword | Value | Meaning |
| --- | --- | --- |
| `x-change` | `live`, `immutable`, `initial` | The [change class](objects.md#change-classes). A child takes it from its parent when it has none. |
| `x-ref` | a kind, or `.kind` | The value is the name of such an object. It makes a dependency: this object waits for the named one. With `.kind`, the field `kind` beside it names the kind. On a `NameSet`, it is the kind of the objects that the set chooses. |
| `x-ref-type` | a type | With `x-ref: StorageResource`: the named object has this `type`. |
| `x-ref-entry` | a [path](#paths), or a list of them | The value names an entry of the list at that path: by its `name`, or by its key when the entries have no `name`. With `x-ref` beside it, the name of such an object is valid too. This object also waits for what that entry names. |
| `x-order` | `false` | With `x-ref`: the name gives no order. For example a network that a provider only carries. |
| `x-optional` | `true` | Only in an interface file: the input or output can be absent. |
| `x-kind` | list of kinds | The value is the name of one of these kinds. |
| `x-secret` | list of Secret types | With `x-ref: Secret`: the types that the field accepts. |
| `x-login` | `true` | With `x-ref: Secret`: the value is only the login of an endpoint that this object declares ([SECRETS-71](../trust/secrets.md)). The field takes only `usernamePassword`. |
| `x-in-place` | `object` or `kind` | With `x-ref: Secret`: `act` gives a new version to the running login itself. It needs no service review while this object alone uses the Secret, with `kind` also while only objects of this kind do ([SECRETS-89](../trust/rotation.md)). |
| `x-capability-on` | a reference field | Each value is a capability that must be delivered on that object first. |
| `x-key` | a field, or a list of fields | What identifies a list entry. Order then has no meaning. A reference joins several fields with a period and leaves out an absent one. |
| `x-explicit` | `true` | The field takes no value from `Environment.spec.defaults` ([OBJECTS-26](objects.md)). |
| `x-exclusive` | `true` or `host` | Names a thing that only one operation may use at a time: the object that a reference names, else the value. `host` compares only the host of an address, because two paths can lead to one controller. An operation holds each marked value of the specs in its [request](../core/protocol.md), and of a list only the entry in use ([SAFETY-38](../lifecycle/safety.md)). |
| `x-config` | `true` | The extension of the object gives the schema of this value. |
| `x-rules` | list of `rule`, `message` and optional `code` | Checks between fields, written in CEL over `self`. `code` is the diagnostic of a refusal. Default: `input.invalid`. |

#### Paths

A path starts below `spec`. It can go through `config`.

| Path | Leads to a list of |
| --- | --- |
| `self:<path>` | This object. |
| `<field>:<path>` | The object that the reference field `<field>` of this object names. |
| `.<field>:<path>` | The object or the entry that the reference field beside this one names. |
| `Environment:<path>` | The environment. |

### An implementation

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Implementation
metadata:
  name: MachineProvider

spec:
  interfaceVersion: 1
  machines: physical
  mediaBy: url
  stateVersion: 1

  features:
    - boot
    - firmware
    - restartController
    - trustMedia

  config:
    BareMetalHost.spec.config:
      type: object
      # ...

  limits:
    act: 30m
    boot: 10m
```

`metadata.name` is the interface, like its folder. `config` holds one schema
per place where a kind has a `config`. The key is the kind and the path. `facts`
are values that only this product publishes, each for one kind.

An implementation of `StorageObject` lists in `kinds` which of the generic
kinds it can make. In `resources` it defines the types of `StorageResource`:

```yaml
resources:
  - type: snapshotSchedule
    description: Snapshots of one volume at fixed times.
    config:
      type: object

      properties:
        every:
          type: string
          description: The time between two snapshots.
          x-change: live
```

An object then says `type: snapshotSchedule`, and its `config` follows that
schema.

## Rules

- **DEFINITIONS-1** The core MUST read, default, validate, plan and show every
  object, its `config` included, from definitions alone.
- **DEFINITIONS-2** Every object in a schema MUST set
  `additionalProperties: false`, or be marked `x-config`, or be a map with
  typed values. So an unknown field is always refused (OBJECTS-1).
- **DEFINITIONS-3** Every field that holds the name of another object MUST
  carry `x-ref` or `x-ref-entry`. The core resolves it, orders the work by it
  (except with `x-order: false`, and the other way round for the Secret that
  the object fills: SECRETS-97) and refuses a name that leads nowhere.
- **DEFINITIONS-4** Every field MUST have a `description` and a change class
  of its own or of its parent. A field that names a Secret MUST list the
  accepted types.
- **DEFINITIONS-28** A field MUST NOT have a name that YAML 1.1 reads as a truth
  value, such as `no` or `on`. Ansible does, so a playbook could not write it.
- **DEFINITIONS-5** An object under a `config` key MUST be validated with the
  schema that the extension of the object gives for that place, and for a
  `StorageResource` for its `type`. A `config` for which it gives none is
  refused (`input.invalid`).
- **DEFINITIONS-27** An absent `config` counts as an empty one. So a field that
  the schema of the extension requires is also missing when the object has no
  `config` at all, and the message names that field.
- **DEFINITIONS-6** A definition MUST hold what a schema or CEL can check. The
  operation `validate` is only for the rest, for example an overlap of
  address ranges.
- **DEFINITIONS-7** A `KindDefinition` states one `version`. Before 1.0 a
  build reads only that version and converts nothing.
- **DEFINITIONS-8** `facts` MUST list every value that another object, a
  playbook or `get` can read from the object, beside its declared fields. A
  fact is never a secret value. A fact of type `file` stands for the login of
  a cluster: its record names only the Secret, and a call gets the private file
  only with the right `cluster` ([PROTOCOL-12](../core/protocol.md)).
- **DEFINITIONS-9** The definition of a kind, or a shape in an
  interface file, and its Go type MUST accept and refuse the same documents. A
  test compares them.
- **DEFINITIONS-10** A field MUST be native only when two products would
  understand it in the same way (INTERFACES-15). Any other field is in the
  `config` of the one extension that has it. A field that extensions take over
  from one that they require stays in `config` too: it belongs to the shared
  one, such as the container image of a service. A new kind needs two products
  that can fulfil it. What only one storage product has is a type of
  `StorageResource`.

## Fields

[KindDefinition](../../apis/core/KindDefinition.yaml),
[InterfaceDefinition](../../apis/core/InterfaceDefinition.yaml),
[Implementation](../../apis/core/Implementation.yaml) and
[Extension](../../apis/core/Extension.yaml) are defined in their own format.
Each field says there what it means and which rule uses it.
