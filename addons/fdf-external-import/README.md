# fdf-external-import

Use a separately reviewed vendor export for each external StorageCluster.
The storage owner provisions the pool, credentials and site-local RGW
before installation. This preserves vendor ownership of shared RGW users
and their privileges. Run the verified exporter for the exact operator
release. Check FSID, pool, filesystem, gateway, cluster-specific identity
and trust before placing its unchanged JSON into the `details` part of
a dedicated opaque Secret. Bootwright cannot verify the provenance of
this supplied file. Keep it out of Git, including during rotation.

Choose the catalog image by digest, channel and initial CSV. The operator
step matches `fdf-external-ceph`. The controller places the export in
`openshift-storage`. Git owns the connection. Wait for the external
StorageCluster, NooBaa and both storage classes. Use a single storage
package per target. This package supports direct bootstrap and transfer.

Never prune a connection while volumes or metadata depend on it. Rotate
the native credentials through the storage owner and refresh each export
separately. No Ceph user is removed on retirement. Verify the exporter,
storage classes, gateway and peer S3 trust against the installed IBM
release before protection.
