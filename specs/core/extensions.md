# Extensions

- **Area:** `extensions` (rules `EXTENSIONS-n`, codes `extensions.*`)
- **Owns:** The extension package, its folder, its place on the controller, its
  versions, trust, and the move to another repository
- **Related:** [interfaces](interfaces.md), [protocol](protocol.md),
  [definitions](../api/definitions.md), [packages](../gitops/packages.md)

## Model

An **extension** is a versioned package that teaches Bootwright one product.
It brings no kind: every [kind](../api/kinds.md) is native and generic. An
extension says how one product fulfils it. Three things follow from that:

- **An object names its extension in one field.** `extension: demo-rack` in a
  `MachineProvider` is all that selects it. Nothing is listed anywhere else.
- **`managed: false` describes what others run.** Such a `Registry` has only a
  `url`. It may still name its product in `extension`.
- **`config` holds what only this product has.** Everything outside of `config`
  means the same for every product.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: StorageCluster
metadata:
  name: store

spec:
  extension: demo-store      # who builds it

  nodes:                     # the same for every storage product
    - machineRef: store-01
    - machineRef: store-02
    - machineRef: store-03

  networks:
    publicRefs:
      - storage

  config:                    # what only Demo Store has
    release: 7.2.0
```

An object that belongs to another one inherits: a `Machine` takes the extension
of its provider, a `StoragePool` that of its cluster
([objects](../api/objects.md)).

| An extension holds | For |
| --- | --- |
| One implementation per [interface](interfaces.md) that it fulfils | The core, which calls its operations |
| The schemas of `config`, and the types of `StorageResource` | `validate`, `schema` and `extension show` |
| Its rights, client tools and limits | The operator who accepts it, and the runner |

An extension and an [add-on](../gitops/packages.md) are both **packages**: one
`tar.gz` archive with one descriptor, kept in the [catalog](../trust/trust.md).
An add-on is content for a target. It is never part of an extension.

### The folder

One folder is one extension, and can become one repository. Each folder with
the name of an interface is one implementation.

```
extensions/<name>/
  extension.yaml               the descriptor
  README.md                    what it supports, its limits, the rights it needs,
                               how to recover it, what a removal leaves
  <Interface>/                 for example MachineProvider/ or Registry/
    implementation.yaml        features, rights, config schemas, tools, limits
    <operation>.yaml           one playbook per operation, or
    bin/<os>-<arch>/<Interface>  one program per platform for all operations
  shared/                      the Ansible collection of the extension (EXTENSIONS-22), with the
                               data that its implementations share
  python/                      Python wheels that its modules import, with their hashes
  specs/                       rules, scenarios and diagnostics of this product
  examples/                    input files that use it
  tests/                       conformance.yaml (HARNESS-9) and unit tests; not in the archive
```

### Commands

| Command | Does |
| --- | --- |
| `bootwright extension list [--for <Kind>]` | Shows each extension with its active version, what it serves and who accepted it. |
| `bootwright extension show --name <name>` | Shows its README, its rights, the kinds that it serves and the fields of each `config`. |
| `bootwright extension check --from-dir <folder>` | For authors: checks the folder and runs its conformance cases. |
| `bootwright extension add --from-dir <folder>` or `--from-file <archive>` | Shows its rights, asks once, and makes this version the active one. |
| `bootwright extension export --name <name>` | Writes the archive, for a controller without a network. |
| `bootwright extension delete --name <name> --version <version>` | Removes a version that nothing names any more. |

The extensions of the build are there from the start, so most operators need
only `list` and `show`.

### The descriptor

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Extension
metadata:
  name: demo-store

spec:
  version: 1.0.0
  description: Demo Store clusters with their volumes.
  protocol: 1

  words:
    - demostore
    - democtl
```

What it contributes are the folders beside it. The descriptor does not
repeat them. `words` are the product words that the core may not use
(ARCHITECTURE-22). The name of an open format that a kind takes, such as
NMState, is not one. For a product whose name is also a plain English word,
list the forms that only the product has, for example the names of its
programs.

### Where extensions are kept

| Place | Holds |
| --- | --- |
| `extensions/<name>/` in this repository, or any other repository | The source. |
| `extensions/bundle.yaml` in this repository | The extensions that a build ships: name, version, and either a local folder or an `https` URL with the SHA-256 of EXTENSIONS-8 and the `words`. |
| `/var/lib/bootwright/catalog/extensions/<name>/<version>.tar.gz` | The archive, as it was added. |
| `/var/lib/bootwright/catalog/extensions/<name>/<version>.json` | Its entry: SHA-256, size, origin, time, whether the build ships it or who accepted it, whether it is the active version, and whether a step here used it. |
| `/var/lib/bootwright/catalog/trees/<sha256>/` | The unpacked archive: owned by root, read-only. Bootwright can delete it and make it again. |
| `spec.extension` of an object in `blueprint` | The name of the extension. Never a version. |
| Records of the context | The version and SHA-256 that each step used. |

## Rules

### Use

- **EXTENSIONS-1** Bootwright MUST take the support for an object only from the
  extension that the object names or inherits (OBJECTS-34), and a gate only from
  the one that its add-on names. It MUST refuse a name without an active version
  in the catalog with `extensions.not-in-catalog`, and an extension that does
  not serve the kind with `interfaces.unsupported`. Both messages list the
  extensions of the catalog that serve it. An object that a restore brought is
  blocked instead (STATE-109). Bootwright never picks one by itself.
- **EXTENSIONS-2** For each name, the catalog of a controller MUST have
  at most one **active version**: the one that an operator added last, else the
  one that the build ships. Adding a version that the catalog holds already
  makes it the active one again, without a new acceptance. A new build changes
  the active version only where the build shipped the old one, and `extension
  list` marks a name whose added version hides a newer one of the build. A
  restore follows STATE-56.
- **EXTENSIONS-21** Bootwright MUST load each extension that a used one
  `requires`, in its active version. When that is not in the required range,
  the input is refused (`extensions.not-in-catalog`).
- **EXTENSIONS-3** Among the active versions, each client tool and each name
  of a confirmation MUST have one owner. Bootwright MUST refuse to add an
  extension that would give one a second owner, with `extensions.conflict`,
  and name both. An extension that needs the tool of another one names it in
  `requires`. Where a version that `controller install` or a restore brings
  would be the second owner, it does not become active, and the command names
  both. The version of that name that was active stays so. Where there was
  none, the name has none until the conflict ends: `extension delete` removes
  the other owner, or a version without the conflict is added.
- **EXTENSIONS-4** Bootwright MUST load a bundled extension from the catalog
  in the same way as any other. No code path tests whether the build ships
  an extension, except the consent of TRUST-54 and EXTENSIONS-12.
- **EXTENSIONS-5** Every context of a controller MUST use the active version.
  An operation pins it when it is approved, so a version that is added
  meanwhile changes nothing in it. The plan names each extension that it uses
  with version and SHA-256, and each record names those that its step used.

An input file names no version. The version of an extension only changes how
Bootwright works, like the version of Bootwright itself, and never what is
installed: that is a field of the object. So two controllers can work on one
`blueprint` with different versions. Their plans and records show it, and
a field that the older one does not know is refused there.

### Package

- **EXTENSIONS-6** When an operator adds an extension, Bootwright MUST refuse
  it with `extensions.invalid` and the reason of the first row that holds.

  | Reason | Condition |
  | --- | --- |
  | `content` | It holds a link, an unsafe path or a Python bytecode cache, passes a limit of TRUST-51, or is an archive with a file that packing leaves out (EXTENSIONS-23). |
  | `descriptor` | `extension.yaml` is not one valid `Extension`, or `README.md` is missing. |
  | `identity` | The name is `core`, or with `--from-dir` the folder has another name than the extension. |
  | `protocol` | This build does not speak its `protocol`. |
  | `definition` | An `Implementation` or a diagnostic table is invalid ([definitions](../api/definitions.md), EXTENSIONS-18), or it holds a `KindDefinition`. |
  | `interface` | A folder has the name of no interface that an extension can fulfil, or its implementation names an unknown feature, or a version of the interface that this build does not speak. |
  | `platform` | An operation has neither a playbook nor a program for the platform of the controller: a required one, an optional one that `features` lists, or one that `extends` names as its own. |
  | `requires` | A required extension is not in the catalog in that range, or the requirements form a cycle. |

- **EXTENSIONS-7** Adding or loading an extension MUST run no code of it. All
  that the core needs to validate and plan is in its YAML files, except the
  pure operations `validate` and `plan` ([protocol](protocol.md)). Only the
  operator's `extension check` runs its conformance cases: against
  fakes and as the calling account, without root, the keyring and the store.
  Each call gets only the rights that its descriptor states, so a missing one
  is found there. An operation with the right `root` does not run, and the
  result names it. The command refuses to run as root (`cli.usage`).
- **EXTENSIONS-8** Packing a folder MUST give the same `tar` stream for the
  same names, contents and modes on any controller. The identity of an
  extension, its **SHA-256**, is that of this stream, not of the compressed
  archive: compression differs between versions of a tool. Bootwright packs the
  files of an archive again to compute it. Other content under a known name and
  version is refused.
- **EXTENSIONS-23** Packing an extension leaves out `tests/`. An archive that
  holds it MUST be refused, because its identity would not show it. Packing an
  add-on leaves out nothing.
- **EXTENSIONS-24** The specs of an extension MUST hold at least one table
  `Effect | Vendor tool or resource | Vendor document`. It names each kind of
  effect that the extension has on a product, the documented tool, command or
  resource that does it (ARCHITECTURE-1), and a link to the document of the
  vendor. Where the vendor documents no tool for an effect, the second cell
  begins with `Own:` and names the rule or decision that allows it. Reading an
  answer back is no effect.
- **EXTENSIONS-25** The spec of an extension MUST have a part `## Without
  Bootwright` with the table of PRODUCT-20: one row for each thing that stays
  running, and no empty cell. An extension that leaves nothing running says
  `Nothing stays running.` instead.

  ```
  | Stays running | Start and stop | Renew | Upgrade | Restore |
  | --- | --- | --- | --- | --- |
  ```
- **EXTENSIONS-19** Bootwright MUST write the entry of a package last. Only an
  entry makes a package exist: an archive or a tree without one is a leftover
  (STATE-87). Before a command runs the first code from a tree, also a pure
  operation, it compares the tree with the archive, and makes it again when
  they differ.
- **EXTENSIONS-9** Bootwright MUST NOT download an extension during an
  operation. The operator adds it to the catalog before.
- **EXTENSIONS-18** Each diagnostic code of an extension MUST start with the
  name of the extension. Its [table](../cli/output.md) is in the extension's
  `specs/`, and `explain` reads it there.

### Change of version

- **EXTENSIONS-10** A new version of an extension MUST NOT by itself change
  the request of a `done` step of an object. Only a changed field of the object
  does. A field that the recorded request lacks and that the object does not
  declare, such as a new field with a default, counts as equal. When the new
  version returns other step names for an unchanged object, the object is
  blocked (`extensions.state-unreadable`). The identity of an add-on stays part
  of its own steps' requests ([PLAN-8](../lifecycle/plan.md)).
- **EXTENSIONS-11** `operation resume` MUST continue with the version that its
  operation pinned. An `apply`, a removal included, uses the active version,
  also for the unfinished steps that it continues. When that version cannot
  read the recorded state of a step (`readsState` of its implementation),
  Bootwright MUST block the object with `extensions.state-unreadable` and name
  a version that can.
- **EXTENSIONS-17** Bootwright MUST refuse to delete a version from the catalog
  while a record or an unfinished operation of any context names it, while it is
  the active version of an extension that an object of a context names, or
  while its operation `leftovers` finds something other than an empty
  folder on the controller host or does not answer (`destroy.in-use`). The
  deletion removes such a folder after the proof of CONTROLLER-29. That
  operation runs only for a version whose entry says that a step here used it:
  any other left nothing, and its code never runs.
- **EXTENSIONS-20** The `leftovers` of a revoked version does not run
  (TRUST-55). Before `extension delete` or `controller uninstall`
  removes that version, it MUST say that it cannot check what the version left
  on this host, and get the acceptance of that as a `data-loss` effect.

### Trust

- **EXTENSIONS-12** The code of an extension runs on the controller. So
  `extension add` of an identity that the build does not ship MUST show its
  name, version, SHA-256, what it serves, its `rights` per interface
  (PROTOCOL-12) and what it `requires`, and MUST get the acceptance of TRUST-54
  for exactly that. The rights are a part of the content, so other rights are
  another identity. A plan that uses such an extension names it with its
  SHA-256, its rights and each role that it gets there (TRUST-46). It asks
  nothing more for it, with one exception: where `Environment.spec.approval` is
  `independent`, the first use of that identity in the context is a `trust`
  effect. So the second person sees it too (SAFETY-76).
- **EXTENSIONS-13** An extension MUST NOT weaken a check of the core. It can
  give an effect a stricter class, never a weaker one
  ([safety](../lifecycle/safety.md)).

### Independence

- **EXTENSIONS-14** The files of an extension MUST refer to nothing outside
  its folder except the published contract: `sdk`, this protocol, the core
  interfaces and kinds, and the extensions in its `requires`. A document
  in the folder names a core rule by its ID and a kind by its name, without a
  link that leaves the folder.
- **EXTENSIONS-15** An extension that uses another one MUST name it in
  `requires` with a version range. It can then extend the implementations of
  that extension and import its `shared/` content. `requires` forms no cycle.
  An extension without any interface is only for others to require.
- **EXTENSIONS-22** `shared/` MUST have the layout of an Ansible collection:
  `roles/` and `plugins/` (`modules`, `module_utils`, `action`, `filter`), and
  beside them only files. A playbook uses it under the name `bootwright.<name>`,
  with `_` for each `-`, for example `bootwright.demo_store.volume`. The runner
  gives a call the collections of its extension, of those that it requires, and
  `bootwright.core`, which holds no product word (ARCHITECTURE-22).
- **EXTENSIONS-16** The core MUST build and pass its tests when `extensions/`
  is absent. An extension that a build does not ship MUST work after `extension
  add` alone, without a new build.

### Runbook

- **EXTENSIONS-26** Each implementation that a release ships MUST have the
  feature `runbook`, so that every platform that the release can make also has a
  complete [runbook](../lifecycle/runbook.md). A development build may ship one
  without it, and then refuses the runbook that needs it (RUNBOOK-6). For another
  extension it is optional: `extension add` names each implementation that lacks
  it.

## Moving an extension to its own repository

1. Copy `extensions/<name>/` to the new repository. There, `bootwright extension
   check --from-dir . --output-file <archive>` runs its suites and writes the
   archive to release.
2. In `extensions/bundle.yaml`, replace the local folder with the URL of the
   archive and the SHA-256 of the extension. The entry gets its `words`, so
   that the core stays free of them (ARCHITECTURE-22). Or drop the entry: then
   operators add the archive themselves.
3. Delete the folder here, and its row in the
   [list of extensions](../extensions/README.md).

The input files, the records, the core and the other extensions do not change.
If a step of this list needs any other edit, the extension breaks EXTENSIONS-14.

## Adding product support

Pick the first row that fits. No row changes the core. For every row but the
first, read this file, [interfaces](interfaces.md), [protocol](protocol.md)
and the interface file, then what the row names. A row is done when the
conformance suite of its interface passes; an add-on, when its binding
validates and its observer passes.

| You add | Write | Read |
| --- | --- | --- |
| Content for a cluster or a machine | An add-on. | [packages](../gitops/packages.md), and [playbooks](../gitops/playbooks.md) for an `ansible` step |
| A hardware vendor whose controllers differ in a few operations | A `MachineProvider/` that [`extends`](interfaces.md#extending-an-implementation) the generic one and has only the operations that differ. | The part "For a vendor that extends this one" in the spec of that [extension](../extensions/README.md) |
| A new source of machines | A `MachineProvider/`. One that starts nothing from a medium, such as a cloud, serves only Machines from a template. | [providers](../infra/providers.md), [machines](../infra/machines.md) |
| Another operating system | A `MachineOS/`. | [os](../infra/os.md), [disks](../infra/disks.md) for the RAM-only system |
| Another program for a service | A folder for that service, for example `Registry/`. | [services](../infra/services.md) |
| Another network product, or another load balancer | A `Network/` or a `LoadBalancer/`. | [networks](../infra/networks.md), [services](../infra/services.md) for one without a Machine |
| Another Git server | A `GitServer/`, and an add-on when it also installs the server. | [git-servers](../gitops/git-servers.md) |
| Another GitOps engine | A `GitOpsEngine/`, and an add-on that installs it. | [engine](../gitops/engine.md) |
| A check or an approval at one point of a product's release or fleet | A `Gate/`. | [versions](../gitops/versions.md), [fleet](../gitops/fleet.md) |
| Another Kubernetes product | A `KubernetesCluster/`. | [clusters](../infra/clusters.md) |
| Another storage product | A `StorageCluster/` and a `StorageObject/`. | [clusters](../infra/clusters.md), [definitions](../api/definitions.md) |
| Another resource of a known storage product | A type in `resources` of its `StorageObject/`. | [definitions](../api/definitions.md), the spec of that extension |

A product that fits no row needs a new interface or operation. That is a
change of the core: follow [INTERFACES-9](interfaces.md).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `extensions.not-in-catalog` | refused | EXTENSIONS-1, EXTENSIONS-21 | Correct `extension`, or run `bootwright extension add` with the named extension. Where the message names a conflict, solve it as for `extensions.conflict`. |
| `extensions.conflict` | refused | EXTENSIONS-3 | Delete the one of the two named extensions that you do not use (`extension delete`), or let yours use the tool of the other one through `requires`. |
| `extensions.invalid` | refused | EXTENSIONS-6 | Correct the package as the reason says, or ask its author. |
| `extensions.state-unreadable` | blocked | EXTENSIONS-10, EXTENSIONS-11 | Add the version that the message names again, finish or remove the object, then add the new version. |

## Fields

The fields of `Extension` and `Implementation` are in their
[definitions](../api/definitions.md#fields).
