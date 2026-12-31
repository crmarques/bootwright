# acm

Installs Red Hat Advanced Cluster Management (ACM) with its standard settings, and with
it the multicluster engine and OADP, which makes backups. The cluster becomes the hub that
shows and manages other clusters. It delivers `fleetHub`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `open-cluster-management`, OperatorGroup, Subscription of ACM, and the namespaces `multicluster-engine` and `open-cluster-management-backup` |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD |
| `hub` | `MultiClusterHub` `multiclusterhub` with the component `cluster-backup`. Two annotations tell ACM which versions of the multicluster engine and of OADP it must install, and that it must wait for an approval. |
| `approve-engine` | ACM creates the Subscription `multicluster-engine` in the namespace of the same name. This step approves exactly `engineStartingCSV`. |
| `approve-backup` | The same for `redhat-oadp-operator-subscription` in `open-cluster-management-backup` and `backupStartingCSV`. Then it waits until the hub is `Running`. |
| `agents` | `KlusterletConfig` `global`: the agent of every cluster keeps for 24 hours what a lost hub brought. The default is one hour, and that is short in a disaster. |

ACM owns the multicluster engine and OADP. So their Subscriptions are not in Git, only
their namespaces.

It makes no backup yet. For that, bind
[`acm-backup-storage`](../acm-backup-storage/README.md) to each hub and
[`acm-backup-schedule`](../acm-backup-schedule/README.md) to the active one. Until then, the
policy `backup-restore-enabled` of ACM reports what is missing.

## What must exist before

- The catalog of `catalogSource` offers `advanced-cluster-management` in `channel`,
  `multicluster-engine` in `engineChannel` and `redhat-oadp-operator` in `backupChannel`,
  with the three CSVs. The vendor says which engine belongs to which ACM release, and which
  OADP to which OpenShift release.
- No multicluster engine and no OADP of others. When one of the namespaces is there before,
  the add-on changes nothing (`safety.foreign`). A cluster can have only one version of
  OADP: a backup product that brings its own does not belong on a hub.
- For search and observability later: a default storage class, or one that you name. The
  add-on turns on nothing that needs one.

It adds no cluster to the hub, except the hub itself. The others join with the add-on
[`acm-member`](../acm-member/README.md).

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | It renews its own certificates. |
| Upgrade | Change the channels and CSVs in the folder of the cluster in Git. Then approve first the plan of ACM in `open-cluster-management`, then that of the engine in `multicluster-engine`, then that of OADP in `open-cluster-management-backup`. Upgrade the passive hub of a pair first, and the active one right after it: the vendor supports a restore only between equal versions. `oc patch installplan <name> -n <namespace> --type merge -p '{"spec":{"approved":true}}'` |
| Backup | The add-ons `acm-backup-storage` and `acm-backup-schedule` |
| Restore | [The active hub is lost](../acm-backup-schedule/README.md#the-active-hub-is-lost). With a Metro-DR pair, never the vendor's restore in one step. Without a backup: the same content from Git, then `bootwright apply` lets each cluster join again. |

Vendor: [Advanced Cluster
Management](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object, except those that ACM
makes. ACM refuses to go while the hub still manages other clusters, or while a
`MultiClusterObservability`, `DiscoveryConfig` or `AgentServiceConfig` exists. Detach the
clusters and delete these objects first. The clusters themselves keep running. Delete each
`Restore` in `open-cluster-management-backup` too, while Velero still runs: else it can
hold ACM back.

A removal takes up to 20 minutes. ACM first takes back the hub and the engine, then its
operator and its three namespaces go. The CRDs stay, and some objects of ACM can stay too. The
vendor has a script for them, which a later install needs.

## Not proved yet

- Channels and CSVs come from vendor documents. This package never ran on a cluster.
- The approval of the two Subscriptions that ACM creates, and both annotations.
- The 24 hours. In a lab with the open-source parts, the setting reached a cluster in 4 seconds.
- That ACM uses the namespaces `multicluster-engine` and `open-cluster-management-backup`
  when they are there before it.
