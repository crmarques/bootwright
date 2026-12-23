# Architecture

- **Area:** `architecture` (rules `ARCHITECTURE-n`)
- **Owns:** Parts of the core, what each may know, where work runs
- **Related:** [extensions](extensions.md), [interfaces](interfaces.md),
  [protocol](protocol.md), [plan](../lifecycle/plan.md)

## Model

The core is one program on the controller. It holds no product code. Every
product is reached through an [interface](interfaces.md) that an
[extension](extensions.md) implements.

| Part | Does | Never does |
| --- | --- | --- |
| [CLI](../cli/cli.md) | Reads the request, shows the plan, asks for consent, reports. | Decides a step. |
| Registry | Loads the kinds, the extensions with their `config` schemas, and the add-ons. Loading runs no code. | Knows what a product is. |
| [Admission](../lifecycle/input.md) | Turns input files into checked objects with their references resolved. | Contacts a target. |
| [Planner](../lifecycle/plan.md) | Makes steps, orders them by their needs, pins the inputs. | Changes anything. |
| [Step executor](../lifecycle/apply.md) | Observes, proves ownership, records intent, acts, observes, records the outcome. | Lets an implementation choose scope, order, retry or outcome. |
| [Runbook writer](../lifecycle/runbook.md) | Writes, for the same steps and flows, how a person does them. | Contacts a target, or reads a secret. |
| Flows | Runs the operations of one step in the fixed order of its [flow](interfaces.md#flows), and passes outputs to inputs. | Contains a product name. |
| Runner | Starts one operation of one implementation through the [protocol](protocol.md) and reads its result. | Starts work that the plan does not name. |
| [Context store](../lifecycle/state.md) | Keeps contexts, records, the keyring, Git copies and the catalog. | Holds a secret value outside the keyring. |

```
CLI ─► admission ─► planner ─► step executor ─► flows ─► runner ─► implementation
          ▲            ▲             │                               (extension)
          └─ registry ─┘             └─► context store                    │
             (extensions)                                                 ▼
                                                                     vendor tool
```

How a change passes through them:

```
blueprint (Git) + catalog + keyring
   │ admission: decode, default, resolve, refuse
   ▼
objects ──► plan: steps, needs, inputs, effects ──► consent
                                                      │
records ◄── observe ─ act ─ observe ◄── step executor ┘
                       │
                       ▼ interface
              implementation (extension) ──► vendor tool ──► real thing
                                                               │
                              GitOps engine or other owner ◄───┘ hand-off
```

Where work runs:

| Place | What runs there |
| --- | --- |
| Controller | The core, the runner, the implementations and the renderers of Kubernetes content. |
| Machine | Only what an implementation starts over SSH for one step. |
| Provider or hardware controller | Calls of its own API by an implementation. |
| Cluster | Calls of its own API. After the [hand-off](../gitops/engine.md), the GitOps engine works there without the controller. |

## Rules

### The core stays generic

- **ARCHITECTURE-22** A core file MUST NOT hold a product word. A core file is
  every Go file outside `extensions/`, the core Ansible collection, a kind
  definition and a core spec. The product words are the `words` of every
  `extension.yaml` and `addon.yaml` in this repository and of every entry of
  `extensions/bundle.yaml`. A Go test fixture takes its
  product from the fake extension ([harness](../harness.md)).
- **ARCHITECTURE-23** The core MUST reach a product only through an
  operation of [interfaces](interfaces.md). It finds the implementation in the
  registry by the interface and the `extension` of the object (OBJECTS-34),
  never by a comparison with a name.
- **ARCHITECTURE-11** A core Go package MUST import only packages of its own
  row of the [package map](#package-map) or of a row above it.
- **ARCHITECTURE-24** A core package MUST NOT import a package under
  `extensions/`. A package under `extensions/<name>` MUST import from this
  module only `sdk` and its own folder.
- **ARCHITECTURE-18** A core package above the `Host libraries` row MUST NOT
  start a process or open a network connection.
- **ARCHITECTURE-10** Admission MUST resolve identities, dependencies and
  delivery routes once for each `blueprint` commit that a command reads.
  Planning, flows and rendering MUST use that result and MUST NOT derive
  their own. Outside the CLI, code admits only a commit that a record, a
  completed operation or a recovery point names, also the point that a backup
  is writing. Native identity and authority still need live proof.

### Vendor tools and steps

- **ARCHITECTURE-1** Bootwright MUST do each effect on a product with the
  documented tool, command or resource of its vendor. A vendor shell does
  not make a private model, an internal service or a direct database write a
  supported interface.
- **ARCHITECTURE-2** Bootwright MUST run every implementation, bundled or
  added, and every add-on playbook through the same runner and
  [protocol](protocol.md), under the limits that its descriptor states.
- **ARCHITECTURE-3** The runner MUST NOT start a step, use a target or use a
  version that the plan does not name.
- **ARCHITECTURE-19** An implementation MUST observe or change only the given
  step, within the given deadline.
- **ARCHITECTURE-4** If the runner has no complete result for an act or an
  undo, Bootwright MUST record the step as `unknown`. A result is complete
  only when the final record was read ([PROTOCOL-6](protocol.md)) and every
  process of the call has ended.
- **ARCHITECTURE-20** Only a typed refusal that the interface defines may
  select a diagnostic. Bootwright MUST decide any other observation error as
  `unknown`.
- **ARCHITECTURE-12** An implementation MUST give the native evidence of each
  sensitive effect during planning. The acceptance id is computed from that
  evidence, and showing the plan never changes it.
- **ARCHITECTURE-7** Bootwright MUST realize an object only with the
  provider and the implementation that its declaration names. It never falls
  back to another one.

### Secret values

- **ARCHITECTURE-5** On the controller, a secret value at rest MUST be only in
  the keyring or in an encrypted backup. Two exceptions exist, each for one
  attempt of one step: a private file that the runner writes for a call
  ([PROTOCOL-8](protocol.md)) or that a call gives
  ([DATAFLOW-5](../lifecycle/dataflow.md)), and private content that an
  artifact server gives under a random path
  ([services](../infra/services.md)).
- **ARCHITECTURE-6** When an attempt ends, whatever its outcome, Bootwright
  MUST remove every private file of it, on the controller and on each machine:
  what the runner wrote and what a call gave. Only what ARCHITECTURE-14 lists
  stays.
- **ARCHITECTURE-13** Bootwright MUST record the location of each such file or
  path with the attempt, before it writes it. The record holds the location,
  never the value.
- **ARCHITECTURE-14** When a command meets an attempt that did not end
  cleanly, Bootwright MUST remove each location that the attempt recorded, and
  record each removal, before another step acts. If a location cannot be
  reached or removed, the steps of that attempt stay blocked
  (`safety.unknown-state`) and the message names the location. Only this stays:

  | What | Until |
  | --- | --- |
  | The medium of a cluster install, which nobody may make again (CLUSTERS-13), or of a join, which nobody may make again while it works, with its private files | The step ends, or a call releases it (DATAFLOW-5). |
  | The login that reads the report of an installer, or of a RAM-only system, which may still run (OS-75, MACHINES-97) | It ended, or its work starts again. |
  | A publication that a running machine may still read (SERVICES-40) | That work ends (OS-70). |

### Nothing resident

- **ARCHITECTURE-8** While no command runs, Bootwright MUST run no process on
  the controller except the [sync back](../gitops/git.md) that a timer starts.
  A worker that a killed command left may run until it ends; its hold
  follows SAFETY-37.
- **ARCHITECTURE-9** Bootwright MUST NOT install a service, an agent, a timer
  or a helper of its own on a machine or in a cluster. Configuration of
  vendor software and passive owner marks may stay.

## Package map

Each core Go package is in one row. Dependencies point up. `extensions/` is
outside the map (ARCHITECTURE-24).

| Row | Packages | Holds |
| --- | --- | --- |
| Published contract | `sdk/...` | Protocol documents, definition formats and helpers for extension authors. Imports nothing of the core. |
| Pure libraries | `internal/canonicaljson`, `internal/diagnostics`, `internal/diskid`, `internal/parallel`, `internal/yamlformat` | Helpers without files, processes or network. |
| Contract | `api/v1alpha1`, `specs` | Native kinds with defaults and checks; command and diagnostic tables. |
| Registry | `internal/extension` | Packages, definitions, the table of kinds and implementations. |
| Admission | `internal/desiredstate/...`, `internal/delivery` | Decoding, defaults, references, delivery routes. |
| Planner | `internal/plan` | Steps, requests, order. |
| Step executor | `internal/engine` | Decisions, records, ownership, outcomes. |
| Host libraries | `internal/nativeexec`, `internal/nativefs`, `internal/nativegate` | Files and processes of the controller. |
| Context store | `internal/workspace/...`, `internal/protected`, `internal/toolpolicy`, `internal/trust` | Contexts, keyring, Git copies, catalog, trust. |
| Runner | `internal/runner`, `internal/adapterprotocol`, `internal/renderer` | The only packages that start an implementation or a renderer. |
| Flows | `internal/flow`, `internal/runbook` | The flows of the core interfaces, and the pages that describe them. |
| Controller setup | `internal/controller/...` | Installation, privilege, routes. |
| CLI | `cmd/bootwright`, `internal/cli`, `internal/desiredstate/inputfs` | Commands, presentation, consent. |
