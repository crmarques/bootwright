"""The bounded oc process and projected native object transport."""
from __future__ import annotations

import copy
import json
import os
import re
import time

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process
from ansible_collections.bootwright.core.plugins.module_utils.cluster_objects_model import OWNER

MAX_NATIVE_OUTPUT = 16 << 20
# oc refuses an object of a type the server does not serve yet, which no object can have.
UNSERVED_TYPE = re.compile(r'error: the server doesn\'t have a resource type "[A-Za-z][A-Za-z0-9]*"')

# Kubernetes templates lack JSON string escaping. A tagged JSON transport uses
# hexadecimal UTF-8 for strings and keys, then decodes only the projected tree.
JSON_TEMPLATE = ('{{define "json"}}{{$t := printf "%T" .}}'
                 '{{if eq $t "map[string]interface {}"}}["map",{ '
                 '{{$comma := false}}{{range $k,$v := .}}{{if $comma}},{{end}}{{$comma = true}}'
                 '"{{printf "%x" $k}}":{{template "json" $v}}{{end}}}]'
                 '{{else if eq $t "[]interface {}"}}["list",[{{range $i,$v := .}}{{if $i}},{{end}}'
                 '{{template "json" $v}}{{end}}]]'
                 '{{else if eq $t "string"}}["string","{{printf "%x" .}}"]'
                 '{{else if eq $t "<nil>"}}["value",null]{{else}}["value",{{.}}]{{end}}{{end}}')


def resource(value, listing=False):
    allowed_listing = listing and not value["name"] and value["kind"] in ("InstallPlan", "ClusterServiceVersion")
    if (not re.fullmatch(r"[A-Za-z][A-Za-z0-9]*", value["kind"])
            or not re.fullmatch(r"(?:[a-z0-9.-]+/)?[a-z][a-z0-9]*", value["apiVersion"])
            or not allowed_listing and not re.fullmatch(r"[a-z0-9][a-z0-9.-]*", value["name"])
            or (value.get("namespace") and not re.fullmatch(r"[a-z0-9][a-z0-9-]*", value["namespace"]))):
        raise ValueError("invalid object identity")
    version = value["apiVersion"].split("/")
    return ".".join([value["kind"], version[-1]] + (version[:-1] or [""]))


def projection(value, fields):
    metadata = {key: True for key in ("name", "namespace", "uid", "creationTimestamp", "generation")}
    metadata["annotations"] = {OWNER: True}
    tree = {"apiVersion": True, "kind": True, "metadata": metadata}
    for path in fields:
        if path == "metadata.annotations" and value["kind"] == "ClusterServiceVersion":
            metadata["annotations"]["olm.properties"] = True
            continue
        cursor = tree
        segments = path.split(".")
        for part in segments[:-1]:
            if cursor.get(part) is True:
                break
            cursor = cursor.setdefault(part, {})
        else:
            cursor[segments[-1]] = True
    if value["kind"] == "Secret":
        tree.pop("data", None)
        tree.pop("stringData", None)
        tree["type"] = True
    suffix = secret_keys() + secret_strings(value.get("strings", {})) if value["kind"] == "Secret" else ""
    return JSON_TEMPLATE + template_tree(tree) + suffix


def template_tree(tree, expression="."):
    parts = []
    for key, subtree in tree.items():
        child = '(index %s %s)' % (expression, json.dumps(key, ensure_ascii=False))
        rendered = '{{template "json" %s}}' % child if subtree is True else '{{with %s}}%s{{else}}["map",{}]{{end}}' % (child, template_tree(subtree))
        parts.append(json.dumps(key.encode("utf-8").hex()) + ":" + rendered)
    return '["map",{' + ",".join(parts) + "}]"


def secret_keys():
    # A second JSON value holds keys only. Never serialize a Secret's data map.
    return '\n[{{$comma := false}}{{range $k,$v := .data}}{{if $comma}},{{end}}{{$comma = true}}{{printf "%q" $k}}{{end}}]'


def secret_strings(strings):
    import base64
    comparisons = []
    for key, value in strings.items():
        encoded = base64.b64encode(value.encode()).decode("ascii")
        comparisons.append(json.dumps(key) + ':{{if .data}}{{eq (index .data %s) %s}}{{else}}false{{end}}' % (json.dumps(key), json.dumps(encoded)))
    return "\n{" + ",".join(comparisons) + "}"


def run(oc, kubeconfig, argv, deadline, body=None):
    if not os.path.isabs(oc) or not os.path.isabs(kubeconfig):
        raise ValueError("absolute client and material paths required")
    remaining = deadline - time.time()
    if remaining <= 0:
        return 1, "", ""
    command = [oc, "--kubeconfig", kubeconfig, "--request-timeout=30s"] + argv
    environment = {"HOME": "/nonexistent", "PATH": "/usr/bin:/bin", "LANG": "C.UTF-8"}
    try:
        # A process timeout must kill oc, including when its HTTP timeout cannot progress.
        code, output, error = bounded_process.run(
            command, b"" if body is None else body.encode("utf-8"), min(30, remaining), MAX_NATIVE_OUTPUT, environment=environment)
        return code, output.decode("utf-8"), error.decode("utf-8")
    except (bounded_process.Failure, UnicodeError):
        return 1, "", ""


def unproject(value):
    if not isinstance(value, list):
        return value
    if len(value) != 2:
        raise ValueError("invalid projection")
    tag, payload = value
    if tag == "string" and isinstance(payload, str):
        return bytes.fromhex(payload).decode("utf-8")
    if tag == "map" and isinstance(payload, dict):
        return {bytes.fromhex(key).decode("utf-8"): unproject(item) for key, item in payload.items()}
    if tag == "list" and isinstance(payload, list):
        return [unproject(item) for item in payload]
    if tag == "value" and (payload is None or type(payload) in (bool, int, float)):
        return payload
    raise ValueError("invalid projection")


def decode(output, secret=False):
    decoder = json.JSONDecoder()
    value, end = decoder.raw_decode(output.strip())
    value = unproject(value)
    if secret:
        remainder = output.strip()[end:].strip()
        value["dataKeys"], end = decoder.raw_decode(remainder)
        value["stringsEqual"] = json.loads(remainder[end:])
    uid = value.get("metadata", {}).get("uid", "")
    if not isinstance(uid, str) or not uid or len(uid.encode()) > 256 or any(not c.isprintable() for c in uid):
        raise ValueError("invalid native uid")
    return value


def get(params):
    obj = params["object"]
    listing = not obj["name"]
    if listing and obj["kind"] not in ("InstallPlan", "ClusterServiceVersion"):
        raise ValueError("unsupported object listing")
    argv = ["get", resource(obj, listing=listing)] + ([obj["name"], "--ignore-not-found=true"] if not listing else [])
    if obj.get("namespace"):
        argv += ["--namespace", obj["namespace"]]
    template = projection(obj, params.get("fields", []))
    if listing:
        template = JSON_TEMPLATE + '{"items":[{{range $i,$v := .items}}{{if $i}},{{end}}{{with $v}}' + template[len(JSON_TEMPLATE):] + '{{end}}{{end}}]}'
    argv += ["-o", "go-template=" + template]
    code, output, error = run(params["oc"], params["kubeconfig"], argv, params["deadline"])
    if code and not listing and UNSERVED_TYPE.fullmatch(error.strip()) and not params.get("resolved"):
        other, refused = served_elsewhere(params, obj)
        if refused is not None:
            return {"answered": False}
        if other is None:
            return {"answered": True, "object": None}
        return get(dict(params, object=dict(obj, apiVersion=other[0]), resolved=True))
    if code:
        return dict({"answered": False}, **status_reason(output, error))
    if not output.strip():
        return {"answered": True, "object": None}
    try:
        value = json.loads(output) if listing else decode(output, obj["kind"] == "Secret")
        if listing and isinstance(value, dict) and isinstance(value.get("items"), list):
            value["items"] = [unproject(item) for item in value["items"]]
        if listing and (not isinstance(value, dict) or not isinstance(value.get("items"), list)):
            raise ValueError("invalid object listing")
    except (ValueError, TypeError):
        return {"answered": False}
    return {"answered": True, "object": value}


def create(params):
    obj = params["object"]
    resource(obj)
    if obj["kind"] == "Secret" or obj["body"].get("apiVersion") != obj["apiVersion"] or obj["body"].get("kind") != obj["kind"]:
        raise ValueError("invalid create body")
    body = copy.deepcopy(obj["body"])
    body.setdefault("metadata", {}).setdefault("annotations", {})[OWNER] = params["owner"]
    argv = ["create", "--filename=-", "--field-manager", params["manager"],
            "-o", "go-template=" + projection(obj, params.get("fields", []))]
    if obj.get("namespace"):
        argv += ["--namespace", obj["namespace"]]
    code, output, error = run(params["oc"], params["kubeconfig"], argv, params["deadline"], json.dumps(body))
    if code:
        return {"accepted": False, "retryable": transient_status(output, error)}
    try:
        return {"accepted": True, "object": decode(output)}
    except (ValueError, TypeError):
        return {"accepted": False, "retryable": False}


def status_reason(output, error):
    for text in (error, output):
        if len(text.encode("utf-8")) <= MAX_NATIVE_OUTPUT:
            match = re.search(r"^Error from server \(([A-Z][A-Za-z]{0,63})\):", text, re.MULTILINE)
            if match:
                return {"reason": match.group(1)}
    return {}


TRANSIENT_REASONS = ("InternalError", "ServiceUnavailable", "Timeout", "ServerTimeout", "TooManyRequests")
# oc prints no Status reason for a refused or lost connection or an etcd hiccup; only these whole-line shapes are transient.
CONNECTION_CLASS = re.compile(
    r"^(?:Error from server: etcdserver: (?:leader changed|request timed out)"
    r"|The connection to the server \S+ was refused.*"
    r"|(?:Unable to connect to the server|error|Error from server): (?:.*[ :])?"
    r"(?:EOF|TLS handshake timeout|i/o timeout|connection reset by peer))(?=\n|\Z)", re.MULTILINE)


def transient_status(output, error):
    # oc prints the Status reason in this prefix; never infer it from the message.
    reasons = []
    for text in (output, error):
        if len(text.encode("utf-8")) > MAX_NATIVE_OUTPUT:
            return False
        match = re.match(r"\AError from server \(([A-Za-z]+)\):(?: |$)", text)
        if match:
            reasons.append(match.group(1))
            continue
        try:
            status = json.loads(text)
            if isinstance(status, dict) and status.get("kind") == "Status":
                reasons.append(status.get("reason", ""))
        except ValueError:
            pass
    if reasons:
        return all(reason in TRANSIENT_REASONS for reason in reasons)
    # A bounded process that outran its time or was killed returns code 1 with no text at all.
    return not (output.strip() or error.strip()) or bool(CONNECTION_CLASS.search(error) or CONNECTION_CLASS.search(output))


def approve(params):
    plan = params["plan"]
    patches = [{"op": "test", "path": path, "value": value} for path, value in (
        ("/metadata/uid", plan["metadata"]["uid"]),
        ("/metadata/ownerReferences", plan["metadata"]["ownerReferences"]),
        ("/spec/clusterServiceVersionNames", plan["spec"]["clusterServiceVersionNames"]),
        ("/spec/approval", "Manual"),
        ("/status/bundleLookups", plan["status"]["bundleLookups"]))]
    patches += [{"op": "add", "path": "/spec/approved", "value": True}]
    argv = ["patch", "InstallPlan.v1alpha1.operators.coreos.com", params["object"]["name"],
            "--namespace", params["object"]["namespace"], "--type=json", "--patch", json.dumps(patches), "-o", "name"]
    code, ignored_output, ignored_error = run(params["oc"], params["kubeconfig"], argv, params["deadline"])
    return {"accepted": code == 0}


def discovered(params, version, obj):
    """The plural serving the object's kind at version, read from the served discovery document, never guessed."""
    base = "/api/" + version if "/" not in version else "/apis/" + version
    code, output, error = run(params["oc"], params["kubeconfig"], ["get", "--raw", base], params["deadline"])
    if code and status_reason(output, error).get("reason") == "NotFound":
        return None, None
    if code:
        return None, {"accepted": False, "retryable": transient_status(output, error)}
    try:
        served = json.loads(output)
        names = [item["name"] for item in served["resources"]
                 if item.get("kind") == obj["kind"] and "/" not in item["name"] and item.get("namespaced") is bool(obj.get("namespace"))]
    except (ValueError, TypeError, KeyError):
        return None, {"accepted": False, "retryable": False}
    if not names:
        return None, None
    if len(names) != 1 or not re.fullmatch(r"[a-z][a-z0-9.-]*", names[0]):
        return None, {"accepted": False, "retryable": False}
    return names[0], None


def served_elsewhere(params, obj):
    """Another version of the object's group that serves its kind; none only once no version does, its definition gone."""
    if "/" not in obj["apiVersion"]:
        return None, None
    group = obj["apiVersion"].split("/")[0]
    code, output, error = run(params["oc"], params["kubeconfig"], ["get", "--raw", "/apis/" + group], params["deadline"])
    if code and status_reason(output, error).get("reason") == "NotFound":
        return None, None
    if code:
        return None, {"accepted": False, "retryable": transient_status(output, error)}
    try:
        versions = [item["groupVersion"] for item in json.loads(output)["versions"]]
    except (ValueError, TypeError, KeyError):
        return None, {"accepted": False, "retryable": False}
    if len(versions) > 8 or any(not isinstance(v, str) or not re.fullmatch(re.escape(group) + r"/[a-z][a-z0-9]*", v) for v in versions):
        return None, {"accepted": False, "retryable": False}
    for version in versions:
        if version == obj["apiVersion"]:
            continue
        name, refused = discovered(params, version, obj)
        if refused is not None or name is not None:
            return (None if refused is not None else (version, name)), refused
    return None, None


def api_path(params, obj):
    """The raw path of one object, through its receipt's version or, once that stops serving, another its group serves."""
    resource(obj)
    version = obj["apiVersion"]
    name, refused = discovered(params, version, obj)
    if refused is not None:
        return None, refused
    if name is None:
        other, refused = served_elsewhere(params, obj)
        if refused is not None:
            return None, refused
        if other is None:
            return None, {"accepted": True, "absent": True}
        version, name = other
    base = "/api/" + version if "/" not in version else "/apis/" + version
    scope = "/namespaces/" + obj["namespace"] if obj.get("namespace") else ""
    return base + scope + "/" + name + "/" + obj["name"], None


def delete(params):
    """Delete one object only while it still carries the receipt's uid: DeleteOptions preconditions travel in the body."""
    obj, uid = params["object"], params["uid"]
    if not isinstance(uid, str) or not uid or len(uid.encode()) > 256 or any(not c.isprintable() for c in uid):
        raise ValueError("invalid receipt uid")
    path, refused = api_path(params, obj)
    if refused is not None:
        return refused
    body = {"kind": "DeleteOptions", "apiVersion": "v1", "preconditions": {"uid": uid}, "propagationPolicy": "Foreground"}
    code, output, error = run(params["oc"], params["kubeconfig"], ["delete", "--raw", path, "-f", "-"], params["deadline"], json.dumps(body))
    if not code:
        return {"accepted": True}
    reason = status_reason(output, error).get("reason", "")
    if reason == "NotFound":
        return {"accepted": True, "absent": True}
    if reason == "Conflict":
        return {"accepted": False, "conflict": True}
    return {"accepted": False, "retryable": transient_status(output, error), "reason": reason}


def revert(params):
    """Restate one spec member only while the object still carries the receipt's uid, returning the generation it reaches.

    `add` replaces a member that is present and sets one that is absent, such as a policy's unset `maxUnavailable`."""
    obj, uid, path = params["object"], params["uid"], params["path"]
    if not isinstance(uid, str) or not uid or len(uid.encode()) > 256 or any(not c.isprintable() for c in uid):
        raise ValueError("invalid receipt uid")
    if not isinstance(path, str) or not re.fullmatch(r"spec(?:\.[A-Za-z][A-Za-z0-9]{0,63}){1,4}", path):
        raise ValueError("invalid revert path")
    patches = [{"op": "test", "path": "/metadata/uid", "value": uid},
               {"op": "add", "path": "/" + path.replace(".", "/"), "value": params["value"]}]
    argv = ["patch", resource(obj), obj["name"], "--type=json", "--patch", json.dumps(patches), "-o", "go-template={{.metadata.generation}}"]
    if obj.get("namespace"):
        argv += ["--namespace", obj["namespace"]]
    code, output, error = run(params["oc"], params["kubeconfig"], argv, params["deadline"])
    if not code:
        if not re.fullmatch(r"[1-9][0-9]{0,17}", output.strip()):
            return {"accepted": False, "retryable": False}
        return {"accepted": True, "generation": int(output.strip())}
    reason = status_reason(output, error).get("reason", "")
    if reason == "NotFound":
        return {"accepted": True, "absent": True}
    return {"accepted": False, "retryable": transient_status(output, error), "reason": reason}
