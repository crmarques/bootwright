"""Registers a cluster in the central part, and takes it out again (CLUSTER-ADDONS-53 to CLUSTER-ADDONS-57).

The central part makes a secret that is good for one cluster and one hour. The sensor changes it for certificates of its own at
its first start, and never uses it again. The operator still wants to see it, so it stays.
"""

import base64
import binascii
import re
import time

from bootwright import http, kube, run, wait
from bootwright.call import Failure

SPACE, KIND = "stackrox", "platform.stackrox.io/v1alpha1"
TICKET, CERTIFICATE, SENSORS = "cluster-registration-secret", "tls-cert-sensor", "stackrox-secured-cluster-services"
FIELD = re.compile(r'^ +crs: "?([A-Za-z0-9+/=]+)"?$', re.MULTILINE)
HOUR = "3600s"


def program(call):
    one = Member(call)
    if call.inputs["config"]["when"] == "after":
        one.until("the central part hears the sensor of this cluster", one.heard)
        return
    entry = one.ask(one.entry)
    one.ask(lambda: one.free(entry))
    known = bool(entry) and one.ask(lambda: one.registered(entry))
    if known and one.ask(one.ticket):
        return
    if entry and not known and seen(entry):
        # The central part gives a cluster that it heard before no second certificate under this entry.
        one.until("the old entry of this cluster is gone", lambda: one.forget(entry))
    one.until("this cluster has a registration", lambda: one.register(known))


def read(call):
    one = Member(call)
    try:
        try:
            entry = one.entry()
        except wait.NotYet as error:
            one.free(None)
            # An entry comes from a sensor that ran here. Without a trace of one, a wrong address is not in the way of a correct one.
            return call.answer("unknown", str(error)) if one.ticket() or one.sensors() else call.answer("absent")
        one.free(entry)
    except Failure as error:
        if error.code != "safety.foreign":
            raise
        return call.answer("foreign", error.message)
    if call.inputs["config"]["when"] == "before":
        return call.answer("present") if one.ticket() else call.answer(
            "partial", "Secret/%s is gone, and the operator needs it" % TICKET) if entry else call.answer("absent")
    if not entry:
        return call.answer("absent")
    text = one.silent(entry)
    return call.answer("partial", text) if text else call.answer("present")


def remove(call):
    one = Member(call)
    entry = one.ask(one.entry)
    if call.inputs["config"]["when"] == "after":
        return  # the sensors go next, and only when the central part can also take the entry away
    if entry and one.ask(lambda: one.mine(entry)):
        one.until("the entry of this cluster is gone", lambda: one.forget(entry))
    found = one.ask(one.ticket)
    if found and one.here.owned(found):
        one.here.delete(found)


def seen(entry):
    return kube.field(entry, "healthStatus.lastContact")


class Member:
    def __init__(self, call):
        self.call, self.name = call, call.inputs["target"].partition("/")[2]
        self.here, self.first = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]), None
        self.center = http.Client("https://" + call.inputs["values"]["host"], ca=call.secret("trustBundle"),
                                  user=call.secret("adminLogin", "username"), password=call.secret("adminLogin", "password"))

    def until(self, what, look):
        return wait.until(self.call, what, look, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")

    def ask(self, look):
        """What a look gives, also nothing, as soon as both sides answer."""
        return self.until("the central part and this cluster answer", lambda: [look()])[0]

    def asks(self, method, path, **more):
        """A request to the central part. When it is away or busy, the caller looks again."""
        try:
            return self.center.request(method, path, **more)
        except http.Unreachable as error:
            raise wait.NotYet(error.message) from None
        except http.Status as error:
            if error.status in http.BUSY:
                raise wait.NotYet(error.message) from None
            raise

    def entry(self):
        return next((one for one in self.asks("GET", "/v1/clusters").json().get("clusters") or [] if one.get("name") == self.name), None)

    def identity(self):
        """What a sensor says about its cluster: another cluster has another one, also a rebuilt one with the same name."""
        return self.here.get("v1", "Namespace", "kube-system")["metadata"]["uid"]

    def mine(self, entry):
        """Whether an entry stands for this cluster. One that no sensor used yet has no identity."""
        return kube.field(entry, "mostRecentSensorId.systemNamespaceId") in (None, "", self.identity())

    def ticket(self):
        return self.here.get("v1", "Secret", TICKET, SPACE)

    def sensors(self):
        return self.here.list(KIND, "SecuredCluster")

    def ours(self, sensors):
        """Whether the next step installed these sensors, or will change them. After the hand-over to Git, they have no owner mark."""
        spec = sensors.get("spec") or {}
        return self.here.owned(sensors) or (sensors["metadata"]["namespace"], sensors["metadata"]["name"], spec.get("clusterName"), spec.get("centralEndpoint")) == (
            SPACE, SENSORS, self.name, self.call.inputs["values"]["host"] + ":443")

    def free(self, entry):
        if entry and not self.mine(entry):
            raise Failure("safety.foreign", "The central part knows another cluster with the name `%s`. When this one was rebuilt and the old one is gone "
                          "for good, delete the old cluster there, with its findings. Then run `bootwright apply` again." % self.name)
        sensors = self.sensors()
        others = ["%(namespace)s/%(name)s" % one["metadata"] for one in sensors if not self.ours(one)]
        if not sensors and self.here.get("apps/v1", "Deployment", "sensor", SPACE):
            others = ["Deployment/sensor in %s" % SPACE]
        ticket = self.ticket()
        if ticket and not self.here.owned(ticket):
            others.append("Secret/%s in %s" % (TICKET, SPACE))
        if others:
            raise Failure("safety.foreign", "Somebody else installed sensors on this cluster: %s." % ", ".join(others))

    def registered(self, entry):
        """Whether the sensor has a certificate for exactly this entry. After the restore of an older backup, it can have another one."""
        found = self.here.get("v1", "Secret", CERTIFICATE, SPACE)
        try:
            certificate = base64.b64decode(kube.field(found or {}, "data")["cert.pem"], validate=True)
        except (KeyError, TypeError, binascii.Error):
            return False
        shown = run.command(["openssl", "x509", "-noout", "-subject"], input=certificate, timeout=10, check=False, quiet=True)
        return shown.code == 0 and entry["id"] in shown.out

    def forget(self, entry):
        """The central part takes an entry away with all its findings. It names the entry by its id, so another one stays."""
        now = self.entry()
        if not now or now["id"] != entry["id"]:
            return True
        self.asks("DELETE", "/v1/clusters/" + entry["id"], expect=(200, 204, 404))
        raise wait.NotYet("the central part still has it")

    def register(self, known):
        """Gives the cluster a secret, and makes a sensor without a good certificate use it. The operator also wants to see one when the
        sensor needs none."""
        # A name can be used once. A secret that got lost on the way ends by itself.
        answer = self.asks("POST", "/v1/cluster-init/crs-extended", json={
            "name": "bootwright-%s-%d" % (self.name, time.time_ns() // 1000000), "validFor": HOUR, "maxRegistrations": 1}).json()
        try:
            found = FIELD.search(base64.b64decode(answer["crs"], validate=True).decode("utf-8"))
        except (KeyError, TypeError, binascii.Error, UnicodeDecodeError):
            found = None
        if not found:
            raise Failure("build.failed", "The central part gave no secret for the registration in a known form.")
        self.here.apply([{"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "metadata": {"name": TICKET, "namespace": SPACE},
                          "data": {"crs": found[1]}}])
        if known:
            return True
        # A sensor with a certificate never asks for a new one, and it only looks at its start.
        old = self.here.get("v1", "Secret", CERTIFICATE, SPACE)
        if old:
            self.here.delete(old)
        for pod in self.here.list("v1", "Pod", SPACE, labels={"app": "sensor"}):
            self.here.delete(pod)
        return True

    def silent(self, entry):
        """Why the central part does not hear this cluster. An empty text: it does."""
        state = kube.field(entry, "healthStatus.sensorHealthStatus") or "UNINITIALIZED"
        if state != "HEALTHY":
            return "the central part says that the sensor is %s" % state
        if kube.field(entry, "mostRecentSensorId.systemNamespaceId") != self.identity():
            return "the central part hears the sensor of another cluster"
        return ""

    def heard(self):
        entry = self.entry()
        contact = seen(entry or {}) or ""
        if self.first is None:
            self.first = contact
        text = self.silent(entry) if entry else "the central part does not know this cluster yet"
        if not text and contact == self.first:  # a restored database also has the health of its day
            text = "the central part has no news from the sensor yet"
        if text:
            raise wait.NotYet(text)
        return True


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMITS = {"before": 900, "after": 2700}  # seconds, as in addon.yaml
FUNCTIONS = """\
name="%(name)s" space=%(space)s
here() { kubectl --kubeconfig "%(cluster)s" "$@"; }
login=$(printf '%%s:%%s' "$(<"%(user)s")" "$(<"%(password)s")" |
  base64 --wrap 0)
printf 'Authorization: Basic %%s\\n' "$login" > "$FILES/header"
center() { # METHOD PATH [OPTION...]: asks the central part, and prints its answer
  curl --silent --show-error --fail --max-time 60 --cacert "%(trust)s" \\
    --header "@$FILES/header" --request "$1" "${@:3}" "https://%(host)s$2"
}
entry() { # what the central part knows about this cluster. Nothing when it does not know it.
  center GET /v1/clusters |
    jq -c --arg name "$name" '.clusters // [] | map(select(.name == $name))[0] // empty'
}
uid=$(here get namespace kube-system --output 'jsonpath={.metadata.uid}')
"""
REGISTER = """\
owner=$(label "%(mark)s")
answers() { center GET /v1/clusters > /dev/null; }
retry %(limit)d answers
known=$(entry)
id=$(jq -r '.id // ""' <<< "$known")
whose=$(jq -r '.mostRecentSensorId.systemNamespaceId // ""' <<< "$known")
[ -z "$whose" ] || [ "$whose" = "$uid" ] ||
  stop 'The central part knows another cluster with this name.' \\
    'Delete it there, with its findings, only when it is gone for good.'

sensors=$(here get securedclusters.platform.stackrox.io --all-namespaces --output json)
foreign=$(jq -r --arg owner "$owner" --arg name "$name" --arg host "%(host)s" \\
  --from-file "$FILES/foreign.jq" <<< "$sensors")
[ "$(jq '.items | length' <<< "$sensors")" -gt 0 ] ||
  foreign+=$(here --namespace "$space" get deployment sensor --ignore-not-found --output name)
foreign+=$(here --namespace "$space" get secret %(ticket)s --ignore-not-found \\
  --output json | jq -r --arg owner "$owner" 'select(.metadata.labels["bootwright.io/owner"] != $owner)
    | "\\(.kind)/\\(.metadata.name)"')
[ -z "$foreign" ] || stop "Somebody else installed sensors on this cluster: $foreign"

registered() { # whether the sensor has a certificate for exactly this entry
  local subject
  [ -n "$id" ] || return 1
  subject=$(here --namespace "$space" get secret %(certificate)s --ignore-not-found \\
    --output 'jsonpath={.data.cert\\.pem}' | base64 --decode |
    openssl x509 -noout -subject 2> /dev/null) || return 1
  [[ $subject == *"$id"* ]]
}
ticket() { # straight from the central part to this cluster. An error only shows its kind.
  jq -n --arg name "bootwright-$name-$(date +%%s%%3N)" \\
    '{$name, validFor: "%(hour)s", maxRegistrations: 1}' |
    center POST /v1/cluster-init/crs-extended --header 'Content-Type: application/json' --data @- |
    jq -r .crs | base64 --decode | sed -nE 's/^ +crs: "?([A-Za-z0-9+/=]+)"?$/\\1/p' |
    jq -R -c --arg owner "$owner" --from-file "$FILES/ticket.jq" |
    here apply --server-side --force-conflicts \\
      --field-manager bootwright --filename - 2>&1 > /dev/null |
    { grep -oE '^(Error from server \\([A-Za-z]+\\)|The [^:]* is invalid)' || true; } ||
    stop 'This cluster did not get the secret for its registration. Paste this block again.'
}
there=$(here --namespace "$space" get secret %(ticket)s --ignore-not-found --output name)
again=''
registered || again=yes
if [ -n "$again" ] || [ -z "$there" ]; then
  # The central part gives a cluster that it heard before no second certificate under this entry.
  [ -z "$again" ] || [ "$(jq '.healthStatus.lastContact // empty | 1' <<< "$known")" != 1 ] ||
    center DELETE "/v1/clusters/$id" > /dev/null
  ticket
fi
if [ -n "$again" ]; then
  # A sensor with a certificate never asks for a new one, and it only looks at its start.
  here --namespace "$space" delete secret %(certificate)s --ignore-not-found
  here --namespace "$space" delete pods --selector app=sensor --ignore-not-found
fi
"""
# After the hand-over to Git, the own sensors have no owner mark. So they are known by what the next step installs.
FOREIGN = """\
.items[]
| select(.metadata.labels["bootwright.io/owner"] != $owner)
| select([.metadata.namespace, .metadata.name, .spec.clusterName, .spec.centralEndpoint] !=
    ["%s", "%s", $name, $host + ":443"])
| "SecuredCluster/\\(.metadata.name) in \\(.metadata.namespace) "
""" % (SPACE, SENSORS)
TICKET_FILE = """\
{apiVersion: "v1", kind: "Secret", type: "Opaque", data: {crs: .}, metadata: {name: "%s", namespace: "%s",
  labels: {"bootwright.io/owner": $owner}}}
""" % (TICKET, SPACE)
HEARD = """\
heard() {
  local known state contact
  known=$(entry) || return 1
  contact=$(jq -r '.healthStatus.lastContact // ""' <<< "${known:-null}")
  [ -e "$FILES/first" ] || echo "$contact" > "$FILES/first"
  state=$(jq -r '.healthStatus.sensorHealthStatus // "not there yet"' <<< "${known:-null}")
  [ "$state" = HEALTHY ] || { echo "The central part says that the sensor is $state."; return 1; }
  [ "$(jq -r '.mostRecentSensorId.systemNamespaceId' <<< "$known")" = "$uid" ] ||
    { echo 'The central part hears the sensor of another cluster.'; return 1; }
  # A restored database also has the health of its day.
  [ "$contact" != "$(<"$FILES/first")" ] ||
    { echo 'The central part has no news from the sensor yet.'; return 1; }
}
retry %(limit)d heard
"""


def runbook(call):
    if call.inputs["operation"] == "read":
        return {"instructions": []}  # the blocks below end only when all this is true
    when = call.real.inputs["config"]["when"]
    words = {"name": call.real.inputs["target"].partition("/")[2], "space": SPACE, "ticket": TICKET, "certificate": CERTIFICATE, "hour": HOUR,
             "cluster": call.inputs["cluster"]["kubeconfig"], "host": call.inputs["values"]["host"], "mark": call.mark, "limit": LIMITS[when],
             "trust": call.secret_file("trustBundle", "ca.crt"),
             "user": call.secret_file("adminLogin", "username"), "password": call.secret_file("adminLogin", "password")}
    if when == "after":
        return {"programs": ["base64", "curl", "jq", "kubectl"], "instructions": [{
            "title": "Wait for the sensors", "run": (FUNCTIONS + HEARD) % words,
            "about": "The block ends when the central part hears the sensor of this cluster."}]}
    return {"programs": ["base64", "curl", "jq", "kubectl", "openssl"], "instructions": [{
        "title": "Register the cluster", "files": {"foreign.jq": FOREIGN, "ticket.jq": TICKET_FILE}, "run": (FUNCTIONS + REGISTER) % words,
        "about": "The central part makes a secret that is good for one cluster and one hour. The sensor changes it for certificates of its own."}]}
