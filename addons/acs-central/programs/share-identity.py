"""Gives every hub of a group the same identity of the central part (CLUSTER-ADDONS-51, CLUSTER-ADDONS-52).

The identity is the authority that all sensors trust, and the key that signs logins. The operator makes both when there are
none, and uses what it finds. So before the build, the primary takes the identity that another hub still has. After it, the
other hubs take that of the primary. It goes from one API to the other over the standard input.
"""

import base64
import binascii

from bootwright import http, kube, wait
from bootwright.call import Failure

SPACE, NAME, CENTRAL, OBJECT = "stackrox", "central-tls", "platform.stackrox.io/v1alpha1", "stackrox-central-services"
AUTHORITY, SECOND = "ca.pem", "ca-secondary.pem"  # after some years, the operator makes a second one, and later swaps both
NEEDED = (AUTHORITY, "ca-key.pem", "jwt-key.pem")
PARTS = NEEDED + (SECOND, "ca-secondary-key.pem")
# The operator only takes over a Secret that says this and belongs to no object.
ADOPT = {"app.stackrox.io/managed-by": "operator"}


def program(call):
    hubs = Hubs(call)
    if call.inputs["config"]["when"] == "before":
        hubs.until("the primary has the identity that another hub knows", hubs.take)
        return
    call.step("Waiting for %s" % call.inputs["values"]["host"])
    hubs.until("the central part answers", lambda: answers(call))
    hubs.until("every other hub has the identity", hubs.share)


def read(call):
    hubs = Hubs(call)
    try:
        if hubs.identity(hubs.primary) is None or not (hubs.owned(hubs.primary) or hubs.runs(hubs.primary)):
            return call.answer("absent")
        late = [name for name in hubs.others if not hubs.done(name)]
    except wait.NotYet as error:
        return call.answer("partial", str(error))
    return call.answer("partial", "%s does not have the identity of the primary" % ", ".join(late)) if late else call.answer("present")


def remove(call):
    """Takes the copies away: first those on the other hubs, and after the central part the one that it began with."""
    hubs = Hubs(call)
    for name in [hubs.primary] + hubs.others:
        if hubs.until("%s answers" % name, lambda name=name: [hubs.owned(name) and not hubs.runs(name)])[0]:
            hubs.clusters[name].delete(hubs.secret(name))


def answers(call):
    """Whether the central part takes the login at its own name. A wrong certificate or login ends the wait."""
    client = http.Client("https://" + call.inputs["values"]["host"], ca=call.secret("trustBundle"),
                         user=call.secret("adminLogin", "username"), password=call.secret("adminLogin", "password"))
    try:
        client.get("/v1/auth/status")
    except http.Unreachable as error:
        raise wait.NotYet(error.message) from None
    except http.Status as error:
        if error.status in http.BUSY:
            raise wait.NotYet(error.message) from None
        raise
    return True


def names(call):
    """The hub with the central part, and the others. One that is lost is not among the clusters of the call."""
    target = call.inputs["target"]
    primary = target.partition("/")[2] if target.startswith("KubernetesCluster/") else call.objects[target]["spec"]["primaryRef"]
    return primary, sorted({one.partition("/")[2] for one in call.inputs["clusters"]} - {primary})


class Hubs:
    def __init__(self, call):
        self.call = call
        self.primary, self.others = names(call)
        self.clusters = {one.partition("/")[2]: kube.Cluster(call, login["kubeconfig"]) for one, login in call.inputs["clusters"].items()}

    def until(self, what, look):
        return wait.until(self.call, what, look, every=kube.EVERY, passes=(kube.Unavailable,), code="addons.not-ready")

    def secret(self, name):
        return self.clusters[name].get("v1", "Secret", NAME, SPACE)

    def owned(self, name):
        found = self.secret(name)
        return bool(found) and self.clusters[name].owned(found)

    def runs(self, name):
        """The central parts on this hub. With one, its operator owns the Secret."""
        return self.clusters[name].list(CENTRAL, "Central", SPACE)

    def ours(self, name, central):
        """Whether we built this central part. After the hand-over to Git, it has no owner mark."""
        return self.clusters[name].owned(central) or (central["metadata"]["name"], kube.field(central, "spec.central.exposure.route.host")) == (
            OBJECT, self.call.inputs["values"]["host"])

    def identity(self, name):
        found = self.secret(name)
        data = {part: value for part, value in ((found or {}).get("data") or {}).items() if part in PARTS and value}
        if found and any(part not in data for part in NEEDED):
            raise wait.NotYet("Secret/%s of %s is not complete" % (NAME, name))
        return data or None

    def done(self, name):
        """Whether another hub has the identity of the primary, or a central part of its own, whose operator looks after it."""
        return self.identity(name) == self.identity(self.primary) or self.runs(name)

    def take(self):
        if self.secret(self.primary):
            return True
        for name in self.others:
            found = self.identity(name)
            if found:
                if not all(self.ours(name, one) for one in self.runs(name)):
                    raise Failure("safety.foreign", "%s runs a central part in %s, and nothing says that it is from here. So the new one takes nothing from it. "
                                  "Remove that one only when nobody needs it. Else bind this add-on to %s alone." % (name, SPACE, self.primary))
                self.write(self.primary, found)
                return True
        return True

    def share(self):
        mine = self.identity(self.primary)
        if mine is None:
            raise wait.NotYet("the operator has not made Secret/%s yet" % NAME)
        for name in self.others:
            self.fits(name, mine)
            if not self.done(name):
                self.write(name, mine)
        return True

    def fits(self, name, mine):
        """Refuses a hub with another authority. One that the operator only renewed is known by the other of the two."""
        there = self.identity(name)
        if there and not {there[AUTHORITY], there.get(SECOND)} & {mine[AUTHORITY], mine.get(SECOND)} - {None}:
            raise Failure("safety.foreign", "%s has another authority for the central part, in Secret/%s in %s. Its sensors and its backups may "
                          "need it. When nobody does, delete this Secret there, and run `bootwright apply` again." % (name, NAME, SPACE))

    def write(self, name, identity):
        for part, value in identity.items():
            try:
                base64.b64decode(value, validate=True)
            except binascii.Error:
                raise Failure("build.failed", "`%s` in Secret/%s is not valid." % (part, NAME)) from None
        self.clusters[name].apply([{"apiVersion": "v1", "kind": "Secret", "type": "Opaque", "data": identity,
                                    "metadata": {"name": NAME, "namespace": SPACE, "labels": dict(ADOPT)}}])


# --- The same by hand ------------------------------------------------------------------------------------------------

LIMIT = 900  # seconds, as in addon.yaml
# Gives the parts that every hub needs, in one order.
PICK = """\
.data as $data
| [%s]
| map({key: ., value: ($data[.] // empty)}) | from_entries
| if has("ca.pem") and has("ca-key.pem") and has("jwt-key.pem") then . else error("The identity is not complete.") end
""" % ", ".join('"%s"' % part for part in PARTS)
SECRET = """\
{apiVersion: "v1", kind: "Secret", type: "Opaque", data: ., metadata: {name: "%s", namespace: "%s",
  labels: {"app.stackrox.io/managed-by": "operator", "bootwright.io/owner": $owner}}}
""" % (NAME, SPACE)
OURS = """\
.items | all(.metadata.labels["bootwright.io/owner"] == $owner
  or [.metadata.name, .spec.central.exposure.route.host] == ["%s", $host])
""" % OBJECT
FUNCTIONS = """\
owner=$(label "%(mark)s")
identity() { # LOGIN: the identity on a hub. Nothing when there is none.
  kubectl --kubeconfig "$1" --namespace %(space)s get secret %(name)s --ignore-not-found --output json |
    jq -c --from-file "$FILES/pick.jq"
}
ours() { # LOGIN: whether the identity on a hub has the mark of Bootwright, or there is none
  kubectl --kubeconfig "$1" --namespace %(space)s get secret %(name)s --ignore-not-found --output json |
    jq --slurp --exit-status --arg owner "$owner" \\
      'all(.metadata.labels["bootwright.io/owner"] == $owner)' > /dev/null
}
runs() { # LOGIN: the central parts on a hub. Their operator owns the identity there.
  kubectl --kubeconfig "$1" --namespace %(space)s get centrals.platform.stackrox.io --output json
}
send() { # FROM TO: straight from one hub to the other. It holds secrets, so an error only shows its kind.
  ours "$2" || stop 'Another hub has a Secret/%(name)s of somebody else.'
  identity "$1" | jq -c --arg owner "$owner" --from-file "$FILES/secret.jq" |
    kubectl --kubeconfig "$2" apply --server-side --force-conflicts \\
      --field-manager bootwright --filename - 2>&1 > /dev/null |
    { grep -oE '^(Error from server \\([A-Za-z]+\\)|The [^:]* is invalid)' || true; } ||
    stop 'The hub did not take the identity. Paste this block again.'
}
same() { # ONE OTHER
  local one other
  one=$(identity "$1") && other=$(identity "$2") && [ "$one" = "$other" ]
}
"""
TAKE = """\
mine=$(kubectl --kubeconfig "%(primary)s" --namespace %(space)s get secret %(name)s \\
  --ignore-not-found --output name)
for one in %(others)s; do
  [ -z "$mine" ] || break
  there=$(identity "$one")
  [ -n "$there" ] || continue
  # After the hand-over to Git, our own central part has no owner mark.
  runs "$one" | jq --exit-status --arg owner "$owner" --arg host "%(host)s" \\
    --from-file "$FILES/ours.jq" > /dev/null ||
    stop 'Another hub runs a central part, and nothing says that it is from here.' \\
      'Remove that one only when nobody needs it. Else bind this add-on to one hub alone.'
  send "$one" "%(primary)s"
  break
done
"""
ANSWERS = """\
login=$(printf '%%s:%%s' "$(<"%(user)s")" "$(<"%(password)s")" |
  base64 --wrap 0)
printf 'Authorization: Basic %%s\\n' "$login" > "$FILES/header"
answers() {
  local status
  status=$(curl --silent --show-error --max-time 30 --cacert "%(trust)s" \\
    --header "@$FILES/header" --output /dev/null --write-out '%%{http_code}' \\
    "https://%(host)s/v1/auth/status") || return 1
  [[ $status != 40[13] ]] || stop 'The central part refuses the login.'
  [ "$status" = 200 ] || { echo "The central part answers with the status $status"; return 1; }
}
retry %(limit)d answers
"""
SHARE = """\
fits() { # LOGIN: whether this hub has no authority, or one that the primary knows
  local there known
  there=$(identity "$1")
  [ -n "$there" ] || return 0
  known=$(jq -c '[."ca.pem", ."ca-secondary.pem"] | map(values)' <<< "$mine")
  jq --exit-status --argjson known "$known" \\
    'any(."ca.pem", ."ca-secondary.pem"; . != null and IN($known[]))' <<< "$there" > /dev/null
}
mine=$(identity "%(primary)s")
[ -n "$mine" ] || stop 'The operator has not made the identity yet. Paste this block again in a minute.'
for one in %(others)s; do
  fits "$one" || stop 'Another hub has another authority for the central part, in Secret/%(name)s.' \\
    'Its sensors and its backups may need it. Delete it there only when nobody does.'
  running=$(runs "$one" | jq -r '.items[].metadata.name')
  [ -n "$running" ] || same "%(primary)s" "$one" || send "%(primary)s" "$one"
done
"""


def runbook(call):
    before, logins = call.real.inputs["config"]["when"] == "before", call.inputs["clusters"]
    primary, others = names(call.real)
    if call.inputs["operation"] == "read" or before and not others:
        return {"instructions": []}  # the blocks below end only when all this is true
    words = {"mark": call.mark, "host": call.inputs["values"]["host"], "space": SPACE, "name": NAME, "limit": LIMIT, "primary": logins["KubernetesCluster/" + primary]["kubeconfig"],
             "others": " ".join('"%s"' % logins["KubernetesCluster/" + one]["kubeconfig"] for one in others)}
    files = {"pick.jq": PICK, "secret.jq": SECRET}
    if before:
        return {"programs": ["jq", "kubectl"], "instructions": [{
            "title": "Take the identity that another hub knows", "files": dict(files, **{"ours.jq": OURS}), "run": (FUNCTIONS + TAKE) % words,
            "about": "After the loss of a hub, the other one still has the authority that all sensors trust. On a new platform there is none, "
                     "and this changes nothing."}]}
    words.update(trust=call.secret_file("trustBundle", "ca.crt"),
                 user=call.secret_file("adminLogin", "username"), password=call.secret_file("adminLogin", "password"))
    steps = [{"title": "Wait for the central part", "run": ANSWERS % words, "about": "It answers at its own name and takes the login."}]
    if others:
        steps.append({"title": "Share the identity", "files": files, "run": (FUNCTIONS + SHARE) % words,
                      "about": "The other hub gets the authority that all sensors trust. With it, the central part can start there after a loss."})
    return {"programs": ["base64", "curl", "jq", "kubectl"], "instructions": steps}
