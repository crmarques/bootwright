"""The OSD disks of a member: which they are, what they hold, how they are cleared. It runs on the member itself.

A disk is the dict that `layout.disks` makes. In a removal, `recorded` says that the record names it.
"""

import contextlib
import glob
import json
import os
import re
import shutil

from bootwright import run
from bootwright.call import Failure, pause

BLOCKS, NICS = "/sys/class/block/", "/sys/class/net/"
USB_LINK = ("cdc_ether", "cdc_eem", "cdc_ncm", "rndis_host")  # the internal link to the hardware controller
PAUSE = 5


# --- Identity (CEPH-37, DISKS-15, SAFETY-6) -------------------------------------------------------

@contextlib.contextmanager
def held(macs, disks, may_lack=False):
    """Opens the disks, proves the machine and each of them, and gives their names, such as `sdb`.

    Linux gives the name of an open disk to no other one. So each name is true until the block ends. With `may_lack`,
    a disk that the machine no longer has is no error, and its name is empty.
    """
    with contextlib.ExitStack() as streams:
        found = [prove(disk, streams) for disk in disks]
        wrong = [reason for _, reason, gone in found if reason and not (gone and may_lack)]
        real = sorted(permanent_address(name) for name in os.listdir(NICS) if os.path.exists(NICS + name + "/device")
                      and os.path.basename(os.path.realpath(NICS + name + "/device/driver")) not in USB_LINK)
        if disks and real != macs:
            wrong.insert(0, "it has the MAC addresses %s and not %s" % (", ".join(real) or "(none)", ", ".join(macs)))
        if wrong:
            raise Failure("safety.identity", "It is not what its Machine declares: %s." % "; ".join(wrong))
        yield ["" if gone else name for name, _, gone in found]


def prove(disk, streams):
    """The name of a disk, what is not as declared, and whether the disk is gone. Another one can be in its place."""
    path = disk["path"]
    try:
        number = os.fstat(streams.enter_context(open(path, "rb")).fileno()).st_rdev
    except OSError as error:
        return "", "`%s` does not open: %s" % (path, error.strerror), isinstance(error, FileNotFoundError)
    name = os.path.basename(os.path.realpath("/sys/dev/block/%d:%d" % (os.major(number), os.minor(number))))
    if not re.fullmatch(r"sd[a-z]+|nvme\d+n\d+", name):
        return name, "`%s` leads to `%s`, and this is no whole disk" % (path, name), False
    real, wanted = serial_number(name), disk["serialNumber"].strip()
    if real != wanted:
        return name, "`%s` has the serial number `%s` and not `%s`" % (path, real, wanted), real != ""
    size = 512 * int(read(BLOCKS + name + "/size"))
    if size != disk["sizeBytes"]:
        return name, "`%s` has %d bytes and not %d" % (path, size, disk["sizeBytes"]), False
    return name, "", False


def permanent_address(name):
    """A port of a bond shows the address of the bond."""
    return (read(NICS + name + "/bonding_slave/perm_hwaddr") or read(NICS + name + "/address")).lower()


def serial_number(name):
    found = read(BLOCKS + name + "/device/serial")
    if not found and os.path.exists(BLOCKS + name + "/device/vpd_pg80"):
        with open(BLOCKS + name + "/device/vpd_pg80", "rb") as stream:
            page = stream.read()
        found = page[4:4 + int.from_bytes(page[2:4], "big")].decode("ascii", "replace")
    return found.strip(" \0")


# --- Content (DISKS-5) ----------------------------------------------------------------------------

def content(name):
    """Why the disk is not blank, or an empty text. A disk that cannot be read is not blank."""
    nodes = [name] + partitions(name)
    for node in nodes:
        found = run.command(["wipefs", "--no-act", "--noheadings", "--output", "TYPE", "/dev/" + node], check=False)
        if found.code or found.out.strip():
            return "cannot be read" if found.code else "holds the signature `%s`" % found.out.split()[0]
    users = [user for node in nodes for user in os.listdir(BLOCKS + node + "/holders")]
    return "is used by `%s`" % users[0] if users else in_use(name)


def in_use(name):
    """What the system mounted from the disk, also through volumes and encrypted devices on it, or an empty text."""
    mounted = {line.split()[2] for line in read("/proc/self/mountinfo").splitlines()}
    swaps = {line.split()[0] for line in read("/proc/swaps").splitlines()}
    used = [node for node in above(name) if read(BLOCKS + node + "/dev") in mounted or "/dev/" + node in swaps]
    return "is mounted or swap (`%s`)" % used[0] if used else ""


def above(name):
    """The disk and every device that stands on it."""
    direct = partitions(name) + os.listdir(BLOCKS + name + "/holders")
    return [name] + [other for node in direct for other in above(node)]


def partitions(name):
    folder = BLOCKS + name + "/"
    return sorted(node for node in os.listdir(folder) if os.path.exists(folder + node + "/partition"))


def volumes():
    """Every volume of LVM: the whole disks below it, its group, its path, and the tags of `ceph-volume`. The free
    space of a group has no path, and a disk that only has the label of LVM no group."""
    if not shutil.which("pvs"):
        return []
    # Without a devices file, LVM also shows a disk that it was never told about. One of the tags is a key.
    shown = run.command(["pvs", "--devicesfile", "", "--reportformat", "json",
                         "--options", "pv_name,pv_in_use,vg_name,lv_name,lv_tags"], check=False, quiet=True)
    if shown.code:
        raise Failure("safety.unknown", "`pvs` does not say which volumes there are (exit code %d)." % shown.code)
    return [{"disks": below(os.path.realpath(row["pv_name"])), "group": row["vg_name"], "used": row["pv_in_use"],
             # `lv_path` is also empty for a part of a mirror or a thin pool.
             "path": row["lv_name"] and "/dev/%s/%s" % (row["vg_name"], row["lv_name"]),
             "tags": dict(tag.partition("=")[::2] for tag in row["lv_tags"].split(","))}
            for rows in json.loads(shown.out)["report"][0].values() for row in rows]


def below(device):
    """The whole disks under a device, also through encryption and RAID. The folder of a partition is in that of its
    disk."""
    folder = os.path.realpath(BLOCKS + os.path.basename(device))
    under = [os.path.dirname(folder)] if os.path.exists(folder + "/partition") else glob.glob(folder + "/slaves/*")
    return sorted({disk for one in under for disk in below(one)}) or [os.path.basename(device)]


def on_luks(folder):
    """Whether everything that a device stores goes through LUKS. The folder is the one of the kernel."""
    under = glob.glob(folder + "/slaves/*")
    return read(folder + "/dm/uuid").startswith("CRYPT-") or bool(under) and all(map(on_luks, under))


def of_cluster(fsid):
    """The volumes with the tag of this cluster."""
    return [one for one in volumes() if fsid and one["tags"].get("ceph.cluster_fsid") == fsid]


# --- Clearing (CEPH-39, CEPH-195) -----------------------------------------------------------------

def refuse_content(macs, disks):
    """Refuses each disk that holds something, unless its Machine says that it may go."""
    with held(macs, disks) as names:
        to_overwrite(names, disks)


def overwrite(macs, disks, image, fsid):
    """Clears those disks whose content may go. `refuse_content` has passed on every member before."""
    with held(macs, disks) as names:
        for name in to_overwrite(names, disks):
            zap(name, image, fsid)


def to_overwrite(names, disks):
    full, wrong = [], []
    for name, disk in zip(names, disks):
        reason = content(name)
        if reason and disk.get("onInstall") == "overwrite":
            full.append(name)
            reason = obstacle(name, names)
        if reason:
            wrong.append("`%s` %s" % (disk["path"], reason))
    if wrong:
        raise Failure("safety.disk-not-empty", "It has disks that are not blank: %s." % "; ".join(wrong))
    return full


def obstacle(name, names):
    """Why the disk cannot be cleared although its content may go, or an empty text."""
    found = volumes()
    groups = {one["group"] for one in found if name in one["disks"] and one["group"]}
    others = [disk for one in found if one["group"] in groups for disk in one["disks"] if disk not in names]
    return in_use(name) or ("shares a volume group with `%s`" % others[0] if others else "")


def left(macs, disks, fsid):
    """The disks of the record that stay as they are, each with the reason. It fails when it cannot clear one that is
    ours."""
    with held(macs, disks, may_lack=True) as names:
        ours = to_clear(names, disks, fsid)
        found = [{**disk, "reason": why_it_stays(name)} for name, disk in zip(names, disks)
                 if disk["recorded"] and name not in ours]
        return [disk for disk in found if disk["reason"]]


def why_it_stays(name):
    if not name:
        return "the member no longer has it"
    reason = content(name)
    return reason and "it %s, and shows nothing of this cluster" % reason


def clear(macs, disks, image, fsid):
    with held(macs, disks, may_lack=True) as names:
        for name in to_clear(names, disks, fsid):
            zap(name, image, fsid)


def to_clear(names, disks, fsid):
    """The disks that still show this cluster. Each other one can be in use for something else since."""
    found, ours, wrong = volumes(), [], []
    for name, disk in zip(names, disks):
        here = [one for one in found if name in one["disks"]]
        # Free space counts only in a group without a volume, which `ceph-volume` has just made.
        here = [one for one in here if one["path"]] or here
        others = [one["path"] for one in here if not shows(one, fsid, disk["recorded"])]
        if len(others) < len(here):
            ours.append(name)
            wrong += ["`%s` also holds `%s`, and this is not of the cluster" % (name, path) for path in others]
    wrong += ["`%s` %s" % (name, reason) for name in ours for reason in [obstacle(name, ours)] if reason]
    if wrong:
        raise Failure("safety.foreign", "It has disks that cannot be cleared: %s. Free each one by hand when nobody "
                      "needs what it holds, or take it out of the host." % "; ".join(wrong))
    return ours


def shows(volume, fsid, recorded):
    """Whether it is of the cluster. `ceph-volume` makes a group, then a volume, and later gives it the FSID as a tag.
    When it clears a disk, the label of LVM goes last. In between, only the record can tell whose it is. A group that
    LVM cannot read any more is no such label: it says `used`."""
    tag, path = volume["tags"].get("ceph.cluster_fsid"), volume["path"] or "/dev/%s/osd-" % volume["group"]
    begun = tag in (None, "null") and path.startswith("/dev/ceph-") and "/osd-" in path
    return tag == fsid or recorded and (begun or not volume["used"])


def zap(name, image, fsid):
    for last in (False, False, True):
        # The exit code proves nothing, so the disk is read again. What it says can hold the key of another OSD.
        run.command(["cephadm", "--image", image, "ceph-volume", "--fsid", fsid, "--",
                     "lvm", "zap", "--destroy", "/dev/" + name], env={"TMPDIR": "/var/tmp"}, check=False,
                    timeout=600, quiet=True)
        reason = content(name)
        if not reason:
            return
        if last:
            raise Failure("ceph.not-clean", "`ceph-volume lvm zap` does not clear `%s`: it %s. "
                          "Read `/var/log/ceph/%s/ceph-volume.log` there." % (name, reason, fsid))
        pause(PAUSE)


# --- OSDs (CEPH-189) ------------------------------------------------------------------------------

def osds(macs, disks, fsid):
    """For each disk, the OSDs of this cluster on it, and whether their volume is really encrypted."""
    with held(macs, disks, may_lack=True) as names:
        found = [one for one in of_cluster(fsid) if one["tags"].get("ceph.type") == "block"]
        return [[{"id": one["tags"].get("ceph.osd_id"), "encrypted": is_encrypted(one["path"])}
                 for one in found if name in one["disks"]] for name in names]


def is_encrypted(volume):
    return bool(shutil.which("cryptsetup")) and not run.command(["cryptsetup", "luksDump", volume], check=False).code


def read(path):
    """The text of a file, or an empty one when there is no such file."""
    try:
        with open(path, encoding="utf-8", errors="replace") as stream:
            return stream.read().strip()
    except (FileNotFoundError, NotADirectoryError):
        return ""
