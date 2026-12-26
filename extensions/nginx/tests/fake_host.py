"""A controller for the tests: its folders are below a temporary one, and its programs answer like the real ones."""

import contextlib
import http.server
import json
import os
import pathlib
import re
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parent.parent.parent / "runtime")]

from ArtifactServer import main  # noqa: E402
from bootwright import run, ssh  # noqa: E402
from bootwright.call import Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from lib import parts  # noqa: E402

PROGRAM = """#!%s -ISB
import json, socket, sys
with socket.socket(socket.AF_UNIX) as connection:
    connection.connect("%s/socket")
    stream = connection.makefile("rw")
    stream.write(json.dumps(sys.argv) + "\\n")
    stream.flush()
    code, out, err = json.load(stream)
sys.stdout.write(out)
sys.stderr.write(err)
sys.exit(code)
"""
DIGEST = "sha256:" + "ab" * 32
UNIT = "bootwright-test-files"
MARK = "0123456789abcdef/ArtifactServer/files"


def certificates(folder):
    """An authority, and by name a certificate with its key."""
    def openssl(*arguments):
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", *arguments], check=True, cwd=folder,
                       capture_output=True)

    def signed(name, *more, names="subjectAltName=IP:127.0.0.1,DNS:localhost", authority="FALSE"):
        openssl("-subj", "/CN=127.0.0.1", "-keyout", name + ".key", "-out", name + ".crt", "-CA", "ca.crt", "-CAkey", "ca.key",
                "-addext", names, "-addext", "basicConstraints=critical,CA:" + authority, *more)
    openssl("-subj", "/CN=Example authority", "-keyout", "ca.key", "-out", "ca.crt")
    signed("good")
    signed("other-name", names="subjectAltName=IP:127.0.0.1,DNS:files.example.com")
    signed("authority", authority="TRUE")
    with contextlib.suppress(subprocess.CalledProcessError):  # openssl before 3.4 has no such options
        signed("expired", "-not_before", "20200101000000Z", "-not_after", "20200102000000Z")
    return {file.name: file.read_text() for file in pathlib.Path(folder).iterdir()}


def secret(files, name="good"):
    return {"files-tls": {"tls.crt": files[name + ".crt"], "tls.key": files[name + ".key"], "ca.crt": files["ca.crt"]}}


def free_port():
    with socket.socket() as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


class Host:
    """The state of the controller. `effects` lists what was changed. `stop_before` ends the call before one
    of them, given by its number or text."""

    def __init__(self, cleanup, files):
        folder = tempfile.TemporaryDirectory(prefix="bootwright-test-")
        cleanup(folder.cleanup)
        self.root, self.files, self.port = pathlib.Path(folder.name), files, free_port()
        self.units, self.services, self.processes = (self.root / name for name in ("units", "services", "proc"))
        self.folder = self.services / "test" / "files"
        self.served = self.folder / "served"
        self.served.mkdir(parents=True)
        for path in (self.units, self.processes, self.processes / "7", self.processes / "8"):
            path.mkdir()
        for path in (self.units, self.services, self.folder.parent, self.folder, self.served):
            path.chmod(0o711)
        (self.processes / "7" / "cgroup").write_text("0::/system.slice/%s.service/libpod-payload-1\n" % UNIT)
        (self.processes / "8" / "cgroup").write_text("0::/system.slice/httpd.service\n")
        self.unit = self.units / (UNIT + ".container")
        self.images, self.containers, self.loaded, self.holder = set(), [], {}, None
        self.firewall, self.definitions, self.permanent, self.runtime = True, {}, set(), set()
        self.commands, self.effects, self.stop_before, self.pull_error, self.crashes = [], [], None, None, False
        real = {"write": ssh.Host.write, "mkdir": os.mkdir, "rmtree": shutil.rmtree, "unlink": os.unlink}

        def watched(name):
            def change(first, *arguments, **more):
                path = str(arguments[0] if name == "write" else first)
                if path.startswith(str(self.root)):
                    self.effect(name + " " + os.path.basename(path))
                return real[name](first, *arguments, **more)
            return change
        for patch in (mock.patch.multiple(parts, UNITS=str(self.units), SERVICES=str(self.services)),
                      mock.patch.multiple(main, PROCESSES=str(self.processes), START=2, EVERY=0.1),
                      mock.patch.object(run, "command", self.command), mock.patch.object(ssh.Host, "write", watched("write")),
                      mock.patch.object(main.os, "mkdir", watched("mkdir")), mock.patch.object(main.os, "unlink", watched("unlink")),
                      mock.patch.object(main.shutil, "rmtree", watched("rmtree")),
                      mock.patch.object(shutil, "which", lambda name: "/usr/bin/" + name)):
            patch.start()
            cleanup(patch.stop)

    def call(self, operation, name="good", **spec):
        spec = dict({"extension": "nginx", "machineRef": "controller", "port": self.port, "tls": {"secretRef": "files-tls"},
                     "endpoints": [{"name": "ip", "addressRef": "ip"}, {"name": "name", "addressRef": "alias"}],
                     "config": {"image": "registry.example.com/web/nginx:1.24"}}, **spec)
        contacts = [{"name": "ip", "address": "127.0.0.1"}, {"name": "alias", "address": "localhost"}]
        return FakeCall(operation, "ArtifactServer/files", spec=spec, secrets=secret(self.files, name), tools={"podman": "podman"},
                        hosts={"controller": {"local": True}}, inputs={"served": str(self.served)} if operation == "create" else {},
                        objects={"Machine/controller": {"spec": {"network": {"contacts": contacts}}}})

    def do(self, operation, **more):
        """Runs one operation from its start, like a new process."""
        self.effects = []
        return getattr(main, operation)(self.call(operation, **more))

    @contextlib.contextmanager
    def serving(self):
        """The port of the server. It answers only while the container runs."""
        host = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200 if self.path == "/ready" else 404)
                self.send_header("Content-Length", "0")
                self.end_headers()

            def log_message(self, *_):
                pass

        class Server(http.server.ThreadingHTTPServer):
            def verify_request(self, *_):
                return bool(host.containers) and not host.crashes

        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        with tempfile.TemporaryDirectory() as folder:
            for part in ("good.crt", "good.key"):
                pathlib.Path(folder, part).write_text(self.files[part])
            context.load_cert_chain(folder + "/good.crt", folder + "/good.key")
        server = Server(("127.0.0.1", self.port), Handler, bind_and_activate=False)
        server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
        server.server_bind()
        server.server_activate()
        thread = threading.Thread(target=server.serve_forever, args=(0.02,))
        thread.start()
        try:
            yield
        finally:
            server.shutdown()
            thread.join()
            server.server_close()

    @contextlib.contextmanager
    def programs(self):
        """A folder with the programs, for a shell. Each one passes its arguments on to the fake in this process."""
        def answer(connection):
            with connection, connection.makefile("rw") as stream:
                try:
                    stream.write(json.dumps(self.command(json.loads(stream.readline()), check=False)))
                except Stopped:
                    stream.write(json.dumps([1, "", "the test breaks this program"]))
                except Exception as defect:
                    stream.write(json.dumps([99, "", "a defect of the fake: %r" % defect]))

        def serve():
            with contextlib.suppress(OSError):
                while True:
                    answer(listener.accept()[0])
        with tempfile.TemporaryDirectory() as folder, socket.socket(socket.AF_UNIX) as listener:
            listener.bind(folder + "/socket")
            listener.listen()
            for name in ("podman", "systemctl", "ss", "ip", "firewall-cmd"):
                program = pathlib.Path(folder, name)
                program.write_text(PROGRAM % (sys.executable, folder))
                program.chmod(0o755)
            thread = threading.Thread(target=serve)
            thread.start()
            try:
                yield folder
            finally:
                listener.shutdown(socket.SHUT_RDWR)
                thread.join()

    # The programs.

    def effect(self, what):
        if self.stop_before in (len(self.effects) + 1, what):
            raise Stopped("the test")
        self.effects.append(what)

    def command(self, argv, check=True, code="build.failed", **_):
        self.commands.append([str(argument) for argument in argv])
        name = os.path.basename(argv[0]).replace("-", "_")
        answer = getattr(self, name)(*argv[1:])
        result = run.Result(*((answer, "", "") if isinstance(answer, int) else answer if isinstance(answer, tuple) else (0, answer, "")))
        if check and result.code:
            raise run.Failed("`%s`" % name, result, code)
        return result

    def podman(self, *argv):
        if argv[0] == "ps" and argv[-1] != "json":
            shown = [c for c in self.containers if "--all" in argv or c["State"] == "running"]
            return "".join("owner=%s\n" % (c["Labels"] or {}).get("bootwright.io/owner", "") for c in shown)
        if argv[0] == "ps":
            return json.dumps(self.containers)
        if argv[:2] == ("image", "exists"):
            return int(argv[2] not in self.images)
        if argv[:2] == ("image", "inspect"):
            return DIGEST + "\n"
        if argv[0] == "pull":
            if self.pull_error:
                return 125, "", self.pull_error
            self.effect("pull " + argv[-1])
            self.images.add(re.split(r"[:@]", argv[-1])[0] + "@" + DIGEST)
            return "f00d\n"
        if argv[0] == "rm":
            self.effect("rm")
            self.containers = [c for c in self.containers if c["Id"] != argv[-1]]
            return ""
        raise AssertionError(argv)

    def systemctl(self, *argv):
        if argv[:2] == ("show", "--property=ActiveState"):
            return "active\n" if self.firewall else "inactive\n"
        if argv[:2] == ("show", "--property=FragmentPath"):
            return self.loaded.get("FragmentPath", "/run/systemd/generator/" + argv[-1] if self.loaded else "") + "\n"
        if argv[0] == "show":
            return "".join("%s=%s\n" % pair for pair in (self.loaded or {"LoadState": "not-found", "SourcePath": ""}).items())
        self.effect(argv[0])
        if argv[0] == "daemon-reload":
            self.loaded = {"LoadState": "loaded", "SourcePath": str(self.unit)} if self.unit.exists() else {}
        elif not self.loaded:
            return 5, "", "Unit %s not loaded." % argv[1]
        elif argv[0] == "stop":
            self.containers = []
        elif argv[0] == "restart":
            labels = dict(line[6:].split("=", 1) for line in self.unit.read_text().splitlines() if line.startswith("Label="))
            self.containers = [{"Id": "c%d" % len(self.commands), "State": "running", "Labels": labels}]
        return ""

    def journalctl(self, *_):
        return "nginx: [emerg] an example\n"

    def openssl(self, *_):
        return "subject=CN=127.0.0.1\n"

    def ss(self, *_):
        name, process = self.holder or (("nginx", 7) if self.containers else (None, None))
        return 'LISTEN 0 511 0.0.0.0:1 0.0.0.0:* users:(("%s",pid=%d,fd=6))\n' % (name, process) if name else ""

    def ip(self, *argv):
        if argv[0] == "-oneline":
            return "1: lo    inet 127.0.0.1/8 scope host lo\n" + "2: eth0    inet 127.0.0.1/8 scope global eth0\n" * (argv[-1] == "127.0.0.1")
        return json.dumps([{"ifname": "lo", "flags": ["LOOPBACK"], "addr_info": [{"local": "127.0.0.1"}]},
                           {"ifname": "eth0", "flags": ["UP"], "addr_info": [{"local": "127.0.0.1"}]},
                           {"ifname": "eth1", "flags": ["UP"], "addr_info": [{"local": "192.0.2.1"}]}])

    def firewall_cmd(self, *argv):
        if not self.firewall:
            return 252, "", "FirewallD is not running"
        if argv == ("--state",):
            return "running\n"
        if argv[0] == "--get-zone-of-interface=eth0":
            return 2, "", "no zone"
        if argv == ("--get-default-zone",):
            return "public\n"
        permanent = argv[0] == "--permanent"
        return self.zone_tool(self.permanent if permanent else self.runtime, argv[permanent:], permanent)

    def firewall_offline_cmd(self, *argv):
        if any(argument.startswith("--remove-service=") for argument in argv):
            return 2, "", "Can't use lokkit options with other options."
        return self.zone_tool(self.permanent, [a.replace("-service-from-zone=", "-service=") for a in argv], True)

    def zone_tool(self, zones, argv, permanent):
        given = dict((argument.lstrip("-") + "=").split("=")[:2] for argument in argv)
        if "get-zones" in given:
            return "drop internal public\n"
        if "get-services" in given:
            return "ssh %s http\n" % " ".join(self.definitions)
        if "service" in given:
            if given["service"] not in self.definitions:
                return 101, "", "INVALID_SERVICE"
            return self.definitions[given["service"]]["get-ports" in given] + "\n"
        if "name" in given:
            text = pathlib.Path(given["new-service-from-file"]).read_text()
            self.effect("new-service")
            self.definitions[given["name"]] = (re.search("<description>(.*)</description>", text)[1],
                                               re.search('port="([0-9]+)"', text)[1] + "/tcp")
            return "success\n"
        if "delete-service" in given:
            self.effect("delete-service")
            del self.definitions[given["delete-service"]]
            return "success\n"
        action, value = next((key, value) for key, value in given.items() if key != "zone")
        verb, kind = action.split("-")
        entry = (given["zone"], kind, value)
        if verb == "query":
            return 0 if entry in zones else 1 if permanent or kind == "port" else 101
        self.effect("%s %s %s" % ("permanent" if permanent else "runtime", action, given["zone"]))
        (zones.add if verb == "add" else zones.discard)(entry)
        return "success\n"
