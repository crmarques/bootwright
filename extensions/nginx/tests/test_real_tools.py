"""What the module writes, judged by the real programs: nginx in a container of this account, Quadlet, firewalld's tool.

Nothing is pulled and nothing of the host is changed. A test is skipped when its program or image is not here.
"""

import json
import os
import pathlib
import re
import shlex
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import textwrap
import time
import unittest
import unittest.mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from fake_host import HERE, MARK, UNIT, Host, certificates, main  # noqa: E402
from bootwright import http, run  # noqa: E402
from bootwright.access_log import AccessLog  # noqa: E402
from lib import firewall, parts  # noqa: E402

QUADLET = "/usr/libexec/podman/quadlet"
IMAGE = "registry.access.redhat.com/ubi9/nginx-124"
PUBLICATION = "ab" * 32


def output(*argv, **more):
    return subprocess.run(argv, capture_output=True, text=True, **more)


def quadlet(folder):
    """The command that systemd would run, as a list."""
    text = output(QUADLET, "--dryrun", env=dict(os.environ, QUADLET_UNIT_DIRS=str(folder))).stdout
    command = re.search(r"^ExecStart=(.*)$", text, re.M)[1]
    return [part.replace("\\x20", " ") for part in shlex.split(command)], text


class Configuration(unittest.TestCase):
    # Proves: NGINX-6
    def test_is_the_one_of_the_rule(self):
        spec = (HERE.parent.parent.parent / "specs" / "extensions" / "nginx" / "nginx.md").read_text()
        self.assertEqual(textwrap.dedent(re.search(r"^  ```nginx\n(.*?)^  ```", spec, re.M | re.S)[1]), parts.CONFIGURATION)
        for address, ipv6 in (("192.0.2.9", False), ("2001:db8::9", True), ("files.example.test", True)):
            with unittest.mock.patch.object(parts, "addresses", lambda _, one=address: {"a": "192.0.2.8", "b": one}):
                text = parts.configuration(None, 8443)
                self.assertEqual((1, ipv6), (text.count("  listen 8443 ssl;\n"), "  listen [::]:8443 ssl;\n" in text), address)
                self.assertNotIn("<port>", text)


@unittest.skipUnless(shutil.which("podman") and os.path.exists(QUADLET), "podman with Quadlet is not here")
class Nginx(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        found = output("podman", "image", "inspect", "--format={{.Digest}}", IMAGE + ":latest")
        if found.returncode:
            raise unittest.SkipTest("the image %s is not here" % IMAGE)
        with tempfile.TemporaryDirectory() as folder:
            cls.files = certificates(folder)
        cls.host = Host(cls.addClassCleanup, cls.files)
        # The fake answers for podman with the digest of the image that is really here.
        call = cls.host.call("create", config={"image": IMAGE + ":latest"})
        at, image = parts.place(call), IMAGE + "@" + found.stdout.strip()
        cls.host.folder.joinpath("conf").mkdir(mode=0o700)
        cls.host.folder.joinpath("log").mkdir(mode=0o700)
        files = {"nginx.conf": parts.configuration(call, cls.host.port), "tls.crt": parts.chain(call), "tls.key": parts.tls(call, "tls.key")}
        for name, text in files.items():
            main.write(call, os.path.join(at.conf, name), text, 0o600)
        main.write(call, at.file, parts.unit_file(call, at, image, "0" * 64), 0o644)
        argv, cls.generated = quadlet(cls.host.units)
        # Without systemd these options do not work.
        argv = [part for part in argv if part not in ("-d", "--replace", "--cgroups=split", "--sdnotify=conmon")]
        argv = [("bootwright-test-%d" % os.getpid() if part == UNIT else part) for part in argv]
        cls.container = subprocess.Popen(argv[:2] + ["--pull=never"] + argv[2:], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        cls.addClassCleanup(cls.end)
        cls.client = http.Client("https://localhost:%d" % cls.host.port, ca=cls.files["ca.crt"], timeout=10)
        for _ in range(100):
            try:
                cls.client.get("/ready")
                break
            except http.Unreachable:
                if cls.container.poll() is not None:
                    raise AssertionError(cls.container.stderr.read().decode())
                time.sleep(0.1)
        cls.log = str(cls.host.folder / "log" / "access.log")

    @classmethod
    def end(cls):
        """`--rm` removes the container when nginx ends."""
        cls.container.send_signal(signal.SIGTERM)
        cls.container.communicate(timeout=20)

    def publish(self, path=PUBLICATION):
        """Like the core: built beside `served/`, with the label of `served/`, then moved into place."""
        building = self.host.folder / "building"
        building.mkdir()
        (building / "boot.iso").write_bytes(bytes(range(256)) * 64)
        (building / "outside").symlink_to(self.host.root / "secret")
        (building / "key").symlink_to("/etc/bootwright-nginx/tls.key")
        (self.host.root / "secret").write_text("not for others")
        (building / "boot.iso").chmod(0o640)
        building.chmod(0o711)
        output("chcon", "--no-dereference", "--reference", str(self.host.served), str(building), *map(str, building.iterdir()))
        building.rename(self.host.served / path)
        self.addCleanup(shutil.rmtree, self.host.served / path, True)

    def status(self, path, method="GET", **headers):
        return self.client.request(method, path, headers=headers, expect=range(100, 600)).status

    def lines(self, part, **has):
        """As soon as there is one: nginx writes a line only after its answer."""
        for _ in range(1200):
            lines = [json.loads(line) for line in pathlib.Path(self.log).read_text().splitlines()]
            found = [line for line in lines if part in line["path"] + line["query"] and has.items() <= line.items()]
            if found:
                return found
            time.sleep(0.05)
        self.fail("The log has no line with `%s` and %s." % (part, has))

    # Proves: SERVICES-79, SERVICES-80
    def test_publish_and_withdraw(self):
        file = "/%s/boot.iso" % PUBLICATION
        self.assertEqual(404, self.status(file))
        self.publish()
        self.assertEqual(bytes(range(256)) * 64, self.client.get(file).body)
        part = self.client.get(file, headers={"Range": "bytes=2-3"}, expect=(206,))
        self.assertEqual((b"\x02\x03", "bytes 2-3/16384"), (part.body, part.headers["content-range"]))
        self.assertEqual(200, self.status(file, "HEAD"))
        for method in ("POST", "PUT", "DELETE"):
            self.assertIn(self.status(file, method), (403, 405))
        for path in ("/", "/" + PUBLICATION, "/" + PUBLICATION + "/", "/%s/other" % PUBLICATION, "/log/access.log",
                     "/%s/../../conf/tls.key" % PUBLICATION, "/%s/%%2e%%2e/%%2e%%2e/conf/tls.key" % PUBLICATION):
            self.assertIn(self.status(path), (400, 404), path)
        shutil.rmtree(self.host.served / PUBLICATION)
        self.assertEqual(404, self.status(file))

    # Proves: SERVICES-79, NGINX-3
    def test_links_do_not_leave_the_folder(self):
        self.publish()
        for name in ("outside", "key"):
            self.assertIn(self.status("/%s/%s" % (PUBLICATION, name)), (403, 404))

    # Proves: SERVICES-81, SERVICES-83, NGINX-8
    def test_reports_and_their_log(self):
        report = AccessLog(self.log, PUBLICATION)
        self.assertEqual(204, self.status("/%s/report/failed?disk%%20%%22sda%%22%%20is%%20not%%20empty" % PUBLICATION))
        line = self.lines("disk%20")[0]
        self.assertEqual(204, self.status("/%s/report/long?%s" % (PUBLICATION, "x" * 6000)))
        self.lines("/report/long")
        self.assertIn(self.status("/%s/report/failed" % PUBLICATION, "POST"), (403, 405))
        self.lines("/report/failed", method="POST")
        new = report.poll()
        self.assertEqual([("failed", 'disk "sda" is not empty'), ("long", "x" * 6000)], [(r.stage, r.message) for r in new[:2]])
        self.assertEqual({"time", "client", "method", "path", "query", "range", "status", "bytes"}, set(line))
        self.assertTrue(all(isinstance(value, str) for value in line.values()))
        self.assertEqual("disk%20%22sda%22%20is%20not%20empty", line["query"])
        # Above the 8 KiB of nginx, but one record of TLS: nginx closes the connection, maybe before a second one is out.
        refused = self.status("/" + "y" * 9000)
        self.assertIn(refused, (400, 414))
        self.lines("", status=str(refused))
        for text in pathlib.Path(self.log).read_text().splitlines():
            self.assertEqual(set(line), set(json.loads(text)))

    # Proves: SERVICES-82, NGINX-9
    def test_only_the_first_small_reads_of_a_connection_are_logged(self):
        self.publish("cd" * 32)
        with self.client.context.wrap_socket(socket.create_connection(("127.0.0.1", self.host.port)), server_hostname="localhost") as connection:
            for path in ["/%s/boot.iso" % ("cd" * 32)] * 30 + ["/%s/report/done" % ("cd" * 32)]:
                connection.sendall(("GET %s HTTP/1.1\r\nHost: x\r\nRange: bytes=0-0\r\n\r\n" % path).encode())
                answer = b""
                while b"\r\n\r\n" not in answer:
                    answer += connection.recv(4096)
        self.lines("cd" * 32 + "/report/done")
        self.assertEqual(["boot.iso"] * 9 + ["done"], [line["path"].rsplit("/", 1)[1] for line in self.lines("cd" * 32)])

    # Proves: NGINX-3, SERVICES-36, HANDOVER-12
    def test_container(self):
        for text in ("--network host", "--user 0", '--label bootwright.io/owner=' + MARK, "--entrypoint=/usr/sbin/nginx",
                     "/served:/srv/bootwright:ro,Z", "/conf:/etc/bootwright-nginx:ro,Z", "Restart=always",
                     "WantedBy=multi-user.target", "TimeoutStartSec=180"):
            self.assertIn(text, self.generated)
        with socket.create_connection(("127.0.0.1", self.host.port)) as plain:
            plain.sendall(b"GET /ready HTTP/1.0\r\n\r\n")
            self.assertIn(b" 400 ", plain.recv(4096).splitlines()[0])

    # Proves: NGINX-11
    def test_podman_shows_the_owner(self):
        shown = json.loads(output("podman", "ps", "--all", "--filter", "name=^bootwright-test-%d$" % os.getpid(),
                                  "--format", "json").stdout)
        self.assertTrue(main.works(shown[0]))
        self.assertEqual((MARK, 64), (shown[0]["Labels"]["bootwright.io/owner"], len(shown[0]["Labels"]["bootwright.io/content"])))
        self.assertTrue(shown[0]["Id"])


class Firewalld(unittest.TestCase):
    # Proves: NGINX-10, NGINX-12
    def test_offline_tool(self):
        with tempfile.TemporaryDirectory() as folder:
            real = run.command

            def command(argv, **more):
                if argv[0] == "firewall-cmd":
                    return run.Result(252, "", "not running")
                return real(["unshare", "--map-root-user", *argv[:1], "--system-config", folder, *argv[1:]], quiet=True, **more)
            if not shutil.which("firewall-offline-cmd") or output("unshare", "--map-root-user", "true").returncode:
                self.skipTest("firewall-offline-cmd or a user namespace is not here")
            file = pathlib.Path(folder, "service.xml")
            file.write_text(firewall.definition(MARK, 8443))
            with unittest.mock.patch.object(run, "command", command):
                self.assertIsNone(firewall.owner(UNIT))
                command(["firewall-offline-cmd", "--new-service-from-file=%s" % file, "--name=" + UNIT])
                command(["firewall-offline-cmd", "--zone=public", "--add-service=" + UNIT])
                self.assertEqual((MARK, ["8443/tcp"]), (firewall.owner(UNIT), firewall.ports(UNIT)))
                self.assertTrue(firewall.asked(firewall.permanent(), "public", "service", UNIT))
                firewall.close(UNIT)
                self.assertIsNone(firewall.owner(UNIT))
                self.assertFalse(firewall.asked(firewall.permanent(), "public", "service", UNIT))


if __name__ == "__main__":
    unittest.main(warnings="ignore")
