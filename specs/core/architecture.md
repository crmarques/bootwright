# Architecture

- **Area:** `architecture` (rules `ARCHITECTURE-n`; no codes of its own)
- **Owns:** The parts of the core, what each one may know and use, and where work runs
- **Related:** [calls](calls.md), [extensions](extensions.md),
  [build](../lifecycle/build.md)

## Model

The **core** is one Go program on the controller. It knows types, such as a machine or
a cluster, and no product. Everything about a product is in an
[extension](extensions.md), and everything that is installed on a finished cluster or
machine is in an [add-on](../gitops/addons.md).

```
 input files ─► objects ─► units with needs ─► flows ─► calls ─► module ─► vendor tool
      ▲            ▲              │                       │     (extension)      │
      │       definitions         └──► records ◄──────────┘                      ▼
      └──────────────────── capture ◄──────────────────────────────────── real thing
```

| Question | Answer |
| --- | --- |
| What exists as fields and types? | [Definitions](../api/definitions.md): data, no code |
| What is built, and in which order? | It follows from the references in the input ([build](../lifecycle/build.md#order)). Nobody writes a list of steps. |
| How is one thing built? | The core has one fixed [flow](calls.md#flows) per type. The extension does each operation of it. |
| What does Bootwright remember? | One [record](../lifecycle/context.md#a-record) per unit |

### Where work runs

| Place | What runs there |
| --- | --- |
| Controller | The core, the modules of extensions, the programs of add-ons, the vendor's tools |
| Machine | One command or program at a time, sent over SSH ([calls](calls.md#remote-machines)) |
| Hardware controller, provider, cluster | Nothing of Bootwright. A module calls its API. |

### Package map

| Row | Packages | Hold |
| --- | --- | --- |
| Helpers | `internal/fail` | An error with code, object, place and next command |
| | `internal/parallel` | Work in parallel up to a limit |
| | `internal/yamltext`, `internal/yamlformat` | Reading and editing YAML of others; writing [our layout](../api/yaml.md) |
| Definitions | `internal/definition` | Kinds, interfaces, extensions and add-ons as data, with the validator of schemas |
| Input | `internal/input` | From files to checked, effective objects ([input](../lifecycle/input.md)) |
| Plan | `internal/plan` | Units and their needs, circles, the input digest of a unit |
| Host | `internal/store` | Contexts, records, keyring, copies of Git commits, states, logs, export |
| | `internal/call` | Starts one operation or program, gives it its files, redacts its output, ends it ([calls](calls.md)) |
| | `internal/controller` | Prepares and checks this host, and brings the vendor's tools |
| Content | `internal/kube` | The API of one Kubernetes cluster over HTTPS |
| | `internal/addon` | The steps of an add-on: render, apply, ready |
| | `internal/handover` | Repositories, limits, comparison, take-over ([hand-over](../lifecycle/handover.md)) |
| Commands | `internal/build` | The flows, and the executor of `apply` and `destroy` |
| | `internal/capture`, `internal/runbook` | `capture` and `runbook` |
| Command line | `internal/cli`, `cmd/bootwright` | Commands, questions, output |

A folder below a package, such as `internal/store/git`, is in the row of that package.
`embed.go` at the top of the repository holds the data files of the build and imports
nothing. `runtime/` is the Python side of a call: the launcher and the helpers for
modules.

## Rules

- **ARCHITECTURE-22** A core file MUST NOT hold a word that an `extension.yaml` lists in
  `words`. Core files are the Go code, `runtime/`, everything in `apis/`, and the specs
  outside `specs/extensions/` and `specs/addons/`. A test of the core uses a made-up
  product.
- **ARCHITECTURE-11** A Go package MUST import only packages of its own row of the
  [package map](#package-map) or of a row above it.
- **ARCHITECTURE-18** The packages of the rows from Helpers to Plan MUST NOT start a
  process or open a network connection.
- **ARCHITECTURE-10** Only `internal/input` MUST fill in defaults and resolve
  references. Every other package works with its result, so that `plan`, `apply`,
  `capture` and `runbook` see the same objects.
- **ARCHITECTURE-8** While no command runs, no process of Bootwright MUST run on the
  controller. What an extension installed there, such as the artifact server, is a
  product of its vendor and stays.
- **ARCHITECTURE-9** Bootwright MUST NOT install an agent, a timer or a helper of its
  own on a machine or in a cluster. Owner marks and configuration of the vendor's
  software stay. On the controller, one timer [copies repositories](../lifecycle/copies.md).
