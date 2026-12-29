# Advanced Cluster Security on several clusters

Read in the source of version 5.0.2. Seen with its public build on three small Kubernetes
clusters: how it takes over a copied authority, registers a cluster once and again, refuses a
cluster that it does not know, connects after a restore, refuses while `edit` may create its
objects, and keeps its volumes. The rest is only read.

| Fact | Where in the source | So |
| --- | --- | --- |
| The operator uses the authority in `Secret/central-tls` when it is there. It takes the Secret over when this has the label `app.stackrox.io/managed-by: operator` and no owner. | `operator/internal/central/extensions/reconcile_tls.go` | A copy that is there before `Central` gives another hub the same identity. |
| After three fifths of its five years, the operator adds a second authority. After four fifths, it swaps both. | `operator/internal/central/carotation/rotation.go` | A copy gets old. Compare the authorities, not the whole Secret: the certificate in it is renewed twice a year. |
| Deleting `Central` deletes the Secrets that belong to it. | Owner references | The engine must never prune it. |
| A sensor with a certificate for a cluster that the central part does not know is refused: `cluster with ID ... does not exist`. | `central/cluster/datastore/datastore_impl.go` | After an empty database, each cluster has to register again. |
| The sensor uses the registration secret only when `Secret/tls-cert-sensor` is missing at its start. | `sensor/kubernetes/crs/crs.go` | To register again: new secret, delete this one, start the sensor again. |
| A cluster that was heard before gets no second certificate through a registration. | `proto/storage/cluster.proto`, `last_contact` | Delete the old entry first. |
| The operator wants to see the registration secret at each look, also when it was used long ago. | `operator/internal/securedcluster` | It stays on the cluster. |
| A sensor tells the UID of the namespace `kube-system`. | `sensor/kubernetes/sensor/deployment_identification.go` | Two clusters with one name can be told apart. |
| The operator starts the other parts again when the authority changes. | `operator/internal/securedcluster/extensions/sensor_ca_hash.go` | Only the sensor needs a push. |
| The central part reads each certificate of each file in `Secret/additional-ca`, and tells them to the sensors. | `central/tlsconfig/tlsconfig.go` | A bundle works, and nothing of it has to be in Git. |
| The operator refuses a new `Central` or `SecuredCluster` for good (condition `Tainted`, reason `UnsafeRBAC`), while the role `edit` or `admin` may create one. OLM gives them this right by default. | `operator/internal/common/extensions/reject_unsafe_rbac.go`, [RHSB-2026-022](https://access.redhat.com/security/vulnerabilities/RHSB-2026-022) | A policy first, then `IGNORE_UNSAFE_RBAC`. The object heals, but the condition stays, so never wait for its end. |
| The volumes of the database stay when `Central` goes. A new one does not take them while it names a size or a class. | `operator/internal/central/extensions/reconcile_pvc.go` | A person deletes them before the next build. |
| The database of the scanner has a volume of its own, and `Central` waits for it. | `operator/internal/central/defaults/scanner_v4.go` | Without a default storage class, name one there too. |
| A restored database also has the health of that day. Some minutes without a sensor make it `UNHEALTHY`. | `central/sensor/service/connection/manager_impl.go` | Right after a restore, `HEALTHY` proves nothing. Wait until `lastContact` changes. A living sensor does this each half minute. |
| A sensor asks for the TLS name `central.stackrox`, whatever its endpoint is. | `pkg/clientconn/client.go`, `sensor/common/centralclient` | OpenShift has a second Route for it. A balancer that looks at names needs it too. |
| `Central` and `SecuredCluster` can share a namespace, but not a name. | `collision_check.go` of both | A hub can watch itself. |
