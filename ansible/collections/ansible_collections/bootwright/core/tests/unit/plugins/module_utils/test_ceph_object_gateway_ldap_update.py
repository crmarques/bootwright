"""A held LDAP bind password's in-place update of an object gateway: the stored rgw service compared with the current version and, by keyed
digest only, with the version the gateway's binding pins; cephadm's own re-apply with the current version spliced into the stdin stream;
cephadm's redeploy of every rgw daemon proved by a new container started later than the old one; the keyed mount proof on each rgw host;
and the read-only observation that tells completed, still pinned and partial apart.

The scripted monitor extends the LDAP monitor with `orch ps --service_name rgw.<id> --refresh`, whose rows carry each daemon's container ID
and start time as cephadm's `ceph orch ps --format json` reports them, and `orch redeploy rgw.<id>`, which gives each daemon a new container
started later (cephadm `_create_daemon` and the host's `deploy_daemon`; .agents/knowledge/ibm-ceph-rgw-identity.md).
"""

from __future__ import annotations

import hashlib
import hmac
import json
import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_core, ceph_native, ceph_native_object
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_object_gateway as gateway
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_object_gateway_ldap as ldap
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_object_gateway_sts as sts

native_boundaries = gateway.native_boundaries
served = ldap.served
host_root = ldap.host_root

PINNED = ldap.PASSWORD
CURRENT = "Renewed synthetic bind pass phrase 2026"
KEY = "5a" * 32
SERVICE = "rgw.objects"
PINNED_BIND = ceph_native_object.BIND_VARIABLE + "Pinned"
CURRENT_BIND = ceph_native_object.BIND_VARIABLE + "Current"
PINNED_CA = ceph_native_object.CA_VARIABLE + "Pinned"
CURRENT_CA = ceph_native_object.CA_VARIABLE + "Current"
PINNED_STS = ceph_native_object.STS_VARIABLE + "Pinned"
RENEWED_CA = gateway.pem("CERTIFICATE", b"renewed synthetic directory authority")


def digest(value):
    return hmac.new(bytes.fromhex(KEY), value.encode("utf-8"), hashlib.sha256).hexdigest()


MARKS = (PINNED, CURRENT, KEY, digest(PINNED), digest(CURRENT))


def leaked(value, marks=MARKS):
    if isinstance(value, bytes):
        value = value.decode("utf-8", errors="replace")
    return [mark for mark in marks if mark in value]


def held(request, phase, *, bind=CURRENT, ca=ldap.CA):
    if phase == "gateway_redeploy":
        return {}
    material = {ceph_native_object.UPDATE_KEY: KEY}
    authentication = request["gateway"]["authentication"]
    if "ldap" in authentication:
        material[PINNED_BIND] = digest(PINNED)
        trusted = "trustSecretRef" in authentication["ldap"]
        if trusted:
            material[PINNED_CA] = digest(ldap.CA)
        if phase == "gateway_update_mounts":
            material[CURRENT_BIND] = digest(bind)
            if trusted:
                material[CURRENT_CA] = digest(ca)
            return material
        material["rgwLDAPBindPassword"] = bind
        if trusted:
            material["rgwLDAPCABundle"] = ca
    if "sts" in authentication:
        material.update({PINNED_STS: digest(sts.KEY), "rgwSTSKey": sts.OTHER_KEY})
    material["gatewayCertificate"] = gateway.CERT
    if phase == "gateway_update":
        material["gatewayKey"] = gateway.KEY
    return material


class UpdateMonitor(ldap.LDAPMonitor):
    """The LDAP monitor with cephadm's refreshed daemon rows and its redeploy, which replaces every daemon's container but the kept ones."""

    def __init__(self, request):
        super().__init__(request)
        self.generation, self.kept, self.redeploys = {}, set(), 0

    def rows(self):
        rows = []
        for index, row in enumerate(self.running):
            generation = self.generation.get(row["daemon_id"], 0)
            rows.append(dict(row, container_id="%064x" % (100 * generation + index + 1), started="2026-12-0%dT10:00:00.000000Z" % (generation + 1)))
        return rows

    def run(self, argv, data=b"", timeout=60):
        if "--format" in argv:
            command = tuple(argv[argv.index("--format") + 2:])
            if command[:2] == ("orch", "ps") and len(command) > 2:
                assert command == ("orch", "ps", "--service_name", SERVICE, "--refresh")
                self.log.append(("ceph", command, data))
                return 0, json.dumps(self.rows()).encode()
            if command[:2] == ("orch", "redeploy"):
                assert command == ("orch", "redeploy", SERVICE)
                self.log.append(("ceph", command, data))
                self.mutations.append(("ceph", command))
                self.redeploys += 1
                for row in self.running:
                    if row["daemon_id"] not in self.kept:
                        self.generation[row["daemon_id"]] = self.generation.get(row["daemon_id"], 0) + 1
                        self.reported["client.rgw." + row["daemon_id"]] = {
                            entry["name"]: entry["value"] for entry in self.config if entry["section"] == ldap.SECTION}
                return 0, b""
        code, output = super().run(argv, data, timeout)
        if data and "orch" in argv and "apply" in argv and "sts" in self.request["gateway"]["authentication"]:
            for row in self.config:
                if row["name"] == ceph_native_object.STS_KEY and row["section"] == ldap.SECTION:
                    row["value"] = self.specs[SERVICE]["spec"]["config"][ceph_native_object.STS_KEY]
        return code, output


def deployed(tmp_path, request=None):
    """Apply the gateway with the pinned credentials and start two RGW daemons."""
    request = request or ldap.ldap_request()
    markers = gateway.markers_for(tmp_path, request)
    monitor = gateway.images_held(UpdateMonitor(request))
    apply = sts.apply_sts if "sts" in request["gateway"]["authentication"] else ldap.apply_ldap
    apply(monitor, markers)
    monitor.deploy()
    monitor.mutations.clear()
    monitor.log.clear()
    return markers, monitor


def update_worker(monitor, markers, phase, **values):
    native = gateway.worker(monitor, markers)
    native.tls = ceph_native_object.material(monitor.request, phase, held(monitor.request, phase, **values))
    return native


def stored_bind(monitor):
    return monitor.specs[SERVICE]["custom_configs"][0]["content"]


def test_gateway_update_places_the_new_bind_password_and_proves_each_daemon_restarted(tmp_path):
    markers, monitor = deployed(tmp_path)
    assert stored_bind(monitor) == PINNED
    assert update_worker(monitor, markers, "gateway_update").gateway_update() == {"changed": True, "restart": False}
    applies = [data for tool, command, data in monitor.log if command[:2] == ("orch", "apply")]
    stream = json.loads(applies[-1])
    assert stored_bind(monitor) == CURRENT and stream["custom_configs"][0]["content"] == CURRENT and stream["custom_configs"][2]["content"] == ldap.CA
    assert stream["spec"]["ssl_cert"] == gateway.CERT and stream["spec"]["config"] == ldap.options()
    assert monitor.mutations == [("ceph", ("orch", "apply", "-i", "-"))]
    assert update_worker(monitor, markers, "gateway_redeploy").gateway_redeploy() == {"changed": True}
    assert monitor.redeploys == 1 and all(generation == 1 for generation in monitor.generation.values()) and len(monitor.generation) == 2
    assert update_worker(monitor, markers, "gateway_update_read").gateway_update_read() == {"changed": False, "stored": "current", "runtime": "both"}
    for name in ("service~attempt~rgw.objects.json", "service~complete~rgw.objects.json"):
        assert markers.read(name)["service"]["custom_configs"][0]["content"] == "bootwright-bound:/custom_configs/0/content"


def test_gateway_update_redeploys_and_proves_a_new_container_per_daemon(tmp_path):
    markers, monitor = deployed(tmp_path)
    update_worker(monitor, markers, "gateway_update").gateway_update()
    native = update_worker(monitor, markers, "gateway_redeploy")
    polls = []
    real = native.rgw_daemons
    native.rgw_daemons = lambda: polls.append(1) or real()
    assert native.gateway_redeploy() == {"changed": True}
    redeploys = [command for unused, command, unused_data in monitor.log if command[:2] == ("orch", "redeploy")]
    assert len(polls) == 2 and redeploys == [("orch", "redeploy", SERVICE)]


def test_gateway_update_reads_unknown_when_a_daemon_keeps_its_container(tmp_path):
    markers, monitor = deployed(tmp_path)
    update_worker(monitor, markers, "gateway_update").gateway_update()
    monitor.kept = {monitor.running[1]["daemon_id"]}
    with pytest.raises(ceph_native.NativeFailure, match="^native-timeout$") as caught:
        update_worker(monitor, markers, "gateway_redeploy").gateway_redeploy()
    assert caught.value.native_error["cause"] == "rgw.objects redeploy: 1 of 2 daemons replaced"
    assert ceph_core.refusal(caught.value, ceph_core.CLUSTER_REASONS)[0] != "object-auth-credential"
    monitor.kept = set()
    assert update_worker(monitor, markers, "gateway_redeploy").gateway_redeploy() == {"changed": True}
    transport = UpdateTransport(monitor.request, stored="current", rounds=[mounted(current=("node-1",))])
    result = ceph_core.execute(monitor.request, "observe_update", "d" * 64, transport)
    assert result["evidence"]["state"] == "partial" and result["changed"] is False


@pytest.mark.parametrize("value", [ldap.OTHER_PASSWORD, ""])
def test_gateway_update_refuses_a_stored_leaf_that_is_neither_old_nor_new(tmp_path, value):
    markers, monitor = deployed(tmp_path)
    monitor.specs[SERVICE]["custom_configs"][0]["content"] = value
    for phase in ("gateway_update", "gateway_update_read"):
        failure = "object-auth-credential" if value else "foreign-service"
        with pytest.raises(ceph_native.Refusal, match="^" + failure + "$") as caught:
            getattr(update_worker(monitor, markers, phase), phase)()
        assert not leaked(json.dumps(getattr(caught.value, "native_error", None)), MARKS + (ldap.OTHER_PASSWORD,))
    assert monitor.mutations == [] and monitor.redeploys == 0


def test_gateway_update_skips_the_write_when_the_new_leaf_is_already_stored(tmp_path):
    markers, monitor = deployed(tmp_path)
    update_worker(monitor, markers, "gateway_update").gateway_update()
    monitor.mutations.clear()
    assert update_worker(monitor, markers, "gateway_update").gateway_update() == {"changed": False, "restart": False}
    assert monitor.mutations == []
    transport = UpdateTransport(monitor.request, write=False, rounds=[mounted(current=("node-1", "node-2"))])
    result = ceph_core.execute(monitor.request, "update", "d" * 64, transport, now=lambda: 0, pause=lambda seconds: None)
    assert result["changed"] is False and result["evidence"]["state"] == "completed"
    assert "gateway_redeploy" not in [phase for unused, phase in transport.calls]
    transport = UpdateTransport(monitor.request, write=False, rounds=[mounted(pinned=("node-1", "node-2")), mounted(current=("node-1", "node-2"))])
    result = ceph_core.execute(monitor.request, "update", "d" * 64, transport, now=lambda: 0, pause=lambda seconds: None)
    assert result["changed"] is True and ("node-1", "gateway_redeploy") in transport.calls


def test_gateway_update_never_logs_or_records_the_leaf(tmp_path, monkeypatch):
    contained = []
    monkeypatch.setattr(gateway.ceph_host_runtime.HostRuntime, "contained",
                        lambda self, image, user, script, arguments=(), **options: contained.append(arguments) or json.loads(arguments[0]))
    markers, monitor = deployed(tmp_path)
    update_worker(monitor, markers, "gateway_update").gateway_update()
    update_worker(monitor, markers, "gateway_redeploy").gateway_redeploy()
    update_worker(monitor, markers, "gateway_update_read").gateway_update_read()
    assert not any(leaked(" ".join(command)) for unused, command, unused_data in monitor.log)
    assert not any(leaked(" ".join(arguments)) for arguments in contained)
    streams = [data for unused, command, data in monitor.log if data]
    assert len(streams) == 1 and leaked(streams[0]) == [CURRENT]
    for root, unused, files in os.walk(str(tmp_path)):
        for name in files:
            with open(os.path.join(root, name), "rb") as handle:
                assert not leaked(handle.read()), name
    transport = UpdateTransport(monitor.request, rounds=[mounted(current=("node-1", "node-2"))])
    result = ceph_core.execute(monitor.request, "update", "d" * 64, transport, now=lambda: 0, pause=lambda seconds: None)
    assert not leaked(json.dumps(result))
    assert set(result["evidence"]) == {"version", "request", "owner", "fsid", "gateway", "state", "daemons"}
    sent = transport.private["gateway_update"]
    assert sent[PINNED_BIND] == digest(PINNED) and PINNED not in json.dumps(transport.private)
    assert transport.private["gateway_update_mounts"] == held(monitor.request, "gateway_update_mounts")


def test_update_material_is_admitted_only_to_its_phases():
    request = ldap.ldap_request()
    for phase in ("gateway_update", "gateway_update_read", "gateway_update_mounts"):
        assert ceph_native_object.material(request, phase, held(request, phase)) == held(request, phase)
    refused = [("gateway_update", dict(held(request, "gateway_update"), **{PINNED_BIND: PINNED})),
               ("gateway_update", {key: value for key, value in held(request, "gateway_update").items() if key != ceph_native_object.UPDATE_KEY}),
               ("gateway_update_read", held(request, "gateway_update")),
               ("gateway_update_mounts", dict(held(request, "gateway_update_mounts"), rgwLDAPBindPassword=CURRENT)),
               ("gateway_service", dict(ldap.held(request, "gateway_service"), **{ceph_native_object.UPDATE_KEY: KEY})),
               ("observe", dict(ldap.held(request, "observe"), **{PINNED_BIND: digest(PINNED)}))]
    for phase, private in refused:
        with pytest.raises(ceph_native.Refusal, match="^material$"):
            ceph_native_object.material(request, phase, private)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.execute(gateway.gateway_request(), "update", "d" * 64, UpdateTransport(gateway.gateway_request()))


@pytest.mark.parametrize("stored, rounds, ready, state", [
    ("current", {"current": ("node-1", "node-2")}, True, "completed"),
    ("current", {"current": ("node-1", "node-2")}, False, "partial"),
    ("pinned", {"pinned": ("node-1", "node-2")}, True, "pinned"),
    ("pinned", {"pinned": ("node-1",), "current": ("node-2",)}, True, "partial"),
    ("current", {"pinned": ("node-1", "node-2")}, True, "partial"),
])
def test_the_update_observation_reads_completed_pinned_or_partial(stored, rounds, ready, state):
    request = ldap.ldap_request()
    transport = UpdateTransport(request, stored=stored, rounds=[mounted(**rounds)], ready_after=1 if ready else 99)
    result = ceph_core.execute(request, "observe_update", "d" * 64, transport)
    assert result == {"changed": False, "evidence": ceph_core.update_evidence(request, "d" * 64, state)}
    assert not any(phase in ("gateway_update", "gateway_redeploy") for unused, phase in transport.calls)
    assert transport.private["gateway_update_read"] == held(request, "gateway_update_read")


def test_the_keyed_mount_round_tells_the_current_and_the_pinned_bind_file_apart(host_root):
    request = ldap.ldap_request()
    paths, inspected = ldap.host_files(host_root)

    def counted():
        native = ceph_native_object.ObjectWorker(request, "node-1", run=ldap.HostMonitor(request, [("running", inspected)]).run)
        native.tls = ceph_native_object.material(request, "gateway_update_mounts", held(request, "gateway_update_mounts"))
        return native.gateway_update_mounts()

    assert counted() == {"changed": False, "daemons": 1, "current": 0, "pinned": 1}
    for value, want in ((CURRENT, {"current": 1, "pinned": 0}), (ldap.OTHER_PASSWORD, {"current": 0, "pinned": 0})):
        with open(paths["rgw-ldap-bind"], "w", encoding="utf-8") as handle:
            handle.write(value)
        os.utime(paths["rgw-ldap-bind"], ns=(1764000000 * 10 ** 9, 1764000000 * 10 ** 9))
        assert counted() == dict(want, changed=False, daemons=1)
    assert not leaked(json.dumps(counted()))


class UpdateTransport(gateway.Transport):
    """The controller's view of an update: each bootstrap phase's answer, and each rgw host's keyed mount round in turn."""

    def __init__(self, request, stored="pinned", runtime="both", write=True, restart=False, rounds=(), ready_after=1):
        super().__init__(request, ready_after=ready_after, observed={
            "endpoint": {"certificateSHA256": gateway.LEAF_SHA256, "reachable": True}, "resource": {"id": "00000000-0000-0000-0000-000000000007",
                                                                                                    "path": gateway.ENDPOINT}})
        self.stored, self.runtime, self.write, self.restart = stored, runtime, write, restart
        self.rounds, self.private = list(rounds), {}

    def call(self, host, phase, private=None, *, timeout=None):
        if phase == "gateway_update_mounts":
            self.calls.append((host["name"], phase))
            self.private[phase] = private
            index = min((sum(call[1] == phase for call in self.calls) - 1) // len(gateway.HOSTS), len(self.rounds) - 1)
            return self.rounds[index][host["name"]]
        if phase in ("gateway_update", "gateway_update_read", "gateway_redeploy"):
            self.sequence.append(phase)
            self.calls.append((host["name"], phase))
            self.private[phase] = private
            if phase == "gateway_redeploy" and "sts" in self.request["gateway"]["authentication"]:
                self.runtime = "current"
            return {"gateway_update": {"changed": self.write, "restart": self.restart},
                    "gateway_update_read": {"changed": False, "stored": self.stored, "runtime": self.runtime},
                    "gateway_redeploy": {"changed": True}}[phase]
        return super().call(host, phase, private if phase == "registry_refresh" else None, timeout=timeout)

    def gateway_material(self, key):
        return {"gatewayCertificate": gateway.CERT, "gatewayKey": gateway.KEY} if key else {"gatewayCertificate": gateway.CERT}

    def gateway_update_material(self):
        return {key: value for key, value in held(self.request, "gateway_update_read").items() if key != "gatewayCertificate"}


def mounted(current=(), pinned=()):
    return {host: {"changed": False, "daemons": int(host in ("node-1", "node-2")), "current": int(host in current), "pinned": int(host in pinned)}
            for host in gateway.HOSTS}


def test_gateway_refreshes_registry_before_any_authentication_update():
    request = ldap.ldap_request()
    transport = UpdateTransport(request, rounds=(mounted(current=("node-1", "node-2")),))
    applied = ceph_core.execute(request, "update", "d" * 64, transport, now=lambda: 0, pause=lambda seconds: None)
    assert applied["evidence"]["state"] == "completed"
    assert sorted(transport.refreshes) == [(host, transport.registry_material()) for host in sorted(gateway.HOSTS)]
    first_update = transport.sequence.index("gateway_update")
    assert transport.sequence[:first_update].count("registry_refresh") == len(gateway.HOSTS)
    checked = UpdateTransport(request, stored="current", rounds=(mounted(current=("node-1", "node-2")),))
    assert ceph_core.execute(request, "observe_update", "d" * 64, checked)["evidence"]["state"] == "completed"
    assert not checked.refreshes


def test_ca_only_update_proves_the_new_mounted_bundle(tmp_path, host_root):
    markers, monitor = deployed(tmp_path)
    values = {"bind": PINNED, "ca": RENEWED_CA}
    assert update_worker(monitor, markers, "gateway_update", **values).gateway_update() == {"changed": True, "restart": False}
    document = monitor.specs[SERVICE]
    assert document["custom_configs"][0]["content"] == PINNED
    assert document["custom_configs"][2]["content"] == RENEWED_CA
    paths, inspected = ldap.host_files(host_root)
    host = ceph_native_object.ObjectWorker(monitor.request, "node-1", run=ldap.HostMonitor(monitor.request, [("running", inspected)]).run)
    host.tls = ceph_native_object.material(monitor.request, "gateway_update_mounts", held(monitor.request, "gateway_update_mounts", **values))
    assert host.gateway_update_mounts() == {"changed": False, "daemons": 1, "current": 0, "pinned": 1}
    bundle = paths["rgw-ldap-ca.pem"]
    with open(bundle, "w", encoding="utf-8") as handle:
        handle.write(RENEWED_CA)
    os.utime(bundle, ns=(1764000000 * 10 ** 9, 1764000000 * 10 ** 9))
    assert host.gateway_update_mounts() == {"changed": False, "daemons": 1, "current": 1, "pinned": 0}


def test_sts_update_continues_forward_when_only_the_service_and_config_changed(tmp_path):
    markers, monitor = deployed(tmp_path, sts.sts_request())

    def read():
        return update_worker(monitor, markers, "gateway_update_read").gateway_update_read()

    def write():
        return update_worker(monitor, markers, "gateway_update").gateway_update()

    assert read() == {"changed": False, "stored": "pinned", "runtime": "pinned"}
    assert write() == {"changed": True, "restart": True}
    assert read() == {"changed": False, "stored": "current", "runtime": "partial"}
    assert write() == {"changed": False, "restart": True}
    assert update_worker(monitor, markers, "gateway_redeploy").gateway_redeploy() == {"changed": True}
    assert read() == {"changed": False, "stored": "current", "runtime": "current"}
    assert write() == {"changed": False, "restart": False}
    assert [command[:2] for unused, command in monitor.mutations] == [("orch", "apply"), ("orch", "redeploy")]
    assert not any(sts.leaked(" ".join(command)) for unused, command, data in monitor.log)
    sts.no_key_on_disk(tmp_path)


def test_sts_update_refuses_foreign_runtime_key_before_effect(tmp_path):
    markers, monitor = deployed(tmp_path, sts.sts_request())
    foreign = "ForeignStsKey012"
    monitor.reported["client.rgw." + monitor.running[0]["daemon_id"]][ceph_native_object.STS_KEY] = foreign
    with pytest.raises(ceph_native.NativeFailure, match="^object-auth-config$") as caught:
        update_worker(monitor, markers, "gateway_update").gateway_update()
    diagnostic = json.dumps(caught.value.native_error)
    assert foreign not in diagnostic and not sts.leaked(diagnostic) and monitor.mutations == []


def test_sts_continuation_redeploys_when_the_stored_key_needs_no_rewrite():
    request = sts.sts_request()
    transport = UpdateTransport(request, stored="current", runtime="partial", write=False, restart=True)
    observed = ceph_core.execute(request, "observe_update", "d" * 64, transport)
    assert observed["evidence"]["state"] == "partial"
    assert transport.calls == [("node-1", "gateway_update_read")]
    result = ceph_core.execute(request, "update", "d" * 64, transport, now=lambda: 0, pause=lambda seconds: None)
    assert result["changed"] and result["evidence"]["state"] == "completed"
    phases = [phase for unused, phase in transport.calls]
    assert "gateway_redeploy" in phases and "gateway_update_mounts" not in phases
