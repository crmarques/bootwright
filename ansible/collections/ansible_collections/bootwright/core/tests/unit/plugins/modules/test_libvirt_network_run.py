"""The libvirt_network module hands the bounded runner and its arguments to reconcile and reports every refusal as one closed message."""

from __future__ import annotations

import os
from xml.etree import ElementTree

import pytest

from ansible_collections.bootwright.core.plugins.modules import libvirt_network

ARGS = {"request": {"provider": {}, "network": {}}, "creator": "op-1", "definition": "<network/>", "operation": "observe"}
EVIDENCE = {"absent": False, "answered": True, "owned": True, "system": "00000000-0000-4000-8000-000000000001", "postcondition": True}


def test_a_verified_network_answers_its_evidence_through_the_bounded_runner(run_module, monkeypatch):
    bounded, seen = object(), {}

    def reconcile(run, **params):
        seen.update(params, run=run)
        return True, dict(EVIDENCE)

    monkeypatch.setattr(libvirt_network.native, "command_runner", lambda: bounded)
    monkeypatch.setattr(libvirt_network, "reconcile", reconcile)
    result = run_module(libvirt_network, ARGS)
    assert result["changed"] is True and result["evidence"] == EVIDENCE and "failed" not in result
    assert seen == dict(ARGS, run=bounded)


@pytest.mark.parametrize("failure", [ValueError("libvirt network check failed"), OSError(5, os.strerror(5)), KeyError("uuid"),
                                     TypeError("x"), ElementTree.ParseError("syntax error")])
def test_a_refused_check_fails_with_the_closed_message(run_module, monkeypatch, failure):
    def reconcile(run, **params):
        raise failure

    monkeypatch.setattr(libvirt_network, "reconcile", reconcile)
    result = run_module(libvirt_network, ARGS)
    assert result["failed"] and result["msg"] == "The network identity, isolation or exclusive use could not be verified."
