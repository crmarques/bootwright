"""The runbook: what a person types to hand a cluster over to Argo CD. The objects are those of the module, and the same
rules decide whether nothing would change."""

import json

from bootwright.call import Failure

from lib import applications, comparison
from lib.applications import MANAGER, ROOT

# The functions of all blocks.
FUNCTIONS = """\
kubeconfig="%(kubeconfig)s" namespace="%(namespace)s"
mark="%(mark)s" owner="%(owner)s"

cluster() {
  kubectl --kubeconfig "$kubeconfig" "$@"
}

look() { # reads the Applications of Argo CD. It goes on only when those of this platform are ours.
  local found
  cluster --namespace "$namespace" get applications.argoproj.io --output json > "$FILES/applications"
  found=$(ask '[foreign($wanted; $owner)] | join(", ")')
  [ -z "$found" ] || stop "This Application belongs to somebody else: $found"
}

ask() { # QUESTION [OPTION...]: answers a question of argocd.jq about the Applications
  jq -L "$FILES" --raw-output --slurpfile wanted "$FILES/wanted.json" --arg owner "$owner" "${@:2}" \\
    "include \\"argocd\\"; (\\$wanted[0] | given) as \\$wanted | $1" "$FILES/applications"
}

again() { # normal|hard NAME...: asks Argo CD for a new look at these Applications
  cluster --namespace "$namespace" annotate --overwrite applications.argoproj.io \\
    "${@:2}" "argocd.argoproj.io/refresh=$1"
}

objects() { # reads every object that the pages or Argo CD name, where the cluster knows its kind
  cluster api-resources --no-headers > "$FILES/kinds"
  ask 'named($wanted; $kinds)' --rawfile kinds "$FILES/kinds" > "$FILES/names.json"
  : > "$FILES/found"
  [ ! -s "$FILES/names.json" ] || cluster get --ignore-not-found --show-managed-fields --output json \\
    --filename "$FILES/names.json" > "$FILES/found"
  jq --slurp 'map(.items // [.]) | add // []' "$FILES/found" > "$FILES/objects"
}

login() { # FILE PASSWORD: the Secret with which Argo CD reads one repository
  jq --rawfile password "$2" '.data.password = ($password | rtrimstr("\\n"))
    | .data |= map_values(@base64)' "$FILES/$1" >> "$FILES/all.json"
}

nothing_differs() {
  local found
  look
  found=$(ask 'not_compared($wanted)')
  [ -z "$found" ] || stop "$found"
  objects
  found=$(ask 'differences($wanted; $objects[0])' --slurpfile objects "$FILES/objects")
  [ -z "$found" ] || stop "Argo CD must not take over yet. $found"
}
"""

QUESTIONS = r"""
def refresh: .metadata.annotations["argocd.argoproj.io/refresh"];
def mark: .metadata.annotations["argocd.argoproj.io/tracking-id"];
def owned($owner): .metadata.labels["bootwright.io/owner"] // "" | startswith($owner + "-");
# The name of our root that applied an Application, or null. A cluster can have one for its group too.
def its_root($wanted): "\(.metadata.namespace)/\(.metadata.name)" as $name | mark as $mark
  | [$wanted[] | select(.root and $mark == "\(.name):argoproj.io/Application:\($name)") | .name][0];
def others: map(select(.root | not));
def find($name): .items | map(select(.metadata.name == $name))[0];
def automatic: .spec.syncPolicy.automated | . != null and .enabled != false;
# Argo CD keeps this one already. So nobody holds or compares it again.
def kept($wanted): its_root($wanted) != null or automatic;
# A root that something else places does not have our mark.
def ours($wanted; $owner): owned($owner) or (.metadata.name | IN($wanted[] | select(.placed) | .name));
def foreign($wanted; $owner): . as $all | $wanted[].name as $name | $all | find($name)
  | select(. != null and (ours($wanted; $owner) or (its_root($wanted) as $root | $root != null
      and ($all | find($root) // {metadata: {}} | ours($wanted; $owner))) | not)) | .metadata.name;

def group: if .apiVersion | contains("/") then .apiVersion | split("/")[0] else "" end;
def key: [group, .kind, .metadata.namespace // "", .metadata.name];
def text: "\(.[1]) \(if .[2] == "" then "" else .[2] + "/" end)\(.[3])";
def object: {apiVersion: ([.group, .version] | map(select(. != null and . != "")) | join("/")), kind,
  metadata: ({name, namespace} | with_entries(select((.value // "") != "")))};
# The page of an add-on makes the text with the objects that it applied.
def whole: {apiVersion, kind,
  metadata: ({name, namespace, uid} | with_entries(select((.value // "") != "")))};
def given: map(.existing = (.existing // [] | map(whole))
  | if .objects then .objects |= (fromjson | map(whole)) else . end);
def by_key: map({key: (key | tostring), value: .}) | from_entries;

# What `kubectl api-resources` prints, as objects.
def served($kinds): $kinds | split("\n") | map([splits(" +")] | select(length > 3)
  | {name: .[0], apiVersion: .[-3], kind: .[-1]});

# One question to the cluster for each right that the limits of the repositories promise.
def reviews($kinds; $account; $namespace): .[]
  | if .admin then {verb: "*", group: "*", resource: "*"} else
      .namespaces[] as $place | .kinds[] | .kind as $kind
      | (.group | if . == "core" then "" else . end) as $group
      | ([served($kinds)[] | select([group, .kind] == [$group, $kind])][0].name
          // error("the cluster does not know the kind \($kind) of \($group)")) as $name
      | ("get", "list", "watch", "create", "update", "patch", "delete") as $verb
      | {verb: $verb, group: $group, resource: $name, namespace: $place} end
  | {apiVersion: "authorization.k8s.io/v1", kind: "SubjectAccessReview", spec: {resourceAttributes: .,
      user: "system:serviceaccount:\($namespace):\($account)",
      groups: ["system:serviceaccounts", "system:serviceaccounts:\($namespace)", "system:authenticated"]}};

def errors: [.status.conditions[]? | select(.type | endswith("Error")) | "\(.type): \(.message)"];
def unreadable: errors | map(select(test("^(ComparisonError|InvalidSpecError):")));
def fresh: .status.sync.comparedTo.source as $seen | .spec.source as $source
  | all("repoURL", "path", "targetRevision"; $seen[.] == $source[.]);

# Why Argo CD has not compared an application at its commit yet.
def not_compared($wanted): . as $all
  | $wanted | others[] | . as $one | $all | find($one.name)
  | if . == null then "it does not exist"
    elif kept($wanted) then empty
    elif refresh then "Argo CD looks at it"
    elif errors != [] then errors[0]
    elif fresh and .status.sync.revision == $one.commit and (.status.sync.status | IN("Synced", "OutOfSync"))
      then empty
    else "Argo CD has not compared it at this commit" end | "\($one.name): \(.)";

# Why Argo CD does not keep an application yet. One without a run only has to follow its branch.
def not_ready($wanted): . as $all | $wanted[] | . as $one | $all | find($one.name)
  | if . == null then "it does not exist"
    elif refresh then "Argo CD looks at it"
    elif unreadable != [] then unreadable[0]
    elif ($one.root or its_root($wanted) != null | not)
      or .spec.source.targetRevision != ($one.branch // .spec.source.targetRevision)
      or any(.spec.ignoreDifferences[]?.jsonPointers[]?; endswith("tracking-id"))
      or ($one.only_git or automatic | not)
      then "the root has not given it its final form"
    elif fresh | not then "Argo CD has not compared this form"
    elif $one.only_git then empty
    elif errors != [] then errors[0]
    elif ($one.root | not) and (.status.operationState.phase // "Succeeded") != "Succeeded"
      then "its last sync is \(.status.operationState | "\(.phase): \(.message)")"
    elif .status.sync.status != "Synced" then "its sync is \(.status.sync.status)"
    elif .status.health.status != "Healthy" then "its health is \(.status.health.status)"
    else empty end | "\($one.name): \(.)";

# The objects of all applications whose kind the cluster knows.
def named($wanted; $kinds): . as $all | (served($kinds) | map([group, .kind])) as $known
  | [$wanted[] | .objects[]?, (.name as $name | $all | find($name) | .status.resources[]? | object)]
  | unique_by(key)[] | select([group, .kind] | IN($known[])) | del(.metadata.uid);

# Whether an object shows that this application applied it. Argo CD never marks a CRD.
def taken($name; $namespace): if .kind == "CustomResourceDefinition"
  then .metadata.labels["bootwright.io/owner"] == null
    and any(.metadata.managedFields[]?; .manager == "argocd-controller" and .operation == "Apply")
  else mark == "\($name):\(group)/\(.kind):\(.metadata.namespace // $namespace // "")/\(.metadata.name)" end;

def allowed($access): $access.admin or (.[2] | IN($access.namespaces[]?))
  and (.[:2] | IN($access.kinds[]? | [(.group | if . == "core" then "" else . end), .kind]));

# What Argo CD would change, or take from somebody else.
def differences($wanted; $objects): . as $all | ($objects | by_key) as $live
  | $wanted | others[] | . as $one | ($all | find($one.name)) as $app
  | if $app | kept($wanted) then empty else
      ($app.status.resources // [] | map(. + {key: (object | key)})) as $rendered
      | (.objects // [] | by_key) as $made | (.objects // [] | map(key)) as $applied
      | (.existing | map(key)) as $existing
      | ($rendered[] | .key as $key | $live[$key | tostring] as $now
          # No mark shows the application of a CRD. So it counts only when Argo CD would not change it.
          | ($now != null and (.kind != "CustomResourceDefinition" or .status == "Synced")
              and ($now | taken($one.name; $app.spec.destination.namespace))) as $taken
          | if .requiresPruning then "Argo CD would delete it"
            elif .status == "Unknown" or ($key | allowed($one.access) | not)
              then "it is outside of the limits"
            elif $key | IN($applied[]) then
              if $now == null then "it is gone from the cluster"
              elif $now.metadata.uid != $made[$key | tostring].metadata.uid and ($taken | not)
                then "somebody replaced it"
              elif .status != "Synced" then "Argo CD would change it" else empty end
            elif $now == null then if $one.objects then "nobody applied it" else empty end
            elif $taken or ($key | IN($existing[])) then empty
            else "it is there already and belongs to somebody else" end
          | [$key, .]),
        ($applied[] | select(IN($rendered[].key) | not) | select($live[tostring])
          | [., "Git does not have it"])
      | "\($one.name): \(.[0] | text): \(.[1]). " end;

# What Argo CD has not taken over, or replaced. `before` has the objects as they were right before.
def not_taken($wanted; $objects; $before): . as $all
  | ($objects | by_key) as $live | ($before | by_key) as $old
  | $wanted[] | . as $one | ($all | find($one.name)) as $app
  | .objects[]? | key as $key | $live[$key | tostring] as $now
  | if $now == null then
      if [$app.status.resources[]? | object | key] | index([$key]) then "it is gone" else empty end
    elif $now.metadata.uid != ($old[$key | tostring] // $now).metadata.uid then "Argo CD replaced it"
    elif $now | taken($one.name; $app.spec.destination.namespace) then empty
    else "Argo CD has not taken it over" end | "\($one.name): \($key | text): \(.)";
"""

RIGHTS = """\
. "$FILES/argocd.sh"
cluster --namespace "$namespace" get statefulsets.apps,deployments.apps --output json \\
  --selector app.kubernetes.io/component=application-controller > "$FILES/controllers"
account=$(jq -r 'if (.items | length) == 1 then .items[0].spec.template.spec.serviceAccountName // "default"
  else error("there is not one controller of Argo CD") end' "$FILES/controllers")
cluster api-resources --no-headers > "$FILES/kinds"
jq -L "$FILES" --rawfile kinds "$FILES/kinds" --arg account "$account" --arg namespace "$namespace" \\
  'include "argocd"; reviews($kinds; $account; $namespace)' "$FILES/rights.json" > "$FILES/reviews.json"
cluster create --validate=false --filename "$FILES/reviews.json" --output json > "$FILES/answers"
missing=$(jq --slurp -r '[.[] | .items // [.] | .[] | select(.status.allowed != true)
  | .spec.resourceAttributes | "\\(.verb) \\(.resource) in \\(.namespace // "every namespace")"]
  | join(", ")' "$FILES/answers")
[ -z "$missing" ] || stop "Argo CD lacks rights that a repository needs: $missing"
"""

LIMITS = """\
. "$FILES/argocd.sh"
jq '(.spec.namespaceResourceWhitelist[] | select(.group == "core")).group = ""' \\
  "$FILES/limits.json" > "$FILES/all.json"
%(logins)s
apply "$kubeconfig" "$mark" "$FILES/all.json"%(roots)s
"""

HOLD = """\
. "$FILES/argocd.sh"
look
new=()
for name in %(names)s; do
  kept=$(ask 'find($name) // {metadata: {}} | kept($wanted)' --arg name "$name")
  [ "$kept" = false ] || { echo "Argo CD keeps $name already."; continue; }
  cat "$FILES/$name.json" >> "$FILES/all.json"
  new+=("$name")
done
if [ "${#new[@]}" -gt 0 ]; then
  apply "$kubeconfig" "$mark" "$FILES/all.json" %(manager)s
  again hard "${new[@]}"
fi

compared() {
  look
  open=$(ask 'not_compared($wanted)')
  [ -z "$open" ] || { echo "$open"; return 1; }
}
retry 900 compared
"""

COMPARE = """\
. "$FILES/argocd.sh"
nothing_differs
"""

ACTIVATE = """\
. "$FILES/argocd.sh"
nothing_differs
cp "$FILES/objects" "$FILES/before"
%(login)s
apply "$kubeconfig" "$mark" "$FILES/all.json"
%(roots)s
again normal %(names)s

taken_over() {
  look
  open=$(ask 'not_ready($wanted)')
  [ -z "$open" ] || { echo "$open"; return 1; }
  objects
  open=$(ask 'not_taken($wanted; $objects[0]; $before[0])' --slurpfile objects "$FILES/objects" \\
    --slurpfile before "$FILES/before")
  [[ $open != *' replaced it'* ]] || stop "$open"
  [ -z "$open" ] || { echo "$open"; return 1; }
}
retry 1800 taken_over
"""

CHECK = """\
. "$FILES/argocd.sh"
look
open=$(ask 'not_ready($wanted)')
[ -z "$open" ] || stop "$open"
"""


def runbook(call):
    operation, inputs = call.inputs["operation"], call.inputs
    words = dict(kubeconfig=inputs["cluster"]["kubeconfig"], namespace=inputs["namespace"], mark=call.mark,
                 owner=call.mark.partition("/")[0])
    repositories = inputs.get("repositories") or []
    engine, roots = next((one for one in repositories if one["engine"]), {}), applications.roots(inputs)
    written = [name for name in roots if name == ROOT or not applications.placed(inputs)]
    wanted = [{"name": name, "root": True, "placed": name not in written, "branch": engine.get("branch")} for name in roots]
    if operation == "read":
        wanted += [{"name": one["name"], "only_git": "path" not in one} for one in inputs["applications"]]
    else:
        prepared = _prepared(call, repositories)
        wanted += [_wanted(one) for one in prepared]
    # The root of a group and its project have the mark of the group (ARGOCD-35).
    marks = {name: '"$mark"' if name == ROOT else '"%s"' % inputs["group"]["mark"] for name in roots}
    files = {"argocd.sh": FUNCTIONS % words, "argocd.jq": QUESTIONS, "wanted.json": json.dumps(wanted, indent=1)}

    def answer(*instructions):
        return {"programs": ["kubectl", "jq"], "instructions": list(instructions)}

    if operation == "create":
        held = {one["name"] + ".json": _json(applications.held(one["file"], one["commit"])) for one in prepared}
        projects = {"limits-of-%s.json" % name: _json(applications.limits_of_root(name, roots[name], engine, inputs["namespace"])) for name in written}
        places = "".join('\napply "$kubeconfig" %s "$FILES/limits-of-%s.json"' % (marks[name], name) for name in written)
        return answer(*_first(call, files, repositories, projects, places), {
            "title": "Create the applications without a sync", "files": dict(files, **held),
            "about": "Such an application only compares Git with the cluster. When an error stays, repair its cause and "
                     "paste the block again: only then Argo CD forgets what it read.",
            "run": HOLD % {"manager": MANAGER, "names": " ".join('"%s"' % one["name"] for one in prepared)}})
    if operation == "compare":
        return answer({
            "title": "See that Argo CD would change nothing", "files": files, "run": COMPARE,
            "about": "The block names each object that differs. The page of the application in the console of Argo CD "
                     "shows its fields."})
    if operation == "activate":
        texts = {name + ".json": _json(applications.root(name, roots[name], engine, inputs["namespace"])) for name in written}
        login, texts["login.json"] = _login("login.json", engine, inputs["namespace"])
        return answer({
            "title": "Let Argo CD take over", "files": dict(files, **texts),
            "about": "Now Argo CD gets its login for the engine files, and the root application, which gives all others "
                     "their final form, with a sync. " + "".join(
                         "Something else places `%s`, and the block waits for it. " % name for name in roots if name not in written) +
                     "From now on, a change of the content goes through Git.",
            "run": ACTIVATE % {"names": " ".join(roots), "login": login, "roots": "\n".join(
                'apply "$kubeconfig" %s "$FILES/%s.json" %s' % (marks[name], name, MANAGER) if name in written else
                'retry 900 cluster --namespace "$namespace" get applications.argoproj.io %s' % name for name in roots)}})
    return answer({"title": "Check that Argo CD keeps everything", "files": files, "run": CHECK,
                   "about": "Each application is in sync, healthy and under the root."})


def _prepared(call, repositories):
    """The applications with variables. A file from Git that is not as the module gives it ends the runbook (ARGOCD-33).
    So the form of the module is always the right one here."""
    found = []
    for real, one in zip(comparison.prepared(call.real), call.inputs["applications"]):
        if real["wrong"]:
            raise Failure("runbook.unsupported", "Nobody can hand over the application `%s`. %s" % (
                real["name"], real["wrong"][0]["message"]))
        if real["only_git"]:
            one = applications.from_git(one["name"], one["file"])
        repository = next(each for each in repositories if each["name"] == real["repository"])
        found.append(dict(one, only_git=real["only_git"], branch=repository["branch"], access=repository.get("access"),
                          commit=call.inputs["commits"][repository["name"]],
                          file=applications.engine_file(one, repository, call.inputs["namespace"])))
    return found


def _wanted(one):
    """What the questions need to know about an application."""
    found = {name: one[name] for name in ("name", "only_git", "branch", "access", "commit")}
    found["existing"] = one.get("existing") or []
    if "objects" in one:
        found["objects"] = one["objects"]  # a variable with JSON: only the page of the add-on knows its objects
    return found


def _login(file, repository, namespace):
    """The line of a block that makes a login, and the text of the file that it needs."""
    secret = dict(applications.login(repository, namespace, ""), data={
        "type": "git", "url": repository["url"], "username": repository["login"]["username"]})
    return 'login "%s" "%s"' % (file, repository["login"]["password"]), _json(secret)


def _first(call, files, repositories, projects, places):
    """The rights of Argo CD, its logins for the content, and its limits."""
    namespace, logins, secrets = call.inputs["namespace"], [], {}
    for one in repositories:
        if not one["engine"]:
            file = "login-%s.json" % one["name"]
            line, secrets[file] = _login(file, one, namespace)
            logins.append(line)
    rights = [one["access"] for one in repositories if one.get("access")]
    limits = [applications.limits(one, namespace) for one in repositories if one.get("access")]
    return [
        {"title": "Check the rights of Argo CD", "files": dict(files, **{"rights.json": _json(rights)}), "run": RIGHTS,
         "about": "Argo CD needs every right that the limits of a repository promise."},
        {"title": "Place the logins and the limits of Argo CD", "run": LIMITS % {"logins": "\n".join(logins), "roots": places},
         "files": dict(files, **secrets, **projects, **{"limits.json": "\n".join(map(_json, limits))}),
         "about": "Argo CD reads each repository with a login that only reads. The limits say what the content of a "
                  "repository may change."}]


def _json(one):
    return json.dumps(one, indent=1)
