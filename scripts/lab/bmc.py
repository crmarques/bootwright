"""The hardware controllers of the physical machines: Redfish as a real iBMC speaks it, and QEMU behind it.

What it answers comes from `FakeBmc` of the redfish tests, which follows the research on real hardware. This file adds the
machine: power, the boot choice that the firmware reads late, and a CD that is read live over HTTPS.
"""

import pathlib
import ssl
import subprocess
import sys
import threading
import time
import traceback
import urllib.request

import authority
from place import HOSTS, NAMES
from vm import Machine

W = pathlib.Path(__file__).resolve().parent.parent.parent
sys.path.insert(0, str(W / "extensions/redfish/tests"))
import fake  # noqa: E402

FIRMWARE_START = 20  # seconds from `On` until the firmware reads the boot choice; real servers need minutes
NONE = {"BootSourceOverrideEnabled": "Disabled", "BootSourceOverrideTarget": "None"}


def say(text):
    print(time.strftime("%H:%M:%S ") + text, flush=True)


class PowerCut(Exception):
    """The power went while the firmware still started."""


class Bmc(fake.FakeBmc):
    def __init__(self, name):
        self.machine, self.running, self.kind, self.address = Machine(name), False, "", None
        self.cut = threading.Event()
        super().__init__(fake.Clock())
        self.fetch_delay, self.name = 4, name

    # The state of the real machine.

    @property
    def power(self):
        return "On" if self.running else "Off"

    @power.setter
    def power(self, goal):
        if goal == "On" and not self.running:
            self.running = True
            self.cut.clear()
            threading.Thread(target=self.live, daemon=True).start()
        elif goal == "Off" and self.running:
            # The system in the machine decides about a graceful end. All others cut the power.
            graceful = self.kind == "GracefulShutdown"
            if self.machine.process:
                self.machine.tell("system_powerdown" if graceful else "quit")
            elif not graceful:
                self.cut.set()

    def live(self):
        try:
            self.machine.run(self.firmware)
        except PowerCut:
            pass
        except Exception:
            traceback.print_exc()
        say("%s is off" % self.name)
        self.running = False

    def firmware(self):
        """Every start reads the boot choice anew, and `Once` counts only once."""
        if self.cut.wait(FIRMWARE_START):
            raise PowerCut
        with self.lock:
            target, self.boot = self.boot["BootSourceOverrideTarget"], dict(NONE)
            self.version += 1
            media = [self.address] if self.image else []
        say("%s starts, boot choice %s, medium %s" % (self.name, target, "in" if media else "none"))
        return media, target == "Cd"

    # What a request changes.

    def reset(self, sent):
        self.kind = sent["ResetType"]
        say("%s gets the reset %s" % (self.name, self.kind))
        return super().reset(sent)

    def insert(self, sent):
        """The controller looks once whether the file is there. It reads the content when the machine wants it."""
        say("%s gets the medium %s" % (self.name, sent.get("Image")))
        request = urllib.request.Request(sent["Image"], method="HEAD")
        try:
            urllib.request.urlopen(request, timeout=10, context=ssl._create_unverified_context()).close()
        except OSError as error:
            say("%s cannot fetch the medium: %s" % (self.name, error))
            self.failed_fetches = 1
        if not self.image:
            self.address = sent["Image"]
        return super().insert(sent)

    def eject(self):
        say("%s ejects the medium" % self.name)
        return super().eject()

    def system(self):
        """With the hardware of `machine.json`, or with what its `reported` says instead."""
        spec = self.machine.spec
        spec.update(spec["reported"])
        self.uuid = spec["uuid"]
        self.ports = {str(number): {"MACAddress": nic["mac"].upper()} for number, nic in enumerate(spec["nics"], 1)}
        drives = ["/redfish/v1/Chassis/1/Drives/Disk%d" % number for number in range(len(spec["disks"]))]
        self.more = {fake.SYSTEM + "/Storages": {"Members": [{"@odata.id": fake.SYSTEM + "/Storages/1"}]},
                     fake.SYSTEM + "/Storages/1": {"Drives": [{"@odata.id": path} for path in drives]},
                     # An iBMC leaves the WWN out, and rounds the size.
                     **{path: {"Name": path.rpartition("/")[2], "SerialNumber": one["serial"], "MediaType": "SSD",
                               "CapacityBytes": one["size"] // 10 ** 9 * 10 ** 9, "Status": {"State": "Enabled"}}
                        for path, one in zip(drives, spec["disks"])}}
        return dict(super().system(), SerialNumber=spec["serial"], Storages={"@odata.id": fake.SYSTEM + "/Storages"})

    def answer(self, method, path, headers, body):
        found = super().answer(method, path, headers, body)
        if method != "GET" or found and found[0] != 200:
            say("%s %s %s %s -> %s" % (self.name, method, path, body.decode(), found and found[0]))
        return found


def serve(bmc):
    """At its own address and the usual port."""
    place = (NAMES["bmc-" + bmc.name], 443)

    class Server(fake.Server):
        def server_bind(self):
            self.server_address = place
            super().server_bind()

    return Server(lambda handler, method, path, body: bmc.answer(method, path, handler.headers, body), *authority.server("bmc", "bmc-" + bmc.name))


if __name__ == "__main__":
    all_of_them = [Bmc(name) for name in HOSTS]
    servers = [serve(bmc) for bmc in all_of_them]
    say("ready")
    while True:
        time.sleep(1)
        for bmc in all_of_them:
            with bmc.lock:
                bmc.settle()
            if bmc.running and bmc.machine.process and int(time.time()) % 5 == 0:
                try:
                    bmc.machine.film()
                except (OSError, RuntimeError, subprocess.SubprocessError):
                    pass  # it just ended
