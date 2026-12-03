# Staged destroy

This page holds only the parts of `bootwright destroy --stage` and of the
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

## The trimmed resting state

- After every registration the log area still fits one whole removal of what
  the context owns. A staged destroy and its restore cost two operation
  directories, and nothing is pruned. At the bound the command refuses and
  names the whole destroy.

## CLI

- `--dry-run` shows the steps taken back under a header per stage.

## What a staged scope still refuses

Each row names what a staged destroy still refuses and the item or decision
that unlocks it.

| Case | What is open | Unlocked by |
| --- | --- | --- |
| KubeVirt node Machines on a host cluster of the context after a boot | Refuse `destroy.stage-keeps-host`: the root-disk reset lends no host access | [B1890](../milestones/m1.md#b1890) |
| A never-used Ceph cluster whose scope deletes or releases only some of its hosts | Refuses | [B1895](../milestones/m2.md#b1895) |
| A Ceph cluster that handed out access | Refuses `destroy.stage-keeps-host` until the serving-cluster contract | [B491](../milestones/m2.md#b491) |
| One add-on instance taken back online from a cluster that stays | Instances retire offline with their cluster's install | [B769](../milestones/backlog.md#b769) |
| Physical OpenShift nodes after a boot | A staged destroy of one OpenShift cluster releases its own bare-metal nodes while Ceph and the other cluster stay, and the cluster's Ceph consumer key and volumes stay as named residue until the restore or the whole destroy ([D298](../milestones/backlog.md#d298) (14) and (15)) | audit 010 package WP4.8 |
