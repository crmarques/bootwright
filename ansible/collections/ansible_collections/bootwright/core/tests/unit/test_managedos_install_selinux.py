"""An installed Machine whose SELinux is managed proves it enforcing on every apply and observation, and an apply converges drift.

The installation's completion proof and its replay read SELinux after the network converged, over the pinned fleet connection,
the way the FIPS proof does; no per-host block exists for an installed Machine. Rendering the role's files needs Ansible's
controller, which ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import pathlib
import re
import subprocess

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_host_selinux as worker
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda"
PROTOCOL = "bootwright.core.managedos_install_protocol"
INCLUDE = "ansible.builtin.include_tasks"
REQUESTED = "managedos_install_anaconda_selinux_requested | bool"
UNPROVED = "not (managedos_install_anaconda_selinux | bool)"


def flattened(name):
    return [dict(visit.task, when=list(visit.conditions))
            for visit in role_tasks.visits(role_tasks.role_tasks(ROLE, name)) if "block" not in visit.task]


def only(tasks, predicate, description):
    found = [index for index, task in enumerate(tasks) if predicate(task)]
    assert len(found) == 1, "%d tasks %s" % (len(found), description)
    return found[0]


def test_an_apply_converges_then_refuses_an_unproved_managed_selinux_after_the_network():
    applied = flattened("apply.yml")
    converged = only(applied, lambda task: (task.get(PROTOCOL) or {}).get("group") == "converge-network"
                     and task[PROTOCOL].get("status") == "ok", "report network convergence")
    read = only(applied, lambda task: task.get(INCLUDE) == "selinux.yml", "prove managed SELinux")
    registered = only(applied, lambda task: task.get(INCLUDE) == "register.yml", "register the machine")
    assert converged < read < registered
    assert "vars" not in applied[read]
    proved = flattened("selinux.yml")
    named, refused = proved[-2], proved[-1]
    assert named[PROTOCOL] == {"phase": "refused", "reason": "selinux-unproved"} and named["no_log"] is True
    assert "ansible.builtin.fail" in refused and named["when"] == refused["when"] == [REQUESTED, UNPROVED]
    assert proved[0][INCLUDE] == "selinux_read.yml"
    published = [task for task in applied if (task.get(PROTOCOL) or {}).get("phase") == "completed"]
    assert published and all(task[PROTOCOL]["selinux"] == "{{ managedos_install_anaconda_selinux | default(false) }}" for task in published)


def test_an_observation_reads_managed_selinux_without_converging_it():
    observed = flattened("observe.yml")
    read = only(observed, lambda task: task.get(INCLUDE) == "selinux_read.yml", "read managed SELinux")
    assert not any(task.get(INCLUDE) == "selinux.yml" for task in observed)
    assert "vars" not in observed[read]
    assert observed[read]["when"][-1] == "managedos_install_anaconda_reachable.rc | default(1) == 0"


def test_the_proof_requires_enforcing_targeted_with_no_disabling_argument_for_any_boot():
    defaults = LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"))
    assert defaults["managedos_install_anaconda_selinux_proof"] == [
        "runtime=1", "loaded=targeted", "mode=enforcing", "type=targeted", "booted=0", "entries=read", "kept=0"]
    tasks = role_tasks.role_tasks(ROLE, "selinux.yml")
    converge = next(task for task in tasks if "block" in task)
    assert converge["when"] == "managedos_install_anaconda_selinux_converge | bool"
    decided = next(task for task in tasks if "managedos_install_anaconda_selinux_converge" in (task.get("ansible.builtin.set_fact") or {}))
    rule = decided["ansible.builtin.set_fact"]["managedos_install_anaconda_selinux_converge"]
    assert "'booted=0' in managedos_install_anaconda_selinux_state" in rule and "not (managedos_install_anaconda_selinux | bool)" in rule
    assert [task.get("name") for task in converge["block"]][1:] == ["Name the SELinux convergence", "Prove the converged SELinux state"]
    script = converge["block"][0]["vars"]["managedos_install_anaconda_guest_command"][4]
    assert "grubby --update-kernel=ALL --remove-args='selinux enforcing'" in script and script.rstrip().endswith("setenforce 1")
    assert "fixfiles" not in script and "reboot" not in script


def guest_script(name):
    tasks = role_tasks.role_tasks(ROLE, name)
    found = [task for task in tasks if "block" in task] or [task for task in tasks if "vars" in task]
    owner = found[0]["block"][0] if "block" in found[0] else found[0]
    return owner["vars"]["managedos_install_anaconda_guest_command"][4]


@pytest.mark.parametrize("words", ["selinux=0 enforcing=0", "enforcing=0 selinux=0"])
def test_the_convergence_clears_every_disabling_argument_the_worker_and_the_read_name(tmp_path, words):
    kernel, grub = tmp_path / "cmdline", tmp_path / "grub"
    kernel.write_bytes(("root=UUID=1 ro %s quiet\n%s\nselinux=01 xselinux=0\n" % (words, words)).encode())
    grub.write_bytes(('GRUB_TIMEOUT=5\nGRUB_CMDLINE_LINUX="%s"\nGRUB_CMDLINE_LINUX_DEFAULT="rhgb %s quiet"\nGRUB_OTHER="%s"\n'
                      % (words, words, words)).encode())
    script = guest_script("selinux.yml")
    clearing = [line for line in script.splitlines()
                if "/etc/kernel/cmdline" in line or "/etc/default/grub" in line or re.match(r"[a-z]+=[\"']", line)]
    body = "\n".join(["set -eu"] + clearing).replace("/etc/kernel/cmdline", str(kernel)).replace("/etc/default/grub", str(grub))
    subprocess.run(["/usr/bin/sh", "-c", body], check=True, timeout=60)
    assert worker.kernel_cmdline_disabling(kernel.read_bytes()) == [] and worker.grub_disabling(grub.read_bytes()) == []
    assert kernel.read_bytes().split(b"\n")[0].split() == [b"root=UUID=1", b"ro", b"quiet"]
    assert b"selinux=01 xselinux=0" in kernel.read_bytes() and ('GRUB_OTHER="%s"' % words).encode() in grub.read_bytes()
    assert [line.replace(b'"', b" ").split() for line in grub.read_bytes().split(b"\n")[1:3]] == [
        [b"GRUB_CMDLINE_LINUX="], [b"GRUB_CMDLINE_LINUX_DEFAULT=", b"rhgb", b"quiet"]]
    read = next(line for line in guest_script("selinux_read.yml").splitlines() if line.startswith("off="))
    for path in (kernel, grub):
        lines = [line for line in path.read_bytes().split(b"\n") if b"GRUB_OTHER" not in line and b"xselinux" not in line]
        path.write_bytes(b"\n".join(lines))
        counted = subprocess.run(["/usr/bin/sh", "-c", read + '\ngrep -c -E "$off" "$1" || true', "sh", str(path)],
                                 check=True, timeout=60, capture_output=True, text=True)
        assert counted.stdout.strip() == "0"
