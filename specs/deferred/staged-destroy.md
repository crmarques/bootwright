# Staged destroy

This page holds only the parts of `bootwright destroy --from-stage` and of the
apply that restores what it takes back that no slice has delivered. It
authorizes nothing: only an item in an active slice does. The delivered
program ([D288](../milestones/backlog.md#d288)) is owned by
[state reconciliation](../state-reconciliation.md#staged-destroy), its
[restoring apply](../state-reconciliation.md#restoring-apply),
[removal on kept nodes](../openshift-clusters.md#removal-on-kept-nodes) and
[a never-used cluster on kept hosts](../ceph.md#a-never-used-cluster-on-kept-hosts);
the [change route](../project.md#design-priorities-and-non-goals) built on it
is the supported way to change an object that exists
([D298](../milestones/backlog.md#d298)). Each slice promotes its part into the
owning spec in its own commit and deletes that part from this page.
The generated table of kept and released modes states delivered behaviour and
is held by a test; it stays here until the owner moves it.

## The trimmed resting state

- After every registration the log area still fits one whole removal of what
  the context owns. A staged destroy and its restore cost two operation
  directories, and nothing is pruned. At the bound the command refuses and
  names the whole destroy.
- A settle that drops a step reading a kept producer's output refuses
  `apply.settle-reads-kept-output` today. A settle that revokes that output,
  so a CephConsumer's export could drop with its kept CephCluster, is owed
  after the consumer revocation and the per-step take-back it needs.

## CLI

- `--dry-run` shows the steps taken back under a header per stage.

## What a staged scope still refuses

Each row names what a staged destroy still refuses and the item or decision
that unlocks it.

| Case | What is open | Unlocked by |
| --- | --- | --- |
| KubeVirt node Machines on a host cluster of the context after a boot | Refuse `destroy.stage-keeps-host`: the root-disk reset lends no host access | [B1890](../milestones/m1.md#b1890) |
| A kept vSphere Machine whose root disk a step needs blanked | Refuses `destroy.stage-keeps-host`, since vSphere resets no root disk | [B733](../milestones/m9.md#b733) |
| A never-used Ceph cluster whose scope deletes or releases only some of its hosts | Refuses | [B1895](../milestones/m2.md#b1895) |
| A Ceph cluster that handed out access | Refuses `destroy.stage-keeps-host` until the serving-cluster contract | [B491](../milestones/m2.md#b491) |
| One add-on instance taken back online from a cluster that stays | Instances retire offline with their cluster's install; the online removal is implemented and parked | [B2429](../milestones/backlog.md#b2429) |

## Kept and released modes

Each step of a destroy plan freezes two modes beside its other inverse
members. `onKept` is what taking the step back does while its hosts stay:
`untouched`, `records`, `blank`, `online`, `with-cluster` or `refuses`, the
result and stop of each in the
[kept-host admission](../state-reconciliation.md#kept-host-admission).
`onReleased` is the static coverage verdict of the plan for the step's effect
when its hosts are released: `leaves` when no retirement is needed or a
deletion or waiver meets it, `erase` when only an erase meets it, `refuses`
when nothing the plan offers meets it.

A staged destroy over hosts it all releases does not read `onReleased`. It
admits the step from its record answer (`records`, `blank` and `online`
steps) or its disk reread answer (any other mode whose binding has one), and
settles when neither refuses, so a row with `onReleased` `refuses` settles or
refuses as its last column says, not because of that mode. Making `refuses`
refuse on released hosts is stricter than today, and is undecided.

The table is generated: one row per binding and frozen pair over every corpus
whole removal. It is held by
`TestTheKeptAndReleasedModesTableMatchesTheDeclarations`, which
`./scripts/go test ./cmd/bootwright -run TestTheKeptAndReleasedModesTableMatchesTheDeclarations -update`
rewrites.

| Kind | Implementation | `onKept` | `onReleased` | Declared reason | On released hosts |
| --- | --- | --- | --- | --- | --- |
| ArtifactServer | artifact-server-nginx-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| ArtifactServer | mirror-files-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| CephClient | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephClient | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephCluster | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephCluster | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephCluster | storage-ceph-host-v1 | `online` | `erase` | none | record answer |
| CephCluster | storage-ceph-host-v1 | `online` | `leaves` | none | record answer |
| CephCluster | storage-ceph-image-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| CephCluster | storage-ceph-physical-retirement-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| CephConsumer | ceph-export-v1 | `online` | `erase` | none | record answer |
| CephConsumer | ceph-export-v1 | `online` | `leaves` | none | record answer |
| CephFilesystem | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephFilesystem | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephNFSExport | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephNVMeoFSubsystem | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephObjectBucket | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephObjectGateway | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephObjectGateway | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephObjectUser | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephPlacementPolicy | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephPlacementPolicy | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephPool | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephPool | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephRBDImage | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephRBDImage | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| CephReplication | storage-ceph-replication-v1 | `online` | `leaves` | none | record answer |
| CephSMBResource | storage-ceph-smb-v1 | `online` | `leaves` | none | record answer |
| CephSignOn | storage-ceph-signon-v1 | `online` | `erase` | none | record answer |
| CephSignOn | storage-ceph-signon-v1 | `online` | `leaves` | none | record answer |
| CephSubvolume | storage-ceph-core-v1 | `online` | `erase` | none | record answer |
| CephSubvolume | storage-ceph-core-v1 | `online` | `leaves` | none | record answer |
| ClusterAddonBinding | addon-instance-v1 | `with-cluster` | `leaves` | none | settles |
| DNSServer | dns-server-dnsmasq-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Environment | controller-prerequisites | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| InfraProvider | substrate-host-kubevirt-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| InfraProvider | substrate-host-libvirt-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-baremetal-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-enrollment-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-hardware-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-kubevirt-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-libvirt-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | machine-vsphere-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | os-host-firewall-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | os-host-firewall-v1 | `refuses` | `refuses` | it states no removal of its own on a Machine that stays | settles, not `refuses` |
| Machine | os-host-selinux-v1 | `untouched` | `leaves` | none | settles |
| Machine | os-install-anaconda-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Machine | os-provided-hostname-v1 | `untouched` | `leaves` | none | settles |
| Machine | os-provided-registration-v1 | `untouched` | `leaves` | none | settles |
| Machine | os-provided-time-v1 | `untouched` | `leaves` | none | settles |
| Machine | os-provided-update-v1 | `untouched` | `leaves` | none | settles |
| Machine | physical-erase-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| MachineInstallProfile | os-package-tree-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| NTPServer | ntp-server-chrony-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| OpenShiftCluster | cluster-install-agent-v1 | `records` | `leaves` | none | record answer |
| OpenShiftCluster | cluster-media-agent-v1 | `records` | `leaves` | none | record answer |
| OpenShiftCluster | mirror-release-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| OpenShiftClusterNetwork | cluster-network-v1 | `online` | `leaves` | none | record answer |
| Proxy | proxy-squid-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Registry | mirror-images-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
| Registry | registry-distribution-v1 | `refuses` | `leaves` | it states no removal of its own on a Machine that stays | settles |
