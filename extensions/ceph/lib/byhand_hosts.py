"""The scripts of the runbook that run on a host, as root, through `bash -s`. Each does what the module does there."""

from lib import member, signon

# CEPH-28, like `member.check`.
CHECK = """\
# Says why this host cannot join, one reason in each line. It changes nothing.
set -euo pipefail
shopt -s inherit_errexit nullglob
machine=$1 owner=$2 fsid=$3 ports=$4 hosts=$5 code=0
no() { echo "$machine: $*"; code=1; }

real=$(uname -n)
while read -r other name address _; do
  [ "$other" != "$machine" ] || [ "$real" = "$name" ] || no "its host name is $real and not $name"
  if [[ $address == *:* ]]; then family=ahostsv6; else family=ahostsv4; fi
  found=$(getent "$family" "$name" | cut -d ' ' -f 1 | sort -u) || found='no address'
  [ "$found" = "$address" ] || no "it resolves $name to ${found//$'\\n'/, } and not to $address"
done <<< "$hosts"

for try in {1..48}; do # a machine that just started needs a moment for this
  real=$(timedatectl show --property=NTPSynchronized --value)
  [ "$real" != yes ] || break
  sleep 5
done
[ "$real" = yes ] || no 'its clock is not synchronized: see timedatectl'
%(fips)sreal=$(rpm -qa --queryformat '%%{NAME} ' %(daemons)s)
[ -z "$real" ] || no "these packages have daemons of their own: $real"

# When the cluster is here already, its own daemons listen.
if [ ! -d "/var/lib/ceph/$fsid" ]; then
  real=$(ss -Hltn | awk '{ sub(/.*:/, "", $4); print $4 }')
  for port in $ports; do
    ! grep -qx "$port" <<< "$real" || no "another program listens on the port $port"
  done
fi

units=$(systemctl list-units --all --plain --no-legend --no-pager 'ceph-*' |
  awk '$2 " " $3 != "not-found inactive" { print $1 }')
containers=''
! command -v podman > /dev/null ||
  containers=$(podman ps --all --filter 'name=^ceph-' --format '{{.Names}}')
conf=$(grep -sEHo '%(pattern)s' /etc/ceph/ceph.conf | sort -u) || conf=''
others=$(printf '%%s\\n' "$units" "$containers" "$conf" /etc/systemd/system/*.wants/ceph-* \\
  %(places)s |
  awk -v fsid="$fsid" '/%(pattern)s/ && !index($0, fsid)')
for name in $others; do no "it has $name of another cluster"; done
if ! grep -qsF "\\"owner\\": \\"$owner\\"" %(mark)s; then
  for path in %(mark)s \\
    %(files)s; do
    [ ! -e "$path" ] || no "it has $path, and nothing says that this comes from you"
  done
fi
exit "$code"
"""
FIPS = """\
real=$(cat /proc/sys/crypto/fips_enabled)
[ "$real" = 1 ] || no 'FIPS mode is off'
"""

# CEPH-37, CEPH-39 and DISKS-15, like `disks.refuse_content` and `disks.overwrite`.
DISKS = """\
# check: says which disk of this host cannot get an OSD. erase: then clears the disks whose content may go.
set -euo pipefail
shopt -s inherit_errexit nullglob
action=$1 machine=$2 fsid=$3 table=$4 image=${5-} code=0
no() { echo "$machine: $*"; code=1; }
disks=$(sed -n 's/^disk //p' <<< "$table")
[ -n "$disks" ] || exit 0

# A port of a bond shows the address of the bond. The internal link to the hardware controller is no port.
real=$(for port in /sys/class/net/*/device; do
  port=${port%/device}
  driver=$(readlink -f "$port/device/driver")
  case ${driver##*/} in USB_LINK) continue ;; esac
  address=$port/address
  [ ! -e "$port/bonding_slave" ] || address=$port/bonding_slave/perm_hwaddr
  cat "$address"
done | tr A-F a-f | sort)
wanted=$(sed -n 's/^macs //p' <<< "$table" | tr ' ' '\\n' | sort)
[ "$real" = "$wanted" ] || no "it has the MAC addresses ${real//$'\\n'/ } and not ${wanted//$'\\n'/ }"

# Each disk stays open until the end. So Linux gives its name to no other disk.
names=()
while read -r path bytes rule serial <&3; do
  exec {disk}< "$path" || { no "$path does not open"; continue; }
  real=$(stat -L -c '%t %T' "/proc/$$/fd/$disk")
  read -r major minor <<< "$real"
  name=$(readlink -f "/sys/dev/block/$((16#$major)):$((16#$minor))")
  name=${name##*/} folder=/sys/class/block/${name##*/}
  [[ $name =~ ^(sd[a-z]+|nvme[0-9]+n[0-9]+)$ ]] || { no "$path leads to $name, which is no disk"; continue; }
  if [ -e "$folder/device/serial" ]; then
    real=$(cat "$folder/device/serial")
  else
    real=$(tail -c +5 "$folder/device/vpd_pg80" | tr -d '\\0')
  fi
  read -r real <<< "$real"
  [ "$real" = "$serial" ] || no "$path has the serial number $real and not $serial"
  real=$(cat "$folder/size")
  [ "$((real * 512))" = "$bytes" ] || no "$path has $((real * 512)) bytes and not $bytes"
  names+=("$name $rule $path")
done 3<<< "$disks"
[ "$code" -eq 0 ] || exit 1

# Where a cluster is, its manager can make an OSD on a disk at any moment. So nobody clears one there.
here() { [ -e "/var/lib/ceph/$fsid" ]; }
reached() { compgen -G '/var/lib/ceph/*-*-*-*-*' > /dev/null; } # also one of others
nodes() { lsblk --noheadings --list --paths --output KNAME "$1" | tr '\\n' ' '; } # and all that stands on it
blank() { # NAME: a disk that cannot be read is not blank
  local found there
  found=$(wipefs --no-act --noheadings --output TYPE "/dev/$1") || return 1
  there=$(nodes "/dev/$1") || return 1
  [ -z "$found" ] && [ "$there" = "/dev/$1 " ]
}
ours() { # NAME: whether the disk has an OSD of this cluster
  grep -q "^/dev/$1|.*ceph[.]cluster_fsid=$fsid" <<< "$volumes"
}
for try in {1..12}; do
  full=() other='' volumes=''
  for one in "${names[@]}"; do blank "${one%% *}" || full+=("$one"); done
  # LVM is asked after that, so it knows the volume of each disk above. Its name for a disk can be a link.
  if [ "$action" = erase ] || command -v pvs > /dev/null; then # the first check comes before LVM is there
    # One of the tags is a key, so nobody ever sees them.
    volumes=$(LVM_SUPPRESS_FD_WARNINGS=1 pvs --devicesfile '' --noheadings --separator '|' --options pv_name,vg_name,lv_tags |
      while IFS='|' read -r disk rest; do echo "$(readlink -m "${disk##* }")|$rest"; done)
  fi
  for one in "${full[@]}"; do ours "${one%% *}" || other=yes; done
  # Is cephadm at work here right now? Then the volume of a disk does not name its cluster yet.
  [ -n "$other" ] && here || break
  sleep 5
done
all=" $(for one in "${names[@]}"; do nodes "/dev/${one%% *}"; done)" clear=()
for one in "${full[@]}"; do
  read -r name rule path <<< "$one"
  if ours "$name"; then
    here || no "$path has an OSD of this cluster, but the cluster is not here: it is /dev/$name"
    continue
  elif here || [ "$rule" != overwrite ]; then
    no "$path is not blank: it is /dev/$name"
    continue
  elif reached; then
    no "$path is /dev/$name. It is not cleared, because another cluster has reached this host"
    continue
  fi
  used=$(lsblk --noheadings --output MOUNTPOINTS "/dev/$name" | tr -d ' \\n')
  [ -z "$used" ] || no "$path is mounted or swap: $used"
  here=$(nodes "/dev/$name")
  other=$(awk -F '|' -v here=" $here" -v all="$all" '
    index(here, " " $1 " ") { mine[$2] }
    !index(all, " " $1 " ") { others[$2] = $1 }
    END { for (group in mine) if (group != "" && group in others) print others[group] }' <<< "$volumes")
  [ -z "$other" ] || no "$path shares a volume group with $other"
  clear+=("$name")
done
if [ "$code" -ne 0 ]; then
  echo "$machine: lsblk, pvs and wipefs --no-act DISK show what is on a disk. When nobody needs that,"
  echo "$machine: vgremove --force GROUP and wipefs --all DISK remove it."
  exit 1
fi
[ "$action" = erase ] || exit 0

for name in "${clear[@]}"; do
  for try in 1 2 3; do
    ! reached || { no "a cluster has reached this host, so $name stays as it is"; continue 2; }
    # Its exit code proves nothing, so the disk is read again. What it says can hold the key of another OSD.
    cephadm --image "$image" ceph-volume --fsid "$fsid" -- lvm zap --destroy "/dev/$name" \\
      < /dev/null > /dev/null 2>&1 || echo "$machine: the try $try to clear $name ended with $?"
    ! blank "$name" || continue 2
    sleep 5
  done
  no "$name is still not blank. The reason is in /var/log/ceph/$fsid/ceph-volume.log"
done
exit "$code"
""".replace("USB_LINK", "cdc_ether | cdc_eem | cdc_ncm | rndis_host")

# CEPH-207, like `member.close_logs`.
LOGS = """\
# The log folder of Ceph on this host is for root only.
set -euo pipefail
[ ! -L %(folder)s ] || { echo '%(folder)s is a link'; exit 1; }
install -d -o root -g root -m 0750 %(folder)s
[ ! -L %(file)s ] || { echo '%(file)s is a link'; exit 1; }
touch %(file)s
[ -f %(file)s ] || { echo '%(file)s is no file'; exit 1; }
chown root:root %(file)s
chmod 0600 %(file)s
""" % {"folder": member.LOGS, "file": member.LOG}

# CEPH-179, like `member.authorize`.
ACCOUNT = """\
# Makes the account of cephadm and lets the key of the cluster in. An account that exists is used as it is.
set -euo pipefail
user=$1 key=$2 mark=$3
getent passwd "$user" > /dev/null || useradd --create-home "$user"
folder=$(getent passwd "$user" | cut -d : -f 6)/.ssh
file=$folder/authorized_keys group=$(id -g "$user")
[ -d "$folder" ] || install -d -m 0700 -o "$user" -g "$group" "$folder"
touch "$file"
# Our line ends with the mark, also an old one.
awk -v mark=" $mark" 'substr($0, length($0) - length(mark) + 1) != mark' "$file" > "$file.new"
echo "$key $mark" >> "$file.new"
chown "$user:$group" "$file.new"
chmod 0600 "$file.new"
mv "$file.new" "$file"
! command -v restorecon > /dev/null || restorecon -R "$folder"
"""

# Like `member.host_keys`.
HOST_KEYS = """\
# Prints each SSH host key that this host offers, with its name. A key can lack its file `.pub`.
set -euo pipefail
sshd -T | sed -n 's/^hostkey //p' | while read -r file; do
  key=$(ssh-keygen -y -f "$file" 2> /dev/null) || continue # `sshd` does not offer it
  echo "$1 $key"
done
"""

# CEPH-179, like `member.try_logins`.
LOGINS = """\
# Logs in to every host like the manager of Ceph does later, and says which one refuses.
set -euo pipefail
key=$1 user=$2 hosts=$3 known=$1.known code=0
echo "$4" > "$known"
while read -r machine _ address _ <&3; do
  said=$(ssh -i "$key" -o BatchMode=yes -o IdentitiesOnly=yes -o ConnectTimeout=15 -o LogLevel=ERROR \\
    -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$known" -o HostKeyAlias="$machine" \\
    "$user@$address" sudo -n true 2>&1 < /dev/null) || { echo "$machine: ${said:-it gives no reason}"; code=1; }
done 3<<< "$hosts"
exit "$code"
"""

# CEPH-173 and CEPH-180, like `member.open_firewall`.
FIREWALL = """\
# Gives the firewall these rules beside those of cephadm. A policy counts before every zone.
set -euo pipefail
state=$(systemctl show --property=ActiveState --value firewalld.service)
[ "$state" = active ] || { echo 'firewalld does not run here, so it gets no rules.'; exit 0; }
policies=$(firewall-cmd --permanent --get-policies)
[[ " $policies " == *' %(policy)s '* ]] || firewall-cmd --permanent --new-policy=%(policy)s
for option in ingress-zone=ANY egress-zone=HOST "${@/#/rich-rule=}"; do
  firewall-cmd --permanent --policy=%(policy)s "--query-$option" > /dev/null ||
    firewall-cmd --permanent --policy=%(policy)s "--add-$option"
done
firewall-cmd --reload
for rule; do
  firewall-cmd --policy=%(policy)s "--query-rich-rule=$rule" > /dev/null ||
    { echo "firewalld does not have the rule $rule"; exit 1; }
done
""" % {"policy": member.POLICY}

# CEPH-170 and CEPH-173, like `signon.exposed`.
PROTECTED = """\
# Says why somebody could still go around the sign-on here.
set -euo pipefail
shopt -s nullglob
machine=$1 fsid=$2 gateway=$3
no() { echo "$machine: $*"; exit 1; }
for rule in "${@:4}"; do
  firewall-cmd --policy=%(policy)s "--query-rich-rule=$rule" > /dev/null ||
    no "firewalld does not have the rule $rule"
done
[ -n "$gateway" ] || exit 0
files=("/var/lib/ceph/$fsid"/mgmt-gateway.*/etc/nginx_external_server.conf)
started=$(podman ps --format '{{.Names}} {{.StartedAt}}' |
  sed -n "s/^ceph-$fsid-mgmt-gateway[^ ]* //p" | sort -n | head -n 1)
[ -n "$started" ] && [ "${#files[@]}" -gt 0 ] || no 'no gateway runs here'
wanted='%(wanted)s'
for file in "${files[@]}"; do
  changed=$(stat -c %%Y "$file")
  real=$(sed 's/^ *//' "$file")
  missing=$(grep -vxF "$real" <<< "$wanted") || [ $? -eq 1 ]
  if [ "$started" -lt "$changed" ] || [ -n "$missing" ] ||
    grep -qxF '%(role)s' <<< "$real"; then
    no 'the gateway does not use the corrected template yet'
  fi
done
""" % {"policy": member.POLICY, "role": signon.ROLE.strip(),
       "wanted": "\n".join(signon.LINES).replace("'", "'\\''")}


def check(fips):
    return CHECK % {
        "fips": FIPS if fips else "", "daemons": " ".join(member.DAEMONS), "mark": member.MARK,
        "places": " \\\n  ".join(member.PLACES), "files": " \\\n    ".join(member.FILES[::3]),
        "pattern": member.FSID.pattern}
