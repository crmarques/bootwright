"""The platform package source of a Ceph host that no Satellite serves."""

from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_crypto_policy, ceph_distribution, ceph_native, ceph_native_validate, ceph_package_sources as sources, native_resolution,
)

CEPH = "https://repo.example.test/ceph"
BASEOS = "https://tree.example.test/rhel9/BaseOS"
APPSTREAM = "https://tree.example.test/rhel9/AppStream"


def configured(proxied=False, appstream_proxied=None):
    return {"host": "ceph-a.example.test", "profile": "rhel",
            "repositories": {"baseos": {"url": BASEOS, "proxied": proxied},
                             "appstream": {"url": APPSTREAM, "proxied": proxied if appstream_proxied is None else appstream_proxied}}}


class ConfiguredRepositories(unittest.TestCase):
    # Proves: CEPH-93
    def test_a_source_without_a_satellite_is_admitted(self):
        source = configured()
        sources.repositories_source(source["repositories"])
        ceph_native_validate.validate_package_source(source)
        self.assertEqual(ceph_crypto_policy.source_root(source), BASEOS)

    # Proves: CEPH-93
    def test_a_malformed_source_is_refused(self):
        for mutate in (lambda s: s["repositories"].pop("appstream"),
                       lambda s: s["repositories"]["baseos"].update(url="http://tree.example.test/BaseOS"),
                       lambda s: s["repositories"]["baseos"].update(proxied="no"),
                       lambda s: s["repositories"]["appstream"].update(url=BASEOS),
                       lambda s: s.update(certificateRef="ca"),
                       lambda s: s["repositories"]["baseos"].update(url="https://user:pw@tree.example.test/BaseOS")):
            source = configured()
            mutate(source)
            for admit in (lambda s: sources.repositories_source(s["repositories"]), ceph_native_validate.validate_package_source):
                if "certificateRef" in source and admit is not ceph_native_validate.validate_package_source:
                    continue
                with self.assertRaises(ceph_native.Refusal, msg=str(source)):
                    admit(source)

    # Proves: CEPH-93
    def test_each_repository_takes_its_own_route(self):
        acquisition = sources.Acquisition(configured(appstream_proxied=True), "", repository=CEPH)
        base, base_origin = acquisition.route(BASEOS + "/Packages/a.rpm")
        app, app_origin = acquisition.route(APPSTREAM + "/Packages/b.rpm")
        self.assertIs(base, acquisition.direct)
        self.assertIs(app, acquisition.public)
        self.assertEqual(base_origin[1], "the host trust store")
        self.assertTrue(app_origin[0].startswith("the platform repository "))
        self.assertIs(acquisition.route(CEPH + "/x.rpm")[0], acquisition.repository_opener)
        with self.assertRaises(ceph_native.Refusal):
            acquisition.route("https://elsewhere.example.test/x.rpm")

    # Proves: CEPH-93
    def test_no_certificate_is_taken_without_a_satellite(self):
        with self.assertRaises(ceph_native.Refusal):
            sources.Acquisition(configured(), "-----BEGIN CERTIFICATE-----", repository=CEPH)

    # Proves: CEPH-93
    def test_the_platform_repositories_are_read_then_the_ceph_repository(self):
        acquisition = sources.Acquisition(configured(), "", repository=CEPH)
        with mock.patch.object(acquisition, "repository", side_effect=lambda scratch, name, base, signer: (name, base, signer)):
            result = acquisition.repositories("/scratch")
        self.assertEqual(result, [("rhel-baseos", BASEOS, native_resolution.PLATFORM_SIGNER),
                                  ("rhel-appstream", APPSTREAM, native_resolution.PLATFORM_SIGNER),
                                  (ceph_distribution.REPOSITORY, CEPH, native_resolution.CEPH_SIGNER)])


if __name__ == "__main__":
    unittest.main()
