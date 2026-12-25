"""A BMC and an artifact server on loopback, a clock that jumps, and what else the tests of this folder share.

`FakeBmc` behaves in one of two ways. `ibmc` is what research on real Huawei and xFusion controllers recorded: tasks,
a medium that is shown without its port, one device in two places, an ETag that must be sent, success inside `error`.
`standard` follows the DMTF schemas in the places where they allow something else.
"""

import base64
import datetime
import hashlib
import http.server
import json
import pathlib
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import unittest
import urllib.parse

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parent.parent.parent / "runtime")]

from bootwright import http as client  # noqa: E402
from bootwright import wait  # noqa: E402
from bootwright.call import Failure, Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from lib import bmc as library  # noqa: E402
from MachineProvider import main  # noqa: E402

PASSWORD = "example-password-1"
UUID = "8d3a6f20-4b1c-4e7d-9a2b-3c4d5e6f7a81"
MACS = ["00:00:5e:00:53:01", "00:00:5e:00:53:02"]
SYSTEM, MANAGER = "/redfish/v1/Systems/1", "/redfish/v1/Managers/1"
SECURITY = MANAGER + "/SecurityService"


def certificate(folder, name, *signer):
    """A key and a certificate for this DNS name. It signs itself, or `signer` does."""
    key, cert = (pathlib.Path(folder, name + end + (".by" if signer else "")) for end in (".key", ".crt"))
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes",
                    "-keyout", str(key), "-out", str(cert), "-days", "2", "-subj", "/CN=" + name,
                    "-addext", "subjectAltName=DNS:" + name, *map(str, signer)], check=True, capture_output=True)
    return key, cert


class Clock:
    """Real time, plus every pause that was only pretended."""

    def __init__(self):
        self.skipped, self.pauses = 0.0, []

    def monotonic(self):
        return time.monotonic() + self.skipped

    def time(self):
        return time.time() + self.skipped

    def pause(self, seconds):
        self.pauses.append(seconds)
        self.skipped += seconds


class Server(http.server.ThreadingHTTPServer):
    """HTTPS on loopback. `answer(method, path, headers, body)` gives `(status, headers, content)`, or `None` to hang up."""

    daemon_threads = True

    def __init__(self, answer, key, cert):
        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"
            disable_nagle_algorithm = True  # else each answer waits 40 ms

            def _any(self):
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                found = answer(self.command, self.path, self.headers, body)
                if found is None:
                    self.close_connection = True
                    return
                status, headers, content = found
                self.send_response(status)
                for name, value in dict(headers, **{"Content-Length": str(len(content))}).items():
                    self.send_header(name, value)
                self.end_headers()
                self.wfile.write(content)

            do_GET = do_POST = do_PATCH = do_PUT = do_DELETE = _any

            def log_message(self, *_):
                pass

        super().__init__(("127.0.0.1", 0), Handler)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(cert, key)
        self.socket = context.wrap_socket(self.socket, server_side=True, do_handshake_on_connect=False)
        self.name = "localhost:%d" % self.server_port
        threading.Thread(target=self.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True).start()

    def handle_error(self, *_):
        pass

    def stop(self):
        self.shutdown()
        self.server_close()


class FakeBmc:
    """The state of one machine and its controller. Tests change the attributes, and read `effects` and `wrong`."""

    def __init__(self, clock, style="ibmc"):
        self.clock, self.style = clock, style
        self.uuid, self.power, self.image = UUID, "Off", None
        self.boot = {"BootSourceOverrideEnabled": "Disabled", "BootSourceOverrideTarget": "None"}
        self.ports = {"1": {"MACAddress": MACS[0].upper()}, "2": {"MACAddress": MACS[1]}}
        self.more = {}  # resources that a test adds or replaces
        self.device_says = {}  # members of the medium device that a test replaces
        self.checks_server = False
        self.managed = [SYSTEM] if style == "standard" else None  # the systems that the manager names as its own
        self.resets = ["On", "ForceOff", "GracefulShutdown", "ForceRestart", "Nmi", "PowerCycle"]
        self.targets = ["None", "Pxe", "Cd", "Hdd", "BiosSetup"]
        # Seconds until an accepted effect can be seen, and how often it goes wrong.
        self.power_delay, self.eject_delay, self.fetch_delay = 3, 2, 6
        self.failed_fetches, self.shows_early, self.forgets_boot, self.ignores = 0, False, False, set()
        self.faults = []  # (method, end of the path, answer or a function that gives it): each is used once
        self.slowness = 0  # seconds for each answer
        self.requests, self.effects, self.wrong = [], [], []
        self.events = []  # effects and saved outputs, in their order
        self.tasks, self.later, self.version = {}, [], 1
        self.lock = threading.RLock()

    # What happens.

    def after(self, seconds, action):
        self.later.append((self.clock.monotonic() + seconds, action))

    def settle(self):
        now = self.clock.monotonic()
        due = [entry for entry in self.later if entry[0] <= now]
        self.later = [entry for entry in self.later if entry[0] > now]
        for _, action in due:
            action()

    def answer(self, method, path, headers, body):
        with self.lock:
            self.settle()
            self.clock.skipped += self.slowness
            self.requests.append((method, path, dict(headers), body))
            login = "Basic " + base64.b64encode(("operator:" + PASSWORD).encode()).decode()
            if headers.get("Authorization") != login:
                return self.error(401, "Base.1.0.NoValidSession")
            for fault in self.faults:
                if method == fault[0] and path.endswith(fault[1]):
                    self.faults.remove(fault)
                    if fault[2] == "lost after":
                        self.serve(method, path, headers, body)
                    return None if isinstance(fault[2], str) else fault[2]() if callable(fault[2]) else fault[2]
            return self.serve(method, path, headers, body)

    def serve(self, method, path, headers, body):
        if method == "GET":
            found = self.resources().get(path)
            if found is None:
                return self.error(404, "Base.1.0.ResourceMissingAtURI")
            etag = {"ETag": self.etag()} if path == SYSTEM and self.style == "ibmc" else {}
            return 200, etag, json.dumps(found).encode()
        name, sent = path.rpartition("/")[2], json.loads(body)
        if name in self.ignores:
            return 204, {}, b""
        if method == "PATCH" and path == SYSTEM:
            return self.write_boot(headers, sent)
        if method == "POST" and name == "ComputerSystem.Reset":
            return self.reset(sent)
        if method == "POST" and path.startswith(self.own_device()) and name == "VirtualMedia.InsertMedia":
            return self.insert(sent)
        if method == "POST" and path.startswith(self.own_device()) and name == "VirtualMedia.EjectMedia":
            return self.eject()
        self.wrong.append("%s %s" % (method, path))
        return self.error(405, "Base.1.0.OperationNotAllowed")

    def done(self, name, detail=None):
        self.effects.append(name if detail is None else (name, detail))
        self.events.append(self.effects[-1])
        self.version += 1

    def write_boot(self, headers, sent):
        if headers.get("If-Match") != self.etag():
            return self.error(412, "Base.1.0.PreconditionFailed")
        if self.power != "Off":
            self.wrong.append("`Boot` was written while the machine was on")
        self.done("boot", sent["Boot"]["BootSourceOverrideTarget"])
        if not self.forgets_boot:
            self.boot = dict(sent["Boot"])
        return 200, {"ETag": self.etag()}, json.dumps(self.system()).encode()

    def reset(self, sent):
        kind = sent["ResetType"]
        if kind not in self.resets:
            return self.error(400, "Base.1.0.ActionParameterNotSupported")
        self.done("reset", kind)
        goal = "On" if kind in ("On", "ForceOn") else "Off"
        self.after(self.power_delay, lambda: setattr(self, "power", goal))
        if self.style == "ibmc":
            return self.error(200, "Base.1.0.Success")
        return 204, {}, b""

    def insert(self, sent):
        if set(sent) != {"Image", "Inserted", "TransferProtocolType"}:
            return self.error(400, "Base.1.0.ActionParameterUnknown")
        self.done("insert")
        reason = "iBMC.1.0.ConnectionOccupied" if self.image else ""
        if not reason and self.failed_fetches:
            self.failed_fetches, reason = self.failed_fetches - 1, "iBMC.1.0.ConnectionFailed"
        parts = urllib.parse.urlsplit(sent["Image"])
        shown = parts._replace(netloc=parts.hostname).geturl() if self.style == "ibmc" else sent["Image"]
        if self.shows_early and not self.image:
            self.image = shown
        return self.accept(self.fetch_delay, lambda: self.fetched(reason, shown), reason)

    def fetched(self, reason, shown):
        if not reason:
            self.image = shown
        elif "Failed" in reason:
            self.image = None

    def eject(self):
        self.done("eject")
        return self.accept(self.eject_delay, lambda: setattr(self, "image", None))

    def accept(self, seconds, action, reason=""):
        self.after(seconds, action)
        if self.style != "ibmc":
            return 204, {}, b""
        number = len(self.tasks) + 1
        task = {"@odata.id": "/redfish/v1/TaskService/Tasks/%d" % number, "TaskState": "Running", "Messages": []}
        self.tasks[task["@odata.id"]] = task
        end = {"TaskState": "Completed", "TaskStatus": "OK"}
        if reason:
            end = {"TaskState": "Exception", "TaskStatus": "Warning", "Messages": {"MessageId": reason, "Message": "free text"}}
        self.after(seconds, lambda: task.update(end))
        return 202, {"Location": task["@odata.id"] + "/Monitor"}, json.dumps(task).encode()

    # What it shows.

    def error(self, status, name):
        text = {"error": {"code": "Base.1.0.GeneralError", "@Message.ExtendedInfo": [{"MessageId": name, "Message": "free text"}]}}
        return status, {}, json.dumps(text).encode()

    def etag(self):
        return 'W/"%d"' % self.version

    def devices(self):
        views = [MANAGER + "/VirtualMedia"] + ([SYSTEM + "/VirtualMedia"] if self.style == "ibmc" else [])
        return [view + "/CD" for view in views]

    def own_device(self):
        """The one that was used on real hardware. With several systems, the one of the manager is of the neighbour."""
        return self.devices()[-1 if self.managed and len(self.managed) > 1 else 0]

    def system(self):
        action = {"target": SYSTEM + "/Actions/ComputerSystem.Reset", "@Redfish.ActionInfo": SYSTEM + "/ResetActionInfo"}
        found = {"@odata.id": SYSTEM, "UUID": self.uuid.upper(), "SerialNumber": "SN-1", "PowerState": self.power,
                 "Boot": dict(self.boot, **{"BootSourceOverrideTarget@Redfish.AllowableValues": self.targets}),
                 "EthernetInterfaces": {"@odata.id": SYSTEM + "/EthernetInterfaces"},
                 "Links": {"ManagedBy": [{"@odata.id": MANAGER}]}, "Actions": {"#ComputerSystem.Reset": action}}
        if self.style == "ibmc":
            found["VirtualMedia"] = {"@odata.id": SYSTEM + "/VirtualMedia"}
            action["ResetType@Redfish.AllowableValues"] = self.resets
        else:
            found["@odata.etag"] = self.etag()
        return found

    def device(self, path):
        found = {"@odata.id": path, "MediaTypes": ["CD"], "Image": self.image, "VerifyCertificate": self.checks_server,
                 "ConnectedVia": "URI" if self.image else "NotConnected",
                 "Actions": {"#VirtualMedia.%sMedia" % name: {"target": "%s/Actions/VirtualMedia.%sMedia" % (path, name)}
                             for name in ("Insert", "Eject")}}
        # Whether an empty iBMC says `Inserted: false` is not known. Null is the harder case.
        found["Inserted"] = bool(self.image) or (None if self.style == "ibmc" else False)
        return dict(found, **self.device_says)

    def resources(self):
        def collection(paths):
            return {"Members": [{"@odata.id": path} for path in paths], "Members@odata.count": len(paths)}

        systems = [SYSTEM] + [path for path in self.managed or () if path != SYSTEM]
        found = {SYSTEM.rpartition("/")[0]: collection(systems), SYSTEM: self.system(), MANAGER: {"VirtualMedia": {"@odata.id": MANAGER + "/VirtualMedia"}},
                 SYSTEM + "/EthernetInterfaces": collection([SYSTEM + "/EthernetInterfaces/" + name for name in self.ports]),
                 SYSTEM + "/ResetActionInfo": {"Parameters": [{"Name": "ResetType", "AllowableValues": self.resets}]}}
        if self.managed is not None:
            found[MANAGER]["Links"] = {"ManagerForServers": [{"@odata.id": path} for path in self.managed]}
        for name, port in self.ports.items():
            found[SYSTEM + "/EthernetInterfaces/" + name] = port
        for path in self.devices():
            view = path.rpartition("/")[0]
            found[view] = collection([view + "/USBStick", path])
            found[view + "/USBStick"] = {"MediaTypes": ["USBStick"]}
            found[path] = self.device(path)
        if self.style == "ibmc":
            found[MANAGER].update({"SecurityService": None, "Oem": {"xFusion": {"SecurityService": {"@odata.id": SECURITY}}}})
            found[SECURITY] = {"HttpsTransferCertVerification": self.checks_server}
        return {**found, **self.tasks, **self.more}


class Case(unittest.TestCase):
    """Starts both servers for each test, and calls the operations as the core does."""

    style = "ibmc"

    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.folder = folder.name
        cls.key, cls.cert = certificate(folder.name, "localhost")
        cls.other_key, cls.other_cert = certificate(folder.name, "other.example.com")

    def setUp(self):
        self.doCleanups()  # a test can call `setUp` again to begin anew
        self.clock, self.killed, self.cut, self.unsent = Clock(), False, None, 0
        self.meanwhile = lambda: None  # what others do when a request did not leave
        for module in (wait, library, main):
            self.patch(module, "time", self.clock)
            self.patch(module, "pause", self.clock.pause)
        sys_folder = tempfile.TemporaryDirectory()
        self.addCleanup(sys_folder.cleanup)
        self.sys = pathlib.Path(sys_folder.name)
        self.patch(main, "SYS", self.sys)
        self.patch(client.Client, "_exchange", self.exchange(client.Client._exchange))
        self.bmc = FakeBmc(self.clock, self.style)
        self.server = self.serve(self.bmc.answer)
        self.medium_status, self.medium_requests = 206, []
        self.files = self.serve(self.give_medium)
        self.verification, self.default_verification = "unverified", None
        self.tls, self.default_tls = {"trustBundleRef": "bmc-ca"}, {}
        self.address = "https://%s%s" % (self.server.name, SYSTEM)
        self.record = {}

    def tearDown(self):
        self.assertEqual([], self.bmc.wrong)

    def patch(self, thing, name, value):
        self.addCleanup(setattr, thing, name, getattr(thing, name))
        setattr(thing, name, value)

    def serve(self, answer, key=None, cert=None):
        server = Server(answer, key or self.key, cert or self.cert)
        self.addCleanup(server.stop)
        return server

    def give_medium(self, method, path, headers, body):
        self.medium_requests.append((method, path, headers.get("Range")))
        return self.medium_status, {}, b"x"

    def exchange(self, original):
        """The network between module and BMC. It can fail before a request leaves, and the process can end in it."""
        def exchanged(this, method, *more):
            if method != "GET" and self.unsent:
                self.unsent -= 1
                self.meanwhile()
                raise client.Unreachable("refused", False, "%s refuses the connection: nothing listens there." % this.name)
            effect = method != "GET"
            if effect:
                self.maybe_cut("before")
            answer = original(this, method, *more)
            if effect:
                self.maybe_cut("after")
            return answer
        return exchanged

    def maybe_cut(self, when):
        """Ends the process at the cut that the test chose: `[number, when]`."""
        if self.cut and self.cut[1] == when:
            self.cut[0] -= 1
            if self.cut[0] < 0:
                self.cut, self.killed = None, True
                raise Stopped("killed")

    def at(self, name, action):
        """Does `action` when the BMC gets the effect `name` for the first time, as somebody else would."""
        original, waiting = getattr(self.bmc, name), [action]

        def changed(*arguments):
            found = original(*arguments)
            if waiting:
                waiting.pop()()
            return found
        setattr(self.bmc, name, changed)

    def noted(self):
        """The messages that the command shows again at its end."""
        return [note["message"] for note in self.last.notes]

    def busy(self, name, action):
        """The BMC refuses one request because it is busy, and meanwhile somebody else does `action`."""
        def answer():
            action()
            return self.bmc.error(503, "Base.1.0.ServiceTemporarilyUnavailable")
        self.bmc.faults = [("POST", name, answer)]

    def ago(self, seconds=0):
        """What `started` holds when Bootwright turned the machine on so long ago."""
        when = datetime.datetime.fromtimestamp(self.clock.time() - seconds, datetime.timezone.utc)
        return when.strftime("%Y-%m-%dT%H:%M:%SZ")

    def sent(self, name):
        """How often a request of this action or path reached the BMC."""
        return len([path for method, path, _, _ in self.bmc.requests if method != "GET" and path.endswith(name)])

    def url(self, name="first"):
        return "https://%s/%s/install.iso" % (self.files.name, hashlib.sha256(name.encode()).hexdigest())

    def inserted(self, name="first"):
        """The medium as the BMC shows it."""
        return self.url(name) if self.style != "ibmc" else self.url(name).replace(self.files.name, "localhost")

    def call(self, operation, inputs=None, record=None):
        host = {"providerRef": "rack", "bmc": {"address": self.address, "tls": self.tls},
                "nics": [{"name": "eno%d" % number, "macAddress": mac} for number, mac in enumerate(MACS)]}
        provider = {"extension": "redfish", "defaults": {"bmc": {"credentialsRef": "bmc-login", "tls": self.default_tls}}}
        for spec, verification in ((host, self.verification), (provider, self.default_verification)):
            if verification:
                spec["config"] = {"virtualMedia": {"verification": verification}}
        case = self

        class Call(FakeCall):
            def keep(self, **outputs):
                case.maybe_cut("before")
                super().keep(**outputs)
                case.record.update(outputs)
                case.bmc.events.append(outputs)
                case.maybe_cut("after")

        return Call(operation, "Machine/store-01", spec={"hardware": {"hostRef": "store-01-host"}}, inputs=inputs or {},
                    record=dict(self.record if record is None else record),
                    secrets={"bmc-login": {"username": "operator", "password": PASSWORD},
                             "bmc-ca": {"ca.crt": self.cert.read_text()}, "other-ca": {"ca.crt": self.other_cert.read_text()}},
                    objects={"BareMetalHost/store-01-host": {"spec": host}, "MachineProvider/rack": {"spec": provider}})

    def run_operation(self, operation, record=None, **inputs):
        """Runs it, and saves what it gives in the record, as the core does."""
        self.last = self.call(operation, inputs, record)
        self.addCleanup(self.last._folder.cleanup)
        found = getattr(main, operation)(self.last)
        if isinstance(found, dict):
            self.record.update(found)
        return found

    def start(self, name="first", **more):
        medium = {"file": "/install.iso", "url": self.url(name), "trustBundle": self.cert.read_text()}
        return self.run_operation("start", medium=medium, **more)

    def fails(self, code, function, *arguments, **more):
        """It fails with this code. The message holds no secret, no address of a medium and no text of the BMC."""
        with self.assertRaises(Failure) as raised:
            function(*arguments, **more)
        error = raised.exception
        self.assertEqual(code, error.code, error.message)
        for text in [error.message, error.detail] + self.last.steps + self.noted():
            for private in (PASSWORD, "install.iso", "free text"):
                self.assertNotIn(private, text)
        return error

    def write_sys(self, path, text):
        file = self.sys / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(text + "\n")
