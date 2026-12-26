"""A person who follows the runbook, in the world of `cluster_case`. Each block goes into a real `bash`.

What a page runs on a host runs there for real, with the usual tools of this machine and the programs of the fake
Ceph.
"""

import json
import re
import shutil

import cluster_input as given
from bootwright.testing import Runbook
from cluster_case import Case, Hosts
from cluster_fake import SECRETS

TOOLS = ("awk bash cat chmod chown curl cut find getent grep head id install mkdir mv paste readlink sed sort tail "
         "touch tr uname").split()
# The fields that hold a word of a list or a name. All others are variables on a page.
WORDS = ("service_type", "service_id", "backend_service", "onInstall", "extension", "type", "keyType", "callHome")
# Like the real one, it passes on what the programs there print. When the power goes, the connection breaks. Then the
# power is back. A line of the file `breaks` is a part of a command. With `no ` before it, there is no connection for
# this command. Else the connection breaks when the command has started a unit. Only that one goes on.
SSH = r"""#!/bin/bash
# `ssh -F <config> <host> <command>`
world=WORLD
read -r pid <"$world/$3/pid"
there=(setsid --wait nsenter --target "$pid" --user --mount --uts --net --preserve-credentials --wd=/
  env -i PATH="$world/$3/bin" HOME=/root LANG=C.UTF-8 https_proxy=http://127.0.0.1:9 /bin/sh -c "$4")
read -r breaks <"$world/breaks"
if [[ -n $breaks && $4 = *"${breaks#no }"* ]]; then
  sed -i 1d "$world/breaks"
  if [[ $breaks != "no "* ]]; then
    "${there[@]}" &>/dev/null &
    for try in {1..100}; do
      [ -z "$(find "$world/$3/run" -path '*/units/*')" ] || break
      sleep 0.1
    done
    kill -KILL -- "-$!"
  fi
  echo "Connection to $3 closed by remote host." >&2
  exit 255
fi
{
  "${there[@]}" 2>&3 | cat
  code=${PIPESTATUS[0]}
} 3> >(cat >&2)
wait $!
[ -e "$world/off" ] || exit "$code"
sed -i 1d "$world/cut"
rm "$world/off"
echo "Connection to $3 closed by remote host." >&2
exit 255
"""
SCRIPTS = {
    "sleep": "",
    # A plain file plays a disk, and its number is beside its name.
    "stat": r"""
[ "$3" = '%t %T' ] || exec /usr/bin/stat "$@"
name=$(readlink "$4")
IFS=: read -r major minor <"/sys/class/block/${name##*/}/dev"
printf '%x %x\n' "$major" "$minor"
""",
    # The runtime starts a unit and goes away. A page waits for its own, and that one goes on when the page ends. What
    # a unit prints is in the journal, unless its properties say otherwise. Two cannot have the same name.
    "systemd-run": r"""
case "$*" in *--wait*) ;; *) exec "${0%/*}/systemd-run-only" "$@" ;; esac
out=/run/journal err=/run/journal unit=run-u$$
for one; do
  shift
  case $one in
    --unit=*) unit=${one#*=} ;;
    --setenv=*) export "${one#*=}" ;;
    --property=StandardOutput=null) out=/dev/null ;;
    --property=StandardError=null) err=/dev/null ;;
    --) break ;;
  esac
done
file=/run/units/$unit.service
mkdir -p /run/units
if [ -e "$file" ] && kill -0 "$(cat "$file")" 2>/dev/null; then
  echo "Failed to start transient service unit: Unit $unit.service was already loaded or has a fragment file." >&2
  exit 1
fi
/usr/bin/setsid "$@" >>"$out" 2>>"$err" &
echo $! >"$file"
wait $!
code=$?
/usr/bin/unlink "$file" 2>/dev/null
exit "$code"
"""}


class Pages(Hosts):
    """The hosts of an input, and the runbook for them. `functions` are the modules, as in `Hosts`. `steps` are the
    instructions, and `printed` is all that a person saw."""

    def __init__(self, cleanup, objects, **more):
        super().__init__(cleanup, objects, **more)
        for name in self.world.hosts:
            tree = self.folder / name
            (tree / "bin/systemd-run").rename(tree / "bin/systemd-run-only")
            for tool in TOOLS:
                (tree / "bin" / tool).symlink_to(shutil.which(tool))
            for tool in "lsblk", "rm":
                (tree / "bin" / tool).symlink_to("../../program")
            for tool, text in SCRIPTS.items():
                self.program(tree / "bin" / tool, "#!/bin/sh\n" + text)
            for number, link in ("fd", ""), ("stdin", "/0"):
                (tree / "dev" / number).symlink_to("/proc/self/fd" + link)
        (self.folder / "person").mkdir()
        self.program(self.folder / "person/ssh", SSH.replace("WORLD", str(self.folder)))
        (self.folder / "breaks").write_text("")
        self.printed, self.steps = [], []
        self.book = self.write()

    def program(self, path, text):
        path.write_text(text)
        path.chmod(0o755)

    def write(self):
        """The pages of `create` and of `read`."""
        def ask(call):
            call.functions = [module.runbook for module in self.functions if hasattr(module, "runbook")]
            return call.inherited()
        unit = "StorageCluster/ceph"
        ways = {name: "root@192.0.2.1 22 LOGIN_SSH_PRIVATEKEY %s_FQDN" % name.upper().replace("-", "_")
                for name in self.world.hosts}
        book = Runbook(programs=self.folder / "person", machines=ways, visible=WORDS)
        about = {"object": self.objects[unit], "objects": self.objects, "secrets": self.secrets}
        made = book.ask(ask, "create", unit, **about)
        self.steps = made["instructions"]
        book.ask(ask, "read", unit, record=made["outputs"], **about)
        return book

    def follow(self, *numbers, limit=None, **how):
        """Pastes all blocks, or those with these numbers, and gives the title and the text of each one that failed.
        With `limit`, no wait is longer. No page ever clears a disk with an OSD of its cluster, or half of one."""
        def soon(text):
            return re.sub(r"\bretry \d+", "retry %d" % limit, text) if limit else text
        blocks, self.tried = self.book.blocks, True
        self.world.zapped.clear()  # a removal does so
        self.book.blocks = [(title, soon(run), {name: soon(text) for name, text in files.items()}, *more)
                            for title, run, files, *more in [blocks[one] for one in numbers] or blocks]
        failed = self.book.follow(**how)
        self.book.blocks = blocks
        self.printed += self.book.printed
        assert not self.world.zapped, "a page cleared a disk with an OSD: %s" % self.world.zapped
        if self.world.clusters:
            self.record = {"clusterID": next(iter(self.world.clusters)),
                           "disks": json.loads(self.book.values["CEPH_OSD_DISKS"])}
        return failed


class PageCase(Case):
    def pages(self, objects=None, **more):
        return Pages(self.addCleanup, objects or given.small(given.platform()), **more)

    def seen(self, hosts):
        """The secrets that a person or a program could see. The private files of the bootstrap are gone, however the
        page ended."""
        self.assertEqual([], [*hosts.folder.glob("*/run/ceph-bootstrap")])
        journals = [path.read_text() for path in hosts.folder.glob("*/run/journal")]
        keys = given.text("cluster").splitlines()[1:-1] + given.text("tls.key").splitlines()[1:-1]
        usual = given.text("cluster.pub") + given.text("host")
        values = [*given.PASSWORDS.values(), *[line for line in keys if line not in usual], *SECRETS.values()]
        shown = json.dumps([hosts.printed, hosts.world.calls, sorted(hosts.world.environments), journals])
        self.assertTrue(hosts.printed)
        return [value for value in values if value in shown]
