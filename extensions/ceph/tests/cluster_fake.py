"""Several hosts and the Ceph clusters on them, made of files, for the tests of `StorageCluster`.

A world is a folder with one folder per host. `/etc`, `/dev`, `/sys` and more of a host are real files there. What no
file can hold, such as its containers, is in `World.state`. Each program that a host has is a link in its folder `bin`
to the script CLIENT, and the world plays them all. The manager of a cluster works whenever some program runs, on all
hosts, as long as nobody stops it.

The answers have the form of those that Ceph 20 gave on real hosts or in a container. `faults` in the state makes a
program refuse, lie or wait. `effect` counts everything that changes something, and can cut the power there.
"""

import base64
import contextlib
import fcntl
import fnmatch
import glob
import json
import os
import re
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import threading
import time
import traceback
import urllib.parse
import zlib

# A program of a host: it leaves its arguments in a file, knocks at the door of the world, and waits for its exit
# code. The world reads its input and writes its output through `/proc`, at numbers that no redirection uses. A test that
# was killed answers nobody any more, and what its hosts still ran ends too. The five seconds can be over in the middle of
# the line, so what was read before counts too.
CLIENT = r"""#!/bin/bash
world=${0%/*/bin/*}
printf '%s\0' "$0" "$@" >"$world/ask.$$"
/usr/bin/mkfifo "$world/end.$$"
exec 3<>"$world/end.$$" 4<&0 5>&1 6>&2
echo $$ 1<>"$world/door"
read number <"$world/number"
code=
until read -t 5 part <&3; do code+=$part; [ -e "/proc/$number" ] || kill -9 0; done
code+=$part
[ "$code" != cut ] || kill -9 0
exit "$code"
"""
# What real answers hold beside the values that a caller asks for.
SECRETS = {"lockbox": "AQDlockbox-Key-7==", "sts": "Sts-Key-81234567", "hash": "$2b$12$password-Hash-9",
           "bootstrap": "generated-Password-9", "administrator": "AQDexamplekeyexamplekeyexamplekey=="}
LICENCE = "mgr/cephadm/20.2.1-405_license_0123456789abcdef0123456789abcdef"
DENIED = "[errno 13] RADOS permission denied (error connecting to the cluster)"  # by a monitor that lives
KEYRING = "[client.admin]\n\tkey = %s\n" % SECRETS["administrator"]
LOG, MESSAGES = "/var/log/ceph/cephadm.log", "/var/log/messages"
# The options of `cephadm bootstrap`, and how many values each has.
OPTIONS = {
    "--image": 1, "--fsid": 1, "--mon-ip": 1, "--allow-fqdn-hostname": 0, "--cluster-network": 1, "--ssh-user": 1,
    "--ssh-private-key": 1, "--ssh-public-key": 1, "--config": 1, "--initial-dashboard-user": 1,
    "--dashboard-password-noupdate": 0, "--skip-pull": 0, "--skip-monitoring-stack": 0, "--no-cleanup-on-failure": 0,
    "--automatically-accept-license": 0, "--disable-ibm-call-home": 0}
SSH_KEYS = "rsa", "ecdsa"  # what `sshd` may offer. No host here has the first one
FIRST_SERVICES = {"mon": {"count": 5}, "mgr": {"count": 2}, "crash": {"host_pattern": "*"}}
MODULES = ["cephadm", "dashboard", "iostat", "nfs", "prometheus", "restful"]
WITHOUT_LABEL = ("alertmanager", "grafana", "haproxy", "keepalived", "mgmt-gateway", "node-exporter", "oauth2-proxy",
                 "prometheus")
# What cephadm writes for a daemon into `/etc/sysctl.d`, but only when the running kernel has another value.
INGRESS = {"net.ipv4.ip_forward": "1", "net.ipv4.ip_nonlocal_bind": "1"}
KERNEL = {"osd": {"fs.aio-max-nr": "2097152"}, "haproxy": INGRESS, "keepalived": INGRESS}
TEMPLATE = """server {
    listen {{ spec.port or 443 }} ssl;
    {% if enable_oauth2_proxy %}
    location /oauth2/ {
        proxy_pass https://oauth2_proxy_servers;
        proxy_set_header Host $host;
        proxy_set_header X-Auth-Request-Redirect $scheme://$host$request_uri;
    }
    {% endif %}
    location / {
        proxy_pass {{ dashboard_scheme }}://dashboard_servers;
        {% if enable_oauth2_proxy %}
        auth_request /oauth2/auth;
        auth_request_set $token $upstream_http_x_auth_request_access_token;
        proxy_set_header X-Access-Token $token;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Host $host:80;

        {% endif %}
    }
    location /grafana {
        {% if enable_oauth2_proxy %}
        # Pass role header to Grafana
        proxy_set_header X-WEBAUTH-ROLE $http_x_auth_request_role;

        {% endif %}
    }
}
"""


# The module `cephadm` in the image of Ceph, and MD5 on a host in FIPS mode. With the fault `needs-md5`, the first one
# does not have `usedforsecurity`, like 20.2.1 and 20.2.6. With the value `nowhere`, it does not have the function.
UTILS = """from orchestrator import OrchestratorError
import hashlib


def md5_hash(input_value: str) -> str:
    input_str = str(input_value).encode('utf-8')
    hash_object = hashlib.md5(input_str, usedforsecurity=False)
    return hash_object.hexdigest()
"""
HASHLIB = """def md5(text, usedforsecurity=True):
    if usedforsecurity:
        raise ValueError("[digital envelope routines] unsupported")
    return type("Hash", (), {"hexdigest": lambda self: "0" * 32})()
"""


class World:
    """The state of everything, and the programs of all hosts, one after the other. `with world:` stops them."""

    def __init__(self, folder, state):
        self.folder, self.state, self.calls, self.host, self.client = str(folder), state, [], None, None
        self.hosts, self.clusters, self.faults = state["hosts"], state["clusters"], state["faults"]
        self.environments, self.units = set(), {}
        self.zapped = []  # the disks that had an OSD when somebody cleared them, whole or half
        self.lock, self.thread = threading.RLock(), threading.Thread(target=self.serve)
        with open(self.folder + "/number", "w") as stream:
            stream.write("%d\n" % os.getpid())
        os.mkfifo(self.folder + "/door")
        self.door = os.open(self.folder + "/door", os.O_RDWR)
        self.thread.start()

    def __enter__(self):
        self.lock.acquire()
        return self

    def __exit__(self, *_):
        self.lock.release()

    def serve(self):
        with open(self.door) as door:
            for line in door:
                if not line.strip():
                    return
                self.play(line.strip())

    def end(self):
        self.kill()
        self.stop("*/run/units/*")
        os.write(self.door, b"\n")
        self.thread.join()

    def kill(self):
        """Every unit ends at once, with all that it started. Nothing of it can leave its first process."""
        from bootwright import guard
        for process in [one for one in self.units.values() if one.poll() is None]:
            os.kill(process.pid, signal.SIGSTOP)
            while guard.below({process.pid}):
                for one in guard.below({process.pid}):
                    with contextlib.suppress(ProcessLookupError):
                        os.kill(one, signal.SIGKILL)
            process.kill()
            process.wait()

    def stop(self, files):
        """Ends these units of a page, which `runbook_case` starts."""
        for path in glob.glob(self.folder + "/" + files):
            with contextlib.suppress(ProcessLookupError, FileNotFoundError):
                with open(path) as stream:
                    process = int(stream.read())
                os.unlink(path)
                os.killpg(process, signal.SIGKILL)

    def later(self, client, slow):
        """The fault `slow <part of a command>`: the program does nothing until somebody takes the fault away, and
        never when it was ended before."""
        while slow in self.faults and os.path.exists("/proc/" + client):
            time.sleep(0.02)
        if os.path.exists("/proc/" + client):
            self.play(client)

    def play(self, client):
        """One program, from its arguments to its exit code."""
        ask, end = self.folder + "/ask." + client, self.folder + "/end." + client
        with open(ask) as stream:
            program, *arguments = stream.read().split("\0")[:-1]
        for one in [one for one in self.faults if one.startswith("slow ") and one[5:] in " ".join(arguments)]:
            if self.fault(one):
                return threading.Thread(target=self.later, args=(client, one)).start()
        with self.lock:
            self.client, self.host, name = client, *program.split("/")[-3::2]
            self.calls.append([self.host, name, *arguments])
            self.environments.update(self.environment())
            done = self.answer(name, arguments)
        if done.code == "hangs":
            return open(self.folder + "/left", "w").close()
        try:
            for number, text in (5, done.out), (6, done.err and done.err + "\n"):
                if text:
                    with open("/proc/%s/fd/%d" % (client, number), "w") as stream:
                        stream.write(text)
            with open(os.open(end, os.O_WRONLY | os.O_NONBLOCK), "w") as stream:
                stream.write("%s\n" % done.code)
        except OSError:
            pass  # it is gone: the power went, or somebody ended it
        os.unlink(ask)
        os.unlink(end)

    def answer(self, name, arguments):
        try:
            if os.path.exists(self.folder + "/off"):
                raise Cut
            tick(self)
            swap_disks(self)
            try:
                done = End(0, PROGRAMS[name](self, *arguments) or "")
            except End as found:
                done = found
            tick(self)
            return done
        except Cut:
            return End("cut")
        except Hangs:
            return End("hangs")
        except Exception:
            return End(1, err=traceback.format_exc())

    @property
    def here(self):
        return self.hosts[self.host]

    def holds(self, path):
        """Whether any program has this file open, also a unit while the controller asks for its state."""
        wanted = os.stat(self.path(path))
        for place in glob.glob("/proc/[0-9]*/fd/*"):
            try:
                if os.path.samestat(os.stat(place), wanted):
                    return True
            except OSError:
                pass  # it was closed meanwhile, or is of another account
        return False

    def given(self):
        """The standard input of the program."""
        with open("/proc/%s/fd/4" % self.client) as stream:
            return stream.read()

    def environment(self):
        try:
            with open("/proc/%s/environ" % self.client) as stream:
                return stream.read().split("\0")
        except OSError:
            return []  # somebody ended it while it waited for its turn

    def path(self, path, host=None):
        return self.folder + "/" + (host or self.host) + path

    def read(self, path, host=None):
        try:
            with open(self.path(path, host)) as stream:
                return stream.read()
        except FileNotFoundError:
            return ""

    def write(self, path, text, host=None):
        os.makedirs(os.path.dirname(self.path(path, host)), exist_ok=True)
        with open(self.path(path, host), "w") as stream:
            stream.write(text)

    def remove(self, pattern, host=None):
        for path in glob.glob(self.path(pattern, host)):
            shutil.rmtree(path) if os.path.isdir(path) and not os.path.islink(path) else os.unlink(path)

    def fault(self, name):
        """Whether a fault happens now. A number is how often it still does."""
        left = self.faults.get(name, self.faults.get(name + "@" + (self.host or "")))
        if isinstance(left, int) and not isinstance(left, bool):
            key = name if name in self.faults else name + "@" + self.host
            self.faults[key] = max(0, left - 1)
        return left

    def told(self, what, line):
        """The fault `refuses ...`, `hangs ...` or `forgets ...` of a command that starts like this."""
        found = [one for one in self.faults if one.startswith(what) and line.startswith(one[len(what):])]
        return self.fault(found[0]) if found else None

    def effect(self, text, host=None):
        """Something changes now. Without power, the program ends there. The fault `hangs at` stops only this one."""
        text = "%s: %s" % (host or self.host, text)
        if self.faults.get("hangs at", text + "?") in text:
            del self.faults["hangs at"]
            raise Hangs
        if not power(self.folder, text):
            raise Cut


def swap_disks(world):
    """The fault `disks-swap`: at each program, two disks change their names. Linux does that to none that is open."""
    names = world.fault("disks-swap")
    if not names or any(world.holds("/dev/" + name) for name in names):
        return
    world.state["swaps"] = world.state.get("swaps", 0) + 1
    first, second = names
    for place in "/dev/", "/sys/class/block/":
        os.rename(world.path(place + first), world.path(place + "other"))
        os.rename(world.path(place + second), world.path(place + first))
        os.rename(world.path(place + "other"), world.path(place + second))
    # The number stays with the name.
    numbers = [world.read("/sys/class/block/%s/dev" % name) for name in names]
    for name, number in zip(names, reversed(numbers)):
        world.write("/sys/class/block/%s/dev" % name, number)
    other = {first: second, second: first}
    for link in glob.glob(world.path("/dev/disk/by-id/*")):
        name = os.path.basename(os.readlink(link))
        if name in other:
            os.unlink(link)
            os.symlink("../../" + other[name], link)
    for one in world.here["volumes"]:
        one["disk"] = other.get(one["disk"], one["disk"])


def power(folder, text):
    """Counts the effect, and says whether there is power for it. It goes before the one that the first line of `cut`
    names: its number, or a part of its text."""
    with open(folder + "/effects", "a+") as stream:
        fcntl.flock(stream, fcntl.LOCK_EX)
        stream.seek(0)
        number = len(stream.readlines()) + 1
        with open(folder + "/cut") as other:
            cut = other.readline().strip()
        if os.path.exists(folder + "/off") or cut and (number >= int(cut) if cut.isdigit() else cut in text):
            open(folder + "/off", "w").close()
            return False
        stream.write(text.replace("\n", " ") + "\n")
        return True


class Cut(Exception):
    """The power is off."""


class Hangs(Exception):
    """The program goes on for ever, until somebody ends it."""


class End(Exception):
    """A program ends with a code and what it says."""

    def __init__(self, code=0, out="", err=""):
        super().__init__(code)
        self.code, self.out, self.err = code, out, err


# --- Programs of a host ---------------------------------------------------------------------------

def systemctl(world, action, *rest):
    units = world.here["units"]
    if action == "list-units":
        return "".join("%s loaded %s %s Ceph %s\n" % (name, state, "running" if state == "active" else "dead", name)
                       for name, state in units.items() if fnmatch.fnmatch(name, rest[-1]))
    if action == "show" and "--value" in rest:
        assert rest[-1] == "firewalld.service", rest
        return "active\n" if world.here["firewall"] is not None else "inactive\n"
    if action == "stop" and rest[0].endswith(".*"):
        return world.stop("%s/run/units/%s" % (world.host, rest[0]))  # no failure when there is none
    if action == "show":
        process = world.units.get((world.host, rest[0]))
        ended = process and process.poll()
        return "ActiveState=%s\nSubState=%s\nResult=%s\n" % (
            ("inactive", "dead", "success") if not process else ("active", "running", "success") if ended is None
            else ("failed", "failed", "exit-code") if ended else ("active", "exited", "success"))
    if action == "daemon-reload":
        for name in [name for name, state in units.items() if state == "inactive" and not has_file(world, name)]:
            del units[name]
    for one in rest:
        if one.startswith("bootwright-"):
            process = world.units.pop((world.host, one), None) if action == "stop" else None
            if process:
                # Only its first process gets the signal, and the command waits for its end.
                process.terminate()
                process.wait()
        elif action == "stop":
            daemons_too = one[:-7] if one.endswith(".target") else one
            for name in [name for name in units if name == one or name.startswith(daemons_too)]:
                stop_unit(world, name)
        elif action == "disable":
            disable_unit(world, one)


def has_file(world, unit):
    return os.path.exists(world.path("/etc/systemd/system/" + re.sub("@.*", "@.service", unit)))


def stop_unit(world, name):
    here = world.here
    if here["units"].get(name) == "active":
        world.effect("systemctl stop " + name)
        here["units"][name] = "inactive"
        if not world.fault("container-stays"):
            here["containers"] = [one for one in here["containers"] if one["unit"] != name]


def disable_unit(world, name):
    """systemd forgets a unit that is stopped and that no other one wants."""
    if not has_file(world, name):
        raise End(1, err="Failed to disable unit: Unit file %s does not exist." % name)
    world.remove("/etc/systemd/system/*.wants/" + name)
    if world.here["units"].get(name) == "inactive":
        del world.here["units"][name]


def systemd_run(world, *arguments):
    """It does not wait. What it starts is no child of the caller, and does not end with it or its connection."""
    name, command = arguments[arguments.index("--unit") + 1], arguments[arguments.index("/usr/bin/python3"):]
    space = ["nsenter", "--target", world.read("/pid"), "--user", "--mount", "--uts", "--net",
             "--preserve-credentials", "--wd=/", "env", "-i", "PATH=" + world.path("/bin"), "HOME=/root",
             "LANG=C.UTF-8"]
    # The last argument is the folder of the unit.
    with open(world.path(command[-1] + "/output"), "w") as output:
        world.units[world.host, name + ".service"] = subprocess.Popen(
            [*space, *command], stdin=subprocess.DEVNULL, stdout=output, stderr=output, start_new_session=True)


def podman(world, *arguments):
    here, action = world.here, arguments[0]
    if action == "ps":
        if arguments[-1] == "json":
            return json.dumps([{"Names": [one["name"]], "StartedAt": one["started"], "State": "running"}
                               for one in here["containers"]])
        if arguments[-2] == "--format":
            return "".join(arguments[-1].replace("{{.Names}}", one["name"]).replace("{{.StartedAt}}", str(
                one["started"])) + "\n" for one in here["containers"]
                if "name=^ceph-" not in arguments or one["name"].startswith("ceph-"))
        # Only `inspect` shows the folders of this host that a container has.
        assert arguments == ("ps", "--all", "--quiet"), arguments
        return "".join(number(one) + "\n" for one in here["containers"])
    if arguments[:2] == ("container", "inspect"):
        assert arguments[2:4] == ("--format", '{{.Name}} {{index .Config.Labels "ceph"}}'
                                  "{{range .Mounts}} {{.Source}}{{end}}"), arguments
        gone = here["containers"][:1] if world.fault("container-ends") else []
        shown = [one for one in here["containers"] if number(one) in arguments[4:] and one not in gone]
        raise End(125 if len(shown) < len(arguments[4:]) else 0, "".join(
            " ".join([one["name"], label(one), *one["folders"]]) + "\n" for one in shown),
                  "Error: no such container")
    if action == "rm":
        for name in arguments[arguments.index("30") + 1:]:
            world.effect("podman rm " + name)
            here["containers"] = [one for one in here["containers"] if one["name"] != name]
        return
    if action == "login":
        file, user, given = arguments[2], arguments[4], world.given()
        if [user, given] != world.state["login"]:
            raise End(125, err='Error: logging into "%s": invalid username/password' % arguments[-1])
        world.effect("podman login")
        both = base64.b64encode((user + ":" + given).encode()).decode()
        world.write(file, json.dumps({"auths": {arguments[-1]: {"auth": both}}}))
        return "Login Succeeded!\n"
    if action == "pull":
        for image in arguments[4:] if arguments[2] == "--authfile" else arguments[2:]:
            pull(world, image)
        return
    if arguments[:2] == ("image", "inspect"):
        for image in arguments[4:]:
            if image not in here["images"]:
                raise End(125, err="Error: %s: image not known" % image)
        if "RepoDigests" in arguments[3]:
            return json.dumps([digest(arguments[4])])
        return "".join(here["images"][image] + "\n" for image in arguments[4:])
    if action == "run" and "python3" in arguments:
        return run_python(world, arguments[-1] if "-c" in arguments else world.given())
    if action == "run":
        if world.fault("no-container"):
            raise End(126, err="Error: OCI runtime error: crun: write to /proc/self/attr/keycreate: Invalid argument")
        if world.fault("needs-cgroupfs") is True and "cgroupfs" not in world.read(
                "/etc/containers/containers.conf.d/90-ceph-cluster.conf"):
            raise End(126, err="Error: OCI runtime error: crun: sd-bus call: Permission denied")
        return "167 167"
    raise End(125, err="Error: unrecognized command `podman %s`" % " ".join(arguments))


def run_python(world, program):
    """Runs a program for real, with the module `cephadm` of the image, on a host in FIPS mode."""
    folder, fault = world.folder + "/image", world.fault("needs-md5")
    os.makedirs(folder, exist_ok=True)
    text = "" if fault == "nowhere" else UTILS.replace(", usedforsecurity=False", "") if fault else UTILS
    for name, content in ("utils.py", text), ("hashlib.py", HASHLIB):
        with open(folder + "/" + name, "w") as stream:
            stream.write(content)
    program = program.replace("/usr/share/ceph/mgr/cephadm", folder)
    done = subprocess.run([sys.executable, "-I", "-B", "-c", program], capture_output=True, encoding="utf-8")
    raise End(done.returncode, done.stdout, done.stderr.strip())


def pull(world, image, login=True):
    if world.state["login"] and not (login and world.read("/etc/ceph/podman-auth.json")):
        raise End(125, err="Error: initializing source: reading manifest: unauthorized: authentication required")
    if "TMPDIR=/var/tmp" not in world.environment():
        raise End(125, err="Error: writing blob: no space left on device")  # the other place is in memory
    if image not in world.state["registry"]:
        raise End(125, err="Error: initializing source docker://%s: reading manifest: manifest unknown" % image)
    world.effect("podman pull " + image)
    world.here["images"][image] = world.faults.get("other-content@" + world.host) or world.state["registry"][image]


def printed(world, text):
    """What a short container prints. It logs nothing when the settings say so (CEPH-207)."""
    if 'log_driver = "none"' not in world.read("/etc/containers/containers.conf.d/90-ceph-cluster.conf"):
        with open(world.path(MESSAGES), "a") as stream:
            stream.write(text)


def label(container):
    """The image of Ceph has the label `ceph`. That of others, which `image` names, and those of the monitoring and
    the gateways have none."""
    return "" if "image" in container or container["type"] in WITHOUT_LABEL else "True"


def number(container):
    return "%012x" % zlib.crc32(container["name"].encode())


def digest(image):
    return image.rsplit(":", 1)[0] + "@sha256:%064x" % zlib.crc32(image.encode())


def pvs(world, *arguments):
    # The name of a disk can be a link of udev.
    links = world.fault("pvs shows links") or {}
    for disk, link in links.items():
        if not os.path.lexists(world.path("/dev/" + link)):
            os.symlink(disk, world.path("/dev/" + link))
    # Until `ceph-volume` is ready with a volume, each value is `null`.
    begun = world.fault("still-works")
    # Without a group, a disk is `used` when LVM cannot read what the group was.
    rows = [{"pv_name": "/dev/" + links.get(one["disk"], one["disk"]),
             "pv_in_use": "used" if one["group"] else one.get("used", ""),
             "vg_name": one["group"], "lv_name": one["path"].rpartition("/")[2],
             "lv_tags": ",".join("ceph.%s=%s" % (name, "null" if begun else value)
                                 for name, value in one["tags"].items())} for one in world.here["volumes"]]
    # The free space of a group has a row too.
    rows += [{**row, "lv_name": "", "lv_tags": ""} for row in rows if row["vg_name"]]
    if "json" not in arguments:
        return "".join("  %s\n" % "|".join(row[name] for name in arguments[-1].split(",")) for row in rows)
    return json.dumps({"report": [{"pv": rows}]})


def lsblk(world, *arguments):
    """A disk, its partitions, and what stands on them. Without `KNAME`, the last ones would be links."""
    disk = os.path.basename(arguments[-1])
    names = [disk] + [one.split("/")[-2] for one in glob.glob(world.path("/sys/class/block/%s/*/partition" % disk))]
    names += [one for name in names[:] for one in listed(world.path("/sys/class/block/%s/holders" % name))]
    if "MOUNTPOINTS" in arguments:
        return "".join(world.here.get("mounts", {}).get(name, "") + "\n" for name in names)
    assert "KNAME" in arguments, arguments
    return "".join("/dev/%s\n" % name for name in names)


def cryptsetup(world, action, path):
    found = next(one for one in world.here["volumes"] if one["path"] == path)
    if not found["encrypted"]:
        raise End(1, err="Device %s is not a valid LUKS device." % path)
    return "LUKS header information\nVersion:       \t2\n"


def timedatectl(world, *_):
    return "no" if world.fault("no-time") else "yes"


def ss(world, *_):
    line = "LISTEN 0      4096         0.0.0.0:%d        0.0.0.0:*   \n"
    return "".join(line % port for port in world.here["ports"])


def rpm(world, *arguments):
    if arguments[0] == "-qa":
        form = arguments[2].replace("\\n", "\n")
        return "".join(form.replace("%{NAME}", name) for name in arguments[3:] if name in world.here["packages"])
    if arguments[-1] not in world.here["packages"]:
        raise End(1, "package %s is not installed" % arguments[-1])
    return world.here["packages"][arguments[-1]]


def dnf(world, *arguments):
    """The repository of the vendor has every version of `cephadm`, and that of the system the rest."""
    changes = {}
    if world.fault("no-package"):
        raise End(1, err="Error: Unable to find a match: " + arguments[2])
    if world.fault("dnf-skips"):
        return "Package cephadm is already installed.\nNothing to do.\nComplete!\n"
    for name in arguments[2:]:
        name, _, version = name.partition("-") if name.startswith("cephadm-") else (name, "", "1.0-1.el9")
        if name != "cephadm" and name in world.here["packages"]:
            continue
        if world.here["packages"].get(name) != version:
            changes[name] = version
    if arguments[0] == "--assumeno":
        old = world.here["packages"].get("cephadm", "")
        head = "Downgrading" if old and old > changes.get("cephadm", old) else "Installing"
        rows = "".join(" %s x86_64 %s ceph-cluster 1 M\n" % one for one in changes.items())
        raise End(1 if changes else 0, "%s:\n%s" % (head, rows))
    if world.state["licence"] and "ACCEPT_EULA=yes" not in world.environment():
        raise End(1, err="Error: Transaction test error: the licence is not accepted")
    if changes:
        world.effect("dnf install " + " ".join(changes))
        world.here["packages"].update(changes)
        for name in "cephadm", "podman", "lvm2", "cryptsetup":
            if name in changes:
                os.symlink("../../program", world.path("/bin/" + name.replace("lvm2", "pvs")))


def useradd(world, *arguments):
    world.effect("useradd " + arguments[-1])
    with open(world.path("/etc/passwd"), "a") as stream:
        stream.write("%s:x:0:0::/home/%s:/bin/bash\n" % (arguments[-1], arguments[-1]))
    os.makedirs(world.path("/home/" + arguments[-1]), exist_ok=True)


def restorecon(world, *_):
    pass


def firewall_cmd(world, *arguments):
    """The permanent policy is a file, and `--reload` makes it count."""
    here, file = world.here, "/etc/firewalld/policies/ceph-cluster.xml"
    if here["firewall"] is None:
        raise End(252, err="FirewallD is not running")
    if arguments[0] == "--state":
        return "running"
    if arguments[0] == "--get-policies":
        return " ".join(["allow-host-ipv6"] + (["ceph-cluster"] if here["firewall"] else []))
    if arguments[0] == "--reload":
        world.effect("firewall-cmd --reload")
        here["firewall"] = [line for line in world.read(file).splitlines() if line]
        return "success\n"
    if arguments[0] == "--permanent" and ("--query" in arguments[-1] or "--get" in arguments[-1]):
        if arguments[1] == "--get-policies":
            return " ".join(["allow-host-ipv6"] + (["ceph-cluster"] if os.path.exists(world.path(file)) else []))
        there = arguments[-1].partition("=")[2] in world.read(file).splitlines()
        raise End(0, "yes") if there else End(1, "no")
    if arguments[0] == "--permanent":
        if "rich-rule" in arguments[-1] and world.fault("firewall-forgets"):
            return "success\n"
        world.effect("firewall-cmd " + " ".join(arguments))
        kept = world.read(file)
        if arguments[1].startswith("--new-policy") == os.path.exists(world.path(file)):
            raise End(26, err="Error: NAME_CONFLICT or INVALID_POLICY")
        if len(arguments) > 2:
            world.write(file + ".old", kept)
        world.write(file, kept + (arguments[2].partition("=")[2] + "\n" if len(arguments) > 2 else ""))
        return "success\n"
    asked = arguments[1].partition("=")[2]
    raise End(0, "yes") if asked in here["firewall"] else End(1, "no")


def sshd(world, *_):
    """Its whole configuration, with each key that it may offer. The file of one can be missing."""
    return "port 22\nhostkeyagent none\n" + "".join("hostkey /etc/ssh/ssh_host_%s_key\n" % kind for kind in SSH_KEYS)


def public_half(path):
    found = subprocess.run(["ssh-keygen", "-y", "-f", path], capture_output=True, text=True).stdout
    return " ".join(found.split()[:2])


def ssh(world, *arguments):
    """The login that the module tries, and the one that the manager makes later."""
    key, target = arguments[arguments.index("-i") + 1], next(one for one in arguments if "@" in one)
    user, _, address = target.partition("@")
    public = public_half(world.path(key))
    options = dict(one.partition("=")[::2] for one in arguments if "=" in one)
    assert options["StrictHostKeyChecking"] == "yes", arguments
    known = world.read(options["UserKnownHostsFile"])
    host = next((name for name, one in world.hosts.items() if one["address"] == address), None)
    if host is None:
        raise End(255, err="ssh: connect to host %s port 22: No route to host" % address)
    offered = [public_half(world.path("/etc/ssh/ssh_host_%s_key" % kind, host)) for kind in SSH_KEYS]
    wanted = {"%s %s" % (options.get("HostKeyAlias", address), one) for one in offered if one}
    if not wanted & {" ".join(line.split()[:3]) for line in known.splitlines()}:
        raise End(255, err="Host key verification failed.")
    why = no_login(world, host, user, public)
    if why:
        raise End(255, err=why)


def no_login(world, host, user, public):
    keys = [line.split()[:2] for line in world.read("/home/%s/.ssh/authorized_keys" % user, host).splitlines()]
    if world.faults.get("no-login@" + host) or public.split()[:2] not in keys:
        return "%s@%s: Permission denied (publickey)." % (user, host)
    rights = [world.read("/etc/sudoers.d/" + name, host) for name in listed(world.path("/etc/sudoers.d", host))]
    if "%s ALL=(ALL) NOPASSWD: ALL" % user not in "".join(rights):
        return "sudo: a password is required"
    return ""


def listed(folder):
    return sorted(os.listdir(folder)) if os.path.isdir(folder) else []


# --- cephadm --------------------------------------------------------------------------------------

def cephadm(world, *arguments):
    image = arguments[1] if arguments[0] == "--image" else ""
    rest = arguments[2:] if image else arguments
    if image and image not in world.here["images"]:
        # Podman does it for each container. `cephadm shell` does not tell it the login.
        pull(world, image, login=rest[0] != "shell")
    log(world, rest[0])
    commands = {"bootstrap": bootstrap, "shell": enter_shell, "ceph-volume": ceph_volume, "rm-cluster": rm_cluster}
    return commands[rest[0]](world, image, *rest[1:])


def log(world, command, host=None):
    """Each command of cephadm opens this file. One that changes a member must find the folder for `root` only
    (CEPH-207)."""
    path = world.path(LOG, host)
    if not os.path.exists(path):
        world.write(LOG, "", host)
    modes = [oct(os.stat(one).st_mode & 0o777) for one in (os.path.dirname(path), path)]
    assert command == "shell" or modes == ["0o750", "0o600"], "%s is not for `root` only: %s" % (LOG, modes)
    with open(path, "a") as stream:
        stream.write(command + "\n")


def bootstrap(world, image, *arguments):
    given, left = {}, list(arguments)
    while left:
        name = left.pop(0)
        if name not in OPTIONS:
            raise End(2, err="cephadm: error: unrecognized arguments: " + name)
        given[name] = left.pop(0) if OPTIONS[name] else True
    fsid, here, short = given["--fsid"], world.here, world.host
    files = ["/etc/ceph/ceph." + name for name in ("conf", "pub", "client.admin.keyring")]
    for path in ["/var/lib/ceph/" + fsid] + files:
        if os.path.exists(world.path(path)):
            raise End(1, err="ERROR: %s already exists; delete or pass --allow-overwrite to overwrite" % path)
    config = world.read(given["--config"])
    networks = re.search(r"public_network = (.*)", config)[1].split(",")
    if [one for one in networks if one.rsplit(".", 1)[0] != given["--mon-ip"].rsplit(".", 1)[0]]:
        raise End(1, err="ERROR: public_network %s is not configured on this host" % networks)
    keys = "/home/%s/.ssh/authorized_keys" % given["--ssh-user"]
    public = world.read(given["--ssh-public-key"]).strip()
    why = no_login(world, short, given["--ssh-user"], public)
    if why:
        raise End(1, err="ERROR: " + why)
    if public not in world.read(keys).splitlines():
        world.write(keys, public + "\n" + world.read(keys))
    if world.fault("bootstrap-fails"):
        world.write("/var/lib/ceph/%s/cephadm.half" % fsid, "")
        raise End(1, err="ERROR: Failed to start the monitor")
    # The manager of cephadm puts the digest there in place of the tag.
    options = {"global/container_image": digest(image), "global/public_network": ",".join(networks)}
    cluster = {
        "arguments": list(arguments), "minimal": config, "image": image, "user": given["--ssh-user"], "key": public,
        "applied": [], "sleeps": 0, "gid": 14150, "restarting": 2, "ssh_config": "", "modules": MODULES[:],
        "config": options, "keys": {},
        "users": {given["--initial-dashboard-user"]: SECRETS["bootstrap"]}, "logins": {}, "checks": {},
        "osds": {}, "crush": {}, "version": 5, "rules": [], "locations": {}, "strategy": 1, "stretch": None,
        "pools": {".mgr": {"size": 3, "min_size": 2, "rule": 0}},
        "hosts": {here["fqdn"]: {"addr": given["--mon-ip"], "labels": ["_admin"]}},
        "specs": {kind: {"service_type": kind, "service_name": kind, "placement": place, "unmanaged": kind != "crash"}
                  for kind, place in FIRST_SERVICES.items()}}
    if "--cluster-network" in given:
        cluster["config"]["global/cluster_network"] = given["--cluster-network"]
    if world.state["licence"]:
        if "--automatically-accept-license" not in given:
            raise End(1, err="ERROR: License must be accepted to bootstrap cluster.")
        if not world.fault("licence-lost"):
            cluster["keys"][LICENCE] = "{}"
        if "--disable-ibm-call-home" not in given or world.fault("call-home-on"):
            cluster["modules"].append("call_home_agent")
            cluster["checks"]["CALL_HOME_ENABLED_AUTOMATICALLY"] = "Call home module enabled automatically"
    world.effect("bootstrap: folders")
    os.makedirs(world.path("/var/log/ceph/" + fsid), exist_ok=True)
    for name in "ceph-%s.target" % fsid, "ceph-%s@.service" % fsid:
        world.write("/etc/systemd/system/" + name, "[Unit]\n")
    here["units"]["ceph-%s.target" % fsid] = "active"
    with helper(world, fsid):
        world.effect("bootstrap: monitor")
        world.clusters[fsid] = cluster
        start(world, fsid, "mon", short, "mon", short)
    with helper(world, fsid):
        world.effect("bootstrap: manager")
        start(world, fsid, "mgr", short + ".abcdef", "mgr", short)
    world.effect("bootstrap: files")
    world.write("/etc/ceph/ceph.pub", public + "\n")
    admin_files(world, fsid, short)
    return ("Ceph Dashboard is now available at:\n\n\tURL: https://%s:8443/\n\tUser: %s\n"
            "\tPassword: %s\n\nBootstrap complete.\n") % (
        here["fqdn"], given["--initial-dashboard-user"], SECRETS["bootstrap"])


@contextlib.contextmanager
def helper(world, fsid):
    """The bootstrap runs its own commands in containers with random names. An interruption leaves one, and the files
    that it got: one holds the key of the administrator."""
    folder = next(one for one in world.environment() if one.startswith("TMPDIR="))[7:]
    files = ["%s/ceph-tmp%s" % (folder, os.urandom(4).hex()) for _ in range(2)]
    for path in files:
        world.write(path, KEYRING)
    name = "eager_" + os.urandom(4).hex()
    world.here["containers"].append({"name": name, "unit": "", "fsid": fsid, "type": "", "id": "", "service": "",
                                     "started": int(time.time()), "folders": ["/var/log/ceph/" + fsid, *files]})
    yield
    world.here["containers"] = [one for one in world.here["containers"] if one["name"] != name]
    for path in files:
        world.remove(path)


def admin_files(world, fsid, host):
    world.write("/etc/ceph/ceph.conf", "# minimal ceph.conf for %s\n[global]\n\tfsid = %s\n" % (fsid, fsid), host)
    world.write("/etc/ceph/ceph.client.admin.keyring", KEYRING, host)
    os.chmod(world.path("/etc/ceph/ceph.client.admin.keyring", host), 0o600)


def start(world, fsid, kind, name, service, host):
    """A new daemon: its folder, its unit and its container."""
    here, unit = world.hosts[host], "ceph-%s@%s.%s.service" % (fsid, kind, name)
    log(world, "deploy", host)
    lacks = {key: value for key, value in KERNEL.get(kind, {}).items() if here["kernel"].get(key) != value}
    if lacks:
        world.write("/etc/sysctl.d/90-ceph-%s-%s.conf" % (fsid, kind), "".join(
            "%s = %s\n" % one for one in lacks.items()), host)
        here["kernel"].update(lacks)
    world.write("/var/lib/ceph/%s/%s.%s/unit.run" % (fsid, kind, name), "", host)
    world.write("/etc/systemd/system/ceph-%s.target.wants/%s" % (fsid, unit), "", host)
    here["units"].update({unit: "active", "ceph-%s.target" % fsid: "active"})
    here["containers"].append({
        "name": "ceph-%s-%s-%s" % (fsid, kind, name.replace(".", "-")), "unit": unit, "fsid": fsid, "type": kind,
        "id": name, "service": service, "started": int(time.time()) - 100,
        "folders": ["/var/lib/ceph/%s/%s.%s" % (fsid, kind, name), "/var/log/ceph/" + fsid]})


def rm_cluster(world, _, force, option, fsid):
    """It finds the daemons by their folders, and ends with 0 whatever it leaves."""
    if world.fault("rm-cluster-fails"):
        raise End(1, err="ERROR: Failed command")
    known = [one for one in listed(world.path("/var/lib/ceph/" + fsid)) if "." in one]
    for name in ["ceph-%s@%s.service" % (fsid, one) for one in known] + ["ceph-%s.target" % fsid]:
        stop_unit(world, name)
        if has_file(world, name):
            disable_unit(world, name)
    leaves = world.fault("rm-cluster-leaves")
    world.effect("rm-cluster: folders")
    for pattern in ("/etc/systemd/system/ceph-%s*", "/var/log/ceph/%s", "/etc/logrotate.d/ceph-%s",
                    "/etc/sysctl.d/90-ceph-%s-*"):
        world.remove(pattern % fsid)
    world.remove("/var/lib/ceph/%s%s" % (fsid, "/*" if leaves else ""))
    if not [host for host in world.hosts if listed(world.path("/var/lib/ceph/" + fsid, host))]:
        world.clusters.pop(fsid, None)
    world.effect("rm-cluster: files")
    if fsid in world.read("/etc/ceph/ceph.conf"):
        for name in "ceph.conf", "ceph.pub", "ceph.client.admin.keyring":
            world.remove("/etc/ceph/" + name)
    if not listed(world.path("/var/lib/ceph")):
        world.remove("/etc/ceph/podman-auth.json")
        world.remove(LOG + "*")


def ceph_volume(world, _, option, fsid, *command):
    disk = os.path.basename(command[-1])
    made = ["ceph-" + one["uuid"] for cluster in world.clusters.values() for one in cluster["osds"].values()]
    world.zapped += [disk for one in world.here["volumes"] if one["disk"] == disk and one["group"] in made]
    printed(world, "--> Zapping: /dev/%s\n" % disk)
    world.write("/var/log/ceph/%s/ceph-volume.log" % fsid, "")
    if world.read("/etc/ceph/ceph.conf") and fsid not in world.read("/etc/ceph/ceph.conf"):
        raise End(1, err="ERROR: fsid does not match ceph.conf")
    running = [one["id"] for one in world.here["containers"] if one["type"] == "osd"]
    for number in [one["tags"].get("osd_id") for one in world.here["volumes"] if one["disk"] == disk]:
        if number in running:
            raise End(1, err="--> RuntimeError: OSD.%s is running, stop it with: systemctl stop" % number)
    if world.fault("zap-lies"):
        # It shows what a program printed that failed, such as `lvs` with all tags.
        return "stderr: ceph.cephx_lockbox_secret=%s\n" % SECRETS["lockbox"]
    world.effect("zap " + disk)
    wipe(world, world.host, disk)


def wipe(world, host, disk):
    here = world.hosts[host]
    here["volumes"] = [one for one in here["volumes"] if one["disk"] != disk]
    with open(world.path("/dev/" + disk, host), "r+b") as stream:
        stream.write(bytes(1 << 20))
    world.remove("/sys/class/block/%s/holders/*" % disk, host)


# --- The manager ----------------------------------------------------------------------------------

def daemons(world, fsid, kind=None):
    return [(host, one) for host, here in world.hosts.items() for one in here["containers"]
            if one["fsid"] == fsid and kind in (None, one["type"])]


def manager(world, fsid):
    """The host of the active manager."""
    found = daemons(world, fsid, "mgr")
    return found[0][0] if found else None


def quorum(world, fsid):
    """The monitors, when most of those that were ever there still run. In stretch mode, one without a location stays
    outside (documented, not seen)."""
    cluster = world.clusters[fsid]
    return sorted(one["id"] for _, one in daemons(world, fsid, "mon")
                  if not cluster["stretch"] or one["id"] in cluster["locations"]) or None


def tick(world):
    """Every living manager does a little of its work, on all hosts that it reaches."""
    for fsid, cluster in world.clusters.items():
        if not manager(world, fsid) and world.fault("manager-returns"):
            start(world, fsid, "mgr", "ceph-03.fedcba", "mgr", "ceph-03")
        works = manager(world, fsid) and quorum(world, fsid) and "cephadm" in cluster["modules"]
        if not works or world.faults.get("manager-stands"):
            continue
        if cluster["restarting"]:
            cluster["restarting"] -= 1
            cluster["gid"] += not cluster["restarting"]
            continue
        for name, host in cluster["hosts"].items():
            short = name.split(".")[0]
            if unreachable(world, cluster, short):
                continue
            world.write("/var/lib/ceph/%s/cephadm.deadbeef" % fsid, "", short)
            if "_admin" in host["labels"]:
                admin_files(world, fsid, short)
        # A real manager sleeps for half a minute when nothing was missing, until somebody gives it a document.
        cluster["sleeps"] = max(0, cluster["sleeps"] - 1)
        if not cluster["sleeps"]:
            wanted = [(name, document) for name, document in cluster["specs"].items() if not document.get("unmanaged")
                      and not world.faults.get("stands " + name) and not world.faults.get("cannot-make " + name)]
            if not sum(deploy(world, fsid, cluster, *one) for one in wanted):
                cluster["sleeps"] = 100
        reconfigure(world, fsid, cluster)


def unreachable(world, cluster, host):
    return no_login(world, host, cluster["user"], cluster["key"])


def selected(cluster, document):
    place = document["placement"]
    found = [name for name, one in cluster["hosts"].items()
             if place.get("label") in one["labels"] or name in place.get("hosts", []) or "host_pattern" in place]
    return [name.split(".")[0] for name in found][:place.get("count")]


def has_image(world, cluster, kind, host):
    """Whether this host has the image of such a daemon. No other image is of Ceph."""
    image = cluster["image"]
    if kind in WITHOUT_LABEL:
        name = {"mgmt-gateway": "nginx"}.get(kind, kind.replace("-", "_"))
        image = cluster["config"].get("mgr/mgr/cephadm/container_image_" + name)
    return image in world.hosts[host]["images"]


def deploy(world, fsid, cluster, name, document):
    """One daemon at a time. Says whether it started one."""
    kind = document["service_type"]
    for host in selected(cluster, document):
        if unreachable(world, cluster, host):
            continue
        if kind == "osd":
            if deploy_osd(world, fsid, cluster, name, host, document["spec"]):
                return True
            continue
        types = ["keepalived", "haproxy"] if kind == "ingress" else [kind]
        for one in types[:1] if document.get("spec", {}).get("keepalive_only") else types:
            there = [c for c in world.hosts[host]["containers"] if c["service"] == name and c["type"] == one]
            if len(there) < document["placement"].get("count_per_host", 1) and has_image(world, cluster, one, host):
                for place in document.get("spec", {}).get("crush_locations", {}).get(world.hosts[host]["fqdn"], []):
                    cluster["locations"][host] = place.split("=")[1]
                start(world, fsid, one, host if kind == "mon" else "%s.%s" % (host, os.urandom(3).hex()), name, host)
                return True
    return False


def deploy_osd(world, fsid, cluster, name, host, options):
    here = world.hosts[host]
    for path in options["data_devices"]["paths"]:
        if not os.path.lexists(world.path(path, host)) or not has_image(world, cluster, "osd", host):
            continue
        disk = os.path.basename(os.readlink(world.path(path, host)))
        if disk in [one["disk"] for one in here["volumes"]]:
            continue
        with open(world.path("/dev/" + disk, host), "rb") as stream:
            if stream.read(1 << 20).strip(b"\0"):
                continue  # not blank: cephadm skips it and says nothing
        number = next(number for number in map(str, range(1000)) if number not in cluster["osds"])
        osd = "%s-0000-4000-8000-%s" % (os.urandom(4).hex(), os.urandom(6).hex())
        group = "ceph-" + osd
        cluster["osds"][number] = {"host": host, "disk": disk, "uuid": osd, "ran": False}
        cluster["crush"].setdefault(host, None)
        world.effect("volume on " + disk, host)
        volume(world, host, disk, group, osd, options)
        world.effect("osd on " + disk, host)
        # Until now each value was `null`.
        here["volumes"][-1]["tags"] = {
            "block_device": "/dev/%s/osd-block-%s" % (group, osd), "cluster_fsid": fsid, "cluster_name": "ceph",
            "encrypted": int(options.get("encrypted", False)), "osd_fsid": osd, "osd_id": number, "type": "block",
            "cephx_lockbox_secret": SECRETS["lockbox"] if options.get("encrypted") else "",
            "with_tpm": 0}
        start(world, fsid, "osd", number, name, host)
        cluster["osds"][number]["ran"] = True
        return True
    return False


def volume(world, host, disk, group, osd, options):
    here = world.hosts[host]
    here["volumes"].append({"disk": disk, "group": group, "path": "/dev/%s/osd-block-%s" % (group, osd),
                            "tags": {name: "null" for name in ("cluster_fsid", "osd_fsid", "osd_id", "type")},
                            "encrypted": bool(options.get("encrypted"))})
    label = b"\x20\0\0\0LVM2 001" + b"\0" * 480
    checksum = zlib.crc32(label, 0xf597a6cf ^ 0xffffffff) ^ 0xffffffff
    with open(world.path("/dev/" + disk, host), "r+b") as stream:
        stream.seek(512)
        stream.write(b"LABELONE" + (1).to_bytes(8, "little") + checksum.to_bytes(4, "little") + label)
    node = "dm-%d" % len(here["volumes"])
    os.makedirs(world.path("/sys/class/block/%s/holders" % node, host), exist_ok=True)
    world.write("/sys/class/block/%s/dev" % node, "253:9%d\n" % len(here["volumes"]), host)
    world.write("/sys/class/block/%s/holders/%s" % (disk, node), "", host)


def reconfigure(world, fsid, cluster):
    """The gateway gets its files again when the template or the sign-on changed, and starts again one step later."""
    proxies = bool(daemons(world, fsid, "oauth2-proxy"))
    source = cluster["keys"].get("mgr/cephadm/services/mgmt-gateway/external_server.conf", TEMPLATE)
    block = re.compile(r" *{% if enable_oauth2_proxy %}\n(.*?) *{% endif %}\n", re.S)
    text = block.sub(r"\1" if proxies else "", source)
    options = cluster["specs"].get("mgmt-gateway", {}).get("spec", {})
    for host, one in daemons(world, fsid, "mgmt-gateway"):
        folder = "/var/lib/ceph/%s/mgmt-gateway.%s/etc/" % (fsid, one["id"])
        file = folder + "nginx_external_server.conf"
        if world.read(file, host) != text and not world.faults.get("gateway-stands"):
            world.write(folder + "ssl/nginx.crt", options.get("ssl_cert") or world.state["own"][0], host)
            world.write(folder + "ssl/nginx.key", options.get("ssl_key") or world.state["own"][1], host)
            world.write(file, text, host)
        elif world.read(file, host) and one["started"] < os.stat(world.path(file, host)).st_mtime - 1:
            one["started"] = int(time.time())


# --- cephadm shell --------------------------------------------------------------------------------

def enter_shell(world, _, *arguments):
    # Without it, the real one takes the cluster that it finds (CEPH-204).
    assert arguments[0] == "--fsid" and arguments[2] == "--", arguments
    fsid, command, own = arguments[1], list(arguments[3:]), 0
    if command[1:2] == ["--connect-timeout"]:
        own = int(command[2])
        del command[1:3]
    kept = re.search(r"fsid = (\S+)", world.read("/etc/ceph/ceph.conf"))
    err = "Inferring config /etc/ceph/ceph.conf\n"
    if kept and kept[1] != fsid:
        raise End(1, err="ERROR: fsid does not match ceph.conf")
    # It makes this folder on every host, also where nothing of the cluster is.
    os.makedirs(world.path("/var/log/ceph/" + fsid), exist_ok=True)
    if command[0] == "cat":
        raise End(0, world.state["template"], err)
    if not kept or fsid not in world.clusters:
        raise End(1, err=err + "Error initializing cluster client: "
                  "ObjectNotFound('RADOS object not found (error calling conf_read_file)')")
    look_for_monitor(world, fsid, own, err)
    if not world.read("/etc/ceph/ceph.client.admin.keyring"):
        raise End(13, err=err + DENIED)
    hangs = world.told("hangs ", " ".join(command[1:]))
    if hangs and hangs != "at the end":
        raise End(124)
    try:
        said = ceph(world, fsid, world.clusters[fsid], command)
    except End as end:
        raise End(end.code, end.out, err + end.err) from None
    text = said if isinstance(said, str) else "" if said is None else "\n" + json.dumps(said) + "\n"
    printed(world, text)
    raise End(124 if hangs else 0, text, err)


def look_for_monitor(world, fsid, own, err):
    """The client looks for a monitor that answers until its own limit, and then says `timed out`. Without one,
    `timeout` ends it. The real one does both (20.2.1). Nobody waits here, but `waited` counts the seconds. The fault
    `silent` says for how many of them no monitor answers, as while they start again."""
    with open("/proc/%s/stat" % world.client) as stream:
        parent = stream.read().rpartition(")")[2].split()[1]
    with open("/proc/%s/cmdline" % parent) as stream:
        limit = next(int(word) for word in stream.read().split("\0") if word.isdigit())
    silent = world.faults.get("silent", 0) if quorum(world, fsid) else float("inf")
    waited = min(silent, limit, own or limit)
    world.state["waited"] = world.state.get("waited", 0) + waited
    if "silent" in world.faults:
        world.faults["silent"] -= waited
    if waited < silent:
        raise End(1, err=err + "timed out") if waited == own else End(124)


def ceph(world, fsid, cluster, command):
    """One command of Ceph. What only reads has no `effect`."""
    if command[0] == "bash":
        return add_rule(world, cluster, *command[2:])
    words = [one for one in command[1:] if one not in ("--format", "json")]
    line, given = " ".join(words), world.given() if "-" in words else ""
    refused = world.told("refuses ", line)
    if refused == "the key":
        raise End(13, err=DENIED)
    if refused:
        raise End(22, err="Error EINVAL: " + (refused if isinstance(refused, str) else "made to fail"))
    if words[0] in ("orch", "cephadm", "dashboard") and (cluster["restarting"] or not manager(world, fsid)):
        raise End(95, err="Error ENOTSUP: Module 'orchestrator' is not enabled/loaded (required by command 'orch "
                          "status'): use `ceph mgr module enable orchestrator` to enable it")
    for name, function in READS.items():
        if line.startswith(name):
            return function(world, fsid, cluster, words[len(name.split()):])
    if not line.startswith("orch apply"):
        world.effect(line)
    if world.told("forgets ", line):
        return ""
    for name, function in WRITES.items():
        if line.startswith(name):
            return function(world, fsid, cluster, words[len(name.split()):], given)
    raise End(22, err="Invalid command: " + line)


def host_rows(world, fsid, cluster, _):
    return [{"addr": one["addr"], "hostname": name, "labels": one["labels"],
             "status": "Offline" if unreachable(world, cluster, name.split(".")[0]) else ""}
            for name, one in cluster["hosts"].items()]


def service_rows(world, fsid, cluster, words):
    if "--export" in words:
        return [exported(one) for name, one in cluster["specs"].items() if "--service_name" not in words or name in words]
    rows = []
    for name, one in cluster["specs"].items():
        there = [c for _, c in daemons(world, fsid) if c["service"] == name]
        place, kind = one["placement"], one["service_type"]
        size = place.get("count") or len(selected(cluster, one)) * place.get("count_per_host", 1)
        size *= 2 if kind == "ingress" and not one["spec"].get("keepalive_only") else 1
        size = len(there) if kind == "osd" else size
        # It shows the whole document, also with its keys and passwords.
        rows.append({**exported(one), "status": {
            "created": "2026-12-25T01:00:00.000000Z", "running": len(there), "size": size}})
    return rows


def exported(document):
    """It has no false values, and with a certificate it says where that is from."""
    found = {name: value for name, value in document.items() if value}
    if "spec" in found:
        found["spec"] = {name: value for name, value in found["spec"].items() if value or name == "anonymous_access"}
        if "ssl_cert" in found["spec"]:
            found["spec"]["certificate_source"] = "inline"
    return found


def osd_dump(world, fsid, cluster, _):
    up = [one["id"] for _, one in daemons(world, fsid, "osd")]
    return {
        "epoch": 40, "crush_version": cluster["version"],
        "stretch_mode": {"stretch_mode_enabled": bool(cluster["stretch"]), "stretch_bucket_count": 2},
        "pools": [{"pool": number, "pool_name": name, "type": 1, "size": one["size"], "min_size": one["min_size"],
                   "crush_rule": one["rule"]} for number, (name, one) in enumerate(cluster["pools"].items(), 1)],
        "osds": [{"osd": int(number), "uuid": one["uuid"], "up": int(number in up), "in": 1}
                 for number, one in cluster["osds"].items()]}


def crush_dump(world, fsid, cluster, _):
    weights, buckets, number = {}, [], -1
    for one in [one for one in cluster["osds"].values() if one["ran"]]:
        weights[one["host"]] = weights.get(one["host"], 0) + 256
    groups = {None: ("default", "root")}
    for site in sorted({site for site in cluster["crush"].values() if site}):
        groups[site] = (site, "datacenter")
    ids = {}
    for name in cluster["crush"]:
        number -= 1
        ids[name] = number
        host = {"type_id": 1, "type_name": "host", "weight": weights.get(name, 0), "items": []}
        buckets += [{"id": number, "name": name, **host}, {"id": number - 50, "name": name + "~ssd", **host}]
    for site, (name, kind) in groups.items():
        number -= 1
        items = [{"id": ids[host], "weight": weights.get(host, 0), "pos": 0}
                 for host, at in cluster["crush"].items() if at == site]
        buckets.append({"id": number, "name": name, "type_id": 10, "type_name": kind, "items": items,
                        "weight": sum(one["weight"] for one in items)})
    rules = [{"rule_id": 0, "rule_name": "replicated_rule", "type": 1, "steps": [
        {"op": "take", "item": -1, "item_name": "default"}, {"op": "chooseleaf_firstn", "num": 0, "type": "host"},
        {"op": "emit"}]}]
    return {"buckets": buckets, "rules": rules + cluster["rules"]}


def mon_dump(world, fsid, cluster, _):
    def place(name):
        """IBM prints a list, and the community a text."""
        site = cluster["locations"].get(name)
        if world.state["licence"]:
            return [{"key": "datacenter", "val": site}] if site else []
        return "{datacenter=%s}" % site if site else "{}"
    return {
        "epoch": 9, "fsid": fsid, "election_strategy": cluster["strategy"], "stretch_mode": bool(cluster["stretch"]),
        "tiebreaker_mon": cluster["stretch"] or "",
        "mons": [{"rank": rank, "name": name, "crush_location": place(name)}
                 for rank, name in enumerate(quorum(world, fsid))]}


def health(world, fsid, cluster, _):
    checks = {**cluster["checks"], **world.faults.get("health", {})}
    # One that never ran does not count. Its place in the map stays (20.2.1).
    if len(daemons(world, fsid, "osd")) < len([one for one in cluster["osds"].values() if one["ran"]]):
        checks["OSD_DOWN"] = "1 osds down"
    if len(cluster["osds"]) < 3:
        checks["TOO_FEW_OSDS"] = "OSD count %d < osd_pool_default_size 3" % len(cluster["osds"])
    # cephadm takes this warning away while it tries again.
    failed = [one.partition(" ")[2] for one in world.faults if one.startswith("cannot-make ")]
    world.state["looks"] = world.state.get("looks", 0) + 1
    if failed and world.state["looks"] % 2:
        checks["CEPHADM_APPLY_SPEC_FAIL"] = "Failed to apply %d service(s): %s" % (len(failed), ",".join(failed))
    return {"status": "HEALTH_WARN" if checks else "HEALTH_OK", "mutes": [], "checks": {
        code: {"severity": "HEALTH_WARN", "summary": {"message": text, "count": 1}, "muted": False}
        for code, text in checks.items()}}


def manager_dump(world, fsid, cluster, _):
    host = manager(world, fsid)
    ready = bool(host) and not cluster["restarting"]
    return {"active_gid": cluster["gid"] if ready else 0, "active_name": host + ".abcdef" if ready else "",
            "available": ready, "modules": cluster["modules"]}


def config_rows(world, fsid, cluster, _):
    """Also what a gateway of others brought."""
    options = {**cluster["config"], "client.rgw.s3/rgw_sts_key": SECRETS["sts"]}
    return [{"section": name.partition("/")[0], "name": name.partition("/")[2], "value": value, "level": "advanced",
             "mask": ""} for name, value in options.items()]


def all_keys(cluster):
    """The manager keeps its hosts there too."""
    hosts = {name: {"hostname": name, **one, "status": ""} for name, one in cluster["hosts"].items()}
    return {**cluster["keys"], "mgr/cephadm/inventory": json.dumps(hosts)}


def one_key(world, fsid, cluster, words):
    if words[0] not in all_keys(cluster):
        raise End(2, err="Error ENOENT: ")
    raise End(0, all_keys(cluster)[words[0]] + "\n", "obtained '%s'" % words[0])


def orch_status(world, fsid, cluster, _):
    return {"available": not world.faults.get("no-orchestrator"), "backend": "cephadm", "paused": False}


READS = {
    "orch status": orch_status, "orch host ls": host_rows, "orch ls": service_rows, "osd dump": osd_dump,
    "osd crush dump": crush_dump, "mon dump": mon_dump, "health": health, "mgr dump": manager_dump,
    "config dump": config_rows, "config-key get": one_key, "osd tree": lambda *_: "ID  CLASS  WEIGHT  TYPE NAME",
    "config get": lambda world, fsid, cluster, words: cluster["config"].get("/".join(words), "false") + "\n",
    "fsid": lambda world, fsid, cluster, words: world.faults.get("other-fsid", fsid) + "\n",
    "quorum_status": lambda world, fsid, cluster, words: {"quorum_names": quorum(world, fsid)},
    "config-key dump": lambda world, fsid, cluster, words: {
        name: value for name, value in all_keys(cluster).items() if name.startswith(words[0])},
    "config-key ls": lambda world, fsid, cluster, words: sorted(all_keys(cluster)),
    "mgr module ls": lambda world, fsid, cluster, words: {
        "always_on_modules": ["orchestrator"], "enabled_modules": cluster["modules"], "disabled_modules": []},
    "cephadm get-user": lambda world, fsid, cluster, words: cluster["user"],
    "cephadm get-ssh-config": lambda world, fsid, cluster, words: cluster["ssh_config"],
    "status": lambda world, fsid, cluster, words: {"pgmap": {"pgs_by_state": [
        {"state_name": name, "count": 1} for name in world.faults.get("groups", ["active+clean"])]}},
    "tell mon": lambda world, fsid, cluster, words: {words[-1]: cluster["config"].get("mon/" + words[-1], "65536")}}


# --- What changes a cluster -----------------------------------------------------------------------

def apply(world, fsid, cluster, words, given):
    """The first document that is wrong ends it: with one line on the other output, and with the exit code 0."""
    said, documents = [], [json.loads(text) for text in given.split("\n---\n")]
    cluster["applied"].append(documents)
    cluster["sleeps"] = 0
    for document in documents:
        kind = document["service_type"]
        name = ".".join([kind] + [document[key] for key in ("service_id",) if key in document])
        name = document.get("hostname", name)
        world.effect("orch apply " + name)
        if world.fault("not-taken " + name):
            raise End(0, "\n".join(said) + "\n", "Error EINVAL: the document of %s is wrong" % name)
        if kind == "host":
            why = unreachable(world, cluster, name.split(".")[0])
            if why:
                raise End(22, "\n".join(said), "Error EINVAL: Failed to connect to %s (%s). %s" % (
                    name, document["addr"], why))
            cluster["hosts"][name] = {"addr": document["addr"], "labels": document["labels"]}
            said.append("Added host '%s' with addr '%s'" % (name, document["addr"]))
            continue
        unknown = [one for one in document["placement"].get("hosts", []) if one not in cluster["hosts"]]
        if unknown or not selected(cluster, document):
            raise End(22, "\n".join(said), "Error EINVAL: Cannot place <ServiceSpec for service_name=%s> on %s: "
                      "Unknown hosts" % (name, ", ".join(unknown)))
        cluster["specs"][name] = {**document, "service_name": name}
        if kind == "prometheus":
            cluster["restarting"] = 2
        said.append("Scheduled %s update..." % name)
    return "\n".join(said) + "\n"


def set_config(world, fsid, cluster, words, given):
    if not re.match(r"(public_network|mon_config_key_max_entry_size|mgr/call_home_agent/proxy|"
                    r"mgr/cephadm/(host_check_interval|container_image_[a-z0-9_]+))$", words[1]):
        raise End(22, err="Error EINVAL: unrecognized config option '%s'" % words[1])
    cluster["config"][words[0] + "/" + words[1]] = words[2]


def set_key(world, fsid, cluster, words, given):
    cluster["keys"][words[0]] = given if words[1] == "-i" else words[1]


def set_password(world, fsid, cluster, words, given):
    if len(given) < 8:
        raise End(22, err="Error EINVAL: Password is too weak.")
    cluster["users"][words[0]] = given
    return json.dumps({"username": words[0], "password": SECRETS["hash"], "roles": ["administrator"]})


def module(world, fsid, cluster, words, given):
    on = [one for one in cluster["modules"] if one != words[1]]
    cluster["modules"] = on + ([words[1]] if words[0] == "enable" else [])
    cluster["restarting"] = 2


def sso(world, fsid, cluster, words, given):
    if not daemons(world, fsid, "oauth2-proxy"):
        raise End(1, err="Error EPERM: The oauth2-proxy service must be running")
    cluster["config"]["mgr/mgr/dashboard/sso_oauth2"] = "true"


def place(world, fsid, cluster, words, given):
    name = words[0]
    if (name in cluster["crush"]) != (words[1] != "host"):
        raise End(2, err="Error ENOENT: no such bucket, or it is there already: " + name)
    cluster["crush"][name], cluster["version"] = words[-1].split("=")[1], cluster["version"] + 1


def add_rule(world, cluster, script, version):
    if int(version) != cluster["version"] or "crushtool -c" not in script:
        raise End(1, err="Error EPERM: prior_version %s != crush version %d" % (version, cluster["version"]))
    text = world.given()
    world.effect("setcrushmap")
    if world.told("forgets ", "osd setcrushmap"):
        return
    cluster["version"] += 1
    steps = [{"op": "take", "item": -1, "item_name": "default"}, {"op": "emit"}]
    steps[1:1] = [{"op": "choose_firstn", "num": 0, "type": "datacenter"},
                  {"op": "chooseleaf_firstn", "num": 2, "type": "host"}]
    cluster["rules"].append({"rule_id": int(re.search(r"id (\d+)", text)[1]), "rule_name": "stretch_rule", "type": 1,
                             "steps": steps})


def stretch(world, fsid, cluster, words, given):
    """It refuses what the real one refused (20.2.1). A monitor or a host at the wrong site, an arbiter with a place
    for data and two sites without any disk are all good for it."""
    crush, votes = crush_dump(world, fsid, cluster, []), cluster["locations"]
    rules = {one["rule_name"]: one["rule_id"] for one in crush["rules"]}
    weights = [one["weight"] for one in crush["buckets"] if one["type_name"] == "datacenter"]
    others = {votes.get(one) for one in quorum(world, fsid) if one != words[0]}
    if cluster["stretch"]:
        raise End(22, err="Error EINVAL: stretch mode is already engaged")
    if words[1] not in rules:
        raise End(2, err="Error ENOENT: unrecognized crush rule -2")
    if cluster["strategy"] != 3:
        raise End(22, err="Error EINVAL: Monitors must use the connectivity strategy to enable stretch mode")
    if None in others or words[0] not in votes:
        raise End(22, err="Error EINVAL: Could not find location entry for datacenter on monitor")
    if votes[words[0]] in others:
        raise End(22, err="Error EINVAL: The named tiebreaker monitor %s is in the same CRUSH bucket %s as other "
                          "monitors" % (words[0], votes[words[0]]))
    if len(others) != 2:
        raise End(22, err="Error EINVAL: There are not enough monitor buckets for stretch mode")
    if len(weights) != 2 or max(weights) > 1.1 * min(weights):
        raise End(22, err="Error EINVAL: the %d datacenterinstances in the cluster have differing weights" % len(
            weights))
    cluster["stretch"] = words[0]
    for one in cluster["pools"].values():
        one.update(size=4, min_size=2, rule=rules[words[1]])


def accept_licence(world, fsid, cluster, words, given):
    """It reports success, although the monitors refuse an entry of this size."""
    if int(cluster["config"].get("mon/mon_config_key_max_entry_size", 65536)) >= 123000:
        cluster["keys"][LICENCE] = "{}"
    return "License accepted"


def accept_call_home(world, fsid, cluster, words, given):
    cluster["checks"].pop("CALL_HOME_ENABLED_AUTOMATICALLY", None)


def deny_call_home(world, fsid, cluster, words, given):
    if "call_home_agent" in cluster["modules"]:
        raise End(124)  # it turns the module off itself, says so, and never ends
    accept_call_home(world, fsid, cluster, words, given)


def set_login(kind):
    return lambda world, fsid, cluster, words, given: cluster["logins"].update({kind: json.loads(given)})


def set_strategy(world, fsid, cluster, words, given):
    cluster["strategy"] = 3 if words[0] == "connectivity" else 1


def set_location(world, fsid, cluster, words, given):
    if words[0] not in quorum(world, fsid):
        raise End(2, err="Error ENOENT: mon.%s does not exist" % words[0])
    cluster["locations"][words[0]] = words[1].split("=")[1]


def set_ssh_config(world, fsid, cluster, words, given):
    cluster["ssh_config"] = given


WRITES = {
    "orch apply": apply, "config set": set_config, "config-key set": set_key, "mgr module": module,
    "dashboard ac-user-set-password": set_password, "dashboard sso enable oauth2": sso,
    "orch prometheus set-credentials": set_login("prometheus"), "orch reconfig": lambda *_: "Scheduled to reconfig",
    "orch alertmanager set-credentials": set_login("alertmanager"), "cephadm set-ssh-config": set_ssh_config,
    "orch accept-license": accept_licence, "orch accept call-home-enabled": accept_call_home,
    "orch deny call-home-enabled": deny_call_home, "osd crush move": place, "osd crush add-bucket": place,
    "mon set_location": set_location, "mon set election_strategy": set_strategy, "mon enable_stretch_mode": stretch}


# --- The gateway for people -----------------------------------------------------------------------

def gateway(world):
    """What the gateway of this host has now: its certificate, and where it sends a stranger."""
    for fsid, cluster in world.clusters.items():
        for host, one in daemons(world, fsid, "mgmt-gateway"):
            if host == world.host:
                options, target = cluster["specs"].get("oauth2-proxy", {}).get("spec"), "/login"
                if options and not world.faults.get("astray"):
                    target = options["oidc_issuer_url"] + "/protocol/openid-connect/auth?" + urllib.parse.urlencode({
                        "client_id": options["client_id"], "redirect_uri": options["redirect_url"], "state": "x"})
                files = world.path("/var/lib/ceph/%s/mgmt-gateway.%s/etc/ssl/nginx." % (fsid, one["id"]))
                return json.dumps([files, target])
    return "[]"


def listen(program):
    """The port of the gateway. This runs on the host itself, and asks the world with the program `gateway`."""
    with socket.create_server(("0.0.0.0", 443)) as server:
        while True:
            connection, _ = server.accept()
            found = json.loads(subprocess.run([program], capture_output=True, stdin=subprocess.DEVNULL).stdout)
            try:
                if found:
                    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
                    context.load_cert_chain(found[0] + "crt", found[0] + "key")
                    with context.wrap_socket(connection, server_side=True) as stream:
                        stream.recv(4096)
                        stream.sendall(("HTTP/1.1 302 Found\r\nLocation: %s\r\n"
                                        "Content-Length: 0\r\nConnection: close\r\n\r\n"
                                        % found[1]).encode())
            except OSError:
                pass
            connection.close()


def rm(world, *arguments):
    """Whatever a page says, this reaches only the files of this host, and never those of the real machine."""
    for path in [one for one in arguments if not one.startswith("-")]:
        world.remove(path)


PROGRAMS = {
    "cephadm": cephadm, "cryptsetup": cryptsetup, "dnf": dnf, "firewall-cmd": firewall_cmd, "gateway": gateway,
    "lsblk": lsblk, "podman": podman, "pvs": pvs, "restorecon": restorecon, "rm": rm, "rpm": rpm, "ss": ss,
    "ssh": ssh, "sshd": sshd, "systemctl": systemctl, "systemd-run": systemd_run, "systemd-run-only": systemd_run,
    "timedatectl": timedatectl, "useradd": useradd}

if __name__ == "__main__":
    listen(sys.argv[1])
