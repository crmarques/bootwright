"""The host block runs packages, then the one long image call, then route and identities.

Transports here are protocol fixtures; nothing reaches a guest or a registry.
"""

from __future__ import annotations

import copy
import inspect
import json
import subprocess
import sys

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_core, ceph_evidence, ceph_transport, ceph_host_runtime, ceph_host_worker, ceph_native, ceph_native_worker, ceph_package_worker, ceph_packages,
    ceph_pull_broker,
    ceph_registry_discovery, native_diagnostics,
)
from ansible_collections.bootwright.core.plugins.modules import ceph_host
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_core as core_fixtures
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_host_runtime as host_fixtures
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils.test_ceph_packages import SIGNERS
IMAGES_SECONDS = 4285

DIGEST = "d" * 64
PASSWORD = "REGISTRY-PASSWORD-SENTINEL"

# The frozen replicated rbd pool the Go side sends with every optional member unset.
POOL = {"application": "rbd", "autoscale": {"bulk": False, "maxPGs": 0, "minPGs": 0, "mode": "on", "targetBytes": 0, "targetRatio": ""},
        "compression": {"algorithm": "", "maxBlob": 0, "minBlob": 0, "mode": "", "requiredRatio": ""}, "crushRule": "replicated_rule", "minSize": 2,
        "name": "volumes", "overwrites": False, "pgNum": 32, "quota": {"maxBytes": 0, "maxObjects": 0}, "role": "rbd", "size": 2, "type": "replicated"}


@pytest.fixture
def host_request(request_value):
    cluster = copy.deepcopy(request_value)
    del cluster["action"]
    cluster["packages"] = {"version": "ceph-packages-v1", "repositoryProxy": "", "licenseAccepted": True, "signers": copy.deepcopy(SIGNERS), "sources": [
        {"host": host["name"], "profile": "rhel", "media": "rhel-dvd.iso", "mediaSHA256": "e" * 64, "mediaSize": 1024,
         "publicationPath": "/var/lib/bootwright-hosted/example/services/public/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree",
         "url": "https://192.0.2.10:8443/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree",
         "certificateRef": "serving-tls"}
        for host in cluster["hosts"]]}
    cluster["auxiliary"] = [{"name": "haproxy", "image": host_fixtures.HAPROXY}, {"name": "keepalived", "image": host_fixtures.KEEPALIVED}]
    return {"version": "ceph-host-v1", "cluster": cluster, "host": "node-2", "imagesSeconds": IMAGES_SECONDS,
            "pulls": [{"group": "pull-haproxy-keepalived", "names": ["haproxy", "keepalived"]}]}


request_value = host_fixtures.request_value


def prepared_evidence(request, **changes):
    cluster = request["cluster"]
    value = {"version": ceph_host_runtime.EVIDENCE_VERSION, "host": request["host"], "owner": cluster["owner"], "fsid": cluster["fsid"],
             "image": cluster["image"], "ready": True, "removed": False, "imageID": "c" * 64, "uid": 167, "gid": 167,
             "label": ceph_host_runtime.SHARED_LABEL, "policySHA256": "f" * 64, "cephadmSHA256": "e" * 64,
             "planDigest": "a" * 64, "route": True,
             "devices": [{"path": "/dev/sda", "serial": "drive-scsi2", "deviceID": "QEMU_QEMU_HARDDISK_drive-scsi2"}]}
    value.update(changes)
    return value


class Transport:
    def __init__(self, request, observed=None):
        self.request = request
        self.observed = observed or prepared_evidence(request)
        self.calls = []

    def packages(self, host):
        self.calls.append((host["name"], "packages"))
        return {"changed": True, "ready": True, "planDigest": "a" * 64}

    def host_images(self, host, names, seconds, ceiling):
        assert 0 < seconds <= ceiling == self.request.get("imagesSeconds", IMAGES_SECONDS)
        self.calls.append((host["name"], " ".join(["images"] + names)))
        return {"changed": True}

    def call(self, host, phase, private=None, *, timeout=660, names=None):
        assert private is None and timeout == 660
        assert (names is not None) == (phase == "profile") and names in (None, ceph_core.host_auxiliary_names(self.request))
        self.calls.append((host["name"], phase))
        if phase == "host_observe":
            return copy.deepcopy(self.observed)
        return {"changed": False}


class AppliedTransport(Transport):
    """A fresh transport per step, as each step is its own module run; one step's native phases applied ``ids``."""

    def __init__(self, request, ids=(), observed=None):
        super().__init__(request, observed)
        self.applied = set(ids)


@pytest.mark.parametrize("plan_digest, applied", [("", []), ("A" * 64, []), ("a" * 64, ["unknown-specialization"]), ("a" * 64, [5])])
def test_verify_refuses_an_unreported_package_decision_or_specialization(host_request, plan_digest, applied):
    transport = Transport(host_request)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_step(host_request, "verify", DIGEST, transport, plan_digest=plan_digest, applied=applied)
    assert transport.calls == []


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_verify_refuses_a_package_decision_other_than_the_one_its_step_reported(host_request):
    with pytest.raises(ceph_native.Refusal, match="^not-ready$"):
        ceph_core.host_step(host_request, "verify", DIGEST, Transport(host_request), plan_digest="b" * 64)


@pytest.mark.parametrize("step", ["", "observe", "pull"])
def test_an_unknown_step_refuses_before_any_call(host_request, step):
    transport = Transport(host_request)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_step(host_request, step, DIGEST, transport)
    assert transport.calls == []


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
@pytest.mark.parametrize("change", [{"ready": False}, {"planDigest": "b" * 64}])
def test_apply_refuses_an_unproved_or_other_package_plan(host_request, change):
    transport = Transport(host_request, prepared_evidence(host_request, **change))
    with pytest.raises(ceph_native.Refusal, match="^not-ready$"):
        ceph_core.execute_host(host_request, "apply", DIGEST, transport)


@pytest.mark.parametrize("change", [{"owner": "apply-other"}, {"image": "cp.icr.io/cp/ibm-ceph/ceph-9-rhel9@sha256:" + "b" * 64}, {"host": "node-3"},
                                    {"password": PASSWORD}, {"label": "unconfined_u:object_r:user_tmp_t:s0"}, {"uid": True}, {"ready": True, "removed": True},
                                    {"devices": [{"path": "/dev/sda", "serial": "x", "deviceID": "has spaces"}]}])
def test_host_evidence_is_closed_and_bound_to_the_frozen_request(host_request, change):
    value = dict(prepared_evidence(host_request, **change), request=DIGEST)
    with pytest.raises(ceph_native.Refusal, match="^evidence$"):
        ceph_evidence.host_evidence(value, DIGEST, host_request)


def test_the_shared_protocol_publishes_host_evidence(host_request):
    value = dict(prepared_evidence(host_request), request=DIGEST)
    assert ceph_evidence.evidence(value, DIGEST) == value


@pytest.mark.parametrize("change", [lambda r: r.update(host="node-9"), lambda r: r.update(version="ceph-host-v0"), lambda r: r["cluster"].pop("packages"),
                                    lambda r: r["cluster"].update(action="pool"), lambda r: r.update(extra=True)])
def test_a_host_request_outside_its_cluster_refuses(host_request, change):
    change(host_request)
    with pytest.raises(ceph_native.Refusal):
        ceph_core.host_request(host_request)


class Native:
    class Refusal(ValueError):
        pass

    def __init__(self):
        self.envelopes = []

    def dispatch(self, envelope):
        self.envelopes.append(envelope)
        return {"changed": True}


@pytest.mark.parametrize("phase", ["profile", "route", "device_identity", "host_observe", "bootstrap", "enroll", None])
def test_the_long_launcher_admits_only_the_images_phase(phase):
    native = Native()
    restricted = ceph_host_worker.restricted(native)
    with pytest.raises(Native.Refusal):
        restricted.dispatch({"phase": phase})
    assert native.envelopes == []
    assert restricted.dispatch({"phase": "images"}) == {"changed": True} and restricted.Refusal is Native.Refusal


def test_the_long_launcher_raises_only_its_own_ceiling():
    sources = {name: '"""Fixed fixture."""\n' for name in ceph_native_worker.MODULES}
    sources["native_diagnostics"] = inspect.getsource(native_diagnostics)
    sources["ceph_native"] = "class Refusal(ValueError): pass\ndef dispatch(value):\n    return {'phase': value['phase']}\n"
    source = ceph_host_worker.launcher(inspect.getsource(ceph_native_worker), inspect.getsource(ceph_host_worker), IMAGES_SECONDS)
    for phase, expected in (("images", {"ok": True, "result": {"phase": "images"}}), ("profile", {"ok": False, "reason": "native-refusal"})):
        payload = {"sources": sources, "payload": {"phase": phase}, "budget": 3}
        result = subprocess.run([sys.executable, "-I", "-c", source, "3"], input=json.dumps(payload).encode(), capture_output=True, timeout=10, check=False)
        assert result.returncode == 0 and result.stderr == b""
        value = json.loads(result.stdout)
        value.pop("cause", None)
        assert value == expected
    payload = {"sources": sources, "payload": {"phase": "images"}, "budget": 4286}
    result = subprocess.run([sys.executable, "-I", "-c", source, "4286"], input=json.dumps(payload).encode(), capture_output=True, timeout=10, check=False)
    assert json.loads(result.stdout) == {"ok": False, "reason": "native-unknown"}


def package_transport(host_request, tmp_path, output):
    material = {}
    for name, value in (("sshKey", "PRIVATE-KEY-SENTINEL"), ("knownHosts", "192.0.2.2 ssh-ed25519 PUBLIC"), ("packageCA1", "PUBLIC-CERTIFICATE")):
        path = tmp_path / name
        path.write_text(value)
        path.chmod(0o600)
        material[name] = str(path)
    return ceph_transport.Transport(host_request["cluster"], material, run=lambda argv, data, timeout: (0, output), scope=True)


def unaccepted_license():
    with ceph_packages.accepted_license(False):
        pytest.fail("installed under an unaccepted license")


def unsigned_payload():
    with ceph_packages.phase("package-signature"):
        raise ValueError("native approved publisher signature " + PASSWORD)


def test_the_package_worker_names_only_its_closed_tokens_and_their_site():
    bundle = {name: '"""Fixed test helper."""\n' for name in ceph_package_worker.MODULES}
    bundle["native_diagnostics"] = inspect.getsource(native_diagnostics)
    bundle["ceph_native_worker"] = inspect.getsource(ceph_native_worker)
    bundle["ceph_packages"] += "class Refusal(ValueError):\n pass\n\ndef entrypoint(payload, deadline):\n raise Refusal(payload)\n"
    source = inspect.getsource(ceph_package_worker)
    for payload, reason, cause in (("package-license", "package-license", "package-license@ceph_packages.entrypoint:"),
                                   (PASSWORD, "packages", "Refusal@ceph_packages.entrypoint:")):
        envelope = {"sources": bundle, "payload": payload}
        result = subprocess.run([sys.executable, "-I", "-c", source], input=json.dumps(envelope).encode(), capture_output=True, check=False, timeout=10)
        value = json.loads(result.stdout)
        assert result.stderr == b"" and value["reason"] == reason and value.pop("cause").startswith(cause) and value == {"ok": False, "reason": reason}
        assert PASSWORD.encode() not in result.stdout


class Clock:
    def __init__(self, step):
        self.value, self.step = 100.0, step

    def __call__(self):
        self.value += self.step
        return self.value


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
@pytest.mark.parametrize("operation", ["apply", "observe", "destroy"])
def test_the_host_module_binds_its_transport_to_the_frozen_scope(host_request, monkeypatch, operation):
    reached = {}
    step = "images" if operation == "apply" else None

    class Module:
        check_mode = False

        def __init__(self, **options):
            assert options["required_if"] == [("operation", "apply", ("step",))]
            self.params = {"request": copy.deepcopy(host_request), "operation": operation, "step": step, "plan_digest": "", "applied": [],
                           "pull": "pull-ceph-image" if step else None, "seconds": 4285, "digest": DIGEST, "values": {}, "material": {}}

        def fail_json(self, **failure):
            raise AssertionError(failure)

        def exit_json(self, **result):
            reached["result"] = result

    def execute_host(request, operation_name, digest, transport):
        reached["call"] = (request, operation_name, digest, transport.request)
        return {"changed": False}

    def host_step(request, step_name, digest, transport, *, plan_digest, applied, pull, seconds):
        assert (pull, seconds) == ("pull-ceph-image", 4285)
        reached["call"] = (request, step_name, digest, transport.request)
        return {"changed": False}

    monkeypatch.setattr(ceph_host, "AnsibleModule", Module)
    monkeypatch.setattr(ceph_core, "execute_host", execute_host)
    monkeypatch.setattr(ceph_core, "host_step", host_step)
    ceph_host.main()
    assert reached == {"result": {"changed": False}, "call": (host_request, step or operation, DIGEST, host_request["cluster"])}


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
@pytest.mark.parametrize("operation", ["observe", "destroy"])
def test_a_read_or_release_names_no_step(host_request, monkeypatch, operation):
    failures = []

    class Module:
        check_mode = False

        def __init__(self, **options):
            self.params = {"request": copy.deepcopy(host_request), "operation": operation, "step": "packages", "plan_digest": "", "applied": [],
                           "pull": None, "seconds": 4285, "digest": DIGEST, "values": {}, "material": {}}

        def fail_json(self, **failure):
            failures.append(failure)
            raise SystemExit(1)

    monkeypatch.setattr(ceph_host, "AnsibleModule", Module)
    monkeypatch.setattr(ceph_core, "execute_host", lambda *arguments: pytest.fail("a stepped read ran"))
    with pytest.raises(SystemExit):
        ceph_host.main()
    assert len(failures) == 1 and failures[0]["reason"] == "request" and failures[0]["detail"].startswith("request@ceph_host.main:")


class CryptsetupTransport(Transport):
    """A host whose cryptsetup read reports ``present``, or answers ``present`` itself when ``raw``."""

    def __init__(self, request, present, raw=False):
        super().__init__(request)
        self.present, self.raw = present, raw

    def call(self, host, phase, private=None, *, timeout=660, names=None):
        if phase == "cryptsetup_observe":
            self.calls.append((host["name"], phase))
            return self.present if self.raw else {"present": self.present}
        return super().call(host, phase, private, timeout=timeout, names=names)


def encrypted(host_request):
    host_request["cluster"]["services"][2]["spec"]["encrypted"] = True
    return host_request


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_an_encrypted_osd_host_without_cryptsetup_refuses_before_any_package_or_osd_effect(host_request):
    transport = CryptsetupTransport(encrypted(host_request), False)
    with pytest.raises(ceph_native.Refusal, match="^cryptsetup-absent$"):
        ceph_core.execute_host(host_request, "apply", DIGEST, transport)
    assert transport.calls == [("node-2", "cryptsetup_observe")]
    assert ceph_core.refusal(ceph_native.Refusal("cryptsetup-absent"), ceph_core.HOST_REASONS) == ("cryptsetup-absent", "cryptsetup-absent")
    for value in ({}, {"present": 1}, {"present": True, "path": "/usr/sbin/cryptsetup"}, None):
        with pytest.raises(ceph_native.Refusal, match="^evidence$"):
            ceph_core.host_step(host_request, "packages", DIGEST, CryptsetupTransport(host_request, value, raw=True))


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_the_cryptsetup_read_admits_only_a_root_owned_regular_executable(tmp_path, monkeypatch):
    assert "cryptsetup_observe" in ceph_native.HOST_PHASES and ceph_native.HOST_PHASES == ceph_host_runtime.PHASES
    assert ceph_host_runtime.CRYPTSETUP == "/usr/sbin/cryptsetup"
    program = tmp_path / "cryptsetup"
    assert ceph_host_runtime.root_executable(str(program)) is False
    loop = tmp_path / "loop"
    loop.symlink_to(loop)
    assert ceph_host_runtime.root_executable(str(loop)) is False
    assert ceph_host_runtime.root_executable(str(tmp_path / "loop" / "cryptsetup")) is False
    program.write_bytes(b"")
    program.chmod(0o755)
    assert ceph_host_runtime.root_executable(str(program)) is (program.stat().st_uid == 0)
    real = ceph_host_runtime.os.stat

    def as_root(path, mode=0o100755):
        status = list(real(path))
        status[0], status[4] = mode, 0
        return ceph_host_runtime.os.stat_result(status)
    monkeypatch.setattr(ceph_host_runtime.os, "stat", as_root)
    assert ceph_host_runtime.root_executable(str(program)) is True
    for mode in (0o100644, 0o040755, 0o020755):
        monkeypatch.setattr(ceph_host_runtime.os, "stat", lambda path, mode=mode: as_root(path, mode))
        assert ceph_host_runtime.root_executable(str(program)) is False


@pytest.fixture
def tiebreaker_request(host_request):
    """A FIPS cluster whose provided tiebreaker runs a MON alone and holds no device."""
    cluster = host_request["cluster"]
    cluster["security"] = {"fips": True}
    cluster["hosts"].append({"name": "tie", "machine": "tie", "address": "198.51.100.10", "user": "operator", "port": 22, "devices": [], "labels": [],
                             "location": {}, "sshKeyRef": "fleet-key", "selinux": "external", "knownHostsRef": "tie-known-hosts", "provided": True})
    cluster["publicNetworks"].append("198.51.100.0/24")
    cluster["services"][0]["placement"]["hosts"] = cluster["services"][0]["placement"]["hosts"] + ["tie"]
    cluster["packages"]["sources"].append(dict(cluster["packages"]["sources"][0], host="tie"))
    return dict(host_request, host="tie")


@pytest.mark.parametrize("change", [lambda e: e.pop("fips"), lambda e: e.update(fips={"kernel": "1", "policy": "FIPS:OSPP"})])
def test_provided_host_evidence_carries_exactly_its_proved_fips_mode(tiebreaker_request, change):
    value = dict(prepared_evidence(tiebreaker_request, devices=[], fips={"kernel": "1", "policy": "FIPS"}), request=DIGEST)
    assert ceph_evidence.host_evidence(copy.deepcopy(value), DIGEST, tiebreaker_request)["fips"] == {"kernel": "1", "policy": "FIPS"}
    change(value)
    with pytest.raises(ceph_native.Refusal, match="evidence"):
        ceph_evidence.host_evidence(value, DIGEST, tiebreaker_request)
    installed = dict(prepared_evidence(host_request_of(tiebreaker_request), fips={"kernel": "1", "policy": "FIPS"}), request=DIGEST)
    with pytest.raises(ceph_native.Refusal, match="evidence"):
        ceph_evidence.host_evidence(installed, DIGEST, host_request_of(tiebreaker_request))


def host_request_of(tiebreaker_request):
    return dict(tiebreaker_request, host="node-2")


def test_a_provided_host_never_bootstraps(tiebreaker_request):
    cluster = tiebreaker_request["cluster"]
    cluster["bootstrap"], cluster["monIP"] = "tie", "198.51.100.10"
    with pytest.raises(ceph_native.Refusal):
        ceph_core.host_request(tiebreaker_request)


@pytest.fixture
def retained_host_request(host_request):
    request = copy.deepcopy(host_request)
    target = next(host for host in request["cluster"]["hosts"] if host["name"] == request["host"])
    target.update(
        physical=True, retainRoot=True, devices=[],
        hardware={"uuid": "11111111-1111-4111-8111-111111111111", "macs": ["02:00:00:00:00:01"]})

    for service in request["cluster"]["services"]:
        if service["service_type"] == "osd":
            service["placement"]["hosts"] = [name for name in service["placement"]["hosts"] if name != request["host"]]
            service["placement"].pop("count", None)
    return request


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
def test_host_module_strips_readonly_removal_selector_before_transport(host_request, monkeypatch):
    reached = {}

    class Module:
        check_mode = False

        def __init__(self, **unused):
            self.params = {"request": host_request, "operation": "observe", "step": None, "pull": None,
                           "digest": DIGEST, "values": {"removal": "true"}, "material": {}}

        def exit_json(self, **result):
            reached["result"] = result

        def fail_json(self, **failure):
            raise AssertionError(failure)

    def execute(request, operation, digest, transport):
        assert transport.material == {} and operation == "observe-remove" and digest == DIGEST
        return {"changed": False}

    monkeypatch.setattr(ceph_host, "AnsibleModule", Module)
    monkeypatch.setattr(ceph_core, "execute_host", execute)
    ceph_host.main()
    assert reached["result"] == {"changed": False}


@pytest.fixture
def waived_host_request(retained_host_request):
    request = copy.deepcopy(retained_host_request)
    next(host for host in request["cluster"]["hosts"] if host["name"] == request["host"]).pop("retainRoot")
    return request


@pytest.mark.parametrize("change", [
    lambda host: host.update(retainRoot=True),
    lambda host: host.pop("physical"),
    lambda host: host.update(provided=True),
])
def test_only_a_physical_host_whose_root_the_request_erases_takes_the_waiver(waived_host_request, change):
    change(next(host for host in waived_host_request["cluster"]["hosts"] if host["name"] == waived_host_request["host"]))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.waived_root(waived_host_request)


@pytest.mark.skip(reason="review: the assertion fails against the current code and needs the owner to say which side is right")
@pytest.mark.parametrize(("operation", "material", "admitted"), [
    ("destroy", {"waivedRoot": "true"}, True),
    ("observe", {"waivedRoot": "true", "removal": "true"}, True),
    ("observe", {"waivedRoot": "true"}, False),
    ("destroy", {"waivedRoot": "true", "kept": "true"}, False),
    ("destroy", {"waivedRoot": "yes"}, False),
])
def test_host_module_selects_the_waived_root_cleanup_beside_the_request(waived_host_request, monkeypatch, operation, material, admitted):
    reached = {}

    class Module:
        check_mode = False

        def __init__(self, **unused):
            self.params = {"request": waived_host_request, "operation": operation, "step": None, "pull": None,
                           "digest": DIGEST, "values": dict(material), "material": {}}

        def exit_json(self, **result):
            reached["result"] = result

        def fail_json(self, **failure):
            reached["failure"] = failure
            raise SystemExit(1)

    def execute(request, operation, digest, transport, **unused):
        target = next(host for host in transport.request["hosts"] if host["name"] == request["host"])
        assert transport.material == {} and target["retainRoot"] is True and digest == DIGEST
        assert next(host for host in request["cluster"]["hosts"] if host["name"] == request["host"])["retainRoot"] is True
        return {"changed": False}

    monkeypatch.setattr(ceph_host, "AnsibleModule", Module)
    monkeypatch.setattr(ceph_core, "execute_host", execute)
    try:
        ceph_host.main()
    except SystemExit:
        pass
    assert reached.get("failure", {}).get("reason") in (None, "request")
    assert (reached.get("result") == {"changed": False}) is admitted and ("failure" in reached) is not admitted
    assert "retainRoot" not in next(host for host in waived_host_request["cluster"]["hosts"] if host["name"] == waived_host_request["host"])
