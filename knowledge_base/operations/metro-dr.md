# Metro disaster recovery: support, gates and drills

- **Rules:** FLEET-21, ENGINE-38
- **Source:** vendor documents and sources, linked below. No run on real
  clusters. Check the releases and links again before you use them.

What the vendors support, the checks between the stages, and the drills of the
[Metro example](../../apis/examples/metro-dr/README.md).

## Support and design

[IBM's support
matrix](https://www.ibm.com/support/pages/support-matrix-ibm-fusion-sds-versions)
lists FDF with Fusion 2.14.0 on OCP 4.22. That service matrix does not certify
the DR topology or exact CSVs. [IBM's Fusion 2.13 Metro
requirements](https://www.ibm.com/docs/en/fusion-software/2.13.0?topic=foundation-requirements-enabling-metro-dr)
describe co-located hubs and classify hub recovery as Technology Preview. The
[4.22 Metro
guide](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/metro-dr-solution)
also marks Metro hub recovery as preview. [Red Hat's deprecation
notice](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/4.22_release_notes/deprecated_features)
covers external ODF with Red Hat Ceph Storage beginning in 4.22. The last
supported release for that combination is 4.23. Confirm IBM's external FDF
lifecycle and provider-mode migration path independently.

[Red Hat's ACM 2.16 matrix](https://access.redhat.com/kb/7136928)
lists OCP 4.22 and pairs ACM with MCE 2.11. Get written confirmation
of the IBM Fusion, FDF, IBM Storage Ceph,
OCP, Virtualization, ACM, MCE, GitOps and OADP release combination, including
virtualized hubs on the protected clusters. Check the IBM catalog digest,
actual channels and CSVs before installation. For a production requirement
that excludes preview recovery, place the active management hub outside
both failure domains and qualify its backup separately.

| Scope | Native owner | Git-managed configuration |
| --- | --- | --- |
| Two bare-metal clusters in separate sites | FDF and IBM Storage Ceph | [External storage](../../apis/examples/metro-dr/input-files/storage/addonbinding-metro-storage.yaml) on the same stretched pool, a separate export per site and a monitor-only arbiter at the third site |
| One virtual hub per site | ACM, OADP and FDF Multicluster Orchestrator | [Hub components](../../apis/examples/metro-dr/input-files/hubs/), one active backup schedule and separate OADP credentials |
| Verified active hub | Multicluster Orchestrator and DR Hub | [One pair](../../apis/examples/metro-dr/input-files/policy/) per dedicated Fleet and hub, independent of which hub is active |
| One application | ACM pull ApplicationSet, GitOps and DR Hub | [One protection binding](../../apis/examples/metro-dr/input-files/protect/) per existing single-cluster Placement |
| Isolated passive hub | ACM backup operator | [Optional passive sync](../../apis/examples/metro-dr/input-files/passive/) with managed-cluster activation skipped |

Each package uses the same `AddonBinding` and delivery flow as other
built-ins. Cluster bindings install components that stay on each hub.
Fleet bindings configure the current owner. One policy can protect many
applications through separate bindings. A single installation chart would
couple every application rollout to pairing and backup. A custom DR
controller would duplicate ACM and FDF and add a runtime dependency.

For another pair, use a dedicated Fleet and hubs. Reuse ACM backup and
registration independently. A different replication mode needs its own
supported policy package and qualification. Do not convert a synchronous
pair by editing the replication interval.

The passive hub is a separate installation. Exclude both hub VMs, hub
disks, Git service and management namespaces from application protection.
Check that storage fencing at one site cannot deprive the surviving hub
of its disks. A single managed GitLab still shares a failure domain with
the active hub. Qualify independent Git availability or restore before
claiming site recovery. A local Git copy alone cannot serve Argo CD.

## Operator gates

1. **Storage.** Provision and verify stretched Ceph and the shared RBD
   pool before importing exports. The base example has a single gateway
   service. Qualify site-local endpoints separately. Check monitor quorum,
   latency below 10 ms RTT between data sites, site spread and the
   independent arbiter. Have the storage owner run the release-matched
   vendor exporter separately per site with the same `--rbd-data-pool-name`,
   different `--run-as-user` identities and each site's `--rgw-endpoint`.
   Preserve the expected filesystem. Review the shared RGW administrator
   before export. Supply the unchanged JSON privately in each `details`
   part. Verify the operator-created default RBD class and default RADOS
   namespace. Avoid custom or multiple classes for protected volumes.
2. **Hubs.** Install matching ACM releases with `clusterBackup`, GitOps and the
   [IBM
   orchestrator](https://www.ibm.com/docs/en/fusion-software/2.12.x?topic=foundation-installing-fusion-data-multicluster-orchestrator-operator).
   Verify the OADP and DR Hub operators and enable cluster monitoring on
   `openshift-operators` through its existing owner. Give each hub its own
   `cloud` credential through the secret store. Use a dedicated encrypted backup
   prefix outside both sites. Verify BackupStorageLocation availability,
   completed backups and recoverability. Enforce one backup writer. Never
   publish backup contents or Secret parts.
3. **Policy.** After native ACM import and the proof of the active hub
   ([fleet](../../specs/gitops/fleet.md), FLEET-21), bind only the intended
   workload set to `openshift-gitops`, verify the imported `name` labels and
   prepare the scoped rotating service account per the [ACM GitOps
   guide](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/pdf/gitops/Red_Hat_Advanced_Cluster_Management_for_Kubernetes-2.16-GitOps-en-US.pdf).
   Then add the folder `policy/`. Verify both StorageClusters and NooBaa are
   Ready, with mutual trust and access to peer S3 endpoints. The [vendor peer
   controller](https://github.com/red-hat-storage/odf-multicluster-orchestrator/blob/release-4.22/controllers/odf/mirrorpeer_controller.go)
   owns DRClusters and S3 profiles. Check both DRClusters, member DR operators
   and the validated policy. Through the storage owner's reviewed configuration,
   maintain `spec.cidrs` on both generated DRClusters for every storage client,
   including schedulable control-plane nodes. Verify actual source addresses, no
   overlap and storage isolation after any network or machine change. Never
   guess these addresses from SSH inventory.
4. **Application.** Verify both registrations in GitOps. Check ACM registration
   placement tolerations for unreachable and unavailable members, pull
   permissions and independent repo access. In the application owner's protected
   Git workflow, create a pull ApplicationSet in `openshift-gitops` referencing
   a single-cluster Placement. Verify the initial member, namespace and exact
   PVC set. Transfer scheduling by setting
   `cluster.open-cluster-management.io/experimental-scheduling-disable` to
   `"true"` on that Placement as required by [DR
   Hub](https://github.com/red-hat-storage/ramen/blob/release-4.22/internal/controller/drplacementcontrol_controller.go).
   Only then add the folder `protect/` with matching placement, preferred member
   and PVC labels. Keep the ApplicationSet under its own reviewed source per
   [ENGINE-38](../../specs/gitops/engine.md). For a disposable test, review
   and pin the [vendor
   sample](https://github.com/red-hat-storage/ocm-ramen-samples/tree/main/workloads/deployment/odr-metro-rbd)
   and change the binding to match its actual Placement and PVC labels. Require
   Protected, peer readiness, ClusterDataProtected, fresh metadata and
   application-level data verification before a drill.
5. **Optional passive restore.** Only after isolation and a verified backup, add
   the folder `passive/`. Review [ACM restore
   semantics](https://github.com/stolostron/cluster-backup-operator/tree/release-2.16)
   and the Metro-specific cleanup exception. Restore includes secrets. Confirm
   that no restored controller can manage members or start a second writer.
   Check the latest successful restore after each new backup and after storage
   outages. Enabled alone cannot prove freshness.

## Day two and recovery

The first values seed Git. Change transferred content in Git. Check the
actual pinned release and reviewed targets before every promotion.
Schedule, peer, policy and protection steps disable pruning and self-healing.
A new Git revision can still reconcile them. Pause affected children before
a transition. Do not store activation, failover or relocation commands as
permanent desired state. Never change an immutable pair in place.

Follow [fleet](../../specs/gitops/fleet.md) and [ACM business
continuity](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/pdf/business_continuity/Red_Hat_Advanced_Cluster_Management_for_Kubernetes-2.16-Business_continuity-en-US.pdf).
Use the [4.22 hub recovery
procedure](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.22/html/configuring_openshift_data_foundation_disaster_recovery_for_openshift_workloads/metro-dr-solution)
for the Metro-specific steps in section 3.17.

| Drill | Required observations before resuming |
| --- | --- |
| Planned relocation | Both members healthy. Same verified hub owner. Confirm the new placement, data and traffic before declaring success. |
| Loss of one workload site | Check surviving storage quorum, network paths and capacity. Verify storage fencing independently before the vendor failover. Keep any unavailable member out of GitOps promotion. |
| Active hub lost too | Isolate the old writer. Check Git access, backup age, trust and ManifestWork eviction grace. Restore through ACM. Verify completion, imports and policy validation. Investigate any paused protection controls. Compare recovered protection with Git and re-enroll missing applications covered after the recovery point. |
| Git unavailable | Keep the affected writers paused. Restore or switch to a verified Git endpoint, check the exact commits, credentials and project permissions, then verify engine reads. |
| Former hub returns | Remove stale writers, verify native membership, resume backup under one owner and rebuild the passive copy. Test failback under separate approval. |

Measure recovery time and backup age separately. Use native unenrollment
and decommissioning with both members reachable. Retain the backup and
protected storage until an independent restore succeeds.
