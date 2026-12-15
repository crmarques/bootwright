# Fleet management

- **Area:** `fleet` (rules `FLEET-n`, codes `fleet.*`)
- **Owns:** `Fleet` hubs and members, active destination selection and safe changes of
  hub
- **Related:** [bindings](bindings.md), [engine](engine.md), [packages](packages.md)

## Model

A hub is an OpenShift cluster that manages other clusters. A Fleet groups the hubs and the clusters that they manage.

| Part | Meaning |
| --- | --- |
| Active hub | The hub that manages the member clusters now. A fleet target resolves to its engine. |
| Passive hub | A hub that is ready to take over. A person fails over to it. |
| Member cluster | An OpenShift cluster that a hub manages. |

A Fleet declares topology. Checking or recording that declaration creates
no native resources and proves no promotion. Bindings that target the
Fleet resolve through the verified active hub. Their records track
delivery separately from the declaration.

Per-cluster add-ons stay bound to their clusters. The hub places fleet content on the member clusters by label. Bootwright does not do that.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Fleet
metadata:
  name: cloud-platform

spec:
  hubs:
    activeClusterRef: hub-east

    passiveClusterRefs:
      - hub-west

  members:
    selector:
      matchLabels:
        role: workload
```

The base cloud example binds `fleet-policies` to `hub-east`. Its
`governance/policies/` content stays there across a Fleet change. The
[Metro-DR profile](../../examples/metro-dr/README.md) binds registration,
peering and workload protection to the Fleet instead.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Manage member clusters from a hub | Red Hat Advanced Cluster Management for Kubernetes. The `acm` add-on installs it on each hub. |
| Place content on member clusters by label | The `Placement` resource of the hub, in content that people keep in Git. |
| Fail over to a passive hub | The vendor's own procedure, done by a person. |

Bootwright delivers the declared resources. The native controllers and operator perform these actions.

## Rules

### The kind

- **FLEET-1** If a cluster appears more than once among the active hub and the passive hubs of a Fleet, Bootwright MUST refuse the input before any change.
- **FLEET-2** If a hub of a Fleet has no add-on run that delivers `fleetHub`, or none that delivers `gitOpsEngine`, Bootwright MUST refuse the input before any change with `bindings.not-delivered` ([bindings](bindings.md)).
  See DEC-82.
- **FLEET-3** Bootwright MUST NOT put an add-on run on a cluster because that cluster is a hub or a member of a Fleet.

- **FLEET-19** Bootwright MUST compare effective membership across Fleets
  and refuse conflicting active hubs for one member before changes
  (`fleet.hub-listed-twice`). Show which bindings follow the active hub and
  which remain pinned to a named cluster. A site label or a changed
  declaration proves neither reachability nor failover.

- **FLEET-21** Before each delivery of a binding that targets a Fleet,
  Bootwright MUST admit `/etc/bootwright/fleets/<context-id>/<fleet>.json`,
  a protected evidence file as [safety](../lifecycle/safety.md#protected-evidence-files)
  states, with the fields of [Fleets file](#fleets-file)
  and at most 15 minutes between `checked` and `expires`. Its `active` and
  `members` MUST equal the recorded cluster IDs of the declared active hub
  and members. For each member Bootwright MUST read the accepted, available
  ACM `ManagedCluster`, match its `id.openshift.io` claim to the recorded
  cluster ID and keep the import under the native owner that `importOwner`
  names. A missing, expired or mismatched file blocks the delivery
  (`safety.unknown-state`).

The verifier who writes the file attests exclusive authority of the active
hub for at most 15 minutes.

### Failover and members

- **FLEET-4** Bootwright MUST NOT start a failover or make a hub active.
- **FLEET-5** Bootwright MUST NOT move a member cluster from one hub to another.
- **FLEET-6** When the operator declares another active hub while no binding and no `GitOpsBinding` targets the Fleet, Bootwright MUST NOT act on any cluster because of that change.

After a person fails over, the operator declares the new active hub in `blueprint`. The declaration only records the fact.

### Fleet targets

A binding with `targets.kind: Fleet` names an add-on whose target kind is `Fleet`. Such an add-on has only `k8s` steps: [packages](packages.md) refuses the others. A `GitOpsBinding` with `destination.kind: Fleet` resolves to the engine of the active hub ([engine](engine.md)).

- **FLEET-7** Where a binding targets a Fleet, Bootwright MUST resolve the target to the engine of the cluster that `spec.hubs.activeClusterRef` names.
  See DEC-82.
- **FLEET-8** Where a binding targets a Fleet, Bootwright MUST write the content of each step to `<add-on>/fleets/<fleet>/<step>/` and its Application file to `argocd/clusters/<active hub>/`.
  See DEC-82.
- **FLEET-9** When Bootwright writes the step folder of an add-on run on a Fleet, it MUST NOT inject hub names. Only a Helm step explicitly
  requesting the `members` fact may receive the sorted member names. Require
  the pinned list to match the current Fleet. A changed roster requires
  a reviewed change in Git before applying the step.
  See DEC-82.
- **FLEET-10** Where a binding targets a Fleet, Bootwright MUST count the active hub as part of the identity of each `k8s` step of its add-on run, so that a step on a new active hub has no record.
  See DEC-82.
- **FLEET-11** Before acting on a new active hub, Bootwright MUST take
  from the attested fleets file (FLEET-21) only the facts it cannot
  observe: one active writer and the fencing of the former hub (`fencing`),
  restored management state (`recovery`) and the native owner of each
  import (`importOwner`). By native observation it MUST verify the active
  hub's recorded cluster ID, member access through each `ManagedCluster`,
  storage availability and Git access for the affected services. A changed
  declaration, a timeout or an acceptance id cannot prove any of these
  facts. If a fact is unproved, block the move with `safety.unknown-state`.
- **FLEET-12** For an approved move, Bootwright MUST stage the existing
  fleet content on the verified new hub under the [handover rules](engine.md).
  Recheck fencing immediately before any write. Move the verified
  Application entries in one [conditional commit](git.md) per
  repository as a `data-loss` effect requiring the acceptance id. A moved
  head blocks the change. Across repositories preserve fencing until each
  transfer has been verified.
- **FLEET-13** Bootwright MUST verify the identity of each former child
  before deleting it without cascading to workloads. Prove the old root
  consumed the removal or keep that writer disabled. If the old hub is
  unreachable, record pending cleanup and require it before readmission.
  A partial move resumes from observed entries and child identities.
  Do not report site recovery while any required access, data or transfer
  check is unresolved.

The step folder stays under the fleet name. The native management and storage
systems retain placement, data replication, fencing and failover authority.
Bootwright never treats a passive hub declaration as a restoration test.

### What Bootwright does not do

- **FLEET-14** Bootwright MUST NOT import a member cluster into a hub.
  See DEC-83.
- **FLEET-15** Bootwright MUST NOT write the labels of a member cluster to a hub.
  See DEC-83.

### Site recovery

- **FLEET-16** Bootwright MUST leave replication, fencing, failover and
  failback to the vendor controllers and operator. For the multi-site
  example, GitOps manages the IBM Fusion Data Foundation and ACM Metro-DR
  custom resources. Review changes in Git. Verify live fencing and
  replication before authorizing recovery. A merged change, a stretched
  storage cluster or a passive hub alone proves no recovery capability.
- **FLEET-17** Bootwright MUST leave hub backup and restore to the
  supported vendor procedure. It MUST NOT treat a passive hub, a hub backup
  or a restored hub as evidence of member access or of restored management
  state; before acting on a restored hub it verifies both under FLEET-11.
- **FLEET-18** Bootwright MUST NOT infer a second Git server from a passive
  hub. Before resuming reconciliation on a surviving site, Bootwright MUST
  verify that the declared Git endpoint answers, serves the intended
  revision and accepts the required credentials. Until then it MUST keep
  the affected children pinned (`safety.unknown-state`).

Before claiming site recovery, the operator rehearses restoration of
management state and member access independently of workload recovery,
and qualifies the storage mode, the hub recovery procedure and the
reachable Git endpoint for the surviving site.

The optional [Ceph backup profile](../../addons/acm-ceph-backup-storage/README.md)
uses a dedicated RGW bucket and the same prefix on the participating hubs.
It places the gateway CA with the OADP credentials on each hub. Wait for
an available storage location before scheduling backups. Opt into passive
sync only after verifying a complete backup and a standby with no active
writer. A bucket on the protected storage system shares its failure domain.

DEC-84 applies per deployment. After Git server loss, use the verified
[recovery material](../lifecycle/state.md) and `recovery activate --point <point-id>`
for controller recovery.

The [Metro-DR packages](../../examples/metro-dr/README.md) state their own
contract, and their package tests check it: synchronous peering is limited
to two distinct managed members of one Fleet and one policy. Generated
DRClusters, S3 credentials and controller-owned placement decisions stay
with their native owners. Passive restore needs a separate opt-in. The
packages reject an active schedule on a passive hub and passive restore on
a declared active hub. A declared role never proves live ownership. No
package requests activation, fencing, failover or relocation as an
installation side effect.

## Scenarios

### FLEET-S1 The Fleet of the example platform is accepted

Proves: FLEET-1, FLEET-2.

- Given the Fleet `cloud-platform` with the hubs `hub-east` and `hub-west`
- And the bindings `cluster-management` and `gitops-engine` select both hubs
- When the operator runs `bootwright validate`
- Then the Fleet raises no diagnostic

### FLEET-S2 A hub without an engine

Proves: FLEET-2.

- Given the binding `gitops-engine` selects only `hub-east`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `bindings.not-delivered` and names `hub-west`

### FLEET-S3 A hub listed twice

Proves: FLEET-1.

- Given `hub-east` is the active hub and is also in `passiveClusterRefs`
- When the operator runs `bootwright apply`
- Then Bootwright refuses the command with `fleet.hub-listed-twice`
- And it changes nothing

### FLEET-S4 A new active hub, nothing bound to the Fleet

Proves: FLEET-4, FLEET-5, FLEET-6.

- Given a person has failed over to `hub-west` the vendor's way
- And the operator declares `hub-west` as the active hub
- When the operator runs `bootwright apply`
- Then no step acts on any cluster because of that change
- And no member cluster moves from one hub to another

### FLEET-S5 A fleet target follows the active hub

Proves: FLEET-7, FLEET-8, FLEET-10, FLEET-11, FLEET-12, FLEET-13.

- Given a binding that targets the Fleet `cloud-platform`, with a package whose target kind is `Fleet`
- And its Application file is in `argocd/clusters/hub-east/`
- And the old writer is fenced and native evidence confirms one active hub, member access, storage and Git
- When the operator declares `hub-west` as the active hub and runs `bootwright apply` with the acceptance id
- Then Bootwright writes the Application file in `argocd/clusters/hub-west/`
- And in the same commit it deletes the file under `argocd/clusters/hub-east/`
- And, when `hub-east` answers, it deletes the Application of that file on `hub-east`
- And the step folder under `<add-on>/fleets/cloud-platform/` stays where it is

### FLEET-S6 No import of a member

Proves: FLEET-14, FLEET-15.

- Given the cluster `ocp-east` is a member cluster by its label `role: workload`
- And no hub manages it
- When the operator runs `bootwright apply`
- Then Bootwright does nothing to join `ocp-east` to a hub
- And it writes no label of `ocp-east` to `hub-east`

### FLEET-S7 An unreachable old hub

Proves: FLEET-11, FLEET-12, FLEET-21.

- Given the operator names a new active hub while the old one is unreachable
- When no independent evidence proves the old hub is fenced
- Then the move is blocked and no new child or Git commit is created
- When the fleets file names the new hub but a member's `ManagedCluster` claims another cluster ID
- Then the move stays blocked with `safety.unknown-state`

### FLEET-S8 Overlapping selectors

Proves: FLEET-19.

- Given two Fleets with different active hubs
- When a member gains a label matching both
- Then validation names both Fleets and the member before any route changes

### FLEET-S9 Qualify site recovery independently

Proves: FLEET-11, FLEET-16, FLEET-17, FLEET-18.

Rehearse site loss and return with the vendor controllers. Verify the
Git-managed policies, one active writer, workload data integrity, restored
hub state, member access and the surviving Git endpoint. Withhold the
recovery claim if Git is unavailable even when the workload starts.
The live rehearsal is required for each supported topology.

### FLEET-S10 A protected pair

Proves: FLEET-9, FLEET-16, FLEET-17.

Render the two selected members behind the active hub. Check that only
the active hub gets the policy and the passive restore skips managed
clusters. Replace a member in the blueprint without migrating the pinned
layer. Reject the obsolete peer list. Verify protection, backup freshness
and exclusive authority on a live deployment separately.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `fleet.hub-listed-twice` | refused | FLEET-1 | Name each hub once in the Fleet, then run the command again. |

A hub without `fleetHub` or `gitOpsEngine` (FLEET-2) is reported with
`bindings.not-delivered`, which [bindings](bindings.md) owns.

## Fields

### Fleet

A Fleet names the hubs and the member clusters of one fleet.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.hubs.activeClusterRef` | string | yes | | live | The name of the active hub, an `OpenShiftCluster`. |
| `spec.hubs.passiveClusterRefs` | list of string | no | empty | live | The names of the passive hubs, `OpenShiftCluster` objects. |
| `spec.members.names` | list of string | no | | live | The member clusters by name, `OpenShiftCluster` objects. Exactly one of `names` or `selector`. |
| `spec.members.selector` | selector | no | | live | The member `OpenShiftCluster` objects by label, as `matchLabels` or `matchExpressions`. Exactly one of `names` or `selector`. |

A Fleet without `spec.members` has no member clusters.

### Fleets file

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `fleet` | `Fleet/<name>`. |
| `active` | The recorded cluster ID of the active hub. |
| `members` | Map of each member name to its recorded cluster ID. |
| `importOwner` | Name of the native owner that keeps the member imports. |
| `fencing` | Identifier of the external evidence that the former hub cannot write, nonempty. |
| `recovery` | Identifier of the external evidence that hub management state was restored, nonempty. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. |
