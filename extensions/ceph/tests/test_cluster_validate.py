"""What `validate` refuses. It gets only the input: no host and no secret."""

import copy
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402

from StorageCluster import main  # noqa: E402


class Validate(unittest.TestCase):
    def found(self, objects):
        call = given.call_for("validate", objects)
        self.addCleanup(call._folder.cleanup)
        main.validate(call)
        self.assertLessEqual({one["code"] for one in call.findings}, {"ceph.invalid"})
        return [("" if one["object"] == "StorageCluster/ceph" else one["object"] + ":") + one["path"][5:]
                + " " + one["message"] for one in call.findings]

    def each(self, cases, make=given.platform):
        """Each case changes a good input and gives exactly these findings, by the start of path and words."""
        for change, *wanted in cases:
            objects = make()
            spec = objects["StorageCluster/ceph"]["spec"]
            change(objects, spec, {given.name(one): one for one in spec["config"]["services"]})
            found = self.found(objects)
            with self.subTest(wanted=wanted):
                self.assertEqual(len(wanted), len(found), found)
                for path_and_words, real in zip(wanted, found):
                    path, _, words = path_and_words.partition(" ")
                    self.assertEqual(path, real.split(" ")[0], found)
                    self.assertIn(words, real)

    def test_a_good_input_has_no_findings(self):
        for stretch in False, True:
            for change in dict, given.signed_on, given.with_fips:
                self.assertEqual([], self.found(change(given.platform(stretch))))

    def test_members(self):
        # Proves: CEPH-1, CEPH-4, CEPH-5, CEPH-6, CEPH-166, CEPH-175, NETWORKS-28
        self.each([
            (lambda all, spec, by: [spec.pop(name) for name in ("ssh", "adminRef", "registry")],
             "ssh ", "adminRef ", "registry "),
            (lambda all, spec, by: spec["ssh"].update(user="cephadm"), "ssh.user belongs to the package"),
            (lambda all, spec, by: all["Secret/robot"]["spec"].update(type="dockerConfigJson"),
             "Registry/vendor:credentialsRef `usernamePassword`"),
            (lambda all, spec, by: (spec["nodes"].pop(1), spec["config"]["services"].remove(by["osd.data-2"])),
             "nodes at least 3 members", "config.services[0].placement 2 monitors"),
            (lambda all, spec, by: spec["config"].update(bootstrapMachineRef="ceph-09"),
             "config.bootstrapMachineRef no member"),
            (lambda all, spec, by: spec["nodes"][0].update(labels=["web"]),
             "config.services[0].placement 2 monitors", "config.bootstrapMachineRef label `_admin`",
             "config.bootstrapMachineRef the `mon` service", "config.bootstrapMachineRef the `mgr` service"),
            (lambda all, spec, by: all["Machine/ceph-02"]["facts"].update(fqdn="ceph-01.other.example.com"),
             "nodes[1].machineRef short name `ceph-01`", "config.services[3].placement.hosts not the full DNS name"),
            (lambda all, spec, by: all["Machine/ceph-02"]["spec"]["network"]["addresses"].pop(0),
             "nodes[1].machineRef no address in a Network of `publicRefs`"),
            (lambda all, spec, by: all["Machine/ceph-02"]["spec"]["network"]["addresses"].pop(1),
             "nodes[1].machineRef no address in a Network of `privateRefs`"),
            (lambda all, spec, by: all["Network/private"]["spec"]["ipv4"].update(cidr="192.0.0.0/16"),
             "networks.privateRefs 192.0.0.0/16 overlaps the public range 192.0.2.0/24")])

    def test_a_member_of_others(self):
        # Proves: CEPH-2, CEPH-4, CEPH-5
        self.each([(lambda all, spec, by: given.give_away(all, "ceph-01"),
                    "config.bootstrapMachineRef Bootwright did not install",
                    "config.services[2].placement.hosts no OSD",
                    "config.services[2].spec.data_devices.paths[0] ",
                    "config.services[2].spec.data_devices.paths[1] ")])
        self.assertEqual([], self.found(given.give_away(given.platform(True), "ceph-05")))

    def test_services(self):
        # Proves: CEPH-9, CEPH-10, CEPH-16, CEPH-17, CEPH-183
        def drop(name):
            return lambda all, spec, by: spec["config"]["services"].remove(by[name])
        self.each([
            (drop("mon"), "config.services 0 `mon`", "config.bootstrapMachineRef the `mon` service"),
            (lambda all, spec, by: [drop("osd.data-%d" % number)(all, spec, by) for number in (1, 2, 3)],
             "config.services 0 `osd`"),
            (lambda all, spec, by: spec["config"]["services"].append(
                {**by["rgw.s3"], "service_id": "more", "spec": {"rgw_frontend_port": 9900}}),
             "config.services 2 `rgw`"),
            (lambda all, spec, by: by["prometheus"]["placement"].update(label="none"),
             "config.services[6].placement.label `none`"),
            (lambda all, spec, by: by["osd.data-2"]["placement"].update(hosts=["ceph-02"]),
             "config.services[3].placement.hosts not the full DNS name"),
            (lambda all, spec, by: by["ingress.rgw.s3"]["spec"].update(virtual_ip="203.0.113.9/24"),
             "config.services[13].spec.virtual_ip lies in no Network of `publicRefs`"),
            (lambda all, spec, by: by["ingress.rgw.s3"]["spec"].update(virtual_ip=given.VIRTUAL + "/24"),
             "config.services[13].spec.virtual_ip belongs to `mgmt-gateway`"),
            (lambda all, spec, by: by["ingress.rgw.s3"]["spec"].update(virtual_ip="192.0.2.12/24"),
             "config.services[13].spec.virtual_ip belongs to `Machine/ceph-02`"),
            (lambda all, spec, by: by["ingress.rgw.s3"]["spec"].update(first_virtual_router_id=51),
             "config.services[13].spec.first_virtual_router_id `ingress.mgmt-gateway`"),
            (lambda all, spec, by: by["mgmt-gateway"]["spec"].update(port=8443),
             "config.services[9] 8443, and `mgr`"),
            (lambda all, spec, by: by["rgw.s3"]["spec"].update(rgw_frontend_port=9099),
             "config.services[12] 9100, and `node-exporter` on the same member"),
            (lambda all, spec, by: spec["config"].pop("monitoringRef"),
             "config.monitoringRef `prometheus`", "config.monitoringRef `alertmanager`"),
            (lambda all, spec, by: spec["config"].pop("grafanaRef"), "config.grafanaRef `grafana`")])

    def test_disks(self):
        # Proves: CEPH-12, CEPH-206
        other, uuid = "/dev/disk/by-id/wwn-0x5000000000099999", "uuid.2c9b0f1e-0000-4000-8000-0123456789ab"

        def renamed(all, spec, by):
            all["Machine/ceph-02"]["spec"]["hardware"]["dataDisks"][0].update(wwn=uuid)
            by["osd.data-2"]["spec"]["data_devices"].update(paths=["/dev/disk/by-id/nvme-" + uuid])
        self.each([
            (renamed,),
            (lambda all, spec, by: by["osd.data-2"]["spec"]["data_devices"].update(paths=[other]),
             "config.services[3].spec.data_devices.paths[0] The Machine `ceph-02` declares no data disk"),
            (lambda all, spec, by: spec["config"]["services"].append({**by["osd.data-2"], "service_id": "more"}),
             "config.services[14].spec.data_devices.paths[0] Another service"),
            (lambda all, spec, by: by["osd.data-1"]["spec"].update(tpm2=False),),
            (lambda all, spec, by: by["osd.data-1"]["spec"].update(tpm2=True),
             "config.services[2].spec.tpm2 with `encrypted: true` alone, the monitors keep the keys")])

    def test_monitors_on_open_disks(self):
        # Proves: CEPH-210
        """Each monitor has the keys of all OSDs, also one on a host without an OSD."""
        def notes(change=lambda objects: None, stretch=False):
            objects = given.platform(stretch)
            change(objects)
            call = given.call_for("validate", objects)
            self.addCleanup(call._folder.cleanup)
            main.validate(call)
            return call.notes

        def closed(objects):
            objects["MachineOS/rhel-9"]["spec"]["security"]["diskEncryption"] = {"unlock": {"tpm2": {}}}

        def one_open(objects):
            objects["MachineOS/open"] = {**objects["MachineOS/rhel-9"], "metadata": {"name": "open"}}
            objects["MachineOS/open"]["spec"] = copy.deepcopy(objects["MachineOS/rhel-9"]["spec"])
            objects["Machine/ceph-05"]["spec"]["os"]["install"]["osRef"] = "open"
            closed(objects)

        def plain(objects):
            for one in objects["StorageCluster/ceph"]["spec"]["config"]["services"]:
                one.get("spec", {}).pop("encrypted", None)

        def wrong(objects):
            objects["StorageCluster/ceph"]["spec"]["ssh"]["user"] = "cephadm"
        [note] = notes()
        self.assertEqual("ceph.monitor-not-encrypted", note["code"])
        self.assertIn("The system disk of `ceph-01`, `ceph-02`, `ceph-03` is not encrypted", note["message"])
        [note] = notes(one_open, stretch=True)
        self.assertIn("The system disk of `ceph-05` is not encrypted", note["message"])
        # The input does not say how others installed a host: `create` looks there.
        for change in closed, plain, wrong, lambda all: (closed(all), given.give_away(all, "ceph-05")):
            self.assertEqual([], notes(change, stretch=True))

    def test_images(self):
        # Proves: CEPH-83
        self.each([
            (lambda all, spec, by: spec["config"]["auxiliaryImages"].pop("nginx"), "config.auxiliaryImages `nginx`"),
            (lambda all, spec, by: spec["config"].pop("auxiliaryImages"),
             *["config.auxiliaryImages need the image"] * 7),
            (lambda all, spec, by: spec["config"]["auxiliaryImages"].update(oauth2_proxy="proxy:v1"),
             "config.auxiliaryImages.oauth2_proxy No service"),
            (lambda all, spec, by: spec["config"]["auxiliaryImages"].update(nginx="ceph/nginx"),
             "config.auxiliaryImages.nginx can change"),
            (lambda all, spec, by: spec["config"]["release"].update(daemonImage="ceph:latest"),
             "config.release.daemonImage can change"),
            (lambda all, spec, by: spec["config"]["release"].update(daemonImage="ceph@sha256:" + "0" * 64),)])

    def test_sign_on_fips_and_proxy(self):
        # Proves: CEPH-7, CEPH-18, CEPH-199
        def no_gateway(all, spec, by):
            for name in "mgmt-gateway", "ingress.mgmt-gateway":
                spec["config"]["services"].remove(by[name])
            for name in "nginx", "oauth2_proxy":
                del spec["config"]["auxiliaryImages"][name]
        self.each([
            (lambda all, spec, by: all["MachineOS/rhel-9"]["spec"]["security"]["firewall"].update(enabled=False),
             *["config.dashboard.oidc `firewall.enabled: true`"] * 3),
            (no_gateway, "config.dashboard.oidc needs a `mgmt-gateway`")],
            lambda: given.signed_on(given.platform()))
        self.each([
            (lambda all, spec, by: all["MachineOS/rhel-9"]["spec"]["security"]["fips"].update(enabled=False),
             *["security.fips.enabled does not turn FIPS on"] * 3),
            (lambda all, spec, by: all["Secret/login"]["spec"]["generate"].update(keyType="ed25519"),
             "ssh.keyPairRef `ed25519`")],
            lambda: given.with_fips(given.platform()))
        self.each([(lambda all, spec, by: all["Proxy/way"]["spec"].update(credentialsRef="robot"),
                    *["nodes[%d].machineRef asks for a login" % number for number in range(3)])])

    def test_stretch(self):
        # Proves: CEPH-20, CEPH-21, CEPH-88, CEPH-90
        def larger_disk(all, spec, by):
            all["Machine/ceph-04"]["spec"]["hardware"]["dataDisks"][0]["sizeBytes"] = 5 << 30

        def third_monitor(all, spec, by):
            more = all["Machine/ceph-06"] = copy.deepcopy(all["Machine/ceph-01"])
            more["metadata"]["name"], more["facts"]["fqdn"] = "ceph-06", given.fqdn(6)
            more["spec"]["network"]["addresses"] = [{"name": "n0", "address": "192.0.2.16", "interface": "eno1"}]
            spec["nodes"].append({"machineRef": "ceph-06", "labels": ["mon"]})
        self.each([
            (lambda all, spec, by: all["Machine/ceph-02"]["spec"].update(siteRef="dc3"),
             "nodes[1].machineRef none of the two", "stretch.siteRefs[0] 1 monitors",
             "stretch.siteRefs[0] 1 members with OSDs", "config.services 4294967296 bytes"),
            (third_monitor, "stretch.siteRefs `dc1` has 3 monitors, and `dc2` 2"),
            (larger_disk,
             "config.services The OSD disks of `dc1` have 8589934592 bytes, and those of `dc2` 9663676416"),
            (lambda all, spec, by: all["Machine/ceph-05"]["spec"].update(siteRef="dc2"),
             "stretch.arbiterMachineRef third one"),
            (lambda all, spec, by: spec["nodes"][4]["labels"].append("web"),
             "stretch.arbiterMachineRef The arbiter runs mon, node"),
            (lambda all, spec, by: by["mds.files"]["placement"].update(count=1),
             "config.services[12].placement.count one site"),
            (lambda all, spec, by: spec["nodes"][2]["labels"].remove("mgr"),
             "config.services[1].placement both data sites")],
            lambda: given.platform(True))


if __name__ == "__main__":
    unittest.main()
