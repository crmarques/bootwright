"""The Kickstart: the answers for the installer, as a list of lines."""

import ipaddress
import json
import re
import time

from bootwright.call import Failure
from lib import installer, nmstate
from lib.declared import enabled, encryption, machine_os, name_of, nics, physical, proxy_url, root_bytes

GOOD = 7200  # seconds: how long the medium of a physical machine is good (OS-100)
# The second form is the variable of a runbook. No machine has it as UUID, so the installer refuses it.
UUID = re.compile(r"[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}|\$\{\w+\}", re.I)

# What ends or changes a line of the Kickstart: a control character, a line break, a quote, a backslash or a comment. In
# the list of packages, a name can also begin like the end of the list or like a package to leave out, after any blanks.
BREAKS = re.compile("[\x00-\x1f\x7f-\x9f\u2028\u2029\"'\\\\#]|^\\s*[%-]")
NEEDED = ("nmstate", "openssh-server", "python3", "subscription-manager", "sudo")
FOR_ENCRYPTION = ("clevis-dracut", "clevis-luks", "clevis-systemd")


def installer_data(call, spec, host_key, files, value=lambda call, _, function: function(call)):
    """All that the scripts of the installer know. Nothing here is secret. `value` calls the functions that compute. The
    runbook gives another one, which puts a variable there."""
    hardware, uuid = call.spec["hardware"], call.inputs.get("nativeID") or ""
    if physical(call) and not UUID.fullmatch(uuid.strip()):
        raise Failure("safety.identity", "The hardware controller gave no system UUID, so the installer could not prove the "
                      "machine.")
    satellite, language = spec["config"]["subscription"]["satellite"], spec["localization"]["language"]
    major = value(call, "MAJOR_RELEASE", lambda call: machine_os(call)["version"].split(".")[0])
    return {
        "fqdn": call.object["facts"]["fqdn"], "virtual": not physical(call),
        "uuid": uuid if physical(call) else "", "nics": nics(call),
        "network": value(call, "INSTALL_NETWORK", lambda call: nmstate.for_installer(call, name_of(call))),
        "baseURL": call.inputs["baseURL"], "authority": call.inputs["trustBundle"], "files": files, "hostKey": host_key,
        "rootDisk": hardware["rootDisk"] if physical(call) else {"sizeBytes": value(call, "ROOT_BYTES", root_bytes)},
        "owner": call.mark, "end": int(time.time()) + GOOD if physical(call) else None,
        "dataDisks": [{"onInstall": "requireBlank", **disk} for disk in hardware.get("dataDisks", [])],
        "encryption": {"fips": enabled(spec, "fips")} if encryption(spec) else None,
        "satellite": {"hostname": satellite["hostname"], "authority": call.secret(satellite["trustBundleRef"], "ca.crt"),
                      "proxy": value(call, "SATELLITE_PROXY", proxy_url) if spec.get("egressProfileRef") else ""},
        "release": major, "language": language,
        "formats": spec["localization"].get("formats") or language}


def kickstart(spec, data, key, servers, program, line="", names=(), dumps=""):
    """`data` is what the scripts get, `key` the public login key, `servers` the time servers, and `program` the text of
    `installer`. The runbook gives variables for what is computed here: the lines of the network and of crash dumps, and
    the packages."""
    lines = [
        "# The answers for the install of %s." % data["fqdn"],
        "cmdline",  # an error ends the installer. With `text` it asks a question and waits (OS-2)
        "eula --agreed",
        "poweroff",
        "%%include %s/rhsm.ks" % installer.RUN,
        line or network(data),
        'lang "%s"' % data["language"],
        'keyboard --vckeymap="%s"' % spec["localization"]["keyboard"],
        'timezone "%s" --utc' % spec["localization"]["timezone"],
        *['timesource --ntp-server="%s"' % server for server in servers],
        "rootpw --lock",
        "user --name=lifecycle --groups=wheel --lock",
        'sshkey --username=lifecycle "%s"' % key,
        "selinux --enforcing",
        *firewall(spec),
        *services(spec, servers),
        "%%include %s/disk.ks" % installer.RUN,
        "%%include %s/partitions.ks" % installer.RUN,
        "",
        "%packages" + options(spec["config"].get("packages", {})),
        *(names or packages(spec, servers)),
        "%end",
        "",
        dumps or crash_dumps(spec),
        "%end",
        "",
        # The scripts are fixed. Only the block after them holds values (RHEL-61).
        "%pre --erroronfail",
        "set -e",
        "mkdir -p -m 0700 " + installer.RUN,
        "cat > %s/installer.py <<'END_OF_PROGRAM'" % installer.RUN,
        program.rstrip("\n"),
        "END_OF_PROGRAM",
        "cat > %s/data.json <<'END_OF_DATA'" % installer.RUN,
        json.dumps(data, indent=1, sort_keys=True),
        "END_OF_DATA",
        *part("pre"),
        "%pre-install --erroronfail",
        *part("pre-install"),
        "%post --nochroot --erroronfail",
        *part("post"),
        "%onerror",
        *part("on-error")]
    return "\n".join(lines) + "\n"


def program():
    """The text of the program that every script runs."""
    with open(installer.__file__, encoding="utf-8") as stream:
        return stream.read()


def start_options(spec):
    """For the start line of the installer. No answers and no logs stay on the system: both can hold the activation key
    (OS-10)."""
    return "inst.nosave=all" + (" fips=1" if enabled(spec, "fips") else "")


def part(name):
    return ["/usr/bin/python3 -I -B %s/installer.py %s" % (installer.RUN, name), "%end", ""]


def network(data):
    """One line with bond and VLAN, because two lines for one device are an error. It has no MTU: that would set only the
    upper interface."""
    one = data["network"]
    words = ["network --bootproto=static --device=" + (one["bond"]["name"] if one["bond"] else one["ports"][0])]
    if one["bond"]:
        pairs = ["%s=%s" % pair for pair in one["bond"]["options"].items()]
        words += ["--bondslaves=" + ",".join(one["ports"]),
                  '--bondopts="%s"' % (";" if any("," in pair for pair in pairs) else ",").join(pairs)]
    if one["vlan"]:
        words += ["--vlanid=%d" % one["vlan"]["id"], "--interfacename=" + one["vlan"]["name"]]
    words += ["--ip=" + one["address"], "--netmask=%s" % ipaddress.ip_network("0.0.0.0/%d" % one["prefix"]).netmask]
    words += ["--gateway=" + one["gateway"]] if one["gateway"] else []
    names = [server for server in one["dns"] if ":" not in server]
    words += ["--nameserver=" + ",".join(names)] if names else []
    return " ".join(words + ["--hostname=" + data["fqdn"], "--onboot=on", "--activate"])


def firewall(spec):
    enabled = spec.get("security", {}).get("firewall", {}).get("enabled")
    return [] if enabled is None else ["firewall --enabled --service=ssh" if enabled else "firewall --disabled"]


def services(spec, servers):
    enabled = {"sshd", *spec.get("services", {}).get("enabled", []), *(["chronyd"] if servers else [])}
    if firewall(spec) and spec["security"]["firewall"]["enabled"]:
        enabled.add("firewalld")
    disabled = ",".join(spec.get("services", {}).get("disabled", []))
    return ['services --enabled="%s"%s' % (",".join(sorted(enabled)), ' --disabled="%s"' % disabled if disabled else "")]


def crash_dumps(spec):
    """This add-on of the installer decides after `services` about the unit `kdump`, and about the memory for it."""
    disabled = spec.get("services", {}).get("disabled", [])
    return "%addon com_redhat_kdump " + ("--disable" if {"kdump", "kdump.service"} & set(disabled) else "--enable")


def options(config):
    return (" --excludedocs" if config.get("excludeDocs") else "") + (
        " --exclude-weakdeps" if config.get("installWeakDeps") is False else "")


def packages(spec, servers):
    names = {*NEEDED, *spec.get("packages", {}).get("install", [])}
    if servers:
        names.add("chrony")
    if firewall(spec) and spec["security"]["firewall"]["enabled"]:
        names.add("firewalld")
    if encryption(spec):
        names.update(FOR_ENCRYPTION)
    # The formats of another language need the data of that language too.
    for locale in (spec["localization"]["language"], spec["localization"].get("formats") or ""):
        found = re.match(r"([a-z]{2,3})[_.@]", locale)
        names.update(["glibc-langpack-" + found[1]] if found else [])
    return ["@^minimal-environment"] + sorted(names - {"@^minimal-environment"})
