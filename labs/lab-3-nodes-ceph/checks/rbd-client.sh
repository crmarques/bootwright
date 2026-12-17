#!/usr/bin/env bash
#
# Block check of lab-3-nodes-ceph: the scoped client rbd-canary writes and
# reads one image of the pool rbd-data and is refused outside it.
#
# Run as root on a Ceph host that holds the administrator files:
#     rbd-client.sh CONF ADMIN_KEYRING
# Take both paths from `bootwright get --kind CephCluster --name ceph-lab --detailed`.
set -euo pipefail
umask 077

(($# == 2)) || { echo "usage: rbd-client.sh CONF ADMIN_KEYRING" >&2; exit 2; }
conf=$1
admin=$2
dir=$(mktemp -d /var/tmp/lab-rbd.XXXXXXXX)
trap 'rm -rf -- "$dir"' EXIT

ceph --conf "$conf" --keyring "$admin" auth get client.rbd-canary -o "$dir/keyring" > /dev/null
rbd=(rbd --conf "$conf" --id rbd-canary --keyring "$dir/keyring")

head -c 1048576 /dev/urandom > "$dir/in"
"${rbd[@]}" import "$dir/in" rbd-data/client-canary
"${rbd[@]}" export rbd-data/client-canary "$dir/out"
cmp "$dir/in" "$dir/out"
"${rbd[@]}" resize --size 16M rbd-data/client-canary
"${rbd[@]}" info rbd-data/client-canary
if "${rbd[@]}" ls --pool .mgr > /dev/null 2>&1; then
  echo "the client listed a pool outside its scope" >&2
  exit 1
fi
"${rbd[@]}" rm rbd-data/client-canary
echo "rbd client check: OK"
