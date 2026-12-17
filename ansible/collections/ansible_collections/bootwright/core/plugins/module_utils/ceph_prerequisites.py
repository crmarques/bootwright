"""The declared Ceph host prerequisite table (K18): what each package is for and who installs it.

A row's provider is either the vendor preflight, whose own package lists name it, or a Bootwright
addition. A row's stage says who performs its install: the Bootwright bootstrap transaction, which
must precede the preflight because the preflight runs from it, or the vendor preflight through its
package list option. A condition other than always names the frozen request fact that selects it.
"""

from __future__ import annotations

import collections

from ansible_collections.bootwright.core.plugins.module_utils import ceph_distribution

VENDOR = "vendor preflight"
BOOTWRIGHT = "Bootwright addition"
BOOTSTRAP = "bootstrap"
PREFLIGHT = "preflight"
ALWAYS = "always"

Row = collections.namedtuple("Row", "package purpose condition programs provider stage")

ROWS = (
    Row("cephadm", "the native orchestrator", ALWAYS, ("/usr/sbin/cephadm",), VENDOR, PREFLIGHT),
    Row("ceph-common", "the native client commands", ALWAYS,
        ("/usr/bin/ceph", "/usr/bin/ceph-authtool", "/usr/bin/rbd", "/usr/bin/rados", "/usr/bin/radosgw-admin"), VENDOR, PREFLIGHT),
    Row("chrony", "the time service cephadm requires", ALWAYS, (), VENDOR, PREFLIGHT),
    Row("podman", "the container runtime cephadm only recommends", ALWAYS, ("/usr/bin/podman",), VENDOR, PREFLIGHT),
    Row("lvm2", "OSD logical volumes", ALWAYS,
        ("/usr/sbin/lvs", "/usr/sbin/pvs", "/usr/sbin/lvmdevices", "/usr/sbin/lvcreate", "/usr/sbin/lvremove", "/usr/sbin/lvm"), VENDOR, PREFLIGHT),
    Row("sos", "the vendor support report tool", ALWAYS, (), VENDOR, PREFLIGHT),
    Row("rpcbind", "the vendor list's NFS port mapper, only for an NFS service", "nfsGanesha", (), VENDOR, PREFLIGHT),
    Row("firewalld", "the host firewall cephadm opens daemon ports in", ALWAYS, ("/usr/bin/firewall-cmd",), VENDOR, PREFLIGHT),
    Row("cephadm-ansible", "the vendor preflight itself", ALWAYS, (), BOOTWRIGHT, BOOTSTRAP),
    Row("python3-pyyaml", "the preflight admission reads the frozen playbooks", ALWAYS, (), BOOTWRIGHT, BOOTSTRAP),
    Row(ceph_distribution.LICENCE_PACKAGE, "the provider license the tool's lists omit", ALWAYS, (), BOOTWRIGHT, BOOTSTRAP),
    Row("crypto-policies", "the inherited host crypto policy", "inheritedPolicy", (), BOOTWRIGHT, BOOTSTRAP),
    Row("crypto-policies-scripts", "the inherited host crypto policy", "inheritedPolicy", (), BOOTWRIGHT, BOOTSTRAP),
    Row("openssl", "the pull broker's TLS client", ALWAYS, ("/usr/bin/openssl",), BOOTWRIGHT, PREFLIGHT),
    Row("nfs-ganesha", "an NFS service placed on the host", "nfsGanesha", (), BOOTWRIGHT, PREFLIGHT),
    Row("cryptsetup", "an encrypted OSD placed on the host", "encryptedOSD", ("/usr/sbin/cryptsetup",), BOOTWRIGHT, PREFLIGHT),
)

CONDITIONS = frozenset((ALWAYS, "inheritedPolicy", "nfsGanesha", "encryptedOSD"))

# A program the Ceph helpers run that the base managed OS provides, by name, with the package that ships it.
BASE_OS = {
    "systemctl": "systemd", "timedatectl": "systemd", "udevadm": "systemd-udev", "rpm": "rpm", "python3": "python3",
    "ssh": "openssh-clients", "sshd": "openssh-server", "lsblk": "util-linux", "wipefs": "util-linux", "ip": "iproute",
    "getenforce": "libselinux-utils", "hostname": "hostname", "false": "coreutils", "timeout": "coreutils", "unshare": "util-linux", "sh": "bash",
}
BASE_DIRECTORIES = frozenset(("/usr/bin", "/usr/sbin", "/bin"))

# Paths the helpers name inside the pinned Ceph image, never on the host.
IMAGE_PROGRAMS = frozenset(("/usr/bin/cephadm",))


def rows(conditions, stage=None):
    """The rows whose condition holds for the frozen request facts, in table order."""
    if not isinstance(conditions, (set, frozenset)) or not conditions <= CONDITIONS - {ALWAYS}:
        raise ValueError("prerequisite conditions")
    return [row for row in ROWS if (row.condition == ALWAYS or row.condition in conditions) and (stage is None or row.stage == stage)]


def preflight_packages(conditions):
    """The sorted package list a host's frozen preflight request carries."""
    return sorted(row.package for row in rows(conditions, PREFLIGHT))


def vendor_packages():
    return frozenset(row.package for row in ROWS if row.provider == VENDOR)


def program_owner(path):
    """The row or base-OS package that provides an absolute program path, or None."""
    for row in ROWS:
        if path in row.programs:
            return row.package
    directory, name = path.rsplit("/", 1)
    return BASE_OS.get(name) if directory in BASE_DIRECTORIES else None
