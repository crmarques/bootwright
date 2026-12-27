# Definitions

- **Area:** `definitions` (rules `DEFINITIONS-n`; no codes of its own)
- **Owns:** The language of the files that define kinds, interfaces, extensions and
  add-ons: keywords, references between objects, paths
- **Related:** [objects](objects.md), [environment](environment.md),
  [extensions](../core/extensions.md), [input](../lifecycle/input.md)

## Model

A definition is data. From it the core learns which fields exist, which ones name other
objects, which value an absent field takes, and what a product adds. So a new field
needs no code in the core.

| File | Kind | Defines |
| --- | --- | --- |
| `apis/core/<Kind>.yaml` | `KindDefinition` | One kind |
| `apis/core/common.yaml` | None, only `$defs` | Shapes that several kinds share |
| `apis/core/interfaces/<Interface>.yaml` | `InterfaceDefinition` | The operations of one interface, with inputs and outputs |
| `extensions/<name>/extension.yaml` | `Extension` | One extension |
| `extensions/<name>/<Interface>/implementation.yaml` | `Implementation` | What it has for one interface, with the schemas of `config` |
| `addons/<name>/addon.yaml` | `Addon` | One add-on |

A `KindDefinition` gives the format of each of them, also its own. The meaning of
each field stands there as `description`.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: KindDefinition
metadata:
  name: StoragePool

spec:
  description: One pool.
  location: input
  built: always                  # each object is a unit of work

  servedBy:                      # the extension is that of its cluster
    - interface: StorageObject
      from: clusterRef

  schema:                        # of `spec`
    type: object
    additionalProperties: false

    required:
      - clusterRef

    properties:
      clusterRef:
        type: string
        description: The storage cluster.
        x-ref: StorageCluster

      config:
        type: object
        description: What only this product has.
        x-config: true
```

### Keywords of JSON Schema

A schema is a JSON Schema 2020-12 with only these keywords. The core has its own
small validator for them.

| Keyword | Meaning here |
| --- | --- |
| `type` | One of `object`, `array`, `string`, `integer`, `boolean`. |
| `description` | For people. `bootwright explain --kind` shows it. |
| `default` | The value of an absent field ([defaults](environment.md#how-defaults-are-filled-in)). |
| `enum`, `const` | The allowed values, or the only one. |
| `properties`, `required` | The fields of an object, and those that must be there. |
| `additionalProperties` | What any other field is: `false`, a schema for the values of a map, or `true` for content that Bootwright passes on unchanged. |
| `dependentRequired` | Per field, the fields that must be there with it. |
| `minProperties`, `maxProperties` | The number of fields. |
| `items`, `minItems`, `maxItems`, `uniqueItems` | The entries of a list, their number, and that no two are equal. |
| `minimum`, `maximum` | The range of an integer. |
| `pattern` | A regular expression in the syntax of RE2 that must match somewhere in the text. `^` and `$` make it cover the whole. |
| `allOf`, `anyOf`, `oneOf` | Every, at least one, or exactly one of the schemas fits. |
| `if`, `then`, `else` | The second or third schema counts, as the first one fits or not. |
| `$ref`, `$defs` | A shape of `common.yaml`: `common.yaml#/$defs/<name>`, and inside that file `#/$defs/<name>`. A keyword beside `$ref` wins over the same one of the shape. |

In place of a schema, `true` fits every value and `false` none. So
`properties: {nics: false}` in a `then` says that `nics` must be absent.

### Keywords of Bootwright

| Keyword | Value | What it checks | What else it does |
| --- | --- | --- | --- |
| `x-ref` | A kind, or `.kind` | The text is the name of an object (DEFINITIONS-30). | **Order:** a unit waits for the object. **Lock:** an object that only describes something is a part of the input of the unit (BUILD-7). |
| `x-ref-entry` | A path, or a list of paths | The text is the key of a list entry (DEFINITIONS-31). | Nothing. |
| `x-secret` | A list of Secret types | Beside `x-ref: Secret`: the named Secret has one of these types. | On an output of an interface: the value is secret, has this one type, and goes to the keyring. |
| `x-key` | A field, or a list of fields | Two entries never have the same key. | **Lock and capture:** entries are compared by key, and their order has no meaning. |
| `x-config` | `true` | The value fits the schema that the extension gives for this place (DEFINITIONS-5). | Nothing. |
| `x-explicit` | `true` | `spec.defaults` of the `Environment` holds neither this field nor one below it. | **Defaults:** only the `default` of the definition fills it. |
| `x-order` | `false` | Nothing. | **Order:** the `x-ref` beside it makes no unit wait. |
| `x-exclusive` | `true` | Nothing. | **Order:** units whose `x-ref` beside it names the same object run one after the other, also units of different kinds (BUILD-10). |
| `x-capability-on` | The name of a reference field beside it | Each text of the list is a capability that an add-on `delivers` on the object of that field. | **Order:** the unit waits for these add-ons there. |
| `x-address-range` | The names of two fields beside it: an `x-ref` to a `Network`, and a boolean | Only in an input of an add-on. The text is a range of addresses that fits the named Network ([networks](../infra/networks.md#ranges-that-an-add-on-gives-out)). The boolean says that clusters share the range. | Nothing. |
| `x-optional` | `true` | Only on an input or output of an interface: it can be absent. | Nothing. |
| `x-message` | A text | Nothing. | The message when a value does not fit the schema that holds it (DEFINITIONS-32). |

A field is **beside** a value when the same innermost object holds both. For a text in
a plain list, that is the object with the list: in `kind: Machine, names: [store-01]`
the field `kind` is beside `store-01`.

### Paths

| Path | Example | Used in |
| --- | --- | --- |
| Of a value in one object | `spec.nodes[name=store-01].role`, or by position `spec.nodes[0].role` | Messages, records and `declared` of `read` |
| Of a place in a kind | `MachineProvider.spec.networkAttachments[].config`: `[]` stands for every entry of a list or map | `config` and `reads` of an implementation |
| Of a reference, below `spec` | `clusterRef`, `hardware.hostRef.providerRef`: each reference leads into the named object | `from` of `servedBy` |

A key of several fields is written `[role=worker,across=host]`.

## Rules

### Content of a definition

- **DEFINITIONS-1** The core MUST read, default, validate, order and show every object,
  its `config` included, from definitions alone.
- **DEFINITIONS-29** The build MUST refuse a definition with a keyword outside the two
  tables, or with a `$ref`, a kind, an interface or a path that leads nowhere. A test
  loads every shipped definition.
- **DEFINITIONS-2** Every object in the `properties` of a schema MUST say
  `additionalProperties`, or be marked `x-config`. `true` is only for a document in a
  format of others.
- **DEFINITIONS-3** Every field that holds the name of an object or entry MUST carry
  `x-ref` or `x-ref-entry`. The exceptions are the inputs of an `AddonBinding` whose
  kind the add-on declares ([bindings](../gitops/bindings.md)).
- **DEFINITIONS-4** Every field MUST have a `description`. One that names a Secret MUST
  list the accepted types.
- **DEFINITIONS-6** A definition MUST hold each check that these keywords can say.
  `validate` of an implementation and the rules of the core files are for the rest.
- **DEFINITIONS-10** A field MUST be native only when two products would understand it
  in the same way. Any other field is in the `config` of its extension.
- **DEFINITIONS-33** When one field decides which others belong to an object, the
  schema MUST say so with `if`, `then` and `else`, where `false` marks what does not
  belong. Such an `if` MUST name only fields that `spec.defaults` cannot fill: marked
  `x-explicit`, or inside a list.
- **DEFINITIONS-8** `facts` MUST list every value that another object or an add-on can
  read from the object beside its fields. A fact is never secret. The provider of a
  virtual machine also gets `kubeconfig` there, the path of a private file.

### References

- **DEFINITIONS-30** The value of a field with `x-ref: <Kind>` MUST be the
  `metadata.name` of a declared object of this kind. With `x-ref: .kind` the field
  `kind` beside it gives the kind. Else the input is refused
  (`input.unknown-reference`). An absent value names nothing and is no error.
- **DEFINITIONS-31** The value of a field with `x-ref-entry` MUST be the key of an
  entry in one of the lists that its paths lead to, else the input is refused
  (`input.unknown-reference`). A path is `<object>:<list>`.

  | `<object>` | Leads to | Example |
  | --- | --- | --- |
  | `self` | This object | `self:network.addresses` |
  | `Environment` | The `Environment` | `Environment:sites` |
  | `<field>` | The object that the reference at this path below `spec` names | `hardware.hostRef:nics` |
  | `.<field>` | The object that the reference beside the value names | `.serverRef:endpoints` |

  `<list>` is the path below `spec` of that object, also through its `config`, to a
  list with `x-key`. It is read after the defaults are filled in.
- **DEFINITIONS-34** The key of an entry MUST be the value of its `x-key` field. With
  several fields it is their values in the order of `x-key`, joined by a period,
  without those that are absent. For example, the fields `type: gateway` and
  `id: default` give `gateway.default`.
- **DEFINITIONS-39** In the schema of a value input of an add-on, `x-ref` MUST count as
  in a kind, for each value that a binding gives. An add-on is refused when such a
  schema has `x-ref: Secret`, a keyword that only counts in the schema of a kind, or a
  `default` that names an object or a range of addresses.
- **DEFINITIONS-35** When the reference of an `<object>` or the `<list>` is absent, this
  path gives no entry. When the reference names nothing, only that is reported.

### Checks

- **DEFINITIONS-5** A value marked `x-config` MUST be checked with the schema that the
  extension of the object ([OBJECTS-34](objects.md)) gives for the kind and place.
  When it gives none, only an empty `config` is accepted (`input.invalid`).
- **DEFINITIONS-27** An absent `config` counts as an empty one. So a field that the
  schema of the extension requires is also missing when the object has no `config`.
- **DEFINITIONS-36** `type` MUST be compared with what the file says, without any
  conversion: `"3"` is no integer, and `3` is no text.
- **DEFINITIONS-37** When an object lacks a field of `required`, only this MUST be
  reported for the object itself, not what its `if`, `allOf`, `anyOf`, `oneOf` and
  `dependentRequired` say. So one mistake gives one message.
- **DEFINITIONS-32** A finding MUST name the path of the field that does not fit, or
  that is missing. Its text is the `x-message` of the nearest schema around the failed
  keyword, up to the kind. Without one, the validator says what it expected, and for a
  `pattern` it shows the `description` beside it.
- **DEFINITIONS-38** An output without `x-optional` MUST be in every result with
  `ok: true`, for `read` only with the answer `present`. Else the call failed
  (CALLS-15).

## Fields

[KindDefinition](../../apis/core/KindDefinition.yaml),
[InterfaceDefinition](../../apis/core/InterfaceDefinition.yaml),
[Extension](../../apis/core/Extension.yaml),
[Implementation](../../apis/core/Implementation.yaml) and
[Addon](../../apis/core/Addon.yaml).
