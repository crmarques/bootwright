"""FSID-scoped cephadm retirement for exclusive hosts with whole-disk LVM OSDs."""
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import uuid


def require(value):
    if not value:
        raise ValueError("Ceph retirement evidence mismatch")


def command(*args):
    return subprocess.run(args, check=True, timeout=900, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          env={"PATH": "/usr/sbin:/usr/bin", "LANG": "C"}).stdout


def inventory(disks, volumes, fsid, expected, names):
    by_path = {}
    serials = set()
    for disk in disks:
        if disk["type"] != "disk":
            continue
        path, serial = disk["path"], disk["serial"]
        require(path not in by_path)
        if serial:
            require(serial not in serials)
            serials.add(serial)
        by_path[path] = disk
    owned = set()
    osds = set()
    for volume in volumes:
        tags = volume["lv_tags"].split(",")
        clusters = [tag.split("=", 1)[1] for tag in tags if tag.startswith("ceph.cluster_fsid=")]
        if not clusters:
            continue
        require(clusters == [fsid] and "ceph.type=block" in tags)
        ids = [tag.split("=", 1)[1] for tag in tags if tag.startswith("ceph.osd_id=")]
        require(len(ids) == 1 and re.fullmatch(r"[0-9]+", ids[0]))
        daemon = "osd." + ids[0]
        require(daemon not in osds)
        osds.add(daemon)
        match = re.fullmatch(r"(/dev/[a-zA-Z0-9]+)\([0-9]+\)", volume["devices"])
        require(match and match[1] in by_path)
        disk = by_path[match[1]]
        serial = disk["serial"]
        require(serial in expected and serial not in owned)
        spec = expected[serial]
        require(int(disk["size"]) == spec["sizeBytes"] and
                (not spec.get("wwn") or spec["wwn"] == disk["wwn"]))
        owned.add(serial)
    require(osds == {name for name in names if name.startswith("osd.")})
    return owned


def inspect(job):
    fsid = job["fsid"]
    expected = {item["serial"]: item for item in job["devices"]}
    require(len(expected) == len(job["devices"]))
    daemons = json.loads(command("/usr/sbin/cephadm", "ls"))
    require(isinstance(daemons, list))
    names = set()
    for item in daemons:
        require(item["fsid"] == fsid and item["name"] in job["daemons"] and item["name"] not in names)
        names.add(item["name"])
    disks = json.loads(command("/usr/bin/lsblk", "--bytes", "--list", "--json",
                               "--output", "TYPE,PATH,SERIAL,WWN,SIZE"))["blockdevices"]
    volumes = json.loads(command("/usr/sbin/lvs", "--reportformat", "json",
                                 "--options", "lv_tags,devices"))["report"]
    require(len(volumes) == 1)
    owned = inventory(disks, volumes[0]["lv"], fsid, expected, names)
    path = Path("/var/lib/ceph")/fsid
    require(not path.is_symlink())
    if not names and not owned and not os.path.lexists(path):
        return "absent"
    require(path.is_dir() and names == set(job["daemons"]) and names and owned == set(expected))
    return "present"


def execute(job):
    fsid = job["fsid"]
    require(str(uuid.UUID(fsid)) == fsid)
    phase = job["phase"]
    require(phase in ("observe", "module", "disable", "purge"))
    before = inspect(job)
    if phase in ("module", "disable"):
        require(before == "present")
        cli = ("/usr/bin/ceph", "--fsid", fsid)
        require(command(*cli, "fsid").decode().strip() == fsid)
        if phase == "module":
            modules = json.loads(command(*cli, "mgr", "module", "ls", "--format=json"))
            return "enabled" if "cephadm" in modules["enabled_modules"] else "disabled"
        command(*cli, "mgr", "module", "disable", "cephadm")
        modules = json.loads(command(*cli, "mgr", "module", "ls", "--format=json"))
        require("cephadm" not in modules["enabled_modules"])
        return "disabled"
    if phase == "purge" and before == "present":
        command("/usr/sbin/cephadm", "rm-cluster", "--force", "--zap-osds", "--fsid", fsid)
        require(inspect(job) == "absent")
        return "absent"
    return before


if __name__ == "__main__":
    job = json.load(sys.stdin)
    lock = os.open("/run", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    print(execute(job))
