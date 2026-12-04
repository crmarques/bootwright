"""Bind the controller stage's tool publication to its frozen request."""

from __future__ import annotations

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)


def refusal_reason(error):
    """The refusal's own token, so one generic message still names a cause.

    Only the raised token is reported, never an operating-system message, so a
    path this stage happened to touch never reaches the result.
    """
    if isinstance(error, (ValueError, KeyError)) and error.args:
        return str(error.args[0])[:120]
    return type(error).__name__


def preparation(request):
    """The sources this run is about to add: exactly the frozen tools'."""
    sources = sorted({tool["source"]["id"] for tool in request["tools"]})
    if len(sources) != len(request["tools"]):
        raise ValueError("duplicate source")
    return {"addedSources": sources}


def frozen_request(request):
    """The frozen request's shape: its exact keys, version and identity, the
    lent trust anchor's host and file, both or neither, and one acquisition
    deadline per tool, in their order."""
    required = {
        "version",
        "identity",
        "publicationBundle",
        "tools",
        "acquisition",
        "egress",
        "trust",
    }
    if set(request) != required:
        raise ValueError("request")
    if (
        request["version"] != "controller-prerequisites-v1"
        or re.fullmatch(r"[a-f0-9]{64}", request["identity"]) is None
    ):
        raise ValueError("request")
    trust = request["trust"]
    if (
        not isinstance(trust, dict)
        or set(trust) != {"host", "file"}
        or not all(isinstance(trust[key], str) for key in trust)
        or bool(trust["host"]) != bool(trust["file"])
    ):
        raise ValueError("trust")
    tools, acquisition = request["tools"], request["acquisition"]
    if not isinstance(tools, list) or not 1 <= len(tools) <= 128:
        raise ValueError("tools")
    if not isinstance(acquisition, list) or [
        entry["source"] for entry in acquisition
    ] != [tool["source"]["id"] for tool in tools]:
        raise ValueError("acquisition")
    for entry in acquisition:
        seconds = entry["seconds"]
        if (
            set(entry) != {"source", "seconds"}
            or not isinstance(seconds, int)
            or isinstance(seconds, bool)
            or not 1 <= seconds <= 7200
        ):
            raise ValueError("acquisition")
    return request


REFUSED = "Controller dependency protocol or evidence was refused: %s"


class Refusal(Exception):
    """A refusal that already carries the message the run fails with."""


def checked(args):
    """The arguments the shared dispatch is handed: the frozen request proved,
    the preparation it publishes and the evidence and outcome its completion
    carries computed from it, or the token of the refusal."""
    phase = args.get("phase")
    if phase in ("loaded", "continue"):
        if set(args) != {"phase"}:
            raise ValueError("request")
        return args
    expected_args = {"phase", "request"}
    if phase == "completed":
        expected_args |= {"preparation", "tools", "tools_changed"}
    if set(args) != expected_args:
        raise ValueError("request")
    request = frozen_request(args["request"])
    if phase == "prepared":
        return dict(args, proof=preparation(request))
    if phase == "completed":
        if args["preparation"] != preparation(request):
            raise ValueError("preparation")
        if not isinstance(args["tools_changed"], bool):
            raise ValueError("tools completion")
        if not isinstance(args["tools"], list) or len(args["tools"]) != len(request["tools"]):
            raise ValueError("tools completion")
        evidence = {
            "request": request["identity"],
            "tools": args["tools"],
            "postcondition": True,
        }
        return dict(args, evidence=evidence, outcome="changed" if args["tools_changed"] else "unchanged")
    raise ValueError("request")


def reported(record, acknowledge=False):
    """The runner's channel, with a refusal of the channel worded as any other."""
    try:
        emit(record, acknowledge=acknowledge)
    except (KeyError, TypeError, ValueError, OSError) as refusal:
        raise Refusal(REFUSED % refusal_reason(refusal)) from None


CAPABILITY = adapter_protocol.Capability(
    "controller",
    "The controller dependency result could not be published",
    lambda arguments: (arguments["evidence"], None),
    phases=adapter_protocol.CONTROLLER_PHASES,
    passthrough=(Refusal,),
    preparation=lambda arguments: arguments["proof"],
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _supports_check_mode = False
    _supports_async = False

    def run(self, tmp=None, task_vars=None):
        result = super().run(tmp, task_vars)
        result.update(changed=False, _ansible_no_log=True)
        try:
            arguments = checked(self._task.args)
        except (KeyError, TypeError, ValueError, OSError) as refusal:
            return dict(result, failed=True, msg=REFUSED % refusal_reason(refusal))
        published = adapter_protocol.publish(arguments, CAPABILITY, reported)
        if "proof" in arguments and not published.get("failed"):
            published["preparation"] = arguments["proof"]
        return dict(result, **published)
