# Runtime

The launcher and the helpers for the Python modules of extensions and add-ons. The
contract is [calls](../specs/core/calls.md). The request is in
[call.yaml](../apis/core/interfaces/call.yaml).

A module needs only the Python standard library, 3.9 or newer, and these helpers.
Nothing else can be imported. A machine needs `/usr/bin/python3` of the same version for
whatever runs there, also for one command.

## A complete module

`extensions/demo-store/StorageObject/main.py` makes volumes over HTTPS. It has one
function per operation, with the name of the operation.

```python
"""Volumes of Demo Store, through its HTTPS API."""

from bootwright import http
from bootwright.call import Failure


def server(call):
    cluster = call.objects["StorageCluster/" + call.spec["clusterRef"]]["spec"]
    login = cluster["config"]["credentialsRef"]
    return http.Client(cluster["config"]["url"], ca=call.secret(cluster["config"]["trustBundleRef"]),
                       user=call.secret(login, "username"), password=call.secret(login, "password"))


def volume(call):
    """What the server says about the volume, or `None` when it proves that there is none."""
    answer = server(call).get("/volumes/" + call.object["metadata"]["name"], expect=(200, 404), tries=3)
    return answer.json() if answer.status == 200 else None


def validate(call):
    if call.spec["quota"] % 8:
        call.finding("spec.quota", "Demo Store only takes multiples of 8")


def read(call):
    found = volume(call)
    if found is None:
        return call.answer("absent")
    if found["owner"] != call.mark:
        return call.answer("foreign", "The volume belongs to `%s`." % found["owner"])
    return call.answer("present", declared={"StoragePool.spec.quota": found["quota"]})


def create(call):
    found = volume(call)
    if found and found["owner"] != call.mark:
        raise Failure("safety.foreign", "A volume of somebody else has this name.")
    if found is None or found["quota"] != call.spec["quota"]:
        call.step("Writes the volume")
        server(call).request("PUT", "/volumes/" + call.object["metadata"]["name"],
                             json={"owner": call.mark, "quota": call.spec["quota"]})


def remove(call):
    found = volume(call)
    if found and found["owner"] == call.mark:
        server(call).request("DELETE", "/volumes/" + call.object["metadata"]["name"])
```

## How a call goes

| | |
| --- | --- |
| Function | `create(call)` for the operation `create`. A program of an add-on has the function `program(call)`. An extension that `extends` another one gets every function that it lacks from that one. `call.inherited()` runs that one from its own function. |
| Imports | `from bootwright import ...`, and `from lib import name` for `lib/name.py` of the extension or of the one that it extends. |
| Return | A dict with the outputs, or nothing. `read` returns `call.answer(...)`. `validate` uses `call.finding(...)`. |
| Failure | `raise Failure("code.of-extension", "One sentence for the operator.", detail)`. Any other exception counts as a defect. |
| `read` that fails | The answer is `unknown`, with the message. So never catch an error to answer `absent`. |
| Log | What a module and its commands print. `print` is fine for evidence. |
| End | When the time is over or the operator stops, the module gets the exception `Stopped` once. Its `finally` blocks have 30 seconds and can still run commands. |

Secret values are never part of a message, a step, an argument, an environment
variable or a `print`. The core replaces the values that it knows. A value that the
module makes itself is known after `call.output_secret`.

A command on a machine keeps its environment: no `env -i`. A word in it names what is
left when the connection and the program that watches it are both gone (CALLS-18).

So never cut a text and never join its lines: the core does not find half of a value. It
makes one line of a step and of a message itself. The operator sees 200 characters of a
step, 1000 of a message or a note, and the last 20 lines of a detail. The log has all.

## `call`

It has the fields of the request: `operation`, `unit`, `context`, `mark`, `object`,
`objects`, `inputs`, `secrets`, `hosts`, `tools`, `record` and `work`.

| | |
| --- | --- |
| `call.spec` | The `spec` of the object. |
| `call.step("text")` | What it does now. The operator sees it. |
| `call.note("text", code="")` | What the operator should know although nothing failed. The command shows it again at its end. `code` only when a rule names one. Not in `validate` and `runbook`. |
| `call.keep(name=value)` | Gives an output now. It returns when the core has saved it: use it right before an effect. When the core cannot save it, the call ends there. |
| `call.output_secret(name, value)` | The same for a secret output. `value` is a text, or a dict with one text per part. |
| `call.secret(name, part)` | The value of one part of a Secret. Without `part`: its only part. |
| `call.secret_file(name, part)` | The path of its private file, for a tool. |
| `call.private` | A folder in memory, for other files that hold a secret. |
| `call.work` | A folder on disk, for large files. |
| `call.tool(name)` | The path of a program of `tools`. A call with the login of a cluster also has its `oc` or `kubectl`. |
| `call.host(name)` | A Machine, see below. |
| `call.remaining()` | Seconds until the deadline. |
| `call.real` | Only in `runbook(call)`, where the fields hold variables: the same call with the values, to compute from. |

A secret value in `inputs`, `objects` or `record`, such as a kubeconfig, is the path of
a private file. One with several parts is an object with one path per part.

When the call ends, everything that it started is ended too. Work that must go on is a
unit, see `host.unit` below. Work that a module gives to a service of the host is not
found this way: `remove` must end it.

## Helpers

| | |
| --- | --- |
| `bootwright.call.is_given(spec, path)` | Whether the input has a field, such as `security.fips.enabled`. In `declared`, one that it leaves out comes only when it is not as usual (CALLS-4). |
| `run.command(argv, input=, timeout=, check=, code=, env=, quiet=)` | A command of the controller. Gives `code`, `out` and `err`. Another exit code than 0 raises `run.Failed`. `quiet=True` is for an output with a new secret: then the log and the error do not have it. |
| `run.each(function, items)` | The same work for several items at the same time. |
| `wait.until(call, what, look, limit=, every=, passes=, code=)` | Calls `look()` until it returns something true. `look` raises `wait.NotYet("3 of 5 joined")` to say how far it is. Only errors of the classes in `passes` are passed over. |
| `http.Client(url, ca=, certificate=, verify=, user=, password=, token=, timeout=)` | `get`, `post`, `request`. It follows no redirect and uses no proxy. Only `ca=None` means the authorities of the system, and an empty text is refused. With `certificate`, the server must show exactly this one. `timeout` is for a request with its whole answer. |
| `kube.Cluster(call, kubeconfig)` | `get`, `list`, `raw`, `apply`, `delete`, `patch`, `command`. `get` gives `None` only when the API proves that the object does not exist. Any other answer raises `kube.Unavailable`. `apply` sets the owner mark, refuses an object without it, and never changes one that appeared or was replaced in between. |
| `network.nics`, `.subnet`, `.document`, `.default_routes`, `.install_address`, `.spec` | The network of a Machine by its name |
| `access_log.AccessLog(file, path)` | The report of an installer and what was read of a medium. |
| `testing.FakeCall(...)` | A call for a test, without a core. The time of its `limit` and of `wait.until` goes on only with the pauses. So the number of looks is the same on a slow computer. |
| `testing.program(path)` | The module of an add-on program, whose name can have a `-`. |
| `testing.Runbook(programs=, machines=, visible=)` | Makes and follows a runbook in a test. `ask` calls `runbook(call)` as the core does, and `follow` pastes its blocks into a real bash. It gives those that failed. In a page, each pause counts as one second: `retry 1` looks twice. |

### On a machine

`host = call.host("store-01")` works the same for a machine over SSH and for the
controller itself. Everything runs as root.

```python
from bootwright import run

def format_disk(disk, passphrase):          # runs on the machine
    run.command(["cryptsetup", "luksFormat", "--batch-mode", "--key-file=-", disk], input=passphrase)
    return {"done": True}

def create(call):                           # runs on the controller
    host = call.host("store-01")
    host.program(format_disk, {"disk": "/dev/disk/by-id/wwn-0x5000000000000001", "passphrase": call.secret("luks")})
```

| | |
| --- | --- |
| `host.run(argv, input=)` | One short command. |
| `host.program(function, arguments)` | Calls a function of the extension there and gives what it returns. Its module and `lib` go with it over the connection. |
| `host.unit("name").start(function, arguments, limit=)`, `.wait(what)`, `.state()`, `.stop()` | Work that takes longer than some minutes or can cut the connection (CALLS-22). `remove` calls `stop`. |
| `host.write(path, text, mode, owner)` | A small text file, as a whole or not at all. |
| `with unit.folder() as folder:` | In a function that runs there (`from bootwright import unit`): a private folder in memory, for a tool that needs a file. |
| `host.wait(limit=)` | Until the machine answers and gives root rights. |

When the connection breaks or stays silent, what `run` and `program` started there
ends. A unit goes on. Nothing that a command, a function or a unit started outlives it,
no container and nothing in the background either: what is still there two seconds after
its end is ended too. What must go on belongs in a service of `systemd`.

Before something new starts there, it waits until nothing of an earlier command of this
context works there any more, for example after a stop while the network was silent. A
step says so, and it does not count for `timeout=`. After about a minute the call fails
and names the processes. Calls of the same command can work there side by side. An
operation `read` never waits, and nobody waits for a unit.

With `reads=True`, `run` and `program` neither wait before they start nor after a lost
connection. That is for a look that is repeated until it succeeds, and for a restart or a
power off when what follows proves that the machine went down.

All of it has its temporary files (`TMPDIR`) in a private folder in memory, which is
removed after it. A tool that needs much space for them, such as `dnf` or the pull of an
image, gets `env={"TMPDIR": "/var/tmp"}`.

| Error | Meaning |
| --- | --- |
| `ssh.NotConnected` | Nothing ran. It was already tried three times, and for about two minutes when the server itself ended each connection. A machine whose host key nobody knows is not tried. |
| `ssh.Refused` | The same, because the login was refused. |
| `ssh.Lost` | The connection broke. Nothing of it works there any more, but nobody knows how far it came: read before you do it again. With a silent network, this takes about two minutes. |
| `run.Failed` | It ran and failed. `error.result` has the exit code and the output. |
| `Failure` with `calls.host-key` | Another host key. Never go on. |

## Tests

A test file runs alone. It sets its import path itself:

```python
import pathlib, sys, unittest
HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parent.parent.parent / "runtime")]

from bootwright.testing import FakeCall
from StorageObject import main

class Validate(unittest.TestCase):
    def test_quota(self):
        call = FakeCall("validate", "StoragePool/fast", spec={"quota": 9})
        main.validate(call)
        self.assertEqual("spec.quota", call.findings[0]["path"])

if __name__ == "__main__":
    unittest.main()
```

`python3 -I -B scripts/test-python.py runtime` runs the tests of this folder.

## Not proved yet

- `ssh`, `systemd-run` and containers through `sudo` on RHEL 10. The lab did it on RHEL
  9.8. The tests use a fake `ssh`, a real one without `sudo`, and the units and the
  containers of a normal account.
- `kube` with a whole cluster. The tests use the real `oc` and `kubectl` with a fake API.
  `apply` was also run by hand with a real API server 1.35.
