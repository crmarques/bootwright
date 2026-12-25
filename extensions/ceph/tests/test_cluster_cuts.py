"""The power goes before an effect of `create` or `remove`, on all hosts and the controller. Or only the controller
ends, and a unit still works on a member. Then all starts again.

The suite tries some of the effects. `BOOTWRIGHT_ALL_CUTS=1` cuts the power before each one and takes some minutes.
"""

import os
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, Hosts, differences  # noqa: E402


class Cuts(Case):
    def test_the_end_is_that_of_an_undisturbed_run(self):
        # Proves: BUILD-15, BUILD-16, CEPH-25, CEPH-66, CEPH-195, CEPH-196, CEPH-197
        gone = self.standing()
        whole, objects = self.whole["small", False], given.small(given.platform())
        gone.remove()

        def build(end, before):
            hosts = self.hosts(objects)
            end(hosts, hosts.create, before)
            fsid = hosts.record.get("clusterID")
            if "manager" in str(before) and not helpers(hosts):
                return "The bootstrap left nothing of its own."
            found = hosts.apply()
            if fsid not in (None, hosts.record["clusterID"]):
                return "It lost the FSID."
            return differences(whole.picture(), hosts.picture()) or found.reason or rest(hosts)

        def removal(end, before):
            hosts = self.standing()
            end(hosts, hosts.remove, before)
            found = hosts.read()
            if found.name not in ("present", "partial", "absent"):
                return found.reason
            hosts.remove()
            return differences(gone.picture(), hosts.picture()) or hosts.read().reason or rest(hosts)

        def helpers(hosts):
            """A container with a random name has a file with the key of the administrator, only in memory."""
            folders = [one["folders"][1:] for one in hosts.world.hosts["ceph-01"]["containers"] if not one["unit"]]
            return folders and all(one.startswith("/run/bootwright-work/private-") for one in folders[0])

        def rest(hosts):
            return " ".join(map(str, hosts.folder.glob("*/run/bootwright-work/*")))
        cases = [(build, Hosts.interrupt, before) for before in (
            "ceph-02: open /etc/bootwright", "ceph-02: dnf install", "bootstrap: manager", "config-key set owner",
            "ceph-02: osd on sdb")]
        cases += [(removal, Hosts.interrupt, before) for before in (
            "zap nvme0n1", "rm-cluster: files", "os.remove /etc/bootwright")]
        if os.environ.get("BOOTWRIGHT_ALL_CUTS"):
            cases = [(cut, Hosts.interrupt, number) for cut, hosts in ((build, whole), (removal, gone))
                     for number in range(1, len(hosts.effects()) + 1)]
        cases += [(build, Hosts.leave, "ceph-02: podman pull"), (build, Hosts.leave, "bootstrap: manager"),
                  (removal, Hosts.leave, "ceph-03: zap sdb")]
        self.together(lambda case: ("", case[0](*case[1:])), cases)


if __name__ == "__main__":
    unittest.main()
