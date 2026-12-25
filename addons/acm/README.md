# acm

Installs Red Hat Advanced Cluster Management (ACM) with its standard settings, and with
it the multicluster engine. The cluster becomes the hub that shows and manages other
clusters. It delivers `fleetHub`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `open-cluster-management`, OperatorGroup, Subscription of ACM, and the namespace `multicluster-engine` for the engine |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD |
| `hub` | `MultiClusterHub` `multiclusterhub`. An annotation tells ACM which version of the multicluster engine it must install, and that it must wait for an approval. |
| `approve-engine` | ACM creates the Subscription `multicluster-engine` in the namespace of the same name. This step approves exactly `engineStartingCSV`, then waits until the hub is `Running`. |

ACM owns the multicluster engine. So its Subscription is not in Git, only its namespace.

## What must exist before

- The catalog of `catalogSource` offers `advanced-cluster-management` in `channel` and
  `multicluster-engine` in `engineChannel`, with both CSVs. The vendor says which engine
  belongs to which ACM release.
- No multicluster engine of others. When its namespace is there before, the add-on
  changes nothing (`safety.foreign`).
- For search and observability later: a default storage class, or one that you name. The
  add-on turns on nothing that needs one.

It adds no cluster to the hub, except the hub itself. A person imports the others, or
their `ManagedCluster` objects come from Git.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | It renews its own certificates. |
| Upgrade | Change `channel`, `startingCSV`, `engineChannel` and `engineStartingCSV` in the folder of the cluster in Git. Then approve first the plan of ACM in `open-cluster-management`, then that of the engine in `multicluster-engine`: `oc patch installplan <name> -n <namespace> --type merge -p '{"spec":{"approved":true}}'` |
| Backup | Turn on `cluster-backup` in `MultiClusterHub` and give it a place in object storage. The add-on does not do this. |
| Restore | The vendor's restore of a hub. Without a backup: the same content from Git, then import each cluster again. |

Vendor: [Advanced Cluster
Management](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object, except those that ACM
makes. ACM refuses to go while the hub still manages other clusters, or while a
`MultiClusterObservability`, `DiscoveryConfig` or `AgentServiceConfig` exists. Detach the
clusters and delete these objects first. The clusters themselves keep running.

A removal takes up to 20 minutes. ACM first takes back the hub and the engine, then its
operator and both namespaces go. The CRDs stay, and some objects of ACM can stay too. The
vendor has a script for them, which a later install needs.

## Not proved yet

- Channels and CSVs come from vendor documents. This package never ran on a cluster.
- The approval of a Subscription that another operator created.
- That ACM uses a namespace `multicluster-engine` that is there before it.
