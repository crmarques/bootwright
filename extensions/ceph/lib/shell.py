"""Commands of Ceph on an administration host: `ceph`, `rbd` and `radosgw-admin` in `cephadm shell`.

Each one names the FSID of the cluster (CEPH-204).

    ceph = shell.Shell(call)
    ceph.run("ceph", "osd", "pool", "set", "fast", "size", "3")
    pools = ceph.json("ceph", "osd", "pool", "ls", "detail")
    user = ceph.json("radosgw-admin", "user", "info", "--uid=backup", secret=True)
    ceph.run("ceph", "dashboard", "ac-user-set-password", "admin", "-i", "-", input=password, secret=True)
    ceph.apply([{"service_type": "mds", "service_id": "files", "placement": {"label": "mds"}}])
    waiting.wait_for(call, "the metadata servers run", lambda: ceph.short(["mds.files"]), limit=900)

What Ceph refuses is `ceph.command`. No answer is `safety.unknown`: a `read` lets it pass.
Use `secret=True` for each command whose answer can hold a secret, also one of others (CEPH-198).
"""

import json

from bootwright import run, ssh, wait
from bootwright.call import Failure, NoAnswer
from lib import member

# A module of the active manager answers these commands, not a monitor.
MANAGER = ("ceph orch ", "ceph cephadm ", "ceph dashboard ", "ceph fs subvolumegroup ",
           "ceph osd pool autoscale-status ")
RESTART = 300  # seconds that a manager may need until it answers again
ENDED = (124, 137)  # `timeout` ended the command
NOT_LOADED = 95  # ENOTSUP: the manager has not loaded this module yet
EVERY = 5


def cluster(call):
    """The `spec` of the StorageCluster: the object of the call, or the one that holds it."""
    if call.object["kind"] == "StorageCluster":
        return call.spec
    return call.objects["StorageCluster/" + call.spec["clusterRef"]]["spec"]


def entry(call):
    """The entry of the object in the owner list of the cluster (CEPH-32, CEPH-RESOURCES-85)."""
    return "owner/%s/%s" % (call.object["kind"], call.object["metadata"]["name"])


def image(call, name):
    """The full name of an image in the registry of the cluster (CEPH-41)."""
    registry = cluster(call)["registry"]
    address = call.objects["Registry/" + registry["registryRef"]]["spec"]["url"].split("://")[-1].rstrip("/")
    return "/".join(part for part in (address, registry.get("repositoryPrefix", "").strip("/"), name) if part)


def everywhere(call, members, function, arguments, unit="", until="", limit=300):
    """Runs a function on these members at the same time, and gives what it returns on each one. A failure names its
    member. With `unit`, a connection that breaks does not end the work. `until` says what is true of a member then."""
    def one(member):
        host = call.host(member.machine)
        try:
            if not unit:
                return host.program(function, arguments(member), timeout=limit)
            host.unit(unit).start(function, arguments(member), limit=limit)
            return host.unit(unit).wait("`%s` %s" % (member.fqdn, until), limit=limit + 60)
        except NoAnswer:
            raise
        except Failure as failure:
            raise Failure(failure.code, "`%s`: %s" % (member.fqdn, failure.message), failure.detail) from None
    return run.each(one, members)


class Refused(Failure):
    """Ceph answered and did not do it. `exit` is the exit code: the number of the error, such as 17 for EEXIST."""

    def __init__(self, argv, result, secret):
        said = "" if secret else (result.out + "\n" + result.err).strip()
        super().__init__("ceph.command", "Ceph refused `%s` with exit code %d%s" % (
            " ".join(argv), result.code, ": " + said.splitlines()[-1] if said else "."), said)
        self.exit = result.code


class NoMonitor(NoAnswer):
    """The client ran and found no monitor, or no administration host has anything of the cluster. Every other
    `NoAnswer` leaves open whether the cluster lives."""


class Shell:
    """Commands run on one administration host (CEPH-RESOURCES-98). A `StorageCluster` itself gives its `fsid`."""

    def __init__(self, call, fsid=""):
        self.call = call
        self.fsid = fsid or call.objects["StorageCluster/" + call.spec["clusterRef"]]["facts"]["clusterID"]
        spec = cluster(call)
        self.image = image(call, spec["config"]["release"]["daemonImage"])
        names = [node["machineRef"] for node in spec["nodes"] if "_admin" in node.get("labels", [])]
        # Until cephadm gave the key to the others, only the bootstrap host has it.
        names.sort(key=lambda name: name != spec["config"]["bootstrapMachineRef"])
        self.hosts = [call.host(name) for name in names]
        self.host = None  # the one that has all commands. The first command chooses it.
        self.login = 0  # what that one has of the cluster (`member.login`)
        self.strict = False  # whether a host that gives no answer while one is chosen ends the call

    def on_host(self, work):
        """Gives `work(host)` for the chosen host. `work` starts something only with its last connection. So when a
        connection did not come about, nothing started there, and only then another host is chosen."""
        silent = NoMonitor("No administration host has the cluster `%s`." % self.fsid)
        for _ in self.hosts:
            self.host = self.host or self._choose()
            try:
                return work(self.host)
            except ssh.NotConnected as error:
                self.host, silent = None, error
        raise silent

    def line(self, argv, limit=120):
        """The whole command line. A client of Ceph can hang for ever, so `timeout` ends it. An image that podman
        has to pull again is too large for the memory, where `TMPDIR` is. `cephadm shell` writes no secret there."""
        return ["env", "TMPDIR=/var/tmp", "timeout", "--kill-after=15", str(limit), "cephadm", "--image",
                self.image, "shell", "--fsid", self.fsid, "--", *map(str, argv)]

    def run(self, *argv, input=None, limit=120, secret=False, check=True):
        """Runs one command and gives `Result(code, out, err)`. With `secret`, its output is shown nowhere. Without
        `check`, a refusal is no error."""
        argv = [str(one) for one in argv]
        result = self._answered(argv, input, limit, secret)
        if result.code in ENDED:
            raise NoAnswer("Ceph gave no answer to `%s` within %d seconds." % (" ".join(argv), limit))
        if check and result.code:
            raise Refused(argv, result, secret)
        return result

    def json(self, *argv, limit=120, secret=False):
        """Runs one command that only reads, and gives the JSON that it prints."""
        argv = [str(one) for one in argv] + ([] if argv[0] == "radosgw-admin" else ["--format", "json"])
        result = self._answered(argv, None, limit, secret)
        message = "Ceph gave no usable answer to `%s`." % " ".join(argv)
        # With `--connect-timeout`, the client itself ends when it finds no monitor.
        if result.code == 1 and result.err.strip().endswith("timed out"):
            raise NoMonitor(message)
        if result.code and result.code not in ENDED:
            raise Refused(argv, result, secret)
        try:
            # A client can print its whole answer and then hang. The answer is good.
            return json.loads(result.out)
        except ValueError:
            raise NoAnswer(message) from None

    def owners(self, limit=120, reach=0):
        """The owner list of the cluster: the value of each entry `owner/<Kind>/<name>`. With `reach`, it looks only
        for so many seconds for a monitor that answers."""
        patience = ["--connect-timeout", reach] if reach else []
        return self.json("ceph", *patience, "config-key", "dump", "owner/", limit=limit)

    def inventory(self):
        """The hosts that cephadm has, by their full names. The monitors keep them, so this needs no manager."""
        name = "mgr/cephadm/inventory"
        return json.loads(self.json("ceph", "config-key", "dump", name, limit=60).get(name, "{}"))

    def options(self):
        """The settings that the monitors keep. One can be the STS key of a gateway. A single daemon can have its own
        value, for example its image, so that of `global` wins."""
        found = self.json("ceph", "config", "dump", secret=True)
        return {one["name"]: one["value"] for one in sorted(found, key=lambda one: one["section"] == "global")}

    def running(self):
        """How many daemons each service runs, and how many it wants, also one that cephadm still removes. The answer
        holds each document with its private key."""
        found = self.json("ceph", "orch", "ls", "--refresh", secret=True)
        return {one["service_name"]: (one["status"]["running"], one["status"]["size"]) for one in found}

    def health(self, limit=120):
        """Each warning by its code. It has no details: they can hold what `ceph-volume` printed (CEPH-198)."""
        checks = self.json("ceph", "health", limit=limit)["checks"]
        return {code: one["summary"]["message"] for code, one in sorted(checks.items()) if not one.get("muted")}

    def short(self, names):
        """Which of these services runs fewer daemons than it wants."""
        real = self.running()
        found = [(name, *real.get(name, (0, 0))) for name in names]
        return ["`%s` runs %d of %d daemons" % (name, runs, max(wants, 1)) for name, runs, wants in found
                if runs < max(wants, 1)]

    def services(self):
        """The documents that the manager keeps, per name of the service. They hold private keys."""
        text = self.run("ceph", "orch", "ls", "--export", "--format", "json", secret=True).out
        return {} if text.startswith("No services") else {one["service_name"]: one for one in json.loads(text)}

    def apply(self, documents):
        """Gives documents to cephadm, all in one command, and reads each one back (CEPH-185)."""
        text = "\n---\n".join(json.dumps(one) for one in documents)
        result = self.run("ceph", "orch", "apply", "-i", "-", input=text, limit=300, secret=True, check=False)
        # A refused document can give only its reason, on one of both outputs, and the exit code 0. A log can follow.
        usual, said = ("Scheduled ", "Added host ", "Inferring ", "Using "), result.out + "\n" + result.err
        lines = [line for line in said.splitlines() if line.strip() and not line.startswith(usual)]
        reasons = [line for line in lines if line.startswith("Error ")] or lines[-1:] or ["it gave no reason"]
        wrong = [] if result.code else self._not_taken(documents)
        if result.code or wrong:
            raise Failure("ceph.command", "Ceph did not take %s: %s" % (
                ", ".join(wrong) or "the documents", reasons[0]), said)

    # How it works.

    def _choose(self):
        """The first administration host that answers and has the login of the cluster. When none has it, one that finds
        the monitors is better than one that finds nothing: only a cluster that lives refuses a command without a key."""
        found, silent = {}, []
        for host in self.hosts:
            try:
                found[host] = host.program(member.login, {"fsid": self.fsid}, timeout=120, reads=True)
            except (ssh.NotConnected, ssh.Lost) as error:
                if self.strict:
                    raise
                silent.append(str(error))
                continue
            if found[host] == 2:
                break
        if not found:
            raise ssh.NotConnected(" ".join(silent))
        best = max(found, key=found.get)
        self.login = found[best]
        return best

    def _answered(self, argv, input, limit, secret):
        result = self.on_host(lambda host: self._once(host, argv, input, limit, secret))
        if not result.code or not (" ".join(argv) + " ").startswith(MANAGER):
            return result
        host = self.host  # the command started there, so it starts on no other one

        def look():
            # A manager that just started refuses a good command. So a refusal counts only when the same one stood
            # before and after it.
            standing = self._manager(host)
            again = self._once(host, argv, input, limit, secret)
            if again.code in ENDED + (NOT_LOADED,) or again.code and self._manager(host) != standing:
                raise wait.NotYet("it starts again")
            return again
        return wait.until(self.call, "the manager of Ceph answers", look, limit=RESTART, every=EVERY,
                          code="ceph.not-ready")

    def _once(self, host, argv, input, limit, secret):
        return host.run(self.line(argv, limit), input=input, timeout=limit + 60, check=False, quiet=secret)

    def _manager(self, host):
        """The number of the active manager, when its orchestrator answers."""
        found = {}
        for argv in ("ceph", "orch", "status"), ("ceph", "mgr", "dump"):
            result = self._once(host, argv + ("--format", "json"), None, 30, False)
            if result.code:
                raise wait.NotYet("no manager is active")
            found.update(json.loads(result.out))
        if not found.get("available") or not found.get("active_gid"):
            raise wait.NotYet("no manager is active")
        return found["active_gid"]

    def _not_taken(self, documents):
        """What Ceph has not, or has otherwise."""
        hosts = {one["hostname"]: one for one in self.json("ceph", "orch", "host", "ls")}
        services, wrong = self.services(), []
        for one in documents:
            if one["service_type"] == "host":
                name, kept = one["hostname"], hosts.get(one["hostname"])
                paths = [key for key in ("addr", "labels") if kept and _plain(one.get(key)) != _plain(kept.get(key))]
            else:
                name = one["service_type"] + ("." + one["service_id"] if one.get("service_id") else "")
                kept = services.get(name)
                paths = differences(one, kept) if kept else []
            if not kept or paths:
                wrong.append("`%s`%s" % (name, " (%s)" % ", ".join(paths) if paths else ""))
        return wrong


def differences(wanted, kept):
    """The paths of a document that the other one lacks or has otherwise. cephadm leaves out what is empty."""
    found = []
    for key, value in wanted.items():
        if isinstance(value, dict):
            found += ["%s.%s" % (key, path) for path in differences(value, kept.get(key) or {})]
        elif _plain(value) != _plain(kept.get(key)):
            found.append(key)
    return found


def _plain(value):
    """The order says nothing, neither that of a list nor that of the keys in it."""
    return (sorted(json.dumps(one, sort_keys=True) for one in value) if isinstance(value, list) else value) or None
