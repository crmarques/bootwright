# acm-backup-storage

Connect ACM hub backups to an independent S3-compatible store through OADP.

Enable `clusterBackup` in the ACM add-on first. Wait for its OADP
operator and namespace. Use one dedicated prefix per hub pair. Both
hubs need the same HTTPS endpoint, bucket, prefix and region. Supply a
separate opaque `credentials` input per hub with a single `cloud` part
in the AWS shared credentials format. The controller places that part
only in `open-cluster-management-backup/cloud-credentials`. Reserve that
name for OADP. Keep the endpoint trusted by Velero and verify access
from both sites before starting a schedule or a restore.

The DPA requests metadata backup only. No volume backup is implied.
Verify the generated BackupStorageLocation is Available and test reading
the recovery point independently. Retain the location, keys and archives
during withdrawal. Qualify the storage provider and OADP version live.
