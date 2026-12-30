"""OpenShift Virtualization. Its virtual machines are computers of the world too, so they can become the nodes of another cluster."""

import json

from cluster import kubevirt, rule
from machines import Computer
from products import PACKAGES, serve

VM, CDI, SPACE = kubevirt.VM, kubevirt.CDI, kubevirt.SPACE
PACKAGES["kubevirt-hyperconverged"] = "hco.kubevirt.io/v1beta1 HyperConverged"
# These come only when the operator made its product.
KINDS = """
kubevirt.io/v1 KubeVirt VirtualMachine VirtualMachineInstance
cdi.kubevirt.io/v1beta1 CDI! CDIConfig! DataVolume StorageProfile!
"""


class Guest(Computer):
    """It is on as long as it has an instance, and what is on its disk is as old as the volume."""

    disks = [{"deviceName": "/dev/vda"}]

    def __init__(self, host, name):
        self.host, self.instance, self.node, self.held, self.volume = host, None, None, None, None
        super().__init__(host.world, name)

    @property
    def nics(self):
        machine = self.host.find(VM, "VirtualMachine", self.name, SPACE)
        return [one["macAddress"] for one in machine["spec"]["template"]["spec"]["domain"]["devices"]["interfaces"]]

    def disk(self):
        """The volume behind the disk. One that is new is empty."""
        found = self.host.find(CDI, "DataVolume", self.name + "-root", SPACE)
        return found and found["metadata"]["uid"]

    @property
    def system(self):
        return self.held if self.volume and self.volume == self.disk() else None

    @system.setter
    def system(self, system):
        self.held, self.volume = system, system and self.disk()

    def choice(self):
        """The disk comes first. So the medium starts only while the disk is empty."""
        running = self.host.find(VM, "VirtualMachineInstance", self.name, SPACE)
        for volume in running["spec"]["volumes"] if running and not self.system else []:
            content = json.loads(self.host.uploaded.get(volume["dataVolume"]["name"], "null"))
            if content:
                return lambda machine: self.world.media[content["kind"]](machine, content)
        return None

    def shut_down(self):
        with self.world.lock:
            self.host.ends(self.host.find(VM, "VirtualMachineInstance", self.name, SPACE))

    def burn(self):
        """Somebody stopped it, and its disk holds nothing any more."""
        with self.world.lock:
            self.host.stop(self.name, SPACE, {})
            self.system = None

    def settle(self):
        """The power of a machine follows its instance, and an instance ends with its node."""
        found = self.host.find(VM, "VirtualMachineInstance", self.name, SPACE) if self.host.on and VM in self.host.kinds else None
        if found and self.node and self.node not in self.host.on:
            self.node = None
            return self.host.ends(found)
        nodes = self.host.writers()  # its disk is in the storage too
        now = found["metadata"]["uid"] if found and nodes else None
        if now != self.instance:
            self.power_off()
            self.instance = now
            if now:
                self.node = nodes[len([one for one in self.host.guests.values() if one.on]) % len(nodes)]
                self.power_on()


@rule("VirtualMachineInstance.kubevirt.io")
def instance(here, one):
    here.guests.setdefault(one["metadata"]["name"], Guest(here, one["metadata"]["name"]))


@rule("HyperConverged.hco.kubevirt.io", "kubevirt-hyperconverged")
def product(here, one):
    if here.age(one) < 3:
        return here.tell(one, "Available=False: initializing", "Progressing", "Degraded=False")
    serve(here, KINDS)
    for name, value in {"featureGates": {"deployKubeSecondaryDNS": False}, "infra": {}, "workloads": {},
                        "liveMigrationConfig": {"parallelMigrationsPerCluster": 5}}.items():
        one["spec"].setdefault(name, value)
    here.have("kubevirt.io/v1", "KubeVirt", "kubevirt-kubevirt-hyperconverged", "openshift-cnv", owner=one, spec={})
    host = "cdi-uploadproxy-openshift-cnv.apps." + here.domain
    here.have(CDI, "CDIConfig", "config", spec={}, status={"uploadProxyURL": host})
    here.site(host, here.take)
    for storage in here.every("storage.k8s.io/v1", "StorageClass"):
        block = "rbd" in storage["provisioner"]
        here.have(CDI, "StorageProfile", storage["metadata"]["name"], spec={}, status={"claimPropertySets": [
            {"accessModes": ["ReadWriteMany" if block or "cephfs" in storage["provisioner"] else "ReadWriteOnce"],
             "volumeMode": "Block" if block else "Filesystem"}]})
    for node in here.every("v1", "Node"):
        node["metadata"]["labels"]["kubevirt.io/schedulable"] = "true"
        offered = node["status"]["allocatable"]
        offered["devices.kubevirt.io/kvm"] = "1k"
        for interface in here.host(node["metadata"]["name"])["networkConfig"]["interfaces"]:
            if interface["type"] == "linux-bridge":
                offered["bridge.network.kubevirt.io/" + interface["name"]] = "1k"
    here.tell(one, "Available", "Progressing=False", "Degraded=False", "ReconcileComplete")
