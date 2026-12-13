"""Restart one machine's management controller and prove it by observation.

The controller is found from the system's own `Links.ManagedBy`, which must
name exactly one Manager, and that Manager must manage no other system: a
controller shared by several servers would restart for all of them. A Manager
that lists no system must be one the service's own Systems collection shows is
alone. The reset type is chosen from what the Manager advertises,
GracefulRestart and otherwise ForceRestart, and nothing else is ever
substituted; the reset's target must lie under the Manager. The request is sent
once, after the recorded identity is held and after a powered-on host is shown
to be reading no virtual media. A reset that may have arrived is never sent
twice, and the answer to it is not the evidence: a Manager answering 200 with
an error-shaped body whose message identifiers are all `Base.*.Success` has
accepted the request, and any other error is a refusal.

The restart is proved by watching the Manager stay unreachable for
RESTART_DOWN_PROBES probes in a row spanning RESTART_DOWN_SPAN seconds, the loss
beginning within RESTART_DOWN_WINDOW seconds, then answer again, with a system
that reports its power and UUID, within RESTART_UP_WINDOW, with a new
`LastResetTime` when it reported one before, and then the system must report
the same UUID, the recorded identity and the power it reported before. One
lapse of the Manager is not a restart, and a certificate the declared trust
refuses is not an answer. A controller never seen to stay unreachable accepted a
request whose outcome is unknown. A restart of the controller does not change
the host's power, so a power that differs afterwards is a failure.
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
    identity = client.identity()
    uuid = identity["UUID"]
    if (uuid_pin or serial_pin) and not machine_identity.pinned(
            {"uuid": uuid, "serial": identity["SerialNumber"]}, uuid_pin, serial_pin):
        raise ControllerError("restarting: the system answers as another identity than the one recorded, so no restart was sent")
    manager, body = _manager(client)
    target, kind = _reset(client, manager, body)
    _idle(client, uuid)
    answered = _send(client, target, kind)
    _watch(client, manager, answered, _reported(body))
    _prove(client, uuid, power, uuid_pin, serial_pin)
    return True


def _reported(body):
    """The LastResetTime a Manager reports, or the empty string."""
    stamp = body.get("LastResetTime")
    return stamp if isinstance(stamp, str) else ""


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
    if not served:
        _alone(client, manager)
    return manager, body


def _alone(client, manager):
    """Refuse unless the service's own Systems collection shows this system is its only one."""
    root = client._read(client._own("/redfish/v1/", DOING), DOING)[0]
    link = root.get("Systems")
    reference = link.get("@odata.id") if isinstance(link, dict) else None
    if not isinstance(reference, str) or not reference:
        raise ControllerError("restarting %s: the manager does not list the systems it manages and the service names no Systems"
                              " collection, so it is not shown to manage only this one" % redfish_control._shown(manager))
    collection = client._read(client._own(reference, DOING), DOING)[0]
    listed = redfish_discovery.complete_members(collection, 1)
    if listed is not None and len(collection["Members"]) == 1 and not any(
            _path(member) == _path(client.endpoint) for member in client._references(collection["Members"], reference)):
        raise ControllerError("restarting %s: the service's one system is not this one, so the manager is not shown to manage it" % (
            redfish_control._shown(manager)))
    if listed is None or len(collection["Members"]) != 1:
        members = collection.get("Members")
        counted = ("the service has %d systems" % len(members)) if isinstance(members, list) and "Members@odata.nextLink" not in collection \
            else "the service's systems are not listed in full"
        raise ControllerError("restarting %s: the manager does not list the systems it manages and %s, so restarting it may restart"
                              " another system's controller too" % (redfish_control._shown(manager), counted))


def _path(url):
    return posixpath.normpath(unquote(urlsplit(url).path)).lower()


def _reset(client, manager, body):
    """Where the restart goes, under the Manager, and the one advertised type it asks for."""
    action = redfish_discovery.reset_action(body, RESET)
    if not action:
        raise ControllerError("restarting %s: the manager advertises no %s action" % (redfish_control._shown(manager), RESET))
    target = client._own(action["target"], DOING)
    if _path(target) != _path(manager) and not _path(target).startswith(_path(manager) + "/"):
        raise ControllerError("restarting %s: the manager's reset names %s, which is not under the manager" % (
            redfish_control._shown(manager), redfish_control._shown(target)))
    info = None
    if action["actionInfo"] and not isinstance(action["action"].get("ResetType@Redfish.AllowableValues"), list):
        info = client._read(action["actionInfo"], DOING)[0]
    allowed = redfish_discovery.allowed_reset_types(body, info, RESET)
    chosen = next((kind for kind in PREFERRED if kind in (allowed or ())), "")
    if not chosen:
        raise ControllerError("restarting %s: the manager advertises %s, not %s" % (
            redfish_control._shown(manager), ", ".join(allowed) if allowed else "no reset types", " or ".join(PREFERRED)))
    return target, chosen


def _idle(client, uuid):
    """Refuse, before anything is sent, a system that now answers as another, or a host
    not proved off while its virtual-media device presents media."""
    system = client._read(doing=DOING)[0]
    if system.get("UUID") != uuid:
        raise ControllerError("restarting: the system answered as another UUID just before the restart, so no restart was sent")
    if redfish_control._power(system) == "Off":
        return
    if client.media_state()[0]:
        raise ControllerError("restarting: the host is powered on and its virtual-media device presents media, so no restart was sent:"
                              " the host may be reading it")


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


def _watch(client, manager, answered, before):
    """Observe the Manager stay unreachable, then answer again with the system."""
    if not _down(client, manager):
        raise ControllerError("restarting %s: the controller %s but was not seen to stop answering for %d s within %d s;"
                              " its outcome is unknown and the request is not sent again" % (
                                  redfish_control._shown(manager), "accepted the request" if answered else "gave no answer to it",
                                  redfish_control.RESTART_DOWN_SPAN, redfish_control.RESTART_DOWN_WINDOW))
    state = {"unchanged": False}

    def returned(deadline):
        body = _probe(client, manager, deadline)
        if body is None:
            return False
        stamp = _reported(body)
        state["unchanged"] = bool(before) and (not stamp or stamp == before)
        if state["unchanged"]:
            return False
        system = _probe(client, "", deadline)
        if system is None or redfish_control._power(system) == "" or not isinstance(system.get("UUID"), str) or not system["UUID"]:
            return False
        return True

    if not _poll(client, redfish_control.RESTART_UP_WINDOW, returned):
        if state["unchanged"]:
            raise ControllerError("restarting %s: the controller answered again but did not report a LastResetTime different from the"
                                  " one it reported before the restart" % redfish_control._shown(manager))
        raise ControllerError("restarting %s: the controller stopped answering but did not answer again, nor the system, within %d s" % (
            redfish_control._shown(manager), redfish_control.RESTART_UP_WINDOW))


def _probe(client, reference, deadline):
    """The object a resource answers with 200, kept when it is the system, or None."""
    try:
        status, body, headers = client.fetch(reference, timeout=_left(client, deadline), doing=DOING)
    except redfish_control.UnverifiedCertificate:
        return None
    if status != 200 or not isinstance(body, dict):
        return None
    if not reference:
        client._keep(body, headers)
    return body


def _down(client, manager):
    """Whether the Manager stayed unreachable for RESTART_DOWN_PROBES probes in a row over RESTART_DOWN_SPAN seconds.

    The loss must begin within RESTART_DOWN_WINDOW; once begun, it is confirmed
    for up to the span beyond the window, and any answer begins the count again.
    """
    start = client.clock()
    deadline = start + redfish_control.RESTART_DOWN_WINDOW + redfish_control.RESTART_DOWN_SPAN
    first, count = None, 0
    while client.clock() < deadline and (first is not None or client.clock() < start + redfish_control.RESTART_DOWN_WINDOW):
        if _unreachable(client, manager, deadline):
            now = client.clock()
            first = now if first is None else first
            count += 1
            if count >= redfish_control.RESTART_DOWN_PROBES and now - first >= redfish_control.RESTART_DOWN_SPAN:
                return True
        else:
            first, count = None, 0
        pause = min(redfish_control.RESTART_PROBE_DELAY, deadline - client.clock())
        if pause <= 0:
            break
        client.sleep(pause)
    return False


def _unreachable(client, manager, deadline):
    """Whether one probe of the Manager got no answer: a lost connection, a timeout, a certificate refused or a 5xx."""
    try:
        status = client.fetch(manager, timeout=_left(client, deadline), doing=DOING)[0]
    except redfish_control.UnverifiedCertificate:
        return True
    return status == 0 or status >= 500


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
    else:
        client._read(doing=DOING)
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
