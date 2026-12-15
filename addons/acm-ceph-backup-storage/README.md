# ACM backups on Ceph

Use this package on hubs with ACM cluster backup enabled. Reserve a
dedicated RGW user, bucket and prefix for one fleet. Bind `archive` to
that bucket, `access` to its owner's access key and `trust` to the RGW
issuer bundle. Use the same location on each hub. Keep a separate copy
outside Ceph if recovery from loss of the storage cluster is required.

The controller prepares the default AWS credentials and CA in
`open-cluster-management-backup/cloud-credentials`. Only paths enter Git.
Require OADP with the default AWS Secret mounted at `/credentials`. Check
the deployed Velero pod, TLS trust, path-style access and the Available
storage location on each hub. This configuration protects management
metadata only. Keep the bucket, keys and controller recovery material
during withdrawal.

Schedule backups only on the active hub. Verify a complete, readable
backup set before opting into passive sync. Rehearse native promotion with
the former writer fenced and verify member access separately.
