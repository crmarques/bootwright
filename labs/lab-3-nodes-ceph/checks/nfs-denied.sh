#!/usr/bin/env bash
#
# NFS refusal check of lab-3-nodes-ceph: the client that the export denies
# cannot mount /docs. NFS-Ganesha hides an export from a client whose entry is
# NONE, so the mount reports a missing path, not an access error.
#
# Run as root on the denied guest:
#     nfs-denied.sh SERVER
# SERVER is the address of the host that runs the nfs.shares daemon.
set -euo pipefail
umask 077

(($# == 1)) || { echo "usage: nfs-denied.sh SERVER" >&2; exit 2; }
server=$1
dir=$(mktemp -d /var/tmp/lab-nfs-denied.XXXXXXXX)
mkdir "$dir/mnt"
cleanup() {
  umount "$dir/mnt" 2> /dev/null || true
  rm -rf -- "$dir"
}
trap cleanup EXIT

if mount -t nfs4 -o proto=tcp "$server:/docs" "$dir/mnt" 2> "$dir/err"; then
  echo "the denied client mounted /docs" >&2
  exit 1
fi
cat "$dir/err"
echo "nfs denied check: OK"
