#!/usr/bin/env bash
#
# Failover drill of lab-3-nodes-ceph: fail the active MDS of the file system
# files while a client holds a mount, wait for the standby to take rank 0 and
# prove that the data is still readable and writable. It changes no declared
# object, so no apply follows.
#
# Run as root on a Ceph host that holds the administrator files:
#     mds-failover.sh CONF ADMIN_KEYRING
# Take both paths from `bootwright get --kind CephCluster --name ceph-lab --detailed`.
set -euo pipefail
umask 077

(($# == 2)) || { echo "usage: mds-failover.sh CONF ADMIN_KEYRING" >&2; exit 2; }
conf=$1
admin=$2
dir=$(mktemp -d /var/tmp/lab-mds.XXXXXXXX)
mkdir "$dir/mnt"
cleanup() {
  umount "$dir/mnt" 2> /dev/null || true
  rm -rf -- "$dir"
}
trap cleanup EXIT

ceph=(ceph --conf "$conf" --keyring "$admin")
active() {
  "${ceph[@]}" fs get files --format json |
    python3 -c 'import json, sys; info = json.load(sys.stdin)["mdsmap"]["info"].values(); print(" ".join(str(d["gid"]) for d in info if d["rank"] == 0 and d["state"] == "up:active"))'
}

"${ceph[@]}" auth get-key client.admin -o "$dir/secret" > /dev/null
path=$("${ceph[@]}" fs subvolume getpath files cephfs-canary --group_name apps)
mount -t ceph ":$path" "$dir/mnt" -o "name=admin,secretfile=$dir/secret,fs=files,conf=$conf"
head -c 1048576 /dev/urandom > "$dir/in"
cp "$dir/in" "$dir/mnt/before"
sync

before=$(active)
start=$(date +%s)
"${ceph[@]}" mds fail files:0
now=
for _ in $(seq 1 300); do
  now=$(active)
  if [ -n "$now" ] && [ "$now" != "$before" ]; then
    break
  fi
  sleep 1
done
printf 'Active rank 0 changed in %s s\n' "$(($(date +%s) - start))"
[ -n "$now" ] && [ "$now" != "$before" ]

cmp "$dir/mnt/before" "$dir/in"
cp "$dir/in" "$dir/mnt/after"
sync
cmp "$dir/mnt/after" "$dir/in"
rm -f -- "$dir/mnt/before" "$dir/mnt/after"
echo "mds failover drill: OK"
