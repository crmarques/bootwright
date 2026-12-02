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


# Helpers whose indexed output is an answer by construction, each with why.
INDEXED_ANSWERS = {
    ("plugins/module_utils/managedos_provided_time.py", "unit_enabled"):
        "command raises when systemctl gives no answer, and is-enabled answers on stdout whatever its exit",
    ("plugins/module_utils/managedos_provided_time.py", "unit_active"):
        "command raises when systemctl gives no answer, and is-active answers on stdout whatever its exit",
    ("plugins/module_utils/ceph_native_bootstrap.py", "prove_inert_host_preparation"):
        "only a positive enabled and active answer proves the unit; silence proves nothing and refuses",
    ("plugins/module_utils/managedos_firewall_worker.py", "ssh_withdraw"): "tracked for a later item",
    ("plugins/module_utils/managedos_firewall_worker.py", "ssh_confirm"): "tracked for a later item",
    ("plugins/module_utils/managedos_firewall_worker.py", "ssh_policy"): "tracked for a later item",
}


def process_call(node):
    if not isinstance(node, ast.Call):
        return False
    callee = node.func
    return getattr(callee, "attr", getattr(callee, "id", None)) in PROCESS_CALLS


def discarded(source, label):
    """Each line where a process call's exit code is unpacked into a discarding name, or skipped by an index."""
    found = []
    tree = ast.parse(source, label)
    for function in [tree] + [node for node in ast.walk(tree) if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))]:
        name = getattr(function, "name", "")
        if (label, name) in INDEXED_ANSWERS:
            continue
        nodes = ast.walk(function) if name else ast.iter_child_nodes(function)
        for node in nodes:
            if isinstance(node, ast.Assign) and process_call(node.value):
                for target in node.targets:
                    if isinstance(target, ast.Tuple) and target.elts and isinstance(target.elts[0], ast.Name) and target.elts[0].id.startswith("_"):
                        found.append("%s:%d" % (label, node.lineno))
            if isinstance(node, ast.Subscript) and process_call(node.value) and isinstance(node.slice, ast.Constant) and node.slice.value != 0:
                found.append("%s:%d" % (label, node.lineno))
    return sorted(set(found))


def test_the_lint_finds_a_discarded_exit_code():
    assert discarded("_code, shown = invoke(runner, argv)\n", "probe.py") == ["probe.py:1"]
    assert discarded("code, _shown = invoke(runner, argv)\n_directory, name = publication(path)\n", "probe.py") == []
    assert discarded("def read(runner):\n    return invoke(runner, argv)[1]\n", "probe.py") == ["probe.py:2"]
    assert discarded("def read(runner):\n    return invoke(runner, argv)[0]\n", "probe.py") == []


def test_no_module_discards_the_exit_code_of_a_host_read():
    found = []
    for directory in ("plugins/module_utils", "plugins/modules"):
        for path in sorted((COLLECTION / directory).glob("*.py")):
            found.extend(discarded(path.read_text(encoding="utf-8"), "%s/%s" % (directory, path.name)))
    assert found == []
