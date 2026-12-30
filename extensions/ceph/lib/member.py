"""What runs on a member, as root. Bootwright sends it over SSH, and nothing of it stays there."""

import glob
import json
import os
import pwd
import re
import shutil
import socket

from bootwright import run, unit
from bootwright.call import Failure, pause, write_private
from lib import disks

# `prepare` writes this file first and `take_back` removes it last. So it always says whose all the others are.
MARK = "/etc/bootwright/storage-cluster.json"
# The trust is not below `/etc/pki/tls/certs`: podman trusts every file there, for each registry.
REPOSITORY, REPOSITORY_TRUST = "/etc/yum.repos.d/ceph-cluster.repo", "/etc/yum.repos.d/ceph-cluster.pem"
PODMAN = "/etc/containers/containers.conf.d/90-ceph-cluster.conf"
REGISTRY_TRUST = "/etc/containers/certs.d/%s/ceph-cluster.crt"
CONF, KEYRING = "/etc/ceph/ceph.conf", "/etc/ceph/ceph.client.admin.keyring"
LOGIN, SUDO = "/etc/ceph/podman-auth.json", "/etc/sudoers.d/ceph-cluster"
# Its name puts it before the files of cephadm, `90-ceph-<fsid>-...`: where there is one, that one counts.
KERNEL = "/etc/sysctl.d/89-ceph-cluster.conf"
POLICY, POLICY_FILE = "ceph-cluster", "/etc/firewalld/policies/ceph-cluster.xml"
LOGS, LOG = "/var/log/ceph", "/var/log/ceph/cephadm.log"
# Each also as the `.new` that an interruption leaves, and as the `.old` that firewalld keeps.
FILES = [path + end for path in (REPOSITORY, REPOSITORY_TRUST, PODMAN, REGISTRY_TRUST % "*", LOGIN, SUDO, POLICY_FILE,
                                 KERNEL, CONF, "/etc/ceph/ceph.pub", "/etc/ceph/ceph.client.*.keyring")
         for end in ("", ".new", ".old")]
# Where cephadm puts what has the FSID in its name.
PLACES = ("/etc/systemd/system/ceph-*", "/var/lib/ceph/*", "/var/log/ceph/*", "/run/ceph/*", "/tmp/cephadm-*",
          "/etc/logrotate.d/ceph-*", "/etc/sysctl.d/90-ceph-*")
FSID = re.compile(r"[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}")
DAEMONS = ("ceph-mon", "ceph-osd", "ceph-mgr", "ceph-mds", "ceph-radosgw", "rbd-mirror")
SYSTEM_TRUST = "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem"
CONFIG = """[global]
public_network = %s
auth_cluster_required = cephx
auth_service_required = cephx
auth_client_required = cephx
"""
# With FIPS, the manager cannot follow the policy of its own system (CEPH-91).
SSH_CONFIG = """Host *
  User %s
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  ConnectTimeout=30
  Ciphers aes256-gcm@openssh.com,aes128-gcm@openssh.com,aes256-ctr,aes128-ctr
  MACs hmac-sha2-256-etm@openssh.com,hmac-sha2-512-etm@openssh.com,hmac-sha2-256,hmac-sha2-512
  KexAlgorithms ecdh-sha2-nistp256,ecdh-sha2-nistp384,ecdh-sha2-nistp521,diffie-hellman-group14-sha256
"""
REPOSITORY_TEXT = "[ceph-cluster]\nname=Ceph\nbaseurl=%s\ngpgkey=%s\ngpgcheck=1\nenabled=1\n"
# A short container logs nothing: its output comes back to the caller. Each daemon has a log driver of its own.
PODMAN_TEXT = '[containers]\nhttp_proxy = false\nlog_driver = "none"\n\n[engine]\n'
CGROUPFS = 'cgroup_manager = "cgroupfs"\n'
SUDO_TEXT = "Defaults:%s !requiretty\n%s ALL=(ALL) NOPASSWD: ALL\n"
ON_DISK = {"TMPDIR": "/var/tmp"}  # for what is too large for the memory, where the usual place is
# Runs one function of the module `cephadm`, without the rest of the manager. An image without it is good.
TRY_MD5 = """\
import sys, types
sys.modules["orchestrator"] = types.SimpleNamespace(OrchestratorError=Exception)
sys.path.insert(0, "/usr/share/ceph/mgr/cephadm")
try:
    from utils import md5_hash
except ImportError:
    sys.exit()
md5_hash("")
"""
LOGIN_OPTIONS = ("BatchMode=yes", "IdentitiesOnly=yes", "StrictHostKeyChecking=yes", "ConnectTimeout=15")
PAUSE = 5


# --- What is there (CEPH-192, CEPH-196) -----------------------------------------------------------

def look(mark, fsid):
    """What this member holds of others, and what of this cluster. A clean one has neither. Without an FSID in the
    record, only the mark can say whose a cluster is. When the mark is lost, the FSID says it (CEPH-32)."""
    named = [name for name in [*units("ceph-*"), *containers(), *paths(PLACES)] if FSID.search(name)]
    owner = marked().get("owner")
    ours = [name for name in named if (fsid in name if fsid else owner == mark)]
    others = [name for name in named if name not in ours]
    ours += [one["path"] for one in disks.of_cluster(fsid)]
    mine = owner == mark or ours and not owner
    conf = disks.read(CONF)
    client = FSID.search(conf) and fsid not in conf  # of another cluster, also on a host with our mark
    for path in paths([*FILES, MARK]):
        (ours if mine and not (client and path == CONF) else others).append(path)
    return {"others": others, "ours": ours}


def login(fsid):
    """What a command of the cluster finds here: 2 for all that it needs, 1 when the key or cephadm is missing, and 0
    without the configuration. cephadm takes only the key from a member that loses the label `_admin`. One that was
    installed again has nothing (CEPH-RESOURCES-98)."""
    if fsid not in disks.read(CONF):
        return 0
    return 2 if shutil.which("cephadm") and os.path.exists(KEYRING) else 1


def paths(patterns):
    return [path for pattern in patterns for path in glob.glob(pattern)]


def units(pattern):
    """The units with such a name, and whether each runs. One that is only enabled is in the folder of a target."""
    shown = said("systemctl", "list-units", "--all", "--plain", "--no-legend", "--no-pager", pattern)
    lines = [line.split() for line in shown.splitlines()]
    # systemd can remember a unit for a while after its file is gone.
    found = {line[0]: line[2] not in ("inactive", "failed")
             for line in lines if line and line[1:3] != ["not-found", "inactive"]}
    for path in glob.glob("/etc/systemd/system/*.wants/" + pattern):
        found.setdefault(os.path.basename(path), False)
    return found


def containers():
    """The name of each container of Ceph. An interruption leaves some of the bootstrap itself. They have random
    names, so one of their folders tells the cluster. Others can have such a folder too, but not the label of the
    image."""
    if not shutil.which("podman"):
        return []
    for last in False, False, True:
        numbers = said("podman", "ps", "--all", "--quiet").split()
        if not numbers:
            return []
        # It also fails when one of them has just ended.
        shown = run.command(["podman", "container", "inspect", "--format",
                             '{{.Name}} {{index .Config.Labels "ceph"}}{{range .Mounts}} {{.Source}}{{end}}',
                             *numbers], check=last)
        if shown.code == 0:
            break
    found = []
    for name, label, *folders in (line.split(" ") for line in shown.out.splitlines()):
        telling = [one for one in folders if label == "True" and FSID.search(one)]
        if name.startswith("ceph-"):
            found.append(name)
        elif telling:
            found.append("%s (%s)" % (name, telling[0]))
    return found


def marked():
    return json.loads(disks.read(MARK) or "{}")


def facts(image):
    """What `read` tells about a member beside its daemons."""
    shown = run.command(["podman", "image", "inspect", "--format", "{{json .RepoDigests}}", image], check=False)
    return {"fips": fips(), "version": installed(), "digests": json.loads(shown.out) if shown.code == 0 else []}


# --- Step 1 of the build: the check (CEPH-28) -----------------------------------------------------

def check(mark, fsid, given):
    """Every reason why this member cannot join, each with its code. It changes nothing."""
    found = [["ceph.host", reason] for reason in unready(given)]
    there = look(mark, fsid)
    found += [["safety.foreign", "It has `%s` of another cluster." % name] for name in there["others"]]
    found += [["ceph.host", "It still has `%s` of an earlier try." % name] for name in there["ours"]]
    try:
        disks.refuse_content(**given["hardware"])
    except Failure as failure:
        found.append([failure.code, failure.message])
    return found


def is_encrypted():
    """Whether LUKS lies under the folder of the monitor, also below LVM or RAID."""
    number = os.stat("/var/lib/ceph" if os.path.isdir("/var/lib/ceph") else "/var/lib").st_dev
    return disks.on_luks("/sys/dev/block/%d:%d" % (os.major(number), os.minor(number)))


def unready(given):
    if os.uname().nodename != given["fqdn"]:
        yield "Its host name is `%s` and not `%s`." % (os.uname().nodename, given["fqdn"])
    for name, address in given["names"].items():
        real = resolve(name, socket.AF_INET6 if ":" in address else socket.AF_INET)
        if real != [address]:
            yield "It resolves `%s` to %s and not to %s." % (name, ", ".join(real) or "nothing", address)
    if not synchronized():
        yield "Its clock is not synchronized: see `timedatectl`."
    if given["fips"] and not fips():
        yield "FIPS mode is off."
    listening = {line.split()[3].rpartition(":")[2] for line in said("ss", "-Hltn").splitlines()}
    for port in given["ports"]:
        if str(port) in listening:
            yield "Another program listens on the port %d." % port
    for name in said("rpm", "-qa", "--queryformat", "%{NAME}\\n", *DAEMONS).split():
        yield "Its package `%s` has a Ceph daemon of its own." % name


def resolve(name, family):
    try:
        return sorted({entry[4][0] for entry in socket.getaddrinfo(name, None, family)})
    except socket.gaierror:
        return []


def synchronized():
    """A machine that just started needs a moment for this."""
    for _ in range(48):
        if said("timedatectl", "show", "--property=NTPSynchronized", "--value").strip() == "yes":
            return True
        pause(PAUSE)
    return False


def fips():
    return disks.read("/proc/sys/crypto/fips_enabled") == "1"


# --- Step 3: the preparation ----------------------------------------------------------------------

def prepare(mark, given):
    """Gives the content of each image and the SSH host keys of this member."""
    owner = marked().get("owner", mark)
    if owner != mark:
        raise Failure("safety.foreign", "`%s` took this host after the check." % owner)
    write(MARK, json.dumps({"owner": mark, "user": given["user"]}))
    close_logs()
    install(**given["packages"])
    authorize(mark, given["user"], given["publicKey"])
    open_firewall(given["rules"])
    if given["kernel"]:
        write(KERNEL, "".join(line + "\n" for line in given["kernel"]))
    configure_podman(given["proxy"])
    content = pull(given["images"], **given["registry"])
    run_container(given["images"][0], given["proxy"])
    if given["md5"]:
        try_md5(given["images"][0])
    return {"images": content, "hostKeys": host_keys()}


def close_logs():
    """CEPH-207. The log folder of Ceph on a member is for `root` only, also one that was there before."""
    os.makedirs(LOGS, exist_ok=True)
    for path, kind, mode in (LOGS, os.O_DIRECTORY, 0o750), (LOG, os.O_WRONLY | os.O_CREAT, 0o600):
        try:
            opened = os.open(path, kind | os.O_NOFOLLOW | os.O_NONBLOCK, mode)
            os.lseek(opened, 0, os.SEEK_CUR)  # a pipe that somebody reads does open, but this fails
        except OSError as error:
            raise Failure("ceph.host", "`%s` is a link or does not open: %s." % (path, error.strerror)) from None
        os.fchown(opened, 0, 0)
        os.fchmod(opened, mode)
        os.close(opened)


def install(version, others, source, environment):
    """CEPH-29. What these packages need comes from the repositories of the system."""
    text = REPOSITORY_TEXT % (source["url"], source["keyURL"]) + "proxy=%s\n" % source["proxy"]
    if source["trust"]:
        # `sslcacert` replaces the trust of the system. The authority of a proxy only adds to it.
        system = "" if "trustBundleRef" in source else disks.read(SYSTEM_TRUST) + "\n"
        write(REPOSITORY_TRUST, system + source["trust"])
        text += "sslcacert=%s\n" % REPOSITORY_TRUST
    write(REPOSITORY, text)
    wanted = ["cephadm-" + version, *others]
    plan = run.command(["dnf", "--assumeno", "install", *wanted], env={"LC_ALL": "C.UTF-8"}, check=False).out
    if re.search(r"^Downgrading:", plan, re.M):
        raise Failure("ceph.host", "`dnf` would lower the version of a package.", plan)
    run.command(["dnf", "--assumeyes", "install", *wanted], env={**ON_DISK, **environment}, code="ceph.host")
    if installed() != version:
        raise Failure("ceph.host", "The package `cephadm` is %s and not %s." % (installed(), version))


def installed():
    return run.command(["rpm", "-q", "--queryformat", "%{VERSION}-%{RELEASE}", "cephadm"], check=False).out.strip()


def authorize(mark, user, key):
    """CEPH-179."""
    try:
        account = pwd.getpwnam(user)
    except KeyError:
        run.command(["useradd", "--create-home", user], code="ceph.host")
        account = pwd.getpwnam(user)
    file = key_file(account)
    if not os.path.isdir(os.path.dirname(file)):
        os.mkdir(os.path.dirname(file), 0o700)
        os.chown(os.path.dirname(file), account.pw_uid, account.pw_gid)
    write(file, "".join(line + "\n" for line in of_others(mark, file) + [key]), 0o600, account)
    if shutil.which("restorecon"):
        run.command(["restorecon", "-R", os.path.dirname(file)], check=False)
    write(SUDO, SUDO_TEXT % (user, user), 0o440)


def key_file(account):
    return os.path.join(account.pw_dir, ".ssh/authorized_keys")


def of_others(mark, file):
    """The key lines that are not ours. The mark is the comment of ours, also of an old one (CEPH-197)."""
    return [line for line in disks.read(file).splitlines() if not line.endswith(" " + mark)]


def open_firewall(rules):
    """CEPH-173, CEPH-180. A policy counts before every zone, also before the ports that cephadm opens there."""
    if rules and firewall_runs():
        said("firewall-cmd", "--permanent", "--new-policy=" + POLICY)
        zones = ["--add-ingress-zone=ANY", "--add-egress-zone=HOST"]
        for option in zones + ["--add-rich-rule=" + rule for rule in rules]:
            said("firewall-cmd", "--permanent", "--policy=" + POLICY, option)
        said("firewall-cmd", "--reload")
        for reason in without_rules(rules):
            raise Failure("ceph.host", reason)


def without_rules(rules):
    """What the running firewall lacks."""
    ask = ["firewall-cmd", "--policy=" + POLICY]
    return ["firewalld does not have the rule `%s`" % rule for rule in rules
            if run.command(ask + ["--query-rich-rule=" + rule], check=False).code]


def firewall_runs():
    return bool(shutil.which("firewall-cmd")) and run.command(["firewall-cmd", "--state"], check=False).code == 0


def configure_podman(proxy, more=""):
    """CEPH-45. `[engine]` is for podman itself: the pulls get the proxy, and no daemon does."""
    write(PODMAN, PODMAN_TEXT + variables(proxy) + "\n" + more)


def variables(proxy):
    return "env = " + json.dumps(["%s=%s" % one for one in sorted(proxy.items())])


def pull(images, address, trust, login):
    """CEPH-41, CEPH-42, CEPH-168. Gives the content of each image."""
    file = ["--authfile", LOGIN] if login else []
    if trust:
        write(REGISTRY_TRUST % address, trust)
    if login:
        os.makedirs(os.path.dirname(LOGIN), 0o755, exist_ok=True)
        run.command(["podman", "login", *file, "--username", login["username"], "--password-stdin", address],
                    input=login["password"], code="ceph.registry")
    run.command(["podman", "pull", "--quiet", *file, *images], env=ON_DISK, code="ceph.registry")
    return said("podman", "image", "inspect", "--format", "{{.Id}}", *images).split()


def have_image(image):
    """Pulls the image when it is missing. `cephadm shell` does that too, but without the login of the registry. When
    this fails, the command that needs the image says why."""
    if run.command(["podman", "image", "inspect", "--format", "{{.Id}}", image], check=False).code:
        file = ["--authfile", LOGIN] if os.path.exists(LOGIN) else []
        run.command(["podman", "pull", "--quiet", *file, image], env=ON_DISK, check=False)


def run_container(image, proxy):
    """CEPH-178. Under Secure Boot, some kernels start a container only without the cgroups of `systemd`."""
    for more in "", CGROUPFS:
        configure_podman(proxy, more)
        done = run.command(["podman", "run", "--rm", "--entrypoint", "stat", image, "-c", "%u %g", "/var/lib/ceph"],
                           check=False)
        if done.out.strip() == "167 167":
            return
    raise Failure("ceph.host", "No container of the Ceph image runs: %s" % last_line(done))


def try_md5(image):
    """CEPH-208. Where the function says that MD5 protects nothing here, FIPS mode allows it."""
    done = run.command(["podman", "run", "--rm", "--entrypoint", "python3", image, "-c", TRY_MD5], check=False)
    if done.code:
        raise Failure("ceph.invalid", "In FIPS mode, the manager of `%s` fails as soon as a gateway has TLS (%s). "
                      "Use another image, or no `security.fips`." % (image, last_line(done)))


def host_keys():
    """The public half of each key that `sshd` offers. Such a key can lack its `.pub` file, and other keys that nobody
    is ever shown can have one. A key that `ssh-keygen` cannot read is none that `sshd` offers."""
    files = [line.split()[1] for line in said("sshd", "-T").splitlines() if line.startswith("hostkey ")]
    keys = [run.command(["ssh-keygen", "-y", "-f", path], check=False).out.split()[:2] for path in files]
    return [" ".join(key) for key in keys if key]


def try_logins(user, key, members):
    """On the bootstrap host: logs in to every member like cephadm later, and gives each that refuses (CEPH-179)."""
    wrong = []
    with unit.folder() as folder:
        write_private(folder + "/key", key)
        known = ["%s %s\n" % (one["address"], line) for one in members for line in one["hostKeys"]]
        write_private(folder + "/known", "".join(known))
        options = [*LOGIN_OPTIONS, "UserKnownHostsFile=%s/known" % folder]
        ssh = ["ssh", "-i", folder + "/key", *[part for option in options for part in ("-o", option)]]
        for one in members:
            done = run.command(ssh + ["%s@%s" % (user, one["address"]), "sudo", "-n", "true"], check=False)
            if done.code:
                wrong.append("`%s`: %s" % (one["fqdn"], last_line(done).rstrip(".")))
    return wrong


# --- Step 4: the bootstrap (CEPH-30, CEPH-182) ----------------------------------------------------

def bootstrap(public, key, public_key, **given):
    """What it prints holds a password, so only its exit code is told (CEPH-198)."""
    with unit.folder() as folder:
        for name, text in ("key", key), ("key.pub", public_key + "\n"), ("ceph.conf", CONFIG % public):
            write_private(folder + "/" + name, text)
        done = run.command(command(folder, **given), check=False, quiet=True)
    if done.code:
        raise Failure("ceph.bootstrap", "`cephadm bootstrap` ended with exit code %d. "
                      "Read `/var/log/ceph/cephadm.log` there." % done.code)


def command(folder, image, fsid, address, private, user, admin, options):
    return (["cephadm", "--image", image, "bootstrap", "--fsid", fsid, "--mon-ip", address, "--allow-fqdn-hostname"]
            + (["--cluster-network", private] if private else [])
            + ["--ssh-user", user, "--ssh-private-key", folder + "/key", "--ssh-public-key", folder + "/key.pub",
               "--config", folder + "/ceph.conf", "--initial-dashboard-user", admin, "--dashboard-password-noupdate",
               "--skip-pull", "--skip-monitoring-stack", "--no-cleanup-on-failure", *options])


# --- The removal ----------------------------------------------------------------------------------

def left(mark, fsid, hardware):
    """Gives the disks of the record that stay as they are. It fails when it cannot clear one that is ours. Where
    nothing of the cluster is left, nothing is to clear (CEPH-195)."""
    return disks.left(fsid=fsid, **hardware) if look(mark, fsid)["ours"] else []


def stop(fsid, daemons=""):
    """Stops and disables the units and containers of these daemons, such as `mgr.`, or of all. Gives those that still
    ran."""
    found = units("ceph-%s@%s*" % (fsid, daemons))
    if found:
        # Not `disable --now`: it stops nothing when the file of these units is gone. They all have the same one.
        for action in "stop", "disable", "reset-failed":
            run.command(["systemctl", action, *found], check=False)
    # A unit can end and leave its container behind.
    wanted = "ceph-%s-%s" % (fsid, daemons.replace(".", "-")) if daemons else fsid
    rest = [name.split()[0] for name in containers() if wanted in name]
    if rest:
        run.command(["podman", "rm", "--force", "--ignore", "--time", "30", *rest], check=False)
    return [name for name, runs in found.items() if runs] + rest


def clean(mark, fsid, image, user, hardware):
    """Steps 4 and 5 of the removal. After an interruption at any line it can start again."""
    if not look(mark, fsid)["ours"]:
        return
    close_logs()
    if not marked():
        # It was lost. What has the FSID goes first, and then only the mark says whose the files are.
        write(MARK, json.dumps({"owner": mark, "user": user}))
    run.command(["systemctl", "stop", "ceph-%s.target" % fsid], check=False)
    stop(fsid)
    disks.clear(image=image, fsid=fsid, **hardware)
    for _ in range(3):
        if not any(fsid in name for name in look(mark, fsid)["ours"]):
            break
        # It can end with 0 and leave something. A second run often takes that too.
        run.command(["cephadm", "rm-cluster", "--force", "--fsid", fsid], check=False)
        said("systemctl", "daemon-reload")
    take_back(mark)


def take_back(mark):
    """CEPH-197."""
    if marked().get("owner") != mark:
        return
    for path in paths(FILES):
        os.unlink(path)
    if os.path.exists(LOG) and not os.path.getsize(LOG):
        os.unlink(LOG)
    if os.path.exists(LOGS) and not os.listdir(LOGS):
        os.rmdir(LOGS)
    if firewall_runs() and POLICY in said("firewall-cmd", "--get-policies").split():
        said("firewall-cmd", "--reload")
    try:
        account = pwd.getpwnam(marked()["user"])
    except KeyError:
        pass  # there was no time to make the account
    else:
        file = key_file(account)
        others = of_others(mark, file)
        if others != disks.read(file).splitlines():
            write(file, "".join(line + "\n" for line in others), 0o600, account)
    os.unlink(MARK)


# --- Helpers --------------------------------------------------------------------------------------

def write(path, text, mode=0o644, account=None):
    """Writes the whole file or nothing, also when the machine loses its power."""
    os.makedirs(os.path.dirname(path), 0o755, exist_ok=True)
    write_private(path + ".new", text)
    with open(path + ".new", "rb") as stream:
        os.fsync(stream.fileno())
    if account:
        os.chown(path + ".new", account.pw_uid, account.pw_gid)
    os.chmod(path + ".new", mode)
    os.replace(path + ".new", path)


def said(*argv):
    return run.command(argv).out


def last_line(done):
    lines = [line.strip() for line in (done.out + "\n" + done.err).splitlines() if line.strip()]
    return lines[-1] if lines else "no message"
