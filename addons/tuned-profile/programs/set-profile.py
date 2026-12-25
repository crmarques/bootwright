"""Sets the TuneD profile of the target, and brings the former one back when the add-on goes.

A file on the machine holds the owner mark and the former profile. Without it nobody could say after a removal whether
the profile is still ours: often it is the one that TuneD would choose itself.
"""

import json
import os
import re

from bootwright import wait
from bootwright.call import Failure, NoAnswer

NOTE = "/etc/bootwright/tuned-profile.json"
SERVICE = "tuned.service"
EVERY = 3
SET = r"""set -euo pipefail
note=%s owner=$1 profile=$2
if [ -e "$note" ]; then
  grep -qF "\"owner\": \"$owner\"" "$note" || { echo "Somebody else has set the profile: see $note" >&2; exit 1; }
fi
offered=$(tuned-adm list)
awk -v wanted="$profile" '$1 == "-" && $2 == wanted { found = 1 } END { exit !found }' <<< "$offered" ||
  { echo "TuneD has no such profile. It says: $offered" >&2; exit 1; }
systemctl enable --now tuned.service
if [ ! -e "$note" ]; then
  said=$(tuned-adm active 2>&1) || [[ $said == *'No current active profile'* ]] || { echo "$said" >&2; exit 1; }
  former=$(sed -n 's/^Current active profile: //p' <<< "$said")
  mkdir -p "${note%%/*}"
  printf '{"owner": "%%s", "former": "%%s"}' "$owner" "$former" > "$note.new"
  mv "$note.new" "$note"
fi
tuned-adm profile "$profile"
tuned-adm verify ||
  echo 'Some settings differ from the profile. Not all hardware has them. See /var/log/tuned/tuned.log on the machine.'
"""
CHECK = r"""set -euo pipefail
systemctl is-active tuned.service
systemctl is-enabled tuned.service
grep -F "\"owner\": \"$1\"" %s
tuned-adm active | grep -xF "Current active profile: $2"
"""


def program(call):
    host, profile = target(call), call.inputs["values"]["profile"]
    note = ours(call, host)
    offered = re.findall(r"^- (\S+)", host.run(["tuned-adm", "list"]).out, re.MULTILINE)
    if profile not in offered:
        raise Failure("input.invalid", "TuneD on %s has no profile `%s`. It has: %s." % (host.name, profile, ", ".join(offered)))
    if not runs(host):
        host.run(["systemctl", "enable", "--now", SERVICE])
    if note is None:
        host.run(["mkdir", "-p", os.path.dirname(NOTE)])
        host.write(NOTE, json.dumps({"owner": call.mark, "former": active(host)}))
    if active(host) != profile:
        host.run(["tuned-adm", "profile", profile])
        wait.until(call, "TuneD on %s has the profile `%s`" % (host.name, profile), lambda: active(host) == profile,
                   limit=60, every=EVERY)
    if host.run(["tuned-adm", "verify"], check=False).code != 0:
        call.note("Some settings of %s differ from the profile `%s`. Not all hardware has them."
                  " See /var/log/tuned/tuned.log there." % (host.name, profile))


def read(call):
    host, profile = target(call), call.inputs["values"]["profile"]
    try:
        note = ours(call, host)
    except Failure as error:
        if error.code == "safety.foreign":
            return call.answer("foreign", error.message)
        raise
    if note is None:
        return call.answer("absent")
    if not runs(host):
        return call.answer("partial", "TuneD does not run on %s, or does not start with it." % host.name)
    now = active(host)
    if now != profile:
        return call.answer("partial", "TuneD on %s has the profile `%s` and not `%s`." % (host.name, now, profile))
    return call.answer("present")


def remove(call):
    host = target(call)
    note = ours(call, host)
    if note is None:
        return
    # When somebody chose another profile meanwhile, that one stays.
    if active(host) == call.inputs["values"]["profile"] != note["former"]:
        host.run(["tuned-adm", "profile", note["former"]] if note["former"] else ["tuned-adm", "off"])
    host.run(["rm", "-f", NOTE])


def runbook(call):
    words = (call.inputs["target"].partition("/")[2], call.mark, call.inputs["values"]["profile"])
    if call.inputs["operation"] == "read":
        return {"instructions": [{
            "title": "Check the TuneD profile", "files": {"check.sh": CHECK % NOTE},
            "run": 'retry 60 on %s bash -s -- \\\n  "%s" \\\n  "%s" < "$FILES/check.sh"' % words}]}
    return {"instructions": [{
        "title": "Set the TuneD profile", "files": {"set.sh": SET % NOTE},
        "run": 'on %s bash -s -- \\\n  "%s" \\\n  "%s" < "$FILES/set.sh"' % words,
        "about": "A note on the machine keeps the profile that was there before, and says who set this one."}]}


def target(call):
    return call.host(call.inputs["target"].partition("/")[2])


def ours(call, host):
    """What the note says, or `None` when it is proved that there is none."""
    text = host.run(["sh", "-c", 'test ! -e "$1" || cat "$1"', "sh", NOTE]).out
    if not text:
        return None
    try:
        note = json.loads(text)
        owner, _ = note["owner"], note["former"]
    except (ValueError, KeyError, TypeError):
        raise NoAnswer("`%s` on %s cannot be read." % (NOTE, host.name)) from None
    if owner != call.mark:
        raise Failure("safety.foreign", "Another add-on or context has set the TuneD profile of %s: see `%s` there." % (
            host.name, NOTE))
    return note


def runs(host):
    return all(host.run(["systemctl", word, "--quiet", SERVICE], check=False).code == 0 for word in ("is-active", "is-enabled"))


def active(host):
    """The active profile, or an empty text when TuneD says that there is none."""
    result = host.run(["tuned-adm", "active"], check=False)
    found = re.search(r"^Current active profile: (.+)$", result.out, re.MULTILINE)
    if found:
        return found[1].strip()
    if "No current active profile" in result.out + result.err:
        return ""
    raise NoAnswer("`tuned-adm active` on %s names no profile: %s" % (
        host.name, result.err or result.out or "it says nothing."))
