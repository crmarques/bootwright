"""Bounded cluster rounds, enrollment progress and service submissions."""

from __future__ import annotations

import copy
import threading
from collections import Counter

import pytest
import yaml

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_core, ceph_native, ceph_native_osd, ceph_transport, ceph_tunnel_staging as staging,
)
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_core as core, test_ceph_bootstrap_recovery as recovery
from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_tunnel_native as tunnel

pytestmark = pytest.mark.usefixtures("ceph_creation_locks")

core_request = core.core_request
cluster_request = tunnel.cluster_request
native = tunnel.native


# The cluster deadline's host bound: (16 + n) x 660 s + 3720 s fits the 21600 s run ceiling up to eleven hosts.
BOUND = 11


def grow_hosts(request, count):
    for number in range(len(request["hosts"]) + 1, count + 1):
        host = copy.deepcopy(request["hosts"][0])
        host.update(name="node-" + str(number), machine="machine-" + str(number), address="192.0.2." + str(number))
        host["devices"][0]["serial"] = "disk" + str(number)
        request["hosts"].append(host)
    # The frozen request lists its hosts in name order, as Go sorts them.
    request["hosts"].sort(key=lambda host: host["name"])
    for service in request["services"]:
        service["placement"]["hosts"] = [host["name"] for host in request["hosts"]]


@pytest.mark.parametrize("count", [6, 7, BOUND])
def test_fresh_call_plan_has_concurrent_rounds(core_request, monkeypatch, tmp_path, count):
    grow_hosts(core_request, count)
    core_request["clusterSSHTransport"] = "verifiedTunnel"
    core.package_intent(core_request)
    extra = copy.deepcopy(core_request["services"][-1])
    extra["service_id"] = "second"
    extra["spec"]["data_devices"]["paths"] = ["/dev/vdc"]
    for host in core_request["hosts"]:
        device = copy.deepcopy(host["devices"][0])
        device.update(path="/dev/vdc", serial=device["serial"] + "second")
        host["devices"].append(device)
    core_request["services"].append(extra)
    hosts = core_request["hosts"]
    phases, counts, lock = [], Counter(), threading.Lock()
    barriers = {phase: threading.Barrier(count) for phase in
                ("prerequisites", "devices", "tunnel_preflight", "claim", "authorize", "host_devices", "osd_prepare")}
    barriers["cache"] = threading.Barrier(count - 1)

    class Transport(core.ReadinessTransport):
        def call(self, host, phase, private=None, **kwargs):
            with lock:
                counts[phase] += 1
                phases.append(phase)
            if phase in barriers and (phase != "cache" or host != hosts[0]):
                barriers[phase].wait(timeout=5)
            if phase == "prerequisites":
                return {"name": host["name"], "owned": False, "exists": False,
                        "recovery": staging.recovery_record(core_request, host["name"], "unclaimed")}
            if phase == "bootstrap_state":
                state = staging.recovery_record(core_request, host["name"], "unclaimed")
                state["evidence"] = dict(core.observation(core_request), owned=False, exists=False, removed=False)
                return state
            if phase in ("tunnel_configure", "tunnel_mount"):
                return {"changed": True}
            if phase == "services":
                assert kwargs.get("service") is None and len(kwargs["devices"]) == 2 * count
            if phase == "enroll":
                return {"changed": True, "remaining": counts[phase] < count}
            return super().call(host, phase, private, **kwargs)

    clock = core.ReadinessClock()
    transport = Transport(core_request, clock, ready_after=1)
    assert ceph_core.execute(core_request, "apply", "d" * 64, transport, {"dashboard": str(tmp_path / "dashboard")},
                             now=clock.now, pause=clock.pause)["evidence"]["ready"]
    assert counts == Counter(bootstrap_state=1, dashboard=1, observe=2, host_state=2 * count, prerequisites=count, devices=2 * count,
                             tunnel_preflight=count, claim=count, authorize=count, bootstrap=1,
                             tunnel_configure=1, tunnel_mount=1, cache=count, enroll=count, license=1, host_devices=count,
                             osd_prepare=count, services=1, cluster_complete=1)
    # Nine host rounds plus the seed cache, five single calls (state/configure/mount/license/dashboard), n enrollment and one service submission.
    assert 10 + 5 + counts["enroll"] + counts["services"] == 16 + count
    assert (16 + count) * 660 + 1860 + 2 * 900 + 60 <= 21600
    assert max(index for index, phase in enumerate(phases) if phase == "osd_prepare") < phases.index("services")


def test_round_joins_every_call_and_returns_first_refusal_in_host_order():
    barrier, returned = threading.Barrier(3), []

    class Transport:
        def call(self, host, phase, private):
            barrier.wait(timeout=5)
            returned.append(host)
            raise ceph_native.Refusal("first" if host == 1 else "later")

    with pytest.raises(ceph_native.Refusal, match="^first$"):
        ceph_core.host_round(Transport(), [1, 2, 3], "claim")
    assert sorted(returned) == [1, 2, 3]


@pytest.mark.parametrize("hosts", [6, 7, BOUND])
def test_enrollment_batches_reserve_readback_and_resume_with_all_host_attempts(native, hosts):
    grow_hosts(native.request, hosts)
    clock = recovery.manual_clock(native)
    inventory, events = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    # One host's apply allowance and the readback's window (one inventory read, one manager interval and a repeated read) fit.
    native.execution_deadline = 60 + ceph_native.ENROLLMENT_READBACK
    assert ceph_native.ENROLLMENT_READBACK == 2 * 60 + ceph_native.MANAGER_INTERVAL
    for count in range(1, hosts + 1):
        result = native.enroll()
        assert result == ({"changed": True, "remaining": True} if count < hosts else {"changed": True})
        assert len(inventory) == count
        assert native.markers.read("enrollment~complete~" + native.request["hosts"][count - 1]["name"] + ".json") is not None
    native.execution_deadline = clock["value"] + 640
    assert native.enroll() == {"changed": False}
    assert native.license() == {"changed": False}
    assert [event for event in events if event.startswith("node-")] == [host["name"] for host in native.request["hosts"]]


# A call left too little time for even one host's apply and readback makes no effect and hands the rest to the next call, whose
# fresh worker budget the caller's bounded loop gives; the loop alone refuses enrollment-budget once its calls are spent.
def test_enrollment_no_admissible_host_has_no_effect(native):
    recovery.manual_clock(native)
    inventory, events = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    native.execution_deadline = 60 + ceph_native.ENROLLMENT_READBACK - 1
    before = copy.deepcopy(native.markers.records)
    assert native.enroll() == {"changed": False, "remaining": True}
    assert native.markers.records == before
    assert not inventory
    assert not any(event.startswith("node-") or event == "apply" for event in events)


def applied_windows(native):
    """Each enrollment apply's host count and the time its native commands are given before their deadline."""
    original, windows = native.ceph, []

    def ceph(*args, **kwargs):
        if args[:2] == ("orch", "apply"):
            windows.append((kwargs["data"].count(b"hostname"), native.command_deadline - native.clock(), kwargs["timeout"]))
        return original(*args, **kwargs)
    native.ceph = ceph
    return windows


# The apply runs inside one manager wait, so a batch is only as large as that wait gives each host its full 60 s, and never larger
# than the phase horizon and the worker's deadline leave for the apply and the readback's window after it.
@pytest.mark.parametrize("horizon, execution, batches", [
    (None, None, [5, 1]),
    (300, None, [2, 2, 2]),
    (None, 60 * 3 + 2 * 60 + 5, [3, 3]),
])
def test_enrollment_batches_fit_the_manager_wait_the_horizon_and_the_worker_deadline(native, horizon, execution, batches):
    grow_hosts(native.request, 6)
    clock = recovery.manual_clock(native)
    inventory, unused = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    windows = applied_windows(native)
    for index, size in enumerate(batches):
        native.horizon = None if horizon is None else clock["value"] + horizon
        native.execution_deadline = None if execution is None else clock["value"] + execution
        assert native.enroll() == ({"changed": True, "remaining": True} if index < len(batches) - 1 else {"changed": True})
        count, window, timeout = windows[-1]
        assert count == size and timeout == 60 * size and window >= 60 * size
    assert len(inventory) == 6


def test_a_manager_wait_ends_by_the_worker_deadline(native):
    clock = recovery.manual_clock(native)
    clock["value"] = 1000.0
    assert native.wait_deadline() == 1000.0 + ceph_native.MANAGER_WAIT
    native.horizon = 1400.0
    native.execution_deadline = 1100.0
    assert native.wait_deadline() == 1100.0
    native.execution_deadline = 1500.0
    assert native.wait_deadline() == 1300.0


@pytest.mark.parametrize("stop", ["applied", "last-completion", "license"])
def test_enrollment_interruption_continues_without_reapplying_hosts(native, stop):
    inventory, events = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    effect, write = native.tunnel_effect, native.markers.write
    interrupted = [False]

    def fail_once():
        if not interrupted[0]:
            interrupted[0] = True
            raise ceph_native.Refusal("native-timeout")

    def apply(*args, **kwargs):
        value = effect(*args, **kwargs)
        if stop == "applied":
            fail_once()
        return value

    def complete(name, value):
        write(name, value)
        if stop == "last-completion" and name == "enrollment~complete~node-3.json":
            fail_once()

    def license_accepted():
        if stop == "license":
            fail_once()
        return True

    native.tunnel_effect, native.markers.write, native.license_accepted = apply, complete, license_accepted
    with pytest.raises(ceph_native.Refusal, match="^native-timeout$"):
        native.enroll()
        native.license()
    assert len(inventory) == 3
    assert native.enroll() == {"changed": False}
    assert native.license() == {"changed": False}
    assert len([event for event in events if event.startswith("node-")]) == 3


def test_osd_children_have_one_apply_between_two_inventories(native):
    native.verify_tunnel_configuration = lambda: None
    native.normalized_services = lambda groups: groups
    native.recovery_scope = lambda: {"fixture": True}
    inventory, calls = {}, []

    def specs():
        calls.append("read")
        return copy.deepcopy(inventory)

    def apply(*args, **kwargs):
        assert args == ("orch", "apply", "-i", "-")
        documents = list(yaml.safe_load_all(kwargs["data"]))
        assert len(documents) == 3
        for value in documents:
            key = "osd." + value["service_id"]
            assert native.markers.read("service~attempt~" + key + ".json") is not None
            inventory[key] = value
        calls.append("apply")

    native.ceph = lambda *args, **kwargs: ({"fsid": native.request["fsid"], "epoch": 1, "osds": []} if args == ("osd", "dump")
                                           else {"fsid": native.request["fsid"]})
    native.service_specs, native.tunnel_effect = specs, apply
    assert native.services(tunnel.device_rows(native.request), service=2) == {"changed": True}
    assert calls == ["read", "apply", "read"]
    ceph_native_osd.Devices(native).close_windows()
    assert native.services(tunnel.device_rows(native.request), service=2) == {"changed": False}
    assert calls == ["read", "apply", "read", "read"]


@pytest.mark.parametrize("hosts", [6, BOUND])
@pytest.mark.parametrize("host_specific", [False, True])
@pytest.mark.parametrize("interrupted", [False, True])
def test_all_core_services_share_one_apply_and_recover_its_lost_reply(native, host_specific, interrupted, hosts):
    grow_hosts(native.request, hosts)
    documents_wanted = 2 + 2 * hosts
    original = copy.deepcopy(native.request["services"][-1])
    services = native.request["services"][:2]
    for number, host in enumerate(native.request["hosts"]):
        host["physical"] = host_specific
        for disk in range(2):
            device = copy.deepcopy(host["devices"][0])
            device.update(path="/dev/vd" + ("b" if disk == 0 else "c"), serial="disk" + str(number) + "-" + str(disk))
            if host_specific:
                device["wwn"] = "0x5%015x" % (number * 16 + disk)
                device["path"] = "/dev/disk/by-id/wwn-" + device["wwn"]
            if disk == 0:
                host["devices"] = [device]
            else:
                host["devices"].append(device)
            if host_specific:
                service = copy.deepcopy(original)
                service.update(service_id="data" + str(number) + str(disk), placement={"hosts": [host["name"]]})
                service["spec"]["data_devices"]["paths"] = [device["path"]]
                services.append(service)
    if not host_specific:
        for disk, path in enumerate(("/dev/vdb", "/dev/vdc")):
            service = copy.deepcopy(original)
            service["service_id"] = "data" + str(disk)
            service["spec"]["data_devices"]["paths"] = [path]
            services.append(service)
    native.request["services"] = services
    devices = tunnel.device_rows(native.request)
    if host_specific:
        for row in devices:
            device = next(device for host in native.request["hosts"] for device in host["devices"] if device["path"] == row["path"])
            row.update(wwn=device["wwn"], kernelPath="/dev/sda", sizeBytes=device["sizeBytes"], rotational=False)
    calls, inventory = [], {}

    def ceph(*args, **kwargs):
        assert not kwargs
        if args == ("osd", "dump"):
            # The OSD creation window's one map read, before the attempts.
            return {"fsid": native.request["fsid"], "epoch": 1, "osds": []}
        calls.append(args)
        if args == ("fsid",):
            return {"fsid": native.request["fsid"]}
        assert args == ("orch", "ls", "--export")
        return copy.deepcopy(list(inventory.values()))

    def normalized(groups):
        calls.append("normalize")
        assert len([value for group in groups for value in group]) == documents_wanted
        return groups

    def apply(*args, **kwargs):
        assert args == ("orch", "apply", "-i", "-") and kwargs["json_result"] is False
        calls.append(args)
        documents = list(yaml.safe_load_all(kwargs["data"]))
        assert len(documents) == documents_wanted
        for value in documents:
            key = value["service_type"] + ("." + value["service_id"] if value.get("service_id") else "")
            assert native.markers.read("service~attempt~" + key + ".json") is not None
            inventory[key] = value
        if interrupted:
            raise ceph_native.Refusal("native-timeout")

    native.ceph, native.tunnel_effect = ceph, apply
    native.verify_tunnel_configuration = lambda: None
    native.normalized_services = normalized
    native.recovery_scope = lambda: {"fixture": True}
    if interrupted:
        with pytest.raises(ceph_native.Refusal, match="^native-timeout$"):
            native.services(devices)
    else:
        assert native.services(devices) == {"changed": True}
    assert calls[:4] == [("fsid",), "normalize", ("orch", "ls", "--export"), ("orch", "apply", "-i", "-")]
    assert calls[4:] == ([] if interrupted else [("orch", "ls", "--export")])
    calls.clear()
    with pytest.raises(ceph_native.Refusal, match="^osd-window-open$"):
        native.services(devices)
    assert calls == [("fsid",)]
    calls.clear()
    ceph_native_osd.Devices(native).close_windows()
    assert native.services(devices) == {"changed": False}
    assert calls == [("fsid",), "normalize", ("orch", "ls", "--export")]
    assert len([name for name in native.markers.records if name.startswith("service~complete~")]) == documents_wanted


def test_license_has_no_effect_without_every_host_completion(native):
    unused, events = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    native.license_accepted = lambda: pytest.fail("license read preceded host completion proofs")
    with pytest.raises(ceph_native.Refusal, match="^not-ready$"):
        native.license()
    assert not any(event.startswith("node-") for event in events)
    native.enroll()
    native.markers.records.pop("enrollment~complete~node-3.json")
    with pytest.raises(ceph_native.Refusal, match="^not-ready$"):
        native.license()


def test_license_transport_keeps_its_own_native_budget(core_request, monkeypatch):
    transport = ceph_transport.Transport(core_request, {})
    received = []
    monkeypatch.setattr(transport, "_call", lambda host, source, payload, timeout, **kwargs: received.append((payload, timeout, kwargs)) or {})
    transport.call(core_request["hosts"][0], "license")
    payload, timeout, options = received[0]
    assert payload["payload"]["phase"] == "license" and timeout == 660
    assert payload["budget"] == 640 and options["worker_budget"] == 640


def test_batch_readback_retries_only_within_the_manager_wait_and_then_refuses(native):
    clock = recovery.manual_clock(native)
    inventory, unused = recovery.enrollment_fixture(native, {"config": 0, "inventory": 0})
    original = native.ceph
    reads = []

    def ceph(*args, **kwargs):
        if args == ("orch", "host", "ls") and inventory:
            reads.append(args)
            raise ceph_native.Refusal("native-command")
        return original(*args, **kwargs)

    native.ceph = ceph
    with pytest.raises(ceph_native.Refusal, match="^native-command$"):
        native.enroll()
    assert 1 < len(reads) <= ceph_native.MANAGER_WAIT // ceph_native.MANAGER_INTERVAL and clock["value"] < ceph_native.MANAGER_WAIT
    assert len(inventory) == 3
    native.ceph = original
    assert native.enroll() == {"changed": False}


# The Go planner's per-host disk bound for physical hosts: a Machine's 16 erase targets less its root disk.
PHYSICAL_DISKS = 15


def physical_disks(request, disks):
    """Every host physical, each selecting its own WWN disks in one OSD service per host."""
    services = [service for service in request["services"] if service["service_type"] != "osd"]
    for number, host in enumerate(request["hosts"], start=1):
        wwns = ["0x5%015x" % (number * 64 + disk) for disk in range(disks)]
        host.update(physical=True, hardware={"uuid": "11111111-1111-4111-8111-1111111111%02d" % number, "macs": ["02:00:00:00:%02x:01" % number]})
        host["devices"] = [{"path": "/dev/disk/by-id/wwn-" + wwn, "wwn": wwn, "serial": "", "sizeBytes": 0} for wwn in wwns]
        services.append({"service_type": "osd", "service_id": "data-" + str(number), "placement": {"hosts": [host["name"]]},
                         "spec": {"data_devices": {"paths": [device["path"] for device in host["devices"]]}}})
    request["services"] = services


@pytest.mark.parametrize("count,disks", [(3, 3), (3, 5), (3, PHYSICAL_DISKS), (BOUND, PHYSICAL_DISKS)])
def test_osd_preparation_round_is_one_call_per_physical_host_whatever_its_disks(core_request, monkeypatch, tmp_path, count, disks):
    grow_hosts(core_request, count)
    core_request["clusterSSHTransport"] = "verifiedTunnel"
    core.package_intent(core_request)
    physical_disks(core_request, disks)
    ceph_native.validate(core_request)
    hosts = core_request["hosts"]
    counts, lock, submitted, calls = Counter(), threading.Lock(), [], []
    barrier = threading.Barrier(count)

    class Transport(core.ReadinessTransport):
        def call(self, host, phase, private=None, **kwargs):
            with lock:
                counts[phase] += 1
                calls.append((host["name"], phase))
            if phase == "osd_prepare":
                barrier.wait(timeout=5)
            if phase == "prerequisites":
                return {"name": host["name"], "owned": False, "exists": False,
                        "recovery": staging.recovery_record(core_request, host["name"], "unclaimed")}
            if phase == "bootstrap_state":
                state = staging.recovery_record(core_request, host["name"], "unclaimed")
                state["evidence"] = dict(core.observation(core_request), owned=False, exists=False, removed=False)
                return state
            if phase in ("tunnel_configure", "tunnel_mount"):
                return {"changed": True}
            if phase == "host_devices":
                return {"devices": [{"host": host["name"], "path": device["path"], "serial": "S-" + device["wwn"], "deviceID": "NVME_" + device["wwn"],
                                     "wwn": device["wwn"], "kernelPath": "/dev/nvme%dn1" % disk, "sizeBytes": 1 << 40, "rotational": False}
                                    for disk, device in enumerate(host["devices"])]}
            if phase == "services":
                submitted.extend(kwargs["devices"])
            if phase == "enroll":
                return {"changed": True, "remaining": counts[phase] < count}
            return super().call(host, phase, private, **kwargs)

    clock = core.ReadinessClock()
    transport = Transport(core_request, clock, ready_after=1)
    ceph_core.execute(core_request, "apply", "d" * 64, transport, {"dashboard": str(tmp_path / "dashboard")}, now=clock.now, pause=clock.pause)
    assert counts["osd_prepare"] == count and counts["host_devices"] == 2 * count
    assert counts["devices"] == 2 * count and counts["services"] == 1
    assert Counter(host for host, phase in calls if phase == "osd_prepare") == Counter(host["name"] for host in hosts)
    identity_reads = [index for index, (unused_host, phase) in enumerate(calls) if phase == "host_devices"]
    assert max(identity_reads[:count]) < next(index for index, (unused_host, phase) in enumerate(calls) if phase == "devices")
    assert max(identity_reads) < next(index for index, (unused_host, phase) in enumerate(calls) if phase == "osd_prepare")
    assert 10 + 5 + counts["enroll"] + counts["services"] == 16 + count
    assert [(row["host"], row["path"]) for row in submitted] == [(host["name"], device["path"]) for host in hosts for device in host["devices"]]
    assert len(submitted) == count * disks


def test_worker_admits_every_selected_disk_of_a_physical_host_and_still_refuses_shared_wwns(core_request):
    physical_disks(core_request, PHYSICAL_DISKS)
    ceph_native.validate(core_request)
    shared = copy.deepcopy(core_request)
    shared["hosts"][1]["devices"][-1] = copy.deepcopy(shared["hosts"][0]["devices"][0])
    shared["services"][-2]["spec"]["data_devices"]["paths"][-1] = shared["hosts"][0]["devices"][0]["path"]
    with pytest.raises(ceph_native.Refusal):
        ceph_native.validate(shared)
