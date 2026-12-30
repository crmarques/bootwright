"""What all stand-ins share: one state, one engine for the programs that they replace, names, certificates and servers.

The engine is that of the Ceph tests. A host is a folder below `box.WORLD`, and each program that it has is a link to one
script. The script asks the world, and the world plays the program. What must be answered at a network address is a server
in this process.
"""

import importlib
import os
import pathlib
import ssl
import subprocess
import sys
import threading
import time
import traceback

import box

REPOSITORY = pathlib.Path(__file__).resolve().parent.parent.parent
CONTROLLER = "controller"
FREE = "192.0.2."  # the addresses from 192 on are nobody's in the example
sys.path[:0] = [str(REPOSITORY / "runtime"), str(REPOSITORY / "runtime/tests")]


def fake(folder, name):
    """A module of the tests of an extension or add-on. Each has a package `lib` of its own, so none stays loaded."""
    known, paths = set(sys.modules), sys.path[:]
    sys.path.insert(0, str(REPOSITORY / folder / "tests"))
    try:
        return importlib.import_module(name)
    finally:
        sys.path[:] = paths
        for other in set(sys.modules) - known:
            places = [getattr(sys.modules[other], "__file__", None) or "", *getattr(sys.modules[other], "__path__", [])]
            if any(place.startswith((str(REPOSITORY / "extensions"), str(REPOSITORY / "addons"))) for place in places):
                del sys.modules[other]


import support  # noqa: E402

ceph = fake("extensions/ceph", "cluster_fake")
End = ceph.End


class World(ceph.World):
    """The state of everything outside of the program that is tried."""

    def __init__(self, inputs):
        self.inputs, self.odd, self.machines, self.servers = inputs, [], {}, {}
        self.names, self.unknown = {}, set()  # what the name server says, and what somebody asked in vain
        self.authorities, self.started = {}, time.monotonic()
        self.after = []  # what looks at the state after each program, with the lock
        self.given_to = {}  # by program, its input
        for name, text in ("program", ceph.CLIENT), ("cut", ""), ("effects", ""):
            (box.WORLD / name).write_text(text)
        (box.WORLD / "program").chmod(0o755)
        super().__init__(box.WORLD, {
            "hosts": {}, "clusters": {}, "faults": {}, "registry": {}, "login": None, "licence": True, "template": ceph.TEMPLATE,
            "own": []})

    def say(self, text):
        print("%7.1f  %s" % (time.monotonic() - self.started, text), flush=True)

    def wrong(self, text):
        """Something that a stand-in did not expect. The scenario fails at its end."""
        if text not in self.odd:
            self.odd.append(text)
            self.say("ODD: " + text)

    def soon(self, seconds, action, *arguments):
        """Something that happens by itself after a while."""
        def act():
            try:
                action(*arguments)
            except Exception:
                self.wrong(traceback.format_exc())
        timer = threading.Timer(seconds, act)
        timer.daemon = True
        timer.start()

    def play(self, client):
        """All programs take turns. One that reads its input does so before its turn: in a pipe, another one of them writes it."""
        def read():
            try:
                with open("/proc/%s/fd/4" % client) as stream:
                    self.given_to[client] = stream.read()
            except OSError:
                return  # it is gone
            self.play(client)
        words = pathlib.Path(self.folder, "ask." + client).read_text().split("\0")
        if "-" in words and client not in self.given_to:
            threading.Thread(target=read, daemon=True).start()
        else:
            super().play(client)

    def given(self):
        return self.given_to.pop(self.client) if self.client in self.given_to else super().given()

    def answer(self, name, arguments):
        done = super().answer(name, arguments)
        if done.err and done.err.startswith("Traceback"):
            self.wrong("`%s %s` on %s: %s" % (name, " ".join(arguments), self.host, done.err))
        try:
            self.settle()
        except Exception:
            self.wrong("after `%s %s` on %s: %s" % (name, " ".join(arguments), self.host, traceback.format_exc()))
        return done

    def settle(self):
        with self.lock:
            for look in self.after:
                look(self)

    def give(self, host, *programs):
        """Links that make a program of the world a program of this host."""
        folder = box.WORLD / host / "bin"
        folder.mkdir(parents=True, exist_ok=True)
        for name in programs:
            if not os.path.lexists(folder / name):
                (folder / name).symlink_to("../../program")

    # Names and addresses.

    def name(self, address, *names):
        """The name server of the platform. A name can begin with `*.`."""
        self.names.update(dict.fromkeys(names, address))

    def place(self, name):
        """The address that the name server gives for a name, or nothing."""
        return self.names.get(name) or self.names.get("*." + name.partition(".")[2])

    def outside(self, *names):
        """An address for something that the input only names."""
        used = {int(address.rpartition(".")[2]) for address in self.names.values() if address.startswith(FREE)}
        address = FREE + str(next(number for number in range(192, 255) if number not in used))
        self.name(address, *names)
        box.address("add", address)
        return address

    # Certificates and servers.

    def authority(self, name):
        """An authority that the input does not make itself, such as the one of the hardware controllers."""
        if name not in self.authorities:
            folder = box.WORLD / "authorities" / name
            folder.mkdir(parents=True)
            self.authorities[name] = support.certificate(folder, "ca", "-addext", "keyUsage=critical,keyCertSign")
        return self.authorities[name]

    def trust(self, name):
        return pathlib.Path(self.authority(name)[1]).read_text()

    def certificate(self, authority, *names):
        key, cert = self.authority(authority)
        folder = pathlib.Path(cert).parent
        if not (folder / (names[0] + ".crt")).exists():
            other = ",".join("DNS:" + name for name in names)
            subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "30",
                            "-keyout", folder / (names[0] + ".key"), "-out", folder / (names[0] + ".crt"), "-subj", "/CN=" + names[0],
                            "-addext", "subjectAltName=" + other, "-addext", "basicConstraints=critical,CA:FALSE", "-CA", cert, "-CAkey", key],
                           check=True, capture_output=True)
        return folder / (names[0] + ".key"), folder / (names[0] + ".crt")

    def trusts(self, bundle, address, port):
        """Whether who has these authorities trusts the certificate that is shown there."""
        server = self.servers.get((address, port))
        if not server or not server.cert:
            return False
        words = ["openssl", "verify", "-no-CAfile", "-no-CApath", "-partial_chain", "-trusted", "/dev/stdin", server.cert]
        return subprocess.run(words, input=bundle, text=True, capture_output=True).returncode == 0

    def listen(self, address, port, answer, key=None, cert=None):
        """`answer(handler, method, path, body)` gives the status, the headers and the body, or nothing to break off."""
        def guarded(handler, method, path, body):
            try:
                return answer(handler, method, path, body)
            except Exception as error:
                self.wrong("%s %s at %s:%d: %r" % (method, path, address, port, error))
                raise

        class Server(support.Server):
            def server_bind(self):
                self.server_address = (address, port)
                super().server_bind()

        self.close(address, port)
        server = self.servers[address, port] = Server(guarded, key, cert)
        server.cert = cert
        return server

    def close(self, address, port):
        server = self.servers.pop((address, port), None)
        if server:
            server.stop()


def fetch(url, **headers):
    """How hardware reads a medium: it does not check from whom (`verification: unverified`)."""
    import urllib.request
    request = urllib.request.Request(url, headers=headers)
    return urllib.request.urlopen(request, timeout=30, context=ssl._create_unverified_context())

