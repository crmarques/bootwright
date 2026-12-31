import contextlib
import copy
import io
import itertools
import pathlib
import re
import sys
import tempfile
import unittest
from unittest import mock

sys.path[:0] = [str(pathlib.Path(__file__).resolve().parent),
                str(pathlib.Path(__file__).resolve().parents[2] / "openshift" / "tests")]
import fake_api  # noqa: E402
import fake_host  # noqa: E402
from fake_host import CDI, CLASS, NETWORK, SPACE, VM  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import kube, wait  # noqa: E402
from bootwright.call import Failure, NoAnswer, Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from lib import machine  # noqa: E402
from MachineProvider import main  # noqa: E402

MARK = "0123456789abcdef/Machine/hub-1"
PROVIDER = {
    "extension": "kubevirt",
    "config": {"hostClusterRef": "ocp", "namespace": SPACE, "namespaceLabels": {"networks": "platform"},
               "storageClassName": CLASS},
    "machineProfiles": [{"name": "small", "cpu": 4, "memoryMiB": 16384, "diskGiB": 100},
                        {"name": "master", "cpu": 8, "memoryMiB": 32768, "diskGiB": 120}],
    "networkAttachments": [{"name": "machines", "untaggedNetworkRef": "machine",
                            "config": {"hostNetwork": {"kind": "ClusterUserDefinedNetwork", "name": NETWORK}}}]}
SPEC = {"hardware": {"providerRef": "kubevirt", "profileRef": "master",
                     "nics": [{"name": "eth0", "macAddress": "02:00:5e:00:53:01"}, {"name": "eth1"}]},
        "os": {"clusterInstalled": {}}}


class Machine(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.folder = tempfile.TemporaryDirectory()
        cls.key, cls.cert = certificate(cls.folder.name)
        cls.iso = pathlib.Path(cls.folder.name, "hub-1.iso")
        cls.iso.write_bytes(b"boot image")

    @classmethod
    def tearDownClass(cls):
        cls.folder.cleanup()

    def setUp(self):
        self.host, self.record = fake_host.Host(self.folder.name, self.key, self.cert), {}
        self.addCleanup(self.host.server.stop)
        self.client = fake_api.STAND_IN
        for patch in (mock.patch.object(machine, "EVERY", 0.05), mock.patch.object(kube, "EVERY", 0.05),
                      self.host.client()):
            patch.start()
            self.addCleanup(patch.stop)

    def call(self, operation, provider=PROVIDER, spec=SPEC, **inputs):
        objects = {"MachineProvider/kubevirt": {"spec": provider},
                   "KubernetesCluster/ocp": {"spec": {"managed": True, "extension": "openshift", "version": "4.22.22"},
                                             "facts": {"kubeconfig": self.host.kubeconfig}}}
        return FakeCall(operation, "Machine/hub-1", spec=spec, objects=objects, inputs=inputs,
                        record=dict(self.record), tools={"kubectl": self.client})

    def do(self, operation, **inputs):
        call = self.call(operation, **inputs)
        found = getattr(main, operation)(call)
        if operation != "read":
            self.record.update(call.kept)
        return found

    def start(self):
        return self.do("start", medium={"file": str(self.iso)})

    def refused(self, code, operation, **inputs):
        before = dict(self.host.objects)
        with self.assertRaises(Failure) as caught:
            self.do(operation, **inputs)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        self.assertEqual(before, self.host.objects)
        return caught.exception.message

    @staticmethod
    def hurry():
        """The clock goes fast here."""
        return mock.patch.object(wait, "pause", lambda _: setattr(wait.time, "now", wait.time.now + 60))

    @property
    def machine(self):
        return self.host.find(VM, "VirtualMachine", "hub-1", SPACE)

    def volume(self, name):
        return self.host.find(CDI, "DataVolume", "hub-1-" + name, SPACE)

    def claim(self, name):
        return self.host.find("v1", "PersistentVolumeClaim", "hub-1-" + name, SPACE)

    # Proves: KUBEVIRT-9, KUBEVIRT-10, KUBEVIRT-11, KUBEVIRT-17, PROVIDERS-45, PROVIDERS-67, PROVIDERS-68, PROVIDERS-69, CLUSTERS-34
    def test_create(self):
        self.assertEqual("absent", self.do("read").name)
        self.do("create", spread={"group": "hub/controlPlane", "enforcement": "required"})
        spec = self.machine["spec"]
        self.assertEqual("Manual", spec["runStrategy"])
        disk = spec["dataVolumeTemplates"][0]
        self.assertEqual({"source": {"blank": {}}, "storage": {"storageClassName": CLASS,
            "resources": {"requests": {"storage": "120Gi"}}}}, disk["spec"])
        inner = spec["template"]["spec"]
        self.assertEqual(({"cores": 8, "sockets": 1, "threads": 1}, "32Gi", False, "LiveMigrate"), (
            inner["domain"]["cpu"], inner["domain"]["memory"]["guest"],
            inner["domain"]["firmware"]["bootloader"]["efi"]["secureBoot"], inner["evictionStrategy"]))
        self.assertEqual([{"name": "root", "bootOrder": 1, "disk": {"bus": "virtio"}}],
                         inner["domain"]["devices"]["disks"])
        self.assertEqual(SPACE + "/" + NETWORK, inner["networks"][1]["multus"]["networkName"])
        first, second = [one["macAddress"] for one in inner["domain"]["devices"]["interfaces"]]
        self.assertEqual("02:00:5e:00:53:01", first)
        self.assertRegex(second, "^02(:[0-9a-f]{2}){5}$")
        self.assertEqual([first, second], self.record["macAddresses"])
        self.assertEqual(second, machine.mac_addresses(self.call("create"))[1])
        term = inner["affinity"]["podAntiAffinity"]["requiredDuringSchedulingIgnoredDuringExecution"][0]
        self.assertEqual("kubernetes.io/hostname", term["topologyKey"])
        self.assertEqual(spec["template"]["metadata"]["labels"], term["labelSelector"]["matchLabels"])
        space = self.host.find("v1", "Namespace", SPACE)
        self.assertEqual({"networks": "platform"}, space["metadata"]["labels"])
        for one in (self.machine, disk, space):
            self.assertEqual(MARK, one["metadata"]["annotations"]["bootwright.io/owner"])
        found = self.do("read")
        self.assertEqual(("present", "off", "empty"), (found.name, found.outputs["power"],
                                                       found.outputs["medium"]))
        self.assertEqual({"Machine.spec.hardware.profileRef": "master",
                          "Machine.spec.hardware.nics[name=eth0].macAddress": first},
                         found.outputs["declared"])
        # A person made it larger: no profile has this size.
        self.machine["spec"]["template"]["spec"]["domain"]["cpu"]["cores"] = 16
        self.assertNotIn("Machine.spec.hardware.profileRef", self.do("read").outputs["declared"])

    # Proves: KUBEVIRT-17, CALLS-4
    def test_the_attachment_of_a_nic_that_names_one(self):
        self.do("create")
        other = {"name": "storage", "untaggedNetworkRef": "storage",
                 "config": {"hostNetwork": {"kind": "ClusterUserDefinedNetwork", "name": "storage-network"}}}
        provider = dict(PROVIDER, networkAttachments=PROVIDER["networkAttachments"] + [other])
        nics = [dict(one, attachmentRef="machines") for one in SPEC["hardware"]["nics"]]
        spec = dict(SPEC, hardware=dict(SPEC["hardware"], nics=nics))

        def real():
            found = self.do("read", provider=provider, spec=spec).outputs["declared"]
            return [found.get("Machine.spec.hardware.nics[name=%s].attachmentRef" % name) for name in ("eth0", "eth1")]

        self.assertEqual(["machines", "machines"], real())
        self.machine["spec"]["template"]["spec"]["networks"][1]["multus"]["networkName"] = SPACE + "/storage-network"
        self.assertEqual(["machines", "storage"], real())

    # Proves: PROVIDERS-42, PROVIDERS-60, KUBEVIRT-9
    def test_host_is_not_ready(self):
        broken = {
            "CDI has no address": lambda host: host.find(CDI, "CDIConfig", "config").pop("status"),
            "offers KVM": lambda host: host.find("v1", "Node",
                                                 "worker-1")["status"]["allocatable"].update(
                                                     {"devices.kubevirt.io/kvm": "0"}),
            "does not offer `ReadWriteMany`": lambda host: host.find(CDI, "StorageProfile",
                CLASS).pop("status"),
            "the network `machine-network`": lambda host: host.find("k8s.ovn.org/v1",
                "ClusterUserDefinedNetwork", NETWORK).pop("status"),
            "has not the label `networks=platform`": lambda host: host.make("v1", "Namespace", SPACE,
                labels={"other": "x"})}
        for change in broken.values():
            change(self.host)
        self.host.kinds.pop(VM)
        with mock.patch.object(machine, "find", return_value=None):
            message = self.refused("kubevirt.host-not-ready", "create")
        for text in list(broken) + ["KubeVirt does not answer"]:
            self.assertIn(text, message)

    # Proves: PROVIDERS-68, KUBEVIRT-11
    def test_nothing_that_is_there_is_taken(self):
        theirs = self.host.make(VM, "VirtualMachine", "hub-1", SPACE,
                                spec={"runStrategy": "Manual", "template": {}})
        self.assertEqual("foreign", self.do("read").name)
        for operation, inputs in (("create", {}), ("start", {"medium": {"file": str(self.iso)}}),
                                  ("eject", {}), ("power", {"state": "off"}), ("remove", {})):
            self.refused("safety.foreign", operation, **inputs)
        self.host.drop(theirs)
        disk = self.host.make("v1", "PersistentVolumeClaim", "hub-1-root", SPACE)
        self.assertEqual("foreign", self.do("read").name)
        self.refused("safety.foreign", "create")
        self.do("remove")
        self.assertIs(disk, self.host.find("v1", "PersistentVolumeClaim", "hub-1-root", SPACE))
        disk["metadata"]["annotations"]["bootwright.io/owner"] = MARK
        self.assertEqual("partial", self.do("read").name)
        self.refused("kubevirt.not-gone", "create")

    # Proves: KUBEVIRT-11, KUBEVIRT-18, PROVIDERS-68
    def test_volume_of_somebody_else_stays(self):
        """It has the name of our medium, and appeared after our machine."""
        self.do("create")
        theirs = self.host.make(CDI, "DataVolume", "hub-1-medium", SPACE, spec={"source": {"blank": {}}})
        self.do("eject")
        self.assertIs(theirs, self.volume("medium"))
        with mock.patch.object(machine, "GONE", 0.3), self.assertRaises(Failure) as caught:
            self.do("remove")
        self.assertEqual("kubevirt.not-gone", caught.exception.code)
        self.assertIsNone(self.machine)
        self.assertIs(theirs, self.volume("medium"))

    # Proves: KUBEVIRT-8
    def test_host_cluster_of_others(self):
        call = self.call("read")
        call.objects["KubernetesCluster/ocp"] = {"spec": {
            "managed": False, "extension": "openshift", "version": "4.22.22", "kubeconfigRef": "login"}}
        call.secrets["login"] = {"kubeconfig": self.host.kubeconfig}
        self.assertEqual("absent", main.read(call).name)

    # Proves: KUBEVIRT-9
    def test_another_machine_makes_the_namespace_first(self):
        self.host.broken = [("POST", self.host.status(409, "AlreadyExists",
                                                      'namespaces "virtual-clusters" already exists'))]
        self.do("create")
        self.assertTrue(self.machine)

    # Proves: KUBEVIRT-11, SAFETY-3
    def test_identity_and_silence(self):
        self.do("create")
        self.machine["metadata"]["uid"] = "uid-of-another"
        self.assertEqual("foreign", self.do("read").name)
        self.refused("safety.foreign", "remove")
        self.host.broken = [("/version", self.host.status(401, "Unauthorized",
                                                          "You must be logged in to the server"))]
        with self.assertRaises(NoAnswer) as caught:
            self.do("read")
        self.assertEqual("kubevirt.no-answer", caught.exception.code)
        # The API breaks down after the login: nothing says that the machine is gone.
        self.host.broken = [(self.host.place(VM, "VirtualMachine", "hub-1", SPACE),
                             self.host.status(503, "ServiceUnavailable"))] * 3
        with mock.patch.object(kube, "pause"), self.assertRaises(NoAnswer):
            self.do("read")

    def test_an_instance_of_somebody_else(self):
        """It has the name of our machine, but runs for another one."""
        self.do("create")
        self.start()
        self.host.find(VM, "VirtualMachineInstance", "hub-1", SPACE)["metadata"]["ownerReferences"][0]["uid"] = "uid-of-another"
        self.assertEqual("foreign", self.do("read").name)
        for operation, inputs in (("power", {"state": "off"}), ("eject", {}), ("remove", {})):
            with self.subTest(operation):
                self.assertIn("does not belong to our virtual machine", self.refused("safety.foreign", operation, **inputs))

    # Proves: PROVIDERS-47, PROVIDERS-64, PROVIDERS-71, KUBEVIRT-10, KUBEVIRT-14, KUBEVIRT-15, KUBEVIRT-16
    def test_install_of_a_cluster_member(self):
        self.do("create")
        self.start()
        self.assertEqual({"hub-1-medium": b"boot image"}, self.host.uploaded)
        self.assertEqual("hub-1-medium", self.record["medium"])
        self.assertRegex(self.record["started"], r"^20\d\d-\d\d-\d\dT\d\d:\d\d:\d\dZ$")
        devices = self.machine["spec"]["template"]["spec"]["domain"]["devices"]
        self.assertEqual({"name": "medium", "bootOrder": 2, "cdrom": {"bus": "sata"}}, devices["disks"][1])
        self.assertEqual("Manual", self.machine["spec"]["runStrategy"])
        self.assertEqual(MARK, self.volume("medium")["metadata"]["annotations"]["bootwright.io/owner"])
        found = self.do("read")
        self.assertEqual(("partial", "on", "ours"), (found.name, found.outputs["power"],
                                                     found.outputs["medium"]))
        self.refused("safety.machine-on", "start", medium={"file": str(self.iso)})

        for _ in range(2):
            self.do("eject")
            self.assertEqual("Always", self.machine["spec"]["runStrategy"])
            self.assertEqual([self.host.running("hub-1")["metadata"]["uid"]],
                             [one["uid"] for one in self.volume("medium")["metadata"]["ownerReferences"]])
        found = self.do("read")
        self.assertEqual(("present", "on", "empty"), (found.name, found.outputs["power"],
                                                      found.outputs["medium"]))
        self.host.broken = [("PUT", self.host.status(503, "ServiceUnavailable"))]
        self.host.shutdown = 290  # a node of a cluster ends many containers first
        self.do("power", state="stop")
        self.assertIsNone(self.volume("medium"))
        self.assertEqual([], self.host.accidents)

    # Proves: KUBEVIRT-10, KUBEVIRT-18
    def test_a_process_that_does_not_end(self):
        def pause(_):
            wait.time.now += 10
            self.host.passes(10)

        for operation, inputs in (("power", {"state": "off"}), ("remove", {})):
            self.do("create")
            self.start()
            self.host.hangs = True
            with mock.patch.object(wait, "pause", pause):
                self.do(operation, **inputs)
            self.assertIsNone(self.host.running("hub-1"))
            self.host.hangs = False
            self.do("remove")
        self.assertEqual([], self.host.accidents)

    # Proves: KUBEVIRT-12
    @unittest.skipUnless(fake_api.REAL, "neither `oc` nor `kubectl` is on this host")
    def test_real_client(self):
        """The arguments and the answers fit the real client, also the start, which wants `Accept: */*`. The log has all
        its calls, and no token."""
        self.client, log = fake_api.REAL, io.StringIO()
        with contextlib.redirect_stderr(log):
            self.do("create")
            self.start()
        # No other program than the client runs.
        self.assertEqual({fake_api.REAL}, set(re.findall(r"^\[.*?\] \$ (\S+)", log.getvalue(), re.MULTILINE)))
        self.assertIn(" create -f - -o json", log.getvalue())
        self.assertEqual((1, {"hub-1-medium": b"boot image"}), (len(self.host.tokens), self.host.uploaded))
        self.assertNotIn("token-1-of-an-upload", log.getvalue())
        self.assertTrue(self.host.running("hub-1"))
        self.do("remove")
        self.assertIsNone(self.machine)

    # Proves: PROVIDERS-64, KUBEVIRT-15, KUBEVIRT-16, HANDOVER-12
    def test_install_of_an_operating_system(self):
        self.do("create")
        self.start()
        self.host.shuts_down(self.host.running("hub-1"))
        self.assertEqual("Manual", self.machine["spec"]["runStrategy"])
        self.assertEqual("off", self.do("read").outputs["power"])
        self.do("eject")
        self.assertEqual((None, None), (self.volume("medium"), self.claim("medium")))
        self.assertIsNone(self.host.running("hub-1"))
        for _ in range(2):
            self.do("power", state="on")
            self.assertEqual("Always", self.machine["spec"]["runStrategy"])
            self.assertTrue(self.host.running("hub-1"))
        self.host.shuts_down(self.host.running("hub-1"))  # its node was shut down in order
        self.assertTrue(self.host.running("hub-1"))
        self.do("power", state="off")
        self.do("power", state="off")
        self.assertEqual("off", self.do("read").outputs["power"])

    # Proves: KUBEVIRT-14, KUBEVIRT-16, KUBEVIRT-18, KUBEVIRT-20
    def test_a_moment_before_the_next_start(self):
        """The guest turned itself off, as at the shutdown of a cluster, and the host cluster is about to start it again."""
        self.do("create")
        self.start()
        self.do("eject")
        for state in "stop", "off":
            self.host.late = True
            self.host.shuts_down(self.host.running("hub-1"))
            self.assertIsNone(self.host.running("hub-1"))
            self.assertEqual("on", self.do("read").outputs["power"])
            self.refused("safety.machine-on", "start", medium={"file": str(self.iso)})
            self.do("power", state=state)
            self.host.late = False
            self.host.control()
            self.assertIsNone(self.host.running("hub-1"))
            self.assertEqual("off", self.do("read").outputs["power"])
            self.do("power", state="on")
            self.assertEqual("Always", self.machine["spec"]["runStrategy"])
        self.host.late = True
        self.host.shuts_down(self.host.running("hub-1"))
        self.do("remove")
        self.assertEqual("absent", self.do("read").name)

    # Proves: KUBEVIRT-21
    def test_a_start_without_an_answer(self):
        self.do("create")
        self.host.silent = True
        self.start()
        self.assertEqual((False, None), (self.host.silent, self.host.running("hub-1")))
        self.assertEqual(("off", "ours"), tuple(self.do("read").outputs[name] for name in ("power", "medium")))
        # The instance that ended before this call is not the one that it starts.
        self.do("power", state="on")
        self.assertTrue(self.host.running("hub-1"))
        self.host.running("hub-1")["status"]["phase"] = "Failed"
        self.do("power", state="on")
        self.assertEqual("Running", self.host.running("hub-1")["status"]["phase"])

    # Proves: KUBEVIRT-21
    def test_a_start_that_did_not_arrive(self):
        self.do("create")
        self.host.silent = "another"
        self.start()
        self.assertFalse(self.host.silent)
        self.assertTrue(self.host.running("hub-1"))

    # Proves: KUBEVIRT-15
    def test_somebody_else_holds_the_medium(self):
        self.do("create")
        self.start()
        self.host.shuts_down(self.host.running("hub-1"))
        self.host.held.add("hub-1-medium")
        for _ in range(2):  # the second time, the data volume is gone already
            with self.hurry(), self.assertRaises(Failure) as caught:
                self.do("eject")
            self.assertEqual("kubevirt.not-gone", caught.exception.code)
            self.assertIn("PersistentVolumeClaim/hub-1-medium", caught.exception.message)
        self.host.held.clear()
        self.do("eject")
        self.assertIsNone(self.claim("medium"))
        self.assertTrue(self.claim("root"))

    # Proves: KUBEVIRT-14
    def test_medium_of_somebody_else(self):
        self.do("create")
        inner = self.machine["spec"]["template"]["spec"]
        inner["domain"]["devices"]["disks"].append({"name": "tools", "cdrom": {"bus": "sata"}})
        inner["volumes"].append({"name": "tools", "containerDisk": {"image": "registry.example.com/tools"}})
        self.assertEqual("foreign", self.do("read").outputs["medium"])
        self.refused("kubevirt.foreign-medium", "start", medium={"file": str(self.iso)})
        self.do("eject")
        self.assertIn("tools", [one["name"] for one in inner["domain"]["devices"]["disks"]])

    # Proves: PROVIDERS-45, KUBEVIRT-13
    def test_start_fails_with_a_reason(self):
        self.do("create")
        self.host.unschedulable = "0/3 nodes are available: 3 node(s) did not match pod anti-affinity rules."
        with mock.patch.object(machine, "POWER", 0.3), self.assertRaises(Failure) as caught:
            self.start()
        self.assertEqual("kubevirt.not-running", caught.exception.code)
        self.assertIn("did not match pod anti-affinity rules", caught.exception.message)
        self.host.stop("hub-1", SPACE, {})
        self.do("eject")
        self.host.make("v1", "PersistentVolumeClaim", "hub-1-medium", SPACE)
        with mock.patch("lib.media.CLAIM", 0.2), self.assertRaises(Failure) as caught:
            self.start()
        self.assertEqual("kubevirt.not-gone", caught.exception.code)

    def posts(self):
        return [path for method, path, _, _ in self.host.server.requests if method == "POST"]

    # Proves: PROVIDERS-47
    def test_upload_that_can_go_on(self):
        self.do("create")
        real, lost = self.host.upload, [True]

        def upload(handler, method, *rest):
            """The file arrives, and its answer does not."""
            found = real(handler, method, *rest)
            return None if method == "POST" and lost and lost.pop() else found

        self.host.trouble = [("HEAD", (503, {}, b"")), ("HEAD", None), ("POST", (504, {}, b""))]
        with mock.patch.object(self.host, "upload", upload):
            self.start()
        self.assertEqual(["/v1beta1/upload-async"] * 2, self.posts())
        self.assertEqual({"hub-1-medium": b"boot image"}, self.host.uploaded)
        self.do("remove")
        self.host.server.requests.clear()
        self.host.old = True
        self.do("create")
        self.start()
        self.assertEqual(["/v1beta1/upload"], self.posts())

    # Proves: PROVIDERS-47
    def test_upload_while_the_certificate_of_the_ingress_changes(self):
        self.do("create")
        ingress = self.host.find("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed")["data"]
        self.host.authority, ingress["ca-bundle.crt"] = ingress["ca-bundle.crt"], pathlib.Path(certificate(self.folder.name, "other")[1]).read_text()
        self.start()
        self.assertEqual((2, 1), (len(self.host.tokens), len(self.posts())))
        self.assertEqual({"hub-1-medium": b"boot image"}, self.host.uploaded)

    # Proves: PROVIDERS-47, TRUST-7
    def test_upload_that_must_not_go_on(self):
        self.do("create")
        # A wrong certificate is one that stays wrong.
        hurry = self.hurry()
        hurry.start()
        self.addCleanup(hurry.stop)
        ingress = self.host.find("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed")["data"]
        config = self.host.find(CDI, "CDIConfig", "config")["status"]
        address = config["uploadProxyURL"]
        other = pathlib.Path(certificate(self.folder.name, "other")[1]).read_text()
        elsewhere = (307, {"Location": self.host.server.url + "/elsewhere"}, b"")
        for change, code in ((lambda: ingress.update({"ca-bundle.crt": other}), "trust.tls-verification-failed"),
                             (lambda: config.update(uploadProxyURL=""), "kubevirt.upload-failed"),
                             (lambda: self.host.trouble.append(("HEAD", elsewhere)), "kubevirt.upload-failed"),
                             (lambda: self.host.trouble.append(("POST", elsewhere)), "kubevirt.upload-failed"),
                             (lambda: self.host.trouble.append(("HEAD", (401, {}, b""))), "kubevirt.upload-failed")):
            change()
            with self.assertRaises(Failure) as caught:
                self.start()
            self.assertEqual(code, caught.exception.code)
            self.assertNotIn("of-an-upload", caught.exception.message + str(caught.exception.detail))
            ingress["ca-bundle.crt"], config["uploadProxyURL"] = pathlib.Path(self.cert).read_text(), address
        self.assertEqual(({}, []), (self.host.uploaded, self.host.trouble))
        self.assertNotIn("/elsewhere", [path for _, path, _, _ in self.host.server.requests])
        # Nothing is asked without TLS, whatever the host cluster says.
        config["uploadProxyURL"] = "http://" + address
        self.start()
        self.assertTrue(self.host.uploaded)

    # Proves: KUBEVIRT-19
    def test_a_new_try_gets_an_empty_disk(self):
        self.do("create")
        first = self.volume("root")["metadata"]["uid"]
        self.start()
        self.assertEqual(first, self.volume("root")["metadata"]["uid"])
        self.host.shuts_down(self.host.running("hub-1"))
        self.start()
        self.assertNotEqual(first, self.volume("root")["metadata"]["uid"])
        self.assertEqual("Manual", self.machine["spec"]["runStrategy"])
        self.assertEqual([], self.host.accidents)

    # Proves: KUBEVIRT-18, PROVIDERS-8, PROVIDERS-48, PROVIDERS-72, CALLS-5
    def test_remove(self):
        self.do("create")
        self.start()
        self.do("remove")
        self.assertEqual([], [one["kind"] for one in self.host.objects.values()
                              if one["metadata"]["name"].startswith("hub-1")])
        self.assertEqual([], self.host.accidents)
        self.assertTrue(self.host.find("v1", "Namespace", SPACE))
        self.assertEqual("absent", self.do("read").name)
        self.do("remove")
        self.host.make(CDI, "DataVolume", "hub-1-medium", SPACE, annotations={"bootwright.io/owner": MARK},
                       spec={"source": {"upload": {}}})
        self.do("remove")
        self.assertIsNone(self.volume("medium"))
        self.do("create")
        self.volume("root")["metadata"]["finalizers"] = ["example.com/in-use"]
        with mock.patch.object(machine, "GONE", 0.3), self.assertRaises(Failure) as caught:
            self.do("remove")
        self.assertEqual("kubevirt.not-gone", caught.exception.code)
        self.assertIn("hub-1-root", caught.exception.message)

    # Proves: KUBEVIRT-18, CLUSTERS-22
    def test_a_removal_that_was_cut_after_the_machine(self):
        """A machine that is gone is off. The core asks for this proof before it lets the cluster of the machine go."""
        self.do("create")
        self.start()
        for path in [path for path, one in self.host.objects.items() if one["kind"] in ("VirtualMachine", "VirtualMachineInstance")]:
            del self.host.objects[path]
        found = self.do("read")
        self.assertEqual(("partial", "off"), (found.name, found.outputs.get("power")))
        for state in "off", "stop":
            self.do("power", state=state)
        with self.assertRaises(Failure):
            self.do("power", state="on")
        self.do("eject")
        self.do("remove")
        self.assertEqual("absent", self.do("read").name)

    # Proves: KUBEVIRT-18
    def test_an_instance_that_lost_its_machine(self):
        """A deletion with `--cascade=orphan` leaves the guest running. Its disks would go as soon as it stops."""
        self.do("create")
        self.start()
        self.host.objects = {path: one for path, one in self.host.objects.items() if one["kind"] != "VirtualMachine"}
        before = dict(self.host.objects)
        self.assertEqual(("partial", "on"), (lambda found: (found.name, found.outputs.get("power")))(self.do("read")))
        with self.assertRaises(Failure) as caught:
            self.do("remove")
        self.assertEqual("kubevirt.not-gone", caught.exception.code)
        self.assertIn("VirtualMachineInstance/hub-1 still runs", caught.exception.message)
        self.assertEqual(before, self.host.objects)
        for path in [path for path, one in before.items() if one["kind"] == "VirtualMachineInstance"]:  # a person deletes it
            del self.host.objects[path]
        self.assertEqual("off", self.do("read").outputs["power"])
        self.do("remove")
        self.assertIsNone(self.volume("root"))

    # Proves: KUBEVIRT-13, KUBEVIRT-15, KUBEVIRT-18
    def test_an_upload_that_broke_off(self):
        self.do("create")
        for operation in "eject", "remove":
            self.host.trouble.append(("POST", (307, {"Location": self.host.server.url}, b"")))
            with self.assertRaises(Failure):
                self.start()
            self.assertEqual("UploadReady", self.volume("medium")["status"]["phase"])
            with self.hurry():
                self.do(operation)
            self.assertEqual((None, None), (self.volume("medium"), self.claim("medium")))
        self.assertEqual("absent", self.do("read").name)

    # Proves: PROVIDERS-4
    def test_what_the_provider_only_names_stays(self):
        self.host.make("v1", "Namespace", SPACE, labels={"networks": "platform", "team": "others"})
        before = copy.deepcopy(self.host.objects)
        self.do("create")
        self.start()
        self.do("remove")
        self.assertEqual(before, self.host.objects)

    # Proves: BUILD-15, BUILD-16
    def test_interruptions(self):
        """The core ends the call right before and right after each change. Then the removal and a new start work."""
        real, changing = kube.Cluster.command, ("apply", "patch", "create", "replace", "delete")

        def cut(place, after):
            left = [place]

            def command(cluster, arguments, **more):
                if arguments[0] not in changing or left[0]:
                    left[0] -= arguments[0] in changing
                    return real(cluster, arguments, **more)
                if after:
                    real(cluster, arguments, **more)
                raise Stopped("the core ends the call")

            return mock.patch.object(kube.Cluster, "command", command)

        def whole():
            self.do("create")
            self.start()
            self.do("eject")

        cuts = 0
        for after in (False, True):
            for place in itertools.count():
                try:
                    with cut(place, after):
                        whole()
                    break
                except Stopped:
                    cuts += 1
                self.do("remove")
                self.assertIsNone(self.machine)
                self.record.clear()
            self.assertEqual(("present", []), (self.do("read").name, self.host.accidents))
            self.do("remove")
            self.record.clear()
        # Its changes: the machine, the volume, the CD-ROM, the start, the definition and the owner of the volume.
        self.assertGreaterEqual(cuts, 12)


class Declaration(unittest.TestCase):
    # Proves: KUBEVIRT-1, KUBEVIRT-7
    def test_validate(self):
        attachments = PROVIDER["networkAttachments"] + [{"name": "a", "untaggedNetworkRef": "x"},
                                                        dict(PROVIDER["networkAttachments"][0],
                                                             taggedNetworkRefs=["y"])]
        objects = {"MachineProvider/kubevirt": {"spec": dict(PROVIDER, networkAttachments=attachments)},
                   "Machine/" + "m" * 51: {"spec": SPEC}}
        call = FakeCall("validate", "Machine/hub-1", spec=SPEC, objects=objects)
        main.validate(call)
        self.assertEqual(["spec.networkAttachments[1]", "spec.networkAttachments[2]", "metadata.name"],
                         [one["path"] for one in call.findings])


if __name__ == "__main__":
    unittest.main()
