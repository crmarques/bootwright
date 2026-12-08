"""Completion and inventory read the exact release of the installed guest.

The read names ID and VERSION_ID of /etc/os-release
(https://www.freedesktop.org/software/systemd/man/latest/os-release.html) and
the running kernel's release, /proc/sys/kernel/osrelease, over the pinned fleet
connection guest.yml owns, after the fleet account answered. It writes
nothing and needs no privilege. It withholds ambiguous, invalid or truncated
release values, so it cannot turn those bytes into a valid completion proof.

Rendering the role's files needs Ansible's controller (DataLoader and Templar),
which ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import os
import pathlib
import subprocess

import pytest

from ansible.template import Templar

from ansible_collections.bootwright.core.plugins.action import managedos_install_protocol as protocol
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER


ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda"
PROTOCOL = "bootwright.core.managedos_install_protocol"
INCLUDE = "ansible.builtin.include_tasks"
REACHED = "managedos_install_anaconda_reachable.rc | default(1) == 0"
SET_FACT = "ansible.builtin.set_fact"
OS_RELEASE = "/etc/os-release"
KERNEL = "/proc/sys/kernel/osrelease"


def tasks(name):
    return LOADER.load_from_file(str(ROLE / "tasks" / name), trusted_as_template=True)


def flattened(name):
    """A task file's tasks in play order, each block opened and its conditions carried onto every task inside it."""
    return [dict(visit.task, when=list(visit.conditions))
            for visit in role_tasks.visits([task for task in tasks(name) if isinstance(task, dict)]) if "block" not in visit.task]


def only(listed, predicate, description):
    found = [index for index, task in enumerate(listed) if predicate(task)]
    assert len(found) == 1, "%d tasks %s" % (len(found), description)
    return found[0]


def command():
    read = tasks("os_release.yml")[0]
    assert read[INCLUDE] == "guest_read.yml"
    return read["vars"]["managedos_install_anaconda_guest_command"]


def test_an_observation_reads_the_release_once_the_fleet_account_answered():
    observed = flattened("observe.yml")
    reachable = only(observed, lambda task: task.get(INCLUDE) == "reachable.yml", "try the fleet account")
    read = only(observed, lambda task: task.get(INCLUDE) == "os_release.yml", "read the release")
    published = only(observed, lambda task: (task.get(PROTOCOL) or {}).get("phase") == "completed", "publish the observation")
    assert reachable < read < published
    assert observed[read]["when"][-1] == REACHED
    assert "managedos_install_anaconda_observes_removal" in observed[read]["when"][0]
    assert observed[published][PROTOCOL]["os"] == "{{ managedos_install_anaconda_os | default({}) }}"
    assert not any(task.get(INCLUDE) == "os_release.yml" for task in flattened("destroy.yml"))


def test_the_completion_read_retries_inside_the_reachability_budget():
    applied = flattened("apply.yml")
    read = applied[only(applied, lambda task: task.get(INCLUDE) == "os_release.yml", "read the release for completion")]
    budget = "bootwright_os_install_request.budgets.reachability"
    assert read["vars"]["managedos_install_anaconda_guest_retries"] == "{{ %s.attempts | int }}" % budget
    assert read["vars"]["managedos_install_anaconda_guest_pause"] == "{{ %s.delaySeconds | int }}" % budget


def test_the_release_read_only_reads():
    shell, flag, script, name, path = command()
    assert (shell, flag, name, path) == ("/usr/bin/bash", "-c", "bootwright-os-release", OS_RELEASE)
    assert subprocess.run([shell, "-n", "-c", script], check=False).returncode == 0
    assert script.replace("2>/dev/null", "").replace("size > 16384", "").replace("length(value) > 64", "").count(">") == 0
    assert not any(word in script for word in ("sudo", "tee", "rm ", "mv ", "cp ", ". /", "source", "eval"))
    assert script.count('head -c 16385 "$1"') == 1 and script.count(KERNEL) == 1


def read(tmp_path, os_release, kernel, env=None):
    """The read's output over files standing in for the system's two."""
    shell, flag, script, name = command()[:4]
    release_path, kernel_path = tmp_path / "os-release", tmp_path / "osrelease"
    if os_release is not None:
        release_path.write_bytes(os_release if isinstance(os_release, bytes) else os_release.encode())
    if kernel is not None:
        kernel_path.write_text(kernel)
    return subprocess.run([shell, flag, script.replace(KERNEL, str(kernel_path)), name, str(release_path)],
                          capture_output=True, text=True, check=False, timeout=3, env=env)


def named(guest):
    fact = tasks("os_release.yml")[1]
    variables = {"managedos_install_anaconda_guest": guest}
    templar = Templar(loader=LOADER, variables=variables)
    variables["managedos_install_anaconda_os_lines"] = templar.template(fact["vars"]["managedos_install_anaconda_os_lines"])
    return Templar(loader=LOADER, variables=variables).template(fact[SET_FACT]["managedos_install_anaconda_os"])


@pytest.mark.parametrize("os_release, kernel, expected", [
    ('NAME="Red Hat Enterprise Linux"\nVERSION="9.6 (Plow)"\nID="rhel"\nID_LIKE="fedora"\nVERSION_ID="9.6"\n',
     "5.14.0-570.12.1.el9_6.x86_64\n", {"id": "rhel", "kernel": "5.14.0-570.12.1.el9_6.x86_64", "versionId": "9.6"}),
    ("ID_LIKE=fedora\nID=fedora\nVERSION_ID=44\n", "7.2.13-200.fc44.x86_64\n",
     {"id": "fedora", "kernel": "7.2.13-200.fc44.x86_64", "versionId": "44"}),
    ("ID='rhel'\nVERSION_ID='10.0'\nVERSION_ID=11.1\n", "6.12.0\n", {"id": "rhel", "kernel": "6.12.0", "versionId": ""}),
    ("ID=rhel\nVERSION_ID=9.8\n\tVERSION_ID=9.9\n", "6.12.0\n", {"id": "rhel", "kernel": "6.12.0", "versionId": ""}),
    ('ID="rh el;$(true)"\nVERSION_ID="' + "9" * 80 + '"\n', "k/" * 100,
     {"id": "", "kernel": "k" * 64, "versionId": ""}),
    (b"ID=rhel\nVERSION_ID=9.\x008\n", "6.12.0\n", {"id": "rhel", "kernel": "6.12.0", "versionId": ""}),
], ids=["rhel", "fedora", "duplicate", "indented-duplicate", "invalid-and-overlong", "nul"])
def test_the_read_names_a_bounded_release_the_protocol_admits(tmp_path, os_release, kernel, expected):
    answered = read(tmp_path, os_release, kernel)
    assert named({"rc": answered.returncode, "stdout": answered.stdout}) == expected
    assert protocol.system(expected) == expected


def test_a_missing_or_oversized_release_file_cannot_prove_its_prefix(tmp_path):
    for body in (None, b"ID=rhel\nVERSION_ID=9.8\n#" + b"x" * 16384):
        result = read(tmp_path, body, None)
        assert result.returncode != 0
        assert not result.stdout


def test_a_partial_read_error_cannot_prove_the_valid_prefix(tmp_path):
    head = tmp_path / "head"
    head.write_text("#!/bin/sh\nprintf 'ID=rhel\\nVERSION_ID=9.8\\n'\nexit 1\n", encoding="utf-8")
    head.chmod(0o700)
    env = dict(os.environ, PATH=str(tmp_path) + os.pathsep + os.environ["PATH"])
    result = read(tmp_path, b"", None, env=env)
    assert result.returncode != 0
    assert not result.stdout


@pytest.mark.parametrize("guest", [
    {"rc": 255, "stdout": "id=rhel\nversion=9.6\nkernel=5.14\n"},
    {"rc": 0, "stdout": ""},
    {"rc": 0, "stdout": "id=rhel\nversion=9.6\n"},
    {"rc": 0, "stdout": "version=9.6\nid=rhel\nkernel=5.14\n"},
    {"rc": 0, "stdout": "id=rhel\nversion=9.6\nkernel=5.14\nextra=1\n"},
    {},
], ids=["unreached", "empty", "short", "reordered", "long", "unread"])
def test_an_answer_not_in_the_read_s_form_names_no_release(guest):
    assert named(guest) == {}
