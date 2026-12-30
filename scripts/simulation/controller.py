"""The controller: the programs of it that a stand-in covers, and the file server that one of them starts."""

import json
import mimetypes
import os
import pathlib
import re
import time

import box
from machines import keyscan, login, systemd_run, tidy
from world import CONTROLLER, End, ceph, fake

nginx = fake("extensions/nginx", "fake_host")
ADDRESS = "192.0.2.10"
# `ssh -F <config> [--] <name> <command>`. With `-G`, it only shows its settings.
SSH = r"""#!/bin/sh
[ "$1" != -G ] || exec /mnt/real/ssh "$@"
said=$(/mnt/world/controller/bin/ssh-login "$2") || exit 255
for command; do :; done
set -- $said "$command"
/usr/bin/nsenter --target "$1" --mount --uts --wd=/ /usr/bin/env -i PATH="$2/bin" HOME="/home/$3" LOGNAME="$3" LANG=C.UTF-8 \
    SSH_CONNECTION="192.0.2.10 40000 $4 22" /bin/sh -c "$5"
code=$?
[ -e "/proc/$1" ] || { echo "Connection to $4 closed by remote host." >&2; exit 255; }
exit $code
"""
COVERED = ["dnf", "firewall-cmd", "firewall-offline-cmd", "journalctl", "mkksiso", "podman", "restorecon", "rpm", "ss", "ssh-keyscan", "systemctl",
           "systemd-run"]


class Controller(nginx.Host):
    """`podman`, `systemd` and `firewalld` of the controller, as the tests of `nginx` know them."""

    def __init__(self, world):
        self.world, self.commands, self.effects, self.stop_before, self.loaded, self.units = world, [], [], None, {}, {}
        self.images, self.containers, self.firewall = set(), [], True
        self.definitions, self.permanent, self.runtime = {}, set(), set()

    def burn(self):
        """Another computer has the address now. Its administrator put the keys there that they trust, and `/root` is as before."""
        self.world.close(ADDRESS, self.port)
        for place in "/var/lib/bootwright", "/run/bootwright", "/etc/containers/systemd", "/etc/systemd/system":
            tidy(place)
        self.__init__(self.world)

    def podman(self, *words):
        if words[:2] == ("image", "exists"):
            return int(words[2] not in self.images)
        if words[0] == "pull":
            self.images.add(words[-1])
            return "f00d\n"
        return super().podman(*words)

    def systemctl(self, *words):
        """The units of the file server come from its Quadlet file."""
        name = words[-1].removesuffix(".service")
        self.unit = pathlib.Path("/etc/containers/systemd", name + ".container")
        if words[0] == "daemon-reload":
            units = pathlib.Path("/etc/containers/systemd").glob("*.container")
            self.units = {one.stem: {"LoadState": "loaded", "SourcePath": str(one)} for one in units}
            return ""
        self.loaded = self.units.get(name, {})
        found = super().systemctl(*words)
        if words[0] in ("restart", "stop") and self.loaded:
            self.serve(name) if words[0] == "restart" else self.world.close(ADDRESS, self.port)
        return found

    def serve(self, name):
        """What nginx does with its configuration: the files of one folder, the reports of an installer, and a log."""
        text = self.unit.read_text()
        conf, served, log = (re.search(r"^Volume=(\S+):%s:" % place, text, re.M)[1] for place in ("/etc/bootwright-nginx", "/srv/bootwright", "/var/log/nginx"))
        self.port = int(re.search(r"^\s*listen (\d+) ssl;", pathlib.Path(conf, "nginx.conf").read_text(), re.M)[1])

        def answer(handler, method, path, _):
            path, _, query = path.partition("?")
            if path == "/ready":
                return 200, {}, b""
            status, headers, body, wanted = 404, {}, b"", handler.headers.get("Range") or ""
            file = pathlib.Path(served + path)
            if re.fullmatch(r"/[0-9a-f]+/report/[a-z]+", path):
                status = 204
            elif ".." not in path and file.is_file():
                status, body = 200, file.read_bytes()
                part = re.fullmatch(r"bytes=(\d+)-(\d*)", wanted)
                if part:
                    status, whole = 206, len(body)
                    body = body[int(part[1]):int(part[2] or whole) + 1]
                    headers["Content-Range"] = "bytes %s-%d/%d" % (part[1], int(part[1]) + len(body) - 1, whole)
                headers["Content-Type"] = mimetypes.guess_type(path)[0] or "application/octet-stream"
            with open(log + "/access.log", "a") as stream:
                stream.write(json.dumps({"time": time.strftime("%Y-%m-%dT%H:%M:%S+00:00", time.gmtime()), "client": handler.client_address[0], "method": method,
                                         "path": path, "query": query, "range": wanted, "status": str(status), "bytes": str(len(body))}) + "\n")
            return status, headers, b"" if method == "HEAD" or status == 204 else body
        self.world.listen(ADDRESS, self.port, answer, conf + "/tls.key", conf + "/tls.crt")


def program(name):
    """A program of the controller. `nginx.Host` gives an exit code, a text, or both with the error output."""
    def play(world, *words):
        result = world.controller.command([name, *words], check=False)
        raise End(result.code, result.out, result.err)
    return play


def systemctl(world, *words):
    """The units of the file server, those of a call on the controller itself, and the timers of Bootwright."""
    if words[-1].endswith((".timer", ".target")) or "timers" in " ".join(words):
        return ""
    if (world.host, words[1] if len(words) > 1 else "") in world.units or "--property=ActiveState,SubState,Result" in words or words[0] == "reset-failed":
        return ceph.systemctl(world, *words)
    return program("systemctl")(world, *words)


def mkksiso(world, *words):
    """The medium: a file that says what a machine does which starts it."""
    given = dict(zip(words[:-2:2], words[1:-2:2]))
    with open(given["--ks"]) as stream:
        answers = stream.read()
    with open(words[-2], "rb") as stream:
        version = json.loads(stream.readline())["version"]
    with open(words[-1], "w") as stream:
        json.dump({"kind": "rhel", "version": version, "kickstart": answers, "options": given["--cmdline"]}, stream)


HERE = {"dnf": lambda *_: "", "firewall-cmd": program("firewall-cmd"), "firewall-offline-cmd": program("firewall-offline-cmd"),
        "journalctl": program("journalctl"), "mkksiso": mkksiso, "podman": program("podman"), "restorecon": lambda *_: "", "rpm": lambda *_: "a-package\n",
        "ss": lambda *_: "", "ssh-keyscan": keyscan, "ssh-login": login, "systemctl": systemctl, "systemd-run": systemd_run}


def split():
    """The hosts have programs with the same names. So each one looks first where it runs."""
    for name, function in HERE.items():
        def play(world, *words, there=ceph.PROGRAMS.get(name), here=function):
            return (here if world.host == CONTROLLER or not there else there)(world, *words)
        ceph.PROGRAMS[name] = play


def furnish(world, inputs):
    """Covers the programs, and gives the controller its address."""
    split()
    world.controller = Controller(world)
    world.state["hosts"][CONTROLLER] = {"units": {}, "containers": [], "volumes": [], "address": ADDRESS, "firewall": None}
    folder = box.WORLD / CONTROLLER / "bin"
    folder.mkdir(parents=True)
    world.give(CONTROLLER, "ssh-login")
    for name in COVERED:
        (folder / name).write_text(ceph.CLIENT.replace("world=${0%/*/bin/*}", "world=" + str(box.WORLD)).replace('"$0"', '"%s/${0##*/}"' % folder))
        (folder / name).chmod(0o755)
    (folder / "ssh").write_text(SSH)
    (folder / "ssh").chmod(0o755)
    box.cover(folder, "/usr/bin")
    box.do("ip", "link", "add", "eth0", "type", "dummy")
    box.do("ip", "link", "set", "eth0", "up")
    box.do("ip", "address", "add", ADDRESS + "/32", "dev", "eth0")
    world.name(ADDRESS, inputs.fqdn(CONTROLLER))
    os.makedirs("/etc/containers/systemd", exist_ok=True)
