"""Offline checks for the focused test selection and the qualification report."""

import tempfile
import unittest
from importlib.machinery import SourceFileLoader
from importlib.util import module_from_spec, spec_from_loader
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    loader = SourceFileLoader(name, str(ROOT / path))
    module = module_from_spec(spec_from_loader(name, loader))
    loader.exec_module(module)
    return module


focus = load("focus", "scripts/focus")
COLLECTION = "ansible/collections/ansible_collections/bootwright/core/"


def edges(prod=(), test=()):
    return {"prod": set(prod), "test": set(test)}


GRAPH = {
    "api": edges(),
    "ansible": edges(),
    "internal/a": edges(["api", "ansible"]),
    "internal/b": edges(["internal/a"]),
    "internal/c": edges(test=["internal/a"]),
    "internal/d": edges(["internal/c"]),
    "internal/e": edges(),
}
GO_TEXT = {"internal/e": 'dir := "../../examples/cloud-platform/input-files"', "internal/b": 'x := "examples/standalone"'}
PY = {
    "tests/test_ceph.py": 'ROOT / "ansible/collections"',
    "tests/test_scripts.py": '"scripts/build-info" and "examples/cloud-platform"',
    "scripts/qualification.py": '"addons/gitlab/k8s"',
}


def plan(*changed, texts=None):
    return focus.select(list(changed), GRAPH, GO_TEXT, PY, texts or {})


class SelectionTests(unittest.TestCase):
    def test_exported_change_reaches_importers_but_test_edges_stop(self):
        got = plan("api/types.go")
        self.assertEqual(set(got.go), {"api", "internal/a", "internal/b", "internal/c"})
        self.assertEqual(got.py, {})
        self.assertEqual(got.docs, "")

    def test_test_file_selects_only_its_package(self):
        got = plan("internal/a/a_test.go", "internal/b/testdata/case.yaml")
        self.assertEqual(set(got.go), {"internal/a", "internal/b"})

    def test_example_change_selects_readers_and_python_tests(self):
        got = plan("examples/cloud-platform/input-files/environment.yaml")
        self.assertEqual(set(got.go), {"internal/e"})
        self.assertEqual(set(got.py), {"tests/test_scripts.py"})
        self.assertTrue(got.docs)

    def test_embedded_automation_selects_the_embedding_package_and_dependents(self):
        got = plan("ansible/collections/x/tasks/main.yml")
        self.assertEqual(set(got.go), {"ansible", "internal/a", "internal/b", "internal/c"})
        self.assertEqual(set(got.py), {"tests/test_ceph.py"})

    def test_markdown_runs_only_the_docs_check(self):
        got = plan("specs/api/yaml.md")
        self.assertEqual((got.go, got.py), ({}, {}))
        self.assertTrue(got.docs)

    def test_toolchain_change_selects_every_package(self):
        self.assertEqual(set(plan("go.mod").go), set(GRAPH))

    def test_changed_python_test_runs_and_unmapped_file_is_reported(self):
        got = plan("tests/test_ceph.py", "LICENSE")
        self.assertEqual(set(got.py), {"tests/test_ceph.py"})
        self.assertEqual(got.notes, ["LICENSE: no check maps to it"])

    def test_proves_comment_in_a_test_runs_the_docs_check(self):
        quiet = plan("internal/e/e_test.go", texts={"internal/e/e_test.go": "package e"})
        loud = plan("internal/e/e_test.go", texts={"internal/e/e_test.go": "// Proves: X-1."})
        self.assertEqual((quiet.docs, bool(loud.docs)), ("", True))

    def test_tests_and_scripts_need_a_literal_reference_from_go(self):
        got = focus.select(["tests/test_x.py"], GRAPH, {"internal/e": 'dir := "tests"'}, {}, {})
        self.assertEqual(got.go, {})

    def test_import_lines_are_not_reads(self):
        self.assertFalse(focus.mentions(focus.IMPORT_LINE.sub("", '\t"github.com/x/bootwright/addons"\n'), ["addons", "a", "b"]))


class CollectionUnitTests(unittest.TestCase):
    def test_a_changed_collection_test_runs_the_unit_runner_and_the_docs_check_when_it_proves_a_rule(self):
        path = COLLECTION + "tests/unit/plugins/module_utils/test_x.py"
        py = {"tests/test_collection_units.py": '"ansible/collections/ansible_collections/bootwright/core"'}
        quiet = focus.select([path], GRAPH, GO_TEXT, py, {path: "def test_a(): pass"})
        loud = focus.select([path], GRAPH, GO_TEXT, py, {path: "# Proves: CEPH-1"})
        self.assertEqual(set(quiet.py), {"tests/test_collection_units.py"})
        self.assertEqual((quiet.docs, bool(loud.docs)), ("", True))

    def test_the_runner_selects_the_files_that_name_a_changed_plugin_and_all_for_other_collection_files(self):
        runner = load("collection_units", "tests/test_collection_units.py")
        selected = runner.select([COLLECTION + "plugins/module_utils/ceph_replication.py"])
        names = {path.name for path in selected}
        self.assertIn("test_ceph_replication.py", names)
        self.assertLess(len(selected), len(runner.test_files()))
        self.assertEqual(runner.select([COLLECTION + "roles/x/tasks/main.yml"]), runner.test_files())
        self.assertEqual(runner.select(["README.md"]), [])


class QualificationTests(unittest.TestCase):
    def test_unknown_cluster_kind_fails(self):
        qualification = load("qualification", "scripts/qualification.py")
        with tempfile.TemporaryDirectory() as tmp:
            for name, kind in (("ok", "CephCluster"), ("odd", "FutureCluster")):
                path = Path(tmp) / "clusters" / name / "cluster.yaml"
                path.parent.mkdir(parents=True)
                path.write_text(f"kind: {kind}\n")
            with self.assertRaisesRegex(SystemExit, "unknown cluster kind FutureCluster"):
                list(qualification.openshift_documents(Path(tmp)))


if __name__ == "__main__":
    unittest.main()
