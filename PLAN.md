# Bootwright refactoring plan

The first release should let an operator build a private cloud, hand
Kubernetes content to GitOps, change it over time and restore it from an
independent copy. A clean installation proves only the first part.

Start with the [overview](README.md). The [specifications](specs/README.md)
define behavior. The [backlog](BACKLOG.md) lists outstanding work by impact.
The [decision log](specs/decisions.md) records design choices and proposals.

## What works today

The [Go API](api/v1alpha1/README.md) reads typed documents and applies
shared defaults to the [example blueprint](examples/cloud-platform/input-files).
It also writes new documents in the [shared YAML layout](specs/api/yaml.md).
The [packages](addons) and [example](examples/cloud-platform/README.md)
provide offline fixtures. Cross-object validation, catalog resolution,
planning, execution and live qualification remain open.

## End-to-end rehearsal

Use one small installation to test the whole operator journey. Keep a
known data sample and record the selected commits, owners and observed
results so that the same checks can run after a change or a restore.

- **Start without a Git server.** Review the local `blueprint` and
  packages. The preview should identify targets, sources, initial values,
  owners and effects. Confirm that missing dependencies and invalid
  upgrade routes block the affected work. Provision the hosting
  infrastructure and verify DNS, TLS, publication and engine access.
  Repeating the operation creates no duplicate resources.
- **Transfer control.** Use one storage integration and one application.
  Interrupt the export and the hand-off. Merge a concurrent change and
  verify it cannot activate an unprepared child. Resume on the approved
  commits. Verify a Git-only change while Bootwright is offline.
- **Change a running platform.** Add a binding under a live root, rotate
  a credential, migrate a package and upgrade one target. Preserve edited
  overlays and completed upgrades. Exercise retain, detach and remove
  separately and verify each outcome on rebuild.
- **Recover from loss.** Distinguish a partition from confirmed Git loss.
  Rehearse Git loss with a surviving controller. Restore onto a blank
  controller after controller loss alone and after losing both services.
  Compare intended and observed versions, owners, credentials, service
  health and data. Measure elapsed time, the last recovered change and
  any loss. Approve the return to branch tracking and verify a new merge.

Use the [full example](examples/cloud-platform/README.md) to exercise both
hosting clusters, both hubs, shared storage and placement. For site loss
and return, verify one active writer, one hub per member and access to
the correct data and Git endpoint. The operator controls member import
and failover through the [fleet procedures](specs/gitops/fleet.md).

## Review criteria

- Trace changes to an owning rule, failure result and scenario. Resolve
  any [proposal](specs/decisions.md#proposed) before relying on it in a
  live deployment. In particular, confirm who upgrades the engine package.
- Verify the [GitLab installation and credential flow](addons/gitlab/README.md)
  on a supported release. The sample installation path is experimental.
- Before publication, [check the candidate](specs/gitops/compatibility.md#before-publication)
  with every affected target and matching dependency commit. Include shared
  templates. Preserve the approved set.
- Before destructive work, identify the owned targets, downstream consumers,
  data at risk and latest usable recovery point. Recheck [identity and
  consent](specs/lifecycle/safety.md) immediately before acting.
- Set recovery time and data loss limits per service. Identify who supplies
  the independent copies, keys and vendor procedures. Keep pending changes
  separate from the [selected recovery point](specs/lifecycle/state.md#disaster-recovery).
  Repeat the rehearsal when recovery inputs or procedures change.

## Offline verification

Run `make check` with the [development prerequisites](README.md#work-on-bootwright).
The API tests check the kind registry, document structure and examples.
The [fixture suite](tests/test_contracts.py) checks Applications, delegated
access, prerequisites, playbook entry points, Ceph inputs and the OpenShift
upgrade route. These tests use local files. Execution, vendor support,
recovery times and data integrity require live evidence.
