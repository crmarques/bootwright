"""No host read throws its exit code away.

A command that did not answer prints nothing, and nothing is exactly what an
absent unit, container or object reads as, so a read that discards the exit
code turns a silent host into an absence proof. Every process run in a module
or module utility therefore keeps the code it returns, and the read decides
whether the host answered.
"""

from __future__ import annotations

import ast
import pathlib

COLLECTION = pathlib.Path(__file__).resolve().parents[2]

# The helpers that run one process and return its exit code first.
PROCESS_CALLS = frozenset({
    "bounded", "capture", "command", "invoke", "merged", "podman", "run", "run_command", "runner", "virsh", "virsh_reason",
})


def discarded(source, label):
    """Each line where a process call's exit code is unpacked into a name that discards it."""
    found = []
    for node in ast.walk(ast.parse(source, label)):
        if not isinstance(node, ast.Assign) or not isinstance(node.value, ast.Call):
            continue
        callee = node.value.func
        if getattr(callee, "attr", getattr(callee, "id", None)) not in PROCESS_CALLS:
            continue
        for target in node.targets:
            if isinstance(target, ast.Tuple) and target.elts and isinstance(target.elts[0], ast.Name) and target.elts[0].id.startswith("_"):
                found.append("%s:%d" % (label, node.lineno))
    return found


def test_the_lint_finds_a_discarded_exit_code():
    assert discarded("_code, shown = invoke(runner, argv)\n", "probe.py") == ["probe.py:1"]
    assert discarded("code, _shown = invoke(runner, argv)\n_directory, name = publication(path)\n", "probe.py") == []


def test_no_module_discards_the_exit_code_of_a_host_read():
    found = []
    for directory in ("plugins/module_utils", "plugins/modules"):
        for path in sorted((COLLECTION / directory).glob("*.py")):
            found.extend(discarded(path.read_text(encoding="utf-8"), "%s/%s" % (directory, path.name)))
    assert found == []
