"""Connects a cluster with the others of its mesh, and proves it with traffic (CLUSTER-ADDONS-60 to CLUSTER-ADDONS-63).

The control plane here reads from the API of each other cluster which workloads run there. For this it gets a login of its own
there. This one can read everything, also the Secrets. It goes from one API to the other, and is never shown.
"""

import base64
import contextlib
import json

from bootwright import kube, wait
from bootwright.call import Failure

SPACE, CHECK = "istio-system", "service-mesh-check"
ACCOUNT, TOKEN = "istio-reader-service-account", "kubernetes.io/service-account-token"
REMOTE, NAME = {"istio/multiCluster": "true"}, "networking.istio.io/cluster"  # by these, the control plane finds a login
PREFIX = "istio-remote-secret-"
GATEWAY = {"gateway.networking.k8s.io/gateway-name": "east-west"}
PROOF, CLEANING = 600, 60  # the seconds until the traffic does what it should, and to take the proof away when something failed


def program(call):
    name = member(call)
    mesh = Mesh(call)
    mesh.until("nothing of an earlier proof is left", mesh.clean)
    mesh.until("the clusters have the same root authority", mesh.fits)
    for other in mesh.others:
        login = mesh.until("%s has a login for this cluster" % other, lambda: mesh.login(other))
        mesh.until("this cluster has the login for %s" % other, lambda: mesh.here.apply([mesh.remote(other, login)]))
    for other in mesh.until("no login of another cluster is left", mesh.leave):
        call.note("%s is no part of the mesh now. Delete its login here, Secret/istio-reader-%s in %s. If it still runs, delete that of this cluster "
                  "there: Secret/istio-reader-%s. With such a login, one cluster can read all Secrets of the other one." % (other, other, SPACE, name))
    for other in mesh.others:
        mesh.prove(other)


def read(call):
    mesh = Mesh(call)
    found = {one["metadata"]["name"][len(PREFIX):]: one for one in mesh.remotes()}
    foreign = [name for name in found if name in mesh.others and not mesh.here.owned(found[name])]
    if foreign:
        return call.answer("foreign", "Secret/%s in %s does not belong to %s." % (PREFIX + foreign[0], SPACE, call.unit))
    ours = [name for name in found if mesh.here.owned(found[name])]
    known = [name for name in mesh.others if mesh.token(name)]
    if not ours and not known:
        return call.answer("absent")
    missing = [name for name in mesh.others if name not in ours or name not in known]
    if missing:
        return call.answer("partial", "this cluster has no login for %s" % ", ".join(missing))
    return call.answer("present")


def remove(call):
    mesh = Mesh(call)
    mesh.until("no login of another cluster is left", lambda: mesh.leave(every=True))
    for name in mesh.others:
        found = mesh.until("%s answers" % name, lambda: [mesh.token(name)])[0]
        if found:
            mesh.others[name].delete(found)
    mesh.until("nothing of the proof is left", mesh.clean)


def member(call):
    """The name of the target, when the group has it and another one. One that left it can still be removed."""
    name, group = call.inputs["target"].partition("/")[2], call.inputs["objects"]["group"]
    members = call.objects[group]["spec"]["clusterRefs"]
    if name not in members:
        raise Failure("input.invalid", "%s is no member of %s. Add it there, or take it out of this binding." % (name, group))
    if len(members) == 1:
        raise Failure("input.invalid", "%s has no other cluster, so there is nothing to connect. Take this binding out." % group)
    return name


def others(call):
    """The other clusters of the group. One that is lost has no login here."""
    return {name.partition("/")[2]: login["kubeconfig"] for name, login in call.inputs["clusters"].items() if name != call.inputs["target"]}


def address(call, name):
    return kube.field(call.objects["KubernetesCluster/" + name], "facts.apiURL") or ""


def reader(name):
    """The login of a cluster on another one."""
    return {"apiVersion": "v1", "kind": "Secret", "type": TOKEN, "metadata": {
        "name": "istio-reader-" + name, "namespace": SPACE, "annotations": {"kubernetes.io/service-account.name": ACCOUNT}}}


def coded(text):
    return base64.b64encode(text.encode("utf-8")).decode("ascii")


class Mesh:
    def __init__(self, call):
        self.call, self.name = call, call.inputs["target"].partition("/")[2]
        self.here = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
        self.others = {name: kube.Cluster(call, kubeconfig) for name, kubeconfig in others(call).items()}

    def until(self, what, look, limit=None):
        found = wait.until(self.call, what, lambda: [look()], limit=limit, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")
        return found[0]

    # --- The logins ---

    def root(self, cluster):
        found = cluster.get("v1", "Secret", "cacerts", SPACE)
        return (kube.field(found or {}, "data") or {}).get("ca.crt")

    def fits(self):
        own = self.root(self.here)
        for name, cluster in self.others.items():
            if not own or self.root(cluster) != own:
                raise Failure("addons.not-ready", "The authorities of %s and %s were not signed by the same one, so no workload of one trusts "
                              "the other. Give each cluster an authority with the same `issuerRef`." % (self.name, name))

    def token(self, name):
        """The own login on another cluster, when it is there."""
        found = self.others[name].get("v1", "Secret", "istio-reader-" + self.name, SPACE)
        return found if found and self.others[name].owned(found) else None

    def login(self, name):
        there = self.others[name]
        # Without the account, the cluster deletes its login at once.
        if not there.get("v1", "ServiceAccount", ACCOUNT, SPACE):
            raise wait.NotYet("ServiceAccount/%s is not there yet" % ACCOUNT)
        there.apply([reader(self.name)])
        found = kube.field(self.token(name) or {}, "data") or {}
        if not found.get("token"):
            raise wait.NotYet("the cluster did not make it yet")
        return base64.b64decode(found["token"]).decode("ascii")

    def remote(self, name, token):
        """The kubeconfig with which the control plane reads. It trusts the authority that Bootwright itself trusts there."""
        shown = json.loads(self.others[name].command(["config", "view", "--raw", "--minify", "--flatten", "--output=json"]))
        trust = shown["clusters"][0]["cluster"].get("certificate-authority-data")
        text = json.dumps({
            "apiVersion": "v1", "kind": "Config", "current-context": name,
            "clusters": [{"name": name, "cluster": dict({"server": address(self.call, name)}, **{"certificate-authority-data": trust} if trust else {})}],
            "users": [{"name": name, "user": {"token": token}}], "contexts": [{"name": name, "context": {"cluster": name, "user": name}}]}, sort_keys=True)
        return {"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "data": {name: coded(text)},
                "metadata": {"name": PREFIX + name, "namespace": SPACE, "labels": REMOTE, "annotations": {NAME: name}}}

    def remotes(self):
        return self.here.list("v1", "Secret", SPACE, labels=REMOTE)

    def leave(self, every=False):
        """Takes the logins away for clusters that are no part of the mesh now, and gives their names. The control plane then
        forgets the workloads there."""
        gone = {one["metadata"]["name"][len(PREFIX):]: one for one in self.remotes() if self.here.owned(one)}
        gone = {name: one for name, one in gone.items() if every or name not in self.others}
        for one in gone.values():
            self.here.delete(one)
        return list(gone)

    # --- The proof ---

    def prove(self, name):
        there, app = self.others[name], "check-" + self.name

        def left():
            return max(0, min(PROOF, self.call.remaining() - CLEANING))
        try:
            image = self.until("the gateway runs", self.image, left())
            stage = objects(app, image, {role: json.dumps(one) for role, one in settings(app).items()})
            self.call.step("Starting a small workload here and on %s" % name)
            there.apply(stage["there"], limit=left())
            self.here.apply(stage["here"], limit=left())
            self.until("a workload runs on %s" % name, lambda: self.ready(there, app + "-server"), left())
            self.until("a workload of this cluster gets from %s what the rule there allows, and nothing else" % name,
                       lambda: self.ready(self.here, app + "-client"), left())
            # This has all the time that the step still has. When that is not enough, the rest stays for the next try.
            self.until("nothing of the proof is left", self.clean)
        except BaseException:
            # Also when the call was stopped. The reason says more than a failure of this, and the next try begins with it.
            with contextlib.suppress(Failure):
                self.until("nothing of the proof is left", self.clean, CLEANING)
            raise

    def image(self):
        """The proxy of the mesh is on every cluster already, so the proof needs no other image."""
        for one in self.here.list("apps/v1", "Deployment", SPACE, labels=GATEWAY):
            return one["spec"]["template"]["spec"]["containers"][0]["image"]
        raise wait.NotYet("it has no Deployment yet")

    @staticmethod
    def ready(cluster, name):
        pod = cluster.get("v1", "Pod", name, CHECK)
        if pod and kube.holds(pod, "Ready"):
            return
        for part in ("status.initContainerStatuses", "status.containerStatuses"):
            for one in kube.field(pod or {}, part) or []:
                if not one.get("ready"):
                    raise wait.NotYet(kube.field(one, "state.waiting.reason") or HOPES[one["name"]])
        raise wait.NotYet("it does not run yet")

    def clean(self):
        """Takes away what this unit made for a proof, on each cluster that answers. One that is lost does not save the others."""
        left, silent = 0, None
        for cluster in (self.here, *self.others.values()):
            try:
                for one in [one for version, kind in KINDS for one in cluster.list(version, kind, CHECK, labels={"app": "check-" + self.name})
                            if cluster.owned(one)]:
                    left += 1
                    with contextlib.suppress(wait.NotYet):  # the next look says whether it is still there
                        cluster.gone(one)
            except Failure as error:
                silent = error
        if silent:
            raise silent
        if left:
            raise wait.NotYet("%d objects" % left)


# --- What the proof runs ---

# A workload on the other cluster has two ports, and its rule opens only one of them for the workload here. That one has a proxy
# for each port, which hands the look of its node on. The second one starts when the first one got an answer. So the pod here is
# ready when the way works, and at the same time only the rule can be the reason that the other port gives no answer. Each look
# makes a new connection: an old one would go on when the way is broken. Nobody has to enter a pod for this.
KINDS = (("v1", "Pod"), ("security.istio.io/v1", "AuthorizationPolicy"), ("v1", "Service"), ("v1", "ServiceAccount"))
OPEN, CLOSED = 8080, 8081
HOPES = {"server": "it does not answer yet", "allowed": "what the rule allows gets no answer yet", "refused": "what no rule allows is not refused yet"}


def listener(port, does, **more):
    # The address of the pod, so it fits IPv4 and IPv6.
    return {"name": "port-%d" % port, "address": {"socket_address": {"address": "$(POD_IP)", "port_value": port}}, "filter_chains": [{"filters": [{
        "name": "envoy.filters.network.http_connection_manager", "typed_config": dict({
            "@type": "type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager",
            "stat_prefix": "in", "common_http_protocol_options": {"max_requests_per_connection": 1}, "route_config": {"virtual_hosts": [{"name": "all", "domains": ["*"], "routes": [dict({"match": {"prefix": "/"}}, **does)]}]},
            "http_filters": [{"name": "envoy.filters.http.router", "typed_config": {
                "@type": "type.googleapis.com/envoy.extensions.filters.http.router.v3.Router"}}]}, **more)}]}]}


def asking(app, port, **more):
    """Hands each request on to the same port of the workload on the other cluster."""
    return {"static_resources": {
        "listeners": [listener(port, {"route": {"cluster": "there", "timeout": "4s"}}, **more)],
        "clusters": [{"name": "there", "type": "STRICT_DNS", "connect_timeout": "3s", "load_assignment": {"cluster_name": "there", "endpoints": [{
            "lb_endpoints": [{"endpoint": {"address": {"socket_address": {"address": "%s.%s.svc" % (app, CHECK), "port_value": port}}}}]}]}}]}}


def settings(app):
    """What each proxy does. What gets in where it should not is answered with 500. What is refused never gets an answer: the
    proxy says 503 itself, and makes 200 of it."""
    return {"server": {"static_resources": {"listeners": [
                listener(OPEN, {"direct_response": {"status": 200}}), listener(CLOSED, {"direct_response": {"status": 500}})]}},
            "allowed": asking(app, OPEN),
            "refused": asking(app, CLOSED, local_reply_config={"mappers": [{"status_code": 200, "filter": {"status_code_filter": {"comparison": {
                "op": "EQ", "value": {"default_value": 503, "runtime_key": "none"}}}}}]})}


def proxy(name, port, image, text):
    return {"name": name, "image": image, "command": ["/usr/local/bin/envoy", "--disable-hot-restart", "--concurrency", "1", "--config-yaml", text],
            "env": [{"name": "POD_IP", "valueFrom": {"fieldRef": {"fieldPath": "status.podIP"}}}],
            # What just starts gets no answer either, so one refusal says nothing.
            "readinessProbe": {"httpGet": {"path": "/", "port": port}, "periodSeconds": 2, "timeoutSeconds": 5, "failureThreshold": 1,
                               "successThreshold": 3 if name == "refused" else 1},
            "resources": {"requests": {"cpu": "10m", "memory": "64Mi"}},
            "securityContext": {"allowPrivilegeEscalation": False, "capabilities": {"drop": ["ALL"]}}}


def pod(app, role, account, *proxies):
    # Kubernetes starts a container after each one of `initContainers`, and those with this policy go on.
    first = [dict(one, restartPolicy="Always", startupProbe=dict(one["readinessProbe"], failureThreshold=PROOF)) for one in proxies[:-1]]
    # An administrator makes this pod, and OpenShift would choose looser rules for it, under which the user of the image counts.
    return {"apiVersion": "v1", "kind": "Pod", "metadata": {
        "name": "%s-%s" % (app, role), "namespace": CHECK, "labels": {"app": app, "role": role},
        "annotations": {"openshift.io/required-scc": "restricted-v2"}}, "spec": {
            "serviceAccountName": account, "automountServiceAccountToken": False, "terminationGracePeriodSeconds": 1,
            "securityContext": {"runAsNonRoot": True, "seccompProfile": {"type": "RuntimeDefault"}},
            "initContainers": first, "containers": [proxies[-1]]}}


def objects(app, image, texts):
    meta = {"namespace": CHECK, "labels": {"app": app}}

    def service(**selector):
        # The same Service on both sides makes them one. Here nothing stands behind it, so each answer is from the other cluster.
        return {"apiVersion": "v1", "kind": "Service", "metadata": {"name": app, "namespace": CHECK, "labels": {"app": app, "istio.io/global": "true"}},
                "spec": dict({"ports": [{"name": "open", "port": OPEN}, {"name": "closed", "port": CLOSED}]}, **selector)}
    rule = {"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy", "metadata": dict(meta, name=app), "spec": {
        "selector": {"matchLabels": {"app": app, "role": "server"}}, "action": "ALLOW",
        "rules": [{"from": [{"source": {"principals": ["*/ns/%s/sa/%s" % (CHECK, app)]}}], "to": [{"operation": {"ports": [str(OPEN)]}}]}]}}
    return {"there": [service(selector={"app": app, "role": "server"}), rule, pod(app, "server", "default", proxy("server", OPEN, image, texts["server"]))],
            "here": [{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": dict(meta, name=app)}, service(),
                     pod(app, "client", app, proxy("allowed", OPEN, image, texts["allowed"]), proxy("refused", CLOSED, image, texts["refused"]))]}


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMITS = {"login": 600, "proof": PROOF}  # seconds
FUNCTIONS = """\
name=%(name)s here="%(here)s" owner=$(label "%(mark)s")
kube() { kubectl --kubeconfig "$1" "${@:2}"; } # KUBECONFIG COMMAND...
"""
CONNECT = """\
root() { kube "$1" --namespace %(space)s get secret cacerts --ignore-not-found \\
  --output 'jsonpath={.data.ca\\.crt}'; }
account() {
  kube "$1" --namespace %(space)s get serviceaccount %(account)s > /dev/null
}
token() { # The cluster makes it some moments after the Secret.
  kube "$1" --namespace %(space)s get secret "istio-reader-$name" \\
    --output 'jsonpath={.data.token}' | grep . || { echo 'There is no token yet.'; return 1; }
}
trust() { # the authority of this API
  kube "$1" config view --raw --minify --flatten \\
    --output 'jsonpath={.clusters[0].cluster.certificate-authority-data}'
}
fits() { # MEMBER KUBECONFIG
  [ -n "$own" ] && [ "$own" = "$(root "$2")" ] ||
    stop "The authorities of $name and $1 were not signed by the same one."
}
connect() { # MEMBER KUBECONFIG ADDRESS
  retry %(login)d account "$2"
  apply "$2" "%(mark)s" "$FILES/reader.json"
  retry %(login)d token "$2" > "$FILES/login"
  trust "$2" >> "$FILES/login"
  jq -R -s --arg member "$1" --arg address "$3" --from-file "$FILES/remote.jq" \\
    "$FILES/login" > "$FILES/remote.json"
  apply "$here" "%(mark)s" "$FILES/remote.json"
}
own=$(root "$here")
%(fits)s
%(connects)s
# A login for a cluster that is no member any more: the mesh would still send requests there.
kube "$here" --namespace %(space)s get secrets --output name \\
  --selector "istio/multiCluster=true,bootwright.io/owner=$owner" | while read -r one; do
  grep -qxF -- "$one" "$FILES/members" || {
    kube "$here" --namespace %(space)s delete "$one"
    echo "Delete here: Secret/istio-reader-${one#secret/%(prefix)s} in %(space)s."
    echo "If ${one#secret/%(prefix)s} still runs, delete there: Secret/istio-reader-$name"
  }
done
"""
REMOTE_FILE = """\
split("\\n") as [$token, $trust]
| {
    apiVersion: "v1", kind: "Config", "current-context": $member,
    clusters: [{name: $member, cluster: {server: $address, "certificate-authority-data": $trust}}],
    users: [{name: $member, user: {token: ($token | @base64d)}}],
    contexts: [{name: $member, context: {cluster: $member, user: $member}}]
  } as $login
| {
    apiVersion: "v1", kind: "Secret", type: "Opaque",
    metadata: {
      name: "%s\\($member)", namespace: "%s",
      labels: {"istio/multiCluster": "true"}, annotations: {"%s": $member}
    },
    data: {($member): ($login | tojson | @base64)}
  }
""" % (PREFIX, SPACE, NAME)
PROVE = """\
image=$(kube "$here" --namespace %(space)s get deployments --output json \\
  --selector %(gateway)s |
  jq -r '.items[0].spec.template.spec.containers[0].image // ""')
[ -n "$image" ] || stop 'The gateway of this cluster is not there yet.'
for one in there here; do # the objects, with the image and the settings of the proxies
  jq --arg image "$image" --slurpfile all "$FILES/settings.json" --from-file "$FILES/fill.jq" \\
    "$FILES/$one.json" > "$FILES/$one.filled.json"
done
clean() { # takes away what a proof made, on each cluster that answers
  local one failed=0
  for one in "$here" \\
    %(clusters)s; do
    kube "$one" --namespace %(check)s delete --ignore-not-found \\
      pods,authorizationpolicies.security.istio.io,services,serviceaccounts \\
      --selector "app=check-$name,bootwright.io/owner=$owner" > /dev/null || failed=1
  done
  return "$failed"
}
ready() { # KUBECONFIG POD
  kube "$1" --namespace %(check)s get pod "$2" --output json > "$FILES/pod" || return 1
  jq -e 'any(.status.conditions[]?; .type == "Ready" and .status == "True")' "$FILES/pod" > /dev/null ||
    { jq -r --slurpfile hopes "$FILES/hopes.json" --from-file "$FILES/why.jq" "$FILES/pod"; return 1; }
}
prove() { # MEMBER KUBECONFIG
  apply "$2" "%(mark)s" "$FILES/there.filled.json"
  apply "$here" "%(mark)s" "$FILES/here.filled.json"
  retry %(proof)d ready "$2" "check-$name-server"
  echo "A workload of $name must get from $1 what the rule there allows, and nothing else."
  retry %(proof)d ready "$here" "check-$name-client"
  clean
}
finally clean
clean
%(proves)s
"""
FILL = """\
.[]
| if .kind == "Pod" then
    (.spec.initContainers[], .spec.containers[]) |=
      (.name as $name | .image = $image | .command[-1] = ($all[0][$name] | tojson))
  else . end
"""
WHY = """\
[(.status.initContainerStatuses, .status.containerStatuses)[]? | select(.ready | not)][0]
| .state.waiting.reason // $hopes[0][.name // ""] // "it does not run yet"
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the blocks below end only when all this is true
    name, logins = member(call.real), others(call)
    words = {"name": name, "here": call.inputs["cluster"]["kubeconfig"], "mark": call.mark, "space": SPACE, "check": CHECK, "account": ACCOUNT,
             "prefix": PREFIX, "gateway": "=".join(*GATEWAY.items()), **LIMITS}
    words["fits"] = "\n".join('fits %s "%s"' % one for one in logins.items())
    words["connects"] = "\n".join('connect %s "%s" \\\n  "%s"' % (*one, address(call, one[0])) for one in logins.items())
    words["clusters"] = " \\\n    ".join('"%s"' % one for one in logins.values())
    words["proves"] = "\n".join('prove %s "%s"' % one for one in logins.items())
    texts = settings("check-" + name)
    files = {side + ".json": json.dumps(some, indent=2) + "\n" for side, some in objects("check-" + name, "IMAGE", dict.fromkeys(texts, "SETTINGS")).items()}
    return {"programs": ["jq", "kubectl"], "instructions": [
        {"title": "Connect the clusters", "run": (FUNCTIONS + CONNECT) % words,
         "files": {"reader.json": json.dumps(reader(name), indent=2) + "\n", "remote.jq": REMOTE_FILE,
                   "members": "".join("secret/%s\n" % (PREFIX + one) for one in logins)},
         "about": "The control plane of this cluster gets a login on each other one, with which it reads what runs there."},
        {"title": "Prove the connection", "run": (FUNCTIONS + PROVE) % words,
         "files": dict(files, **{"settings.json": json.dumps(texts, indent=2) + "\n", "hopes.json": json.dumps(HOPES, indent=2) + "\n",
                                 "fill.jq": FILL, "why.jq": WHY}),
         "about": "A small pod starts on each side, and both go again. The one here must get what the rule on the other side allows, and nothing else."}]}
