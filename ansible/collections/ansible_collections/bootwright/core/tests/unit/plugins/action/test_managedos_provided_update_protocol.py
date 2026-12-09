"""The provided update protocol only publishes proof of the declared result."""

import pytest

from ansible_collections.bootwright.core.tests.unit.plugins.action.test_every_action_runs import running

PLUGIN = "managedos_provided_update_protocol"
DIGEST = "c" * 64


def arguments(state, packages, rebooted, observed=False):
    return {"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "release": "9.8",
            "observed": observed, "answer": {"ok": True, "state": state, "packages": packages, "rebooted": rebooted, "recorded": True}}


def test_completion_requires_a_new_boot_when_packages_changed(monkeypatch):
    _module, answer, records = running(PLUGIN, arguments("complete", 3, True), monkeypatch)
    assert answer == {"changed": False}
    (record, acknowledged), = records
    assert not acknowledged
    assert record["evidence"] == {"version": "provided-os-update-evidence-v1", "request": DIGEST, "release": "9.8",
                                  "postcondition": True, "state": "complete", "packages": 3, "rebooted": True, "recorded": True}


def test_observation_can_prove_partial_convergence(monkeypatch):
    _module, answer, records = running(PLUGIN, arguments("upgraded", 3, False, observed=True), monkeypatch)
    assert answer == {"changed": False}
    assert records[0][0]["evidence"]["postcondition"] is False


@pytest.mark.parametrize("pin", ["9.8", "9.9"])
def test_completion_reports_only_the_declared_live_pin(pin, monkeypatch):
    request = arguments("complete", 0, False)
    request["answer"]["pinnedRelease"] = pin
    _module, answer, records = running(PLUGIN, request, monkeypatch)
    if pin == "9.8":
        assert records[0][0]["evidence"]["pinnedRelease"] == "9.8"
    else:
        assert answer["failed"] is True
        assert records == []


@pytest.mark.parametrize("invalid", [
    dict(arguments("complete", 3, True), release="9"),
    dict(arguments("complete", 3, True), answer=None),
    arguments("complete", True, True),
    arguments("upgraded", 3, True),
    arguments("upgraded", 3, False),
])
def test_mutation_never_publishes_invalid_or_incomplete_evidence(invalid, monkeypatch):
    _module, answer, records = running(PLUGIN, invalid, monkeypatch)
    assert answer["failed"] is True
    assert records == []


def latest(state, packages, rebooted, release="9.9", target="9.9", observed=False, **answer):
    value = {"ok": True, "state": state, "packages": packages, "rebooted": rebooted, "release": release, "recorded": True, **answer}
    if target is not None:
        value["target"] = target
    return {"phase": "completed", "outcome": "unchanged", "digest": DIGEST, "release": "9", "policy": "toLatest",
            "observed": observed, "answer": value}


def test_an_update_to_the_latest_publishes_the_realized_release_and_its_target(monkeypatch):
    _module, answer, records = running(PLUGIN, latest("complete", 3, True, release="9.10"), monkeypatch)
    assert answer == {"changed": False}
    assert records[0][0]["evidence"] == {"version": "provided-os-update-evidence-v1", "request": DIGEST, "release": "9.10",
                                         "target": "9.9", "postcondition": True, "state": "complete", "packages": 3, "rebooted": True, "recorded": True}


def test_an_observed_update_to_the_latest_before_its_transaction_publishes_no_target(monkeypatch):
    request = latest("pending", 0, False, release="9.6", target=None, observed=True)
    _module, _answer, records = running(PLUGIN, request, monkeypatch)
    assert records[0][0]["evidence"]["release"] == "9.6" and "target" not in records[0][0]["evidence"]
    assert records[0][0]["evidence"]["postcondition"] is False
    request = latest("upgraded", 3, False, observed=True)
    _module, _answer, records = running(PLUGIN, request, monkeypatch)
    assert records[0][0]["evidence"]["target"] == "9.9" and records[0][0]["evidence"]["postcondition"] is False


@pytest.mark.parametrize("invalid", [
    latest("complete", 3, True, release="9.8"),
    latest("complete", 3, True, release="10.0", target="9.9"),
    latest("complete", 3, True, release="8.10", target="8.9"),
    latest("complete", 3, True, release="9"),
    latest("complete", 3, True, release=None),
    latest("complete", 3, True, target=None),
    latest("complete", 3, True, target="9.10"),
    latest("complete", 3, True, target="10.0"),
    latest("complete", 3, True, target="9"),
    latest("pending", 0, False, target="9.9", observed=True),
    latest("complete", 0, False, pinnedRelease="9.9"),
    latest("complete", 0, False, pinnedRelease="9"),
    dict(latest("complete", 3, True), release="9.9"),
    dict(latest("complete", 3, True), release="10"),
    dict(latest("complete", 3, True), policy="toRelease"),
])
def test_an_update_to_the_latest_never_publishes_a_release_outside_its_major_or_below_its_target(invalid, monkeypatch):
    _module, answer, records = running(PLUGIN, invalid, monkeypatch)
    assert answer["failed"] is True
    assert records == []


def test_the_other_policies_publish_the_request_release_whatever_the_answer_names(monkeypatch):
    for policy in ("withinRelease", "toRelease"):
        request = dict(arguments("complete", 3, True), policy=policy)
        request["answer"] = dict(request["answer"], release="9.9", target="9.9")
        _module, _answer, records = running(PLUGIN, request, monkeypatch)
        assert records[0][0]["evidence"] == {"version": "provided-os-update-evidence-v1", "request": DIGEST, "release": "9.8",
                                             "postcondition": True, "state": "complete", "packages": 3, "rebooted": True, "recorded": True}
