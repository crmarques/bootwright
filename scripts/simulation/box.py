"""The box of the simulation: namespaces of its own, in which this computer is the controller of the example.

It has a new root in memory. Of the real one it sees the programs, `/proc`, `/sys` and `/dev`, and of `/etc` a few files that
programs need. So nothing in it can change or read a file of the person who starts it. The repository is there to read. The
network is its own too: only the addresses of the example exist.
"""

import os
import pathlib
import shutil
import subprocess
import sys

MOUNT = pathlib.Path("/mnt")
REPOSITORY = MOUNT / "bootwright"  # the repository
WORLD = MOUNT / "world"  # what the stand-ins keep
REAL = MOUNT / "real"  # the programs of this computer, also those that a stand-in covers
KEEP = MOUNT / "keep"  # a folder of the caller
SPACE = ["unshare", "--user", "--map-root-user", "--mount", "--net", "--uts", "--ipc", "--pid", "--fork", "--kill-child", "--mount-proc",
         "--propagation", "private"]
CONFIGURATION = ["alternatives", "crypto-policies", "gcrypt", "group", "ld.so.cache", "ld.so.conf", "ld.so.conf.d", "login.defs", "os-release",
                 "passwd", "pki/tls/openssl.cnf", "pki/tls/openssl.d", "protocols", "services", "ssh/ssh_config", "ssh/ssh_config.d", "ssl/openssl.cnf"]
TRUST = ["pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "pki/tls/cert.pem", "pki/tls/certs/ca-bundle.crt"]
CLIENTS = ["oc", "kubectl"]  # they can lie in a folder that is covered


def do(*words, **more):
    return subprocess.run([str(word) for word in words], check=True, **more)


def enter(program, arguments):
    """Starts `program` again, inside."""
    os.execvp(SPACE[0], [*SPACE, sys.executable, "-I", "-B", program, "--inside", "bare", *arguments])


def around():
    """Whether this process is in the box. In there, `root` is one account of the computer, and not all of them."""
    return pathlib.Path("/proc/self/uid_map").read_text().split()[2] == "1"


def furnish(keep):
    """The new root, with all that is there before the first stand-in works."""
    root = pathlib.Path("/tmp")
    clients = {name: os.path.realpath(shutil.which(name)) for name in CLIENTS if shutil.which(name)}
    keep = keep and os.path.realpath(keep)
    if keep:
        os.makedirs(keep, exist_ok=True)
    do("mount", "-t", "tmpfs", "-o", "mode=755,size=40g", "tmpfs", root)

    def bring(source, place, *options):
        place = root / str(place).lstrip("/")
        if os.path.isdir(source):
            place.mkdir(parents=True, exist_ok=True)
        else:
            place.touch()
        do("mount", "--rbind", source, place)
        if options:
            do("mount", "-o", "remount,bind," + ",".join(options), place)
    for name in ("bin", "sbin", "lib", "lib64"):
        (root / name).symlink_to("usr/" + name)
    # `/usr` itself is a new folder, so that it belongs to the administrator of the box.
    (root / "usr").mkdir()
    for one in pathlib.Path("/usr").iterdir():
        if one.is_symlink():
            (root / "usr" / one.name).symlink_to(os.readlink(one))
        else:
            bring(one, one)
    for name in ("var/tmp", "var/lib", "var/log", "run/systemd/system", "boot", "home", "root", "srv", "tmp", "opt", "old", "etc/systemd/system", WORLD):
        (root / str(name).lstrip("/")).mkdir(parents=True)
    for name in ("tmp", "var/tmp"):
        (root / name).chmod(0o1777)
    for name in ("/proc", "/sys", "/dev"):
        bring(name, name)
    bring("/usr/bin", REAL)
    bring(pathlib.Path(__file__).resolve().parent.parent.parent, REPOSITORY, "ro")
    if keep:
        bring(keep, KEEP)
    for name, path in clients.items():
        bring(path, WORLD / name)
    for name in CONFIGURATION:
        if os.path.lexists("/etc/" + name):
            (root / "etc" / name).parent.mkdir(parents=True, exist_ok=True)
            # `ssh` wants files of the own account, and not links to those of another one.
            do("cp", "--recursive", "--no-dereference" if name == "alternatives" else "--dereference", "/etc/" + name, root / "etc" / name)
    for name in TRUST:
        (root / "etc" / name).parent.mkdir(parents=True, exist_ok=True)
        (root / "etc" / name).touch()
    (root / "etc/hosts").write_text("127.0.0.1 localhost\n")
    (root / "etc/nsswitch.conf").write_text("passwd: files\ngroup: files\nhosts: files\n")
    do("pivot_root", root, root / "old")
    os.chdir("/")
    do("umount", "--lazy", "/old")
    for place, mode in ("/usr/local", "755"), ("/dev/shm", "1777"):
        do("mount", "-t", "tmpfs", "-o", "mode=" + mode, "tmpfs", place)
    do("ip", "link", "set", "lo", "up")
    # Nobody waits for the answer of a machine that is off.
    do("ip", "route", "add", "unreachable", "default")


def address(action, *addresses):
    """Adds addresses to this computer, or takes them away. One that is there already, or gone already, is no matter."""
    for one in addresses:
        subprocess.run(["ip", "address", action, one + "/32", "dev", "lo"], capture_output=True)


def cover(folder, over):
    """Puts the files of `folder` over a folder of the system."""
    do("mount", "-t", "overlay", "overlay", "-o", "lowerdir=%s:%s" % (folder, over), over)
