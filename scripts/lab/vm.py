"""One virtual machine: its folder, its disks, its TPM and its QEMU process. Nothing here knows Bootwright.

    python3 vm.py <machine> [an ISO file for its CD drive]... [-- more words for QEMU]      runs it until it is off
"""

import hashlib
import json
import os
import shutil
import socket
import subprocess
import sys
import time

from place import HOME, MACHINES

# The builds of 2 MB do not talk to a TPM. These write into its registers what they start, as real firmware does.
FIRMWARE = "/usr/share/edk2/ovmf/OVMF_%s_4M.qcow2"
# The keys of a US keyboard, and what each one gives together with Shift.
KEYS = dict(zip("-=[];'`\\,./ \n", "minus equal bracket_left bracket_right semicolon apostrophe grave_accent backslash "
                "comma dot slash spc ret".split()))
SHIFTED = dict(zip('_+{}:"~|<>?)!@#$%^&*(', "-=[];'`\\,./0123456789"))


class Monitor:
    """A control connection (QMP) to a QEMU process."""

    def __init__(self, path, patience=0):
        self.socket, end = socket.socket(socket.AF_UNIX), time.monotonic() + patience
        while True:
            try:
                self.socket.connect(str(path))
                break
            except OSError:
                if time.monotonic() > end:
                    raise
                time.sleep(0.1)
        self.stream, self.events = self.socket.makefile("rw"), []
        self.stream.readline()
        self.ask("qmp_capabilities")

    def ask(self, command, **arguments):
        self.stream.write(json.dumps({"execute": command, "arguments": arguments}) + "\n")
        self.stream.flush()
        for line in self.stream:
            answer = json.loads(line)
            if "event" in answer:
                self.events.append(answer)
            elif "error" in answer:
                raise RuntimeError(answer["error"]["desc"])
            else:
                return answer["return"]
        raise RuntimeError("the machine is gone")

    def coming(self):
        """Every event until the process ends."""
        yield from self.events
        for line in self.stream:
            yield json.loads(line)

    def close(self):
        self.stream.close()
        self.socket.close()


class Machine:
    """Its hardware is in `machine.json` in its folder. Change that file while the machine is off."""

    def __init__(self, name):
        if name not in MACHINES:
            sys.exit("The lab has no machine `%s`, only %s." % (name, ", ".join(MACHINES)))
        self.name, self.folder = name, HOME / "machines" / name
        self.folder.mkdir(parents=True, exist_ok=True)
        if not (self.folder / "machine.json").exists():
            (self.folder / "machine.json").write_text(json.dumps(MACHINES[name], indent=1) + "\n")
        self.process = None

    @property
    def spec(self):
        return json.loads((self.folder / "machine.json").read_text())

    def disk(self, one):
        """The file of a disk. A new one is empty, and takes no space for what nobody wrote."""
        file = self.folder / (one["serial"] + ".raw")
        if not file.exists():
            file.touch()
            os.truncate(file, one["size"])
        return file

    def run(self, boot, *more):
        """From power on to power off. After a restart by the guest the firmware asks `boot()` again: that gives the
        media, each a file or an address, and whether the first of them comes before the disks."""
        while self.start(*boot(), *more) == "guest-reset":
            pass

    def start(self, media, medium_first, *more):
        """One life of the process. Gives the reason of its end."""
        spec, helpers, folder = self.spec, [], self.folder
        for name in ("events.qmp", "people.qmp", "tpm.sock"):
            (folder / name).unlink(missing_ok=True)
        with open(folder / "qemu.log", "a") as log:
            log.write("\n%s start, media %s\n" % (time.strftime("%H:%M:%S"), media))
            log.flush()
            if spec["tpm"]:
                (folder / "tpm").mkdir(exist_ok=True)
                helpers.append(subprocess.Popen(
                    ["swtpm", "socket", "--tpm2", "--tpmstate", "dir=%s" % (folder / "tpm"), "--ctrl",
                     "type=unixio,path=%s" % (folder / "tpm.sock"), "--flags", "startup-clear"], stdout=log, stderr=log))
                while not (folder / "tpm.sock").exists():
                    time.sleep(0.05)
            drives = []
            for number, medium in enumerate(media):
                drives.append(str(medium))
                if str(medium).startswith("https:"):
                    # The drive reads the file live from the server, as the virtual CD of a hardware controller does.
                    # Without an end for a request, a server that lost its power would stop the whole machine.
                    place = folder / ("cd-%d.sock" % number)
                    place.unlink(missing_ok=True)
                    helpers.append(subprocess.Popen(
                        ["nbdkit", "--foreground", "--readonly", "--unix", str(place), "--filter=log", "curl",
                         "url=" + medium, "sslverify=false", "user-agent=virtual-media", "timeout=30",
                         "logfile=%s" % (folder / ("cd-%d.log" % number))], stdout=log, stderr=log))
                    drives[-1] = "nbd+unix:///?socket=%s" % place
                    while not place.exists() and helpers[-1].poll() is None:
                        time.sleep(0.05)
            for number, nic in enumerate(spec["nics"], 1):
                subprocess.run(["ip", "link", "set", tap(self.name, number), *(["master", "lab"] if nic["cable"] else ["nomaster"]),
                                "up"], check=True)
            command = self.command(spec, drives, medium_first) + list(more)
            log.write(" ".join(command) + "\n")
            log.flush()
            self.process = subprocess.Popen(command, stdout=log, stderr=log)
            try:
                return self.watch()
            finally:
                self.process.wait()
                self.process = None
                for helper in helpers:
                    helper.terminate()
                    helper.wait()

    def watch(self):
        """Reads the events until the end, and keeps a picture of the screen each time it changed."""
        try:
            monitor = Monitor(self.folder / "events.qmp", patience=20)
        except OSError:
            return "no start"
        for number, nic in enumerate(self.spec["nics"], 1):
            if not nic["cable"]:
                monitor.ask("set_link", name="port%d" % number, up=False)
        reason = "crash"
        for event in monitor.coming():
            if event.get("event") == "SHUTDOWN":
                reason = event["data"]["reason"]
        monitor.close()
        with open(self.folder / "qemu.log", "a") as log:
            log.write("%s end: %s\n" % (time.strftime("%H:%M:%S"), reason))
        return reason

    def command(self, spec, drives, medium_first):
        folder = self.folder
        if not (folder / "firmware.qcow2").exists():
            shutil.copy(FIRMWARE % "VARS", folder / "firmware.qcow2")
        words = [
            "qemu-system-x86_64", "-name", self.name, "-machine", "q35,accel=kvm", "-cpu", "host", "-smp", str(spec["cpus"]),
            "-m", "%dM" % spec["memory"], "-uuid", spec["uuid"], "-nodefaults", "-vga", "std", "-display", "none",
            "-smbios", "type=1,manufacturer=Example,product=%s,serial=%s" % (spec["product"], spec["serial"]),
            "-drive", "if=pflash,unit=0,format=qcow2,readonly=on,file=" + FIRMWARE % "CODE",
            "-drive", "if=pflash,unit=1,format=qcow2,file=%s" % (folder / "firmware.qcow2"),
            "-chardev", "file,id=serial,append=on,path=%s" % (folder / "serial.log"), "-serial", "chardev:serial",
            "-qmp", "unix:%s,server=on,wait=off" % (folder / "events.qmp"),
            "-qmp", "unix:%s,server=on,wait=off" % (folder / "people.qmp"),
            "-no-reboot", "-rtc", "base=utc", "-device", "virtio-rng-pci",
            # Memory that the machine no longer uses goes back to this host.
            "-device", "virtio-balloon-pci,free-page-reporting=on", "-device", "virtio-scsi-pci,id=hba",
            "-device", "qemu-xhci,id=usb"]
        if spec["tpm"]:
            words += ["-chardev", "socket,id=tpm,path=%s" % (folder / "tpm.sock"), "-tpmdev", "emulator,id=tpm0,chardev=tpm",
                      "-device", "tpm-crb,tpmdev=tpm0"]
        for number, nic in enumerate(spec["nics"], 1):
            # The number of an onboard port in SMBIOS makes the names `eno1` and `eno2`, as on real servers.
            words += ["-netdev", "tap,id=net%d,ifname=%s,script=no,downscript=no" % (number, tap(self.name, number)),
                      "-device", "e1000e,id=port%d,netdev=net%d,mac=%s,romfile=" % (number, number, nic["mac"]),
                      "-smbios", "type=41,designation=Port %d,kind=ethernet,instance=%d,pcidev=port%d" % ((number,) * 3)]
        for number, one in enumerate(spec["disks"], 1):
            words += ["-drive", "if=none,id=disk%d,format=raw,cache=unsafe,discard=unmap,detect-zeroes=unmap,file=%s" % (
                number, self.disk(one))]
            # The first disk comes before a medium, unless the boot choice says otherwise.
            first = ",bootindex=1" * (number == 1)
            if one["kind"] == "nvme":
                # Linux does not take the WWN of an NVMe disk of QEMU. It knows such a disk by its serial number. So it can be
                # a root disk, and not a disk for Ceph. Without the zeros, QEMU makes a new UUID at each start.
                words += ["-device", "nvme,id=nvme%d,serial=%s%s" % (number, one["serial"], first),
                          "-device", "nvme-ns,bus=nvme%d,drive=disk%d,eui64=%s,uuid=%s" % (
                              number, number, one["wwn"], "00000000-0000-0000-0000-000000000000")]
            else:
                words += ["-device", "scsi-hd,bus=hba.0,scsi-id=%d,drive=disk%d,serial=%s,rotation_rate=1,wwn=%s%s" % (
                    number, number, one["serial"], one["wwn"], first)]
        for number, drive in enumerate(drives):
            words += ["-drive", "if=none,id=cd%d,media=cdrom,readonly=on,format=raw,file=%s" % (number, drive),
                      "-device", "usb-bot,id=cd-port%d,bus=usb.0" % number,
                      "-device", "scsi-cd,bus=cd-port%d.0,drive=cd%d" % (number, number)
                      + ",bootindex=0" * (medium_first and not number)]
        return words

    # For people and for the hardware controller.

    def tell(self, command, **arguments):
        monitor = Monitor(self.folder / "people.qmp")
        try:
            return monitor.ask(command, **arguments)
        finally:
            monitor.close()

    def type(self, text):
        """Types on the keyboard of the machine."""
        monitor = Monitor(self.folder / "people.qmp")
        for sign in text:
            plain = SHIFTED.get(sign, sign.lower())
            keys = ["shift"] * (plain != sign) + [KEYS.get(plain, plain)]
            monitor.ask("send-key", keys=[{"type": "qcode", "data": key} for key in keys], **{"hold-time": 20})
            time.sleep(0.04)
        monitor.close()

    def screen(self):
        """A picture of the screen now."""
        file = self.folder / "screen.png"
        self.tell("screendump", filename=str(file), format="png")
        return file

    def film(self):
        """Keeps the picture when it differs from the last one."""
        pictures = self.folder / "screens"
        pictures.mkdir(exist_ok=True)
        content = self.screen().read_bytes()
        digest = hashlib.sha256(content).hexdigest()
        if digest != getattr(self, "last", None):
            self.last = digest
            (pictures / time.strftime("%m%d-%H%M%S.png")).write_bytes(content)


def tap(name, number):
    """The name of the network device in the lab that a port is connected to."""
    return "%s-p%d" % (name, number)


if __name__ == "__main__":
    name, *words = sys.argv[1:] + ["--"]
    cut = words.index("--")
    Machine(name).run(lambda: (words[:cut], False), *words[cut + 1:-1])
