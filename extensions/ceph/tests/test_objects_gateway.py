"""The gateway: its order, its secrets, its endpoint, others in the same cluster, and a start after every interruption."""

import json
import pathlib
import socket
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_case  # noqa: E402
import objects_fake as fake  # noqa: E402
import objects_input as given  # noqa: E402

from lib import s3  # noqa: E402

GATEWAY = "ObjectGateway/s3"
FOLDER = tempfile.TemporaryDirectory(prefix="bootwright-test-")


def setUpModule():
    given.SECRETS["s3-tls"] = fake.certificate(FOLDER.name, given.ENDPOINT)
    given.PRIVATE_KEY = given.SECRETS["s3-tls"]["tls.key"]


def tearDownModule():
    FOLDER.cleanup()


class WithEndpoint(objects_case.Case):
    def setUp(self):
        super().setUp()
        self.endpoint = fake.Gateway(self.ceph, FOLDER.name)
        self.addCleanup(self.endpoint.server_close)
        self.addCleanup(self.endpoint.shutdown)
        for one in self.objects["StorageCluster/ceph"]["spec"]["config"]["services"]:
            if one["service_type"] == "ingress":
                one["spec"]["frontend_port"] = self.endpoint.server_port
        self.build("StoragePool/s3-data")

    def spec(self):
        return self.objects[GATEWAY]["spec"]


class Gateways(WithEndpoint):
    def test_the_order_and_what_the_gateway_gets(self):
        # Proves: CEPH-RESOURCES-40, CEPH-RESOURCES-81, CEPH-RESOURCES-94, CEPH-RESOURCES-95, CEPH-198
        self.build(GATEWAY)
        self.do(GATEWAY, "remove")
        self.do(GATEWAY, "create")
        self.assertEqual([" ".join(argv[1:3]) for argv in self.changes], [
            "config-key set", "realm create", "zonegroup create", "zone create", "zone placement", "config-key set", "period update", "orch apply"])
        zone = "--rgw-realm=objects", "--rgw-zonegroup=eu", "--rgw-zone=main"
        self.assertEqual(self.changes[4][4:], [*zone, "--placement-id=default-placement", "--data-pool=s3-data",
                                               "--index-pool=main.rgw.buckets.index", "--data-extra-pool=main.rgw.buckets.non-ec"])
        self.assertEqual(list(self.ceph.load()["zone"]), ["main"])
        rgw, ingress = (self.ceph.state["services"][name] for name in ("rgw.default", "ingress.rgw.default"))
        self.assertEqual(rgw["spec"], {
            "rgw_frontend_port": 8080, "rgw_realm": "objects", "rgw_zonegroup": "eu", "rgw_zone": "main", "config": {
                "rgw_s3_auth_use_sts": "true", "rgw_sts_key": given.STS_KEY, "rgw_s3_auth_use_ldap": "true",
                "rgw_ldap_uri": "ldaps://a.example.test ldaps://b.example.test:3269", "rgw_ldap_binddn": "cn=s3,dc=example,dc=test",
                "rgw_ldap_secret": "/etc/bootwright/rgw-ldap-bind", "rgw_ldap_searchdn": "ou=people,dc=example,dc=test",
                "rgw_ldap_dnattr": "uid", "rgw_ldap_searchfilter": "(&(objectClass=person)(uid=@USERNAME@))"}})
        self.assertEqual({one["mount_path"]: one["content"] for one in rgw["custom_configs"]}, {
            "/etc/bootwright/rgw-ldap-bind": given.BIND_PASSWORD, "/etc/bootwright/rgw-ldap-ca.pem": "directory\n",
            "/etc/openldap/ldap.conf": "TLS_CACERT /etc/bootwright/rgw-ldap-ca.pem\nTLS_REQCERT demand\nNETWORK_TIMEOUT 3\nTIMEOUT 3\n"})
        self.assertEqual((ingress["spec"]["ssl_cert"], ingress["spec"]["ssl_key"]),
                         (given.SECRETS["s3-tls"]["tls.crt"], given.SECRETS["s3-tls"]["tls.key"]))
        self.assertEqual(self.do(GATEWAY, "read").outputs["declared"], {
            "ObjectGateway.spec.config.realm": "objects", "ObjectGateway.spec.config.zoneGroup": "eu", "ObjectGateway.spec.config.zone": "main",
            "ObjectGateway.spec.config.pools.dataPoolRef": "s3-data",
            "ObjectGateway.spec.authentication.ldap.bindDN": "cn=s3,dc=example,dc=test",
            "ObjectGateway.spec.authentication.ldap.users": self.spec()["authentication"]["ldap"]["users"]})
        self.assertNoSecret()

    def test_an_interruption_before_any_change(self):
        # Proves: CEPH-RESOURCES-40, CEPH-RESOURCES-85, CEPH-RESOURCES-91, CEPH-RESOURCES-93
        pools, keys = set(self.ceph.load()["pools"]), dict(self.ceph.state["keys"])
        self.assertEqual(self.interrupted(GATEWAY, "create", "present"), 8)
        self.assertGreater(self.interrupted(GATEWAY, "remove", "absent"), 9)
        state = self.ceph.load()
        self.assertEqual((set(state["pools"]), state["keys"], state["services"], state["zone"], state["allowed"]), (pools, keys, {}, {}, []))

    def test_the_endpoint_for_others(self):
        # Proves: CEPH-RESOURCES-96
        """Also when the gateway is there already."""
        port = self.endpoint.server_port
        facts = {"tls": True, "port": port, "objectGateway": "https://%s:%d" % (given.ENDPOINT, port)}
        self.assertEqual([self.do(GATEWAY, "create") for _ in range(2)], [facts] * 2)

    def test_the_last_pool_of_an_interrupted_removal(self):
        # Proves: CEPH-RESOURCES-93
        self.ceph.load()["keys"]["owner/" + GATEWAY] = json.dumps({"mark": "0123456789abcdef/" + GATEWAY})
        self.ceph.pool(".rgw.root", "rgw")
        self.save()
        self.assertEqual(self.answer(GATEWAY), "partial")
        self.do(GATEWAY, "remove")
        self.assertNotIn(".rgw.root", self.ceph.load()["pools"])
        self.assertEqual(self.answer(GATEWAY), "absent")

    def test_without_a_filter_and_without_sign_on(self):
        # Proves: CEPH-RESOURCES-81, CEPH-RESOURCES-94
        del self.spec()["authentication"]["ldap"]["users"]["filter"]
        del self.objects["LDAPServer/directory"]["spec"]["trustBundleRef"]
        self.build(GATEWAY)
        rgw = self.ceph.load()["services"]["rgw.default"]
        self.assertNotIn("rgw_ldap_searchfilter", rgw["spec"]["config"])
        self.assertTrue(rgw["custom_configs"][-1]["content"].startswith(
            "TLS_CACERT /etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem\nTLS_REQCERT demand\n"))
        self.do(GATEWAY, "remove")
        del self.spec()["authentication"], self.spec()["config"]["sts"]
        self.build(GATEWAY)
        self.assertNotIn("config", self.ceph.load()["services"]["rgw.default"]["spec"])

    def test_a_gateway_of_others(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-91, CEPH-RESOURCES-93
        clean = json.dumps(self.ceph.load())
        for part in "zone", "realm", "pool", "service":
            self.ceph.state = json.loads(clean)
            if part == "pool":
                self.ceph.pool("main.rgw.meta", "rgw")
            elif part == "service":
                self.ceph.state["services"]["rgw.default"] = {"service_type": "rgw", "service_id": "default", "spec": {}}
            else:
                self.ceph.pool(".rgw.root", "rgw")
                self.ceph.state[part]["default"] = {"id": "x"}
            self.save()
            with self.subTest(part=part):
                self.assertEqual(self.answer(GATEWAY), "foreign")
                for operation in "create", "remove":
                    self.fails("safety.foreign", GATEWAY, operation)
                    self.assertEqual(self.changes, [])

    def test_somebody_makes_a_realm_after_an_interruption(self):
        # Proves: CEPH-RESOURCES-91, CEPH-RESOURCES-93
        try:
            self.do(GATEWAY, "create", stop=3)
        except objects_case.Stopped:
            pass
        self.ceph.load()["realm"]["other"] = {"id": "x"}
        self.save()
        for operation in "create", "remove":
            self.fails("safety.foreign", GATEWAY, operation, "realm `other`")
            self.assertEqual(self.changes, [])

    def test_a_secret_that_never_works(self):
        # Proves: CEPH-RESOURCES-22
        for name, values in {"sts-key": ["", "short", given.STS_KEY + "\n", "Abcdef-123456789", "Abcdef01234567890"],
                             "bind-password": ["", "  ", " one", "one ", "one\n", "one\ntwo", "x" * 1024]}.items():
            for value in values:
                with self.subTest(name=name, value=value):
                    self.secrets = dict(given.SECRETS, **{name: {"token": value}})
                    self.fails("ceph.secret", GATEWAY, "create", "`%s`" % name)
                    self.assertEqual(self.changes, [])

    def test_a_document_that_cephadm_refuses(self):
        # Proves: CEPH-185, CEPH-198
        self.ceph.state["refused"] = "ingress.rgw.default"
        self.save()
        self.fails("ceph.command", GATEWAY, "create", "Ceph did not take `ingress.rgw.default`: Error EINVAL: the certificate")
        self.assertNoSecret()

    def test_an_option_that_cephadm_ignores(self):
        # Proves: CEPH-RESOURCES-89
        self.ceph.state["ignored"] = "rgw_sts_key"
        self.save()
        with objects_case.short():
            self.fails("ceph.not-ready", GATEWAY, "create", "does not have `rgw_sts_key` as declared")
        self.assertNoSecret()

    def test_a_manager_that_failed(self):
        # Proves: CEPH-40
        """Its services neither start nor go any more."""
        self.ceph.state["failed"] = "Module 'cephadm' has failed: [digital envelope routines] unsupported"
        self.save()
        for operation, what in ("create", "the gateway and its ingress run. Last seen: `ingress.rgw.default` runs 1 of 6 daemons;"), (
                "remove", "no daemon of `ingress.rgw.default` is left. Last seen: it still runs."):
            with objects_case.short():
                self.fails("ceph.not-ready", GATEWAY, operation, "cephadm failed, so this cannot become true: " + what)

    def test_a_password_that_was_corrected_reaches_the_gateway(self):
        # Proves: CEPH-RESOURCES-40
        try:
            self.do(GATEWAY, "create", stop=99)
        except objects_case.Stopped:
            pass
        self.secrets = dict(given.SECRETS, **{"bind-password": {"token": "the-right-one"}})
        self.do(GATEWAY, "create")
        self.assertEqual([" ".join(argv[1:4]) for argv in self.changes], ["orch rm ingress.rgw.default", "orch rm rgw.default", "orch apply -i"])
        self.build(GATEWAY)
        self.assertEqual(self.changes, [])
        self.assertNoSecret("the-right-one")

    def test_a_gateway_with_a_bucket_stays(self):
        # Proves: CEPH-RESOURCES-51
        self.build(GATEWAY)
        self.ceph.load()["buckets"]["made-by-a-client"] = {"id": "y", "owner": "backup"}
        self.save()
        self.fails("ceph.in-use", GATEWAY, "remove", "`made-by-a-client`")
        self.assertEqual(self.changes, [])

    def test_real_values_for_capture(self):
        # Proves: CEPH-RESOURCES-95
        self.build(GATEWAY)
        real = self.ceph.load()["services"]["rgw.default"]["spec"]["config"]
        real.update(rgw_ldap_binddn="cn=other", rgw_ldap_searchfilter="(uid=@USERNAME@)")
        self.save()
        found = self.do(GATEWAY, "read")
        self.assertEqual((found.name, found.outputs["declared"]["ObjectGateway.spec.authentication.ldap.bindDN"]), ("present", "cn=other"))
        self.assertEqual(found.outputs["declared"]["ObjectGateway.spec.authentication.ldap.users"], {
            "baseDN": "ou=people,dc=example,dc=test", "nameAttribute": "uid", "filter": "(uid=@USERNAME@)"})
        # A user of a client and a pool that Ceph made are no difference.
        real = self.ceph.state["services"]["rgw.default"]["spec"]["config"]
        real.update(rgw_ldap_binddn="cn=s3,dc=example,dc=test", rgw_ldap_searchfilter="(&(objectClass=person)(uid=@USERNAME@))")
        self.ceph.state["users"]["dashboard"] = {"keys": []}
        self.ceph.pool("main.rgw.buckets.index", "rgw")
        self.save()
        found = self.do(GATEWAY, "read")
        self.assertEqual((found.name, self.changed(GATEWAY, found)), ("present", {}))
        # A directory that somebody added by hand has a Secret that nobody can read, so it is no value for the input.
        kept = self.spec().pop("authentication")
        found = self.do(GATEWAY, "read")
        self.assertEqual((found.name, found.reason), ("partial", "it takes users from a directory that its input does not name"))
        self.assertEqual([path for path in found.outputs["declared"] if "ldap" in path], [])
        self.spec()["authentication"] = kept
        # Clients reach it where its ingress really is.
        ingress = next(one for one in self.objects["StorageCluster/ceph"]["spec"]["config"]["services"]
                       if one["service_type"] == "ingress" and one["spec"]["backend_service"] == "rgw.default")
        ingress["spec"]["frontend_port"] = 1
        self.assertEqual(self.answer(GATEWAY), "present")

    def test_a_service_that_is_being_removed(self):
        # Proves: CEPH-RESOURCES-95
        """Its daemons still run, and Ceph does not give its document any more."""
        self.build(GATEWAY)
        del self.ceph.load()["services"]["ingress.rgw.default"]
        self.ceph.state["starting"]["ingress.rgw.default"] = -9
        self.save()
        found = self.do(GATEWAY, "read")
        self.assertEqual((found.name, found.reason), ("partial", "the service `ingress.rgw.default` is missing"))

    def test_an_endpoint_that_serves_no_client(self):
        # Proves: CEPH-RESOURCES-90
        self.build(GATEWAY)
        self.endpoint.status = 503
        self.assertIn("status 503", self.do(GATEWAY, "read").reason)
        self.endpoint.status = 200
        other = fake.certificate(self.temporary(), "other.example.test")
        self.secrets = dict(given.SECRETS, **{"s3-tls": dict(given.SECRETS["s3-tls"], **{"ca.crt": other["ca.crt"]})})
        found = self.do(GATEWAY, "read")
        self.assertEqual(found.name, "partial")
        self.assertIn("cannot be trusted", found.reason)
        with objects_case.short():
            self.fails("ceph.endpoint", GATEWAY, "create", "cannot be trusted")


class Endpoint(unittest.TestCase):
    def check(self, *addresses, names=given.ENDPOINT, authority="ca.crt", listen=True):
        server = fake.Gateway(None, FOLDER.name)
        try:
            def resolve(name, port, *more, **kinds):
                if name != given.ENDPOINT:
                    raise socket.gaierror(-2, "Name or service not known")
                return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, port)) for address in addresses]
            with mock.patch("socket.getaddrinfo", resolve):
                return s3.check_endpoint(names, "127.0.0.1", server.server_port, given.SECRETS["s3-tls"][authority] if authority else "")
        finally:
            server.shutdown()
            server.server_close()

    def test_the_name_leads_only_to_the_virtual_address(self):
        # Proves: CEPH-RESOURCES-90
        self.assertEqual(self.check("127.0.0.1"), "")
        self.assertIn("resolves to 192.0.2.7 instead of the virtual IP 127.0.0.1", self.check("192.0.2.7"))
        self.assertIn("instead of", self.check("127.0.0.1", "192.0.2.7"))
        self.assertIn("cannot resolve the name `other.example.test`", self.check(names="other.example.test"))

    def test_the_certificate_needs_the_name_and_the_authority(self):
        # Proves: CEPH-RESOURCES-90
        self.assertIn("cannot be trusted", self.check("127.0.0.1", authority=""))
        with tempfile.TemporaryDirectory() as folder, mock.patch.dict(given.SECRETS, {"s3-tls": fake.certificate(folder, "other.example.test")}):
            with mock.patch.object(FOLDER, "name", folder):
                self.assertIn("cannot be trusted", self.check("127.0.0.1"))


class Stretch(WithEndpoint):
    stretch = True

    def test_every_pool_of_the_zone_is_on_both_sites(self):
        # Proves: CEPH-RESOURCES-8, CEPH-RESOURCES-40
        self.build(GATEWAY)
        found = {name: (pool["size"], pool["min_size"], pool["crush_rule"]) for name, pool in self.ceph.load()["pools"].items() if name != ".mgr"}
        self.assertEqual(found, dict.fromkeys(["s3-data", ".rgw.root", "main.rgw.buckets.index", "main.rgw.buckets.non-ec", "main.rgw.log",
                                               "main.rgw.control", "main.rgw.meta"], (4, 2, 9)))
        self.assertEqual(self.ran("ceph", "osd", "pool", "create", ".rgw.root")[0][-1], "--yes-i-really-mean-it")
        self.ceph.state["pools"]["main.rgw.log"]["crush_rule"] = 0
        self.save()
        self.assertEqual(self.do(GATEWAY, "read").reason, "the pool `main.rgw.log` is not on `stretch_rule`")

    def test_an_interruption_before_any_change(self):
        # Proves: CEPH-RESOURCES-8, CEPH-RESOURCES-85, CEPH-RESOURCES-93
        pools = set(self.ceph.load()["pools"])
        self.assertGreater(self.interrupted(GATEWAY, "create", "present"), 25)
        self.interrupted(GATEWAY, "remove", "absent")
        self.assertEqual(set(self.ceph.load()["pools"]), pools)


if __name__ == "__main__":
    unittest.main()
