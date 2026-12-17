"""Offline checks that the pytest stand-in turns test functions into the cases pytest would run."""

import os
from pathlib import Path
import subprocess
import sys
import types
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import pytest_shim as pytest  # noqa: E402


def module(source):
    result = types.ModuleType("shimmed")
    result.pytest, result.__file__ = pytest, "shimmed.py"
    exec(compile(source, "shimmed.py", "exec"), result.__dict__)
    sys.modules["shimmed"] = result
    return result


def run(source):
    outcome = unittest.TestResult()
    pytest.suite(module(source)).run(outcome)
    return outcome


def names(source):
    return sorted(test.id().rsplit(".", 1)[1] for group in pytest.suite(module(source)) for test in group)


class ShimTests(unittest.TestCase):
    def test_stacked_parametrize_makes_one_case_per_combination_with_a_readable_id(self):
        source = """
@pytest.mark.parametrize("a", [1, 2])
@pytest.mark.parametrize("b,c", [("x", True), pytest.param("y", False, id="named")])
def test_t(a, b, c):
    assert a in (1, 2)
"""
        self.assertEqual(names(source), ["test_t[1-named]", "test_t[1-x-True]", "test_t[2-named]", "test_t[2-x-True]"])
        self.assertTrue(run(source).wasSuccessful())

    def test_fixtures_resolve_by_name_with_yield_teardown_and_autouse_and_indirect_values(self):
        source = """
events = []

@pytest.fixture(autouse=True)
def around():
    events.append("in")
    yield
    events.append("out")

@pytest.fixture
def made(request):
    return getattr(request, "param", "plain")

@pytest.mark.parametrize("made", ["fed"], indirect=True)
def test_indirect(made, tmp_path):
    assert made == "fed" and tmp_path.is_dir() and events[-1] == "in"

def test_direct(made):
    assert made == "plain"

def test_zz_events():
    assert events.count("out") == 2
"""
        outcome = run(source)
        self.assertEqual((outcome.testsRun, outcome.wasSuccessful()), (3, True), outcome.failures + outcome.errors)

    def test_raises_checks_the_type_and_the_pattern_and_fails_when_nothing_is_raised(self):
        source = """
def test_matches():
    with pytest.raises(ValueError, match="^bad") as caught:
        raise ValueError("bad value")
    assert str(caught.value) == "bad value"

def test_pattern_differs():
    with pytest.raises(ValueError, match="good"):
        raise ValueError("bad value")

def test_nothing():
    with pytest.raises(ValueError):
        pass
"""
        outcome = run(source)
        self.assertEqual((outcome.testsRun, len(outcome.failures)), (3, 2))

    def test_monkeypatch_restores_attributes_items_environment_and_directory(self):
        source = """
import os

class Box:
    value = 1

def test_patch(monkeypatch, tmp_path):
    monkeypatch.setattr(Box, "value", 2)
    monkeypatch.setattr("os.sep", "!")
    monkeypatch.setenv("SHIM_PROBE", "1")
    monkeypatch.chdir(tmp_path)
    assert Box.value == 2 and os.sep == "!" and os.environ["SHIM_PROBE"] == "1"

def test_restored():
    assert Box.value == 1 and os.sep == "/" and "SHIM_PROBE" not in os.environ
"""
        before = os.getcwd()
        self.assertTrue(run(source).wasSuccessful())
        self.assertEqual(os.getcwd(), before)

    def test_a_skip_mark_and_a_failed_assertion_are_reported_as_such(self):
        source = """
@pytest.mark.skip(reason="regression: example")
def test_skipped():
    raise AssertionError

def test_fails():
    assert False
"""
        outcome = run(source)
        self.assertEqual((len(outcome.skipped), len(outcome.failures)), (1, 1))

    def test_a_python_child_of_the_shim_never_writes_bytecode(self):
        child = subprocess.run([sys.executable, "-I", "-c", "import sys; print(sys.flags.dont_write_bytecode)"], capture_output=True, text=True, check=True)
        self.assertEqual(child.stdout.strip(), "1")


class RunnerTests(unittest.TestCase):
    def test_running_a_file_that_starts_python_children_leaves_no_pycache_under_ansible(self):
        root = Path(__file__).resolve().parents[1]
        before = {path for path in (root / "ansible").rglob("__pycache__")}
        target = root / "ansible/collections/ansible_collections/bootwright/core/tests/unit/test_runtime_closure.py"
        done = subprocess.run([sys.executable, "-I", "-B", str(root / "tests/test_collection_units.py"), str(target)], capture_output=True, text=True, check=False)
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual({path for path in (root / "ansible").rglob("__pycache__")} - before, set())


if __name__ == "__main__":
    unittest.main()
