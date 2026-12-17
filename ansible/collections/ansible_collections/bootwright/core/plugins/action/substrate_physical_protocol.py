"""Emit the physical machine protocol on the runner's result channel.

This runs on the controller, because the inherited result descriptor belongs to
the invoking Bootwright process. What it publishes is a proof rather than a
report: the controller answered as the exact machine the declaration names, and
its complete hardware inventory contained every address that declaration
requires. An inventory that could not be read in full proves nothing and is
never completed into one that was.
"""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol, machine_identity
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)
from ansible_collections.bootwright.core.plugins.module_utils.machine_identity import ADDRESS_LIMIT, IDENTITY_LIMIT, MAX_ADDRESSES, bounded
from ansible_collections.bootwright.core.plugins.module_utils.redfish_root_disk import CONTRADICTING, DEFERRABLE, UNIDENTIFIED

POWER_STATES = ("", "On", "Off")
NAME_LIMIT = 64
MAX_NAMED_FAILURES = 8


class UnprovableIdentity(ValueError):
    """A reported UUID or serial the evidence may not carry, named by its field
    and its BMC and never by its value."""


def identity(value, field, endpoint):
    """A reported UUID or serial as a proof records it and a pin later carries it.

    It is what a management controller reported, trimmed of surrounding space,
    and every later comparison and refusal repeats it, so a value longer than
    the bound or holding any character that is not printable is refused.
    """
    value = str(value or "").strip()
    if len(value) > IDENTITY_LIMIT:
        raise UnprovableIdentity("the management controller at %s reported a %s longer than %d characters"
                                 % (endpoint, field, IDENTITY_LIMIT))
    if not value.isprintable():
        raise UnprovableIdentity("the management controller at %s reported a %s holding a character that is not "
                                 "printable" % (endpoint, field))
    return value


def fixed_evidence(observation):
    """Only the bounded fixed-drive vocabulary may cross to the controller."""
    values = observation["fixedEvidence"]
    allowed = {"state-pending": DEFERRABLE + UNIDENTIFIED, "fixed": DEFERRABLE + CONTRADICTING,
               "state": ("identity-unproved",)}.get(observation["diskIssue"], ())
    if (observation["diskIssue"] not in ("state-pending", "fixed", "state") or not isinstance(values, list) or not values
            or len(values) > len(allowed) or len(set(values)) != len(values)
            or any(value not in allowed for value in values)):
        raise ValueError("invalid fixed evidence")
    return values


def unidentified(observation):
    """The count of cold drives without identity, carried only with its reason."""
    count = observation.get("unidentified", 0)
    named = observation.get("diskIssue") == "state-pending" and any(
        value in UNIDENTIFIED for value in observation.get("fixedEvidence") or [])
    # Exact integer types reject bool. pylint: disable=unidiomatic-typecheck
    if type(count) is not int or not 0 <= count <= 256 or bool(count) != named:
        raise ValueError("invalid unidentified drives")
    return count


def presence(arguments, request_digest):
    observation = arguments.get("observation") or {}
    addresses = observation.get("addresses") or []
    if not isinstance(addresses, list) or len(addresses) > MAX_ADDRESSES:
        raise ValueError("addresses")
    power = observation.get("power")
    if power not in POWER_STATES:
        raise ValueError("power state")
    # A refusal of the reported identity names this controller, so a
    # publication that lost it publishes nothing rather than name none.
    endpoint = str(arguments.get("endpoint") or "")
    if not endpoint.strip():
        raise ValueError("endpoint")
    uuid = identity(observation.get("uuid"), "UUID", endpoint)
    serial = identity(observation.get("serial"), "SerialNumber", endpoint)
    evidence = {
        "absent": False,
        "addresses": sorted({bounded(address, ADDRESS_LIMIT) for address in addresses}),
        "manufacturer": bounded(observation.get("manufacturer")),
        "model": bounded(observation.get("model")),
        "postcondition": False,
        "power": str(power),
        "request": adapter_protocol.request_digest(request_digest),
        "serial": serial,
        "uuid": uuid,
    }
    if "diskIssue" in observation:
        if observation["diskIssue"] == "state-pending":
            evidence["diskProof"] = adapter_protocol.request_digest(observation.get("diskProof"))
            if "drives" not in observation:
                raise ValueError("missing cold inventory")
        elif "drives" in observation or observation["diskIssue"] not in (
            "fixed", "available", "identity", "storage", "empty", "volume", "naa",
            "storage-link", "drives", "state", "drive-health", "drive-type", "incomplete", "volume-health", "members",
        ):
            raise ValueError("invalid disk issue")
        evidence["diskIssue"] = observation["diskIssue"]
        if "driveStatus" in observation:
            evidence["driveStatus"] = observation["driveStatus"]
        if "fixedEvidence" in observation:
            evidence["fixedEvidence"] = fixed_evidence(observation)
        if unidentified(observation):
            evidence["unidentified"] = observation["unidentified"]
    elif "fixedEvidence" in observation or "unidentified" in observation:
        raise ValueError("fixed evidence without a disk issue")
    if "drives" in observation:
        drives = observation["drives"]
        if not isinstance(drives, list) or len(drives) > 256:
            raise ValueError("invalid disk inventory")
        evidence["drives"] = drives
    if "rootVolume" in observation:
        evidence["rootVolume"] = observation["rootVolume"]
    # The declared-set rule is the one machine power and the pre-boot target
    # proof refuse a wrong target from (module_utils/machine_identity.py).
    evidence["postcondition"] = bool(
        machine_identity.declared(observation, arguments.get("expected") or [])
        and evidence["power"]
    )
    return evidence


def _printable(text, limit):
    """Text with every character that is not printable removed, cut to a bound."""
    return "".join(character for character in str(text) if character.isprintable())[:limit]


def _declared_names(arguments):
    """Each declared address mapped to its declared NIC name, in declared order."""
    names = {}
    for interface in arguments.get("declared") or []:
        if not isinstance(interface, dict):
            raise ValueError("declared interface")
        address = bounded(interface.get("macAddress"), NAME_LIMIT)
        name = bounded(interface.get("name"), NAME_LIMIT)
        if address and address not in names:
            names[address] = name
    return names


def _inventory(failures):
    shown = [_printable(failure, NAME_LIMIT) for failure in failures[:MAX_NAMED_FAILURES]]
    more = len(failures) - len(shown)
    return "a complete hardware inventory (%s%s)" % (
        "; ".join(shown), (", and %d more" % more) if more > 0 else "")


def _missing(missing, names):
    ordered = [address for address in names if address in missing]
    ordered += sorted(address for address in missing if address not in names)
    return [("declared NIC %s (%s)" % (names[address], address)) if names.get(address)
            else ("declared address %s" % address) for address in ordered]


def unproved(evidence, arguments):
    """What a proof still lacks, named so the refusal can say so.

    These are field names, the desired state's own NIC names and addresses, and
    the positions of members that proved nothing, never a value the controller
    reported, so naming them is safe in the message the attempt's retained
    output carries.
    """
    observation = arguments.get("observation") or {}
    names = []
    failures = observation.get("failures") or []
    if failures:
        names.append(_inventory(list(failures)))
    expected = {bounded(address, ADDRESS_LIMIT) for address in (arguments.get("expected") or [])}
    if not expected:
        names.append("any declared hardware address")
    else:
        names.extend(_missing(expected - set(evidence["addresses"]), _declared_names(arguments)))
        undeclared = len(set(evidence["addresses"]) - expected)
        if undeclared:
            names.append("an inventory free of addresses the Machine does not declare (%d reported)" % undeclared)
    if not evidence["power"]:
        names.append("a power state")
    if not evidence["uuid"] and not evidence["serial"]:
        names.append("a system identity")
    return names


def absence(request_digest):
    """A removal that retains the machine reports nothing about it.

    There is no absence to observe, because this block created nothing on the
    machine. What it proves is that it took only its claim back.
    """
    return {
        "absent": True,
        "addresses": [],
        "manufacturer": "",
        "model": "",
        "postcondition": True,
        "power": "",
        "request": adapter_protocol.request_digest(request_digest),
        "serial": "",
        "uuid": "",
    }


def completion(arguments):
    """The evidence one completion publishes, or what it names when unmet.

    A release publishes its claim taken back. A proof publishes only when it
    holds: an observation is no exception, because a machine not proved to be
    the declared one is never reported as it.
    """
    request_digest = arguments.get("digest")
    if arguments.get("released"):
        return absence(request_digest), None
    evidence = presence(arguments, request_digest)
    if evidence["postcondition"]:
        return evidence, None
    return evidence, ("the machine was not proved to be the one this Machine declares; missing: %s"
                      % (", ".join(unproved(evidence, arguments)) or "unknown"))


CAPABILITY = adapter_protocol.Capability(
    "physical machine",
    "the physical machine result could not be published",
    completion,
    phases=adapter_protocol.REFUSING_PHASES,
    passthrough=(UnprovableIdentity,),
    refusals=("target-unanswered", "adapter-transport", "hardware-identity-mismatch"),
    transport_refusals=("target-unanswered", "adapter-transport"),
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        arguments = self._task.args
        # Only a complete inventory can prove a mismatch. Keep incomplete
        # reads unknown and never publish the controller's addresses.
        observation = arguments.get("observation")
        if arguments.get("phase") == "completed" and isinstance(observation, dict) and observation.get("failures") == []:
            reported = machine_identity.addresses(observation.get("addresses"))
            expected = machine_identity.addresses(arguments.get("expected"))
            if expected and reported is not None and reported != expected:
                arguments = {"phase": "refused", "reason": "hardware-identity-mismatch"}
        return adapter_protocol.publish(arguments, CAPABILITY, emit)
