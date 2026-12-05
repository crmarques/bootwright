"""Restart one machine's management controller and prove it by observation.

The controller is found from the system's own `Links.ManagedBy`, which must
name exactly one Manager, and that Manager must manage no other system: a
controller shared by several servers would restart for all of them. The reset
type is chosen from what the Manager advertises, GracefulRestart and otherwise
ForceRestart, and nothing else is ever substituted. The request is sent once. A
reset that may have arrived is never sent twice, and the answer to it is not
the evidence: a Manager answering 200 with an error-shaped body whose message
identifiers are all `Base.*.Success` has accepted the request, and any other
error is a refusal.

The restart is proved by watching the Manager stop answering within
RESTART_DOWN_WINDOW seconds, answer again, with the system, within
RESTART_UP_WINDOW, and report the same system UUID, the recorded identity and
the power it reported before. A controller never seen to stop answering
accepted a request whose outcome is unknown. A restart of the controller does
not change the host's power, so a power that differs afterwards is a failure.
"""

from __future__ import annotations

import posixpath
import re
from urllib.parse import unquote, urlsplit

from ansible_collections.bootwright.core.plugins.module_utils import machine_identity, redfish_control, redfish_discovery
from ansible_collections.bootwright.core.plugins.module_utils.redfish_control import ControllerError

DOING = "restarting"
RESET = "#Manager.Reset"
PREFERRED = ("GracefulRestart", "ForceRestart")
ACCEPTED = (200, 202, 204)
SUCCESS = re.compile(r"Base\.[0-9]+\.[0-9]+(\.[0-9]+)?\.Success")


def restart(client, uuid_pin="", serial_pin=""):
    """Restart the controller managing this client's system; True once it was observed to restart."""
    power = client.power_state()
    if power not in redfish_control.POWER_STATES:
        raise ControllerError("restarting: the system reported no power state, so the host's power cannot be held")
    uuid = client.identity()["UUID"]
    manager, body = _manager(client)
    target, kind = _reset(client, manager, body)
    answered = _send(client, target, kind)
    _watch(client, manager, answered)
    _prove(client, uuid, power, uuid_pin, serial_pin)
    return True


def _manager(client):
    """The one Manager this system is managed by, which manages no other system."""
    links = client.system().get("Links")
    named = client._references(links.get("ManagedBy") if isinstance(links, dict) else None, client.endpoint)
    if len(named) != 1:
        raise ControllerError("restarting: the system names %d managers, so the controller to restart is not identified" % len(named))
    manager = named[0]
    body = client._read(manager, DOING)[0]
    held = body.get("Links")
    served = client._references(held.get("ManagerForServers") if isinstance(held, dict) else None, manager)
    if len(served) > 1:
        raise ControllerError("restarting %s: the manager also manages %d other systems, so restarting it would restart"
                              " their controller too" % (redfish_control._shown(manager), len(served) - 1))
    if served and _path(served[0]) != _path(client.endpoint):
        raise ControllerError("restarting %s: the manager does not list this system as the one it manages" % redfish_control._shown(manager))
    return manager, body


def _path(url):
    return posixpath.normpath(unquote(urlsplit(url).path)).lower()


def _reset(client, manager, body):
    """Where the restart goes and the one advertised type it asks for."""
    action = redfish_discovery.reset_action(body, RESET)
    if not action:
        raise ControllerError("restarting %s: the manager advertises no %s action" % (redfish_control._shown(manager), RESET))
    info = None
    if action["actionInfo"] and not isinstance(action["action"].get("ResetType@Redfish.AllowableValues"), list):
        info = client._read(action["actionInfo"], DOING)[0]
    allowed = redfish_discovery.allowed_reset_types(body, info, RESET)
    chosen = next((kind for kind in PREFERRED if kind in (allowed or ())), "")
    if not chosen:
        raise ControllerError("restarting %s: the manager advertises %s, not %s" % (
            redfish_control._shown(manager), ", ".join(allowed) if allowed else "no reset types", " or ".join(PREFERRED)))
    return action["target"], chosen


def _send(client, target, kind):
    """Send the one reset: whether the controller answered it, and a failure for a refusal.

    An answer of 200, 202 or 204 accepts it unless its body is an error that is
    not a success message. No answer is not a refusal: the reset may have arrived,
    so it is not sent again and the observation decides.
    """
    status, body, _headers = client.fetch(target, "POST", {"ResetType": kind}, doing=DOING)
    if status == 0:
        return False
    if status not in ACCEPTED:
        raise redfish_control._failure(DOING, target, status, body)
    problem = _error(body)
    if problem is not None:
        raise redfish_control._failure(DOING, target, status, problem, "the controller reported an error")
    return True


def _error(body):
    """None for an answer that is not an error or only reports success, else the entry that is not."""
    if not isinstance(body, dict) or "error" not in body:
        return None
    error = body["error"]
    infos = error.get("@Message.ExtendedInfo") if isinstance(error, dict) else None
    entries = infos if isinstance(infos, list) and infos else [{}]
    for entry in entries:
        identifier = entry.get("MessageId") if isinstance(entry, dict) else None
        if not isinstance(identifier, str) or not SUCCESS.fullmatch(identifier):
            return {"error": {"@Message.ExtendedInfo": [entry if isinstance(entry, dict) else {}]}}
    return None


def _watch(client, manager, answered):
    """Observe the Manager stop answering, then answer again with the system."""
    def stopped(deadline):
        status = client.fetch(manager, timeout=_left(client, deadline), doing=DOING)[0]
        return status == 0 or status >= 500

    if not _poll(client, redfish_control.RESTART_DOWN_WINDOW, stopped):
        raise ControllerError("restarting %s: the controller %s but was not seen to stop answering within %d s;"
                              " its outcome is unknown and the request is not sent again" % (
                                  redfish_control._shown(manager), "accepted the request" if answered else "gave no answer to it",
                                  redfish_control.RESTART_DOWN_WINDOW))

    def returned(deadline):
        status, body, _headers = client.fetch(manager, timeout=_left(client, deadline), doing=DOING)
        if status != 200 or not isinstance(body, dict):
            return False
        status, system, headers = client.fetch(timeout=_left(client, deadline), doing=DOING)
        if status != 200 or not isinstance(system, dict):
            return False
        client._keep(system, headers)
        return True

    if not _poll(client, redfish_control.RESTART_UP_WINDOW, returned):
        raise ControllerError("restarting %s: the controller stopped answering but did not answer again, nor the system, within %d s" % (
            redfish_control._shown(manager), redfish_control.RESTART_UP_WINDOW))


def _left(client, deadline):
    """The timeout of one probe: its bound, cut to what its window has left."""
    return max(0.001, min(redfish_control.RESTART_PROBE_TIMEOUT, deadline - client.clock()))


def _poll(client, window, reached):
    """Probe until `reached(deadline)` holds, True, or the window has passed, False."""
    deadline = client.clock() + window
    while client.clock() < deadline:
        if reached(deadline):
            return True
        pause = min(redfish_control.RESTART_PROBE_DELAY, deadline - client.clock())
        if pause <= 0:
            break
        client.sleep(pause)
    return False


def _prove(client, uuid, power, uuid_pin, serial_pin):
    """The same machine answers, as the same identity, in the same power."""
    if client.write_proof is not None:
        client.prove_write(*client.write_proof)
    identity = client.identity()
    if identity["UUID"] != uuid:
        raise ControllerError("restarting: the system answers with another UUID once the controller returned, so it is not"
                              " proved to be the machine whose controller was restarted")
    if (uuid_pin or serial_pin) and not machine_identity.pinned(
            {"uuid": identity["UUID"], "serial": identity["SerialNumber"]}, uuid_pin, serial_pin):
        raise ControllerError("restarting: the system answers as another identity than the one recorded once the controller returned")
    after = client.power_state()
    if after != power:
        raise ControllerError("restarting: the host's power changed from %s to %s while the controller restarted" % (power, after or "unknown"))
