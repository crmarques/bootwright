"""A running system for the tests: a namespace of this host with a system made of files. The way there is the real one of
`bootwright.ssh`; only the program `ssh` and the programs of RHEL are replaced.
"""

import json
import os
import pathlib
import re
import subprocess
import tempfile
import unittest

from support import MACS, MIB, UUID, Machine, call_for, key, quiet

from MachineOS import main
from bootwright import network, ssh
from bootwright.call import Failure

NAMESPACE = subprocess.run(["unshare", "--map-root-user", "--mount", "--uts", "true"], capture_output=True).returncode == 0
ROOT = {"serialNumber": "ROOT1", "wwn": "0x5000000000000001", "sizeBytes": 64 * MIB}
SSH = r"""#!/bin/sh
# `ssh -F <config> <name> <command>`, to the system below `$FAKE`.
if [ -e "$FAKE/off" ]; then echo "ssh: connect to host 192.0.2.10 port 22: No route to host" >&2; exit 255; fi
if [ -s "$FAKE/down" ]; then sed -i 1d "$FAKE/down"; echo "ssh: connect to host 192.0.2.10 port 22: Connection refused" >&2; exit 255; fi
if [ -e "$FAKE/another-key" ]; then echo "Host key verification failed." >&2; exit 255; fi
if [ -e "$FAKE/refused" ]; then echo "lifecycle@192.0.2.10: Permission denied (publickey)." >&2; exit 255; fi
exec unshare --map-root-user --mount --uts --propagation private -- /bin/sh "$FAKE/enter" "$4"
"""
# One program for all mounts, because each command to the system makes them again.
MOUNTS = "".join("%s %s none %s 0 0\n" % one for one in (
    *(("/dev/" + name, "$FAKE/dev/" + name, "bind") for name in ("null", "zero", "urandom")),
    *(("$FAKE/" + name, "/" + name, "rbind") for name in ("etc", "root", "run", "boot", "sys", "dev")),
    ("$FAKE/boot-id", "/proc/sys/kernel/random/boot_id", "bind"), ("$FAKE/fips", "/proc/sys/crypto/fips_enabled", "bind")))
ENTER = r"""
hostname "$(cat "$FAKE/name")"
mount --all --fstab "$FAKE/fstab"
export PATH="$FAKE/rhel:/usr/bin:/usr/sbin" SSH_CONNECTION="192.0.2.9 40000 192.0.2.10 22"
# A look can begin before the system is down, and then its connection breaks too.
if [ -e "$FAKE/cut" ]; then rm "$FAKE/cut"; sleep 1 | timeout --signal=KILL 0.8 /bin/sh -c "$1"; exit 255; fi
exec /bin/sh -c "$1"
"""
RHEL = r"""#!/bin/sh
name=${0##*/}
[ "$1" = show ] || echo "$name $*" >> "$FAKE/calls"
fail() { echo "$1" >&2; exit "${2:-1}"; }
[ ! -e "$FAKE/fail/$name" ] || [ "$1" = show ] || fail "$name: made to fail" 4
rules=$FAKE/rules
case "$name $1" in
"systemd-run "*)
    while [ "$1" != /usr/bin/python3 ]; do [ "$1" = --unit ] && unit=$2; shift; done
    echo ended > "$FAKE/units/$unit"
    for folder; do :; done
    "$@" > "$folder/output" 2>&1; exit 0 ;;
"systemctl show") unit=${2%.service}
    case "$(cat "$FAKE/units/$unit" 2>/dev/null)" in
    running) echo ends > "$FAKE/units/$unit"; printf 'ActiveState=active\nSubState=running\n'; exit 0 ;;
    ends) echo ended > "$FAKE/units/$unit"; mv "$FAKE/late" "$FAKE/run/bootwright-work/$unit/result.json" ;;
    esac
    if [ -e "$FAKE/units/$unit" ]; then printf 'ActiveState=active\nSubState=exited\nResult=success\n'; else printf 'ActiveState=inactive\nSubState=dead\nResult=success\n'; fi ;;
"systemctl stop") rm -f "$FAKE/units/${2%.service}" ;;
"systemctl is-active") grep -qx "$2" "$FAKE/active" && echo active || fail inactive 3 ;;
"systemctl is-enabled") grep -qx "$2" "$FAKE/enabled" && echo enabled || fail disabled 1 ;;
"systemctl enable") shift; for one; do grep -qx "$one" "$FAKE/enabled" || echo "$one" >> "$FAKE/enabled"; done ;;
"systemctl disable") grep -qx "$2" "$FAKE/enabled" || fail "Failed to disable unit: Unit file $2.service does not exist."
    grep -vx "$2" "$FAKE/enabled" > "$FAKE/enabled.new"; mv "$FAKE/enabled.new" "$FAKE/enabled" ;;
"systemctl --no-block")
    if [ "$2" = poweroff ]; then touch "$FAKE/off"; else
        cp /proc/sys/kernel/random/uuid "$FAKE/boot-id"; printf '1\n2\n' > "$FAKE/down"; if [ -e "$FAKE/lost" ]; then touch "$FAKE/cut"
        # Above this program is the one that guards it, and above that the shell of the connection.
        kill -9 "$(sed -n 's/^PPid:[^0-9]*//p' "/proc/$PPID/status")"; fi; fi ;;
"nmstatectl rollback") rm -f "$FAKE/pending"; exit 1 ;;
"nmstatectl apply") cp "$4" "$FAKE/pending"; printf '1\n2\n3\n' > "$FAKE/down"
    echo "[INFO] Created checkpoint /org/freedesktop/NetworkManager/Checkpoint/7" >&2 ;;
"nmstatectl commit") [ "$2" = /org/freedesktop/NetworkManager/Checkpoint/7 ] && [ -e "$FAKE/pending" ] || fail "no such checkpoint"
    mv "$FAKE/pending" "$FAKE/running" ;;
"nmstatectl show") cat "$FAKE/running" ;;
"subscription-manager identity") [ -e /etc/pki/consumer/cert.pem ] || fail "This system is not yet registered."
    printf 'system identity: 11111111-2222\nname: store-01\norg name: Example\norg ID: Example_Org\nenvironment name: Library/rhel-9-view\n' ;;
"subscription-manager repos") if [ "$2" = --list-enabled ]; then sed 's/^/Repo ID:   /' "$FAKE/repositories"; else
        shift; for one; do echo "${one#--enable=}" >> "$FAKE/repositories"; done; fi ;;
"subscription-manager release") if [ "$2" = --list ]; then cat "$FAKE/releases"; fi ;;
"subscription-manager unregister") [ ! -e "$FAKE/satellite-off" ] || fail "Network error, unable to connect to server." 70
    [ -e "$FAKE/stays" ] || rm /etc/pki/consumer/cert.pem ;;
"firewall-cmd --permanent") case $2 in
    --list-rich-rules) cat "$rules" ;;
    --add-rich-rule=*) echo "${2#--add-rich-rule=}" >> "$rules" ;;
    --remove-rich-rule=*) grep -vxF "${2#--remove-rich-rule=}" "$rules" > "$rules.new"; mv "$rules.new" "$rules" ;;
    esac ;;
"firewall-cmd --reload") cp "$rules" "$rules.active" ;;
"firewall-cmd --list-rich-rules") cat "$rules.active" ;;
"dnf --cacheonly") printf 'Installed Environment Groups:\n   Minimal Install (minimal-environment)\nInstalled Groups:\n   Container Management (container-management)\n' ;;
"rpm "*) for package; do :; done; [ "$package" = podman ] ;;
"getenforce "*) cat "$FAKE/selinux" ;;
"update-crypto-policies "*) echo FIPS ;;
"sshd -T") printf 'port 22\npasswordauthentication no\nkbdinteractiveauthentication no\npermitrootlogin no\n' ;;
"passwd "*) echo "root LK 2026-01-01 0 99999 7 -1" ;;
"findmnt "*) echo /dev/mapper/rhel-root ;;
"lsblk "*) printf '/dev/mapper/rhel-root lvm xfs\n/dev/mapper/luks-1 crypt LVM2_member\n/dev/sda2 part %s\n/dev/%s disk \n' "$(cat "$FAKE/luks")" "$(cat "$FAKE/below")" ;;
"blockdev "*) exec stat -Lc %s "$2" ;;
"clevis "*) echo "1: tpm2 '{}'" ;;
"cryptsetup isLuks") [ -s "$FAKE/luks" ] && [ ! -e "$FAKE/wiped" ] ;;
"cryptsetup erase") [ ! -e "$FAKE/wiped" ] || fail "Device $4 is not a valid LUKS device." ;;
"wipefs --all") [ "${3#/dev/sda}" = 2 ] && touch "$FAKE/wiped"; exec /usr/bin/wipefs "$@" ;;
"wipefs "*) exec /usr/bin/wipefs "$@" ;;
esac
"""


@unittest.skipUnless(NAMESPACE, "this host does not let a normal account make a namespace, so there is no system to work on")
class Case(unittest.TestCase):
    def setUp(self):
        self.log = quiet(self)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name) / "machine"
        self.machine = Machine(self.folder)
        for name in ("rhel", "units", "root", "run", "boot"):
            (self.folder / name).mkdir()
        self.machine.write("boot/bootwright-owner.json", json.dumps({"owner": "0123456789abcdef/Machine/store-01", "installed": key("host")}))
        for name in ("null", "zero", "urandom"):
            self.machine.write("dev/" + name, b"")
        self.machine.disk("sda", "ROOT1", ROOT["wwn"], partitions=("sda1", "sda2"))
        self.machine.disk("sdb", "DATA1", size=32 * MIB)
        for name in ("sda", "sda1", "sdb"):
            self.machine.sign(name)
        self.call = self.made_call("create")
        for name, text in {
                "enter": ENTER, "fstab": MOUNTS, "ssh": SSH, "name": "store-01.example.com", "boot-id": "first", "fips": "1", "selinux": "Enforcing", "below": "sda",
                "luks": "crypto_LUKS", "enabled": "sshd\npodman.socket", "active": "firewalld", "rules": b"", "rules.active": b"",
                "repositories": "baseos-9", "releases": "Available Releases\n9.7\n9.8\n9", "running": json.dumps(network.document(self.call, "store-01")),
                "etc/passwd": "root:x:0:0::/root:/bin/sh", "etc/group": "root:x:0:", "etc/os-release": 'ID="rhel"\nVERSION_ID="9.8"', "etc/locale.conf": "LANG=en_US.UTF-8\nLC_TIME=pt_BR.UTF-8",
                "etc/vconsole.conf": 'KEYMAP="us"', "etc/chrony.conf": "# server no\nserver 192.0.2.123 iburst", "etc/pki/consumer/cert.pem": "a certificate",
                "etc/rhsm/rhsm.conf": "[server]\nhostname = satellite.example.com\n[rhsm]"}.items():
            self.machine.write(name, text)
        (self.folder / "etc/localtime").symlink_to("../usr/share/zoneinfo/Etc/UTC")
        (self.folder / "ssh").chmod(0o755)
        tools = self.machine.write("rhel.sh", RHEL)
        tools.chmod(0o755)
        for name in set(re.findall(r'^"([a-z-]+) ', RHEL, re.M)) | {"cryptsetup", "umount"}:
            (self.folder / "rhel" / name).symlink_to(tools)
        keyscan = self.machine.write("keyscan", "#!/bin/sh\necho '192.0.2.10 %s'" % key("other"))
        keyscan.chmod(0o755)
        for place, name, value in ((ssh, "SSH", str(self.folder / "ssh")), (ssh, "KEYSCAN", str(keyscan)), (ssh, "PAUSES", (0.01, 0.01)), (ssh, "EVERY", 0.01), (ssh, "LOST", 0)):
            self.addCleanup(setattr, place, name, getattr(place, name))
            setattr(place, name, value)
        self.addCleanup(os.environ.pop, "FAKE", None)
        os.environ["FAKE"] = str(self.folder)
        # `run` gives a program only a few variables, so the fake `ssh` gets the folder by its text.
        for name in ("ssh", "enter", "fstab", "rhel.sh"):
            path = self.folder / name
            path.write_text(path.read_text().replace("$FAKE", str(self.folder)))
        until = main.waiting.until
        self.addCleanup(setattr, main.waiting, "until", until)
        main.waiting.until = lambda *arguments, **options: until(*arguments, **{
            **options, "every": 0.01, "limit": min(options.get("limit") or 9, 0.3 if options.get("code") == "os.not-proved" else 9)})

    def made_call(self, operation, host_key=True, **fields):
        found = {"nativeID": UUID.upper(), "macAddresses": sorted(MACS.values()), "rootDisk": ROOT}
        return call_for(operation, inputs={"hostKey": key("host")} if host_key else {}, record=fields.pop("record", found), hosts={"store-01": {
            "address": "192.0.2.10", "port": 22, "user": "root", "keyFile": "/private/key", "hostKey": key("host")}}, **fields)

    def mark(self):
        file = self.folder / "etc/bootwright/owner.json"
        return json.loads(file.read_text())["owner"] if file.exists() else None

    def said(self, *names):
        return self.machine.calls(*names)

    def fails(self, code, function, call):
        with self.assertRaises(Failure) as raised:
            function(call)
        self.assertEqual(code, raised.exception.code, raised.exception)
        return raised.exception
