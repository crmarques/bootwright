# Rehearsal and qualification

- **Area:** `rehearsal` (rules `REHEARSAL-n`)
- **Owns:** The lab cases under `labs/` and `labs/render.sh`, the runbook of
  each case, and what counts as a qualified release
- **Related:** [input](input.md), [plan](plan.md), [safety](safety.md),
  [services](../infra/services.md), [providers](../infra/providers.md)

## Model

A **lab case** is a developer's starting point for a live rehearsal on one
host. It is not an example: an example stays static and complete in itself.

| Part | Holds |
| --- | --- |
| `values.yaml` | Its default input. |
| `templates/` | One object per file, laid out as an input directory. |
| `kits.txt` (optional) | The kits that it uses. A kit is a directory of `labs/_base/`, laid out like `templates/` and shared by several cases. |
| `runbook.md` | The way from a clean host to a clean host. |

`labs/render.sh` assembles the case and its kits with `helm template`, puts in
the address of this host and writes the result outside the repository. The
operator then runs `validate`, `diff` and `apply` on that directory.

```console
labs/render.sh lab-demo --set security.strict=true --out-dir ~/lab-renders/lab-demo-strict
bootwright validate --from-dir ~/lab-renders/lab-demo-strict
```

The [lab guide](../../labs/README.md) lists the cases, their switches and the
host that each needs. The [journey guide](../../labs/journey.md) is the common
part of the runbooks.

What a result proves:

| Evidence | Proves | Does not prove |
| --- | --- | --- |
| A render that validates and plans | The input and the plan. | Any effect. |
| A rehearsal on virtual machines | The flow on that provider type. | Another provider type. |
| A rehearsal on emulated bare metal | The physical flow of the core, against an emulated hardware controller. | Any physical hardware, firmware or hardware controller. |
| A live qualification | That exact deployment and release. | Another release, hardware or combination. |

## Rules

### The render

- **REHEARSAL-1** Every case MUST render, for its default values and for each
  feature switch that the lab test lists, to an input directory that
  `validate` accepts and that the planner expands into a step for every
  Machine and cluster of the render. When the current build refuses a render,
  the lab test MUST carry the text of that refusal, and MUST fail when the
  refusal no longer occurs. A case or a switch without an entry in the test
  MUST fail it.
- **REHEARSAL-2** `render.sh` MUST refuse an output directory that is the
  repository or inside it, a path that is not a directory or is a link, and a
  directory that is not empty and holds no earlier render. It MUST leave a
  refused directory unchanged. It MUST write a render into a work directory
  and replace the output only once the render is whole, so that a failed
  render leaves an earlier one intact.
- **REHEARSAL-3** `render.sh` MUST refuse a case whose `kits.txt` names a kit
  that does not exist, a kit file that shares a path with a template of the
  case, and a render in which template syntax survives.
- **REHEARSAL-4** Where the value `host.address` is `auto`, `render.sh` MUST
  take the source address of this host's default route. Without that route it
  MUST stop, name the probe, say that no default route was found and leave no
  output. An explicit address MUST need no route.
- **REHEARSAL-5** `render.sh` MUST apply each `--values` file and each `--set`
  to `values.yaml` in the order given.
- **REHEARSAL-6** A tracked file of `labs/` MUST name only documentation
  addresses (RFC 5737), loopback or the unspecified address. The address of a
  host, and any credential, MUST exist only in a render outside the
  repository.

### Contexts on one host

- **REHEARSAL-7** Two renders of one case, applied as two contexts of one
  controller, MUST be able to claim disjoint host reservations: the listening
  port of each managed service per Machine, and each bridge and address prefix
  of a `Network` that a provider creates. A case MUST give each of them a
  value that the second context can set, and MUST let that context declare the
  DNS and time server of the first as external. Two renders with the same
  values MUST claim the same reservations, which SERVICES-8 and SAFETY-14 then
  refuse at `apply`.

### The journey

- **REHEARSAL-8** Every case MUST have a runbook, `labs/<case>/runbook.md`,
  that takes the lab from a clean host to a clean host: prepare, render,
  apply, verify from a client, drills, destroy, host cleanup and record. Each
  `bootwright` command of a runbook and of the journey guide MUST name a
  command path and flags that the command tree has. Each object, Secret,
  catalog artifact and context that it names MUST exist in the render of the
  case with its switches on. The lab test MUST fail on any other. A runbook
  states the steps that need a live host and claims no accepted run.

### Emulated bare metal

- **REHEARSAL-9** A lab case MAY use emulated bare metal, and its run is a
  valid rehearsal. Such a run MUST NOT count as evidence for physical
  hardware (PROVIDERS-11): its record says `emulated`, and a rule marked
  `[hardware]` or a live qualification of physical hosts stays open.

### Qualification

- **PRODUCT-15** The [reference manifest](../../qualification.json) MUST
  distinguish implemented paths, offline-tested combinations, live-qualified
  releases and explicit exclusions. A change to an installation or Git
  target needs a new comparison. A live qualification needs independent
  evidence for that exact deployment and release. Before it, the README of
  each extension in use names the supported release, the needed rights and the
  recovery procedure.
- **PRODUCT-16** [Acceptance exercises](../../QUALIFICATION.md) MUST default
  to reads and previews. Writes need an explicit phase and the identity of a
  disposable context. Destructive tests need separate consent and the
  command's own approval. Only redacted outcomes are collected. A preview, a
  partial transition or a deliberate interruption is never proof of a
  completed deployment.
