"""Approves the first install plan of an operator when it holds exactly the declared CSVs, and waits until it runs.

It is a step of an add-on. `config` has `namespace`, `subscription`, `csvInputs` and either `catalog` or
`catalogInput`.
"""

import collections
import json
import re
import time

from bootwright import kube, wait
from bootwright.call import Failure

API = "operators.coreos.com/v1alpha1"
MARKET = "openshift-marketplace"
# Seconds. An error of the resolver often goes away by itself (OPENSHIFT-150).
RESOLVE, EVERY = 900, 10
SILENT = re.compile("error using catalogsource [^/ ]+/([^: ]+):")

Wanted = collections.namedtuple("Wanted", "namespace subscription catalog csvs")


def program(call):
    wanted, clear = declared(call), {"since": None}
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    wait.until(call, "the operator `%s` runs" % wanted.csvs[0], lambda: step(cluster, wanted, clear),
               every=EVERY, passes=(kube.Unavailable,))


def read(call):
    wanted, cluster = declared(call), kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    subscription = cluster.get(API, "Subscription", wanted.subscription, wanted.namespace)
    if subscription is None:
        return call.answer("absent")
    installed = kube.field(subscription, "status.installedCSV")
    if installed != wanted.csvs[0]:
        return call.answer("partial", "%s has `%s` and not `%s`."
                           % (name(wanted), installed or "no operator", wanted.csvs[0]))
    late = not_running(cluster, wanted)
    return call.answer("partial", late) if late else call.answer("present")


def remove(call):
    """The CSV goes with the namespace of the add-on (OPENSHIFT-153)."""


def declared(call):
    """The values of `config`, with those of the inputs that it names (OPENSHIFT-146)."""
    config, values = call.inputs["config"], call.inputs["values"]
    complete = all(config.get(key) for key in ("namespace", "subscription", "csvInputs"))
    if not complete or ("catalog" in config) == ("catalogInput" in config):
        raise Failure("input.invalid", "The step of %s needs `namespace`, `subscription`, `csvInputs` and either "
                      "`catalog` or `catalogInput`." % call.unit)
    for one in config["csvInputs"] + [config[key] for key in ("catalogInput",) if key in config]:
        if not values.get(one):
            raise Failure("input.invalid", "The step of %s names the input `%s`, which has no value."
                          % (call.unit, one))
    return Wanted(config["namespace"], config["subscription"],
                  config.get("catalog") or values[config["catalogInput"]],
                  [values[one] for one in config["csvInputs"]])


def step(cluster, wanted, clear):
    """Goes one step on and says how far it is. It gives true once the operator runs. `clear` holds since when
    OLM gives a clear error."""
    subscription = cluster.get(API, "Subscription", wanted.subscription, wanted.namespace)
    if subscription is None:
        raise wait.NotYet("%s does not exist" % name(wanted))
    installed = kube.field(subscription, "status.installedCSV")
    if installed and installed != wanted.csvs[0]:
        raise Failure("openshift.not-approved", "%s has installed `%s` already, and the input wants `%s`."
                      % (name(wanted), installed, wanted.csvs[0]))
    if installed:
        late = not_running(cluster, wanted)
        if late:
            raise wait.NotYet(late)
        return True
    refuse(name(wanted), {
        "installPlanApproval": (kube.field(subscription, "spec.installPlanApproval"), "Manual"),
        "source": (kube.field(subscription, "spec.source"), wanted.catalog),
        "sourceNamespace": (kube.field(subscription, "spec.sourceNamespace"), MARKET),
        "startingCSV": (kube.field(subscription, "spec.startingCSV"), wanted.csvs[0])})
    reference = kube.field(subscription, "status.installPlanRef")
    plan = reference and cluster.get(API, "InstallPlan", reference["name"], wanted.namespace)
    if not plan:
        raise wait.NotYet(unresolved(wanted, subscription, clear))
    if kube.field(plan, "status.phase") in (None, "", "Planning"):
        raise wait.NotYet("InstallPlan/%s is not complete yet" % reference["name"])
    check(wanted, subscription, reference, plan)
    if not plan["spec"]["approved"]:
        refuse_a_second(cluster, wanted, kube.field(subscription, "spec.name"))
        approve(cluster, plan)
    raise wait.NotYet("InstallPlan/%s is `%s`" % (reference["name"], kube.field(plan, "status.phase")))


def unresolved(wanted, subscription, clear):
    """Why there is no plan yet. OLM asks every catalog of the cluster, also those that nobody uses."""
    said = [one for one in kube.field(subscription, "status.conditions") or []
            if one.get("status") == "True" and one.get("message")]
    text = "; ".join("%s: %s" % (one["type"], one["message"]) for one in said) or "no install plan yet"
    catalogs = sorted(set(SILENT.findall(text)))
    if catalogs or not any(one["type"] == "ResolutionFailed" for one in said):
        clear["since"] = None
    elif clear["since"] is None:
        clear["since"] = time.monotonic()
    if catalogs:
        return "no answer yet from the catalogs %s. `oc get pods -n %s` shows why" % (", ".join(catalogs), MARKET)
    if clear["since"] and time.monotonic() - clear["since"] > RESOLVE:
        raise Failure("openshift.not-approved", "%s gets no install plan: %s" % (name(wanted), text))
    return text


def check(wanted, subscription, reference, plan):
    """OPENSHIFT-147. A bundle without a lookup proves nothing about its source."""
    sources = {str(one.get("identifier")): "%s/%s"
               % (kube.field(one, "catalogSourceRef.namespace"), kube.field(one, "catalogSourceRef.name"))
               for one in kube.field(plan, "status.bundleLookups") or []}
    csvs = sorted(plan["spec"]["clusterServiceVersionNames"])
    owners = [one["uid"] for one in plan["metadata"].get("ownerReferences", [])]
    rows = {"uid": (plan["metadata"]["uid"], reference["uid"]),
            "ownerReferences": (subscription["metadata"]["uid"] in owners, True),
            "clusterServiceVersionNames": (", ".join(csvs), ", ".join(sorted(wanted.csvs)))}
    rows.update({"source of " + csv: (sources.get(csv), "%s/%s" % (MARKET, wanted.catalog))
                 for csv in sorted(set(csvs) | set(sources))})
    refuse("InstallPlan/%s in %s" % (plan["metadata"]["name"], wanted.namespace), rows)


def refuse(what, rows):
    wrong = ["`%s` is `%s` and not `%s`" % (field, found, expected)
             for field, (found, expected) in rows.items() if found != expected]
    if wrong:
        raise Failure("openshift.not-approved", "%s is not as declared, so this step does not approve it: %s."
                      % (what, "; ".join(wrong)))


def refuse_a_second(cluster, wanted, package):
    """OPENSHIFT-154. OLM names the package in a label of each CSV that it installed. One that a person installed can
    lack it, but has the name."""
    mark, stem = "operators.coreos.com/%s." % package, wanted.csvs[0].split(".v")[0]
    others = [one for one in cluster.list(API, "Subscription") if kube.field(one, "spec.name") == package]
    for one in cluster.list(API, "ClusterServiceVersion"):
        labels = one["metadata"].get("labels") or {}
        if "olm.copiedFrom" not in labels and (one["metadata"]["name"].split(".v")[0] == stem
                                               or any(label.startswith(mark) for label in labels)):
            others.append(one)
    found = ["%s/%s in %s" % (one["kind"], one["metadata"]["name"], one["metadata"]["namespace"])
             for one in others if one["metadata"]["namespace"] != wanted.namespace]
    if found:
        raise Failure("safety.foreign", "The operator `%s` is there already in another namespace: %s. Both would share "
                      "their definitions in the cluster, so this step approves nothing." % (package, ", ".join(found)))


def approve(cluster, plan):
    """One patch. When the plan changed since it was read, the API refuses it, and the next look reads it again."""
    csvs = plan["spec"]["clusterServiceVersionNames"]
    try:
        cluster.patch(plan, [{"op": "test", "path": "/spec/clusterServiceVersionNames", "value": csvs},
                             {"op": "test", "path": "/spec/approved", "value": False},
                             {"op": "replace", "path": "/spec/approved", "value": True}])
    except kube.Refused as error:
        if error.reason != "Invalid":
            raise


def not_running(cluster, wanted):
    """Which declared CSV does not run yet, or an empty text."""
    for csv in wanted.csvs:
        found = cluster.get(API, "ClusterServiceVersion", csv, wanted.namespace)
        if kube.field(found, "status.phase") != "Succeeded":
            return "`%s` is `%s`: %s" % (
                csv, kube.field(found, "status.phase"), kube.field(found, "status.message"))
    return ""


def name(wanted):
    return "Subscription/%s in %s" % (wanted.subscription, wanted.namespace)


# --- The same by hand ------------------------------------------------------------------------------------------------

KUBE = """\
kube() { kubectl --kubeconfig "%s" --namespace "%s" "$@"; }
"""

APPROVE = """\
resolved() {
  local plan
  kube get subscriptions.operators.coreos.com "%(subscription)s" --output json > "$FILES/subscription"
  installed=$(jq -r '.status.installedCSV // empty' "$FILES/subscription")
  [ -z "$installed" ] || return 0
  jq -r '.status.conditions[]? | select(.status == "True") | .message // empty' "$FILES/subscription"
  plan=$(jq -r '.status.installPlanRef.name // empty' "$FILES/subscription")
  [ -n "$plan" ] || { echo 'There is no install plan yet.'; return 1; }
  kube get installplans.operators.coreos.com "$plan" --output json > "$FILES/plan"
  phase=$(jq -r '.status.phase // "Planning"' "$FILES/plan")
  [[ $phase != Planning && -n $phase ]] || { echo 'The install plan is not complete yet.'; return 1; }
}
retry 1800 resolved
installed=$(jq -r '.status.installedCSV // empty' "$FILES/subscription")
if [ -n "$installed" ]; then
  [ "$installed" = "%(first)s" ] || stop "Another version of the operator is there: $installed"
  exit 0
fi

wrong=$(jq -r --slurpfile wanted "$FILES/wanted.json" --slurpfile subscription "$FILES/subscription" \\
  --from-file "$FILES/check.jq" "$FILES/plan")
[ -z "$wrong" ] || stop "This install plan is not the declared one, so do not approve it: $wrong"
approved=$(jq .spec.approved "$FILES/plan")
[ "$approved" != true ] || exit 0

kube get subscriptions.operators.coreos.com,clusterserviceversions.operators.coreos.com \\
  --all-namespaces --output json > "$FILES/all"
others=$(jq -r --slurpfile wanted "$FILES/wanted.json" --slurpfile subscription "$FILES/subscription" \\
  --from-file "$FILES/others.jq" "$FILES/all")
[ -z "$others" ] || stop "Another namespace has this operator already, and both would share a part: $others"

# The cluster refuses this patch when the plan changed since the check. Then paste the block again.
jq --from-file "$FILES/approve.jq" "$FILES/plan" > "$FILES/patch.json"
plan=$(jq -r .metadata.name "$FILES/plan")
kube patch installplans.operators.coreos.com "$plan" --type json --patch-file "$FILES/patch.json"
"""

# OPENSHIFT-147.
CHECK = """\
. as $plan | $wanted[0] as $wanted | $subscription[0] as $subscription
| ([.status.bundleLookups[]? | {(.identifier): (.catalogSourceRef | "\\(.namespace)/\\(.name)")}]
  | add // {}) as $sources
| (.spec.clusterServiceVersionNames | sort) as $csvs
| ["installPlanApproval", $subscription.spec.installPlanApproval, "Manual"],
  ["source", $subscription.spec.source, $wanted.catalog],
  ["sourceNamespace", $subscription.spec.sourceNamespace, "%(market)s"],
  ["startingCSV", $subscription.spec.startingCSV, $wanted.csvs[0]],
  ["uid", $plan.metadata.uid, $subscription.status.installPlanRef.uid],
  ["ownerReferences", any($plan.metadata.ownerReferences[]?; .uid == $subscription.metadata.uid), true],
  ["clusterServiceVersionNames", $csvs, ($wanted.csvs | sort)],
  (($csvs + ($sources | keys) | unique)[] | ["source of \\(.)", $sources[.], "%(market)s/\\($wanted.catalog)"])
| select(.[1] != .[2]) | "\\(.[0]) is \\(.[1]) and not \\(.[2])."
""" % {"market": MARKET}

# OPENSHIFT-154.
OTHERS = """\
def stem: split(".v")[0];
$wanted[0] as $wanted | $subscription[0].spec.name as $package
| .items[] | select(.metadata.namespace != $wanted.namespace) | (.metadata.labels // {}) as $labels
| select(if .kind == "Subscription" then .spec.name == $package
  else ($labels | has("olm.copiedFrom") | not) and ((.metadata.name | stem) == ($wanted.csvs[0] | stem)
    or any($labels | keys[]; startswith("operators.coreos.com/\\($package)."))) end)
| "\\(.kind)/\\(.metadata.name) in \\(.metadata.namespace)"
"""

# OPENSHIFT-148.
PATCH = """\
[{op: "test", path: "/metadata/uid", value: .metadata.uid},
 {op: "test", path: "/metadata/resourceVersion", value: .metadata.resourceVersion},
 {op: "test", path: "/spec/clusterServiceVersionNames", value: .spec.clusterServiceVersionNames},
 {op: "test", path: "/spec/approved", value: false},
 {op: "replace", path: "/spec/approved", value: true}]
"""

RUNS = """\
runs() {
  local installed late
  installed=$(kube get subscriptions.operators.coreos.com "%(subscription)s" \\
    --output 'jsonpath={.status.installedCSV}')
  [ "$installed" = "%(first)s" ] || { echo "Installed is ${installed:-no version}."; return 1; }
  kube get clusterserviceversions.operators.coreos.com --output json > "$FILES/csvs"
  late=$(jq -r --slurpfile wanted "$FILES/wanted.json" --from-file "$FILES/late.jq" "$FILES/csvs")
  [ -z "$late" ] || { echo "$late"; return 1; }
}
"""
LATE = """\
(.items | map({(.metadata.name): .status}) | add // {}) as $found
| $wanted[0].csvs[] | select($found[.].phase != "Succeeded")
| "\\(.) is \\($found[.].phase // "not there"). \\($found[.].message // "")"
"""


def runbook(call):
    # Which inputs the step names decides what stands here, and never what is in them.
    names, config, values = call.real.inputs["config"], call.inputs["config"], call.inputs["values"]
    wanted = Wanted(config["namespace"], config["subscription"],
                    config.get("catalog") or values[names["catalogInput"]],
                    [values[one] for one in names["csvInputs"]])
    words = {"subscription": wanted.subscription, "first": wanted.csvs[0]}
    kube_, asked = KUBE % (call.inputs["cluster"]["kubeconfig"], wanted.namespace), json.dumps(wanted._asdict())
    check = {"files": {"wanted.json": asked, "late.jq": LATE}}
    if call.inputs["operation"] == "read":
        return {"programs": ["jq", "kubectl"], "instructions": [
            dict(check, title="Check the operator", run=kube_ + RUNS % words + "runs\n",
                 about="The declared version is installed, and it runs.")]}
    return {"programs": ["jq", "kubectl"], "instructions": [
        {"title": "Approve the first version of the operator", "run": kube_ + APPROVE % words,
         "files": {"wanted.json": asked, "check.jq": CHECK, "others.jq": OTHERS, "approve.jq": PATCH},
         "about": "The block approves the install plan only when it holds exactly the declared versions. A new catalog "
                  "can need up to half an hour before there is a plan."},
        dict(check, title="Wait until the operator runs", run=kube_ + RUNS % words + "retry 1800 runs\n",
             about="The cluster fetches the images of the operator first.")]}
