"""The storage: the two fakes of `extensions/ceph` as one cluster, and what answers at its addresses.

`cluster_fake` knows hosts, daemons and settings. `objects_fake` knows pools, file systems, gateways, users and buckets.
Each command goes to the one that knows it, and both see the same pools, rules and services.
"""

import hashlib
import json
import os
import pathlib
import types
import urllib.parse

import box
from rhel import allowed
from world import End, ceph, fake

objects = fake("extensions/ceph", "objects_fake")
OBJECTS = ("rbd ", "radosgw-admin ", "ceph osd pool ", "ceph osd crush rule dump ", "ceph fs ", "ceph config show ", "ceph config-key rm ",
           "ceph orch ps", "ceph orch rm ")
RULE = 9  # the number that `objects_fake` gives to the rule of a stretch cluster
command, no_login = ceph.ceph, ceph.no_login


class Objects(objects.Ceph):
    """What one cluster holds beside its hosts and daemons."""

    def __init__(self, world, fsid):
        folder = box.WORLD / "storage" / fsid
        folder.mkdir(parents=True)
        super().__init__(folder)
        self.world, self.fsid, self.cluster = world, fsid, world.clusters[fsid]
        self.before = lambda argv: world.effect(" ".join(argv))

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

    def answer(self, handler, *_):
        """S3 at a gateway: anybody may look, and only who signs makes a bucket."""
        with self.world.lock:
            if handler.command == "PUT":
                status, text = objects.Gateway.make(types.SimpleNamespace(ceph=self), handler)
            else:
                status, text = 200, "<ListAllMyBucketsResult><Owner><ID>anonymous</ID></Owner></ListAllMyBucketsResult>"
        return status, {}, text.encode()


def of(world, fsid):
    """What the cluster holds. A new cluster has nothing."""
    if fsid not in world.storage:
        world.storage[fsid] = Objects(world, fsid)
    return world.storage[fsid]


def play(world, fsid, cluster, words):
    """One command in `cephadm shell`."""
    here, line = of(world, fsid), " ".join(words) + " "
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


# --- The way from one host to another ----------------------------------------------------------------------------------------------

def shut(world, source, target):
    """Why no connection for SSH comes from one host to another, or nothing."""
    there, here = world.hosts[target], world.machines[source]
    if not world.machines[target].addresses:
        return "ssh: connect to host %s port 22: No route to host" % there["address"]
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
    before, world.doors = world.doors, {}
    for address, port, answer, pair in doors(world):
        number = hashlib.sha256(repr(pair).encode()).hexdigest()[:16]
        world.doors[address, port] = number, answer
        if before.pop((address, port), [""])[0] != number:
            files = [box.WORLD / "storage" / (number + end) for end in (".crt", ".key")] if pair else []
            for file, text in zip(files, pair or []):
                file.write_text(text)
            box.address("add", address)
            world.listen(address, port, lambda *request, place=(address, port): world.doors[place][1](*request), *reversed(files))
    for place in before:
        world.close(*place)


def furnish(world, inputs):
    """The registry of the vendor, the names, and the two fakes as one."""
    ceph.ceph, ceph.unreachable = play, unreachable
    ceph.no_login = lambda world, host, user, public: shut(world, world.host, host) or no_login(world, host, user, public)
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
