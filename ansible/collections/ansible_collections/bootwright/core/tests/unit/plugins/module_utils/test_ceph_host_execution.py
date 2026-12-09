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
from ansible_collections.bootwright.core.tests.unit.ceph_goldens import IMAGES_SECONDS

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


def test_apply_runs_packages_then_the_long_call_then_route_and_identities(host_request):
    transport = Transport(host_request)
    result = ceph_core.execute_host(host_request, "apply", DIGEST, transport)
    assert transport.calls == [("node-2", "packages"), ("node-2", "images"), ("node-2", "images haproxy keepalived"), ("node-2", "profile"),
                               ("node-2", "route"), ("node-2", "device_identity"), ("node-2", "host_observe")]
    assert result["changed"] is True and result["evidence"]["ready"] is True and result["evidence"]["request"] == DIGEST


class AppliedTransport(Transport):
    """A fresh transport per step, as each step is its own module run; one step's native phases applied ``ids``."""

    def __init__(self, request, ids=(), observed=None):
        super().__init__(request, observed)
        self.applied = set(ids)


def test_each_step_is_one_native_call_and_only_verify_publishes_evidence(host_request):
    ids = ["ceph-call-home-opt-in", "ceph-mgr-without-license-contract"]
    reported, plan_digest, applied = [], "", []
    for step, phase, pull in (("packages", "packages", None), ("images", "images", "pull-ceph-image"),
                              ("images", "images haproxy keepalived", "pull-haproxy-keepalived"), ("profile", "profile", None), ("route", "route", None),
                              ("devices", "device_identity", None)):
        transport = AppliedTransport(host_request, ids[:1] if step == "images" else ())
        result = ceph_core.host_step(host_request, step, DIGEST, transport, **({"pull": pull} if pull else {}))
        assert transport.calls == [("node-2", phase)] and "evidence" not in result and ("seconds" in result) is (step == "images")
        assert result["specializations"] == (ids[:1] if step == "images" else [])
        reported.append(result["changed"])
        plan_digest = result.get("planDigest", plan_digest)
        applied += result["specializations"]
    assert reported == [True, True, True, False, False, False] and plan_digest == "a" * 64
    transport = AppliedTransport(host_request, ids[1:])
    verified = ceph_core.host_step(host_request, "verify", DIGEST, transport, plan_digest=plan_digest, applied=applied)
    assert transport.calls == [("node-2", "host_observe")] and verified["changed"] is False
    assert verified["evidence"]["specializations"] == ids and verified["evidence"]["ready"] is True


@pytest.mark.parametrize("plan_digest, applied", [("", []), ("A" * 64, []), ("a" * 64, ["unknown-specialization"]), ("a" * 64, [5])])
def test_verify_refuses_an_unreported_package_decision_or_specialization(host_request, plan_digest, applied):
    transport = Transport(host_request)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_step(host_request, "verify", DIGEST, transport, plan_digest=plan_digest, applied=applied)
    assert transport.calls == []


def test_verify_refuses_a_package_decision_other_than_the_one_its_step_reported(host_request):
    with pytest.raises(ceph_native.Refusal, match="^not-ready$"):
        ceph_core.host_step(host_request, "verify", DIGEST, Transport(host_request), plan_digest="b" * 64)


@pytest.mark.parametrize("step", ["", "observe", "pull"])
def test_an_unknown_step_refuses_before_any_call(host_request, step):
    transport = Transport(host_request)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_step(host_request, step, DIGEST, transport)
    assert transport.calls == []


def test_observation_makes_only_the_read_only_call(host_request):
    transport = Transport(host_request, prepared_evidence(host_request, ready=False, imageID="", uid=0, gid=0, label="", policySHA256="",
                                                          cephadmSHA256="", route=False, devices=[]))
    result = ceph_core.execute_host(host_request, "observe", DIGEST, transport)
    assert transport.calls == [("node-2", "host_observe")] and result["evidence"]["ready"] is False and result["changed"] is False


@pytest.mark.parametrize("operation", ["observe", "destroy"])
def test_reads_and_release_need_no_bound_package_media(host_request, operation):
    for source in host_request["cluster"]["packages"]["sources"]:
        del source["mediaSHA256"], source["mediaSize"]
    transport = Transport(host_request)
    assert ceph_core.execute_host(host_request, operation, DIGEST, transport)["changed"] is False
    assert transport.calls == ([("node-2", "host_observe")] if operation == "observe" else [])


def test_release_makes_no_effect_and_contacts_no_host(host_request):
    transport = Transport(host_request)
    result = ceph_core.execute_host(host_request, "destroy", DIGEST, transport)
    assert transport.calls == [] and result["changed"] is False
    assert result["evidence"]["removed"] is True and result["evidence"]["ready"] is False and result["evidence"]["devices"] == []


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


def test_the_long_call_carries_the_credential_only_on_protected_stdin(host_request, tmp_path):
    key = tmp_path / "key"
    known = tmp_path / "known"
    registry = tmp_path / "registry"
    key.write_text("PRIVATE-KEY-SENTINEL")
    known.write_text("192.0.2.2 ssh-ed25519 PUBLIC")
    registry.write_text(json.dumps({"url": "cp.icr.io", "username": "registry-user", "password": PASSWORD}))
    for path in (key, known, registry):
        path.chmod(0o600)
    calls = []

    def run(argv, data, timeout):
        calls.append((argv, data, timeout))
        return 0, b'{"ok":true,"result":{"changed":true}}'

    material = {"sshKey": str(key), "knownHosts": str(known), "registryJSON": str(registry)}
    transport = ceph_transport.Transport(host_request["cluster"], material, run=run, scope=True)
    host = host_request["cluster"]["hosts"][1]
    assert transport.host_images(host, ["haproxy"], 1200, IMAGES_SECONDS) == {"changed": True}
    argv, data, timeout = calls[0]
    assert PASSWORD not in " ".join(argv) and "PRIVATE-KEY-SENTINEL" not in " ".join(argv)
    assert timeout == 1200 + 60 and argv[-1].endswith(" 1200")
    envelope = json.loads(data)
    assert envelope["budget"] == 1200 and set(envelope["sources"]) == set(ceph_native_worker.MODULES)
    assert envelope["payload"]["phase"] == "images" and set(envelope["payload"]["private"]) == {"registryJSON"}
    assert envelope["payload"]["pull"] == {"names": ["haproxy"], "seconds": 1200, "ceiling": IMAGES_SECONDS}
    assert "REMOTE_LIMIT=%d)" % IMAGES_SECONDS in argv[-1]
    for names, seconds in (([], IMAGES_SECONDS + 1), ([], 0), (None, 1200)):
        with pytest.raises(ceph_native.Refusal, match="^transport$"):
            transport.host_images(host, names, seconds, IMAGES_SECONDS)
    with pytest.raises(ceph_native.Refusal, match="^transport$"):
        transport.call(host, "images")
    with pytest.raises(ceph_native.Refusal, match="^transport$"):
        transport.call(host, "route", names=[])
    assert len(calls) == 1


def test_every_other_host_phase_keeps_the_ordinary_ceiling(host_request, tmp_path):
    key = tmp_path / "key"
    known = tmp_path / "known"
    key.write_text("PRIVATE-KEY-SENTINEL")
    known.write_text("192.0.2.2 ssh-ed25519 PUBLIC")
    key.chmod(0o600)
    known.chmod(0o600)
    calls = []

    def run(argv, data, timeout):
        calls.append((argv, data, timeout))
        return 0, b'{"ok":true,"result":{"changed":false}}'

    transport = ceph_transport.Transport(host_request["cluster"], {"sshKey": str(key), "knownHosts": str(known)}, run=run, scope=True)
    for phase in ("profile", "route", "device_identity", "host_observe", "host_devices"):
        transport.call(host_request["cluster"]["hosts"][1], phase, **({"names": ["haproxy"]} if phase == "profile" else {}))
    assert all(timeout == 660 and json.loads(data)["budget"] <= 640 for unused, data, timeout in calls)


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


@pytest.mark.parametrize("token, refuse", [("package-license", unaccepted_license), ("package-signature", unsigned_payload)])
def test_a_package_refusal_reaches_the_block_by_its_token_and_site(host_request, tmp_path, token, refuse):
    with pytest.raises(ceph_native.Refusal) as raised:
        refuse()
    failure = ceph_package_worker.failure(raised.value)
    assert failure["reason"] == token and failure["cause"].startswith(token + "@ceph_packages.")
    transport = package_transport(host_request, tmp_path, json.dumps(failure).encode())
    with pytest.raises(ceph_native.RemoteRefusal) as remote:
        transport.packages(host_request["cluster"]["hosts"][1])
    assert remote.value.detail == token + ":" + failure["cause"] and PASSWORD not in remote.value.detail
    assert ceph_core.refusal(remote.value, ceph_core.HOST_REASONS) == (token, remote.value.detail)


@pytest.mark.parametrize("failure", [{"ok": False, "reason": "package-" + PASSWORD.lower()}, {"ok": False, "reason": "native-refusal"},
                                     {"ok": False, "reason": "package-license", "cause": "package-license@ceph_packages.unshipped:1"}])
def test_a_package_failure_outside_the_workers_closed_set_is_transport(host_request, tmp_path, failure):
    transport = package_transport(host_request, tmp_path, json.dumps(failure).encode())
    with pytest.raises(ceph_native.Refusal, match="^transport$"):
        transport.packages(host_request["cluster"]["hosts"][1])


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


@pytest.mark.parametrize("output", [b'{"ok":false,"reason":"native-refusal","cause":"remote-run-active@ceph_native.take_lease:1"}',
                                    b'{"ok":false,"reason":"remote-run-active","cause":"remote-run-active@ceph_native.take_lease:1"}',
                                    b'{"ok":false,"reason":"native-refusal","cause":"lease-unsafe@ceph_native.take_lease:1"}'])
def test_a_held_lease_reaches_the_block_by_its_token_naming_the_host(host_request, tmp_path, monkeypatch, output):
    monkeypatch.setattr(ceph_native_worker, "attested", lambda cause, shipped: True)
    transport = package_transport(host_request, tmp_path, output)
    host = host_request["cluster"]["hosts"][1]
    with pytest.raises(ceph_native.RemoteRefusal) as raised:
        transport.packages(host) if b'"reason":"remote-run-active"' in output else transport.call(host, "host_observe")
    token = "lease-unsafe" if b"lease-unsafe" in output else "remote-run-active"
    assert raised.value.detail == "native-refusal:" + token + "@" + host["name"]
    for reasons in (ceph_core.HOST_REASONS, ceph_core.CLUSTER_REASONS, ceph_core.SMB_REASONS):
        assert ceph_core.refusal(raised.value, reasons) == (token, "native-refusal:" + token + "@" + host["name"])


@pytest.mark.parametrize("undeclared_location", [False, True])
def test_package_bundle_validates_scope_without_an_ambient_collection(host_request, tmp_path, undeclared_location):
    envelopes = []
    output = b'{"ok":true,"result":{"changed":false,"ready":true,"planDigest":"' + b"a" * 64 + b'"}}'
    transport = package_transport(host_request, tmp_path, output)

    def run(argv, data, timeout):
        envelopes.append(json.loads(data))
        return 0, output

    transport.run = run
    transport.packages(host_request["cluster"]["hosts"][1])
    assert len(envelopes) == 1
    envelope = envelopes[0]
    if undeclared_location:
        envelope["payload"]["request"]["hosts"][0]["location"] = {"datacenter": "site-a", "root": "default"}
    probe = ("import json,sys\n"
             "assert sys.flags.isolated and 'ansible_collections' not in sys.modules\n"
             "fixed={'__name__':'fixed_package_probe'}\n"
             "exec(compile(" + repr(inspect.getsource(ceph_package_worker)) + ",'<fixed-package-worker>','exec'),fixed)\n"
             "envelope=json.load(sys.stdin)\n"
             "worker=fixed['load'](envelope['sources'])\n"
             "payload=envelope['payload']\n"
             "try:\n"
             " selected=worker.ceph_package_sources.source_for(payload['request'],payload['host'])\n"
             "except worker.ceph_native.Refusal as error:\n"
             " print(json.dumps({'refused':error.args[0]}))\n"
             "else:\n"
             " print(json.dumps({'host':selected['host']}))\n")
    result = subprocess.run([sys.executable, "-I", "-c", probe], input=json.dumps(envelope).encode(),
                            capture_output=True, check=False, timeout=10)
    assert result.returncode == 0 and result.stderr == b"", result.stderr.decode()
    assert json.loads(result.stdout) == ({"refused": "request"} if undeclared_location else {"host": host_request["host"]})


@pytest.mark.parametrize("change", [
    {"action": "cluster"}, {"pool": copy.deepcopy(POOL)},
    {"client": {"name": "consumer", "pool": "volumes", "access": "readOnly"}},
])
def test_host_request_admits_only_the_cluster_scope(host_request, change):
    assert ceph_core.host_request(copy.deepcopy(host_request)) == host_request
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_request(dict(host_request, cluster=dict(host_request["cluster"], **change)))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_request(dict(host_request, version="ceph-host-v3"))


@pytest.mark.parametrize("pulls", [
    None, [{"group": "pull-haproxy", "names": ["haproxy"]}, {"group": "pull-keepalived", "names": ["keepalived"]}],
    [{"group": "pull-keepalived-haproxy", "names": ["keepalived", "haproxy"]}], [{"group": "pull-haproxy-haproxy", "names": ["haproxy", "haproxy"]}],
    [{"group": "pull-images", "names": ["haproxy"]}], [{"group": "pull-grafana", "names": ["grafana"]}], [{"group": "pull-", "names": []}],
    [{"group": "pull-haproxy", "names": ["haproxy"], "seconds": 1}],
])
def test_host_request_admits_only_bounded_ordered_batches_of_its_frozen_auxiliary_images(host_request, pulls):
    for admitted in ([], [{"group": "pull-keepalived", "names": ["keepalived"]}], host_request["pulls"]):
        ceph_core.host_request(dict(host_request, pulls=admitted))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.host_request(dict(host_request, pulls=pulls))


class Clock:
    def __init__(self, step):
        self.value, self.step = 100.0, step

    def __call__(self):
        self.value += self.step
        return self.value


def test_images_steps_share_one_budget_and_refuse_once_it_is_spent(host_request):
    transport = Transport(host_request)
    result = ceph_core.host_step(host_request, "images", DIGEST, transport, pull="pull-ceph-image", seconds=1000, clock=Clock(300.0))
    assert result["seconds"] == 1000 - 301 and transport.calls == [("node-2", "images")]
    result = ceph_core.host_step(host_request, "images", DIGEST, transport, pull="pull-haproxy-keepalived", seconds=200, clock=Clock(400.0))
    assert result["seconds"] == 0 and transport.calls[-1] == ("node-2", "images haproxy keepalived")
    transport.calls.clear()
    with pytest.raises(ceph_native.Refusal, match="^image-pull$"):
        ceph_core.host_step(host_request, "images", DIGEST, transport, pull="pull-haproxy-keepalived", seconds=0)
    for step, pull in (("images", "pull-grafana"), ("images", None), ("route", "pull-ceph-image")):
        with pytest.raises(ceph_native.Refusal, match="^request$"):
            ceph_core.host_step(host_request, step, DIGEST, transport, pull=pull)
    assert transport.calls == []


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


def test_the_package_call_relays_the_bound_repository_bundle(host_request, tmp_path):
    # The synthetic CA fixture opens with a comment line the projection drops.
    bundle_text = core_fixtures.SYNTHETIC_CA.decode("utf-8")
    projection = "".join(ceph_registry_discovery.certificates(core_fixtures.SYNTHETIC_CA))
    bound = copy.deepcopy(host_request["cluster"])
    bound["packages"]["packageRepositoryTrustBundleRef"] = "repository-ca"
    tmp_path.chmod(0o700)
    texts = {"sshKey": b"PRIVATE-KEY-SENTINEL", "knownHosts": b"192.0.2.2 ssh-ed25519 PUBLIC", "packageCA1": b"PUBLIC-CERTIFICATE",
             "packageRepositoryCA": bundle_text.encode(), "notUTF8": b"# \xff\n" + core_fixtures.SYNTHETIC_CA, "empty": b"# no certificate block\n"}
    for name, data in texts.items():
        (tmp_path / name).write_bytes(data)
        (tmp_path / name).chmod(0o600)
    material = {name: str(tmp_path / name) for name in ("sshKey", "knownHosts", "packageCA1", "packageRepositoryCA")}
    calls = []

    def run(argv, data, timeout):
        calls.append((argv, data))
        return 0, b'{"ok":true,"result":{"changed":false,"ready":true,"planDigest":"' + b"a" * 64 + b'"}}'

    result = ceph_transport.Transport(bound, material, run=run, scope=True).packages(bound["hosts"][1])
    assert result["ready"] is True and len(calls) == 1
    argv, data = calls[0]
    assert json.loads(data)["payload"]["private"] == {"certificate": "PUBLIC-CERTIFICATE", "packageRepositoryCA": projection}
    assert projection.isascii() and "#" not in projection and ceph_pull_broker.bundle_context(projection).cert_store_stats()["x509_ca"] == 1
    assert projection.splitlines()[1] not in " ".join(argv)
    unbound = {name: path for name, path in material.items() if name != "packageRepositoryCA"}
    refused = [(bound, unbound), (host_request["cluster"], material),
               (bound, dict(material, packageRepositoryCA=str(tmp_path / "notUTF8"))), (bound, dict(material, packageRepositoryCA=str(tmp_path / "empty")))]
    for request_value, private in refused:
        with pytest.raises(ceph_native.Refusal, match="^material$"):
            ceph_transport.Transport(request_value, private, run=run, scope=True).packages(request_value["hosts"][1])
    assert len(calls) == 1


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


def test_an_encrypted_osd_host_without_cryptsetup_refuses_before_any_package_or_osd_effect(host_request):
    transport = CryptsetupTransport(encrypted(host_request), False)
    with pytest.raises(ceph_native.Refusal, match="^cryptsetup-absent$"):
        ceph_core.execute_host(host_request, "apply", DIGEST, transport)
    assert transport.calls == [("node-2", "cryptsetup_observe")]
    assert ceph_core.refusal(ceph_native.Refusal("cryptsetup-absent"), ceph_core.HOST_REASONS) == ("cryptsetup-absent", "cryptsetup-absent")
    for value in ({}, {"present": 1}, {"present": True, "path": "/usr/sbin/cryptsetup"}, None):
        with pytest.raises(ceph_native.Refusal, match="^evidence$"):
            ceph_core.host_step(host_request, "packages", DIGEST, CryptsetupTransport(host_request, value, raw=True))


def test_an_encrypted_osd_host_continues_its_apply_once_cryptsetup_is_installed(host_request):
    transport = CryptsetupTransport(encrypted(host_request), True)
    result = ceph_core.execute_host(host_request, "apply", DIGEST, transport)
    assert transport.calls == [("node-2", "cryptsetup_observe"), ("node-2", "packages"), ("node-2", "images"), ("node-2", "images haproxy keepalived"),
                               ("node-2", "profile"), ("node-2", "route"), ("node-2", "device_identity"), ("node-2", "host_observe")]
    assert result["evidence"]["ready"] is True and result["evidence"]["request"] == DIGEST


def test_only_the_packages_step_of_a_host_with_an_encrypted_osd_reads_cryptsetup(host_request):
    plain = CryptsetupTransport(host_request, False)
    ceph_core.execute_host(host_request, "apply", DIGEST, plain)
    assert ("node-2", "cryptsetup_observe") not in plain.calls
    other = encrypted(copy.deepcopy(host_request))
    services = other["cluster"]["services"]
    services.append(dict(copy.deepcopy(services[2]), service_id="plain", placement={"hosts": ["node-2"]}, spec={"data_devices": {"paths": ["/dev/sda"]}}))
    services[2]["placement"]["hosts"] = [name for name in services[2]["placement"]["hosts"] if name != "node-2"]
    elsewhere = CryptsetupTransport(other, False)
    ceph_core.execute_host(other, "apply", DIGEST, elsewhere)
    assert ("node-2", "cryptsetup_observe") not in elsewhere.calls
    observed = CryptsetupTransport(encrypted(host_request), False)
    ceph_core.execute_host(host_request, "observe", DIGEST, observed)
    ceph_core.host_step(host_request, "route", DIGEST, observed)
    assert ("node-2", "cryptsetup_observe") not in observed.calls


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


def test_a_provided_fips_host_is_observed_before_preparation_and_records_its_fips_mode(tiebreaker_request):
    fips = {"kernel": "1", "policy": "FIPS"}

    class Observed(Transport):
        def call(self, host, phase, private=None, *, timeout=660, names=None):
            if phase == "fips_observe":
                self.calls.append((host["name"], phase))
                return dict(fips)
            return super().call(host, phase, private, timeout=timeout, names=names)
    transport = Observed(tiebreaker_request, prepared_evidence(tiebreaker_request, devices=[], fips=fips))
    result = ceph_core.execute_host(tiebreaker_request, "apply", DIGEST, transport)
    assert transport.calls[:2] == [("tie", "fips_observe"), ("tie", "packages")] and result["evidence"]["fips"] == fips
    observed = Observed(tiebreaker_request, prepared_evidence(tiebreaker_request, devices=[], fips=fips))
    ceph_core.execute_host(tiebreaker_request, "observe", DIGEST, observed)
    assert observed.calls == [("tie", "fips_observe"), ("tie", "host_observe")]
    fips["policy"] = "FIPS:OSPP"
    refused = Observed(tiebreaker_request, prepared_evidence(tiebreaker_request, devices=[]))
    with pytest.raises(ceph_native.Refusal, match="fips-not-enabled"):
        ceph_core.execute_host(tiebreaker_request, "apply", DIGEST, refused)
    assert refused.calls == [("tie", "fips_observe")]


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


def test_a_provided_host_proves_fips_mode_with_the_subpolicies_its_node_admits(tiebreaker_request):
    tiebreaker_request["cluster"]["hosts"][-1]["fipsSubpolicies"] = ["AD-SUPPORT"]
    ceph_core.host_request(copy.deepcopy(tiebreaker_request))
    fips = {"kernel": "1", "policy": "FIPS:AD-SUPPORT"}

    class Observed(Transport):
        def call(self, host, phase, private=None, *, timeout=660, names=None):
            if phase == "fips_observe":
                self.calls.append((host["name"], phase))
                return dict(fips)
            return super().call(host, phase, private, timeout=timeout, names=names)
    transport = Observed(tiebreaker_request, prepared_evidence(tiebreaker_request, devices=[], fips=fips))
    result = ceph_core.execute_host(tiebreaker_request, "apply", DIGEST, transport)
    assert result["evidence"]["fips"] == fips
    value = dict(prepared_evidence(tiebreaker_request, devices=[], fips=dict(fips)), request=DIGEST)
    assert ceph_evidence.host_evidence(copy.deepcopy(value), DIGEST, tiebreaker_request)["fips"] == fips
    value["fips"]["policy"] = "FIPS:AD-SUPPORT:NO-ENFORCE-EMS"
    with pytest.raises(ceph_native.Refusal, match="evidence"):
        ceph_evidence.host_evidence(copy.deepcopy(value), DIGEST, tiebreaker_request)
    fips["policy"] = "FIPS:OSPP"
    refused = Observed(tiebreaker_request, prepared_evidence(tiebreaker_request, devices=[]))
    with pytest.raises(ceph_native.Refusal, match="fips-not-enabled"):
        ceph_core.execute_host(tiebreaker_request, "apply", DIGEST, refused)
    assert refused.calls == [("tie", "fips_observe")]


@pytest.mark.parametrize("change", [
    lambda r: r["cluster"]["hosts"][-1].update(fipsSubpolicies=[]), lambda r: r["cluster"]["hosts"][-1].update(fipsSubpolicies=["OSPP", "AD-SUPPORT"]),
    lambda r: r["cluster"]["hosts"][-1].update(fipsSubpolicies=["AD-SUPPORT", "AD-SUPPORT"]),
    lambda r: r["cluster"]["hosts"][-1].update(fipsSubpolicies=["FIPS:AD-SUPPORT"]), lambda r: r["cluster"]["hosts"][-1].update(fipsSubpolicies="AD-SUPPORT"),
    lambda r: r["cluster"]["hosts"][0].update(fipsSubpolicies=["AD-SUPPORT"]), lambda r: r["cluster"].update(security={"fips": False})])
def test_fips_subpolicies_are_a_sorted_admission_of_a_provided_host_of_a_fips_cluster(tiebreaker_request, change):
    tiebreaker_request["cluster"]["hosts"][-1]["fipsSubpolicies"] = ["AD-SUPPORT", "OSPP"]
    ceph_core.host_request(copy.deepcopy(tiebreaker_request))
    change(tiebreaker_request)
    with pytest.raises(ceph_native.Refusal):
        ceph_core.host_request(tiebreaker_request)


def host_request_of(tiebreaker_request):
    return dict(tiebreaker_request, host="node-2")


@pytest.mark.parametrize("change", [
    lambda h: h.pop("knownHostsRef"), lambda h: h.update(devices=[{"path": "/dev/sda", "serial": "drive-scsi9", "sizeBytes": 1024 ** 3}]),
    lambda h: h.update(hostKeyRef="tie-host-key"), lambda h: h.update(physical=False), lambda h: h.update(provided=False)])
def test_a_provided_host_is_a_deviceless_host_pinned_by_its_known_hosts_ref(tiebreaker_request, change):
    ceph_core.host_request(copy.deepcopy(tiebreaker_request))
    change(tiebreaker_request["cluster"]["hosts"][-1])
    with pytest.raises(ceph_native.Refusal):
        ceph_core.host_request(tiebreaker_request)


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


def test_retained_physical_host_dispatches_cleanup_and_readonly_removal(retained_host_request):
    request = retained_host_request

    class CleanupTransport:
        def __init__(self):
            self.calls = []
            self.removed = True

        def wait_for_guest(self, host):
            assert host["name"] == request["host"]

        def call(self, host, phase):
            self.calls.append((host["name"], phase))
            return {"changed": phase == "physical_host_remove", "removed": self.removed, "attempted": True}

    transport = CleanupTransport()
    destroyed = ceph_core.execute_host(request, "destroy", DIGEST, transport)
    assert destroyed["changed"] is True and destroyed["evidence"]["nativeRemoved"] is True
    observed = ceph_core.execute_host(request, "observe-remove", DIGEST, transport)
    assert observed["changed"] is False and observed["evidence"]["nativeRemoved"] is True
    assert transport.calls == [(request["host"], "physical_host_remove"), (request["host"], "physical_host_observe")]
    transport.removed = False
    partial = ceph_core.execute_host(request, "observe-remove", DIGEST, transport)
    assert partial["evidence"]["removed"] is False and "nativeRemoved" not in partial["evidence"]


@pytest.mark.parametrize(("phase", "code", "stderr", "expected"), [
    ("physical_host_observe", 255, b"Host key verification failed.", "host-key verification failed"),
    ("physical_host_remove", 255, b"no matching key exchange method found", "SSH algorithm negotiation failed"),
    ("physical_host_observe", 255, b"Permission denied (publickey).", "SSH authentication was refused"),
    ("physical_host_remove", 255, b"Connection closed by 192.0.2.2", "SSH connection closed or reset"),
    ("physical_host_remove", 255, b"Connection timed out", "SSH connection timed out"),
    ("physical_host_observe", 255, b"Connection refused", "SSH endpoint could not be reached"),
    ("physical_host_observe", 1, b"sudo: a password is required", "sudo reported a failure"),
    ("physical_host_remove", 127, b"sudo: unable to execute /usr/bin/python3: No such file or directory", "remote launcher command was not found"),
    ("physical_host_remove", 127, b"sudo: /usr/bin/python3: command not found", "remote launcher command was not found"),
    ("physical_host_remove", 127, b"bash: /usr/bin/sudo: No such file or directory", "remote launcher command was not found"),
    ("physical_host_remove", -9, b"unrecognized failure", "no recognized SSH diagnostic"),
    ("host_observe", 255, b"Permission denied (publickey).", None),
])
def test_retained_root_ssh_failure_keeps_both_streams_private(retained_host_request, tmp_path, phase, code, stderr, expected):
    key, known = tmp_path / "key", tmp_path / "known"
    key.write_text("PRIVATE-KEY-SENTINEL")
    known.write_text("192.0.2.2 ssh-ed25519 PUBLIC")
    for path in (key, known):
        path.chmod(0o600)
    cluster = retained_host_request["cluster"]
    host = next(item for item in cluster["hosts"] if item["name"] == retained_host_request["host"])
    material = {"sshKey": str(key), "knownHosts": str(known)}
    output = ceph_native.NativeOutput(b"STDOUT-SENTINEL", stderr + b" STDERR-SENTINEL")
    transport = ceph_transport.Transport(cluster, material, scope=True, run=lambda *args, **kwargs: (code, output))
    with pytest.raises(ceph_native.Refusal, match="^transport$") as raised:
        transport.call(host, phase)
    detail = getattr(raised.value, "native_error", None)
    assert detail == ({"coordinate": "Ceph cleanup SSH", "cause": "exit %d: %s" % (code, expected)} if expected else None)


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


def test_a_waived_root_erase_cleans_the_kept_root_only_when_go_selects_it(waived_host_request):
    request = waived_host_request

    class CleanupTransport:
        def __init__(self):
            self.calls = []

        def wait_for_guest(self, host):
            self.calls.append((host["name"], "wait"))

        def call(self, host, phase):
            self.calls.append((host["name"], phase))
            return {"changed": phase == "physical_host_remove", "removed": True, "attempted": True}

    transport = CleanupTransport()
    released = ceph_core.execute_host(request, "destroy", DIGEST, transport)
    assert released["changed"] is False and "nativeRemoved" not in released["evidence"] and transport.calls == []
    waived = ceph_core.waived_root(request)
    assert request["cluster"]["hosts"] != waived["cluster"]["hosts"] and waived["host"] == request["host"]
    destroyed = ceph_core.execute_host(waived, "destroy", DIGEST, transport)
    observed = ceph_core.execute_host(waived, "observe-remove", DIGEST, transport)
    assert destroyed["evidence"]["nativeRemoved"] is True and observed["evidence"]["nativeRemoved"] is True
    assert transport.calls == [(request["host"], "wait"), (request["host"], "physical_host_remove"), (request["host"], "physical_host_observe")]


@pytest.mark.parametrize("change", [
    lambda host: host.update(retainRoot=True),
    lambda host: host.pop("physical"),
    lambda host: host.update(provided=True),
])
def test_only_a_physical_host_whose_root_the_request_erases_takes_the_waiver(waived_host_request, change):
    change(next(host for host in waived_host_request["cluster"]["hosts"] if host["name"] == waived_host_request["host"]))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.waived_root(waived_host_request)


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
