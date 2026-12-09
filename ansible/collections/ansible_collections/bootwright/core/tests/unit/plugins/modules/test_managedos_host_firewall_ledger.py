"""The firewall preparation of a provided host records the daemon state it found before its first change.

The record joins the provided-host ledger as family firewall: the firewalld and
nftables packages and firewalld's enablement and activity, found before the
package install and settled once the apply, or its fresh-session confirmation,
proves the daemon kept. Destroy marks it released, reports the found and left
values and changes no setting on the host.
"""

from __future__ import annotations

import json
import os
import pathlib

import pytest
import yaml

from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker
from ansible_collections.bootwright.core.plugins.modules import managedos_host_firewall as module
from ansible_collections.bootwright.core.tests.unit.plugins.action.test_every_action_runs import running as publishing

SYSTEMCTL = "/usr/bin/systemctl"
RPM = "/usr/bin/rpm"
OPERATION = "op-" + "a" * 32
DESTROY = "op-" + "d" * 32
BLOCK = "os-firewall-prepare-witness"
STAMP = {"context": "lab", "ownership": "ctx-" + "1" * 32, "operation": OPERATION}
DIGEST = "5" * 64
MARK = "owner context=lab block=os-firewall-prepare-witness apply=op-0123"
ROLE = pathlib.Path(__file__).resolve().parents[4] / "roles" / "managedos_host_firewall"


class Host:
    """A host whose packages and firewalld unit answer from fields, recording every argv."""

    def __init__(self, packages=(), enabled=False, running=False):
        self.packages, self.enabled, self.running = set(packages), enabled, running
        self.timer_active = False
        self.calls = []

    def command(self, *arguments):
        self.calls.append(["firewall-cmd", *arguments])
        return (0, b"running") if self.running else (252, b"not running")

    def run(self, argv):
        self.calls.append(list(argv))
        if argv[:2] == [RPM, "-q"]:
            return (0, b"") if argv[2] in self.packages else (1, b"")
        if argv == [SYSTEMCTL, "is-enabled", module.FIREWALLD]:
            return (0, b"enabled") if self.enabled else (1, b"disabled")
        if argv == [SYSTEMCTL, "is-active", module.FIREWALLD]:
            return (0, b"active") if self.running else (3, b"inactive")
        if argv == [SYSTEMCTL, "is-active", module.START_TIMER]:
            return (0, b"active") if self.timer_active else (3, b"inactive")
        if argv == [SYSTEMCTL, "enable", "--now", module.FIREWALLD]:
            self.enabled = self.running = True
            return (0, b"")
        if argv[:1] == [worker.SYSTEMD_RUN]:
            self.timer_active = True
            return (0, b"")
        if argv == [SYSTEMCTL, "start", module.FIREWALLD]:
            self.running = True
            return (0, b"")
        if argv[:2] == [SYSTEMCTL, "stop"] and module.START_TIMER in argv:
            self.timer_active = False
            return (0, b"")
        if argv == [SYSTEMCTL, "enable", module.FIREWALLD]:
            self.enabled = True
            return (0, b"")
        if argv == [SYSTEMCTL, "show", "--property=ExecMainStartTimestampMonotonic", module.START_SERVICE]:
            return (0, b"ExecMainStartTimestampMonotonic=0\n")
        return (1, b"")

    def writes(self):
        return [argv for argv in self.calls if argv[:1] in ([SYSTEMCTL], [worker.SYSTEMD_RUN]) and argv[1] not in ("is-enabled", "is-active", "show")]


@pytest.fixture(autouse=True)
def ledger(tmp_path, monkeypatch):
    monkeypatch.setattr(module, "LEDGER_DIRECTORY", str(tmp_path / "provided"))
    monkeypatch.setattr(module, "LOCK_ROOT", str(tmp_path / "locks"))
    monkeypatch.setattr(module, "LEDGER_OWNER", os.getuid())
    monkeypatch.setattr(module, "local_ssh_admitted", lambda guest: None)
    monkeypatch.setattr(module, "ssh_admitted", lambda guest, address, port: None)
    monkeypatch.setattr(worker, "converge", lambda guest, payload, remote=True: {"services": [], "changed": False})
    return tmp_path


def params(operation, **values):
    return dict({"operation": operation, "mark": MARK, "services": [], "ssh_sources": [], "ssh_address": "", "ssh_port": 0,
                 "firewalld_armed": False, "ssh_pending": False, "stamp": dict(STAMP), "block": BLOCK, "request": DIGEST,
                 "rollback": False, "destroy": ""}, **values)


def stored(root):
    return json.loads((root / "provided" / ("%s-%s.json" % (OPERATION, BLOCK))).read_text())


def values(record, field):
    return {item["key"]: item[field] for item in record["settings"]}


FOUND_NOTHING = {"firewalld": False, "nftables": False, "firewalld.enabled": False, "firewalld.active": False}


def test_the_found_daemon_state_is_recorded_before_any_change(ledger):
    host = Host()
    answer = module.execute(params("record"), guest=host)
    assert answer["ok"] and answer["recorded"] is True and host.writes() == []
    record = stored(ledger)
    assert record["family"] == "firewall" and record["state"] == "pending" and values(record, "prior") == FOUND_NOTHING


def test_a_host_that_already_runs_firewalld_records_nothing(ledger):
    host = Host(("firewalld", "nftables"), enabled=True, running=True)
    answer = module.execute(params("record"), guest=host)
    assert answer["ok"] and answer["recorded"] is False and not (ledger / "provided").exists()


def test_a_local_apply_settles_the_record_with_the_state_it_left(ledger):
    host = Host()
    module.execute(params("record"), guest=host)
    host.packages = {"firewalld", "nftables"}
    answer = module.execute(params("apply"), guest=host)
    record = stored(ledger)
    assert answer["ok"] and answer["recorded"] is True and record["state"] == "applied"
    assert values(record, "prior") == FOUND_NOTHING
    assert values(record, "current") == {"firewalld": True, "nftables": True, "firewalld.enabled": True, "firewalld.active": True}


def test_a_remote_start_settles_only_after_its_fresh_session_confirms_it(ledger):
    host = Host()
    module.execute(params("record", ssh_port=22, ssh_address="192.0.2.10"), guest=host)
    host.packages = {"firewalld", "nftables"}
    applied = module.execute(params("apply", ssh_port=22, ssh_address="192.0.2.10"), guest=host)
    assert applied["armed"]["firewalld"] and stored(ledger)["state"] == "pending"
    confirmed = module.execute(params("confirm", ssh_port=22, ssh_address="192.0.2.10", firewalld_armed=True), guest=host)
    record = stored(ledger)
    assert confirmed["ok"] and confirmed["recorded"] is True and record["state"] == "applied"
    assert values(record, "current")["firewalld.enabled"] is True


def test_release_reports_the_found_state_and_changes_no_setting(ledger):
    host = Host()
    module.execute(params("record"), guest=host)
    host.packages = {"firewalld", "nftables"}
    module.execute(params("apply"), guest=host)
    host.calls.clear()
    released = module.execute(params("release", destroy=DESTROY), guest=host)
    assert released["ok"] and released["state"] == "released" and host.calls == [] and host.enabled and host.running
    reported = {item["key"]: (item["prior"], item["current"]) for item in released["settings"]}
    assert reported["firewalld.enabled"] == (False, True) and reported["firewalld"] == (False, True)
    assert stored(ledger)["state"] == "released" and stored(ledger)["released"] == DESTROY
    assert module.execute(params("read"), guest=host)["state"] == "released"


def test_a_release_without_a_record_reports_it_absent(ledger):
    host = Host()
    assert module.execute(params("release", destroy=DESTROY), guest=host)["state"] == "absent" and host.calls == []


def test_another_applys_unreleased_record_refuses_before_any_change(ledger):
    host = Host()
    module.execute(params("record", stamp=dict(STAMP, operation="op-" + "b" * 32)), guest=host)
    host.calls.clear()
    answer = module.execute(params("record"), guest=host)
    assert (answer["ok"], answer["reason"]) == (False, "firewall-record-foreign") and host.writes() == []


def test_the_role_records_before_it_installs_and_only_for_the_daemon_preparation():
    tasks = yaml.safe_load((ROLE / "tasks" / "provided_apply.yml").read_text())
    names = [task["name"] for task in tasks]
    record = next(index for index, task in enumerate(tasks) if task.get("bootwright.core.managedos_host_firewall", {}).get("operation") == "record")
    install = next(index for index, task in enumerate(tasks) if "ansible.builtin.package" in task)
    assert record < install, names
    for index in (record, install):
        assert "bootwright_os_firewall_request.preparation" in json.dumps(tasks[index].get("when", "")), names[index]
    refusals = yaml.safe_load((ROLE / "defaults" / "main.yml").read_text())["managedos_host_firewall_refusals"]
    assert {"firewall-record-foreign", "firewall-record-busy", "firewall-record-unknown"} <= set(refusals)


def test_the_published_release_carries_the_record_state_and_its_settings(monkeypatch):
    settings = [{"key": "firewalld.enabled", "class": "unit", "prior": False, "current": True}]
    _module, answer, records = publishing("managedos_firewall_protocol", {
        "phase": "completed", "outcome": "unchanged", "digest": DIGEST, "services": [], "removed": True,
        "ledger": "released", "settings": settings}, monkeypatch)
    assert answer == {"changed": False}
    evidence = records[0][0]["evidence"]
    assert evidence["ledger"] == "released" and evidence["settings"] == settings and evidence["postcondition"] is True
