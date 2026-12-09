"""The provided-host ledger keys a record by its original apply and block, and moves an unreadable record aside only under every family's lock."""

from __future__ import annotations

import json
import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, provided_ledger

OPERATION = "op-" + "a" * 32
STAMP = {"context": "lab", "ownership": "ctx-" + "1" * 32, "operation": OPERATION}
BLOCK = "os-time-machine-01"
FIRST, SECOND = "1" * 64, "2" * 64


def ledger(tmp_path, request=FIRST, rollback=False, family="time"):
    return provided_ledger.Ledger(family, STAMP, BLOCK, request, rollback, str(tmp_path / "records"), str(tmp_path / "locks"), os.getuid())


def stored(tmp_path):
    return json.loads((tmp_path / "records" / provided_ledger.record_name(OPERATION, BLOCK)).read_text())


def test_a_changed_request_of_the_same_apply_and_block_updates_its_own_record(tmp_path):
    with ledger(tmp_path) as first:
        first.begin({"chrony": ("package", False)}, {})
        first.settle({"chrony": True})
    with ledger(tmp_path, request=SECOND) as second:
        assert second.own is not None and not second.foreign
    record = stored(tmp_path)
    assert record["request"] == SECOND and record["state"] == "applied"
    assert record["settings"] == [{"key": "chrony", "class": "package", "prior": False, "found": False, "current": True}]


def test_a_rollback_moves_an_unreadable_record_aside_only_while_no_other_family_holds_its_lock(tmp_path):
    with ledger(tmp_path) as first:
        first.begin({"chrony": ("package", False)}, {})
    broken = tmp_path / "records" / ("op-%s-os-update-machine-01.json" % ("b" * 32))
    broken.write_text("{")
    os.chmod(broken, 0o600)
    holder = host_lock.hold("provided-update.lock", "other", root=str(tmp_path / "locks"))
    try:
        with pytest.raises(provided_ledger.Refused) as refused:
            with ledger(tmp_path, rollback=True):
                pass
    finally:
        host_lock.release(holder)
    assert refused.value.reason == "time-record-busy" and broken.exists()
    with ledger(tmp_path, rollback=True):
        pass
    assert not broken.exists() and [name for name in os.listdir(tmp_path / "records") if name.startswith(".aside-")]


@pytest.mark.parametrize("found", ["x" * 300, "a\0b", "host\nname"])
def test_a_found_text_the_record_cannot_hold_as_is_is_kept_escaped_and_bounded_never_null(found):
    kept = provided_ledger.found_text(found)
    assert kept is not None and provided_ledger.valid_value(kept) and len(kept) <= provided_ledger.MAX_VALUE
    assert kept.startswith(found[:1]) and "\0" not in kept


def test_a_found_text_the_record_can_hold_is_kept_unchanged():
    assert provided_ledger.found_text("arbiter-01.example.test") == "arbiter-01.example.test"
    assert provided_ledger.found_text(None) is None
