"""Commands of Ceph through `cephadm shell`: which host is asked, what a refusal says, and what no answer means."""

import json
import pathlib
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case  # noqa: E402
from cluster_fake import SECRETS  # noqa: E402

from bootwright import ssh  # noqa: E402
from bootwright.call import Failure, NoAnswer  # noqa: E402
from lib import shell  # noqa: E402

FSID = ("ceph", "fsid")
CONF, KEY = "etc/ceph/ceph.conf", "etc/ceph/ceph.client.admin.keyring"


def two_admins(objects):
    objects["StorageCluster/ceph"]["spec"]["nodes"][2]["labels"].append("_admin")
    return given.small(objects)


class Shell(Case):
    def cluster(self, **faults):
        """A cluster that stands, and its shell."""
        hosts = self.standing(two_admins)
        hosts.world.faults.update(faults)
        return hosts, shell.Shell(hosts.call("create", hosts.record), hosts.record["clusterID"])

    def test_the_first_host_that_answers(self):
        # Proves: SAFETY-3, CEPH-RESOURCES-98
        hosts, ceph = self.cluster()
        (hosts.folder / "ceph-01/off").touch()
        self.assertEqual(hosts.record["clusterID"] + "\n", ceph.run(*FSID).out)
        self.assertEqual("ceph-03", ceph.host.name)
        (hosts.folder / "ceph-03/off").touch()
        with self.assertRaises(ssh.NotConnected) as raised:
            ceph.run(*FSID)
        self.assertEqual("safety.unknown", raised.exception.code)
        self.assertRegex(raised.exception.message, "ceph-01 does not answer .* ceph-03 does not answer ")

    def without_label(self, hosts, number, *gone):
        """`_admin` goes, and then cephadm takes the key. The configuration stays."""
        with hosts.world:
            hosts.cluster["hosts"][given.fqdn(number)]["labels"].remove("_admin")
            for file in gone or (KEY,):
                (hosts.folder / ("ceph-%02d" % number) / file).unlink()

    def test_a_host_without_the_login_of_the_cluster(self):
        """One that was installed again answers too, and also one that lost its label."""
        # Proves: CEPH-RESOURCES-98
        for gone, code in ((KEY,), 13), (("bin/cephadm", CONF, KEY), 127):
            with self.subTest(gone):
                hosts, ceph = self.cluster()
                self.without_label(hosts, 1, *gone)
                self.assertEqual(hosts.record["clusterID"] + "\n", ceph.run(*FSID).out)
                self.assertEqual("ceph-03", ceph.host.name)
                # Nobody else answers. So what this one says counts.
                (hosts.folder / "ceph-03/off").touch()
                with self.assertRaises(shell.Refused) as raised:
                    ceph.run(*FSID)
                self.assertEqual(code, raised.exception.exit)
        with self.subTest("the other one still finds a monitor, and that one lives"):
            hosts, ceph = self.cluster()
            self.without_label(hosts, 1, "bin/cephadm", CONF, KEY)
            self.without_label(hosts, 3)
            with self.assertRaises(shell.Refused) as raised:
                ceph.run(*FSID)
            self.assertEqual((13, "ceph-03"), (raised.exception.exit, ceph.host.name))

    def test_a_command_starts_only_once(self):
        """Its host goes away right after it. Nobody knows how far it came, so no other host gets it."""
        # Proves: CEPH-RESOURCES-98, SAFETY-3
        real = ssh.Host.run

        def lost(result):
            raise ssh.Lost("The connection broke.")
        for ends in lost, lambda result: result._replace(code=124), lambda result: result._replace(code=137):
            for command in ("config", "set", "mgr", "mgr/dashboard/ssl", "false"), ("orch", "host", "label", "add", given.SECOND, "web"):
                hosts, ceph = self.cluster()

                def goes(host, *arguments, **options):
                    result = real(host, *arguments, **options)
                    (hosts.folder / host.name / "off").touch()
                    return ends(result)
                with self.subTest(command=command), mock.patch.object(ssh.Host, "run", goes), self.assertRaises(NoAnswer):
                    ceph.run("ceph", *command)
                self.assertEqual([" ".join(command)], [line[5:] for line in hosts.commands() if line.split()[1] == command[0]])
                # The next command is another one.
                self.assertEqual(hosts.record["clusterID"] + "\n", ceph.run(*FSID).out)
                self.assertEqual("ceph-03", ceph.host.name)

    def test_no_answer_is_no_refusal(self):
        # Proves: SAFETY-3
        hosts, ceph = self.cluster(
            **{"hangs fsid": True, "hangs osd dump": "at the end", "hangs config-key ls": True})
        with self.assertRaisesRegex(NoAnswer, "Ceph gave no answer to `ceph fsid` within 120 seconds"):
            ceph.run(*FSID)
        with self.assertRaisesRegex(NoAnswer, "Ceph gave no usable answer to `ceph config-key ls"):
            ceph.json("ceph", "config-key", "ls")
        # A client that printed everything and then hangs has answered.
        self.assertEqual(4, len(ceph.json("ceph", "osd", "dump")["osds"]))
        # The monitors answer after 30 seconds. The client itself gives up before, and the next one gets the answer.
        hosts.world.faults["silent"] = 30
        with self.assertRaisesRegex(NoAnswer, "no usable answer to `ceph --connect-timeout 20 config-key dump"):
            ceph.owners(reach=20)
        self.assertEqual(["owner/StorageCluster/ceph"], list(ceph.owners(reach=20)))

    def test_a_host_that_lost_the_image(self):
        """Podman pulls it again, and an image is too large for the memory, where `TMPDIR` is."""
        # Proves: CEPH-41
        hosts, ceph = self.cluster()
        with hosts.world:
            hosts.world.state["login"], hosts.world.hosts["ceph-01"]["images"] = None, {}
        self.assertEqual(hosts.record["clusterID"] + "\n", ceph.run(*FSID).out)
        self.assertEqual("ceph-01", ceph.host.name)

    def test_a_manager_that_starts_again(self):
        hosts, ceph = self.cluster(
            **{"refuses orch ls": "no such service", "refuses config-key dump": "no such key"})
        with hosts.world:
            hosts.cluster["restarting"] = 9
        self.assertEqual(3, len(ceph.json("ceph", "orch", "host", "ls")))
        asked = len([line for line in hosts.commands() if line.startswith("ceph orch host ls")])
        self.assertGreater(asked, 1)
        # A refusal of a manager that stands is a refusal. One of a monitor counts at once.
        self.assertIn("no such service", self.fails("ceph.command", ceph.json, "ceph", "orch", "ls"))
        self.assertIn("no such key", self.fails("ceph.command", ceph.owners))
        self.assertEqual(1, len([line for line in hosts.commands() if line.startswith("ceph config-key dump")]))

    def test_the_exit_code_of_a_refusal(self):
        """Also with a number among the arguments."""
        _, ceph = self.cluster(**{"refuses osd pool set": True})
        with self.assertRaises(shell.Refused) as raised:
            ceph.run("ceph", "osd", "pool", "set", "fast", "size", 3)
        self.assertEqual((22, "ceph.command"), (raised.exception.exit, raised.exception.code))
        self.assertIn("Ceph refused `ceph osd pool set fast size 3` with exit code 22: Error", str(raised.exception))

    def test_the_order_in_a_list_says_nothing(self):
        # Proves: CEPH-185
        wanted = {"spec": {"files": [{"path": "a", "text": "b"}, {"path": "c", "text": "d"}], "more": []}}
        self.assertEqual([], shell.differences(wanted, {"spec": {"files": [
            {"text": "d", "path": "c"}, {"text": "b", "path": "a"}]}}))
        self.assertEqual(["spec.files"], shell.differences(wanted, {"spec": {"files": [{"path": "a", "text": "b"}]}}))

    def test_an_answer_with_secrets_of_others_is_not_shown(self):
        # Proves: CEPH-198, SECRETS-1
        hosts, ceph = self.cluster()
        start = len(sys.stderr.getvalue())
        self.assertEqual({"mon": (3, 3), "mgr": (3, 3)}, {
            name: found for name, found in ceph.running().items() if name in ("mon", "mgr")})
        self.assertEqual([], ceph.short(["mgmt-gateway"]))
        self.assertEqual(SECRETS["sts"], ceph.options()["rgw_sts_key"])
        self.assertEqual(given.text("tls.key"), ceph.services()["mgmt-gateway"]["spec"]["ssl_key"])
        # A client can print its answer and then fail.
        for command in "orch ls", "config dump":
            hosts.world.faults["refuses " + command] = given.text("tls.key") + SECRETS["sts"]
        messages = [self.fails("ceph.command", ask) for ask in (ceph.running, ceph.services, ceph.options)]
        self.assertEqual({"with exit code 22."}, {text.split("` ")[1] for text in messages})
        shown = sys.stderr.getvalue()[start:]
        self.assertIn("ceph orch ls", shown)
        values = [SECRETS["sts"], *given.text("tls.key").splitlines()[1:-1]]
        self.assertEqual([], [value for value in values if value in shown])

    def test_no_message_holds_a_secret(self):
        # Proves: SECRETS-1
        key = given.text("tls.key")
        hosts, ceph = self.cluster(
            **{"refuses orch apply": "cannot read:\n" + key, "refuses dashboard": given.PASSWORDS["admin"]})
        document = {"service_type": "mgmt-gateway", "placement": {"label": "web"}, "spec": {"ssl_key": key}}
        with self.assertRaises(Failure) as raised:
            ceph.apply([document])
        # The core replaces a value that arrives as it is (CALLS-14). So no line of it is cut or joined here.
        self.assertIn("Error EINVAL: cannot read:\n" + key, raised.exception.detail)
        self.assertEqual("Ceph did not take the documents: Error EINVAL: cannot read:", raised.exception.message)
        message = self.fails("ceph.command", lambda: ceph.run(
            "ceph", "dashboard", "ac-user-set-password", "admin", "-i", "-", input=given.PASSWORDS["admin"],
            secret=True))
        self.assertIn("exit code 22", message)
        shown = message + sys.stderr.getvalue()
        self.assertEqual([], [line for line in [given.PASSWORDS["admin"], *key.splitlines()[1:-1]] if line in shown])


if __name__ == "__main__":
    unittest.main()
