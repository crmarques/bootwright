"""Native stretch mode: the stretch topology's request shape, its journaled activation stages and their readbacks.

Each stage writes its attempt record before its first native effect and its
completion record only after a readback shows its postcondition. A stage whose
attempt record exists without a completion record is observed and never
repeated. The JSON shapes of `ceph mon dump`, `ceph osd dump`, `ceph osd crush
tree` and `ceph osd crush rule dump` that no cited page fixes are recorded as
unverified in .agents/knowledge/ceph-stretch-native-facts.md.

A provided tiebreaker's removal runs on that host alone: a read-only proof that
it holds only this cluster's MON and crash collector, then, under one attempt
record, the recorded cluster-key line, the registry credential and the package
cephadm's rm-cluster, and absence read back without following links. Its
footprint on the selected build is unverified until B488 reads it.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import base64
import configparser
import contextlib
import copy
import hashlib
import os
import pwd
import re
import stat
import time
import uuid

from ansible_collections.bootwright.core.plugins.module_utils.ceph_native import (
    REGISTRY_NAME, NativeFailure, Refusal, daemon_identity_host, marker_identity, named, registry_directory, registry_exists, registry_read, require,
    tunnel_helpers,
    journal_key,
)

STAGES = ("located", "rule-present", "election-connectivity", "stretch-enabled", "verified")
ROOT = "default"
# Native default CRUSH bucket types above host (cephcluster.stretchDomains).
DOMAINS = ("chassis", "rack", "row", "pdu", "pod", "room", "datacenter", "zone", "region")
# `ceph mon dump`'s election_strategy for connectivity: classic 1, disallow 2, connectivity 3.
CONNECTIVITY = 3
STRETCH_SIZE, STRETCH_MIN_SIZE = 4, 2
MAX_MAP = 64 * 1024
# The native default size and min_size a pool holds before stretch mode moves it to 4/2, unless the request's pool defaults set them.
DEFAULT_PROTECTION = (3, 2)
LOCATION = re.compile(r"\{([^{}]*)\}\Z")
# A stage's readback polls this many times, this many seconds apart, because a command may return before every map it changes commits.
SETTLE_READS, SETTLE_INTERVAL = 5, 2
COMPILE = (
    "import base64,json,subprocess,sys\n"
    "open('/tmp/in','wb').write(base64.b64decode(sys.argv[1],validate=True))\n"
    "def run(*argv):\n"
    "    done=subprocess.run(list(argv),capture_output=True,timeout=30)\n"
    "    if done.returncode:\n"
    "        sys.exit(argv[0]+' exited '+str(done.returncode)+': '+done.stderr.decode('utf-8','replace')[-512:])\n"
    "run('/usr/bin/crushtool','-d','/tmp/in','-o','/tmp/map.txt')\n"
    "text=open('/tmp/map.txt').read()\n"
    "open('/tmp/map.txt','w').write(text.rstrip('\\n')+'\\n'+sys.argv[2])\n"
    "run('/usr/bin/crushtool','-c','/tmp/map.txt','-o','/tmp/out')\n"
    "print(json.dumps({'map':base64.b64encode(open('/tmp/out','rb').read()).decode()}))\n"
)


def validate(request, hosts):
    """A request's or a host scope's stretch block, host locations and MON crush_locations agree; without stretch there are none."""
    stretch = request.get("stretch")
    mon = next(service for service in request["services"] if service["service_type"] == "mon")
    if stretch is None:
        require(all(not host["location"] for host in hosts) and not mon.get("spec"), "request")
        return
    require(isinstance(stretch, dict)
            and set(stretch) == {"dataSites", "failureDomain", "rule", "tiebreaker", "tiebreakerSite"}, "request")
    sites, domain = stretch["dataSites"], stretch["failureDomain"]
    require(isinstance(sites, list) and len(sites) == 2 and all(named(site) for site in sites) and sites == sorted(set(sites)), "request")
    require(domain in DOMAINS and named(stretch["rule"]) and stretch["rule"] != "replicated_rule", "request")
    require(named(stretch["tiebreakerSite"]) and stretch["tiebreakerSite"] not in sites, "request")
    names = [host["name"] for host in hosts]
    require(stretch["tiebreaker"] in names and stretch["tiebreaker"] != request["bootstrap"], "request")
    for host in hosts:
        if host["name"] == stretch["tiebreaker"]:
            require(host["location"] == {} and not host["devices"], "request")
        else:
            require(set(host["location"]) == {domain, "root"} and host["location"]["root"] == ROOT
                    and host["location"][domain] in sites, "request")
    require(set(mon) == {"service_type", "placement", "spec"} and mon["spec"] == {"crush_locations": mon_locations(request)}, "request")
    require(stretch["tiebreaker"] in mon["placement"]["hosts"], "request")


def site_of(request, name):
    stretch = request["stretch"]
    if name == stretch["tiebreaker"]:
        return stretch["tiebreakerSite"]
    host = next(host for host in request["hosts"] if host["name"] == name)
    return host["location"][stretch["failureDomain"]]


def mon_locations(request):
    mon = next(service for service in request["services"] if service["service_type"] == "mon")
    domain = request["stretch"]["failureDomain"]
    return {name: [domain + "=" + site_of(request, name)] for name in mon["placement"]["hosts"]}


def intent(request):
    return {"stretch": request.get("stretch"), "locations": {host["name"]: host["location"] for host in request["hosts"]}}


def prove_retained(request, owner=None, scope=None):
    """A change of the stretch intent an owned cluster was created with refuses by name before the generic ownership proof."""
    if isinstance(owner, dict) and isinstance(owner.get("hosts"), list):
        retained = {host.get("name"): host.get("location", {}) for host in owner["hosts"] if isinstance(host, dict)}
        for host in request["hosts"]:
            if host["name"] in retained and retained[host["name"]] != host["location"]:
                raise Refusal("stretch-intent")
    if isinstance(scope, dict) and isinstance(scope.get("cluster"), dict):
        retained = scope["cluster"]
        if retained.get("stretch") != request.get("stretch"):
            raise Refusal("stretch-intent")


class Activation:
    """One cluster's stretch stages on its bootstrap host, read back through the cluster's admin custody."""

    def __init__(self, worker):
        require(worker.request["action"] == "cluster" and "stretch" in worker.request and worker.host["name"] == worker.request["bootstrap"])
        self.worker = worker
        self.request = worker.request
        self.stretch = worker.request["stretch"]
        placement = next(s["placement"] for s in self.request["services"] if s["service_type"] == "mon")
        self.mons, self.mon_count = placement["hosts"], placement.get("count", len(placement["hosts"]))
        self.cache = None

    def read(self, *args):
        """One JSON readback; an observation, which runs no effect, reads each map once."""
        if self.cache is None:
            return self.worker.ceph(*args)
        if args not in self.cache:
            self.cache[args] = self.worker.ceph(*args)
        return copy.deepcopy(self.cache[args])

    def journal(self, stage):
        record = {"scope": self.worker.recovery_scope(), "stage": stage, "stretch": self.stretch}
        attempt = self.worker.markers.read(journal_key("stretch", "attempt", stage))
        complete = self.worker.markers.read(journal_key("stretch", "complete", stage))
        require(attempt is None or attempt == record, "ownership")
        require(complete is None or complete == record and attempt == record, "ownership")
        return record, attempt, complete

    def completed(self, stage):
        unused_record, unused_attempt, complete = self.journal(stage)
        return complete is not None

    def stage(self):
        """The last stage in order whose completion record exists; every earlier one must have its own."""
        last = ""
        for stage in STAGES:
            if not self.completed(stage):
                break
            last = stage
        for later in STAGES[STAGES.index(last) + 1 if last else 0:]:
            require(not self.completed(later), "ownership")
        return last

    def run(self, stage, holds, effects, foreign=None, adopt=False):
        """One stage: a completed stage that no longer holds is drift; an attempted one is observed, never repeated."""
        record, attempt, complete = self.journal(stage)
        if complete is not None:
            require(holds(), "stretch-drift")
            return False
        if attempt is not None:
            require(holds(), "stretch-interrupted")
            self.worker.markers.write(journal_key("stretch", "complete", stage), record)
            return False
        if foreign is not None:
            foreign()
        held = holds()
        require(not held or adopt, "stretch-foreign")
        steps = [] if held else effects()
        self.worker.markers.write(journal_key("stretch", "attempt", stage), record)
        for argv in steps:
            self.worker.ceph(*argv["args"], data=argv.get("data", b""), json_result=False)
        require(self.settled(holds) if steps else holds(), "stretch-interrupted")
        self.worker.markers.write(journal_key("stretch", "complete", stage), record)
        return bool(steps)

    def settled(self, holds):
        for attempt in range(SETTLE_READS):
            if holds():
                return True
            if attempt + 1 < SETTLE_READS:
                self.worker.pause(SETTLE_INTERVAL)
        return False

    def crush_tree(self):
        tree = self.read("osd", "crush", "tree")
        require(isinstance(tree, dict) and isinstance(tree.get("nodes"), list) and len(tree["nodes"]) <= 8192, "native-output")
        nodes, parent = {}, {}
        for node in tree["nodes"]:
            require(isinstance(node, dict) and type(node.get("id")) is int and isinstance(node.get("name"), str)
                    and isinstance(node.get("type"), str), "native-output")
            require(node["name"] not in nodes, "native-output")
            nodes[node["name"]] = node
        identifiers = {node["id"]: node["name"] for node in nodes.values()}
        for node in nodes.values():
            children = node.get("children", [])
            require(isinstance(children, list) and all(type(child) is int and child in identifiers for child in children), "native-output")
            for child in children:
                require(identifiers[child] not in parent, "native-output")
                parent[identifiers[child]] = node["name"]
        return nodes, parent

    def placed(self, tree, host, site):
        nodes, parent = tree
        domain = self.stretch["failureDomain"]
        name = crush_host(host)
        node, bucket = nodes.get(name), nodes.get(parent.get(name, ""))
        root = nodes.get(parent.get(bucket["name"], "")) if bucket is not None else None
        return (node is not None and node["type"] == "host" and bucket is not None and bucket["name"] == site and bucket["type"] == domain
                and root is not None and root["name"] == ROOT and root["type"] == "root")

    def mon_dump(self):
        dump = self.read("mon", "dump")
        require(isinstance(dump, dict) and dump.get("fsid") == self.request["fsid"] and isinstance(dump.get("mons"), list), "native-output")
        located = {}
        for mon in dump["mons"]:
            require(isinstance(mon, dict) and named(mon.get("name")), "native-output")
            host = daemon_identity_host("mon", mon["name"], self.mons)
            located[host] = (mon["name"], crush_location(mon.get("crush_location", "{}")))
        return dump, located

    def monitors_placed(self, mons):
        """The MON service's count, the tiebreaker and a MON at each data site, as enable_stretch_mode needs."""
        return (len(mons) == self.mon_count and self.stretch["tiebreaker"] in mons
                and set(self.stretch["dataSites"]) <= {site_of(self.request, host) for host in mons})

    def mon_wanted(self, host):
        return {self.stretch["failureDomain"]: site_of(self.request, host)}

    def located_holds(self):
        tree, (unused, mons) = self.crush_tree(), self.mon_dump()
        data = [host for host in self.request["hosts"] if host["name"] != self.stretch["tiebreaker"]]
        return (all(self.placed(tree, host["name"], host["location"][self.stretch["failureDomain"]]) for host in data)
                and self.stretch["tiebreakerSite"] not in tree[0] and not self.tiebreaker_bucket(tree[0])
                and self.monitors_placed(mons) and all(location == self.mon_wanted(host) for host, (unused, location) in mons.items()))

    def tiebreaker_bucket(self, nodes):
        return self.stretch["tiebreaker"] in nodes or crush_host(self.stretch["tiebreaker"]) in nodes

    def located_effects(self):
        """Only a data host's bucket, absent or directly under the root, and an unset MON location are corrected; anything else is foreign."""
        nodes, parent = self.crush_tree()
        unused, mons = self.mon_dump()
        require(self.monitors_placed(mons) and self.stretch["tiebreakerSite"] not in nodes and not self.tiebreaker_bucket(nodes),
                "stretch-location")
        domain, steps = self.stretch["failureDomain"], []
        for host in self.request["hosts"]:
            if host["name"] == self.stretch["tiebreaker"]:
                continue
            site = host["location"][domain]
            where = ["root=" + ROOT, domain + "=" + site]
            if self.placed((nodes, parent), host["name"], site):
                continue
            name = crush_host(host["name"])
            if name not in nodes:
                steps.append({"args": ("osd", "crush", "add-bucket", name, "host", *where)})
            else:
                require(nodes[name]["type"] == "host" and parent.get(name) == ROOT, "stretch-location")
                steps.append({"args": ("osd", "crush", "move", name, *where)})
        for host, (name, location) in sorted(mons.items()):
            if location != self.mon_wanted(host):
                require(not location, "stretch-location")
                steps.append({"args": ("mon", "set_location", name, domain + "=" + site_of(self.request, host))})
        return steps

    def rules(self):
        rules = self.read("osd", "crush", "rule", "dump")
        require(isinstance(rules, list) and len(rules) <= 256, "native-output")
        for rule in rules:
            require(isinstance(rule, dict) and type(rule.get("rule_id")) is int and 0 <= rule["rule_id"] <= 255
                    and isinstance(rule.get("rule_name"), str), "native-output")
        return rules

    def own_rule(self):
        mine = [rule for rule in self.rules() if rule["rule_name"] == self.stretch["rule"]]
        require(len(mine) <= 1, "native-output")
        return mine[0] if mine else None

    def rule_matches(self, rule):
        wanted = [{"op": "take", "item_name": ROOT}, {"op": "choose_firstn", "num": 0, "type": self.stretch["failureDomain"]},
                  {"op": "chooseleaf_firstn", "num": 2, "type": "host"}, {"op": "emit"}]
        steps = rule.get("steps")
        return (rule.get("type") == 1 and isinstance(steps, list) and len(steps) == len(wanted)
                and all(isinstance(step, dict) and {key: step.get(key) for key in want} == want for step, want in zip(steps, wanted)))

    def rule_holds(self):
        rule = self.own_rule()
        return rule is not None and self.rule_matches(rule)

    def rule_foreign(self):
        require(self.own_rule() is None, "stretch-rule")

    def rule_text(self, identifier):
        return ("rule " + self.stretch["rule"] + " {\n\tid " + str(identifier) + "\n\ttype replicated\n\tstep take " + ROOT
                + "\n\tstep choose firstn 0 type " + self.stretch["failureDomain"] + "\n\tstep chooseleaf firstn 2 type host\n\tstep emit\n}\n")

    def rule_effects(self):
        """IBM's get, decompile, edit, compile and set, compiled offline in the frozen image and guarded by the CRUSH version."""
        identifier = max([rule["rule_id"] for rule in self.rules()] + [-1]) + 1
        require(identifier <= 255, "stretch-rule")
        osdmap = self.read("osd", "dump")
        require(isinstance(osdmap, dict) and type(osdmap.get("crush_version")) is int and osdmap["crush_version"] >= 0, "native-output")
        # Without --format: with it the CLI writes a newline before the binary map, which crushtool cannot decode (B1071).
        current = self.worker.ceph_text("osd", "getcrushmap")
        # The map travels as one base64 argument, which Linux bounds at 128 KiB.
        require(isinstance(current, bytes) and 0 < len(current) <= MAX_MAP, "native-output")
        compiled = self.compile(current, self.rule_text(identifier))
        # A CRUSH change while the map was read or compiled would refuse setcrushmap after the attempt record; read the version again
        # before that record, so the change refuses not-ready and the next apply compiles again.
        again = self.read("osd", "dump")
        require(isinstance(again, dict) and again.get("crush_version") == osdmap["crush_version"], "not-ready")
        return [{"args": ("osd", "setcrushmap", "-i", "-", str(osdmap["crush_version"])), "data": compiled}]

    def compile(self, current, text):
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime as runtime
        profile = self.worker.runtime_profile()
        cluster = {key: value for key, value in self.request.items() if key not in ("service", "gateway")}
        host = runtime.HostRuntime(dict(cluster, action="cluster"), self.worker.host["name"], command=self.worker.run)
        result = host.contained(profile["imageID"], (profile["uid"], profile["gid"]), COMPILE, (base64.b64encode(current).decode(), text))
        require(isinstance(result, dict) and set(result) == {"map"} and isinstance(result["map"], str), "native-output")
        try:
            compiled = base64.b64decode(result["map"], validate=True)
        except ValueError:
            raise Refusal("native-output") from None
        require(0 < len(compiled) <= 2 * MAX_MAP, "native-output")
        return compiled

    def election_holds(self):
        dump, unused = self.mon_dump()
        return dump.get("election_strategy") == CONNECTIVITY

    def tiebreaker_mon(self, located):
        require(self.stretch["tiebreaker"] in located, "stretch-location")
        return located[self.stretch["tiebreaker"]][0]

    def enabled_state(self):
        """(stretch mode as this request enables it, stretch mode enabled at all) from the MON and OSD maps."""
        dump, located = self.mon_dump()
        osdmap = self.read("osd", "dump")
        require(isinstance(osdmap, dict) and isinstance(osdmap.get("stretch_mode", {}), dict), "native-output")
        mode = osdmap.get("stretch_mode", {})
        require(type(mode.get("stretch_mode_enabled", False)) is bool and type(dump.get("stretch_mode", False)) is bool, "native-output")
        enabled = mode.get("stretch_mode_enabled", False) or dump.get("stretch_mode", False)
        exact = (enabled and mode.get("stretch_mode_enabled") is True and dump.get("stretch_mode") is True and mode.get("stretch_bucket_count") == 2
                 and self.stretch["tiebreaker"] in located and dump.get("tiebreaker_mon") == located[self.stretch["tiebreaker"]][0])
        return exact, enabled

    def enabled_holds(self):
        return self.enabled_state()[0]

    def enabled_foreign(self):
        """Refuse before the attempt what enable_stretch_mode would refuse: stretch already on, other than two site buckets, an
        erasure-coded pool or a pool off its default protection."""
        require(not self.enabled_state()[1], "stretch-foreign")
        nodes, unused = self.crush_tree()
        domain = self.stretch["failureDomain"]
        require(sorted(node["name"] for node in nodes.values() if node["type"] == domain) == self.stretch["dataSites"], "stretch-location")
        weights = self.site_weights()
        require(weights[0] > 0 and len(set(weights)) == 1, "stretch-weight")
        osdmap = self.read("osd", "dump")
        require(isinstance(osdmap, dict) and isinstance(osdmap.get("pools"), list), "native-output")
        require(all(isinstance(pool, dict) and pool.get("type", 1) == 1 and (pool.get("size"), pool.get("min_size")) == self.default_protection()
                    for pool in osdmap["pools"]), "stretch-pools")

    def site_weights(self):
        """Each data site's CRUSH weight as `osd crush dump` holds it, which enable_stretch_mode requires positive and equal."""
        dump = self.read("osd", "crush", "dump")
        require(isinstance(dump, dict) and isinstance(dump.get("buckets"), list) and len(dump["buckets"]) <= 8192, "native-output")
        weights = {}
        for item in dump["buckets"]:
            require(isinstance(item, dict) and isinstance(item.get("name"), str) and isinstance(item.get("type_name"), str), "native-output")
            if item["type_name"] == self.stretch["failureDomain"] and item["name"] in self.stretch["dataSites"]:
                require(type(item.get("weight")) is int and item["weight"] >= 0 and item["name"] not in weights, "native-output")
                weights[item["name"]] = item["weight"]
        require(sorted(weights) == self.stretch["dataSites"], "stretch-location")
        return [weights[site] for site in self.stretch["dataSites"]]

    def default_protection(self):
        options = self.request.get("config", {}).get("global", {})
        if "osd_pool_default_size" in options:
            return int(options["osd_pool_default_size"]), int(options["osd_pool_default_min_size"])
        return DEFAULT_PROTECTION

    def enable_effects(self):
        unused, located = self.mon_dump()
        return [{"args": ("mon", "enable_stretch_mode", self.tiebreaker_mon(located), self.stretch["rule"], self.stretch["failureDomain"])}]

    def pools_hold(self):
        rule = self.own_rule()
        osdmap = self.read("osd", "dump")
        require(isinstance(osdmap, dict) and isinstance(osdmap.get("pools"), list) and len(osdmap["pools"]) <= 4096, "native-output")
        for pool in osdmap["pools"]:
            require(isinstance(pool, dict) and isinstance(pool.get("pool_name"), str), "native-output")
        return rule is not None and all(pool.get("crush_rule") == rule["rule_id"] and pool.get("size") == STRETCH_SIZE
                                        and pool.get("min_size") == STRETCH_MIN_SIZE for pool in osdmap["pools"])

    def prove_cluster(self):
        require(self.worker.markers.owned(), "ownership")
        require(self.worker.ceph("fsid") == {"fsid": self.request["fsid"]}, "ownership")

    def locate(self):
        self.prove_cluster()
        changed = self.run("located", self.located_holds, self.located_effects, adopt=True)
        changed = self.run("rule-present", self.rule_holds, self.rule_effects, foreign=self.rule_foreign) or changed
        return {"changed": changed, "stage": self.stage()}

    def enable(self):
        self.prove_cluster()
        require(self.completed("rule-present"), "not-ready")
        changed = self.run("election-connectivity", self.election_holds,
                           lambda: [{"args": ("mon", "set", "election_strategy", "connectivity")}], adopt=True)
        changed = self.run("stretch-enabled", self.enabled_holds, self.enable_effects, foreign=self.enabled_foreign) or changed
        stage = "verified"
        record, unused, complete = self.journal(stage)
        require(self.pools_hold(), "stretch-pools")
        if complete is None:
            self.worker.markers.write(journal_key("stretch", "attempt", stage), record)
            self.worker.markers.write(journal_key("stretch", "complete", stage), record)
        return {"changed": changed, "stage": self.stage()}

    def observe(self):
        """Read-only: the journaled stage and whether every stage's postcondition holds now; nothing is repaired."""
        self.cache = {}
        stage = self.stage()
        enabled, unused = self.enabled_state()
        held = (stage == "verified" and enabled and self.located_holds() and self.rule_holds() and self.election_holds()
                and self.pools_hold())
        return {"stage": stage, "enabled": enabled}, held


def crush_host(name):
    """The CRUSH host bucket a host's OSDs join: an OSD's crush location names its host's short name (src/crush/CrushLocation.cc)."""
    return name.split(".", 1)[0]


def crush_location(value):
    """A MON's crush_location as `ceph mon dump` renders it: IBM 9.9.1.2 writes a list of `{"key": k, "val": v}`, the upstream
    MonMap::dump source the string `{key=value,...}`; empty when unset."""
    if isinstance(value, list):
        require(len(value) <= 64, "native-output")
        result = {}
        for entry in value:
            require(isinstance(entry, dict) and set(entry) == {"key", "val"} and named(entry["key"]) and named(entry["val"])
                    and entry["key"] not in result, "native-output")
            result[entry["key"]] = entry["val"]
        return result
    require(isinstance(value, str) and len(value) <= 1024, "native-output")
    match = LOCATION.fullmatch(value)
    require(match is not None, "native-output")
    result = {}
    for entry in filter(None, match.group(1).split(",")):
        key, separator, item = entry.strip().partition("=")
        require(separator == "=" and named(key) and named(item) and key not in result, "native-output")
        result[key] = item
    return result


def evidence(value, request=None):
    """The closed stretch member: present exactly on a stretch cluster's evidence."""
    expected = request is None or request.get("action") == "cluster" and "stretch" in request
    if "stretch" not in value:
        require(request is None or not expected, "evidence")
        return
    member = value["stretch"]
    require(expected and value["action"] == "cluster" and isinstance(member, dict) and set(member) == {"stage", "enabled"}, "evidence")
    require(member["stage"] in ("",) + STAGES and type(member["enabled"]) is bool, "evidence")
    require(not value["ready"] or member["stage"] == "verified" and member["enabled"], "evidence")


REMOVAL_VERSION = "ceph-tiebreaker-removal-v1"
REMOVAL_ATTEMPT = journal_key("tiebreaker-removal", "attempt")
REMOVAL_COMPLETE = journal_key("tiebreaker-removal", "complete")
# The only daemon types of this FSID a provided tiebreaker runs: its MON and the derived crash collector.
REMOVAL_TYPES = ("mon", "crash")
RM_CLUSTER_TIMEOUT = 300
REMOVAL_SETTLE_READS, REMOVAL_SETTLE_INTERVAL = 5, 5
DATA_ROOT, LOG_ROOT, UNIT_ROOT, LOGROTATE_ROOT, CONF_ROOT = "/var/lib/ceph", "/var/log/ceph", "/etc/systemd/system", "/etc/logrotate.d", "/etc/ceph"
UNIT_WANTS = "ceph.target.wants"
MAX_LISTING = 4096
MAX_KEYS = 1024 * 1024
MAX_CONF = 1024 * 1024
SSHD_ROOT, SSHD_POLICY_MARKER = "/etc/ssh/sshd_config.d", journal_key("ssh", "policy")
# Written before the drop-in's unlink and after sshd's reload: between them the reload is still owed, even with the drop-in gone.
SSHD_REMOVAL, SSHD_RELOADED = journal_key("native-removal", "sshd"), journal_key("native-removal", "sshd-reloaded")
MAX_SSHD_POLICY = 4096
NATIVE = ("daemons", "data", "log", "logrotate", "units", "conf")
# The private name a marker write stages under before it links the record (ceph_native.Markers.write); never a record itself.
MARKER_STAGE = ".ownership-"


@contextlib.contextmanager
def walked(path):
    """The directory at a fixed absolute path, each component opened without following a link; None when one is absent."""
    current = os.open("/", os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
    try:
        for part in path.strip("/").split("/"):
            try:
                following = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=current)
            except FileNotFoundError:
                following = None
            except OSError:
                # A link or a non-directory where the fixed layout keeps a directory is no layout this cluster made.
                raise Refusal("tiebreaker-foreign") from None
            os.close(current)
            current = following
            if current is None:
                break
        yield current
    finally:
        if current is not None:
            os.close(current)


def present(path):
    """Whether a fixed path names anything, read without following a link."""
    parent, name = path.rsplit("/", 1)
    with walked(parent) as directory:
        if directory is None:
            return False
        try:
            os.stat(name, dir_fd=directory, follow_symlinks=False)
        except FileNotFoundError:
            return False
        return True


def listing(path):
    with walked(path) as directory:
        if directory is None:
            return []
        names = os.listdir(directory)
        require(len(names) <= MAX_LISTING, "tiebreaker-foreign")
        return sorted(names)


def removal_target(request, host):
    """The provided stretch tiebreaker this removal runs on: the one provided host, named by the stretch block."""
    stretch = request.get("stretch")
    require(request["action"] == "cluster" and isinstance(stretch, dict) and host["name"] == stretch["tiebreaker"]
            and host.get("provided") is True and host["name"] != request["bootstrap"], "request")


class TiebreakerRemoval:
    """One cluster's footprint on its provided tiebreaker: proved its own before any effect, removed, and read back absent."""

    def __init__(self, worker):
        removal_target(worker.request, worker.host)
        self.worker = worker
        self.request = worker.request
        self.host = worker.host
        self.markers = worker.markers
        self.fsid = worker.request["fsid"]
        self.record = {"version": REMOVAL_VERSION, "owner": self.request["owner"], "fsid": self.fsid, "host": self.host["name"]}

    def journal(self):
        attempt, complete = self.markers.read(REMOVAL_ATTEMPT), self.markers.read(REMOVAL_COMPLETE)
        require(attempt in (None, self.record) and complete in (None, self.record) and (complete is None or attempt is not None), "ownership")
        return attempt, complete

    def claimed(self):
        """Whether this cluster's claim reached the host: its owner marker names exactly this cluster, and another's refuses.
        A claim writes the owner marker before any other record, so with no marker the marker directory holds no record either."""
        try:
            record = self.markers.read()
            if record is None:
                require(all(name.startswith(MARKER_STAGE) for name in listing(self.markers.path)), "tiebreaker-foreign")
                return False
        except Refusal:
            raise Refusal("tiebreaker-foreign") from None
        require(record == marker_identity(self.request), "tiebreaker-foreign")
        return True

    def daemons(self):
        """This FSID's daemons, each a cephadm:v1 MON or crash collector of this host; no other FSID or layout under the data root."""
        require(all(name == self.fsid for name in listing(DATA_ROOT)), "tiebreaker-foreign")
        try:
            daemons = self.worker.daemons()
        except Refusal as error:
            if str(error) == "foreign-cluster":
                raise Refusal("tiebreaker-foreign") from None
            raise
        names = (self.host["name"], self.host["name"].split(".", 1)[0])
        for daemon in daemons:
            kind, separator, identifier = str(daemon.get("name", "")).partition(".")
            require(daemon.get("style") == "cephadm:v1" and daemon.get("fsid") == self.fsid and separator
                    and kind in REMOVAL_TYPES and identifier in names, "tiebreaker-foreign")
        return sorted(daemon["name"] for daemon in daemons)

    def authorization(self):
        """The cluster-key line this host's authorize phase recorded, proved against its account; None when none was recorded."""
        value = self.markers.read(journal_key("ssh", "authorization"))
        if value is None:
            return None
        helper, unused = tunnel_helpers()
        require(isinstance(value, dict) and set(value) == {"uid", "home", "line"} and type(value["uid"]) is int
                and isinstance(value["home"], str) and os.path.isabs(value["home"]), "tiebreaker-foreign")
        try:
            account = pwd.getpwnam(self.request["clusterSSHUser"])
        except KeyError:
            raise Refusal("tiebreaker-foreign") from None
        require(value["uid"] == account.pw_uid > 0 and value["home"] == account.pw_dir, "tiebreaker-foreign")
        require(isinstance(value["line"], str) and len(value["line"].split()) == 4, "tiebreaker-foreign")
        public = " ".join(value["line"].split()[1:3])
        require(value["line"] == helper.authorization_line(public, self.request["owner"]), "tiebreaker-foreign")
        return value

    @contextlib.contextmanager
    def keys(self, value):
        """The account's .ssh directory, and authorized_keys' descriptor and bytes, or None when either is absent."""
        home = os.open(value["home"], os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
        directory = None
        try:
            info = os.fstat(home)
            require(info.st_uid == value["uid"] and info.st_mode & 0o022 == 0, "tiebreaker-foreign")
            try:
                directory = os.open(".ssh", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=home)
            except FileNotFoundError:
                yield None, None, None
                return
            info = os.fstat(directory)
            require(info.st_uid == value["uid"] and info.st_mode & 0o077 == 0, "tiebreaker-foreign")
            try:
                fd = os.open("authorized_keys", os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
            except FileNotFoundError:
                yield directory, None, None
                return
            with os.fdopen(fd, "rb") as handle:
                info = os.fstat(handle.fileno())
                require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid in (0, value["uid"]) and info.st_mode & 0o022 == 0
                        and info.st_size <= MAX_KEYS, "tiebreaker-foreign")
                content = handle.read(MAX_KEYS + 1)
                require(len(content) == info.st_size, "tiebreaker-foreign")
                yield directory, info, content
        finally:
            if directory is not None:
                os.close(directory)
            os.close(home)

    @staticmethod
    def matching(value, content):
        """The lines naming the recorded public key: none, or exactly the recorded line."""
        blob = value["line"].split()[2]
        try:
            lines = content.decode("utf-8").splitlines()
        except UnicodeError:
            raise Refusal("tiebreaker-foreign") from None
        found = [line for line in lines if blob in line.split()]
        require(found in ([], [value["line"]]), "tiebreaker-foreign")
        return bool(found)

    def key_present(self, value):
        if value is None:
            return False
        with self.keys(value) as (unused, info, content):
            return info is not None and self.matching(value, content)

    def remove_key(self, value):
        """Rewrite authorized_keys without exactly the recorded line, keeping its owner, mode and every other byte."""
        with self.keys(value) as (directory, info, content):
            if info is None or not self.matching(value, content):
                return
            kept = b"".join(line for line in content.splitlines(keepends=True) if line.rstrip(b"\r\n") != value["line"].encode())
            stage = ".bootwright-" + uuid.uuid4().hex
            fd = os.open(stage, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600, dir_fd=directory)
            try:
                with os.fdopen(fd, "wb") as handle:
                    os.fchown(handle.fileno(), info.st_uid, info.st_gid)
                    os.fchmod(handle.fileno(), stat.S_IMODE(info.st_mode))
                    handle.write(kept)
                    handle.flush()
                    os.fsync(handle.fileno())
                # The file read is still the one named: an edit since then is never overwritten.
                now = os.stat("authorized_keys", dir_fd=directory, follow_symlinks=False)
                require((now.st_dev, now.st_ino, now.st_size, now.st_mtime_ns) == (info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns),
                        "tiebreaker-foreign")
                os.rename(stage, "authorized_keys", src_dir_fd=directory, dst_dir_fd=directory)
                os.fsync(directory)
            finally:
                with contextlib.suppress(FileNotFoundError):
                    os.unlink(stage, dir_fd=directory)

    def credentials(self, directory):
        """The registry credential names this host's records bind, each with the metadata it must carry; any other refuses."""
        intent = self.worker.registry_intent()
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_registry
        ready = self.markers.read(journal_key("registry", "file"))
        pending = ceph_native_registry.pending_registry(self.markers, directory, intent)
        for record in (ready, pending):
            require(record is None or isinstance(record, dict) and set(record) == {"intent", "metadata"} and record["intent"] == intent,
                    "tiebreaker-foreign")
        if ready is not None:
            unused_pending, ready, unused_next, flight = ceph_native_registry.committed(self.markers, intent)
            stage = (ceph_native_registry.rotation_stage(intent), None, False, ())
            if flight is not None:
                # An interrupted rotation's new inode is this host's credential too, whether its rename happened or not.
                stage = (stage[0], flight[1]["metadata"], True, (1,))
                if ceph_native_registry.names_inode(directory, REGISTRY_NAME, flight[1]["metadata"]):
                    return intent, ((REGISTRY_NAME, flight[1]["metadata"], True, (1,)), stage, (intent["anchor"], None, False, ()))
            return intent, ((REGISTRY_NAME, ready["metadata"], False, (1,)), stage, (intent["anchor"], None, False, ()))
        if pending is not None:
            return intent, ((REGISTRY_NAME, pending["metadata"], True, (1,)), (intent["anchor"], None, False, ()))
        return intent, ((REGISTRY_NAME, None, False, ()), (intent["anchor"], None, False, ()))

    def credential_present(self, remove=False):
        """Whether a recorded credential name remains; with remove, unlink each one proved by its recorded descriptor metadata."""
        remaining = False
        try:
            with registry_directory() as directory:
                unused, names = self.credentials(directory)
                for name, metadata, pending, links in names:
                    if not registry_exists(directory, name):
                        continue
                    require(metadata is not None, "tiebreaker-foreign")
                    require(registry_read(directory, name, metadata, pending=pending, links=links) is not None, "tiebreaker-foreign")
                    if not remove:
                        remaining = True
                        continue
                    os.unlink(name, dir_fd=directory)
                    os.fsync(directory)
        except Refusal as error:
            if str(error) == "registry-ownership":
                raise Refusal("tiebreaker-foreign") from None
            raise
        return remaining

    def route_present(self, remove=False):
        """Whether this cluster's podman engine route remains; with remove, unlink it once its record and bytes prove it this cluster's."""
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_registry as registry
        try:
            return registry.route_present(self.request, self.markers.read(registry.ROUTE_MARKER), remove=remove)
        except Refusal as error:
            if str(error) == "registry-ownership":
                raise Refusal("tiebreaker-foreign") from None
            raise

    def sshd_policy(self):
        """This cluster's sshd drop-in name, and the record the authorize phase writes before it publishes that drop-in, or None."""
        helper, unused = tunnel_helpers()
        token = hashlib.sha256((self.fsid + "\x00" + self.request["owner"]).encode()).hexdigest()
        expected = {"name": "05-bootwright-ceph-" + token + ".conf",
                    "sha256": hashlib.sha256(helper.guest_policy(self.request["clusterSSHUser"])).hexdigest()}
        record = self.markers.read(SSHD_POLICY_MARKER)
        require(record in (None, expected), "tiebreaker-foreign")
        return expected["name"], record

    def policy_present(self, remove=False):
        """Whether this cluster's sshd drop-in remains; with remove, unlink it once its record and bytes prove it this cluster's.
        A drop-in with no record, other bytes, another owner, a link or a group- or world-writable mode is not this cluster's."""
        name, record = self.sshd_policy()
        with walked(SSHD_ROOT) as directory:
            if directory is None:
                return False
            info = os.fstat(directory)
            require(info.st_uid == 0 and info.st_mode & 0o022 == 0, "tiebreaker-foreign")
            try:
                fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
            except FileNotFoundError:
                return False
            except OSError:
                raise Refusal("tiebreaker-foreign") from None
            with os.fdopen(fd, "rb") as handle:
                info = os.fstat(handle.fileno())
                require(record is not None and stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == 0
                        and info.st_mode & 0o022 == 0 and info.st_size <= MAX_SSHD_POLICY, "tiebreaker-foreign")
                content = handle.read(MAX_SSHD_POLICY + 1)
            require(hashlib.sha256(content).hexdigest() == record["sha256"], "tiebreaker-foreign")
            if remove:
                now = os.stat(name, dir_fd=directory, follow_symlinks=False)
                require((now.st_dev, now.st_ino) == (info.st_dev, info.st_ino), "tiebreaker-foreign")
                os.unlink(name, dir_fd=directory)
                os.fsync(directory)
            return True

    def reload_owed(self):
        removal, reloaded = self.markers.read(SSHD_REMOVAL), self.markers.read(SSHD_RELOADED)
        require(removal in (None, self.record) and reloaded in (None, self.record) and (reloaded is None or removal is not None), "ownership")
        return removal is not None and reloaded is None

    def sshd_pending(self):
        """Whether this cluster's drop-in remains or sshd has not yet reloaded since this removal unlinked it."""
        return self.policy_present() or self.reload_owed()

    def remove_policy(self):
        """After the cluster key line: unlink this cluster's drop-in, prove the configuration left valid, then reload sshd onto it.
        The reload is recorded owed before the unlink, so a failed check or a lost reply leaves it owed for the next attempt."""
        if self.policy_present():
            self.markers.write(SSHD_REMOVAL, self.record)
            self.policy_present(remove=True)
        if not self.reload_owed():
            return
        self.worker.command(["/usr/sbin/sshd", "-t", "-f", "/etc/ssh/sshd_config"], timeout=15, json_result=False)
        self.worker.command(["/usr/bin/systemctl", "reload", "sshd.service"], timeout=60, json_result=False)
        self.markers.write(SSHD_RELOADED, self.record)

    def units(self):
        prefix = "ceph-" + self.fsid
        found = [name for name in listing(UNIT_ROOT) if name.startswith(prefix)]
        return found + [UNIT_WANTS + "/" + name for name in listing(UNIT_ROOT + "/" + UNIT_WANTS) if name.startswith(prefix)]

    def conf_names(self):
        """Whether /etc/ceph/ceph.conf names this FSID, which is when rm-cluster removes it with ceph.pub and the admin keyring."""
        with walked(CONF_ROOT) as directory:
            if directory is None:
                return False
            try:
                fd = os.open("ceph.conf", os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=directory)
            except FileNotFoundError:
                return False
            except OSError:
                raise Refusal("tiebreaker-foreign") from None
            with os.fdopen(fd, "rb") as handle:
                info = os.fstat(handle.fileno())
                require(stat.S_ISREG(info.st_mode) and info.st_size <= MAX_CONF, "tiebreaker-foreign")
                content = handle.read(MAX_CONF + 1)
                fsid = self.fsid.encode("ascii")
                if fsid not in content:
                    return False
                config = configparser.ConfigParser(interpolation=None, default_section=None, strict=True)
                try:
                    config.read_string(content.decode("utf-8"))
                except (configparser.Error, UnicodeError):
                    raise Refusal("tiebreaker-foreign") from None
                require(config.has_section("global") and config.get("global", "fsid", fallback=None) == self.fsid,
                        "tiebreaker-foreign")
                require(all(section == "global" or not config.has_option(section, "fsid") for section in config.sections()), "tiebreaker-foreign")
                return True

    def native_runtime(self):
        prefix = "ceph-" + self.fsid
        listing = self.worker.command(["/usr/bin/systemctl", "list-units", "--all", "--no-legend", "--plain", "--no-pager",
                                       prefix + "@*.service", prefix + ".target"], timeout=15, json_result=False)
        units = [line.split()[0] for line in listing.splitlines() if line.strip()]
        require(all(unit.startswith(prefix.encode("ascii")) for unit in units), "native-output")
        containers = self.worker.command(["/usr/bin/podman", "ps", "--all", "--format", "json", "--filter", "name=^" + prefix + "-"], timeout=15)
        require(isinstance(containers, list), "native-output")
        return bool(units or containers)

    def config_residue(self):
        binding = self.markers.read(journal_key("native-removal", "config"))
        if binding is None:
            return False
        require(binding == self.record, "tiebreaker-foreign")
        return any(present(CONF_ROOT + "/" + name) for name in ("ceph.pub", "ceph.client.admin.keyring"))

    def native_layout_residue(self):
        if present("/run/ceph/" + self.fsid) or present("/tmp/cephadm-" + self.fsid):
            return True
        prefix = "90-ceph-" + self.fsid + "-"
        return any(name.startswith(prefix) and name.endswith(".conf")
                   for directory in ("/etc/sysctl.d", "/usr/lib/sysctl.d") for name in listing(directory))

    def scoped(self):
        """This FSID's own native layout, read without following a link; cephadm keeps every daemon of the FSID under its data directory."""
        return {"data": present(DATA_ROOT + "/" + self.fsid), "log": present(LOG_ROOT + "/" + self.fsid),
                "logrotate": present(LOGROTATE_ROOT + "/ceph-" + self.fsid), "units": self.units(), "conf": self.conf_names(),
                "layoutResidue": self.native_layout_residue()}

    def traced(self):
        """Whether a trace this cluster's authorize phase leaves outside the FSID's layout remains with no marker to name it: a key
        line tagged with this cluster's owner in the cluster SSH user's authorized_keys, this cluster's sshd drop-in, its podman engine
        route, or its registry credential anchor."""
        token = hashlib.sha256((self.fsid + "\x00" + self.request["owner"]).encode()).hexdigest()
        if present(SSHD_ROOT + "/" + "05-bootwright-ceph-" + token + ".conf"):
            return True
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_registry as registry
        if present(registry.ROUTE_DIRECTORY + "/" + registry.route_name(self.request)):
            return True
        anchor = ".bootwright-registry-" + hashlib.sha256((self.request["owner"] + "\x00" + self.fsid).encode()).hexdigest()
        try:
            with registry_directory() as directory:
                if registry_exists(directory, anchor):
                    return True
        except FileNotFoundError:
            pass
        try:
            account = pwd.getpwnam(self.request["clusterSSHUser"])
        except KeyError:
            return False
        tag = "bootwright:" + self.request["owner"]
        try:
            with self.keys({"uid": account.pw_uid, "home": account.pw_dir}) as (unused, info, content):
                if info is None:
                    return False
                lines = content.decode("utf-8").splitlines()
        except FileNotFoundError:
            return False
        except UnicodeError:
            raise Refusal("tiebreaker-foreign") from None
        return any(tag in line.split() for line in lines)

    def footprint(self, authorization):
        return dict(self.scoped(), daemons=self.daemons(), key=self.key_present(authorization), sshdPolicy=self.sshd_pending(),
                    credential=self.credential_present(), route=self.route_present(), confResidue=self.config_residue(),
                    runtime=self.native_runtime())

    def require_absent(self, footprint):
        """Name only the fixed checks that found residue, never native contents or paths."""
        remaining = sorted(name for name, value in footprint.items() if value)
        if remaining:
            raise NativeFailure("not-removed", "Ceph FSID cleanup on Machine/" + self.host["machine"],
                                ("remaining checks: " + ", ".join(remaining)).encode("ascii"))

    def await_absence(self, authorization):
        self.require_absent(self.footprint(authorization))

    def prove(self):
        """Read only: this cluster's owner marker, its records, and a footprint that is only its own; None for a host the cluster's
        claim never reached, which holds nothing of the FSID (any part of it there is another's)."""
        if not self.claimed():
            require(not any(self.scoped().values()) and not self.traced() and not self.native_runtime(), "tiebreaker-foreign")
            return None
        attempt, complete = self.journal()
        authorization = self.authorization()
        return attempt, complete, authorization, self.footprint(authorization)

    def observe(self):
        proved = self.prove()
        if proved is None:
            return {"removed": True, "attempted": False}
        attempt, unused, unused_authorization, footprint = proved
        return {"removed": not any(footprint.values()), "attempted": attempt is not None}

    def rm_cluster(self):
        """The package cephadm's rm-cluster for this FSID alone, proved before any effect; never --zap-osds, never the copy under the data root."""
        tool = self.worker.tool
        require(os.path.isabs(tool) and not tool.startswith(DATA_ROOT + "/"), "request")
        self.worker.verify_tool()
        argv = [tool, "rm-cluster", "--fsid", self.fsid, "--force"]
        self.worker.require_declared_options(argv)
        return argv

    def remove(self):
        """Every proof before the attempt record; each removal only while its part remains; completion only once all is absent.
        An unclaimed host proved to hold nothing of the FSID is removed with no effect and no record."""
        proved = self.prove()
        if proved is None:
            return {"changed": False, "removed": True, "attempted": False}
        attempt, complete, authorization, footprint = proved
        if not any(footprint.values()):
            if complete is None:
                self.markers.write(REMOVAL_ATTEMPT, self.record)
                self.markers.write(REMOVAL_COMPLETE, self.record)
            return {"changed": False, "removed": True, "attempted": True}
        require(complete is None, "tiebreaker-foreign")
        del attempt
        argv = self.rm_cluster() if any(footprint[name] for name in NATIVE) else None
        if argv is None and any(footprint[name] for name in ("runtime", "confResidue", "layoutResidue")):
            self.require_absent(footprint)
        if footprint["conf"]:
            self.markers.write(journal_key("native-removal", "config"), self.record)
        self.markers.write(REMOVAL_ATTEMPT, self.record)
        if footprint["key"]:
            self.remove_key(authorization)
        if footprint["sshdPolicy"]:
            self.remove_policy()
        if footprint["credential"]:
            self.credential_present(remove=True)
        if footprint["route"]:
            self.route_present(remove=True)
        if argv is not None:
            self.worker.command(argv, timeout=RM_CLUSTER_TIMEOUT, json_result=False)
        self.await_absence(authorization)
        self.markers.write(REMOVAL_COMPLETE, self.record)
        return {"changed": True, "removed": True, "attempted": True}


class PhysicalHostRemoval(TiebreakerRemoval):
    """Remove one owned FSID from an explicitly retained-root physical host, without disk zap."""

    def __init__(self, worker):
        require(worker.host.get("physical") is True and worker.host.get("retainRoot") is True, "request")
        self.worker = worker
        self.request = worker.request
        self.host = worker.host
        self.markers = worker.markers
        self.fsid = worker.request["fsid"]
        self.record = {"version": REMOVAL_VERSION, "owner": self.request["owner"], "fsid": self.fsid, "host": self.host["name"]}

    def await_absence(self, authorization):
        """Give a successful removal's footprint time to settle without performing any further effects."""
        footprint = self.footprint(authorization)
        for unused in range(REMOVAL_SETTLE_READS - 1):
            if not any(footprint.values()):
                return
            self.worker.pause(REMOVAL_SETTLE_INTERVAL)
            footprint = self.footprint(authorization)
        self.require_absent(footprint)

    def daemons(self):
        require(all(name == self.fsid for name in listing(DATA_ROOT)), "tiebreaker-foreign")
        daemons = self.worker.daemons()
        for daemon in daemons:
            name = daemon.get("name")
            require(daemon.get("style") == "cephadm:v1" and daemon.get("fsid") == self.fsid
                    and isinstance(name, str) and re.fullmatch(r"[a-z][a-z0-9-]*\.[A-Za-z0-9_.-]{1,256}", name), "tiebreaker-foreign")
        return sorted(daemon["name"] for daemon in daemons)


# The systemd states in which a unit's process may still run; any other state, failed included, runs none.
MANAGER_RUNNING = frozenset(("active", "activating", "deactivating", "reloading", "refreshing"))
MANAGER_STOP_TIMEOUT = 180
# How long a stopped manager's unit and container may take to leave systemd's and podman's listings.
MANAGER_SETTLE_TIMEOUT, MANAGER_SETTLE_INTERVAL = 60, 2
# cephadm's units run with KillMode=none, so a unit whose own stop failed leaves its container running; podman stops it by name.
MANAGER_CONTAINER_GRACE = 30


def manager_container(fsid):
    """cephadm's container name for one of the FSID's managers: ceph-<fsid>-mgr-<daemon id, dots as dashes>."""
    return re.compile("ceph-" + re.escape(fsid) + r"-mgr-[A-Za-z0-9][A-Za-z0-9_.-]{0,250}\Z")


class ManagerStop:
    """This FSID's managers on one physical host, stopped and disabled before the tiebreaker's or any host's FSID removal starts.

    A running manager keeps the SSH connections it opened past the removal of its key line and, refreshing a host, writes the FSID's
    layout back onto one just cleaned; an enabled one starts again with a host that a retained-root cleanup powers on. cephadm names
    each unit ceph-<fsid>@mgr.<daemon id>.service, wanted by ceph-<fsid>.target; rm-cluster stops and disables it the same way later.
    """

    def __init__(self, worker):
        require(worker.request["action"] == "cluster" and worker.host.get("physical") is True, "request")
        self.worker = worker
        self.fsid = worker.request["fsid"]
        self.prefix = "ceph-" + self.fsid + "@mgr."
        self.unit = re.compile(re.escape(self.prefix) + r"[A-Za-z0-9][A-Za-z0-9_.-]{0,250}\.service\Z")
        self.container = manager_container(self.fsid)

    def running(self):
        listing_output = self.worker.command(["/usr/bin/systemctl", "list-units", "--all", "--no-legend", "--plain", "--no-pager",
                                              self.prefix + "*.service"], timeout=15, json_result=False)
        try:
            lines = listing_output.decode("ascii").splitlines()
        except UnicodeError:
            raise Refusal("native-output") from None
        running = []
        for line in lines:
            fields = line.split()
            if not fields:
                continue
            require(len(fields) >= 4 and self.unit.fullmatch(fields[0]) is not None, "native-output")
            if fields[2] in MANAGER_RUNNING:
                running.append(fields[0])
        return running

    def enabled(self):
        """The manager units the FSID's target wants; a name systemd would not read as such a unit is no enablement."""
        try:
            names = listing(UNIT_ROOT + "/ceph-" + self.fsid + ".target.wants")
        except Refusal:
            # A link or an unbounded listing where systemd keeps this FSID's wants is no layout the manager stop can read.
            raise Refusal("native-output") from None
        return [name for name in names if self.unit.fullmatch(name) is not None]

    def containers(self):
        found = self.worker.command(["/usr/bin/podman", "ps", "--format", "json", "--filter", "name=^ceph-" + self.fsid + "-mgr-"], timeout=15)
        require(isinstance(found, list), "native-output")
        return found

    def remaining(self):
        """Each manager unit still running or enabled and each manager container still listed, by name and podman state only."""
        left = ["running " + unit for unit in self.running()] + ["enabled " + unit for unit in self.enabled()]
        for container in self.containers():
            names = container.get("Names") if isinstance(container, dict) else None
            name = names[0] if isinstance(names, list) and names and isinstance(names[0], str) else "unnamed"
            state = container.get("State") if isinstance(container, dict) and isinstance(container.get("State"), str) else "unknown"
            left.append("container " + name[:300] + " (" + state[:40] + ")")
        return left

    def stopped(self):
        return not self.remaining()

    def orphans(self):
        """The manager containers still running once no manager unit runs or stays enabled: a unit stopped while its container stayed up."""
        if self.running() or self.enabled():
            return []
        names = []
        for container in self.containers():
            found = container.get("Names") if isinstance(container, dict) else None
            require(isinstance(found, list) and len(found) == 1 and isinstance(found[0], str) and self.container.fullmatch(found[0]) is not None,
                    "native-output")
            names.append(found[0])
        return sorted(names)

    def settle(self):
        deadline = time.monotonic() + MANAGER_SETTLE_TIMEOUT
        left = self.remaining()
        while left and time.monotonic() < deadline:
            time.sleep(MANAGER_SETTLE_INTERVAL)
            left = self.remaining()
        return left

    def observe(self):
        left = self.remaining()
        return {"stopped": not left, "remaining": left}

    def stop(self):
        """Each running or enabled manager unit, disabled and stopped by its validated name; then none may run or stay enabled."""
        units = sorted(set(self.running()) | set(self.enabled()))
        for unit in units:
            require(self.unit.fullmatch(unit) is not None, "native-output")
            self.worker.command(["/usr/bin/systemctl", "disable", "--now", unit], timeout=MANAGER_STOP_TIMEOUT, json_result=False)
        left = self.settle()
        orphans = self.orphans() if left else []
        for name in orphans:
            self.worker.command(["/usr/bin/podman", "stop", "--ignore", "--time", str(MANAGER_CONTAINER_GRACE), name],
                                timeout=MANAGER_STOP_TIMEOUT, json_result=False)
        if orphans:
            left = self.settle()
        if left:
            raise NativeFailure("managers-running", "manager stop on Machine/" + self.worker.host["machine"],
                                ("still present after the stop: " + "; ".join(left)).encode("ascii", "replace"))
        return {"changed": bool(units) or bool(orphans)}
