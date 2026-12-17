# Lab rehearsal

- **Area:** `rehearsal` (rules `REHEARSAL-n`)
- **Owns:** The lab cases under `labs/` and `labs/render.sh`: how a case becomes
  an input directory for the current host, what a render refuses, and what the
  lab tests prove about every case and switch
- **Related:** [input](input.md), [plan](plan.md), [safety](safety.md),
  [services](../base/services.md), [providers](../base/providers.md)

## Model

A lab case is a developer's starting point for a live rehearsal on one libvirt
host. It is not an example: the [examples](../../examples/cloud-platform/README.md)
stay static and self-contained. A case holds `values.yaml`, its default
input, `templates/`, one object per file laid out as an input directory, and
optionally `kits.txt`. A kit is a directory of `labs/_base/` laid out like
`templates/`, shared by several cases. `labs/render.sh` assembles the case and
its kits with `helm template`, injects the address of this host and writes
the result to a directory outside the repository. The operator then runs
`validate`, `diff` and `apply` on that directory.

```console
labs/render.sh lab-rhel --set security.fips=true --out-dir ~/lab-renders/lab-rhel-fips
bootwright validate --from-dir ~/lab-renders/lab-rhel-fips
```

The [lab guide](../../labs/README.md) lists the cases, their switches and the
host that each needs.

## Rules

### The render

- **REHEARSAL-1** Every case MUST render, for its default values and for each
  feature switch that the lab test lists, to an input directory that
  `validate` accepts and that the planner expands into a step for every
  Machine, OpenShiftCluster and CephCluster of the render. A render that the
  current build refuses MUST carry the text of that refusal in the lab test,
  and the test MUST fail when the refusal no longer occurs. A case and a
  switch without an entry in the test MUST fail it.
- **REHEARSAL-2** `render.sh` MUST refuse an output directory that is the
  repository or inside it, a path that is not a directory or is a link, and a
  directory that is not empty and holds no earlier render. It MUST leave a
  refused directory unchanged. It MUST write a render into a work directory
  and replace the output only once the render is whole, so that a failed
  render leaves an earlier render intact.
- **REHEARSAL-3** `render.sh` MUST refuse a case whose `kits.txt` names a kit
  that does not exist, a kit file that shares a path with a template of the
  case, and a render in which template syntax survives.
- **REHEARSAL-4** Where the value `host.address` is `auto`, `render.sh` MUST
  take the source address of this host's default route. Where that route is
  unavailable, it MUST stop, name the probe and say that no default route was
  found, and leave no output. An explicit address MUST need no route.
- **REHEARSAL-5** `render.sh` MUST apply each `--values` file and each `--set`
  to `values.yaml` in the order given.
- **REHEARSAL-6** A tracked file of `labs/` MUST name only documentation
  addresses (RFC 5737), loopback or the unspecified address. The address of a
  host, and any credential, MUST exist only in a render outside the
  repository.

### Contexts on one host

- **REHEARSAL-7** Two renders of one case that the operator applies as two
  contexts of one controller MUST be able to claim disjoint host
  reservations: the listening port of each managed service per Machine, each
  libvirt bridge and each address prefix of a managed libvirt Network. A case
  MUST give each of them a value, so that the second context sets its own, and
  MUST let the second context declare the DNS and time server of the first as
  external. Two renders with the same values MUST claim the same reservations,
  which [SERVICES-8](../base/services.md) and [SAFETY-14](safety.md) then
  refuse at `apply`.

## Scenarios

### REHEARSAL-S1 Render, validate and plan one lab

Proves: REHEARSAL-1, REHEARSAL-4, REHEARSAL-5.

- Given the case `lab-rhel` and a host with a default route
- When the developer renders it with `--set security.fips=true` to a directory in the home
- Then the directory holds one object per file, the controller `ip` contact is the source address of the route and no template syntax remains
- And `validate` accepts it and the plan has a step for `Machine/rhel-01`
- And without a default route the render stops, names the probe and leaves no directory

### REHEARSAL-S2 A render that would overwrite

Proves: REHEARSAL-2, REHEARSAL-3.

- Given a directory with the developer's own notes, the repository root and a link
- When each is the output of a render
- Then each is refused and none changes
- And a case that names a missing kit, or whose kit file clashes with a template, renders nothing

### REHEARSAL-S3 Two labs on one host

Proves: REHEARSAL-6, REHEARSAL-7.

- Given two renders of `lab-rhel` with the same values
- When their reservations are compared
- Then they conflict on every service port, on the bridge and on the prefix
- And a second render with its own name, bridge, prefix, ports and external DNS and time servers claims none of the first
