# Storage from an external Ceph cluster

- **Area:** `data-foundation` (rules `DATA-FOUNDATION-n`, `PACKAGES-52`, `PACKAGES-54`,
  codes `data-foundation.*`)
- **Owns:** The add-on `fdf-external-ceph`: the Ceph users of a cluster, and the
  connection details that the operator reads
- **Related:** [add-ons](../gitops/addons.md),
  [operators](../extensions/openshift/operators.md), [clusters](../infra/clusters.md),
  [safety](../lifecycle/safety.md)
- **Background:** `knowledge_base/ceph/data-foundation-external.md`,
  `knowledge_base/ceph/cephx-key-types.md`

## Model

Fusion Data Foundation can use a Ceph cluster that runs outside of Kubernetes. For that
it needs Ceph users with exact rights, and one JSON text with their keys and the
addresses. The operator brings the script of the vendor that makes both. The add-on runs
it on a host of the Ceph cluster.

| Step | What it does |
| --- | --- |
| `operator`, `approve` | Installs the operator, which puts the script into a ConfigMap |
| `ceph-details` | The program `export-ceph-details.py`: the rules below |
| `details-secret` | Puts the result into the Secret `rook-ceph-external-cluster-details`. It never goes to Git. |
| `ceph-connection` | The `StorageCluster` in external mode. The operator makes the storage classes, and with `multiCloudGateway` the Multicloud Object Gateway (NooBaa). |

The program works in this order:

```
 read script and cluster ─► checks ─► lock on the Ceph host ─► marks ─► script
      ─► checks of the result ─► repair ─► output `details`
```

| User in Ceph | For |
| --- | --- |
| `client.healthchecker-<cluster>` | The operator |
| `client.csi-rbd-node-<cluster>-<pool>`, `client.csi-rbd-provisioner-<cluster>-<pool>` | Block volumes |
| `client.csi-cephfs-node-<cluster>-<fs>`, `client.csi-cephfs-provisioner-<cluster>-<fs>` | Shared volumes |
| `rgw-admin-ops-user`, a user of the object gateway | Buckets. All clusters that use the gateway share it. |

`<cluster>` is the name of the `KubernetesCluster`. The rights of each user are limited
to its pool or file system. Clusters can have the same pool, and Metro-DR needs that: a
volume moves to a cluster only when this one may use its pool. Each cluster still has its
own users and marks, so the export for one changes nothing of another.

## Rules

### Before anything is created

- **DATA-FOUNDATION-17** The program MUST run only the script that the installed
  operator put into the ConfigMap `rook-ceph-external-cluster-script-config`. Script and
  operator must be of one release.
- **DATA-FOUNDATION-18** The script MUST run in `cephadm shell` with the id of the
  declared Ceph cluster, on one host with the label `_admin`: the first that answers and
  has the configuration and the key of that cluster, or else the first that answers. So a
  lost host stops nobody. The program chooses it before, and the script MUST NOT start on
  another one.
- **DATA-FOUNDATION-19** Before it creates a user, the program MUST refuse
  (`data-foundation.refused`):

  | What | Why |
  | --- | --- |
  | A pool, file system or gateway that is not of `storageCluster` | The keys would be of another cluster. |
  | A pool whose name has `.` or `_`, a file system or cluster whose name has `.` | The script builds user names from them, and cuts them wrongly. |
  | A volume user of this cluster whose name ends with `.` and a number | Its keys were renewed in Ceph, and the script would give old ones. |

- **DATA-FOUNDATION-7** Before it creates a user, the program MUST refuse a gateway with
  TLS without `gatewayTrust`, `gatewayTrust` for a gateway without TLS or without a
  gateway, and a gateway whose name the Ceph host does not resolve
  (`data-foundation.refused`). The script would leave out the gateway and end without an
  error.
- **PACKAGES-52** The program MUST give the script the key type of `cephxKeyType`.
  Without it, the Ceph cluster takes its default. A user that exists keeps its old key.
  When that one has another type than declared, the program fails and names the user.
- **DATA-FOUNDATION-6** Before it creates a user, the program MUST refuse a key type that
  the monitors do not allow (`auth_allowed_ciphers`). It never changes this setting.

### The export

- **DATA-FOUNDATION-20** Only one export at a time MUST run for one Ceph cluster. The
  lock is on the folder `/run/lock` of the host, for the program and for a person who
  follows a runbook, and it ends with the process.
- **DATA-FOUNDATION-4** Before the script runs, the program MUST write the owner mark
  for each user of the table, except the shared one, with `ceph config-key set`. A user
  that exists without this mark stops the step (`safety.foreign`). One with the mark is
  used again.
- **PACKAGES-54** With `objectGateway`, the program MUST give the script the name and
  port of the endpoint, realm, zone group and zone, and the zone as prefix of the pools.
  With TLS it also gives `gatewayTrust`. Without the input, the result has no entry for
  object storage.
- **DATA-FOUNDATION-9** An `ObjectUser` MUST NOT have the name `rgw-admin-ops-user`
  (`ceph.invalid`), because the script creates or uses it. The program never changes or
  removes it.

### The result

- **DATA-FOUNDATION-5** The script can end without an error and still leave entries out.
  So the program MUST refuse a result that differs from this table
  (`data-foundation.incomplete`), and MUST give no output then.

  | Entry | Must be |
  | --- | --- |
  | `rook-ceph-mon-endpoints`, `monitoring-endpoint` | There, with an address |
  | Users | Exactly the five of this cluster, each with a key |
  | Storage classes `ceph-rbd` and `cephfs` | There, with the declared pool and file system |

- **DATA-FOUNDATION-8** With a gateway, the result MUST also pass this table.

  | Gateway | Refused result |
  | --- | --- |
  | Any | No `ceph-rgw` entry for exactly the endpoint, port and prefix |
  | Any | An entry `rgw-admin-ops-user` without an access key or a secret key |
  | With TLS | No entry `ceph-rgw-tls-cert` |
  | Without TLS | An entry `ceph-rgw-tls-cert` |

- **DATA-FOUNDATION-21** The program MUST add
  `csi.storage.k8s.io/controller-publish-secret-name` and
  `csi.storage.k8s.io/controller-publish-secret-namespace` to both storage classes in
  the result, with the values of the provisioner secret, where they are missing. Without
  them no block volume attaches. The parameters of a storage class cannot change later.

- **DATA-FOUNDATION-23** In the result, the Secrets of the volume users MUST have the
  names `rook-csi-rbd-node`, `rook-csi-rbd-provisioner`, `rook-csi-cephfs-node` and
  `rook-csi-cephfs-provisioner`, also in the storage classes. The script puts the names of
  the cluster and the pool behind them. A volume keeps the names, so on another cluster it
  would ask for a Secret that is not there, and would not attach.

- **DATA-FOUNDATION-22** The program MUST have no `remove`. So the add-on goes only with
  its cluster (ADDONS-44), and the users stay in Ceph, because its volumes stay there
  too. The README says how a person deletes them.

### The Multicloud Object Gateway

- **DATA-FOUNDATION-24** This gateway MUST be off without `multiCloudGateway: true`,
  because each cluster pays for it with some pods and volumes. With it, the gateway MUST
  take no address of a load balancer: inside there is a service, and outside a route. The
  `StorageCluster` is `Ready` only when the gateway is, so the step waits for it too.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `data-foundation.refused` | DATA-FOUNDATION-6, DATA-FOUNDATION-7, DATA-FOUNDATION-19 | Correct the named input or the DNS record of the gateway, then run `apply` again. Nothing was created. |
| `data-foundation.incomplete` | DATA-FOUNDATION-5, DATA-FOUNDATION-8 | The message names the entry. Check that the monitoring and the gateway of Ceph run, then run `apply` again. |

## Kinds

- `Addon`: `addons/fdf-external-ceph/addon.yaml`
