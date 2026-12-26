"""A small Ceph for the tests of `StorageObject`.

It answers `ceph`, `rbd` and `radosgw-admin` as Ceph 20.2.1-405 did in an offline container, with the traps of that
release, and `ceph orch` as the code of its orchestrator does. The state is one JSON file, so that the program `cephadm` in
a folder of `PATH`, started by code that runs "on the host", sees the same cluster.
"""

import hashlib
import hmac
import http.server
import json
import os
import pathlib
import re
import ssl
import subprocess
import sys
import threading

import objects_input as given

NOW = "2026-12-25T03:23:33.513322+0000"
FIELDS = {"realm": "realms", "zonegroup": "zonegroups", "zone": "zones"}
SYSTEM_KEY = "system/Key-9Z"  # of a user for the exchange with other zones


class Refused(Exception):
    """An exit code, what Ceph says to it, and what it printed before."""


class Ceph:
    def __init__(self, folder, stretch=False):
        self.file, self.commands = pathlib.Path(folder, "state.json"), []
        self.before = lambda argv: None  # is called before each change
        self.state = {
            "stretch": stretch, "number": 0, "pools": {}, "keys": {}, "allowed": [], "filesystems": {}, "used": [], "realm": {},
            "zonegroup": {}, "zone": {}, "master_zone": "", "users": {}, "buckets": {}, "services": {}, "starting": {},
            "ignored": "", "refused": "", "unplaced": "", "failed": "", "unreached": "", "budget": 1000, "mds": ["files.ceph-01.a", "files.ceph-02.b", "files.ceph-03.c", "other.ceph-01.d"]}
        self.pool(".mgr", "mgr")

    def pool(self, name, application="", rule="", flags="hashpspool"):
        """Without a named rule, a pool gets the default one, also in a stretch cluster. Ceph 20 chooses better, older ones do not."""
        self.state["number"] += 1
        self.state["pools"][name] = {
            "pool_id": self.state["number"], "pool_name": name, "create_time": NOW, "flags_names": flags, "size": 3, "min_size": 2,
            "crush_rule": 9 if rule == "stretch_rule" else 0, "application_metadata": {application: {}} if application else {}}

    def load(self):
        self.state = json.loads(self.file.read_text()) if self.file.exists() else self.state
        return self.state

    def execute(self, line, text=""):
        """One command line of `cephadm shell`. Gives the exit code, the output and the error output."""
        argv = line[line.index("--") + 1:]
        # Without its FSID, the real one takes the cluster that it finds (CEPH-204).
        assert line[line.index("shell") + 1:line.index("--")] == ["--fsid", given.FSID], line
        self.commands.append(argv)
        self.load()
        words = [word for word in argv[1:] if not word.startswith("--")]
        options = dict(word[2:].partition("=")[::2] for word in argv if word.startswith("--"))
        try:
            if self.state["unreached"] and (argv[0] == "radosgw-admin" or "subvolumegroup" in argv):
                raise Refused(124, "")  # it waits for data that no OSD gives, until `timeout` ends it
            answer = getattr(self, argv[0].replace("-", "_"))(argv, words, options, text)
        except Refused as refused:
            code, reason, *before = refused.args
            return code, "".join(before), reason + "\n"
        finally:
            self.file.write_text(json.dumps(self.state))
        # The real one puts an empty line before its JSON, and many of its messages on the error output.
        return (0, "", answer) if isinstance(answer, str) else (0, "\n" + json.dumps(answer) + "\n", "")

    def rbd(self, argv, words, options, text):
        self.before(argv)
        self.state["pools"][words[2]]["application_metadata"]["rbd"] = {}
        return ""

    def ceph(self, argv, words, options, text):
        said, state, pools = " ".join(words) + " ", self.state, self.state["pools"]
        if said.startswith("config-key dump "):
            return {key: value for key, value in state["keys"].items() if key.startswith(words[2])}
        if said.startswith("osd pool ls detail "):
            return list(pools.values())
        if said.startswith("osd crush rule dump "):
            return {"rule_id": {"replicated_rule": 0, "stretch_rule": 9}[words[4]]}
        if said.startswith("fs dump "):
            return self.fs_dump()
        if said.startswith("fs subvolumegroup ls "):
            return [{"name": name} for name in state["filesystems"][words[3]]["groups"]]
        if said.startswith("config show "):
            return self.shown_options(words[2])
        if said.startswith("orch ls ") and "--export" in argv:
            return self.kept()
        if said.startswith("orch ls "):
            return self.orch_ls()
        if said.startswith("orch ps "):
            return self.daemons() if "rgw.default" in state["services"] and state["starting"].get("rgw.default", 9) >= 3 else []
        if said.startswith("orch host ls "):
            return []
        if said.startswith("health "):
            checks = {"CEPHADM_DAEMON_PLACE_FAIL": state["unplaced"], "MGR_MODULE_ERROR": state["failed"],
                      "PG_AVAILABILITY": state["unreached"]}
            return {"status": "HEALTH_WARN" if any(checks.values()) else "HEALTH_OK", "mutes": [], "checks": {
                code: {"summary": {"message": text, "count": 1}, "muted": False} for code, text in checks.items() if text}}
        if said.startswith("orch status "):
            return {"available": True}
        if said.startswith("mgr dump "):
            return {"active_gid": 4100}
        if said.startswith("quorum_status "):
            return {"quorum_names": given.MEMBERS[:3], "quorum_leader_name": given.MEMBERS[1]}
        # From here on it changes something.
        self.before(argv)
        if said.startswith("config-key set "):
            state["keys"][words[2]] = text
            return "set " + words[2]
        if said.startswith("config-key rm "):
            state["keys"].pop(words[2], None)
            return "key deleted"
        if said.startswith("tell mon."):
            # Only the memory of this monitor changes, and not what the cluster stores.
            others = [name for name in state["allowed"] if name != words[1]]
            state["allowed"] = others + ([words[1]] if words[3:] == ["set", "mon_allow_pool_delete", "true"] else [])
            return ""
        if said.startswith("osd pool create "):
            return self.pool_create(argv, words[3], words[7] if len(words) > 7 and "rule" in words[7] else "")
        if said.startswith("osd pool set "):
            name, option, value = words[3:6]
            if option == "crush_rule":
                pools[name][option] = {"replicated_rule": 0, "stretch_rule": 9}[value]
            elif option == "bulk":
                pools[name]["flags_names"] = "hashpspool" + (",bulk" if value == "true" else "")
            else:
                pools[name][option] = int(value)
                if option == "size":
                    pools[name]["min_size"] = int(value) - int(value) // 2
            return "set pool %s %s to %s" % (name, option, value)
        if said.startswith("osd pool application enable "):
            pools[words[4]]["application_metadata"].setdefault(words[5], {})
            return "enabled application"
        if said.startswith("osd pool rm "):
            if "mon." + given.MEMBERS[1] not in state["allowed"]:  # the leading monitor decides
                raise Refused(1, "Error EPERM: pool deletion is disabled; you must first set the mon_allow_pool_delete config option to true")
            if any(words[3] in (one["metadata_pool"], one["data_pool"]) for one in state["filesystems"].values()):
                raise Refused(16, "Error EBUSY: pool '%s' is in use by CephFS" % words[3])
            pools.pop(words[3], None)
            return "pool '%s' removed" % words[3]
        if said.startswith("fs new "):
            return self.fs_new(*words[2:5])
        if said.startswith("fs set "):
            state["filesystems"][words[2]][words[3]] = json.loads(words[4])
            return ""
        if said.startswith("fs subvolumegroup create "):
            groups = state["filesystems"][words[3]]["groups"]
            groups += [] if words[4] in groups else [words[4]]  # the real one is content with one that is there
            return ""
        if said.startswith("fs fail "):
            state["filesystems"][words[2]].update(joinable=False)
            return ""
        if said.startswith("fs rm "):
            if state["filesystems"][words[2]]["joinable"]:
                raise Refused(22, "Error EINVAL: all MDS daemons must be inactive/failed before removing filesystem")
            del state["filesystems"][words[2]]
            return ""
        if said.startswith("orch apply "):
            return self.orch_apply(text)
        if said.startswith("orch rm "):
            state["services"].pop(words[2], None)
            state["starting"][words[2]] = -1
            return "Removed service " + words[2]
        raise AssertionError("the fake does not know " + said)

    def pool_create(self, argv, name, rule):
        if name in self.state["pools"]:
            return "pool '%s' already exists" % name  # with the exit code 0
        if name.startswith(".") and "--yes-i-really-mean-it" not in argv:
            return "pool names beginning with . are not allowed"  # with the exit code 0
        if len(self.state["pools"]) >= self.state["budget"]:
            raise Refused(34, "Error ERANGE:  pg_num 32 size 3 for this pool would result in 258 cumulative PGs per OSD (1551 total PG "
                              "replicas on 6 'in' root OSDs by crush rule) which exceeds the mon_max_pg_per_osd value of 250")
        self.pool(name, rule=rule, flags="hashpspool" + (",bulk" if "--bulk" in argv else ""))
        return "pool '%s' created" % name

    # File systems.

    def fs_new(self, name, metadata, data):
        state = self.state
        if name in state["filesystems"]:
            return "filesystem '%s' already exists" % name  # with the exit code 0
        for pool in metadata, data:
            if pool in state["used"]:
                raise Refused(22, "Error EINVAL: pool '%s' already contains some objects. Use an empty pool instead." % pool)
        state["used"] += [metadata, data]
        state["number"] += 1
        state["filesystems"][name] = {"id": state["number"], "metadata_pool": metadata, "data_pool": data, "max_mds": 1, "looks": 0,
                                      "standby_count_wanted": 1, "allow_standby_replay": False, "joinable": True, "groups": []}
        return "new fs with metadata pool"

    def fs_dump(self):
        state, waiting, found = self.state, list(self.state["mds"]), []
        for name, one in state["filesystems"].items():
            one["looks"] += 1
            own = [daemon for daemon in waiting if daemon.startswith(name + ".")] if one["joinable"] else []
            info, ranks = {}, range(one["max_mds"])
            for kind in ["up:active" if one["looks"] > 2 else "up:creating"] + (["up:standby-replay"] if one["allow_standby_replay"] else []):
                for rank in ranks:
                    if own:
                        waiting.remove(own[0])
                        info["gid_%d" % (4000 + len(info))] = {"name": own.pop(0), "rank": rank, "state": kind}
            found.append({"id": one["id"], "mdsmap": {
                "fs_name": name, "metadata_pool": state["pools"][one["metadata_pool"]]["pool_id"],
                "data_pools": [state["pools"][one["data_pool"]]["pool_id"]], "max_mds": one["max_mds"], "info": info,
                "standby_count_wanted": one["standby_count_wanted"],
                "flags_state": {"joinable": one["joinable"], "allow_standby_replay": one["allow_standby_replay"]}}})
        return {"filesystems": found, "standbys": [{"name": name, "rank": -1, "state": "up:standby"} for name in waiting]}

    # Gateways, users and buckets.

    def radosgw_admin(self, argv, words, options, text):
        state, (kind, verb) = self.state, words[:2]
        if ".rgw.root" not in state["pools"]:
            self.pool(".rgw.root", "rgw")  # also when it only lists
        names = [options.get("rgw-" + part) for part in FIELDS]
        if kind in ("user", "bucket"):
            return self.content(argv, kind, verb, names, options)
        name = options.get("rgw-" + kind)
        if verb == "list":
            return {"default_info": next(iter(state[kind].values()), {}).get("id", ""), FIELDS[kind]: list(state[kind])}
        if verb == "get" and kind == "period":
            return {"id": "p", "master_zone": state["master_zone"]}
        if verb == "get" and name not in state[kind]:
            raise Refused(2, "unable to initialize %s: (2) No such file or directory" % kind)
        if verb == "get":
            return state[kind][name]
        self.before(argv)
        if kind == "period":
            state["master_zone"] = next(iter(state["zone"].values()))["id"]
            for name in ["%s.rgw.%s" % (next(iter(state["zone"])), end) for end in ("log", "control", "meta")]:
                if name not in state["pools"]:
                    self.pool(name, "rgw")
            return {"id": "p", "master_zone": state["master_zone"]}
        if verb == "create":
            if name in state[kind]:
                raise Refused(17, "failed to create %s %s: (17) File exists" % (kind, name))
            state["number"] += 1
            state[kind][name] = {"id": "%s-%d" % (kind, state["number"]), "name": name}
            if kind == "zone":
                state[kind][name]["system_key"] = {"access_key": "SYSTEM", "secret_key": SYSTEM_KEY}
                state[kind][name]["placement_pools"] = [{"key": "default-placement", "val": {
                    "index_pool": name + ".rgw.buckets.index", "data_extra_pool": name + ".rgw.buckets.non-ec",
                    "storage_classes": {"STANDARD": {"data_pool": name + ".rgw.buckets.data"}}}}]
        elif verb == "placement":
            state["zone"][options["rgw-zone"]]["placement_pools"][0]["val"] = {
                "index_pool": options["index-pool"], "data_extra_pool": options["data-extra-pool"],
                "storage_classes": {"STANDARD": {"data_pool": options["data-pool"]}}}
        else:
            del state[kind][name]
        return state[kind].get(name, {})

    def content(self, argv, kind, verb, names, options):
        state, uid, bucket = self.state, options.get("uid"), options.get("bucket")
        if not all(names):
            if not state["zone"]:  # it makes a zone of its own, also when it only lists
                self.gateway_of_its_own()
        elif not all(name in state[part] for name, part in zip(names, FIELDS)):
            raise Refused(1, "Unable to initialize site config.\nfailed to load realm: (2) No such file or directory")
        if verb == "list":
            return [name for name, one in state["buckets"].items() if uid in (None, one["owner"])] if kind == "bucket" else list(state["users"])
        if uid and verb != "create" and uid not in state["users"]:
            raise Refused(22, "could not fetch user info: no user info saved")
        if verb == "info":
            return state["users"][uid]
        if verb == "stats":
            return dict(state["buckets"][bucket], bucket=bucket)
        self.before(argv)
        if verb == "create":
            if uid in state["users"]:
                raise Refused(17, "could not create user: unable to create user, user: %s exists" % uid)
            state["number"] += 1
            state["users"][uid] = {"user_id": uid, "keys": [
                {"user": uid, "access_key": "ACCESSKEY%d" % state["number"], "secret_key": "secret/Key+%d" % state["number"], "active": True}]}
            return state["users"][uid]
        if verb == "rm" and kind == "user":
            if any(one["owner"] == uid for one in state["buckets"].values()):
                raise Refused(17, "could not remove user: unable to remove user, must specify purge data to remove user with buckets")
            del state["users"][uid]
        else:
            state["buckets"].pop(bucket, None)
        return ""

    def gateway_of_its_own(self):
        """What a gateway, and most commands, make when they find no zone."""
        for kind in FIELDS:
            self.state[kind]["default"] = {"id": "made-by-itself"}
        self.pool("default.rgw.log", "rgw")

    # The orchestrator.

    def kept(self):
        """The documents without what is false, with every key in them."""
        return [{key: value for key, value in dict(one, service_name=name).items() if value} for name, one in self.state["services"].items()]

    def orch_ls(self):
        """Each look brings a service one daemon further, unless cephadm itself `failed`."""
        rows = []
        for name in sorted(set(self.state["services"]) | set(self.state["starting"]), reverse=True):
            looks = self.state["starting"].get(name, 9)
            if looks == 0:
                del self.state["starting"][name]
            elif looks != 9 and not self.state["failed"]:
                self.state["starting"][name] = looks + (1 if looks < 9 else 0)
            if looks:
                rows.append(dict(self.state["services"].get(name, {}), service_name=name, status={"size": 6, "running": 6 if looks >= 3 or looks < 0 else looks}))
        return rows or [{"service_name": "mon", "status": {"size": 3, "running": 0}}]

    def daemons(self):
        return [{"daemon_type": "rgw", "daemon_id": "default.ceph-01.abcdef", "service_name": "rgw.default", "status": state,
                 "hostname": self.state.get("host", "127.0.0.1"), "ports": [self.state.get("port", 1)]} for state in (0, 1)]

    def shown_options(self, name):
        found = self.state["services"]["rgw.default"]["spec"].get("config", {})
        return [{"name": option, "value": value, "source": "mon"} for option, value in found.items() if option != self.state["ignored"]]

    def orch_apply(self, text):
        said = []
        for one in map(json.loads, text.split("\n---\n")):
            name = "%s.%s" % (one["service_type"], one["service_id"])
            if name == self.state["refused"]:
                # It ends there, with the exit code 0.
                raise Refused(0, "Error EINVAL: the certificate %s is no good" % one["spec"].get("ssl_key"), "\n".join(said))
            self.state["services"][name] = one
            self.state["starting"][name] = 1
            said.append("Scheduled %s update..." % name)
            if one["service_type"] == "rgw" and not self.state["master_zone"]:
                self.gateway_of_its_own()
        return "\n".join(said)


PROGRAM = """#!%s -IB
import os, sys, time
sys.path.insert(0, %r)
import objects_fake
folder, line = %r, sys.argv
ceph = objects_fake.Ceph(folder)
ceph.before = lambda argv: print(*argv, file=open(folder + "/changes", "a"))
while "--purge-objects" in line and os.path.exists(folder + "/slow"):
    time.sleep(0.02)
code, out, err = ceph.execute(line, "" if sys.stdin.isatty() else sys.stdin.read())
sys.stdout.write(out)
sys.stderr.write(err)
sys.exit(code)
"""


def program(folder):
    """`cephadm` as a program, for what runs on the host itself."""
    path = pathlib.Path(folder, "cephadm")
    path.write_text(PROGRAM % (sys.executable, str(pathlib.Path(__file__).parent), str(folder)))
    path.chmod(0o755)


# The gateway: S3 with a check of each signature, and the endpoint with TLS.

def certificate(folder, name):
    """An authority, and the certificate that it signed for a name."""
    def openssl(*arguments):
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", *arguments], check=True, cwd=folder, capture_output=True)
    openssl("-subj", "/CN=Example authority", "-keyout", "ca.key", "-out", "ca.crt")
    openssl("-subj", "/CN=s3", "-keyout", "tls.key", "-out", "tls.crt", "-CA", "ca.crt", "-CAkey", "ca.key",
            "-addext", "subjectAltName=DNS:" + name, "-addext", "basicConstraints=critical,CA:FALSE")
    return {part: pathlib.Path(folder, part).read_text() for part in ("tls.crt", "tls.key", "ca.crt")}


class Gateway(http.server.ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, ceph, folder="", status=200):
        self.ceph, self.status, self.seen = ceph, status, []
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.answer(outer.status, "<ListAllMyBucketsResult><Owner><ID>anonymous</ID></Owner></ListAllMyBucketsResult>")

            def do_PUT(self):
                outer.seen.append((self.path, dict(self.headers)))
                self.answer(*outer.make(self))

            def answer(self, status, text):
                self.send_response(status)
                self.send_header("Content-Length", str(len(text)))
                self.end_headers()
                self.wfile.write(text.encode())

            def log_message(self, *_):
                pass
        super().__init__(("127.0.0.1", 0), Handler)
        if folder:
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            context.load_cert_chain(os.path.join(folder, "tls.crt"), os.path.join(folder, "tls.key"))
            self.socket = context.wrap_socket(self.socket, server_side=True, do_handshake_on_connect=False)
        threading.Thread(target=self.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True).start()

    def handle_error(self, *_):
        pass

    def make(self, handler):
        """Makes the bucket for the user who signed the request."""
        state, bucket = self.ceph.load(), handler.path[1:]
        user = signer(handler.command, handler.path, handler.headers, state["users"], state["zonegroup"])
        if not user:
            return 403, "<Error><Code>SignatureDoesNotMatch</Code></Error>"
        if state["buckets"].get(bucket, {"owner": user})["owner"] != user:
            return 409, "<Error><Code>BucketAlreadyExists</Code></Error>"
        state["number"] += 1
        state["buckets"].setdefault(bucket, {"id": "bucket-%d" % state["number"], "owner": user})
        zone = next(iter(state["zone"]))
        if zone + ".rgw.buckets.index" not in state["pools"]:
            self.ceph.pool(zone + ".rgw.buckets.index", "rgw")  # only with the first bucket
        self.ceph.file.write_text(json.dumps(state))
        return 200, ""


def signer(method, path, headers, users, regions):
    """Who signed a request, by the rules of AWS Signature Version 4. Written apart from the code under test."""
    found = re.fullmatch(r"AWS4-HMAC-SHA256 Credential=([^/]+)/(\d{8})/([^/]+)/s3/aws4_request, SignedHeaders=([^,]+), Signature=([0-9a-f]{64})",
                         headers.get("Authorization", ""))
    if not found or found[3] not in regions or not headers["X-Amz-Date"].startswith(found[2]) or "host" not in found[4].split(";"):
        return None
    canonical = method + "\n" + path + "\n\n" + "".join("%s:%s\n" % (name, headers[name].strip()) for name in found[4].split(";"))
    canonical += "\n" + found[4] + "\n" + headers["X-Amz-Content-Sha256"]
    signed = "AWS4-HMAC-SHA256\n%s\n%s/%s/s3/aws4_request\n%s" % (
        headers["X-Amz-Date"], found[2], found[3], hashlib.sha256(canonical.encode()).hexdigest())
    for name, user in users.items():
        for key in user["keys"]:
            if key["access_key"] == found[1]:
                secret = b"AWS4" + key["secret_key"].encode()
                for text in found[2], found[3], "s3", "aws4_request":
                    secret = hmac.digest(secret, text.encode(), "sha256")
                return name if hmac.digest(secret, signed.encode(), "sha256").hex() == found[5] else None
    return None
