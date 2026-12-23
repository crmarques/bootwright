# Objects

- **Area:** `objects` (rules `OBJECTS-n`, codes `objects.*`)
- **Owns:** Object envelope, identity, labels, selectors, references, how an
  object finds its extension, defaults and change classes
- **Related:** [definitions](definitions.md), [kinds](kinds.md),
  [environment](environment.md), [input](../lifecycle/input.md),
  [plan](../lifecycle/plan.md)

## Model

These rules are the same for every kind.

| Concept | What it is |
| --- | --- |
| object | One declared API object: a kind and a name. |
| envelope | The four top-level fields of every object: `apiVersion`, `kind`, `metadata`, `spec`. |
| name | `metadata.name`. Unique within its kind in one environment. A `KubernetesCluster` and a `StorageCluster` share one set of names. |
| label | A key and a value in `metadata.labels`. A selector reads them. |
| selector | `matchLabels` and `matchExpressions`. It chooses objects by their labels. |
| target set | `kind` and exactly one of `names` or `selector`. A field uses it to choose several objects. |
| object reference | A field that names one object (`...Ref`) or several (`...Refs`). Its definition fixes the kind. |
| entry reference | A `...Ref` field that names an entry of a list, in the same object or in the object that a sibling reference names. |
| extension | The name of the product support that an object uses, in `spec.extension`. |
| managed, external | A thing that Bootwright makes or runs is managed. With `managed: false` it is external: others run it, and the object only describes it. |
| default | The value that a field takes when the object does not declare it. |
| change class | What a change of a field does after its object exists: `live`, `immutable` or `initial`. |

`metadata` has only `name` and `labels`. There is no `status` and no
`namespace`: what Bootwright observes is in its records
([state](../lifecycle/state.md)).

A reference holds names only, never a kind. Other literal values never end in
`Ref`. The input maps of an `AddonBinding` are the one exception to the
suffix ([bindings](../gitops/bindings.md)).

No object holds a secret value. A field that needs one names a `Secret`
object ([secrets](../trust/secrets.md)).

Where a kind is written follows from its definition:

| `location` | Place | Written by |
| --- | --- | --- |
| `input` | `blueprint`, as input files | The operator. |
| `package` | The descriptor of a package in the catalog | The author; the operator adds the package. |
| `layer` | A GitOps repository | Bootwright seeds it, then people own it. |
| `controller` | A file on the controller host | The administrator of the host. |
| `core` | A file in the build | The developers of Bootwright. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: storage

spec:
  addon:
    name: storage
    version: 0.1.3

  targets:
    kind: KubernetesCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values:
            - workload
            - hub

  gitOps:
    repositoryRef: infra

  inputs:
    objects:
      storageCluster: store
```

## Rules

### Strict input

- **OBJECTS-1** Bootwright MUST refuse an input file that holds a field that
  its kind does not admit, before any change
  ([`input.invalid`](../lifecycle/input.md)).
- **OBJECTS-2** If an input file holds a duplicate key, a value of the wrong
  type, or no value for a required field, Bootwright MUST refuse it before any
  change (`input.invalid`). Null and an empty string are no value.
- **OBJECTS-3** If an input file uses a YAML anchor, alias, merge key or
  custom tag, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-4** If an input file holds more than one object, Bootwright MUST
  refuse it, unless every object in it is a `Secret` (`input.invalid`).
- **OBJECTS-5** If two objects have the same kind and name, Bootwright MUST
  refuse the input with a message that names both files (`input.invalid`).
- **OBJECTS-6** If the `apiVersion` and `kind` of an object match no
  [kind](kinds.md) of this build, Bootwright MUST refuse it (`input.invalid`).

Bootwright never converts a value: a quoted `"3"` is a string, and `yes` is
not a boolean. A file never wins over another file, so the order of files
decides nothing.

### Names

- **OBJECTS-7** If `metadata.name` is not a DNS label (1 to 63 characters:
  lower-case letters, digits and `-`, starting and ending with a letter or a
  digit), Bootwright MUST refuse the object (`input.invalid`).
- **OBJECTS-8** If a `KubernetesCluster` and a `StorageCluster` have the same
  name, Bootwright MUST refuse the input (`input.invalid`).
- **OBJECTS-9** When the name of a declared object changes, Bootwright MUST
  plan the object under the new name as a new object.

Clusters share names because a cluster name is also a folder in `blueprint`, a
DNS domain and the `--name` of cluster commands. A rename gives a new object
and an undeclared one: `apply` creates the first and reports the second with
its `destroy` command. A definition may narrow the grammar of a name that
becomes a native identifier.

### Labels

- **OBJECTS-10** If a label key or value breaks the Kubernetes label syntax,
  Bootwright MUST refuse the object (`input.invalid`).
- **OBJECTS-11** If an input file declares a label key with the prefix
  `bootwright.io/`, or with a prefix that ends in `.bootwright.io/`,
  Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-12** Bootwright MUST NOT turn a label of an object into a label of
  a native object. Labels of nodes and members have their own fields.

### Selectors and target sets

- **OBJECTS-13** If a selector has no entry in `matchLabels` and no entry in
  `matchExpressions`, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-14** If an expression with `In` or `NotIn` has no `values`, or an
  expression with `Exists` or `DoesNotExist` has `values`, Bootwright MUST
  refuse it (`input.invalid`).
- **OBJECTS-15** Bootwright MUST select an object only when it matches every
  entry of `matchLabels` and every expression of `matchExpressions`.
- **OBJECTS-16** Bootwright MUST resolve a selector against the objects of the
  target kind and their labels at the commit of `blueprint` that the command
  reads.
- **OBJECTS-17** When a selector of an object selects nothing, Bootwright
  MUST report `objects.empty-selection` and MUST NOT refuse the input.
- **OBJECTS-18** If a target set holds both `names` and `selector`, or
  neither, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-19** If a target set names a `kind` that its field does not
  admit, Bootwright MUST refuse it (`input.invalid`).

An empty selection is not an error, because the matching object may come in a
later commit. A selector is resolved again in every plan. Where a field fixes
the kind (for example `Fleet.spec.members`), its target set has no `kind`.

### References

- **OBJECTS-20** Bootwright MUST resolve an object reference by the exact
  name, among the objects of the kind that its definition fixes. A reference
  to a `StorageResource` also fixes its `type`.
- **OBJECTS-21** If an object reference names no such object, Bootwright MUST
  refuse the input before any change
  ([`input.unknown-reference`](../lifecycle/input.md)).
- **OBJECTS-22** If an entry reference names no entry of its list, Bootwright
  MUST refuse the input before any change (`input.unknown-reference`).
- **OBJECTS-23** If a `Refs` list holds one name twice, or the `names` of a
  target set are empty or hold one name twice, Bootwright MUST refuse it
  (`input.invalid`).

### The extension of an object

```yaml
# The extension `demo-rack` does it.
apiVersion: bootwright.io/v1alpha1
kind: MachineProvider
metadata:
  name: rack

spec:
  extension: demo-rack

---

# Others run it.
apiVersion: bootwright.io/v1alpha1
kind: Registry
metadata:
  name: company

spec:
  managed: false
  url: https://registry.example.test
```

- **OBJECTS-34** Bootwright MUST take the extension of an object from its
  `spec.extension`, or where the object declares none, from the object that the
  definition of its kind names in `servedBy`: a Machine from its provider, a
  `StoragePool` from its cluster, a `GitRepository` from its server, a `Network`
  from its `providerRef`. No option, default, label or guess supplies one. An
  object with `managed: false` gives none to the objects that belong to it.
- **OBJECTS-35** Where others can run the thing, the definition of its kind has
  the field `managed`, and says which fields belong to each form. Bootwright
  MUST refuse a field of the other form and a missing required one
  (`input.invalid`).

  | `managed` | Who runs it | `extension` |
  | --- | --- | --- |
  | `true`, or not declared | Bootwright | Required. When it is missing, the message names both ways on: declare it, or `managed: false`. |
  | `false` | Others | Optional. It says which product the thing is, for the choice of OBJECTS-36. Bootwright then calls no operation of it, except to prove the product of a cluster (CLUSTERS-31). |
- **OBJECTS-36** Where a field or a package names an extension to narrow a
  choice, an object matches when its extension is that one, or one whose
  implementation of the interface `extends` it. So an add-on for a storage
  product also fits a cluster of an edition that extends that product.
- **OBJECTS-37** `managed` and `extension` are `immutable`. With `managed:
  false` the `extension` is `live`: it only says what the thing is. In a
  `MachineOS` it is `initial`, like every field that only the next install uses.
  To give another thing to another extension, the operator removes it and
  creates it again. Where the kind has an external form, others can run the
  thing from now on. The operator gives the object up with
  [`forget`](../lifecycle/destroy.md), together with its member Machines and the
  objects inside it, saves the produced values that the preview names
  (DESTROY-43), and declares it again with `managed: false`.

### Collections

- **OBJECTS-31** Bootwright MUST compare the entries of a keyed list by key,
  in differences, request fingerprints and immutable identities. Order alone
  has no effect. A duplicate key is refused. An added entry is not a
  replaced one, and an omitted owned entry stays until its domain permits
  its removal.
- **OBJECTS-32** Bootwright MUST keep the order of a list whose definition
  gives its order a meaning, such as a flow, a release path or a list of
  resolvers. A set of allowed destinations has no implicit first choice.

### Defaults

- **OBJECTS-24** When an object omits a field, Bootwright MUST take its value
  from the `spec.defaults` entry of the `Environment` for that kind, else from
  the default of the definition. A declared value always wins.
- **OBJECTS-25** Bootwright MUST NOT write a default into an input file.
- **OBJECTS-26** Bootwright MUST NOT take from `spec.defaults` a value of a
  field that its definition marks as explicit, not even null. A field MUST be
  marked so when its value has a sensitive effect, weakens a check, grants a
  right, or chooses a delivery owner, a source of software or a place that
  matters. The one exception is an authority such as `trustBundleRef`: the plan
  shows it as a `trust` effect with each endpoint (SAFETY-25).
- **OBJECTS-33** When defaults or a selector change what an object resolves to,
  Bootwright MUST compare the resolved values with the recorded scope of the
  object, in the same way as a declared change.
- **OBJECTS-27** Bootwright MUST NOT give `metadata.name` or
  `metadata.labels` a default.

The **effective object** is the object with every default filled in.
Bootwright plans from it, and `validate --effective` prints it. A value with
a sensitive effect, except an authority, is always on the object itself, so a
person sees it where it acts.

### Change classes

Every field has one change class in its definition. It matters only after the
native object exists: the first creation uses every current value.

| Class | After the object exists, a changed value... |
| --- | --- |
| `live` | is applied by the next `apply` to the native object, in place. |
| `immutable` | blocks the object. The operator destroys it and applies again. |
| `initial` | is a note. Bootwright uses it the next time it creates the thing: an install, or the first write to Git. |

- **OBJECTS-28** Bootwright MUST give a changed field the change class that
  its definition states. Only `image` of a `MachineOS` has two (PLAN-83).

`metadata.labels` is `live`: a new label changes what selectors select at the
next `apply`. An object that `blueprint` stops declaring is not a change:
`apply` never removes it ([apply](../lifecycle/apply.md)).

### Where objects live

- **OBJECTS-29** Bootwright MUST read a kind only from the place of its
  `location`.
- **OBJECTS-30** If an object of another `location` than `input` appears in
  `blueprint`, Bootwright MUST refuse it with a message that names the place
  where it belongs (`input.invalid`).

So a commit to a Git repository can never grant a session on a machine, and
an input file can never change what a package does.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `objects.empty-selection` | note | OBJECTS-17 | Nothing, when the matching object comes later. Otherwise correct the labels of the objects or the selector. |

## Fields

### Envelope

`apiVersion`, `kind` and `metadata.name` name the object and have no change
class: another value declares another object (OBJECTS-9).

| Field | Type | Req | Meaning |
| --- | --- | --- | --- |
| `apiVersion` | string | yes | `bootwright.io/v1alpha1`. |
| `kind` | string | yes | One of the [kinds](kinds.md). |
| `metadata.name` | string | yes | A DNS label of 1 to 63 characters. |
| `metadata.labels` | map of string to string | no | A key is an optional prefix (a DNS subdomain of at most 253 characters) and `/`, then a name of at most 63 characters. A value has at most 63 characters and may be empty. `live`. |
| `spec` | object | yes | The fields of the kind. |

### Target set

A field that holds a target set states its own change class and the kinds that
it admits.

| Field | Type | Req | Meaning |
| --- | --- | --- | --- |
| `kind` | string | yes, unless the field fixes it | The kind of the chosen objects. |
| `names` | list of strings | one of | Names of objects that exist. Not empty. |
| `selector` | object | one of | Chooses objects by their labels. Not empty. |
| `selector.matchLabels` | map of string to string | no | The object carries each key with the same value. |
| `selector.matchExpressions[]` | list | no | The object matches every expression. |
| `...key` | string | yes | A label key. |
| `...operator` | `In`, `NotIn`, `Exists`, `DoesNotExist` | yes | `NotIn` also matches an object without the label. |
| `...values` | list of strings | with `In`, `NotIn` | The values to compare. |
