# fdf-external-ceph

Installs IBM Fusion Data Foundation and connects the cluster to a Ceph cluster of the
same input. It delivers `dataFoundation` with the names of a storage class for block
volumes and one for shared volumes. The rules are in `specs/addons/data-foundation.md`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `openshift-storage`, the catalog from `catalogImage`, OperatorGroup, Subscription of `odf-operator` |
| `approve` | Approves exactly `startingCSV`. `odf-operator` then installs more operators and approves their plans itself. |
| `ceph-details` | The program `export-ceph-details.py` runs the script of the operator on a host of the Ceph cluster. It makes the Ceph users of this cluster. |
| `details-secret` | The Secret `rook-ceph-external-cluster-details` with their keys |
| `ceph-connection` | `StorageCluster` `ocs-external-storagecluster`, until it is `Ready` and both storage classes exist |

## What must exist before

- One block pool for this cluster alone, a file system, and for object storage a
  gateway.
- The Ceph manager module `prometheus`: the operator reads the state of Ceph from it.
- In the pull secret of the cluster, the login for `cp.icr.io`.
- A way for pods to the storage network. When only another interface than that of the
  default route leads there, install the cluster with `routingViaHost: true` and
  `ipForwarding: Global`. The export works without it, but then the `StorageCluster`
  never gets `Ready`, and the operator logs `i/o timeout` for port 9283.
- For a gateway with a private authority: this authority in `trustBundleRefs` of the
  cluster, too.

## Limits

- No storage class is the default. When you want one, set
  `managedResources.cephBlockPools.defaultStorageClass: true` in Git.
- The Multicloud Object Gateway (NooBaa) is off. Applications use the gateway of Ceph.
- `aes256k` keys need Linux 7.0 or later on the nodes.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Upgrade | Change `catalogImage`, `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the plan: `oc patch installplan <name> -n openshift-storage --type merge -p '{"spec":{"approved":true}}'`. Then run the new script with `--upgrade`, as the vendor says, and replace the Secret. |
| Renew the keys | `ceph auth rotate` for the users changes their keys. Then run the script again by hand and replace the Secret. Bootwright does not run it again on such users (DATA-FOUNDATION-19). |
| Run the script | It is in the ConfigMap `rook-ceph-external-cluster-script-config`. Run it in `cephadm shell` with the options that the vendor's document lists. |
| Restore | The content from Git, and the Secret from a new run of the script. The volumes are in Ceph and need a backup of their own. |

Vendor: [External
mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index),
[updates](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/updating_openshift_data_foundation/index),
[Ceph users](https://docs.ceph.com/en/latest/rados/operations/user-management/).

## Owner mark and removal

In the cluster: the label `bootwright.io/owner` on each object. In Ceph: one mark
per user, with `ceph config-key`.

The program has no `remove`, because the volumes of applications need the users. So
`destroy` removes this add-on only together with its cluster. Then the Ceph users and
all volumes stay in Ceph. After you are sure, delete them there:

```
ceph auth ls | grep -- '-<cluster>'
ceph auth rm client.<user>
```

Delete the pool only when no other thing uses it. Leave `rgw-admin-ops-user`: other
clusters use it, too.

## Not proved yet

- Catalog, channel and CSV come from vendor documents. This package never ran on a
  cluster.
- A Ceph cluster whose monitoring answers with HTTPS and a certificate of `cephadm`. The
  program gives the script the authority from `ceph orch certmgr`.
