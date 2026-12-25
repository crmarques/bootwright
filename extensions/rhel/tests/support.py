"""What the tests of this extension share: a synthetic input, an artifact server, and a machine made of files."""

import copy
import functools
import http.server
import importlib.util
import io
import json
import os
import pathlib
import re
import shutil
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

MIB = 1 << 20
UUID = "4c4c4544-0042-3510-8054-b7c04f4d3332"
MACS = {"eno1": "02:00:00:00:00:01", "eno2": "02:00:00:00:00:02"}
SECRETS = {"organization": {"token": "Example_Org\n"}, "activation": {"token": "key-9f3a\n"},
           "recovery": {"token": "correct-horse-battery\n"}, "satellite-ca": {"ca.crt": ""}, "login": {
               "ssh-publickey": "", "ssh-privatekey": "not used"}}


@functools.lru_cache(maxsize=None)
def made():
    """One certificate for 127.0.0.1 and `localhost`, and two SSH keys, for all tests of a file."""
    folder = tempfile.mkdtemp(prefix="rhel-test-")
    unittest.addModuleCleanup(shutil.rmtree, folder)
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "2",
                    "-subj", "/CN=test", "-addext", "subjectAltName=IP:127.0.0.1,DNS:localhost", "-keyout", folder + "/tls.key",
                    "-out", folder + "/tls.crt"], check=True, capture_output=True)
    for name, kind in (("host", "ecdsa"), ("other", "ecdsa"), ("old", "ed25519")):
        subprocess.run(["ssh-keygen", "-q", "-t", kind, "-N", "", "-C", "a comment", "-f", folder + "/" + name], check=True)
    return pathlib.Path(folder)


def key(name):
    return " ".join((made() / (name + ".pub")).read_text().split()[:2])


def objects(**changes):
    """The objects of one physical machine with a bond and a VLAN. `changes` go into the spec of its `MachineOS`."""
    system = {
        "extension": "rhel", "version": "9.8", "image": {"file": "", "sha256": ""},
        "artifactServer": {"serverRef": "files", "endpointRef": "machines"}, "ntp": [{"serverRef": "time"}],
        "localization": {"language": "en_US.UTF-8", "formats": "pt_BR.UTF-8", "keyboard": "us", "timezone": "Etc/UTC"},
        "packages": {"install": ["podman", "@Container Management"]}, "services": {"enabled": ["podman.socket"], "disabled": ["kdump"]},
        "security": {"firewall": {"enabled": True}, "fips": {"enabled": True}, "ssh": {"allowedCIDRs": ["192.0.2.128/25"], "allowedMachineRefs": ["ops"]},
                     "diskEncryption": {"unlock": {"tpm2": {}}, "recoveryPassphraseRef": "recovery"}},
        "config": {"subscription": {"satellite": {"hostname": "satellite.example.com", "trustBundleRef": "satellite-ca"},
                                    "organizationRef": "organization", "activationKeyRef": "activation",
                                    "repositories": ["extras-9"]}, "packages": {"excludeDocs": True, "installWeakDeps": False}},
        **changes}
    nmstate = {
        "interfaces": [
            {"name": "eno1", "type": "ethernet", "state": "up", "mtu": 9000}, {"name": "eno2", "type": "ethernet", "state": "up"},
            {"name": "bond0", "type": "bond", "state": "up", "ipv4": {"enabled": False}, "link-aggregation": {
                "mode": "active-backup", "options": {"miimon": 100, "all_slaves_active": True}, "port": ["eno1", "eno2"]}},
            {"name": "bond0.20", "type": "vlan", "state": "up", "unknown-key": "stays", "vlan": {"base-iface": "bond0", "id": 20}}],
        "routes": {"config": [{"destination": "0.0.0.0/0", "next-hop-interface": "bond0.20", "next-hop-address": "192.0.2.1"}]}}
    return {name: {"spec": spec} for name, spec in {
        "MachineOS/rhel-9": system,
        "BareMetalHost/host-01": {"nics": [{"name": name, "macAddress": mac.upper()} for name, mac in MACS.items()]},
        "MachineNetworkConfig/bonded": {"dns": [{"serverRef": "dns"}], "nmstate": nmstate},
        "DNSServer/dns": {"address": "192.0.2.53"}, "NTPServer/time": {"address": "192.0.2.123"},
        "Network/machines": {"vlan": 20, "ipv4": {"cidr": "192.0.2.0/24", "gateway": "192.0.2.1"}},
        "Network/elsewhere": {"siteRefs": ["far"], "ipv4": {"cidr": "192.0.2.0/25"}},
        "ArtifactServer/files": {"machineRef": "controller", "port": 8443, "endpoints": [
            {"name": "other", "addressRef": "fqdn"}, {"name": "machines", "addressRef": "inside"}]},
        "Machine/controller": {"network": {"contacts": [
            {"name": "fqdn", "address": "controller.example.com"}, {"name": "inside", "address": "192.0.2.9"}]}},
        "Machine/ops": {"network": {"addresses": [{"name": "a", "address": "198.51.100.7", "interface": "eth0"}],
                                    "contacts": [{"name": "fqdn", "address": "ops.example.com"}]}},
        "MachineProvider/virtual": {"machineProfiles": [{"name": "small", "diskGiB": 1}]},
        "Secret/login": {"type": "sshKeyPair", "generate": {"keyType": "ecdsaP256"}},
        "Proxy/way": {"httpsProxy": "http://proxy.example.com:3128"}}.items()}


def machine(**hardware):
    return {"siteRef": "near", "os": {"install": {"osRef": "rhel-9", "keyPairRef": "login"}},
            "hardware": hardware or {"hostRef": "host-01", "rootDisk": {
                "wwn": "0x5000000000000001", "serialNumber": "ROOT1", "sizeBytes": 64 * MIB, "onInstall": "overwrite"}},
            "network": {"configRef": "bonded", "addresses": [{"name": "main", "address": "192.0.2.10", "interface": "bond0.20"}]}}


def call_for(operation, spec=None, **fields):
    from bootwright.testing import FakeCall
    secrets = copy.deepcopy(SECRETS)
    secrets["satellite-ca"]["ca.crt"] = (made() / "tls.crt").read_text()
    secrets["login"]["ssh-publickey"] = key("other") + " somebody@example.com\n"
    fields.setdefault("objects", objects())
    fields.setdefault("secrets", secrets)
    call = FakeCall(operation, "Machine/store-01", spec=spec or machine(), **fields)
    unittest.addModuleCleanup(call._folder.cleanup)
    call.object["facts"] = {"name": "store-01", "fqdn": "store-01.example.com", "address": "192.0.2.10"}
    return call


def quiet(test):
    """Keeps the log of the module out of the output of the tests, and gives it."""
    test.addCleanup(setattr, sys, "stderr", sys.stderr)
    sys.stderr = io.StringIO()
    return sys.stderr


class Server:
    """An artifact server: the files of one folder below a random path, reports, and the access log of SERVICES-81."""

    def __init__(self, test, folder):
        self.path, self.folder, self.log = "0123456789abcdef", pathlib.Path(folder), pathlib.Path(folder) / "access.log"
        self.answers, self.requests, self.date = {}, [], None  # `answers` holds another status for a path
        server = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                path, _, query = self.path.partition("?")
                name = path[len(server.path) + 2:] if path.startswith("/" + server.path + "/") else None
                file = server.folder / (name or "none")
                status = server.answers.get(name) or (204 if name and name.startswith("report/") else 200 if file.is_file() else 404)
                body = file.read_bytes() if status == 200 else b""
                self.send_response(status)
                if status != 204:
                    self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                server.requests.append(self.path)
                server.write(name, status, query, len(body))

            def date_time_string(self, timestamp=None):
                return server.date or super().date_time_string(timestamp)

            def log_message(self, *_):
                pass

        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(made() / "tls.crt", made() / "tls.key")
        self.http = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.http.socket = context.wrap_socket(self.http.socket, server_side=True)
        threading.Thread(target=self.http.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True).start()
        test.addCleanup(self.stop)
        self.url = "https://127.0.0.1:%d/%s" % (self.http.server_port, self.path)

    def stop(self):
        self.http.shutdown()
        self.http.server_close()

    def write(self, name, status, query="", size=0):
        with open(self.log, "a", encoding="utf-8") as stream:
            stream.write(json.dumps({"time": time.strftime("%Y-%m-%dT%H:%M:%S+00:00", time.gmtime()), "client": "192.0.2.10", "method": "GET",
                                     "path": "/%s/%s" % (self.path, name), "query": query, "range": "", "status": str(status),
                                     "bytes": str(size)}) + "\n")

    def reports(self):
        """What arrived, as `(stage, members)`."""
        found = []
        for request in self.requests:
            stage = re.fullmatch(r"/%s/report/([a-z]+)(?:\?(.*))?" % self.path, request)
            if stage:
                found.append((stage[1], json.loads(urllib.parse.unquote(stage[2])) if stage[2] else {}))
        return found


# --- A machine of files, for the program that runs in the installer ---------------------------------------------------

TOOLS = r"""#!/bin/sh
# Every program of the installer that the tests replace. `$FAKE` is the folder of the machine.
name=${0##*/}
echo "$name $*" >> "$FAKE/calls"
if [ -e "$FAKE/fail/$name" ]; then echo "$name: made to fail" >&2; exit 1; fi
case $name in
blockdev) if [ "$1" = --getsize64 ]; then exec stat -Lc %s "$2"; fi ;;
mount) # The content of a partition stands in `mounts/<name>`.
    from=$FAKE/mounts/$(basename "$3"); [ -d "$from" ] || { echo "wrong fs type" >&2; exit 32; }
    cp "$from"/* "$4"/ 2>/dev/null; : ;;
umount) rm -f "$1"/* ;;
findmnt) cat "$FAKE/findmnt" ;;
lsblk) cat "$FAKE/lsblk" ;;
dmsetup) # `remove <volume>`: it goes away when nothing has it open.
    [ -e "$FAKE/open/$2" ] && { echo "Device or resource busy" >&2; exit 1; }
    find "$FAKE/sys/class/block/"*/holders "$FAKE/sys/devices" -name "$(cat "$FAKE/dm/$2")" -path '*holders*' -delete ;;
ssh-keygen) exec /usr/bin/ssh-keygen "$1" "$2" "$FAKE/system$3" ;;
clevis)
    case $2 in
    bind) cat > "$FAKE/bound"; [ "$(cat "$FAKE/bound")" = "correct-horse-battery" ] || exit 1 ;;
    list) echo "1: tpm2 '{\"hash\":\"sha256\"}'" ;;
    pass) printf 'slot-key' ;;
    esac ;;
cryptsetup) [ "$(cat)" = slot-key ] || exit 2 ;;
esac
"""


class Machine:
    """`/sys`, `/proc`, `/dev` and the programs of a machine that starts the installer."""

    def __init__(self, folder):
        self.folder = pathlib.Path(folder)
        for name in ("bin", "sys/class/net", "sys/class/block", "sys/devices", "proc/self", "dev/disk/by-id", "tmp", "etc", "fail", "open",
                     "mounts", "dm", "system/etc/ssh", "system/root", "system/boot"):
            (self.folder / name).mkdir(parents=True)
        self.write("sys/class/dmi/id/product_uuid", UUID.upper())
        self.write("sys/class/tpm/tpm0/tpm_version_major", "2")
        self.write("dev/tpmrm0", "")
        self.write("proc/self/mountinfo", "22 1 0:21 / / rw - overlay overlay rw\n"
                   "40 22 0:99 / %s/system/boot rw - xfs /dev/root2 rw" % self.folder)
        self.held = []  # the reasons that stay on the console
        self.settled = []  # what `/boot` of the new system held each time that it was frozen
        self.write("proc/swaps", "Filename Type Size Used Priority")
        tools = self.folder / "tools"
        tools.write_text(TOOLS)
        tools.chmod(0o755)
        for name in ("blockdev", "mount", "umount", "findmnt", "lsblk", "dmsetup", "ssh-keygen", "clevis", "cryptsetup", "nmcli", "systemctl",
                     "udevadm", "restorecon", "dracut"):
            (self.folder / "bin" / name).symlink_to(tools)
        for name, mac in MACS.items():
            self.nic(name, mac)

    def write(self, name, content):
        path = self.folder / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content if isinstance(content, bytes) else (content + "\n").encode())
        return path

    def nic(self, name, mac, driver="ixgbe", kind=1, of=""):
        """`kind` is the hardware type of Linux, and `of` the port of a virtual function."""
        self.write("sys/class/net/%s/address" % name, mac)
        self.write("sys/class/net/%s/type" % name, str(kind))
        if of:
            self.write("sys/class/net/%s/device/physfn/net/%s/type" % (name, of), "1")
        (self.folder / "sys/bus/drivers" / driver).mkdir(parents=True, exist_ok=True)
        self.write("sys/class/net/%s/device/uevent" % name, "")
        (self.folder / "sys/class/net" / name / "device/driver").symlink_to(self.folder / "sys/bus/drivers" / driver)

    def disk(self, name, serial="", wwn="", size=64 * MIB, model="EXAMPLE", bus="pci0000:00/0000:00:17.0/host0", links=(), partitions=()):
        """A disk that is a sparse file. `partitions` are files of their own."""
        base = "sys/devices/%s/block/%s" % (bus, name)
        number = len(list((self.folder / "sys/class/block").iterdir())) * 16
        for key_, value in (("removable", "0"), ("ro", "0"), ("hidden", "0"), ("dev", "8:%d" % number), ("device/model", model + "   ")):
            self.write(base + "/" + key_, value)
        if name.startswith("nvme"):
            self.write(base + "/device/serial", serial + "   ")
            self.write(base + "/device/transport", "pcie")
            self.write(base + "/wwid", wwn)
        elif serial:
            page = b"\0\x80" + len(serial).to_bytes(2, "big") + serial.encode()
            self.write(base + "/device/vpd_pg80", page)
            self.write(base + "/device/wwid", wwn.replace("0x", "naa."))
        (self.folder / base / "holders").mkdir()
        (self.folder / "sys/class/block" / name).symlink_to(self.folder / base)
        for number_, part in enumerate(partitions, 1):
            self.write("%s/%s/partition" % (base, part), str(number_))
            self.write("%s/%s/dev" % (base, part), "8:%d" % (number + number_))
            (self.folder / base / part / "holders").mkdir()
            (self.folder / "sys/class/block" / part).symlink_to(self.folder / base / part)
        for file in (name, *partitions):
            with open(self.folder / "dev" / file, "wb") as stream:
                stream.truncate(size)
        for link in links or (["wwn-" + wwn] if wwn.startswith("0x") else []):
            (self.folder / "dev/disk/by-id" / link).symlink_to("../../" + name)

    def sign(self, name):
        """Puts a real signature on a disk."""
        subprocess.run(["mkswap", str(self.folder / "dev" / name)], check=True, capture_output=True)

    def signed(self, name):
        shown = subprocess.run(["wipefs", "--no-act", "--noheadings", "--output", "TYPE", str(self.folder / "dev" / name)],
                               check=True, capture_output=True, text=True)
        return shown.stdout.split()

    def calls(self, *names):
        file = self.folder / "calls"
        return [line for line in (file.read_text().splitlines() if file.exists() else []) if line.split()[0] in names]

    def name_behind(self, stream):
        """A disk is a file here, so its inode stands for the number that Linux ties to the name."""
        return next(file.name for file in (self.folder / "dev").iterdir()
                    if file.is_file() and file.stat().st_ino == os.fstat(stream.fileno()).st_ino)

    def installer(self):
        """The program of the installer, new for each start, with the folders of this machine."""
        spec = importlib.util.spec_from_file_location("installer_under_test", HERE.parent / "lib" / "installer.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for name, path in (("SYS", "sys"), ("PROC", "proc"), ("DEV", "dev"), ("ROOT", ""), ("LOGS", "tmp"), ("SYSTEM", "system"),
                           ("RUN", "run/bootwright"), ("PROFILES", "run/profiles")):
            setattr(module, name, str(self.folder / path))
        module.enter, module.PAUSE = lambda: None, 0.01
        module.really_hold, module.hold = module.hold, lambda data, stop: self.held.append(stop.message)
        module.settle = lambda place: self.settled.append({file.name: file.read_text() for file in pathlib.Path(place).iterdir()})
        module.name_behind = self.name_behind
        module.rhsm = {}
        module.set_rhsm = module.rhsm.update
        return module
