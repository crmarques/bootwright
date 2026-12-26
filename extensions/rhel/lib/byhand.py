"""The runbook: what a person types to get the same system. The Kickstart is that of `media`, with variables."""

import json

from bootwright import network
from lib import installer, kickstart, nmstate, system
from lib.declared import (
    SHORTEST, enabled, encryption, key_pair, machine_os, name_of, nics, physical, private_names, proxy_url, ssh_sources,
    time_servers)

# --- The medium -----------------------------------------------------------------------------------------------------

KEYS = """\
folder="%(folder)s"
mkdir -p "$folder"
if [ ! -s "$folder/identity" ]; then
  ssh-keygen -q -t ecdsa -b 256 -N '' -C '' -f "$FILES/identity"
  cp "$FILES/identity" "$folder/identity.new"
  mv "$folder/identity.new" "$folder/identity"
fi
%(prefix)s_HOST_KEY=$(ssh-keygen -y -f "$folder/identity" | cut -d ' ' -f 1,2)
%(prefix)s_LOGIN_KEY=$(cut -d ' ' -f 1,2 "%(login)s")
[[ $%(prefix)s_LOGIN_KEY =~ ^[a-z0-9@.-]+\\ [A-Za-z0-9+/=]+$ ]] ||
  stop 'The login key is no public SSH key.'

private() { # NAME FILE MINIMUM: a file that the installer fetches
  local LC_ALL=C value
  value=$(cat "$2")
  [[ $value =~ ^[[:graph:]]+$ && $value != *[\\"\\'\\\\#]* && ${#value} -ge $3 && ${#value} -le 256 ]] ||
    stop "The secret for $1 needs $3 to 256 printable ASCII characters." \\
      'It cannot have a space, a quote, a backslash or #.'
  printf %%s "$value" > "$folder/$1"
}
"""

MEDIUM = """\
folder="%(folder)s"
sha256sum --check --quiet <<< "%(sha256)s  %(image)s" ||
  stop 'This is not the declared image of the vendor.'
%(data)s "$FILES/data.json" > "$FILES/data"
cat "$FILES/begin.cfg" "$FILES/data" "$FILES/end.cfg" > "$FILES/ks.cfg"

# The tool mounts a part of the image. In a namespace of its own, no mount stays when it is interrupted.
on %(server)s rm -rf "$folder/build"
finally on %(server)s rm -rf "$folder/build"
mkdir "$folder/build"
on %(server)s env TMPDIR="$folder/build" unshare --mount --propagation private -- \\
  mkksiso --ks "$FILES/ks.cfg" --cmdline "%(options)s" --rm-args rd.live.check \\
  "%(image)s" "$folder/build/%(medium)s"
on %(server)s chown --reference="$folder" "$folder/build/%(medium)s"
mv -f "$folder/build/%(medium)s" "$folder/%(medium)s"
"""

DATA = "jq --ascii-output '.nics[].macAddress |= ascii_downcase'"
DATA_WITH_END = """\
now=$(date +%%s)
end=$((now + %d))
jq --ascii-output --argjson last "$end" '.end = $last | .nics[].macAddress |= ascii_downcase' \\
 """ % kickstart.GOOD

# --- The reports of the installer -----------------------------------------------------------------------------------

# RHEL-70. The machine can start again from the same medium, so only the reports since its last start count.
REPORTS = """\
[inputs | fromjson? | select((.path? | type) == "string" and (.path | startswith("/\\($path)/report/")))
  | {stage: (.path | split("/") | last), query}]
| .[(map(.stage == "started") | rindex(true)) // 0:][]
| select(.stage as $one | $ARGS.positional | index($one))
| if .query == "" then "{}" else .query end
"""

SAID = """\
said() { # STAGE...: prints these reports of the installer
  local query
  on %(server)s cat "%(log)s" > "$FILES/log"
  jq --null-input --raw-input --raw-output --rawfile path "$FILES/path" --from-file "$FILES/reports.jq" \\
    --args "$@" < "$FILES/log" > "$FILES/queries"
  while IFS= read -r query; do
    printf '%%b\\n' "${query//%%/\\\\x}"
  done < "$FILES/queries" > "$FILES/reports"
  jq --compact-output . "$FILES/reports"
}
goes_on() { # ends the block when the installer stopped
  local reason logs="$WORK/installer-of-%(host)s.log"
  reason=$(said stopped | tail -n 1 | jq --raw-output '"\\(.code): \\(.message)"')
  [ -n "$reason" ] || return 0
  # These are the disks that it found, when it did not take one.
  reason+=$'\\n'$(said disk)
  said log | jq --raw-output '"--- \\(.file)", .text' > "$logs"
  [ ! -s "$logs" ] || reason=${reason%%$'\\n'}$'\\n'"Its logs are in $logs."
  reason=${reason%%$'\\n'}$'\\n''Correct the cause, turn the machine off, and begin this page again.'
  stop "The installer stopped. $reason"
}
"""

PROVED = """\
proved() {
  local disk
  goes_on
  disk=$(said proved)
  [ -n "$disk" ] || { echo 'the installer has not proved the machine'; return 1; }
  jq --compact-output '{serialNumber, wwn, sizeBytes} | with_entries(select(.value))' <<< "$disk"
}
%(prefix)s_ROOT_DISK=$(retry 5400 proved)
echo "The installer takes this disk: $%(prefix)s_ROOT_DISK"
"""

FINISHED = """\
finished() {
  local end
  goes_on
  end=$(said finished)
  [ -n "$end" ] || { echo 'the installer still works'; return 1; }
}
retry 7200 finished
"""

# --- The running system ---------------------------------------------------------------------------------------------

# OS-94, like `system.prove_machine`.
PROVE = """\
retry 1800 on %(host)s true
%(uuid)son %(host)s bash -s < "$FILES/nics.sh" > "$FILES/real"
printf '%%s\\n' %(macs)s |
  tr A-F a-f | sort > "$FILES/declared"
diff "$FILES/declared" "$FILES/real" || stop 'The machine has other network ports than the declared one.'
found=$(on %(host)s find /etc -maxdepth 2 -path %(owner)s)
if [ -n "$found" ]; then
  text=$(on %(host)s cat "$found")
  owner=$(jq -r .owner <<< "$text")
  [ "$owner" = "%(mark)s" ] || stop "This system belongs to somebody else: $owner"
fi
"""

UUID = """\
uuid=$(on %(host)s cat /sys/class/dmi/id/product_uuid)
wanted="%(native)s"
[ "${uuid,,}" = "${wanted,,}" ] || stop "Another machine answers. Its UUID is $uuid"
"""

# MACHINES-100, like `installer.nics`.
NICS = """\
set -euo pipefail
for file in /sys/class/net/*/type; do
  type=$(cat "$file")
  port=${file%%/type}
  if [ "$type" != 1 ] || [ ! -e "$port/device" ] || [ -e "$port/device/physfn" ]; then continue; fi
  driver=$(readlink -f "$port/device/driver")
  case ${driver##*/} in %s) continue ;; esac
  address=$port/address
  [ ! -e "$port/bonding_slave" ] || address=$port/bonding_slave/perm_hwaddr
  cat "$address"
done | tr A-F a-f | sort
""" % " | ".join(installer.USB_LINK)

RELEASE = """\
real=$(on %(host)s sed -n 's/^VERSION_ID=//p' /etc/os-release)
[ "${real//\\"/}" = "%(version)s" ] ||
  stop "The content view of the activation key installed another release than the declared one: $real"
"""

UNIT = """\
unit=bootwright-%(unit)s.service
about_unit() { on %(host)s systemctl show "--property=$1" --value "$unit"; }
start() { # SECONDS COMMAND...: work that goes on without this connection. It does not start what still runs.
  local now
  now=$(about_unit SubState)
  case $now in
    exited) on %(host)s systemctl stop "$unit" ;;
    failed) on %(host)s systemctl reset-failed "$unit" ;;
    dead) ;;
    *) return 0 ;;
  esac
  on %(host)s systemd-run --quiet --unit "$unit" --property=RemainAfterExit=yes \\
    --property=RuntimeMaxSec="$1" -- "${@:2}"
}
printed() { # what the work printed
  local run
  run=$(about_unit InvocationID)
  on %(host)s journalctl --output cat --no-pager "_SYSTEMD_INVOCATION_ID=$run"
}
ended() {
  local now text
  now=$(about_unit SubState)
  case $now in
    exited) ;;
    dead) stop 'The work is gone. Paste the block again.' ;;
    failed)
      text=$(printed | tail -n 30)
      stop "The work failed: $text" ;;
    *) echo 'the work goes on'; return 1 ;;
  esac
}
"""

NETWORK = """\
jq --slurpfile nics "$FILES/nics.json" --from-file "$FILES/ports.jq" \\
  "$FILES/network.json" > "$FILES/state.json"
on %(host)s install -m 0600 /dev/stdin /run/bootwright-network.json < "$FILES/state.json"
# A change that an earlier paste left open blocks a new one. Mostly there is none, and `rollback` says so.
start 300 bash -c \\
  'nmstatectl rollback; exec nmstatectl apply --no-commit --timeout=180 /run/bootwright-network.json'
applied() {
  ended
  printed > "$FILES/printed"
  grep -o '/org/freedesktop/NetworkManager/Checkpoint/[0-9]*' "$FILES/printed" | tail -n 1
}
checkpoint=$(retry 170 applied)
# This is a new connection, so it proves the new network.
on %(host)s nmstatectl commit "$checkpoint"
on %(host)s systemctl stop "$unit"
on %(host)s rm -f /run/bootwright-network.json
"""

# NETWORKS-24, like `nmstate.bind`.
PORTS = """\
($nics[0] | map({(.name): .macAddress | ascii_upcase}) | add) as $macs
| .interfaces |= map(if .type == "ethernet" and $macs[.name]
    then . + {"identifier": "mac-address", "mac-address": $macs[.name]} else . end)
"""

REGISTER = """\
on %(host)s subscription-manager config %(proxy)s
on %(host)s subscription-manager refresh
"""

# RHEL-5, like `system.limit_ssh`.
LIMIT = """\
client=$(on %(host)s bash -s < "$FILES/client.sh")
if [[ $client == *:* ]]; then family=ipv6; else family=ipv4; fi
{
  printf 'rule priority="-200" family="%%s" source address="%%s" service name="ssh" accept\\n' \\
    "$family" "$client"
  cat "$FILES/rules"
} | sort -u > "$FILES/wanted"
on %(host)s firewall-cmd --permanent --list-rich-rules | sort > "$FILES/present"
sed -n '/^rule priority="-200" .* service name="ssh" accept$/p' "$FILES/present" > "$FILES/own"
change() { # OPTION: does it for each rule of standard input
  local rule
  while IFS= read -r rule; do on %(host)s firewall-cmd --permanent "$1=$rule" < /dev/null; done
}
comm -13 "$FILES/present" "$FILES/wanted" | change --add-rich-rule
comm -23 "$FILES/own" "$FILES/wanted" | change --remove-rich-rule
on %(host)s firewall-cmd --reload
"""

# `sudo` drops the variable, so a process above it says it.
CLIENT = """\
set -euo pipefail
process=$$
while [ "$process" -gt 1 ]; do
  found=$(tr '\\0' '\\n' < "/proc/$process/environ" | sed -n 's/^SSH_CONNECTION=\\([^ ]*\\) .*/\\1/p')
  if [ -n "$found" ]; then echo "$found"; exit; fi
  process=$(sed -n 's/^PPid:[^0-9]*//p' "/proc/$process/status")
done
echo 'The machine does not say from which address you come.' >&2
exit 1
"""

# RHEL-58, RHEL-80.
UPDATE = """\
code=0
offered=$(on %(host)s subscription-manager release --list) || code=$?
case $code in
  0 | 78) ;;  # 78: the Satellite offers none
  *) stop "The Satellite does not say which releases it offers: $offered" ;;
esac
if grep -qxF "%(version)s" <<< "${offered// /}"; then
  on %(host)s subscription-manager release "--set=%(version)s"
else
  on %(host)s subscription-manager release --unset
  echo 'The Satellite does not offer the declared release. Only the content view decides about updates.'
fi
start 5400 dnf -y upgrade --refresh
retry 5460 ended
on %(host)s systemctl stop "$unit"
"""

UNITS = """\
on %(host)s systemctl enable %(enabled)s
"""
UNITS_OFF = """\
for name in %(disabled)s; do
  state=$(on %(host)s systemctl show --property=UnitFileState --value "$name")
  [[ $state != enabled* ]] || on %(host)s systemctl disable "$name"
done
"""

RESTART = """\
before=$(on %(host)s cat /proc/sys/kernel/random/boot_id)
on %(host)s systemd-run --quiet --collect --on-active=2 systemctl reboot
restarted() {
  local now
  now=$(on %(host)s cat /proc/sys/kernel/random/boot_id)
  [ "$now" != "$before" ] || { echo 'the machine has not restarted'; return 1; }
}
retry 1800 restarted
"""

# --- The proof (RHEL-13, OS-45), like `system.differences` ------------------------------------------------------------

SETTINGS = """\
set -euo pipefail
value() { sed -n "s/^$2=//p" "$1" | tr -d "\\"'"; }
language=$(value /etc/locale.conf LANG)
formats=$(value /etc/locale.conf LC_TIME)
echo "release: $(value /etc/os-release VERSION_ID)"
echo "language: $language"
echo "formats: ${formats:-$language}"
echo "keyboard: $(value /etc/vconsole.conf KEYMAP)"
echo "time zone: $(timedatectl show --property=Timezone --value)"
echo "FIPS mode: $(cat /proc/sys/crypto/fips_enabled)"
echo "Satellite: $(sed -n 's/^ *hostname *= *//p' /etc/rhsm/rhsm.conf | sed 's/^not-satellite://')"
"""

COMPARE = """\
settings() {
  on %(host)s bash -s < "$FILES/settings.sh" > "$FILES/real"
  diff --unified=0 "$FILES/settings" "$FILES/real" ||
    { echo 'a setting is not the declared one'; return 1; }
}
"""

COMPLETE = """\
complete() {
  local name state text
  settings
  text=$(on %(host)s uname -n)
  [ "$text" = "%(fqdn)s" ] || { echo "the host name is $text"; return 1; }
  text=$(on %(host)s getenforce)
  [ "$text" = Enforcing ] || { echo "SELinux is $text"; return 1; }

  on %(host)s nmstatectl show --json > "$FILES/network"
  jq --raw-output --from-file "$FILES/running.jq" "$FILES/network" | sort > "$FILES/real"
  text=$(sort "$FILES/network.txt" | comm -23 - "$FILES/real")
  [ -z "$text" ] || { echo "the network lacks: ${text//$'\\n'/, }"; return 1; }

  name=$(on %(host)s findmnt -nvo SOURCE /)
  on %(host)s lsblk -srpno NAME,TYPE,FSTYPE "$name" > "$FILES/below"
  name=$(awk '$2 == "disk" { print $1 }' "$FILES/below" | sort -u)
  text=$(on %(host)s blockdev --getsize64 "$name")
  jq --exit-status --argjson size "$text" '.sizeBytes == $size' <<< "%(root)s" > /dev/null ||
    { echo "the system does not run from the disk that the installer proved, but from $name"; return 1; }

  on %(host)s sshd -T > "$FILES/sshd"
  for text in 'passwordauthentication no' 'kbdinteractiveauthentication no' 'permitrootlogin no'; do
    grep -qxF "$text" "$FILES/sshd" || { echo "SSH lacks the setting: $text"; return 1; }
  done
  text=$(on %(host)s passwd --status root)
  [[ $text =~ ^root\\ LK?\\  ]] || { echo 'the account root is not locked'; return 1; }

  mapfile -t names < <(grep -v ^@ "$FILES/packages")
  on %(host)s rpm --query --whatprovides "${names[@]}" > "$FILES/installed" ||
    { grep '^no package' "$FILES/installed"; return 1; }
  sed -n '/^@^minimal-environment$/d; s/^@^\\{0,1\\}//p' "$FILES/packages" | sort > "$FILES/groups"
  if [ -s "$FILES/groups" ]; then
    # Each line `Name (id)` becomes two lines.
    on %(host)s dnf --cacheonly group list hidden installed ids |
      sed 's/^ *//; s/)$//; s/ (/\\n/' | sort > "$FILES/real"
    text=$(comm -23 "$FILES/groups" "$FILES/real")
    [ -z "$text" ] || { echo "these groups of packages are missing: ${text//$'\\n'/, }"; return 1; }
  fi
  for name in %(enabled)s; do
    state=$(on %(host)s systemctl show --property=UnitFileState --value "$name")
    [[ $state =~ ^(enabled|static|alias|indirect|generated)$ ]] ||
      { echo "$name is not enabled"; return 1; }
  done
  on %(host)s subscription-manager identity > "$FILES/identity"
  name=$(sed -n 's/^org ID: *//p' "$FILES/identity")
  text=$(cat "%(organization)s")
  [ "$name" = "$text" ] || { echo 'the system is registered in another organization'; return 1; }
%(more)s}
"""

DISABLED = """\
  for name in %(disabled)s; do
    state=$(on %(host)s systemctl show --property=UnitFileState,ActiveState "$name")
    [[ $state != *=enabled* && $state != *=active* ]] || { echo "$name is not disabled"; return 1; }
  done
"""

FIPS = """\
  text=$(on %(host)s update-crypto-policies --show)
  [ "$text" = FIPS ] || { echo "the crypto policy is $text"; return 1; }
"""

ENCRYPTED = """\
  name=$(awk '$3 == "crypto_LUKS" { print $1 }' "$FILES/below")
  text=$(on %(host)s clevis luks list -d "$name")
  [[ $text == *": tpm2 "* ]] || { echo 'the TPM does not open the root disk'; return 1; }
"""

FIREWALL = """\
  text=$(on %(host)s systemctl show --property=ActiveState --value firewalld.service)
  [ "$text" %(is_active)s active ] || { echo "the firewall is $text"; return 1; }
"""

SOURCES = """\
  on %(host)s firewall-cmd --list-rich-rules | sort > "$FILES/real"
  text=$(sort "$FILES/rules" | comm -23 - "$FILES/real")
  [ -z "$text" ] || { echo "the firewall lacks: ${text//$'\\n'/, }"; return 1; }
"""

TIME = """\
  on %(host)s cat /etc/chrony.conf > "$FILES/chrony"
  sed -nE 's/^(server|pool) +([^ ]+).*/\\2/p' "$FILES/chrony" | sort > "$FILES/real"
  printf '%%s\\n' %(servers)s |
    sort | diff - "$FILES/real" || { echo 'the time servers are others'; return 1; }
"""

REPOSITORIES = """\
  on %(host)s subscription-manager repos --list-enabled > "$FILES/repositories"
  sed -n 's/^Repo ID: *//p' "$FILES/repositories" > "$FILES/real"
  for name in %(repositories)s; do
    grep -qxF "$name" "$FILES/real" || { echo "the repository $name is not enabled"; return 1; }
  done
"""

# The same lines as `nmstate.lines`.
RUNNING = """\
(.interfaces[] | .name as $name
  | (select(.state == "up") | "\\($name) is up"), "\\($name) has the type \\(.type)", "\\($name) has the mtu \\(.mtu)",
    ((.ipv4, .ipv6) | .address[]? | "\\($name) has the address \\(.ip)/\\(.["prefix-length"])")),
(.routes.config[]? | "the route to \\(.destination) goes through \\(.["next-hop-address"]) "
  + "at \\(.["next-hop-interface"]) in the table \\(.["table-id"] // 254)")
"""

# DISKS-16, like `system.finish`.
FINISH = """\
retry 300 complete

# The file keeps its size and its place, because an installer reads it without the log of the
# file system.
size=$(on %(host)s stat --format %%s %(disk_mark)s)
text=$(cat "$FILES/installed.json")
printf '%%-*s\\n' "$((size - 1))" "$text" |
  on %(host)s dd of=%(disk_mark)s conv=notrunc,fsync status=none
on %(host)s install -D -m 0644 /dev/stdin %(owner)s < "$FILES/owner.json"
on %(host)s sync
"""

READ = """\
text=$(on %(host)s cat %(owner)s)
owner=$(jq -r .owner <<< "$text")
[ "$owner" = "%(mark)s" ] || stop "This system belongs to somebody else: $owner"
settings
"""

ABOUT = {"INSTALL_NETWORK": "what the installer needs of the network", "ROOT_BYTES": "the size of the root disk",
         "SATELLITE_PROXY": "the proxy on the way to the Satellite", "MAJOR_RELEASE": "the first number of the release",
         "NETWORK_LINE": "the line of the Kickstart for the network", "PACKAGES": "the packages, one in each line",
         "CRASH_DUMP_LINE": "the line of the Kickstart that turns `kdump` on or off",
         "NETWORK": "the network of the machine, as NMState writes it",
         "NETWORK_FACTS": "what the running network must have",
         "SSH_RULES": "the rules of firewalld for SSH", "PROXY_HOST": "an option for the proxy",
         "PROXY_PORT": "an option for the proxy"}


class Page:
    """The words that the texts above need, and the computed variables."""

    def __init__(self, call):
        self.call, self.prefix, self.variables = call, call.inputs["prefix"], []
        self.spec, self.real = machine_os(call), machine_os(call.real)
        self.words = {
            "prefix": self.prefix, "host": name_of(call), "mark": call.mark, "fqdn": call.object["facts"]["fqdn"],
            "server": network.spec(call, "ArtifactServer", self.spec["artifactServer"]["serverRef"])["machineRef"],
            "owner": system.MARK, "disk_mark": installer.MARK, "medium": "install.iso", "version": self.spec["version"]}

    def variable(self, name, value):
        self.variables.append({"name": "%s_%s" % (self.prefix, name), "value": value, "about": ABOUT[name]})
        return "${%s_%s}" % (self.prefix, name)

    def packages(self):
        real = self.call.real
        return self.variable("PACKAGES", "\n".join(kickstart.packages(self.real, time_servers(real, self.real))))

    def nics(self):
        """`nics` makes small letters, and the name of a variable has capital ones. The commands make them small."""
        return [dict(one, macAddress=one["macAddress"].upper()) for one in nics(self.call)]

    def given(self, name):
        return self.call.inputs.get(name) or self.call.record.get(name)


def runbook(call):
    page = Page(call)
    answer = {"media": media, "wait": wait, "create": create, "read": read}[call.inputs["operation"]](page, call, page.words)
    return dict(answer, variables=page.variables)


def quoted(texts):
    """Words of a command, one in each line."""
    return " \\\n  ".join('"%s"' % text for text in texts)


# --- The operations -------------------------------------------------------------------------------------------------

def media(page, call, words):
    spec, files = page.spec, private_names(page.spec)

    def value(call, name, function):
        """The variable holds JSON. So an empty text is not an empty variable."""
        return page.variable(name, json.dumps(function(call.real)))

    host_key, login_key = ("${%s_%s_KEY}" % (page.prefix, name) for name in ("HOST", "LOGIN"))
    data = kickstart.installer_data(call, spec, host_key, sorted([*files, "identity"]), value)
    data.update(nics=page.nics(), end=None)
    text = json.dumps(data, indent=1, sort_keys=True)
    line = page.variable("NETWORK_LINE", kickstart.network({
        "network": nmstate.for_installer(call.real, name_of(call)), "fqdn": call.real.object["facts"]["fqdn"]}))
    servers = time_servers(call, spec)
    answers = kickstart.kickstart(spec, data, login_key, servers, kickstart.program(), line, [page.packages()],
                                  page.variable("CRASH_DUMP_LINE", kickstart.crash_dumps(page.real)))
    begin, end = answers.split(text)
    for name in ABOUT:
        text = text.replace('"${%s_%s}"' % (page.prefix, name), "${%s_%s}" % (page.prefix, name))

    words.update(
        folder=call.inputs["folder"], login=call.secret_file(key_pair(call), "ssh-publickey"),
        image=spec["image"]["file"], sha256=spec["image"]["sha256"],
        data=DATA_WITH_END if physical(call) else DATA, options=kickstart.start_options(spec))
    private = "".join('private %s "%s" %d\n' % (name, call.secret_file(secret, "token"), SHORTEST.get(name, 1))
                      for name, secret in files.items())
    build = {
        "title": "Build the medium", "run": MEDIUM % words,
        "files": {"begin.cfg": begin, "data.json": text, "end.cfg": end},
        "about": "It is the image of the vendor with the answers for the installer." + (
            " It is good for two hours, so go on without a long break." if physical(call) else "")}
    if "overwrite" in [disk.get("onInstall") for disk in [data["rootDisk"], *data["dataDisks"]]]:
        build["loses"] = (
            "A machine that starts from this medium loses all data on each disk that the input declares with "
            "`onInstall: overwrite`. The installer writes to no disk before it proved the UUID, the network ports and the "
            "disks. So compare these in the input files with the labels on the hardware.")
    return {
        "programs": ["jq", "mkksiso", "ssh-keygen", "unshare"],
        "outputs": {"hostKey": host_key, "media": [
            {"machine": name_of(call), "file": words["medium"], "files": data["files"]}]},
        "instructions": [
            {"title": "Make the keys and the private files", "makes": [host_key[2:-1], login_key[2:-1]],
             "about": "The installer fetches these files from the artifact server when it proved the machine. The medium "
                      "holds none of them.", "run": KEYS % words + private}, build]}


def wait(page, call, words):
    words["log"] = call.inputs["accessLog"]
    files, disk = {"path": call.inputs["path"], "reports.jq": REPORTS}, page.prefix + "_ROOT_DISK"
    return {
        "programs": ["jq"], "outputs": {"rootDisk": "${%s}" % disk},
        "instructions": [
            {"title": "Wait until the installer proved the machine", "files": files, "run": (SAID + PROVED) % words,
             "makes": [disk],
             "about": "A physical host needs many minutes to start. When no report comes, look at its console, at the "
                      "firewalls on the way to the artifact server, and at the clock of the machine."},
            {"title": "Wait for the end of the install", "files": files, "run": (SAID + FINISHED) % words,
             "about": "The installer turns the machine off after its last report. When it stops, the console of the machine "
                      "shows the reason too."}]}


def create(page, call, words):
    spec, real, macs = page.spec, call.real, page.nics()
    state = network.document(real, name_of(call))
    sources = page.variable("SSH_RULES", "\n".join([*system.accepting(ssh_sources(real)), system.REJECT])) if (
        ssh_sources(real)) else ""
    repositories, services = spec["config"]["subscription"].get("repositories", []), spec.get("services", {})
    way = system.proxy_options("")
    if spec.get("egressProfileRef"):
        place = system.proxy_options(proxy_url(real))
        way = [way[0], page.variable("PROXY_HOST", place[1]), page.variable("PROXY_PORT", place[2])]
    words.update(
        native=page.given("nativeID"), macs=quoted(one["macAddress"] for one in macs), root=page.given("rootDisk"),
        proxy=quoted(way), repositories=quoted(repositories), enabled=quoted(["sshd", *services.get("enabled", [])]),
        disabled=quoted(services.get("disabled", [])), servers=quoted(time_servers(call, spec)),
        organization=call.secret_file(private_names(spec)["organization"], "token"))
    prove = PROVE % dict(words, uuid=UUID % words if physical(call) else "")
    register = REGISTER % words + ("on %s subscription-manager repos %s\n" % (words["host"], quoted(
        "--enable=" + name for name in repositories)) if repositories else "")
    firewall = spec.get("security", {}).get("firewall", {}).get("enabled")
    more = "".join(text % dict(words, is_active="=" if firewall else "!=") for text, wanted in (
        (FIPS, enabled(spec, "fips")), (ENCRYPTED, encryption(spec)), (FIREWALL, firewall is not None), (SOURCES, sources),
        (TIME, words["servers"]), (DISABLED, words["disabled"]), (REPOSITORIES, repositories)) if wanted)
    return {
        "programs": ["jq", "ssh"], "outputs": {"hostKey": page.given("hostKey")},
        "instructions": [
            {"title": "Prove the machine", "files": {"nics.sh": NICS}, "run": prove + RELEASE % words,
             "about": "A physical host needs many minutes until its first login."},
            {"title": "Set up the network", "run": (UNIT + NETWORK) % dict(words, unit="network"),
             "files": {"network.json": page.variable("NETWORK", json.dumps(state)), "nics.json": json.dumps(macs),
                       "ports.jq": PORTS},
             "about": "The machine keeps the change only when a new login works. Else it goes back to the former network by "
                      "itself after three minutes."},
            {"title": "Set the proxy and the repositories", "run": register,
             "about": "The installer already registered the system on the Satellite."},
            *([{"title": "Limit who can open SSH", "files": {"rules": sources, "client.sh": CLIENT}, "run": LIMIT % words,
                "about": "The address from which you come now stays allowed."}] if sources else []),
            {"title": "Update the packages", "run": (UNIT + UPDATE) % dict(words, unit="update"),
             "about": "The update goes on when the connection breaks. Paste the block again to wait for it."},
            {"title": "Enable and disable the services", "run": (UNITS + (UNITS_OFF if words["disabled"] else "")) % words,
             "about": "The installer and new packages can turn a service on that you do not want."},
            {"title": "Restart the system", "files": {"nics.sh": NICS}, "run": RESTART % words + prove,
             "about": "The system then runs with every change."},
            {"title": "Check the system and mark it as complete",
             "run": (COMPARE + COMPLETE) % dict(words, more=more) + FINISH % words,
             "files": {**settings(spec), "running.jq": RUNNING, "packages": page.packages(),
                       "network.txt": page.variable("NETWORK_FACTS", "\n".join(nmstate.lines(state))),
                       **({"rules": sources} if sources else {}),
                       "installed.json": json.dumps({"installed": page.given("hostKey")}),
                       "owner.json": json.dumps({"owner": call.mark}) + "\n"},
             "about": "The mark says to whom the system belongs. It is written only when every setting is as declared."}]}


def read(page, call, words):
    return {
        "programs": ["jq", "ssh"],
        "instructions": [
            {"title": "Check the system", "files": settings(page.spec), "run": (COMPARE + READ) % words,
             "about": "It has your mark and the declared settings."}]}


def settings(spec):
    place = spec["localization"]
    wanted = {
        "release": spec["version"], "language": place["language"], "formats": place.get("formats") or place["language"],
        "keyboard": place["keyboard"], "time zone": place["timezone"], "FIPS mode": int(enabled(spec, "fips")),
        "Satellite": spec["config"]["subscription"]["satellite"]["hostname"]}
    return {"settings.sh": SETTINGS, "settings": "".join("%s: %s\n" % pair for pair in wanted.items())}
