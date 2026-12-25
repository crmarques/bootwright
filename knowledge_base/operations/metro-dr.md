# Metro disaster recovery with Data Foundation

**Not part of Bootwright.** Bootwright can build the two clusters, the stretched Ceph
and a hub. Pairing, fail-over and recovery are work of a person with the tools of the
vendor. Nothing of this page was run.

- **Source:** documents and sources of the vendors, read in 2026. Check the releases
  again before you use it.

## Before you decide

- [Red
  Hat](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/4.22_release_notes/deprecated_features)
  deprecates an external Red Hat Ceph Storage with ODF in 4.22. The last release that
  supports it is 4.23. Ask IBM about its own plan for Fusion.
- The recovery of a **hub** is only a Technology Preview, in the guides of [Red
  Hat](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/metro-dr-solution)
  and
  [IBM](https://www.ibm.com/docs/en/fusion-software/2.13.0?topic=foundation-requirements-enabling-metro-dr).
  When you cannot accept that, put the hub outside of both sites.
- Get the combination confirmed in writing: OpenShift, FDF, Ceph, ACM with its engine,
  OADP and OpenShift GitOps. The [support matrix of
  IBM](https://www.ibm.com/support/pages/support-matrix-ibm-fusion-sds-versions) does
  not confirm the topology.
- Less than 10 ms between the data sites, and an arbiter on a third site.
- One GitLab shares its fate with the site where it runs. A clone of the repositories
  cannot serve Argo CD.

## Parts and their owners

| Part | Who does it |
| --- | --- |
| Two clusters on two sites, one stretched pool, one export per site | FDF and Ceph. The exporter of the vendor runs once per site: the same `--rbd-data-pool-name`, another `--run-as-user`, the own `--rgw-endpoint`. |
| One hub per site | ACM, OADP, FDF Multicluster Orchestrator. Only **one** hub writes backups, to a place outside of both sites. |
| Pair and policy | Orchestrator and DR Hub: `MirrorPeer`, `DRCluster`, `DRPolicy`. |
| Protection of one application | An ApplicationSet with a `Placement` of one cluster, and a `DRPlacementControl` |

## Traps

- Use the default storage class and the default RADOS namespace for protected volumes.
- `spec.cidrs` of both `DRCluster` objects must hold the address of **every** client of
  the storage, also of control plane nodes that run pods. Else the fencing misses one.
- The `Placement` needs the annotation
  `cluster.open-cluster-management.io/experimental-scheduling-disable: "true"` before
  the protection.
- Never change a pair that works, for example from synchronous to asynchronous. Never
  put a fail-over into Git as the wanted state.
- `selfHeal` and `prune` are off for these objects. A new commit still changes them:
  stop their sync before a fail-over.
- The restore of the passive hub also brings Secrets. Before it, make sure that it
  cannot manage the clusters or write a second backup.
- "Enabled" does not say that a backup is new. Look at the time of the last good one.

## Drills

| Drill | See before you go on |
| --- | --- |
| Planned move | Both clusters are healthy. Afterwards the place, the data and the traffic are right. |
| Loss of one site | The other site has quorum, paths and room. The lost one is fenced **before** the fail-over. |
| The active hub is lost too | The old one cannot write any more. Then restore on the passive one, and compare the protected applications with Git. |
| The Git server is lost | Stop the affected syncs. Bring Git back, then check commit, login and rights. |
| The old hub comes back | Take its writers away first, then one backup owner, then a new passive copy. |

Vendor: [business continuity of
ACM](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/pdf/business_continuity/Red_Hat_Advanced_Cluster_Management_for_Kubernetes-2.16-Business_continuity-en-US.pdf),
[sample
application](https://github.com/red-hat-storage/ocm-ramen-samples/tree/main/workloads/deployment/odr-metro-rbd).
