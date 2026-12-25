"""A person who follows the runbook gets the same server as `create`, on the fake controller. The folder `served/` is
there before the first block, as the core makes it."""

import os
import pathlib
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from fake_host import MARK, UNIT, Host, certificates, main, secret  # noqa: E402
from bootwright.testing import Runbook  # noqa: E402

FILES = {}


def setUpModule():
    with tempfile.TemporaryDirectory() as folder:
        FILES.update(certificates(folder))


class Follow(unittest.TestCase):
    def setUp(self):
        self.host = Host(self.addCleanup, FILES)

    def book(self, authority=True, **spec):
        host = self.host
        call = host.call("create", **spec)
        book = Runbook(machines={"controller": "local"}, visible=("extension",))
        about = {"spec": call.spec, "objects": call.objects, "secrets": secret(FILES)}
        if not authority:
            # The core passes a part that the operator did not give as an empty one.
            about["secrets"]["files-tls"]["ca.crt"] = ""
        made = book.ask(main.runbook, "create", "ArtifactServer/files",
                        inputs={"served": str(host.services / "${CONTEXT}" / "files" / "served")}, **about)
        book.ask(main.runbook, "read", "ArtifactServer/files", record=made["outputs"], **about)
        self.outputs = made["outputs"]
        return book

    def follow(self, book, **how):
        with self.host.programs() as book.programs:
            return book.follow(**how)

    def state(self):
        """All that is there, without the ID of the container."""
        host = self.host
        folder = [host.unit, *sorted(host.folder.rglob("*"))]
        return ([(path.name, oct(path.stat().st_mode), path.is_file() and path.read_text()) for path in folder],
                [(one["State"], one["Labels"]) for one in host.containers], host.definitions, host.permanent, host.runtime)

    # Proves: RUNBOOK-7, RUNBOOK-14, NGINX-13
    def test_the_same_as_create(self):
        host = self.host
        with host.serving():
            made = host.do("create")
            wanted = self.state()
            host.do("remove")
            book = self.book()
            for how in ({}, {"times": 2, "shells": True}):
                self.assertEqual([], self.follow(book, **how), book.printed)
                self.assertEqual("present", host.do("read").name)
                self.assertEqual(wanted, self.state())
        self.assertEqual(made["urls"], {name: book.values[url[2:-1]] for name, url in self.outputs["urls"].items()})
        self.assertEqual(made["accessLog"], self.outputs["accessLog"].replace("${CONTEXT}", "test"))

    # Proves: RUNBOOK-38, TRUST-7
    def test_without_an_authority_the_system_trust_counts(self):
        host, trust = self.host, self.host.root / "system-trust"
        trust.write_text(FILES["ca.crt"])
        with host.serving(), mock.patch.dict(os.environ, SSL_CERT_FILE=str(trust)):
            book = self.book(authority=False)
            self.assertEqual(self.book().blocks, book.blocks)
            self.assertEqual([], self.follow(book), book.printed)
            self.assertEqual("present", host.do("read").name)
        self.assertEqual(FILES["good.crt"], (host.folder / "conf" / "tls.crt").read_text())

    # Proves: RUNBOOK-14, RUNBOOK-40
    def test_a_program_that_fails_in_the_middle(self):
        host = self.host
        with host.serving():
            for effect in ("restart", "permanent add-service public", "runtime add-port public"):
                with self.subTest(effect):
                    book = self.book()
                    host.stop_before = effect
                    self.assertIn("NOT OK", self.follow(book)[0][1])
                    host.stop_before = None
                    self.assertEqual([], self.follow(book), book.printed)
                    self.assertEqual("present", host.do("read").name)
                    host.do("remove")

    # Proves: RUNBOOK-43, SAFETY-2
    def test_what_belongs_to_others_stays(self):
        host = self.host
        folder = host.folder / "conf"

        def unit_file():
            host.unit.write_text("# bootwright.io/owner: fedcba9876543210/ArtifactServer/files\n")

        def conf():
            folder.mkdir(0o700)
            (folder / "nginx.conf").write_text("mine")

        def container():
            host.containers = [{"Id": "1", "State": "exited", "Labels": None}]

        def fragment():
            host.loaded = {"LoadState": "loaded", "SourcePath": "", "FragmentPath": "/etc/systemd/system/%s.service" % UNIT}

        def port():
            host.holder = ("httpd", 8)

        def service():
            host.definitions[UNIT] = ("", "443/tcp")
        for number, (make, title, said) in enumerate((
                (unit_file, "Write the files of the server", "belongs to somebody else"), (conf, "Write the files of the server", "head"),
                (container, "Start the server", "belongs to somebody else"), (fragment, "Start the server", "comes from another file"),
                (port, "Start the server", "httpd"), (service, "Open the port in the firewall", "belongs to somebody else"))):
            with self.subTest(make.__name__):
                self.host = host = Host(self.addCleanup, FILES)
                folder = host.folder / "conf"
                make()
                with host.serving():
                    failed = dict(self.follow(self.book()))
                self.assertIn(said, failed[title])
                if title.startswith("Write"):
                    self.assertFalse((folder / "tls.key").exists())
                elif title.startswith("Start"):
                    self.assertNotIn("restart", host.effects)
                else:
                    self.assertEqual({UNIT: ("", "443/tcp")}, host.definitions)

    # Proves: SERVICES-11
    def test_firewall_is_off(self):
        self.host.firewall = False
        with self.host.serving():
            self.assertEqual([], self.follow(self.book()))
            self.assertEqual("present", self.host.do("read").name)

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_other_values_give_the_same_blocks(self):
        one = self.book()
        other = self.book(port=9443, config={"image": "localhost:5000/nginx@sha256:" + "cd" * 32})
        self.assertEqual(one.blocks, other.blocks)
        self.assertNotIn(MARK, str(one.blocks))

    def test_shell(self):
        found = subprocess.run(["shellcheck", "--version"], capture_output=True) if os.path.exists("/usr/bin/shellcheck") else None
        if not found:
            self.skipTest("shellcheck is not here")
        for title, run, *_ in self.book().blocks:
            text = "#!/bin/bash\n# shellcheck disable=SC2013,SC2153,SC2154,SC2034\n{\n%s\n}\n" % run
            done = subprocess.run(["shellcheck", "-"], input=text, capture_output=True, text=True)
            self.assertEqual("", done.stdout, title)
            real = run.replace(str(self.host.units), "/etc/containers/systemd").replace(str(self.host.root), "/var/lib/bootwright")
            self.assertLess(max(map(len, real.splitlines())), 115, title)


if __name__ == "__main__":
    unittest.main(warnings="ignore")
