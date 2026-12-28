"""Objects of an input as a call gets them: a cluster of physical machines, and one of virtual machines."""

import base64
import json
import os
import pathlib
import sys

sys.path[:0] = [str(pathlib.Path(__file__).resolve().parents[1]),
                str(pathlib.Path(__file__).resolve().parents[3] / "runtime")]

VERSION = "4.22.22"
MARK = "0123456789abcdef/KubernetesCluster/east"
KEY = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7 core@example.com"
CA = "-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n"


def auth(user, password):
    return {"auth": base64.b64encode(("%s:%s" % (user, password)).encode()).decode()}


def secrets():
    logins = {"auths": {"quay.io": auth("pull", "example"), "mirror.example.com:8443": auth("pull",
        "example\n")}}
    return {"pull": {".dockerconfigjson": json.dumps(logins)},
            "ssh": {"ssh-publickey": KEY + "\n", "ssh-privatekey": "example"},
            "extra-ca": {"ca.crt": CA % "ZXh0cmE="}, "mirror-ca": {"ca.crt": CA % "bWlycm9y"},
            "proxy-ca": {"ca.crt": CA % "cHJveHk="},
            "proxy-login": {"username": "user@example.com", "password": "p@ss:w/rd"}}


def objects():
    found = {
        "Environment/lab": {"domains": {"base": "example.com", "clusters": "clusters.example.com"}},
        "Network/machine": {"vlan": 101, "mtu": 1500, "siteRefs": ["dc1"],
                            "ipv4": {"cidr": "203.0.113.64/26", "gateway": "203.0.113.65"}},
        "Network/other-site": {"siteRefs": ["dc2"], "ipv4": {"cidr": "192.0.2.0/24"}},
        "Network/storage": {"mtu": 9000, "ipv4": {"cidr": "198.51.100.0/24"}},
        "DNSServer/one": {"address": "192.0.2.2"}, "DNSServer/two": {"address": "192.0.2.3"},
        "NTPServer/one": {"address": "192.0.2.5"}, "NTPServer/two": {"address": "ntp.example.com"},
        "Secret/ssh": {"type": "sshKeyPair", "generate": {"keyType": "rsa"}},
        "Registry/vendor": {"url": "https://quay.io"},
        "Registry/mirror": {"url": "https://mirror.example.com:8443", "trustBundleRef": "mirror-ca"},
        "EgressProfile/out": {"proxyRef": "proxy", "noProxy": [".example.com", "198.51.100.0/24"]},
        "Proxy/proxy": {"httpProxy": "http://proxy.example.com:3128",
                        "httpsProxy": "http://proxy.example.com:3128",
                        "credentialsRef": "proxy-login", "trustBundleRef": "proxy-ca"},
        "MachineNetworkConfig/bond": {"dns": [{"serverRef": "one"}, {"serverRef": "two"}], "nmstate": {
            "interfaces": [
                {"name": "eno1", "type": "ethernet", "state": "up", "controller": "bond0",
                 "profile-name": "Größe 😀"},
                {"name": "eno2", "type": "ethernet", "state": "up", "controller": "bond0"},
                {"name": "bond0", "type": "bond", "state": "up", "mtu": 9000,
                 "link-aggregation": {"mode": "active-backup", "options": {"miimon": "100"},
                                      "port": ["eno1", "eno2"]}},
                {"name": "bond0.101", "type": "vlan", "state": "up", "mtu": 1500,
                 "vlan": {"base-iface": "bond0", "id": 101},
                 "ipv4": {"enabled": True, "dhcp": False}, "ipv6": {"enabled": False}},
                {"name": "bond0.200", "type": "vlan", "state": "up",
                 "vlan": {"base-iface": "bond0", "id": 200}},
                {"name": "br-storage", "type": "linux-bridge", "state": "up",
                 "bridge": {"options": {"stp": {"enabled": False}}, "port": [{"name": "bond0.200"}]}}],
            "dns-resolver": {"config": {"search": ["example.com"]}},
            "routes": {"config": [{"destination": "0.0.0.0/0", "next-hop-address": "203.0.113.65",
                                   "next-hop-interface": "bond0.101", "table-id": 254}]}}},
        "MachineNetworkConfig/plain": {"dns": [{"serverRef": "one"}], "nmstate": {
            "interfaces": [{"name": "eth0", "type": "ethernet", "state": "up"}],
            "routes": {"config": [{"destination": "0.0.0.0/0", "next-hop-address": "203.0.113.65",
                                   "next-hop-interface": "eth0"}]}}}}
    for number in (1, 2, 3):
        name = "metal-%d" % number
        found["BareMetalHost/" + name] = {"nics": [{"name": "eno1", "macAddress": "00:00:5e:00:53:%d1"
                                                    % number},
                                                   {"name": "eno2", "macAddress": "00:00:5e:00:53:%d2"
                                                    % number}]}
        found["Machine/" + name] = {
            "siteRef": "dc1", "os": {"clusterInstalled": {}},
            "hardware": {"hostRef": name, "rootDisk": {"serialNumber": "S%d" % number,
                                                       "wwn": "0x500000000000000%d" % number, "sizeBytes": 1,
                                                       "onInstall": "overwrite"}},
            "network": {"configRef": "bond", "addresses": [
                {"name": "storage", "address": "198.51.100.1%d" % number, "interface": "br-storage"},
                {"name": "main", "address": "203.0.113.7%d" % number, "interface": "bond0.101"}]}}
        found["Machine/guest-%d" % number] = {
            "siteRef": "dc1", "os": {"clusterInstalled": {}},
            "hardware": {"providerRef": "kubevirt", "profileRef": "master", "nics": [{"name": "eth0"}]},
            "network": {"configRef": "plain",
                        "addresses": [{"name": "main", "address": "203.0.113.8%d" % number,
                                       "interface": "eth0"}]}}
    # An NVMe disk, and a volume of a RAID controller.
    found["Machine/metal-2"]["hardware"]["rootDisk"]["wwn"] = "eui.00000000000000010000000000000002"
    found["Machine/metal-3"]["hardware"]["rootDisk"]["wwn"] = "0x60000000000000000000000000000003"
    return {name: {"spec": spec} for name, spec in found.items()}


def physical():
    """The members are declared in another order than that of their names."""
    return {
        "managed": True, "extension": "openshift", "version": VERSION,
        "nodes": [{"name": "master-%d" % number, "role": "controlPlane", "machineRef": "metal-%d" % number}
                  for number in (3, 1, 2)],
        "endpoints": {"api": {"address": "203.0.113.100"}, "ingress": {"address": "203.0.113.101"}},
        "networks": {"machineRefs": ["machine"], "pods": [{"cidr": "198.18.0.0/17"}],
                     "services": ["198.19.0.0/20"]},
        "security": {"fips": {"enabled": False}, "diskEncryption": {"unlock": {"tpm2": {}}}},
        "ssh": {"keyPairRef": "ssh"}, "trustBundleRefs": ["extra-ca"], "egressProfileRef": "out",
        "registries": [{"registryRef": "vendor", "repositoryPrefix": "openshift-release-dev",
                        "mirrors": [{"registryRef": "mirror", "repositoryPrefix": "copies"}]},
                        {"registryRef": "vendor"}],
        "ntp": [{"serverRef": "one"}, {"serverRef": "two"}],
        "config": {"channel": "eus-4.22", "pullSecretRef": "pull", "kubelet": {"autoSizingReserved": True},
                   "ovnKubernetesConfig": {"mtu": 1400, "gatewayConfig": {"routingViaHost": True,
                       "ipForwarding": "Global"}}}}


def virtual(count=1, workers=0):
    return {"managed": True, "extension": "openshift", "version": VERSION,
            "nodes": [{"name": "node-%d" % number, "role": "controlPlane" if number <= count else "worker",
                       "machineRef": "guest-%d" % number}
                      for number in range(1, count + workers + 1)],
            "ssh": {"keyPairRef": "ssh"}, "config": {"pullSecretRef": "pull"}}


def given(machine):
    """A member as `media` gets it, with the addresses in the order of its NICs."""
    if machine.startswith("metal"):
        nics = objects()["BareMetalHost/" + machine]["spec"]["nics"]
        return {"machine": machine, "macAddresses": [one["macAddress"] for one in nics]}
    return {"machine": machine, "macAddresses": ["02:00:5e:00:53:0%s" % machine[-1]]}


def fake_tool(folder, name, text):
    file = os.path.join(folder, name)
    with open(file, "w", encoding="utf-8") as stream:
        stream.write("#!%s -I\n%s" % (sys.executable, text))
    os.chmod(file, 0o755)
    return file
