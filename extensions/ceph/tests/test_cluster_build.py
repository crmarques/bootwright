"""The good way with every service: the build, what it leaves on a member, where the secrets are, and the removal."""

import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case  # noqa: E402
from cluster_fake import SECRETS  # noqa: E402

OTHERS = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOfSomebodyElseExampleKeyOfSom other@example.com\n"


class Build(Case):
    def test_from_nothing_to_nothing(self):
        # Proves: CEPH-29, CEPH-30, CEPH-32, CEPH-33, CEPH-39, CEPH-41, CEPH-42, CEPH-45, CEPH-47, CEPH-168, CEPH-179
        # Proves: CEPH-180, CEPH-182, CEPH-188, CEPH-189, CEPH-191, CEPH-193, CEPH-196, CEPH-197, CEPH-198, CEPH-204
        # Proves: CEPH-207, SECRETS-7
        objects = given.platform()
        hosts = self.hosts(objects)
        # One member has the account already, with the key of somebody else.
        accounts = "root:x:0:0::/root:/bin/bash\nceph-admin:x:0:0::/home/ceph-admin:/bin/bash\n"
        self.write(hosts, "ceph-02/etc/passwd", accounts)
        self.write(hosts, "ceph-02/home/ceph-admin/.ssh/authorized_keys", OTHERS)
        self.write(hosts, "ceph-03/etc/containers/containers.conf.d/10-site.conf", "[containers]\n")
        self.write(hosts, "ceph-01/var/log/ceph/cephadm.log", "of an earlier cluster\n")
        before = hosts.picture()
        self.assertEqual("absent", hosts.read().name)
        hosts.create()
        found = hosts.read()
        self.assertEqual(("present", "", given.declared(objects)),
                         (found.name, found.reason, found.outputs.get("declared")))

        with self.subTest("record"):
            self.assertEqual({"clusterID", "disks"}, set(hosts.record))
            disks = [{"machine": "ceph-%02d" % number, **given.disk(number, letter)}
                     for number, letter in ((1, "b"), (1, "c"), (2, "b"), (3, "b"))]
            self.assertEqual(disks, [{**one, "onInstall": "requireBlank"} for one in hosts.record["disks"]])
        self.bootstrap(hosts)
        self.member(hosts)
        self.services(hosts)
        self.secrets(hosts)
        self.changed(hosts)

        hosts.remove()
        self.assertEqual("absent", hosts.read().name)
        with self.subTest("a short container logs nothing"):
            self.assertEqual([], list(hosts.folder.glob("*/var/log/*")))
        with self.subTest("each command names the cluster"):
            lines = hosts.said("cephadm")
            self.assertGreater(len(lines), 50)
            self.assertEqual([], [line for line in lines if hosts.record["clusterID"] not in line])
        with self.subTest("rest"):
            self.write(hosts, "ceph-02/home/ceph-admin/.ssh/authorized_keys", OTHERS)
            rest = json.loads("\n".join(hosts.picture()))
            for name, one in json.loads("\n".join(before)).items():
                if name.endswith("/etc/passwd"):
                    one += "" if "ceph-admin" in one else "ceph-admin:x:0:0::/home/ceph-admin:/bin/bash\n"
                elif isinstance(one, dict):
                    one.update({key: rest[name][key] for key in ("images", "packages")})
                self.assertEqual(one, rest.pop(name), name)
            # The accounts stay, without the key.
            self.assertEqual({"ceph-%s/home/ceph-admin/.ssh/authorized_keys" % number: "" for number in ("01", "03")},
                             rest)

    def changed(self, hosts):
        """What others changed since then. `read` tells what is there, and not what the input says (CEPH-193)."""
        image = "registry.example.com:5000/other/grafana:v2"
        with hosts.world:
            hosts.cluster["hosts"]["extra.example.com"] = {"addr": "192.0.2.99", "labels": ["web"]}
            hosts.cluster["specs"]["prometheus"]["spec"]["retention_time"] = "60d"
            hosts.cluster["config"]["mgr/mgr/cephadm/container_image_grafana"] = image
        found = {name.split(".")[-1]: value for name, value in hosts.read().outputs["declared"].items()}
        with self.subTest("changes"):
            self.assertEqual({"machineRef": "extra.example.com", "labels": ["web"]}, found["nodes"][3])
            self.assertIn({"retention_time": "60d"}, [one.get("spec") for one in found["services"]])
            self.assertEqual(image, found["auxiliaryImages"]["grafana"])
        with hosts.world:
            del hosts.cluster["hosts"]["extra.example.com"]  # a removal would refuse it (CEPH-66)

    def write(self, hosts, path, text):
        (hosts.folder / path).parent.mkdir(parents=True, exist_ok=True)
        (hosts.folder / path).write_text(text)

    def bootstrap(self, hosts):
        cluster = hosts.cluster
        work = cluster["arguments"][cluster["arguments"].index("--config") + 1][:-len("ceph.conf")]
        with self.subTest("bootstrap"):
            self.assertRegex(work, "^/run/bootwright-work/private-")
            self.assertEqual([
                "--fsid", hosts.record["clusterID"], "--mon-ip", "192.0.2.11", "--allow-fqdn-hostname",
                "--cluster-network", "203.0.113.0/24", "--ssh-user", "ceph-admin", "--ssh-private-key", work + "key",
                "--ssh-public-key", work + "key.pub", "--config", work + "ceph.conf", "--initial-dashboard-user",
                "admin", "--dashboard-password-noupdate", "--skip-pull", "--skip-monitoring-stack",
                "--no-cleanup-on-failure"], cluster["arguments"])
            self.assertIn("public_network = 192.0.2.0/24\n", cluster["minimal"])
            changes = [line for line in hosts.commands() if not line.startswith(("ceph fsid", "ceph orch status"))]
            self.assertEqual("ceph config-key set owner/StorageCluster/ceph " + given.MARK, changes[0])
            self.assertEqual({"admin": given.PASSWORDS["admin"]}, cluster["users"])

    def member(self, hosts):
        """The files on a member that Bootwright put there."""
        with self.subTest("member"):
            tree = hosts.folder / "ceph-01/etc"
            self.assertEqual(
                "[ceph-cluster]\nname=Ceph\nbaseurl=https://download.ceph.com/rpm-20.2.1/el9/noarch\n"
                "gpgkey=https://download.ceph.com/keys/release.asc\ngpgcheck=1\nenabled=1\n"
                "proxy=http://proxy.example.com:3128\n", (tree / "yum.repos.d/ceph-cluster.repo").read_text())
            podman = (tree / "containers/containers.conf.d/90-ceph-cluster.conf").read_text()
            self.assertIn('[containers]\nhttp_proxy = false\nlog_driver = "none"\n\n[engine]\n', podman)
            self.assertIn('"HTTPS_PROXY=http://proxy.example.com:3128"', podman)
            self.assertIn(",%s,%s,192.0.2.0/24,203.0.113.0/24" % (given.fqdn(2), given.fqdn(3)), podman)
            trust = tree / "containers/certs.d/registry.example.com:5000/ceph-cluster.crt"
            self.assertEqual(given.text("ca.crt"), trust.read_text())
            keys = (hosts.folder / "ceph-02/home/ceph-admin/.ssh/authorized_keys").read_text().splitlines()
            self.assertEqual([OTHERS.strip(), " ".join(given.text("cluster.pub").split()[:2] + [given.MARK])], keys)
            for name, host in hosts.world.hosts.items():
                self.assertEqual(["ANY", "HOST", 'rule protocol value="vrrp" accept',
                                  'rule port port="29443" protocol="tcp" accept'], host["firewall"], name)
                self.assertEqual(set(given.images(hosts.objects)), set(host["images"]), name)
                log = hosts.folder / name / "var/log/ceph/cephadm.log"
                self.assertEqual([0o750, 0o600], [path.stat().st_mode & 0o777 for path in (log.parent, log)], name)
                self.assertEqual([log.parent], list(log.parent.parent.iterdir()), name)
            log = hosts.folder / "ceph-01/var/log/ceph/cephadm.log"
            self.assertEqual("of an earlier cluster", log.read_text().splitlines()[0])

    def services(self, hosts):
        with self.subTest("services"):
            first, *others = hosts.cluster["applied"]
            self.assertEqual(["host"] * 3 + ["mon", "mgr"], [one["service_type"] for one in first])
            self.assertEqual({"service_type": "host", "hostname": given.fqdn(2), "addr": "192.0.2.12",
                              "labels": ["mon", "mgr", "web"]}, first[1])
            names = [[given.name(one) for one in part] for part in others]
            self.assertEqual([["osd.data-1", "osd.data-2", "osd.data-3"],
                              ["node-exporter", "prometheus", "alertmanager", "grafana", "mds.files"],
                              ["mgmt-gateway", "ingress.mgmt-gateway"]], names)
            self.assertEqual(given.PASSWORDS["grafana"], others[1][3]["spec"]["initial_admin_password"])
            gateway = others[2][0]["spec"]
            self.assertEqual((given.text("tls.crt") + given.text("ca.crt"), given.text("tls.key")),
                             (gateway["ssl_cert"], gateway["ssl_key"]))
            login = {"username": "metrics", "password": given.PASSWORDS["monitoring"]}
            self.assertEqual({"prometheus": login, "alertmanager": login}, hosts.cluster["logins"])
            commands = hosts.commands()
            self.assertLess(commands.index("ceph orch alertmanager set-credentials -i -"), max(
                number for number, line in enumerate(commands) if line == "ceph orch apply -i -"))
            self.assertFalse([line for line in commands if "get-credentials" in line or "registry-login" in line])

    def secrets(self, hosts):
        """Nobody can read a secret in the arguments of a program, in the log, or in what the operator sees."""
        keys = given.text("cluster").splitlines()[1:-1] + given.text("tls.key").splitlines()[1:-1]
        # The file of a private SSH key also holds the public one, and it begins like that of every other key. Real
        # answers hold secrets that nobody asked for.
        usual = given.text("cluster.pub") + given.text("host")
        values = [*given.PASSWORDS.values(), *[line for line in keys if line not in usual], *SECRETS.values()]
        shown = {"arguments": json.dumps(hosts.world.calls), "environment": "".join(hosts.world.environments),
                 "log": sys.stderr.getvalue(), "steps": json.dumps([[one.steps, one.kept] for one in hosts.calls])}
        for place, text in shown.items():
            with self.subTest("secrets", place=place):
                self.assertGreater(len(text), 100)
                self.assertEqual([], [value for value in values if value in text])
        with self.subTest("secrets", place="memory"):
            self.assertEqual([], [str(path) for path in hosts.folder.glob("*/run/bootwright-work/*")])
        with self.subTest("secrets", place="files"):
            files = [path for path in hosts.folder.glob("*/*/**/*") if path.is_file() and path.parent.name != "dev"]
            found = {str(path.relative_to(hosts.folder)): path.stat().st_mode & 0o777 for path in files
                     if path.stat().st_size and "/var/lib/ceph/" not in str(path)
                     and [value for value in values if value in path.read_text(errors="replace")]}
            self.assertEqual({"ceph-01/etc/ceph/ceph.client.admin.keyring": 0o600}, found)


if __name__ == "__main__":
    unittest.main()
