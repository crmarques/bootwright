"""The libvirt_host_packages module answers the added set, and a busy lock as its closed refusal naming a holder it can trust."""

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import host_packages
from ansible_collections.bootwright.core.plugins.modules import libvirt_host_packages

OWNER = "ctx-" + "a" * 32
REQUEST = {"identity": {"context": "lab", "object": "lab-libvirt", "ownershipId": OWNER}, "packages": ["qemu-kvm"], "provisioned": True,
           "routingUnit": "bootwright-lab-lab-libvirt-routing.service"}


def test_an_apply_answers_the_set_it_added(run_module, monkeypatch):
    monkeypatch.setattr(libvirt_host_packages, "manage", lambda request, state: {"changed": True, "added": ["qemu-kvm.x86_64 0:1.0-1"]})
    result = run_module(libvirt_host_packages, {"request": REQUEST})
    assert result["changed"] is True and result["added"] == ["qemu-kvm.x86_64 0:1.0-1"] and "failed" not in result


@pytest.mark.parametrize("holder, named", [("other." + OWNER, "other." + OWNER), ("rm -rf /", "")])
def test_a_busy_lock_refuses_naming_only_a_holder_label_this_collection_writes(run_module, monkeypatch, holder, named):
    def busy(request, state):
        raise host_packages.Busy(holder)

    monkeypatch.setattr(libvirt_host_packages, "manage", busy)
    result = run_module(libvirt_host_packages, {"request": REQUEST})
    assert result["failed"] and result["refusal"] == "host-packages-busy" and result["holder"] == named


def test_a_failed_transaction_names_only_its_closed_cause(run_module, monkeypatch):
    def failed(request, state):
        raise host_packages.Unknown("transaction")

    monkeypatch.setattr(libvirt_host_packages, "manage", failed)
    result = run_module(libvirt_host_packages, {"request": REQUEST})
    assert result["failed"] and "refusal" not in result and result["msg"].endswith("(transaction)")
