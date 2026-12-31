"""A person who follows the runbook gets the same virtual machine as `apply`, with the real `kubectl` and `curl`."""

import copy
import json
import pathlib
import sys
import tempfile
import threading
import unittest
from unittest import mock

sys.path[:0] = [str(pathlib.Path(__file__).resolve().parent),
                str(pathlib.Path(__file__).resolve().parents[2] / "openshift" / "tests")]
import fake_api  # noqa: E402
import fake_host  # noqa: E402
from fake_host import CDI, CLASS, NETWORK, SPACE, VM  # noqa: E402
from support import certificate  # noqa: E402
from test_machine import MARK, PROVIDER, SPEC  # noqa: E402

from bootwright import kube, testing  # noqa: E402
from lib import machine  # noqa: E402
from MachineProvider import main  # noqa: E402

CHECK, CREATE, MEDIUM = "Check the host cluster", "Create the virtual machine", "Put the boot medium in"
SPREAD = {"group": "hub/controlPlane", "enforcement": "required"}
FOREIGN = "fedcba9876543210/Machine/hub-1"
# A host cluster that others chose the names of: no storage class, and a network of the older kind.
OTHER = dict(PROVIDER, config={"hostClusterRef": "ocp", "namespace": SPACE}, networkAttachments=[
    {"name": "machines", "untaggedNetworkRef": "machine",
     "config": {"hostNetwork": {"kind": "NetworkAttachmentDefinition", "name": NETWORK, "namespace": "default"}}}])


@unittest.skipUnless(fake_api.REAL and fake_api.REAL.endswith("kubectl"), "`kubectl` is not on this host")
class Follow(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.folder.cleanup)
        cls.key, cls.cert = certificate(cls.folder.name)
        cls.iso = pathlib.Path(cls.folder.name, "hub-1.iso")
        cls.iso.write_bytes(b"boot image")

    def setUp(self):
        self.host = self.new_host()

    def new_host(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        host = fake_host.Host(folder.name, self.key, self.cert)
        self.addCleanup(host.server.stop)
        return host

    def objects(self, provider, login):
        return {"MachineProvider/kubevirt": {"spec": provider},
                "KubernetesCluster/ocp": {"spec": {"managed": True, "extension": "openshift", "version": "4.22.22"},
                                          "facts": {"kubeconfig": login}}}

    def inputs(self, operation):
        name, _, state = operation.partition(" ")
        return {"create": {"spread": SPREAD}, "start": {"medium": {"file": str(self.iso)}}, "power": {"state": state},
                "read": {"until": state} if state else {}}.get(name, {})

    def book(self, *operations, provider=PROVIDER, spec=SPEC, record=None):
        book = testing.Runbook(visible=("extension", "kind", "enforcement", "state", "until", "medium"))
        login = pathlib.Path(self.host.kubeconfig).read_text()
        for operation in operations:
            made = book.ask(main.runbook, operation.split()[0], "Machine/hub-1", spec=spec, record=record or {},
                            objects=self.objects(provider, "${OCP_KUBECONFIG_FILE}"), inputs=self.inputs(operation),
                            secrets={"ocp-kubeconfig": {"kubeconfig": login}})
            record = dict(record or {}, **{name: value for name, value in made.get("outputs", {}).items()})
        self.outputs = record
        return book

    def follow(self, book, **how):
        failed = book.follow(**how)
        self.assertEqual([], failed, "".join(text for _, text in failed))
        self.assertNotIn("of-an-upload", "".join(text for _, text in book.printed))

    def module(self, host, *operations, record=None, provider=PROVIDER):
        """The same operations by the extension itself."""
        record = dict(record or {})
        with mock.patch.object(machine, "EVERY", 0.01), mock.patch.object(kube, "EVERY", 0.01), host.client():
            for operation in operations:
                call = testing.FakeCall(operation.split()[0], "Machine/hub-1", spec=SPEC, inputs=self.inputs(operation), record=record,
                                        objects=self.objects(provider, host.kubeconfig), tools={"kubectl": fake_api.STAND_IN})
                found = getattr(main, operation.split()[0])(call)
                record.update(call.kept)
        return found

    def state(self, host):
        """All objects, with names in the place of what each cluster chooses itself."""
        names = {one["metadata"]["uid"]: "%s/%s" % (one["kind"], one["metadata"]["name"]) for one in host.objects.values()}
        found = copy.deepcopy(host.objects)
        for one in found.values():
            for field in ("uid", "resourceVersion", "managedFields"):
                one["metadata"].pop(field, None)
            for owner in one["metadata"].get("ownerReferences", []):
                owner["uid"] = names.get(owner["uid"], "nobody")
            if one["kind"] in ("ConfigMap", "CDIConfig"):
                one.pop("data", one.pop("status", None))
        return found

    @property
    def machine(self):
        return self.host.find(VM, "VirtualMachine", "hub-1", SPACE)

    def volume(self, name):
        return self.host.find(CDI, "DataVolume", "hub-1-" + name, SPACE)

    def done(self, *operations, **more):
        """The host cluster after these operations of the extension, and what the record has then."""
        self.module(self.host, *operations, **more)
        found = self.machine
        return {"nativeID": found["metadata"]["uid"], "macAddresses": self.addresses(found)}

    @staticmethod
    def addresses(found):
        return [one["macAddress"] for one in found["spec"]["template"]["spec"]["domain"]["devices"]["interfaces"]]

    def stops(self, book, title, said):
        """The block with this title ends with that text, and changes nothing."""
        before = copy.deepcopy(self.host.objects)
        failed = dict(book.follow())
        self.assertIn(said, failed[title])
        self.assertEqual(before, self.host.objects)

    # Proves: RUNBOOK-7, KUBEVIRT-10, KUBEVIRT-11, PROVIDERS-45, PROVIDERS-69
    def test_an_install(self):
        """All pages in one shell. Each one has the values of the pages before it. What is only busy ends no block."""
        self.host.trouble = [("POST", (503, {}, b"")), ("POST", None)]
        self.host.broken = [(verb, self.host.status(503, "ServiceUnavailable")) for verb in ("PATCH", "PUT")]
        self.follow(self.book("create", "start", "eject", "read"))
        self.assertEqual(([], []), (self.host.trouble, self.host.broken))
        other = self.new_host()
        self.module(other, "create", "start", "eject")
        self.assertEqual(self.state(other), self.state(self.host))
        self.assertEqual({"hub-1-medium": b"boot image"}, self.host.uploaded)
        self.assertEqual("present", self.module(self.host, "read", record={"nativeID": self.machine["metadata"]["uid"]}).name)

    # Proves: RUNBOOK-7, PROVIDERS-47
    def test_the_certificate_of_the_ingress_changes(self):
        ingress = self.host.find("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed")["data"]
        self.host.authority, ingress["ca-bundle.crt"] = ingress["ca-bundle.crt"], pathlib.Path(certificate(self.folder.name, "other")[1]).read_text()
        self.follow(self.book("create", "start"))
        self.assertEqual((2, {"hub-1-medium": b"boot image"}), (len(self.host.tokens), self.host.uploaded))

    # Proves: RUNBOOK-14, RUNBOOK-40, KUBEVIRT-15, KUBEVIRT-16, KUBEVIRT-19
    def test_each_operation_twice(self):
        """Pasted twice, each time into a new shell, it ends like the operation of the extension."""
        other, record, theirs = self.new_host(), None, None
        for operation in ("create", "start", "eject", "power on", "read"):
            with self.subTest(operation):
                disk = self.volume("root")
                self.follow(self.book(operation, record=record), times=2, shells=True)
                self.module(other, operation, record=theirs)
                self.assertEqual(self.state(other), self.state(self.host))
                self.assertEqual([], self.host.accidents)
                if operation == "start":
                    # A used machine got a new disk, the old one is really gone.
                    self.assertNotEqual(disk["metadata"]["uid"], self.volume("root")["metadata"]["uid"])
            record, theirs = ({"nativeID": one["metadata"]["uid"], "macAddresses": self.addresses(one)}
                              for one in (self.machine, other.find(VM, "VirtualMachine", "hub-1", SPACE)))


    # Proves: KUBEVIRT-15, KUBEVIRT-16
    def test_a_machine_that_is_off(self):
        """After a system install the machine turned itself off, and its medium goes at once."""
        record, other = self.done("create", "start"), self.new_host()
        self.module(other, "create", "start")
        for host in (self.host, other):
            host.shuts_down(host.running("hub-1"))
        self.module(other, "eject", "power on")
        self.follow(self.book("eject", "power on", record=record))
        self.assertEqual(self.state(other), self.state(self.host))
        self.assertIsNone(self.volume("medium"))

    # Proves: KUBEVIRT-11, KUBEVIRT-15
    def test_an_ended_instance_of_somebody_else(self):
        """It has the name of our machine, which is off."""
        record, other = self.done("create", "start"), self.new_host()
        self.module(other, "create", "start")
        for host in (self.host, other):
            ended = host.running("hub-1")
            host.shuts_down(ended)
            ended["metadata"]["ownerReferences"][0]["uid"] = "uid-of-another"
            ended["spec"]["volumes"] = []
        self.module(other, "eject")
        self.follow(self.book("eject", record=record))
        self.assertEqual(self.state(other), self.state(self.host))
        self.assertIsNone(self.volume("medium"))
        self.assertTrue(self.host.find(VM, "VirtualMachineInstance", "hub-1", SPACE))

    # Proves: RUNBOOK-40
    def test_a_break_in_the_middle(self):
        """The block ends when the old volumes are gone and the new one is not there yet."""
        record = self.done("create", "start", "power off")
        book, folder = self.book("start", record=record), pathlib.Path(self.host.kubeconfig).parent
        (folder / "stat").write_text("#!/bin/sh\nrm %s/stat\nexit 1\n" % folder)
        (folder / "stat").chmod(0o755)
        book.programs = folder
        self.assertEqual([MEDIUM], [title for title, _ in book.follow(times=2, shells=True)])
        self.assertEqual("Running", self.host.running("hub-1")["status"]["phase"])
        self.assertEqual(["root", "medium"], [one["name"] for one in self.machine["spec"]["template"]["spec"]["volumes"]])
        self.assertEqual([], self.host.accidents)

    # Proves: RUNBOOK-43, SAFETY-2, KUBEVIRT-11, KUBEVIRT-14, PROVIDERS-68
    def test_what_belongs_to_others_stays(self):
        self.host.make(CDI, "DataVolume", "hub-1-root", SPACE, spec={"source": {"blank": {}}}, status={"phase": "Succeeded"})
        self.stops(self.book("create"), CREATE, "A new machine takes only new disks")
        self.host = self.new_host()
        record = self.done("create")
        self.machine["metadata"]["annotations"]["bootwright.io/owner"] = FOREIGN
        self.stops(self.book("create"), CREATE, "belongs to somebody else")
        for operation, title in (("start", MEDIUM), ("eject", "Take the boot medium out"), ("read", "Check the virtual machine")):
            self.stops(self.book(operation, record=record), title, "This virtual machine belongs to somebody else.")
        self.machine["metadata"]["annotations"]["bootwright.io/owner"] = MARK
        # Somebody deleted ours and made another one with the same name.
        self.stops(self.book("start", record=dict(record, nativeID="uid-of-another")), MEDIUM, "belongs to somebody else")

    # Proves: KUBEVIRT-14, KUBEVIRT-15
    def test_a_medium_of_others(self):
        record = self.done("create")

        def insert(*volumes):
            inner = self.machine["spec"]["template"]["spec"]
            inner["volumes"][1:] = volumes
            inner["domain"]["devices"]["disks"][1:] = [{"name": one["name"], "cdrom": {"bus": "sata"}} for one in volumes]

        for entry in {"name": "medium", "dataVolume": {"name": "rescue"}}, {"name": "medium", "containerDisk": {"image": "example"}}:
            insert(entry)
            self.stops(self.book("start", record=record), MEDIUM, "a CD-ROM that this runbook did not put in: medium")
            self.follow(self.book("eject", record=record))
            self.assertEqual(entry, self.machine["spec"]["template"]["spec"]["volumes"][1])
        insert()
        self.host.make(CDI, "DataVolume", "hub-1-medium", SPACE, annotations={"bootwright.io/owner": FOREIGN}, spec={"source": {"upload": {}}})
        failed = dict(self.book("start", record=record).follow())
        self.assertIn("The volume hub-1-medium belongs to somebody else.", failed[MEDIUM])
        self.assertEqual({}, self.host.uploaded)
        self.assertIsNotNone(self.volume("medium"))

    # Proves: KUBEVIRT-14, KUBEVIRT-20
    def test_a_machine_that_runs(self):
        record = self.done("create", "start", "eject")
        self.stops(self.book("start", record=record), MEDIUM, "The machine runs.")
        self.host.late = True
        self.host.shuts_down(self.host.running("hub-1"))
        self.stops(self.book("start", record=record), MEDIUM, "The machine runs.")
        self.host.late = False
        self.host.control()
        self.host.running("hub-1")["metadata"]["ownerReferences"][0]["uid"] = "uid-of-another"
        self.stops(self.book("start", record=record), MEDIUM, "belongs to another virtual machine")

    # Proves: RUNBOOK-14
    def test_a_finished_machine_is_not_started_again(self):
        """Its installer has ended and turned it off, and the medium is still in."""
        book = self.book("start", record=self.done("create", "start", "power off"))
        book.blocks, book.values["HUB_1_STARTED"] = book.blocks[1:], "2026-12-24T08:00:00Z"
        self.stops(book, "Start the virtual machine", "The installer was started before (2026-12-24T08:00:00Z)")

    # Proves: KUBEVIRT-21
    def test_a_start_without_an_answer(self):
        self.host.silent = True
        self.follow(self.book("create", "start"))
        self.assertEqual((False, None), (self.host.silent, self.host.running("hub-1")))
        self.assertIsNotNone(self.volume("medium"))

    # Proves: KUBEVIRT-21
    def test_a_start_that_did_not_arrive(self):
        self.host.silent = "another"
        self.follow(self.book("create", "start"))
        self.assertFalse(self.host.silent)
        self.assertTrue(self.host.running("hub-1"))

    # Proves: PROVIDERS-42, KUBEVIRT-9
    def test_host_cluster_that_lacks_something(self):
        def find(version, kind, name):
            return self.host.find(version, kind, name)

        for change, said in (
                (lambda: find(CDI, "CDIConfig", "config").update(status={}), "CDI has no address"),
                (lambda: find("v1", "Node", "worker-1")["status"].update(allocatable={"devices.kubevirt.io/kvm": "0"}), "offers KVM"),
                (lambda: find("v1", "Node", "worker-1")["metadata"].update(labels={}), "offers KVM"),
                (lambda: find(CDI, "StorageProfile", CLASS)["status"]["claimPropertySets"][0].update(accessModes=["ReadWriteOnce"]),
                 "does not offer ReadWriteMany"),
                (lambda: self.host.drop(find("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", NETWORK)), "not found"),
                (lambda: find("k8s.ovn.org/v1", "ClusterUserDefinedNetwork", NETWORK)["status"]["conditions"][0].update(status="False"),
                 "did not make the network")):
            self.host = self.new_host()
            change()
            book = self.book("create")
            book.blocks = book.blocks[:1]
            self.stops(book, CHECK, said)
        self.host = self.new_host()
        self.host.make("v1", "Namespace", SPACE, labels={"networks": "another"})
        self.stops(self.book("create"), CREATE, "it has not the declared labels")

    # Proves: PROVIDERS-42, PROVIDERS-69, KUBEVIRT-10
    def test_what_the_provider_leaves_out(self):
        def prepare(host):
            host.make("k8s.cni.cncf.io/v1", "NetworkAttachmentDefinition", NETWORK, "default")
            for name, mark in (("a-default", "storageclass.kubernetes.io/is-default-class"),
                               ("b-virtual", "storageclass.kubevirt.io/is-default-virt-class")):
                host.make("storage.k8s.io/v1", "StorageClass", name, annotations={mark: "true"})
                host.make(CDI, "StorageProfile", name, status={"claimPropertySets": [{"accessModes": ["ReadWriteMany"]}]})

        self.stops(self.book("create", provider=OTHER), CHECK, "The host cluster has no default storage class.")
        other = self.new_host()
        prepare(self.host), prepare(other)
        self.follow(self.book("create", provider=OTHER))
        self.module(other, "create", provider=OTHER)
        self.assertEqual(self.state(other), self.state(self.host))
        self.assertEqual("b-virtual", self.volume("root")["spec"]["storage"]["storageClassName"])

    # Proves: MACHINES-107
    def test_wait_until_the_install_ends(self):
        record = self.done("create", "start")
        book, answer, looks = self.book("read off", record=record), self.host._answer, threading.Semaphore(0)

        def installer():
            for _ in range(3):
                looks.acquire()
            self.module(self.host, "power off", record=record)

        def look(method, path, *more):
            found = answer(method, path, *more)
            if path.endswith("/virtualmachineinstances/hub-1"):
                looks.release()
            return found

        self.host._answer = look
        end = threading.Thread(target=installer, daemon=True)
        end.start()
        self.follow(book)
        end.join()
        self.assertIsNone(self.host.running("hub-1"))
        self.assertIn("not yet: ", book.printed[-1][1])

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_values_are_only_in_the_variables(self):
        def other(value):
            text = json.dumps(value)
            for old, new in (("02:00:5e", "02:00:5f"), ("32768", "65536"), ("120", "240"), (CLASS, "fast-block"), (SPACE, "other-clusters"),
                             ("platform", "another")):
                text = text.replace(old, new)
            return json.loads(text)

        every = "create", "start", "eject", "power on", "read"
        self.assertEqual(self.book(*every).blocks, self.book(*every, provider=other(PROVIDER), spec=other(SPEC)).blocks)


if __name__ == "__main__":
    unittest.main()
