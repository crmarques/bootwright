# Bootwright

Bootwright is designed to build a private cloud from a blank start, hand
Kubernetes workloads to GitOps and let an operator repeat the process after
a loss. The controller runs on demand. Argo CD keeps reconciling between
Bootwright operations.

**Current scope** includes the [specifications](specs/README.md), a
[typed Go API](api/v1alpha1/README.md), [add-on packages](addons) and a
[worked platform example](examples/cloud-platform/README.md). The CLI,
planner, execution and live recovery rehearsals are still ahead.
The [plan](PLAN.md) describes the end-to-end rehearsal. The
[backlog](BACKLOG.md) lists open work by priority and the evidence
needed to close each item.

## Follow one installation

| Operation | What the operator controls | Contract |
| --- | --- | --- |
| Declare | A local `blueprint` Git repository holds the infrastructure, bindings and references to secrets. Keep secret values in the keyring and packages in the catalog. | [Inputs](specs/api/kinds.md) and [validation](specs/lifecycle/input.md) |
| Provision | Review the pinned plan. Bootwright provisions machines, services and clusters, including the dependencies of the managed Git server. The first install can start before that server exists. | [Planning](specs/lifecycle/plan.md) and [apply](specs/lifecycle/apply.md) |
| Hand over | Bootwright seeds the layers, verifies that the engine can read them and checks each child's readiness before the root takes control. Bootwright retains roots, projects and Git credentials. | [Publication](specs/gitops/git.md) and [hand-off](specs/gitops/engine.md) |
| Change | Merge workload changes in the owning GitOps layer. Review and apply infrastructure changes in `blueprint`. Preserve edited values and record the route for upgrades. Retire resources explicitly. | [Compatibility](specs/gitops/compatibility.md), [versions](specs/gitops/versions.md) and [removal](specs/lifecycle/destroy.md) |
| Recover | Choose current intent for a rebuild or an independently saved recovery point for a restore. Verify surviving resources and restore data with its owners. Test a new Git change afterwards. | [State and recovery](specs/lifecycle/state.md) and [ownership](specs/lifecycle/safety.md) |

`blueprint` is the reserved input repository. No GitOps engine applies it.
The [example input directory](examples/cloud-platform/input-files) supplies
its initial tree. The [example layer repositories](examples/cloud-platform/gitops-repos)
show the separate content Argo CD consumes.

## Rules that guide the design

- A plan fixes the revisions, targets and effects under review. Verify
  ownership and authority again before acting. A failed observation leaves
  the resource's state unknown.
- Give each resource one writer. Use native tools for provisioning and
  upgrades. After seeding, preserve edits in the owning layer across retries,
  upgrades and rebuilds.
- Keep enough material outside the platform to recover Git, controller
  records, credentials, packages and application data. A Git checkout alone
  cannot restore lost secrets or data.

Read the [product principles](specs/product.md) and [architecture](specs/architecture.md)
first. The [spec map](specs/README.md) points to each rule, field table,
diagnostic and scenario. The [decision log](specs/decisions.md) separates
accepted choices from open proposals, including whether Bootwright should
continue to install and upgrade the engine package (`DEC-97`).

## Work on Bootwright

Start with [contributor and agent guidance](AGENTS.md). Use `make check`
for formatting, vet, Go tests, fixture checks and documentation checks.
`make verify` also runs the race detector. These checks require Git, Make,
Python 3 with PyYAML and Go with the [pinned toolchain](scripts/go) and
[module](go.mod) available. The race detector needs a supported C toolchain.
With Helm installed, `make docs-check` also verifies the YAML layout of
rendered charts. With dependencies cached, the checks run offline and use
no platform.
