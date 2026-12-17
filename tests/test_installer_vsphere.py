"""The vCenter login of a cluster reaches the installer inputs only through bound files."""

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible.errors import AnsibleFilterError
from ansible_collections.bootwright.core.plugins.filter.installer_config import installer_config

PLATFORM = {"vsphere": {"apiVIPs": ["192.0.2.94"], "ingressVIPs": ["192.0.2.95"],
                        "vcenters": [{"server": "vc.example.test", "port": 443, "datacenters": ["dc"],
                                      "user": "", "password": ""}]}}


class InstallerVSphereLogin(unittest.TestCase):
    def material(self, directory, user, password):
        paths = {}
        for name, value in (("pullSecret", '{"auths": {}}'), ("vCenterUsername", user), ("vCenterPassword", password)):
            path = Path(directory) / name
            path.write_text(value)
            paths[name] = str(path)
        return paths

    def test_binds_the_login_into_the_private_render_only(self):
        # Proves: OPENSHIFT-65
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "ocp@vsphere.example.test", "s3cr:et")
            request = {"vsphereLogin": {"credentialsRef": "v-cred"}, "installConfig": {"platform": PLATFORM}}
            text = installer_config(request, material, {"sshKey": "ssh-rsa AAAA"})
        self.assertIn("ocp@vsphere.example.test", text)
        self.assertIn("s3cr:et", text)
        self.assertEqual(request["installConfig"]["platform"]["vsphere"]["vcenters"][0]["password"], "")

    def test_refuses_a_missing_login_without_echoing_it(self):
        # Proves: OPENSHIFT-65
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "ocp@vsphere.example.test", "")
            request = {"vsphereLogin": {"credentialsRef": "v-cred"}, "installConfig": {"platform": PLATFORM}}
            with self.assertRaises(AnsibleFilterError) as caught:
                installer_config(request, material, {"sshKey": "ssh-rsa AAAA"})
        self.assertNotIn("ocp@vsphere.example.test", str(caught.exception))

    def test_leaves_other_platforms_alone(self):
        # Proves: OPENSHIFT-65
        with tempfile.TemporaryDirectory() as directory:
            material = self.material(directory, "user", "password")
            request = {"installConfig": {"platform": {"none": {}}}}
            text = installer_config(request, material, {"sshKey": "ssh-rsa AAAA"})
        self.assertNotIn("vsphere", text)
        self.assertNotIn('"password"', text)


if __name__ == "__main__":
    unittest.main()
