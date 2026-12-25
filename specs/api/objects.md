# Objects

- **Area:** `objects` (rules `OBJECTS-n`, codes `objects.*`)
- **Owns:** What every object has in common: envelope, names, labels, selectors, how it
  finds its extension, how lists are compared
- **Related:** [definitions](definitions.md), [kinds](kinds.md),
  [environment](environment.md), [input](../lifecycle/input.md)

## Model

An **object** describes one thing: a kind, a name and a `spec`. The format is that of
Kubernetes, but no object of Bootwright is ever in a cluster.

| Field | Holds |
| --- | --- |
| `apiVersion` | Always `bootwright.io/v1alpha1` |
| `kind` | One of the [kinds](kinds.md) |
| `metadata` | `name`, which no other object of this kind has, and optional `labels`, which selectors read |
| `spec` | The fields of the kind |

There is no `status` and no `namespace`. What Bootwright knows about the real thing is
in its [records](../lifecycle/context.md).

| Concept | What it is |
| --- | --- |
| Reference | A field that ends in `Ref` or `Refs`. It holds names, never values. Its [definition](definitions.md) fixes the kind. |
| Target set | `kind` with either `names` or `selector`. It chooses several objects. |
| Selector | `matchLabels` and `matchExpressions`. An object is chosen when it matches every entry. |
| Extension | The product that builds or serves the object, in `spec.extension` |
| `managed` | On a kind that others can also run: whether Bootwright builds the thing |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: storage

spec:
  addon: storage-class

  targets:
    kind: KubernetesCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values:
            - workload
            - hub

  inputs:
    objects:
      storageCluster: store
```

No object holds a secret value. A field that needs one names a `Secret` object
([secrets](../trust/secrets.md)).

## Rules

### Files and names

- **OBJECTS-3** A YAML anchor, alias, merge key or tag MUST be refused
  (`input.invalid`).
- **OBJECTS-2** A key that stands twice MUST be refused (`input.invalid`). `null` and an
  empty text are no value, so a required field that has one is missing.
- **OBJECTS-38** Only `true` and `false` are booleans. Bootwright MUST NOT convert
  another word such as `yes`, a time or a number with a point. Where a text is expected
  and the file has a number, the message asks for quotes: `version: "4.20"`.
- **OBJECTS-4** A file MUST hold one object. Only `Secret` objects can share a file
  (`input.invalid`).
- **OBJECTS-6** A document whose `apiVersion` and `kind` name no kind of the input files
  MUST be refused (`input.invalid`). For a kind of another place, such as `Addon`, the
  message says where it belongs.
- **OBJECTS-7** `metadata.name` MUST be a DNS label: 1 to 63 lower-case letters, digits
  and `-`, with a letter or digit at both ends (`input.invalid`).
- **OBJECTS-8** A `KubernetesCluster` and a `StorageCluster` MUST NOT have the same name
  (`input.invalid`), because it gives a DNS domain.

### Labels and selectors

- **OBJECTS-10** Labels MUST follow the syntax of Kubernetes labels (`input.invalid`).
- **OBJECTS-12** Bootwright MUST NOT copy a label of an object to the real thing.
- **OBJECTS-17** A selector that chooses nothing MUST give the note
  `objects.empty-selection` and no error, because the object can come later.

### The extension of an object

- **OBJECTS-34** The extension of an object MUST be the one in its `spec.extension`,
  else that of the object at the path `from` in `servedBy` of its kind. For example, a
  `StoragePool` has that of its cluster. No option, default or guess gives one.
- **OBJECTS-39** The extension MUST have an implementation of the interface that
  `servedBy` names, and for a `StorageObject` one that lists the kind
  (`input.unknown-extension`). The message names the extensions that do.
- **OBJECTS-35** Where others can run the thing, the kind has the field `managed`.

  | `managed` | Who runs it | What Bootwright does |
  | --- | --- | --- |
  | `true`, or absent | Bootwright builds it. | Everything. |
  | `false` | Others. | It only describes the thing. `extension` is optional, except on a `KubernetesCluster`: its add-ons depend on the product. When it names the product, Bootwright calls `validate` and `read`. |
- **OBJECTS-36** Where an add-on names an extension for its target, an object MUST match
  when it has this extension or one whose implementation `extends` it.

### Lists

- **OBJECTS-31** Bootwright MUST compare the entries of a list with `x-key` by key, in
  messages, in the [lock](../lifecycle/build.md#the-lock) and in `capture`. Their order
  has no meaning. A key that stands twice is refused (`input.invalid`).
- **OBJECTS-32** In any other list the order MUST be kept, and the list is compared as
  one value.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `objects.empty-selection` | OBJECTS-17: a note | Nothing, when the object comes later. Else correct its labels or the selector. |
