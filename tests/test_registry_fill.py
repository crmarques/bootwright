"""Render the managed Registry configuration with and without a mirror fill window."""

from pathlib import Path
import unittest

from jinja2 import StrictUndefined, Template
import yaml

ROLE = Path(__file__).resolve().parents[1] / "ansible/collections/ansible_collections/bootwright/core/roles/infra_managed_service"


def filling(values):
    defaults = yaml.safe_load((ROLE / "defaults/main.yml").read_text())
    return Template(defaults["infra_managed_service_filling"]).render(bootwright_managed_service_values=values).strip() == "True"


def configuration(fill):
    request = dict(port=5000, tls=dict(minVersion="TLSv1.2"), identity=dict(service="mirror"))
    return yaml.safe_load(Template((ROLE / "templates/distribution.yml.j2").read_text(), undefined=StrictUndefined).render(
        bootwright_managed_service_request=request, infra_managed_service_listen="192.0.2.5", infra_managed_service_filling=fill))


class RegistryFillTests(unittest.TestCase):
    def test_a_registry_is_read_only_unless_a_fill_asks(self):
        # Proves: SERVICES-33, SERVICES-65
        self.assertFalse(filling(dict(creator="op")))
        self.assertFalse(filling(dict(creator="op", projection="1")))
        self.assertTrue(filling(dict(creator="op", fill="1")))
        self.assertTrue(configuration(False)["storage"]["maintenance"]["readonly"]["enabled"])
        self.assertFalse(configuration(True)["storage"]["maintenance"]["readonly"]["enabled"])

    def test_the_window_changes_nothing_else_about_the_service(self):
        # Proves: SERVICES-65
        closed, opened = configuration(False), configuration(True)
        closed["storage"]["maintenance"] = opened["storage"]["maintenance"] = None
        self.assertEqual(closed, opened)
        self.assertEqual(opened["auth"]["htpasswd"]["path"], "/etc/distribution/auth/htpasswd")
        self.assertEqual(opened["http"]["addr"], "192.0.2.5:5000")


if __name__ == "__main__":
    unittest.main()
