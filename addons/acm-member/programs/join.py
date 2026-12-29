"""Joins a cluster to the active hub of a group, and takes it away again (CLUSTER-ADDONS-45 to CLUSTER-ADDONS-49).

The hub makes the content for the cluster and never gets a login of it: the agent in this content asks the hub to join. The
content holds a login of the hub and its pull secret. So it goes from one cluster to the other only over the standard input,
and what a cluster says about it is not shown.
"""

import base64
import binascii
import json
import re

from bootwright import kube, run, wait
from bootwright.call import Failure

HUB, AGENT, WORK = ("%s.open-cluster-management.io/v1" % group for group in ("cluster", "operator", "work"))
SPACE, NAME, CRD = "open-cluster-management-agent", "klusterlet", "klusterlets.operator.open-cluster-management.io"
LOGINS = ("bootstrap-hub-kubeconfig", "hub-kubeconfig-secret")  # what the agent uses to ask, and after it joined
STATES = ("HubAcceptedManagedCluster", "ManagedClusterJoined", "ManagedClusterConditionAvailable")
SERVER = re.compile(r'^[ -]*server: *"?([^" \n]+)"?$', re.MULTILINE)
# The work of the add-ons of the hub, and of its backup, which makes it anew each time.
OWN = ("open-cluster-management.io/addon-name", "open-cluster-management.io/addon-name-work")


def program(call):
    if of_the_group(call):
        raise Failure("input.invalid", IS_HUB % call.inputs["target"])
    pair = Pair(call)
    pair.until("the agent of this cluster belongs to no other hub", pair.free)
    found = pair.ask(pair.known)
    # The hub and people change its labels later, so what is there stays as it is.
    if not pair.ours(found) or found["metadata"].get("deletionTimestamp"):
        pair.until("the hub knows this cluster", pair.enter)
    if pair.ask(pair.missing) == "":
        return
    content = pair.until("the hub has the content for this cluster", pair.content)
    pair.until("no old agent is left", pair.calm)
    pair.until("this cluster takes the agent", lambda: pair.give(content))
    pair.until("the hub manages this cluster", lambda: pair.joined(content))


def read(call):
    pair = Pair(call)
    found = pair.known()
    if of_the_group(call) and not pair.ours(found):
        return call.answer("absent")
    agent = pair.member.get(AGENT, "Klusterlet", NAME)
    if found and not pair.hub.owned(found):
        return call.answer("foreign", pair.foreign)
    try:
        pair.free()
    except Failure as error:
        if error.code != "safety.foreign":
            raise
        return call.answer("foreign", error.message)
    if not found and not agent and pair.member.get("v1", "Namespace", SPACE) is None:
        return call.answer("absent")
    text = pair.missing()
    return call.answer("partial", text) if text else call.answer("present")


def remove(call):
    pair = Pair(call)
    found = pair.ask(pair.known)
    if of_the_group(call) and not pair.ours(found):
        return  # it never joined
    pair.until("the agent of this cluster belongs to no other hub", pair.free)
    for one in pair.ask(lambda: pair.servers(LOGINS[1])):
        if one != pair.addresses[pair.primary]:
            raise Failure("addons.not-ready", "The agent of this cluster still works for the hub at %s, and `primaryRef` names %s. Run `bootwright apply` "
                          "first, or name the old hub again." % (one, pair.primary))
    if found:
        if not pair.hub.owned(found):
            raise Failure("safety.foreign", pair.foreign)
        others = pair.ask(lambda: pair.work(pair.hub))
        if others:
            raise Failure("addons.not-ready", "The hub has more work on this cluster: %s in the namespace %s. When the cluster leaves the hub, all that "
                          "this work made is deleted. Take it away on the hub first." % (", ".join(others), pair.name))
        # While the agent answers, the hub takes it away. Else the hub gives up after some minutes, and the agent stays. The
        # orders to the agent belong to this object. When they go first, the agent loses its programs before it is done.
        pair.hub.delete(found, limit=900, dependents="Background")
    pair.until("the agent is gone", pair.gone)


IS_HUB = "%s is a hub of this group. A hub manages itself and joins no other one."


def of_the_group(call):
    """Whether the target is itself a hub of the group."""
    return call.inputs["target"].partition("/")[2] in call.objects[call.inputs["objects"]["hub"]]["spec"]["clusterRefs"]


def address(cluster):
    return ((cluster.get("facts") or {}).get("apiURL") or "").rstrip("/")


def entry(call, name):
    labels = {"cloud": "auto-detect", "vendor": "auto-detect", **(call.inputs["values"].get("labels") or {})}
    # Without the annotation, the hub turns no policy and no application on for the cluster.
    return {"apiVersion": HUB, "kind": "ManagedCluster", "spec": {"hubAcceptsClient": True}, "metadata": {
        "name": name, "labels": labels, "annotations": {"agent.open-cluster-management.io/create-with-default-klusterletaddonconfig": "true"}}}


def decoded(text, what):
    try:
        return base64.b64decode(text, validate=True).decode("utf-8")
    except (binascii.Error, UnicodeDecodeError):
        raise Failure("build.failed", what + " is no text.") from None


class Pair:
    """The active hub and this cluster."""

    def __init__(self, call):
        group, logins = call.objects[call.inputs["objects"]["hub"]]["spec"], call.inputs["clusters"]
        self.call, self.name = call, call.inputs["target"].partition("/")[2]
        # A hub that is lost has no login here. Nobody can ask it, so it counts as one of others.
        there = [one for one in group["clusterRefs"] if "KubernetesCluster/" + one in logins]
        self.addresses = {one: address(call.objects["KubernetesCluster/" + one]) for one in there}
        self.clusters = {one: kube.Cluster(call, logins["KubernetesCluster/" + one]["kubeconfig"]) for one in there}
        self.primary, self.hub = group["primaryRef"], self.clusters[group["primaryRef"]]
        self.member = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
        self.foreign = "The hub has a ManagedCluster/%s that does not belong to %s." % (self.name, call.unit)

    def until(self, what, look):
        return wait.until(self.call, what, look, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")

    def ask(self, look):
        """What a look gives, also nothing, as soon as the cluster answers."""
        return self.until("the clusters answer", lambda: [look()])[0]

    # --- On the hub ---

    def known(self):
        return self.hub.get(HUB, "ManagedCluster", self.name)

    def ours(self, found):
        return bool(found) and self.hub.owned(found)

    def enter(self):
        try:
            return self.hub.apply([entry(self.call, self.name)])
        except kube.Refused as error:
            if "is terminating" in error.detail:
                raise wait.NotYet("the hub still deletes the namespace that this cluster had there before") from None
            raise

    def content(self):
        """The two parts of the content, the kinds first."""
        found = self.hub.get("v1", "Secret", self.name + "-import", self.name)
        parts = [((found or {}).get("data") or {}).get(part) for part in ("crds.yaml", "import.yaml")]
        if not all(parts):
            raise wait.NotYet("Secret/%s-import is not there" % self.name)
        return [decoded(part, "The content of the hub") for part in parts]

    def work(self, hub):
        """What people and other products bring to this cluster through a hub."""
        return ["ManifestWork/" + one["metadata"]["name"] for one in hub.list(WORK, "ManifestWork", self.name)
                if one["metadata"]["name"] not in (self.name + "-klusterlet", self.name + "-klusterlet-crds")
                and not set(OWN) & set(one["metadata"].get("labels") or {})]

    def missing(self):
        """What is missing until the hub manages the cluster. An empty text: nothing. A hub that was off still shows what was
        true before, so the agent must be there too, with a login of this hub."""
        found = self.known()
        if found is None:
            return "the hub does not know this cluster"
        if found["metadata"].get("deletionTimestamp"):
            return "the hub is deleting this cluster"
        for one in STATES:
            condition = next((each for each in (found.get("status") or {}).get("conditions") or [] if each["type"] == one), {})
            if condition.get("status") != "True":
                return "%s is %s: %s" % (one, condition.get("status", "not there"), condition.get("message") or "no message")
        agent = self.member.get(AGENT, "Klusterlet", NAME)
        if not agent or agent["metadata"].get("deletionTimestamp") or self.addresses[self.primary] not in self.servers(LOGINS[1]):
            return "the agent of this cluster does not work for this hub"
        return ""

    def joined(self, content):
        text = self.missing()
        if not text:
            return True
        # An old hub has its own login among its orders. As long as the agent works for it, it writes this one back.
        if self.addresses[self.primary] not in self.servers(LOGINS[0]):
            self.give(content)
        raise wait.NotYet(text)

    # --- On this cluster ---

    def servers(self, name):
        """The hubs that a login of the agent names."""
        found = self.member.get("v1", "Secret", name, SPACE)
        login = ((found or {}).get("data") or {}).get("kubeconfig")
        if not login:
            return []
        named = [one.rstrip("/") for one in SERVER.findall(decoded(login, "The login of the agent"))]
        if not named:
            raise Failure("safety.unknown", "Secret/%s in %s names no hub, so it is not known who manages this cluster." % (name, SPACE))
        return named

    def free(self):
        """Ends when an agent on this cluster works for a hub outside the group, or under another name."""
        spec = (self.member.get(AGENT, "Klusterlet", NAME) or {}).get("spec") or {}
        for field, wanted, words in (("clusterName", self.name, "works for its hub under the name"), ("namespace", SPACE, "is of others, in the namespace")):
            if spec.get(field) not in (None, "", wanted):
                raise Failure("safety.foreign", "The agent of this cluster %s %s. Detach the cluster on that hub first." % (words, spec[field]))
        for name in LOGINS:
            for one in self.servers(name):
                if one not in self.addresses.values():
                    raise Failure("safety.foreign", "The hub at %s manages this cluster, and it is not in the group, or it is lost. Detach the cluster there "
                                  "first. When that hub is lost for good, see `Another hub took over` in the README of `acm-member`." % one)
        return True

    def spared(self):
        """Ends when the new hub lacks work of the old one: the agent would delete what this work made, an hour after the move."""
        named = self.servers(LOGINS[1])
        for one, hub in self.clusters.items():
            if one != self.primary and self.addresses[one] in named:
                left = sorted(set(self.work(hub)) - set(self.work(self.hub)))
                if left:
                    raise wait.NotYet("the hub %s brings %s to this cluster, and the hub %s does not have it. The move would delete what it made here"
                                      % (one, ", ".join(left), self.primary))

    def release(self):
        """The agent and its namespace. The operator in this namespace takes the finalizer of a deleted agent away. When the
        namespace went first, nobody does it, and the vendor says to do it by hand."""
        agent, space = self.member.get(AGENT, "Klusterlet", NAME), self.member.get("v1", "Namespace", SPACE)
        if agent and not space and agent["metadata"].get("deletionTimestamp") and agent["metadata"].get("finalizers"):
            try:
                self.member.patch(agent, [{"op": "replace", "path": "/metadata/finalizers", "value": []}])
            except kube.Refused as error:
                if error.reason not in ("NotFound", "Invalid"):  # somebody was faster
                    raise
        return agent, space

    def calm(self):
        """What came to an old agent now would go away with it."""
        crd = self.member.get("apiextensions.k8s.io/v1", "CustomResourceDefinition", CRD)
        if any(one and one["metadata"].get("deletionTimestamp") for one in (*self.release(), crd)):
            raise wait.NotYet("the old agent is on its way out")
        return True

    def give(self, content):
        """Applies both parts without the owner mark: the hub changes these objects later and takes them away."""
        self.free()  # the waiting before this can take long
        self.spared()
        try:
            for part in content:
                self.member.command(["apply", "--server-side", "--force-conflicts", "--field-manager=bootwright", "-f", "-"], input=part)
        except kube.Unavailable:
            raise wait.NotYet("the cluster does not know a kind of it yet, or does not answer") from None
        except kube.Refused as error:
            if "being terminated" in error.detail:
                raise wait.NotYet("a namespace of the old agent is on its way out") from None
            raise Failure("addons.refused", "This cluster refuses the agent of the hub (%s). Its words can hold a secret, so they are not shown." % error.reason) from None
        except run.Failed:
            raise Failure("addons.refused", "This cluster did not take the agent of the hub. The words can hold a secret, so they are not shown.") from None
        return True

    def gone(self):
        agent, space = self.release()
        if agent:
            self.member.gone(agent, dependents="Background")
        if space:
            raise wait.NotYet("Namespace/%s is still there" % SPACE)
        return True


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMIT = 1800  # seconds, as in addon.yaml
JOIN = """\
hub() { kubectl --kubeconfig "%(hub)s" "$@"; }
here() { kubectl --kubeconfig "%(cluster)s" "$@"; }
space=%(space)s crd=%(crd)s
agent() { # FIELD: prints this field of the agent. Without an agent it prints nothing.
  local kind
  kind=$(here get customresourcedefinitions "$crd" --ignore-not-found --output name)
  [ -z "$kind" ] || here get "$crd" klusterlet --ignore-not-found --output "jsonpath={$1}"
}
servers() { # LOGIN: prints the hubs that this login of the agent names
  local login
  login=$(here --namespace "$space" get secret "$1" --ignore-not-found \\
    --output 'jsonpath={.data.kubeconfig}' | base64 --decode)
  [ -n "$login" ] || return 0
  sed -nE 's/^[ -]*server: *"?([^" ]+)"?$/\\1/p' <<< "$login" | sed 's,/$,,' | grep . ||
    stop "The login $1 of the agent names no hub."
}
free() { # whether no agent works for another hub here, or under another name
  local found login one
  found=$(agent .spec.clusterName)
  [ -z "$found" ] || [ "$found" = "%(name)s" ] ||
    stop "The agent of this cluster works for its hub under the name $found." \\
      "Detach the cluster on that hub first."
  found=$(agent .spec.namespace)
  [ -z "$found" ] || [ "$found" = "$space" ] ||
    stop "The agent of this cluster is of others, in the namespace $found." \\
      "Detach the cluster on that hub first."
  for login in %(logins)s; do
    found=$(servers "$login")
    while read -r one; do
      [ -z "$one" ] || [ "$one" = "%(active)s" ] ||
        stop "The hub at $one manages this cluster. Detach the cluster there first." \\
          "When that hub is lost for good, see 'Another hub took over' in the README of acm-member."
    done <<< "$found"
  done
}
left() { # whether the hub is done with an earlier time of this cluster
  local found date='jsonpath={.metadata.deletionTimestamp}'
  found=$(hub get namespaces "%(name)s" --ignore-not-found --output "$date")
  [ -z "$found" ] || { echo 'The hub still deletes the old namespace of this cluster.'; return 1; }
}
calm() { # What came to an old agent now would go away with it.
  local going home date='jsonpath={.metadata.deletionTimestamp}'
  going=$(agent .metadata.deletionTimestamp)
  home=$(here get namespaces "$space" --ignore-not-found --output name)
  # Its operator was in this namespace, so nobody else ends this. The vendor says to do it like this.
  [ -z "$going" ] || [ -n "$home" ] ||
    here patch "$crd" klusterlet --type merge --patch '{"metadata": {"finalizers": []}}' > /dev/null
  going+=$(here get customresourcedefinitions "$crd" --ignore-not-found --output "$date")
  going+=$(here get namespaces "$space" --ignore-not-found --output "$date")
  [ -z "$going" ] || { echo 'The old agent is on its way out.'; return 1; }
}
take() { # PART: from the hub straight to this cluster. It holds secrets, so an error only shows its kind.
  hub --namespace "%(name)s" get secret "%(name)s-import" --output "jsonpath={.data.$1}" |
    base64 --decode |
    here apply --server-side --force-conflicts --field-manager bootwright --filename - 2>&1 > /dev/null |
    { grep -oE '^(Error from server \\([A-Za-z]+\\)|The [^:]* is invalid)' || true; }
}
both() {
  free # the waiting before this can take long
  take 'crds\\.yaml'
  take 'import\\.yaml'
}
managed() {
  local open going found
  open=$(hub get managedclusters.cluster.open-cluster-management.io "%(name)s" --output json |
    jq -r --from-file "$FILES/open.jq")
  [ -z "$open" ] || { echo "$open"; return 1; }
  # A hub that was off still shows what was true before.
  going=$(agent .metadata.deletionTimestamp)
  found=$(servers %(login)s)
  if [ -n "$going" ] || ! grep -qxF -- "%(active)s" <<< "$found"; then
    echo 'The agent of this cluster does not work for this hub.'
    return 1
  fi
}
retry %(limit)d free
retry %(limit)d left
apply "%(hub)s" "%(mark)s" "$FILES/cluster.json"
retry %(limit)d calm
retry %(limit)d both
retry %(limit)d managed
"""
OPEN = """\
if .metadata.deletionTimestamp then "The hub is deleting this cluster."
else
  [.status.conditions[]? | select(.status == "True") | .type] as $held
  | %s - $held | if . == [] then empty else "\\(.[0]) is not true yet." end
end
""" % json.dumps(STATES)


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the block below ends only when all this is true
    if of_the_group(call.real):
        raise Failure("input.invalid", IS_HUB % call.real.inputs["target"])
    group, logins = call.real.objects[call.real.inputs["objects"]["hub"]]["spec"], call.inputs["clusters"]
    name, primary = call.real.inputs["target"].partition("/")[2], "KubernetesCluster/" + group["primaryRef"]
    return {"programs": ["base64", "jq", "kubectl"], "instructions": [{
        "title": "Join the hub",
        "files": {"cluster.json": json.dumps(entry(call, name), indent=2) + "\n", "open.jq": OPEN},
        "run": JOIN % {"hub": logins[primary]["kubeconfig"], "cluster": call.inputs["cluster"]["kubeconfig"], "name": name, "mark": call.mark,
                       "space": SPACE, "crd": CRD, "logins": " ".join(LOGINS), "login": LOGINS[1], "active": address(call.objects[primary]), "limit": LIMIT},
        "about": "The hub makes an agent for this cluster, and the agent asks the hub to join. The hub gets no login of this cluster."}]}
