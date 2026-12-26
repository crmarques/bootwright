"""What a cluster of IBM Storage Ceph has beside one of the community: its packages, the licence and Call Home.

The hosts, the fake Ceph and the input are those of the tests of `ceph`.
"""

import importlib.util
import pathlib
import sys
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent.parent / "ceph/tests"))
import cluster_input as given  # noqa: E402
from cluster_case import Case, main  # noqa: E402
from cluster_fake import LICENCE  # noqa: E402
from runbook_case import PageCase  # noqa: E402

SPEC = importlib.util.spec_from_file_location("main_of_ibm", HERE.parent / "StorageCluster/main.py")
ibm = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ibm)
LIMIT, PROXY = "mon_config_key_max_entry_size", "mgr/mgr/call_home_agent/proxy"
UNREACHED = {"CHA_ERROR_SENDING_REPORT": "Failed to send the last report"}


def licensed(objects, call_home="disabled"):
    objects["StorageCluster/ceph"]["spec"]["config"].update(license={"accept": True}, callHome=call_home)
    return objects


class Ibm(Case):
    def cluster(self, call_home="disabled", make=None, **faults):
        objects = licensed(given.small(given.platform()), call_home)
        return (make or self.hosts)(objects, functions=(ibm, main), licence=True, faults=faults)

    def test_validate(self):
        # Proves: CEPH-43
        for accept in True, False:
            objects = licensed(given.platform())
            objects["StorageCluster/ceph"]["spec"]["config"]["license"]["accept"] = accept
            del objects["StorageCluster/ceph"]["spec"]["nodes"][2]
            call = given.call_for("validate", objects)
            self.addCleanup(call._folder.cleanup)
            call.functions = [main.validate]
            ibm.validate(call)
            paths = [one["path"] for one in call.findings]
            # What `ceph` refuses is refused here too.
            self.assertIn("spec.nodes", paths)
            self.assertEqual(not accept, ("spec.config.license.accept", "ceph.invalid") in [
                (one["path"], one.get("code")) for one in call.findings])

    def test_without_call_home(self):
        # Proves: CEPH-43, CEPH-44
        hosts = self.cluster()
        hosts.create()
        found = hosts.read()
        self.assertEqual(("present", "", "disabled"), (
            found.name, found.reason, found.outputs["declared"]["StorageCluster.spec.config.callHome"]))
        options, words = hosts.cluster["arguments"], ("accept", "deny", LIMIT)
        self.assertEqual(["--automatically-accept-license", "--disable-ibm-call-home"], options[-2:])
        self.assertEqual([], [line for line in hosts.commands() if any(word in line for word in words)])
        source = (hosts.folder / "ceph-02/etc/yum.repos.d/ceph-cluster.repo").read_text()
        place = "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/"
        self.assertIn("baseurl=%s9/rhel9/x86_64/\ngpgkey=%sRPM-GPG-KEY-IBM-CEPH\n" % (place, place), source)
        # Somebody turns it on later. `read` tells what is, and not what the input says.
        hosts.cluster["modules"].append("call_home_agent")
        self.assertEqual("enabled", hosts.read().outputs["declared"]["StorageCluster.spec.config.callHome"])

    def test_a_licence_that_is_gone(self):
        # Proves: CEPH-200
        hosts = self.cluster()
        hosts.create()
        del hosts.cluster["keys"][LICENCE]
        found = hosts.read()
        self.assertEqual(("partial", "The cluster is not ready: Ceph has no acceptance of the licence."), (
            found.name, found.reason))

    def test_with_call_home(self):
        # Proves: CEPH-202, CEPH-203
        hosts = self.cluster("enabled", health=UNREACHED)
        hosts.create()
        found = hosts.read()
        self.assertEqual(("present", "", "enabled"), (
            found.name, found.reason, found.outputs["declared"]["StorageCluster.spec.config.callHome"]))
        self.assertNotIn("--disable-ibm-call-home", hosts.cluster["arguments"])
        self.assertEqual("http://proxy.example.com:3128", hosts.cluster["config"][PROXY])
        # The warning that waits for the word of the operator is gone.
        self.assertEqual({}, hosts.cluster["checks"])
        self.assertEqual([{"message": "Call Home does not reach IBM: Failed to send the last report"}],
                         hosts.calls[0].notes)
        hosts.world.faults["health"] = {**UNREACHED, "PG_DEGRADED": "Degraded data redundancy"}
        found = hosts.read()
        self.assertEqual("partial", found.name)
        self.assertNotIn("CHA_ERROR", found.reason)

    def test_what_the_bootstrap_did_not_do(self):
        # Proves: CEPH-44, CEPH-200, CEPH-201
        """The acceptance was not stored, and Call Home is on although nobody wants it."""
        hosts = self.cluster(**{"licence-lost": True, "call-home-on": True})
        hosts.create()
        self.assertEqual("present", hosts.read().name)
        commands = [line for line in hosts.commands() if "license" in line or "call" in line or LIMIT in line]
        first = next(number for number, line in enumerate(commands) if LIMIT in line)
        self.assertEqual([
            "ceph config set mon %s 1048576" % LIMIT,
            *["ceph tell mon.ceph-0%d config get %s --format json" % (number, LIMIT) for number in (1, 2, 3)],
            "ceph orch accept-license --image registry.example.com:5000/mirror/ceph/ceph:v20.2.1",
            # In the other order, the last command never ends.
            "ceph mgr module disable call_home_agent", "ceph orch deny call-home-enabled"], commands[first:])

    def test_a_licence_that_is_never_stored(self):
        # Proves: CEPH-200, CEPH-201
        cases = [("forgets orch accept-license", "Ceph did not store", True),
                 ("forgets config set mon", "The monitor `ceph-01` takes no entry as large", False)]

        def check(case):
            fault, reason, accepted = case
            hosts = self.cluster(**{"licence-lost": True, fault: True})
            message = self.fails("ceph.licence", hosts.create)
            asked = any("orch accept-license" in line for line in hosts.commands())
            return (reason, accepted, "partial"), (message[:len(reason)], asked, hosts.read().name)
        self.together(check, cases)


class ByHand(PageCase):
    def test_the_licence_and_call_home(self):
        # Proves: CEPH-44, CEPH-200, CEPH-201, CEPH-202, RUNBOOK-7, RUNBOOK-14
        """Without the page, the licence would not be stored, and Call Home would be on although nobody wants it."""
        cases = {"disabled": {"licence-lost": True, "call-home-on": True}, "enabled": {"licence-lost": True}}

        def check(call_home):
            hosts = Ibm.cluster(self, call_home, make=self.pages, **cases[call_home])
            failed = hosts.follow(times=2)
            found = hosts.read()
            return ([], "present", "", call_home, "enabled" if PROXY in hosts.cluster["config"] else "disabled"), (
                failed, found.name, found.reason, found.outputs["declared"]["StorageCluster.spec.config.callHome"],
                call_home)
        self.together(check, cases)

    def test_a_licence_that_is_gone(self):
        # Proves: CEPH-200, RUNBOOK-7
        hosts = Ibm.cluster(self, make=self.pages)
        self.assertEqual([], hosts.follow())
        hosts.book.values["CEPH_FSID"] = hosts.record["clusterID"]
        del hosts.cluster["keys"][LICENCE]
        self.assertIn("Ceph has not stored that you accept the licence", hosts.follow(-1, limit=1)[0][1])


if __name__ == "__main__":
    unittest.main()
