"""An input for the tests of `StorageCluster`: three members at one site, or a stretch cluster of five."""

import copy
import functools
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parent.parent.parent / "runtime")]

DOMAIN, GIB = ".machines.example.com", 1 << 30
FSID, OTHER = "5b1d2c3e-0000-4000-8000-0123456789ab", "0a0a0a0a-0000-4000-8000-0b0b0b0b0b0b"
MARK = "0123456789abcdef/StorageCluster/ceph"
VIRTUAL = "192.0.2.100"
FILES = b"\0" * 1080 + b"\x53\xef" + b"\0" * 4096  # a file system
# The number of a device that is mounted in every namespace of this machine.
MOUNTED = next(line.split()[2] for line in open("/proc/self/mountinfo") if line.split()[4] == "/") + "\n"
PASSWORDS = {"admin": "admin-Password-1", "robot": "registry-Password-2", "monitoring": "monitoring-Password-3",
             "grafana": "grafana-Password-4", "client": "client-Secret-5", "cookie": "cookie-Secret-06"}


@functools.lru_cache(maxsize=None)
def made():
    """An authority with a certificate for the gateway, and SSH keys, for all tests of a file."""
    folder = pathlib.Path(tempfile.mkdtemp(prefix="ceph-test-"))
    unittest.addModuleCleanup(shutil.rmtree, folder)

    def openssl(*arguments):
        subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes",
                        "-days", "2", *arguments], check=True, capture_output=True, cwd=folder)
    openssl("-subj", "/CN=Example authority", "-keyout", "ca.key", "-out", "ca.crt")
    openssl("-subj", "/CN=console.example.com", "-addext", "subjectAltName=DNS:console.example.com",
            "-keyout", "tls.key", "-out", "tls.crt", "-CA", "ca.crt", "-CAkey", "ca.key")
    for name, kind in ("cluster", "ecdsa"), ("host", "ecdsa"), ("old", "ed25519"):
        subprocess.run(["ssh-keygen", "-q", "-t", kind, "-N", "", "-C", "somebody@example.com", "-f", folder / name],
            check=True)
    return folder


def text(name):
    return (made() / name).read_text()


def secrets():
    login = {"username": "admin", "password": PASSWORDS["admin"]}
    return {"login": {"ssh-privatekey": text("cluster"), "ssh-publickey": text("cluster.pub")}, "admin": login,
            "robot": {"username": "robot", "password": PASSWORDS["robot"]}, "authority": {"ca.crt": text("ca.crt")},
            "monitoring": {"username": "metrics", "password": PASSWORDS["monitoring"]},
            "grafana": {"token": PASSWORDS["grafana"]},
            "console": {"tls.crt": text("tls.crt") + text("ca.crt"), "tls.key": text("tls.key")},
            "client": {"token": PASSWORDS["client"]}, "cookie": {"token": PASSWORDS["cookie"]}}


def fqdn(number):
    return "ceph-%02d%s" % (number, DOMAIN)


FIRST, SECOND, THIRD = map(fqdn, (1, 2, 3))


def disk(number, letter="b"):
    """A data disk of a member. That with the letter `c` is NVMe."""
    wwn = "eui.00000000000%d%s0%02d" if letter == "c" else "0x50000000000%d%s0%02d"
    return {"serialNumber": "DATA-%d%s" % (number, letter), "sizeBytes": 4 * GIB, "onInstall": "requireBlank",
            "wwn": wwn % (number, letter, number)}


def link(disk):
    """The path of a disk that udev makes from its WWN."""
    return "/dev/disk/by-id/%s-%s" % ("nvme" if disk["wwn"].startswith("eui.") else "wwn", disk["wwn"])


def services(stretch):
    osds = {1: "b", 2: "b", 3: "b", 4: "b"} if stretch else {1: "bc", 2: "b", 3: "b"}
    web = {"label": "web"}
    paths = {number: [link(disk(number, letter)) for letter in letters] for number, letters in osds.items()}
    return [
        {"service_type": "mon", "placement": {"label": "mon"}},
        {"service_type": "mgr", "placement": {"label": "mgr"}},
        *[{"service_type": "osd", "service_id": "data-%d" % number, "placement": {"hosts": [fqdn(number)]},
           "spec": {"data_devices": {"paths": paths[number]}, "encrypted": True}}
          for number in osds],
        {"service_type": "node-exporter", "placement": web},
        {"service_type": "prometheus", "placement": {"label": "web", "count": 1}, "spec": {"retention_time": "30d"}},
        {"service_type": "alertmanager", "placement": {"label": "web", "count": 1}},
        {"service_type": "grafana", "placement": {"label": "web", "count": 1}, "spec": {"anonymous_access": False}},
        {"service_type": "mgmt-gateway", "placement": web, "spec": {"port": 443, "virtual_ip": VIRTUAL}},
        {"service_type": "ingress", "service_id": "mgmt-gateway", "placement": web, "spec": {
            "backend_service": "mgmt-gateway", "virtual_ip": VIRTUAL + "/24", "first_virtual_router_id": 51,
            "keepalive_only": True}},
        {"service_type": "mds", "service_id": "files", "placement": {"label": "web", "count": 2}},
        {"service_type": "rgw", "service_id": "s3", "placement": {"label": "web", "count_per_host": 2},
            "spec": {"rgw_frontend_port": 8080}},
        {"service_type": "ingress", "service_id": "rgw.s3", "placement": web, "spec": {
            "backend_service": "rgw.s3", "virtual_ip": "192.0.2.101/24", "first_virtual_router_id": 52,
            "frontend_port": 8444, "monitor_port": 1967, "ssl": True}}]


def platform(stretch=False):
    """Every object by `Kind/name`, with its effective `spec` and its facts."""
    labels = [["_admin", "mon", "mgr", "web"], ["mon", "mgr", "web"], ["mon", "mgr", "web"]]
    if stretch:
        labels[1:] = [["mon", "_admin"], ["mon", "mgr", "web"], ["mon"], ["mon"]]
    cluster = {
        "extension": "ceph",
        "nodes": [{"machineRef": "ceph-%02d" % at, "labels": one} for at, one in enumerate(labels, 1)],
        "networks": {"publicRefs": ["public"], "privateRefs": ["private"]},
        "registry": {"registryRef": "vendor", "repositoryPrefix": "mirror/ceph"},
        "ssh": {"keyPairRef": "login"}, "adminRef": "admin",
        "config": {
            "release": {"daemonImage": "ceph:v20.2.1", "hostPackageVersion": "20.2.1-0.el9"},
            "bootstrapMachineRef": "ceph-01",
            "auxiliaryImages": {name: name.replace("_", "-") + ":v1" for name in (
                "alertmanager", "grafana", "haproxy", "keepalived", "nginx", "node_exporter", "prometheus")},
            "services": services(stretch), "monitoringRef": "monitoring", "grafanaRef": "grafana",
            "dashboard": {"certificateRef": "console"}}}
    if stretch:
        cluster["stretch"] = {"siteRefs": ["dc1", "dc2"], "arbiterMachineRef": "ceph-05"}
        cluster["networks"]["publicRefs"] = ["public", "witness"]
    specs = {
        "StorageCluster/ceph": cluster,
        "MachineOS/rhel-9": {"extension": "rhel", "version": "9.8", "egressProfileRef": "outside", "security": {
            "firewall": {"enabled": True}, "fips": {"enabled": False}}},
        "Network/public": {"ipv4": {"cidr": "192.0.2.0/24"}},
        "Network/private": {"ipv4": {"cidr": "203.0.113.0/24"}},
        "Network/witness": {"ipv4": {"cidr": "198.51.100.0/24"}},
        "Registry/vendor": {"url": "https://registry.example.com:5000", "credentialsRef": "robot",
                            "trustBundleRef": "authority"},
        "EgressProfile/outside": {"proxyRef": "way", "noProxy": [".internal.example.com"]},
        "Proxy/way": {"httpsProxy": "http://proxy.example.com:3128"},
        "OIDCProvider/people": {"issuerURL": "https://login.example.com/realms/people",
                                "trustBundleRef": "authority"},
        "Secret/login": {"type": "sshKeyPair", "generate": {"keyType": "ecdsaP256"}},
        "Secret/robot": {"type": "usernamePassword"}}
    for number in range(1, len(labels) + 1):
        name, far = "ceph-%02d" % number, stretch and number == 5
        addresses = ["198.51.100.15"] if far else ["192.0.2.%d" % (10 + number), "203.0.113.%d" % (10 + number)]
        specs["BareMetalHost/" + name] = {"nics": [{"name": "eno1", "macAddress": "02:00:00:00:%02d:01" % number},
                                                   {"name": "eno2", "macAddress": "02:00:00:00:%02d:02" % number}]}
        specs["Machine/" + name] = {
            "siteRef": "dc3" if far else "dc%d" % ((number + 1) // 2) if stretch else "dc1",
            "os": {"install": {"osRef": "rhel-9", "keyPairRef": "login"}},
            "hardware": {"hostRef": name, "dataDisks": [
                disk(number, letter) for letter in ("" if far else "bc" if number == 1 else "b")]},
            "network": {"addresses": [{"name": "n%d" % at, "address": one, "interface": "eno1"}
                                      for at, one in enumerate(addresses)]}}
    found = {name: {"kind": name.split("/")[0], "metadata": {"name": name.split("/")[1]}, "spec": spec, "facts": {
        "name": name.split("/")[1]}} for name, spec in specs.items()}
    for name, one in found.items():
        if name.startswith("Machine/"):
            address = one["spec"]["network"]["addresses"][0]["address"]
            one["facts"].update(fqdn=one["metadata"]["name"] + DOMAIN, address=address)
    return found


def small(objects):
    """The same members with as few services as a cluster can have, and the gateway for its entry in the firewall."""
    config = objects["StorageCluster/ceph"]["spec"]["config"]
    kept = "mon", "mgr", "osd", "mgmt-gateway"
    config["services"] = [one for one in config["services"] if one["service_type"] in kept]
    config["auxiliaryImages"] = {"nginx": "nginx:v1"}
    return objects


def signed_on(objects):
    """The same input with a sign-on through a provider."""
    config = objects["StorageCluster/ceph"]["spec"]["config"]
    config["auxiliaryImages"]["oauth2_proxy"] = "oauth2-proxy:v1"
    config["dashboard"]["oidc"] = {
        "providerRef": "people", "clientId": "ceph-console", "clientSecretRef": "client", "cookieSecretRef": "cookie",
        "serviceSpec": {"provider_display_name": "Example", "allowlist_domains": ["console.example.com"],
                        "redirect_url": "https://console.example.com/oauth2/callback"}}
    return objects


def with_fips(objects):
    objects["StorageCluster/ceph"]["spec"]["security"] = {"fips": {"enabled": True}}
    objects["MachineOS/rhel-9"]["spec"]["security"]["fips"]["enabled"] = True
    return objects


def give_away(objects, name):
    """Others installed this Machine, and Bootwright knows only how to reach it."""
    spec = objects["Machine/" + name]["spec"]
    spec["os"], spec["network"] = {"provided": {}}, {"contacts": spec["network"]["addresses"]}
    del spec["hardware"]
    return objects


def declared(objects):
    """The fields of `reads` as the input has them. One that it leaves out is not there."""
    spec, found = objects["StorageCluster/ceph"]["spec"], {}
    for path in ("nodes", "stretch.arbiterMachineRef", "security.fips.enabled", "ssh.user",
                 "config.release.daemonImage", "config.release.hostPackageVersion", "config.auxiliaryImages",
                 "config.services"):
        value = functools.reduce(lambda one, name: (one or {}).get(name), path.split("."), spec)
        if value is not None:
            found["StorageCluster.spec." + path] = value
    return found


def images(objects):
    """The full name of every image of the cluster, the one of Ceph first."""
    config = objects["StorageCluster/ceph"]["spec"]["config"]
    return ["registry.example.com:5000/mirror/ceph/" + one
            for one in [config["release"]["daemonImage"], *config["auxiliaryImages"].values()]]


def addresses(machine):
    network = machine.get("network", {})
    return [one["address"] for one in network.get("addresses", network.get("contacts", []))]


def name(service):
    return ".".join(service[key] for key in ("service_type", "service_id") if key in service)


def call_for(operation, objects, hosts=None, **fields):
    from bootwright.testing import FakeCall
    fields.setdefault("secrets", secrets() if operation != "validate" else {})
    call = FakeCall(operation, "StorageCluster/ceph", objects=copy.deepcopy(objects), hosts=hosts or {}, **fields)
    call.object = call.objects["StorageCluster/ceph"]
    return call
