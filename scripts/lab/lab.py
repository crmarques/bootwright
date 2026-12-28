#!/usr/bin/env python3
"""A lab of virtual machines that look like physical ones, without root and without a change to this host. See README.md.

    lab.py up                              starts the network, the Satellite and the hardware controllers
    lab.py controller install|start|stop   the machine on which Bootwright runs
    lab.py build [commit [file]...]        makes `bootwright` from the last commit, and puts it on the controller; the
                                           files are taken from the worktree
    lab.py prepare [1|2|3|openshift]       brings the input for so many hosts to the controller, and does there everything
                                           before `apply`; three hosts have Ceph; `openshift` is a cluster of one node
    lab.py cache <image>...                fetches images ahead of time: a release of OpenShift, or others by digest
    lab.py status                          what runs, and how much memory it takes
    lab.py ssh <machine> [command]...      a shell or a command on the controller, or on a host with `--key <file>`
    lab.py copy <file>... <folder>         copies files to the controller
    lab.py screen <machine>                a picture of the screen
    lab.py type <machine> <text>           types the text and Enter on the keyboard of the machine
    lab.py key <machine> <key>...          presses these keys together, for example `ctrl b`
    lab.py power <host> <reset>            the power of a host, by its hardware controller: `On`, `ForceOff`,
                                           `GracefulShutdown`, `ForceRestart`
    lab.py fault [name [machine]]          lets the Satellite fail in one way, for all or for one; alone: it works again
    lab.py run <command>...                a command in the network of the lab
    lab.py down                            ends everything; a host that is on loses its power
"""

import os
import pathlib
import shutil
import signal
import subprocess
import sys
import time

import authority
from place import BMC_LOGIN, BOOT, CONTROLLER, DVD, FAULTS, HOME, HOSTS, IMAGES, LABEL, NAMES, PULL_SECRET
from prepare import everything, openshift
from vm import FIRMWARE, Machine

HERE = pathlib.Path(__file__).resolve().parent
RUN, KEY = HOME / "run", HOME / "controller-key"
HOLDER, WAY_OUT = RUN / "lab.pid", RUN / "pasta.pid"
PROGRAMS = ("chronyd", "curl", "dnsmasq", "git", "ip", "make", "nbdkit", "nft", "nsenter", "openssl", "pasta",
            "qemu-system-x86_64", "ssh", "swtpm", "unshare", "xorriso")
# Without the settings of this host: in the lab, its files do not seem to belong to root.
SSH = ["-F", "none", "-i", str(KEY), "-o", "StrictHostKeyChecking=accept-new", "-o", "IdentitiesOnly=yes",
       "-o", "UserKnownHostsFile=%s" % (HOME / "known_hosts"), "-o", "LogLevel=ERROR"]


def running(file, name):
    """The process id in the file, when that process is still ours."""
    try:
        number = int(file.read_text())
        return number if name in pathlib.Path("/proc/%d/cmdline" % number).read_text() else None
    except (OSError, ValueError):
        return None


def first():
    """The first process inside. It is the only child of `unshare`."""
    holder = running(HOLDER, "inside.py")
    if not holder:
        sys.exit("The lab does not run. Start it with `lab.py up`.")
    return pathlib.Path("/proc/%d/task/%d/children" % (holder, holder)).read_text().split()[0]


def inside(*words):
    """The words that run a command in the lab."""
    return ["nsenter", "--target", first(), "--user", "--net", "--mount", "--pid", "--preserve-credentials", "--",
            *map(str, words)]


def ready():
    """Says at once what this host lacks, and not in the middle of a start."""
    files = [pathlib.Path("/dev/kvm"), pathlib.Path(FIRMWARE % "CODE"), DVD, BOOT]
    lacks = [name for name in PROGRAMS if not shutil.which(name)] + [str(file) for file in files if not file.exists()]
    if "nbdkit" not in lacks and subprocess.run(["nbdkit", "--filter=log", "curl", "--dump-plugin"],
                                                capture_output=True).returncode:
        lacks.append("the plugin `curl` and the filter `log` of nbdkit")
    if lacks:
        sys.exit("The lab needs what this host does not have: %s. See README.md." % ", ".join(lacks))
    if len(str(HOME)) > 70:
        sys.exit("The path %s is too long: the sockets of the machines are below it." % HOME)


def up():
    RUN.mkdir(parents=True, exist_ok=True)
    HOME.chmod(0o700)  # the disks of the machines hold secrets
    if running(HOLDER, "inside.py"):
        return print("The lab runs already.")
    ready()
    (RUN / "inside").unlink(missing_ok=True)
    for name in ("bmc", "git", "registry", "satellite"):
        authority.authority(name)
    for name in ["controller", *HOSTS]:
        Machine(name)
    if not KEY.exists():
        subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "lab", "-f", str(KEY)], check=True)
    with open(HOME / "lab.log", "a") as log:
        holder = subprocess.Popen(
            ["unshare", "--user", "--map-root-user", "--net", "--mount", "--pid", "--fork", "--kill-child", "--mount-proc",
             sys.executable, "-B", str(HERE / "inside.py")], stdout=log, stderr=log, stdin=subprocess.DEVNULL,
            start_new_session=True, cwd="/")
    HOLDER.write_text(str(holder.pid))
    while not (RUN / "inside").exists():
        if holder.poll() is not None:
            sys.exit("The lab ended at once. See %s." % (HOME / "lab.log"))
        time.sleep(0.2)
    # The way out to public servers. It opens no port on this host, and gives the lab no way back to this host.
    subprocess.run(
        ["pasta", "--quiet", "--config-net", "--ipv4-only", "--ns-ifname", "outside", "--address", "198.51.100.2",
         "--netmask", "24", "--gateway", "198.51.100.1", "--dns-forward", "198.51.100.53", "--no-map-gw",
         "--tcp-ports", "none", "--udp-ports", "none", "--tcp-ns", "none", "--udp-ns", "none", "--no-netns-quit",
         "--pid", str(WAY_OUT), "--log-file", str(HOME / "logs/pasta.log"), first()], check=True)
    print("The lab runs. Its files are in %s." % HOME)


def down():
    if running(HOLDER, "inside.py"):
        controller("stop")
    for file, name in ((WAY_OUT, "pasta"), (HOLDER, "inside.py")):
        number = running(file, name)
        if number and name == "inside.py":
            number = int(first())  # with it, the kernel ends everything inside
        if number:
            os.kill(number, signal.SIGKILL)
        while running(file, name):
            time.sleep(0.1)
        file.unlink(missing_ok=True)
    print("The lab is down.")


def controller(what):
    machine = Machine("controller")
    if what == "stop":
        end, word = time.monotonic() + 90, "system_powerdown"
        while time.monotonic() < end:
            try:
                machine.tell(word)
            except (OSError, RuntimeError):
                return print("The controller is off.")
            word = "query-status"
            time.sleep(1)
        machine.tell("quit")
        return print("The controller did not turn itself off in 90 seconds, so its power was cut.")
    if what == "start" and not list(machine.folder.glob("*.raw")):
        sys.exit("The controller has no system yet. First run `lab.py controller install`. This lab is in %s." % HOME)
    words = [DVD]
    if what == "install":
        (HOME / "known_hosts").unlink(missing_ok=True)
        words = [DVD, answers(), "--", "-kernel", HOME / "iso/vmlinuz", "-initrd", HOME / "iso/initrd.img", "-append",
                 "inst.stage2=hd:LABEL=%s inst.ks=hd:LABEL=ANSWERS:/ks.cfg inst.text console=tty0 console=ttyS0" % LABEL]
    with open(HOME / "logs/controller.log", "a") as log:
        process = subprocess.Popen(inside(sys.executable, "-B", HERE / "vm.py", "controller", *words), stdout=log,
                                   stderr=log, stdin=subprocess.DEVNULL, start_new_session=True, cwd="/")
    if what == "install":
        print("The install runs. Look at %s." % (machine.folder / "serial.log"))
        process.wait()
        return print("The installer turned the controller off.")
    while subprocess.run(inside("ssh", *SSH, "-o", "ConnectTimeout=5", "admin@" + CONTROLLER, "true"),
                         capture_output=True).returncode:
        if process.poll() is not None:
            sys.exit("The controller is off. See %s." % (machine.folder / "qemu.log"))
        time.sleep(2)
    print("The controller runs.")


def build(commit="HEAD", *files):
    """From a commit, because others can be in the middle of a change."""
    worktree = HERE.parent.parent
    git = ["git", "-C", str(worktree)]
    commit = subprocess.check_output([*git, "rev-parse", "--short=9", commit], text=True).strip()
    source = HOME / "source" / commit
    source.mkdir(parents=True, exist_ok=True)
    archive = subprocess.check_output([*git, "archive", commit])
    subprocess.run(["tar", "-x", "-C", str(source)], input=archive, check=True)
    for file in files:
        (source / file).write_bytes((worktree / file).read_bytes())
    subprocess.run(["make", "-s", "-C", str(source), "build", "COMMIT=" + commit + "+" * bool(files)], check=True)
    subprocess.run(inside("scp", "-q", *SSH, source / "bin/bootwright", "admin@%s:bootwright.new" % CONTROLLER), check=True)
    subprocess.run(inside("ssh", *SSH, "admin@" + CONTROLLER, "sudo install -m 0755 -o root -g root -Z bootwright.new "
                          "/usr/local/bin/bootwright && bootwright version"), check=True)


def prepare(hosts="1"):
    if hosts == "openshift":
        if not PULL_SECRET.exists():
            sys.exit("The pull secret of Red Hat is not in %s. See README.md." % PULL_SECRET)
        folder, commands = openshift()
        files = [folder]
    else:
        folder, commands = everything(int(hosts))
        files = [folder, BOOT]
    try:
        subprocess.run(inside("scp", "-q", "-r", *SSH, *files, "admin@%s:." % CONTROLLER), check=True)
    finally:
        (folder / "secrets/pull-secret.json").unlink(missing_ok=True)
    subprocess.run(inside("ssh", *SSH, "admin@" + CONTROLLER, commands), check=True)


def answers():
    """A small CD with the Kickstart of the controller."""
    (HOME / "iso").mkdir(exist_ok=True)
    text = (HERE / "controller.ks").read_text().replace("@KEY@", KEY.with_suffix(".pub").read_text().strip())
    (HOME / "iso/ks.cfg").write_text(text)
    subprocess.run(["xorriso", "-as", "mkisofs", "-quiet", "-R", "-V", "ANSWERS", "-o", str(HOME / "iso/answers.iso"),
                    str(HOME / "iso/ks.cfg")], check=True)
    for name in ("vmlinuz", "initrd.img"):
        if not (HOME / "iso" / name).exists():
            subprocess.run(["xorriso", "-osirrox", "on", "-indev", str(BOOT), "-extract", "/images/pxeboot/" + name,
                            str(HOME / "iso" / name)], check=True, capture_output=True)
    return HOME / "iso/answers.iso"


def power(name, reset):
    """What somebody does at the page of the hardware controller."""
    if name not in HOSTS:
        sys.exit("Only %s have a hardware controller." % ", ".join(HOSTS))
    subprocess.run(inside("curl", "--silent", "--show-error", "--insecure", "--fail", "--output", "/dev/null", "--user",
                          ":".join(BMC_LOGIN), "--json", '{"ResetType": "%s"}' % reset,
                          "https://%s/redfish/v1/Systems/1/Actions/ComputerSystem.Reset" % NAMES["bmc-" + name]), check=True)


def console(what, name, *words):
    machine = Machine(name)
    try:
        if what == "screen":
            print(machine.screen())
        elif what == "type":
            machine.type(" ".join(words) + "\n")
        else:
            machine.tell("send-key", keys=[{"type": "qcode", "data": key} for key in words])
    except (FileNotFoundError, ConnectionRefusedError):
        sys.exit("%s is off." % name)


def fault(name="", machine=""):
    if name and name not in FAULTS:
        sys.exit("\n".join(["The Satellite can fail so:", *("  %-16s %s" % one for one in FAULTS.items())]))
    (RUN / "fault").write_text("%s %s" % (name, NAMES[Machine(machine).name]) if machine else name)


def status():
    holder, total = running(HOLDER, "inside.py"), 0
    if not holder:
        return print("The lab does not run.")
    ours = pathlib.Path("/proc/%s/ns/net" % first()).readlink()
    for folder in sorted(pathlib.Path("/proc").glob("[0-9]*"), key=lambda one: int(one.name)):
        try:
            if (folder / "ns/net").readlink() != ours:
                continue
            words = (folder / "cmdline").read_text().split("\0")
            sizes = (folder / "smaps_rollup").read_text().splitlines()
            # Without the pages of files, such as the DVD: Linux drops them when another program needs memory.
            shared = sum(int(line.split()[1]) for line in sizes if line.startswith(("Pss_Anon:", "Pss_Shmem:")))
        except OSError:
            continue
        total += shared
        print("%8s %6d MB  %s" % (folder.name, shared // 1024, " ".join(words)[:110]))
    print("%8s %6d MB" % ("all", total // 1024))


def main(what, *words):
    # The programs inside start in another folder.
    os.environ.update(BOOTWRIGHT_LAB=str(HOME), BOOTWRIGHT_LAB_IMAGES=str(IMAGES),
                      BOOTWRIGHT_LAB_PULL_SECRET=str(PULL_SECRET))
    if what == "ssh":
        key, name = SSH, Machine(words[0]).name
        if words[1:2] == ("--key",):
            words, key = (words[0], *words[3:]), [words[2] if word == str(KEY) else word for word in SSH]
        user = "admin@" if name == "controller" else "lifecycle@"
        os.execvp("nsenter", inside("ssh", *key, user + NAMES[name], *words[1:]))
    if what == "copy":
        os.execvp("nsenter", inside("scp", "-q", "-r", *SSH, *words[:-1], "admin@%s:%s" % (CONTROLLER, words[-1])))
    if what == "run":
        os.execvp("nsenter", inside(*words))
    if what == "cache":
        os.execvp("nsenter", inside(sys.executable, "-B", HERE / "cache.py", "fill", *words))
    if what in ("screen", "type", "key"):
        return console(what, *words)
    {"up": up, "down": down, "status": status, "controller": controller, "build": build, "prepare": prepare,
     "power": power, "fault": fault}[what](*words)


if __name__ == "__main__":
    least = {"controller": 1, "ssh": 1, "screen": 1, "run": 1, "cache": 1, "copy": 2, "type": 2, "key": 2, "power": 2}
    if len(sys.argv) < 2 or "lab.py %s " % sys.argv[1] not in __doc__ or len(sys.argv) - 2 < least.get(sys.argv[1], 0):
        sys.exit(__doc__)
    main(*sys.argv[1:])
