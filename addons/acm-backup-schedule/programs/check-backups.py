"""Waits until the hub has a whole backup and every other hub of its group can read it (CLUSTER-ADDONS-42).

It changes nothing. `read` says the same without waiting.
"""

import datetime
import json

from bootwright import kube, wait
from bootwright.call import Failure

NAME, SPACE = "acm", "open-cluster-management-backup"
HUB, VELERO = "cluster.open-cluster-management.io/v1beta1", "velero.io/v1"
MADE_BY, PART = "cluster.open-cluster-management.io/backup-cluster", "velero.io/schedule-name"
# The vendor makes one backup for each of these. The last one expires a few minutes after the next one is due.
PARTS = ("acm-credentials-schedule", "acm-managed-clusters-schedule", "acm-resources-generic-schedule",
         "acm-resources-schedule", "acm-validation-policy-schedule")
FAILED = ("Failed", "PartiallyFailed", "FailedValidation")
QUIET = ("BackupCollision", "Paused")  # a schedule in these phases makes no backup


def program(call):
    here, others = hubs(call)

    def look():
        text, final = problem(here, others)
        if final:
            raise Failure("addons.not-ready", text)
        if text:
            raise wait.NotYet(text)
        return True

    wait.until(call, "every hub has the last backup", look, every=10, passes=(kube.Unavailable,))


def read(call):
    here, others = hubs(call)
    if here.get(HUB, "BackupSchedule", NAME, SPACE) is None:
        return call.answer("absent")
    text, _ = problem(here, others)
    return call.answer("partial", text) if text else call.answer("present")


def remove(call):
    """The check has no effect. The backups stay in the bucket until they expire."""


def names(call):
    """The hub that makes the backups, and the others. One that is lost is not among the clusters of the call."""
    target = call.inputs["target"]
    here = target if target.startswith("KubernetesCluster/") else "KubernetesCluster/" + call.objects[target]["spec"]["primaryRef"]
    return here, sorted(one for one in call.inputs["clusters"] if one != here)


def hubs(call):
    here, others = names(call)
    logins = call.inputs["clusters"]
    return kube.Cluster(call, logins[here]["kubeconfig"]), {
        one.partition("/")[2]: kube.Cluster(call, logins[one]["kubeconfig"]) for one in others}


def problem(here, others):
    """What is wrong or missing, and whether waiting cannot help. An empty text: nothing."""
    for name, hub in others.items():
        for one in hub.list(HUB, "BackupSchedule", SPACE):
            if kube.field(one, "status.phase") not in QUIET:
                return ("`%s` has BackupSchedule/%s and makes backups too. Only the active hub may: a restore takes the last "
                        "backup, whoever made it." % (name, one["metadata"]["name"])), True

    schedule = here.get(HUB, "BackupSchedule", NAME, SPACE)
    phase, said = kube.field(schedule, "status.phase"), kube.field(schedule, "status.lastMessage") or "no message"
    if phase is None:
        return "ACM has not looked at BackupSchedule/%s yet" % NAME, False
    if phase in QUIET:
        return "BackupSchedule/%s is `%s` and makes no backup: %s" % (NAME, phase, said), True
    if phase not in ("New", "Enabled"):
        return "BackupSchedule/%s is `%s`: %s" % (NAME, phase, said), False

    # The bucket also has the backups that another hub made before.
    hubs_of = [(one["metadata"].get("labels") or {}).get(MADE_BY) for one in here.list(VELERO, "Schedule", SPACE)]
    hub = next(filter(None, hubs_of), None)
    if not hub:
        return "there is no Schedule of Velero yet", False
    made = [one for one in here.list(VELERO, "Backup", SPACE, labels={MADE_BY: hub}) if kube.field(one, "status.phase") != "Deleting"]
    wanted = []
    for part in PARTS:
        all_ = [one for one in made if one["metadata"]["labels"].get(PART) == part]
        ended = [one for one in all_ if kube.field(one, "status.phase") in FAILED + ("Completed",)]
        if not ended:
            return "there is no backup of `%s` that has ended" % part, False
        last = max(ended, key=when)
        if kube.field(last, "status.phase") != "Completed":
            # After a repair, the next one can be at work already.
            works = any(when(one) > when(last) for one in all_)
            return "Backup/%s is `%s`: %s" % (last["metadata"]["name"], kube.field(last, "status.phase"), reason(last)), not works
        wanted.append(last)
    ends = kube.field(wanted[-1], "status.expiration")
    now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    if ends and ends < now:  # both in the one form that Kubernetes writes
        return "the next backup is overdue. The last one is from %s" % when(wanted[-1])[0], False

    for name, hub in others.items():
        known = {one["metadata"]["name"] for one in hub.list(VELERO, "Backup", SPACE)}
        late = [one["metadata"]["name"] for one in wanted if one["metadata"]["name"] not in known]
        if late:
            return "`%s` does not see Backup/%s yet" % (name, late[0]), False
    return "", False


def when(backup):
    """What orders backups. Velero can make the object again from the bucket, and then only its status has the old time."""
    return kube.field(backup, "status.startTimestamp") or backup["metadata"]["creationTimestamp"], backup["metadata"]["name"]


def reason(backup):
    status = backup["status"]
    said = [status["failureReason"]] if status.get("failureReason") else status.get("validationErrors") or []
    return "; ".join(said) or "%d errors. The log of Velero in %s names them" % (status.get("errors", 0), SPACE)


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMIT = 2700  # seconds, as in addon.yaml
# Both give nothing when all is well. A text that begins with `!` ends the wait.
HERE = """\
def when: [.status.startTimestamp // .metadata.creationTimestamp, .metadata.name];
def last($parts; $made):
  $parts[] as $part
  | [$made[] | select(.metadata.labels["%(part)s"] == $part and .status.phase != "Deleting")] as $all
  | [$all[] | select(.status.phase | IN("Completed", "Failed", "PartiallyFailed", "FailedValidation"))]
  | max_by(when)
  | when as $time
  | if .metadata == null then "There is no backup of \\($part) that has ended."
    elif .status.phase != "Completed" then
      if any($all[]; when > $time) then "" else "!" end
      + "Backup/\\(.metadata.name) is \\(.status.phase). The log of Velero says why."
    elif $part == $parts[-1] and .status.expiration != null and (.status.expiration | fromdate) < now
      then "The next backup is overdue. The last one is from \\($time[0])."
    else empty end;
([.items[] | select(.kind == "BackupSchedule" and .metadata.name == "%(name)s")][0]) as $schedule
| ([.items[] | select(.kind == "Schedule") | .metadata.labels["%(made_by)s"] // empty][0]) as $hub
| [.items[] | select(.kind == "Backup" and .metadata.labels["%(made_by)s"] == $hub)] as $made
| $schedule.status.phase as $phase
| if $phase == null then "ACM has not looked at BackupSchedule/%(name)s yet."
  elif $phase | IN("BackupCollision", "Paused") then "!The schedule is \\($phase): \\($schedule.status.lastMessage)"
  elif $phase | IN("New", "Enabled") | not then "The schedule is \\($phase): \\($schedule.status.lastMessage)"
  elif $hub == null then "There is no Schedule of Velero yet."
  else first(last(%(parts)s; $made)) // empty end
""" % {"part": PART, "made_by": MADE_BY, "name": NAME, "parts": json.dumps(PARTS)}
THERE = """\
def when: [.status.startTimestamp // .metadata.creationTimestamp, .metadata.name];
[.items[] | select(.kind == "Backup") | .metadata.name] as $known
| ([$here[0].items[] | select(.kind == "Schedule") | .metadata.labels["%(made_by)s"] // empty][0]) as $hub
| if any(.items[]; .kind == "BackupSchedule" and (.status.phase | IN("BackupCollision", "Paused") | not))
  then "!\\($name) makes backups too, and only the active hub may."
  else first(%(parts)s[] as $part
    | [$here[0].items[] | select(.kind == "Backup" and .status.phase == "Completed"
        and .metadata.labels["%(made_by)s"] == $hub and .metadata.labels["%(part)s"] == $part)]
    | max_by(when) | .metadata.name | select(IN($known[]) | not)
    | "\\($name) does not see \\(.) yet.") // empty end
""" % {"part": PART, "made_by": MADE_BY, "parts": json.dumps(PARTS)}
LOOK = """\
look() { # LOGIN FILE
  kubectl --kubeconfig "$1" --namespace %s get --output json \\
    backupschedules.cluster.open-cluster-management.io,schedules.velero.io,backups.velero.io > "$FILES/$2"
}
say() { # what the look gave. Nothing: all is well.
  [ -n "$1" ] || return 0
  [[ $1 != !* ]] || stop "${1#!}"
  echo "$1"
  return 1
}
whole() {
  local said
  look "%s" here
  said=$(jq -r --from-file "$FILES/here.jq" "$FILES/here")
  say "$said" || return 1
%s}
"""
OTHER = """\
  look "%(login)s" there
  said=$(jq -r --arg name "%(name)s" --slurpfile here "$FILES/here" --from-file "$FILES/there.jq" "$FILES/there")
  say "$said" || return 1
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the block below ends only when all this is true
    here, others = names(call.real)
    logins = call.inputs["clusters"]
    more = "".join(OTHER % {"login": logins[one]["kubeconfig"], "name": one.partition("/")[2]} for one in others)
    files = {"here.jq": HERE}
    if others:
        files["there.jq"] = THERE
    return {"programs": ["jq", "kubectl"], "instructions": [{
        "title": "Wait for the first backup", "files": files,
        "run": LOOK % (SPACE, logins[here]["kubeconfig"], more) + "retry %d whole\n" % LIMIT,
        "about": "It starts at once and takes some minutes. The block ends when each part of it ended well"
                 + (", and the other hub can read it." if others else ".")}]}
