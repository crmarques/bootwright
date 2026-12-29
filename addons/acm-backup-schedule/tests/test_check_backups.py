"""The check of the backups, on a pair of hubs: by the program, and by a person with the real `kubectl`.

Proves: CLUSTER-ADDONS-42, CLUSTER-ADDONS-44, ADDONS-44 (acm-backup-schedule), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import copy
import datetime
import pathlib
import re
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "extensions/openshift/tests"))
import fake_api  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import testing  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, program  # noqa: E402

main = program(HERE.parent / "programs/check-backups.py")
UNIT, SPACE = "AddonBinding/hub-backup-schedule on ClusterGroup/hubs", main.SPACE
KINDS = {main.HUB: [("backupschedules", "BackupSchedule", True)],
         main.VELERO: [("schedules", "Schedule", True), ("backups", "Backup", True)]}
# As the vendor names them. The program must want each one.
PARTS = ("acm-credentials-schedule", "acm-managed-clusters-schedule", "acm-resources-generic-schedule", "acm-resources-schedule",
         "acm-validation-policy-schedule")
GROUP = {"spec": {"clusterRefs": ["east", "west"], "primaryRef": "east"}}


def at(minutes):
    return (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%SZ")


class Hub(fake_api.Api):
    def schedule(self, phase="Enabled", said="all is well", name="acm"):
        return self.put({"apiVersion": main.HUB, "kind": "BackupSchedule", "metadata": {"name": name, "namespace": SPACE},
                         "spec": {}, "status": {"phase": phase, "lastMessage": said}})

    def parts(self, hub):
        self.put({"apiVersion": main.VELERO, "kind": "Schedule", "metadata": {"name": "a-schedule-of-others", "namespace": SPACE}, "spec": {}})
        for part in PARTS:
            self.put({"apiVersion": main.VELERO, "kind": "Schedule", "metadata": {"name": part, "namespace": SPACE, "labels": {
                "cluster.open-cluster-management.io/backup-schedule-name": "acm", main.MADE_BY: hub}}, "spec": {}})

    def backup(self, part, hub="id-of-east", minutes=-10, phase="Completed", **status):
        # Only the last part ends soon after the next one is due. An object that came from the bucket is new, its backup is not.
        lives = 65 if part == PARTS[-1] else 7200
        one = self.put({"apiVersion": main.VELERO, "kind": "Backup", "metadata": {
            "name": "%s-%s-%d" % (part, hub, -minutes), "namespace": SPACE, "labels": {main.PART: part, main.MADE_BY: hub}},
            "spec": {}, "status": dict({"phase": phase, "startTimestamp": at(minutes), "expiration": at(minutes + lives)}, **status)})
        one["metadata"]["creationTimestamp"] = at(0)
        return one

    def backups(self, **more):
        return [self.backup(part, **more) for part in PARTS]


class Backups(unittest.TestCase):
    def setUp(self):
        folders = [tempfile.TemporaryDirectory() for _ in range(2)]
        self.east, self.west = (Hub(one.name, *certificate(one.name), copy.deepcopy(KINDS)) for one in folders)
        for hub, folder in zip((self.east, self.west), folders):
            self.addCleanup(folder.cleanup)
            self.addCleanup(hub.server.stop)
        self.hubs, self.group = {"east": self.east, "west": self.west}, copy.deepcopy(GROUP)
        self.east.schedule()
        self.east.parts("id-of-east")

    def both(self, **more):
        """The backups as they are after a minute: Velero shows on each hub what is in the bucket."""
        for hub in (self.east, self.west):
            hub.backups(**more)

    def inputs(self, login):
        return {"target": "ClusterGroup/hubs", "values": {}, "cluster": {"kubeconfig": login(self.group["spec"]["primaryRef"])},
                "clusters": {"KubernetesCluster/" + name: {"kubeconfig": login(name)} for name in self.hubs}}

    def call(self, operation, limit=0):
        return FakeCall(operation, UNIT, inputs=self.inputs(lambda name: self.hubs[name].kubeconfig), limit=limit,
                        objects={"ClusterGroup/hubs": self.group}, tools={"kubectl": fake_api.REAL})

    def book(self, limit=60):
        usual, main.LIMIT = main.LIMIT, limit
        self.addCleanup(setattr, main, "LIMIT", usual)
        logins = {name: {"kubeconfig": pathlib.Path(hub.kubeconfig).read_text()} for name, hub in self.hubs.items()}
        book = testing.Runbook()
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, UNIT, secrets=logins, objects={"ClusterGroup/hubs": self.group},
                     inputs=self.inputs(lambda name: "${%s_FILE}" % name.upper()))
        return book

    def good(self):
        main.program(self.call("program", limit=60))
        self.assertEqual("present", main.read(self.call("read")).name)
        self.assertEqual([], self.book().follow())

    def bad(self, text, by_hand, final=False):
        """`final`: the program ends at once. Else it would wait, and here its time is over."""
        with self.assertRaises(Failure) as raised:
            main.program(self.call("program", limit=60 if final else 0))
        self.assertEqual("addons.not-ready" if final else "calls.time-limit", raised.exception.code)
        self.assertIn(text, raised.exception.message)
        answer = main.read(self.call("read"))
        self.assertEqual("partial", answer.name)
        self.assertIn(text, answer.reason)
        [(_, printed)] = self.book(60 if final else 0).follow()
        self.assertIn(by_hand, printed)
        self.assertEqual(not final, "did not succeed in 0 seconds" in printed)

    def test_whole(self):
        self.both()
        self.good()
        main.remove(self.call("remove"))

    def test_an_old_one_does_not_count(self):
        # Backups of the hub that was active before, and an older one of this hub that failed.
        self.both(hub="id-of-west", minutes=-5, phase="Failed")
        self.both(minutes=-70, phase="PartiallyFailed")
        self.bad("is `PartiallyFailed`", "is PartiallyFailed", final=True)
        self.both(minutes=-15, phase="Deleting")
        self.bad("is `PartiallyFailed`", "is PartiallyFailed", final=True)
        # Somebody repaired the cause, and the next one works.
        self.both(minutes=-1, phase="InProgress")
        self.bad("is `PartiallyFailed`", "is PartiallyFailed")
        self.both()
        self.good()

    def test_refused(self):
        self.both()
        self.east.backup(PARTS[3], minutes=-1, phase="FailedValidation", validationErrors=["no such location"])
        self.bad("is `FailedValidation`: no such location", "is FailedValidation", final=True)

    def test_every_part(self):
        for part in PARTS:
            self.bad("there is no backup of `%s` that has ended" % part, "There is no backup of %s that has ended" % part)
            self.east.backup(part)

    def test_the_page_waits_as_long(self):
        minutes = re.search(r"path: check-backups.py\n      timeout: (\d+)m", (HERE.parent / "addon.yaml").read_text())[1]
        self.assertEqual(int(minutes) * 60, main.LIMIT)

    def test_not_yet(self):
        for phase, said in (("FailedValidation", "Backup storage location is not available."), ("Unknown", "Velero is silent.")):
            self.east.schedule(phase, said)
            self.bad(said, said)
        self.east.schedule(None)
        self.bad("ACM has not looked at BackupSchedule/acm yet", "ACM has not looked at BackupSchedule/acm yet")
        self.east.schedule("New")
        self.both(minutes=-90)
        self.east.backups()
        # The other hub does not list a newer one of the hub that was active before, and nobody needs that one.
        self.east.backups(hub="id-of-west", minutes=-5)
        self.bad("`west` does not see Backup/acm-credentials-schedule", "west does not see acm-credentials-schedule")
        for part in PARTS[:-1]:
            self.west.backup(part)
        self.bad("`west` does not see Backup/acm-validation-policy-schedule", "west does not see acm-validation-policy-schedule")
        self.both()
        self.good()
        for one in list(self.east.objects.values()):
            if one["kind"] == "Schedule":
                self.east.drop(one)
        self.bad("there is no Schedule of Velero yet", "There is no Schedule of Velero yet")

    def test_overdue(self):
        self.both(minutes=-120)
        self.bad("the next backup is overdue", "The next backup is overdue")

    def test_nobody_makes_one(self):
        self.both()
        for phase in main.QUIET:
            self.east.schedule(phase, "acm-1 is of another hub")
            self.bad("is `%s` and makes no backup: acm-1 is of another hub" % phase, "The schedule is %s: acm-1" % phase, final=True)

    def test_two_make_them(self):
        self.both()
        self.west.schedule("BackupCollision", name="left-over")
        self.good()
        self.west.schedule("Enabled", name="left-over")
        self.bad("`west` has BackupSchedule/left-over", "west makes backups too", final=True)
        # One without a state is new.
        self.west.schedule(None, name="left-over")
        self.bad("`west` has BackupSchedule/left-over", "west makes backups too", final=True)

    def test_after_the_other_hub_took_over(self):
        self.both(hub="id-of-east")
        self.group["spec"]["primaryRef"] = "west"
        self.west.schedule()
        self.west.parts("id-of-west")
        self.hubs = {"west": self.west}  # the old one is lost, and is not in the call
        with self.assertRaises(Failure) as raised:
            main.program(self.call("program"))
        self.assertIn("no backup of `acm-credentials-schedule`", raised.exception.message)
        self.west.backups(hub="id-of-west", minutes=-2)
        self.assertEqual("present", main.read(self.call("read")).name)

    def test_one_hub_alone(self):
        self.east.backups()
        inputs = {"target": "KubernetesCluster/east", "clusters": {"KubernetesCluster/east": {"kubeconfig": self.east.kubeconfig}}}
        self.assertEqual("present", main.read(FakeCall("read", UNIT, inputs=inputs, tools={"kubectl": fake_api.REAL})).name)

    def test_nothing_there(self):
        self.east.drop(self.east.find(main.HUB, "BackupSchedule", "acm", SPACE))
        self.assertEqual("absent", main.read(self.call("read")).name)

    def test_a_hub_that_does_not_answer_proves_nothing(self):
        self.both()
        self.west.server.stop()
        with self.assertRaises(Failure) as raised:
            main.read(self.call("read"))
        self.assertEqual("safety.unknown", raised.exception.code)


if __name__ == "__main__":
    unittest.main()
