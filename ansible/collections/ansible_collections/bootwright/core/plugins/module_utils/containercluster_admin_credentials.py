"""Rotate only the existing bootstrap console account, pinned by UID and hash."""

from __future__ import annotations

import base64
import datetime
import json
import re
import time

from ansible_collections.bootwright.core.plugins.module_utils import cluster_objects_native as native

READ_ATTEMPTS = 6
PATCH_ATTEMPTS = 3
DELAY_SECONDS = 10
# What oc prints when the API answered and refused this build's access, which no later attempt changes.
DETERMINISTIC = re.compile(r"x509: |You must be logged in to the server|Error from server \(Forbidden\)")


class Unavailable(ValueError):
    """A read the API did not answer, or answered with nothing; another read may be answered."""


def unanswered(code, output, error, message):
    if code != 0 and DETERMINISTIC.search(error):
        raise ValueError(message)
    if code != 0 or not output.strip():
        raise Unavailable(message)
    if len(output) > 16384:
        raise ValueError(message)


def read(client, kubeconfig):
    """read_once, read again after a read the API did not answer, READ_ATTEMPTS times in all."""
    for attempt in range(READ_ATTEMPTS):
        try:
            return read_once(client, kubeconfig)
        except Unavailable:
            if attempt == READ_ATTEMPTS - 1:
                raise
            time.sleep(DELAY_SECONDS)


def read_once(client, kubeconfig):
    code, output, error = native.run(client, kubeconfig, ["get", "secret", "kubeadmin", "--namespace", "kube-system", "--output", "json"], time.time() + 31)
    unanswered(code, output, error, "original account unavailable")
    value = json.loads(output)
    code, output, error = native.run(client, kubeconfig, ["get", "namespace", "kube-system", "--output", "json"], time.time() + 31)
    unanswered(code, output, error, "bootstrap namespace unavailable")
    namespace = json.loads(output)["metadata"]
    if namespace.get("deletionTimestamp") or value["metadata"].get("deletionTimestamp"):
        raise ValueError("bootstrap account deleting")
    created = datetime.datetime.fromisoformat(value["metadata"]["creationTimestamp"].replace("Z", "+00:00"))
    bootstrap = datetime.datetime.fromisoformat(namespace["creationTimestamp"].replace("Z", "+00:00"))
    if not 0 <= (created - bootstrap).total_seconds() <= 3600:
        raise ValueError("bootstrap account disabled")
    metadata = value["metadata"]
    guard = {"namespaceUID": namespace["uid"], "uid": metadata["uid"], "resourceVersion": metadata["resourceVersion"], "hash": value["data"]["kubeadmin"]}
    if value.get("kind") != "Secret" or metadata.get("name") != "kubeadmin" or metadata.get("namespace") != "kube-system":
        raise ValueError("original account identity")
    if any(not isinstance(item, str) or not item or len(item) > 256 for item in guard.values()):
        raise ValueError("original account identity")
    hashed = base64.b64decode(guard["hash"], validate=True)
    if not hashed.startswith(b"$2") or len(hashed) != 60:
        raise ValueError("bootstrap password hash")
    return guard


def pinned(client, kubeconfig, guard):
    """A fresh read of the account, refused unless it is the one the guard names."""
    current = read(client, kubeconfig)
    if current["uid"] != guard["uid"] or current["namespaceUID"] != guard["namespaceUID"]:
        raise ValueError("bootstrap account replaced")
    return current


def update(client, kubeconfig, candidate):
    """Replace the hash once, pinned to the uid, resourceVersion and hash read. A patch that failed or whose reply was
    lost is judged by a read back: the desired hash proves it, an account still as guarded is patched again, and
    anything else refuses. The patch's own tests keep a second attempt from replacing a changed account."""
    guard = candidate["guard"]
    desired = base64.b64encode(candidate["hash"].encode("ascii")).decode("ascii")
    current = pinned(client, kubeconfig, guard)
    for attempt in range(PATCH_ATTEMPTS):
        if current["hash"] == desired:
            return
        if current != guard:
            raise ValueError("bootstrap account changed")
        patch = [{"op": "test", "path": "/metadata/uid", "value": guard["uid"]},
                 {"op": "test", "path": "/metadata/resourceVersion", "value": guard["resourceVersion"]},
                 {"op": "test", "path": "/data/kubeadmin", "value": guard["hash"]},
                 {"op": "replace", "path": "/data/kubeadmin", "value": desired}]
        argv = ["patch", "secret", "kubeadmin", "--namespace", "kube-system", "--type", "json", "--patch-file", "/dev/stdin"]
        code, unused_output, error = native.run(client, kubeconfig, argv, time.time() + 31, json.dumps(patch))
        current = pinned(client, kubeconfig, guard)
        if code != 0 and DETERMINISTIC.search(error):
            break
        if current["hash"] != desired and attempt < PATCH_ATTEMPTS - 1:
            time.sleep(DELAY_SECONDS)
    if current["hash"] != desired:
        raise ValueError("bootstrap account update unproved")
