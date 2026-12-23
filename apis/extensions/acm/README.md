# acm

`acm` teaches Bootwright the hub of a fleet, its backup and the proof of its
members, with Advanced Cluster Management.

| Topic | Answer |
| --- | --- |
| Gives | The gate (`Gate`) that proves the members of a fleet. The add-ons `acm` and `acm-*` use it. |
| Limits | Each delivery to a Fleet is blocked unless every member is accepted, available and has its recorded cluster ID on the active hub (ACM-1). Backups are not scheduled before a storage location is available (ACM-4). Passive sync is a separate opt-in and does not activate managed clusters (ACM-5). |
| Rights | `cluster`: network and the login of the active hub. The gate only reads, to check the members (ACM-1, ACM-2). |
| On the controller | Nothing more. |
| From the operator | The `importOwner` of the fleets file (ACM-1). A dedicated RGW bucket for `acm-ceph-backup-storage` (ACM-3), or an independent S3-compatible store for `acm-backup-storage`. Before passive sync, a verified complete backup and a standby with no active writer (ACM-5). |
| After an interruption | Nothing of its own: once the stop of the last attempt is admitted (SAFETY-56), the step is observed, then continued or blocked (PLAN-26). |
| A removal leaves | Hub management, backup and disaster recovery resources, such as `MultiClusterHub`. A cascade that would delete them is refused (ACM-7, DESTROY-64). |

The rules are in `acm.md`.
