# Fleet management

- **Area:** `fleet` (rules `FLEET-n`, codes `fleet.*`)
- **Owns:** `Fleet` hubs and members, the active destination, safe changes of
  the active hub
- **Related:** [bindings](bindings.md), [engine](engine.md),
  [packages](packages.md), [evidence](../lifecycle/evidence.md)
- **Background:** `knowledge_base/operations/metro-dr.md`

## Model

A fleet is a set of clusters with their hubs. A hub is a Kubernetes cluster
that manages other clusters.

| Part | Meaning |
| --- | --- |
| Active hub | The hub that manages the member clusters now. A fleet target resolves to its engine. |
| Passive hub | A hub that is ready to become active. A person fails over to it. |
| Member cluster | A Kubernetes cluster that a hub manages. |

A `Fleet` declares topology. Checking or recording it creates nothing and
proves no promotion. A binding that targets the Fleet resolves through the
verified active hub, and its records follow its delivery.

The product that manages members is an extension. An add-on installs it on
each hub and delivers the capability `fleetHub`. The hub places fleet content
on members by label, from content that people keep in Git. Bootwright does
not do that. Add-ons of one cluster stay bound to that cluster.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Fleet
metadata:
  name: main

spec:
  hubs:
    activeClusterRef: hub

    passiveClusterRefs:
      - hub-b

  members:
    selector:
      matchLabels:
        role: workload
```

A Fleet without `spec.members` has no member clusters.

| Who | Does |
| --- | --- |
| Bootwright | Delivers fleet content to the verified active hub. Moves its children after a proved failover. |
| Operator, or content in Git | Imports members, sets their labels on the hub, declares the active hub. |
| Vendor controllers and a person | Placement, replication, fencing, failover, failback, backup and restore of the hub. |

## Rules

### The kind

- **FLEET-1** If a cluster appears more than once among the active hub and the
  passive hubs of a Fleet, Bootwright MUST refuse the input before any change
  (`fleet.hub-listed-twice`).
- **FLEET-2** If a hub of a Fleet has no add-on run that delivers `fleetHub`,
  or none that delivers `gitOpsEngine`, Bootwright MUST refuse the input
  before any change with `bindings.not-delivered` ([bindings](bindings.md)).
  See DEC-82.
- **FLEET-3** Bootwright MUST NOT put an add-on run on a cluster because that
  cluster is a hub or a member of a Fleet.
- **FLEET-19** Bootwright MUST compare effective membership across Fleets and
  refuse two active hubs for one member before any change
  (`fleet.hub-listed-twice`). It MUST show which bindings follow the active
  hub and which stay on a named cluster. A site label or a changed
  declaration proves neither reachability nor failover.

### Failover and members

- **FLEET-4** Bootwright MUST NOT start a failover or make a hub active.
- **FLEET-5** Bootwright MUST NOT move a member cluster from one hub to
  another.
- **FLEET-6** When the operator declares another active hub while no binding
  and no `GitOpsBinding` targets the Fleet, Bootwright MUST NOT act on any
  cluster because of that change.
- **FLEET-14** Bootwright MUST NOT import a member cluster into a hub. See
  DEC-83.
- **FLEET-15** Bootwright MUST NOT write the labels of a member cluster to a
  hub. See DEC-83.

After a person fails over, the operator declares the new active hub in
`blueprint`. The declaration only records the fact.

### Fleet targets

A binding with `targets.kind: Fleet` names an add-on whose target kind is
`Fleet`. Such an add-on has only `k8s` steps: [packages](packages.md) refuses
the others. A `GitOpsBinding` with `destination.kind: Fleet` resolves to the
engine of the active hub ([engine](engine.md)). See DEC-82.

- **FLEET-24** Where an add-on states `target.hubRole`, Bootwright MUST block a
  binding of it (`bindings.invalid`) unless at least one Fleet lists the target
  as a hub, and every Fleet that lists it gives it that role.
- **FLEET-7** Where a binding targets a Fleet, Bootwright MUST resolve the
  target to the engine of the cluster that `spec.hubs.activeClusterRef` names.
- **FLEET-8** Where a binding targets a Fleet, Bootwright MUST write the
  content of each step to `<add-on>/fleets/<fleet>/<step>/`, and its engine
  file to the [engine folder](engine.md) of the active hub. The step folder
  stays under the fleet name when the hub changes.
- **FLEET-9** Bootwright MUST NOT inject hub names into a step folder of a
  Fleet. Only a Helm step that asks for the `members` fact receives the
  sorted member names. The pinned list MUST match the current Fleet. A
  changed list needs a reviewed change in Git before the step is applied.
- **FLEET-10** Where a binding targets a Fleet, the active hub MUST be part of
  the identity of each `k8s` step of its add-on run. So a step on a new
  active hub has no record.
- **FLEET-21** Before each delivery of a binding that targets a Fleet,
  Bootwright MUST prove that the declared active hub has the recorded cluster
  ID, and that every other hub of the Fleet manages no member. A hub that was
  active before and does not answer needs a recorded admission of its fencing
  (SAFETY-84) or, when none is recorded, the [fencing
  file](../lifecycle/evidence.md#fencing-file) of FLEET-11. Without the proof
  the delivery is blocked (`safety.unknown-state`, or
  `safety.fencing-required` when only the file is missing).
- **FLEET-22** Before each such delivery, Bootwright MUST call the read-only
  `check` of the [gate](../core/interfaces.md) on the step that delivers
  `fleetHub` on the active hub. That gate reads each member's entry on the
  hub. The entry must be accepted and available, name the recorded cluster
  ID, and keep the import under the native owner that
  `Fleet.spec.importOwner` names. A
  member that is not proved, or a step without such a gate, blocks the
  delivery (`safety.unknown-state`).

### A new active hub

- **FLEET-11** Before it acts on a new active hub, Bootwright MUST have proof
  of each fact of this table. If one is not proved, it blocks the move. A
  changed declaration, a timeout or an acceptance id proves none of them.

  | Fact | Proof |
  | --- | --- |
  | The former hub can no longer write | It answers, and the gate reads that it manages no member. When it does not answer: the [fencing file](../lifecycle/evidence.md#fencing-file) with the subject `fleet-<name>` (SAFETY-79) |
  | The management state is restored | What the gate of FLEET-22 reads on the new hub, and the confirmation `data-restored` |
  | The cluster ID of the active hub, access to each member and the owner of its import (FLEET-22), storage and Git access of the affected services | Native observation |

- **FLEET-12** For an approved move, Bootwright MUST stage the existing fleet
  content on the verified new hub under the [hand-off rules](engine.md), and
  check the fencing again immediately before any write. It MUST move the
  verified engine files in one [conditional commit](git.md) to the engine
  repository, as a `data-loss` effect that needs the acceptance id. A head that
  moved blocks the change. Fencing stays until the transfer of every pair is
  verified.
- **FLEET-13** Bootwright MUST verify the identity of each former child before
  it deletes it, without a cascade to workloads. It MUST prove that the old
  root consumed the removal, or keep that writer disabled. If the old hub
  does not answer, it records pending cleanup and requires it before that hub
  is admitted again. A partial move continues from the observed files and
  child identities.
- **FLEET-23** Bootwright MUST NOT report site recovery while a required
  check of access, data or transfer is open.

### Site recovery

- **FLEET-16** Bootwright MUST leave replication, fencing, failover and
  failback to the vendor controllers and the operator. Live fencing and
  replication are verified before a recovery is authorized. A merged change,
  a storage cluster over several sites or a passive hub proves no recovery
  capability.
- **FLEET-17** Bootwright MUST leave hub backup and restore to the supported
  vendor procedure. It MUST NOT treat a passive hub, a hub backup or a
  restored hub as evidence of member access or of restored management state;
  before acting on a restored hub it verifies both under FLEET-11.
- **FLEET-18** Bootwright MUST NOT infer a second Git server from a passive
  hub. Before the engine continues on a surviving site, Bootwright MUST
  verify that the declared Git endpoint answers, serves the intended commit
  and accepts the required credentials. Until then it MUST keep the affected
  children pinned (`safety.unknown-state`).

Before the operator claims site recovery, they rehearse the restore of
management state and member access apart from the recovery of workloads. They
also qualify the storage mode, the hub recovery procedure and a Git endpoint
that the surviving site can reach. DEC-84 applies per deployment. After the
loss of the Git server, use the verified
[recovery material](../lifecycle/recovery.md) with
`recovery activate --point <point-id>`.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `fleet.hub-listed-twice` | refused | FLEET-1, FLEET-19 | Name each hub once in the Fleet, and give each member one active hub. Then run the command again. |

## Kinds

- [Fleet](../../apis/core/Fleet.yaml): the hubs and the member clusters of one
  fleet.
