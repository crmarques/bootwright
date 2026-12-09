"""The remote SMB worker: passwords only on stdin, masked readback, exact continuation, declared services and the generated daemons.

Every request, record and native answer here is a synthetic fixture. The scripted monitor answers the shapes the worker reads:
- `smb apply -i -` loads the resources on stdin and answers a result group `{"results": [...], "success": bool}`, each result
  `{"resource": ..., "success": bool, "msg"?: str}`, exiting -EAGAIN unless every result succeeded; an invalid resource is answered
  with its raw input (src/pybind/mgr/smb/module.py:145-193, src/pybind/mgr/smb/results.py:29-37, :68-88, :131-145, v20.2.1);
- `smb show <name> --password-filter=hidden` answers the one matched resource itself, otherwise `{"resources": [...]}`, each
  password as sixteen asterisks (module.py:389-412, src/pybind/mgr/smb/resources.py:37, :770-782); a resource prints its unset
  optional members as null and its defaults filled (resources.py:135-142, :180-183, :216-236, :514-534, :617-658);
- `smb cluster ls` lists the SMB cluster IDs (module.py:195-198);
- `orch ps` rows as DaemonDescription.to_json emits them (src/pybind/mgr/orchestrator/_interface.py:1471-1500), cephadm's daemon type
  for SMB being `smb` (src/cephadm/cephadmlib/daemons/smb.py:552-555);
- `config dump` and `mgr module ls` as the settings block's tests describe them (test_ceph_settings.py).
The controller half drives a recording transport or the real Transport over a fake SSH runner; no material reaches a host.
"""

from __future__ import annotations

import builtins
import base64
import copy
import hashlib
import json
import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_core, ceph_transport, ceph_native, ceph_native_nfs, ceph_native_observe, ceph_native_worker, ceph_smb_native, ceph_tunnel_staging,
)
from ansible_collections.bootwright.core.plugins.modules import ceph_smb
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_tunnel_native as tunnel_native

FSID = "4c0a4300-aa43-458c-86d7-ac2256d1fc00"
OWNER = "apply-123"
DIGEST = "d" * 64
SAMBA = "registry.example.test/example/samba@sha256:" + "b" * 64
METRICS = "registry.example.test/example/samba-metrics@sha256:" + "c" * 64
IMAGES = [{"image": SAMBA, "name": "samba"}, {"image": METRICS, "name": "samba_metrics"}]
SAMBA_KEY = "mgr/cephadm/container_image_samba"
METRICS_KEY = "mgr/cephadm/container_image_samba_metrics"
JOIN_SECRET = "JOIN-PASSWORD-SENTINEL"
USER_SECRETS = ["USER-PASSWORD-SENTINEL-0", "USER-PASSWORD-SENTINEL-1"]
NATIVE_SENTINEL = "NATIVE-MESSAGE-SENTINEL"
REGISTRY_LOGIN = '{"url":"registry.example.test","username":"synthetic-user","password":"REGISTRY-PASSWORD-SENTINEL"}'
TYPES = sorted(ceph_smb_native.TYPES)


def scope(transport="verifiedTunnel"):
    hosts = [{"name": "node-" + str(i), "machine": "machine-" + str(i), "address": "192.0.2." + str(i), "user": "operator", "port": 22,
              "devices": [{"path": "/dev/sda", "serial": "drive-scsi" + str(i), "sizeBytes": 1024 ** 3}], "labels": [], "location": {},
              "selinux": "managed", "sshKeyRef": "fleet-key"} for i in range(1, 4)]
    names = [host["name"] for host in hosts]
    return {"controller": "controller", "version": "ceph-core-v1", "cluster": "example", "owner": OWNER, "fsid": FSID,
            "image": "registry.example.test/example/ceph@sha256:" + "a" * 64,
            "cephadm": {"path": "/usr/sbin/cephadm", "packageVersion": "synthetic-package"},
            "release": "synthetic-release", "ansiblePackageVersion": "synthetic-ansible", "packageRepository": "https://publisher.example.test/ceph",
            "bootstrap": "node-1", "monIP": "192.0.2.1", "clusterSSHUser": "operator", "clusterSSHTransport": transport,
            "clusterKeyRef": "cluster-key", "registryRef": "registry-key", "registry": "registry.example.test", "callHome": "disabled",
            "publicNetworks": ["192.0.2.0/24"], "clusterNetworks": [], "hosts": hosts, "auxiliary": copy.deepcopy(IMAGES),
            "services": [{"service_type": "mon", "placement": {"hosts": names}}, {"service_type": "mgr", "placement": {"hosts": names, "count": 2}},
                         {"service_type": "osd", "service_id": "data", "placement": {"hosts": names}, "spec": {"data_devices": {"paths": ["/dev/sda"]}}}]}


def service(hosts=("node-1", "node-2"), clustered=False):
    return {"clustered": clustered, "hosts": list(hosts), "name": "smb.files"}


def request(resource_type, transport="verifiedTunnel", **served):
    """One completed request of a resource type, as the Go SMB capability completes it."""
    base = {"cluster": "example", "controller": "controller", "machines": ["machine-1", "machine-2", "machine-3"],
            "object": "smb-" + resource_type.split(".")[-1], "resourceType": resource_type, "scope": scope(transport), "version": "ceph-smb-v1",
            "budgets": {"bootstrapCallSeconds": 1860, "marginSeconds": 60, "nativeCallSeconds": 660, "readinessWaitSeconds": 900},
            "bindings": [], "hostSecretRefs": ["fleet-key"], "registryRef": "registry-key"}
    if resource_type == "ceph.smb.cluster":
        native = {"resource_type": resource_type, "cluster_id": "files", "auth_mode": "user", "placement": {"count": 2, "hosts": ["node-2", "node-1"]},
                  "user_group_settings": [{"ref": "users"}]}
        return dict(base, id="files", native=native, service=served.get("service", service()), clusterIDs=["files"], images=copy.deepcopy(IMAGES))
    if resource_type == "ceph.smb.share":
        native = {"resource_type": resource_type, "cluster_id": "files", "share_id": "docs", "cephfs": {"volume": "files", "subvolume": "docs"}}
        return dict(base, id="docs", native=native, service=served.get("service", service()), clusterIDs=["files"], images=copy.deepcopy(IMAGES))
    if resource_type == "ceph.smb.join.auth":
        native = {"resource_type": resource_type, "auth_id": "join", "auth": {"username": "operator"}}
        return dict(base, id="join", native=native, bindings=[{"path": "/auth/password", "secretRef": "join-password"}])
    native = {"resource_type": resource_type, "users_groups_id": "users", "values": {"users": [{"name": "smbuser"}, {"name": "other"}], "groups": []}}
    bindings = [{"path": "/values/users/0/password", "secretRef": "smb-user-password"}, {"path": "/values/users/1/password", "secretRef": "smb-other-password"}]
    return dict(base, id="users", native=native, bindings=bindings)


def private_of(value):
    if value["resourceType"] == "ceph.smb.join.auth":
        return {"smbSecret0": JOIN_SECRET}
    if value["resourceType"] == "ceph.smb.usersgroups":
        return {"smbSecret0": USER_SECRETS[0], "smbSecret1": USER_SECRETS[1]}
    return {}


def marker(record, value):
    kind = value["resourceType"]
    cluster = value["native"].get("cluster_id") if kind == "ceph.smb.share" else None
    digest = hashlib.sha256(ceph_native.canonical([kind, cluster, value["id"]])).hexdigest()
    return f"smb~{record}~{digest}.json"


def name_of(value):
    native = value["native"]
    prefix = native["cluster_id"] + "." if value["resourceType"] == "ceph.smb.share" else ""
    return value["resourceType"] + "." + prefix + value["id"]


def masked(value):
    if isinstance(value, dict):
        return {key: ceph_smb_native.MASK if key == "password" else masked(item) for key, item in value.items()}
    if isinstance(value, list):
        return [masked(item) for item in value]
    return value


def simplified(resource):
    """The resource as the manager prints it: defaults filled, unset optional members null (resources.py:135-142, :216-236, :514-534)."""
    value = dict(copy.deepcopy(resource), intent="present")
    kind = value["resource_type"]
    if kind == "ceph.smb.share":
        value.update(name=value.get("name") or value["share_id"], readonly=value.get("readonly", False), browseable=value.get("browseable", True),
                     restrict_access=value.get("restrict_access", False), comment=None, max_connections=None, custom_smb_share_options=None,
                     login_control=[dict({"category": "user", "access": "read"}, **entry) for entry in value["login_control"]]
                     if value.get("login_control") else None)
        value["cephfs"] = dict({"path": "/", "subvolumegroup": "", "subvolume": "", "provider": "samba-vfs"}, **value["cephfs"])
    elif kind == "ceph.smb.cluster":
        value.update(custom_smb_global_options=None, custom_ports=None, bind_addrs=None, remote_control=None, domain_settings=None,
                     custom_dns=None, public_addrs=value.get("public_addrs"))
        value["user_group_settings"] = [dict({"source_type": "resource"}, **entry) for entry in value["user_group_settings"]]
    else:
        value["linked_to_cluster"] = None
    return value


def cluster_resource(**changes):
    return dict(simplified(request("ceph.smb.cluster")["native"]), **changes)


def entry(name, value):
    return {"section": "mgr", "name": name, "value": value, "level": "advanced", "can_update_at_runtime": True, "mask": ""}


def daemon(host="node-1", identifier=None, status=1, digests=(SAMBA,), service_name="smb.files"):
    return {"daemon_type": "smb", "daemon_id": identifier or "files.0.0." + host + ".abcdef", "hostname": host, "service_name": service_name,
            "status": status, "status_desc": NATIVE_SENTINEL, "container_image_digests": list(digests)}


def decoded(resource):
    """The manager's base64 input filter applied to one resource's passwords (src/pybind/mgr/smb/resources.py convert)."""
    resource = copy.deepcopy(resource)
    auth = resource.get("auth") if isinstance(resource.get("auth"), dict) else None
    if auth is not None and "password" in auth:
        auth["password"] = base64.b64decode(auth["password"], validate=True).decode("utf-8")
    values = resource.get("values") if isinstance(resource.get("values"), dict) else None
    for user in (values or {}).get("users", []):
        if "password" in user:
            user["password"] = base64.b64decode(user["password"], validate=True).decode("utf-8")
    return resource


class Monitor:
    """A scripted cluster: reads answer from its tables, `smb apply` stores the resource, every other command is a logged mutation."""

    def __init__(self, enabled=("iostat", "smb"), always_on=("balancer",), config=None):
        self.enabled, self.always_on = list(enabled), list(always_on)
        self.config = [entry(SAMBA_KEY, SAMBA), entry(METRICS_KEY, METRICS)] if config is None else list(config)
        self.resources, self.cluster_ids, self.services, self.daemons = {}, ["files"], [], []
        self.log, self.mutations, self.answer, self.stores_answered = [], [], None, False

    def run(self, argv, data=b"", timeout=60):
        del timeout
        command = tuple(argv[argv.index("--format") + 2:])
        self.log.append((command, data))
        if command == ("fsid",):
            return 0, json.dumps({"fsid": FSID}).encode()
        if command == ("mgr", "dump"):
            return 0, json.dumps({"available": True, "active_gid": 4100}).encode()
        if command == ("orch", "status"):
            return 0, json.dumps({"available": True, "backend": "cephadm"}).encode()
        if command == ("mgr", "module", "ls"):
            return 0, json.dumps({"always_on_modules": self.always_on, "enabled_modules": self.enabled, "disabled_modules": []}).encode()
        if command == ("config", "dump"):
            return 0, json.dumps(self.config).encode()
        if command == ("orch", "ls"):
            return 0, json.dumps(self.services).encode() if self.services else b"No services reported\n"
        if command == ("orch", "ps"):
            return 0, json.dumps(self.daemons).encode()
        if command == ("smb", "cluster", "ls"):
            return 0, json.dumps(self.cluster_ids).encode()
        if command[:2] == ("smb", "show"):
            found = self.resources.get(command[2])
            return 0, json.dumps(masked(found) if found is not None else {"resources": []}).encode()
        if command[:2] == ("smb", "apply"):
            return self.apply(data, command)
        self.mutations.append(command)
        return 0, b""

    def apply(self, data, command=("smb", "apply", "-i", "-", "--password-filter=base64", "--password-filter-out=hidden")):
        if self.answer is not None:
            if self.stores_answered:
                self.store(data, command)
            code, stdout, stderr = self.answer
            return code, ceph_native.NativeOutput(stdout, stderr)
        stored = self.store(data, command)
        if "--password-filter=none" in command and "--password-filter-out=hidden" in command:
            # 20.2.1's _apply_res stores the resource, then logs the unset in_op while hiding the answer's passwords.
            return 22, ceph_native.NativeOutput(b"", b"Error EINVAL: Traceback ... UnboundLocalError: local variable 'in_op' referenced before assignment")
        results = [{"resource": masked(item), "success": True} for item in stored]
        return 0, json.dumps({"results": results, "success": True}).encode()

    def store(self, data, command=("--password-filter=base64",)):
        stored = []
        for resource in json.loads(data)["resources"]:
            if "--password-filter=base64" in command:
                resource = decoded(resource)
            kind = resource["resource_type"]
            prefix = resource["cluster_id"] + "." if kind == "ceph.smb.share" else ""
            self.resources[kind + "." + prefix + resource[ceph_smb_native.TYPES[kind]]] = simplified(resource)
            stored.append(simplified(resource))
        return stored


class Markers:
    path = "/private/cluster"

    def __init__(self, records=None, owned=True):
        self.records, self.writes, self._owned = dict(records or {}), [], owned

    def owned(self):
        return self._owned

    def read(self, name="cluster~owner.json"):
        return copy.deepcopy(self.records.get(name))

    def confirm_durable(self, name, expected):
        assert self.read(name) == expected

    def write(self, name, value):
        assert name not in self.records or self.records[name] == value
        self.writes.append((name, copy.deepcopy(value)))
        self.records[name] = copy.deepcopy(value)


def worker(value, monitor, markers=None):
    native = tunnel_native.custody_held(ceph_smb_native.SMBWorker(value, "node-1", run=monitor.run, markers=markers or Markers()))
    elapsed = [0.0]
    native.clock = lambda: elapsed[0]
    native.pause = lambda seconds: elapsed.__setitem__(0, elapsed[0] + seconds)
    return native


def intent(value):
    return {"bindings": [binding["path"] for binding in value["bindings"]], "fsid": FSID, "native": value["native"], "object": value["object"],
            "owner": OWNER, "resource": name_of(value)}


def records(value, attempt=True, applied=False):
    result = {}
    if attempt:
        result[marker("attempt", value)] = intent(value)
    if applied:
        result[marker("applied", value)] = intent(value)
    return result


def present(monitor, value):
    monitor.resources[name_of(value)] = simplified(value["native"])


def smb_commands(monitor):
    return [command for command, unused in monitor.log if command[:1] == ("smb",)]


def applies(monitor):
    return [(command, data) for command, data in monitor.log if command[:2] == ("smb", "apply")]


def test_smb_apply_puts_secrets_only_on_stdin():
    for kind, secrets in (("ceph.smb.join.auth", [JOIN_SECRET]), ("ceph.smb.usersgroups", USER_SECRETS)):
        value, monitor, markers = request(kind), Monitor(), Markers()
        result = worker(value, monitor, markers).smb_apply(private_of(value))
        assert result == {"changed": True}
        sent = applies(monitor)
        assert len(sent) == 1
        assert all(base64.b64encode(secret.encode()) in sent[0][1] and secret.encode() not in sent[0][1] for secret in secrets)
        for secret in secrets:
            assert all(secret not in repr(command) for command, unused in monitor.log)
            assert all(data == b"" for command, data in monitor.log if command[:2] != ("smb", "apply"))
            assert secret not in repr(markers.writes) and secret not in repr(result)
        assert [name for name, unused in markers.writes] == [marker("attempt", value), marker("applied", value)]


@pytest.mark.parametrize("kind", TYPES)
def test_every_smb_command_hides_passwords_in_output(kind):
    value, monitor, markers = request(kind), Monitor(), Markers()
    if kind == "ceph.smb.share":
        monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
        monitor.daemons = [daemon("node-1"), daemon("node-2")]
    worker(value, monitor, markers).smb_apply(private_of(value))
    observed = worker(value, monitor, markers).smb_observe()
    assert observed["ready"] is True
    for command in smb_commands(monitor):
        if command[:2] == ("smb", "apply"):
            assert command == ("smb", "apply", "-i", "-", "--password-filter=base64", "--password-filter-out=hidden")
        elif command[:2] == ("smb", "show"):
            assert command[3:] == ("--password-filter=hidden",)
        else:
            assert command == ("smb", "cluster", "ls")
    assert len(applies(monitor)) == 1


def test_smb_show_refuses_an_unmasked_password():
    value, monitor = request("ceph.smb.join.auth"), Monitor()
    monitor.resources[name_of(value)] = simplified(dict(value["native"], auth={"username": "operator", "password": JOIN_SECRET}))
    original = monitor.run

    def cleartext(argv, data=b"", timeout=60):
        command = tuple(argv[argv.index("--format") + 2:])
        if command[:2] == ("smb", "show"):
            monitor.log.append((command, data))
            return 0, json.dumps(monitor.resources[command[2]]).encode()
        return original(argv, data, timeout)

    monitor.run = cleartext
    with pytest.raises(ceph_native.Refusal, match="^native-output$") as caught:
        worker(value, monitor, Markers(records(value))).smb_observe()
    assert JOIN_SECRET not in repr(vars(caught.value)) and JOIN_SECRET not in repr(caught.value.args)


@pytest.mark.parametrize("kind", TYPES)
def test_existing_resource_without_marker_refuses_identity(kind):
    value, monitor, markers = request(kind), Monitor(), Markers()
    present(monitor, value)
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
        worker(value, monitor, markers).smb_apply(private_of(value))
    assert caught.value.native_error["cause"] == name_of(value) + " has no creation record of this operation"
    assert applies(monitor) == [] and markers.writes == []
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$"):
        worker(value, monitor, markers).smb_observe()


@pytest.mark.parametrize("kind", ["ceph.smb.cluster", "ceph.smb.usersgroups"])
def test_smb_apply_continues_after_an_interruption(kind):
    value = request(kind)
    applied_name = marker("applied", value)
    monitor, markers = Monitor(), Markers(records(value))
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
    assert len(applies(monitor)) == 1 and [name for name, unused in markers.writes] == [applied_name]
    monitor, markers = Monitor(), Markers(records(value))
    present(monitor, value)
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
    assert applies(monitor) == [] and [name for name, unused in markers.writes] == [applied_name]
    markers = Markers(records(value, applied=True))
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": False}
    assert applies(monitor) == [] and markers.writes == [] and monitor.mutations == []
    for phrase, change in (("that this operation created is gone", lambda m: m.resources.clear()),
                           ("that this operation created changed", lambda m: m.resources[name_of(value)].update(intent="present", **changed(kind)))):
        monitor, markers = Monitor(), Markers(records(value, applied=True))
        present(monitor, value)
        change(monitor)
        with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
            worker(value, monitor, markers).smb_apply(private_of(value))
        assert caught.value.native_error["cause"] == name_of(value) + " " + phrase
        assert applies(monitor) == [] and markers.writes == []


def changed(kind):
    if kind == "ceph.smb.cluster":
        return {"auth_mode": "active-directory"}
    return {"values": {"users": [{"name": "smbuser", "password": "x"}], "groups": []}}


@pytest.mark.parametrize("phase", ["smb_apply", "smb_observe"])
def test_a_differing_attempt_record_refuses_identity(phase):
    value = request("ceph.smb.cluster")
    attempt_name, applied_name = marker("attempt", value), marker("applied", value)
    foreign = [{attempt_name: dict(intent(value), owner="apply-456")},
               {attempt_name: intent(value), applied_name: dict(intent(value), owner="apply-456")},
               {attempt_name: intent(value), applied_name: dict(intent(value), native=dict(value["native"], auth_mode="active-directory"))}]
    for planted in foreign:
        monitor, markers = Monitor(), Markers(planted)
        present(monitor, value)
        with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
            getattr(worker(value, monitor, markers), phase)(*([{}] if phase == "smb_apply" else []))
        assert caught.value.native_error["cause"] == name_of(value) + " is not the resource this operation attempted"
        assert applies(monitor) == [] and markers.writes == [] and monitor.mutations == []


@pytest.mark.parametrize("kind", TYPES)
def test_an_attempted_resource_another_actor_rewrote_refuses_identity(kind):
    value, monitor = request(kind), Monitor()
    markers = Markers(records(value))
    present(monitor, value)
    monitor.resources[name_of(value)].update(REWRITTEN[kind])
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
        worker(value, monitor, markers).smb_apply(private_of(value))
    assert caught.value.native_error["cause"] == name_of(value) + " is not the resource this operation attempted"
    assert applies(monitor) == [] and markers.writes == [] and monitor.mutations == []


@pytest.mark.parametrize("kind", TYPES)
def test_an_attempted_resource_without_its_applied_record_observes_partial(kind):
    value, monitor = request(kind), Monitor()
    present(monitor, value)
    if kind == "ceph.smb.share":
        monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
        monitor.daemons = [daemon("node-1"), daemon("node-2")]
    observed = worker(value, monitor, Markers(records(value))).smb_observe()
    assert observed["owned"] is True and observed["exists"] is True
    assert observed["ready"] is False and observed["partial"] is True and observed["resource"] == name_of(value)
    assert monitor.mutations == []


def unsuccessful_answers(value):
    echoed = dict(value["native"], auth={"username": "operator", "password": JOIN_SECRET})
    failed = {"results": [{"resource": echoed, "msg": NATIVE_SENTINEL, "success": False}], "success": False}
    good = {"resource": masked(simplified(value["native"])), "success": True}
    other = dict(good, resource=dict(good["resource"], auth_id="other"))
    return [(11, json.dumps(failed).encode(), NATIVE_SENTINEL.encode()),
            (0, json.dumps(dict(failed, results=[dict(failed["results"][0])])).encode(), b""),
            (0, json.dumps({"results": [good, good], "success": True}).encode(), b""),
            (0, json.dumps({"results": [other], "success": True}).encode(), b""),
            (0, b"not json " + NATIVE_SENTINEL.encode(), b""),
            (11, json.dumps({"results": [good], "success": True}).encode(), NATIVE_SENTINEL.encode())]


@pytest.mark.parametrize("stored", [False, True])
@pytest.mark.parametrize("index", range(6))
def test_unsuccessful_apply_result_refuses_without_native_message(index, stored):
    value, monitor, markers = request("ceph.smb.join.auth"), Monitor(), Markers()
    monitor.answer, monitor.stores_answered = unsuccessful_answers(value)[index], stored
    with pytest.raises(ceph_native.Refusal, match="^smb-result$") as caught:
        worker(value, monitor, markers).smb_apply(private_of(value))
    assert caught.type is ceph_native.Refusal and not hasattr(caught.value, "native_error")
    assert NATIVE_SENTINEL not in repr(vars(caught.value)) and JOIN_SECRET not in repr(vars(caught.value))
    assert caught.value.__cause__ is None and caught.value.__context__ is None
    assert [name for name, unused in markers.writes] == [marker("attempt", value)]


REWRITTEN = {
    "ceph.smb.cluster": {"auth_mode": "active-directory"},
    "ceph.smb.share": {"readonly": True},
    "ceph.smb.join.auth": {"auth": {"username": "other", "password": "x"}},
    "ceph.smb.usersgroups": {"values": {"users": [{"name": "smbuser", "password": "x"}], "groups": []}},
}


@pytest.mark.parametrize("rewritten", [False, True])
@pytest.mark.parametrize("kind", TYPES)
def test_successful_apply_answer_without_the_resource_read_back_refuses_result(kind, rewritten):
    value, monitor, markers = request(kind), Monitor(), Markers()
    good = {"resource": masked(simplified(value["native"])), "success": True}
    monitor.answer, monitor.stores_answered = (0, json.dumps({"results": [good], "success": True}).encode(), b""), rewritten
    original = monitor.store

    def store(data, command=("--password-filter=base64",)):
        stored = original(data, command)
        monitor.resources[name_of(value)].update(copy.deepcopy(REWRITTEN[kind]))
        return stored

    monitor.store = store
    with pytest.raises(ceph_native.Refusal, match="^smb-result$") as caught:
        worker(value, monitor, markers).smb_apply(private_of(value))
    assert caught.type is ceph_native.Refusal and not hasattr(caught.value, "native_error")
    assert len(applies(monitor)) == 1 and (name_of(value) in monitor.resources) is rewritten
    assert [name for name, unused in markers.writes] == [marker("attempt", value)]


REFUSED_LEAVES = {
    "ceph.smb.cluster": {"client_compat": "strict"},
    "ceph.smb.share": {"custom_smb_share_options": {"x": "y"}},
    "ceph.smb.join.auth": {"linked_to_cluster": "files"},
    "ceph.smb.usersgroups": {"linked_to_cluster": "files"},
}


@pytest.mark.parametrize("kind", TYPES)
def test_observing_an_attempted_resource_with_a_refused_leaf_refuses_identity(kind):
    value, monitor = request(kind), Monitor()
    present(monitor, value)
    monitor.resources[name_of(value)].update(REFUSED_LEAVES[kind])
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
        worker(value, monitor, Markers(records(value))).smb_observe()
    assert caught.value.native_error["cause"] == name_of(value) + " holds a field Bootwright does not realize"


def test_observing_a_changed_leaf_of_an_applied_resource_refuses_identity():
    value, monitor = request("ceph.smb.share"), Monitor()
    present(monitor, value)
    monitor.resources[name_of(value)]["readonly"] = True
    markers = Markers(records(value, applied=True))
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
        worker(value, monitor, markers).smb_observe()
    assert caught.value.native_error["cause"] == name_of(value) + " changed after this operation applied it"
    assert not applies(monitor) and not markers.writes


@pytest.mark.parametrize("kind", ["ceph.smb.cluster", "ceph.smb.share"])
@pytest.mark.parametrize("foreign", ["cluster", "service"])
def test_undeclared_smb_cluster_refuses_foreign_service(kind, foreign):
    value, monitor, markers = request(kind), Monitor(), Markers()
    if foreign == "cluster":
        monitor.cluster_ids = ["files", "other"]
    else:
        monitor.services = [{"service_type": "smb", "service_name": "smb.files"}, {"service_type": "smb", "service_name": "smb.other"}]
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$") as caught:
        worker(value, monitor, markers).smb_apply({})
    assert caught.value.native_error["cause"] == ("SMB cluster other" if foreign == "cluster" else "service smb.other")
    assert applies(monitor) == [] and markers.writes == []
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$"):
        worker(value, monitor, markers).smb_observe()


@pytest.mark.parametrize("kind", ["ceph.smb.join.auth", "ceph.smb.usersgroups"])
def test_unserved_resources_issue_no_cluster_listing(kind):
    value, monitor = request(kind), Monitor()
    monitor.cluster_ids = ["other"]
    worker(value, monitor).smb_apply(private_of(value))
    assert ("smb", "cluster", "ls") not in smb_commands(monitor)
    assert all(command not in (("orch", "ls"), ("config", "dump")) for command, unused in monitor.log)


@pytest.mark.parametrize("kind", ["ceph.smb.cluster", "ceph.smb.share"])
def test_smb_blocks_verify_samba_images_before_the_first_share(kind):
    for config, missing in (([], SAMBA_KEY + ", " + METRICS_KEY), ([entry(SAMBA_KEY, SAMBA)], METRICS_KEY)):
        value, monitor, markers = request(kind), Monitor(config=config), Markers()
        with pytest.raises(ceph_native.NativeFailure, match="^foreign-image$") as caught:
            worker(value, monitor, markers).smb_apply({})
        assert caught.value.native_error["cause"] == missing
        assert applies(monitor) == [] and monitor.mutations == [] and markers.writes == []
    value, monitor = request(kind), Monitor()
    worker(value, monitor).smb_apply({})
    assert len(applies(monitor)) == 1 and monitor.mutations == []
    value = request(kind)
    value["images"][0]["image"] = "registry.example.test/example/samba@sha256:" + "e" * 64
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        worker(value, Monitor()).smb_apply({})


def test_foreign_samba_image_value_refuses_without_overwrite():
    other = "registry.example.test/example/samba@sha256:" + "f" * 64
    value, monitor, markers = request("ceph.smb.share"), Monitor(config=[entry(SAMBA_KEY, other), entry(METRICS_KEY, METRICS)]), Markers()
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-image$") as caught:
        worker(value, monitor, markers).smb_apply({})
    assert caught.value.native_error["cause"] == SAMBA_KEY and "f" * 64 not in repr(caught.value.native_error)
    assert monitor.mutations == [] and applies(monitor) == [] and markers.writes == []


@pytest.mark.parametrize("kind", TYPES)
def test_smb_module_disabled_refuses_before_any_effect(kind):
    value, monitor, markers = request(kind), Monitor(enabled=("iostat",), always_on=("balancer",)), Markers()
    with pytest.raises(ceph_native.Refusal, match="^smb-module-disabled$"):
        worker(value, monitor, markers).smb_apply(private_of(value))
    assert smb_commands(monitor) == [] and markers.writes == []
    with pytest.raises(ceph_native.Refusal, match="^smb-module-disabled$"):
        worker(value, monitor, markers).smb_observe()
    value, monitor = request(kind), Monitor(enabled=("iostat",), always_on=("balancer", "smb"))
    if kind == "ceph.smb.share":
        monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
    assert worker(value, monitor).smb_apply(private_of(value)) == {"changed": True}


def test_ownership_is_proved_before_any_read():
    value, monitor = request("ceph.smb.cluster"), Monitor()
    with pytest.raises(ceph_native.Refusal, match="^ownership$"):
        worker(value, monitor, Markers(owned=False)).smb_apply({})
    assert monitor.log == []
    monitor.run = lambda argv, data=b"", timeout=60: (0, json.dumps({"fsid": "4c0a4300-aa43-458c-86d7-ac2256d1fc01"}).encode())
    with pytest.raises(ceph_native.Refusal, match="^ownership$"):
        worker(value, monitor).smb_observe()


def share_shapes():
    value = request("ceph.smb.share")
    native = value["native"]
    full = simplified(native)
    objects = dict(full, extra_leaf={"x": "y"})
    return value, [full, {key: item for key, item in full.items() if item is not None}, objects]


def test_smb_readback_accepts_native_shapes_and_refuses_refused_leaves():
    value, shapes = share_shapes()
    native = worker(value, Monitor())
    for shape in shapes:
        assert native.matches(shape) is True
    assert native.matches(dict(shapes[0], readonly=True)) is False
    assert native.matches(dict(shapes[0], name="Other")) is False
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$") as caught:
        native.matches(dict(shapes[0], custom_smb_share_options={"x": "y"}))
    assert caught.value.native_error["cause"] == name_of(value) + " holds a field Bootwright does not realize"
    for empty in ({}, []):
        assert native.matches(dict(shapes[0], custom_smb_share_options=empty)) is True
    controlled = request("ceph.smb.share")
    controlled["native"]["login_control"] = [{"name": "alice"}]
    native = worker(controlled, Monitor())
    filled = simplified(controlled["native"])
    assert filled["login_control"] == [{"name": "alice", "category": "user", "access": "read"}]
    assert native.matches(filled) is True
    assert native.matches(dict(filled, login_control=[{"name": "alice", "category": "user", "access": "read-write"}])) is False
    cluster = request("ceph.smb.cluster")
    native = worker(cluster, Monitor())
    observed = cluster_resource(client_compat="default", placement={"count": 2, "hosts": [{"hostname": "node-1", "network": "", "name": ""}, "node-2"]})
    assert native.matches(observed) is True
    cluster["native"]["custom_dns"] = ["192.0.2.53", "192.0.2.52"]
    assert worker(cluster, Monitor()).matches(cluster_resource(custom_dns=["192.0.2.52", "192.0.2.53"])) is True
    assert worker(cluster, Monitor()).matches(cluster_resource(custom_dns=["192.0.2.52"])) is False
    with pytest.raises(ceph_native.Refusal, match="^native-output$"):
        native.matches(cluster_resource(placement={"count": 2, "hosts": [{"hostname": "node-1", "network": "192.0.2.0/24"}, "node-2"]}))
    with pytest.raises(ceph_native.NativeFailure, match="^smb-identity$"):
        native.matches(cluster_resource(client_compat="strict"))
    users = request("ceph.smb.usersgroups")
    native = worker(users, Monitor())
    stored = masked(simplified(dict(users["native"], values={"users": [{"name": "smbuser", "password": "p"}, {"name": "other", "password": "q"}],
                                                             "groups": []})))
    assert native.matches(stored) is True
    with pytest.raises(ceph_native.Refusal, match="^native-output$"):
        native.matches(dict(stored, values={"users": [{"name": "smbuser", "password": USER_SECRETS[0]}, stored["values"]["users"][1]], "groups": []}))
    with pytest.raises(ceph_native.Refusal, match="^native-output$"):
        native.matches(dict(stored, extra={"password": ceph_smb_native.MASK}))


def test_smb_show_answers_one_resource_itself_or_in_a_list():
    value, monitor = request("ceph.smb.cluster"), Monitor()
    native = worker(value, monitor)
    assert native.show() is None
    present(monitor, value)
    assert native.show() == simplified(value["native"])
    listed = {"resources": [simplified(value["native"])]}
    for answer, reason in ((listed, None), ({"resources": [listed["resources"][0]] * 2}, "native-output"),
                           (dict(listed["resources"][0], cluster_id="other"), "native-output"), ([], "native-output")):
        native.run = lambda argv, data=b"", timeout=60, answer=answer: (0, json.dumps(answer).encode())
        if reason is None:
            assert native.show() == listed["resources"][0]
        else:
            with pytest.raises(ceph_native.Refusal, match="^" + reason + "$"):
                native.show()


def test_cluster_observation_reads_no_daemons():
    value, monitor = request("ceph.smb.cluster"), Monitor()
    present(monitor, value)
    observed = worker(value, monitor, Markers(records(value, applied=True))).smb_observe()
    assert observed["ready"] is True and observed["daemons"] == [] and observed["blocking"] == [] and observed["directory"] is False
    assert all(command != ("orch", "ps") for command, unused in monitor.log)


def observed_share(daemons, cluster=None, reach=True, monkeypatch=None, served=None):
    value = request("ceph.smb.share", service=served or service())
    monitor = Monitor()
    present(monitor, value)
    monitor.resources["ceph.smb.cluster.files"] = cluster if cluster is not None else cluster_resource()
    monitor.daemons = daemons + [{"daemon_type": "mon", "daemon_id": "node-1", "hostname": "node-1", "status": 1}]
    if monkeypatch is not None:
        monkeypatch.setattr(ceph_native_nfs, "reachable", lambda host, port: reach and port == 445 and host == "192.0.2.80")
    return worker(value, monitor, Markers(records(value, applied=True))).smb_observe()


def test_share_daemons_must_run_on_eligible_hosts_with_the_frozen_image(monkeypatch):
    result = observed_share([daemon("node-2"), daemon("node-1")])
    assert result["ready"] is True and result["blocking"] == []
    assert result["daemons"] == [{"host": "node-1", "name": "smb.files.0.0.node-1.abcdef", "service": "smb.files"},
                                 {"host": "node-2", "name": "smb.files.0.0.node-2.abcdef", "service": "smb.files"}]
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$") as caught:
        observed_share([daemon("node-1"), daemon("node-3")])
    assert caught.value.native_error["cause"] == "daemon smb.files.0.0.node-3.abcdef"
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$"):
        observed_share([daemon("node-1", service_name="smb.other")])
    with pytest.raises(ceph_native.Refusal, match="^artifact$"):
        observed_share([daemon("node-1", digests=("registry.example.test/example/samba@sha256:" + "e" * 64,))])
    result = observed_share([daemon("node-1"), daemon("node-2", status=0, digests=())])
    assert result["ready"] is False and result["partial"] is True and result["blocking"] == ["smb@smb.files"]
    assert NATIVE_SENTINEL not in json.dumps(result)
    for stopped in (0, -1, "1", None):
        result = observed_share([daemon("node-1"), daemon("node-2", status=stopped)])
        assert result["ready"] is False and result["blocking"] == ["smb@smb.files"] and len(result["daemons"]) == 2
    one = cluster_resource(placement={"count": 1, "hosts": ["node-1", "node-2"]})
    assert observed_share([daemon("node-1")], cluster=one)["ready"] is True
    clustered = service(clustered=True)
    vip = cluster_resource(clustering="always", public_addrs=[{"address": "192.0.2.80/24"}])
    result = observed_share([daemon("node-1"), daemon("node-2")], cluster=vip, reach=False, monkeypatch=monkeypatch, served=clustered)
    assert result["ready"] is False and result["blocking"] == ["vip@smb.files"]
    result = observed_share([daemon("node-1"), daemon("node-2")], cluster=vip, reach=True, monkeypatch=monkeypatch, served=clustered)
    assert result["ready"] is True and result["blocking"] == []
    assert all(ceph_smb_native.PENDING.fullmatch(item) for item in ["smb@smb.files", "vip@smb.files"])


def test_share_apply_reads_no_daemon_and_observation_refuses_a_stray_one():
    value, monitor, markers = request("ceph.smb.share"), Monitor(), Markers()
    monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
    monitor.daemons = [daemon("node-1"), daemon("node-3")]
    assert worker(value, monitor, markers).smb_apply({}) == {"changed": True}
    assert len(applies(monitor)) == 1 and all(command != ("orch", "ps") for command, unused in monitor.log)
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$") as caught:
        worker(value, monitor, markers).smb_observe()
    assert caught.value.native_error["cause"] == "daemon smb.files.0.0.node-3.abcdef"


def test_share_readiness_ignores_daemons_of_another_declared_smb_cluster():
    value = request("ceph.smb.share")
    value["clusterIDs"] = ["files", "zeta"]
    monitor = Monitor()
    monitor.cluster_ids = ["files", "zeta"]
    monitor.services = [{"service_type": "smb", "service_name": "smb.files"}, {"service_type": "smb", "service_name": "smb.zeta"}]
    present(monitor, value)
    monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
    zeta = daemon("node-3", identifier="zeta.0.0.node-3.abcdef", status=0, digests=(), service_name="smb.zeta")
    monitor.daemons = [daemon("node-1"), daemon("node-2"), zeta]
    result = worker(value, monitor, Markers(records(value, applied=True))).smb_observe()
    assert result["ready"] is True and result["blocking"] == []
    assert [item["name"] for item in result["daemons"]] == ["smb.files.0.0.node-1.abcdef", "smb.files.0.0.node-2.abcdef"]
    monitor.daemons = [daemon("node-1"), daemon("node-2"), dict(zeta, service_name="smb.other")]
    with pytest.raises(ceph_native.NativeFailure, match="^foreign-service$"):
        worker(value, monitor, Markers(records(value, applied=True))).smb_observe()


def test_a_share_of_an_active_directory_cluster_reports_its_directory():
    result = observed_share([], cluster=cluster_resource(auth_mode="active-directory"))
    assert result["directory"] is True and result["ready"] is False and result["blocking"] == ["smb@smb.files"]
    value = request("ceph.smb.share")
    monitor = Monitor()
    present(monitor, value)
    result = worker(value, monitor, Markers(records(value, applied=True))).smb_observe()
    assert result["ready"] is False and result["directory"] is False and result["blocking"] == ["smb@smb.files"]


def observations(kind):
    """Absent, attempted, applied and ready observations of one type."""
    value = request(kind)
    found = []
    monitor = Monitor()
    if kind == "ceph.smb.share":
        monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
        monitor.daemons = [daemon("node-1"), daemon("node-2")]
    found.append(worker(value, monitor).smb_observe())
    found.append(worker(value, monitor, Markers(records(value))).smb_observe())
    markers = Markers()
    worker(value, monitor, markers).smb_apply(private_of(value))
    found.append(worker(value, monitor, markers).smb_observe())
    monitor.resources.pop(name_of(value))
    found.append(worker(value, monitor, markers).smb_observe())
    return value, found


@pytest.mark.parametrize("kind", TYPES)
def test_smb_evidence_is_closed_and_secret_free(kind):
    value, found = observations(kind)
    absent, attempted, ready, gone = found
    assert absent["exists"] is False and absent["resource"] == "" and absent["daemons"] == [] and absent["blocking"] == []
    assert attempted["partial"] is True and attempted["resource"] == ""
    assert ready["ready"] is True and ready["resource"] == name_of(value)
    assert gone["ready"] is False and gone["partial"] is True and gone["resource"] == ""
    for observation in found:
        assert set(observation) == ceph_core.SMB_EVIDENCE - {"request"} | {"blocking", "directory"}
        evidence = {key: item for key, item in observation.items() if key not in ("blocking", "directory")}
        evidence["request"] = DIGEST
        assert ceph_core.smb_evidence(copy.deepcopy(evidence), DIGEST, value) == evidence
        text = json.dumps(observation)
        assert all(secret not in text for secret in [JOIN_SECRET] + USER_SECRETS + [NATIVE_SENTINEL])
    if kind == "ceph.smb.share":
        assert len(ready["daemons"]) == 2


def recorded_scope(value, delegated):
    core = dict(copy.deepcopy(value["scope"]), action="cluster")
    if delegated:
        core["delegated"] = delegated
    return ceph_tunnel_staging.recovery_scope(core)


@pytest.mark.parametrize("kind", ["ceph.smb.share", "ceph.smb.join.auth"])
def test_smb_recovery_scope_binds_every_recorded_member_but_delegated(kind):
    value = request(kind, transport="verifiedTunnel")
    own = [{"hosts": ["node-1", "node-2"], "name": "smb.files"}]
    rgw = [{"hosts": ["node-3"], "name": "rgw.objects"}]
    record = recorded_scope(value, rgw + own)
    native = worker(value, Monitor(), Markers({"bootstrap~scope.json": record}))
    assert native.recovery_scope() == record
    changed_scope = copy.deepcopy(record)
    changed_scope["cluster"]["callHome"] = "enabled"
    refused = [changed_scope, {"cluster": []}, None]
    if kind == "ceph.smb.share":
        refused += [recorded_scope(value, rgw), recorded_scope(value, [{"hosts": ["node-1"], "name": "smb.files"}]),
                    recorded_scope(value, own + [{"hosts": ["node-1"], "name": "smb.other"}])]
    else:
        assert worker(value, Monitor(), Markers({"bootstrap~scope.json": recorded_scope(value, None)})).recovery_scope() is not None
    for recorded in refused:
        with pytest.raises(ceph_native.Refusal, match="^ownership$"):
            worker(value, Monitor(), Markers({"bootstrap~scope.json": recorded})).recovery_scope()


def test_dispatch_routes_smb_phases_to_the_smb_worker(monkeypatch):
    value = request("ceph.smb.share", transport="verifiedTunnel")
    reached = []
    monkeypatch.setattr(ceph_smb_native, "dispatch", lambda envelope: reached.append(envelope) or {"routed": True})
    envelope = {"request": value, "host": "node-1", "phase": "smb_observe", "private": {}}
    assert ceph_native.dispatch(copy.deepcopy(envelope)) == {"routed": True} and reached == [envelope]
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_native.dispatch(dict(envelope, phase="observe"))
    monkeypatch.undo()
    core = dict(copy.deepcopy(value["scope"]), action="cluster")
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_native.dispatch(dict(envelope, request=core, phase="smb_apply"))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_native.dispatch(dict(envelope, host="node-2"))
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_native.dispatch(dict(envelope, request=request("ceph.smb.share", transport="native"), phase="smb_apply"))
    with pytest.raises(ceph_native.Refusal, match="^material$"):
        ceph_native.dispatch(dict(envelope, private={"smbSecret0": JOIN_SECRET}))
    assert not ceph_smb_native.PHASES & (ceph_native.CORE_PHASES | ceph_native.HOST_PHASES)


@pytest.mark.parametrize("private", [{}, {"smbSecret0": JOIN_SECRET, "smbSecret1": "x"}, {"smbSecret0": ""}, {"smbSecret0": "a\nb"},
                                     {"smbSecret0": "a\x00b"}, {"smbSecret0": "x" * 1025}, {"smbSecret0": "\ud800"}, {"smbSecret0": 1}])
def test_material_admits_one_bound_password_per_binding(private):
    value = request("ceph.smb.join.auth")
    assert ceph_smb_native.material(value, {"smbSecret0": "é" * 512}) is not None
    with pytest.raises(ceph_native.Refusal, match="^material$"):
        ceph_smb_native.material(value, private)


def test_core_observation_delegates_smb_daemons_of_declared_clusters():
    delegated = {"delegated": [{"name": "smb.files", "hosts": ["node-1", "node-2"]}]}
    ceph_native.delegated_daemon({"daemon_type": "smb", "service_name": "smb.files", "hostname": "node-1"}, delegated)
    for refused in ({"daemon_type": "smb", "service_name": "smb.files", "hostname": "node-3"},
                    {"daemon_type": "smb", "service_name": "smb.other", "hostname": "node-1"}):
        with pytest.raises(ceph_native.Refusal, match="^foreign-service$"):
            ceph_native.delegated_daemon(refused, delegated)
    assert ceph_native.DAEMON_TYPES["smb"] == ("delegated", "delegated", False, "none")
    assert ceph_native_observe.delegated_service("smb.files.node-1.abcdef", None, ["smb.files"]) == "smb.files"
    assert ceph_native.DELEGATED_SERVICE.fullmatch("smb.files") is not None
    assert "smb" not in ceph_native_observe.SINGLETONS


def test_smb_worker_ships_after_its_imports():
    modules = ceph_native_worker.MODULES
    at = modules.index("ceph_smb_native")
    assert modules[at - 1] == "ceph_native_object"
    assert all(modules.index(name) < at for name in ("ceph_native", "ceph_native_resources", "ceph_native_nfs"))
    assert modules.index("native_specializations") == modules.index("native_diagnostics") + 1
    assert tuple(ceph_transport.Transport.native_sources()) == modules


def test_core_smb_request_returns_the_validated_request():
    assert ceph_core.SMB_EVIDENCE_VERSION == ceph_smb_native.EVIDENCE_VERSION == "ceph-smb-evidence-v1"
    value = request("ceph.smb.share")
    assert ceph_core.smb_request(copy.deepcopy(value)) == value


SENTINEL = "SMB-SENTINEL-VALUE"
SHARE_DAEMONS = [{"host": "node-1", "name": "smb.files.0.0.node-1.abcdef", "service": "smb.files"}]


def observation(value, ready, blocking=(), directory=False, daemons=None):
    """What the remote `smb_observe` answers: the evidence members without `request`, its pending entries and the directory flag."""
    return {"daemons": list(SHARE_DAEMONS if daemons is None else daemons), "exists": True, "fsid": FSID, "owned": True, "owner": OWNER,
            "partial": not ready, "ready": ready, "removed": False, "resource": name_of(value), "version": "ceph-smb-evidence-v1",
            "blocking": list(blocking), "directory": directory}


class Remote:
    """A recording transport: `smb_apply` answers changed, each `smb_observe` the next scripted observation (the last repeats). Registry
    refreshes are recorded apart, in `refreshes`, and every phase in order in `sequence`."""

    def __init__(self, value, observations, applied=None, refreshed=False):
        self.value, self.observations, self.calls, self.reads = value, list(observations), [], 0
        self.applied = {"changed": True} if applied is None else applied
        self.refreshed, self.refreshes, self.sequence = refreshed, [], []

    def smb_material(self):
        self.reads += 1
        return private_of(self.value)

    @staticmethod
    def registry_material():
        return {"registryJSON": REGISTRY_LOGIN}

    def prepare_round(self):
        self.sequence.append("prepare_round")

    def smb(self, host, phase, value, private=None, *, timeout=660):
        self.sequence.append(phase)
        if phase == "smb_registry_refresh":
            self.refreshes.append((host["name"], copy.deepcopy(private)))
            return {"changed": self.refreshed}
        self.calls.append((host["name"], phase, copy.deepcopy(private), timeout))
        if phase == "smb_apply":
            return copy.deepcopy(self.applied)
        return copy.deepcopy(self.observations.pop(0) if len(self.observations) > 1 else self.observations[0])


class Clock:
    def __init__(self):
        self.value, self.pauses = 0.0, []

    def now(self):
        return self.value

    def pause(self, seconds):
        self.pauses.append(seconds)
        self.value += seconds


def material_files(directory, values):
    """The runner's protected material files: the SSH pair, then one password file per binding, each holding its value."""
    paths, known = {}, "".join("192.0.2." + str(index) + " ssh-ed25519 PUBLIC\n" for index in (1, 2, 3))
    for name, data in [("sshKey", "PRIVATE-KEY-SENTINEL"), ("knownHosts", known)] + list(values.items()):
        path = directory / name
        path.write_text(data, encoding="utf-8")
        path.chmod(0o600)
        paths[name] = str(path)
    return paths


def answering(calls):
    """A fake SSH runner: the worker's answer for the phase on stdin, a ready observation for `smb_observe`."""
    def run(argv, data, timeout):
        calls.append((argv, data, timeout))
        payload = json.loads(data)["payload"]
        if payload["phase"] == "smb_apply":
            return 0, b'{"ok":true,"result":{"changed":true}}'
        if payload["phase"] == "smb_registry_refresh":
            return 0, b'{"ok":true,"result":{"changed":false}}'
        observed = observation(payload["request"], True, daemons=[])
        return 0, json.dumps({"ok": True, "result": observed}).encode()
    return run


def test_smb_transport_puts_secrets_only_on_stdin(tmp_path):
    value = request("ceph.smb.join.auth")
    calls = []
    material = material_files(tmp_path, {"smbSecret0": JOIN_SECRET, "registryJSON": REGISTRY_LOGIN})
    transport = ceph_transport.Transport(value["scope"], material, run=answering(calls), scope=True, smb_secrets=1)
    result = ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, transport)
    assert result["changed"] is True and result["evidence"]["ready"] is True and JOIN_SECRET not in repr(result)
    refreshes = calls[:3]
    assert sorted(json.loads(data)["payload"]["host"] for unused, data, unused in refreshes) == ["node-1", "node-2", "node-3"]
    assert all(json.loads(data)["payload"]["private"] == {"registryJSON": REGISTRY_LOGIN} for unused, data, unused in refreshes)
    assert all(JOIN_SECRET.encode() not in data for unused, data, unused in refreshes)
    del calls[:3]
    assert [json.loads(data)["payload"]["phase"] for unused, data, unused in calls] == ["smb_apply", "smb_observe"]
    for argv, data, unused in calls:
        assert JOIN_SECRET not in " ".join(argv) and "PRIVATE-KEY-SENTINEL" not in " ".join(argv) and "REGISTRY-PASSWORD-SENTINEL" not in " ".join(argv)
    assert json.loads(calls[0][1])["payload"]["private"] == {"smbSecret0": JOIN_SECRET}
    assert json.loads(calls[1][1])["payload"]["private"] == {} and JOIN_SECRET.encode() not in calls[1][1]
    unbound = ceph_transport.Transport(value["scope"], material, run=answering(calls), scope=True)
    with pytest.raises(ceph_native.Refusal, match="^material$"):
        unbound.smb(value["scope"]["hosts"][0], "smb_observe", value)
    with pytest.raises(ceph_native.Refusal, match="^transport$"):
        transport.smb(value["scope"]["hosts"][0], "observe", value)
    assert len(calls) == 2


@pytest.mark.parametrize("secret", ["", "a\nb", "a\rb", "a\x00b", "x" * 1025])
def test_smb_material_refuses_a_password_that_is_not_one_short_line(tmp_path, secret):
    value = request("ceph.smb.join.auth")
    material = material_files(tmp_path, {"smbSecret0": "placeholder"})
    with open(material["smbSecret0"], "wb") as handle:
        handle.write(secret.encode("utf-8"))
    transport = ceph_transport.Transport(value["scope"], material, run=answering([]), scope=True, smb_secrets=1)
    with pytest.raises(ceph_native.Refusal, match="^(material|file)$"):
        transport.smb_material()


@pytest.mark.parametrize("kind", ["ceph.smb.cluster", "ceph.smb.join.auth", "ceph.smb.usersgroups"])
def test_cluster_readiness_does_not_wait_for_daemons(kind):
    value, clock = request(kind), Clock()
    remote = Remote(value, [observation(value, True, daemons=[])])
    result = ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert result["changed"] is True and result["evidence"]["ready"] is True
    assert [phase for unused, phase, unused, unused in remote.calls] == ["smb_apply", "smb_observe"] and clock.pauses == []
    assert remote.calls[0][2] == private_of(value) and remote.calls[1][2] is None
    remote = Remote(value, [observation(value, False, daemons=[])])
    with pytest.raises(ceph_native.Refusal, match="^smb-result$"):
        ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert [phase for unused, phase, unused, unused in remote.calls] == ["smb_apply", "smb_observe"] and clock.pauses == []


@pytest.mark.parametrize("kind", ["ceph.smb.cluster", "ceph.smb.share"])
@pytest.mark.parametrize("applied", [{}, {"changed": "yes"}, {"changed": 1}, {"changed": True, "output": "x"}, ["changed"], "changed"])
def test_an_smb_apply_answer_outside_its_closed_shape_refuses_evidence(kind, applied):
    value, clock = request(kind), Clock()
    remote = Remote(value, [observation(value, True, daemons=[])], applied=applied)
    with pytest.raises(ceph_native.Refusal, match="^evidence$"):
        ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert [phase for unused, phase, unused, unused in remote.calls] == ["smb_apply"] and clock.pauses == []


def test_share_readiness_waits_for_generated_service_on_eligible_hosts():
    value, clock = request("ceph.smb.share"), Clock()
    pending = observation(value, False, blocking=["smb@smb.files"], daemons=[])
    remote = Remote(value, [pending, pending, observation(value, True)])
    result = ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert result["evidence"]["ready"] is True and result["evidence"]["daemons"] == SHARE_DAEMONS and result["evidence"]["request"] == DIGEST
    assert [phase for unused, phase, unused, unused in remote.calls] == ["smb_apply", "smb_observe", "smb_observe", "smb_observe"]
    assert clock.pauses == [ceph_core.READINESS_INTERVAL] * 2 and remote.reads == 0
    assert all(host == "node-1" for host, unused, unused, unused in remote.calls)


@pytest.mark.parametrize("directory, reason", [(True, "smb-directory"), (False, "smb-unavailable")])
def test_ad_cluster_daemon_start_failure_refuses_smb_directory(directory, reason):
    value, clock = request("ceph.smb.share"), Clock()
    stuck = [{"host": NATIVE_SENTINEL, "name": "smb.files.0.0.node-1.abcdef", "service": "smb.files"}]
    remote = Remote(value, [observation(value, False, blocking=["smb@smb.files", "vip@smb.files"], directory=directory, daemons=stuck)])
    with pytest.raises(ceph_native.Refusal) as caught:
        ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert clock.value >= ceph_core.READINESS_TIMEOUT and sum(clock.pauses) == ceph_core.READINESS_TIMEOUT
    assert all(0 < timeout <= 660 for unused, unused, unused, timeout in remote.calls)
    named, detail = ceph_core.refusal(caught.value, ceph_core.SMB_REASONS)
    assert named == reason and detail.startswith(reason + "@ceph_core.wait_smb:")
    assert NATIVE_SENTINEL not in detail and "smb@" not in detail and "vip@" not in detail


@pytest.mark.parametrize("change", [{"owned": False}, {"exists": False, "partial": False, "resource": "", "daemons": []}])
def test_share_wait_refuses_identity_for_a_resource_it_does_not_own(change):
    value, clock = request("ceph.smb.share"), Clock()
    remote = Remote(value, [dict(observation(value, False), **change)])
    with pytest.raises(ceph_native.Refusal, match="^smb-identity$"):
        ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    assert clock.pauses == []


@pytest.mark.parametrize("change", [{"blocking": ["HEALTH_WARN"]}, {"blocking": ["smb@smb.files"] * 17}, {"directory": 1}, {"password": "x"},
                                    {"request": "e" * 64}])
def test_an_smb_observation_outside_its_closed_shape_refuses_evidence(change):
    value = request("ceph.smb.share")
    remote = Remote(value, [dict(observation(value, True), **change)])
    with pytest.raises(ceph_native.Refusal, match="^evidence$"):
        ceph_core.execute_smb(copy.deepcopy(value), "observe", DIGEST, remote)


@pytest.mark.parametrize("kind", TYPES)
@pytest.mark.parametrize("refreshed", [False, True])
def test_an_smb_apply_writes_its_bound_registry_login_on_every_scope_host_before_the_manager_can_deploy(kind, refreshed):
    value, clock = request(kind), Clock()
    remote = Remote(value, [observation(value, True)], applied={"changed": False}, refreshed=refreshed)
    result = ceph_core.execute_smb(copy.deepcopy(value), "apply", DIGEST, remote, now=clock.now, pause=clock.pause)
    hosts = [host["name"] for host in value["scope"]["hosts"]]
    assert sorted(host for host, unused in remote.refreshes) == hosts
    assert all(private == {"registryJSON": REGISTRY_LOGIN} for unused, private in remote.refreshes)
    assert remote.sequence[:len(hosts) + 1] == ["prepare_round"] + ["smb_registry_refresh"] * len(hosts)
    assert remote.sequence.index("smb_apply") == len(hosts) + 1 and result["changed"] is refreshed
    observed = Remote(value, [observation(value, True)])
    ceph_core.execute_smb(copy.deepcopy(value), "observe", DIGEST, observed)
    assert observed.refreshes == []


def test_the_smb_registry_refresh_runs_on_any_scope_host_with_only_the_registry_login(monkeypatch):
    value = request("ceph.smb.share")
    seen = []

    def refresh(self, private):
        seen.append((self.host["name"], private))
        return {"changed": False}

    monkeypatch.setattr(ceph_smb_native.SMBWorker, "registry_refresh", refresh)
    monkeypatch.setattr(ceph_native, "supported_transport", lambda request: True)
    for host in value["scope"]["hosts"]:
        envelope = {"request": copy.deepcopy(value), "host": host["name"], "phase": "smb_registry_refresh", "private": {"registryJSON": REGISTRY_LOGIN}}
        assert ceph_smb_native.dispatch(envelope) == {"changed": False}
    assert seen == [(host["name"], {"registryJSON": REGISTRY_LOGIN}) for host in value["scope"]["hosts"]]
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_smb_native.dispatch({"request": copy.deepcopy(value), "host": "node-2", "phase": "smb_apply", "private": {}})


def test_observe_runs_one_observation_without_material():
    value = request("ceph.smb.usersgroups")
    remote = Remote(value, [observation(value, True, daemons=[])])
    result = ceph_core.execute_smb(copy.deepcopy(value), "observe", DIGEST, remote)
    assert result["changed"] is False and result["evidence"]["ready"] is True
    assert [phase for unused, phase, unused, unused in remote.calls] == ["smb_observe"] and remote.reads == 0


def test_worker_payload_stays_under_max_input(tmp_path):
    def sized(users):
        paths = sorted("/values/users/" + str(index) + "/password" for index in range(users))
        value = request("ceph.smb.usersgroups")
        value["native"]["values"]["users"] = [{"name": "user" + str(index)} for index in range(users)]
        value["bindings"] = [{"path": path, "secretRef": "smb-user-password"} for path in paths]
        directory = tmp_path / str(users)
        directory.mkdir()
        material = material_files(directory, {"smbSecret" + str(index): "p" * 1024 for index in range(users)})
        calls = []
        transport = ceph_transport.Transport(value["scope"], material, run=answering(calls), scope=True, smb_secrets=users)
        return value, transport, calls

    value, transport, calls = sized(64)
    assert transport.smb(value["scope"]["hosts"][0], "smb_apply", value, transport.smb_material()) == {"changed": True}
    assert len(calls) == 1 and len(calls[0][1]) <= ceph_native.MAX_INPUT and len(value["scope"]["hosts"]) == 3
    value, transport, calls = sized(3000)
    with pytest.raises(ceph_native.Refusal, match="^material$"):
        transport.smb(value["scope"]["hosts"][0], "smb_apply", value, transport.smb_material())
    assert calls == []


def test_smb_destroy_refuses_before_any_read(monkeypatch, tmp_path):
    value = request("ceph.smb.share")

    class Untouched:
        def __getattr__(self, name):
            raise AssertionError("the destroy path reached the transport: " + name)

    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.execute_smb(copy.deepcopy(value), "destroy", DIGEST, Untouched())
    failure = published(monkeypatch, value, "destroy", material(value, "destroy", tmp_path))
    assert failure["reason"] == "request" and SENTINEL not in json.dumps(failure)
    assert list(tmp_path.iterdir()) == []


@pytest.mark.parametrize("kind, operation, secrets", [("ceph.smb.usersgroups", "apply", 2), ("ceph.smb.usersgroups", "observe", 0),
                                                      ("ceph.smb.share", "apply", 0)])
def test_the_module_lends_each_bound_password_file_only_to_an_apply(monkeypatch, tmp_path, kind, operation, secrets):
    value = request(kind)
    reached = {}

    def executed(frozen, chosen, digest, transport):
        reached.update(operation=chosen, digest=digest, secrets=transport.smb_secrets, request=frozen)
        return {"changed": False, "evidence": {"version": "ceph-smb-evidence-v1"}}

    monkeypatch.setattr(ceph_core, "execute_smb", executed)
    result = completed(monkeypatch, value, operation, material(value, operation, tmp_path))
    assert result == {"changed": False, "evidence": {"version": "ceph-smb-evidence-v1"}}
    assert reached == {"operation": operation, "digest": DIGEST, "secrets": secrets, "request": value}


def material(value, operation, directory):
    """The material names the Go capability binds, each a path whose name carries the sentinel and which does not exist."""
    bound = ["registryJSON"] + ["smbSecret" + str(index) for index in range(len(value["bindings"]))]
    names = ["sshKey", "knownHosts"] + (bound if operation == "apply" else [])
    return {name: os.path.join(str(directory), SENTINEL + "-" + name) for name in names}


def module_run(monkeypatch, value, operation, bound, digest):
    """Run the module once with every file open refused, so a read before the transport would surface."""
    reached = {}

    class Module:
        check_mode = False

        def __init__(self, **options):
            del options
            self.params = {"request": value, "operation": operation, "digest": digest, "material": bound}

        def fail_json(self, **failure):
            reached["failure"] = failure
            raise SystemExit(1)

        def exit_json(self, **result):
            reached["result"] = result
            raise SystemExit(0)

    def refused(*arguments, **options):
        raise AssertionError("the module read a file: %r %r" % (arguments, options))

    monkeypatch.setattr(ceph_smb, "AnsibleModule", Module)
    monkeypatch.setattr(builtins, "open", refused)
    monkeypatch.setattr(os, "open", refused)
    with pytest.raises(SystemExit):
        ceph_smb.main()
    monkeypatch.setattr(builtins, "open", BUILTIN_OPEN)
    monkeypatch.setattr(os, "open", OS_OPEN)
    return reached


BUILTIN_OPEN, OS_OPEN = builtins.open, os.open


def published(monkeypatch, value, operation, bound, digest=DIGEST):
    """The one failure the module hands Ansible."""
    reached = module_run(monkeypatch, value, operation, bound, digest)
    assert "result" not in reached, reached
    assert reached["failure"]["msg"] == "Ceph SMB operation refused"
    return reached["failure"]


def completed(monkeypatch, value, operation, bound, digest=DIGEST):
    reached = module_run(monkeypatch, value, operation, bound, digest)
    assert "failure" not in reached, reached
    return reached["result"]


@pytest.mark.parametrize("change", [
    lambda value: value.pop("scope"),
    lambda value: value.update(unsent="member"),
    lambda value: value.update(version="ceph-smb-v0"),
    lambda value: value.pop("images"),
    lambda value: value.update(images=list(reversed(value["images"]))),
    lambda value: value.update(images=[dict(IMAGES[0], image="other.example.test/samba@sha256:" + "b" * 64), IMAGES[1]]),
    lambda value: value.update(machines=["machine-2", "machine-1"]),
    lambda value: value.update(id="other"),
    lambda value: value.update(resourceType="ceph.smb.tls.credential"),
    lambda value: value["native"].update(resource_type="ceph.smb.cluster"),
    lambda value: value["service"].update(name="smb.other"),
    lambda value: value.update(clusterIDs=[]),
    lambda value: value.update(bindings=[{"path": "/auth/password", "secretRef": "join-password"}]),
    lambda value: value["scope"].update(version="ceph-core-v0"),
    lambda value: value["scope"].update(cluster="other"),
])
def test_a_malformed_share_request_refuses_request(monkeypatch, tmp_path, change):
    value = request("ceph.smb.share")
    change(value)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.smb_request(copy.deepcopy(value))
    failure = published(monkeypatch, value, "apply", material(request("ceph.smb.share"), "apply", tmp_path))
    assert failure["reason"] == "request" and SENTINEL not in json.dumps(failure)


@pytest.mark.parametrize("resource_type, change", [
    ("ceph.smb.join.auth", lambda value: value.update(images=IMAGES)),
    ("ceph.smb.join.auth", lambda value: value.update(bindings=[])),
    ("ceph.smb.usersgroups", lambda value: value.update(bindings=list(reversed(value["bindings"])))),
    ("ceph.smb.usersgroups", lambda value: value["bindings"][0].update(path="/values/users/01/password")),
    ("ceph.smb.usersgroups", lambda value: value.update(service=service())),
    ("ceph.smb.cluster", lambda value: value.update(bindings=[{"path": "/auth/password", "secretRef": "join-password"}])),
])
def test_each_type_keeps_its_own_members(resource_type, change):
    value = request(resource_type)
    change(value)
    with pytest.raises(ceph_native.Refusal, match="^request$"):
        ceph_core.smb_request(value)


@pytest.mark.parametrize("resource_type", ["ceph.smb.join.auth", "ceph.smb.usersgroups"])
def test_an_apply_without_each_bound_secret_refuses_material(monkeypatch, tmp_path, resource_type):
    value = request(resource_type)
    for missing in ["smbSecret0", "sshKey"]:
        bound = material(value, "apply", tmp_path)
        del bound[missing]
        assert published(monkeypatch, value, "apply", bound)["reason"] == "material"
    assert published(monkeypatch, value, "observe", material(value, "apply", tmp_path))["reason"] == "material"


def test_a_malformed_digest_refuses_request(monkeypatch, tmp_path):
    value = request("ceph.smb.cluster")
    assert published(monkeypatch, value, "observe", material(value, "observe", tmp_path), digest="D" * 64)["reason"] == "request"


def evidence(**changes):
    value = {"daemons": [], "exists": False, "fsid": FSID, "owned": True, "owner": OWNER, "partial": False,
             "ready": False, "removed": False, "request": DIGEST, "resource": "", "version": "ceph-smb-evidence-v1"}
    value.update(changes)
    return value


@pytest.mark.parametrize("value", [
    evidence(),
    evidence(removed=True),
    evidence(exists=True, ready=True, resource="ceph.smb.cluster.files"),
    evidence(exists=True, ready=True, resource="ceph.smb.share.files.docs", daemons=SHARE_DAEMONS),
    evidence(exists=True, partial=True, resource="ceph.smb.share.files.docs"),
    evidence(owned=False, exists=True, resource="ceph.smb.usersgroups.users"),
])
def test_smb_evidence_admits_the_closed_shapes(value):
    assert ceph_core.smb_evidence(copy.deepcopy(value), DIGEST, request("ceph.smb.share")) == value


@pytest.mark.parametrize("value, digest", [
    (dict(evidence(), password="x"), DIGEST),
    (evidence(owner="apply-456"), DIGEST),
    (evidence(fsid="4c0a4300-aa43-458c-86d7-ac2256d1fc01"), DIGEST),
    (evidence(version="ceph-smb-evidence-v0"), DIGEST),
    (evidence(), "e" * 64),
    (evidence(ready=True, removed=True), DIGEST),
    (evidence(ready=1), DIGEST),
    (evidence(resource="r" * 257), DIGEST),
    (evidence(daemons=[dict(SHARE_DAEMONS[0], name="smb")]), DIGEST),
    (evidence(daemons=[dict(SHARE_DAEMONS[0], extra="x")]), DIGEST),
    (evidence(daemons=SHARE_DAEMONS * 129), DIGEST),
])
def test_smb_evidence_refuses_anything_else(value, digest):
    with pytest.raises(ceph_native.Refusal, match="^evidence$"):
        ceph_core.smb_evidence(value, digest, request("ceph.smb.share"))


@pytest.mark.parametrize("kind", TYPES)
def test_the_apply_never_uses_the_input_filter_20_2_1_crashes_on(kind):
    """20.2.1 stores the resource under --password-filter=none with hidden output, then answers EINVAL from an unset in_op."""
    value, monitor, markers = request(kind), Monitor(), Markers()
    if kind == "ceph.smb.share":
        monitor.resources["ceph.smb.cluster.files"] = cluster_resource()
        monitor.daemons = [daemon("node-1"), daemon("node-2")]
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
    (command, data), = applies(monitor)
    assert "--password-filter=none" not in command and "--password-filter=base64" in command
    for secret in private_of(value).values():
        assert secret.encode() not in data
        assert base64.b64encode(secret.encode()) in data or not secret
    assert worker(value, monitor, markers).smb_observe()["ready"] is True


def test_a_resource_the_crashing_answer_stored_is_completed_by_the_next_apply():
    """A continuation after the 20.2.1 crash finds its own attempted resource stored and records it, applying nothing again."""
    value, monitor, markers = request("ceph.smb.usersgroups"), Monitor(), Markers()
    original = monitor.apply
    monitor.apply = lambda data, command=None: original(data, ("smb", "apply", "-i", "-", "--password-filter=none", "--password-filter-out=hidden"))
    with pytest.raises(ceph_native.Refusal, match="^smb-result$"):
        worker(value, monitor, markers).smb_apply(private_of(value))
    monitor.apply = original
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
    assert len(applies(monitor)) == 1 and worker(value, monitor, markers).smb_observe()["ready"] is True


@pytest.mark.parametrize("restarts", [False, True])
def test_an_apply_a_restarting_manager_failed_is_made_again_only_across_the_restart(restarts):
    value, monitor, markers = request("ceph.smb.join.auth"), Monitor(), Markers()
    answer, state = monitor.run, {"gid": 4100, "applies": 0}

    def run(argv, data=b"", timeout=60):
        command = tuple(argv[argv.index("--format") + 2:])
        if command == ("mgr", "dump"):
            return 0, json.dumps({"available": True, "active_gid": state["gid"]}).encode()
        if command[:2] == ("smb", "apply"):
            state["applies"] += 1
            if state["applies"] == 1:
                state["gid"] += 1 if restarts else 0
                return 22, ceph_native.NativeOutput(b"", b"Error ETIMEDOUT: " + NATIVE_SENTINEL.encode())
        return answer(argv, data=data, timeout=timeout)

    monitor.run = run
    if restarts:
        assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
        assert state["applies"] == 2
    else:
        with pytest.raises(ceph_native.Refusal, match="^smb-result$") as caught:
            worker(value, monitor, markers).smb_apply(private_of(value))
        assert caught.type is ceph_native.Refusal and state["applies"] == 1


def test_an_apply_resent_before_the_smb_module_loads_is_made_again_until_the_module_answers():
    value, monitor, markers = request("ceph.smb.join.auth"), Monitor(), Markers()
    answer, state = monitor.run, {"gid": 4100, "applies": 0, "loading": 0, "probes": 0}
    unloaded = b"Error ENOTSUP: Module 'smb' is not enabled/loaded (required by command 'smb apply'): use `ceph mgr module enable smb`"

    def run(argv, data=b"", timeout=60):
        command = tuple(argv[argv.index("--format") + 2:])
        if command == ("mgr", "dump"):
            return 0, json.dumps({"available": True, "active_gid": state["gid"]}).encode()
        state["applies"] += command[:2] == ("smb", "apply")
        if command[:1] == ("smb",) and state["loading"]:
            state["loading"] -= 1
            state["probes"] += command == ("smb", "cluster", "ls")
            return 95, ceph_native.NativeOutput(b"", unloaded)
        if command[:2] == ("smb", "apply") and state["applies"] == 1:
            state["gid"], state["loading"] = state["gid"] + 1, 3
            return 110, ceph_native.NativeOutput(b"", b"Error ETIMEDOUT: " + NATIVE_SENTINEL.encode())
        return answer(argv, data=data, timeout=timeout)

    monitor.run = run
    assert worker(value, monitor, markers).smb_apply(private_of(value)) == {"changed": True}
    assert state["applies"] == 3 and state["probes"] == 2 and state["loading"] == 0
