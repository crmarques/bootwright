"""One Kubernetes cluster, through the client `oc` or `kubectl` of the vendor with a private kubeconfig."""

import hashlib
import json
import os
import re

from bootwright import run, wait
from bootwright.call import Failure, NoAnswer, pause

# The label that shows whose object it is (SAFETY-1).
OWNER = "bootwright.io/owner"
EVERY = 5  # seconds between two looks at something that is waited for
TRANSIENT = ("InternalError", "ServiceUnavailable", "Timeout", "ServerTimeout", "TooManyRequests")
REASON = re.compile(r"^Error from server \(([A-Z][A-Za-z]*)\):", re.MULTILINE)
# These have no reason: the client says them in its own words, or the API gives only the status 500.
OWN_WORDS = (("Invalid", re.compile(r"^The .+ is invalid|failed to create typed patch object", re.MULTILINE)), 
             ("Conflict", re.compile(r"Apply failed with \d+ conflict|Operation cannot be fulfilled on")))
# The client says this for every status 404 that names no object: also for the page of a proxy, and right after a CRD is
# made, when not every API server of the cluster serves it.
NOT_SERVED = "could not find the requested resource"
UNKNOWN_KIND = re.compile(r"no matches for kind|the server doesn't have a resource type|failed to download openapi")
NO_CONNECTION = re.compile(
    r"unable to connect to the server|was refused|connection refused|\bEOF\b|timeout|timed out|deadline exceeded|connection reset|no route to host"
    r"|network is unreachable|no such host|connection lost|leader changed", re.IGNORECASE)
# How the client begins, also after a last line of the program in the pod that has no end. After `: ` it only quotes.
LAST_WORDS = re.compile(r".*(?<!: )((?:command terminated with exit code|Error from server|error:|Unable to connect to"
                        r"|The connection to the server).*)$")
NO_TRUST = re.compile(r"x509:|tls: .*certificate|root certificates|Unauthorized|must be logged in", re.IGNORECASE)


class Unavailable(NoAnswer):
    """The API did not answer, is busy, waits for a webhook, or does not know the kind yet. Later it may (ADDONS-33).
    A refused login or certificate is only a `NoAnswer`: waiting does not help."""


class Refused(Failure):
    """The API answered and refused. `reason` is its word, such as `Conflict`, `Forbidden` or `Invalid`."""

    def __init__(self, message, reason, detail):
        super().__init__("build.failed", message, detail)
        self.reason = reason


class Cluster:
    """`kubeconfig` is the path of a private file."""

    def __init__(self, call, kubeconfig):
        self.call, self.kubeconfig = call, kubeconfig
        self.client = call.tool("oc" if "oc" in call.tools else "kubectl")
        self.owner = owner(call.mark)
        self._resources = {}

    def command(self, arguments, input=None, timeout=60, quiet=True):
        """Runs the client with its own arguments, for example `["exec", "-i", ...]`, and gives what it prints.

        A refusal of the API raises `Refused`, and no answer raises `Unavailable`, also when there is none within
        `timeout`. Its output is not in the log unless `quiet` is false. Never put a secret into `arguments`.
        """
        # Without an own cache, the client believes for hours what an earlier cluster with this address served.
        argv = [self.client, "--kubeconfig=" + self.kubeconfig, "--cache-dir=" + os.path.join(self.call.private, "kube-cache")] + arguments
        what = "`%s`" % " ".join(arguments[:2])
        try:
            result = run.command(argv, input=input, timeout=timeout, check=False, quiet=quiet)
        except Failure as failure:
            # A program in a pod can work for longer. Every other command only waits for the API.
            if failure.code != "calls.time-limit" or arguments[0] in ("exec", "debug"):
                raise
            raise Unavailable("The API of the cluster gives no answer to %s within %d seconds." % (what, timeout),
                              failure.detail) from None
        if result.code == 0:
            return result.out
        text = result.err.strip()
        if arguments[0] in ("exec", "debug"):
            # The rest is what the program in the pod printed, and that can hold a secret. The last words are of the client,
            # but not when a signal ended it.
            said = result.code > 0 and LAST_WORDS.search(text.rpartition("\n")[2])
            text = said.group(1) if said else "its last words can hold a secret, so they are not shown"
        reason = REASON.search(text)
        reason = reason.group(1) if reason else next((name for name, words in OWN_WORDS if words.search(text)), "")
        unproved = reason == "NotFound" and NOT_SERVED in text
        if reason and not unproved and reason not in TRANSIENT + ("Unauthorized",):
            raise Refused("The cluster refuses %s: %s" % (what, _first(text)), reason, text)
        if NO_TRUST.search(text) and reason not in TRANSIENT:
            raise NoAnswer("The cluster and this login do not fit: %s" % _first(text), text)
        if reason or not text or UNKNOWN_KIND.search(text) or NO_CONNECTION.search(text):
            raise Unavailable("The API of the cluster gives no answer to %s: %s" % (what, _first(text)), text)
        raise run.Failed(what, run.Result(result.code, "", text))

    def raw(self, path):
        """Reads one path of the API as JSON. It gives `None` only when the API proves that nothing is there: it names
        the object that it lacks, or it lists what it serves and the group, the version or the kind is not in it."""
        for number in (3, 2, 1):
            try:
                text = self.command(["get", "--raw", path, "--request-timeout=30s"])
                break
            except Refused as error:
                if error.reason == "NotFound":
                    return None
                raise
            except Unavailable as error:
                if NOT_SERVED in error.detail and self._unknown(path):
                    return None
                if number == 1:
                    raise
                pause(3)
        try:
            return json.loads(text)
        except ValueError:
            raise Unavailable("The API of the cluster gave no JSON for `%s`." % path) from None

    def _unknown(self, path):
        """Whether the API lists what it serves, without the group, the version or the kind of this path."""
        parts = path.partition("?")[0].strip("/").split("/")
        if parts[0] == "apis" and len(parts) > 1:
            groups = {one["name"]: [version["version"] for version in one["versions"]]
                      for one in self._listed("/apis", "APIGroupList", "groups")}
            if parts[1] not in groups or len(parts) > 2 and parts[2] not in groups[parts[1]]:
                return True
        kind = 3 if parts[0] == "apis" else 2
        if len(parts) <= kind:
            return False
        if parts[kind] == "namespaces" and len(parts) > kind + 2:
            kind += 2
        return parts[kind] not in [one["name"] for one in self._listed("/" + "/".join(parts[:3 if parts[0] == "apis" else 2]),
                                                                       "APIResourceList", "resources")]

    def _listed(self, path, kind, field):
        """The entries of a list of the API. Any other answer proves nothing."""
        found = self.raw(path)
        if isinstance(found, dict) and str(found.get("kind")).endswith(kind) and isinstance(found.get(field), list):
            return found[field]
        raise Unavailable("The API of the cluster gave no %s for `%s`." % (kind, path))

    def get(self, version, kind, name, namespace=None):
        """One object, or `None` when the API proves that it does not exist. A kind that the cluster does not know has no
        objects. An answer that proves nothing raises `Unavailable`."""
        path = self._path(version, kind, namespace, one=True)
        found = self.raw(path + "/" + name) if path else None
        if found is not None and (not isinstance(found, dict) or (found.get("metadata") or {}).get("name") != name):
            raise Unavailable("The API of the cluster gave another answer than %s/%s." % (kind, name))
        return found

    def list(self, version, kind, namespace=None, labels=None):
        """All objects of a kind, or those with the given labels. Without `namespace`, those of all."""
        path = self._path(version, kind, namespace)
        if path and labels:
            path += "?labelSelector=" + ",".join("%s%%3D%s" % (name.replace("/", "%2F"), value) for name, value in labels.items())
        # The items of a list do not say what they are.
        return [dict(item, apiVersion=version, kind=kind) for item in self._listed(path, "List", "items")] if path else []

    def owned(self, found):
        """Whether an object carries the owner mark of this unit."""
        return (found["metadata"].get("labels") or {}).get(OWNER) == self.owner

    def apply(self, objects, field_manager="bootwright", limit=600):
        """Brings objects to the given content, each by one server-side apply with the owner mark, and gives them as the
        cluster has them then: Namespaces first, then CRDs, then the rest in the given order.

        First it reads all of them. When one is there without the mark, it changes nothing (`safety.foreign`). It reads
        each again right before its write, and the write changes only the object that was read, or makes a new one. What
        can go away by itself is tried again until `limit`, anything else that the API refuses raises `Refused`.
        """
        objects = sorted(objects, key=lambda one: {"Namespace": 0, "CustomResourceDefinition": 1}.get(one["kind"], 2))
        for one, found in zip(objects, run.each(self._find, objects)):
            self._prove(one, found)
        done = []
        for one in objects:
            done.append(self._until(one, "is applied", lambda one=one: self._write(one, field_manager), limit))
            if one["kind"] == "CustomResourceDefinition":
                self._until(one, "is served", lambda one=one: holds(self._find(one), "Established"), limit)
        return done

    def _prove(self, one, found):
        if found and not self.owned(found):
            raise Failure("safety.foreign", "%s is there already and does not belong to %s." % (_name(one), self.call.unit))

    def _write(self, one, field_manager):
        """One try to write one object. It looks first, also after a write without an answer (SAFETY-1)."""
        found = self._find(one)
        self._prove(one, found)
        if found and found["metadata"].get("deletionTimestamp"):
            raise wait.NotYet("the old one is on its way out")
        labels = dict(one["metadata"].get("labels") or {}, **{OWNER: self.owner})
        # With the UID, the cluster changes only the object that was read. No object ever has the version 1, so with it
        # the cluster only makes a new one, and refuses when one has appeared. Taking the fields over is safe then.
        metadata = dict(one["metadata"], labels=labels, **{"uid": found["metadata"]["uid"]} if found else {"resourceVersion": "1"})
        try:
            return json.loads(self.command(
                ["apply", "--server-side", "--force-conflicts", "--validate=strict", "--field-manager=" + field_manager,
                 "-f", "-", "-o", "json"], input=json.dumps(dict(one, metadata=metadata))))
        except Refused as error:
            if error.reason == "Conflict" or "metadata.uid: Invalid value" in error.detail:
                raise wait.NotYet("somebody else made, replaced or deleted it in between") from None
            raise

    def _find(self, one):
        return self.get(one["apiVersion"], one["kind"], one["metadata"]["name"], one["metadata"].get("namespace"))

    def _until(self, one, what, look, limit):
        return wait.until(self.call, "%s %s" % (_name(one), what), look, limit=limit, every=EVERY, passes=(Unavailable,))

    def delete(self, found, limit=600, dependents="Foreground"):
        """Deletes exactly the object that was read, by its UID, and waits until it is gone. Another one with the same
        name stays. What belongs to the object goes before it. With `dependents="Background"` it goes after it, for an
        object whose controller takes these things away in an order of its own."""
        self._until(found, "is gone", lambda: self.gone(found, dependents), limit)

    def gone(self, found, dependents="Foreground"):
        """One try of `delete`, for a caller that waits itself: `True` when the object is gone, else `wait.NotYet`."""
        metadata = found["metadata"]
        path = self._path(found["apiVersion"], found["kind"], metadata.get("namespace"), one=True)
        now = path and self.get(found["apiVersion"], found["kind"], metadata["name"], metadata.get("namespace"))
        if not now or now["metadata"]["uid"] != metadata["uid"]:
            return True
        if not now["metadata"].get("deletionTimestamp"):
            body = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": metadata["uid"]}, "propagationPolicy": dependents}
            try:
                self.command(["delete", "--raw", path + "/" + metadata["name"], "-f", "-"], input=json.dumps(body))
            except Refused as error:
                if error.reason not in ("NotFound", "Conflict"):
                    raise
        raise wait.NotYet("finalizers: %s" % (", ".join(now["metadata"].get("finalizers") or []) or "none"))

    def patch(self, found, operations, field_manager="bootwright"):
        """Changes the object that was read by a JSON patch. It tests the UID and the version that was read, so a change
        of somebody else in between makes it fail with the reason `Invalid`. Read again then."""
        metadata = found["metadata"]
        tests = [{"op": "test", "path": "/metadata/" + field, "value": metadata[field]} for field in ("uid", "resourceVersion")]
        group = found["apiVersion"].split("/")
        kind = ".".join([found["kind"], group[-1], group[0] if len(group) == 2 else ""])
        where = ["--namespace", metadata["namespace"]] if metadata.get("namespace") else []
        return json.loads(self.command(
            ["patch", kind, metadata["name"], *where, "--type=json", "--field-manager=" + field_manager, "--patch-file=/dev/stdin", "-o", "json"],
            input=json.dumps(tests + operations)))

    def _path(self, version, kind, namespace, one=False):
        """The path of a kind. `None` when the API proves that it does not know the kind."""
        if (version, kind) not in self._resources:
            base = ("/apis/" if "/" in version else "/api/") + version
            if "/" in version and self._unknown(base):
                return None
            names = [found for found in self._listed(base, "APIResourceList", "resources") if found["kind"] == kind and "/" not in found["name"]]
            if not names:
                return None
            self._resources[version, kind] = base, names[0]["name"], names[0]["namespaced"]
        base, plural, namespaced = self._resources[version, kind]
        if one and namespaced and not namespace:
            raise ValueError("a %s is in a namespace, and none is given" % kind)
        return base + ("/namespaces/" + namespace if namespaced and namespace else "") + "/" + plural


def owner(mark):
    """The owner mark as the value of a label (ADDONS-32). `call.OwnerLabel` in Go gives the same."""
    if re.fullmatch(r"[A-Za-z0-9]([A-Za-z0-9._-]{0,61}[A-Za-z0-9])?", mark):
        return mark
    start = re.sub(r"[^A-Za-z0-9._-]+", "-", mark)[:46]
    return (start + "-" + hashlib.sha256(mark.encode("utf-8")).hexdigest()[:16]).lstrip("-._")


def condition_of(found, name):
    """A condition of an object, or `None` when it is missing or older than the object."""
    status, generation = found.get("status") or {}, found["metadata"].get("generation")
    for one in status.get("conditions") or []:
        if one.get("type") == name:
            seen = [place["observedGeneration"] for place in (one, status) if "observedGeneration" in place]
            return one if all(number == generation for number in seen) else None
    return None


def holds(found, name):
    """Whether an object is there and has this condition with the status `True`."""
    return bool(found) and (condition_of(found, name) or {}).get("status") == "True"


def field(found, path):
    """The value at a path such as `status.history[0].state`, or `None`."""
    for name, number in re.findall(r"([^.\[\]]+)|\[(\d+)\]", path):
        try:
            found = found[int(number)] if number else found[name]
        except (KeyError, IndexError, TypeError):
            return None
    return found


def _name(one):
    metadata = one["metadata"]
    return "%s/%s" % (one["kind"], metadata["name"]) + (" in " + metadata["namespace"] if metadata.get("namespace") else "")


def _first(text):
    return next((line for line in text.splitlines() if line.strip() and not line.startswith("Warning:")), "no message")
