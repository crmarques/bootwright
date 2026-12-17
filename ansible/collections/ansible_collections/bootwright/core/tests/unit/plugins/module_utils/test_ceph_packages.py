"""Ceph package effects require a complete frozen publisher-authenticated closure."""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import copy
import hashlib
import inspect
import io
import json
import os
from pathlib import Path
import signal
import ssl
import stat
import subprocess
import sys
import time
import urllib.error
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_crypto_policy as policy, ceph_native, ceph_package_sources as sources, ceph_package_worker,
    ceph_packages as packages, native_apply, native_resolution, native_signatures,
)


ACTUAL_PLATFORM = packages.actual_platform


@pytest.fixture(autouse=True)
def synthetic_platform(monkeypatch):
    monkeypatch.setattr(packages, "actual_platform", lambda: {"os": "rhel", "release": "9.8", "architecture": "amd64"})


# Throwaway stand-ins for the operator's declared TrustedSigner blocks: test data, never a publisher key.
SIGNERS = {role: [{"name": role + "-signer", "keyData": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nthrowaway-" + role + "\n-----END PGP PUBLIC KEY BLOCK-----\n"}]
           for role in (native_resolution.CEPH_SIGNER, native_resolution.PLATFORM_SIGNER)}


def baseline():
    """The smallest Ceph request a package grant reads: its versions and declared signers."""
    return {"cephadm": {"packageVersion": "20.2.1-405.el9cp"}, "ansiblePackageVersion": "5.0.3-1", "packages": {"signers": copy.deepcopy(SIGNERS)}}


@pytest.fixture
def package_request():
    hosts = [{"name": "node-" + str(i), "machine": "machine-" + str(i), "address": "192.0.2." + str(i), "user": "operator", "port": 22,
              "devices": [{"path": "/dev/vdb", "serial": "disk" + str(i), "sizeBytes": 1 << 30}], "labels": [], "location": {},
              "selinux": "managed", "sshKeyRef": "fleet-key"} for i in range(1, 4)]
    names = [h["name"] for h in hosts]
    return {"controller": "controller", "version": "ceph-core-v1", "cluster": "example", "owner": "apply-123",
            "fsid": "4c0a4300-aa43-458c-86d7-ac2256d1fc00", "image": "registry.example.test/ceph@sha256:" + "a" * 64,
            "cephadm": {"path": "/usr/sbin/cephadm", "packageVersion": "20.2.1-405.el9cp"},
            "release": "synthetic-release", "ansiblePackageVersion": "5.0.3-1", "packageRepository": "https://publisher.example.test/ceph",
            "bootstrap": "node-1",
            "monIP": "192.0.2.1", "clusterSSHUser": "operator", "config": {}, "singleHostDefaults": False, "clusterSSHTransport": "verifiedTunnel", "clusterKeyRef": "cluster-key",
            "registryRef": "registry-key", "registry": "registry.example.test", "callHome": "enabled", "publicNetworks": ["192.0.2.0/24"],
            "clusterNetworks": [], "hosts": hosts,
            "services": [{"service_type": "mon", "placement": {"hosts": names}}, {"service_type": "mgr", "placement": {"hosts": names, "count": 2}},
                         {"service_type": "osd", "service_id": "data", "placement": {"hosts": names}, "spec": {"data_devices": {"paths": ["/dev/vdb"]}}}],
            "packages": {"version": "ceph-packages-v1", "repositoryProxy": "", "licenseAccepted": True, "signers": copy.deepcopy(SIGNERS),
                         "sources": [{"host": name, "profile": "rhel", "media": "rhel-dvd.iso", "mediaSHA256": "c" * 64, "mediaSize": 1000000,
                                      "publicationPath": ("/var/lib/bootwright-hosted/example/services/artifact-server/artifacts"
                                                          "/public/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree"),
                                      "url": "https://192.0.2.10:8443/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree",
                                      "certificateRef": "serving-tls"} for name in names]}}


TREE = "https://192.0.2.10:8443/os/trees/rhel/ctx-cccccccccccccccccccccccccccccccc/tree"


def plan_fixture(actions=True, grant=None):
    grant = grant or packages.transaction_request(baseline())
    values = []
    roots = []
    for key, name, requested in native_resolution.selected_roots(grant):
        epoch, rest = ("0:1-1" if requested == "latest" else requested if ":" in requested else "0:" + requested).split(":")
        version, release = rest.split("-", 1)
        identity = {"name": name, "epoch": int(epoch), "version": version, "release": release, "architecture": "noarch" if name != "ceph-common" else "x86_64"}
        signer = native_resolution.root_binding(key)[0]
        base = TREE + "/BaseOS" if signer == native_resolution.PLATFORM_SIGNER else sources.IBM_BASE
        source = {"id": "native-" + hashlib.sha256(name.encode()).hexdigest()[:32], "url": base + "/" + name + ".rpm",
                  "sha256": "f" * 64, "bytes": 64}
        values.append(dict(identity, signer=signer, source=source))
        roots.append({"key": key, "requested": requested, "package": identity})
    repositories = [{"id": "ibm-storage-ceph", "baseURL": sources.IBM_BASE, "metadataSHA256": "e" * 64},
                    {"id": "rhel-appstream", "baseURL": TREE + "/AppStream", "metadataSHA256": "e" * 64},
                    {"id": "rhel-baseos", "baseURL": TREE + "/BaseOS", "metadataSHA256": "e" * 64}]
    plan = {"format": native_resolution.FORMAT, "platform": grant["platform"], "requirements": grant["requirements"], "requests": grant["versions"],
            "solver": "dnf4", "solverVersion": "4.14.0", "roots": roots, "repositories": repositories, "packages": values,
            "actions": [{"kind": "install", "after": r["package"], "sourceID": p["source"]["id"], "reason": "root"} for r, p in zip(roots, values)] if actions
            else [], "beforeSHA256": "a" * 64, "afterSHA256": "b" * 64 if actions else "a" * 64}
    plan["digest"] = native_resolution.digest(plan)
    return plan


class Journal:
    def __init__(self):
        self.records = {}
        self.writes = []

    def __enter__(self):
        return self

    def __exit__(self, *args):
        pass

    def read(self, name):
        return self.records.get(name)

    def write(self, name, value):
        assert name not in self.records or self.records[name] == value
        self.records[name] = copy.deepcopy(value)
        self.writes.append(name)


class Acquisition:
    def __init__(self):
        self.calls = []

    def repositories(self, scratch):
        self.calls.append("metadata")
        return []

    def payloads(self, scratch, plan):
        self.calls.append("payloads")
        return {p["source"]["id"]: str(Path(scratch, p["source"]["id"] + ".rpm")) for p in plan["packages"]}


@pytest.fixture
def boundary(package_request, monkeypatch):
    plan = plan_fixture()
    journal, acquisition = Journal(), Acquisition()
    state = {"inventorySHA256": plan["beforeSHA256"], "rootsReady": False}
    events = []
    monkeypatch.setattr(os, "geteuid", lambda: 0)
    monkeypatch.setattr(packages, "host_admission", lambda value, host: None)
    monkeypatch.setattr(native_resolution, "solve4", lambda *args: copy.deepcopy(plan))
    monkeypatch.setattr(native_resolution, "inspect", lambda *args: state.copy())
    monkeypatch.setattr(native_apply, "verified_payloads", lambda *args: events.append("payload-integrity"))
    monkeypatch.setattr(native_signatures, "verify", lambda *args: events.append("publisher-verification"))
    monkeypatch.setattr(packages, "trusted_headers", lambda p, files: {v["source"]["id"]: "d" * 64 for v in p["packages"]})
    monkeypatch.setattr(packages, "installed_headers", lambda *args: True)
    monkeypatch.setattr(packages, "integrity", lambda *args: True)
    proofs = []

    def query(argv):
        assert events[:2] == ["payload-integrity", "publisher-verification"]
        selected = next(p for p in plan["packages"] if p["source"]["id"] + ".rpm" == Path(argv[-1]).name)
        paths = policy.TARGETS if selected["name"] == "crypto-policies" else {policy.GENERATOR}
        return ("algo|8\n" + "".join(path + "|" + "e" * 64 + "|" + str(stat.S_IFREG | 0o644) + "|root|root|0|1\n" for path in sorted(paths))).encode()

    monkeypatch.setattr(packages, "rpm_query", query)
    monkeypatch.setattr(policy, "installed", lambda record, unused: proofs.append(record))

    def apply(grant, scratch):
        assert os.environ["ACCEPT_EULA"] == "yes"
        assert journal.records["decision.json"]["plan"] == plan
        assert journal.records["verified.json"]["planDigest"] == plan["digest"]
        assert events == ["payload-integrity", "publisher-verification"]
        assert acquisition.calls == ["metadata", "payloads"]
        events.append("transaction")
        state.update(inventorySHA256=plan["afterSHA256"], rootsReady=True)
        return {"changed": True, "planDigest": plan["digest"], "afterSHA256": plan["afterSHA256"]}

    monkeypatch.setattr(native_apply, "apply", apply)

    def vendor(request, host, grant, frozen, binding, durable, acquire, scratch, deadline, worker_lease=None):
        assert worker_lease is None
        assert frozen == plan and "complete.json" not in journal.records and state["inventorySHA256"] == plan["afterSHA256"]
        events.append("preflight")

    monkeypatch.setattr(packages, "vendor_preflight", vendor)
    return SimpleNamespace(plan=plan, journal=journal, acquisition=acquisition, state=state, events=events, proofs=proofs)


def prepare(package_request, boundary):
    return packages.prepare(package_request, "node-1", "public-certificate", acquisition=boundary.acquisition, journal=boundary.journal)


class Preflight:
    """Records what the package step hands the vendor preflight; every effect-bearing step is replaced."""

    def __init__(self, monkeypatch, signers):
        self.seen = {}
        self.signers = signers
        monkeypatch.setattr(native_signatures, "declared_keys", self.declared)
        monkeypatch.setattr(packages, "require_installed_signers", lambda query, fingerprints, key_file: self.record("keys", fingerprints))
        monkeypatch.setattr(packages.ceph_preflight, "prove_tool", lambda query, archives, coordinate: self.record(
            "tool", (archives, coordinate)) or ({}, "ansible-core-0:2.14.18-1.el9.x86_64", {}, "d" * 64))
        monkeypatch.setattr(packages.ceph_preflight, "project_tool", lambda scratch, trees: {"cephadm-preflight.yml": "d" * 64})
        monkeypatch.setattr(packages.ceph_preflight, "admit", lambda tree, coordinate, tool: {"firewallSwitch": True})
        monkeypatch.setattr(packages.ceph_preflight, "variables", lambda preflight, admitted, coordinate, digest: self.record("request", preflight))
        monkeypatch.setattr(packages.ceph_preflight, "host_facts", lambda platform_os: {"selinux": ("enforcing", "targeted", "1")})
        monkeypatch.setattr(ceph_native, "prove_selinux", lambda entry: self.record("selinux", entry))
        monkeypatch.setattr(packages.ceph_preflight, "require_preconditions", lambda facts, admitted, owner: self.record("owner", owner))
        monkeypatch.setattr(packages.ceph_preflight, "prepare", self.prepare)

    def declared(self, grant, role):
        native_signatures.role_blocks(grant, role)
        self.seen.setdefault("roles", []).append(role)
        return {fingerprint: SimpleNamespace(raw_key=key) for fingerprint, key in self.signers[role].items()}

    def record(self, name, value):
        self.seen[name] = value

    def prepare(self, journal, row, run, preconditions):
        preconditions()
        self.record("row", row)
        return {"changed": False}


def test_the_preflight_requires_the_full_fingerprint_of_every_selected_key(monkeypatch):
    import sys
    import types

    class Info:
        def __init__(self, fingerprint):
            self.fingerprint = fingerprint.lower()
    crypto = types.ModuleType("dnf.crypto")
    key_sets = {b"keys": ["A" * 32 + "B" * 8, "C" * 40], b"selected": ["A" * 32 + "B" * 8], b"other": ["B" * 40]}
    crypto.rawkey2infos = lambda stream: [Info(fingerprint) for fingerprint in key_sets[stream.read()]]
    dnf = types.ModuleType("dnf")
    dnf.crypto = crypto
    monkeypatch.setitem(sys.modules, "dnf", dnf)
    monkeypatch.setitem(sys.modules, "dnf.crypto", crypto)

    def read(arguments):
        assert arguments == ["-qa", "--qf", "%{DESCRIPTION}\\n", "gpg-pubkey"]
        return b"keys"

    packages.require_installed_signers(read, ["A" * 32 + "B" * 8], b"selected")
    with pytest.raises(ceph_native.Refusal, match="^preflight-keys$"):
        packages.require_installed_signers(read, ["B" * 40], b"other")
    with pytest.raises(ceph_native.Refusal, match="^package-signature$"):
        packages.require_installed_signers(read, ["A" * 32 + "B" * 8], b"other")


def test_license_acceptance_is_yes_scoped_and_never_inferred_from_environment(monkeypatch):
    monkeypatch.setenv("ACCEPT_EULA", "operator-value")
    with pytest.raises(ceph_native.Refusal):
        with packages.accepted_license(False):
            pytest.fail("unaccepted license grant")
    with pytest.raises(RuntimeError):
        with packages.accepted_license(True):
            assert os.environ["ACCEPT_EULA"] == "yes"
            raise RuntimeError("vendor failure")
    assert os.environ["ACCEPT_EULA"] == "operator-value"


@pytest.mark.parametrize("relative",
                         ["../escape", "/absolute", "https://foreign.example.test/file", "repodata/%2e%2e/escape", "repodata/file?token=value",
                          "repodata/file#fragment"])
def test_metadata_location_cannot_expand_acquisition_authority(relative):
    with pytest.raises(ceph_native.Refusal):
        sources.child_url("https://publisher.example.test/repo", relative)


def recording_openers(monkeypatch):
    contexts, openers = [], []

    def context(**kwargs):
        contexts.append(kwargs)
        return SimpleNamespace(minimum_version=None)

    monkeypatch.setattr(sources.ssl, "create_default_context", context)
    monkeypatch.setattr(sources.tls_trust, "context", lambda certificate: (sources.ssl.create_default_context(cadata=certificate), None))
    monkeypatch.setattr(sources.urllib.request, "build_opener", lambda *handlers: openers.append(handlers) or SimpleNamespace(handlers=handlers))
    return contexts, openers


class Recorder:
    def __init__(self, name, seen):
        self.name, self.seen = name, seen

    def open(self, request, timeout):
        self.seen.append((self.name, request.full_url))
        response = io.BytesIO(b"payload")
        response.status, response.headers, response.geturl = 200, {}, lambda: request.full_url
        return response


class Constructed(Exception):
    pass


def test_fixed_bundle_uses_stdin_and_sanitizes_vendor_output_and_errors():
    source = inspect.getsource(ceph_package_worker)
    assert len(source.encode()) < 32768
    bundle = {name: '\"\"\"Fixed test helper.\"\"\"\n' for name in ceph_package_worker.MODULES}
    bundle["ceph_packages"] += ("\ndef entrypoint(payload, deadline):\n print('private vendor output')\n"
                                " return {'changed': False, 'ready': True, 'planDigest': 'd' * 64}\n")
    envelope = {"sources": bundle, "payload": {"private": "private-input"}}
    result = subprocess.run([sys.executable, "-I", "-c", source], input=json.dumps(envelope).encode(), capture_output=True, check=False, timeout=10)
    assert result.returncode == 0 and result.stderr == b""
    assert json.loads(result.stdout) == {"ok": True, "result": {"changed": False, "ready": True, "planDigest": "d" * 64}}
    envelope["sources"]["ceph_packages"] += "\ndef entrypoint(payload, deadline):\n raise ValueError(payload['private'])\n"
    failed = subprocess.run([sys.executable, "-I", "-c", source], input=json.dumps(envelope).encode(), capture_output=True, check=False, timeout=10)
    assert json.loads(failed.stdout) == {"ok": False, "reason": "packages"}
    assert b"private-input" not in failed.stdout and failed.stderr == b""


TREEINFO = b"""[general]
family = Red Hat Enterprise Linux
version = 9.8
arch = x86_64
[tree]
arch = x86_64
variants = BaseOS,AppStream
[variant-BaseOS]
repository = BaseOS
[variant-AppStream]
repository = AppStream
"""


def metadata_record(data, expanded_size=None, digest=None):
    checksum = digest or hashlib.sha256(data).hexdigest()
    size = expanded_size if expanded_size is not None else len(data)
    xml = ('<data xmlns="http://linux.duke.edu/metadata/repo" type="primary"><open-checksum type="sha256">' + checksum +
           '</open-checksum><open-size>' + str(size) + '</open-size></data>')
    return sources.ET.fromstring(xml)


@pytest.mark.serial
def test_remote_worker_deadline_kills_mutating_descendants_and_retains_decision(tmp_path):
    decision, effect = tmp_path / "decision.json", tmp_path / "unexecuted-effect"

    def blocked_transaction():
        decision.write_text("immutable decision", encoding="utf-8")
        descendant = os.fork()
        if descendant == 0:
            signal.signal(signal.SIGTERM, signal.SIG_IGN)
            time.sleep(0.75)
            effect.write_text("unbounded package mutation", encoding="utf-8")
            os._exit(0)
        while True:
            time.sleep(10)

    started = time.monotonic()
    result = ceph_package_worker.supervise(blocked_transaction, budget=0.2, grace=0.05)
    assert result == {"ok": False, "reason": "package-timeout"}
    assert time.monotonic() - started < 2
    time.sleep(0.75)
    assert decision.read_text(encoding="utf-8") == "immutable decision"
    assert not effect.exists()


@pytest.mark.parametrize("interrupt", [signal.SIGHUP, signal.SIGTERM, signal.SIGINT])
def test_remote_worker_startup_interruption_never_leaves_an_unsupervised_effect(tmp_path, interrupt):
    # Isolate the regression: with the original race a default HUP killed the
    # supervisor while its new worker survived long enough to perform this write.
    effect = tmp_path / "unexecuted-effect"
    fixture = """
import json, os, signal, sys, time
namespace = {"__name__": "fixed_worker_fixture"}
exec(sys.stdin.read(), namespace)
original = os.fork
def interrupted_fork():
    child = original()
    if child:
        os.kill(os.getpid(), int(sys.argv[2]))
    return child
os.fork = interrupted_fork
def delayed_effect():
    time.sleep(0.4)
    with open(sys.argv[1], "w", encoding="utf-8") as output:
        output.write("unbounded package mutation")
    return {"ok": True, "result": {}}
print(json.dumps(namespace["supervise"](delayed_effect, budget=0.1, grace=0.01)))
"""
    result = subprocess.run([sys.executable, "-I", "-c", fixture, str(effect), str(int(interrupt))], input=inspect.getsource(ceph_package_worker).encode(),
                            capture_output=True, check=False, timeout=3)
    assert result.returncode == 0 and result.stderr == b""
    assert json.loads(result.stdout) == {"ok": False, "reason": "package-timeout"}
    time.sleep(0.45)
    assert not effect.exists()


def block(role):
    return SIGNERS[role][0]["keyData"].encode()


class RawKey:
    def __init__(self, fingerprint):
        self.fingerprint, self.raw_key = fingerprint, b"raw-" + fingerprint.encode()


def live_key_doubles(monkeypatch, events, results=None):
    fingerprints = {block(native_resolution.CEPH_SIGNER): ["C" * 40], block(native_resolution.PLATFORM_SIGNER): ["F" * 40, "B" * 40]}
    results = list(results or [])

    def rawkey2infos(stream):
        info = os.fstat(stream.fileno())
        data = stream.read()
        assert stat.S_ISREG(info.st_mode) and info.st_size == len(data)
        events.append(("parse", data))
        return [RawKey(value) for value in fingerprints[data]]

    class TransactionSet:
        def __init__(self, root):
            assert root == "/"

        def pgpImportPubkey(self, key):
            events.append(("import", key))
            return results.pop(0) if results else 0

        def closeDB(self):
            events.append("close-db")

    dnf = SimpleNamespace(crypto=SimpleNamespace(rawkey2infos=rawkey2infos), yum=SimpleNamespace(misc=SimpleNamespace(procgpgkey=lambda raw: raw)),
                          callback=SimpleNamespace(TransactionProgress=object))
    for name, value in (("dnf", dnf), ("dnf.crypto", dnf.crypto), ("dnf.yum", dnf.yum), ("dnf.yum.misc", dnf.yum.misc), ("dnf.callback", dnf.callback),
                        ("rpm", SimpleNamespace(TransactionSet=TransactionSet))):
        monkeypatch.setitem(sys.modules, name, value)
    monkeypatch.setattr(os, "geteuid", lambda: 0)


def live_key_grant(inherited_policy=True):
    request = packages.transaction_request(baseline())
    if not inherited_policy:
        del request["versions"]["inheritedPolicy"]
    return dict(request, plan=plan_fixture(grant=copy.deepcopy(request)), operation="apply", payloads={})


IMPORTED = [("parse", block("ceph")), ("parse", block("platform")), ("import", b"raw-" + b"C" * 40), "close-db",
            ("import", b"raw-" + b"B" * 40), ("import", b"raw-" + b"F" * 40), "close-db"]


@pytest.mark.parametrize("release,machine,valid",
                         [(b'ID=rhel\nVERSION_ID="9.8"\n', "x86_64", True), (b'ID=rhel\nVERSION_ID="9.7"\n', "x86_64", True),
                          (b'ID=fedora\nVERSION_ID=43\n', "x86_64", True), (b'ID=rhel\nVERSION_ID="9.8"\n', "aarch64", False),
                          (b'ID=rhel\nID=rhel\nVERSION_ID="9.8"\n', "x86_64", False)])
def test_actual_guest_platform_is_proved_read_only(release, machine, valid, monkeypatch):
    monkeypatch.setattr(os.path, "islink", lambda path: False)
    monkeypatch.setattr(ceph_native, "read_regular", lambda *args, **kwargs: release)
    monkeypatch.setattr(os, "uname", lambda: SimpleNamespace(machine=machine))
    if valid:
        ACTUAL_PLATFORM()
    else:
        with pytest.raises(ceph_native.Refusal, match="package-platform"):
            ACTUAL_PLATFORM()


@pytest.mark.parametrize("entry,symlink", [("foreign-fsid", False), ("osd", True)])
def test_unknown_or_linked_native_data_cannot_authorize_packages(package_request, tmp_path, entry, symlink):
    path = tmp_path / entry
    if symlink:
        path.symlink_to(tmp_path, target_is_directory=True)
    else:
        path.mkdir(mode=0o700)
    descriptor = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        with pytest.raises(ceph_native.Refusal):
            packages.ceph_directory(descriptor, package_request, False)
    finally:
        os.close(descriptor)


@pytest.fixture
def inherited_boundary(package_request, boundary, monkeypatch):
    plan = boundary.plan

    def prove(record, query):
        assert boundary.journal.records["verified.json"]["policy"] == record
        boundary.events.append("policy-installed")

    def apply(grant, scratch):
        assert grant["versions"]["inheritedPolicy"] == "latest"
        assert set(boundary.journal.records["verified.json"]["policy"]["files"]) == policy.FILES
        boundary.events.append("transaction")
        boundary.state.update(inventorySHA256=plan["afterSHA256"], rootsReady=True)
        return {"changed": True, "planDigest": plan["digest"], "afterSHA256": plan["afterSHA256"]}
    monkeypatch.setattr(policy, "installed", prove)
    monkeypatch.setattr(native_apply, "apply", apply)
    return boundary


def test_native_package_failure_keeps_selection_and_native_cause():
    with pytest.raises(ceph_native.NativeFailure) as caught:
        with packages.phase("package-resolution", "cephadm-ansible-not a version"):
            raise ValueError("No match for argument: cephadm-ansible-not a version; password=synthetic-secret")
    assert caught.value.native_error["coordinate"] == "cephadm-ansible-not a version"
    assert "No match for argument" in caught.value.native_error["cause"]
    assert "synthetic-secret" not in str(caught.value.native_error)


@pytest.mark.parametrize("repository", ["http://mirror.example.test/ceph", "https://user:secret@mirror.example.test/ceph",
                                        "https://mirror.example.test/ceph?token=secret", "https://mirror.example.test/ceph#fragment",
                                        "https://mirror.example.test/%2e%2e/ceph", "https://mirror.example.test:invalid/ceph"])
def test_an_unsafe_repository_origin_refuses_before_any_connection(package_request, monkeypatch, repository):
    calls = []
    monkeypatch.setattr(sources.ssl, "create_default_context", lambda **kwargs: calls.append(kwargs))
    with pytest.raises(ceph_native.Refusal):
        sources.Acquisition(package_request["packages"]["sources"][0], "public-certificate", repository=repository)
    assert calls == []


@pytest.mark.parametrize("change", ["absent", "empty-role", "missing-role", "not-a-key", "duplicate"])
def test_package_worker_refuses_undeclared_or_malformed_signers_before_effect(package_request, monkeypatch, change):
    signers = package_request["packages"]["signers"]
    if change == "absent":
        del package_request["packages"]["signers"]
    elif change == "empty-role":
        signers[native_resolution.PLATFORM_SIGNER] = []
    elif change == "missing-role":
        del signers[native_resolution.CEPH_SIGNER]
    elif change == "not-a-key":
        signers[native_resolution.CEPH_SIGNER][0]["keyData"] = "https://publisher.example.test/keys/ibm.asc"
    else:
        signers[native_resolution.CEPH_SIGNER].append(dict(signers[native_resolution.CEPH_SIGNER][0]))
    monkeypatch.setattr(sources, "Acquisition", lambda *args, **kwargs: pytest.fail("acquisition before signer admission"))
    with pytest.raises(ceph_native.Refusal):
        packages.entrypoint({"request": package_request, "host": "node-1", "private": {"certificate": "public-certificate"}})
