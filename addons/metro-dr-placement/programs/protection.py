"""Judges whether the hub can move a group without a loss (METRO-DR-10 to METRO-DR-12). It asks the hub, both members and their
object stores, because the hub alone says `Protected` too often. It writes only what METRO-DR-11 allows, and moves nothing.

The program of the add-on uses it, and a person who follows the runbook runs the same file. So it needs only the standard
library:

    python3 -I protection.py GROUP NAMESPACE HUB_LOGIN FIRST=LOGIN SECOND=LOGIN

It prints nothing when all is well. A text with `!` is a refusal: waiting does not help. Any other text says what is missing.
"""

import base64
import hashlib
import hmac
import http.client
import json
import re
import ssl
import subprocess
import sys
import time
import urllib.parse

SPACE = "openshift-gitops"  # of Argo CD on each cluster, and of what the chart makes on the hub
POLICY = "metro-dr"  # of the pair
OPERATORS = "openshift-operators"  # where the operator of the hub keeps its settings, with the logins of the object stores
RAMEN, ARGO, WORK = "ramendr.openshift.io/v1alpha1", "argoproj.io/v1alpha1", "work.open-cluster-management.io/v1"
JOINED = "cluster.open-cluster-management.io/v1"
HOME = "preferredCluster", "action", "failoverCluster"  # the fields that say where a group is
CASCADE = "resources-finalizer.argocd.argoproj.io"
TRACKING, OPTIONS = "argocd.argoproj.io/tracking-id", "argocd.argoproj.io/sync-options"
PLACED = "apps.open-cluster-management.io/hosting-applicationset"
PAGE = "`Where a group is` in knowledge_base/operations/metro-dr.md says how to go on."
PEM = re.compile("-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", re.DOTALL)
# In a clone of the engine repository. The README of the extension `argocd` has the same. A message shows several spaces in a row
# as one, so each of them is a `\x20` here.
ADD_FINALIZER = ("grep -L %s clusters/%%s/*.yaml | xargs -r sed -i 's/^spec:$/\\x20\\x20finalizers:\\n\\x20\\x20\\x20\\x20- %s\\n\\nspec:/'" % (
    CASCADE, CASCADE))


class Group:
    """`names` are both members, and `members` has the clients of those that are not lost. `brings` is what the workloads have in
    Git, or `None` when nobody says it. A client has `raw(path)`, which gives `None` for what is not there, `command(arguments,
    input)` and `patch(found, operations)`."""

    def __init__(self, name, space, names, brings, hub, members):
        self.name, self.space, self.names, self.brings, self.hub = name, space, names, brings, hub
        self.members = [Member(self, one, members[one]) for one in names if one in members]
        self.lost = [one for one in names if one not in members]

    def look(self):
        """Asks all of them. The other functions judge these answers."""
        self.control = self.hub.raw(path(RAMEN, "drplacementcontrols", SPACE, self.name))
        self.pair = field(self.hub.raw(path(RAMEN, "drpolicies", None, POLICY)), "spec", "drClusters") or []
        decisions = path("cluster.open-cluster-management.io/v1beta1", "placementdecisions", SPACE)
        self.decided = [one["clusterName"] for found in items(self.hub.raw(
            "%s?labelSelector=cluster.open-cluster-management.io%%2Fplacement%%3D%s" % (decisions, self.name)))
            for one in field(found, "status", "decisions") or []]
        # What the hub brings to the members: with some works the protection, and with others the root.
        works = [dict(one, apiVersion=WORK, kind="ManifestWork") for name in self.names for one in items(self.hub.raw(path(WORK, "manifestworks", name)))]
        self.works = [one for one in works if one["metadata"]["name"] == "%s-%s-vrg-mw" % (self.name, self.space)]
        self.roots = [one for one in works if self.made(one)]
        for one in self.members:
            one.look()
        return self

    def made(self, found):
        """Whether the hub made it for this group."""
        return note(found, PLACED) == "%s/%s" % (SPACE, self.name)

    # --- Where the group is ---

    def at(self):
        """Each member whose protection is the primary one. Without any, each one with claims."""
        return [one for one in self.members if one.first()] or [one for one in self.members if one.claims]

    def said(self):
        """Where the hub was told that the group is."""
        return {name: field(self.control, "spec", name) or None for name in HOME}

    def settled(self):
        """Whether the hub moves nothing now."""
        status = field(self.control, "status") or {}
        return not self.said()["preferredCluster"] or status.get("progression") == "Completed" and seen(self.control, status)

    def ending(self):
        """Whether the hub still takes an earlier protection away. A new one would take that for its own, and protect nothing."""
        return any(one["metadata"].get("deletionTimestamp") for one in self.works)

    def fits(self):
        """The fields that say where the group is already, or `None` when only a person can know it. With them, the hub goes on
        without a move. It never guesses: at a wrong place, the hub would start the group with empty volumes."""
        first, have = [one for one in self.members if one.first()], [one for one in self.members if one.claims]
        if len(first) == 1:
            here, action = first[0].name, field(first[0].guard, "spec", "action") or None
            if action == "Failover":  # then the first field names where the group was before
                return dict(zip(HOME, (next(one for one in self.names if one != here), action, here)))
            return dict(zip(HOME, (here, action, None)))
        if len(have) == 1 and not self.lost and not any(one.guard for one in self.members):
            return dict(zip(HOME, (have[0].name, None, None)))
        return None

    def tells(self, fields):
        """The command with which a person tells the hub. A `null` takes a field away."""
        return "`oc patch drplacementcontrol %s -n %s --type merge -p '%s'`" % (self.name, SPACE, json.dumps({"spec": fields}, separators=(",", ":")))

    # --- What is refused ---

    def wrong(self):
        """What a move would lose, or what would stop it halfway (METRO-DR-10)."""
        if sorted(self.pair) != sorted(self.names):
            yield "The pair on the hub has %s, and the group `%s` has %s. The hub moves a group only between the two of its pair." % (
                listed(self.pair) or "no member", self.name, listed(self.names))
        if not self.lost and not self.said()["preferredCluster"] and not any(one.claims for one in self.members):
            yield ("No member has a volume claim in the namespace `%s`, and the hub protects only the volumes there. Name the right one in"
                   " `namespace` of the binding. When the group had volumes there before, do not start it again with empty ones. %s" % (self.space, PAGE))
        if self.settled():
            for one in self.at():
                yield from one.wrong()

    def stuck(self):
        """Why only a person can go on, with the commands (METRO-DR-11). Nobody may cut off the member on which the group runs."""
        if not self.control or self.ending():
            return
        said, fits, status = self.said(), self.fits(), field(self.control, "status") or {}
        waits = status.get("phase") == "WaitForUser" or status.get("progression") == "WaitForFencing"
        if fits and fits != said and (waits if said["preferredCluster"] else self.lost):
            here = self.at()[0].name
            yield ("The group runs on `%s`, and DRPlacementControl/%s says %s. When nobody asked for a move just now, that is old, for example from"
                   " a backup. Then do NOT cut `%s` off from the storage, also when the hub asks for it. On the active hub, this command says"
                   " where the group is, and moves nothing: %s" % (
                       here, self.name, json.dumps({name: one for name, one in said.items() if one}) if any(said.values()) else "nothing about it",
                       here, self.tells(fits)))
        if not fits and not said["preferredCluster"]:
            why = "both members have volume claims in `%s`" % self.space
            if self.lost:
                why = "`%s` is lost, and no other member says that it is the primary one" % self.lost[0]
            elif any(one.guard for one in self.members):
                why = "both members say that they are the primary one" if len(self.at()) > 1 and self.at()[0].first() else (
                    "no member says that it is the primary one, so a move was cut off")
            yield "Only a person can say where the group is: %s. %s" % (why, PAGE)

    # --- What is written ---

    def writes(self):
        """What is missing and may be written: first the policy of each volume, then where the group is. Each one is a client, the
        object that was read, and a JSON patch. While the hub moves the group, that is nothing."""
        if not self.settled() and not self.lost:
            return []
        volumes = [(one.client, volume, [{"op": "replace", "path": "/spec/persistentVolumeReclaimPolicy", "value": "Retain"}])
                   for one in self.at() for volume in one.volumes() if volume["spec"].get("persistentVolumeReclaimPolicy") != "Retain"]
        said, fits = self.said(), self.fits()
        if volumes or not self.control or said["preferredCluster"] or not fits or self.ending():
            return volumes
        # All three fields: one that an earlier try of a move left there would start this move now.
        return [(self.hub, self.control, [{"op": "add", "path": "/spec/" + name, "value": one} if one else {"op": "remove", "path": "/spec/" + name}
                                          for name, one in fits.items() if one != said[name]])]

    # --- The proof ---

    def missing(self):
        """What does not hold yet (METRO-DR-12). With a lost member, only the other one is judged."""
        what, status = "DRPlacementControl/" + self.name, field(self.control, "status") or {}
        if not self.control:
            yield "the hub has no %s yet" % what
            return
        for one in self.members:
            yield from one.apart()
        if self.ending():
            yield "the hub still takes an earlier protection away"
        if not self.said()["preferredCluster"]:
            yield "%s does not say where the group is yet" % what
        # While a member is lost, the hub cannot end its work there.
        if not self.settled() and not (self.lost and seen(self.control, status) and not condition(self.control, "Available")):
            yield "the hub works on the group: %s, %s. %s" % (
                status.get("phase") or "no phase", status.get("progression") or "no progress", condition(self.control, "Available"))
        for kind in ("Available",) if self.lost else ("Available", "PeerReady", "Protected"):
            yield condition(self.control, kind)
        guards = field(status, "resourceConditions", "resourceMeta", "namespace")
        if guards != self.space:
            yield "the hub protects the volumes in the namespace `%s`, and not those in `%s`" % (guards, self.space) if guards else (
                "the hub does not say yet which volumes it protects")
        here = next((one for one in self.members if one.name in self.decided), None)
        if not here or not self.lost and len(self.decided) != 1:
            yield "the hub has decided for %s" % (listed(self.decided) or "no member")
            return
        yield from here.missing()
        for other in self.members:
            if other is not here:
                yield from other.left()
        for one in self.members:
            yield from self.copied(one.name, here)
        if not self.lost and len({self.profile(name) for name in self.names}) == 1:
            yield "both members have their copies in the same object store, so the loss of its site would take them all"

    def copied(self, name, here):
        """Whether the object store of a member has what a move takes from there. The hub does not look: it trusts its own mark on the
        volume. When the copies are gone, the next move arrives with empty volumes, and the hub calls it `Completed`."""
        try:
            there = self.copies(name)
        except (OSError, http.client.HTTPException, ValueError, KeyError) as error:
            yield "the object store of `%s` gives no answer: %s" % (name, error)
            return
        wanted = [("the volume `%s`. A move would arrive with an empty one." % claim, [
            "v1.PersistentVolume/%s" % field(one, "spec", "volumeName"), "v1.PersistentVolumeClaim/%s/%s" % (self.space, claim)])
            for claim, one in sorted(here.claims.items())]
        wanted.append(("the protection itself. When a member is lost, another hub would take the group for a new one.", ["v1alpha1.VolumeReplicationGroup/a"]))
        for what, ends in wanted:
            if not all(any(key.endswith("/" + end) for key in there) for end in ends):
                yield "the object store of `%s` has no copy of %s When this stays so, see `The copies are gone` in the README of `metro-dr-placement`" % (name, what)

    def profile(self, name):
        """The object store in which the hub keeps the copies for a member."""
        return field(self.hub.raw(path(RAMEN, "drclusters", None, name)), "spec", "s3ProfileName")

    def copies(self, name):
        """What the bucket of a member has of this group. The login of the bucket stays in the memory."""
        profile = self.profile(name)
        settings = field(self.hub.raw(path("v1", "configmaps", OPERATORS, "ramen-hub-operator-config")), "data", "ramen_manager_config.yaml")
        # The client reads the YAML. It asks no cluster for that.
        known = settings and json.loads(self.hub.command(["patch", "--local", "--type=merge", "--patch={}", "--filename=-", "--output=json"], input=settings))
        store = next((one for one in field(known, "s3StoreProfiles") or [] if one["s3ProfileName"] == profile), None)
        if not store:
            raise ValueError("the operator of the hub does not know it yet")
        about = store["s3SecretRef"]
        login = field(self.hub.raw(path("v1", "secrets", about.get("namespace") or OPERATORS, about["name"])), "data") or {}
        login = [base64.b64decode(login.get(part) or "").decode() for part in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY")]
        trust = field(self.hub.raw(path("v1", "configmaps", "openshift-config-managed", "trusted-ca-bundle")), "data", "ca-bundle.crt") or ""
        return keys(store, login, "\n".join(PEM.findall(trust)), "%s/%s/" % (self.space, self.name))


class Member:
    """One member that is not lost, and what it has of the group."""

    def __init__(self, group, name, client):
        self.group, self.name, self.client, self.kinds = group, name, client, {}

    def look(self):
        group, ask = self.group, self.client.raw
        self.joined = group.hub.raw(path(JOINED, "managedclusters", None, self.name))
        self.guard = ask(path(RAMEN, "volumereplicationgroups", group.space, group.name))
        self.every = {(one["metadata"]["namespace"], one["metadata"]["name"]): one for one in items(ask(path("v1", "persistentvolumeclaims")))}
        self.claims = {name: one for (space, name), one in self.every.items() if space == group.space}
        self.known = {one["metadata"]["name"]: one for one in items(ask(path("v1", "persistentvolumes")))}
        applications = items(ask(path(ARGO, "applications", SPACE)))
        self.root = next((one for one in applications if one["spec"]["project"] == "root-" + group.name), None)
        roots = ["root-%s-%s" % (group.name, one) for one in group.names]
        self.children = [one for one in applications if note(one, TRACKING).partition(":")[0] in roots]
        self.applications = ([self.root] if self.root else []) + self.children

    def first(self):
        """Whether its protection is the primary one."""
        return field(self.guard, "spec", "replicationState") == "primary"

    def volumes(self):
        found = [self.known.get(field(one, "spec", "volumeName")) for _, one in sorted(self.claims.items())]
        return [dict(one, apiVersion="v1", kind="PersistentVolume") for one in found if one]

    def content(self):
        """What the group has here, each as version, kind, namespace and name: what the records name, and what its applications show."""
        found = {(one["apiVersion"], one["kind"], one.get("namespace") or "", one["name"]) for one in self.group.brings or []}
        for application in self.applications:
            found |= {("/".join(filter(None, [one.get("group"), one["version"]])), one["kind"], one.get("namespace") or "", one["name"])
                      for one in field(application, "status", "resources") or [] if one.get("version")}
        return sorted(found)

    def wrong(self):
        group, content = self.group, self.content()
        spaces = {space for _, _, space, _ in content} | {name for _, kind, _, name in content if kind == "Namespace"}
        own = {(space, name) for _, kind, space, name in content if kind == "PersistentVolumeClaim"}
        for space, name in sorted(self.every):
            # Everybody has something in the namespace of Argo CD, so only a claim of the group itself counts there.
            if space != group.space and (space in spaces and space != SPACE or (space, name) in own):
                yield ("The group has something in the namespace `%s`, and there is the volume claim `%s`. The hub protects only the volumes in `%s`:"
                       " a move would lose this one, and the hub would say that all is well. Bring all volumes into one namespace, or take this"
                       " content out of the group." % (space, name, group.space))
        # The engine takes a claim away only when it has marked it. For what the records name, the hand-over proves that.
        given = [one["name"] for one in group.brings or [] if (one["kind"], one.get("namespace")) == ("PersistentVolumeClaim", group.space)]
        for name, one in sorted(self.claims.items()):
            known = name in given or note(one, TRACKING) or one["metadata"].get("ownerReferences")
            if not known and content:  # else nobody knows yet what Git has
                yield ("Nothing takes the volume claim `%s` in `%s` away when the group leaves a member, so a move would wait for ever. Put the claim"
                       " into Git, before the object that uses it, and then sync its application once: Argo CD marks a claim only then. For a"
                       " StatefulSet, `persistentVolumeClaimRetentionPolicy` with `whenDeleted: Delete` does it too." % (name, group.space))
        for version, kind, _, name in content:
            if kind == "Namespace":
                live = self.client.raw(path("v1", "namespaces", None, name))
                if live and "Delete=false" not in note(live, OPTIONS):
                    yield "A move would delete the namespace `%s` with everything in it. In Git, give it the annotation `%s: Delete=false`." % (name, OPTIONS)
            if kind == "CustomResourceDefinition" or version.startswith("operators.coreos.com/"):
                yield ("The group brings an operator: %s `%s`. A move would take it away together with its objects, and they may wait for it. Bind it"
                       " to each member by itself." % (kind, name))
        lack = sorted(one["metadata"]["name"] for one in self.children if not one["metadata"].get("deletionTimestamp") and not cascades(one))
        if lack:
            yield ("On `%s`, the finalizer `%s` is missing at %s. Without it, a move would leave the content behind and never end. In a clone of the"
                   " engine repository, this puts it into the files: `%s`. Look at the difference, then commit and push it." % (
                       self.name, CASCADE, listed(lack), ADD_FINALIZER % group.name))
        for other in group.members:
            for version, kind in sorted({one[:2] for one in content}):
                if other is not self and not other.serves(version, kind):
                    yield ("`%s` does not know the kind `%s` of `%s`, so the group could not start there. What brings this kind, such as an operator,"
                           " must be on both members." % (other.name, kind, version))

    def serves(self, version, kind):
        if version not in self.kinds:
            groups = [one["groupVersion"] for group in field(self.client.raw("/apis"), "groups") or [] for one in group["versions"]]
            found = self.client.raw(("/apis/" if "/" in version else "/api/") + version) if version in [*groups, "v1"] else None
            self.kinds[version] = [one["kind"] for one in field(found, "resources") or []]
        return kind in self.kinds[version]

    def apart(self):
        """Whether the hub has no contact with it. The hub still calls the group ready then, but no move could end."""
        text = condition(self.joined, "ManagedClusterConditionAvailable", dated=False) if self.joined else "it has no ManagedCluster/%s" % self.name
        if text:
            yield "the hub has no contact with `%s` now: %s" % (self.name, text)

    def missing(self):
        """What is not right yet on the member with the group."""
        group = self.group
        if not self.first() or field(self.guard, "status", "state") != "Primary":
            yield "the protection on `%s` is not the primary one yet" % self.name
        if not self.claims:
            yield "`%s` has no volume claim in the namespace `%s`" % (self.name, group.space)
        guarded = [one["name"] for one in field(self.guard, "status", "protectedPVCs") or []]
        for name in sorted(set(self.claims) - set(guarded)):
            yield "the volume `%s` on `%s` is not protected yet" % (name, self.name)
        for one in self.volumes():
            if one["spec"].get("persistentVolumeReclaimPolicy") != "Retain":
                yield "the volume `%s` would lose its data together with its claim" % one["metadata"]["name"]
        if not self.root:
            yield "the root of the group is not on `%s` yet" % self.name
        # A root that a lost hub made says the same. It goes one day later, with the content, unless this hub holds it too.
        elif not group.made(self.root) or not cascades(self.root) or not any(
                one["metadata"]["namespace"] == self.name and not one["metadata"].get("deletionTimestamp") for one in group.roots):
            yield "the hub has not taken `%s` on `%s` over yet" % (self.root["metadata"]["name"], self.name)

    def left(self):
        """What is not right yet on the other member. It can be a second copy of the group, or a move that did not end."""
        if self.first() or field(self.guard, "status", "state") != "Secondary":
            yield "the protection on `%s` is not the second one yet" % self.name
        still = [one["metadata"]["name"] for one in self.applications] + sorted(self.claims)
        if still:
            yield "`%s` still has %s" % (self.name, listed(still))


# --- What the objects say -------------------------------------------------------------------------------------------------


def path(version, plural, space=None, name=None):
    """Where the API has an object, or all of a kind."""
    return "/".join(["/apis" if "/" in version else "/api", version, *(["namespaces", space] if space else []), plural, *([name] if name else [])])


def field(found, *names):
    for name in names:
        found = (found or {}).get(name)
    return found


def items(found):
    return field(found, "items") or []


def note(found, name):
    return field(found, "metadata", "annotations", name) or ""


def cascades(application):
    """Whether its content goes together with it."""
    return any(one.startswith(CASCADE) for one in application["metadata"].get("finalizers") or [])


def listed(names):
    return " and ".join("`%s`" % one for one in names)


def seen(found, about):
    """Whether a status or a condition says that it is about the object of now."""
    return about.get("observedGeneration") == found["metadata"].get("generation")


def condition(found, kind, dated=True):
    """What is wrong with a condition, or nothing. Those of a `ManagedCluster` do not say of which object they are (`dated`)."""
    for one in field(found, "status", "conditions") or []:
        if one["type"] == kind and (seen(found, one) or not dated):
            return "" if one["status"] == "True" else "`%s` is `%s`: %s" % (kind, one["status"], one.get("message") or "no message")
    return "%s/%s does not say `%s` yet" % (found["kind"], found["metadata"]["name"], kind)


# --- The object stores ----------------------------------------------------------------------------------------------------


def keys(store, login, trust, prefix):
    """The names of all objects of a bucket that begin with `prefix`."""
    if not trust:
        raise ValueError("the hub trusts no authority")
    server, where, found, last = urllib.parse.urlsplit(store["s3CompatibleEndpoint"]), "/" + store["s3Bucket"], [], ""
    context = ssl.create_default_context(cadata=trust)
    # As in the runtime of Bootwright: every version of Python judges alike, and each certificate of the bundle counts by itself.
    context.verify_flags = context.verify_flags & ~ssl.VERIFY_X509_STRICT | getattr(ssl, "VERIFY_X509_PARTIAL_CHAIN", 0x80000)
    while last is not None:
        query = urllib.parse.urlencode({"marker": last, "prefix": prefix}, quote_via=urllib.parse.quote, safe="")
        sent = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
        connection = http.client.HTTPSConnection(server.netloc, context=context, timeout=20)
        try:
            connection.request("GET", where + "?" + query, headers=signed(where, query, server.netloc, sent, login, store.get("s3Region") or "us-east-1"))
            answer = connection.getresponse()
            text = answer.read().decode("utf-8", "replace")
        finally:
            connection.close()
        if answer.status != 200:
            raise ValueError("status %d, %s" % (answer.status, next(iter(re.findall("<Code>(.*?)</Code>", text)), "no reason")))
        new = re.findall("<Key>(.*?)</Key>", text)
        found, last = found + new, new[-1] if new and "<IsTruncated>true</IsTruncated>" in text else None
    return found


def signed(where, query, host, sent, login, region):
    """The headers of a request that only reads (AWS Signature Version 4)."""
    empty = hashlib.sha256(b"").hexdigest()
    headers = {"host": host, "x-amz-content-sha256": empty, "x-amz-date": sent}
    names, scope = ";".join(headers), "%s/%s/s3/aws4_request" % (sent[:8], region)
    request = "\n".join(["GET", where, query, *("%s:%s" % one for one in headers.items()), "", names, empty])
    text = "\n".join(["AWS4-HMAC-SHA256", sent, scope, hashlib.sha256(request.encode()).hexdigest()])
    key = ("AWS4" + login[1]).encode()
    for part in scope.split("/"):
        key = hmac.new(key, part.encode(), hashlib.sha256).digest()
    signature = hmac.new(key, text.encode(), hashlib.sha256).hexdigest()
    return dict(headers, authorization="AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s" % (login[0], scope, names, signature))


# --- One turn, for the program and for a person ---------------------------------------------------------------------------


def turn(group):
    """One look, and each write that is missing. It says what does not hold yet."""
    group.look()
    text = next(group.wrong(), "") or next(group.stuck(), "")
    if text:
        return "!" + text
    for client, found, patch in group.writes():
        client.patch(found, patch)
    return next(filter(None, group.missing()), "")


class NoAnswer(Exception):
    """The client says why."""


class Client:
    """One cluster, for a person. The program has the client of the runtime in its place."""

    def __init__(self, login):
        self.login = login

    def command(self, arguments, input=None):
        done = subprocess.run(["kubectl", "--kubeconfig=" + self.login, *arguments], input=input, text=True, capture_output=True, timeout=60)
        if done.returncode:
            raise NoAnswer(done.stderr.strip() or "kubectl gives no reason")
        return done.stdout

    def raw(self, where):
        try:
            return json.loads(self.command(["get", "--raw", where, "--request-timeout=30s"]))
        except NoAnswer as error:
            if "(NotFound)" in str(error) and "could not find the requested resource" not in str(error):
                return None
            raise

    def patch(self, found, operations):
        """It changes only the object that was read, and shows what it writes."""
        about, (group, _, version) = found["metadata"], found["apiVersion"].rpartition("/")
        where = ["--namespace", about["namespace"]] if about.get("namespace") else []
        tests = [{"op": "test", "path": "/metadata/" + name, "value": about[name]} for name in ("uid", "resourceVersion")]
        print("%s/%s: %s" % (found["kind"], about["name"], json.dumps(operations)), file=sys.stderr)
        self.command(["patch", ".".join([found["kind"], version, group]), about["name"], *where, "--type=json", "--patch-file=/dev/stdin"],
                     input=json.dumps(tests + operations))


def main(name, space, hub, *members):
    logins = dict(one.split("=", 1) for one in members)
    group = Group(name, space, list(logins), None, Client(hub), {one: Client(login) for one, login in logins.items()})
    try:
        return turn(group)
    except (NoAnswer, OSError, ValueError, subprocess.SubprocessError) as error:
        return str(error)


if __name__ == "__main__":
    print(main(*sys.argv[1:]), end="")
