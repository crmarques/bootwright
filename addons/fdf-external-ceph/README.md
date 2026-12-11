# fdf-external-ceph 0.1.0

This add-on installs IBM Fusion Data Foundation on one OpenShift cluster. It
runs in external mode: the storage lives on a Ceph cluster that Bootwright
manages. Each OpenShift cluster gets its own Ceph users and its own block pool.

## What it installs

1. `operator`: the IBM catalog, the `openshift-storage` namespace, its operator
   group and the `odf-operator` Subscription. Bootwright approves only the
   first install plan, and only when it matches the catalog image, the channel
   and the CSV in Git.
2. `ceph-details`: a playbook takes the export script that the operator ships.
   It runs the script on one Ceph host with the `_admin` label. The script
   creates the Ceph users of this cluster and prints the connection details.
   The script is trusted as the operator ships it. There is no checksum.
3. `details-secret`: Bootwright places these details as the Secret
   `openshift-storage/rook-ceph-external-cluster-details`. They never reach Git.
4. `ceph-connection` (a Helm chart): the StorageCluster
   `ocs-external-storagecluster` in external mode. With `multiCloudGateway:
   false` it tells the operator not to deploy the Multicloud Object Gateway
   (`reconcileStrategy: ignore`). Bootwright waits until the StorageCluster is
   `Ready`.

The playbook adds four things to the vendor script:

- It writes a mark in Ceph for each user that it is about to create. The mark
  is the id of the add-on run. It refuses a user that exists without that mark.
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
| `multiCloudGateway` | values | boolean | no | goes to Git | Whether the Multicloud Object Gateway (NooBaa) runs. When absent it runs, which is the vendor's default. |
| `storageCluster` | objects | CephCluster | yes | reaches Bootwright | The Ceph cluster that gives the storage. |
| `rbdPool` | objects | CephPool | yes | reaches Bootwright | The block pool of this OpenShift cluster. Give one per cluster with an override. |
| `filesystem` | objects | CephFilesystem | yes | reaches Bootwright | The CephFS file system for shared volumes. |

The add-on run starts only after the Ceph cluster, the pool and the file
system are done.

## What it delivers

The capability `dataFoundation`, with two outputs:

| Output | Value |
| --- | --- |
| `blockStorageClass` | `ocs-external-storagecluster-ceph-rbd` |
| `fileStorageClass` | `ocs-external-storagecluster-cephfs` |

The capability holds when both storage classes exist. The step
`ceph-connection` also waits for the StorageCluster to be `Ready` and
reconciled.

## What a removal leaves behind

The engine deletes the StorageCluster, the Subscription, the operator group,
the catalog and the namespace. Bootwright deletes the placed Secret. The
`undo` playbook removes the Ceph users that carry the mark of this add-on run,
and then the marks.

A removal leaves:

- the CRDs of the operator;
- the data in the pool and in the file system: RBD images and CephFS
  subvolumes of volumes that were not deleted first;
- the `csi` subvolume group of the file system, and the `rbd` application tag
  of the pool;
- the Ceph users on an earlier Ceph cluster, when the binding moved the add-on
  to another Ceph cluster (see the limits). Users of an earlier pool or file
  system on the same Ceph cluster carry the same mark, so they go with the
  `undo`.

When the whole OpenShift cluster is removed, the `undo` still runs, so the Ceph
users go too.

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
- The marks protect against other runs of this package, not against
  everything. Bootwright may run two add-on runs against one Ceph cluster at
  the same time. The playbook reads the marks again after it writes them, but
  two runs that lead to the same user names at the same moment can still both
  pass. A mark is also written before the script creates the user: if a run
  stops in between, and a person then creates a user with that name, the next
  run takes that user as its own.
- Key rotation by the script (`--cephx-key-rotate`) is not supported. The
  playbook stops when it finds a rotated block user whose name starts like the
  one of this cluster, also a user of another cluster.
- The key type of the users is the default of the Ceph cluster.
- A mark can outlive its cluster, when the `undo` failed or did not run. A
  later cluster that leads to the same user names is then refused, and the
  message names the mark. To recover, check that no cluster uses the user, and
  remove the mark by hand: `ceph config-key rm fdf-external-ceph/owner/<user>`.
- When the pool, the file system or the cluster name changes, the next run
  creates new users. The old users keep their keys and rights until the `undo`
  removes them with the rest. When the binding names another Ceph cluster, the
  users on the old one stay.
- No object storage class for the Ceph object gateway is set up.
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
- The export script accepts the flags `--rbd-data-pool-name`,
  `--cephfs-filesystem-name`, `--k8s-cluster-name`, `--run-as-user`,
  `--restricted-auth-permission=true`, `--format=json` and `--output`. In
  restricted mode it names the users
  `client.csi-{rbd,cephfs}-{node,provisioner}-<cluster>-<pool or fs>`.
- The JSON of the script has the entry names `rook-ceph-mon-endpoints`,
  `monitoring-endpoint`, `ceph-rbd`, `cephfs` and `rook-ceph-dashboard-link`.
  Its Secret entries name their user in `data.userID` (the health checker and
  the two block users) or in `data.adminID` (the two CephFS users). The
  playbook reads both.
- `cephadm shell --mount <src>:<dst>:z` accepts the third `:z` option.
  `--config` and `--keyring` take host paths.
- `ceph auth get <user>` returns exit code 2 for a missing user. `ceph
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
