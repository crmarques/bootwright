"""The storage: the two fakes of `extensions/ceph` as one cluster, and what answers at its addresses.

`cluster_fake` knows hosts, daemons and settings. `objects_fake` knows pools, file systems, gateways, users and buckets.
Each command goes to the one that knows it, and both see the same pools, rules and services.
"""

import hashlib
import ipaddress
import json
import os
import pathlib
import re
import time
import types
import urllib.parse

import box
import products
from cluster import OPERATOR, addresses, decoded, encoded, rule
from rhel import allowed
from world import End, ceph, fake

objects, exporter = fake("extensions/ceph", "objects_fake"), fake("addons/fdf-external-ceph", "fake_ceph")
OBJECTS = ("rbd ", "radosgw-admin ", "ceph osd pool ", "ceph osd crush rule dump ", "ceph fs ", "ceph config show ", "ceph config-key rm ",
           "ceph orch ps", "ceph orch rm ")
RULE = 9  # the number that `objects_fake` gives to the rule of a stretch cluster
command, no_login, shell = ceph.ceph, ceph.no_login, ceph.PROGRAMS["cephadm"]
SPACE, DETAILS = "openshift-storage", "rook-ceph-external-cluster-details"
STORED = "ramendr.openshift.io/storageid"  # what tells whether two clusters have the same storage behind a class


class Objects(objects.Ceph):
    """What one cluster holds beside its hosts and daemons."""

    def __init__(self, world, fsid):
        folder = box.WORLD / "storage" / ("%s-%d" % (fsid, time.monotonic_ns()))
        folder.mkdir(parents=True)
        super().__init__(folder)
        self.world, self.fsid, self.cluster = world, fsid, world.clusters[fsid]
        self.before = lambda argv: world.effect(" ".join(argv))
        self.auth = {"client.admin": ceph.SECRETS["administrator"]}  # the logins of Ceph itself, with their keys
        self.stored = {}  # by bucket and name, what somebody stored

    def run(self, argv, text):
        objects.given.FSID, objects.given.MEMBERS = self.fsid, [""] + ceph.quorum(self.world, self.fsid)
        self.state["mds"] = [one["service"].partition(".")[2] + "." + one["id"] for _, one in self.daemons_of("mds")]
        self.file.write_text(json.dumps(self.state))
        raise End(*self.execute(["shell", "--fsid", self.fsid, "--", *argv], text))

    def daemons_of(self, kind):
        return ceph.daemons(self.world, self.fsid, kind)

    def ceph(self, argv, words, options, text):
        said, cluster = " ".join(words) + " ", self.cluster
        rules = {one["rule_name"]: one["rule_id"] for one in ceph.crush_dump(self.world, self.fsid, cluster, [])["rules"]}
        if said.startswith("osd crush rule dump "):
            return {"rule_id": rules[words[4]]}
        if said.startswith("orch ps "):
            return [{"daemon_type": one["type"], "daemon_id": one["service"].partition(".")[2] + "." + one["id"], "service_name": one["service"], "status": 1,
                     "hostname": self.world.hosts[host]["fqdn"], "ports": [cluster["specs"][one["service"]]["spec"]["rgw_frontend_port"]]}
                    for host, one in self.daemons_of("rgw")]
        if said.startswith("config show client.rgw."):
            service = next(one["service"] for _, one in self.daemons_of("rgw") if words[2].endswith(one["id"]))
            found = cluster["specs"][service]["spec"].get("config", {})
            return [{"name": name, "value": value, "source": "mon"} for name, value in found.items()]
        if said.startswith("config-key rm "):
            self.before(argv)
            cluster["keys"].pop(words[2], None)
            return "key deleted"
        if said.startswith("orch rm "):
            self.before(argv)
            cluster["specs"].pop(words[2])
            for host, one in ceph.daemons(self.world, self.fsid):
                if one["service"] == words[2]:
                    here = self.world.hosts[host]
                    here["containers"].remove(one)
                    here["units"].pop(one["unit"])
                    self.world.remove("/var/lib/ceph/%s/%s.%s" % (self.fsid, one["type"], one["id"]), host)
            return "Removed service " + words[2]
        found = super().ceph(argv, words, options, text)
        for pool in self.state["pools"].values():
            pool["crush_rule"] = rules["stretch_rule"] if pool["crush_rule"] == RULE else pool["crush_rule"]
        return found

    def answer(self, handler, method, path, body):
        """S3 at a gateway: anybody may look, who signs makes a bucket, and only its owner uses it."""
        bucket, _, name = path.strip("/").partition("/")
        with self.world.lock:
            if name:
                return self.store(handler, method, path, body, bucket)
            if method == "PUT":
                status, text = objects.Gateway.make(types.SimpleNamespace(ceph=self), handler)
            else:
                status, text = 200, "<ListAllMyBucketsResult><Owner><ID>anonymous</ID></Owner></ListAllMyBucketsResult>"
        return status, {}, text.encode()

    def store(self, handler, method, path, body, bucket):
        state, region = self.load(), handler.headers.get("Authorization", "").split("/")[2:3]
        user = objects.signer(method, path, handler.headers, state["users"], region)
        if not user or user != state["buckets"].get(bucket, {}).get("owner"):
            return 403, {}, b"<Error><Code>AccessDenied</Code></Error>"
        if method == "PUT":
            self.stored[path] = body
        elif path not in self.stored:
            return 404, {}, b"<Error><Code>NoSuchKey</Code></Error>"
        elif method == "DELETE":
            del self.stored[path]
            return 204, {}, b""
        return 200, {}, self.stored[path] if method == "GET" else b""

    def owner(self, bucket, key, secret):
        """Whether these keys are those of the owner of a bucket."""
        state = self.load()
        owner = state["users"].get(state["buckets"].get(bucket, {}).get("owner"), {"keys": []})
        return any((one["access_key"], one["secret_key"]) == (key, secret) for one in owner["keys"])


def reach(world, host, trust, bucket, *keys):
    """The storage behind a gateway, for who trusts these authorities and has the keys of the owner of a bucket. Or why not."""
    place = world.names.get(host), 443
    if place not in world.doors:
        return None, "dial tcp: lookup %s: no answer" % host
    if not world.trusts(trust, *place):
        return None, "tls: failed to verify certificate: x509: certificate signed by unknown authority"
    here = world.doors[place][1].__self__
    return (here, "") if here.owner(bucket, *keys) else (None, "AccessDenied: Access Denied")


def of(world, fsid):
    """What the cluster holds. A new cluster has nothing, also one that a second bootstrap gave the same number."""
    if fsid not in world.storage or world.storage[fsid].cluster is not world.clusters[fsid]:
        world.storage[fsid] = Objects(world, fsid)
    return world.storage[fsid]


def play(world, fsid, cluster, words):
    """One command in `cephadm shell`."""
    here, line = of(world, fsid), " ".join(words) + " "
    if line.startswith("ceph auth ls "):
        return {"auth_dump": [{"entity": name, "key": key, "caps": {}} for name, key in here.auth.items()]}
    if line.startswith("ceph mgr services "):
        # Behind the gateway for people, the exporter has a certificate of cephadm.
        secure = any(one["service_type"] == "mgmt-gateway" for one in cluster["specs"].values())
        return {"prometheus": "http%s://%s:9283/" % ("s" * secure, world.hosts[ceph.manager(world, fsid)]["address"])}
    if line.startswith("ceph orch certmgr cert get cephadm_root_ca_cert "):
        return world.state["own"][0]
    if line.startswith(OBJECTS) or "mon_allow_pool_delete" in line:
        here.run([word for word in words if word != "--format" and word != "json"], world.given() if "-" in words else "")
    pools = here.state["pools"]
    cluster["pools"] = {name: {"size": one["size"], "min_size": one["min_size"], "rule": one["crush_rule"]} for name, one in pools.items()}
    try:
        return command(world, fsid, cluster, words)
    finally:
        for name, one in cluster["pools"].items():
            pools[name].update(size=one["size"], min_size=one["min_size"], crush_rule=one["rule"])
        if any(name.startswith("rgw.") for name in cluster["specs"]) and not here.state["master_zone"]:
            here.gateway_of_its_own()


# --- What a person does with a host that was lost ---------------------------------------------------------------------------------

def remove_host(world, fsid, cluster, words, _):
    """With `--offline --force`, its monitor and its OSDs go out of the cluster too."""
    name, short = words[0], words[0].partition(".")[0]
    if ("--offline" in words) != bool(ceph.unreachable(world, cluster, short)):
        raise End(22, err="Error EINVAL: %s is %s" % (name, "online" if "--offline" in words else "offline"))
    for what in cluster["hosts"], cluster["crush"], cluster["locations"]:
        what.pop(name if what is cluster["hosts"] else short, None)
    cluster["osds"] = {number: one for number, one in cluster["osds"].items() if one["host"] != short}
    return "Removed host '%s'\n" % name


def has_image(world, cluster, kind, host, known=ceph.has_image):
    """cephadm pulls what a new host does not have, with the login that lies there."""
    if not known(world, cluster, kind, host) and world.read("/etc/ceph/podman-auth.json", host):
        world.hosts[host]["images"].update(world.state["registry"])
    return known(world, cluster, kind, host)


def block(world, fsid, cluster, words, _):
    """`ceph osd blocklist range add ADDRESS/32 SECONDS`, or `rm` without the last word: who has this address writes nothing any more."""
    address, _, bits = words[1].partition("/")
    if bits != "32" or words[0] == "rm" and address not in world.blocked:
        raise End(22, err="Error EINVAL: %s is no entry of the blocklist" % words[1])
    (world.blocked.add if words[0] == "add" else world.blocked.remove)(address)
    return "%sblocklisting %s\n" % ("" if words[0] == "add" else "un-", words[1])


def add_host(world, fsid, cluster, words, _):
    return ceph.apply(world, fsid, cluster, [], json.dumps({
        "service_type": "host", "hostname": words[0], "addr": words[1], "labels": words[3].split(",")}))


# --- What OpenShift wants of it --------------------------------------------------------------------------------------------------

def look_for_monitor(world, fsid, own, err, known=ceph.look_for_monitor):
    """`ceph` without a limit waits for ever until a monitor answers."""
    try:
        known(world, fsid, own, err)
    except FileNotFoundError:  # its caller was killed
        raise ceph.Cut from None
    except StopIteration:
        if not ceph.quorum(world, fsid):
            raise ceph.Hangs from None


def export(world, *words):
    """`cephadm shell` with a folder of the host. Only the script of the operator of OpenShift wants that. A person does not name the
    cluster, and gets the one of this host."""
    if words[:2] == ("shell", "--"):
        words = ("shell", "--fsid", re.search(r"fsid = (\S+)", world.read("/etc/ceph/ceph.conf"))[1], *words[1:])
    if "--mount" not in words:
        return shell(world, *words)
    fsid, folder = words[words.index("--fsid") + 1], world.path(words[words.index("--mount") + 1].partition(":")[0])
    here, given = of(world, fsid), [word for word in words[words.index("--") + 1:] if word.startswith("--")]
    options = dict(word[2:].partition("=")[::2] for word in given)
    if pathlib.Path(folder, "exporter.py").read_text() != SCRIPT:
        raise End(1, err="SyntaxError: this is not the script of the operator")
    if options["rbd-data-pool-name"] not in here.load()["pools"] or options["cephfs-filesystem-name"] not in here.state["filesystems"]:
        raise End(1, err="Execution Failed: The provided pool, '%s', does not exist" % options["rbd-data-pool-name"])
    gateway, _, port = options["rgw-endpoint"].partition(":")
    if (world.names.get(gateway), int(port)) not in world.doors:
        raise End(1, err="unable to connect to endpoint: %s, failed error: timed out" % options["rgw-endpoint"])
    monitor, manager = ceph.quorum(world, fsid)[0], world.hosts[ceph.manager(world, fsid)]["address"]
    file, said = here.file.with_name("exporter"), []
    file.write_text(json.dumps({"wrong": "", "monitoring": "", "auth": here.auth, "change": {
        "rook-ceph-mon-endpoints": {"data": "%s=%s:3300" % (monitor, world.hosts[monitor.partition(".")[0]]["address"])},
        "monitoring-endpoint": {"MonitoringEndpoint": manager}}}))
    exporter.FSID, exporter.print = fsid, said.append
    world.effect("the script of the operator")
    exporter.vendor(str(file), [word.replace("/mnt/export", folder) for word in given])
    here.auth = json.loads(file.read_text())["auth"]
    return "\n".join(said) + "\n"


SCRIPT = "# The script of the operator, which makes the logins of one cluster.\n"
products.PACKAGES["odf-operator"] = """
ocs.openshift.io/v1 StorageCluster
odf.openshift.io/v1alpha1 StorageSystem
csiaddons.openshift.io/v1alpha1 CSIAddonsNode
ceph.rook.io/v1 CephCluster CephBlockPool CephFilesystem CephObjectStore"""


@products.starts("odf-operator")
def storage_operator(here, _):
    here.have("v1", "ConfigMap", "rook-ceph-external-cluster-script-config", SPACE, data={"script": encoded(script=SCRIPT)["script"]})


@rule("StorageCluster.ocs.openshift.io", "odf-operator")
def storage_cluster(here, one):
    """It is ready when it reaches the storage with the logins that it got, and then the storage classes come."""
    secret, network = here.find("v1", "Secret", DETAILS, SPACE), here.find(OPERATOR, "Network", "cluster")["spec"]["defaultNetwork"]
    way = network["ovnKubernetesConfig"]["gatewayConfig"]
    if here.age(one) < 3 or not secret:
        return here.tell(one, phase="Progressing")
    given = {each["name"]: each["data"] for each in json.loads(decoded(secret, "external_cluster_details"))}
    monitor = given["rook-ceph-mon-endpoints"]["data"].partition("=")[2].partition(":")[0]
    storage = of(here.world, given["rook-ceph-mon"]["fsid"]) if given["rook-ceph-mon"]["fsid"] in here.world.clusters else None
    if not storage or not ceph.quorum(here.world, storage.fsid) or not way["routingViaHost"] or way.get("ipForwarding") != "Global":
        return here.tell(one, phase="Error", message="dial tcp %s:3300: i/o timeout" % monitor)
    logins = {each.get("userID"): each.get("userKey") for name, each in given.items() if name.startswith("rook-csi-") or name == "rook-ceph-operator-creds"}
    wrong = [name for name, key in logins.items() if storage.auth.get("client." + name.removeprefix("client.")) != key]
    if wrong:
        return here.tell(one, phase="Error", message="failed to get external ceph mon: %s is not permitted" % ", ".join(wrong))
    for name, driver in (("ceph-rbd", "rbd"), ("cephfs", "cephfs")):
        here.have("storage.k8s.io/v1", "StorageClass", "%s-%s" % (one["metadata"]["name"], name), owner=one, provisioner=SPACE + ".%s.csi.ceph.com" % driver,
                  labels={STORED: "-".join((storage.fsid, given[name].get("pool", name)))}, parameters=dict(given[name], clusterID=SPACE),
                  reclaimPolicy="Delete", allowVolumeExpansion=True, volumeBindingMode="Immediate")
    use(here, one, [here.world.hosts[host]["address"] for host in ceph.quorum(here.world, storage.fsid)])
    if one["spec"]["multiCloudGateway"]["reconcileStrategy"] == "manage":
        host = "s3-%s.apps.%s" % (SPACE, here.domain)
        here.have("route.openshift.io/v1", "Route", "s3", SPACE, owner=one, spec={"host": host})
        here.site(host, lambda *_: (403, {}, b"<Error><Code>AccessDenied</Code></Error>"))
    here.have("ceph.rook.io/v1", "CephCluster", one["metadata"]["name"] + "-cephcluster", SPACE, owner=one, spec={"external": {"enable": True}},
              status={"phase": "Connected"})
    return here.tell(one, "Available", "Progressing=False", "Degraded=False", phase="Ready")


def use(here, one, monitors):
    """Each node has the driver for the volumes, and says from which of its addresses it uses the storage."""
    here.have("v1", "ConfigMap", "rook-ceph-mon-endpoints", SPACE, owner=one, data={
        "data": ",".join("%s=%s:3300" % (chr(ord("a") + number), address) for number, address in enumerate(sorted(monitors)))})
    for name in sorted(here.on):
        driver = {"name": SPACE + ".rbd.csi.ceph.com", "nodeID": name}
        here.have("storage.k8s.io/v1", "CSINode", name, spec={"drivers": [driver]})
        own = [ipaddress.ip_interface("%(ip)s/%(prefix-length)s" % each) for each in addresses(here.host(name), whole=True)]
        way = next((each for each in own if any(ipaddress.ip_address(monitor) in each.network for monitor in monitors)), own[0])
        here.have("csiaddons.openshift.io/v1alpha1", "CSIAddonsNode", "%s-%s-daemonset-csi-rbdplugin" % (name, SPACE), SPACE, spec={"driver": driver}, status={
            "networkFenceClientStatus": [{"networkFenceClassName": "rbd", "ClientDetails": [{"id": "x", "cidrs": ["%s/32" % way.ip]}]}]})


# --- The way from one host to another ----------------------------------------------------------------------------------------------

def shut(world, source, target):
    """Why no connection for SSH comes from one host to another, or nothing."""
    there, here = world.hosts[target], world.machines[source]
    if not world.machines[target].addresses:
        return "ssh: connect to host %s port 22: No route to host" % there["address"]
    if not world.machines[target].enters:
        return "ssh: connect to host %s port 22: Connection refused" % there["address"]
    if source != target and there["firewall"] is not None and not all(allowed(there["running rules"], one) for one in here.addresses):
        return "ssh: connect to host %s port 22: Connection refused" % there["address"]
    return ""


def unreachable(world, cluster, host):
    """The manager logs in from where it runs."""
    manager = ceph.manager(world, next(fsid for fsid, one in world.clusters.items() if one is cluster))
    return shut(world, manager, host) or no_login(world, host, cluster["user"], cluster["key"])


# --- What answers ------------------------------------------------------------------------------------------------------------------

def doors(world):
    """Each address and port of the storage where something answers now: what, and with which certificate and key."""
    for fsid, cluster in world.clusters.items():
        here, own = of(world, fsid), {}
        for host, one in ceph.daemons(world, fsid):
            address, options = world.hosts[host]["address"], cluster["specs"].get(one["service"], {}).get("spec", {})
            if one["type"] == "rgw":
                yield address, options["rgw_frontend_port"], here.answer, None
            if one["type"] == "mgmt-gateway":
                before, world.host = world.host, host
                files, target = json.loads(ceph.gateway(world))
                world.host = before
                if os.path.exists(files + "crt"):
                    own[one["service"]] = (options["port"], lambda *_, target=target: (302, {"Location": target}, b""),
                                           [pathlib.Path(files + part).read_text() for part in ("crt", "key")])
                    yield address, *own[one["service"]]
        for name in {one["service"] for _, one in ceph.daemons(world, fsid, "keepalived")}:
            options = cluster["specs"][name]["spec"]
            virtual, back = options["virtual_ip"].partition("/")[0], options["backend_service"]
            if back in own:
                yield virtual, *own[back]
            elif any(one["service"] == back for _, one in here.daemons_of("rgw")):
                yield virtual, options["frontend_port"], here.answer, [options["ssl_cert"], options["ssl_key"]]


def serve(world):
    """Opens and closes the doors, after each program."""
    before = world.doors
    world.doors = {(address, port): (hashlib.sha256(repr(pair).encode()).hexdigest()[:16], answer, pair) for address, port, answer, pair in doors(world)}

    def lead(place):
        return lambda *request: world.doors.get(place, (None, lambda *_: None))[1](*request)
    for (address, port), (number, _, pair) in world.doors.items():
        if before.pop((address, port), [""])[0] != number:
            files = [box.WORLD / "storage" / (number + end) for end in (".crt", ".key")] if pair else []
            for file, text in zip(files, pair or []):
                file.write_text(text)
            box.address("add", address)
            world.listen(address, port, lead((address, port)), *reversed(files))
    for place in before:
        world.close(*place)


def furnish(world, inputs):
    """The registry of the vendor, the names, and the two fakes as one."""
    ceph.ceph, ceph.unreachable, ceph.look_for_monitor, ceph.PROGRAMS["cephadm"] = play, unreachable, look_for_monitor, export
    ceph.no_login = lambda world, host, user, public: shut(world, world.host, host) or no_login(world, host, user, public)
    ceph.has_image = has_image
    ceph.WRITES.update({"orch host rm": remove_host, "orch host add": add_host, "osd blocklist range": block})
    ceph.READS["cephadm get-pub-key"] = lambda world, fsid, cluster, words: cluster["key"] + "\n"
    ceph.READS["osd blocklist ls"] = lambda world, fsid, cluster, words: "".join("cidr:%s:0/32\n" % one for one in sorted(world.blocked))
    ceph.READS["osd tree"] = lambda world, fsid, cluster, words: "".join("host %s\n" % host for host in cluster["crush"])
    world.storage, world.doors = {}, {}
    world.after.append(serve)
    key, cert = world.certificate("the-storage-itself", "ceph")
    world.state["own"] = [cert.read_text(), key.read_text()]
    for name, spec in inputs.all("StorageCluster"):
        config, registry = spec["config"], inputs.spec("Registry", spec["registry"]["registryRef"])
        login = inputs.secrets[registry["credentialsRef"]]
        world.state["login"] = [login["username"], login["password"]]
        for image in [config["release"]["daemonImage"], *config["auxiliaryImages"].values()]:
            full = "/".join((registry["url"].partition("://")[2], spec["registry"]["repositoryPrefix"], image))
            world.state["registry"][full] = hashlib.sha256(full.encode()).hexdigest()
        for service in config["services"]:
            options = service.get("spec", {})
            for gateway, one in inputs.all("ObjectGateway"):
                if options.get("backend_service") == one["config"]["serviceRef"]:
                    world.name(options["virtual_ip"].partition("/")[0], inputs.endpoint(name, gateway))
            if service["service_type"] == "mgmt-gateway":
                page = urllib.parse.urlsplit(config["dashboard"]["oidc"]["serviceSpec"]["redirect_url"])
                world.name(options["virtual_ip"], page.hostname)
