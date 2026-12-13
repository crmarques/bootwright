"""Emit the KubeVirt provider and machine protocol on the runner's result channel.

This runs on the controller, because the inherited result descriptor belongs to
the invoking Bootwright process. A completion publishes exactly the fields the
Go capability decodes, each bounded, and only what the observation proved: a
mutation's evidence publishes only when its postcondition holds, while an
observation reports what it found, partial and unanswered included.
"""

from __future__ import annotations

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit
from ansible_collections.bootwright.core.plugins.module_utils.host_text import host_text
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_causes import HOST_CAUSES

MAX_ITEMS = 64
MAX_TEXT = 256
CNI_TYPES = ("bridge", "cnv-bridge", "ovn-k8s-cni-overlay", "other")
TOPOLOGIES = ("localnet", "layer2", "layer3", "other")
MAC_POOL = ("unknown", "inside", "outside")
ACCESS_MODES = ("ReadWriteOnce", "ReadWriteMany", "ReadOnlyMany", "ReadWriteOncePod")
VOLUME_MODES = ("Filesystem", "Block")
INSTANCE_PHASES = ("Pending", "Scheduling", "Scheduled", "Running", "Succeeded", "Failed", "Unknown")
BASES = ("created", "uid-matched", "mark-recovered", "owner-referenced", "observed")
KINDS = ("VirtualMachine", "DataVolume", "PersistentVolumeClaim")
# ROOT_MARK is the mark a kept machine's blanked root disk carries: the staged destroy and the step whose removal blanked it.
ROOT_MARK = re.compile(r"op-[0-9a-f]{32}/[a-z0-9](?:[a-z0-9-]{0,251}[a-z0-9])?\Z")


def text(value, limit=MAX_TEXT):
    value = "" if value is None else value
    if not isinstance(value, str) or len(value) > limit or not value.isprintable():
        raise ValueError("bounded text")
    return value


def choice(value, values, empty=False):
    if value is None and empty:
        value = ""
    if value not in values and not (empty and value == ""):
        raise ValueError("closed value")
    return value


def failure(value):
    if not isinstance(value, dict) or set(value) - {"cause", "detail"}:
        raise ValueError("host failure")
    return {"cause": choice(value.get("cause"), HOST_CAUSES), "detail": host_text(value.get("detail"))}


def items(values, shape):
    if not isinstance(values, list) or len(values) > MAX_ITEMS:
        raise ValueError("bounded list")
    return [shape(value) for value in values]


def count(value, limit=1 << 20):
    if not isinstance(value, int) or isinstance(value, bool) or not 0 <= value <= limit:
        raise ValueError("bounded count")
    return value


def network(value):
    published = {"attachment": text(value["attachment"], 63), "cniType": choice(value.get("cniType"), CNI_TYPES, True), "present": bool(value["present"])}
    if "topology" in value:
        published["topology"] = choice(value["topology"], TOPOLOGIES, True)
    if "mtu" in value:
        published["mtu"] = count(value["mtu"])
    if "macSpoofCheck" in value:
        if not isinstance(value["macSpoofCheck"], bool):
            raise ValueError("bounded flag")
        published["macSpoofCheck"] = value["macSpoofCheck"]
    return published


def snapshot(value):
    return {
        "clusterUID": text(value["clusterUID"], 63), "driver": text(value["driver"], 253),
        "namespace": text(value["namespace"], 63), "restoreBytes": count(value["restoreBytes"], (1 << 63) - 1),
        "snapshotContentUID": text(value["snapshotContentUID"], 63), "snapshotName": text(value["snapshotName"], 253),
        "snapshotUID": text(value["snapshotUID"], 63), "volumeSnapshot": text(value["volumeSnapshot"], 253),
        "volumeSnapshotContent": text(value["volumeSnapshotContent"], 253),
        "volumeSnapshotContentUID": text(value["volumeSnapshotContentUID"], 63), "volumeSnapshotUID": text(value["volumeSnapshotUID"], 63),
    }


def host(observation, digest):
    evidence = {
        "absent": bool(observation.get("absent")),
        "failures": items(observation.get("failures") or [], failure),
        "kubeSystemUID": text(observation.get("kubeSystemUID")),
        "namespaceUID": text(observation.get("namespaceUID")),
        "macPool": choice(observation.get("macPool") or "unknown", MAC_POOL),
        "networks": items(observation.get("networks") or [], network),
        "postcondition": bool(observation.get("postcondition")),
        "readWriteMany": bool(observation.get("readWriteMany")),
        "request": adapter_protocol.request_digest(digest),
        "rootAccessModes": items(observation.get("rootAccessModes") or [], lambda value: choice(value, ACCESS_MODES)),
        "rootVolumeMode": choice(observation.get("rootVolumeMode"), VOLUME_MODES, True),
        "schedulableNodes": count(observation.get("schedulableNodes", 0)),
        "server": text(observation.get("server")),
        "storageClass": text(observation.get("storageClass"), 253),
        "uploadProxy": host_text(observation.get("uploadProxy")),
        "version": host_text(observation.get("version")),
    }
    if observation.get("templateSnapshots"):
        evidence["templateSnapshots"] = items(observation["templateSnapshots"], snapshot)
    return evidence


def machine(observation, digest):
    evidence = {
        "absent": bool(observation.get("absent")),
        "answered": bool(observation.get("answered")),
        "foreign": bool(observation.get("foreign")),
        "instance": choice(observation.get("instance"), INSTANCE_PHASES, True),
        "kubeSystemUID": text(observation.get("kubeSystemUID")),
        "owned": bool(observation.get("owned")),
        "postcondition": bool(observation.get("postcondition")),
        "receipts": items(observation.get("receipts") or [], lambda value: {
            "basis": choice(value["basis"], BASES), "kind": choice(value["kind"], KINDS),
            "name": text(value["name"], 253), "uid": text(value["uid"], 128)}),
        "request": adapter_protocol.request_digest(digest),
        "server": text(observation.get("server")),
        "virtualMachine": text(observation.get("virtualMachine"), 63),
        "volumes": items(observation.get("volumes") or [], lambda value: {
            "kind": choice(value["kind"], KINDS), "name": text(value["name"], 253), "present": bool(value["present"]), "uid": text(value.get("uid"))}),
    }
    if observation.get("templateSnapshot"):
        evidence["templateSnapshot"] = snapshot(observation["templateSnapshot"])
    return evidence


def lend(observation, digest):
    seconds = observation.get("expirationSeconds")
    if not isinstance(seconds, int) or isinstance(seconds, bool) or not 0 <= seconds <= 1 << 31:
        raise ValueError("bounded lifetime")
    return {
        "expirationSeconds": seconds,
        "postcondition": bool(observation.get("postcondition")),
        "request": adapter_protocol.request_digest(digest),
        "secret": text(observation.get("secret"), 253),
        "server": text(observation.get("server")),
        "version": "substrate-access-kubevirt-evidence-v1",
    }


def root_reset(arguments):
    """The evidence of a root disk's reset or its reading, and whether it is blank under this mark.

    Only the VirtualMachine's identity and power, its root DataVolume and the
    mark it carries are published; a reset proves its postcondition only for
    this context's own VirtualMachine, stopped, whose blank root carries this mark.
    """
    expected = arguments.get("root_reset")
    if not isinstance(expected, str) or not ROOT_MARK.fullmatch(expected):
        raise ValueError("root reset mark")
    observed = arguments.get("observation") or {}
    root, mark = observed.get("root") or {}, text(observed.get("rootReset"))
    if mark and not ROOT_MARK.fullmatch(mark):
        raise ValueError("root reset mark")
    evidence = {
        "answered": observed.get("answered") is True, "instance": choice(observed.get("instance"), INSTANCE_PHASES, True),
        "kubeSystemUID": text(observed.get("kubeSystemUID")), "owned": observed.get("owned") is True, "postcondition": False,
        "request": adapter_protocol.request_digest(arguments.get("digest")),
        "root": {"blank": root.get("blank") is True, "name": text(root.get("name"), 253), "phase": host_text(root.get("phase")),
                 "present": root.get("present") is True, "storage": host_text(root.get("storage")),
                 "storageClass": text(root.get("storageClass"), 253), "uid": text(root.get("uid"), 128),
                 "volume": text(root.get("volume"), 253)},
        "rootReset": mark, "virtualMachine": text(observed.get("virtualMachine"), 128),
    }
    evidence["postcondition"] = (observed.get("postcondition") is True and evidence["answered"] and evidence["owned"] and mark == expected
                                 and evidence["root"]["present"] and evidence["root"]["blank"] and bool(evidence["root"]["volume"]))
    if adapter_protocol.publishes(evidence, arguments.get("observed")):
        return evidence, None
    return evidence, adapter_protocol.unreached("the root disk", "not proved blank under", ["rootReset"])


def completion(arguments):
    if arguments.get("subject") == "root-reset":
        return root_reset(arguments)
    if arguments.get("subject") in ("lend", "revoke"):
        evidence = lend(arguments.get("observation") or {}, arguments.get("digest"))
        if evidence["postcondition"]:
            return evidence, None
        return evidence, "the KubeVirt host access was not %s" % ("lent" if arguments["subject"] == "lend" else "revoked")
    if arguments.get("subject") == "host" and arguments.get("released"):
        return host({"absent": True, "postcondition": True}, arguments.get("digest")), None
    shape = host if arguments.get("subject") == "host" else machine
    evidence = shape(arguments.get("observation") or {}, arguments.get("digest"))
    if adapter_protocol.publishes(evidence, arguments.get("observed")):
        return evidence, None
    if shape is host and evidence["failures"]:
        return evidence, "the KubeVirt provider was not proved: " + evidence["failures"][0]["cause"]
    return evidence, "the KubeVirt %s did not reach its postcondition" % ("provider" if shape is host else "machine")


CAPABILITY = adapter_protocol.Capability(
    "KubeVirt substrate",
    "the KubeVirt substrate result could not be published",
    completion,
    phases=adapter_protocol.REFUSING_PHASES,
    refusals=("machine-drifted", "adapter-transport"),
    detail=True,
    transport_refusals=("adapter-transport",),
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        arguments = dict(self._task.args)
        if arguments.get("phase") == "refused" and arguments.get("reason") not in CAPABILITY.refusals:
            return {"failed": True, "msg": "unsupported KubeVirt substrate protocol phase"}
        return adapter_protocol.publish(arguments, CAPABILITY, emit)
