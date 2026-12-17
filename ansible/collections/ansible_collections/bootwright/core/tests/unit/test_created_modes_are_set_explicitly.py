"""No created file or directory relies on the creation mask for its mode.

The elevated process runs under umask 0077, so a create mode that grants the
group or other accounts anything lands without those bits. Every function in a
module, module utility or action plugin that creates with such a mode, or with
a mode it is handed, therefore sets that mode explicitly with fchmod or chmod.
"""

from __future__ import annotations

import ast
import pathlib

COLLECTION = pathlib.Path(__file__).resolve().parents[2]

# The position of the mode argument of each creating call.
CREATES = {"open": 2, "mkdir": 1, "makedirs": 1}
SETS_MODE = frozenset({"fchmod", "chmod", "lchmod"})


def created_mode(call):
    name = getattr(call.func, "attr", None)
    if name not in CREATES:
        return None
    on_os = isinstance(call.func.value, ast.Name) and call.func.value.id == "os"
    if name == "open" and not on_os:
        return None
    for keyword in call.keywords:
        if keyword.arg == "mode":
            return keyword.value
    position = CREATES[name] if on_os else 0
    return call.args[position] if len(call.args) > position else None


def unset_modes(source, label):
    """Each line creating with a group or other grant, or a passed mode, in a function that never sets a mode."""
    found = []
    for function in ast.walk(ast.parse(source, label)):
        if not isinstance(function, (ast.FunctionDef, ast.AsyncFunctionDef)):
            continue
        calls = [node for node in ast.walk(function) if isinstance(node, ast.Call)]
        if any(getattr(call.func, "attr", getattr(call.func, "id", None)) in SETS_MODE for call in calls):
            continue
        for call in calls:
            mode = created_mode(call)
            if mode is None:
                continue
            try:
                value = ast.literal_eval(mode)
            except ValueError:
                value = None
            if value is None or value & 0o077:
                found.append("%s:%d" % (label, call.lineno))
    return found


def test_the_lint_finds_a_mode_left_to_the_creation_mask():
    probe = "import os\ndef publish(path):\n    os.open(path, os.O_CREAT, 0o640)\n"
    assert unset_modes(probe, "probe.py") == ["probe.py:3"]
    assert unset_modes("import os\ndef publish(path, mode):\n    os.mkdir(path, mode)\n", "probe.py") == ["probe.py:3"]
    assert unset_modes(probe + "    os.fchmod(descriptor, 0o640)\n", "probe.py") == []
    assert unset_modes("import os\ndef private(path):\n    os.mkdir(path, 0o700)\n", "probe.py") == []


def test_every_created_mode_is_set_explicitly():
    found = []
    for directory in ("plugins/module_utils", "plugins/modules", "plugins/action"):
        for path in sorted((COLLECTION / directory).glob("*.py")):
            found.extend(unset_modes(path.read_text(encoding="utf-8"), "%s/%s" % (directory, path.name)))
    assert found == []
