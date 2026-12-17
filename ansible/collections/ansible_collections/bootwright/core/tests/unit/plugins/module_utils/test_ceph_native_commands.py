"""The native command table classifies and labels every cluster command; it never refuses and never repeats one on its own."""

from __future__ import annotations

# The exception type itself is the contract here: a plain Refusal must not become a subclass.
# pylint: disable=unidiomatic-typecheck

import ast
import contextlib
import pathlib
import sys

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, native_diagnostics

MODULE_UTILS = pathlib.Path(ceph_native.__file__).parent
ADMIN = ["/usr/bin/ceph", "--conf", "/var/lib/bootwright/ceph/config", "-m", "192.0.2.10", "--auth_client_required=cephx", "--keyring",
         "/var/lib/bootwright/ceph/keyring", "--format", "json"]


def worker(tmp_path, run):
    from ansible_collections.bootwright.core.tests.unit.plugins.module_utils import test_ceph_service_units as units
    request = units.cluster()
    native = ceph_native.Worker(request, request["bootstrap"], run=run, markers=units.markers_for(tmp_path, request))
    native.bootstrap_hold = contextlib.nullcontext
    return native


def test_every_entry_is_closed_words_with_a_known_server():
    for program, entries in ceph_native.NATIVE_COMMANDS.items():
        assert program and "/" not in program
        for words, server in entries.items():
            assert words and all(isinstance(word, str) and word and not word.startswith("-") for word in words)
            assert server in ("mgr", "mon", "rados", "host")


def test_the_label_is_the_table_words_never_an_operand():
    image = "registry.example/ceph/private-image@sha256:" + "a" * 64
    argv = [*ADMIN, "orch", "accept-license", "--image", image]
    assert ceph_native.native_command(argv) == ("ceph", "orch", "accept-license")
    assert ceph_native.served_by(argv) == "mgr"
    assert ceph_native.native_command([*ADMIN, "fs", "subvolume", "getpath", "files", "secret-volume"]) == ("ceph", "fs", "subvolume", "getpath")
    assert ceph_native.native_command([*ADMIN, "config", "get", "mgr", "mgr/dashboard/ssl"]) == ("ceph", "config", "get")
    assert ceph_native.served_by([*ADMIN, "config", "get", "mgr", "mgr/dashboard/ssl"]) == "mon"
    zap = ["/usr/sbin/cephadm", "--image", image, "ceph-volume", "--fsid", "f", "--", "lvm", "zap", "--destroy", "/dev/vdb"]
    assert ceph_native.native_command(zap) == ("cephadm", "ceph-volume")


def test_an_undeclared_command_is_labelled_by_its_basename_and_still_runs(tmp_path):
    argv = [*ADMIN, "balancer", "eval", "private-operand"]
    assert ceph_native.native_command(argv) == ("ceph",)
    assert ceph_native.served_by(argv) is None
    assert ceph_native.native_command(["/usr/bin/podman", "ps", "--all"]) == ("podman",)
    native = worker(tmp_path, lambda argv, data=b"", timeout=60: (0, ceph_native.NativeOutput(b'{"active": true}')))
    assert native.command(["/usr/bin/podman", "ps", "--all"]) == {"active": True}
    native.run = lambda argv, data=b"", timeout=60: (1, ceph_native.NativeOutput(b"", b"refused"))
    with pytest.raises(ceph_native.NativeFailure, match="^native-command$") as caught:
        native.command(["/usr/bin/podman", "ps", "--all", "private-operand"])
    assert caught.value.native_error["coordinate"].endswith("; command podman")
    assert "private-operand" not in caught.value.native_error["coordinate"]


def test_a_bounded_timeout_names_its_command_without_the_image():
    image = "registry.example/private/ceph@sha256:" + "b" * 64
    argv = [sys.executable, "-I", "-c", "import time; time.sleep(2)", "orch", "accept-license", "--image", image]
    with pytest.raises(ceph_native.Refusal, match="^native-timeout$") as caught:
        ceph_native.bounded_command(argv, timeout=0.05)
    assert type(caught.value) is ceph_native.Refusal
    detail = caught.value.native_error
    assert native_diagnostics.valid(detail)
    assert detail["coordinate"].startswith("command python")
    assert image not in detail["coordinate"] and image not in detail["cause"]
    labelled = ["/usr/bin/ceph", "--format", "json", "orch", "accept-license", "--image", image]
    assert "command " + " ".join(ceph_native.native_command(labelled)) == "command ceph orch accept-license"


@pytest.mark.parametrize("failure", ["native-command", "native-output"])
def test_a_worker_failure_names_its_command_before_the_specializations(tmp_path, failure):
    output = (1, ceph_native.NativeOutput(b"", b"Error EIO")) if failure == "native-command" else (0, ceph_native.NativeOutput(b"not json"))
    native = worker(tmp_path, lambda argv, data=b"", timeout=60: output)
    with pytest.raises(ceph_native.Refusal, match="^" + failure + "$") as caught:
        native.ceph("fs", "subvolumegroup", "ls", "private-filesystem")
    coordinate = caught.value.native_error["coordinate"]
    assert native_diagnostics.valid(caught.value.native_error)
    assert coordinate == native.native_coordinate(["/usr/bin/ceph", "fs", "subvolumegroup", "ls"])
    assert "; command ceph fs subvolumegroup ls" in coordinate and "private-filesystem" not in coordinate
    assert type(caught.value) is (ceph_native.NativeFailure if failure == "native-command" else ceph_native.Refusal)


def test_a_manager_served_failure_is_classified_once_and_keeps_its_diagnostic(tmp_path):
    ran = []

    def failing(argv, data=b"", timeout=60):
        ran.append(ceph_native.native_command(argv))
        return 1, ceph_native.NativeOutput(b"", b"Error ENOTSUP: Module 'orchestrator' is not enabled")

    native = worker(tmp_path, failing)
    with pytest.raises(ceph_native.ManagerRefusal, match="^native-command$") as caught:
        with native.manager_served():
            native.ceph("orch", "ps")
    assert caught.value.native_error["coordinate"].endswith("; command ceph orch ps")
    assert ran == [("ceph", "orch", "ps")]


def test_an_observation_or_probe_never_repeats_a_manager_served_command_on_its_own(tmp_path):
    ran = []

    def failing(argv, data=b"", timeout=60):
        ran.append(ceph_native.native_command(argv))
        return 1, ceph_native.NativeOutput(b"", b"Error EAGAIN")

    native = worker(tmp_path, failing)
    native.pause = lambda seconds: pytest.fail("an observation paused to repeat a command")
    with pytest.raises(ceph_native.NativeFailure, match="^native-command$"):
        native.ceph("orch", "ls")
    assert native.orchestrator_answers() is False
    assert native.module_answers(("smb", "cluster", "ls")) is False
    assert ran == [("ceph", "orch", "ls"), ("ceph", "orch", "status"), ("ceph", "smb", "cluster", "ls")]


def orch_apply_calls():
    """Each call in the Ceph runner whose positional arguments run `orch apply`, with the function that makes it."""
    for path in sorted(MODULE_UTILS.glob("ceph_*.py")):
        tree = ast.parse(path.read_text())
        scopes = []

        def visit(node, scope):
            if isinstance(node, (ast.FunctionDef, ast.ClassDef)):
                scope = scope + (node.name,)
            if isinstance(node, ast.Call):
                words = [arg.value if isinstance(arg, ast.Constant) else None for arg in node.args]
                if any(words[index:index + 2] == ["orch", "apply"] for index in range(len(words))):
                    scopes.append((path.stem, ".".join(scope[-2:]), node))
            for child in ast.iter_child_nodes(node):
                visit(child, scope)

        visit(tree, ())
        yield from scopes


def test_every_orch_apply_goes_through_manager_declare_but_the_fenced_core_declarations():
    direct = set()
    for module, function, call in orch_apply_calls():
        name = call.func.attr if isinstance(call.func, ast.Attribute) else getattr(call.func, "id", "")
        if name != "manager_declare":
            direct.add((module, function))
    assert direct == {("ceph_native", name) for name in ceph_native.FENCED_DECLARATIONS}
