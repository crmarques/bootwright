# Fleet

A Fleet names a set of clusters with their hubs: one active hub, any number of passive hubs, and the member clusters that the hubs manage. Bootwright checks the declaration. Where a binding targets a Fleet, the Fleet decides which engine applies the content. Bootwright starts no failover, imports no member into a hub and does not recover the fleet after a site is lost.

- **Area:** `fleet` (rules `FLEET-n`, codes `fleet.*`)
- **Owns:** the `Fleet` kind; the checks of its hubs; how a fleet target of a binding resolves and where its content goes in Git; what Bootwright does not do for a fleet.
- **Related:** [bindings](bindings.md), [engine](engine.md), [git](git.md), [packages](packages.md), [objects](../api/objects.md), [apply](../lifecycle/apply.md), [safety](../lifecycle/safety.md), [decisions](../decisions.md)

## Scope

Out of this file:

- The fields of a binding, the check that its `targets.kind` matches the target kind of its add-on, and its add-on runs: [bindings](bindings.md).
- The engine, the `GitOpsBinding` kind and how its `destination.kind: Fleet` resolves, the root Application and the hand-off: [engine](engine.md).
- The target kind `Fleet` of an add-on, the step types it allows, and its target facts: [packages](packages.md).
- How Bootwright writes to a repository, and the rest of its layout: [git](git.md).
- References to objects that do not exist, and selectors: [objects](../api/objects.md).
- The acceptance id of a sensitive effect: [safety](../lifecycle/safety.md).
- The rebuild of a lost cluster or Git server: [apply](../lifecycle/apply.md).

## Model

A hub is an OpenShift cluster that manages other clusters. A Fleet groups the hubs and the clusters that they manage.

| Part | Meaning |
| --- | --- |
| Active hub | The hub that manages the member clusters now. A fleet target resolves to its engine. |
| Passive hub | A hub that is ready to take over. A person fails over to it. |
| Member cluster | An OpenShift cluster that a hub manages. |

A Fleet itself creates no native object, no step and no record. Bootwright reads it in two ways: it checks the hubs, and it follows the active hub for a binding that targets the Fleet.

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

No binding of the example platform targets this Fleet. The binding `fleet-policies` names the hub `hub-east`. Its content is in `governance/policies/`, and the hub places it on the member clusters by label.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Manage member clusters from a hub | Red Hat Advanced Cluster Management for Kubernetes. The `acm` add-on installs it on each hub. |
| Place content on member clusters by label | The `Placement` resource of the hub, in content that people keep in Git. |
| Fail over to a passive hub | The vendor's own procedure, done by a person. |

Bootwright drives none of these for a Fleet.

## Rules

### The kind

- **FLEET-1** If a cluster appears more than once among the active hub and the passive hubs of a Fleet, Bootwright MUST refuse the input before any change.
- **FLEET-2** If a hub of a Fleet has no add-on run that delivers `fleetHub`, or none that delivers `gitOpsEngine`, Bootwright MUST refuse the input before any change with `bindings.not-delivered` ([bindings](bindings.md)).
  Rests on DEC-82.
- **FLEET-3** Bootwright MUST NOT put an add-on run on a cluster because that cluster is a hub or a member of a Fleet.

### Failover and members

- **FLEET-4** Bootwright MUST NOT start a failover or make a hub active.
- **FLEET-5** Bootwright MUST NOT move a member cluster from one hub to another.
- **FLEET-6** When the operator declares another active hub while no binding and no `GitOpsBinding` targets the Fleet, Bootwright MUST NOT act on any cluster because of that change.

After a person fails over, the operator declares the new active hub in `blueprint`. The declaration only records the fact.

### Fleet targets

A binding with `targets.kind: Fleet` names an add-on whose target kind is `Fleet`. Such an add-on has only `k8s` steps: [packages](packages.md) refuses the others. A `GitOpsBinding` with `destination.kind: Fleet` resolves to the engine of the active hub ([engine](engine.md)).

- **FLEET-7** Where a binding targets a Fleet, Bootwright MUST resolve the target to the engine of the cluster that `spec.hubs.activeClusterRef` names.
  Rests on DEC-82.
- **FLEET-8** Where a binding targets a Fleet, Bootwright MUST write the content of each step to `<add-on>/fleets/<fleet>/<step>/` and its Application file to `argocd/clusters/<active hub>/`.
  Rests on DEC-82.
- **FLEET-9** When Bootwright writes the step folder of an add-on run on a Fleet, it MUST NOT write the name of a hub or of a member cluster into it.
  Rests on DEC-82.
- **FLEET-10** Where a binding targets a Fleet, Bootwright MUST count the active hub as part of the identity of each `k8s` step of its add-on run, so that a step on a new active hub has no record.
  Rests on DEC-82.
- **FLEET-11** Before acting on a new active hub, Bootwright MUST verify
  native evidence of one active writer, fencing of the former hub, member
  access and restored management state. Verify storage availability and
  Git access for the affected services. A changed declaration, a timeout
  or an acceptance id cannot prove any of these facts. If evidence is
  incomplete, block the move with `safety.unknown-state`.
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
  Rests on DEC-83.
- **FLEET-15** Bootwright MUST NOT write the labels of a member cluster to a hub.
  Rests on DEC-83.
- **FLEET-16** Bootwright MUST NOT set up disaster recovery between the sites of a fleet.
  Rests on DEC-84.
- **FLEET-17** Bootwright MUST NOT back up a hub.
  Rests on DEC-84.
- **FLEET-18** Bootwright MUST NOT build a second Git server on a passive hub.
  Rests on DEC-84.

A person, or content in Git, joins a member cluster to a hub, sets the labels that a `Placement` reads, and runs the vendor's recovery. After Git server loss, use `apply --recover <point-id>` with the verified [recovery material](../lifecycle/state.md).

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

Proves: FLEET-11, FLEET-12.

- Given the operator names a new active hub while the old one is unreachable
- When no independent evidence proves the old hub is fenced
- Then the move is blocked and no new child or Git commit is created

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
