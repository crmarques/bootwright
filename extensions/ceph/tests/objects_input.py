"""An input for the tests of `StorageObject`: a cluster with six members, or a stretch cluster, and one object of each kind."""

import copy
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parent.parent.parent / "runtime")]

from bootwright.testing import FakeCall  # noqa: E402

DOMAIN, FSID = "ceph.clusters.example.test", "5b1d2c3e-0000-4000-8000-0123456789ab"
ENDPOINT = "s3." + DOMAIN
MEMBERS = ["ceph-%02d" % number for number in range(1, 7)]
STS_KEY, BIND_PASSWORD = "Abcdef0123456789", "bind-Password-1"
PRIVATE_KEY = "-----BEGIN PRIVATE KEY-----\nbm90IGEga2V5\n-----END PRIVATE KEY-----\n"
SECRETS = {"s3-tls": {"tls.crt": "certificate\n", "tls.key": PRIVATE_KEY, "ca.crt": "authority\n"},
           "sts-key": {"token": STS_KEY}, "bind-password": {"token": BIND_PASSWORD}, "directory-ca": {"ca.crt": "directory\n"}}


def platform(stretch=False):
    """Every object by `Kind/name`, with its effective `spec`."""
    services = [{"service_type": "mon", "placement": {"label": "mon"}}, {"service_type": "mgr", "placement": {"label": "mgr"}}]
    services += [{"service_type": "osd", "service_id": "data-" + name, "placement": {"hosts": [name + ".machines.example.test"]},
                  "spec": {"data_devices": {"paths": ["/dev/disk/by-id/wwn-0x50000000000000" + name[-2:]]}}} for name in MEMBERS]
    services += [
        {"service_type": "mds", "service_id": "files", "placement": {"label": "osd", "count": 3}},
        {"service_type": "rgw", "service_id": "default", "placement": {"label": "osd", "count_per_host": 1}, "spec": {"rgw_frontend_port": 8080}},
        {"service_type": "ingress", "service_id": "rgw.default", "placement": {"label": "osd"}, "spec": {
            "backend_service": "rgw.default", "virtual_ip": "127.0.0.1/24", "frontend_port": 443, "monitor_port": 1967,
            "first_virtual_router_id": 52, "ssl": True}}]
    cluster = {
        "nodes": [{"machineRef": name, "labels": ["osd"] + (["_admin", "mon", "mgr"] if name in MEMBERS[:3] else [])} for name in MEMBERS],
        "registry": {"registryRef": "vendor", "repositoryPrefix": "example"},
        "config": {"release": {"daemonImage": "ceph/ceph:v20.2.1"}, "bootstrapMachineRef": MEMBERS[0], "services": services}}
    if stretch:
        cluster["stretch"] = {"siteRefs": ["dc1", "dc2"], "arbiterMachineRef": "ceph-07"}
    gateway = {
        "clusterRef": "ceph", "endpoint": {"fqdn": ENDPOINT},
        "authentication": {"ldap": {
            "serverRef": "directory", "bindDN": "cn=s3,dc=example,dc=test", "bindPasswordRef": "bind-password",
            "users": {"baseDN": "ou=people,dc=example,dc=test", "nameAttribute": "uid", "filter": "(objectClass=person)"}}},
        "config": {"serviceRef": "rgw.default", "realm": "objects", "zoneGroup": "eu", "zone": "main", "certificateRef": "s3-tls",
                   "pools": {"dataPoolRef": "s3-data"}, "sts": {"keyRef": "sts-key"}}}
    specs = {
        "StorageCluster/ceph": cluster,
        "Registry/vendor": {"url": "https://registry.example.test"},
        "LDAPServer/directory": {"urls": ["ldaps://a.example.test", "ldaps://b.example.test:3269"], "trustBundleRef": "directory-ca"},
        "StoragePool/vms": {"clusterRef": "ceph", "role": "block"},
        "StoragePool/files-meta": {"clusterRef": "ceph", "role": "fileMetadata"},
        "StoragePool/files-data": {"clusterRef": "ceph", "role": "file"},
        "StoragePool/s3-data": {"clusterRef": "ceph", "role": "object", "config": {"autoscale": {"bulk": True}}},
        "FileSystem/files": {"clusterRef": "ceph", "metadataPoolRef": "files-meta", "defaultDataPoolRef": "files-data", "config": {
            "mds": {"activeCount": 1, "standbyCountWanted": 1, "standbyReplay": True}, "subvolumeGroups": [{"name": "csi"}]}},
        "ObjectGateway/s3": gateway,
        "ObjectUser/backup": {"clusterRef": "ceph", "objectGatewayRef": "s3", "accessKeyRef": "backup-key"},
        "Bucket/backups": {"clusterRef": "ceph", "objectGatewayRef": "s3", "ownerRef": "backup"}}
    return {name: {"kind": name.split("/")[0], "metadata": {"name": name.split("/")[1]}, "spec": spec, "facts": {
        "name": name.split("/")[1], "endpoint": ENDPOINT, "clusterID": FSID}} for name, spec in specs.items()}


def call_for(unit, operation, objects, hosts, record=None, secrets=None):
    """A call for one object, with the others beside it."""
    call = FakeCall(operation, unit, objects=copy.deepcopy(objects), hosts=hosts, record=record or {}, secrets=secrets or SECRETS)
    call.object = call.objects[unit]
    return call
