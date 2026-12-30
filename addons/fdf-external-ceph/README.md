# fdf-external-ceph

Installs IBM Fusion Data Foundation and connects the cluster to a Ceph cluster of the
same input. It delivers `dataFoundation` with the names of a storage class for block
volumes and one for shared volumes. The rules are in `specs/addons/data-foundation.md`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `openshift-storage`, the catalog from `catalogImage`, OperatorGroup, Subscription of `odf-operator` |
| `approve` | Approves exactly `startingCSV`. `odf-operator` then installs more operators and approves their plans itself. |
| `ceph-details` | The program `export-ceph-details.py` runs the script of the operator on a host of the Ceph cluster. It makes the Ceph users of this cluster. |
| `details-secret` | The Secret `rook-ceph-external-cluster-details` with their keys |
| `ceph-connection` | `StorageCluster` `ocs-external-storagecluster`, until it is `Ready` and both storage classes exist. With `multiCloudGateway` it is `Ready` only when this gateway is, too. |

## What must exist before

- A block pool, a file system, and for object storage a gateway. [Which clusters share a
  pool](#one-pool-or-several) decides who can take whose volumes.
- The Ceph manager module `prometheus`: the operator reads the state of Ceph from it.
- In the pull secret of the cluster, the login for `cp.icr.io`.
- A way for pods to the storage network. When only another interface than that of the
  default route leads there, install the cluster with `routingViaHost: true` and
  `ipForwarding: Global`. The export works without it, but then the `StorageCluster`
  never gets `Ready`, and the operator logs `i/o timeout` for port 9283.
- For a gateway with a private authority: this authority in `trustBundleRefs` of the
  cluster, too. The Multicloud Object Gateway trusts only that place, and stays
  `Configuring` without it.

## One pool or several

| Clusters | Pool | Why |
| --- | --- | --- |
| Two between which Metro-DR moves workloads | The same | It does not copy a volume. The other cluster takes the volume itself, so it needs rights on the pool. |
| All others, also a pair of hubs | One each | Whoever is administrator of a cluster can reach every volume in its pool. A hub comes back from its backup, and never takes a volume of the other one. |

A pool of its own separates only block volumes. In the example all clusters have the same
file system, and the rights of their users are for the whole of it. So whoever is
administrator of one cluster can reach the shared volumes of every other one. When that
must not be, give a cluster a file system of its own.

With one pool, each cluster still has its own Ceph users and makes its own volumes. Both
have the same names of storage classes and Secrets (DATA-FOUNDATION-23), so a volume
finds its keys on either.

## Multicloud Object Gateway

Metro-DR keeps the description of each protected workload in a bucket of the Multicloud
Object Gateway (NooBaa), on each of the two clusters. Set `multiCloudGateway: true` there,
and nowhere else: applications use the gateway of Ceph.

| | |
| --- | --- |
| Cost | One core pod with 1 CPU and 4 GiB, two database pods with 0.5 CPU, 4 GiB and a volume of 50 GiB each, and one or two endpoints with 1 CPU and 2 GiB each |
| Where its data is | With `objectGateway`, in a bucket `nb.<number>.apps.<cluster>…` there. Its user `noobaa-ceph-objectstore-user` belongs to all clusters of this gateway. Without `objectGateway`, on one more volume of 50 GiB. |
| Ways in | A service in the cluster and a route. It takes no address of a load balancer. |
| Is it well | `oc get noobaa,backingstore -n openshift-storage` shows `Ready` twice. |
| Turn it on later | A commit that changes `multiCloudGateway` in the folder of the cluster. The `StorageCluster` can be `Ready` for a moment before the gateway starts. |
| Turn it off | A commit does not remove it. The operator then only stops to look after it. |

## Limits

- No storage class is the default. When you want one, set
  `managedResources.cephBlockPools.defaultStorageClass: true` in Git.
- `aes256k` keys need Linux 7.0 or later on the nodes.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Upgrade | Change `catalogImage`, `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the plan: `oc patch installplan <name> -n openshift-storage --type merge -p '{"spec":{"approved":true}}'`. When the new operator runs, give the Ceph users its rights: `bash details.sh <host> upgrade`, [below](#run-the-script-again). |
| Renew the keys | `bash details.sh <host> renew`, [below](#run-the-script-again), and then the steps after it |
| Restore | The content from Git, and the Secret from a backup or from the runbook page of the step `ceph-details`. The volumes are in Ceph and need a backup of their own. |

### Run the script again

Never put the bare result of the script into the Secret:

| In the result | What it breaks |
| --- | --- |
| The Secrets have the names of the cluster and the pool in their names. | The operator makes new Secrets. Those that every existing volume names keep the old keys, so all volumes are cut off when these go. |
| After a renewal, the user of the operator has a number in its name, but Ceph has no such user. | The operator does not reach Ceph any more. |
| There is none with `--upgrade`. The script then changes only the users with its own names, and the one of `--run-as-user`. | The users of this cluster do not get the new rights. |
| An entry can be missing, and the script still ends well. | What needs the entry |

These lines avoid all four. They take the options from the last result, and stop before
they change the Secret when an entry is missing. Save them as `details.sh`. Start them where
`oc` reaches the cluster, with the Ceph host that has the label `_admin`, on which you can
log in as root.

```bash
# bash details.sh HOST [renew | upgrade]
set -euo pipefail
umask 077
host=root@$1 task=${2-}
stop() { echo "$1" >&2; exit 1; }
kube() { oc --namespace openshift-storage "$@"; }
work=$(mktemp -d --tmpdir=/dev/shm)
there=$(ssh "$host" mktemp -d --tmpdir=/dev/shm)
trap 'rm -r "$work"; ssh "$host" rm -r "$there"' EXIT

# The last result, the script of the operator that runs now, and the options of the last run.
kube get secret rook-ceph-external-cluster-details \
  --output jsonpath='{.data.external_cluster_details}' | base64 -d > "$work/old.json"
kube get configmap rook-ceph-external-cluster-script-config \
  --output jsonpath='{.data.script}' | base64 -d > "$work/exporter.py"
old() { jq -er --arg name "$1" '.[] | select(.name == $name).data'"$2" "$work/old.json"; }
old external-cluster-user-command '.args | ltrimstr("\"") | rtrimstr("\"")' > "$work/config.ini"
old ceph-rgw-tls-cert .cert > "$work/gateway-ca.crt" || echo 'There is no gateway with TLS.'
fsid=$(old rook-ceph-mon .fsid)
scp -q "$work"/{exporter.py,config.ini,gateway-ca.crt} "$host:$there/"
ssh "$host" "cephadm shell --fsid $fsid -- ceph orch certmgr cert get cephadm_root_ca_cert \
  > $there/monitoring-ca.crt" || echo 'The monitoring of Ceph has no certificate of cephadm.'

# What the script says holds keys, so it is never shown.
script() {
  ssh "$host" "flock /run/lock cephadm shell --fsid $fsid --mount $there:/mnt/export:z -- \
    env REQUESTS_CA_BUNDLE=/mnt/export/monitoring-ca.crt python3 /mnt/export/exporter.py \
    --config-file=/mnt/export/config.ini $* > $there/said 2>&1" || stop "The script failed: $*"
}
if [ "$task" = upgrade ]; then
  for user in $(jq -r '.[] | select(.name != "rook-ceph-dashboard-link").data
      | .userID // .adminID // empty | "client." + ltrimstr("client.")' "$work/old.json"); do
    script --upgrade "--run-as-user=$user"
    ssh "$host" "grep -qF 'Updated user $user successfully.' $there/said" ||
      stop "$user has no new rights."
  done
fi
if [ "$task" = renew ]; then script --cephx-key-rotate=rotate; else script; fi
ssh "$host" cat "$there/details.json" > "$work/raw.json"

# The names that the volumes know (DATA-FOUNDATION-21, -23), and the real user of the operator.
jq 'def short: sub("^(?<name>rook-csi-(rbd|cephfs)-(node|provisioner))-.*"; .name);
  "csi.storage.k8s.io/controller-publish-secret-" as $publish
  | map(.name |= short
    | if .name == "ceph-rbd" or .name == "cephfs" then .data |= (
        {($publish + "name"): .["csi.storage.k8s.io/provisioner-secret-name"],
         ($publish + "namespace"): "openshift-storage"} + .
        | with_entries(if .key | endswith("-secret-name") then .value |= short else . end))
      elif .name == "rook-ceph-operator-creds" then .data.userID |= sub("[.][0-9]+$"; "")
      else . end)' "$work/raw.json" > "$work/new.json"
lost=$(jq -r --slurpfile old "$work/old.json" '($old[0] | map(.name)) - map(.name)
  - ["rook-ceph-dashboard-link"] | join(", ")' "$work/new.json")
[ -z "$lost" ] || stop "The new result lacks $lost. The Secret is as before."

jq '{data: {external_cluster_details: (tojson | @base64)}}' "$work/new.json" > "$work/patch.json"
kube patch secret rook-ceph-external-cluster-details --type merge --patch-file "$work/patch.json"
kube rollout restart deployment/ocs-operator
for try in {1..60}; do
  sleep "${PAUSE:-10}"
  kube get secret --output json | jq -e --slurpfile new "$work/new.json" '
    (.items | map({(.metadata.name): .data}) | add) as $now
    | all($new[0][] | select(.name | test("^rook-csi-|^rook-ceph-operator-creds$"));
        ($now[.name] // {} | map_values(@base64d)) == .data)' > "$work/same" &&
    echo 'The four Secrets of the volumes and that of the operator are as in the new result.' && exit
done
stop 'The operator did not take the new keys. Look at the log of the deployment ocs-operator.'
```

After `renew`:

- The script made four new Ceph users for the volumes, with a number at the end. A volume
  that is mounted goes on with the old user. Restart each node, one after the other. Only
  then remove the four old users with `ceph auth rm`.
- Never use `ceph auth rotate` for these four: it ends the old key while volumes are
  mounted with it.
- The script does not renew the key of the operator. No volume uses that one, so for it
  run `ceph auth rotate client.healthchecker-<cluster> > /dev/null` on the Ceph host,
  and then `bash details.sh <host>`.
- Bootwright does not run the script for this cluster any more (DATA-FOUNDATION-19).

Vendor: [External
mode](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/deploying_openshift_data_foundation_in_external_mode/index),
[updates](https://docs.redhat.com/en/documentation/red_hat_openshift_data_foundation/4.20/html-single/updating_openshift_data_foundation/index),
[Ceph users](https://docs.ceph.com/en/latest/rados/operations/user-management/).

## Owner mark and removal

In the cluster: the label `bootwright.io/owner` on each object. In Ceph: one mark
per user, with `ceph config-key`.

The program has no `remove`, because the volumes of applications need the users. So
`destroy` removes this add-on only together with its cluster. Then the Ceph users and
all volumes stay in Ceph. After you are sure, delete the users there. The whole line must
fit, because the name of another cluster can begin or end with that of this one:

```
ceph auth ls | grep -E '^client[.](healthchecker|csi-(rbd|cephfs)-(node|provisioner))-<cluster>(-<pool>|-<filesystem>)?([.][0-9]+)?$'
ceph auth rm client.<user>
```

The bucket of its Multicloud Object Gateway stays, too: `nb.<number>.apps.<cluster>…`.

The other cluster of a shared pool goes on as before, and the volumes of the one that is
gone stay between its own. Do not look for them by comparing the pool with the
`PersistentVolume` objects that are left. A snapshot (`csi-snap-…`), the helper of a clone
(`…-temp`) and a volume that Metro-DR has not restored yet have no such object, but hold
data that is in use. So nothing can be deleted by such a comparison. The pool keeps all of
them, until a tool or the support of the vendor removes them.

Delete a pool only when no cluster uses it. Leave `rgw-admin-ops-user`: other clusters
use it, too.

## Not proved yet

- The Multicloud Object Gateway. The chart was rendered, and how the operator reacts was
  read in its source (4.22): the cost, the bucket at the gateway of Ceph, and that the
  `StorageCluster` waits for it.
- A pool of two clusters, and the names of the Secrets. A fake Ceph host has shown that the
  exports leave each other alone. No volume moved between two real clusters.
- `details.sh`. A test runs it against a fake Ceph host and a fake cluster, and what the
  script and the operator do was read in their sources (4.22). No key was renewed and no
  user upgraded on a real cluster. Try it on a cluster without data first, and compare it
  with the documents of the vendor for your release.
- Catalog, channel and CSV come from vendor documents. This package never ran on a
  cluster.
- A Ceph cluster whose monitoring answers with HTTPS and a certificate of `cephadm`. The
  program gives the script the authority from `ceph orch certmgr`.
