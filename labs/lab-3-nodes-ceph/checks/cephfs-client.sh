#!/usr/bin/env bash
#
# File check of lab-3-nodes-ceph: the scoped client cephfs-canary mounts its
# own subvolume with the kernel client, writes and reads one file, and is
# refused on another subvolume.
#
# Run as root on a Ceph host that holds the administrator files:
#     cephfs-client.sh CONF ADMIN_KEYRING
# Take both paths from `bootwright get --kind CephCluster --name ceph-lab --detailed`.
set -euo pipefail
umask 077

(($# == 2)) || { echo "usage: cephfs-client.sh CONF ADMIN_KEYRING" >&2; exit 2; }
conf=$1
admin=$2
dir=$(mktemp -d /var/tmp/lab-cephfs.XXXXXXXX)
mkdir "$dir/own" "$dir/other"
cleanup() {
  umount "$dir/own" 2> /dev/null || true
  umount "$dir/other" 2> /dev/null || true
  rm -rf -- "$dir"
}
trap cleanup EXIT

ceph=(ceph --conf "$conf" --keyring "$admin")
"${ceph[@]}" auth get-key client.cephfs-canary -o "$dir/secret" > /dev/null
own=$("${ceph[@]}" fs subvolume getpath files cephfs-canary --group_name apps)
other=$("${ceph[@]}" fs subvolume getpath files docs --group_name apps)
options="name=cephfs-canary,secretfile=$dir/secret,fs=files,conf=$conf"

mount -t ceph ":$own" "$dir/own" -o "$options"
head -c 1048576 /dev/urandom > "$dir/in"
cp "$dir/in" "$dir/own/canary"
sync
cmp "$dir/own/canary" "$dir/in"
rm -f -- "$dir/own/canary"

if mount -t ceph ":$other" "$dir/other" -o "$options" 2> /dev/null && cp "$dir/in" "$dir/other/canary" 2> /dev/null; then
  echo "the client wrote outside its subvolume" >&2
  exit 1
fi
echo "cephfs client check: OK"
