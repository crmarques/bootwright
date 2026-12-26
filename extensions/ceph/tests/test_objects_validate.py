"""What `validate` of `StorageObject` refuses: one wrong value after the other in an input that is right."""

import copy
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_input as given  # noqa: E402

from StorageObject import main  # noqa: E402

UNITS = [name for name in given.platform() if name.split("/")[0] in main.KINDS]


def findings(objects, name):
    call = given.call_for(name, "validate", objects, {})
    main.validate(call)
    call._folder.cleanup()
    return [(one["code"], one["path"], one["message"]) for one in call.findings]


class Validate(unittest.TestCase):
    def setUp(self):
        self.objects = given.platform()

    def refused(self, name, path, text, objects=None):
        """Exactly one finding, at this field."""
        found = findings(objects or self.objects, name)
        self.assertEqual([one[:2] for one in found], [("ceph.invalid", path)], found)
        self.assertIn(text, found[0][2])

    def service(self, name, objects=None):
        services = (objects or self.objects)["StorageCluster/ceph"]["spec"]["config"]["services"]
        return next(one for one in services if name in ("%s.%s" % (one["service_type"], one.get("service_id")), one["service_type"]))

    def renamed(self, name, new):
        """The object with another name, and the objects around it."""
        self.objects[name.split("/")[0] + "/" + new] = dict(copy.deepcopy(self.objects[name]), metadata={"name": new})
        return name.split("/")[0] + "/" + new

    def test_a_right_input(self):
        for stretch in False, True:
            objects = given.platform(stretch)
            self.assertEqual([findings(objects, name) for name in UNITS], [[]] * len(UNITS))

    def test_other_clusters_and_gateways(self):
        # Proves: CEPH-RESOURCES-1
        for name, path, other in (
                ("FileSystem/files", "spec.metadataPoolRef", "StoragePool/files-meta"),
                ("FileSystem/files", "spec.defaultDataPoolRef", "StoragePool/files-data"),
                ("ObjectGateway/s3", "spec.config.pools.dataPoolRef", "StoragePool/s3-data"),
                ("ObjectUser/backup", "spec.objectGatewayRef", "ObjectGateway/s3")):
            objects = given.platform()
            objects[other]["spec"]["clusterRef"] = "another"
            with self.subTest(name=name, other=other):
                self.refused(name, path, "in another cluster", objects)
        self.objects["ObjectUser/backup"]["spec"]["objectGatewayRef"] = "another"
        self.refused("Bucket/backups", "spec.ownerRef", "another gateway")

    def test_names(self):
        # Proves: CEPH-RESOURCES-72, CEPH-RESOURCES-12, DATA-FOUNDATION-9
        self.service("mds")["service_id"] = "1st"
        self.refused(self.renamed("FileSystem/files", "1st"), "metadata.name", "starts with a letter")
        self.refused("FileSystem/files", "metadata.name", "no service `mds.files`")
        self.refused(self.renamed("Bucket/backups", "ab"), "metadata.name", "at least 3 characters")
        self.refused(self.renamed("ObjectUser/backup", "dashboard"), "metadata.name", "Ceph itself makes")
        self.refused(self.renamed("ObjectUser/backup", "rgw-admin-ops-user"), "metadata.name", "Data Foundation makes")

    def test_the_pools_of_a_file_system_and_a_gateway(self):
        # Proves: CEPH-RESOURCES-5, CEPH-RESOURCES-79
        spec = self.objects["FileSystem/files"]["spec"]
        spec["metadataPoolRef"] = "files-data"
        self.refused("FileSystem/files", "spec.metadataPoolRef", "`file` instead of `fileMetadata`")
        del spec["metadataPoolRef"]
        self.refused("FileSystem/files", "spec.metadataPoolRef", "`fileMetadata`")
        self.objects["StoragePool/s3-data"]["spec"]["role"] = "block"
        self.refused("ObjectGateway/s3", "spec.config.pools.dataPoolRef", "`block` instead of `object`")

    def test_replicas(self):
        # Proves: CEPH-RESOURCES-6, CEPH-RESOURCES-9
        for declared, path, text in (({"size": 7}, "spec.replicated.size", "cluster has 6"),
                                     ({"size": 2, "minSize": 3}, "spec.replicated.minSize", "above `size`"),
                                     ({"minSize": 4}, "spec.replicated.minSize", "above `size`")):
            self.objects["StoragePool/vms"]["spec"]["replicated"] = declared
            with self.subTest(declared=declared):
                self.refused("StoragePool/vms", path, text)
        del self.objects["StoragePool/vms"]["spec"]["replicated"]
        config = self.objects["StorageCluster/ceph"]["spec"]["config"]
        config["services"] = [one for one in config["services"] if one["service_type"] != "osd" or one["service_id"] < "data-ceph-03"]
        self.refused("StoragePool/vms", "spec.clusterRef", "cluster has 2")
        stretch = given.platform(stretch=True)
        stretch["StoragePool/vms"]["spec"]["replicated"] = {"size": 4}
        self.refused("StoragePool/vms", "spec.replicated", "stretch cluster", stretch)

    def test_metadata_servers(self):
        # Proves: CEPH-RESOURCES-13
        mds = self.objects["FileSystem/files"]["spec"]["config"]["mds"]
        for placement, declared, needed in (
                ({"label": "_admin"}, {"activeCount": 2, "standbyCountWanted": 2, "standbyReplay": False}, 4),
                ({"label": "_admin"}, {"activeCount": 2, "standbyCountWanted": 0, "standbyReplay": True}, 4),
                ({"hosts": ["ceph-01.machines.example.test"]}, {}, 2)):
            self.service("mds")["placement"] = placement
            mds.clear()
            mds.update(declared)
            with self.subTest(placement=placement, declared=declared):
                self.refused("FileSystem/files", "spec.config.mds", "It needs %d metadata servers" % needed)
        self.service("mds")["placement"]["count_per_host"] = 2
        self.assertEqual(findings(self.objects, "FileSystem/files"), [])

    def test_the_services_of_a_gateway(self):
        # Proves: CEPH-RESOURCES-12, CEPH-RESOURCES-82
        path = "spec.config.serviceRef"
        ingress = self.service("ingress")
        ingress["spec"]["ssl"] = False
        self.refused("ObjectGateway/s3", path, "`ssl: true`")
        ingress["spec"].update(ssl=True, backend_service="mgmt-gateway")
        self.refused("ObjectGateway/s3", path, "has 0")
        ingress["spec"]["backend_service"] = "rgw.default"
        self.objects["StorageCluster/ceph"]["spec"]["config"]["services"].append(dict(ingress, service_id="second"))
        self.refused("ObjectGateway/s3", path, "has 2")
        objects = given.platform()
        self.service("ingress", objects)["spec"]["backend_service"] = objects["ObjectGateway/s3"]["spec"]["config"]["serviceRef"] = "mds.files"
        self.refused("ObjectGateway/s3", path, "no `rgw` service", objects)

    def test_the_filter_of_the_directory(self):
        # Proves: CEPH-RESOURCES-80
        self.objects["ObjectGateway/s3"]["spec"]["authentication"]["ldap"]["users"]["filter"] = "(&(a=b)(uid=@USERNAME@))"
        self.refused("ObjectGateway/s3", "spec.authentication.ldap.users.filter", "`@USERNAME@`")


if __name__ == "__main__":
    unittest.main()
