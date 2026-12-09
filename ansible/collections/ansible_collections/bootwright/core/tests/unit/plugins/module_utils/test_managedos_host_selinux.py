"""The managed SELinux worker records the prior state first, converges with the OS's own tools and proves enforcing targeted."""

from __future__ import annotations

import json
import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_host_selinux as worker
from ansible_collections.bootwright.core.plugins.module_utils.managedos_host_selinux import Refused

DIGEST = "5" * 64
BOOT = "0f0f0f0f-1111-2222-3333-444444444444"
LATER = "0f0f0f0f-1111-2222-3333-555555555555"
THIRD = "0f0f0f0f-1111-2222-3333-666666666666"
PERMISSIVE = b"# vendor comment\nSELINUX=permissive\nSELINUXTYPE=targeted\n"
DISABLED = b"SELINUX=disabled\nSELINUXTYPE=targeted\n"
ENFORCING = b"SELINUX=enforcing\nSELINUXTYPE=targeted\n"


class Machine:
    """A host's SELinux files under one root, answering the commands the worker runs."""

    def __init__(self, tmp_path, config=PERMISSIVE, runtime="permissive", policy=True, cmdline="ro quiet", args="ro quiet", loaded=None):
        self.root = tmp_path
        self.calls = []
        self.failing = set()
        self.args = args
        self.loaded = loaded if loaded is not None else worker.settings(config)[1]
        self.write("etc/selinux/config", config)
        if policy:
            self.write("etc/selinux/targeted/policy/policy.33", b"policy")
        self.write("proc/cmdline", cmdline.encode())
        self.write("proc/sys/kernel/random/boot_id", BOOT.encode() + b"\n")
        self.set_runtime(runtime)

    def write(self, relative, data):
        if data is None:
            return
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    def set_runtime(self, runtime):
        path = self.root / "sys/fs/selinux/enforce"
        if runtime == "disabled":
            if path.exists():
                path.unlink()
            return
        self.write("sys/fs/selinux/enforce", b"1" if runtime == "enforcing" else b"0")

    def reboot(self, runtime="enforcing", cmdline="ro quiet", boot=LATER, relabeled=False):
        self.loaded = worker.settings(self.config())[1]
        if relabeled:
            (self.root / ".autorelabel").unlink()
        self.write("proc/sys/kernel/random/boot_id", boot.encode())
        self.write("proc/cmdline", cmdline.encode())
        self.set_runtime(runtime)

    def run(self, argv, timeout):
        del timeout
        self.calls.append(argv)
        if argv[0] in self.failing or " ".join(argv[:2]) in self.failing:
            return 1, ""
        if argv == [worker.SESTATUS]:
            if not (self.root / "sys/fs/selinux/enforce").exists():
                return 0, "SELinux status:                 disabled\n"
            return 0, "SELinux status:                 enabled\nLoaded policy name:             " + (self.loaded or "") + "\n"
        if argv == [worker.GRUBBY, "--info=ALL"]:
            return 0, 'index=0\nkernel="/boot/vmlinuz"\nargs="' + self.args + '"\n'
        if argv[0] == worker.GRUBBY:
            self.args = " ".join(a for a in self.args.split() if a.partition("=")[0] not in ("selinux", "enforcing"))
            return 0, ""
        if argv == [worker.SETENFORCE, "1"]:
            self.set_runtime("enforcing")
            return 0, ""
        if argv == [worker.FIXFILES, "-F", "onboot"]:
            self.write(".autorelabel", b"-F")
            return 0, ""
        return 1, ""

    def host(self):
        return worker.Host(self.run, str(self.root), os.getuid())

    def config(self):
        return (self.root / "etc/selinux/config").read_bytes()

    def record(self):
        path = self.root / "etc/bootwright/host-selinux.json"
        return json.loads(path.read_bytes()) if path.exists() else None


ALREADY = {"mode": "enforcing", "policy": "targeted", "runtime": "enforcing", "kernelArguments": []}


def done(prior, rebooted=False, changed=True):
    return {"changed": changed, "rebooted": rebooted, "state": "complete", "postcondition": True, "prior": prior}


REBOOT = {"changed": True, "rebooted": False, "state": "reboot", "postcondition": False}


def test_an_enforcing_targeted_host_changes_nothing(tmp_path):
    machine = Machine(tmp_path, config=ENFORCING, runtime="enforcing")
    assert machine.host().apply(DIGEST) == done(ALREADY, changed=False)
    assert worker.FIXFILES not in [call[0] for call in machine.calls] and machine.record() is None


def test_a_permissive_host_is_recorded_then_enforced_without_a_reboot(tmp_path):
    machine = Machine(tmp_path)
    recorded = []
    original = worker.Host.write_file

    def spy(host, path, data, current):
        recorded.append(machine.record())
        original(host, path, data, current)
    host = machine.host()
    host.write_file = lambda path, data, current: spy(host, path, data, current)
    prior = {"mode": "permissive", "policy": "targeted", "runtime": "permissive", "kernelArguments": []}
    assert host.apply(DIGEST) == done(prior)
    assert recorded[0]["runtime"] == "permissive" and recorded[0]["request"] == DIGEST and recorded[0]["boot"] == BOOT
    assert recorded[0]["relabel"] == "none"
    assert machine.config() == b"# vendor comment\nSELINUX=enforcing\nSELINUXTYPE=targeted\n"
    assert [worker.SETENFORCE, "1"] in machine.calls and machine.record() is None


def test_a_disabled_host_relabels_permissive_and_enforces_after_the_relabel_boot(tmp_path):
    machine = Machine(tmp_path, config=DISABLED, runtime="disabled", cmdline="ro selinux=0", args="ro selinux=0")
    assert machine.host().apply(DIGEST) == REBOOT
    assert (tmp_path / ".autorelabel").exists() and machine.args == "ro"
    assert machine.config() == b"SELINUX=permissive\nSELINUXTYPE=targeted\n"
    assert machine.record()["kernelArguments"] == ["selinux=0"] and machine.record()["runtime"] == "disabled"
    assert machine.record()["relabel"] == "scheduled" and machine.record()["relabelBoot"] == BOOT
    with pytest.raises(Refused) as same_boot:
        machine.host().complete()
    assert (same_boot.value.reason, same_boot.value.detail) == ("selinux-unproved", "reboot")
    machine.reboot(runtime="permissive", relabeled=True)
    prior = {"mode": "disabled", "policy": "targeted", "runtime": "disabled", "kernelArguments": ["selinux=0"]}
    assert machine.host().complete() == done(prior, rebooted=True)
    assert machine.config() == ENFORCING and [worker.SETENFORCE, "1"] in machine.calls and machine.record() is None


def test_a_boot_that_did_not_relabel_refuses_and_keeps_the_record(tmp_path):
    machine = Machine(tmp_path, config=DISABLED, runtime="disabled")
    machine.host().apply(DIGEST)
    machine.reboot(runtime="permissive")
    with pytest.raises(Refused) as refused:
        machine.host().complete()
    assert (refused.value.reason, refused.value.detail) == ("selinux-unproved", "relabel")
    assert machine.record()["runtime"] == "disabled" and machine.config() == b"SELINUX=permissive\nSELINUXTYPE=targeted\n"


def test_a_later_boot_with_the_relabel_still_pending_reboots_again_and_never_proves(tmp_path):
    machine = Machine(tmp_path, config=DISABLED, runtime="disabled")
    assert machine.host().apply(DIGEST) == REBOOT
    machine.reboot(runtime="permissive")
    assert machine.host().apply(DIGEST) == REBOOT
    assert machine.record()["relabel"] == "scheduled" and machine.record()["relabelBoot"] == LATER
    machine.reboot(runtime="permissive", boot=THIRD, relabeled=True)
    assert machine.host().apply(DIGEST)["state"] == "complete" and machine.record() is None


@pytest.mark.parametrize("config", [b"SELINUX=enforcing\nSELINUXTYPE=mls\n", ENFORCING])
def test_a_resumed_apply_keeps_the_first_record_and_relabels_once(tmp_path, config):
    machine = Machine(tmp_path, config=config, runtime="enforcing", loaded="mls")
    assert machine.host().apply(DIGEST)["state"] == "reboot"
    assert machine.record()["policy"] == "mls" and machine.record()["relabel"] == "scheduled"
    machine.reboot(runtime="permissive", relabeled=True)
    assert machine.host().apply(DIGEST)["state"] == "complete"
    assert [call for call in machine.calls if call[0] == worker.FIXFILES] == [[worker.FIXFILES, "-F", "onboot"]]
    assert not (tmp_path / ".autorelabel").exists() and machine.record() is None


@pytest.mark.parametrize("failing", [worker.FIXFILES, "config", worker.GRUBBY + " --update-kernel=ALL", "record-update"])
def test_a_kill_at_any_step_never_leaves_an_enforcing_configuration_owing_a_relabel(tmp_path, monkeypatch, failing):
    machine = Machine(tmp_path, config=DISABLED, runtime="disabled", cmdline="ro selinux=0", args="ro selinux=0")
    host = machine.host()
    if failing == "config":
        monkeypatch.setattr(host, "write_file", lambda *args: (item for item in ()).throw(Refused("selinux-unavailable", "config")))
    elif failing == "record-update":
        original = host.update_record

        def once(record, **changes):
            monkeypatch.setattr(host, "update_record", original)
            raise Refused("selinux-unavailable", "record")
        monkeypatch.setattr(host, "update_record", once)
    else:
        machine.failing.add(failing)
    with pytest.raises(Refused):
        host.apply(DIGEST)
    assert machine.record()["relabel"] in ("owed", "scheduled")
    assert worker.settings(machine.config())[0] != "enforcing"
    machine.failing.clear()
    machine.reboot(runtime="enforcing" if failing == worker.FIXFILES else "permissive")
    if failing == worker.FIXFILES:
        machine.loaded = "targeted"
    assert machine.host().apply(DIGEST) == REBOOT
    assert (tmp_path / ".autorelabel").exists() and machine.record()["relabel"] == "scheduled"
    assert worker.settings(machine.config())[0] == "permissive"
    machine.reboot(runtime="permissive", boot=THIRD, relabeled=True)
    assert machine.host().complete()["state"] == "complete" and machine.record() is None


@pytest.mark.parametrize("failing", ["config", worker.GRUBBY + " --update-kernel=ALL", worker.FIXFILES, "record-update"])
def test_a_kill_before_the_relabel_is_scheduled_never_relabels_under_another_policy(tmp_path, monkeypatch, failing):
    machine = Machine(tmp_path, config=b"SELINUX=enforcing\nSELINUXTYPE=mls\n", runtime="enforcing", args="ro enforcing=0")
    host = machine.host()
    if failing == "config":
        monkeypatch.setattr(host, "write_file", lambda *args: (item for item in ()).throw(Refused("selinux-unavailable", "config")))
    elif failing == "record-update":
        monkeypatch.setattr(host, "update_record", lambda record, **changes: (item for item in ()).throw(Refused("selinux-unavailable", "record")))
    else:
        machine.failing.add(failing)
    with pytest.raises(Refused):
        host.apply(DIGEST)
    assert machine.record()["relabel"] == "owed"
    if failing != "config":
        assert machine.config() == b"SELINUX=permissive\nSELINUXTYPE=targeted\n"
    machine.failing.clear()
    pending = (tmp_path / ".autorelabel").exists()
    machine.reboot(runtime="permissive" if failing != "config" else "enforcing", relabeled=pending)
    assert machine.host().apply(DIGEST) == REBOOT
    assert [worker.SETENFORCE, "1"] not in machine.calls and machine.record()["relabel"] == "scheduled"
    assert machine.config() == b"SELINUX=permissive\nSELINUXTYPE=targeted\n" and machine.args == "ro"
    machine.reboot(runtime="permissive", boot=THIRD, relabeled=True)
    assert machine.host().complete()["state"] == "complete" and machine.record() is None


def test_a_relabel_boot_that_loaded_another_policy_keeps_the_relabel_owed(tmp_path):
    machine = Machine(tmp_path, config=b"SELINUX=enforcing\nSELINUXTYPE=mls\n", runtime="enforcing")
    assert machine.host().apply(DIGEST) == REBOOT
    machine.reboot(runtime="permissive", relabeled=True)
    machine.loaded = "mls"
    assert machine.host().apply(DIGEST) == REBOOT
    assert [worker.SETENFORCE, "1"] not in machine.calls and (tmp_path / ".autorelabel").exists()
    assert machine.record()["relabel"] == "scheduled" and machine.record()["relabelBoot"] == LATER
    machine.reboot(runtime="permissive", boot=THIRD, relabeled=True)
    assert machine.host().apply(DIGEST)["state"] == "complete" and machine.record() is None


@pytest.mark.parametrize("relabel", ["none", "done"])
def test_a_replayed_record_cannot_enforce_a_different_loaded_policy(tmp_path, relabel):
    machine = Machine(tmp_path, config=ENFORCING, runtime="permissive")
    host = machine.host()
    record = host.write_record(host.read_config(), "permissive", BOOT, [], DIGEST)
    if relabel == "done":
        host.update_record(record, relabel="done", relabelBoot=BOOT)
    machine.reboot(runtime="permissive")
    machine.loaded = "mls"
    assert host.apply(DIGEST) == REBOOT
    assert [worker.SETENFORCE, "1"] not in machine.calls
    assert machine.config() == b"SELINUX=permissive\nSELINUXTYPE=targeted\n"
    assert machine.record()["relabel"] == "scheduled"


def test_prove_refuses_while_a_relabel_is_owed(tmp_path):
    machine = Machine(tmp_path, config=ENFORCING, runtime="enforcing")
    record = {"relabel": "scheduled", "relabelBoot": BOOT}
    with pytest.raises(Refused) as refused:
        machine.host().prove(record, rebooted=False)
    assert (refused.value.reason, refused.value.detail) == ("selinux-unproved", "relabel")


def test_a_configuration_without_a_policy_line_records_the_loaded_policy_and_does_not_relabel(tmp_path):
    machine = Machine(tmp_path, config=b"SELINUX=enforcing\n", runtime="enforcing", loaded="targeted")
    prior = {"mode": "enforcing", "policy": "targeted", "runtime": "enforcing", "kernelArguments": []}
    assert machine.host().apply(DIGEST) == done(prior)
    assert worker.FIXFILES not in [call[0] for call in machine.calls] and not (tmp_path / ".autorelabel").exists()
    assert machine.config() == ENFORCING


def test_kernel_arguments_kept_for_the_next_kernel_are_removed_and_proved(tmp_path):
    machine = Machine(tmp_path, config=ENFORCING, runtime="enforcing")
    machine.write("etc/kernel/cmdline", b"root=UUID=1 ro selinux=0 quiet\n")
    machine.write("etc/default/grub", b'GRUB_TIMEOUT=5\nGRUB_CMDLINE_LINUX="crashkernel=auto enforcing=0 rhgb"\n')
    assert machine.host().observe()["state"] == "absent"
    result = machine.host().apply(DIGEST)
    assert result["state"] == "complete" and result["prior"]["kernelArguments"] == ["enforcing=0", "selinux=0"]
    assert (tmp_path / "etc/kernel/cmdline").read_bytes() == b"root=UUID=1 ro quiet\n"
    assert (tmp_path / "etc/default/grub").read_bytes() == b'GRUB_TIMEOUT=5\nGRUB_CMDLINE_LINUX="crashkernel=auto rhgb"\n'
    assert machine.host().observe()["state"] == "complete"


def test_a_host_without_the_targeted_policy_refuses_before_any_change(tmp_path):
    machine = Machine(tmp_path, policy=False)
    with pytest.raises(Refused) as refused:
        machine.host().apply(DIGEST)
    assert refused.value.reason == "selinux-policy" and machine.record() is None and machine.config() == PERMISSIVE


def test_a_linked_configuration_refuses_before_any_change(tmp_path):
    machine = Machine(tmp_path)
    target = tmp_path / "elsewhere"
    target.write_bytes(PERMISSIVE)
    (tmp_path / "etc/selinux/config").unlink()
    os.symlink(target, tmp_path / "etc/selinux/config")
    with pytest.raises(Refused) as refused:
        machine.host().apply(DIGEST)
    assert refused.value.reason == "selinux-config" and machine.record() is None


def test_an_unreadable_record_refuses_unavailable(tmp_path):
    machine = Machine(tmp_path)
    machine.write("etc/bootwright/host-selinux.json", b"{not json")
    os.chmod(tmp_path / "etc/bootwright/host-selinux.json", 0o600)
    with pytest.raises(Refused) as refused:
        machine.host().apply(DIGEST)
    assert (refused.value.reason, refused.value.detail) == ("selinux-unavailable", "record")


def test_a_failed_tool_refuses_unavailable_and_keeps_the_record(tmp_path):
    machine = Machine(tmp_path)
    machine.failing.add(worker.SETENFORCE)
    with pytest.raises(Refused) as refused:
        machine.host().apply(DIGEST)
    assert (refused.value.reason, refused.value.detail) == ("selinux-unavailable", "enforce")
    assert machine.record()["runtime"] == "permissive"


@pytest.mark.parametrize(("setup", "state", "postcondition"), [
    ({"config": ENFORCING, "runtime": "enforcing"}, "complete", True),
    ({}, "absent", False),
    ({"config": ENFORCING, "runtime": "enforcing", "loaded": "mls"}, "absent", False),
    ({"config": ENFORCING, "runtime": "enforcing", "args": "ro enforcing=0"}, "absent", False),
])
def test_observation_reads_without_writing(tmp_path, setup, state, postcondition):
    machine = Machine(tmp_path, **setup)
    before = machine.config()
    assert machine.host().observe() == {"changed": False, "rebooted": False, "state": state, "postcondition": postcondition}
    assert machine.config() == before and machine.record() is None
    assert all(call in ([worker.GRUBBY, "--info=ALL"], [worker.SESTATUS]) for call in machine.calls)


def test_observation_of_an_outstanding_record_is_partial(tmp_path):
    machine = Machine(tmp_path, config=DISABLED, runtime="disabled")
    machine.host().apply(DIGEST)
    assert machine.host().observe()["state"] == "partial"


def test_observation_of_an_unanswered_read_is_unknown(tmp_path):
    machine = Machine(tmp_path)
    machine.failing.add(worker.GRUBBY)
    assert machine.host().observe()["state"] == "unknown"


def test_the_rewrite_replaces_duplicates_and_appends_missing_settings():
    assert worker.rewritten(b"SELINUX=disabled\nSELINUX=permissive\nOTHER=1") == b"SELINUX=enforcing\nOTHER=1\nSELINUXTYPE=targeted\n"
    assert worker.rewritten(None) == b"SELINUX=enforcing\nSELINUXTYPE=targeted\n"
    assert worker.rewritten(None, "permissive") == b"SELINUX=permissive\nSELINUXTYPE=targeted\n"


def test_only_an_authorized_operation_runs(monkeypatch):
    monkeypatch.setattr(os, "geteuid", lambda: 0)
    for operation, digest in (("remove", DIGEST), ("apply", "short")):
        with pytest.raises(Refused) as refused:
            worker.execute(operation, digest, host=object())
        assert refused.value.detail == "authority"
