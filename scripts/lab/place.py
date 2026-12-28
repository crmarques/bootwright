"""What the lab is: its folder, its names and addresses, and the hardware of each machine.

Names and addresses are those of examples/ceph-three-hosts and examples/single-node-openshift, so that both can run here
nearly as they are.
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
GATEWAY, DNS, TIME, SATELLITE, GIT, REGISTRY, CONTROLLER = (
    "192.0.2.%d" % number for number in (1, 2, 5, 6, 7, 8, 10))
# OpenShift refuses 192.0.2.0/24 for its machines, but only in the middle of the install. The lab is the router between both.
GATEWAY_OF_NODE, NODE = "203.0.113.1", "203.0.113.21"
CEPH = ["ceph-01", "ceph-02", "ceph-03"]
HOSTS = [*CEPH, "node-01"]  # all that have a hardware controller
NAMES = {
    "satellite": SATELLITE,
    "git": GIT,
    "registry": REGISTRY,
    "controller": CONTROLLER,
    "s3": "192.0.2.20",
    **{name: "192.0.2.%d" % (10 + number) for number, name in enumerate(CEPH, 1)},
    **{"bmc-" + name: "192.0.2.%d" % (100 + number) for number, name in enumerate(CEPH, 1)},
    "node-01": NODE,
    "bmc-node-01": "192.0.2.121",
    "api.west": NODE,
    "api-int.west": NODE,
}
APPS = "apps.west"  # every name below it is the node too
# The only servers outside that the controller and the hosts can find, with all names below these.
OUTSIDE = ["access.redhat.com", "quay.io", "download.ceph.com", "registry.redhat.io", "registry.connect.redhat.com",
           "mirror.openshift.com", "api.openshift.com", "get.helm.sh", "dl.k8s.io"]
ORGANIZATION, ACTIVATION_KEY = "Example_Org", "lab-rhel-9"
BMC_LOGIN = "operator", "example-password-1"  # as in the tests of redfish
GIT_READER, GIT_WRITER = ("argocd", "example-password-2"), ("bootwright", "example-password-3")
PROJECTS = ["platform/engine", "platform/cluster-west"]
# The login of Red Hat for the images of OpenShift. It stays outside of the lab, and only its owner can read it.
PULL_SECRET = pathlib.Path(os.environ.get("BOOTWRIGHT_LAB_PULL_SECRET",
                                          pathlib.Path.home() / ".config/bootwright-lab/pull-secret.json")).absolute()
# What the Satellite does wrong when `lab.py fault` asks for it.
FAULTS = {
    "no-repositories": "the activation key opens no packages",
    "no-metadata": "the list of the packages cannot be read",
    "no-package": "one package is missing",
    "known-uuid": "another name is registered with the UUID of the machine",
}


def disk(size, serial, wwn, kind="scsi"):
    return {"size": size, "serial": serial, "wwn": wwn, "kind": kind}


def physical(number, memory, cpus, macs, disks):
    """One of the hosts that Bootwright installs. `reported` can hold what its hardware controller says instead."""
    return {
        "memory": memory, "cpus": cpus, "tpm": True, "product": "Lab Server", "serial": "LAB-000%d" % number,
        "uuid": "4c4c4544-0042-3510-8054-c2c04f52310%d" % number,
        # `cable` says whether the port reaches the network of the lab.
        "nics": [{"mac": mac, "cable": number == 0} for number, mac in enumerate(macs)],
        "disks": disks, "reported": {}}


def for_ceph(number):
    return physical(number, 3072, 4, ["00:00:5e:00:53:%d%d" % (number, port) for port in (1, 2)],
                    [disk(480103981056, "LAB-CEPH-0%d-ROOT" % number, "0x5000c5000000%02d00" % number),
                     disk(3840755982336, "EXAMPLE-CEPH-0%d-D1" % number, "0x5000c5000000%02d01" % number),
                     disk(3840755982336, "EXAMPLE-CEPH-0%d-D2" % number, "0x5000c5000000%02d02" % number)])


def for_openshift(number):
    """OpenShift 4.22 alone asks for 14.3 GB. With the 16 GB of the vendor, the add-ons of the example do not fit."""
    return physical(number, 18432, 8, ["00:00:5e:00:53:01", "00:00:5e:00:53:02"],
                    [disk(960197124096, "EXAMPLE-NODE-01-ROOT", "0x5000c5000000%02d00" % number)])


MACHINES = {
    "controller": {
        "memory": 3072, "cpus": 4, "tpm": False, "product": "Lab Controller", "serial": "LAB-0010",
        "uuid": "4c4c4544-0042-3510-8054-c2c04f523110",
        "nics": [{"mac": "00:00:5e:00:53:c1", "cable": True}],
        "disks": [disk(80 << 30, "LAB-CONTROLLER", "0x5000c50000001000")]},
    **{name: for_ceph(number) for number, name in enumerate(CEPH, 1)},
    "node-01": for_openshift(4),
}
