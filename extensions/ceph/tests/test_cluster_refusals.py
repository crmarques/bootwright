"""A build in which Ceph refuses something, also with the exit code 0, or in which a part of it never starts."""

import pathlib
import sys
import types
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, Hosts  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from StorageCluster import main  # noqa: E402
from lib import shell, signon, waiting  # noqa: E402

FAILED = "Module 'cephadm' has failed: [digital envelope routines] unsupported"
ENDS = "cephadm failed, so this cannot become true: %s. Last seen: %s. The manager says: %s."
OTHER = "0a0a0a0a-0000-4000-8000-0b0b0b0b0b0b"
FIRST, SECOND, THIRD = (given.fqdn(number) for number in (1, 2, 3))


class Refusals(Case):
    def test_each_step(self):
        # Proves: CEPH-32, CEPH-40, CEPH-185, CEPH-189
        steps = {"Starts the first monitor": main.bootstrap,
                 "Sets the owner mark": lambda call, ceph, fsid: main.configure(call, ceph),
                 "Adds the hosts": lambda call, ceph, fsid: main.add_hosts(call, ceph),
                 "Starts the OSDs": main.add_osds,
                 "Starts the other services": lambda call, ceph, fsid: main.start_services(call, ceph),
                 "Turns the sign-on on": signon.enable}
        failed = {"health": {"MGR_MODULE_ERROR": FAILED}}
        # The step, the fault, the code, a part of the message, and what Ceph says when it is no usual refusal.
        cases = [
            ("Starts the first monitor", "other-fsid", "ceph.bootstrap", "has the FSID `%s` and not" % OTHER, OTHER),
            ("Starts the first monitor", "no-orchestrator", "ceph.bootstrap",
             "Not true: the orchestrator is available"),
            ("Sets the owner mark", "refuses config-key set", "ceph.command",
             "Ceph refused `ceph config-key set owner/"),
            ("Sets the owner mark", "refuses dashboard ac-user", "ceph.command",
             "Ceph refused `ceph dashboard ac-user-set-password admin -i -` with exit code 22."),
            ("Sets the owner mark", "forgets config set mgr mgr/cephadm/host_check", "ceph.command",
             "Ceph did not keep the setting `mgr/cephadm/host_check_interval`"),
            ("Adds the hosts", "not-taken mgr", "ceph.command", "Ceph did not take `mgr` (placement.label): Error"),
            # It takes none of those that follow either.
            ("Adds the hosts", "not-taken " + THIRD, "ceph.command",
             "Ceph did not take `%s`, `mon` (placement.label), `mgr` (placement.label): "
             "Error EINVAL: the document of %s is wrong" % (THIRD, THIRD)),
            ("Adds the hosts", "no-login@ceph-02", "ceph.command", "Failed to connect to %s (192.0.2.12)" % SECOND),
            ("Adds the hosts", "stands mon", "ceph.not-ready", "Last seen: 1 of 3 monitors are in the quorum"),
            ("Adds the hosts", {"stands mon": True, **failed}, "ceph.not-ready", ENDS % (
                "every host is online and every monitor votes", "1 of 3 monitors are in the quorum", FAILED)),
            ("Starts the OSDs", "not-taken osd.data-2", "ceph.command", "Ceph did not take `osd.data-2`"),
            ("Starts the OSDs", "stands osd.data-2", "ceph.not-ready", "Last seen: 3 of 4 OSDs are up and in."),
            ("Starts the OSDs", "cannot-make osd.data-2", "ceph.not-ready",
             "Last seen: 3 of 4 OSDs are up and in; Failed to apply 1 service(s): osd.data-2 (`cephadm shell -- "
             "ceph health detail` on an administration host says why)."),
            ("Starts the other services", "stands mgmt-gateway", "ceph.not-ready",
             "Last seen: `mgmt-gateway` runs 0 of 3 daemons"),
            ("Starts the other services", "refuses orch apply", "ceph.command",
             "Error EINVAL: bad ssl_key", "bad ssl_key"),
            ("Starts the other services", {"stands mgmt-gateway": True, **failed}, "ceph.not-ready", ENDS % (
                "every service runs", "`mgmt-gateway` runs 0 of 3 daemons", FAILED)),
            ("Turns the sign-on on", {"stands oauth2-proxy": True, **failed}, "ceph.not-ready", ENDS % (
                "the program for the sign-on runs", "`oauth2-proxy` runs 0 of 3 daemons", FAILED)),
            ("Turns the sign-on on", {"gateway-stands": True, **failed}, "ceph.not-ready",
             "cephadm failed, so this cannot become true: nobody can go around the sign-on. Last seen: `%s`" % FIRST)]
        whole, before = self.hosts(given.signed_on(given.small(given.platform()))), {}

        def keep_copy(text):
            before.update({name: Hosts(self.addCleanup, whole.objects, source=whole) for name in steps
                           if text.startswith(name)})
            if "the cluster is healthy" in text:
                whole.world.faults["health"].update(failed["health"])
        whole.world.faults["health"] = {"TELEMETRY_CHANGED": "Telemetry requires re-opt-in"}
        message = self.fails("ceph.not-ready", whole.create, keep_copy)

        with self.subTest("the end waits for the health"):
            self.assertEqual(ENDS % ("the cluster is healthy", "MGR_MODULE_ERROR: %s; TELEMETRY_CHANGED: Telemetry "
                                     "requires re-opt-in" % FAILED, FAILED), message)
            # The operator repairs it, and the next `apply` takes the cluster as done.
            whole.world.faults.clear()
            done = whole.effects()
            self.assertEqual(("present", done), (whole.apply().name, whole.effects()))

        def check(case):
            step, fault, code, reason, *said = case
            hosts = self.hosts(whole.objects, source=before[step])
            hosts.world.faults.update(fault if isinstance(fault, dict) else {fault: said[0] if said else True})
            call, fsid = hosts.call("create", hosts.record), hosts.record["clusterID"]
            call.vendor = main.COMMUNITY
            message = self.fails(code, steps[step], call, shell.Shell(call, fsid), fsid)
            return reason, reason if reason in message else message
        self.together(check, cases)

    def test_a_manager_that_failed(self):
        # Proves: CEPH-40
        """Nobody waits for it. But after one look, the next manager can be there. And when only another module
        failed, cephadm works on."""
        call = self.hosts().call("create", {})
        other, many = "Module 'devicehealth' has failed: disk I/O error", "2 mgr modules have failed"

        def looks(*texts):
            """How often it looks, and why it ends. The health says these texts, and then nothing is missing."""
            left = [{"MGR_MODULE_ERROR": text} if text else {} for text in texts]
            ceph = types.SimpleNamespace(health=lambda: left.pop(0))
            try:
                waiting.wait_for(call, "every service runs", lambda: ["`grafana` runs 0 of 1 daemons"] * bool(left),
                                 limit=60, code="ceph.sign-on", ceph=ceph)
            except Failure as failure:
                return len(texts) - len(left), failure.code, failure.message
            return len(texts) - len(left)
        for text in FAILED, many:
            self.assertEqual((2, "ceph.not-ready", ENDS % (
                "every service runs", "`grafana` runs 0 of 1 daemons", text)), looks(text, text, ""))
        self.assertEqual((4, 3), (looks(FAILED, "", FAILED, ""), looks(other, other, other)))

    def test_a_failed_bootstrap(self):
        # Proves: CEPH-25
        """What it left is found again by the FSID that was saved before."""
        hosts = self.hosts()
        hosts.world.faults["bootstrap-fails"] = True
        message = self.fails("ceph.bootstrap", hosts.create)
        self.assertEqual("`%s`: `cephadm bootstrap` ended with exit code 1. "
                         "Read `/var/log/ceph/cephadm.log` there." % FIRST, message)
        self.assertEqual("partial", hosts.read().name)
        hosts.remove()
        self.assertEqual("absent", hosts.read().name)


if __name__ == "__main__":
    unittest.main()
