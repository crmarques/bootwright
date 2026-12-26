"""The runbook: how a person starts the machine from the medium with `curl`, and with the same proofs."""

import json

from bootwright.call import Failure
from lib.host import access, host_of, media_verification

# Each block reads this file. It holds no value, only what is the same for every machine.
FUNCTIONS = r"""# How the blocks of this page ask the BMC, the controller of the hardware. $address and $uuid name
# the machine. No status of a request is believed: each step reads what became of it.
bmc=${address%%/redfish/*} system=${address#"$bmc"} block=$BASH_SUBSHELL

send() { # METHOD PATH [FILE] [HEADER]: one request. The answer comes into $FILES/answer. It fails with the reason.
  local code said limit=300 path=${2#"$bmc"} more=()
  case ${path,,} in # a BMC can name anything, and the login must not follow it
    *..* | *%* | *//*) stop "The BMC gave an address that nobody follows: ${path@Q}" ;;
    "${system,,}" | "${system,,}"/* | /redfish/v1/systems) ;;
    /redfish/v1/systems/*) stop "The BMC leads to another machine than the declared one: ${path@Q}" ;;
    /redfish/v1/*) ;;
    *) stop "The BMC leads to another server, or to nothing: ${path@Q}" ;;
  esac
  [ "$1" != GET ] || limit=30
  [ $# -lt 3 ] || more=(--header 'Content-Type: application/json' --data "@$3")
  [ $# -lt 4 ] || more+=(--header "$4")
  : > "$FILES/answer"
  if ! code=$(curl --config "$FILES/api" --request "$1" "${more[@]}" --max-time "$limit" \
    --output "$FILES/answer" --dump-header "$FILES/headers" --write-out '%{http_code}' "$bmc$path"); then
    [ "$1" = GET ] ||
      stop 'The BMC gave no answer, so nobody knows whether it did this. Wait a minute, then paste the block again:' \
        'it looks first.'
    return 1
  fi
  echo "$code" > "$FILES/status"
  said=$(jq -r '[.error | .. | .MessageId? | strings | gsub("[^A-Za-z0-9._]"; "")] | unique | join(", ")' \
    "$FILES/answer") || said='no reason'
  case $code in
    2??) [[ -z $said || $said == *.Success* ]] || code="$code with an error" ;;
    401 | 403) stop 'The BMC refuses the login, or it lacks a right. Do not repeat this often: it could get locked.' ;;
  esac
  [[ $code == 2?? ]] || { echo "The BMC answered $1 ${path@Q} with the status $code: $said"; return 1; }
}

ask() { # PATH FILE: reads a resource into a file. A BMC that is busy is asked again.
  if [ "$BASH_SUBSHELL" -gt "$block" ]; then
    send GET "$1" || return 1 # this is inside of `retry`, which asks again
  else
    retry 30 send GET "$1"
  fi
  cp "$FILES/answer" "$2"
}

list() { # PATH: the members of a collection come into $FILES/paths and into `paths`
  ask "$1" "$FILES/list"
  jq -e '(.Members | length) as $count | (.Members | type) == "array" and has("Members@odata.nextLink") == false
    and (.["Members@odata.count"] // $count) == $count' "$FILES/list" > "$FILES/complete" ||
    stop "The BMC gives only a part of this list: ${1@Q}"
  jq -r '.Members[]["@odata.id"]' "$FILES/list" > "$FILES/paths"
  mapfile -t paths < "$FILES/paths"
}

prove() { # [off]: goes on only when the declared machine answers, and with `off` only when it is off
  local path found
  ask "$system" "$FILES/system"
  path=$(jq -r '.EthernetInterfaces["@odata.id"] // ""' "$FILES/system")
  list "$path"
  : > "$FILES/ports"
  for path in "${paths[@]}"; do
    ask "$path" "$FILES/port"
    cat "$FILES/port" >> "$FILES/ports"
  done
  # Three ports do not count: the internal link to the BMC, InfiniBand with its 20 bytes, and a virtual one.
  jq -r 'def digits: . // "" | tostring | ascii_downcase | gsub("[^0-9a-f]"; "");
    def mac: digits | select(length == 12 and (explode | unique | length) > 1) | [scan("..")] | join(":");
    select((.Links.HostInterface or .EthernetInterfaceType == "Virtual"
      or any(.PermanentMACAddress, .MACAddress; digits | length == 40)) | not)
    | [(.PermanentMACAddress, .MACAddress) | mac][0] // "a port without an address"' "$FILES/ports" > "$FILES/found"
  sort -u -o "$FILES/found" "$FILES/found"
  sort -u -o "$FILES/macs" "$FILES/macs"
  diff "$FILES/macs" "$FILES/found" ||
    stop 'The ports of this machine are not the declared ones. Above, < is declared, and > is what the BMC says.'
  cat /sys/class/net/*/address > "$FILES/own"
  ! grep -qxFf "$FILES/own" "$FILES/found" || stop 'This machine is the computer on which you type.'
  # To read the ports took some seconds.
  ask "$system" "$FILES/system"
  found=$(jq -r '.UUID // "" | ascii_downcase | gsub("\\s"; "")' "$FILES/system")
  [[ ! $found =~ ^([0-]*|[f-]*|03000200-0400-0500-0006-000700080009)$ ]] ||
    stop 'The BMC gives no UUID for this machine.'
  uuid=${uuid:-$found}
  [ "$found" = "$uuid" ] || stop 'This is another machine than before: it has another UUID.'
  read_power
  [ "${1-}" != off ] || [ "$power" = Off ] || stop_on
}

read_power() { # sets `power` from $FILES/system
  power=$(jq -r '.PowerState | if IN("On", "Off", "PoweringOn", "PoweringOff", "Paused") then . else "unknown" end' \
    "$FILES/system")
}

stop_on() {
  stop "The machine must be off, but the BMC says: $power. First look at its console what runs there." \
    'When nobody needs it, shut it down. Then paste the block again.'
}

power_is() { # On or Off
  ask "$system" "$FILES/system"
  read_power
  [ "$power" = "$1" ] || { echo "the power of the machine: $power"; return 1; }
}

find_drive() { # finds the first CD drive that only this machine has. `drive` is its path.
  local one all
  list "${system%/*}"
  jq -r '.VirtualMedia["@odata.id"] // empty' "$FILES/system" > "$FILES/views"
  jq -r '.Links.ManagedBy[]?["@odata.id"]' "$FILES/system" > "$FILES/all"
  mapfile -t all < "$FILES/all"
  : > "$FILES/managers"
  for one in "${all[@]}"; do
    ask "$one" "$FILES/manager"
    cat "$FILES/manager" >> "$FILES/managers"
    # In the drive of a manager with several systems, the medium could go into another machine.
    jq -r --arg system "$system" --slurpfile all "$FILES/list" '
      (.Links.ManagerForServers // []) as $named
      | (.Links["ManagerForServers@odata.count"] // ($named | length)) as $count
      | (if $count == 0 then $all[0].Members else $named end) as $managed
      | select($count == ($named | length) and ($managed | length) == 1)
      | select(($managed[0]["@odata.id"] | ascii_downcase | rtrimstr("/")) == ($system | ascii_downcase))
      | .VirtualMedia["@odata.id"] // empty' "$FILES/manager" >> "$FILES/views"
  done
  mapfile -t all < "$FILES/views"
  : > "$FILES/drives"
  for one in "${all[@]}"; do
    list "$one"
    cat "$FILES/paths" >> "$FILES/drives"
  done
  sort -u -o "$FILES/drives" "$FILES/drives"
  mapfile -t all < "$FILES/drives"
  for drive in "${all[@]}"; do
    ask "$drive" "$FILES/drive"
    one=$(jq -r '[.MediaTypes[]? | ascii_upcase] | any(. == "CD" or . == "DVD")' "$FILES/drive")
    [ "$one" != true ] || return 0
  done
  stop 'The BMC offers no CD drive that only this machine has. Turn virtual media on there. It can need a licence.'
}

mark_of() { # ADDRESS: the SHA-256 of its path. Some BMCs give host and port back changed.
  local path=${1#*://}
  path=/${path#*/}
  printf %s "${path%%[?#]*}" | sha256sum | cut -d ' ' -f 1
}

look() { # reads the drive. `holds` is then `empty`, `ours`, `others` or `unclear`.
  local image mark
  ask "$drive" "$FILES/drive" || return 1
  read -r holds image < <(jq -r '(.Image // "" | tostring) as $image
    | if .Inserted == false or .Inserted == null and $image == "" and .ConnectedVia == "NotConnected" then "empty"
      elif $image == "" then "unclear" else "others \($image)" end' "$FILES/drive") ||
    stop 'The drive gives no clear answer.'
  [ "$holds" = others ] || return 0
  mark=$(mark_of "$image")
  [ "$mark" != "$medium" ] || holds=ours
}

checks() { # verified or unverified: what the BMC does with the certificate of the server of the medium
  local one all
  # iBMC has a switch for this in its security service. Where it is there, it decides.
  jq -r '., (.Oem // {} | .[]?) | objects | .SecurityService["@odata.id"]? // empty' "$FILES/managers" > "$FILES/all"
  mapfile -t all < "$FILES/all"
  : > "$FILES/checks"
  for one in "${all[@]}"; do
    ask "$one" "$FILES/service"
    jq 'select(has("HttpsTransferCertVerification")) | .HttpsTransferCertVerification' "$FILES/service" \
      >> "$FILES/checks"
  done
  [ -s "$FILES/checks" ] || jq '.VerifyCertificate' "$FILES/drive" > "$FILES/checks"
  jq -e -s --arg word "$1" 'all(if $word == "verified" then . == true else . == false or . == null end)' \
    "$FILES/checks" > "$FILES/fits" ||
    stop "The input says $1, but the BMC does something else with the certificate of the server of the medium."
}

insert() { # sends the medium to the empty drive, right after a last look
  local to
  : > "$FILES/task"
  prove off
  look
  [ "$holds" != ours ] || return 0
  [ "$holds" = empty ] || stop_others
  to=$(jq -r '.Actions["#VirtualMedia.InsertMedia"].target // ""' "$FILES/drive")
  send POST "$to" "$FILES/insert.json"
  cp "$FILES/answer" "$FILES/task"
}

stop_others() {
  stop 'The drive holds a medium of somebody else, or the BMC does not say what it holds. So it stays there.' \
    'Look into the console of the BMC. When nobody needs the medium, eject it there. Then paste the block again.'
}

fetched() { # the BMC no longer works on it, and the drive shows the medium
  local task state said
  # A drive can already show what the BMC still fetches. So its task counts too, when there is one.
  task=$(jq -r 'select(.TaskState) | .["@odata.id"] // ""' "$FILES/task")
  if [ -n "$task" ]; then
    # Some BMCs drop a task when it is done. Then the drive decides.
    send GET "$task" || [ "$(< "$FILES/status")" = 404 ] || return 1
    state=$(jq -r '.TaskState // "gone"' "$FILES/answer")
    case $state in
      Completed | gone) ;;
      Exception | Killed | Cancelled)
        said=$(jq -r '[.Messages | .. | .MessageId? | strings | gsub("[^A-Za-z0-9._]"; "")] | join(", ")' \
          "$FILES/answer")
        take_out
        stop "The BMC could not fetch the medium ($said). Often it only is busy: wait a minute, then paste the" \
          "block again. If that does not help, check the way from the BMC to the server of the medium."
        ;;
      *) echo 'the BMC still fetches the medium'; return 1 ;;
    esac
  fi
  look
  [ "$holds" = ours ] || { echo "the drive says: $holds"; return 1; }
}

eject() {
  local to
  look
  [ "$holds" = ours ] || return 0
  to=$(jq -r '.Actions["#VirtualMedia.EjectMedia"].target // ""' "$FILES/drive")
  echo '{}' > "$FILES/eject.json"
  send POST "$to" "$FILES/eject.json"
}

is_empty() {
  look
  [ "$holds" = empty ] || { echo "the drive says: $holds"; return 1; }
}

take_out() { # takes our medium out, never another one
  look
  [ "$holds" = ours ] || return 0
  retry 20 eject
  retry 120 is_empty
  holds=empty
}

choose() { # Cd or Hdd: for the next start only, and only while the machine is off
  local tag
  # The firmware reads the choice minutes after the power came on. A change in that time starts the old system.
  prove off
  ! has_choice "$1" || return 0
  tag=$(sed -n 's/^etag: *//Ip' "$FILES/headers" | tr -d '\r')
  [ -n "$tag" ] || tag=$(jq -r '.["@odata.etag"] // ""' "$FILES/system")
  jq -n --arg device "$1" \
    '{Boot: {BootSourceOverrideEnabled: "Once", BootSourceOverrideTarget: $device}}' > "$FILES/boot.json"
  send PATCH "$system" "$FILES/boot.json" ${tag:+"If-Match: $tag"}
}

chosen() { # Cd or Hdd
  ask "$system" "$FILES/system" || return 1
  has_choice "$1" || { echo "the BMC did not keep the choice $1 for the next start"; return 1; }
}

has_choice() { # Cd or Hdd, from $FILES/system
  local found
  found=$(jq -r '.Boot | "\(.BootSourceOverrideTarget) \(.BootSourceOverrideEnabled)"' "$FILES/system")
  [ "$found" = "$1 Once" ]
}

turn_on() { # [Cd]: sends one reset, right after a last look
  local info to
  prove off
  [ $# -eq 0 ] || chosen "$1" || stop 'The BMC forgot the choice of the CD. Paste the block again.'
  jq '.Actions["#ComputerSystem.Reset"]["ResetType@Redfish.AllowableValues"] // empty' "$FILES/system" \
    > "$FILES/kinds"
  if [ ! -s "$FILES/kinds" ]; then
    info=$(jq -r '.Actions["#ComputerSystem.Reset"]["@Redfish.ActionInfo"] // ""' "$FILES/system")
    ask "$info" "$FILES/info"
    jq '.Parameters[] | select(.Name == "ResetType") | .AllowableValues' "$FILES/info" > "$FILES/kinds"
  fi
  jq '. as $offered | first(("ForceOn", "On") | select(IN($offered[]))) | {ResetType: .}' \
    "$FILES/kinds" > "$FILES/reset.json"
  [ -s "$FILES/reset.json" ] || stop 'The BMC offers no way to turn the machine on.'
  to=$(jq -r '.Actions["#ComputerSystem.Reset"].target // ""' "$FILES/system")
  send POST "$to" "$FILES/reset.json"
}
"""

BEGIN = """\
address="%(address)s"
uuid="%(uuid)s" medium="%(medium)s"
%(pin)ssource "$FILES/bmc.sh"
prove
"""

# Only the key of the declared certificate counts, whatever name the certificate has. `curl` compares it before it
# sends the login.
PIN = """\
openssl x509 -in "%s" -noout -pubkey > "$FILES/key"
echo "pinnedpubkey = \\"$FILES/key\\"" >> "$FILES/api"
"""

IDENTITY = """\
%(prefix)s_NATIVE_ID=$uuid
"""

INSERT = """\
find_drive
# That of an earlier try has another address, so it would look like one of somebody else.
if [ "$power" = Off ] && runbook_load %(prefix)s_MEDIUM; then
  medium=$%(prefix)s_MEDIUM
  take_out
fi
medium=$(mark_of "%(url)s")
%(prefix)s_MEDIUM=$medium
look
# On a machine that is on with this medium, the installer runs already.
if [ "$power" != Off ] && [ "$holds" != ours ]; then stop_on; fi
if [ "$power" = Off ]; then
  code=$(curl --config "$FILES/medium"%(authority)s) ||
    stop 'The server of the medium does not give it to this computer. The reason is above.'
  [ "$code" = 200 ] || [ "$code" = 206 ] || stop "The server of the medium gave the status $code."
  checks %(verification)s
  # One that is in already can be half of it, from a try that was cut.
  take_out
  keep %(prefix)s_MEDIUM
  retry 20 insert
  retry 300 fetched
fi
"""

START = """\
others() { stop_on; }
find_drive
look
if [ "$power" = Off ]; then
  # A machine that is off after its start has ended its installer, or nobody knows what it did.
  unstarted %(prefix)s_STARTED
  [ "$holds" = ours ] || stop 'The medium is not in the machine. Go back to the block that puts it in.'
  retry 20 choose Cd
  retry 60 chosen Cd
  %(prefix)s_STARTED=$(date --utc +%%Y-%%m-%%dT%%H:%%M:%%SZ)
  keep %(prefix)s_STARTED
  retry 20 turn_on Cd
else
  # This time is known only when this block turned the machine on before.
  once %(prefix)s_STARTED others
fi
retry 120 power_is On
"""

EJECT = """\
find_drive
look
[ "$holds" = empty ] || [ "$holds" = ours ] || stop_others
take_out
disk=$(jq '.Boot["BootSourceOverrideTarget@Redfish.AllowableValues"] // [] | any(. == "Hdd")' \\
  "$FILES/system")
if [ "$power" = Off ] && [ "$disk" = true ]; then
  if choose Hdd && chosen Hdd; then
    echo 'The next start is from the disk.'
  else
    echo 'The BMC did not take the disk for the next start. Without the medium it comes next anyway.'
  fi
fi
"""

POWER = """\
if [ "$power" = Off ]; then
  retry 20 turn_on
fi
retry 120 power_is On
"""

CHECK = """\
find_drive
look
[ "$holds" != ours ] || stop 'The install medium is still in the machine.'
"""


UNVERIFIED = {"loses": "The input says that nobody checks the certificate of the BMC. So the login goes to whatever "
                       "answers at its address. Work only in a network where nobody else can answer there."}


def runbook(call):
    operation, prefix = call.inputs["operation"], call.inputs["prefix"]
    if operation == "power" and call.inputs["state"] != "on":
        raise Failure("runbook.unsupported", "A runbook only turns machines on.")
    login, trust, verification = access(call)
    macs = [nic["macAddress"] for nic in host_of(call)["nics"]]
    words = {"prefix": prefix, "address": host_of(call)["bmc"]["address"], "uuid": call.record.get("nativeID", ""),
             "medium": call.record.get("medium", ""),
             "pin": PIN % call.secret_file(trust) if verification == "certificate" else ""}
    files = {"bmc.sh": FUNCTIONS, "api": api(call, login, trust, verification), "macs": "\n".join(macs) + "\n"}

    def block(title, about, run, **more):
        return dict({"title": title, "about": about, "run": (BEGIN + run) % words, "files": files}, **more)

    outputs = {}
    if operation == "create":
        outputs = {"nativeID": "${%s_NATIVE_ID}" % prefix, "macAddresses": macs}
        instructions = [block(
            "Check that this is the declared machine", "The addresses of its network ports say which machine it is. "
            "The BMC is the small computer that controls the hardware, also while the machine is off.",
            IDENTITY, makes=[prefix + "_NATIVE_ID"], **UNVERIFIED if verification == "unverified" else {})]
    elif operation == "start":
        outputs = {"medium": "${%s_MEDIUM}" % prefix, "started": "${%s_STARTED}" % prefix}
        words.update(url=call.inputs["medium"]["url"], verification=media_verification(call), authority="")
        more = of_medium(call.inputs["medium"])
        if "medium.crt" in more:
            words["authority"] = ' --cacert "$FILES/medium.crt"'
        insert = block("Put the medium into the machine", "The BMC fetches it from its server and shows it to the "
                       "machine as a CD. That can take some minutes.", INSERT, makes=[prefix + "_MEDIUM"])
        insert["files"] = {**files, **more}
        words["medium"] = outputs["medium"]
        instructions = [insert, block(
            "Start the machine from the medium", "The choice of the CD holds for one start only. Do not change the "
            "start device in the console of the BMC before the installer runs.", START, makes=[prefix + "_STARTED"],
            loses="The installer on the medium erases disks of this machine, as the input declares. First look into "
                  "the console of the BMC: this must be the machine that you mean, and nobody may need what is on it.")]
    elif operation == "eject":
        instructions = [block("Take the install medium out", "Else the machine could start the installer again.",
                              EJECT)]
    elif operation == "power":
        instructions = [block("Turn the machine on", "It starts the system on its disk.", POWER)]
    elif call.inputs.get("until") == "off":
        instructions = [block("Wait until the machine is off", "The installer turns it off when it is done.",
                              "retry 900 power_is Off\n")]
    else:
        instructions = [block("Check the machine", "It is the declared one, and the install medium is out.",
                              CHECK if words["medium"] else "")]
    return {"programs": ["curl", "jq", "diff", "sha256sum"] + ["openssl"] * (verification == "certificate"),
            "outputs": outputs, "instructions": instructions}


CURL = 'noproxy = "*"\nproto = "=https"\nsilent\nshow-error\nconnect-timeout = 15\n'


def api(call, login, trust, verification):
    """How `curl` reaches the BMC. The login is only in this file, which is in memory and goes with the block."""
    text = CURL + 'user = "%s:%s"\n' % (call.secret(login, "username"), call.secret(login, "password"))
    if verification != "verified":
        return text + "insecure\n"
    return text + ('cacert = "%s"\n' % call.secret_file(trust) if trust else "")


def of_medium(medium):
    """The files to look at the medium as the BMC will, and to insert it. Its address is as good as a password for it,
    so it stays out of the arguments of programs."""
    body = {"Image": medium["url"], "Inserted": True, "TransferProtocolType": "HTTPS"}
    files = {"insert.json": json.dumps(body) + "\n",
             "medium": CURL + 'url = "%s"\nrange = "0-0"\noutput = "/dev/null"\nwrite-out = "%%{http_code}"\n'
                       % medium["url"]}
    if medium.get("trustBundle"):
        files["medium.crt"] = medium["trustBundle"]
    return files
