# Objects

- **Area:** `objects` (rules `OBJECTS-n`, codes `objects.*`)
- **Owns:** Object envelope, identity, labels, selectors, references, defaults and
  change classes
- **Related:** [kinds](kinds.md), [environment](environment.md),
  [input](../lifecycle/input.md), [plan](../lifecycle/plan.md)

## Model

| Concept | What it is |
| --- | --- |
| object | One declared API object: a kind and a name. |
| envelope | The four top-level fields of every object: `apiVersion`, `kind`, `metadata`, `spec`. |
| name | `metadata.name`. Unique within its kind in one environment; the two cluster kinds share one set of names. |
| label | A key and a value in `metadata.labels`. A selector reads them. |
| selector | `matchLabels` and `matchExpressions`. It chooses objects of one kind by their labels. |
| target set | `kind` and exactly one of `names` or `selector`. A field uses it to choose several objects. |
| object reference | A field that names one object (`...Ref`) or several (`...Refs`). The field fixes the kind. |
| entry reference | A `...Ref` field that names an entry of a list keyed by `name` or a documented native key (such as a Ceph service), in the same object or in the object that a sibling reference names. Its field table names the list. |
| default | The value that a field takes when the object does not declare it. |
| change class | What a change of a field does after its object exists: `live`, `immutable` or `initial`. |

`metadata` has only `name` and `labels`. There is no `status` and no
`namespace`: what Bootwright observes is in its records, and `get` and
`status` show it ([state](../lifecycle/state.md)).

A reference holds names only, never a kind. The `names` of a target set are
object references too. References to package inputs, exported outputs and named steps also use
`Ref`. Other literal values never end in `Ref`. The input maps of an `AddonBinding`
(`spec.inputs.objects` and `spec.inputs.secrets`) are the one exception to
the suffix: the key is the package's input name and the value is a name
([bindings](../gitops/bindings.md)). A binding names its add-on by
`spec.addon.name` and `spec.addon.version`, which the catalog resolves.

No object holds a secret value. A field that needs one names a `Secret`
object, and its field table states the Secret types that it accepts
([secrets](../trust/secrets.md)).

The [cluster](../../examples/cloud-platform/input-files/clusters/ocp-east/cluster.yaml)
`ocp-east` carries two labels. The binding `data-foundation` selects it by
`role`. The first block shows only the cluster metadata.

```yaml
metadata:
  name: ocp-east

  labels:
    role: workload
    location: east
```

```yaml
# excerpt of examples/cloud-platform/input-files/addon-bindings/data-foundation.yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: data-foundation

spec:
  addon:
    name: fdf-external-ceph
    version: 0.1.3

  targets:
    kind: OpenShiftCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values:
            - workload
            - hub

  gitOps:
    repositoryRef: infra-basic

  inputs:
    objects:
      storageCluster: ceph-stretch
```

Where objects live:

| Place | Holds | Written by |
| --- | --- | --- |
| `blueprint` | Every input file: every kind except `Addon`, `AddonContent`, `ReleasePath` and `SessionAccessPolicy`. | The operator. |
| catalog | `Addon` (the `addon.yaml` inside its package), and artifacts. | The author of a package; the operator adds it. |
| GitOps repository | `AddonContent` (`metadata.yaml`), [`ReleasePath`](../gitops/versions.md), step folders, Application files. | Bootwright seeds content. Operators maintain it and supply release paths. |
| keyring | The values of `Secret` objects, and produced values. | The operator, Bootwright, vendor tools. |
| controller host | `SessionAccessPolicy`. | The host's administrator. |

## Rules

### Strict input

- **OBJECTS-1** Bootwright MUST refuse an input file that holds a field that
  its kind does not admit, before any change
  ([`input.invalid`](../lifecycle/input.md)).
- **OBJECTS-2** If an input file holds a duplicate key, a value of the wrong
  type, or no value for a required field, Bootwright MUST refuse it before any
  change (`input.invalid`).
- **OBJECTS-3** If an input file uses a YAML anchor, alias, merge key or
  custom tag, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-4** If an input file holds more than one object, Bootwright MUST
  refuse it, unless every object in it is a `Secret` (`input.invalid`).
- **OBJECTS-5** If two objects have the same kind and name, Bootwright MUST
  refuse the input with a message that names both files (`input.invalid`).
- **OBJECTS-6** If an object names an `apiVersion` other than
  `bootwright.io/v1alpha1`, or a kind that does not exist, Bootwright MUST
  refuse it (`input.invalid`).

Bootwright never converts a value: a quoted `"3"` is a string, and `yes` is
not a boolean. A file never wins over another file, so the order of files
decides nothing.

### Names

- **OBJECTS-7** If `metadata.name` is not a DNS label (1 to 63 characters:
  lower-case letters, digits and `-`, starting and ending with a letter or a
  digit), Bootwright MUST refuse the object (`input.invalid`).
- **OBJECTS-8** If an `OpenShiftCluster` and a `CephCluster` have the same
  name, Bootwright MUST refuse the input (`input.invalid`).
- **OBJECTS-9** When the name of a declared object changes, Bootwright MUST
  plan the object under the new name as a new object.

The two cluster kinds share the folder of a cluster in `blueprint`, the DNS
domain of a cluster and the `--name` of cluster commands. So a rename gives a
new object and an undeclared one. `apply` creates the new one and reports the
old one with its `destroy` command ([apply](../lifecycle/apply.md)). A kind
whose name becomes a native identifier may narrow the grammar further; its
file says so.

### Labels

- **OBJECTS-10** If a label key or value breaks the Kubernetes label syntax,
  Bootwright MUST refuse the object (`input.invalid`).
- **OBJECTS-11** If an input file declares a label key with the prefix
  `bootwright.io/`, or with a prefix that ends in `.bootwright.io/`,
  Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-12** Bootwright MUST NOT turn a label of an object into a node
  label, a cephadm host label or a label of any other native object.

Node labels and Ceph host labels have their own fields in the files that own
those kinds.

### Selectors and target sets

- **OBJECTS-13** If a selector has no entry in `matchLabels` and no entry in
  `matchExpressions`, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-14** If an expression with `In` or `NotIn` has no `values`, or an
  expression with `Exists` or `DoesNotExist` has `values`, Bootwright MUST
  refuse it (`input.invalid`).
- **OBJECTS-15** Bootwright MUST select an object only when it matches every
  entry of `matchLabels` and every expression of `matchExpressions`.
- **OBJECTS-16** Bootwright MUST resolve a selector against the objects of
  the target kind and their labels at the commit of `blueprint` that the
  command reads.
- **OBJECTS-17** When a selector of an object selects nothing, Bootwright
  MUST report `objects.empty-selection` and MUST NOT refuse the input.
- **OBJECTS-18** If a target set holds both `names` and `selector`, or
  neither, Bootwright MUST refuse it (`input.invalid`).
- **OBJECTS-19** If a target set names a `kind` that its field does not
  admit, Bootwright MUST refuse it (`input.invalid`).

An empty selection is not an error, because the matching object may come in a
later commit. A selector is resolved again in every plan, so a new matching
object is selected at the next `apply` (PLAN-1 pins the commit). What happens
to an add-on run whose target leaves a selection is owned by
[bindings](../gitops/bindings.md). Where a field fixes the kind (for example
`Fleet.spec.members`), its target set has no `kind`.

### References

- **OBJECTS-20** Bootwright MUST resolve an object reference by the exact
  name, among the objects of the kind that the field fixes.
- **OBJECTS-21** If an object reference names no object of that kind,
  Bootwright MUST refuse the input before any change
  ([`input.unknown-reference`](../lifecycle/input.md)).
- **OBJECTS-22** If an entry reference names no entry of the list that its
  field table names, Bootwright MUST refuse the input before any change
  (`input.unknown-reference`).
- **OBJECTS-23** If a `Refs` list holds one name twice, or the `names` of a
  target set are empty or hold one name twice, Bootwright MUST refuse it
  (`input.invalid`).

A field that names a Secret of a type it does not accept is refused by
[secrets](../trust/secrets.md). A reference may also order work, for example
a Machine after its provider. [plan](../lifecycle/plan.md) owns where an
order comes from.

### Collections

- **OBJECTS-31** Bootwright MUST compare independently owned members by
  stable key in differences, request fingerprints and immutable identities.
  A reorder alone has no effect. Reject duplicate keys and
  distinguish an addition from a replacement. Omitting an owned member
  preserves it until its domain permits explicit retirement.
- **OBJECTS-32** Bootwright MUST preserve execution or precedence order
  for flows, release paths, overrides, resolvers and any other list whose
  field contract assigns meaning to its order. A set of allowed destinations
  has no implicit first choice.

### Defaults

- **OBJECTS-24** When an object omits a field, Bootwright MUST take its value
  from the `spec.defaults` entry of the `Environment` for that kind, else from
  the default of the field table. A value that the object declares always
  wins.
- **OBJECTS-25** Bootwright MUST NOT write a default into an input file.
- **OBJECTS-26** Bootwright MUST NOT take from a default a value that has a
  sensitive effect, such as an erase of a disk or an exception to TLS
  verification. Keep the repository, engine, destination and rights
  of each GitOps grant together on the binding. Declare delivery choices,
  non-default sources and sensitive placements where they take effect.
  Reject a default for a field restricted to explicit values even when
  the default is null. Recheck resolved changes against recorded scope
  when planning, including selector expansion.
- **OBJECTS-27** Bootwright MUST NOT give `metadata.name` or
  `metadata.labels` a default.

The effective object is the object with every default filled in. Bootwright
plans from it, and `validate --effective` prints it
([input](../lifecycle/input.md)). A value with a sensitive effect is always
declared on the object itself, so a person sees it where it acts.

### Change classes

Every field has one change class, stated in its field table. A table may
state one class for the whole kind and name the exceptions. A change class
matters only after the object's native object exists: the first creation uses
every current value.

| Class | After the object exists, a changed value... |
| --- | --- |
| `live` | is applied by the next `apply` to the native object, in place. |
| `immutable` | blocks the object. The operator destroys it and applies again. |
| `initial` | is a note. Bootwright uses it the next time it creates the thing: an install, or the first write to Git. |

- **OBJECTS-28** Bootwright MUST give a changed field the change class that
  its field table states.

What a plan does with a changed field is owned by
[plan](../lifecycle/plan.md). `metadata.labels` is `live`: a new label
changes what selectors select at the next `apply`. An object that
`blueprint` stops declaring is not a change: `apply` never removes it
(APPLY-1).

### Where objects live

- **OBJECTS-29** Bootwright MUST read each kind only from its place in the
  table of the [Model](#model).
- **OBJECTS-30** If an `Addon`, an `AddonContent`, a `ReleasePath` or a `SessionAccessPolicy`
  appears in `blueprint`, Bootwright MUST refuse it with a message that names
  the place where it belongs (`input.invalid`).

So a commit to a Git repository can never grant a session on a machine, and
an input file can never change what a package does.

## Scenarios

### OBJECTS-S1 An input file with an unknown field

Proves: OBJECTS-1.

- Given `clusters/ocp-east/cluster.yaml` declares `spec.relase`, a typing
  error for `spec.release`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `input.invalid`, naming the file and the field
- And nothing changes on any native object

### OBJECTS-S2 A selector that selects nothing yet

Proves: OBJECTS-16, OBJECTS-17.

- Given a binding whose target set selects `OpenShiftCluster` objects with
  `location: north`, and no cluster carries that label
- When the operator runs `bootwright apply`
- Then the plan shows the note `objects.empty-selection` for the binding
- And every other object is applied
- When a later commit adds a cluster with `location: north`
- Then the next `apply` selects that cluster

### OBJECTS-S3 An empty selector

Proves: OBJECTS-13.

- Given the binding `platform-apps` declares `targets.selector: {}`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` at that field

### OBJECTS-S4 A renamed object

Proves: OBJECTS-9.

- Given the pool `rbd` of `ceph-stretch` exists, and a commit renames the
  `CephPool` to `rbd-main`
- When the operator runs `bootwright apply`
- Then the plan creates the pool `rbd-main`
- And it reports `rbd` as undeclared, with its `destroy` command

### OBJECTS-S5 An add-on descriptor in `blueprint`

Proves: OBJECTS-30.

- Given a file in `blueprint` declares an object of kind `Addon`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid`
- And the message says that an `Addon` lives in a package in the catalog

### OBJECTS-S6 Invalid documents

Proves: OBJECTS-2, OBJECTS-3, OBJECTS-4, OBJECTS-5, OBJECTS-6.

Start with a valid Machine. Independently repeat a key, introduce an
alias, append another Machine document or change the API version.
Each validation refuses the file with `input.invalid`. Moving the
duplicate object into a second file names both sources. Two distinct
Secret documents in one file pass this check.

### OBJECTS-S7 Reference boundaries

Proves: OBJECTS-20, OBJECTS-21, OBJECTS-22, OBJECTS-23.

Remove the referenced BareMetalHost while keeping a Machine of the same
name. Validation reports `input.unknown-reference` at `spec.hardware.hostRef`.
Restoring the host resolves it. A missing provider attachment reports the
same code at the NIC reference. Repeating a name in a binding's target set
instead yields `input.invalid`.

### OBJECTS-S8 Equivalent intent

Proves: OBJECTS-31, OBJECTS-32, MACHINES-26, CEPH-70, OPENSHIFT-47.

- Given recorded disks, Ceph services and an inherited internal API endpoint
- When lists are reordered and the same endpoint and source are written explicitly
- Then the plan preserves request and immutable digests and reports no field change
- And a different endpoint address still changes the immutable identity

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `objects.empty-selection` | note | OBJECTS-17 | Nothing, when the matching object comes later. Otherwise correct the labels of the objects or the selector. |

## Fields

### Envelope

Every kind has these fields. `apiVersion`, `kind` and `metadata.name` name
the object and have no change class: another value declares another object
(OBJECTS-9).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `apiVersion` | string | yes | | | Always `bootwright.io/v1alpha1`. |
| `kind` | string | yes | | | One of the kinds in [kinds](kinds.md). |
| `metadata.name` | string | yes | | | A DNS label of 1 to 63 characters. Unique within its kind in the environment; `OpenShiftCluster` and `CephCluster` share one set of names. |
| `metadata.labels` | map of string to string | no | none | live | Labels in the Kubernetes syntax. A key is an optional prefix (a DNS subdomain of at most 253 characters) and `/`, then a name of at most 63 characters. A value has at most 63 characters and may be empty. The prefix `bootwright.io/` and every prefix that ends in `.bootwright.io/` are reserved. |
| `spec` | object | yes | | | The fields of the kind, in the file that owns it. |

### Target set

A field that holds a target set states its own change class and the kinds
that it admits. Every field below takes that class.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `kind` | string | yes, unless the field fixes the kind | | | The kind of the objects that the target set chooses. |
| `names` | list of strings | one of `names` or `selector` | | | The names of the chosen objects. Not empty. Each name exists and appears once. |
| `selector` | object | one of `names` or `selector` | | | Chooses objects of `kind` by their labels. Not empty. |
| `selector.matchLabels` | map of string to string | no | | | An object matches when it carries each key with the same value. |
| `selector.matchExpressions` | list | no | | | An object matches when it matches every expression. |
| `selector.matchExpressions[].key` | string | yes | | | A label key. |
| `selector.matchExpressions[].operator` | `In`, `NotIn`, `Exists`, `DoesNotExist` | yes | | | `In`: the label's value is in `values`. `NotIn`: the object has no such label, or its value is not in `values`. `Exists`: the object has the label. `DoesNotExist`: it has not. |
| `selector.matchExpressions[].values` | list of strings | with `In` and `NotIn` | | | The values to compare. Not empty with `In` and `NotIn`. Absent with `Exists` and `DoesNotExist`. |
