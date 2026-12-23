# Rehearsal and qualification: scenarios

Rules: [rehearsal](rehearsal.md).

### REHEARSAL-S1 Render, validate and plan one lab

Proves: REHEARSAL-1, REHEARSAL-4, REHEARSAL-5.

- Given the case `lab-demo` and a host with a default route
- When the developer renders it with `--set security.strict=true` to a
  directory in the home
- Then the directory holds one object per file, the controller `ip` contact
  is the source address of the route and no template syntax remains
- And `validate` accepts it and the plan has a step for `Machine/east-01`
- And without a default route the render stops, names the probe and leaves no
  directory

### REHEARSAL-S2 A render that would overwrite

Proves: REHEARSAL-2, REHEARSAL-3.

- Given a directory with the developer's own notes, the repository root and a
  link
- When each is the output of a render
- Then each is refused and none changes
- And a case that names a missing kit, or whose kit file clashes with a
  template, renders nothing

### REHEARSAL-S3 Two labs on one host

Proves: REHEARSAL-6, REHEARSAL-7.

- Given two renders of `lab-demo` with the same values
- When their reservations are compared
- Then they conflict on every service port, on the bridge and on the prefix
- And a second render with its own name, bridge, prefix, ports and external
  DNS and time servers claims none of the first

### REHEARSAL-S4 A runbook that names a flag the build lacks

Proves: REHEARSAL-8.

- Given the runbook of `lab-demo` with the line
  `bootwright apply --stage controller`
- When the lab test checks the runbook against the command tree
- Then it fails and names the file, the line and the flag `--stage`
- And a line that names `Machine/east-99`, which the render of the case
  lacks, fails the same way

### REHEARSAL-S5 A run on emulated bare metal

Proves: REHEARSAL-9.

- Given a lab case whose physical hosts are emulated, applied without a
  failure
- When its result is recorded
- Then the record names the provider type and says `emulated`
- And no physical host, firmware or hardware controller becomes
  `live-qualified`

### PRODUCT-S8 Rehearse the reference deployment

Proves: PRODUCT-15, PRODUCT-16.

- Given both workload clusters, their virtual hubs and the storage cluster
  that spans two sites
- When the [reference test](../../internal/plan/reference_test.go) plans them
- Then it verifies the required dependency paths
- When one installer version changes without the manifest
- Then the comparison fails
- When an isolated rehearsal repeats a completed `apply`
- Then it makes no writes
- And a missing child commit, or a retirement approved for a different
  context, stops its phase without issuing a removal
