"""A person who follows the runbook gets the same cluster as `apply`, with the real `kubectl` and `gpgv`."""

import json
import os
import pathlib
import re
import subprocess
import sys
import tarfile
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import fake_api  # noqa: E402
import platform_input as given  # noqa: E402
from fake_installer import PASSWORD, Tools  # noqa: E402
from fake_openshift import CONFIG, ID, OpenShift  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import testing  # noqa: E402
from KubernetesCluster import main  # noqa: E402
from lib import documents  # noqa: E402

BUILD = "Build the boot image"
NAMES = ["master-%d.east.clusters.example.com" % number for number in (1, 2, 3)]
LOGIN = """clusters:
- cluster:
    server: %s
    certificate-authority-data: %s
  name: east
contexts:
- context:
    cluster: east
    user: admin
  name: admin
current-context: admin
users:
- name: admin
  user:
    token: example-token
"""
# What a person has, as far as the tests must not use the real one. `HERE` is the folder of these programs. Nothing here
# reaches the network: the names lead to addresses of documents.
PROGRAMS = {
    "curl": """#!/bin/bash
while [ $# -gt 1 ]; do case $1 in --output) output=$2 ;; esac; shift; done
echo "$1" >> HERE/urls
cp "HERE/site/${1##*/}" "$output"
""",
    # The real one, with the key of the test in the place of that in `/etc`.
    "gpg": '#!/bin/bash\n[ "$4" = /etc/bootwright/keys/openshift.asc ] && exec /usr/bin/gpg "${@:1:3}" HERE/key.asc\n',
    "getent": '#!/bin/bash\ngrep "^$2 " HERE/names | while read -r _ address; do echo "$address STREAM $2"; done\ngrep -q "^$2 " HERE/names || exit 2\n',
    "ping": '#!/bin/bash\n[ ! -e HERE/taken ] || ! grep -qx "$5" HERE/taken\n[ $? -eq 1 ] || exit 1\n',
    "sleep": "#!/bin/sh\nexec /usr/bin/sleep 0.02\n",
}


@unittest.skipUnless(fake_api.REAL and fake_api.REAL.endswith("kubectl"), "`kubectl` is not on this host")
class Follow(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.shared = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.shared.cleanup)
        cls.key, cls.cert = certificate(cls.shared.name)
        # A list that the vendor signs, with a key of this test.
        home = pathlib.Path(cls.shared.name, "gpg")
        home.mkdir(mode=0o700)
        cls.gpg = ["gpg", "--homedir", str(home), "--batch", "--pinentry-mode", "loopback", "--passphrase", ""]
        subprocess.run(cls.gpg + ["--quick-gen-key", "vendor@example.com", "ed25519", "sign", "never"], check=True, capture_output=True)
        cls.addClassCleanup(subprocess.run, ["gpgconf", "--homedir", str(home), "--kill", "all"], check=True)
        cls.public = subprocess.run(cls.gpg + ["--armor", "--export"], check=True, capture_output=True).stdout

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        for name in ("tools", "site"):
            (self.folder / name).mkdir()
        self.tools = Tools(str(self.folder / "tools"))
        for name, text in PROGRAMS.items():
            (self.folder / name).write_text(text.replace("HERE", str(self.folder)))
            (self.folder / name).chmod(0o755)
        (self.folder / "key.asc").write_bytes(self.public)
        self.names("203.0.113.100", "203.0.113.101")
        self.api = OpenShift(str(self.folder), self.key, self.cert, NAMES)
        self.addCleanup(self.api.server.stop)
        config = json.loads(pathlib.Path(self.api.kubeconfig).read_text())
        cluster = config["clusters"][0]["cluster"]
        self.login = LOGIN % (cluster["server"], cluster["certificate-authority-data"])
        self.tools.script(login=self.login)
        self.publish()

    def names(self, api, ingress):
        (self.folder / "names").write_text("".join("%s.east.clusters.example.com %s\n" % one for one in (
            ("api", api), ("api-int", api), ("console-openshift-console.apps", ingress))))

    def publish(self, version=given.VERSION):
        """The site of the vendor: each archive holds a program that starts the fake one."""
        sums = ""
        for archive, name in (("openshift-client-linux-%s.tar.gz" % version, "oc"),
                              ("openshift-install-linux-%s.tar.gz" % version, "openshift-install")):
            # With the file `break`, the first run of that command is done and then says that it failed.
            (self.folder / "site" / name).write_text('#!/bin/bash\n%s "$@" || exit\nword=$(cat %s/break) 2> /dev/null || exit 0\n'
                                                     'case "$*" in *"$word"*) rm %s/break; exit 1 ;; esac\n'
                                                     % (self.tools.paths[name], self.folder, self.folder))
            (self.folder / "site" / name).chmod(0o755)
            with tarfile.open(self.folder / "site" / archive, "w:gz") as files:
                files.add(self.folder / "site" / name, name)
            sums += subprocess.run(["sha256sum", archive], cwd=self.folder / "site", check=True, capture_output=True, text=True).stdout
        subprocess.run(self.gpg + ["--yes", "--output", str(self.folder / "site" / "sha256sum.txt.gpg"), "--sign"],
                       input=sums.encode(), check=True, capture_output=True)

    def book(self, spec=None, objects=None, operations=("media", "wait", "create", "read")):
        spec = spec or given.physical()
        book = testing.Runbook(programs=self.folder, visible=(
            "extension", "role", "ipForwarding", "keyType", "type", "onInstall"))
        about = {"spec": spec, "objects": objects or given.objects(), "secrets": given.secrets()}
        members = [given.given(one["machineRef"]) for one in spec["nodes"]]
        record = {}
        if operations[0] != "media":
            # As after the install, which made the login and the identity.
            book.secrets["EAST_KUBECONFIG"], record = self.login, {"clusterID": ID}
        for operation in operations:
            secret = {"media": ("kubeconfig", "installer-state", "kubeadmin-password"), "wait": ("kubeconfig",)}
            made = book.ask(main.runbook, operation, "KubernetesCluster/east", record=record, secret_outputs=secret.get(operation, ()),
                            inputs={"members": members, "folder": "${WORK}/media/east"} if operation in secret else {}, **about)
            record = dict(record, **made.get("outputs", {}))
        return book

    def followed(self, book, **how):
        failed = book.follow(**how)
        self.assertEqual([], failed, "".join(text for _, text in failed))
        printed = "".join(text for _, text in book.printed)
        for secret in (PASSWORD, "example-token", "p@ss", "PRIVATE"):
            self.assertNotIn(secret, printed)

    def read(self, spec=None):
        call = testing.FakeCall("read", "KubernetesCluster/east", spec=spec or given.physical(), objects=given.objects(),
                                secrets=given.secrets(), tools={"oc": fake_api.STAND_IN}, record={"kubeconfig": self.api.kubeconfig, "clusterID": ID})
        with self.api.client():
            found = main.read(call)
        return found.name, found.reason

    def input(self):
        """What the installer got, as objects."""
        texts = json.loads((self.folder / "tools" / "input").read_text())
        return {name: json.loads(re.sub(r"\\U([0-9a-f]{8})", lambda one: chr(int(one[1], 16)), text)) for name, text in texts.items()}

    def wanted(self, spec):
        call = testing.FakeCall("media", "KubernetesCluster/east", spec=spec, objects=given.objects(), secrets=given.secrets(),
                                inputs={"members": [given.given(one["machineRef"]) for one in spec["nodes"]]})
        return {name: json.loads(re.sub(r"\\U([0-9a-f]{8})", lambda one: chr(int(one[1], 16)), text))
                for name, text in documents.files(call).items()}

    # Proves: RUNBOOK-7, RUNBOOK-12, RUNBOOK-41, OPENSHIFT-16, OPENSHIFT-30, OPENSHIFT-64, OPENSHIFT-137, OPENSHIFT-139, OPENSHIFT-140
    def test_the_same_as_apply(self):
        book = self.book()
        self.followed(book)
        self.assertEqual(self.wanted(given.physical()), self.input())
        runs = {" ".join(one["words"][1:3]): one for one in self.tools.runs() if one["words"][0] == "agent"}
        self.assertEqual(["create cluster-manifests", "create image", "wait-for bootstrap-complete", "wait-for install-complete"], list(runs))
        self.assertEqual(0o700, runs["create image"]["mode"])
        for name in ("TMPDIR", "XDG_CACHE_HOME"):  # each gets more than 1 GB, which the memory does not have
            self.assertIn("/media/east/", runs["create image"]["env"][name])
        self.assertEqual([], runs["wait-for bootstrap-complete"]["left"])
        self.assertEqual("eus-4.22", self.api.version["spec"]["channel"])
        self.assertEqual({"disable": True}, self.api.aggregation)
        self.assertNotIn("RHSB-2026-022", "".join(text for _, text in book.printed))
        self.assertEqual(("present", ""), self.read())
        self.followed(book, times=2, shells=True)
        self.assertEqual(("present", ""), self.read())

    # Proves: RUNBOOK-40, OPENSHIFT-16, CLUSTERS-5
    def test_pasted_again_after_the_start(self):
        """A new image would have new logins, and nobody could reach the members that run with the old one."""
        (self.folder / "taken").write_text("203.0.113.72\n")
        failed = self.book(operations=["media"]).follow(times=2)
        self.assertEqual([BUILD] * 2, [title for title, _ in failed])
        self.assertIn("Something answers at 203.0.113.72", failed[0][1])
        self.assertEqual([], self.tools.runs())

    # Proves: CLUSTERS-5
    def test_names_that_lead_elsewhere(self):
        for names, said in ((("203.0.113.9", "203.0.113.101"), "The name api.east.clusters.example.com must give only 203.0.113.100"),
                            (("203.0.113.100", "203.0.113.9"), "console-openshift-console.apps.east.clusters.example.com must give only")):
            self.names(*names)
            self.assertIn(said, self.failure(self.book(operations=["media"]), BUILD))
        (self.folder / "names").write_text("")
        self.assertIn("No address was found for the name api.", self.failure(self.book(operations=["media"]), BUILD))
        self.assertEqual([], self.tools.runs())

    def failure(self, book, title):
        failed = book.follow()
        self.assertEqual([title], [one for one, _ in failed], failed)
        return failed[0][1]

    # Proves: RUNBOOK-40
    def test_a_break_in_the_middle(self):
        for word, title in (("cluster-manifests", BUILD), ("create image", BUILD), ("bootstrap-complete", "Wait for the install")):
            with self.subTest(word):
                (self.folder / "break").write_text(word)
                failed = self.book(operations=("media", "wait")).follow(times=2, shells=True)
                self.assertEqual([title], [one for one, _ in failed])
                self.assertFalse((self.folder / "break").exists())

    # Proves: OPENSHIFT-28, OPENSHIFT-137, OPENSHIFT-141
    def test_the_wait(self):
        late = [1, [["error", "Bootstrap failed to complete: : bootstrap process timed out: context deadline exceeded"]]]
        goes_on = [0, [["debug", "Loading Pull Secret..."], ["debug", "Still waiting for the cluster to initialize: 700 of 960 done"],
                       ["info", "To access the cluster as the system:admin user when using 'oc', run"], ["info", "    export KUBECONFIG=/install/auth/kubeconfig"]]]
        self.tools.script(**{"login": self.login, "bootstrap-complete": [late, late], "install-complete": [goes_on]})
        book = self.book(operations=("media", "wait"))
        self.followed(book)
        printed = "".join(text for _, text in book.printed)
        self.assertIn("700 of 960 done", printed)  # else a person sees nothing for up to 40 minutes
        self.assertNotIn("Loading Pull Secret", printed)
        self.assertNotIn("export KUBECONFIG", printed)  # that folder goes with the block
        waits = [one["words"][2] for one in self.tools.runs() if one["words"][:2] == ["agent", "wait-for"]]
        self.assertEqual(["bootstrap-complete"] * 3 + ["install-complete"], waits)
        # What the cluster says about itself is no word of the installer about its own time.
        refused = [1, [["debug", "Still waiting for the cluster to initialize: timed out waiting for the condition"], ["error", "the login is refused"]]]
        self.tools.script(**{"login": self.login, "bootstrap-complete": [refused]})
        self.assertIn("STOP. The install failed.", self.failure(self.book(operations=("media", "wait")), "Wait for the install"))
        broken = [1, [["warning", "Host master-3: updated status from installing-in-progress to error (Host failed to install)"], late[1][0]]]
        self.tools.script(**{"login": self.login, "bootstrap-complete": [broken]})
        self.assertRegex(self.failure(self.book(operations=("media", "wait")), "Wait for the install"),
                         r"STOP\. The install failed\. .* Correct the cause, turn the members off, and begin this page again\.\n")

    # Proves: OPENSHIFT-29, RUNBOOK-13
    def test_a_download_that_the_vendor_did_not_sign(self):
        site, tools = self.folder / "site", "Get the programs of this release"
        archive = site / ("openshift-install-linux-%s.tar.gz" % given.VERSION)
        signed, good = (site / "sha256sum.txt.gpg").read_bytes(), archive.read_bytes()
        other = self.folder / "other"
        other.mkdir(mode=0o700)
        gpg = [str(other) if word.endswith("/gpg") else word for word in self.gpg]
        subprocess.run(gpg + ["--quick-gen-key", "somebody@example.com", "ed25519", "sign", "never"], check=True, capture_output=True)
        self.addCleanup(subprocess.run, ["gpgconf", "--homedir", str(other), "--kill", "all"], check=True)
        sums = subprocess.run(["gpg", "--homedir", self.gpg[2], "--decrypt"], input=signed, check=True, capture_output=True).stdout
        for list_, content in ((signed, good + b"more"), (sums, good),
                               (subprocess.run(gpg + ["--sign"], input=sums, check=True, capture_output=True).stdout, good)):
            (site / "sha256sum.txt.gpg").write_bytes(list_)
            archive.write_bytes(content)
            failed = [title for title, _ in self.book(operations=["media"]).follow()]
            # The next block does not take another installer that is on this computer.
            self.assertEqual([tools, BUILD], failed)
            self.assertEqual([], self.tools.runs())

    # Proves: OPENSHIFT-137
    def test_base_image_from_elsewhere(self):
        self.tools.script(login=self.login, image=[["info", "Downloading base ISO"]])
        self.assertIn("The base image did not come from the release", self.failure(self.book(operations=["media"]), BUILD))

    # Proves: RUNBOOK-43, CLUSTERS-14
    def test_a_cluster_of_somebody_else(self):
        self.api.version["spec"]["channel"] = "stable-4.22"
        owner = self.api.find("v1", "ConfigMap", "bootwright-owner", "kube-system")
        owner["data"]["owner"] = "fedcba9876543210/KubernetesCluster/east"
        book = self.book(operations=("create", "read"))
        book.blocks = [one for one in book.blocks if one[0] != "Wait until the cluster is complete"]
        failed = dict(book.follow())
        self.assertEqual({"Set the update channel", "Keep the operators for administrators", "Check the cluster"}, set(failed))
        for text in failed.values():
            self.assertIn("This cluster belongs to somebody else.", text)
        self.assertEqual(("stable-4.22", None), (self.api.version["spec"]["channel"], self.api.aggregation))
        owner["data"]["owner"] = given.MARK
        self.api.version["spec"]["clusterID"] = "another"
        self.assertIn("Another cluster answers at this address.", self.failure(self.book(operations=["read"]), "Check the cluster"))

    # Proves: OPENSHIFT-158
    def test_a_release_that_cannot_turn_the_rights_off(self):
        self.api.knows_aggregation = False
        book = self.book(operations=("create", "read"))
        self.followed(book)
        self.assertIsNone(self.api.aggregation)
        self.assertIn("RHSB-2026-022", dict((one[0], one[1]) for one in book.printed)["Keep the operators for administrators"])

    # Proves: OPENSHIFT-27
    def test_what_is_not_complete(self):
        """The same table as that of `read`. `retry` waits up to 600 seconds, so only the check itself is asked here."""
        def state(kind, name, number, status):
            return lambda: self.api.find(*kind, name)["status"]["conditions"][number].update(status=status)

        for change, said in ((state(("v1", "Node"), NAMES[1], 0, "Unknown"), "the node %s is not ready" % NAMES[1]),
                             (state((CONFIG, "ClusterOperator"), "etcd", 1, "True"), "the operator etcd is not healthy"),
                             (lambda: self.api.make("v1", "Node", "x.example.com"), "the nodes are not the declared ones"),
                             (lambda: self.api.version["status"]["history"].insert(0, {"state": "Partial", "version": "4.22.23"}),
                              "the release is not complete")):
            change()
            self.assertIn(said, self.failure(self.book(operations=["read"]), "Check the cluster"))
            self.assertNotEqual("present", self.read()[0])

    # Proves: OPENSHIFT-128, CLUSTERS-27
    def test_cluster_of_others(self):
        spec = {"managed": False, "extension": "openshift", "version": given.VERSION, "kubeconfigRef": "login"}
        book = testing.Runbook(programs=self.folder, visible=("extension",))
        made = book.ask(main.runbook, "read", "KubernetesCluster/east", spec=spec, objects=given.objects(),
                        secrets={"login": {"kubeconfig": self.login}})
        book.blocks.append(("Show", "echo " + " ".join('"%s"' % one for one in made["outputs"].values()), {},
                            [one[2:-1] for one in made["outputs"].values()], []))
        self.followed(book)
        identity = self.api.find("v1", "Namespace", "kube-system")["metadata"]["uid"]
        self.assertIn(" ".join((identity, self.api.server.url, "apps.east.clusters.example.com", "1.35.2")), book.printed[-1][1])

    # Proves: CLUSTERS-33, OPENSHIFT-70
    def test_one_member(self):
        """Without a proxy, a channel, disk encryption or addresses of its own."""
        for name in NAMES:
            self.api.drop(self.api.find("v1", "Node", name))
        self.api.make("v1", "Node", "node-1.east.clusters.example.com", labels={"node-role.kubernetes.io/master": ""},
                      status={"conditions": [{"type": "Ready", "status": "True"}]})
        self.names("203.0.113.81", "203.0.113.81")
        spec = given.virtual()
        self.followed(self.book(spec))
        self.assertEqual(self.wanted(spec), self.input())
        self.assertEqual("stable-4.22", self.api.version["spec"]["channel"])
        self.assertEqual(("present", ""), self.read(spec))

    # Proves: OPENSHIFT-115
    @unittest.skipIf(pathlib.Path("/proc/sys/crypto/fips_enabled").read_text().strip() == "1", "this host is in FIPS mode")
    def test_fips_needs_a_computer_in_fips_mode(self):
        spec = given.physical()
        spec["security"]["fips"]["enabled"] = True
        failed = dict(self.book(spec, operations=["media"]).follow())
        self.assertIn("does not run in FIPS mode", failed["Get the programs of this release"])
        self.assertFalse((self.folder / "urls").exists())

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_values_are_only_in_the_variables(self):
        def other(value):
            text = json.dumps(value)
            for old, new in (("192.0.2.", "198.18.1."), ("203.0.113.", "198.18.2."), ("example.com", "example.org"), ("4.22", "4.23"), ("bond0.101", "bond0.102"),
                             ("0x5000", "0x5001"), ("00:00:5e", "00:00:5f"), ('"S', '"T'), ("9000", "8000"), ("1400", "1300")):
                text = text.replace(old, new)
            return json.loads(text)

        self.assertEqual(self.book().blocks, self.book(other(given.physical()), other(given.objects())).blocks)


if __name__ == "__main__":
    unittest.main()
