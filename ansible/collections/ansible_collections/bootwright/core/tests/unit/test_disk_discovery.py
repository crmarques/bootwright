"""Inventory boot and pull boundaries never authorize data disk writes."""

import errno
import os
import signal
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from types import SimpleNamespace
from pathlib import Path
from unittest.mock import Mock

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import absolute_deadline
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_boot as boot
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_controller as controller
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_worker as worker


def unpack(data):
    position, files = 0, {}
    while position < len(data):
        assert data[position : position + 6] == b"070701"
        fields = [int(data[position + 6 + index * 8 : position + 14 + index * 8], 16) for index in range(13)]
        position += 110
        name = data[position : position + fields[11] - 1].decode("ascii")
        position += fields[11]
        position += -position % 4
        content = data[position : position + fields[6]]
        position += fields[6]
        position += -position % 4
        if name == "TRAILER!!!":
            return files
        files[name] = content
    raise AssertionError("missing archive terminator")


def test_custom_init_calls_the_worker_in_the_actual_private_payload(monkeypatch):
    instance = controller.Controller.__new__(controller.Controller)
    instance.root = Path("/fixture")
    instance.binding = {"nonce": "a" * 64}
    instance.request = {"interfaces": [], "network": {}, "ssh": {"port": 22}, "deadlineSeconds": 1800}
    instance.load = lambda: {"token": "c" * 64}
    monkeypatch.setattr(controller.records, "read", lambda path: b"synthetic " + path.name.encode())
    payload = instance.payload()
    archive = unpack(boot.overlay(payload))
    init = archive["init"].decode()
    assert "python3 -I /run/discovery/disk_discovery_worker.py" in init
    assert archive["bootwright-discovery/disk_discovery_worker.py"] == payload["disk_discovery_worker.py"]
    assert "systemctl" not in init and "udevadm" not in init and "anaconda" not in init.lower()
    assert "init=/bootwright-discovery/no-fallback" in boot.ARGUMENTS
    assert "raid=noautodetect" in boot.ARGUMENTS
    mounts = [line for line in init.splitlines() if line.startswith("mount ")]
    assert len(mounts) == 4
    assert all(" -t " + kind in line for line, kind in zip(mounts, ("proc", "sysfs", "devtmpfs", "tmpfs")))
    assert "/proc/sys/kernel/modprobe" in init
    assert "/sys/bus/scsi/devices/*/modalias" in boot.DRIVERS
    assert "timeout -k 2 180" in init
    assert "--quiet" in boot.DRIVERS
    assert payload["host-key"] == b"synthetic host-key"
    assert payload["authorized_keys"] == b"restrict synthetic client-key.pub\n"
    assert "client-key" not in payload and "server.pem" not in payload
    assert "tls_trust.py" not in payload and "artifact.pem" not in payload
    assert "sysrq" not in init and "poweroff" not in init


def test_overlay_is_deterministic_bounded_and_has_no_traversal_or_links():
    first = boot.overlay({"request.json": b"{}"})
    assert first == boot.overlay({"request.json": b"{}"})
    for name in ("../escape", "/absolute", "a/../escape", "a//b"):
        with pytest.raises(ValueError):
            boot.newc([(name, b"", 0o600)])
    with pytest.raises(ValueError):
        boot.newc([("huge", b"x" * boot.MAX_OVERLAY, 0o600)])


def test_receipt_is_durable_before_ack_and_completed_boot_never_restarts():
    instance = controller.Controller.__new__(controller.Controller)
    instance.root = Mock()
    instance.root.__truediv__ = Mock(return_value=Mock(exists=Mock(return_value=True)))
    instance.evidence = Mock(return_value={"completed": True, "cleaned": True})
    instance.prepare = Mock(side_effect=AssertionError("recreated completed keys"))
    instance.reap = Mock()
    instance.finish_local = Mock(return_value={"completed": True, "cleaned": True})
    assert instance.apply() == {"completed": True, "cleaned": True}
    assert instance.destroy() == {"completed": True, "cleaned": True}


def test_controller_refuses_to_boot_or_stop_an_unowned_running_machine():
    instance = controller.Controller.__new__(controller.Controller)
    client = Mock()
    client.inserted.return_value = "https://example.test/another.iso"
    instance.client = lambda: client
    instance.target = lambda unused: "On"
    instance.publication = lambda: (Path("/fixture"), "https://example.test/owned.iso")
    instance.publish = Mock(side_effect=AssertionError("rebuilt while running"))
    instance.booted = lambda: True
    with pytest.raises(ValueError, match="already running"):
        instance.start()
    with pytest.raises(ValueError, match="lost ownership"):
        instance.cleanup()
    client.inserted.return_value = "https://example.test/owned.iso"
    instance.booted = lambda: False
    with pytest.raises(ValueError, match="already running"):
        instance.start()
    client.power.assert_not_called()
    client.insert.assert_not_called()


@pytest.mark.parametrize("failed_step, phase", [
    ("insert", "media-insertion"), ("boot_once", "boot-selection"), ("power", "power-on"),
])
def test_discovery_reports_the_exact_refused_boot_step_without_starting_later_steps(monkeypatch, failed_step, phase):
    instance = controller.Controller.__new__(controller.Controller)
    client = Mock()
    client.inserted.return_value = ""
    instance.client = lambda: client
    instance.target = Mock(return_value="Off")
    instance.publication = lambda: (Path("/fixture"), "https://example.test/owned.iso")
    instance.publish = Mock()
    instance.booted = Mock(return_value=False)
    instance.mark_boot = Mock()
    instance.prepare_ssh = Mock()
    instance.request = {"controller": {"virtualMedia": {"trust": "importCertificate", "enableVerification": False}}}
    instance.material = {"artifactCertificate": "/fixture/certificate.pem"}
    monkeypatch.setattr(controller.records, "read", lambda path: b"synthetic certificate")
    monkeypatch.setattr(controller, "listener_probe", Mock())
    getattr(client, failed_step).side_effect = controller.redfish_control.ControllerError("SECRET")
    with pytest.raises(controller.redfish_control.ControllerError):
        instance.start()
    assert instance.phase == phase
    assert instance.target.call_count == 2
    if failed_step == "insert":
        client.boot_once.assert_not_called()
    if failed_step != "power":
        client.power.assert_not_called()


def test_foreign_or_noncanonical_report_never_reaches_a_durable_receipt():
    instance = controller.Controller.__new__(controller.Controller)
    instance.binding = {"nonce": "a" * 64}
    value = {"version": "machine-disk-inventory-v1", "source": "linux", "binding": instance.binding, "disks": [{}]}
    wire = controller.canonical_json.canonical(value)
    assert instance.validate_report(wire) == value
    unknown = controller.canonical_json.canonical(dict(value, source="redfish"))
    for data in (wire + b"\n", wire.replace(b"a" * 64, b"b" * 64), b"x" * (controller.MAX_REPORT + 1), unknown):
        with pytest.raises(ValueError):
            instance.validate_report(data)


def test_networking_is_fixed_argv_and_binds_only_the_proved_mac():
    network = {"address": "192.0.2.10", "prefix": 24, "interface": "eno1", "type": "ethernet", "gateway": "192.0.2.1"}
    interfaces = [{"name": "eno1", "macAddress": "02:00:00:00:00:01"}]
    commands = worker.network_commands(network, interfaces, {"02:00:00:00:00:01": "eth0"})
    assert all(argv[0] == "/usr/sbin/ip" for argv in commands)
    assert ["/usr/sbin/ip", "link", "set", "dev", "eth0", "name", "bwdisco0"] in commands
    for bad in ("eno1;touch", "-bad", "a" * 16):
        with pytest.raises(ValueError):
            worker.network_commands(dict(network, interface=bad), interfaces, {"02:00:00:00:00:01": "eth0"})


def fixture_custody(tmp_path, monkeypatch):
    instance = controller.Controller.__new__(controller.Controller)
    instance.root = tmp_path / "custody"
    instance.root.mkdir()
    instance.binding = {"nonce": "a" * 64}
    instance.digest = "b" * 64
    instance.request = {"private": {"path": str(tmp_path / "served")}, "inventory": "automatic"}
    instance.client = Mock(return_value=Mock(inserted=Mock(return_value="")))
    instance.target = Mock(return_value="Off")
    monkeypatch.setattr(controller.records, "read", lambda path, limit=32768: path.read_bytes())
    monkeypatch.setattr(controller.records, "directory", lambda *args: None)

    def write(path, data):
        with path.open("xb") as stream:
            stream.write(data)

    monkeypatch.setattr(controller.records, "write", write)
    return instance


def test_missing_custody_cleanup_proves_no_external_effect(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    proof = instance.destroy()
    assert proof == {"version": controller.VERSION, "request": instance.digest, "completed": False, "cleaned": True}
    instance.client.return_value.power.assert_not_called()
    instance.client.return_value.eject.assert_not_called()


@pytest.mark.parametrize("boundary", ("running", "media", "publication"))
def test_lost_custody_never_mints_new_authority(tmp_path, monkeypatch, boundary):
    instance = fixture_custody(tmp_path, monkeypatch)
    if boundary == "running":
        instance.target.return_value = "On"
    elif boundary == "media":
        instance.client.return_value.inserted.return_value = "https://example.test/unknown.iso"
    else:
        parent = Path(instance.request["private"]["path"])
        parent.mkdir()
        (parent / "unknown").mkdir()
    for command in (instance.prepare, instance.destroy):
        with pytest.raises(ValueError, match="unresolved"):
            command()
    assert not (instance.root / "custody.json").exists()
    instance.client.return_value.power.assert_not_called()


@pytest.mark.parametrize("missing", (None, "initrd-0", "initrd-1", "both"))
def test_completed_cleanup_resumes_after_each_private_image_deletion(tmp_path, monkeypatch, missing):
    instance = fixture_custody(tmp_path, monkeypatch)
    instance.remove_unprepared()
    for name in ("initrd-0", "initrd-1"):
        if missing not in (name, "both"):
            (instance.root / name).write_bytes(b"private fixture")
    instance.client = Mock(side_effect=AssertionError("revisited installed machine"))
    assert instance.destroy()["cleaned"]
    assert not any(instance.root.glob("initrd-*"))


def test_receive_reuses_the_immutable_report_without_requiring_another_boot(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    wire = controller.canonical_json.canonical({"version": "machine-disk-inventory-v1", "source": "linux", "binding": instance.binding, "disks": [{}]})
    instance.request["deadlineSeconds"] = 1800
    (instance.root / "report.json").write_bytes(wire)
    instance.pull = Mock(side_effect=AssertionError("pulled again after a durable report"))
    assert instance.receive() == wire


@pytest.mark.serial
def test_total_deadline_stops_continuous_activity_and_restores_handler():
    previous = signal.getsignal(signal.SIGALRM)
    with pytest.raises(TimeoutError):
        with absolute_deadline.limited(0.02):
            while True:
                time.monotonic()
    assert signal.getitimer(signal.ITIMER_REAL) == (0.0, 0.0)
    assert signal.getsignal(signal.SIGALRM) == previous
    with absolute_deadline.limited(1):
        with pytest.raises(ValueError, match="already holds"):
            with absolute_deadline.limited(1):
                pass


def test_removed_discovery_never_recreates_private_keys(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    instance.destroy()
    instance.prepare = Mock(side_effect=AssertionError("recreated removed transport keys"))
    with pytest.raises(ValueError, match="removed"):
        instance.apply()
    assert not (instance.root / "ssh").exists()


def test_observation_cannot_complete_before_local_cleanup_is_sealed(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    instance.remove_unprepared()
    (instance.root / "sealed.json").unlink()
    image = instance.root / "discovery.iso"
    image.write_bytes(b"interrupted private fixture")
    instance.client = Mock(side_effect=AssertionError("observation revisited hardware after committed cleanup"))
    assert instance.evidence() == {"version": controller.VERSION, "request": instance.digest, "completed": False, "cleaned": False}
    assert image.exists()
    instance.client = Mock(side_effect=AssertionError("revisited hardware after external cleanup"))
    assert instance.destroy()["cleaned"]
    assert not image.exists()
    instance.reap = Mock(side_effect=AssertionError("observation performed local cleanup"))
    assert instance.evidence()["cleaned"]


def test_publication_deletion_is_durable_before_completion(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    state = {"binding": instance.binding, "token": "a" * 64}
    (instance.root / "custody.json").write_bytes(controller.canonical_json.canonical(state))
    parent = Path(instance.request["private"]["path"])
    directory = parent / state["token"]
    directory.mkdir(parents=True)
    (directory / "discovery.iso").write_bytes(b"private image fixture")
    certificate = tmp_path / "certificate.pem"
    certificate.write_bytes(b"certificate fixture")
    instance.material = {"artifactCertificate": str(certificate)}
    instance.request["controller"] = {"virtualMedia": {"restoreVerification": False, "removeCertificate": False}}
    instance.publication = lambda: (directory, "https://example.test/private/discovery.iso")
    events = []
    fsync = controller.os.fsync

    def synced(fd):
        events.append(("fsync", os.readlink("/proc/self/fd/" + str(fd))))
        fsync(fd)

    write = controller.records.write

    def written(path, data):
        events.append(("write", path.name))
        write(path, data)

    monkeypatch.setattr(controller.os, "fsync", synced)
    monkeypatch.setattr(controller.records, "write", written)
    instance.cleanup()
    instance.finish(False)
    assert not directory.exists()
    assert events.index(("fsync", str(parent))) < events.index(("write", "completed.json"))


def root_owned_tree(tmp_path, monkeypatch, foreign_inode=None):
    # Tests run without root. Keep real mkdir, lstat, modes, file publication
    # and fsync; simulate only root ownership and a safe fixture ancestry.
    original_lstat = Path.lstat
    monkeypatch.setattr(controller, "ROOT", tmp_path)

    def observed(path, *args, **kwargs):
        fields = list(original_lstat(path, *args, **kwargs))
        fields[4] = 0
        if path != tmp_path and tmp_path not in path.parents:
            fields[0] &= ~0o022
        return os.stat_result(fields)

    monkeypatch.setattr(Path, "lstat", observed)
    original_fstat = os.fstat

    def owned(fd):
        fields = list(original_fstat(fd))
        fields[4] = 1 if fields[1] == foreign_inode else 0
        return os.stat_result(fields)

    monkeypatch.setattr(os, "fstat", owned)


@pytest.mark.parametrize("layout", [
    "existing", "new", "unsafe-parent", "linked-parent", "writable-child", "linked-child", "foreign-child", "wrong-suffix", *range(1, 7),
])
def test_publication_accepts_the_qualified_initramfs_growth(tmp_path, monkeypatch, layout):
    instance = controller.Controller.__new__(controller.Controller)
    instance.root = tmp_path / "custody"
    instance.root.mkdir()
    image = tmp_path / "remastered.iso"
    image.write_bytes(b"synthetic private ISO")
    serving = tmp_path / "served"
    serving.mkdir(mode=0o700)
    components = ("private", "os", "discovery", "node", "ctx-" + "c" * 32, "a" * 64)
    destination = serving.joinpath(*components)
    if layout == "existing":
        destination.mkdir(parents=True)
    elif layout == "unsafe-parent":
        serving.chmod(0o777)
    elif layout == "linked-parent":
        serving.rmdir()
        (tmp_path / "elsewhere").mkdir(mode=0o700)
        serving.symlink_to(tmp_path / "elsewhere", target_is_directory=True)
    elif layout == "writable-child":
        (serving / "private").mkdir(mode=0o700)
        (serving / "private").chmod(0o777)
    elif layout == "linked-child":
        (tmp_path / "elsewhere").mkdir(mode=0o700)
        (serving / "private").symlink_to(tmp_path / "elsewhere", target_is_directory=True)
    elif layout == "foreign-child":
        (serving / "private").mkdir(mode=0o700)
    elif isinstance(layout, int):
        for index in range(layout):
            serving.joinpath(*components[:index + 1]).mkdir(mode=0o700 if index == layout - 1 else 0o711)
    instance.binding = {"machine": "node"}
    instance.request = {"identity": {"ownershipId": components[-2]},
                        "bootMedia": {"size": 64 << 20}, "private": {"path": str(destination.parent)}}
    if layout == "wrong-suffix":
        instance.request["private"]["path"] = str(serving / "other")
    instance.load = lambda: {"token": "a" * 64}
    instance.payload = lambda: {}
    instance.publication = lambda: (destination, "https://example.test/private/discovery.iso")

    def build(*args):
        image.write_bytes(b"synthetic private ISO")
        return image

    monkeypatch.setattr(controller.media, "remaster", build)

    @contextmanager
    def source(*args):
        yield "/held"
    monkeypatch.setattr(controller.media, "verified_source", source)
    monkeypatch.setattr(controller.media.ssh_sources, "inspect", lambda *args: {"rootSize": 1 << 30})
    monkeypatch.setattr(controller.media, "native", Mock(return_value=b""))
    foreign_inode = (serving / "private").stat().st_ino if layout == "foreign-child" else None
    root_owned_tree(tmp_path, monkeypatch, foreign_inode)
    original_fstat = os.fstat
    inode = image.stat().st_ino

    def remastered_size(fd):
        observed = original_fstat(fd)
        if observed.st_ino == inode:
            fields = list(observed)
            fields[6] = instance.request["bootMedia"]["size"] + controller.media.MAX_INITRD // 2
            return os.stat_result(fields)
        return observed

    monkeypatch.setattr(controller.os, "fstat", remastered_size)
    monkeypatch.setattr(controller.os, "statvfs", lambda path: SimpleNamespace(f_bavail=1 << 20, f_frsize=4096, f_bsize=4096))
    instance.lock = os.open(instance.root, os.O_RDONLY | os.O_DIRECTORY)
    try:
        if layout in ("unsafe-parent", "linked-parent", "writable-child", "linked-child", "foreign-child"):
            with pytest.raises((controller.records.Refused, OSError)):
                instance.publish()
            assert not (destination / "discovery.iso").exists()
            if layout in ("linked-parent", "linked-child"):
                assert list((tmp_path / "elsewhere").iterdir()) == []
            if layout == "writable-child":
                assert (serving / "private").stat().st_mode & 0o777 == 0o777
            if layout == "foreign-child":
                assert (serving / "private").stat().st_mode & 0o777 == 0o700
            return
        if layout == "wrong-suffix":
            with pytest.raises(ValueError, match="discovery publication path"):
                instance.publish()
            assert list(serving.iterdir()) == []
            return
        instance.publish()
        assert instance.phase == "publication"
        assert (destination / "discovery.iso").read_bytes() == b"synthetic private ISO"
        if layout != "existing":
            for index in range(1, len(components) + 1):
                assert serving.joinpath(*components[:index]).stat().st_mode & 0o777 == 0o711
        assert serving.stat().st_mode & 0o777 == 0o700
        instance.publish()
        assert (destination / "discovery.iso").read_bytes() == b"synthetic private ISO"
    finally:
        os.close(instance.lock)


def test_parallel_discoveries_share_only_the_proved_publication_parents(tmp_path, monkeypatch):
    serving = tmp_path / "served"
    serving.mkdir(mode=0o700)
    root_owned_tree(tmp_path, monkeypatch)

    def directories(number):
        instance = controller.Controller.__new__(controller.Controller)
        instance.binding = {"machine": "node-" + str(number)}
        owner = "ctx-" + "c" * 32
        private = serving / "private" / "os" / "discovery" / instance.binding["machine"] / owner
        instance.request = {"identity": {"ownershipId": owner}, "private": {"path": str(private)}}
        destination = private / (str(number) * 64)
        instance.publication_directories(destination)
        return destination

    with ThreadPoolExecutor(max_workers=3) as workers:
        destinations = list(workers.map(directories, (1, 2, 3)))
    for destination in destinations:
        assert destination.stat().st_mode & 0o777 == 0o711
    assert serving.stat().st_mode & 0o777 == 0o700


@pytest.mark.parametrize("mask", (0o022, 0o077, 0o777))
def test_published_iso_has_serving_permissions_independent_of_umask(tmp_path, mask):
    source, target = tmp_path / "source.iso", tmp_path / "published.iso"
    content = b"synthetic private discovery ISO"
    source.write_bytes(content)
    previous = os.umask(mask)
    try:
        controller.publish_image(source, target, len(content))
    finally:
        os.umask(previous)
    assert target.read_bytes() == content
    assert target.stat().st_mode & 0o777 == 0o640


def test_publication_completes_valid_short_writes(tmp_path, monkeypatch):
    source, target = tmp_path / "image.iso", tmp_path / "published.iso"
    content = b"synthetic discovery ISO" * 500
    source.write_bytes(content)
    original = os.write
    writes = []

    def short_write(fd, data):
        writes.append(len(data))
        return original(fd, data[:37])

    monkeypatch.setattr(controller.os, "write", short_write)
    monkeypatch.setattr(controller.os, "rename", Mock(side_effect=OSError(errno.EXDEV, "synthetic filesystem boundary")))
    controller.publish_image(source, target, len(content))
    assert len(writes) > 1
    assert target.read_bytes() == content
    assert not list(tmp_path.glob(".stage-*"))


def test_publication_checks_available_space_before_creating_a_stage(tmp_path, monkeypatch):
    source, target = tmp_path / "image.iso", tmp_path / "published.iso"
    source.write_bytes(b"synthetic discovery ISO")
    target.write_bytes(b"previous publication")
    monkeypatch.setattr(controller.os, "statvfs", lambda path: SimpleNamespace(f_bavail=1, f_frsize=1, f_bsize=4096))
    writer = Mock(side_effect=AssertionError("copy started without capacity"))
    monkeypatch.setattr(controller.os, "write", writer)
    monkeypatch.setattr(controller.os, "rename", Mock(side_effect=OSError(errno.EXDEV, "synthetic filesystem boundary")))
    with pytest.raises(OSError) as caught:
        controller.publish_image(source, target, source.stat().st_size)
    assert caught.value.errno == errno.ENOSPC
    assert target.read_bytes() == b"previous publication"
    assert not list(tmp_path.glob(".stage-*"))
    writer.assert_not_called()


@pytest.mark.parametrize("failure", (0, errno.ENOSPC, errno.EDQUOT))
def test_failed_publication_preserves_the_destination_and_removes_its_stage(tmp_path, monkeypatch, failure):
    source, target = tmp_path / "image.iso", tmp_path / "published.iso"
    source.write_bytes(b"synthetic discovery ISO")
    target.write_bytes(b"previous publication")
    original = os.write
    calls = []

    def fail_after_progress(fd, data):
        calls.append(len(data))
        if len(calls) == 1:
            return original(fd, data[:3])
        if failure:
            raise OSError(failure, "SECRET filesystem detail")
        return 0

    monkeypatch.setattr(controller.os, "write", fail_after_progress)
    monkeypatch.setattr(controller.os, "rename", Mock(side_effect=OSError(errno.EXDEV, "synthetic filesystem boundary")))
    with pytest.raises(OSError if failure else ValueError) as caught:
        controller.publish_image(source, target, source.stat().st_size)
    if failure:
        assert caught.value.errno == failure
    else:
        assert str(caught.value) == "discovery publication copy"
    assert len(calls) == 2
    assert target.read_bytes() == b"previous publication"
    assert not list(tmp_path.glob(".stage-*"))


def test_publication_still_refuses_images_beyond_the_component_bound(tmp_path):
    source, target = tmp_path / "image.iso", tmp_path / "published.iso"
    source.write_bytes(b"oversized synthetic media")
    with pytest.raises(ValueError, match="publication size"):
        controller.publish_image(source, target, source.stat().st_size - 1)
    assert not target.exists() and not list(tmp_path.glob(".stage-*"))


@pytest.mark.parametrize("source_size", [True, False, 0, -1, "1024", controller.media.MAX_SOURCE + 1])
def test_publication_derivation_refuses_invalid_source_sizes(source_size):
    with pytest.raises(ValueError, match="source size bound"):
        controller.media.publication_bound(source_size)


def test_publication_bound_comes_from_the_qualified_components():
    source_size = 64 << 20
    expected = source_size + len(controller.media.SUPPORTED_INITRDS) * (controller.media.MAX_INITRD + boot.MAX_OVERLAY)
    assert controller.media.publication_bound(source_size) == expected + controller.media.MAX_BOOT_GROWTH


def test_exact_publication_limit_is_accepted_but_the_next_byte_is_refused(tmp_path):
    source, target = tmp_path / "image.iso", tmp_path / "published.iso"
    content = b"synthetic media at its bound"
    source.write_bytes(content)
    controller.publish_image(source, target, source.stat().st_size)
    assert target.read_bytes() == content
    target.unlink()
    source.write_bytes(content)
    with pytest.raises(ValueError, match="publication size"):
        controller.publish_image(source, target, source.stat().st_size - 1)
    assert not target.exists()


def test_publication_refuses_nonregular_and_symlink_sources(tmp_path):
    target = tmp_path / "published.iso"
    with pytest.raises(ValueError, match="publication file"):
        controller.publish_image(tmp_path, target, 1 << 20)
    link = tmp_path / "image.iso"
    link.symlink_to(tmp_path)
    with pytest.raises(OSError):
        controller.publish_image(link, target, 1 << 20)
    assert not target.exists() and not list(tmp_path.glob(".stage-*"))


@pytest.mark.parametrize("power,media,allowed", [
    ("On", "owned", True), ("Off", "owned", True), ("Off", "", True),
    ("On", "", False), ("On", "foreign", False), ("Off", "foreign", False), ("Unknown", "owned", False), ("Off", None, False),
])
def test_unfinished_observation_proves_live_ownership_without_mutation(tmp_path, monkeypatch, power, media, allowed):
    instance = fixture_custody(tmp_path, monkeypatch)
    state = {"binding": instance.binding, "token": "a" * 64}
    (instance.root / "custody.json").write_bytes(controller.canonical_json.canonical(state))
    instance.publication = Mock(return_value=(tmp_path / "private", "owned"))
    instance.target.return_value = power
    instance.client.return_value.inserted.return_value = media
    monkeypatch.setattr(controller.records, "write", Mock(side_effect=AssertionError("observation wrote custody")))
    before = sorted(path.name for path in instance.root.iterdir())
    if allowed:
        assert instance.evidence() == {"version": controller.VERSION, "request": instance.digest, "completed": False, "cleaned": False}
    else:
        with pytest.raises(ValueError):
            instance.evidence()
    assert sorted(path.name for path in instance.root.iterdir()) == before
    instance.target.assert_called_once_with(instance.client.return_value)
    instance.client.return_value.power.assert_not_called()
    instance.client.return_value.insert.assert_not_called()
    instance.client.return_value.eject.assert_not_called()


def test_unfinished_observation_cannot_hide_unreachable_or_foreign_identity(tmp_path, monkeypatch):
    instance = fixture_custody(tmp_path, monkeypatch)
    instance.load = Mock(return_value={"token": "a" * 64})
    instance.target.side_effect = ValueError("discovery controller identity")
    with pytest.raises(ValueError, match="identity"):
        instance.evidence()
    instance.client.return_value.power.assert_not_called()


@pytest.mark.parametrize("power,media,publication,allowed", [
    ("Off", "", False, True), ("On", "", False, False),
    ("Off", "foreign", False, False), ("Off", "", True, False),
])
def test_missing_custody_observation_requires_a_pristine_external_boundary(tmp_path, monkeypatch, power, media, publication, allowed):
    instance = fixture_custody(tmp_path, monkeypatch)
    instance.target.return_value = power
    instance.client.return_value.inserted.return_value = media
    if publication:
        parent = Path(instance.request["private"]["path"])
        parent.mkdir()
        (parent / "unknown").mkdir()
    monkeypatch.setattr(controller.records, "write", Mock(side_effect=AssertionError("observation created custody")))
    if allowed:
        assert not instance.evidence()["cleaned"]
    else:
        with pytest.raises(ValueError, match="unresolved"):
            instance.evidence()
    assert not (instance.root / "custody.json").exists()
    instance.client.return_value.power.assert_not_called()
    instance.client.return_value.eject.assert_not_called()


def test_observation_before_directory_creation_is_read_only(tmp_path, monkeypatch):
    import base64
    binding = {"context": "lab", "machine": "node", "operation": "op-" + "a" * 32}
    monkeypatch.setattr(controller, "ROOT", tmp_path / "hosted")
    monkeypatch.setattr(controller, "validate", Mock())
    monkeypatch.setattr(controller.hosted_area, "prove", Mock(return_value=False))
    monkeypatch.setattr(controller.hosted_area, "ensure", Mock(side_effect=AssertionError("observation created a directory")))
    material = {"bindingBase64": base64.b64encode(controller.canonical_json.canonical(binding)).decode()}
    instance = controller.Controller({"private": {"path": str(tmp_path / "served")}}, "b" * 64, material)
    instance.client = Mock(return_value=Mock(inserted=Mock(return_value="")))
    instance.target = Mock(return_value="Off")
    assert not instance.evidence()["completed"]
    assert instance.lock is None and not instance.root.exists()
    assert not (tmp_path / "hosted").exists()
    instance.close()
    instance.client.return_value.power.assert_not_called()


# The controller's account and trust are read from the material the frozen
# machine port names, never from a name this worker spells itself.
@pytest.mark.parametrize("ca_variable, ca", [("portCA", "synthetic ca"), ("", "")])
def test_the_controller_client_reads_the_material_the_machine_port_names(monkeypatch, ca_variable, ca):
    instance = controller.Controller.__new__(controller.Controller)
    port = {"userVariable": "portUser", "passwordVariable": "portPassword", "endpoint": "https://bmc.example.test/redfish/v1/Systems/1", "verify": True}
    if ca_variable:
        port["caVariable"] = ca_variable
    instance.request = {"controller": {"endpoint": "https://bmc.example.test/redfish/v1/Systems/1", "tlsVerification": "full"}, "machinePort": port}
    instance.material = {"portUser": "/lent/user", "portPassword": "/lent/password", "portCA": "/lent/ca"}
    contents = {"/lent/user": b"synthetic user", "/lent/password": b"synthetic password", "/lent/ca": b"synthetic ca"}
    monkeypatch.setattr(controller.records, "read", lambda path: contents[str(path)])
    made = Mock()
    monkeypatch.setattr(controller.redfish_control, "Client", made)
    instance.client()
    made.assert_called_once_with("https://bmc.example.test/redfish/v1/Systems/1", "synthetic user", "synthetic password",
                                 verify=True, ca_data=ca, verification="full")


@pytest.mark.parametrize("port", [{}, {"userVariable": "portUser"}, {"userVariable": "", "passwordVariable": "portPassword"},
                                  {"userVariable": "portUser", "passwordVariable": "portPassword", "caVariable": 1}, []])
def test_a_request_whose_machine_port_names_no_account_is_refused(port):
    request = {key: None for key in ("version", "identity", "bootMedia", "controller", "interfaces", "inventory", "network", "private",
                                     "deadlineSeconds", "placement", "ssh")}
    request.update(version=controller.VERSION, machinePort=port)
    with pytest.raises(ValueError, match="discovery request shape"):
        controller.validate(request, "a" * 64, {})


@pytest.mark.parametrize("verification", ["full", "certificate", "none"])
def test_agent_discovery_media_exception_keeps_management_verification(verification):
    digest = "a" * 64
    binding = {
        "context": "lab", "machine": "node", "operation": "op-" + "a" * 32, "attempt": "attempt-000001",
        "nonce": digest, "requestDigest": digest, "mediaSHA256": digest, "toolDigest": digest,
    }
    request = {
        "version": controller.VERSION, "identity": {"context": "lab", "object": "node", "ownershipId": "ctx-" + "c" * 32},
        "bootMedia": {"sha256": digest}, "interfaces": [], "inventory": "boot", "network": {},
        "agent": {"cluster": "lab", "proofLifetimeSeconds": 3600, "root": {"wwn": "0x5000000000000001", "serialNumber": "EXAMPLE", "sizeBytes": 1073741824}},
        "controller": {
            "endpoint": "https://bmc.example.test/redfish/v1/Systems/1", "tlsVerification": verification, "tlsVerify": True,
            "virtualMedia": {"trust": "disableVerification", "enableVerification": False, "restoreVerification": False},
        },
        "machinePort": {"userVariable": "bmcUser", "passwordVariable": "bmcPassword"},
        "private": {
            "url": "https://artifacts.example.test/private/os/discovery/node/ctx-" + "c" * 32,
            "path": "/var/lib/bootwright-hosted/lab/services/artifact-server/artifacts/public/private/os/discovery/node/ctx-" + "c" * 32,
        },
        "placement": {"connection": "local"}, "deadlineSeconds": 1800, "ssh": {"port": 22},
    }
    if verification == "none":
        with pytest.raises(ValueError, match="discovery controller TLS"):
            controller.validate(request, digest, binding)
    else:
        controller.validate(request, digest, binding)


@pytest.mark.parametrize("failure, named", [(errno.EACCES, " (EACCES)"), (errno.EBUSY, " (EBUSY)"), (None, "")])
def test_a_filesystem_refusal_names_its_errno_symbol_and_never_its_text(failure, named):
    from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_runtime as runtime

    error = OSError(failure, "SECRET /var/lib/path") if failure else OSError("SECRET /var/lib/path")
    result = runtime.diagnostic(error, SimpleNamespace(phase="media"))
    assert result["discovery_failure"] == "filesystem" and result["discovery_phase"] == "media"
    message = runtime.described(result)
    assert message.endswith("a filesystem or TLS socket operation failed" + named)
    assert "SECRET" not in message and "/var" not in message
    assert runtime.described(dict(result, discovery_errno="SECRET /var/lib/path")).endswith("operation failed")


def test_a_tls_refusal_names_no_errno_symbol():
    import ssl
    from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_runtime as runtime

    result = runtime.diagnostic(ssl.SSLCertVerificationError(1, "certificate verify failed"), SimpleNamespace(phase="media"))
    assert "discovery_errno" not in result and not runtime.described(result).endswith(")")
