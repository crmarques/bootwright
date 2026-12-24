"""The side of the program in the protocol, for both implementations of `fake`."""
import base64
import json
import os
import pathlib
import sys

request = json.loads(pathlib.Path(os.environ["BW_REQUEST"]).read_text())
records, replies = os.fdopen(int(os.environ["BW_RESULT"]), "w"), os.fdopen(int(os.environ["BW_REPLY"]))
spec, name, step = request["object"]["spec"], request["object"]["name"], request.get("step", {})
config = spec["config"]


def write(line):
    records.write(line + "\n")
    records.flush()


def record(phase, **members):
    """Write one record. After `loaded` and `prepared` the core has to answer first (PROTOCOL-16)."""
    waits = phase in ("loaded", "prepared")
    ack = {"ack": os.urandom(8).hex()} if waits else {}
    write(json.dumps({"phase": phase, **ack, **members}))
    if waits and replies.readline() != f"proceed {ack['ack']}\n":
        sys.exit(0)


def done(changed=False, **members):
    record("completed", outcome="changed" if changed else "unchanged", **members)


def output(key, value):
    (pathlib.Path(request["outputs"]) / key).write_text(value if isinstance(value, str) else json.dumps(value))


def pair(key, username, password):
    """A secret output with two parts: base64 by part name."""
    output(key, {part: base64.b64encode(value.encode()).decode() for part, value in (("username", username), ("password", password))})


def secret(key):
    """The parts of a lent Secret, or of a value that this implementation made earlier."""
    return {part: pathlib.Path(path).read_text() for part, path in request.get("secrets", {}).get(key, {}).items()}


def proof(seen):
    """What the thing itself says, never what the request says (INTERFACES-7)."""
    return {"identity": {"uuid": seen["uuid"]}, "owner": seen["owner"], "creator": seen["creator"]}
