"""Emit the cluster-installation capability protocol on the result channel.

This runs on the controller, never a managed host, because the inherited
result and authorization descriptors belong to the invoking Bootwright process.
"""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.adapter_protocol import publishes
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)

# The refusals of a node's pre-boot proof this installation names to its runner
# before the run fails, under the node's position in the frozen request, each
# one the runner reports as the installation's own diagnostic for that node's
# Machine (internal/substrate, preboot.go).
REFUSALS = ("target-unanswered", "hardware-mismatch", "identity-mismatch", "machine-running", "tpm-absent", "firmware-setting-mismatch",
            "firmware-setting-not-applied", "media-missing", "private-delivery", "controller-read", "media-insert", "media-trust-unavailable", "media-eject",
            "node-unreachable", "root-volume-mismatch", "preflight-expired")
CLUSTER_REFUSALS = ("wait-host-error", "wait-budget-spent", "wait-timeout", "wait-stalled", "wait-unclassified",
                    "wait-restore-refused", "media-release-unproved")
VIP_SLOTS = ("api", "api-int", "ingress")
MAX_NODE = 999
MAX_NAMES = 128


def bounded(value, limit=128):
    value = str(value or "").strip()
    if len(value) > limit:
        raise ValueError("bounded value")
    return value


def names(values):
    """One bounded list of node names, which carry no secret."""
    values = list(values or [])
    if len(values) > MAX_NAMES:
        raise ValueError("bounded list")
    return sorted(bounded(value) for value in values)


def placement_of(item):
    """One node's observed placement: its name, label values and taints, with an empty taint value omitted."""
    labels, taints = item.get("labels") or {}, item.get("taints") or []
    if not isinstance(labels, dict) or not isinstance(taints, list) or len(labels) > 64 or len(taints) > 64:
        raise ValueError("bounded placement")
    observed = []
    for taint in taints:
        entry = {"effect": bounded(taint.get("effect")), "key": bounded(taint.get("key"), 317)}
        if taint.get("value"):
            entry["value"] = bounded(taint.get("value"), 63)
        observed.append(entry)
    return {"labels": {bounded(key, 317): str(bounded(value, 63)) for key, value in labels.items()},
            "name": bounded(item.get("name")), "taints": observed}


def evidence(arguments, request_digest, removed):
    """The bounded evidence one completion phase publishes.

    `completed` is the cluster's own report, resolved by the role's state read:
    only a real boolean true counts, so a string or a missing key is an
    installation not yet done rather than one the cluster finished.

    `ownMedia` names the nodes among `media` whose controller presents the
    image this cluster published, as the state read compared it. It carries
    names only, never the address, whose last segment is the unguessable one.

    `restored` records that a wait of this apply put the kept copy back in
    place of the installer's own kubeconfig. Like `completed`, only a real
    boolean true counts, and a removal waits for nothing, so it never restores.

    `booted` records that the work area carries the mark this installation
    writes before it hands any node the image. Only a real boolean false says
    it does not, because an area read as unbooted lets an observation prove
    that nothing was installed.

    `inserted` records that a node may have been handed the image: the area
    holds a record written before an insert, or a mark that does not vouch for
    those records. Only a real boolean false says no node was, for the same
    reason.
    """
    state = arguments.get("state") or {}
    found = {
        "absent": bool(removed),
        "booted": arguments.get("booted") is not False,
        "cluster": bounded(state.get("cluster")),
        "completed": state.get("completed") is True,
        "identity": bounded(arguments.get("identity")),
        "inserted": arguments.get("inserted") is not False,
        "media": names(state.get("media")),
        "missing": names(state.get("missing")),
        "ownMedia": names(state.get("ownMedia")),
        "postcondition": False,
        "powered": names(state.get("powered")),
        "release": bounded(state.get("release")),
        "request": adapter_protocol.request_digest(request_digest),
        "restored": not removed and arguments.get("restored") is True,
    }
    not_probed = names(arguments.get("vips_not_probed"))
    if not_probed:
        found["vipsNotProbed"] = not_probed
    if removed:
        found["postcondition"] = not found["media"]
        return found
    placed = arguments.get("placement") or {}
    observed = sorted((placement_of(item) for item in placed.get("placement") or []), key=lambda item: item["name"])
    if len(observed) > MAX_NAMES:
        raise ValueError("bounded list")
    if observed:
        found["placement"] = observed
    found["postcondition"] = bool(
        found["identity"] and found["cluster"] == found["identity"]
        and found["release"] and found["completed"]
        and not found["missing"] and not found["media"]
        and not names(placed.get("unplaced"))
    )
    return found


def unproved(found, unplaced=()):
    """What a completion proof still lacks, named for a censored message.

    These are field names and node names, never credentials, so naming them is
    safe in a message `no_log` would otherwise censor with the evidence.
    """
    unmet = []
    if not found["identity"]:
        unmet.append("this operation recorded no cluster identity")
    elif found["cluster"] != found["identity"]:
        unmet.append("the cluster answering is not the one this operation installed")
    if not found["release"]:
        unmet.append("the cluster reports no release")
    if not found["completed"]:
        unmet.append("the cluster does not report its installation completed at the declared release")
    if found["missing"]:
        unmet.append("nodes missing: " + ", ".join(found["missing"]))
    if found["media"]:
        unmet.append("media still inserted on: " + ", ".join(found["media"]))
    if unplaced:
        unmet.append("nodes short of their declared labels and taints: " + ", ".join(unplaced))
    return unmet


def refused(arguments):
    """Name a declared cluster, node, or VIP refusal without arbitrary text."""
    reason, node, slot = arguments.get("reason"), arguments.get("node"), arguments.get("slot")
    if reason == "vip-answered":
        if node is None and slot in VIP_SLOTS:
            return "vip-answered-" + slot
        raise ValueError("refused VIP slot")
    if slot is not None:
        raise ValueError("unexpected VIP slot")
    if reason in CLUSTER_REFUSALS and node is None:
        return reason
    if reason not in REFUSALS:
        raise ValueError("refusal reason")
    if isinstance(node, str) and node.isdigit() and node == str(int(node)):
        node = int(node)
    if isinstance(node, bool) or not isinstance(node, int) or not 0 <= node <= MAX_NODE:
        raise ValueError("refused node")
    return "%s-node-%d" % (reason, node)


def preparation(arguments):
    """The before-state an apply records before it marks the work area and
    boots any node: this build's identity, a public digest, and nothing else."""
    identity = bounded(arguments.get("identity"))
    if len(identity) != 64 or not set(identity) <= adapter_protocol.HEX:
        raise ValueError("identity")
    return {"identity": identity}


def completion(arguments):
    """The evidence one completion publishes, or what it names when unmet.

    Its refusal joins whole clauses, each naming nodes, with semicolons.
    """
    removed = bool(arguments.get("removed"))
    found = evidence(arguments, arguments.get("digest"), removed)
    if publishes(found, arguments.get("observed")):
        return found, None
    unplaced = names((arguments.get("placement") or {}).get("unplaced"))
    unmet = ["media still inserted on: " + ", ".join(found["media"])] if removed else unproved(found, unplaced)
    return found, "the installation did not reach its postcondition; %s" % ("; ".join(unmet) or "unknown")


CAPABILITY = adapter_protocol.Capability(
    "installation",
    "the installation capability result could not be published",
    completion,
    detail=True,
    phases=adapter_protocol.PREPARING_PHASES,
    refusals=refused,
    preparation=preparation,
)
PHASES = CAPABILITY.phases


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
