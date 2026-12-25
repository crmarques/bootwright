# Extensions

- **Area:** `extensions` (rules `EXTENSIONS-n`; no codes of its own)
- **Owns:** What an extension is and holds, how one builds on another, how a product is
  added
- **Related:** [calls](calls.md), [definitions](../api/definitions.md),
  [objects](../api/objects.md), [add-ons](../gitops/addons.md)

## Model

An **extension** teaches Bootwright one product. It brings no kind: every
[kind](../api/kinds.md) is generic, and the extension says how its product fulfils it.
All extensions are part of the build. The [list](../extensions/README.md) has one row
for each.

An object chooses its product with one word. What only this product has is in `config`;
every other field means the same for each product.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: StorageCluster
metadata:
  name: store

spec:
  extension: demo-store          # who builds it

  nodes:                         # the same for every storage product
    - machineRef: store-01
    - machineRef: store-02
    - machineRef: store-03

  networks:
    publicRefs:
      - storage

  config:                        # what only Demo Store has
    release: 7.2.0
```

An object that belongs to another one takes the extension from there: a `StoragePool`
has that of its cluster ([OBJECTS-34](../api/objects.md)).

### The folder

```
extensions/<name>/
  extension.yaml             description, and the words that belong to this product
  README.md                  what an operator must know
  <Interface>/               one folder for each interface that it serves
    implementation.yaml      schemas of `config`, tools, limits, what `read` can compare
    main.py                  one function for each operation
  lib/<file>.py              code that its modules share: `from lib import <file>`
  programs/<file>.py         programs that a step of an add-on can name
  tests/test_<topic>.py
specs/extensions/<name>/     its rules and the table of its codes
```

[Extension](../../apis/core/Extension.yaml) and
[Implementation](../../apis/core/Implementation.yaml) describe the two YAML files. How
the core starts `main.py` is in [calls](calls.md).

### One extension on top of another

A second product of a family costs little. Its `implementation.yaml` says
`extends: <extension>`, and holds only what differs:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Implementation
metadata:
  name: StorageCluster

spec:
  extends: demo-store

  config:
    StorageCluster.spec.config:
      type: object
      additionalProperties: false

      required:
        - license

      properties:
        license:
          type: string
          description: The number of the contract.
```

### Extension or add-on

| Ask | Then it is |
| --- | --- |
| Must the core call it to make a machine, a cluster, a storage object or a Git server? | An extension |
| Is it installed on a cluster or machine that already works? | An [add-on](../gitops/addons.md) |

Some products are both: the add-on installs the product, and the extension lets the
core use it.

## Rules

- **EXTENSIONS-27** The build MUST refuse an extension whose folder does not have the
  name of its descriptor, that has no `README.md`, or that has a folder with a
  `main.py` or `implementation.yaml` whose name is no interface.
- **EXTENSIONS-28** An implementation that `extends` another one MUST take each member
  of `implementation.yaml` that it lacks from that one. A limit of its own
  replaces that of the same operation. Its schema of a `config` place adds to that of
  the other: both hold, and no field is in both. The chain ends at one that extends
  nothing, and never at itself.
- **EXTENSIONS-29** A module of the extended one MUST find its own `lib/` too. When both
  have a file of the same name, that of the extension of the object counts.
- **EXTENSIONS-18** Each code of an extension MUST begin with the name of the extension
  and a period, and MUST be in the table of its spec. `explain --code` shows that row.
  A module can also use a code of the core.
- **EXTENSIONS-30** Two extensions MUST NOT list the same word in `words`. For a product
  whose name is also a plain English word, `words` has only the forms that nobody else
  uses, such as the names of its programs.
- **EXTENSIONS-31** The `README.md` of an extension MUST have the parts of this table.

  | Part | Answers |
  | --- | --- |
  | What it supports | What works, and what does not |
  | What it needs | Rights, routes, settings and state before the first `apply` |
  | Owner mark | Where the mark is, or what proves the ownership instead |
  | Without Bootwright | How to start, renew, upgrade and restore what it leaves (HANDOVER-14) |
  | What `destroy` leaves | What stays, and who removes it |
  | Vendor tools and APIs | Each kind of effect, the tool or API that does it, and a link to the document of the vendor (CALLS-6) |
  | Not proved yet | Each choice that nobody has tried on the real product |

## Adding a product

Take the first row that fits. No row changes the core.

| The product | Do |
| --- | --- |
| Is content for a finished cluster or machine | Write an [add-on](../gitops/addons.md). |
| Differs little from one that is there | Write an extension that `extends` it, with only the operations that differ. |
| Is a new product of a type that the core knows | Write an extension with that interface: first `implementation.yaml` and `validate`, then `read`, `remove` and `create`. |
| Is of a type that the core does not know | Stop. A new interface changes the core and starts with a proposal for its spec. |

It is ready when its tests run every operation against a fake product, also with no
answer, with a thing of others and with a half made one, and when an example with it
passes `validate`.
