#!/usr/bin/env bash
#
# NFS check of lab-3-nodes-ceph: an allowed client mounts the export /docs,
# writes one file and reads it back as the owner of the subvolume.
#
# Run as root on a guest that the export allows (not the denied one):
#     nfs-client.sh SERVER
# SERVER is the address of the host that runs the nfs.shares daemon.
set -euo pipefail
umask 077

(($# == 1)) || { echo "usage: nfs-client.sh SERVER" >&2; exit 2; }
server=$1
dir=$(mktemp -d /var/tmp/lab-nfs.XXXXXXXX)
mkdir "$dir/mnt"
cleanup() {
  umount "$dir/mnt" 2> /dev/null || true
  rm -rf -- "$dir"
}
trap cleanup EXIT

# Every entry of the export squashes root, and the subvolume belongs to 2000:2000.
chmod 0711 "$dir"
as_owner=(setpriv --reuid=2000 --regid=2000 --clear-groups --)

mount -t nfs4 -o proto=tcp "$server:/docs" "$dir/mnt"
head -c 1048576 /dev/urandom > "$dir/in"
chmod 0644 "$dir/in"
"${as_owner[@]}" cp "$dir/in" "$dir/mnt/nfs-canary"
sync
"${as_owner[@]}" cmp "$dir/in" "$dir/mnt/nfs-canary"
want=$(sha256sum < "$dir/in")
got=$("${as_owner[@]}" cat "$dir/mnt/nfs-canary" | sha256sum)
[[ $got == "$want" ]] || { echo "the checksum of the read-back differs" >&2; exit 1; }
"${as_owner[@]}" rm -f -- "$dir/mnt/nfs-canary"
echo "nfs client check: OK"
