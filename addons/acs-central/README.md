# acs-central

Builds the central part of Red Hat Advanced Cluster Security: its database, the scanner and
the pages for people. It delivers `securityHub`. Bind it to the group of the hubs, so it runs
on the active one, or to one cluster.

| Step | Does |
| --- | --- |
| `credentials` | The login of the administrator, the certificate of `host` and the authorities, on every hub |
| `known-identity` | After a loss: takes the certificate authority from another hub that still has it |
| `central` | `Central` `stackrox-central-services`, until it is `Deployed` and `Available` |
| `identity` | Waits until the central part answers at `host`, then copies its certificate authority to every other hub |

## What must exist before

- `acs` on each hub, with the same version.
- DNS leads `host` to the hub on which the central part runs, for example through
  `global-load-balancer`. The connection must reach it as it is: nothing on the way may end
  the encryption. The sensors ask there for the TLS name `central.stackrox`, so a balancer
  that looks at names needs both.
- A storage class for three volumes: 100 GiB, 200 GiB for the backups that the database makes
  before an upgrade, and 50 GiB for the scanner.
- Room for about 12 cores and 21 GiB of memory, in the settings of the vendor.
- The user name in `adminLogin` is `admin`. The product knows no other one.

## After the loss of a hub

The sensors of all clusters trust one certificate authority. The other hub has a copy of it
in `Secret/central-tls`, so nobody has to change the sensors.

Bootwright makes no backup of the database. The vendor has one, to a bucket each day or each
week: [Backing up and
restoring](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_security_for_kubernetes/5.0/html/backup_and_restore/).
A person restores it. The order counts:

1. Do steps 1 to 7 of [The active hub is
   lost](../acm-backup-schedule/README.md#the-active-hub-is-lost), **unless somebody has done
   them already**: a second restore can bring old fences back. The lost hub is off then,
   and the root of the group is on the other one. There, Argo CD builds the central part, and
   its operator takes the copy of the authority.

   When the Git server is lost too, Argo CD builds nothing before Git is back, and `apply`
   waits for the central part in vain. Then apply it from the folder of the input:

   ```sh
   copy=$(mktemp -d)
   cp -r gitops-repos/<repository>/acs-central "$copy"
   helm dependency build "$copy/acs-central/clusters/<group>/central"
   helm template central "$copy/acs-central/clusters/<group>/central" | oc apply --server-side -f -
   ```
2. Lead the name `host` to this hub.
3. With a backup: wait until the central part answers at `host`, and restore it with
   `roxctl`.
4. Do step 8 there. Its `bootwright apply` also looks at each cluster.

| The database | Then |
| --- | --- |
| Restored before step 4 | Each cluster connects by itself, and the findings are there. |
| Empty | Step 4 registers each cluster again. Rules that are in Git come back. Findings, and settings that somebody made on the pages, are lost. |

A backup that is restored after step 4 knows no cluster any more, because each has a new
registration. For each one, run the block `Register the cluster` of the runbook. It replaces
the old entry with its findings.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator keeps it running. |
| Renew | The operator makes a second certificate authority after three of its five years, and swaps both after four. Copy the identity to the other hub then: run the block `Share the identity` of the runbook again. |
| Password | Change it in `Secret/central-admin-login` in `stackrox`. The operator takes it over at its next look. Give `acs-member` the same one. |
| Upgrade | With `acs` |
| Restore | As above |

## Owner mark and removal

The mark is the label `bootwright.io/owner`. With `Central`, the operator deletes the
certificate authority, and with it the trust of every sensor. So the object has the options
`Prune=false` and `Delete=false`, and Argo CD never deletes it. `destroy` first deletes the
copy on each other hub, but not where a central part runs, and then `Central`.

The volumes `central-db` and `central-db-backup` stay, with all findings. While they are
there, the operator refuses a new `Central` on this hub (`Please remove the storageClassName
and size properties`). When nobody needs the findings, delete them:
`oc delete pvc central-db central-db-backup -n stackrox`.

`Secret/central-tls` holds the key of the authority. Whoever can read it can pretend to be
any part of the product. Bootwright never writes it to a file, a message or Git.

## Not proved yet

The programs ran on small Kubernetes clusters with the public build 5.0.2: the copy, the loss
of the hub, and the central part on the other one, with a backup and with an empty database.
After the restore, a cluster was back in half a minute with its findings. Not tried:

- OpenShift with its Route, and the operator from the catalog
- The way with Argo CD: a person applied `Central` on the other hub
- The scanner, and the sizes of the vendor
- An authority that the operator renewed after some years
