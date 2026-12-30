# Data Foundation is attached to external Ceph, but storage does not work

- **Rules:** PACKAGES-52, PACKAGES-54, DATA-FOUNDATION-4, DATA-FOUNDATION-5,
  DATA-FOUNDATION-8, DATA-FOUNDATION-17, DATA-FOUNDATION-20, DATA-FOUNDATION-21,
  DATA-FOUNDATION-23, DATA-FOUNDATION-24
- **Source:** seen on clusters with the add-on on main-v3; exporter and operator behaviour
  of Data Foundation
- **Code on main-v3:** `addons/fdf-external-ceph/`

ODF and IBM's Fusion Data Foundation attach through
`Secret/rook-ceph-external-cluster-details`, which the vendor exporter fills and
`ocs-operator` parses. Each cause below left the operator running and storage unusable.

| Symptom | Cause | What to do |
| --- | --- | --- |
| `no matches for kind "StorageCluster"` right after the first CSV | `odf-operator` owns no CRDs; it creates the Subscriptions of `ocs-operator` and others, so the CRD comes later. The `ocs-operator` Deployment stays at zero replicas until a `StorageCluster` exists. | Wait for the CRD to be `Established`, never for that Deployment. |
| The exporter exits 0, but there is no `ceph-rgw` class or its keys are null | It prints Python `KeyError` and `OSError` and exits 0. A failed RGW check, fsid mismatch or missing pool leaves the endpoint empty; a later step overwrites the error. `ceph-rgw-tls-cert` is emitted even when `ceph-rgw` was dropped. | Never trust the exit code. Check endpoint, non-empty keys, and the certificate only with `ceph-rgw`. |
| Attach fails: `failed to get controller publish secret ... not found`; DataVolumes stay `ImportScheduled` | `ocs-operator` names the RBD publish secret `rook-csi-rbd-provisioner` unless the entry names one. A suffixed secret has another name. | Name all four secret parameters in the entry. |
| Claims stay Pending: `Both [name and namespace] must be specified` | `ocs-operator` sets the namespace of the provisioner, expand and node-stage secrets, never of the publish one. | Name `controller-publish-secret-namespace` too. |
| Every snapshot fails | The lookup starts from `rook-csi-<type>-provisioner` and uses a details Secret only when its name holds that string. | Name the Secrets `rook-csi-{rbd,cephfs}-{node,provisioner}`, with or without something behind it. |
| A volume that Metro-DR moved does not attach: `failed to get controller publish secret ... not found` | The volume keeps the names of its Secrets. The exporter puts cluster and pool behind them. Ramen gives a moved volume the names of the new cluster, but not this one: `processPVSecrets` writes it into `ControllerExpandSecretRef` ([source](https://github.com/RamenDR/ramen/blob/main/internal/controller/vrg_volrep.go), December 2026; read, not seen). | The same names on each cluster, without the cluster (DATA-FOUNDATION-23). |
| `StorageCluster` in `Error`: `dial tcp <mgr>:9283: i/o timeout`, no `CephCluster` | The operator pod dials the monitors and exporter. In OVN's default gateway mode pod egress leaves by `br-ex`, whatever the node's routes say. | `gatewayConfig.routingViaHost: true` and `ipForwarding: Global`, at install. A passing exporter on the Ceph host proves nothing about pods. |
| NooBaa stays `Configuring`: `x509: certificate signed by unknown authority` | NooBaa's S3 client trusts the cluster trust bundle and service CA, not `ceph-rgw-tls-cert`, which only Rook uses. | Put the RGW certificate in the additional trust bundle at install. What a later change costs: [private authorities](../openshift/proxy-mirrors-and-trust.md#private-authorities). |
| `Malformed input [buffer:3]` | Type 2 CephX key | [CephX key types](cephx-key-types.md) |

More facts:

- The script of the vendor fits only its operator. The right one is in the ConfigMap
  `rook-ceph-external-cluster-script-config`, key `script`, namespace
  `openshift-storage`.
- When the exporter of the manager speaks HTTPS, the script needs the authority of
  cephadm. Give it a file with the authorities of the system and that of
  `ceph orch certmgr cert get cephadm_root_ca_cert` in `REQUESTS_CA_BUNDLE`.
- A name with `.` or `_` breaks the script: it cuts at the first dot.
- With `--upgrade` the exporter gives no result. It adds rights only to the users with its
  own names and to the one of `--run-as-user`. So each restricted user needs a run of its
  own, with `--restricted-auth-permission`: without it, the user gets rights on every pool.
- `--cephx-key-rotate rotate` makes new volume users that end with `.1`, and the old ones
  stay. A user that `--run-as-user` names keeps its name and key, but the result writes
  `.1` into its `userID`, too, and Ceph has no such user. Both read in the script of 4.22
  in December 2026, not run.
- Two exports at the same time disturb each other at the shared user
  `rgw-admin-ops-user`.
- After the first export, a host document without the label `_admin` removed the admin
  key from the host, and the next export failed with `PermissionDeniedError errno 13`.
- `StorageCluster` `Ready` is necessary, not sufficient. NooBaa comes only after the
  `CephCluster` is `Connected`, and the `StorageCluster` is `Ready` with
  `ReconcileComplete=True` only after that. A stale `Available=False` can stay beside
  `Progressing=True`.
- NooBaa makes its backing store in the object gateway of the details, with the user
  `noobaa-ceph-objectstore-user` and a bucket of its own. When this user or its Secret
  takes too long, it takes a volume instead and says so only in an event. Its services
  are of type `LoadBalancer`, so MetalLB gives each of them an address, unless
  `multiCloudGateway.disableLoadBalancerService` is true. From the sources of
  [ocs-operator](https://github.com/red-hat-storage/ocs-operator/tree/release-4.22) and
  [NooBaa](https://github.com/noobaa/noobaa-operator/tree/5.22), read in December 2026.
- The exporter prints every key in plain JSON, and `--verbose` raw monitor output too.
  Keep both out of logs.
- A re-run adopts existing users, so it cannot say which it created. Keep marks. A crash
  can fall between marking and returning the details, so compare keys, not only names: a
  replaced key has the same name.
- A `CatalogSource` without `grpcPodConfig.securityContextConfig: restricted` can stay
  `TRANSIENT_FAILURE` under pod security admission.
- Operand images under `cp.icr.io` answer 401 without the entitlement key; operator and
  bundle images answer anonymously. Merging the login into the global pull secret
  reboots no node, unless the same `MachineConfig` change touches other files.
  Per-namespace secrets cover only OLM's pulls. The images of a bundle are its
  `relatedImages`, never a fixed list.
- `uninstall.ocs.openshift.io/mode` defaults to `graceful`, which waits for claims. The
  exporter's users, the `csi` subvolume group, the `rbd` application tag and any RADOS
  namespace stay on Ceph.
