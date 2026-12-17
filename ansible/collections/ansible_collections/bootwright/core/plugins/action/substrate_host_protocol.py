"""Emit the provider host capability protocol on the runner's result channel.

This runs on the controller, never the provider host, because the inherited
result and authorization descriptors belong to the invoking Bootwright process.
"""

from __future__ import annotations

import re
from collections import namedtuple

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.adapter_protocol import publishes, unreached
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)

from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import domain_name

MAX_NETWORKS = 64
MAX_SERVICES = 16
# The observation carries each network's UUID so a definition can be offered
# back to libvirt under the identity it already holds. Evidence stays narrower:
# Go validates exactly the facts below, and rejects any field it does not know.
# `mtu` is observed only for a network whose request declares one, and Go reads
# it to prove the bridge carries its frozen MTU, so it is evidence when present.
OBSERVED_NETWORK = {"answered", "autostart", "bridge", "definition", "managed", "name", "owned", "state", "uuid"}
OPTIONAL_NETWORK = {"mtu"}
OBSERVED_SERVICE = {"enabled", "name", "state"}
MAX_CONNECTIONS = 64
MAX_REFUSED = 64
OBSERVED_CONNECTION = {"active", "answered", "definition", "device", "name", "observedDevice", "observedParent", "owned", "present",
                       "role", "zone"}
CONNECTION_SHAPE = ("drift", "observedVlan")
DRIFT = ("device", "parent", "vlan")
CONNECTION_FLAGS = ("active", "answered", "definition", "owned", "present")
OBSERVED_ROUTING = {"answered", "enabled", "forwarding", "loaded", "name", "owned", "present", "state", "table"}
ROUTING_FLAGS = ("answered", "enabled", "forwarding", "loaded", "owned", "present")
OBSERVED_VLAN_REFUSAL = {"answered", "enabled", "name", "owned", "present", "routes", "state"}
VLAN_REFUSAL_FLAGS = ("answered", "enabled", "owned", "present")


digest = adapter_protocol.request_digest


def network_evidence(entry):
    if set(entry) - OPTIONAL_NETWORK != OBSERVED_NETWORK:
        raise ValueError("network evidence")
    evidence = {
        "answered": bool(entry["answered"]),
        "autostart": bool(entry["autostart"]),
        "bridge": bool(entry["bridge"]),
        "definition": bool(entry["definition"]),
        "managed": bool(entry["managed"]),
        "name": str(entry["name"]),
        "owned": bool(entry["owned"]),
        "state": str(entry["state"]),
    }
    if "mtu" in entry:
        evidence["mtu"] = int(entry["mtu"])
    return evidence


def service_evidence(entry):
    if set(entry) != OBSERVED_SERVICE:
        raise ValueError("service evidence")
    return {
        "enabled": bool(entry["enabled"]),
        "name": str(entry["name"]),
        "state": str(entry["state"]),
    }


def services_of(observation):
    services = observation.get("services") or []
    if len(services) > MAX_SERVICES:
        raise ValueError("service count")
    return [service_evidence(entry) for entry in services]


def networks_of(observation):
    networks = observation.get("networks") or []
    if len(networks) > MAX_NETWORKS:
        raise ValueError("network count")
    return [network_evidence(entry) for entry in networks]


def directory(observation):
    """Whether the pool directory exists, observed by its path.

    Evidence without it proves the directory neither present nor absent, so
    an observation that does not report it is never published.
    """
    value = observation.get("directory")
    if not isinstance(value, bool):
        raise ValueError("directory")
    return value


def realized(entry):
    """Whether a managed network is answered for, owned, active, starts with the host and carries its frozen definition."""
    return entry["answered"] and entry["owned"] and entry["state"] == "active" and entry["autostart"] and entry["definition"]


def pool_realized(evidence):
    """Whether the pool is answered for, active, starts with the host and targets the frozen directory."""
    return evidence["poolAnswered"] and evidence["pool"] == "active" and evidence["poolAutostart"] and evidence["poolOwned"]


def firewall_ready(observation):
    entry = observation.get("firewallReady")
    if not isinstance(entry, dict) or set(entry) != {"name", "answered", "present", "owned", "enabled", "ready", "state"}:
        raise ValueError("firewall readiness evidence")
    if not all(isinstance(entry[key], bool) for key in ("answered", "present", "owned", "enabled", "ready")):
        raise ValueError("firewall readiness flags")
    if not isinstance(entry["name"], str) or not isinstance(entry["state"], str):
        raise ValueError("firewall readiness identity")
    return dict(entry)


def firewall_realized(evidence):
    entry = evidence["firewallReady"]
    # A VLAN leg needs the trusted zone as a managed network does, so either freezes the barrier.
    if not any(network["managed"] for network in evidence["networks"]) and not evidence.get("connections") and not evidence.get("routing", {}).get("present"):
        return entry["answered"] and not entry["present"] and not entry["enabled"]
    return (entry["answered"] and bool(entry["name"]) and entry["present"] and entry["owned"]
            and entry["enabled"] and entry["ready"] and entry["state"] == "active")


def firewall_gone(evidence):
    entry = evidence["firewallReady"]
    return entry["answered"] and not entry["present"] and not entry["enabled"] and not entry["owned"] and not entry["ready"] and entry["state"] == ""


def flagged(entry, keys, flags, what):
    """One observed record with exactly its keys, its flags Boolean and every other value a string."""
    if not isinstance(entry, dict) or set(entry) != keys:
        raise ValueError(what)
    for key in keys:
        if key in flags and not isinstance(entry[key], bool):
            raise ValueError(what)
        if key not in flags and key != "routes" and not isinstance(entry[key], str):
            raise ValueError(what)
    return dict(entry)


def connections_of(observation):
    """The trunk and VLAN leg evidence, each exactly the fields Go validates, and NetworkManager's readiness.

    `connectionsAnswered` is whether every NetworkManager read answered and
    `unfrozenConnections` names each owned connection the request no longer
    freezes; an observation without either is never published.
    """
    connections = observation.get("connections") or []
    if not isinstance(connections, list) or len(connections) > MAX_CONNECTIONS:
        raise ValueError("connection count")
    ready, answered = observation.get("networkManager"), observation.get("connectionsAnswered")
    if not isinstance(ready, bool) or not isinstance(answered, bool):
        raise ValueError("NetworkManager readiness")
    unfrozen = observation.get("unfrozenConnections")
    if not isinstance(unfrozen, list) or len(unfrozen) > MAX_CONNECTIONS or not all(isinstance(name, str) for name in unfrozen):
        raise ValueError("unfrozen connections")
    return {"connections": [connection_evidence(entry) for entry in connections],
            "connectionsAnswered": answered, "networkManager": ready, "unfrozenConnections": list(unfrozen)}


def connection_evidence(entry):
    """One trunk or leg record: its flags, its strings, the sorted shape it drifted in and the VLAN it holds."""
    if not isinstance(entry, dict):
        raise ValueError("connection evidence")
    drift, vlan = entry.get("drift"), entry.get("observedVlan")
    if (not isinstance(drift, list) or not all(isinstance(item, str) and item in DRIFT for item in drift)
            or drift != sorted(set(drift)) or isinstance(vlan, bool) or not isinstance(vlan, int)):
        raise ValueError("connection evidence")
    found = flagged({key: value for key, value in entry.items() if key not in CONNECTION_SHAPE}, OBSERVED_CONNECTION,
                    CONNECTION_FLAGS, "connection evidence")
    return dict(found, drift=list(drift), observedVlan=vlan)


def connection_realized(entry):
    return (entry["answered"] and entry["present"] and entry["owned"] and entry["active"] and entry["definition"] and not entry["drift"]
            and entry["zone"] == "trusted")


def connections_realized(evidence):
    connections = evidence["connections"]
    return (evidence["connectionsAnswered"] and not evidence["unfrozenConnections"] and (not connections or evidence["networkManager"])
            and all(connection_realized(entry) for entry in connections))


def connections_left(evidence):
    return bool(evidence["unfrozenConnections"]) or any(entry["present"] or entry["active"] or entry["owned"] for entry in evidence["connections"])


def carrier_of(observation):
    return {"carrierPolicy": flagged(observation.get("carrierPolicy"),
                                     {"answered", "definition", "name", "owned", "present"},
                                     ("answered", "definition", "owned", "present"), "VLAN carrier policy evidence")}


def carrier_realized(evidence):
    entry = evidence["carrierPolicy"]
    return entry["answered"] and entry["definition"] and (not entry["present"] or entry["owned"])


def routing_of(observation):
    return {"routing": flagged(observation.get("routing"), OBSERVED_ROUTING, ROUTING_FLAGS, "routing evidence")}


def routing_realized(evidence):
    """Whether the frozen table is held by its owned unit, or nothing of the unit is held; Go compares which the request wants."""
    routing = evidence["routing"]
    held = (routing["answered"] and routing["present"] and routing["owned"] and routing["enabled"]
            and routing["state"] == "active" and routing["loaded"])
    return held or (routing["answered"] and not routing_left(evidence))


def forwarding_proved(observation, evidence):
    """Whether IPv4 forwarding is on wherever the frozen table needs it.

    The observation reads the need from the frozen request; the evidence
    carries only what the host reported, which Go compares with the request.
    """
    needed = observation.get("routingForwarding", False)
    if not isinstance(needed, bool):
        raise ValueError("routing forwarding")
    return not needed or evidence["routing"]["forwarding"]


def routing_left(evidence):
    """Whether anything of the routing unit or its table remains; nft names the table only while it lists one."""
    routing = evidence["routing"]
    return bool(routing["present"] or routing["enabled"] or routing["owned"] or routing["loaded"] or routing["state"]
                or routing["table"])


def vlan_unit_left(vlan):
    return bool(vlan["present"] or vlan["enabled"] or vlan["owned"] or vlan["routes"] or vlan["state"])


def vlan_refusal_of(observation):
    entry = flagged(observation.get("vlanRefusal"), OBSERVED_VLAN_REFUSAL, VLAN_REFUSAL_FLAGS, "VLAN refusal evidence")
    routes = entry["routes"]
    if not isinstance(routes, list) or len(routes) > MAX_REFUSED or not all(isinstance(route, str) for route in routes):
        raise ValueError("VLAN refusal evidence")
    entry["routes"] = list(routes)
    return {"vlanRefusal": entry}


def vlan_refusal_realized(evidence):
    """Whether the VLAN refusal unit is wholly held or wholly absent.

    Held is answered, named, present, owned, enabled and active with its routes;
    absent is answered with no file, ownership, enablement, state or route. Go
    compares the name and routes with the frozen request.
    """
    vlan = evidence["vlanRefusal"]
    held = (vlan["answered"] and bool(vlan["name"]) and vlan["present"] and vlan["owned"] and vlan["enabled"]
            and vlan["state"] == "active" and bool(vlan["routes"]))
    return held or (vlan["answered"] and not vlan_unit_left(vlan))


def vlan_refusal_left(evidence):
    return vlan_unit_left(evidence["vlanRefusal"])


# Each resource the host block owns beside the libvirt ones, as a refusal names
# it: how its evidence is read from the observation, whether an apply left it
# realized, whether anything of it is left, and whether it was answered for.
Held = namedtuple("Held", ("name", "read", "realized", "left", "answered"))
HELD = (
    Held("VLAN carrier policy", carrier_of, carrier_realized, lambda evidence: evidence["carrierPolicy"]["present"],
         lambda evidence: evidence["carrierPolicy"]["answered"]),
    Held("connections", connections_of, connections_realized, connections_left,
         lambda evidence: evidence["connectionsAnswered"] and all(entry["answered"] for entry in evidence["connections"])),
    Held("routing table", routing_of, routing_realized, routing_left, lambda evidence: evidence["routing"]["answered"]),
    Held("VLAN refusal", vlan_refusal_of, vlan_refusal_realized, vlan_refusal_left,
         lambda evidence: evidence["vlanRefusal"]["answered"]),
)


def held_evidence(observation):
    evidence = {}
    for held in HELD:
        evidence.update(held.read(observation))
    return evidence


def held_realized(evidence):
    return all(held.realized(evidence) for held in HELD)


def held_gone(evidence):
    return all(held.answered(evidence) and not held.left(evidence) for held in HELD)


def held_unanswered(evidence):
    return [held.name for held in HELD if not held.answered(evidence)]


def held_unproved(evidence):
    return [held.name for held in HELD if not held.realized(evidence)]


def presence(observation, request_digest):
    evidence = {
        "absent": False,
        "directory": directory(observation),
        "firewallReady": firewall_ready(observation),
        "hypervisor": bool(observation.get("hypervisor")),
        "networks": networks_of(observation),
        "pool": str(observation.get("pool", "")),
        "poolAnswered": bool(observation.get("poolAnswered")),
        "poolAutostart": bool(observation.get("poolAutostart")),
        "poolOwned": bool(observation.get("poolOwned")),
        "postcondition": False,
        "request": adapter_protocol.request_digest(request_digest),
        "services": services_of(observation),
        "untouched": bool(observation.get("untouched")),
        "uri": bool(observation.get("uri")),
    }
    evidence.update(held_evidence(observation))
    complete = (evidence["hypervisor"] and evidence["uri"] and pool_realized(evidence) and firewall_realized(evidence)
                and held_realized(evidence) and forwarding_proved(observation, evidence))
    for entry in evidence["services"]:
        complete = complete and entry["state"] == "active" and entry["enabled"]
    for entry in evidence["networks"]:
        complete = complete and entry["bridge"] and (not entry["managed"] or realized(entry))
    evidence["postcondition"] = complete
    return evidence


def still_defined(entry):
    """Whether a managed network the hypervisor still defines remains.

    `managed` echoes the request and is true for every network this context
    owns, before and after removal, so it proves nothing on its own. What the
    hypervisor answers for the name is the only observation of absence.
    """
    return bool(entry["managed"]) and bool(entry["state"] or entry["owned"])


def remaining(observation):
    """What an absence proof still sees, named so the refusal can say so."""
    names = ["pool"] if observation.get("pool") else []
    networks = [network_evidence(entry) for entry in observation.get("networks") or []]
    if any(still_defined(entry) for entry in networks):
        names.append("networks")
    if observation.get("directory"):
        names.append("directory")
    if not firewall_gone({"firewallReady": firewall_ready(observation)}):
        names.append("firewall readiness")
    evidence = held_evidence(observation)
    return names + [held.name for held in HELD if held.left(evidence)]


def unproved(evidence, observation=None):
    """What a presence proof still lacks, named for the same reason."""
    names = []
    if not evidence["hypervisor"]:
        names.append("hypervisor")
    if not evidence["uri"]:
        names.append("uri")
    for entry in evidence["services"]:
        if entry["state"] != "active" or not entry["enabled"]:
            names.append("services")
            break
    if not firewall_realized(evidence):
        names.append("firewall readiness")
    if not pool_realized(evidence):
        names.append("pool")
    for entry in evidence["networks"]:
        if not entry["bridge"] or (entry["managed"] and not realized(entry)):
            names.append("networks")
            break
    names += held_unproved(evidence)
    if "routing table" not in names and not forwarding_proved(observation or {}, evidence):
        names.append("routing table")
    return names


def unanswered(evidence):
    """What the driver that owns it did not answer for, named for a refusal.

    The uri answering proves only that the hypervisor did. A managed network
    and the pool each live in a driver of their own, and one that is silent
    reports them undefined exactly as one that removed them does.
    """
    names = []
    if any(entry["managed"] and not entry["answered"] for entry in evidence["networks"]):
        names.append("networks")
    if not evidence["poolAnswered"]:
        names.append("pool")
    return names + held_unanswered(evidence)


def gone(evidence):
    """Whether the evidence proves every owned network, the pool and its directory gone.

    A connection that does not answer reports no network and no pool either,
    and neither does a driver that did not answer for one, so only a network
    and a pool their own driver answered for are proved absent.
    """
    return (
        evidence["uri"] is True
        and not unanswered(evidence)
        and evidence["pool"] == ""
        and not any(still_defined(entry) for entry in evidence["networks"])
        and evidence["directory"] is False
        and firewall_gone(evidence)
        and held_gone(evidence)
    )


def absence(observation, request_digest):
    """Removal evidence carrying what was observed, proved only by gone()."""
    evidence = {
        "absent": True,
        "directory": directory(observation),
        "firewallReady": firewall_ready(observation),
        "hypervisor": bool(observation.get("hypervisor")),
        "networks": networks_of(observation),
        "pool": str(observation.get("pool", "")),
        "poolAnswered": bool(observation.get("poolAnswered")),
        "poolAutostart": bool(observation.get("poolAutostart")),
        "poolOwned": bool(observation.get("poolOwned")),
        "postcondition": False,
        "request": adapter_protocol.request_digest(request_digest),
        "services": services_of(observation),
        "untouched": bool(observation.get("untouched")),
        "uri": bool(observation.get("uri")),
    }
    evidence.update(held_evidence(observation))
    evidence["postcondition"] = gone(evidence)
    return evidence


FOREIGN = "domain "
OWN = "Machine "


def foreign_guests(entry, machines):
    """One owned network or trunk as a quiescence probe reads it: its name,
    whether the hypervisor answered for its guests, and the domains this
    removal does not probe itself. A domain marked as one of this context's
    Machines is excluded only when `machines`, the Machines the removal
    removes, names it; a leaked or retired Machine's domain is foreign. At most
    MAX_CONNECTIONS are listed and `more` says that others were left out."""
    guests = entry.get("guests") or []
    if not isinstance(guests, list) or not all(isinstance(guest, str) for guest in guests):
        raise ValueError("guest listing")
    foreign = sorted([guest[len(FOREIGN):] for guest in guests if guest.startswith(FOREIGN)]
                     + [guest for guest in guests if guest.startswith(OWN) and guest[len(OWN):] not in machines])
    return {
        "foreign": foreign[:MAX_CONNECTIONS],
        "guestsAnswered": bool(entry.get("guestsAnswered")),
        "more": len(foreign) > MAX_CONNECTIONS,
        "name": str(entry.get("name", "")),
    }


def quiescence(observation, request_digest, machines):
    """The probe form a quiescence read publishes instead of the evidence.

    It is never recorded: the engine decodes it only to decide whether a
    domain the removal does not probe is plugged into a network or trunk the
    host owns, before a removal registers. The evidence form keeps the guest
    listings out (B1291). `machines` is the comma-separated list of the
    Machines the removal removes.
    """
    if not isinstance(machines, str):
        raise ValueError("machine list")
    removed = {machine for machine in machines.split(",") if machine}
    networks = observation.get("networkGuests") or []
    trunks = [entry for entry in observation.get("trunks") or [] if entry.get("present")]
    if len(networks) > MAX_NETWORKS or len(trunks) > MAX_CONNECTIONS:
        raise ValueError("guest listing")
    return {
        "networkGuests": [foreign_guests(entry, removed) for entry in networks],
        "postcondition": False,
        "request": adapter_protocol.request_digest(request_digest),
        "trunks": [foreign_guests(entry, removed) for entry in trunks],
    }


def completion(arguments):
    """The evidence one completion publishes, and what it names when unmet.

    A removal publishes the absence form. An observation publishes it exactly
    when everything is gone and the presence form otherwise, so what is still
    there reaches the engine; asking an observation for a removal's form is a
    malformed call.
    """
    request_digest = arguments.get("digest")
    observation = arguments.get("observation") or {}
    if arguments.get("removed"):
        if arguments.get("observed"):
            raise ValueError("an observation proves no removal")
        evidence = absence(observation, request_digest)
        prior = arguments.get("prior_forwarding") or ""
        if prior not in ("", "0", "1"):
            raise ValueError("prior forwarding")
        if prior:
            evidence["priorForwarding"] = prior
        if not evidence["uri"]:
            return evidence, ["networks", "pool"], "the hypervisor did not answer for"
        if unanswered(evidence):
            return evidence, unanswered(evidence), "the libvirt driver that owns it did not answer for"
        return evidence, remaining(observation), "still present"
    if arguments.get("quiescence"):
        if not arguments.get("observed"):
            raise ValueError("only an observation probes quiescence")
        return quiescence(observation, request_digest, arguments.get("machines", "")), [], "not proved"
    if arguments.get("observed"):
        evidence = absence(observation, request_digest)
        if evidence["postcondition"]:
            return evidence, [], "still present"
    evidence = presence(observation, request_digest)
    return evidence, unproved(evidence, observation), "not proved"


def concluded(arguments):
    """The evidence one completion publishes, or the refusal naming what is unmet."""
    if "network" in arguments:
        answer = arguments["network"]
        keys = ("answered", "absent", "owned", "postcondition", "system")
        if (not isinstance(answer, dict) or set(answer) != set(keys)
                or any(not isinstance(answer[k], bool) for k in keys[:-1])
                or not isinstance(answer["system"], str) or len(answer["system"]) > 36):
            raise ValueError("network evidence")
        return dict(answer, request=digest(arguments.get("digest"))), None
    evidence, unmet, verb = completion(arguments)
    if publishes(evidence, arguments.get("observed")):
        return evidence, None
    return evidence, unreached("the provider host", verb, unmet)


def shadowed(arguments):
    """Each broader host route a managed network takes over, as a warning.

    Only an apply reports them: the apply admits such a route and says so, and
    a removal or observation has nothing to warn of.
    """
    if arguments.get("removed") or arguments.get("observed"):
        return []
    shadows = arguments.get("shadows")
    if not isinstance(shadows, list):
        return []
    return [{"code": "providers.network-shadowed", "message": shadow} for shadow in shadows if isinstance(shadow, str)]


REFUSALS = ("tooling-not-installed", "network-guests-running", "trunk-guests-running", "trunk-plugged", "guests-unanswered",
            "host-packages-busy")
DETAIL_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}\Z")


def guests_detail(arguments):
    """Transfer only bounded names from the provider's native attachment check."""
    kind, resource = arguments.get("resource_kind"), arguments.get("resource")
    pieces = []
    if kind in ("network", "trunk", "holder") and isinstance(resource, str) and DETAIL_NAME.fullmatch(resource):
        pieces.append(kind + "." + resource)
    omitted = False
    for guest in arguments.get("guests") or []:
        if not isinstance(guest, str):
            omitted = True
            continue
        owner, _separator, name = guest.partition(" ")
        if not DETAIL_NAME.fullmatch(name) or owner not in ("Machine", "domain"):
            omitted = True
            continue
        if owner == "Machine":
            context = arguments.get("context", "")
            if not isinstance(context, str) or not DETAIL_NAME.fullmatch(context):
                omitted = True
                continue
            row = "m." + domain_name(context, name)
        else:
            row = "d." + name
        if len(":".join((*pieces, row))) > adapter_protocol.MAX_DETAIL - len(":more"):
            omitted = True
            break
        pieces.append(row)
    if omitted:
        pieces.append("more")
    return ":".join(pieces)


CAPABILITY = adapter_protocol.Capability(
    "provider host",
    "the provider host capability result could not be published",
    concluded,
    phases=adapter_protocol.REFUSING_PHASES,
    refusals=REFUSALS,
    detail=True,
    warnings=shadowed,
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        arguments = dict(self._task.args)
        if arguments.get("phase") == "refused" and arguments.get("reason") not in CAPABILITY.refusals:
            return {"failed": True, "msg": "unsupported provider host protocol phase"}
        if arguments.get("phase") == "refused" and arguments.get("resource_kind"):
            arguments["detail"] = guests_detail(arguments)
        return adapter_protocol.publish(arguments, CAPABILITY, emit)
