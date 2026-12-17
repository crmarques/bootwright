"""The installation proxy credential reaches the installer inputs only through bound files."""

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_build_egress import installer_build_egress
from ansible_collections.bootwright.core.plugins.filter.installer_config import installer_config

EGRESS = {"HTTP_PROXY": "http://proxy.example.test:3128", "HTTPS_PROXY": "http://proxy.example.test:3128",
          "NO_PROXY": ".example.test"}


class InstallerBuildEgress(unittest.TestCase):
    def material(self, directory, user, password):
        paths = {}
        for name, value in (("proxyUsername", user), ("proxyPassword", password)):
            path = Path(directory) / name
            path.write_text(value)
            paths[name] = str(path)
        return paths

    def test_binds_the_credential_into_each_proxy_url(self):
        # Proves: OPENSHIFT-64
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "user@lab", "p:ss/w rd")
            result = installer_build_egress(EGRESS, {"credentialsRef": "proxy-login"}, material)
        self.assertEqual(result["HTTPS_PROXY"], "http://user%40lab:p%3Ass%2Fw%20rd@proxy.example.test:3128")
        self.assertEqual(result["HTTP_PROXY"], result["HTTPS_PROXY"])
        self.assertEqual(result["NO_PROXY"], ".example.test")
        self.assertEqual(EGRESS["HTTPS_PROXY"], "http://proxy.example.test:3128")

    def test_leaves_an_unauthenticated_proxy_alone(self):
        # Proves: OPENSHIFT-64
        self.assertEqual(installer_build_egress(EGRESS, {}, {}), EGRESS)

    def test_refuses_a_url_that_already_has_userinfo_without_echoing_it(self):
        # Proves: OPENSHIFT-64
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "user", "secret-value")
            with self.assertRaises(AnsibleFilterError) as caught:
                installer_build_egress({"HTTPS_PROXY": "http://a:b@proxy.example.test:3128"}, {"credentialsRef": "x"}, material)
        self.assertNotIn("secret-value", str(caught.exception))

    def test_install_config_carries_the_credential_only_in_its_private_render(self):
        # Proves: OPENSHIFT-64
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "user@lab", "p:ss/w rd")
            pull = Path(directory) / "pull"
            pull.write_text('{"auths": {}}')
            material["pullSecret"] = str(pull)
            request = {"installProxy": {"credentialsRef": "proxy-login"},
                       "installConfig": {"proxy": {"httpProxy": "http://proxy.example.test:3128",
                                                   "httpsProxy": "http://proxy.example.test:3128",
                                                   "noProxy": ".example.test"}}}
            text = installer_config(request, material, {"sshKey": "ssh-ed25519 AAAA"})
        self.assertIn("user%40lab:p%3Ass%2Fw%20rd@proxy.example.test:3128", text)
        self.assertEqual(request["installConfig"]["proxy"]["httpProxy"], "http://proxy.example.test:3128")


if __name__ == "__main__":
    unittest.main()
