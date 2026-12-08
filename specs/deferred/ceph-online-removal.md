# Ceph online removal

This page holds the target removal of a Ceph cluster a data client may use
while its hosts survive, which [B491](../milestones/m2.md#b491) revives. It
authorizes nothing: only an item in an active slice does. The live removal,
which retires a cluster with its hosts or takes back one no client used, is
owned by [removal and concurrency](../ceph.md#removal-and-concurrency).

Exports, ingress and dependent services are settled before backing resources;
filesystems and pools are settled before the topology and cluster they use.

The removal has two phases: prove storage clients quiescent and remove owned
services/resources while administrative hosts remain reachable; then prove
Machine quiescence before any Machine or disk destruction; power changes
during removal follow [quiescence before
removal](../state-reconciliation.md#quiescence-before-removal). Dependencies
preserve administrative access until online teardown completes. Read-only
unknown-effect resolution precedes either phase, and a partial teardown keeps
the bindings needed to resume.

## Native identity boundary

A creation witness supplies an identity to reprove, not permission to remove
the resource. A destructive inverse must select the recorded incarnation at
the native effect. A read followed by deleting only by name cannot do that:
the native endpoint could resolve the name to a replacement after the read.
The bootstrap worker's lock serializes Bootwright workers but does not exclude
native administration outside Bootwright. Keep the refusal when the pinned
release supplies no qualified operation that binds the removal to the proved
incarnation. Do not fall back to raw deletion of the service's metadata.

| Resource | Why the pinned inverse is not qualified |
| --- | --- |
| Active RBD image | The [RBD remove implementation](https://github.com/ceph/ceph/blob/v20.2.1/src/tools/rbd/action/Remove.cc) selects an image name. Trash removal takes an image ID, but moving an active image into the trash still [selects by name](https://github.com/ceph/ceph/blob/v20.2.1/src/tools/rbd/action/Trash.cc). |
| CephFS subvolume | [Subvolume removal](https://docs.ceph.com/en/tentacle/cephfs/fs-volumes/#removing-a-subvolume) takes the filesystem, name and optional group, not the UUID of the subvolume's data path. |
| NFS export | [Native deletion](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/nfs/export.py#L322-L343) resolves the pseudo-path, and the manager [reuses export IDs](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/nfs/export.py#L293-L301). |
| RGW bucket | The [native removal handler](https://github.com/ceph/ceph/blob/v20.2.1/src/rgw/driver/rados/rgw_bucket.cc#L1355-L1376) loads the bucket by tenant and name without the recorded bucket instance ID. |

