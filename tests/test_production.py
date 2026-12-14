"""Exercise public fixtures only. All connections and native commands are replaced."""
import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import yaml


ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, ROOT / path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


gitlab = load("dependencies", "addons/gitlab/ansible/dependencies.py")
retire = load("retire", "ansible/collections/ansible_collections/bootwright/core/playbooks/storage/retire.py")


class Production(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def private(self, name, value):
        path = self.root / name
        path.write_text(value)
        return str(path)

    def test_identity(self):
        issuer = "https://id.example.test/realm"
        bw = dict(inputs=dict(host="git.example.test"), objects={}, secrets={})
        self.assertEqual(gitlab.identity(bw)["provider"], b"disabled")
        bw["inputs"]["oidc"] = dict(issuerURL=issuer, clientID="gitlab")
        with self.assertRaises(ValueError):
            gitlab.identity(bw)
        bw["objects"]["identity"] = dict(issuerURL=issuer)
        bw["secrets"]["oidcSecret"] = dict(token=self.private("client", "fixture"))
        bw["inputs"]["ldap"] = dict(host="dc.example.test", port=636, uid="uid",
                                     bindDN="cn=reader", baseDN="dc=test", filter="(uid=*)")
        bw["objects"]["directory"] = dict(urls=["ldaps://dc.example.test:636"])
        bw["secrets"]["ldapPassword"] = dict(token=self.private("ldap", "fixture"))
        out = gitlab.identity(bw)
        self.assertEqual(out["ldapBind"], b"fixture")
        args = yaml.safe_load(out["provider"])["args"]
        self.assertTrue(args["pkce"] and args["discovery"])
        self.assertEqual(args["client_options"]["redirect_uri"],
                         "https://git.example.test/users/auth/openid_connect/callback")
        bw["inputs"]["ldap"]["host"] = "other.example.test"
        with self.assertRaises(ValueError):
            gitlab.identity(bw)

    def test_database_rejects_missing_extensions(self):
        creds = {"password": self.private("password", "fixture"),
                 "ca.crt": "ca", "client.crt": "cert", "client.key": "key"}
        bw = dict(inputs=dict(databaseHost="db.example.test"), secrets=dict(databasePassword=creds))
        with patch.object(gitlab, "run", return_value=b"f") as run:
            with self.assertRaises(ValueError):
                gitlab.database(bw)
            self.assertNotIn("fixture", run.call_args.args)
            self.assertEqual(run.call_args.kwargs["env"]["PGSSLMODE"], "verify-full")

    def test_bucket_probes(self):
        endpoint = "objects.example.test"
        cfg = dict(provider="AWS", endpoint="https://"+endpoint, region="default",
                   path_style=True, aws_signature_version=4, aws_access_key_id="access",
                   aws_secret_access_key="fixture")
        tools = ("[default]\nhost_base = objects.example.test\nhost_bucket = objects.example.test\n"
                 "use_https = True\ncheck_ssl_certificate = True\ncheck_ssl_hostname = True\n"
                 "access_key = access\nsecret_key = fixture\n")
        bw = dict(inputs=dict(storageHost=endpoint, bucketPrefix="sample"), secrets=dict(
            objectStorageConnection=dict(connection=self.private("cfg", yaml.safe_dump(cfg))),
            backupStorageConfig=dict(config=self.private("tools", tools))))
        calls = []

        def request(*args, data):
            self.assertNotIn("fixture", " ".join(args))
            self.assertIn(b"access:fixture", data)
            method = args[args.index("-X")+1]
            calls.append(method)
            if "?list-type" in args[-1]:
                return b"<ListBucketResult/>200"
            return b"bootwright-storage-probe200" if method == "GET" else b"204"

        with patch.object(gitlab, "run", side_effect=request):
            gitlab.storage(bw, "ca", False)
            self.assertEqual(calls, ["GET"]*13)
            calls.clear()
            gitlab.storage(bw, "ca", True)
            self.assertEqual(calls, ["GET", "PUT", "GET", "DELETE"]*13)
        with patch.object(gitlab, "run", return_value=b"403"):
            with self.assertRaises(ValueError):
                gitlab.storage(bw, "ca", True)

    def test_purge_requires_exact_owner_and_disks(self):
        disk = dict(type="disk", path="/dev/sdc", serial="A", wwn="naa", size=8192)
        volume = dict(lv_tags="ceph.cluster_fsid=id,ceph.type=block,ceph.osd_id=2", devices="/dev/sdc(0)")
        expected = {"A": dict(sizeBytes=8192, wwn="naa")}
        self.assertEqual(retire.inventory([disk], [volume], "id", expected, {"osd.2"}), {"A"})
        for changed in (dict(serial="B"), dict(wwn="other"), dict(size=4096)):
            with self.assertRaises(ValueError):
                retire.inventory([disk | changed], [volume], "id", expected, {"osd.2"})
        with self.assertRaises(ValueError):
            retire.inventory([disk], [volume], "other", expected, {"osd.2"})
        with self.assertRaises(ValueError):
            retire.inventory([disk], [volume], "id", expected, {"osd.1"})


if __name__ == "__main__":
    unittest.main()
