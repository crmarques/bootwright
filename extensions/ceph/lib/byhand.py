"""The runbook: what a person types to get the same cluster, with the programs of Ceph, `podman` and `dnf`.

The blocks have the order of the table "The build". But a page clears the disks before the bootstrap: a person can
paste a later block again at any moment, also while the manager makes an OSD.

Each command of Ceph runs on the bootstrap host, because that one always has the key of the administrator (CEPH-4). A
page looks the same for all values (RUNBOOK-38). So what differs from host to host is in tables, and the commands read
them: a line has the name of a Machine, a key, and the value.
The scripts that run on a host are in `byhand_hosts`.
"""

import json
import re
import textwrap

from bootwright.network import spec
from lib import byhand_hosts, layout, member, shell, signon, stretch

FOLDER = "/run/ceph-bootstrap"  # the private files of the bootstrap, in memory
RESTART = 300  # seconds that a manager may need until it answers again

# --- What the blocks share ------------------------------------------------------------------------

# `machine` is the host that a block is working on. A script on it gets only its own lines: an argument has a limit.
TABLES = """\
of() { sed -n "s/^$machine $1 //p" <<< "$hosts"; } # KEY: what the table has for this host
own_disks() { sed -n "s/^$machine //p" <<< "$disks"; }
"""

LOG_IN = """\
login=$(cat "%(registry_user)s")
log_in() { # gives this host the login for the registry
  on "$machine" install -d /etc/ceph
  on "$machine" podman login --authfile %(login_file)s --username "$login" \\
    --password-stdin "%(registry)s" < "%(registry_password)s"
}
"""

# The file `ceph.sh` begins with this, also for a pool or a gateway. It gets its values from variables of the block: a
# value must never become the text of a script.
CEPH = """\
# What the blocks of this page use. They set the variables that are not in capital letters.

inside() { # PROGRAM...: runs it in a container of Ceph on the first host
  on %(first)s timeout --kill-after=15 600 cephadm %(option)sshell --fsid "$fsid" -- "$@"
}
ceph() { inside ceph "$@"; }
json() { inside "$@" | grep .; } # for a question: an empty answer is a failure, and never a "no"
"""

GIVE = """
give() { # FILE NAME...: gives documents to cephadm. It can refuse one of them and still end with 0.
  local name
  retry 300 offer < "$1"
  for name in "${@:2}"; do
    grep -qF "Scheduled $name update" "$PRIVATE/answer" ||
      stop "cephadm refused the document of $name. To see why: less $PRIVATE/answer"
  done
}

offer() { # The answer can hold a password, so it goes to a private file.
  ceph orch apply -i - > "$PRIVATE/answer" 2>&1 ||
    { echo "cephadm does not take the documents. To see why: less $PRIVATE/answer"; return 1; }
}
"""

# `retry` asks each of the others again until it succeeds.
FUNCTIONS = "\n" + TABLES + """
ours() { # ENTRY MARK: ends the block unless the cluster has your mark. It gets it last, when it starts.
  local mark
  mark=$(json ceph config-key dump "$1" --format json | jq --raw-output --arg entry "$1" '.[$entry]')
  [ "$mark" != null ] ||
    stop 'The block that starts the cluster did not end with "ok". Paste that one again first.'
  [ "$mark" = "$2" ] || stop "This cluster belongs to somebody else: $mark"
}
""" + GIVE + """
running() { # NAME...: whether each of these services runs as many daemons as it should
  local name real wanted
  json ceph orch ls --refresh --format json > "$FILES/services.json" # it holds passwords
  for name; do
    wanted=$(awk -v name="$name" '$1 == name { print $2 }' <<< "$daemons")
    real=$(jq --arg name "$name" 'map(select(.service_name == $name).status.running) | add // 0' \\
      "$FILES/services.json")
    [ "$real" -ge "$wanted" ] || { echo "$name runs $real of $wanted daemons"; return 1; }
  done
}

joined() { # whether every host is online with its labels, and every monitor votes
  local missing votes wanted
  json ceph orch host ls --format json > "$FILES/online.json"
  jq --raw-output '.[] | select((.status // "") == "") | [.hostname, (.labels | sort[])] | join(" ")' \\
    "$FILES/online.json" | sort > "$FILES/online"
  missing=$(sed -nE 's/^[^ ]+ host ([^ ]+) [^ ]+/\\1/p' <<< "$hosts" | sort | comm -23 - "$FILES/online")
  [ -z "$missing" ] || { echo "not online, or with other labels: ${missing//$'\\n'/, }"; return 1; }
  votes=$(json ceph quorum_status --format json | jq '.quorum_names | length')
  wanted=$(awk '$1 == "mon" { print $2 }' <<< "$daemons")
  [ "$votes" -ge "$wanted" ] || { echo "$votes of $wanted monitors vote"; return 1; }
}

stored() { # whether there is a running OSD for each declared disk
  local real wanted
  real=$(json ceph osd dump --format json | jq '[.osds[] | select(.up == 1 and .in == 1)] | length')
  wanted=$(awk '$2 == "disk"' <<< "$disks" | wc -l)
  [ "$real" -ge "$wanted" ] ||
    { echo "$real of $wanted OSDs are up and in. ceph-volume.log below /var/log/ceph says why"; return 1; }
}

configured() { # whether the cluster has its settings
  local missing
  json ceph config dump --format json > "$FILES/config.json" # it can hold a key
  missing=$(jq --raw-output '.[] | "\\(.section) \\(.name) \\(.value)"' "$FILES/config.json" | sort |
    comm -13 - <(sort <<< "$settings"))
  [ -z "$missing" ] || { echo "the cluster does not have the setting ${missing//$'\\n'/, }"; return 1; }
}
"""

# Like `stretch.unready`, `stretch.missing` and `stretch.unclean`.
STRETCHED = """
placed() { # whether every host is at its site, as in the table `sites`. Ceph takes also two sites without a disk.
  local bad
  json ceph osd crush dump --format json > "$FILES/crush.json"
  json ceph mon dump --format json > "$FILES/monitors.json"
  bad=$(jq --raw-output --arg sites "$sites" --slurpfile monitors "$FILES/monitors.json" '
    # A name with `~` is the copy of a bucket for one class of disks.
    [.buckets[] | select(.name | contains("~") | not)] as $buckets
    | [$buckets[] | select(.type_name == "datacenter")] as $centers
    | ([$buckets[] | {(.id | tostring): .name}] | add) as $names
    | ([$centers[] | .name as $site | .items[] | {($names[.id | tostring] // ""): $site}] | add // {}) as $data
    | ([$monitors[0].mons[] | {(.name): (.crush_location | if type == "array"
        then .[] | select(.key == "datacenter").val else capture("datacenter=(?<site>[^,}]+)").site end)}]
        | add // {}) as $votes
    | [$sites | split("\\n")[] | split(" ")] as $rows
    | [$rows[] | select(.[0] == "data")] as $members
    | ([$rows[][1]] - [$members[][1]]) as $arbiter
    | ($members[] | select($data[.[1]] != .[2]) | "the data of \\(.[1]) is not below the site \\(.[2])"),
      ($rows[] | select(.[0] == "vote" and $votes[.[1]] != .[2])
        | "the monitor of \\(.[1]) is not at the site \\(.[2])"),
      ($buckets[].name | select(. as $name | $arbiter | index($name)) | "the arbiter \\(.) has a place for data"),
      (if ([$centers[].name] | sort) == ([$members[][2]] | unique)
          and ([$centers[].weight] | unique | length == 1 and .[0] > 0) then empty
        else "the sites do not have the same weight: \\([$centers[] | "\\(.name) \\(.weight)"] | join(", "))" end),
      (if [.rules[] | select(.rule_name == "RULE" and .type == 1).steps[]
          | [.op, .item_name, .num, .type | values | tostring] | join(" ")] == STEPS then empty
        else "the rule RULE does not put two copies on two hosts of each site" end),
      (if $monitors[0].election_strategy == CONNECTIVITY then empty
        else "the election strategy is not connectivity" end)' "$FILES/crush.json")
  [ -z "$bad" ] || { echo "$bad"; return 1; }
}

stretched() { # whether every pool has its four copies on both sites
  local bad
  json ceph osd dump --format json > "$FILES/pools.json"
  json ceph osd crush dump --format json > "$FILES/crush.json"
  bad=$(jq --raw-output --slurpfile crush "$FILES/crush.json" '
    [$crush[0].rules[] | select(.rule_name == "RULE").rule_id][0] as $rule
    | if .stretch_mode.stretch_mode_enabled
      then .pools[] | select([.crush_rule, .size, .min_size] != [$rule, SIZE, LEAST])
        | "the pool \\(.pool_name) does not have its four copies on both sites"
      else "stretch mode is off" end' "$FILES/pools.json")
  [ -z "$bad" ] || { echo "$bad"; return 1; }
  bad=$(json ceph status --format json | jq --raw-output '.pgmap.pgs_by_state[]
    | select(.state_name != "active+clean") | "\\(.count) placement groups are \\(.state_name)"')
  [ -z "$bad" ] || { echo "$bad"; return 1; }
}
"""
for name in "RULE", "STEPS", "CONNECTIVITY", "SIZE", "LEAST":
    value = getattr(stretch, name)
    STRETCHED = STRETCHED.replace(name, value if isinstance(value, str) else json.dumps(value))

# Like `signon.missing`.
SIGNED_ON = """
protected() { # whether nobody can go around the sign-on on any host
  local machine url list rules
  for machine in "${machines[@]}"; do
    url=$(of gateway)
    list=$(of firewall | awk '/"8443"/')
    rules=()
    [ -z "$list" ] || mapfile -t rules <<< "$list"
    on "$machine" bash -s -- "$machine" "$fsid" "$url" "${rules[@]}" < "$FILES/protected.sh"
  done
}

leads() { # whether each gateway sends a stranger to the provider
  local machine url found
  for machine in "${machines[@]}"; do
    url=$(of gateway)
    [ -n "$url" ] || continue
    # Nobody can come between on the host itself, so its certificate proves nothing more.
    found=$(on "$machine" curl --silent --show-error --insecure --noproxy '*' --max-time 30 \\
      --output /dev/null --write-out '%{http_code} %{redirect_url}' "$url/")
    [[ $found = 302\\ https://*client_id=* ]] ||
      { echo "the gateway of $machine does not lead to the provider"; return 1; }
  done
}

signed_on() { # whether the sign-on is on, and nobody can go around it
  local found
  found=$(ceph config get mgr mgr/dashboard/sso_oauth2)
  [ "$found" = true ] || { echo 'the sign-on is off'; return 1; }
  protected
  leads
}
"""

# --- Steps 1 to 3 of the build --------------------------------------------------------------------

# The images are too large for the memory, where `TMPDIR` is when this host itself is a member.
PREPARE = """\
once %(prefix)s_FSID cat /proc/sys/kernel/random/uuid
%(prefix)s_PREPARED=no
keep %(prefix)s_PREPARED
length=$(wc -m < "%(password)s")
[ "$length" -ge 8 ] || stop 'The password of the dashboard needs at least 8 characters.'
key=$(awk '{ print $1, $2 }' "%(public_key)s")
%(fips)s%(machines)s
owner="%(owner)s"
hosts="%(hosts)s"
disks="%(disks)s"
%(tables)snames=$(sed -n 's/^\\([^ ]*\\) host /\\1 /p' <<< "$hosts")
bad=''
for machine in "${machines[@]}"; do
  ports=$(of ports)
  on "$machine" bash -s -- "$machine" "$owner" "%(fsid)s" "$ports" "$names" < "$FILES/check.sh" ||
    bad=yes
  table=$(own_disks)
  on "$machine" bash -s -- check "$machine" "%(fsid)s" "$table" < "$FILES/disks.sh" || bad=yes
done
[ -z "$bad" ] || stop 'Nothing was changed. The lines above say what is wrong.'

%(log_in)s%(authorities)sput() { on "$machine" install -D -m "$1" /dev/stdin "$2"; } # MODE PATH
configure() { # [LINE]: gives podman its settings, the way out of this host, and this line
  { cat "$FILES/podman.conf"; of podman; [ $# -eq 0 ] || echo "$1"; } |
    put 0644 %(podman)s
}
container() { # prints the owner of a folder in the image, and so proves that a container runs
  on "$machine" podman run --rm --entrypoint stat "%(image)s" -c '%%u %%g' /var/lib/ceph
}
for machine in "${machines[@]}"; do put 0644 %(mark)s < "$FILES/mark.json"; done
for machine in "${machines[@]}"; do
  echo "--- $machine"
  on "$machine" bash -s < "$FILES/logs.sh"
  proxy=$(of repository-proxy)
%(source_trust)s  { cat "$FILES/ceph.repo"; echo "proxy=$proxy"%(source_option)s; } | put 0644 %(repository)s
  list=$(of packages)
  read -r -a packages <<< "$list"
  # The answer 1 only means that there is something to install. It says then that it was aborted, as if that were wrong.
  code=0
  plan=$(on "$machine" dnf --assumeno install "${packages[@]}" 2> "$FILES/dnf") || code=$?
  ! grep -v '^Operation aborted' "$FILES/dnf" >&2 || true
  [ "$code" -le 1 ] || stop "dnf failed on $machine with the code $code."
  ! grep -q '^Downgrading:' <<< "$plan" || stop "dnf would lower the version of a package on $machine."
  # As a unit, dnf comes to its end also when this connection breaks.
  on "$machine" systemd-run --quiet --wait --collect %(environment)s-- \\
    dnf --assumeyes install "${packages[@]}" ||
    stop "dnf failed on $machine. /var/log/dnf.log there says why."
  version=$(on "$machine" rpm --query --queryformat '%%{VERSION}-%%{RELEASE}' cephadm)
  [ "$version" = "%(version)s" ] ||
    stop "The package cephadm has another version on $machine: $version"

  on "$machine" bash -s -- "%(user)s" "$key" "$owner" < "$FILES/account.sh"
  put 0440 %(sudo)s < "$FILES/sudoers"
  list=$(of firewall)
  if [ -n "$list" ]; then
    mapfile -t rules <<< "$list"
    on "$machine" bash -s -- "${rules[@]}" < "$FILES/firewall.sh"
  fi
  list=$(of kernel)
  [ -z "$list" ] || put 0644 %(kernel)s <<< "$list"

  configure
%(registry_trust)s%(log_in_here)s  list=$(of images)
  read -r -a images <<< "$list"
  on "$machine" env TMPDIR=/var/tmp podman pull --quiet %(login_option)s"${images[@]}"
  on "$machine" podman image inspect --format '{{.Id}}' "${images[@]}" > "$FILES/ids"
  printf '%%s\\n' "${images[@]}" | paste -d ' ' - "$FILES/ids" >> "$FILES/contents"
  found=$(container) || found=''
  if [ "$found" != '167 167' ]; then
    # Under Secure Boot, some kernels start a container only without the cgroups of systemd.
    configure '%(cgroupfs)s'
    found=$(container) || found='see the error above'
    [ "$found" = '167 167' ] || stop "No container of the Ceph image runs on $machine: $found"
  fi
%(try_md5)sdone
twice=$(sort -u "$FILES/contents" | cut -d ' ' -f 1 | uniq --repeated)
[ -z "$twice" ] || stop "Two hosts got different contents of the image $twice"
%(prefix)s_PREPARED=yes
"""

# CEPH-208, like `member.try_md5`.
TRY_MD5 = """\
  on "$machine" podman run --rm --interactive --entrypoint python3 "%(image)s" - < "$FILES/md5.py" ||
    stop 'In FIPS mode, the manager of this image fails as soon as a gateway has TLS. Use another image, or no FIPS.'
"""

# The authority of a proxy counts only when the way of a host goes through it (TRUST-58).
AUTHORITIES = """\
authorities() { # [FILE]: prints this authority, and that of the proxy when this host goes through one
  [ -z "${1-}" ] || awk 1 "$1"
%s}
"""
OPENED = """\
  [ -n "$proxy" ] || return 0
  case $machine in
%s
  esac
"""
SOURCE_TRUST = """\
  authorities%(own)s > "$FILES/trust.pem"
  option=''
  if [ -s "$FILES/trust.pem" ]; then
    %(all)s | put 0644 %(file)s
    option=sslcacert=%(file)s
  fi
"""
REGISTRY_TRUST = """\
  proxy=$(of registry-proxy)
  authorities%(own)s > "$FILES/trust.pem"
  [ ! -s "$FILES/trust.pem" ] ||
    put 0644 "%(file)s" < "$FILES/trust.pem"
"""

# --- Steps 4 and 5 --------------------------------------------------------------------------------

BOOTSTRAP = """\
%(log_in)s%(machines)s
owner="%(owner)s"
early='The block before this one did not end with "ok". Paste that one again first.'
[ "%(prepared)s" = yes ] || stop "$early"
for machine in "${machines[@]}"; do # each one passed the checks when it has the mark
  found=$(on "$machine" cat %(mark)s) || found=''
  [[ $found = *"$owner\\""* ]] || stop "$early"
done

# When a connection breaks, cephadm goes on. So that of an earlier try ends here.
finally on %(first)s rm -rf %(folder)s
finally on %(first)s systemctl stop 'ceph-bootstrap.*'
on %(first)s systemctl stop 'ceph-bootstrap.*'

# The mark of the cluster comes last. Without it, this is the first try, or one that did not come to its end.
data="/var/lib/ceph/$fsid"
there=$(on %(first)s bash -c '[ ! -e "$0" ] || echo "$0"' "$data")
mark=''
[ -z "$there" ] || mark=$(ceph --connect-timeout 20 config-key get %(entry)s) || mark=''
[[ -z $mark || $mark = "$owner" ]] || stop "This cluster belongs to somebody else: $mark"
if [ -z "$mark" ]; then
  for machine in "${machines[@]}"; do
    [ "$machine" != %(first)s ] || continue
    found=$(on "$machine" bash -c '[ ! -e "$0" ] || echo "$0"' "$data")
    [ -z "$found" ] || stop "The cluster reached the host $machine already, but now it gives no answer."
  done
%(clean)s
  on %(first)s bash -s < "$FILES/logs.sh"
  on %(first)s install -d -m 0700 %(folder)s
  key=$(awk '{ print $1, $2 }' "%(public_key)s")
  on %(first)s install -m 0600 /dev/stdin %(folder)s/key.pub <<< "$key $owner"
  on %(first)s install -m 0600 /dev/stdin %(folder)s/key < "%(private_key)s"
  on %(first)s install -m 0600 /dev/stdin %(folder)s/ceph.conf < "$FILES/ceph.conf"
  names=$(sed -n 's/^\\([^ ]*\\) host /\\1 /p' <<< "%(hosts)s")
  known=$(for machine in "${machines[@]}"; do
    on "$machine" bash -s -- "$machine" < "$FILES/host-keys.sh"
  done)
  on %(first)s bash -s -- %(folder)s/key "%(user)s" "$names" "$known" < "$FILES/logins.sh" ||
    stop 'With the key of the cluster, the first host cannot log in to the hosts above.'
%(erase)s  admin=$(cat "%(admin)s")
  # What cephadm prints holds a password.
  on %(first)s systemd-run --quiet --wait --collect --unit=ceph-bootstrap \\
    --setenv=TMPDIR=%(folder)s --property=StandardOutput=null --property=StandardError=null -- \\
    %(command)s ||
    stop 'cephadm failed. /var/log/ceph/cephadm.log on the host %(first)s says why.'
fi

available() {
  local answer
  answer=$(json ceph orch status --format json | jq .available)
  [ "$answer" = true ] || { echo 'the orchestrator does not answer'; return 1; }
}
retry %(restart)d available
admin=$(cat "%(admin)s")
# It prints a hash of the password.
retry %(restart)d ceph dashboard ac-user-set-password "$admin" -i - < "%(password)s" > /dev/null
%(ssh_config)swhile read -r -u 3 who name value; do
  ceph config set "$who" "$name" "$value"
done 3<<< "%(settings)s"
ceph config-key set %(entry)s "$owner"
"""

CLEAN = """\
  if [ -n "$there" ]; then
    echo 'An earlier try to start the cluster did not end. It is removed, and the cluster starts anew.'
    on %(first)s cephadm rm-cluster --force --fsid "%(fsid)s"
%(log_in_again)s  fi"""
# It also deletes the login for the registry.
LOG_IN_AGAIN = """\
    machine=%(first)s
    log_in
"""
ERASE = """\
  # No host has the cluster now. So no disk has one of its OSDs, and nobody makes one meanwhile.
  disks="%(disks)s"
  for action in check erase; do
    for machine in "${machines[@]}"; do
      table=$(own_disks)
      on "$machine" bash -s -- "$action" "$machine" "$fsid" "$table" "$image" < "$FILES/disks.sh"
    done
  done
"""

# --- Steps 6 and 7 --------------------------------------------------------------------------------

HOSTS = """\
hosts="%(hosts)s"
daemons="%(daemons)s"
give "$FILES/hosts.yaml" mon mgr
retry 600 joined
"""

OSDS = """\
disks="%(disks)s"
%(machines)s
%(services)s
# cephadm takes every disk that looks blank to it. So each one is proved right before, also the second time. None is
# cleared here: the manager can be making an OSD on it.
bad=''
for machine in "${machines[@]}"; do
  table=$(own_disks)
  on "$machine" bash -s -- check "$machine" "$fsid" "$table" < "$FILES/disks.sh" || bad=yes
done
[ -z "$bad" ] || stop 'No disk was changed. The lines above say what is wrong.'
give "$FILES/osds.yaml" "${services[@]}"
retry 3600 stored
"""

# --- Step 8 ---------------------------------------------------------------------------------------

SITES = """\
state=$(json ceph osd dump --format json | jq .stretch_mode.stretch_mode_enabled)
[ "$state" != true ] || { echo 'Stretch mode is on already, so nothing is left to do here.'; exit 0; }

json ceph osd crush dump --format json > "$FILES/crush.json"
jq --raw-output '.buckets[].name' "$FILES/crush.json" > "$FILES/known"
while read -r -u 3 kind host site; do
  if [ "$kind" = vote ]; then
    ceph mon set_location "$host" "datacenter=$site"
  elif grep -qxF "$host" "$FILES/known"; then
    ceph osd crush move "$host" root=default "datacenter=$site"
  else
    ceph osd crush add-bucket "$host" host root=default "datacenter=$site"
  fi
done 3<<< "%(sites)s"
ceph mon set election_strategy connectivity

found=$(jq --arg name %(rule)s 'any(.rules[]; .rule_name == $name)' "$FILES/crush.json")
if [ "$found" = false ]; then
  # No command of Ceph makes such a rule. So it goes into the map as text, with a number that is free.
  number=$(jq '[.rules[].rule_id] | max + 1' "$FILES/crush.json")
  version=$(json ceph osd dump --format json | jq .crush_version)
  sed "s/NUMBER/$number/" "$FILES/rule" > "$FILES/numbered"
  script=$(cat "$FILES/add-rule.sh")
  inside bash -euc "$script" "$version" < "$FILES/numbered"
fi
ceph osd tree
"""

STRETCH = """\
sites="%(sites)s"
state=$(json ceph osd dump --format json | jq .stretch_mode.stretch_mode_enabled)
if [ "$state" != true ]; then
  placed
  ceph mon enable_stretch_mode "%(arbiter)s" %(rule)s datacenter
fi
retry 600 stretched
"""

# --- Steps 9 to 11 --------------------------------------------------------------------------------

LOGIN = """\
retry %d ceph orch %s set-credentials -i - < "$FILES/login.json"
"""
PART = """
give "$FILES/%s" "${services[@]}"
retry 900 running "${services[@]}"
"""

SIGN_ON = """\
hosts="%(hosts)s"
daemons="%(daemons)s"
%(machines)s
template=%(template)s
inside cat "%(templates)s$template.j2" > "$FILES/template"
awk -v check="$FILES/check.conf" --file "$FILES/correct.awk" "$FILES/template" > "$FILES/corrected" ||
  stop 'This Ceph image has an unknown template. With it, a user could become an administrator.'
ceph config-key set "mgr/cephadm/$template" -i - < "$FILES/corrected"
give "$FILES/sign-on.yaml" oauth2-proxy
retry 600 running oauth2-proxy
retry %(restart)d ceph orch reconfig mgmt-gateway

retry 300 protected
retry %(restart)d ceph dashboard sso enable oauth2
retry 300 leads
"""

# The changes of `signon.corrected`.
CORRECT = """\
# Behind the sign-on, the dashboard believes each word about a user, also one of the browser. So it gets
# no cookie, and for one path the gateway itself writes the text. Grafana always gets the role Viewer.
BEGIN {
  token = %(token)s
  cookie = %(cookie)s
  role = %(role)s
  viewer = %(viewer)s
  root = %(root)s
}
/proxy_set_header Cookie/ { cookies++ }
$0 == role { roles++; print viewer; next }
$0 == root { roots++; while ((getline line < check) > 0) print line }
{
  # The other name has no port.
  gsub(/ Host \\$host;/, " Host $http_host;")
  gsub(/:\\/\\/\\$host\\$/, "://$http_host$")
  print
}
$0 == token { tokens++; print cookie }
END { exit !(tokens == 1 && roles == 1 && roots == 1 && !cookies) }
""" % {name: json.dumps(getattr(signon, name.upper()).rstrip("\n"))
       for name in ("role", "viewer", "root", "token", "cookie")}

HEALTHY = """\
hosts="%(hosts)s"
disks="%(disks)s"
daemons="%(daemons)s"
settings="%(settings)s"
%(tables)s%(services)s
healthy() {
  local found
  joined
  stored
  configured
  running "${services[@]}"
%(more)s  found=$(json ceph health --format json | jq --raw-output --from-file "$FILES/health.jq")
  [ -z "$found" ] || { echo "$found"; return 1; }
}
retry 1800 healthy
"""

HEALTH = """\
.checks | to_entries[] | select(.value.muted != true%s)
  | "\\(.key): \\(.value.summary.message)"
"""


# --- The words and the values ---------------------------------------------------------------------

class Page:
    """What a text needs: its words, and the values that Bootwright computes."""

    values = 'fsid="%(fsid)s"\n'  # what `ceph.sh` needs

    def __init__(self, call, **words):
        self.call, self.real, self.prefix, self.variables = call, call.real, call.inputs["prefix"], []
        self.words = words

    def variable(self, name, value, about):
        name = "%s_%s" % (self.prefix, name)
        if name not in [one["name"] for one in self.variables]:
            self.variables.append({"name": name, "value": value, "about": about})
        return "${%s}" % name

    def block(self, title, run, about="", files=None, makes=(), loses="", **words):
        """An instruction. Each field that is empty stays out."""
        found = {"title": title, "about": about, "loses": loses, "run": run % {**self.words, **words},
                 "files": files, "makes": list(makes)}
        return {name: value for name, value in found.items() if value}

    def ceph(self, title, run, functions="", files=None, **more):
        """An instruction with commands of Ceph. What it shares with others is in the file `ceph.sh`."""
        return self.block(title, 'source "$FILES/ceph.sh"\n' + self.values + run,
                          files={"ceph.sh": CEPH % self.words + functions, **(files or {})}, **more)


class Cluster(Page):
    """The same for the texts above."""

    values = 'image="%(image)s" ' + Page.values

    def __init__(self, call):
        super().__init__(call)
        config, login = call.spec["config"], call.spec["ssh"]["keyPairRef"]
        self.members = layout.members(self.real)
        self.words = {
            "prefix": self.prefix, "first": config["bootstrapMachineRef"], "owner": call.mark,
            "entry": shell.entry(call), "restart": RESTART, "tables": TABLES, "option": '--image "$image" ',
            "fsid": call.record.get("clusterID", "${%s_FSID}" % self.prefix),
            "image": self.variable("IMAGE", layout.images_of(self.real, self.members[0])[0],
                                   "the image of Ceph in your registry"),
            "machines": array("machines", [one.machine for one in self.members]),
            "admin": call.secret_file(call.spec["adminRef"], "username"),
            "password": call.secret_file(call.spec["adminRef"], "password"),
            "public_key": call.secret_file(login, "ssh-publickey"),
            "private_key": call.secret_file(login, "ssh-privatekey")}
        self.functions = (FUNCTIONS + (STRETCHED if "stretch" in call.spec else "")
                          + (SIGNED_ON if layout.sign_on(call) else "") + call.vendor.functions)

    def ours(self, title, run, **more):
        """An instruction for the cluster that runs. It first looks whose the cluster is."""
        return self.ceph(title, 'retry %(restart)d ours %(entry)s "%(owner)s"\n\n' + run, self.functions, **more)

    def address(self, one):
        name = "ADDRESS_" + re.sub("[^A-Z0-9]+", "_", one.machine.upper())
        return self.variable(name, one.address, "the address of `%s` in a public network" % one.machine)

    def registry(self):
        url = spec(self.real, "Registry", self.real.spec["registry"]["registryRef"])["url"]
        return self.variable("REGISTRY", url.split("://")[1], "your registry for images")

    # The tables.

    def hosts(self):
        """What the commands ask per host: a line has the Machine, a key and the value."""
        rows, registry = [], spec(self.real, "Registry", self.real.spec["registry"]["registryRef"])["url"]
        for one in self.members:
            packages, gateways = layout.packages(self.real, one), layout.running(self.real, "mgmt-gateway")
            found = [("host", " ".join([one.fqdn, one.address, *sorted(one.labels)])),
                     ("ports", " ".join(map(str, layout.ports_of(self.real, one)))),
                     ("packages", " ".join(["cephadm-" + packages["version"], *packages["others"]])),
                     ("repository-proxy", packages["source"]["proxy"]),
                     ("registry-proxy", layout.reach(self.real, one.machine, registry, None)[0]),
                     ("podman", member.variables(layout.proxy(self.real, one.machine))),
                     ("images", " ".join(layout.images_of(self.real, one))),
                     ("gateway", layout.gateway(self.real, one) if one in gateways else ""),
                     *(("firewall", rule) for rule in layout.firewall(self.real, one)),
                     *(("kernel", line) for line in layout.kernel(self.real, one))]
            rows += ["%s %s %s" % (one.machine, key, value) for key, value in found if value]
        return self.variable("HOSTS", "\n".join(rows), "what each host needs")

    def disks(self):
        """What proves each member with OSDs and its disks."""
        rows = []
        for one in layout.running(self.real, "osd"):
            found = layout.hardware(self.real, one.machine)
            rows.append("%s macs %s" % (one.machine, " ".join(found["macs"])))
            rows += ["%s disk %s %d %s %s" % (one.machine, disk["path"], disk["sizeBytes"],
                                              disk.get("onInstall", "requireBlank"), disk["serialNumber"].strip())
                     for disk in found["disks"]]
        return self.variable("DISKS", "\n".join(rows), "the network ports of each host, and its disks for OSDs")

    def daemons(self):
        """How many daemons each service runs. The program for the sign-on runs beside each gateway."""
        found = {layout.name_of(one): layout.wanted(self.real, one) for one in self.real.spec["config"]["services"]
                 if one["service_type"] != "osd" and not layout.waits(one)}
        if layout.sign_on(self.call):
            found["oauth2-proxy"] = found["mgmt-gateway"]
        return self.variable("DAEMONS", "\n".join("%s %d" % one for one in found.items()),
                             "how many daemons each service runs")

    def settings(self):
        rows = ["%s %s %s" % (layout.owner_of(name), name, value)
                for name, value in layout.settings(self.real).items()]
        return self.variable("SETTINGS", "\n".join(rows), "the settings of the cluster")

    def sites(self):
        """Where the data and the vote of each host are. The arbiter has no data."""
        rows = ["data %s %s" % (one.short, one.site) for one in self.members if one != layout.arbiter(self.real)]
        rows += ["vote %s %s" % (one.short, one.site) for one in layout.running(self.real, "mon")]
        return self.variable("SITES", "\n".join(rows), "the site of each host, for its data and for its vote")


def runbook(call):
    page = Cluster(call)
    if call.inputs["operation"] == "read":
        instructions, outputs = [healthy(page)], {"clusterID": page.words["fsid"]}
    else:
        instructions = [prepare(page), bootstrap(page), hosts(page), *call.vendor.by_hand(page), osds(page),
                        *(sites(page) if "stretch" in call.spec else []), *services(page),
                        *([sign_on(page)] if layout.sign_on(call) else [])]
        real = [{"machine": one.machine, **{name: disk[name] for name in ("serialNumber", "wwn", "sizeBytes")}}
                for one in layout.running(page.real, "osd") for disk in layout.disks(page.real, one.machine)]
        outputs = {"clusterID": page.words["fsid"], "disks": page.variable(
            "OSD_DISKS", json.dumps(real), "the disks that get an OSD, for `bootwright context take`")}
    return {"instructions": instructions, "outputs": outputs, "variables": page.variables,
            "programs": ["curl", "gpg", "jq"]}


def documents(found):
    """They are JSON, and this is YAML too."""
    return "\n---\n".join(json.dumps(one, indent=1) for one in found) + "\n"


def array(name, words):
    """A list of the shell, over several lines when it is long."""
    return textwrap.fill("%s=(%s)" % (name, " ".join(words)), 100, subsequent_indent="  ", break_long_words=False,
                         break_on_hyphens=False)


def services_of(found):
    return array("services", map(layout.name_of, found))


def command(argv):
    """A command over several lines, with each option beside its value."""
    text = " ".join('"%s"' % one if "$" in one else one for one in argv)
    text = re.sub(r"(--\S+) (?!--)", "\\1\0", text)
    lines = textwrap.wrap(text, 100, break_long_words=False, break_on_hyphens=False)
    return " \\\n    ".join(lines).replace("\0", " ")


# --- The blocks -----------------------------------------------------------------------------------

def prepare(page):
    call, user = page.call, layout.user(page.call)
    source = layout.packages(page.real, page.members[0])["source"]
    url = page.variable("REPOSITORY", source["url"], "where the packages of Ceph are")
    key = page.variable("REPOSITORY_KEY", source["keyURL"], "the key that signs the packages of Ceph")
    more = {"md5.py": member.TRY_MD5} if layout.needs_md5(call) else {}
    holders = "".join(
        "\n\nOthers installed `%s`, and its monitor keeps the keys of all encrypted OSDs. Look there with `lsblk` that "
        "the system disk is encrypted: `crypt` stands above `/`." % one.machine
        for one in layout.key_holders(page.real) if not layout.system(page.real, one.machine))
    return page.block(
        "Check and prepare every host", PREPARE,
        about="This first checks all hosts, and changes nothing until each one is good. Then each host gets the "
              "packages, the images and the account of cephadm." + holders,
        loses="Each host then trusts the key that signs the packages of Ceph. See it with `curl --silent \"%s\" | "
              "gpg --show-keys`, and compare it with the page of the vendor. The key pair of the cluster gets the "
              "rights of `root` on each host." % key,
        makes=[page.prefix + "_FSID", page.prefix + "_PREPARED"], hosts=page.hosts(), disks=page.disks(),
        user=user, mark=member.MARK, version=call.spec["config"]["release"]["hostPackageVersion"], sudo=member.SUDO,
        podman=member.PODMAN, kernel=member.KERNEL, repository=member.REPOSITORY, cgroupfs=member.CGROUPFS.strip(),
        environment="".join("--setenv=%s=%s " % one for one in call.vendor.environment.items()),
        fips="[[ $key != ssh-ed25519* ]] || stop 'FIPS mode does not allow an ed25519 key.'\n"
             if layout.fips(call) else "", try_md5=TRY_MD5 % page.words if more else "",
        **login(page), **trust(page),
        files={**more, "check.sh": byhand_hosts.check(layout.fips(call)), "disks.sh": byhand_hosts.DISKS,
               "logs.sh": byhand_hosts.LOGS, "account.sh": byhand_hosts.ACCOUNT, "firewall.sh": byhand_hosts.FIREWALL,
               "mark.json": json.dumps({"owner": call.mark, "user": user}),
               "sudoers": member.SUDO_TEXT % (user, user), "podman.conf": member.PODMAN_TEXT,
               "ceph.repo": member.REPOSITORY_TEXT % (url, key)})


def login(page):
    """The words for the login of the registry. Not each registry has one."""
    found = spec(page.call, "Registry", page.call.spec["registry"]["registryRef"])
    if "credentialsRef" not in found:
        return {"log_in": "", "log_in_here": "", "log_in_again": "", "login_option": ""}
    words = {**page.words, "login_file": member.LOGIN, "registry": page.registry(), **{
        "registry_" + part: page.call.secret_file(found["credentialsRef"], name)
        for part, name in (("user", "username"), ("password", "password"))}}
    return {"log_in": LOG_IN % words, "log_in_here": "  log_in\n", "log_in_again": LOG_IN_AGAIN % words,
            "login_option": "--authfile %s " % member.LOGIN}


def trust(page):
    """The words for the authorities of the packages, of the registry and of the proxies on the way there."""
    call, opened = page.call, {}
    owns = [found.get("trustBundleRef") for found in (
        call.spec["config"].get("packageRepository", {}),
        spec(call, "Registry", call.spec["registry"]["registryRef"]))]
    for one in page.members:
        name = layout.way_out(call, one.machine)[1].get("trustBundleRef")
        if name:
            opened.setdefault(call.secret_file(name, "ca.crt"), []).append(one.machine)
    cases = "\n".join('    %s) awk 1 "%s" ;;' % (" | ".join(names), file) for file, names in opened.items())
    source, registry = [' "%s"' % call.secret_file(name, "ca.crt") if name else "" for name in owns]
    # `sslcacert` replaces the trust of the system. The authority of a proxy only adds to it.
    every = 'cat "$FILES/trust.pem"' if source else (
        '{ on "$machine" cat %s; echo; cat "$FILES/trust.pem"; }' % member.SYSTEM_TRUST)
    return {
        "authorities": AUTHORITIES % (OPENED % cases if opened else "") if opened or any(owns) else "",
        "source_trust": SOURCE_TRUST % {"own": source, "all": every, "file": member.REPOSITORY_TRUST}
        if source or opened else "",
        "source_option": '; [ -z "$option" ] || echo "$option"' if source or opened else "",
        "registry_trust": REGISTRY_TRUST % {"own": registry, "file": member.REGISTRY_TRUST % page.registry()}
        if registry or opened else ""}


def clearing(page):
    """The words for the disks whose content may go. `onInstall` is a word and no value, so the page can depend on
    it."""
    lost = [one.machine for one in layout.running(page.real, "osd")
            for disk in spec(page.call, "Machine", one.machine)["hardware"]["dataDisks"] if disk.get("onInstall") == "overwrite"]
    if not lost:
        return {"title": "Start the cluster on the first host", "erase": ""}
    return {"title": "Clear the disks, and start the cluster on the first host",
            "erase": ERASE % {"disks": page.disks()},
            "loses": "On %s, each disk that the input declares for an OSD with `onInstall: overwrite` loses all data. "
                     "The variable `%s` in step 1 has its path, size and serial number in a line with `overwrite`. The "
                     "commands prove them, and the network ports of the host. So compare them with the labels on the "
                     "hardware." % (", ".join("`%s`" % name for name in dict.fromkeys(lost)), page.disks()[2:-1])}


def bootstrap(page):
    call, first = page.call, layout.bootstrap(page.real)
    networks = [",".join(map(str, found)) for found in (
        layout.first_networks(page.real), layout.ranges(page.real, "privateRefs"))]
    public = page.variable("FIRST_NETWORKS", networks[0], "the public networks of the first host")
    private = networks[1] and page.variable("PRIVATE_NETWORKS", networks[1], "the networks between the hosts")
    argv = member.command(FOLDER, page.words["image"], page.words["fsid"], page.address(first), private,
                          layout.user(call), "$admin", call.vendor.options)
    words, disks = login(page), clearing(page)
    files = {"ceph.conf": member.CONFIG % public, "logs.sh": byhand_hosts.LOGS,
             "host-keys.sh": byhand_hosts.HOST_KEYS, "logins.sh": byhand_hosts.LOGINS}
    if layout.fips(call):
        files["ssh-config"] = member.SSH_CONFIG % layout.user(call)
    if disks["erase"]:
        files["disks.sh"] = byhand_hosts.DISKS
    return page.ceph(
        **disks, run=BOOTSTRAP, functions=page.functions,
        about="cephadm starts the first monitor and the first manager, and this takes some minutes. Then the cluster "
              "gets its settings, and at last its owner mark. Pasted again later, this sets the password of the "
              "dashboard and the declared settings once more.",
        prepared="${%s_PREPARED}" % page.prefix, folder=FOLDER, mark=member.MARK, hosts=page.hosts(),
        user=layout.user(call), command=command(argv), clean=CLEAN % {**page.words, **words},
        log_in=words["log_in"], settings=page.settings(), files=files,
        ssh_config='retry %d ceph cephadm set-ssh-config -i - < "$FILES/ssh-config"\n' % RESTART
                   if layout.fips(call) else "")


def hosts(page):
    call = page.call
    found = [{"service_type": "host", "hostname": call.objects["Machine/" + one.machine]["facts"]["fqdn"],
              "addr": page.address(one), "labels": node.get("labels", [])}
             for node, one in zip(call.spec["nodes"], page.members)]
    return page.ours(
        "Add the hosts", HOSTS, about="Each host joins the cluster, and the other monitors and managers start.",
        hosts=page.hosts(), daemons=page.daemons(),
        files={"hosts.yaml": documents(found + layout.services(call, "mon", "mgr"))})


def osds(page):
    found, members = layout.services(page.call, "osd"), layout.running(page.real, "osd")
    return page.ours(
        "Create the OSDs", OSDS,
        about="Each declared disk gets an OSD, the daemon that stores data, in about half a minute. When a host "
              "loses its power meanwhile, a disk can keep half of an OSD: this block names it or finds too few OSDs. "
              "Then `cephadm shell -- ceph device ls` on the host `%s` shows the serial number of each disk with "
              "an OSD. When a declared disk is missing there, clear it with `vgremove --force GROUP` (`pvs DISK` "
              "names the group) and `wipefs --all DISK`, and paste the block again." % page.words["first"],
        disks=page.disks(), machines=array("machines", [one.machine for one in members]),
        services=services_of(found), files={"osds.yaml": documents(found), "disks.sh": byhand_hosts.DISKS})


def sites(page):
    rule = stretch.TEXT.replace("%d", "NUMBER")
    return [
        page.ours(
            "Put every host at its site", SITES,
            about="Ceph learns where each host and each monitor is, and gets the rule that puts two copies at each "
                  "site. At the end you see the tree of all hosts.",
            sites=page.sites(), rule=stretch.RULE,
            files={"rule": rule, "add-rule.sh": stretch.ADD_RULE.replace("; ", "\n") + "\n"}),
        page.ours(
            "Turn stretch mode on", STRETCH, sites=page.sites(),
            about="Each pool then has four copies, two at each site.",
            arbiter=page.variable("ARBITER", layout.arbiter(page.real).short, "the host name of the arbiter"),
            rule=stretch.RULE,
            loses="Nobody can take stretch mode back. So look at the tree above first: each host must be below its "
                  "own site, and the arbiter must not be there.")]


def services(page):
    call, run, files = page.call, "", {}
    for one in layout.services(call, "prometheus", "alertmanager"):
        files["login.json"] = json.dumps(layout.monitoring_login(call))
        run += LOGIN % (RESTART, one["service_type"])
    for part in layout.documents(call):
        file = "gateway.yaml" if part[0]["service_type"] == "mgmt-gateway" else "services.yaml"
        files[file] = documents(part)
        run += services_of(part) + PART % file
    if not files:
        return []
    return [page.ours(
        "Start the services", 'daemons="%(daemons)s"\n' + run, daemons=page.daemons(), files=files,
        about="These are the services that need no other object, such as the dashboard and its gateway.")]


def sign_on(page):
    return page.ours(
        "Turn the sign-on on", SIGN_ON,
        about="First, nobody may reach the dashboard without the gateway, or tell it another name. Only then does "
              "the dashboard believe the gateway.",
        hosts=page.hosts(), daemons=page.daemons(), machines=page.words["machines"], template=signon.TEMPLATE,
        templates=signon.FOLDER, files={
            "sign-on.yaml": documents([signon.document(page.call)]), "correct.awk": CORRECT,
            "check.conf": signon.CHECK, "protected.sh": byhand_hosts.PROTECTED})


def healthy(page):
    call, tables, more, files = page.call, "", "", {}
    found = [one for one in call.spec["config"]["services"] if one["service_type"] != "osd" and not layout.waits(one)]
    if "stretch" in call.spec:
        tables, more = 'sites="%s"\n' % page.sites(), "  placed\n  stretched\n"
    if layout.sign_on(call):
        tables, more = tables + page.words["machines"] + "\n", more + "  signed_on\n"
        files["protected.sh"] = byhand_hosts.PROTECTED
    tolerated = "".join(' and .key != "%s"' % one for one in call.vendor.tolerated)
    return page.ours(
        "Check the cluster", HEALTHY,
        about="All hosts, disks and services must be there, and Ceph must be healthy.",
        hosts=page.hosts(), disks=page.disks(), daemons=page.daemons(), settings=page.settings(), tables=tables,
        services=services_of(found), more=more + call.vendor.check, files={"health.jq": HEALTH % tolerated, **files})
