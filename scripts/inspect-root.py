"""Read-only inspection entry point for a trusted discovery initramfs."""
import datetime
import json
import os
from pathlib import Path
import re
import sys

sys.path.insert(0, "/run/discovery")
import disk_discovery_worker as worker
import disk_inventory as inventory
import physical_machine_identity as identity


def zeroed(fd, size):
    offset = 0
    while offset < size:
        length = min(4 << 20, size-offset)
        data = os.pread(fd, length, offset)
        if len(data) != length:
            raise inventory.Refused("short disk read")
        if data.count(0) != length:
            return False
        offset += length
    return True


def inspect(request):
    worker.ram_boundary()
    context = request["context"]
    if not re.fullmatch("ctx-[0-9a-f]{32}", context):
        raise inventory.Refused("invalid context")
    claim = request["claim"]
    if not re.fullmatch("[0-9a-f]{64}", claim) or not request["rootSerial"]:
        raise inventory.Refused("missing machine or disk identity")
    identity.prove(request["uuid"], request["macs"])
    before = inventory.collect(single_disk=True)
    disks = []
    root = 0
    for path in sorted(Path("/sys/class/block").iterdir()):
        if not inventory.NAME.fullmatch(path.name):
            continue
        disk = inventory.read_disk(path, Path("/dev"), single_disk=True)
        if not disk["fixed"] or not disk["writable"] or not disk.get("serialNumber"):
            raise inventory.Refused("unsupported disk")
        result = {key: disk[key] for key in ("serialNumber", "model", "wwn", "sizeBytes") if key in disk}
        result["blank"] = False
        if disk["serialNumber"] == request["rootSerial"]:
            root += 1
            if any((path/"holders").iterdir()) or any(path.glob("*/partition")):
                raise inventory.Refused("root has partitions or holders")
            with inventory.block_descriptor(Path("/dev")/path.name) as (fd, number):
                seq = inventory.number_ioctl(fd, inventory.BLKGETDISKSEQ)
                dev = "%d:%d" % (os.major(number), os.minor(number))
                if not seq or inventory.read_identity(path, fd, dev, seq) != disk:
                    raise inventory.Refused("changed root")
                result["blank"] = zeroed(fd, disk["sizeBytes"])
                if inventory.read_identity(path, fd, dev, seq) != disk:
                    raise inventory.Refused("changed root")
        disks.append(result)
    if root != 1 or len(disks) != len(before) or before != inventory.collect(single_disk=True):
        raise inventory.Refused("ambiguous inventory")
    worker.ram_boundary()
    identity.prove(request["uuid"], request["macs"])
    now = datetime.datetime.now(datetime.timezone.utc)
    return dict(context=context, claim=claim, disks=disks, checked=now.isoformat(),
                expires=(now+datetime.timedelta(minutes=30)).isoformat())


if __name__ == "__main__":
    json.dump(inspect(json.loads(sys.stdin.buffer.read(4096))), sys.stdout)
