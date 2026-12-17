# fdf-external-ceph 0.1.3

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

This add-on installs IBM Fusion Data Foundation on one OpenShift cluster. It
runs in external mode: the storage lives on a Ceph cluster that Bootwright
manages. Each OpenShift cluster gets its own Ceph users and its own block pool.

## What it installs

1. `operator`: the IBM catalog, the `openshift-storage` namespace, its operator
   group and the `odf-operator` Subscription. Bootwright approves only the
   first install plan, and only when it matches the catalog image, the channel
   and the CSV in Git.
2. For `ceph-details`, Bootwright obtains the vendor script independently
   from the admitted operator release. The playbook compares its bytes with
   the live ConfigMap before copying the verified file to a Ceph administrator
   host. Missing proof or disagreement stops before any privileged work.
   The vendor script creates this cluster's Ceph users and connection details.
3. `details-secret`: Bootwright places these details as the Secret
   `openshift-storage/rook-ceph-external-cluster-details`. They never reach Git.
4. `ceph-connection` (a Helm chart): the StorageCluster
   `ocs-external-storagecluster` in external mode. With `multiCloudGateway:
   false` it tells the operator not to deploy the Multicloud Object Gateway
   (`reconcileStrategy: ignore`). Bootwright waits until the StorageCluster is
   `Ready`.

The playbook adds four things to the vendor script:

- It reserves missing names, checks the returned users and keys, then
  records only the add-on run ID on each confirmed user in Ceph.
  An existing user without a matching mark blocks the operation.
- It stops when a block user with a rotated key (a name that ends in `.N`)
  would make the script use other user names.
- It checks that the result is complete, because the script can end without an
  error and still give too little.
- It adds the two `controller-publish` parameters to both storage classes. The
  script leaves them out in this mode.

It also hides the output of the script, because the script prints every key.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogImage` | values | string | yes | goes to Git | The IBM catalog image of the wanted release, by digest. |
| `channel` | values | string | yes | goes to Git | The channel of the Subscription. |
| `startingCSV` | values | string | yes | goes to Git | The CSV of the first install. |
| `defaultStorageClass` | values | boolean | no | goes to Git | Ask the storage operator to make RBD the default. Defaults to false. Confirm there is no competing default before enabling. |
| `multiCloudGateway` | values | boolean | no | goes to Git | Whether the Multicloud Object Gateway (NooBaa) runs. When absent it runs, which is the vendor's default. |
| `cephxKeyType` | values | string | no | goes to Git | The CephX key type of the users that the export creates: `aes` or `aes256k`. When absent it is the type that the Ceph cluster declares in `spec.security.cephx.keyType`, else the default of the Ceph cluster. A type that differs from the declared one, or that the monitors do not allow, stops the run before any user exists. Kernel RBD and CephFS clients need Linux 7.0 or later for `aes256k`; declare `aes` while any consumer node runs an older kernel, on a cluster that allows it. |
| `storageCluster` | objects | CephCluster | yes | reaches Bootwright | The Ceph cluster that gives the storage. |
| `rbdPool` | objects | CephPool | yes | reaches Bootwright | The block pool of this OpenShift cluster. Give one per cluster with an override. |
| `filesystem` | objects | CephFilesystem | yes | reaches Bootwright | The CephFS file system for shared volumes. |
| `objectGateway` | objects | CephObjectGateway | no | reaches Bootwright | The object gateway of the same Ceph cluster that gives object storage. Without it the details have no object storage. |
| `gatewayTrust` | secrets | caBundle | no | reaches Bootwright | The certificate authorities that sign the certificate of the gateway, from the part `ca.crt`. Give it exactly when the gateway ends TLS. |

The add-on run starts only after the Ceph cluster, the pool, the file
system and the gateway are done.

## Object storage

With `objectGateway`, the playbook gives the vendor script `--rgw-endpoint`
(the endpoint name of the gateway and the port of the service that
terminates it), `--rgw-realm-name`, `--rgw-zonegroup-name`, `--rgw-zone-name`
and, as `--rgw-pool-prefix`, the zone. With a TLS gateway it also gives
`--rgw-tls-cert-path`, the bundle of `gatewayTrust` in the work folder. The
script then adds the entries `ceph-rgw`, `rgw-admin-ops-user` and, for TLS,
`ceph-rgw-tls-cert` to the details, and the operator creates the storage
class `ocs-external-storagecluster-ceph-rgw` once it reaches the endpoint.

Before any Ceph user exists the playbook refuses a gateway of another Ceph
cluster, a bundle that does not match the TLS of the gateway and an endpoint
name that the Ceph host does not resolve. After the script it refuses a result
without the expected entries, because the script can end with exit code 0 and
still drop them: `ceph-rgw` must name exactly the endpoint and the port, and
`rgw-admin-ops-user` must hold a non-empty access key and secret key.

The script creates or reuses the one RGW user `rgw-admin-ops-user` of the
realm. It has no key of a `CephObjectUser`. Every OpenShift cluster on the gateway
shares that user, so the undo does not remove it, and its caps reach every
user and bucket of the realm.

## What it delivers

The capability `dataFoundation`, with two outputs:

| Output | Value |
| --- | --- |
| `blockStorageClass` | `ocs-external-storagecluster-ceph-rbd` |
| `fileStorageClass` | `ocs-external-storagecluster-cephfs` |

The capability holds when both storage classes exist. The step
`ceph-connection` also waits for the StorageCluster to be `Ready` and
reconciled.

## Observation, retry and retirement

Bootwright holds the shared Ceph identity while observing, exporting or
retiring users. The observer verifies the FSID, expected names, owner marks
and live keys against the protected export in the controller keyring.
No key or key digest is stored in the mark. A reserved
name with no user can be retried with the same inputs. A reserved name
with a live user is ambiguous. Stop for investigation. A changed key or
another owner's mark blocks the run. A matching complete set requires
the recorded outputs in the keyring. If these are lost, recover them
independently before placing any Secret.

Retaining or detaching the run preserves access. Before authorized removal,
verify there are no consumers, retire the managed connection and placed
Secret, then run undo for each recorded request. Undo verifies the original
FSID and each live key again before deleting exactly that user. It drops the
mark only after proving absence. If a cluster, pool or file system changes,
preserve the old request and access until its users can be retired safely.

The operator CRDs, CephFS `csi` subvolume group, pool application tag and
some retained data can remain. Back up and test data separately. Detaching
storage or recreating this connection cannot recover a lost volume.

## Limits

- The operand images come from `cp.icr.io`. The OpenShift cluster needs a pull
  login for that registry. The add-on does not check it.
- odf-operator approves later install plans in `openshift-storage` itself; the
  running version can move past `startingCSV` within the channel.
- The Ceph cluster must run the mgr `prometheus` module, for example through a
  `prometheus` service in `spec.services`; otherwise the export script fails.
- A pool name in Ceph with `.` or `_` is refused. A file system name or a
  cluster name with `.` is refused.
- The pool and the file system must belong to the bound Ceph cluster. The
  playbook refuses them otherwise.
- The script joins the names with `-`. Two clusters on one Ceph cluster that
  lead to the same user names are refused: the second finds the mark of the
  first. Example: cluster `a` with pool `b-c`, and cluster `a-b` with pool `c`.
- The Ceph administrator host must have its managed local admin login
  and `/usr/sbin/cephadm`. Keep external administrators from changing names
  or keys concurrently. Ceph does not atomically compare an owner mark and
  remove a user. An interrupted worker can also leave private scratch that
  needs inspection and cleanup.
- Key rotation by the script (`--cephx-key-rotate`) is not supported. The
  playbook stops when it finds a rotated block user whose name starts like the
  one of this cluster, also a user of another cluster.
- Without `cephxKeyType` and a declared key type of the cluster, the key type of the users is the default of the Ceph cluster. The playbook never widens the cipher policy of the monitors. If the vendor build mints keys of a type that a consumer cannot parse (`Malformed input [buffer:3]`), the cluster has to allow the type that the consumer reads.
- A mark that outlives its recorded cluster blocks reuse. Investigate the
  original run and surviving consumers before reconciling it manually.
- Without `objectGateway` no object storage class for the Ceph object gateway
  is set up. With it, nothing waits for the class itself, because a check of a
  package cannot depend on an input. The playbook proves the entries in the
  details, and the operator creates the class only after it reaches the
  endpoint.
- Whether pods and nodes of the OpenShift cluster resolve the gateway name and
  trust its certificate is not checked. The Multicloud Object Gateway trusts the
  cluster-wide trust bundle, not the `ceph-rgw-tls-cert` entry, so add the
  authority of the gateway to the cluster's trust in its install input.
- With the Multicloud Object Gateway on, the step does not wait for the
  `NooBaa` resource itself, and nothing checks its storage class. A check of a
  package cannot depend on an input.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The IBM catalog ships the package `odf-operator` with a channel
  `stable-4.22` and the CSV `odf-operator.v4.22.8`. The catalog image path
  `icr.io/cpopen/isf-data-foundation-catalog` is not confirmed against the
  vendor's documentation.
- The ConfigMap `openshift-storage/rook-ceph-external-cluster-script-config`
  holds the script base64-encoded under `data.script` in the FDF release.
  Verify that the corresponding operator image provides independently
  retrievable matching bytes. Otherwise this package must remain blocked.
- The export script accepts the flags `--rbd-data-pool-name`,
  `--cephfs-filesystem-name`, `--k8s-cluster-name`, `--run-as-user`,
  `--restricted-auth-permission=true`, `--format=json` and `--output`. In
  restricted mode it names the users
  `client.csi-{rbd,cephfs}-{node,provisioner}-<cluster>-<pool or fs>`.
- The export script accepts `--rgw-endpoint`, `--rgw-tls-cert-path`,
  `--rgw-realm-name`, `--rgw-zonegroup-name`, `--rgw-zone-name` and
  `--rgw-pool-prefix`, and takes the three multisite names all or none. It
  emits `ceph-rgw` (`endpoint`, `poolPrefix`), `rgw-admin-ops-user`
  (`accessKey`, `secretKey`) and `ceph-rgw-tls-cert` (`cert`), and ends with
  exit code 0 when the endpoint check fails.
- The operator creates the storage class
  `ocs-external-storagecluster-ceph-rgw` from `ceph-rgw`.
- The JSON of the script has the entry names `rook-ceph-mon-endpoints`,
  `monitoring-endpoint`, `ceph-rbd`, `cephfs` and `rook-ceph-dashboard-link`.
  Its Secret entries name their user in `data.userID` (the health checker and
  the two block users) or in `data.adminID` (the two CephFS users). The
  playbook reads both and checks the corresponding `userKey` or `adminKey`.
- `cephadm shell --mount <src>:<dst>:z` accepts the third `:z` option.
  The admin host can use its local Ceph credentials inside the shell.
- `ceph auth get-key <user>` returns exit code 2 and `ENOENT` for a missing user. `ceph
  config-key rm` and `ceph auth rm` return 0 for a missing key or user.
- The StorageCluster in external mode creates the classes
  `ocs-external-storagecluster-ceph-rbd` and
  `ocs-external-storagecluster-cephfs`. The current product relies on these
  names.
- `spec.multiCloudGateway.reconcileStrategy: ignore` keeps the operator from
  deploying NooBaa. The current product relies on this. With the gateway on,
  check whether the StorageCluster phase `Ready` already covers NooBaa,
  because the step does not check the NooBaa resource itself.
- In the per-cluster mode of the script, the two `controller-publish`
  parameters are missing from the storage classes. No vendor document confirms
  this. Check it against the script. The playbook adds the parameters.
- odf-operator approves the later install plans of its own namespace. The
  current product relies on this, so the running version can move past
  `startingCSV` within the channel.
- The export script finds the monitoring endpoint only when the mgr
  `prometheus` module is on.
