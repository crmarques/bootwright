"""One-way RBD replication, with native bootstrap tokens confined to protected custody, worker memory and stdin."""
from __future__ import annotations

# pylint: disable=unidiomatic-typecheck
import base64
import hashlib
import hmac
import json

from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, ceph_native_resources
from ansible_collections.bootwright.core.plugins.module_utils.ceph_native import journal_key, named, require, unique_object

VERSION = "ceph-replication-v1"
PHASES = frozenset(("replication_check", "replication_prepare", "replication_token", "replication_import", "replication_image",
                    "replication_pool_observe", "replication_image_observe", "replication_commit",
                    "replication_withdraw", "replication_credential", "replication_retract"))
# Mirror.cc logs decoded bootstrap tokens at debug_rbd=20. Override the inherited logging configuration for every call.
QUIET = ("--debug-rbd=0/0", "--debug-rados=0/0", "--debug-ms=0/0", "--log-file=/dev/null", "--log-to-stderr=false",
         "--err-to-stderr=false", "--log-to-syslog=false", "--err-to-syslog=false", "--log-to-journald=false")


def valid_uuid(value):
    return isinstance(value, str) and ceph_native.SUBVOLUME_UUID.fullmatch(value) is not None


def validate(value):
    require(isinstance(value, dict) and set(value) - {"budgets", "final"} == {"version", "controller", "object", "mode", "images", "primary", "secondary"})
    require(type(value.get("final", True)) is bool, "request")
    if "budgets" in value:
        ceph_native.budgets(value["budgets"], ceph_native.CALL_BUDGETS)
    require(value["version"] == VERSION and value["mode"] in ("image", "pool") and named(value["object"]) and named(value["controller"]))
    require(isinstance(value["images"], list) and (value["mode"] == "pool" or value["images"]))
    for side in ("primary", "secondary"):
        endpoint = value[side]
        require(isinstance(endpoint, dict) and set(endpoint) == {"cluster", "hostSecretRefs", "machines", "pool", "poolObject", "providedMachines", "scope"})
        scope = ceph_native.validate_scope(endpoint["scope"])
        require(endpoint["cluster"] == scope["cluster"] and named(endpoint["poolObject"]))
        require(endpoint["machines"] == sorted({host["machine"] for host in scope["hosts"]}))
        require(endpoint["providedMachines"] == sorted({host["machine"] for host in scope["hosts"] if host.get("provided")}))
        require(endpoint["hostSecretRefs"] == ceph_native.host_secret_refs(scope["hosts"]))
        pool = endpoint["pool"]
        ceph_native_resources.validate_pool(pool, len(scope["hosts"]))
        require(pool["type"] == "replicated" and pool["role"] == "rbd" and pool.get("object", pool["name"]) == endpoint["poolObject"])
    left, right = value["primary"], value["secondary"]
    require(left["cluster"] != right["cluster"] and left["scope"]["owner"] == right["scope"]["owner"])
    require(left["pool"]["name"] == right["pool"]["name"] and left["scope"]["fsid"] != right["scope"]["fsid"]
            and not set(left["machines"]) & set(right["machines"]))
    for image in value["images"]:
        ceph_native_resources.validate_rbd(image)
        require(image["pool"] == left["pool"]["name"] and image["dataPool"] == "" and "journaling" in image["features"])
    require([image["name"] for image in value["images"]] == sorted({image["name"] for image in value["images"]}))
    return value


def token(value, fsid):
    require(isinstance(value, str) and 1 <= len(value) <= 1023 and "\n" not in value and "\r" not in value, "replication-token")
    try:
        decoded = json.loads(base64.b64decode(value, validate=True), object_pairs_hook=unique_object)
    except (ValueError, UnicodeError):
        raise ceph_native.Refusal("replication-token") from None
    require(isinstance(decoded, dict) and set(decoded) == {"fsid", "client_id", "key", "mon_host"}, "replication-token")
    require(decoded["fsid"] == fsid and decoded["client_id"] == "rbd-mirror-peer", "replication-token")
    require(all(isinstance(decoded[key], str) and decoded[key] and not any(c in decoded[key] for c in "\x00\r\n")
                for key in ("key", "mon_host")), "replication-token")
    return value


def dispatch(envelope):
    require(isinstance(envelope, dict) and set(envelope) == {"request", "host", "phase", "private", "side", "image"})
    request = validate(envelope["request"])
    side, phase, index = envelope["side"], envelope["phase"], envelope["image"]
    require(side in ("primary", "secondary") and phase in PHASES and type(index) is int and -1 <= index < len(request["images"]))
    require(envelope["host"] == request[side]["scope"]["bootstrap"])
    require(isinstance(envelope["private"], dict))
    if phase == "replication_import":
        require(side == "secondary" and set(envelope["private"]) == {"token"}, "material")
    elif phase == "replication_commit":
        require(set(envelope["private"]) == {"images"}, "material")
    else:
        require(envelope["private"] == {}, "material")
    require((index >= 0) == (phase in ("replication_image", "replication_image_observe")))
    worker = ReplicationWorker(request, side, envelope["host"])
    if phase == "replication_check":
        require(side == "secondary")
        return worker.check_peer()
    if phase == "replication_import":
        return worker.import_peer(token(envelope["private"]["token"], request["primary"]["scope"]["fsid"]))
    if phase == "replication_commit":
        return worker.commit(envelope["private"]["images"])
    if phase == "replication_image":
        require(side == "primary")
        return worker.enable_image(index)
    if phase == "replication_credential":
        require(side == "primary" and request.get("final") is True, "request")
        return worker.withdraw_credential()
    if phase == "replication_image_observe":
        return worker.observe_image(index)
    return {"replication_prepare": worker.prepare, "replication_token": worker.bootstrap_token,
            "replication_pool_observe": worker.observe_pool, "replication_withdraw": worker.withdraw,
            "replication_retract": worker.retract}[phase]()


class ReplicationWorker(ceph_native_resources.ResourceWorker):
    """ResourceWorker custody and native executables, with one durable attempt for each endpoint."""

    DELEGATED = True
    admit = staticmethod(ceph_native.validate_scope)

    def __init__(self, request, side, host, run=ceph_native.bounded_command, markers=None):
        self.replication = validate(request)
        self.side = side
        self.endpoint = request[side]
        super().__init__(self.endpoint["scope"], host, run, markers)

    def recovery_scope(self):
        recorded = super().recovery_scope()
        require(isinstance(recorded["cluster"].get("delegated", []), list), "ownership")
        return recorded

    def intent(self):
        return {"object": self.replication["object"], "owner": self.request["owner"], "mode": self.replication["mode"],
                "primary": self.replication["primary"]["scope"]["fsid"], "secondary": self.replication["secondary"]["scope"]["fsid"],
                "pool": self.endpoint["pool"], "images": self.replication["images"]}

    def mark(self, suffix):
        pair = hashlib.sha256(ceph_native.canonical([self.replication["object"], self.endpoint["pool"]["name"]])).hexdigest()
        return ceph_native.journal_key("replication", suffix, pair)

    def image_record(self, image):
        name = hashlib.sha256(ceph_native.canonical([self.replication["object"], image])).hexdigest()
        return journal_key("replication", "image", name)

    def proved(self):
        require(self.markers.owned(), "ownership")
        require(self.ceph("fsid") == {"fsid": self.request["fsid"]}, "ownership")
        pool = self.endpoint["pool"]
        require(self.markers.read(ceph_native_resources.pool_record("owner", pool["name"])) == pool, "pool-identity")
        self.owned_pool(pool["name"])
        record = self.markers.read(self.mark("attempt"))
        require(record is None or record == self.intent(), "replication-identity")
        return record is not None

    def native(self, program, args, data=b"", secret=False, missing=False, text=False):
        """Tokens and auth reads never enter diagnostics, including malformed output and nonzero exits."""
        argv = [*self.admin_argv("/usr/bin/" + program), *QUIET, *args]
        with self.bootstrap_hold():
            code, output = self.run(argv, data=data, timeout=60)
        if missing and code == 2:
            return None
        require(code == 0, "replication-token" if secret else "replication-unavailable")
        if secret or text:
            return output
        try:
            return json.loads(output, object_pairs_hook=unique_object)
        except (ValueError, UnicodeError):
            raise ceph_native.Refusal("native-output") from None

    def mirror(self):
        result = self.native("rbd", ["mirror", "pool", "info", "--format", "json", self.endpoint["pool"]["name"]])
        require(isinstance(result, dict) and result.get("mode") in ("disabled", "image", "pool"), "native-output")
        if result["mode"] != "disabled":
            require(result.get("site_name") == self.request["fsid"], "replication-identity")
        peers = result.get("peers", [])
        require(isinstance(peers, list) and len(peers) <= 1, "replication-identity")
        if self.side == "primary":
            require(not peers, "replication-identity")
        elif peers:
            peer = peers[0]
            require(isinstance(peer, dict) and peer.get("direction") == "rx-only" and peer.get("site_name") == self.replication["primary"]["scope"]["fsid"]
                    and peer.get("client_name") == "client.rbd-mirror-peer" and valid_uuid(peer.get("uuid")), "replication-identity")
            recorded = self.markers.read(self.mark("peer"))
            require(recorded is None or recorded == {"uuid": peer["uuid"]}, "replication-identity")
        return result

    def check_peer(self):
        held = self.proved()
        self.peer_inventory(self.mirror(), held)
        return {"checked": True}

    def peer_inventory(self, info, held):
        # An attempt only identifies the relation. It cannot vouch for
        # images added, replaced or promoted during an interruption.
        names = self.rbd_names(self.endpoint["pool"]["name"])
        indexes = {image["name"]: i for i, image in enumerate(self.replication["images"])}
        for name in names:
            require(held and name in indexes, "replication-identity")
            image = self.replication["images"][indexes[name]]
            current = self.rbd_info(image)
            mirror = current.get("mirroring", {})
            require(self.markers.read(self.mark("import-attempt")) == self.intent()
                    and mirror.get("state") == "enabled" and mirror.get("primary") is False
                    and mirror.get("mode") == "journal" and valid_uuid(mirror.get("global_id"))
                    and self.image_matches(current, image), "replication-identity")
            identity = {"id": current["id"], "globalID": mirror["global_id"]}
            record = self.markers.read(self.image_record(name))
            # Before first completion an existing, verified rx-only peer
            # may already be replaying the declared images. Never use an
            # incomplete record to enable a pool or import a missing peer.
            require(record == identity or (record is None and info.get("peers")
                    and info["mode"] == self.replication["mode"]
                    and self.markers.read(self.mark("completed")) is None), "replication-identity")

    def prepare(self):
        held = self.proved()
        info = self.mirror()
        if self.side == "primary" and self.replication["mode"] == "pool":
            require(sorted(self.rbd_names(self.endpoint["pool"]["name"])) == [image["name"] for image in self.replication["images"]], "replication-identity")
        if self.side == "secondary":
            self.peer_inventory(info, held)
        if not held:
            require(info["mode"] == "disabled" and not info.get("peers"), "replication-identity")
            if self.side == "primary":
                for image in self.replication["images"]:
                    self.source_image(image)
            self.markers.write(self.mark("attempt"), self.intent())
        require(info["mode"] in ("disabled", self.replication["mode"]), "replication-identity")
        if info["mode"] == "disabled":
            self.native("rbd", ["mirror", "pool", "enable", self.endpoint["pool"]["name"], self.replication["mode"]], secret=True)
        require(self.mirror()["mode"] == self.replication["mode"], "replication-unavailable")
        return {"changed": info["mode"] == "disabled"}

    def token_custody(self):
        def decode(data):
            try:
                value = data.decode("ascii")
            except UnicodeError:
                raise ceph_native.Refusal("replication-token") from None
            return token(value, self.request["fsid"])
        return ceph_native.Custody(self, "replication", "-" + self.replication["object"], 1023, decode,
                                   version="ceph-replication-custody-v1", journal_kind="replication-custody")

    def bootstrap_token(self):
        require(self.side == "primary" and self.proved(), "replication-identity")
        # Bootstrap credentials belong to the two clusters. Pool attempts
        # and peer UUIDs remain independent.
        intent = {key: self.intent()[key] for key in ("object", "owner", "primary", "secondary")}
        credential = journal_key("replication", "credential-attempt", self.replication["object"])
        owned = self.markers.read(credential)
        require(owned is None or owned == intent, "replication-identity")
        if owned is None:
            # Both names are native bootstrap_create's fixed, cluster-wide identities.
            require(self.native("ceph", ["auth", "get", "client.rbd-mirror-peer"], secret=True, missing=True) is None, "replication-identity")
            require(self.native("ceph", ["config-key", "get", "rbd/mirror/peer_client_id"], secret=True, missing=True) is None, "replication-identity")
            self.markers.write(credential, intent)
        raw = self.native("rbd", ["mirror", "pool", "peer", "bootstrap", "create", self.endpoint["pool"]["name"]], secret=True)
        try:
            value = raw.decode("ascii").strip()
        except UnicodeError:
            raise ceph_native.Refusal("replication-token") from None
        token(value, self.request["fsid"])
        retained = self.token_custody().prepare(intent, lambda: value.encode("ascii"))
        require(hmac.compare_digest(retained, value), "replication-token")
        return {"token": retained}

    def import_peer(self, value):
        require(self.side == "secondary" and self.proved(), "replication-identity")
        info = self.mirror()
        attempt = self.markers.read(self.mark("import-attempt"))
        require(attempt is None or attempt == self.intent(), "replication-identity")
        require(attempt is not None or not info.get("peers"), "replication-identity")
        self.peer_inventory(info, True)
        self.markers.write(self.mark("import-attempt"), self.intent())
        if not info.get("peers"):
            self.native("rbd", ["mirror", "pool", "peer", "bootstrap", "import", "--direction", "rx-only", self.endpoint["pool"]["name"], "-"],
                        data=value.encode("ascii"), secret=True)
        peers = self.mirror().get("peers", [])
        require(len(peers) == 1, "replication-unavailable")
        self.markers.write(self.mark("peer"), {"uuid": peers[0]["uuid"]})
        return {"changed": not bool(info.get("peers"))}

    def source_image(self, image):
        info = self.rbd_info(image)
        mark, attempt_name = self.rbd_marks(image)
        record = self.rbd_creation(image, "replication-identity")
        require(self.markers.read(mark) == image and record is not None and record["nativeId"] == info["id"], "replication-identity")
        require(self.image_matches(info, image), "replication-identity")
        self.markers.confirm_durable(attempt_name, record)
        return info

    def enable_image(self, index):
        require(self.side == "primary" and self.proved(), "replication-identity")
        image = self.replication["images"][index]
        info = self.source_image(image)
        mirroring = info.get("mirroring", {})
        if mirroring.get("state") != "enabled":
            require(self.replication["mode"] == "image", "replication-identity")
            self.native("rbd", ["mirror", "image", "enable", image["pool"] + "/" + image["name"], "journal"], secret=True)
        return {"changed": mirroring.get("state") != "enabled"}

    def observe_pool(self):
        held = self.proved()
        info = self.mirror()
        require(held or info["mode"] == "disabled", "replication-identity")
        peers = info.get("peers", [])
        if peers:
            require(self.markers.read(self.mark("import-attempt")) == self.intent(), "replication-identity")
        ready = (held and info["mode"] == self.replication["mode"]
                 and (self.side == "primary" or bool(peers) and self.markers.read(self.mark("peer")) is not None))
        return {"owned": held, "ready": ready, "completed": self.markers.read(self.mark("completed")) == self.intent()}

    def observe_image(self, index, proved=False, names=None):
        held = self.markers.read(self.mark("attempt")) is not None if proved else self.proved()
        image = self.replication["images"][index]
        result = {"name": image["name"], "id": "", "globalID": "", "synced": False}
        if self.side == "secondary" and image["name"] not in (self.rbd_names(image["pool"]) if names is None else names):
            return result
        info = self.source_image(image) if self.side == "primary" else self.rbd_info(image)
        require(held or not info.get("mirroring"), "replication-identity")
        if self.side == "secondary":
            require(self.markers.read(self.mark("import-attempt")) == self.intent(), "replication-identity")
        mirror = info.get("mirroring", {})
        if mirror.get("state") != "enabled":
            return result
        require(mirror.get("mode") == "journal" and mirror.get("primary") == (self.side == "primary")
                and self.image_matches(info, image), "replication-identity")
        status = self.native("rbd", ["mirror", "image", "status", "--format", "json", image["pool"] + "/" + image["name"]])
        require(isinstance(status, dict) and status.get("name") == image["name"] and valid_uuid(status.get("global_id")), "native-output")
        require(mirror.get("global_id") == status["global_id"], "replication-identity")
        recorded = self.markers.read(self.image_record(image["name"]))
        identity = {"id": info["id"], "globalID": status["global_id"]}
        require(recorded is None or recorded == identity, "replication-identity")
        result.update({"id": info["id"], "globalID": status["global_id"], "synced": self.side == "primary" or status.get("state") == "up+replaying"})
        return result

    def commit(self, identities):
        """Re-read every native identity and synchronization status before immutable completion records."""
        require(self.proved(), "replication-identity")
        require(isinstance(identities, list) and len(identities) == len(self.replication["images"]), "request")
        result = []
        names = self.rbd_names(self.endpoint["pool"]["name"]) if self.side == "secondary" else None
        for index, identity in enumerate(identities):
            current = self.observe_image(index, proved=True, names=names)
            require(current["synced"] and current == identity, "replication-unavailable")
            result.append(current)
        for entry in result:
            self.markers.write(self.image_record(entry["name"]), {"id": entry["id"], "globalID": entry["globalID"]})
        self.markers.write(self.mark("completed"), self.intent())
        return {"images": result}

    def withdraw(self):
        """Stop mirroring one pool with the vendor commands, each repeated only after its read-back: the peer first, so that the
        peer pool keeps every replica as an ordinary image, then the primary."""
        held = self.proved()
        pool = self.endpoint["pool"]["name"]
        info = self.mirror()
        if not held:
            require(info["mode"] == "disabled" and not info.get("peers"), "replication-identity")
            return {"changed": False}
        changed = False
        if self.side == "secondary":
            peers = info.get("peers", [])
            if peers:
                recorded = self.markers.read(self.mark("peer"))
                require(self.markers.read(self.mark("import-attempt")) == self.intent()
                        and (recorded is None or recorded == {"uuid": peers[0]["uuid"]}), "replication-identity")
                self.native("rbd", ["mirror", "pool", "peer", "remove", pool, peers[0]["uuid"]], text=True)
                require(not self.mirror().get("peers"), "replication-unavailable")
                changed = True
        elif self.replication["mode"] == "image" and info["mode"] != "disabled":
            names = self.rbd_names(pool)
            for image in self.replication["images"]:
                if image["name"] not in names:
                    continue
                state = self.rbd_info(image).get("mirroring", {})
                if state.get("state") == "enabled":
                    require(state.get("mode") == "journal" and state.get("primary") is True, "replication-identity")
                    self.native("rbd", ["mirror", "image", "disable", pool + "/" + image["name"]], text=True)
                    require(self.rbd_info(image).get("mirroring", {}).get("state") != "enabled", "replication-unavailable")
                    changed = True
        if info["mode"] != "disabled":
            self.native("rbd", ["mirror", "pool", "disable", pool], text=True)
            changed = True
        final = self.mirror()
        require(final["mode"] == "disabled" and not final.get("peers"), "replication-unavailable")
        return {"changed": changed}

    def withdraw_credential(self):
        """Remove the two cluster-wide names that this relation's own bootstrap created, and its retained token."""
        require(self.side == "primary" and self.replication.get("final") is True)
        self.proved()
        intent = {key: self.intent()[key] for key in ("object", "owner", "primary", "secondary")}
        credential = journal_key("replication", "credential-attempt", self.replication["object"])
        owned = self.markers.read(credential)
        require(owned is None or owned == intent, "replication-identity")
        if owned is None:
            return {"changed": False}
        changed = False
        for program, read, remove in (("ceph", ["auth", "get", "client.rbd-mirror-peer"], ["auth", "rm", "client.rbd-mirror-peer"]),
                                      ("ceph", ["config-key", "get", "rbd/mirror/peer_client_id"],
                                       ["config-key", "rm", "rbd/mirror/peer_client_id"])):
            if self.native(program, read, secret=True, missing=True) is not None:
                self.native(program, remove, text=True)
                require(self.native(program, read, secret=True, missing=True) is None, "replication-unavailable")
                changed = True
        self.token_custody().remove(intent)
        self.markers.remove(credential, intent)
        return {"changed": changed}

    def retract(self):
        """Delete this relation's ownership records of one pool once its mirror state is read back as disabled; the attempt goes last."""
        self.proved()
        info = self.mirror()
        require(info["mode"] == "disabled" and not info.get("peers"), "replication-identity")
        intent = self.intent()
        for suffix in ("completed", "import-attempt"):
            self.markers.remove(self.mark(suffix), intent)
        recorded = self.markers.read(self.mark("peer"))
        if recorded is not None:
            require(isinstance(recorded, dict) and set(recorded) == {"uuid"} and valid_uuid(recorded["uuid"]), "replication-identity")
            self.markers.remove(self.mark("peer"), recorded)
        for image in self.replication["images"]:
            identity = self.markers.read(self.image_record(image["name"]))
            if identity is not None:
                require(isinstance(identity, dict) and set(identity) == {"id", "globalID"}, "replication-identity")
                self.markers.remove(self.image_record(image["name"]), identity)
        self.markers.remove(self.mark("attempt"), intent)
        return {"changed": True}
