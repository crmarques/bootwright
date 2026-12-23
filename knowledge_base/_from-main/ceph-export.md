# A user exists but the export is missing

The [FDF exporter](../../addons/fdf-external-ceph/ansible/export-ceph-details.yaml)
reserves user names before the vendor script runs, verifies the returned keys
and then confirms ownership. It returns `details` to the controller in a
later play. A crash can separate those writes.

For one live user, the [observer](../../addons/fdf-external-ceph/ansible/read-users.yaml)
distinguishes these cases.

| Mark | Evidence from `bw.recordedOutputs.details` | Result for that user |
| --- | --- | --- |
| Pending reservation | Any | `unknown` |
| Confirmed owner | Missing key | `unknown` |
| Confirmed owner | Different key | `foreign` |
| Confirmed owner | Matching key | `present` |

The observer handles both `userID` and `adminID` and excludes the dashboard
link. A recovery test that checks only names misses a replaced credential.
Keep the simulated key material private. The
[interrupted playbook scenario](../../specs/gitops/packages.md#packages-s4-an-interrupted-playbook-continues)
covers missing outputs. The [package limits](../../addons/fdf-external-ceph/README.md#not-verified)
identify the exporter details to confirm on the target release.
