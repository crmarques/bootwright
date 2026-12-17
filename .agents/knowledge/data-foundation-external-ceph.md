# Data Foundation attached to external Ceph, but storage does not work

Data Foundation (ODF, and IBM's Fusion Data Foundation) attaches to external
Ceph from a `Secret/rook-ceph-external-cluster-details` that `ocs-operator`
parses. The [`fdf-external-ceph` add-on](../../addons/fdf-external-ceph/README.md)
builds that Secret with the vendor exporter. Each cause below left the
operator running and storage unusable. How the add-on proves the exporter's own
output is in [export ownership](ceph-export.md).

| Symptom | Cause | Where it is handled |
| --- | --- | --- |
| `no matches for kind "StorageCluster"` right after the first CSV | `odf-operator` owns no CRDs. It creates the Subscriptions of `ocs-operator` and the others itself, so `storageclusters.ocs.openshift.io` appears later. Waiting for the `ocs-operator` Deployment never ends: it stays at zero replicas until a StorageCluster exists. | Wait for the CRD to reach `Established` ([`addon.yaml`](../../addons/fdf-external-ceph/addon.yaml)). |
| The exporter exits 0, but no `ceph-rgw` class exists or its keys are null | Python `KeyError` and `OSError` are printed and exit 0. A failed RGW endpoint check, fsid mismatch or missing pool leaves the endpoint empty. The error variable is reassigned, so a failed realm, zonegroup or zone check is overwritten, and an operations-user failure is overwritten by the endpoint check. `ceph-rgw-tls-cert` is emitted even when `ceph-rgw` was dropped. | Never trust the exit code. Compare the endpoint with the declared one, require non-empty string keys, and accept the certificate only with `ceph-rgw`. The add-on's result assert covers monitors, monitoring endpoint, RBD and CephFS only, and sets up no object gateway class (README limits). |
| Volumes provision, but attach fails with `failed to get controller publish secret ... not found`; KubeVirt DataVolumes sit in `ImportScheduled` | `ocs-operator` gives the RBD class a publish secret name of `rook-csi-rbd-provisioner` unless the exporter entry names one, and a suffixed secret has another name. | The entry names all four secret parameters ([`export-ceph-details.yaml`](../../addons/fdf-external-ceph/ansible/export-ceph-details.yaml)). |
| Every claim stays Pending: `Both [name and namespace] must be specified` | `ocs-operator` sets the namespace of the provisioner, expand and node-stage secrets, never the publish one, and copies an entry's data over its defaults. A class with only the publish name has no namespace. | The entry names `controller-publish-secret-namespace` too. |
| Every snapshot fails | The snapshot-class lookup starts from `rook-csi-<type>-provisioner` and switches to a details Secret only when the name contains that string. | Name the four CSI Secrets `rook-csi-{rbd,cephfs}-{node,provisioner}-<id>`. |
| StorageCluster in `Error`: `dial tcp <mgr>:9283: i/o timeout`, no CephCluster | Dials to the monitors and exporter start in the operator pod. Under OVN's default gateway mode pod egress leaves through `br-ex` to the machine network, whatever the node's routes say. | Declare `gatewayConfig.routingViaHost: true` and `ipForwarding: Global` at install ([`openshift.go`](../../api/v1alpha1/openshift.go), [OpenShift spec](../../specs/base/openshift.md)). The exporter passing on the Ceph host proves no pod reachability. |
| NooBaa stays `Configuring` with `x509: certificate signed by unknown authority` while Ceph is healthy | NooBaa's S3 client trusts the cluster trust bundle and service CA, not the `ceph-rgw-tls-cert` entry, which configures Rook. | Put an RGW certificate in the install-time additional trust bundle. Editing the Proxy trust ConfigMap later rolls every node pool, with reboots. |
| `Malformed input [buffer:3]` | A client cannot parse a type 2 CephX key | [CephX key types](ceph-cephx-key-types.md) |

Further facts:

- `StorageCluster Ready` is necessary, not sufficient. NooBaa is created only
  after the CephCluster is `Connected`, and the StorageCluster is `Ready` with
  `ReconcileComplete=True` only after it. A stale `Available=False` can persist
  beside `Progressing=True`.
- The exporter prints every key in plain JSON, and `--verbose` also prints raw
  monitor output. Keep both out of logs.
- Re-running adopts existing users and returns their stored keys, so it cannot
  say which entities it created. Ownership marks answer that
  ([CEPH-RESOURCES](../../specs/base/ceph-resources.md#ownership-proof)).
- The catalog pod runs as a non-root user. A `CatalogSource` without
  `grpcPodConfig.securityContextConfig: restricted` can stay `TRANSIENT_FAILURE`
  under the namespace's pod security admission, so the operator never appears.
  The add-on's catalog source sets it.
- Operand images under `cp.icr.io` answer 401 without the entitlement key, and
  the operator and bundle images answer anonymously. Merge the login into the
  global pull secret; this changes no node (kubelet pull-secret changes need no
  reboot unless the MachineConfig also changes other files). Per-namespace
  secrets cover only OLM's own pulls. The images a bundle needs come from its
  `relatedImages`, never a fixed list.
- On removal, `uninstall.ocs.openshift.io/mode` defaults to `graceful`, which
  waits for claims. The exporter's users, the `csi` subvolume group, the `rbd`
  application tag and any RADOS namespace stay on Ceph. See
  [retirement](../../addons/fdf-external-ceph/README.md#observation-retry-and-retirement).
