"""Red Hat Enterprise Linux on one Machine. Rules: specs/extensions/rhel/rhel.md, specs/infra/os.md.

The medium holds every answer and no secret. The scripts of the installer are `lib/installer.py`, which also proves
machine and disks there. `lib/system.py` is what runs later on the installed system.
"""

import hashlib
import json
import os
import re
import shutil
import tempfile
import time

from bootwright import network, run, ssh
from bootwright import wait as waiting
from bootwright.access_log import AccessLog
from bootwright.call import Failure, pause, write_private
from lib import kickstart, nmstate, system
from lib.byhand import runbook  # noqa: F401
from lib.declared import (
    SHORTEST, enabled, encryption, is_address, key_pair, login_key_type, machine_os, name_of, nics, os_name, physical,
    private_names, proxy, proxy_url, server_address, ssh_sources, texts, time_servers)

MEDIUM = "install.iso"
# Seconds: until physical hosts answer after a start, until a report must come, and between two looks at the log.
START, SILENCE, EVERY = 1800, 2700, 5
# Printable ASCII without what breaks a line of the Kickstart.
CARRIED = re.compile(r"[\x21\x24-\x26\x28-\x5b\x5d-\x7e]+")
STAGES = {"started": "The installer runs on the machine", "proved": "The installer proved the machine and its disks",
          "installing": "Installs the packages", "configuring": "Sets up the installed system"}


# --- The operations -------------------------------------------------------------------------------------------------

def validate(call):
    """The core asks for each `MachineOS` and for each Machine that uses one."""
    machine = call.object["kind"] == "Machine"
    name, spec = "MachineOS/" + os_name(call), machine_os(call)
    if not re.fullmatch(r"\d+\.\d+", spec["version"]):
        call.finding("spec.version", "`%s` is not `<major>.<minor>`, for example `9.8`" % spec["version"], object=name)
    if not is_address(server_address(call)):
        call.finding("spec.artifactServer", "the endpoint of the artifact server must have an IP address: the installer has "
                     "no name servers yet", object=name)
    needed = {"sshd": True, "firewalld": enabled(spec, "firewall"), "chronyd": spec.get("ntp")}
    for unit in spec.get("services", {}).get("disabled", []):
        if needed.get(unit.replace(".service", "")):
            call.finding("spec.services.disabled", "`%s` is needed, so it cannot be disabled" % unit, object=name)
    if machine and enabled(spec, "fips") and "ed25519" in login_key_type(call):
        call.finding("spec.os.install.keyPairRef", "FIPS mode does not allow the Ed25519 key of the Secret `%s`: use "
                     "`ecdsaP256` or `rsa`" % key_pair(call))
    way = proxy(call)
    if way and (not way["httpsProxy"].startswith("http:") or way.get("credentialsRef") or way.get("trustBundleRef")):
        call.finding("spec.egressProfileRef", "the installer can use only a proxy with an `http` address, without a login "
                     "and an authority of its own", object=name)
    checks = [(name, "spec.security.ssh", lambda: ssh_sources(call))]
    if machine:
        checks.append((None, "spec.network.configRef", lambda: nmstate.for_installer(call, name_of(call))))
    for owner, path, check in checks:
        try:
            check()
        except Failure as failure:
            call.finding(path, failure.message, object=owner)
    for path, text in texts(call, spec):
        if kickstart.BREAKS.search(text):
            call.finding(path, "`%s` cannot stand in the answers for the installer: it holds a line break, a quote, a "
                         "backslash or `#`, or begins with `%%` or `-`" % text, object=name)


def media(call):
    spec, folder = machine_os(call), call.inputs["folder"]
    call.step("Checks the image of the vendor")
    check_image(spec["image"])
    if shutil.disk_usage(folder).free < 3 * os.path.getsize(spec["image"]["file"]):
        raise Failure("rhel.no-space", "The disk of `%s` has no room for three times the image." % folder)
    key = " ".join(call.secret(key_pair(call), "ssh-publickey").split()[:2])
    if not re.fullmatch(r"[a-z0-9@.-]+ [A-Za-z0-9+/=]+", key):
        raise Failure("input.invalid", "The Secret `%s` holds no public SSH key." % key_pair(call))
    check_key_types(call, spec, key)
    files = private_files(call, spec)

    call.step("Makes the SSH host key of the new system")
    path = os.path.join(call.private, "host-key")
    run.command([call.tool("ssh-keygen"), "-q", "-t", "ecdsa", "-b", "256", "-N", "", "-C", "", "-f", path])
    files["identity"], public = read_text(path), " ".join(read_text(path + ".pub").split()[:2])

    call.step("Builds the medium")
    answers = os.path.join(call.work, "ks.cfg")
    data = kickstart.installer_data(call, spec, public, sorted(files))
    write_private(answers, kickstart.kickstart(spec, data, key, time_servers(call, spec), kickstart.program()))
    build(call, spec, answers)
    for name, text in files.items():
        write_private(os.path.join(folder, name), text)
    return {"media": [{"machine": name_of(call), "file": MEDIUM, "files": sorted(files)}], "hostKey": public}


def wait(call):
    log, begin = AccessLog(call.inputs["accessLog"], call.inputs["path"]), time.time()
    evidence, seen, last, read_since = [], 0, None, None if physical(call) else begin
    call.step("Waiting: the machine starts the installer")
    while True:
        # Every look at the log can bring new reports, so they are counted here.
        if log.bytes_read(MEDIUM) and read_since is None:
            read_since = time.time()
        while seen < len(log.reports):
            report, seen = log.reports[seen], seen + 1
            members = json.loads(report.message or "{}")
            if report.stage in ("disk", "log"):
                evidence.append(members)
                continue
            last = report
            if report.stage == "proved":
                call.keep(rootDisk={key: members[key] for key in ("serialNumber", "wwn", "sizeBytes") if members.get(key)})
            if report.stage == "finished":
                return
            if report.stage == "stopped":
                raise stopped(members, evidence)
            call.step(STAGES.get(report.stage, report.stage))
        if last is None and read_since is None:
            log.must_be_read(MEDIUM)
        late = call.remaining() < 60
        if last is None and (late or read_since and time.time() - read_since > SILENCE):
            raise no_report(call, int(time.time() - (read_since or begin)))
        if late:
            raise Failure("os.installer-unfinished", "The installer did not end in time. Its last report was `%s` at %s." % (
                last.stage, time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(last.time))))
        pause(EVERY)


def create(call):
    spec, host = machine_os(call), login(call)
    if physical(call) and not call.record.get("rootDisk"):
        raise Failure("os.not-proved", "The record does not name the root disk that the installer proved, so nothing could "
                      "ever be removed from this machine.")
    call.step("Waits for the first login. A physical host needs many minutes to start.")
    host.wait(limit=START)
    prove(call, host)
    real = host.program(system.look)["settings"]["version"]
    if real != spec["version"]:
        raise Failure("rhel.release-differs", "The content view `%s` installed the release %s, and the input declares %s." % (
            host.program(system.view), real, spec["version"]))
    sources, state = ssh_sources(call), nmstate.bind(network.document(call, name_of(call)), nics(call))
    change_network(host, state)
    call.step("Sets the proxy and the repositories")
    repositories = spec["config"]["subscription"].get("repositories", [])
    host.program(system.register, {"proxy": proxy_url(call), "repositories": repositories})
    if sources:
        call.step("Limits the sources of SSH")
        host.program(system.limit_ssh, {"sources": sources})
    call.step("Updates the packages")
    if not host.program(system.set_release, {"version": spec["version"]}):
        call.note("The Satellite does not offer the release %s to %s. So the content view alone decides which packages an "
                  "update brings." % (spec["version"], name_of(call)))
    unit = host.unit("update")
    # One of an earlier call does the same. To stop it could leave half an update.
    if unit.state() != "running":
        unit.start(system.update, limit=5400)
    unit.wait("the packages are updated")
    call.step("Enables and disables the units")
    host.program(system.set_units, units(spec))
    restart(call, host)
    prove(call, host)
    prove_settings(call, host, spec, state, sources, repositories)
    host.program(system.finish, {"mark": call.mark, "key": call.inputs["hostKey"]})
    return {"hostKey": call.inputs["hostKey"]}


def read(call):
    if not (call.inputs.get("hostKey") or call.record.get("hostKey")):
        return call.answer("absent")
    try:
        found = login(call).program(system.look)
    except Failure as failure:
        if failure.code != "calls.host-key":
            raise
        return call.answer("foreign", "%s It can be the system of an earlier try, whose key the next medium replaced. If so, "
                           "%s" % (failure.message, turn_off(call)))
    if found["mark"] is None:
        return call.answer("partial", "The system was installed, but not completed.")
    if found["mark"] != call.mark:
        return call.answer("foreign", "The system belongs to somebody else: `%s`." % found["mark"])
    paths = {"version": "version", "language": "localization.language", "formats": "localization.formats",
             "keyboard": "localization.keyboard", "timezone": "localization.timezone", "fips": "security.fips.enabled",
             "firewall": "security.firewall.enabled", "satellite": "config.subscription.satellite.hostname"}
    return call.answer("present", declared={
        "MachineOS.spec." + path: found["settings"][name] for name, path in paths.items()})


def remove(call):
    if not (call.inputs.get("hostKey") or call.record.get("hostKey")):
        return
    host = login(call)
    prove(call, host)
    if not call.record.get("rootDisk"):
        raise Failure("safety.identity", "%s runs a system of this context, but the record does not name its root disk. So "
                      "nobody can prove which disk to clear: %s" % (name_of(call), turn_off(call)))
    host.program(system.prove_root, {"root": call.record["rootDisk"]})
    for disk in host.program(system.not_blank, {"declared": call.spec["hardware"].get("dataDisks", [])}):
        call.note("The data disk `%s` (WWN %s) of `%s` was not cleared: it %s." % (
            disk["serialNumber"], disk["wwn"] or "none", name_of(call), disk["reason"]), "destroy.not-cleared")
    for name in ("network", "update"):
        host.unit(name).stop()
    call.step("Gives the registration back")
    host.program(system.unregister)
    call.step("Clears the signatures of the root disk")
    host.program(system.clear, {"root": call.record["rootDisk"]})
    call.step("Turns the system off")
    leave(host, "poweroff")


# --- The medium -----------------------------------------------------------------------------------------------------

def check_image(image):
    digest = hashlib.sha256()
    try:
        with open(image["file"], "rb") as stream:
            for block in iter(lambda: stream.read(1 << 20), b""):
                digest.update(block)
    except OSError as error:
        raise Failure("os.image", "The image `%s` cannot be read: %s." % (image["file"], error.strerror)) from None
    if digest.hexdigest() != image["sha256"]:
        raise Failure("os.image", "The image `%s` has the SHA-256 %s, and not the declared one." % (
            image["file"], digest.hexdigest()))


def check_key_types(call, spec, key):
    """That the SSH settings of the controller allow both keys, asked from `ssh` itself (OS-72)."""
    config = os.path.join(call.work, "ssh_config")
    write_private(config, "Include %s\n" % ssh.POLICY)
    shown = run.command([ssh.SSH, "-G", "-F", config, "machine"], quiet=True).out.lower()
    allowed = {line.split()[0]: line.split()[1].split(",") for line in shown.splitlines() if len(line.split()) == 2}
    kind = key.split()[0]
    signatures = {"rsa-sha2-256", "rsa-sha2-512"} if kind == "ssh-rsa" else {kind}
    if not signatures & set(allowed["pubkeyacceptedalgorithms"]) or enabled(spec, "fips") and "ed25519" in kind:
        raise Failure("os.key-type", "The login key of the Secret `%s` has the type `%s`, which the security settings do not "
                      "allow. Use `ecdsaP256` or `rsa`." % (key_pair(call), kind))
    if "ecdsa-sha2-nistp256" not in allowed["hostkeyalgorithms"]:
        raise Failure("os.key-type", "The SSH settings of the controller do not allow a host key of the type "
                      "`ecdsa-sha2-nistp256`.")


def private_files(call, spec):
    """What only the proved machine gets, by the name of its file (RHEL-60)."""
    files = {}
    for name, secret in private_names(spec).items():
        value, shortest = call.secret(secret, "token").rstrip("\n"), SHORTEST.get(name, 1)
        if not CARRIED.fullmatch(value) or not shortest <= len(value) <= 256:
            raise Failure("input.invalid", "The installer cannot take the value of the Secret `%s`. It must have %s to 256 "
                          "printable ASCII characters, and no space, quote, backslash or `#`." % (secret, shortest))
        files[name] = value
    return files


def build(call, spec, answers):
    """`mkksiso` mounts a file. In its own namespace, no mount stays when it is killed (RHEL-59)."""
    folder = call.inputs["folder"]
    with tempfile.TemporaryDirectory(dir=folder) as scratch:
        run.command([
            call.tool("unshare"), "--mount", "--propagation", "private", "--", call.tool("mkksiso"), "--ks", answers,
            "--cmdline", kickstart.start_options(spec), "--rm-args", "rd.live.check",
            spec["image"]["file"], os.path.join(folder, MEDIUM)], code="rhel.medium", env={"TMPDIR": scratch})


# --- The report of the installer --------------------------------------------------------------------------------------

def stopped(members, evidence):
    code, text = members.get("code", ""), []
    for one in evidence:
        if "reason" in one:
            text.append("%s: %s, serial number %s, WWN %s, %s bytes: %s" % tuple(
                one.get(key) or "none" for key in ("name", "model", "serialNumber", "wwn", "sizeBytes", "reason")))
        else:
            text += ["[%s] %s" % (one.get("file"), line) for line in one.get("text", "").splitlines()]
    return Failure(code if re.fullmatch(r"[a-z]+\.[a-z-]+", code) else "rhel.installer",
                   members.get("message") or "The installer stopped without a reason.", "\n".join(text))


def no_report(call, seconds):
    one = nmstate.for_installer(call, name_of(call))
    way = "the address %s" % one["address"]
    way += ", the VLAN %d" % one["vlan"]["id"] if one["vlan"] else ""
    way += ", the bond `%s`" % one["bond"]["name"] if one["bond"] else ""
    return Failure("os.no-report", "The machine started from the medium, but no report came within %d minutes. Check %s, a "
                   "firewall on the way to the artifact server, and the clock of the machine: a wrong one makes every "
                   "certificate invalid." % (seconds // 60, way))


# --- The running system ---------------------------------------------------------------------------------------------

def login(call):
    host = call.host(name_of(call))
    host.login["hostKey"] = call.inputs.get("hostKey") or call.record.get("hostKey") or host.login.get("hostKey")
    return host


def prove(call, host):
    """OS-94. The provider read UUID and MAC addresses, and the record keeps them."""
    call.step("Proves the identity of the machine")
    uuid = (call.inputs.get("nativeID") or call.record.get("nativeID") or "") if physical(call) else ""
    if physical(call) and not uuid:
        raise Failure("safety.identity", "The record does not hold the UUID of the machine.")
    host.program(system.prove_machine, {"uuid": uuid, "nics": nics(call), "mark": call.mark})


def change_network(host, state):
    """Each look at the unit is a new connection. So its answer proves the login over the new network (OS-18)."""
    host.call.step("Applies the network")
    unit = host.unit("network")
    unit.stop()
    unit.start(system.apply_network, {"state": state}, limit=300)
    try:
        host.program(system.commit_network, {"checkpoint": unit.wait("the network is applied", limit=170)})
    except Failure as failure:
        raise Failure(failure.code, "The declared network did not work, so the system goes back to the former one: %s" % (
            failure.message), failure.detail) from None


def turn_off(call):
    """The way out when the system cannot be removed through its login (OS-99)."""
    return "turn the machine off, for example with `bootwright machine power --name %s --off`, then run the command " \
           "again." % name_of(call)


def restart(call, host):
    call.step("Restarts the system")
    before = host.program(system.boot)
    leave(host, "reboot")
    waiting.until(call, "%s is back after its restart" % host.name, lambda: host.program(system.boot, reads=True) != before,
                  limit=START, passes=(ssh.NotConnected, ssh.Lost))


def leave(host, verb):
    """What follows proves that it went down: another start of the system, or `Off` of the hardware controller."""
    try:
        host.run(["systemctl", "--no-block", verb], reads=True)
    except ssh.Lost:
        pass  # it went down before it could answer


def units(spec):
    declared = spec.get("services", {})
    return {"enabled": ["sshd"] + declared.get("enabled", []), "disabled": declared.get("disabled", [])}


def prove_settings(call, host, spec, state, sources, repositories):
    """OS-45. Services need some moments after a start, so a difference counts only when it stays."""
    subscription, place = spec["config"]["subscription"], spec["localization"]
    firewall = spec.get("security", {}).get("firewall", {}).get("enabled")
    settings = {
        "version": spec["version"], "language": place["language"], "formats": place.get("formats") or place["language"],
        "keyboard": place["keyboard"], "timezone": place["timezone"], "fips": enabled(spec, "fips"),
        "satellite": subscription["satellite"]["hostname"], **({} if firewall is None else {"firewall": firewall})}
    want = {
        "settings": settings, "fqdn": call.object["facts"]["fqdn"], "network": state, "sources": sources,
        "rootDisk": call.record.get("rootDisk") or {}, "encrypted": bool(encryption(spec)),
        "servers": time_servers(call, spec), "packages": spec.get("packages", {}).get("install", []),
        **units(spec), "repositories": repositories,
        "organization": call.secret(subscription["organizationRef"], "token").rstrip("\n")}

    def look():
        found = host.program(system.differences, {"want": want})
        if found:
            raise waiting.NotYet("; ".join(found))
        return True

    waiting.until(call, "the system is as declared", look, limit=300, every=15, code="os.not-proved")


def read_text(path):
    with open(path, encoding="utf-8") as stream:
        return stream.read()
