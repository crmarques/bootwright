# Bootwright refactoring plan

The first release should prove that an operator can build a private cloud,
hand Kubernetes content to GitOps, change it over time and restore it from
an independent copy. A clean installation proves only the first part.

Start with the [overview](README.md) and [target contracts](specs/README.md).
The [Go API](api/v1alpha1/README.md) reads typed documents and applies
shared defaults to the [example blueprint](examples/cloud-platform/input-files).
The [packages](addons) and [example](examples/cloud-platform/README.md)
provide offline fixtures. Stage 1 still needs cross-object validation,
catalog resolution, planning and deployment checks. All live acceptance
steps are open. The [decision log](specs/decisions.md) identifies proposals.

## Delivery sequence

Each stage ends in an observable result. Use the same small installation
through stages 1–5. Expand to the full example after a successful restore.

| Stage | Work | Exit evidence |
| --- | --- | --- |
| 1. Validate intent | Compile `blueprint` and packages. Resolve typed bindings, access, dependencies and release paths. Check candidate commits as a set. | The plan names targets, sources, first values, owners and effects. A missing provider, invalid route or unauthorized Application fails before publication. |
| 2. Build without Git | Provision the infrastructure declared in `blueprint` and the prerequisites of the managed server, including any hosting cluster. Verify the server's dependencies, DNS, TLS and access. | Beginning without GitLab, the controller publishes the first repositories and an engine reads them at the declared address. A retry creates no duplicate resources. |
| 3. Transfer control | Start one mixed storage integration and one application. Verify readiness and transfer each prepared child to its root. | Interrupt after the Ceph export and during activation. Resume on the same commits. A concurrent merge cannot activate an unprepared child. A Git-only change works with Bootwright offline. |
| 4. Change the installation | Add an ordered binding under an existing root, rotate a credential, migrate a package and upgrade one target. Exercise retain, detach and remove separately. | No earlier upgrade repeats. An edited overlay survives. Access moves to the new credential. The observed result of each retirement matches a later rebuild. |
| 5. Recover the installation | Rehearse a partition, confirmed Git loss, controller loss and combined loss. Restore onto a blank controller from independent material. | Recover the chosen revisions and verify credentials, ownership, service health and a known data sample. Record elapsed time, last recovered change and any loss. A subsequent Git-only change works. |
| 6. Qualify the full example | Exercise both hosting clusters, both hubs, shared storage, placement and the selected vendor recovery procedures. | One hub controls each member. A site loss and return leave the intended writer active, with access to the correct data and Git endpoint. |

## Decisions before live use

The [decision log](specs/decisions.md) lists alternatives. Resolve these
choices before the stage that depends on them.

| Before | Decision | Recommendation |
| --- | --- | --- |
| First bootstrap | GitLab installation and access | Qualify the operator, chart and credential flow on a supported release. The [sample](addons/gitlab/README.md) uses an experimental install path. Block delivery if its vendor interfaces cannot be verified. |
| First transfer | Engine ownership and upgrades | Keep the engine and its access under Bootwright control. Approve an exact operator version through a reviewed package change. |
| Recovery testing | Recovery objectives | Set maximum data loss and restoration time per service. Identify who supplies the independent copies, keys and recovery procedures. |
| Site testing | Fleet recovery | Select and test the native storage, hub and Git recovery procedures. Keep member import and failover under explicit operator control. |

## Review gates

- **Before implementation** trace each input through a rule, failure result and
  scenario. Resolve a proposed decision before depending on its recommendation
  in a live deployment.
- **Before a merge to a deployment branch** validate the candidate tree and
  every affected target with its matching blueprint and layer commits. Include
  changes under shared templates. Preserve the approved commit set.
- **Before destructive work** show the owned targets, downstream consumers,
  data at risk and the latest usable recovery point. Recheck identities and
  authorization immediately before acting.
- **After a restore** compare intended and observed versions and owners. Keep
  pending changes visible until separately approved. Repeat the rehearsal after
  changes to recovery inputs or procedures.

The [product](specs/product.md) sets the boundaries. [State](specs/lifecycle/state.md)
owns recovery, [the engine](specs/gitops/engine.md) owns hand-off and
[compatibility](specs/gitops/compatibility.md) owns the deployment checks.

## Offline verification

Run `make check` with the [development prerequisites](README.md#work-on-bootwright).
The API tests check the kind registry, document structure and examples.
The [fixture suite](tests/test_contracts.py) compares the checked-in Applications with the selected bindings,
checks the delegated project, prerequisite placement, playbook entry
points and Ceph inputs, and traces the illustrative OpenShift route.
It uses local files only. These checks cover the fixtures. Execution,
vendor support, recovery times and data integrity require the rehearsals
above.
