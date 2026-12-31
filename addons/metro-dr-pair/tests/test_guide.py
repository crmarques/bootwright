"""The commands of the guide that restore a hub with a pair, and those that end a fence. A person copies them under stress, so they
run here as they are printed.

Proves: METRO-DR-7
"""

import json
import os
import pathlib
import re
import shlex
import subprocess
import sys
import tempfile
import unittest

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[3]
sys.path[:0] = [str(ROOT / "runtime"), str(ROOT / "extensions/argocd")]
from lib import applications  # noqa: E402

GUIDE = (ROOT / "knowledge_base/operations/metro-dr.md").read_text(encoding="utf-8")
SECTION = GUIDE.partition("\n## Restore a hub in two steps\n")[2].partition("\n## ")[0]
TAKEOVER, PATCH, MEMBERS, THE_ROOT, DELETE = [re.sub("(?m)^   ", "", one) for one in re.findall(r"(?ms)^   ```sh\n(.*?)^   ```$", SECTION)]
# The hub says $FENCES, or nothing when that is not set. What a person applies is kept.
OC = """#!/bin/bash
case $1 in
  get) [ -v FENCES ] && printf "$FENCES" || { echo 'Unable to connect to the server' >&2; exit 1; } ;;
  apply) cat "$3" > applied ;;
esac
"""


def objects(block):
    return list(yaml.safe_load_all(re.search(r"(?ms)<<'EOF'\n(.*?)^EOF$", block)[1]))


class Guide(unittest.TestCase):
    def join(self, **said):
        """Runs step 4. Gives what was applied, and what the person sees."""
        with tempfile.TemporaryDirectory() as folder:
            tool = pathlib.Path(folder, "oc")
            tool.write_text(OC)
            tool.chmod(0o755)
            path = folder + os.pathsep + os.environ.get("PATH", os.defpath)
            done = subprocess.run(["bash", "-c", MEMBERS], cwd=folder, env={"PATH": path, **said}, capture_output=True, text=True, timeout=60)
            applied = pathlib.Path(folder, "applied")
            return applied.read_text() if applied.exists() else None, done.stdout

    def test_no_member_joins_before_both_fences_are_gone(self):
        for why, said in {
            "the hub does not answer": {},
            "nothing came back yet": {"FENCES": ""},
            "only one member came back": {"FENCES": "ocp-east=\\n"},
            "one is fenced": {"FENCES": "ocp-east=\\nocp-west=Fenced\\n"},
            "the fence of one was lifted": {"FENCES": "ocp-east=Unfenced\\nocp-west=\\n"},
            "there is a third one": {"FENCES": "ocp-east=\\nocp-north=Fenced\\nocp-west=\\n"},
        }.items():
            with self.subTest(why):
                applied, seen = self.join(**said)
                self.assertIsNone(applied)
                self.assertIn("STOP", seen)
        applied, seen = self.join(FENCES="ocp-east=\\nocp-west=\\n")
        self.assertEqual(objects(MEMBERS), list(yaml.safe_load_all(applied)))
        self.assertEqual("ocp-east=\nocp-west=\n", seen)

    def test_the_fence_goes_away_from_both_members(self):
        """Any value that is left would be obeyed, also `Unfenced`."""
        self.assertEqual(["oc", "patch", "drcluster", "<member>", "<other member>", "--type", "merge", "-p", '{"spec":{"clusterFence":null}}'],
                         shlex.split(PATCH.replace("<member>", "'<member>'").replace("<other member>", "'<other member>'")))

    def test_the_end_of_a_fence_leaves_no_value(self):
        page = (ROOT / "addons/metro-dr-pair/README.md").read_text(encoding="utf-8").partition("\n### End a fence\n")[2].partition("\n## ")[0]
        given = [json.loads(one)["spec"] for one in re.findall(r"oc patch drcluster <member> --type merge -p '(.*?)'", page)]
        self.assertEqual([{"clusterFence": "Unfenced"}, {"clusterFence": None}], given)

    def test_only_the_first_step_brings_a_fence(self):
        [first], [second], [root] = objects(TAKEOVER), objects(MEMBERS), objects(THE_ROOT)
        parts = ["veleroManagedClustersBackupName", "veleroCredentialsBackupName", "veleroResourcesBackupName"]
        self.assertEqual([["skip", "latest", "latest"], ["latest", "skip", "skip"]], [[one["spec"][part] for part in parts] for one in (first, second)])
        self.assertEqual({"None"}, {one["spec"]["cleanupBeforeRestore"] for one in (first, second)})  # else ACM deletes what is there
        # Only what the engine marked for the hub that takes over.
        self.assertEqual({"scheduleName": "acm-resources-generic-schedule", "labelSelector": {"matchLabels": applications.MOVES}}, root["spec"])
        names = ["%s.%s/%s" % (one["kind"].lower(), one["apiVersion"].partition("/")[0], one["metadata"]["name"]) for one in (first, second, root)]
        self.assertEqual((3, names), (len(set(names)), re.findall(r"restore\.\S+", DELETE)))


if __name__ == "__main__":
    unittest.main()
