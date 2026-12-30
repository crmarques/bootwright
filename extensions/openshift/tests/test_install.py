"""The install itself: the boot image, the waits, the proof of the cluster, and what an interruption leaves."""

import json
import os
import pathlib
import shutil
import socket
import stat
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import fake_api  # noqa: E402
import platform_input as given  # noqa: E402
from fake_installer import CERTIFICATE, IMAGE, PASSWORD, Service, Tools, host  # noqa: E402
from fake_openshift import CONFIG, ID, OLM, OPERATOR, OpenShift  # noqa: E402
from support import certificate, gone  # noqa: E402

from bootwright import kube, run  # noqa: E402
from bootwright.call import Failure, NoAnswer, Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from KubernetesCluster import main  # noqa: E402
from lib import documents, installer, shutdown, surroundings  # noqa: E402

NAMES = ["master-%d.east.clusters.example.com" % number for number in (1, 2, 3)]
TIMED_OUT = (1, [["info", "Waiting for all hosts to be ready"],
                 ["error", "Bootstrap failed to complete: : bootstrap process timed out: context deadline exceeded"]])
IN_ERROR = [["warning", "Host %s: updated status from installing-in-progress to error (Host failed to install because its installation stage Joined "
             "took longer than expected 1h0m0s)" % NAMES[2]], ["info", "Cluster has hosts in error"]]


class Case(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.shared = tempfile.TemporaryDirectory()
        cls.key, cls.cert = certificate(cls.shared.name)

    @classmethod
    def tearDownClass(cls):
        cls.shared.cleanup()

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        (self.folder / "tools").mkdir()
        (self.folder / "published").mkdir()
        self.tools, self.record = Tools(str(self.folder / "tools")), {}
        self.api = OpenShift(str(self.folder), self.key, self.cert, NAMES)
        self.addCleanup(self.api.server.stop)
        self.names = dict.fromkeys(("api", "api-int"), ["203.0.113.100"])
        self.names["console-openshift-console.apps"] = ["203.0.113.101"]
        for patch in (mock.patch.object(installer, "AGAIN", 0.05), mock.patch.object(main, "SETTLE", 0.5),
                      mock.patch.object(main, "EVERY", 0.05),
                      mock.patch.object(installer, "PORT", self.closed_port()),
                      mock.patch.object(kube, "pause"), self.api.client()):
            patch.start()
            self.addCleanup(patch.stop)

    def closed_port(self):
        with socket.create_server(("127.0.0.1", 0)) as one:
            return one.getsockname()[1]

    def call(self, operation, spec=None, **fields):
        spec = spec or given.physical()
        client = {} if operation == "media" else {"oc": fake_api.STAND_IN}
        inputs = dict({"folder": str(self.folder / "published"),
                       "members": [given.given(one["machineRef"]) for one in spec.get("nodes", [])]}, **fields)
        return FakeCall(operation, "KubernetesCluster/east", spec=spec, objects=given.objects(),
                        secrets=given.secrets(),
                        tools=dict(self.tools.paths, ping="/usr/bin/ping", **client), record=dict(self.record), inputs=inputs)

    def resolve(self, name, port, *_, **__):
        found = self.names.get(name[:-len(".east.clusters.example.com")])
        if not found:
            raise socket.gaierror(-2, "Name or service not known")
        return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, 0)) for address in found]

    def media(self, call=None, taken=()):
        """No test sends anything to the addresses of the input."""
        call = call or self.call("media")
        with mock.patch.object(socket, "getaddrinfo", self.resolve), mock.patch.object(
                surroundings, "answers", lambda ping, address: "it answers a ping" if address in taken else ""):
            try:
                return main.media(call)
            finally:
                self.save(call)
                # Whatever happens, the folder with the logins and the image does not stay on the disk (CALLS-26).
                self.assertLessEqual(set(os.listdir(call.work)), {"tools"})

    def save(self, call):
        """The core copies what a call gave: the files in `call.private` go with the call."""
        for name, value in call.kept.items():
            for part, path in (value.items() if isinstance(value, dict) else [("", value)]):
                kept = self.folder / ("record-" + name + part)
                kept.write_text(pathlib.Path(path).read_text())
                self.record[name] = dict(self.record[name],
                                         **{part: str(kept)}) if part and name in self.record else {
                                             part: str(kept)} if part else str(kept)

    def fails(self, code, function, *arguments, **more):
        with self.assertRaises(Failure) as caught:
            function(*arguments, **more)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        return caught.exception.message


class Media(Case):
    # Proves: OPENSHIFT-10, OPENSHIFT-16, OPENSHIFT-22, OPENSHIFT-64, OPENSHIFT-137, OPENSHIFT-140, CLUSTERS-5, CALLS-26
    def test_good(self):
        call = self.call("media")
        found = self.media(call)
        self.assertEqual({"media": [{"machine": "metal-%d" % n, "file": "metal-%d.iso" % n} for n in (1, 2, 3)],
                          "apiURL": "https://api.east.clusters.example.com:6443"}, found)
        files = [self.folder / "published" / one["file"] for one in found["media"]]
        self.assertEqual({(files[0].stat().st_ino, 0o600)},
                         {(file.stat().st_ino, stat.S_IMODE(file.stat().st_mode)) for file in files})
        self.assertEqual({"encrypted": True}, json.loads(files[0].read_text()))

        version, image, manifests, build = self.tools.runs()
        self.assertEqual((["version"], []), (version["words"], version["files"]))
        self.assertEqual("mirror.example.com:8443/copies" + IMAGE[len("quay.io/openshift-release-dev"):],
                         image["words"][2])
        self.assertEqual(3, image["trust"].count("BEGIN CERTIFICATE"))
        self.assertEqual(["mirror.example.com:8443", "quay.io"], image["logins"])
        self.assertEqual((["agent", "create", "cluster-manifests"], ["agent", "create", "image"]),
                         (manifests["words"][:3], build["words"][:3]))
        self.assertIn("openshift/bootwright-owner.yaml", build["files"])
        self.assertEqual("http://user%40example.com:p%40ss%3Aw%2Frd@proxy.example.com:3128",
                         build["env"]["https_proxy"])
        self.assertTrue(build["env"]["PATH"].startswith(call.work))
        self.assertEqual((os.path.join(call.work, "install"), 0o700),
                         (build["words"][build["words"].index("--dir") + 1], build["mode"]))

        self.assertEqual({"kubeconfig", "kubeadmin-password", "installer-state"}, set(call.kept))
        self.assertEqual({"username": "kubeadmin", "password": PASSWORD},
                         {part: pathlib.Path(path).read_text() for part,
                          path in self.record["kubeadmin-password"].items()})
        self.assertTrue(pathlib.Path(self.record["kubeconfig"]).read_text().startswith(
            "apiVersion: v1\nkind: Config\n"))
        self.assertEqual({installer.STATE, installer.LOGIN, installer.PASSWORD},
                         set(json.loads(pathlib.Path(self.record["installer-state"]).read_text())))
        outside = call.steps + [json.dumps(self.tools.runs()[0::2])]
        for secret in (PASSWORD, "S0VZ", "p@ss:w/rd", given.auth("pull", "example")["auth"]):
            self.assertNotIn(secret, "".join(outside))

    # Proves: OPENSHIFT-1
    def test_each_download_has_the_version_of_the_cluster(self):
        file = pathlib.Path(__file__).resolve().parents[1] / "KubernetesCluster/implementation.yaml"
        tools = {one["name"]: one for one in yaml.safe_load(file.read_text())["spec"]["tools"] if "url" in one}
        self.assertEqual({"oc", "openshift-install", "openshift-install-fips"}, set(tools))
        for one in tools.values():
            self.assertEqual("spec.version", one["versionFrom"])
            self.assertIn("/ocp/{version}/", one["url"])
            self.assertIn("signature", one)

    # Proves: OPENSHIFT-10, OPENSHIFT-115
    def test_wrong_installer(self):
        self.tools.script(version="4.22.21")
        call = self.call("media")
        self.assertIn("4.22.21", self.fails("openshift.installer-version-mismatch", self.media, call))
        self.assertEqual(["version"], self.tools.verbs())
        spec, kernel = given.physical(), self.folder / "fips_enabled"
        spec["security"]["fips"]["enabled"] = True
        kernel.write_text("0\n")
        self.tools.script()
        with mock.patch.object(installer, "FIPS", str(kernel)):
            self.fails("openshift.controller-not-fips", self.media, self.call("media", spec))
            self.assertEqual([], self.tools.runs())
            kernel.write_text("1\n")
            self.media(self.call("media", spec))

    # Proves: CLUSTERS-5, OPENSHIFT-22
    def test_surroundings_are_not_ready(self):
        self.names.update({"api-int": ["203.0.113.100", "203.0.113.99"]})
        del self.names["api"]
        message = self.fails("clusters.not-ready", self.media, taken=("203.0.113.101",))
        for text in ("`api.east.clusters.example.com` does not resolve", "gives 203.0.113.100, 203.0.113.99",
                     "answers already on 203.0.113.101"):
            self.assertIn(text, message)
        self.setUp()
        self.tools.script(unreadable=True)
        self.assertIn("unauthorized: access denied", self.fails("clusters.not-ready", self.media))
        self.assertEqual((["version", "image"], {}, []), (self.tools.verbs(), self.record,
                                                          os.listdir(self.folder / "published")))

    # Proves: CALLS-26, BUILD-17
    def test_interrupted_build(self):
        self.tools.script(hangs=True)
        call = self.call("media")

        def emit(event):
            if "Generated ISO" in event.get("step", ""):
                raise Stopped("the core ends the call")

        call._emit = emit
        with self.assertRaises(Stopped):
            self.media(call)
        self.assertTrue(gone(os.path.join(call.work, "install")), "the installer still runs")
        self.assertEqual(({}, []), (self.record, os.listdir(self.folder / "published")))

    # Proves: OPENSHIFT-16, CLUSTERS-10, BUILD-14
    def test_interrupted_before_the_first_start(self):
        """Without a saved login no member can have started. With one, only the API can say what became of the cluster."""
        for place in range(4):
            call, saved = self.call("media"), []

            def emit(event):
                if "output" in event:
                    if len(saved) == place:
                        raise Stopped("the core ends the call")
                    saved.append(event)

            call._emit = emit
            if place < 3:
                with self.assertRaises(Stopped):
                    self.media(call)
                self.assertEqual([], os.listdir(self.folder / "published"))
                self.assertEqual("absent", main.read(self.call("read")).name)
            else:
                self.media(call)
                self.api.broken = [("GET", None)] * 3
                with self.assertRaises(NoAnswer):
                    main.read(self.call("read"))
            self.record.clear()
            for file in (self.folder / "published").iterdir():
                file.unlink()
        self.assertEqual(3, len(self.media()["media"]))

    # Proves: CLUSTERS-5, CLUSTERS-35
    def test_somebody_has_the_address_of_a_member(self):
        for spec, address, name in ((given.physical(), "203.0.113.72", "Machine/metal-2"),
                                    (given.virtual(), "203.0.113.81", "Machine/guest-1")):
            if len(spec["nodes"]) == 1:
                self.names = dict.fromkeys(self.names, [address])
            self.tools.script()
            message = self.fails("clusters.not-ready", self.media, self.call("media", spec), taken=(address,))
            self.assertEqual("Something answers already on %s, the address of %s: it answers a ping." % (address, name),
                             message)
            self.assertEqual((["version"], {}), (self.tools.verbs(), self.record))
            # A failed try leaves its record. The core turned the members off, and the next start is a clean one.
            self.media(self.call("media", spec))
            first = self.record["installer-state"]
            for file in (self.folder / "published").iterdir():
                file.unlink()
            self.tools.script()
            self.fails("clusters.not-ready", self.media, self.call("media", spec), taken=(address,))
            self.assertEqual((["version"], []), (self.tools.verbs(), os.listdir(self.folder / "published")))
            self.media(self.call("media", spec))
            self.assertEqual(first, self.record["installer-state"])
            self.record.clear()
            for file in (self.folder / "published").iterdir():
                file.unlink()

    # Proves: CLUSTERS-5
    def test_only_a_real_answer_counts(self):
        """With the real network code of Linux, in a network of its own that leads nowhere."""
        apart = ["unshare", "--user", "--map-root-user", "--net"]
        if not all(map(shutil.which, ("unshare", "nsenter", "ip", "ping"))) or subprocess.run(
                apart + ["true"], capture_output=True).returncode:
            self.skipTest("this host gives no network namespace, or has no `ip` or `ping`")
        done = subprocess.run(apart + [sys.executable, "-I", "-B", str(pathlib.Path(__file__).with_name("neighbors.py")),
                                       os.readlink("/proc/self/ns/net")], capture_output=True, text=True, timeout=30)
        self.assertEqual(0, done.returncode, done.stderr[-2000:])
        self.assertEqual({
            "192.0.2.71": "",  # off, and still in the neighbor table
            "192.0.2.73": "",  # never seen
            "192.0.2.72": "it answers a ping",  # another machine has it, and the table still names the old one
            "192.0.2.74": "it refuses port 6443"}, json.loads(done.stdout.splitlines()[-1]))

    # Proves: OPENSHIFT-137
    def test_image_is_not_made(self):
        self.tools.script(image=[["info", "Downloading base ISO"]])
        self.assertIn("from the release", self.fails("openshift.install-failed", self.media))
        self.tools.script(image=[["fatal", "failed to fetch Agent Installer ISO: no space left on device"]])
        self.assertIn("no space left on device", self.fails("openshift.install-failed", self.media))
        self.assertEqual(({}, []), (self.record, os.listdir(self.folder / "published")))


class Wait(Case):
    def setUp(self):
        super().setUp()
        self.media()
        self.tools.script()
        patch = mock.patch.object(documents, "rendezvous", lambda call: "127.0.0.1")
        patch.start()
        self.addCleanup(patch.stop)

    def wait(self, **fields):
        call = self.call("wait", **fields)
        try:
            return main.wait(call), call
        finally:
            self.save(call)

    def service(self, *hosts):
        service = Service(list(hosts))
        self.addCleanup(service.stop)
        patch = mock.patch.object(installer, "PORT", service.port)
        patch.start()
        self.addCleanup(patch.stop)

    # Proves: OPENSHIFT-30, OPENSHIFT-141, OPENSHIFT-142, NETWORKS-44
    def test_good_after_more_time(self):
        self.tools.script(**{"bootstrap-complete": [TIMED_OUT, TIMED_OUT]})
        found, call = self.wait()
        self.assertEqual({"clusterID": ID, "apiURL": "https://api.east.clusters.example.com:6443",
                          "appsDomain": "apps.east.clusters.example.com"}, found)
        self.assertEqual(["agent wait-for bootstrap-complete"] * 3 + ["agent wait-for install-complete"],
                         self.tools.verbs())
        self.assertEqual({""}, {one["env"]["HTTPS_PROXY"] for one in self.tools.runs()})
        self.assertIn("Install complete!", call.steps)
        self.assertNotIn(PASSWORD, " ".join(call.steps))
        self.assertIn(CERTIFICATE, pathlib.Path(call.kept["kubeconfig"]).read_text())

    # Proves: OPENSHIFT-143, BUILD-19
    def test_the_channel_comes_with_the_identity(self):
        """A medium that stays in ends the command after `wait`. The next one finds the cluster as declared."""
        name, channel = "KubernetesCluster.spec.config.channel", given.physical()["config"]["channel"]
        self.assertNotEqual(channel, self.api.version["spec"]["channel"])
        self.record.update(self.wait()[0])
        found = main.read(self.call("read"))
        self.assertEqual(("present", channel), (found.name, found.outputs["declared"][name]))

    # Proves: OPENSHIFT-16, OPENSHIFT-30, BUILD-15
    def test_interrupted_wait_goes_on(self):
        self.tools.script(**{"bootstrap-complete": [("hangs", [])]})

        def stop():
            while not self.tools.runs():
                time.sleep(0.02)
            raise Stopped("the core ends the call")

        with mock.patch.object(main, "media_read", return_value=stop), self.assertRaises(Stopped):
            self.wait()
        self.wait()
        self.assertEqual({"agent wait-for bootstrap-complete", "agent wait-for install-complete"},
                         set(self.tools.verbs()))
        main.create(self.call("create"))
        self.assertEqual("present", main.read(self.call("read")).name)

    # Proves: OPENSHIFT-28, OPENSHIFT-141
    def test_member_in_error(self):
        self.tools.script(**{"bootstrap-complete": [("hangs", IN_ERROR)]})
        self.service(host(NAMES[0]), host(NAMES[1]), host(NAMES[2], "error", "Host failed to install",
                                                          "Host couldn't synchronize with any NTP server"))
        start = time.monotonic()
        message = self.fails("openshift.install-failed", self.wait)
        self.assertLess(time.monotonic() - start, 10)
        for text in ("KubernetesCluster/east", "installation stage Joined took longer",
                     NAMES[2] + " is `error`", "NTP server"):
            self.assertIn(text, message)
        self.assertNotIn(NAMES[0], message)
        self.assertEqual(["agent wait-for bootstrap-complete"], self.tools.verbs())

    # Proves: OPENSHIFT-28, OPENSHIFT-141
    def test_member_never_reports(self):
        self.tools.script(**{"bootstrap-complete": [TIMED_OUT] * 99})
        self.service(host(NAMES[0], "known"), host(NAMES[1], "known"))
        # There is time for exactly two runs, also on a busy host.
        with mock.patch.object(installer, "BOOTSTRAP", 3), mock.patch.object(installer, "AGAIN", 1.6):
            message = self.fails("openshift.install-failed", self.wait)
        self.assertIn("bootstrap process timed out", message)
        self.assertIn(NAMES[2] + " never reported", message)
        self.assertEqual(2, len(self.tools.runs()))

    # Proves: OPENSHIFT-28
    def test_late_install_names_the_operator(self):
        self.tools.script(**{"install-complete": [(1,
                                                   [["fatal", "failed to initialize the cluster: Cluster operator ingress is not available"]])] * 99})
        self.api.find(CONFIG, "ClusterOperator", "ingress")["status"]["conditions"][0].update(status="False",
            message="no router runs")
        with mock.patch.object(installer, "INSTALL", 0.5):
            self.assertIn("The operator `ingress` has `Available` `False`: no router runs.",
                          self.fails("openshift.install-failed", self.wait))

    # Proves: CALLS-27, SERVICES-81
    def test_nothing_reads_the_medium(self):
        self.tools.script(**{"bootstrap-complete": [("hangs", [])]})
        log = self.folder / "access.log"
        log.write_text("".join(json.dumps({"time": "2026-12-24T10:00:00+00:00", "path": "/x/metal-%d.iso"
                                           % number, "query": "", "status": 206, "bytes": size}) + "\n"
                               for number, size in ((1, 4096), (2, 4096), (3, 1))))
        with mock.patch.object(main, "UNREAD", -1):
            message = self.fails("calls.medium-not-read", self.wait, accessLog=str(log), path="/x")
        self.assertIn("Machine/metal-3 within", message)
        self.assertNotIn("metal-1", message)

    # Proves: OPENSHIFT-30
    def test_login_of_another_cluster(self):
        self.tools.script(certificate="T1RIRVI=")
        before = pathlib.Path(self.record["kubeconfig"]).read_text()
        self.fails("openshift.install-failed", self.wait)
        self.assertEqual(before, pathlib.Path(self.record["kubeconfig"]).read_text())


class Proof(Case):
    def setUp(self):
        super().setUp()
        self.record = {"kubeconfig": self.api.kubeconfig, "clusterID": ID}

    def read(self, spec=None):
        return main.read(self.call("read", spec))

    # Proves: OPENSHIFT-27, OPENSHIFT-143, CALLS-4, CLUSTERS-14
    def test_present(self):
        found = self.read()
        self.assertEqual("present", found.name, found.reason)
        self.assertEqual({"clusterID": ID, "apiURL": "https://api.east.clusters.example.com:6443",
                          "appsDomain": "apps.east.clusters.example.com",
                          "kubernetesVersion": "1.35.2"}, {name: value for name, value in found.outputs.items()
                                                           if name != "declared"})
        spec = given.physical()
        wanted = {"version": spec["version"], "config.channel": "stable-4.22",
                  "endpoints.api.address": "203.0.113.100", "endpoints.ingress.address": "203.0.113.101",
                  "networks.pods": spec["networks"]["pods"], "networks.services": spec["networks"]["services"],
                  "config.ovnKubernetesConfig": spec["config"]["ovnKubernetesConfig"],
                  "config.kubelet.autoSizingReserved": True}
        wanted.update({"nodes[name=master-%d].role" % number: "controlPlane" for number in (1, 2, 3)})
        self.assertEqual({"KubernetesCluster.spec." + name: value for name, value in wanted.items()},
                         found.outputs["declared"])
        spec["nodes"][0]["fqdn"] = NAMES[int(spec["nodes"][0]["name"][-1]) - 1]
        self.assertEqual(spec["nodes"][0]["fqdn"], self.read(spec).outputs["declared"][
            "KubernetesCluster.spec.nodes[name=%s].fqdn" % spec["nodes"][0]["name"]])

    # Proves: OPENSHIFT-143, BUILD-19
    def test_the_channel_after_a_wait_that_was_cut(self):
        """The cluster went on by itself, and has the channel of the installer. Only `create` is missing."""
        name, spec = "KubernetesCluster.spec.config.channel", given.physical()
        self.assertNotEqual(spec["config"]["channel"], self.api.version["spec"]["channel"])
        self.assertEqual(self.api.version["spec"]["channel"], self.read().outputs["declared"][name])
        del self.record["clusterID"]
        self.assertEqual(spec["config"]["channel"], self.read().outputs["declared"][name])
        del spec["config"]["channel"]
        self.assertNotIn(name, self.read(spec).outputs["declared"])

    # Proves: CLUSTERS-33, CALLS-4
    def test_the_endpoints_of_one_member(self):
        for name in NAMES:
            self.api.drop(self.api.find("v1", "Node", name))
        self.api.make("v1", "Node", "node-1.east.clusters.example.com", labels={"node-role.kubernetes.io/master": ""},
                      status={"conditions": [{"type": "Ready", "status": "True"}],
                              "addresses": [{"type": "Hostname", "address": "node-1"},
                                            {"type": "InternalIP", "address": "203.0.113.81"}]})
        spec = given.virtual()

        def endpoints():
            return {name.partition(".endpoints.")[2]: value for name, value in self.read(spec).outputs["declared"].items()
                    if ".endpoints." in name}

        self.assertEqual({}, endpoints())
        spec["endpoints"] = {name: {"address": "203.0.113.81"} for name in ("api", "ingress")}
        self.assertEqual({"api.address": "203.0.113.81", "ingress.address": "203.0.113.81"}, endpoints())

    # Proves: CALLS-4
    def test_what_the_input_leaves_out(self):
        """`capture` lists only what somebody changed since the install."""
        spec = given.physical()
        del spec["networks"], spec["config"]["channel"], spec["config"]["kubelet"], spec["config"]["ovnKubernetesConfig"]
        network = self.api.find(CONFIG, "Network", "cluster")["status"]
        network.update(clusterNetwork=[{"cidr": "10.128.0.0/14", "hostPrefix": 23}], serviceNetwork=["172.30.0.0/16"])
        ovn = self.api.find(OPERATOR, "Network", "cluster")["spec"]["defaultNetwork"]["ovnKubernetesConfig"]
        ovn.update(mtu=1400, gatewayConfig={"routingViaHost": False, "ipForwarding": ""})
        kubelet = [one for one in self.api.objects.values() if one["kind"] == "KubeletConfig"]
        for one in kubelet:
            self.api.drop(one)

        def extra():
            return {name.partition(".spec.")[2]: value for name, value in self.read(spec).outputs["declared"].items()
                    if not name.endswith((".version", ".role", ".address"))}

        self.assertEqual({}, extra())
        self.api.version["spec"]["channel"] = "fast-4.22"
        network.update(clusterNetwork=[{"cidr": "10.128.0.0/14", "hostPrefix": 24}], serviceNetwork=["198.19.0.0/20"])
        ovn["gatewayConfig"]["routingViaHost"] = True
        for one in kubelet:
            self.api.put(one)
        self.assertEqual({"config.channel": "fast-4.22", "networks.pods": [{"cidr": "10.128.0.0/14", "hostPrefix": 24}],
                          "networks.services": ["198.19.0.0/20"], "config.kubelet.autoSizingReserved": True,
                          "config.ovnKubernetesConfig": {"gatewayConfig": {"routingViaHost": True}}}, extra())
        ovn["mtu"] = 1300
        self.assertEqual({"mtu": 1300, "gatewayConfig": {"routingViaHost": True}}, extra()["config.ovnKubernetesConfig"])

    # Proves: OPENSHIFT-27, BUILD-14, CLUSTERS-11, CLUSTERS-15
    def test_partial(self):
        def drop(version, kind, name, namespace=None):
            return lambda: self.api.drop(self.api.find(version, kind, name, namespace))

        def conditions(kind, name, version=CONFIG):
            return self.api.find(version, kind, name)["status"]["conditions"]

        for text, change in {
                "`%s` did not join" % NAMES[0]: drop("v1", "Node", NAMES[0]),
                "`%s` is not ready" % NAMES[1]: lambda: conditions("Node", NAMES[1],
                    "v1")[0].update(status="Unknown"),
                "`%s` has the role `worker`" % NAMES[2]: lambda: self.api.find("v1", "Node",
                    NAMES[2])["metadata"].update(labels={}),
                "the node `x.example.com` is not declared": lambda: self.api.make("v1", "Node",
                    "x.example.com"),
                "`etcd` has `Degraded` `True`": lambda: conditions("ClusterOperator",
                    "etcd")[1].update(status="True"),
                "it reports `Completed` of 4.22.24": lambda: self.api.version["status"]["history"].insert(0,
                    {"state": "Completed", "version": "4.22.24"}),
                "it reports `Partial` of 4.22.23": lambda: self.api.version["status"]["history"].insert(0,
                    {"state": "Partial", "version": "4.22.23"}),
                "owner mark is not there": drop("v1", "ConfigMap", "bootwright-owner", "kube-system")}.items():
            change()
            found = self.read()
            self.assertEqual("partial", found.name)
            self.assertIn(text, found.reason)
        self.assertEqual("4.22.24", found.outputs["declared"]["KubernetesCluster.spec.version"])
        drop(CONFIG, "ClusterVersion", "version")()
        self.assertEqual("partial", self.read().name)

    # Proves: CLUSTERS-14, SAFETY-3, OPENSHIFT-16
    def test_who_it_is(self):
        self.record["clusterID"] = "another"
        self.assertEqual("foreign", self.read().name)
        # Before the first wait ended, only the mark says whose cluster answers.
        del self.record["clusterID"]
        self.assertEqual("present", self.read().name)
        self.api.find("v1", "ConfigMap", "bootwright-owner",
                      "kube-system")["data"]["owner"] = "fedcba9876543210/KubernetesCluster/east"
        self.assertEqual("foreign", self.read().name)
        before = json.dumps(self.api.objects)
        self.fails("safety.foreign", main.create, self.call("create"))
        self.assertEqual(before, json.dumps(self.api.objects))
        for answer in (self.api.status(401, "Unauthorized", "You must be logged in to the server"), None,
                       self.api.status(503, "ServiceUnavailable")):
            self.api.broken = [("GET", answer)] * 3
            with self.assertRaises(NoAnswer):
                self.read()
        self.record.clear()
        self.assertEqual("absent", self.read().name)

    # Proves: OPENSHIFT-27
    def test_create(self):
        self.api.broken = [("GET", None),
                           ("PATCH", self.api.status(422, "Invalid", "the server rejected our request"))]
        conditions = self.api.find(CONFIG, "ClusterOperator", "ingress")["status"]["conditions"]
        conditions[1]["status"] = "True"
        self.assertIn("operator `ingress`", self.fails("openshift.install-failed", main.create,
                                                       self.call("create")))
        # Both are set at once, and not only when the cluster is complete.
        self.assertEqual(("eus-4.22", {"disable": True}), (self.api.version["spec"]["channel"], self.api.aggregation))
        conditions[1]["status"] = "False"
        main.create(self.call("create"))
        spec = given.physical()
        del spec["config"]["channel"]
        main.create(self.call("create", spec))
        self.assertEqual("stable-4.22", self.api.version["spec"]["channel"])

    # Proves: OPENSHIFT-158
    def test_who_may_use_the_operators(self):
        call = self.call("create")
        main.create(call)
        self.assertEqual(({"disable": True}, []), (self.api.aggregation, call.notes))
        # What else is set there stays, also when the object changes meanwhile.
        self.api.make(OLM, "OLMConfig", "cluster", spec={"features": {"disableCopiedCSVs": True}})
        self.api.broken = [("PATCH", self.api.status(422, "Invalid", "the server rejected our request"))]
        main.create(self.call("create"))
        self.assertEqual({"features": {"disableCopiedCSVs": True, "roleAggregation": {"disable": True}}},
                         self.api.find(OLM, "OLMConfig", "cluster")["spec"])
        count = self.api.count
        main.create(self.call("create"))
        self.assertEqual(count, self.api.count)
        # A real refusal ends it at once, with its reason.
        self.api.make(OLM, "OLMConfig", "cluster")
        self.api.broken = [("PATCH", self.api.status(403, "Forbidden", "not for you"))]
        self.assertIn("not for you", self.fails("build.failed", main.create, self.call("create")))
        # The cluster creates the object some time after its API answers.
        self.api.drop(self.api.find(OLM, "OLMConfig", "cluster"))
        self.assertIn("`OLMConfig`", self.fails("openshift.install-failed", main.create, self.call("create")))

    # Proves: OPENSHIFT-158
    def test_a_release_without_that_field(self):
        self.api.knows_aggregation = False
        call = self.call("create")
        main.create(call)
        self.assertIsNone(self.api.aggregation)
        (note,) = call.notes
        for part in ("OpenShift %s" % given.VERSION, "`admin` or `edit`", "RHSB-2026-022", "an update does not do it"):
            self.assertIn(part, note["message"])

    def remove(self, spec=None, broken=()):
        """Gives what the nodes got, and what `remove` said. A node of `broken` answers with that text or that error."""
        got, broken = [], dict(broken)
        together = threading.Barrier(3 - len(broken))

        def debug(node, words):
            if node in broken:
                if isinstance(broken[node], Exception):
                    raise broken[node]
                return run.Result(1, "", broken[node])
            # Each one waits for the others: this only ends when all of them run at the same time.
            together.wait(10)
            got.append((" ".join(words), node))
            return run.Result(0, "", "Starting pod/debug ...\nRemoving debug pod ...")

        self.api.debug = debug
        call = self.call("remove", spec)

        def notes():
            return " ".join(one["message"] for one in call.notes)

        with mock.patch.object(shutdown, "pause", lambda seconds: got.append(("pause", seconds, notes()))):
            main.remove(call)
        # The notes are out before the delay, and it comes last. Without a node that goes off there is none.
        pauses = [got.pop()] if got and got[-1][0] == "pause" else []
        self.assertEqual([("pause", 120, notes())] if got else [], pauses)
        return got, notes()

    # Proves: OPENSHIFT-155, MACHINES-113
    def test_remove(self):
        got, said = self.remove()
        # First every node has the image of the command. Then all of them get it, long before the first one goes.
        self.assertEqual([("chroot /host true", name) for name in NAMES], sorted(got[:3]))
        self.assertEqual([("chroot /host shutdown -h 2", name) for name in NAMES], sorted(got[3:]))
        self.assertEqual("", said)
        self.assertLess(shutdown.COMMAND, shutdown.DELAY * 60)

    # Proves: OPENSHIFT-155, MACHINES-106
    def test_remove_leaves_what_is_no_member(self):
        self.api.make("v1", "Node", "x.example.com")
        self.api.find("v1", "Node", NAMES[1])["status"]["conditions"][0]["status"] = "Unknown"
        asked = {NAMES[1]: AssertionError("others can use this machine now")}
        got, said = self.remove(broken=asked)
        self.assertEqual({NAMES[0], NAMES[2]}, {node for _, node in got})
        self.assertIn("`%s` is no ready node" % NAMES[1], said)
        self.assertIn("The node `x.example.com` is not declared", said)
        self.api.drop(self.api.find("v1", "Node", NAMES[1]))
        self.assertIn("`%s` is no ready node" % NAMES[1], self.remove(broken=asked)[1])

    # Proves: OPENSHIFT-155
    def test_remove_goes_on_without_a_node_that_does_not_answer(self):
        for answer in ("Error from server: error dialing backend: dial tcp 203.0.113.71:10250: connect: no route to host",
                       "chroot: failed to run command", Failure("calls.time-limit", "`oc` did not end in time.")):
            got, said = self.remove(broken={NAMES[0]: answer})
            self.assertEqual([NAMES[1], NAMES[2]], sorted(node for words, node in got if "shutdown" in words))
            self.assertIn("`%s` did not take the command" % NAMES[0], said)

    # Proves: OPENSHIFT-155, CLUSTERS-14
    def test_remove_proves_the_cluster_first(self):
        def nothing(**about):
            got, said = self.remove(**about)
            self.assertEqual([], got)
            return said

        # The rest of an interrupted `remove`: enough members are off that the API is silent. Then the core looks at each one.
        for answer in None, self.api.status(503, "ServiceUnavailable"), self.api.status(401, "Unauthorized", "You must be logged in"):
            self.api.broken = [("GET", answer)] * 3
            self.assertIn("No member was shut down", nothing())
            self.api.broken = []
        owner = self.api.find("v1", "ConfigMap", "bootwright-owner", "kube-system")
        owner["data"]["owner"] = "fedcba9876543210/KubernetesCluster/east"
        self.fails("safety.foreign", self.remove)
        owner["data"]["owner"] = given.MARK
        self.record["clusterID"] = "another"
        self.fails("safety.foreign", self.remove)
        # The install never ended, and neither the identity nor the mark says whose cluster this is.
        del self.record["clusterID"]
        self.api.drop(owner)
        self.assertIn("No member was shut down", nothing())
        self.assertEqual("", nothing(spec={"managed": False, "extension": "openshift", "version": given.VERSION,
                                           "kubeconfigRef": "login"}))
        self.record.clear()
        self.assertEqual("", nothing())

    # Proves: OPENSHIFT-128, CLUSTERS-27, CLUSTERS-31
    def test_cluster_of_others(self):
        spec = {"managed": False, "extension": "openshift", "version": given.VERSION, "kubeconfigRef": "login"}

        def read():
            call = self.call("read", spec)
            call.secrets["login"] = {"kubeconfig": self.api.kubeconfig}
            return main.read(call)

        identity = self.api.find("v1", "Namespace", "kube-system")["metadata"]["uid"]
        self.fails("clusters.wrong-product", self.without_version, read)
        self.record = {}
        found = read()
        self.assertEqual(("present", {"clusterID": identity, "apiURL": self.api.server.url,
                                      "appsDomain": "apps.east.clusters.example.com",
                                      "kubernetesVersion": "1.35.2"}), (found.name, found.outputs))
        self.record = {"clusterID": "another"}
        self.assertEqual("foreign", read().name)

    def without_version(self, read):
        one = self.api.version
        self.api.drop(one)
        try:
            read()
        finally:
            self.api.put(one)


if __name__ == "__main__":
    unittest.main()
