"""The operations on a controller whose programs are fakes."""

import os
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from fake_host import DIGEST, MARK, UNIT, Host, certificates, free_port, main  # noqa: E402
from bootwright.call import Failure, Stopped  # noqa: E402

FILES = {}


def setUpModule():
    with tempfile.TemporaryDirectory() as folder:
        FILES.update(certificates(folder))


class Case(unittest.TestCase):
    def setUp(self):
        self.host = Host(self.addCleanup, FILES)

    def refused(self, code, operation="create", **more):
        with self.assertRaises(Failure) as caught:
            self.host.do(operation, **more)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        return caught.exception

    def assertGone(self):
        host = self.host
        self.assertEqual("absent", host.do("read").name)
        self.assertEqual([], os.listdir(host.units))
        self.assertEqual(["served"], os.listdir(host.folder))
        self.assertEqual(([], {}, set(), set()), (host.containers, host.definitions, host.permanent, host.runtime))


class Validate(Case):
    # Proves: NGINX-1, TRUST-14
    def test_image(self):
        for image, wrong in (("registry.example.com/web/nginx:1.24", 0), ("localhost:5000/nginx@" + DIGEST, 0),
                             ("registry.example.com/nginx:latest@" + DIGEST, 0), ("nginx:1.24", 1), ("library/nginx:1.24", 1),
                             ("registry.example.com/web/nginx", 1), ("registry.example.com/web/nginx:latest", 1),
                             ("registry.example.com/web/nginx:1.24\nUser=1", 1), ("", 1)):
            with self.subTest(image):
                call = self.host.call("validate", config={"image": image})
                main.validate(call)
                self.assertEqual(["spec.config.image"] * wrong, [found["path"] for found in call.findings])


class Create(Case):
    # Proves: NGINX-2, NGINX-4, NGINX-7, NGINX-10, NGINX-11, CALLS-4, SAFETY-7
    def test_good_way_and_again(self):
        host = self.host
        self.assertEqual("absent", host.do("read").name)
        with host.serving():
            made = host.do("create")
            self.assertEqual({"ip": "https://127.0.0.1:%d" % host.port, "name": "https://localhost:%d" % host.port}, made["urls"])
            self.assertEqual(str(host.folder / "log" / "access.log"), made["accessLog"])
            found = host.do("read")
            self.assertEqual("present", found.name, found.reason)
            self.assertEqual({"ArtifactServer.spec.port": host.port,
                              "ArtifactServer.spec.config.image": "registry.example.com/web/nginx:1.24"}, found.outputs["declared"])
            self.assertEqual([], host.effects)
            host.do("create")
            self.assertEqual([], host.effects)

            unit = host.unit.read_text()
            self.assertEqual("# bootwright.io/owner: " + MARK, unit.splitlines()[0])
            self.assertIn("\nImage=registry.example.com/web/nginx@%s\n" % DIGEST, unit)
            self.assertIn(["podman", "pull", "--tls-verify=true", "registry.example.com/web/nginx:1.24"], host.commands)
            self.assertFalse(any("--reload" in command for command in host.commands), "a reload drops rules of others")
            modes = {path.name: path.stat().st_mode & 0o777 for path in [host.folder / "conf", host.folder / "log",
                                                                       *(host.folder / "conf").iterdir()]}
            self.assertEqual({"conf": 0o700, "log": 0o700, "nginx.conf": 0o600, "tls.crt": 0o600, "tls.key": 0o600}, modes)

            # The operator changes the image by hand: that is what `read` tells.
            host.unit.write_text(unit.replace("Image=registry.example.com/web/nginx@" + DIGEST, "Image=registry.example.com/web/nginx:9"))
            self.assertEqual("registry.example.com/web/nginx:9", host.do("read").outputs["declared"]["ArtifactServer.spec.config.image"])

    # Proves: NGINX-4, NGINX-10
    def test_another_port_after_a_try_that_was_cut(self):
        host, old = self.host, "%d/tcp" % self.host.port
        with host.serving():
            host.do("create")
        host.port = free_port()
        with host.serving():
            # All is written, but the container still runs with the old files.
            host.stop_before = "daemon-reload"
            with self.assertRaises(Stopped):
                host.do("create")
            host.stop_before = None
            host.do("create")
            self.assertEqual(["daemon-reload", "restart"], host.effects)
            self.assertEqual(host.port, host.do("read").outputs["declared"]["ArtifactServer.spec.port"])
        self.assertNotIn(old, str((host.definitions, host.permanent, host.runtime)))

    # Proves: SERVICES-42
    def test_certificate(self):
        for name, said in (("other-name", "endpoint `name`"), ("expired", "expired"), ("authority", "itself an authority")):
            with self.subTest(name):
                if name + ".crt" not in FILES:
                    self.skipTest("this openssl cannot make a certificate that is expired")
                self.assertIn(said, self.refused("services.certificate", name=name).message)
                self.assertEqual([], self.host.effects)
        self.host.files = dict(FILES, **{"good.key": FILES["authority.key"]})
        self.assertIn("KEY_VALUES_MISMATCH", self.refused("services.certificate").message)

    # Proves: SERVICES-8
    def test_port_is_taken(self):
        self.host.holder = ("httpd", 8)
        self.assertIn("`httpd`", self.refused("safety.foreign").message)
        self.assertEqual([], self.host.effects)

    # Proves: NGINX-2
    def test_image_cannot_be_pulled(self):
        self.host.pull_error = "Error: unable to copy from source: manifest unknown"
        self.assertIn("manifest unknown", self.refused("nginx.image").message)
        self.assertEqual([], self.host.effects)

    # Proves: NGINX-5, CALLS-31, SAFETY-3
    def test_unit_is_active_but_nothing_answers(self):
        self.host.crashes = True
        with self.host.serving():
            failure = self.refused("nginx.start")
            self.assertIn("[emerg] an example", failure.detail)
            # That is no proof of anything: `read` fails, and the core makes `unknown` of it.
            self.refused("safety.unknown", "read")

    # Proves: SERVICES-14
    def test_a_server_with_another_certificate(self):
        # It fits the first endpoint, but not the second one.
        self.host.files = dict(FILES, **{"good" + end: FILES["other-name" + end] for end in (".crt", ".key")})
        with self.host.serving():
            self.host.files = FILES
            self.assertIn("localhost", self.refused("nginx.start").message)
            self.refused("trust.tls-verification-failed", "read")

    # Proves: SERVICES-11
    def test_firewall_is_off(self):
        self.host.firewall = False
        with self.host.serving():
            self.host.do("create")
            self.assertEqual("present", self.host.do("read").name)
        self.assertEqual({}, self.host.definitions)


class Foreign(Case):
    """Nothing of others is changed, whatever the operation."""

    def check(self, said):
        for operation in ("create", "remove"):
            self.assertIn(said, self.refused("safety.foreign", operation).message)
            self.assertEqual([], self.host.effects)
        found = self.host.do("read")
        self.assertEqual("foreign", found.name)
        self.assertIn(said, found.reason)

    # Proves: NGINX-11, SAFETY-1, SAFETY-2
    def test_unit_file(self):
        self.host.unit.write_text("# bootwright.io/owner: fedcba9876543210/ArtifactServer/files\n[Container]\n")
        self.check("unit file")

    # Proves: NGINX-11
    def test_container(self):
        self.host.containers = [{"Id": "1", "State": "exited", "Labels": None}]
        self.check("container")

    # Proves: NGINX-11
    def test_unit_of_another_file(self):
        self.host.loaded = {"LoadState": "loaded", "SourcePath": "", "FragmentPath": "/etc/systemd/system/%s.service" % UNIT}
        self.check("/etc/systemd/system")

    # Proves: NGINX-11
    def test_firewall_service(self):
        self.host.definitions[UNIT] = ("", "443/tcp")
        self.check("firewalld service")

    # Proves: NGINX-11
    def test_folder(self):
        for name in ("conf", "log"):
            folder = self.host.folder / name
            folder.mkdir(0o700)
            (folder / "note").write_text("mine")
            self.check(str(folder))
            self.assertEqual("mine", (folder / "note").read_text())
            (folder / "note").unlink()
            folder.rmdir()

    # Proves: SAFETY-1
    def test_links_are_never_followed(self):
        outside = self.host.root / "outside"
        outside.mkdir()
        (outside / "file").write_text("mine")
        for path in (self.host.folder / "conf", self.host.folder / "log", self.host.unit):
            path.symlink_to(outside)
            self.check("is a link")
            path.unlink()
        self.host.folder.parent.chmod(0o777)
        self.check("another account can change it")
        self.assertEqual("mine", (outside / "file").read_text())


class Remove(Case):
    # Proves: NGINX-12, SAFETY-1
    def test_only_what_is_ours(self):
        host = self.host
        host.permanent.add(("public", "service", "ssh"))
        with host.serving():
            host.do("create")
        (host.served / "publication").mkdir()
        # The container writes into its log folder: a link there must not lead the removal to somewhere else.
        outside = host.root / "outside"
        outside.mkdir()
        (outside / "file").write_text("mine")
        (host.folder / "log" / "access.log").symlink_to(outside / "file")
        (host.folder / "log" / "more").symlink_to(outside)
        host.do("remove")
        self.assertEqual("mine", (outside / "file").read_text())
        self.assertTrue((host.served / "publication").is_dir())
        self.assertEqual({("public", "service", "ssh")}, host.permanent)
        host.permanent.clear()
        self.assertGone()
        host.do("remove")
        self.assertEqual([], host.effects)

    # Proves: NGINX-12
    def test_after_a_restart_and_without_firewalld(self):
        host = self.host
        for running in (True, False):
            with self.subTest(running=running), host.serving():
                host.firewall = True
                host.do("create")
                # The next start of firewalld takes the permanent rules.
                host.runtime = set(host.permanent)
                self.assertEqual("present", host.do("read").name)
                host.firewall = running
                host.runtime = host.runtime if running else set()
                host.do("remove")
                self.assertGone()

    # Proves: SERVICES-10
    def test_port_that_others_opened_stays(self):
        host = self.host
        theirs = ("public", "port", "%d/tcp" % host.port)
        host.permanent.add(theirs)
        host.runtime.add(theirs)
        with host.serving():
            host.do("create")
        host.do("remove")
        self.assertEqual(({theirs}, {theirs}), (host.permanent, host.runtime))


class Interrupted(Case):
    def stopped(self, operation, number):
        """Whether the operation was stopped before its effect `number`."""
        self.host.stop_before = number
        try:
            self.host.do(operation)
            return False
        except Stopped:
            return True
        finally:
            self.host.stop_before = None

    # Proves: NGINX-4, NGINX-12, CALLS-5
    def test_create(self):
        host = self.host
        number = 1
        with host.serving():
            while self.stopped("create", number):
                with self.subTest(number, last=host.effects[-1:]):
                    self.assertIn(host.do("read").name, ("absent", "partial"))
                    if number % 2:
                        host.do("create")
                        self.assertEqual("present", host.do("read").name)
                    host.do("remove")
                    self.assertGone()
                    host.images.clear()
                number += 1
        self.assertGreater(number, 12)

    # Proves: NGINX-12, CALLS-5, DESTROY-85
    def test_remove(self):
        host = self.host
        number, more = 1, True
        with host.serving():
            while more:
                host.do("create")
                more = self.stopped("remove", number)
                with self.subTest(number, last=host.effects[-1:]):
                    if more:
                        self.assertIn(host.do("read").name, ("present", "partial"))
                    host.do("remove")
                    self.assertGone()
                number += 1
        self.assertGreater(number, 8)


if __name__ == "__main__":
    unittest.main(warnings="ignore")
