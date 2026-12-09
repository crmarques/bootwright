"""A remote Ceph run holds its block's lease for its life: a held lease is a run still in flight, never a stopped one (B573)."""

import os
import signal
import time

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_export_native, ceph_native, ceph_native_nfs, ceph_native_nvmeof, ceph_native_object, ceph_native_resources, ceph_native_units,
    ceph_package_worker, ceph_packages, ceph_replication_native, ceph_smb_native, host_lock,
)

OWNER = "context-owner-a"


def core(action="cluster", owner=OWNER, **members):
    return dict({"owner": owner, "cluster": "ceph-a", "action": action, "version": "ceph-core-v1"}, **members)


def scope(owner=OWNER):
    return {"owner": owner, "cluster": "ceph-a", "version": "ceph-core-v1"}


def envelope(phase, request=None, host="node-1"):
    return {"request": core() if request is None else request, "host": host, "phase": phase, "private": {}}


def replication(phase):
    side = {"scope": scope()}
    return {"request": {"object": "mirror-a", "primary": side, "secondary": {"scope": scope()}}, "host": "node-1", "phase": phase,
            "private": {}, "side": "primary", "image": -1}


def export(phase):
    return {"request": {"name": "export-a", "scope": scope()}, "host": "node-1", "phase": phase, "private": {}}


def smb(phase):
    return {"request": {"object": "share-a", "scope": scope()}, "host": "node-1", "phase": phase, "private": {}}


@pytest.fixture
def recorded(monkeypatch):
    """The leased dispatch body: what it saw of its own lease, with no native command."""
    seen = []

    def body(value):
        name = ceph_native.lease_name(value)
        try:
            with host_lock.shared(name, root=ceph_native.LEASE_ROOT) as descriptor:
                state = "free" if descriptor is not None else "absent"
        except host_lock.Busy:
            state = "held"
        seen.append((value["phase"], state))
        return {"changed": False}

    monkeypatch.setattr(ceph_native, "dispatch_leased", body)
    return seen


def lease_of(value):
    return ceph_native.lease_name(value)


def every_dispatched_phase():
    core_phases = set(ceph_native.CORE_PHASES)
    for phases in (ceph_native_resources.PHASES, ceph_native_units.PHASES, ceph_native_object.PHASES, ceph_native_object.USER_PHASES,
                   ceph_native_object.BUCKET_PHASES, ceph_native_nfs.EXPORT_PHASES, ceph_native_nvmeof.PHASES):
        core_phases |= set(phases)
    values = [envelope(phase) for phase in sorted(core_phases - ceph_native.HOST_PHASES - set(ceph_native.PHYSICAL_PHASES))]
    values += [envelope(phase, scope()) for phase in sorted(ceph_native.HOST_PHASES | set(ceph_native.PHYSICAL_PHASES))]
    values += [export(phase) for phase in ceph_export_native.PHASES] + [smb(phase) for phase in sorted(ceph_smb_native.PHASES)]
    values += [replication(phase) for phase in sorted(ceph_replication_native.PHASES)]
    return values


def test_every_effect_phase_holds_its_block_lease_until_dispatch_returns(recorded):
    value = envelope("services")
    assert ceph_native.dispatch(value) == {"changed": False}
    assert recorded == [("services", "held")]
    assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "free"


def test_a_held_lease_refuses_remote_run_active_before_any_native_command(recorded):
    value = envelope("services")
    descriptor = host_lock.hold(lease_of(value), "earlier run", root=ceph_native.LEASE_ROOT)
    try:
        with pytest.raises(ceph_native.Refusal) as refused:
            ceph_native.dispatch(value)
        assert str(refused.value) == "remote-run-active"
        assert recorded == []
    finally:
        host_lock.release(descriptor)
    ceph_native.dispatch(value)
    assert recorded == [("services", "held")]


def test_a_read_only_phase_reports_a_held_lease_and_takes_nothing(recorded):
    value = envelope("observe")
    assert ceph_native.dispatch(value) == {"changed": False}
    assert recorded == [("observe", "absent")] and host_lock.listed(ceph_native.LEASE_ROOT) == []
    descriptor = host_lock.hold(lease_of(value), "apply", root=ceph_native.LEASE_ROOT)
    try:
        with pytest.raises(ceph_native.Refusal) as refused:
            ceph_native.dispatch(value)
        assert str(refused.value) == "remote-run-active" and len(recorded) == 1
    finally:
        host_lock.release(descriptor)


def test_a_foreign_owned_or_symlinked_lease_path_refuses_lease_unsafe(recorded, tmp_path):
    elsewhere = tmp_path / "elsewhere"
    elsewhere.mkdir(mode=0o700)
    os.makedirs(host_lock.ROOT, mode=0o700)
    os.symlink(elsewhere, ceph_native.LEASE_ROOT)
    for phase in ("services", "observe"):
        with pytest.raises(ceph_native.Refusal) as refused:
            ceph_native.dispatch(envelope(phase))
        assert str(refused.value) == "lease-unsafe"
    os.unlink(ceph_native.LEASE_ROOT)
    os.mkdir(ceph_native.LEASE_ROOT, 0o755)
    with pytest.raises(ceph_native.Refusal) as refused:
        ceph_native.dispatch(envelope("services"))
    assert str(refused.value) == "lease-unsafe"
    assert recorded == [] and list(elsewhere.iterdir()) == []


def test_apply_and_removal_requests_of_one_block_name_the_same_lease():
    pool = {"name": "pool-a", "size": 3}
    for applied, removed in (
            (envelope("services"), envelope("kept_host_remove")),
            (envelope("bootstrap"), envelope("managers_stop")),
            (envelope("pool", core("pool", pool=pool)), envelope("destroy", core("pool", pool=dict(pool, size=2)))),
            (envelope("unit", core("service", service={"id": "rgw.a"})), envelope("destroy", core("service", service={"id": "rgw.a"}))),
            (envelope("images", scope()), envelope("host_release", scope())),
            (envelope("route", scope()), envelope("physical_host_remove", scope())),
            (envelope("packages", scope()), envelope("host_observe", scope())),
            (export("export_apply"), export("export_observe")),
            (smb("smb_apply"), smb("smb_observe")),
            (replication("replication_prepare"), replication("replication_pool_observe"))):
        assert lease_of(applied) == lease_of(removed), (applied["phase"], removed["phase"])
        assert host_lock.NAME.fullmatch(lease_of(applied)) and len(lease_of(applied)) == 51


def test_two_contexts_and_two_blocks_never_share_a_lease_name():
    names = [lease_of(value) for value in (
        envelope("services"), envelope("services", core(owner="context-owner-b")), envelope("services", dict(core(), cluster="ceph-b")),
        envelope("pool", core("pool", pool={"name": "pool-a"})), envelope("pool", core("pool", pool={"name": "pool-b"})),
        envelope("pool", core("rbd", rbd={"name": "pool-a"})), envelope("images", scope()), envelope("images", scope(), host="node-2"),
        export("export_apply"), smb("smb_apply"), replication("replication_prepare"))]
    assert len(set(names)) == len(names)
    assert lease_of(envelope("services", host="node-2")) == lease_of(envelope("services"))
    prefixes = {name.split("-")[1] for name in names[:2]}
    assert len(prefixes) == 2


def test_every_dispatched_phase_runs_inside_the_lease(recorded):
    values = every_dispatched_phase()
    for value in sorted(values, key=lambda value: value["phase"] in ceph_native.LEASE_FOOTPRINT_PHASES):
        ceph_native.dispatch(value)
    effects = [phase for phase, state in recorded if state == "held"]
    reads = [phase for phase, state in recorded if state != "held"]
    assert len(recorded) == len(values)
    assert set(reads) == {value["phase"] for value in values if ceph_native.lease_read_only(value["phase"])}
    assert "bootstrap" in effects and "osd_prepare" in effects and "images" in effects and "export_apply" in effects
    assert "observe" in reads and "host_observe" in reads and "smb_observe" in reads and "prerequisites" in reads
    for phase in ceph_native.CREDENTIAL_READ_ONLY_PHASES:
        assert phase not in effects


def test_the_package_worker_holds_the_host_block_lease(monkeypatch):
    request = dict(scope(), packages={"sources": []})
    payload = {"request": request, "host": "node-1", "private": {"certificate": "pem"}}
    seen = []

    def prepare(value, host, certificate, trust=None, deadline=None, worker_lease=None):
        assert deadline is None
        os.fstat(worker_lease)
        seen.append(host_lock.probe(ceph_native.lease_name(envelope("images", request)), root=ceph_native.LEASE_ROOT))
        return {"changed": False}

    monkeypatch.setattr(ceph_packages, "prepare", prepare)
    assert ceph_packages.entrypoint(payload) == {"changed": False} and seen == ["held"]
    descriptor = host_lock.hold(ceph_native.lease_name(envelope("images", request)), "host apply", root=ceph_native.LEASE_ROOT)
    try:
        with pytest.raises(ceph_native.Refusal) as refused:
            ceph_packages.entrypoint(payload)
        assert str(refused.value) == "remote-run-active" and seen == ["held"]
    finally:
        host_lock.release(descriptor)
    assert "host_lock" in ceph_package_worker.MODULES and "remote-run-active" in ceph_package_worker.REASONS


def fork_child(action):
    """A forked child running action; its pid and the read end of a pipe it writes one byte to once ready."""
    ready, signal_ready = os.pipe()
    child = os.fork()
    if child == 0:
        os.close(ready)
        try:
            action(signal_ready)
        finally:
            os._exit(0)
    os.close(signal_ready)
    return child, ready


def killed(child):
    """Kill the child and prove the kill fired, not a normal exit."""
    os.kill(child, signal.SIGKILL)
    unused_child, status = os.waitpid(child, 0)
    assert os.WIFSIGNALED(status) and os.WTERMSIG(status) == signal.SIGKILL, "the kill never fired"


def wait_ready(ready):
    assert os.read(ready, 1) == b"r", "the child never reached its kill point"
    os.close(ready)


@pytest.mark.serial
def test_kill_holder_child_frees_the_lease_and_the_next_hold_takes_it(recorded):
    value = envelope("services")

    def hold_forever(signal_ready):
        with ceph_native.remote_lease(value):
            os.write(signal_ready, b"r")
            time.sleep(60)

    child, ready = fork_child(hold_forever)
    wait_ready(ready)
    assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "held"
    with pytest.raises(ceph_native.Refusal):
        ceph_native.dispatch(value)
    killed(child)
    ceph_native.dispatch(value)
    assert recorded == [("services", "held")]


@pytest.mark.serial
def test_kill_between_create_and_flock_leaves_a_free_lease(recorded):
    value = envelope("services")

    def die_before_flock(signal_ready):
        real_flock = host_lock.fcntl.flock

        def flock(descriptor, operation):
            if operation & host_lock.fcntl.LOCK_EX:
                os.write(signal_ready, b"r")
                time.sleep(60)
            else:
                real_flock(descriptor, operation)

        host_lock.fcntl.flock = flock
        ceph_native.dispatch(value)

    child, ready = fork_child(die_before_flock)
    wait_ready(ready)
    killed(child)
    assert host_lock.listed(ceph_native.LEASE_ROOT) == [lease_of(value)]
    assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "free"
    ceph_native.dispatch(value)
    assert recorded == [("services", "held")]


@pytest.mark.serial
def test_kill_during_retire_leaves_either_a_free_lease_or_none(recorded):
    removal = envelope("host_release", scope())
    other = envelope("services")
    os.close(host_lock.hold(lease_of(other), "earlier", root=ceph_native.LEASE_ROOT))

    def die_before_unlink(signal_ready):
        def unlink(path, *, dir_fd=None):
            os.write(signal_ready, b"r")
            time.sleep(60)

        host_lock.os.unlink = unlink
        ceph_native.dispatch(removal)

    child, ready = fork_child(die_before_unlink)
    wait_ready(ready)
    killed(child)
    left = host_lock.listed(ceph_native.LEASE_ROOT)
    assert lease_of(other) in left
    assert all(host_lock.probe(name, root=ceph_native.LEASE_ROOT) == "free" for name in left)
    ceph_native.dispatch(removal)
    assert not os.path.lexists(ceph_native.LEASE_ROOT)


@pytest.mark.serial
def test_kill_supervisor_keeps_the_lease_while_the_child_runs(recorded):
    value = envelope("bootstrap")
    worker_pid, worker_reported = os.pipe()

    def supervisor(signal_ready):
        def worker(child_ready):
            os.setsid()
            with ceph_native.remote_lease(value):
                os.write(child_ready, b"r")
                time.sleep(60)

        inner, inner_ready = fork_child(worker)
        wait_ready(inner_ready)
        os.write(worker_reported, str(inner).encode() + b"\n")
        os.write(signal_ready, b"r")
        time.sleep(60)

    child, ready = fork_child(supervisor)
    os.close(worker_reported)
    wait_ready(ready)
    worker = int(os.read(worker_pid, 32).decode().strip())
    os.close(worker_pid)
    killed(child)
    try:
        assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "held"
        with pytest.raises(ceph_native.Refusal) as refused:
            ceph_native.dispatch(envelope("observe"))
        assert str(refused.value) == "remote-run-active"
    finally:
        os.kill(worker, signal.SIGKILL)
    deadline = time.monotonic() + 10
    while host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "held" and time.monotonic() < deadline:
        time.sleep(0.05)
    assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "free"


def test_host_removal_retires_free_leases_and_the_empty_area(recorded):
    for value in (envelope("services"), envelope("pool", core("pool", pool={"name": "pool-a"})), envelope("images", scope())):
        ceph_native.dispatch(value)
    assert len(host_lock.listed(ceph_native.LEASE_ROOT)) == 3
    ceph_native.dispatch(envelope("kept_host_remove"))
    assert host_lock.listed(ceph_native.LEASE_ROOT) == []
    ceph_native.dispatch(envelope("host_release", scope()))
    assert not os.path.lexists(ceph_native.LEASE_ROOT) and os.path.isdir(host_lock.ROOT)


def test_host_removal_refuses_while_a_lease_of_its_context_is_held(recorded):
    held = envelope("pool", core("pool", pool={"name": "pool-a"}))
    descriptor = host_lock.hold(lease_of(held), "pool apply", root=ceph_native.LEASE_ROOT)
    try:
        for removal in (envelope("host_release", scope()), envelope("kept_host_remove"), envelope("physical_host_remove", scope())):
            with pytest.raises(ceph_native.Refusal) as refused:
                ceph_native.dispatch(removal)
            assert str(refused.value) == "remote-run-active"
        assert recorded == []
    finally:
        host_lock.release(descriptor)


def test_host_removal_excludes_another_block_before_its_effect(recorded):
    with ceph_native.remote_lease(envelope("kept_host_remove", scope())):
        with pytest.raises(ceph_native.Refusal, match="^remote-run-active$"):
            ceph_native.dispatch(envelope("services"))
        assert not recorded
    for phase in ("claim", "packages", "services"):
        with pytest.raises(ceph_native.Refusal, match="^ownership$"):
            ceph_native.dispatch(envelope(phase))
    assert not recorded
    other_cluster = dict(core(), cluster="ceph-b")
    ceph_native.dispatch(envelope("services", other_cluster))
    ceph_native.dispatch(envelope("services", core(owner="fresh-owner")))
    assert recorded == [("services", "held"), ("services", "held")]


def test_footprint_removal_keeps_its_lease_named_until_the_last_copy_closes():
    value = envelope("kept_host_remove")
    with pytest.raises(ceph_native.Refusal, match="^remote-run-active$"):
        with ceph_native.remote_lease(value) as descriptor:
            copy = os.dup(descriptor)
    try:
        assert host_lock.probe(lease_of(value), root=ceph_native.LEASE_ROOT) == "held"
        with pytest.raises(ceph_native.Refusal, match="^remote-run-active$"):
            with ceph_native.remote_lease(value):
                pytest.fail("cleanup admitted while a native child held its lease")
    finally:
        os.close(copy)
    with ceph_native.remote_lease(value):
        pass
    assert not os.path.lexists(ceph_native.LEASE_ROOT)


def test_interrupted_kept_removal_repeats_its_proofs_on_a_sealed_host(recorded):
    assert ceph_native.dispatch(envelope("kept_host_remove")) == {"changed": False}
    for phase in ("kept_unused", "kept_managers_stop", "kept_host_remove"):
        assert ceph_native.dispatch(envelope(phase)) == {"changed": False}
    assert recorded == [
        ("kept_host_remove", "held"), ("kept_unused", "held"), ("kept_managers_stop", "held"), ("kept_host_remove", "held"),
    ]


def test_host_removal_keeps_the_area_while_another_context_holds_a_lease(recorded):
    foreign = envelope("services", core(owner="context-owner-b"))
    descriptor = host_lock.hold(lease_of(foreign), "other context", root=ceph_native.LEASE_ROOT)
    try:
        ceph_native.dispatch(envelope("host_release", scope()))
        assert host_lock.listed(ceph_native.LEASE_ROOT) == [lease_of(foreign)]
        assert host_lock.probe(lease_of(foreign), root=ceph_native.LEASE_ROOT) == "held"
    finally:
        host_lock.release(descriptor)
