"""A build in which Ceph refuses something, also with the exit code 0, or in which a part of it never starts."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, Hosts  # noqa: E402

from StorageCluster import main  # noqa: E402
from lib import shell  # noqa: E402

OTHER = "0a0a0a0a-0000-4000-8000-0b0b0b0b0b0b"
FIRST, SECOND, THIRD = (given.fqdn(number) for number in (1, 2, 3))


class Refusals(Case):
    def test_each_step(self):
        # Proves: CEPH-32, CEPH-40, CEPH-185, CEPH-189
        steps = {"Starts the first monitor": main.bootstrap,
                 "Sets the owner mark": lambda call, ceph, fsid: main.configure(call, ceph),
                 "Adds the hosts": lambda call, ceph, fsid: main.add_hosts(call, ceph),
                 "Starts the OSDs": main.add_osds,
                 "Starts the other services": lambda call, ceph, fsid: main.start_services(call, ceph)}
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
            ("Starts the OSDs", "not-taken osd.data-2", "ceph.command", "Ceph did not take `osd.data-2`"),
            ("Starts the OSDs", "stands osd.data-2", "ceph.not-ready", "Last seen: 3 of 4 OSDs are up and in."),
            ("Starts the OSDs", "cannot-make osd.data-2", "ceph.not-ready",
             "Last seen: 3 of 4 OSDs are up and in; Failed to apply 1 service(s): osd.data-2."),
            ("Starts the other services", "stands mgmt-gateway", "ceph.not-ready",
             "Last seen: `mgmt-gateway` runs 0 of 3 daemons"),
            ("Starts the other services", "refuses orch apply", "ceph.command",
             "Error EINVAL: bad ssl_key", "bad ssl_key")]
        whole, before = self.hosts(), {}

        def keep_copy(text):
            before.update({name: Hosts(self.addCleanup, whole.objects, source=whole) for name in steps
                           if text.startswith(name)})
        whole.world.faults["health"] = {"TELEMETRY_CHANGED": "Telemetry requires re-opt-in"}
        message = self.fails("ceph.not-ready", whole.create, keep_copy)

        with self.subTest("the end waits for the health"):
            self.assertIn("Last seen: TELEMETRY_CHANGED: Telemetry requires re-opt-in", message)
            # The operator repairs it, and the next `apply` takes the cluster as done.
            whole.world.faults.clear()
            done = whole.effects()
            self.assertEqual(("present", done), (whole.apply().name, whole.effects()))

        def check(case):
            step, fault, code, reason, *said = case
            hosts = self.hosts(whole.objects, source=before[step])
            hosts.world.faults[fault] = said[0] if said else True
            call, fsid = hosts.call("create", hosts.record), hosts.record["clusterID"]
            call.vendor = main.COMMUNITY
            message = self.fails(code, steps[step], call, shell.Shell(call, fsid), fsid)
            return reason, reason if reason in message else message
        self.together(check, cases)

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
