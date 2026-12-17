#!/usr/bin/python
"""Set the chrony time servers of one RHEL host and prove its clock synchronized."""

import os
import re
import shutil
import stat
import subprocess
import tempfile
import time

CONF = "/etc/chrony.conf"
SYSTEMCTL = "/usr/bin/systemctl"
RPM = "/usr/bin/rpm"
TIMEDATECTL = "/usr/bin/timedatectl"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
COMMAND_TIMEOUT = 60
PROOF_SECONDS = 180
POLL_SECONDS = 5
MAX_CONF = 64 * 1024
MAX_SERVERS = 16
SERVER = re.compile(r"[A-Za-z0-9:][A-Za-z0-9.:-]{0,252}")
CONFLICTS = ("systemd-timesyncd.service", "ntpd.service", "ntpsec.service", "openntpd.service", "timemaster.service")
SOURCE_DIRECTIVES = (b"server", b"pool", b"peer")
ENABLED = ("enabled", "enabled-runtime")
ACTIVE = ("active", "activating", "reloading")


class Refusal(Exception):
    """A safe diagnostic that never carries host output."""

    def __init__(self, message, check="time"):
        super().__init__(message)
        self.check = check


def require(condition, message, check="time"):
    if not condition:
        raise Refusal(message, check)


def valid_servers(servers):
    return (isinstance(servers, list) and 0 < len(servers) <= MAX_SERVERS and len(set(servers)) == len(servers)
            and all(isinstance(server, str) and SERVER.fullmatch(server) for server in servers))


def rewritten(current, servers):
    """The configuration with its server, pool and peer lines replaced by the declared servers.

    The declared lines stand where the first removed line stood, or at the start when there was none."""
    declared = [b"server " + server.encode("ascii") + b" iburst\n" for server in servers]
    kept, position = [], None
    for line in current.splitlines(keepends=True):
        words = line.split(None, 1)
        if words and words[0].lower() in SOURCE_DIRECTIVES:
            if position is None:
                position = len(kept)
            continue
        kept.append(line)
    if position is None:
        position = 0
    if kept and position == len(kept) and not kept[-1].endswith(b"\n"):
        kept[-1] += b"\n"
    return b"".join(kept[:position] + declared + kept[position:])


class Host:
    """The files and commands of one host; a test replaces every method that touches it."""

    def __init__(self, conf=CONF, monotonic=time.monotonic, sleep=time.sleep):
        self.conf = conf
        self.monotonic = monotonic
        self.sleep = sleep

    def run(self, argv):
        try:
            result = subprocess.run(argv, stdin=subprocess.DEVNULL, capture_output=True, timeout=COMMAND_TIMEOUT,
                                    env=dict(ENVIRONMENT), cwd="/", check=False)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise Refusal("A host command did not run", "command") from exc
        return result.returncode, result.stdout.decode("utf-8", "replace").strip()

    def succeed(self, argv):
        require(self.run(argv)[0] == 0, "A host command failed", "command")

    def unit(self, verb, name):
        return self.run([SYSTEMCTL, verb, name])[1]

    def conflicts(self):
        for name in CONFLICTS:
            if self.unit("is-enabled", name) in ENABLED or self.unit("is-active", name) in ACTIVE:
                raise Refusal("Another time service is enabled or running", "service-conflict")

    def package(self):
        require(self.run([RPM, "-q", "chrony"])[0] == 0, "The chrony package is not installed", "package")

    def chronyd(self):
        return self.unit("is-enabled", "chronyd") in ENABLED, self.unit("is-active", "chronyd") in ACTIVE

    def read(self):
        try:
            before = os.lstat(self.conf)
            require(stat.S_ISREG(before.st_mode) and before.st_size <= MAX_CONF, "chrony.conf is not a regular file", "config")
            with open(self.conf, "rb") as handle:
                return handle.read(MAX_CONF + 1)
        except OSError as exc:
            raise Refusal("chrony.conf cannot be read", "config") from exc

    def write(self, data):
        directory = os.path.dirname(self.conf)
        descriptor, name = tempfile.mkstemp(prefix=".bootwright-chrony-", dir=directory)
        try:
            with os.fdopen(descriptor, "wb") as handle:
                shutil.copystat(self.conf, name)
                original = os.stat(self.conf)
                os.chown(name, original.st_uid, original.st_gid)
                handle.write(data)
                handle.flush()
                os.fsync(handle.fileno())
            os.replace(name, self.conf)
        except OSError as exc:
            raise Refusal("chrony.conf cannot be written", "config") from exc
        finally:
            if os.path.exists(name):
                os.unlink(name)

    def synchronized(self):
        code, output = self.run([TIMEDATECTL, "show", "--property=NTPSynchronized", "--value"])
        require(code == 0, "The clock state is unreadable", "command")
        return output == "yes"

    def await_sync(self):
        deadline = self.monotonic() + PROOF_SECONDS
        while True:
            if self.synchronized():
                return True
            if self.monotonic() + POLL_SECONDS > deadline:
                return False
            self.sleep(POLL_SECONDS)


def observe(host, servers):
    data = host.read()
    if data != rewritten(data, servers):
        return "absent"
    enabled, active = host.chronyd()
    return "present" if enabled and active and host.synchronized() else "partial"


def restore(host, data, enabled, active):
    if host.read() != data:
        host.write(data)
    host.succeed([SYSTEMCTL, "enable" if enabled else "disable", "chronyd"])
    host.succeed([SYSTEMCTL, "restart" if active else "stop", "chronyd"])


def apply(host, servers):
    host.conflicts()
    host.package()
    before = host.read()
    enabled, active = host.chronyd()
    wanted = rewritten(before, servers)
    if wanted == before and enabled and active and host.synchronized():
        return False
    if wanted != before:
        host.write(wanted)
    try:
        host.succeed([SYSTEMCTL, "enable", "chronyd"])
        host.succeed([SYSTEMCTL, "restart", "chronyd"])
        proved = host.await_sync()
    except Refusal:
        restore(host, before, enabled, active)
        raise
    if not proved:
        restore(host, before, enabled, active)
        raise Refusal("The clock did not synchronize with the declared servers in time; the previous configuration is back",
                      "unproved")
    return True


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["observe", "apply"]},
        "servers": {"required": True, "type": "list", "elements": "str"},
    })
    operation = module.params["operation"]
    try:
        servers = module.params["servers"]
        require(valid_servers(servers), "Expected one to sixteen distinct host names or addresses", "servers")
        require(os.geteuid() == 0, "The add-on needs root", "authority")
        host = Host()
        if operation == "observe":
            module.exit_json(observation=observe(host, servers), changed=False)
        module.exit_json(changed=apply(host, servers))
    except Refusal as error:
        if operation == "observe":
            module.exit_json(observation="unknown:" + error.check, changed=False)
        module.fail_json(msg=str(error))
    except Exception:
        if operation == "observe":
            module.exit_json(observation="unknown:time", changed=False)
        module.fail_json(msg="Cannot verify the time service of the host. Inspect chrony and timedatectl on it.")


if __name__ == "__main__":
    main()
