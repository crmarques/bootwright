#!/usr/bin/env bash
#
# NVMe-oF check of lab-3-nodes-ceph: the declared initiator connects to the
# subsystem application through one gateway, writes and reads back 1 MiB on
# namespace 1 and disconnects. A host NQN that the subsystem does not list is
# refused.
#
# Run as root on a guest with nvme-cli:
#     nvme-client.sh SERVER
# SERVER is the address of a host that runs an nvmeof gateway. The image
# nvme-disk is dedicated to the subsystem: the script refuses a namespace that
# is not 1 GiB, carries a signature or holds data in its first MiB, and
# restores that MiB to zero.
set -euo pipefail
umask 077

(($# == 1)) || { echo "usage: nvme-client.sh SERVER" >&2; exit 2; }
server=$1
subsystem=nqn.2026-01.test.example:application
initiator=nqn.2026-01.test.example:initiator
denied=nqn.2026-01.test.example:denied
port=4420
dir=$(mktemp -d /var/tmp/lab-nvme.XXXXXXXX)
connected=false
dirty=
device=
cleanup() {
  result=$?
  trap - EXIT
  if [[ -n $dirty ]]; then
    dd if=/dev/zero of="$device" bs=1048576 count=1 conv=fsync,notrunc status=none || result=1
  fi
  if [[ $connected == true ]]; then
    nvme disconnect -n "$subsystem" > /dev/null || result=1
  fi
  rm -rf -- "$dir"
  exit "$result"
}
trap cleanup EXIT

modprobe nvme-tcp
nvme discover -t tcp -a "$server" -s "$port" --hostnqn "$initiator" | grep -F "$subsystem"
nvme connect -t tcp -a "$server" -s "$port" -n "$subsystem" --hostnqn "$initiator"
connected=true

for _ in $(seq 1 30); do
  for block in /sys/block/nvme*n1; do
    [[ -r $block/device/subsysnqn && $(< "$block/device/subsysnqn") == "$subsystem" ]] && device=/dev/${block##*/}
  done
  [[ -n $device ]] && break
  sleep 1
done
[[ -b $device ]] || { echo "the namespace of $subsystem did not appear" >&2; exit 1; }
[[ $(blockdev --getsize64 "$device") == 1073741824 ]] || { echo "$device is not 1 GiB" >&2; exit 1; }
[[ -z $(wipefs --no-act --noheadings --output TYPE "$device") ]] || { echo "$device carries a signature" >&2; exit 1; }
cmp -n 1048576 "$device" /dev/zero || { echo "the first MiB of $device holds data" >&2; exit 1; }

head -c 1048576 /dev/urandom > "$dir/in"
dirty=true
dd if="$dir/in" of="$device" bs=1048576 count=1 conv=fsync,notrunc status=none
dd if="$device" of="$dir/out" bs=1048576 count=1 iflag=direct status=none
want=$(sha256sum < "$dir/in")
got=$(sha256sum < "$dir/out")
[[ $got == "$want" ]] || { echo "the checksum of the read-back differs" >&2; exit 1; }
dd if=/dev/zero of="$device" bs=1048576 count=1 conv=fsync,notrunc status=none
dirty=
cmp -n 1048576 "$device" /dev/zero

nvme disconnect -n "$subsystem"
connected=false

if nvme connect -t tcp -a "$server" -s "$port" -n "$subsystem" --hostnqn "$denied" 2> /dev/null; then
  nvme disconnect -n "$subsystem" > /dev/null || true
  echo "the host $denied connected" >&2
  exit 1
fi
echo "nvme client check: OK"
