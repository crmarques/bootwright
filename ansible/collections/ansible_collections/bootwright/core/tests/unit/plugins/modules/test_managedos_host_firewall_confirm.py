"""A remote firewall change on a provided host is kept only after a fresh session confirms it.

The apply starts firewalld and loads the SSH source policy under timers that put
the found state back. The role then closes its session and runs confirm through
a new one; confirm stops the timers and keeps the change, and a confirmation
that cannot prove the change withdraws it before it refuses. A local placement
has no session to cut off and keeps its local check.
"""

from __future__ import annotations

import pathlib

import pytest
import yaml

from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker
from ansible_collections.bootwright.core.plugins.modules import managedos_host_firewall as module

SYSTEMCTL = "/usr/bin/systemctl"
ROLE = pathlib.Path(__file__).resolve().parents[4] / "roles" / "managedos_host_firewall"
DEFAULTS = ROLE / "defaults" / "main.yml"
PROVIDED_APPLY = ROLE / "tasks" / "provided_apply.yml"


class Host:
    """A host whose firewalld state and systemd units answer from fields, recording every argv."""

    def __init__(self, running=False, enabled=False, timer_active=False, start=0, withdrew=False):
        self.running, self.enabled, self.timer_active, self.start = running, enabled, timer_active, start
        self.withdrew = withdrew
        self.calls = []

    def command(self, *arguments):
        self.calls.append(["firewall-cmd", *arguments])
        return (0, b"running") if self.running else (252, b"not running")

    def run(self, argv):
        self.calls.append(list(argv))
        if argv == [SYSTEMCTL, "is-enabled", module.FIREWALLD]:
            return (0, b"enabled") if self.enabled else (1, b"disabled")
        if argv == [SYSTEMCTL, "is-active", module.START_TIMER]:
            return (0, b"active") if self.timer_active else (3, b"inactive")
        if argv[:1] == [worker.SYSTEMD_RUN]:
            self.timer_active = True
            return (0, b"")
        if argv == [SYSTEMCTL, "start", module.FIREWALLD]:
            self.running = self.start == 0
            return (self.start, b"")
        if argv == [SYSTEMCTL, "stop", module.FIREWALLD]:
            self.running = False
            return (0, b"")
        if argv[:2] == [SYSTEMCTL, "stop"] and module.START_TIMER in argv:
            self.timer_active = False
            return (0, b"")
        if argv == [SYSTEMCTL, "enable", module.FIREWALLD]:
            self.enabled = True
            return (0, b"")
        if argv == [SYSTEMCTL, "disable", module.FIREWALLD]:
            self.enabled = False
            return (0, b"")
        if argv == [SYSTEMCTL, "show", "--property=ExecMainStartTimestampMonotonic", module.START_SERVICE]:
            return (0, b"ExecMainStartTimestampMonotonic=%d\n" % (123456 if self.withdrew else 0))
        return (1, b"")


@pytest.fixture(autouse=True)
def admitted(monkeypatch):
    monkeypatch.setattr(module, "ssh_admitted", lambda guest, address, port: None)


def remote(**values):
    return dict({"ssh_port": 22, "ssh_address": "192.0.2.10"}, **values)


def test_a_remote_start_runs_under_its_withdrawal_and_is_not_enabled_before_a_confirmation():
    host = Host()
    assert module.prepare(host, remote()) == (True, True)
    armed = next(index for index, argv in enumerate(host.calls) if argv[:1] == [worker.SYSTEMD_RUN])
    started = host.calls.index([SYSTEMCTL, "start", module.FIREWALLD])
    assert armed + 1 == started
    assert host.calls[armed][-3:] == [SYSTEMCTL, "stop", module.FIREWALLD]
    assert "--on-active=%d" % worker.WITHDRAW_SECONDS in host.calls[armed]
    assert not any(argv[:2] == [SYSTEMCTL, "enable"] for argv in host.calls)
    assert host.running and not host.enabled


def test_a_remote_start_that_fails_stops_firewalld_and_refuses():
    host = Host(start=1)
    with pytest.raises(worker.Refused) as refused:
        module.prepare(host, remote())
    assert refused.value.cause == "enable"
    assert not host.running and not host.timer_active


def test_a_later_apply_first_puts_back_an_unconfirmed_start():
    host = Host(running=True, timer_active=True)
    assert module.prepare(host, remote()) == (True, True)
    assert host.calls.index([SYSTEMCTL, "stop", module.FIREWALLD]) < host.calls.index([SYSTEMCTL, "start", module.FIREWALLD])


CONFIRM = {"operation": "confirm", "mark": "owner context=lab block=os-firewall-witness apply=op-0123", "services": [],
           "ssh_sources": ["192.0.2.0/24"], "ssh_port": 22, "ssh_address": "192.0.2.10", "firewalld_armed": True, "ssh_pending": True}


def confirming(monkeypatch, host, refused=None):
    """Run a confirmation whose SSH policy step answers, or refuses with the given refusal, recording when it ran."""
    seen = []

    def converge(guest, payload, remote=True):
        seen.append(len(host.calls))
        if refused is not None:
            raise refused
        return {"services": [], "changed": False, "sshPolicy": "ready"}

    monkeypatch.setattr(worker, "converge", converge)
    return module.execute(dict(CONFIRM), guest=host), seen


def test_a_confirmation_enables_firewalld_only_after_the_ssh_policy_is_confirmed(monkeypatch):
    host = Host(running=True, timer_active=True)
    answer, seen = confirming(monkeypatch, host)
    stopped = next(index for index, argv in enumerate(host.calls) if argv[:2] == [SYSTEMCTL, "stop"] and module.START_TIMER in argv)
    enabled = host.calls.index([SYSTEMCTL, "enable", module.FIREWALLD])
    assert answer["ok"] and answer["ready"] and stopped < seen[0] <= enabled
    assert host.running and host.enabled


def test_a_refused_ssh_confirmation_stops_firewalld_and_leaves_it_disabled(monkeypatch):
    host = Host(running=True, timer_active=True)
    answer, _seen = confirming(monkeypatch, host, worker.failed("ssh-admission"))
    assert (answer["ok"], answer["reason"], answer["cause"]) == (False, "host-firewall-failed", "ssh-admission")
    assert not host.running and not host.enabled
    assert [SYSTEMCTL, "enable", module.FIREWALLD] not in host.calls


def test_a_confirmation_after_the_withdrawal_fired_refuses_and_enables_nothing(monkeypatch):
    host = Host(running=False)
    answer, seen = confirming(monkeypatch, host)
    assert (answer["reason"], answer["cause"]) == ("host-firewall-failed", "ssh-admission") and not seen
    assert [SYSTEMCTL, "enable", module.FIREWALLD] not in host.calls and not host.enabled


def test_a_confirmation_whose_withdrawal_already_started_refuses_though_firewalld_still_answers(monkeypatch):
    host = Host(running=True, timer_active=True, withdrew=True)
    answer, seen = confirming(monkeypatch, host)
    assert (answer["reason"], answer["cause"]) == ("host-firewall-failed", "ssh-admission") and not seen
    assert not host.running and not host.enabled


def test_a_confirmation_whose_timer_survives_withdraws_the_start_itself(monkeypatch):
    class Stuck(Host):
        def run(self, argv):
            if argv[:2] == [SYSTEMCTL, "stop"] and module.START_TIMER in argv:
                self.calls.append(list(argv))
                return (1, b"")
            return super().run(argv)

    host = Stuck(running=True, timer_active=True)
    answer, seen = confirming(monkeypatch, host)
    assert not answer["ok"] and not seen and not host.running and not host.enabled


def test_an_enablement_that_does_not_read_back_is_undone_before_the_refusal(monkeypatch):
    class Lost(Host):
        def run(self, argv):
            result = super().run(argv)
            if argv == [SYSTEMCTL, "enable", module.FIREWALLD]:
                self.running = False
            return result

    host = Lost(running=True, timer_active=True)
    answer, _seen = confirming(monkeypatch, host)
    assert (answer["ok"], answer["cause"]) == (False, "enable") and not host.enabled and not host.running


def test_an_apply_refused_after_it_started_firewalld_stops_it_before_answering(monkeypatch):
    def converge(guest, payload, remote=True):
        raise worker.failed("ssh-admission")

    monkeypatch.setattr(worker, "converge", converge)
    host = Host()
    request = dict(CONFIRM, operation="apply", firewalld_armed=False, ssh_pending=False)
    answer = module.execute(request, guest=host)
    assert not answer["ok"] and not host.running and not host.timer_active and not host.enabled


def test_a_remote_ssh_policy_apply_asks_the_worker_to_arm_and_a_local_one_does_not(monkeypatch):
    seen = []

    def converge(guest, payload, remote=True):
        seen.append((dict(payload), remote))
        return {"services": [], "changed": True, "sshPolicy": "pending" if payload.get("confirm") else "ready"}

    monkeypatch.setattr(worker, "converge", converge)
    monkeypatch.setattr(module, "prepare", lambda guest, params: (False, False))
    request = {"operation": "apply", "mark": "owner context=lab block=os-firewall-witness apply=op-0123", "services": [],
               "ssh_sources": ["192.0.2.0/24"], "firewalld_armed": False, "ssh_pending": False}
    answer = module.execute(dict(request, ssh_port=22, ssh_address="192.0.2.10"), guest=Host(running=True, enabled=True))
    assert seen[-1] == (dict(seen[-1][0], confirm=True), True) and answer["armed"] == {"firewalld": False, "ssh": True}
    answer = module.execute(dict(request, ssh_port=0, ssh_address=""), guest=Host(running=True, enabled=True))
    assert "confirm" not in seen[-1][0] and seen[-1][1] is False and answer["armed"] == {"firewalld": False, "ssh": False}


def test_a_confirmation_confirms_only_what_the_apply_armed(monkeypatch):
    seen = []
    monkeypatch.setattr(worker, "converge", lambda guest, payload, remote=True: seen.append(payload["operation"]) or
                        {"services": [], "changed": False, "sshPolicy": "ready"})
    request = {"operation": "confirm", "mark": "owner context=lab block=os-firewall-witness apply=op-0123", "services": [],
               "ssh_sources": ["192.0.2.0/24"], "ssh_port": 22, "ssh_address": "192.0.2.10"}
    host = Host(running=True, timer_active=True)
    answer = module.execute(dict(request, firewalld_armed=True, ssh_pending=True), guest=host)
    assert answer["ok"] and seen == ["confirm"] and host.enabled
    host = Host(running=True, enabled=True)
    module.execute(dict(request, firewalld_armed=False, ssh_pending=False), guest=host)
    assert seen[-1] == "inspect" and not any(argv[:2] == [SYSTEMCTL, "enable"] for argv in host.calls)
    with pytest.raises(ValueError):
        module.execute(dict(request, ssh_port=0, firewalld_armed=True, ssh_pending=True), guest=Host())


def test_the_role_waits_out_the_withdrawal_and_its_margin():
    defaults = yaml.safe_load(DEFAULTS.read_text(encoding="utf-8"))
    assert defaults["managedos_host_firewall_withdraw_seconds"] == worker.WITHDRAW_SECONDS + worker.WITHDRAW_MARGIN


def test_a_silent_confirmation_publishes_no_refusal_and_reports_the_outcome_unknown():
    tasks = {task["name"]: task for task in yaml.safe_load(PROVIDED_APPLY.read_text(encoding="utf-8"))}
    published = [task for task in tasks.values() if task.get("bootwright.core.managedos_firewall_protocol", {}).get("phase") == "refused"
                 and "managedos_host_firewall_confirmed" in str(task)]
    assert len(published) == 1
    assert "managedos_host_firewall_confirmed.reason | default('') in managedos_host_firewall_refusals" in published[0]["when"]
    waiting = tasks["Wait out the withdrawal of a change no fresh session answered for"]
    assert waiting["when"] == [
        "managedos_host_firewall_confirmed is not skipped",
        "not (managedos_host_firewall_confirmed.ok | default(false) | bool)",
        "managedos_host_firewall_confirmed.reason | default('') not in managedos_host_firewall_refusals",
    ]
    refusal = tasks["Refuse a firewall change no fresh session confirmed"]["ansible.builtin.fail"]["msg"]
    assert "outcome is unknown" in refusal and "withdrew it" in refusal
