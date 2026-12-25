"""What the lab is: its folder, its names and addresses, and the hardware of each machine.

Names and addresses are those of examples/ceph-three-hosts, so that the example can run here nearly as it is.
"""

import os
import pathlib

# The disks, keys and logs of the lab.
HOME = pathlib.Path(os.environ.get("BOOTWRIGHT_LAB", "/var/tmp/bootwright-lab")).absolute()
# The images of RHEL. They are only read.
IMAGES = pathlib.Path(os.environ.get("BOOTWRIGHT_LAB_IMAGES", pathlib.Path.home() / "Downloads")).absolute()
DVD, BOOT = IMAGES / "rhel-9.8-x86_64-dvd.iso", IMAGES / "rhel-9.8-x86_64-boot.iso"
LABEL = "RHEL-9-8-0-BaseOS-x86_64"

DOMAIN = "example.test"
GATEWAY, DNS, TIME, SATELLITE, CONTROLLER = ("192.0.2.%d" % number for number in (1, 2, 5, 6, 10))
HOSTS = ["ceph-01", "ceph-02", "ceph-03"]
NAMES = {
    "satellite": SATELLITE,
    "controller": CONTROLLER,
    "s3": "192.0.2.20",
    **{name: "192.0.2.%d" % (10 + number) for number, name in enumerate(HOSTS, 1)},
    **{"bmc-" + name: "192.0.2.%d" % (100 + number) for number, name in enumerate(HOSTS, 1)},
}
# The only servers outside that the controller and the hosts can find, with all names below these.
OUTSIDE = ["access.redhat.com", "quay.io", "download.ceph.com"]
ORGANIZATION, ACTIVATION_KEY = "Example_Org", "lab-rhel-9"
BMC_LOGIN = "operator", "example-password-1"  # as in the tests of redfish
# What the Satellite does wrong when `lab.py fault` asks for it.
FAULTS = {
    "no-repositories": "the activation key opens no packages",
    "no-metadata": "the list of the packages cannot be read",
    "no-package": "one package is missing",
    "known-uuid": "another name is registered with the UUID of the machine",
}


def disk(size, serial, wwn, kind="scsi"):
    return {"size": size, "serial": serial, "wwn": wwn, "kind": kind}


def physical(number):
    """One of the hosts that Bootwright installs. `reported` can hold what its hardware controller says instead."""
    return {
        "memory": 3072, "cpus": 4, "tpm": True, "product": "Lab Server", "serial": "LAB-000%d" % number,
        "uuid": "4c4c4544-0042-3510-8054-c2c04f52310%d" % number,
        # `cable` says whether the port reaches the network of the lab.
        "nics": [{"mac": "00:00:5e:00:53:%d1" % number, "cable": True},
                 {"mac": "00:00:5e:00:53:%d2" % number, "cable": False}],
        "disks": [disk(480103981056, "LAB-CEPH-0%d-ROOT" % number, "0x5000c5000000%02d00" % number),
                  disk(3840755982336, "EXAMPLE-CEPH-0%d-D1" % number, "0x5000c5000000%02d01" % number),
                  disk(3840755982336, "EXAMPLE-CEPH-0%d-D2" % number, "0x5000c5000000%02d02" % number)],
        "reported": {}}


MACHINES = {
    "controller": {
        "memory": 2048, "cpus": 4, "tpm": False, "product": "Lab Controller", "serial": "LAB-0010",
        "uuid": "4c4c4544-0042-3510-8054-c2c04f523110",
        "nics": [{"mac": "00:00:5e:00:53:c1", "cable": True}],
        "disks": [disk(80 << 30, "LAB-CONTROLLER", "0x5000c50000001000")]},
    **{name: physical(number) for number, name in enumerate(HOSTS, 1)},
}
