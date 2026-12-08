"""The provider's bounded firewalld readiness barrier, with exact ownership."""

from __future__ import annotations

import os
import re

from ansible_collections.bootwright.core.plugins.module_utils import owned_unit
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import context_owner
from ansible_collections.bootwright.core.plugins.module_utils.systemd_dropins import vendor_dropins

SYSTEMD = "/etc/systemd/system"
SYSTEMCTL = "/usr/bin/systemctl"
WANTS = "virtnetworkd.service.wants"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C.UTF-8"}
POLL = (
    "import subprocess,time,sys; "
    "sys.exit(0 if any(subprocess.call(['/usr/bin/firewall-cmd','--state'], "
    "stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)==0 or "
    "(time.sleep(2),False)[1] for _ in range(30)) else 1)"
)


def unit_name(request):
    """The provider's readiness unit, named whether or not it is wanted so a later apply or removal takes it back."""
    name = request.get("firewallReadyUnit", "")
    identity = request["identity"]
    for value in (identity["context"], identity["object"]):
        if not isinstance(value, str) or not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]*[a-z0-9])?", value):
            raise ValueError("invalid readiness unit identity")
    if name != "bootwright-%s-%s-firewalld-ready.service" % (identity["context"], identity["object"]) or len(name) > 255:
        raise ValueError("readiness unit does not match the frozen provider")
    return name


def wanted(request):
    """The barrier is held while the provider defines a managed network or a VLAN leg."""
    return any(network.get("managed") for network in request.get("networks", [])) or bool(request.get("legs"))


def unit_content(name, context_id):
    return (
        mark_line(name, context_id).decode() +
        "[Unit]\nDescription=Bootwright managed network firewall readiness\n"
        "After=firewalld.service\nBefore=virtnetworkd.service\n\n"
        "[Service]\nType=oneshot\nRemainAfterExit=yes\nTimeoutStartSec=75\n"
        'ExecStart=/usr/bin/python3 -c "' + POLL + '"\n\n'
        "[Install]\nWantedBy=virtnetworkd.service\n"
    ).encode()


def mark_line(name, context_id):
    return ("# Bootwright owned readiness barrier: " + name + " " + context_id + "\n").encode()


def owned(request, root=SYSTEMD, owner=0):
    name, context_id = unit_name(request), context_owner(request)
    return owned_unit.unit(name, mark_line(name, context_id), unit_content(name, context_id), WANTS, root, owner)


def command(runner, arguments):
    return runner(arguments, check_rc=False, environ_update=ENVIRONMENT)


def effective_barrier(values):
    """Qualified vendor defaults may not weaken the unit's boot barrier."""
    return (values.get("Type") == "oneshot" and values.get("RemainAfterExit") == "yes"
            and values.get("TimeoutStartUSec") in ("1min 15s", "75s")
            and "virtnetworkd.service" in values.get("Before", "").split()
            and "firewalld.service" in values.get("After", "").split())


def observe(runner, request, root=SYSTEMD, owner=0):
    name = request.get("firewallReadyUnit", "")
    result = {"name": name, "answered": True, "present": False, "owned": False, "enabled": False, "ready": False, "state": ""}
    try:
        name = unit_name(request)
    except (ValueError, KeyError):
        result["answered"] = False
        return result
    try:
        files = owned_unit.inspect(owned(request, root, owner))
        present, enabled = files.present, files.enabled
        result.update(present=present or enabled, owned=files.owned, enabled=enabled)
        code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=LoadState", "--property=ActiveState",
                                                "--property=FragmentPath", "--property=DropInPaths", "--property=Type",
                                                "--property=RemainAfterExit", "--property=TimeoutStartUSec",
                                                "--property=Before", "--property=After", name])
        values = dict(line.split("=", 1) for line in output.splitlines() if "=" in line)
        if code not in (0, 4) or values.get("LoadState") not in ("loaded", "not-found"):
            result["answered"] = False
        else:
            result["state"] = values.get("ActiveState", "")
            fragment = values.get("FragmentPath", "")
            if (
                not vendor_dropins(values.get("DropInPaths")) or fragment not in ("", os.path.join(root, name))
                or (values.get("LoadState") == "loaded" and not effective_barrier(values))
            ):
                result["owned"] = False
                result["present"] = True
            if not present and values.get("LoadState") == "loaded":
                result["present"] = True
                if result["state"] != "inactive":
                    result["owned"] = False
            if not result["present"] and values.get("LoadState") == "not-found":
                result["owned"] = False
                if result["state"] == "inactive":
                    result["state"] = ""
                else:
                    result["present"] = True
                    if not result["state"]:
                        result["answered"] = False
        if result["answered"] and result["present"] and result["owned"] and result["state"] == "active":
            code, enabled, _error = command(runner, [SYSTEMCTL, "is-enabled", "firewalld.service"])
            if code == 0 and enabled.strip() == "enabled":
                running, _output, _error = command(runner, ["/usr/bin/timeout", "15", "/usr/bin/firewall-cmd", "--state"])
                result["ready"] = running == 0
    except (OSError, ValueError):
        result["answered"] = False
    return result


def require(runner, arguments):
    code, _output, _error = command(runner, arguments)
    if code != 0:
        raise ValueError("the firewall readiness operation failed; restore firewalld and repeat")


def manage(runner, request, state, root=SYSTEMD, owner=0):
    """Hold the barrier while the provider wants it, else take back only this context's own unit.

    systemd reloads only when a file or link changed or still holds an older
    definition, so an unchanged apply restarts and reloads nothing."""
    name = unit_name(request)
    unit = owned(request, root, owner)
    before = observe(runner, request, root, owner)
    if not before["answered"] or (before["present"] and not before["owned"]):
        message = "the firewall readiness unit or its enablement is unknown or foreign"
        path, link = os.path.join(root, name), os.path.join(root, WANTS, name)
        if before["answered"] and before["state"] == "failed" and not os.path.lexists(path) and not os.path.lexists(link):
            message += "; systemctl reset-failed %s clears a failed readiness unit whose files are gone; then repeat" % name
        raise ValueError(message)
    if state == "present" and wanted(request):
        code, output, _error = command(runner, [SYSTEMCTL, "is-enabled", "firewalld.service"])
        if code != 0 or output.strip() != "enabled":
            raise ValueError("firewalld.service must already be enabled for managed network restart; enable it before applying")
        changed = owned_unit.converge(runner, unit)
        loaded = observe(runner, request, root, owner)
        if not loaded["answered"] or not loaded["present"] or not loaded["owned"]:
            raise ValueError("the loaded firewall readiness unit does not preserve its owned boot barrier")
        if before["state"] != "active":
            require(runner, [SYSTEMCTL, "start", name])
            changed = True
        return changed
    changed = False
    if before["state"] not in ("", "inactive"):
        require(runner, [SYSTEMCTL, "stop", name])
        changed = True
    return owned_unit.remove(runner, unit) or changed
