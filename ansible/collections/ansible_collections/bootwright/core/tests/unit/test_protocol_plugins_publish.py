"""Every protocol action plugin publishes through the one shared dispatch.

specs/architecture.md says every capability's action plugin hands the runner
its records through adapter_protocol.publish, which owns the phase dispatch and
the shape of each record. A plugin that writes to the channel by hand beside it
would drift from the Go reader's rules unnoticed, so each plugins/action/
*_protocol.py must call it and none may build a record and write it to the channel itself.
"""

from __future__ import annotations

import ast
import pathlib

import pytest

ACTIONS = pathlib.Path(__file__).resolve().parents[2] / "plugins" / "action"
PLUGINS = sorted(ACTIONS.glob("*_protocol.py"))


def calls_publish(tree):
    """Whether the module calls adapter_protocol.publish."""
    return any(
        isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and node.func.attr == "publish"
        and isinstance(node.func.value, ast.Name) and node.func.value.id == "adapter_protocol"
        for node in ast.walk(tree)
    )


def emits_by_hand(tree):
    """The lines that hand the channel's emit a record the plugin built itself."""
    return [node.lineno for node in ast.walk(tree)
            if isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == "emit"
            and node.args and isinstance(node.args[0], ast.Dict)]


def test_the_walk_sees_every_protocol_plugin():
    assert len(PLUGINS) >= 32, "the walk no longer sees every protocol plugin"


@pytest.mark.parametrize("path", PLUGINS, ids=lambda path: path.stem)
def test_a_protocol_plugin_publishes_through_the_shared_dispatch(path):
    tree = ast.parse(path.read_text())
    assert calls_publish(tree), "%s does not call adapter_protocol.publish" % path.name


@pytest.mark.parametrize("path", PLUGINS, ids=lambda path: path.stem)
def test_a_protocol_plugin_writes_no_record_by_hand(path):
    assert emits_by_hand(ast.parse(path.read_text())) == [], "%s writes a record to the channel itself" % path.name


def test_the_rule_rejects_a_plugin_that_publishes_by_hand():
    by_hand = ast.parse("from x import emit\n\ndef run():\n    emit({'phase': 'loaded'}, acknowledge=True)\n")
    assert not calls_publish(by_hand) and emits_by_hand(by_hand) == [4]
    shared = ast.parse("def run(self):\n    return adapter_protocol.publish(self._task.args, CAPABILITY, emit)\n")
    assert calls_publish(shared) and emits_by_hand(shared) == []
