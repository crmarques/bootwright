"""What clusters do with each other: Advanced Cluster Management with its backups, and Advanced Cluster Security."""

import copy
import json
import re
import secrets
import time
import types
import urllib.parse

import yaml

import storage
from cluster import CONFIG, OLM, decoded, encoded, led, now, rule
from products import PACKAGES, definitions, mount, serve
from world import End, fake

register = fake("addons/acs-member", "test_register")
HUB, AGENT, BACKUP, VELERO = ("cluster.open-cluster-management.io/v1", "operator.open-cluster-management.io/v1",
                              "cluster.open-cluster-management.io/v1beta1", "velero.io/v1")
SPACE, ENGINE, STORE, AGENT_SPACE = ("open-cluster-management", "multicluster-engine", "open-cluster-management-backup", "open-cluster-management-agent")
PACKAGES.update({
    "advanced-cluster-management": AGENT + " MultiClusterHub",
    "multicluster-engine": "multicluster.openshift.io/v1 MultiClusterEngine!",
    "redhat-oadp-operator": """
        oadp.openshift.io/v1alpha1 DataProtectionApplication
        velero.io/v1 BackupStorageLocation Backup Schedule Restore"""})
# These come only when the operator made its product.
KINDS = """
cluster.open-cluster-management.io/v1 ManagedCluster!
cluster.open-cluster-management.io/v1beta2 ManagedClusterSet! ManagedClusterSetBinding
cluster.open-cluster-management.io/v1beta1 Placement BackupSchedule Restore
work.open-cluster-management.io/v1 ManifestWork
policy.open-cluster-management.io/v1 Policy PlacementBinding
"""
AGENTS = AGENT + " Klusterlet!"
GONE = "example.test/cleanup"  # a finalizer: something has to follow before an object goes


# --- The hub -----------------------------------------------------------------------------------------------------------------------

def order(here, one, note, name, space):
    """The hub subscribes to what it needs, as an annotation says."""
    spec = json.loads(one["metadata"]["annotations"]["installer.open-cluster-management.io/" + note])
    if not here.find("v1", "Namespace", space):
        return
    here.have("operators.coreos.com/v1", "OperatorGroup", space, space, spec={"targetNamespaces": [space]})
    here.have(OLM, "Subscription", name, space, spec=dict({"name": name}, **spec))


@rule("MultiClusterHub.operator.open-cluster-management.io", "advanced-cluster-management")
def hub(here, one):
    order(here, one, "mce-subscription-spec", ENGINE, ENGINE)
    if ENGINE in here.operators:
        order(here, one, "oadp-subscription-spec", "redhat-oadp-operator-subscription", STORE)
    if {ENGINE, "redhat-oadp-operator"} <= here.operators:
        serve(here, KINDS + AGENTS)
        return here.tell(one, "Complete", phase="Running", currentVersion="2.16.0")
    return here.tell(one, "Complete=False: components are not ready", phase="Installing")


def login(here, name):
    """What an agent needs to ask this hub."""
    return yaml.safe_dump({
        "apiVersion": "v1", "kind": "Config", "current-context": "default-context",
        "clusters": [{"name": "default-cluster", "cluster": {
            "server": "https://api.%s:6443" % here.domain, "certificate-authority-data": encoded(x=here.keys["server"][1])["x"]}}],
        "contexts": [{"name": "default-context", "context": {"cluster": "default-cluster", "user": "default-auth"}}],
        "users": [{"name": "default-auth", "user": {"token": "agent-of-%s-%s" % (name, here.keys["token"])}}]})


@rule("ManagedCluster.cluster.open-cluster-management.io", "advanced-cluster-management")
def managed_cluster(here, one):
    """The hub makes the content for the agent, and says how it is as long as the agent talks."""
    name, about = one["metadata"]["name"], one["metadata"]
    agent = here.agents.get(name)
    if about.get("deletionTimestamp"):
        # While the agent answers, the hub takes it away with the cluster.
        member = next((other for other in here.world.platforms.values() if other.name == name and other.up), None)
        if agent and member:
            take_away(member, member.find(AGENT, "Klusterlet", "klusterlet"))
        for path in [path for path in here.objects if "/namespaces/%s/" % name in path or path == "/api/v1/namespaces/" + name]:
            del here.objects[path]
        here.agents.pop(name, None)
        return here.drop(one)
    about["finalizers"] = [GONE]
    here.have("v1", "Namespace", name)
    parts = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": AGENT_SPACE}},
             {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "bootstrap-hub-kubeconfig", "namespace": AGENT_SPACE}, "type": "Opaque",
              "data": encoded(kubeconfig=login(here, name))},
             {"apiVersion": AGENT, "kind": "Klusterlet", "metadata": {"name": "klusterlet"}, "spec": {"clusterName": name, "namespace": AGENT_SPACE}}]
    if here.age(one) > 1:
        here.have("v1", "Secret", name + "-import", name, data=encoded(
            crds_yaml=yaml.safe_dump_all(definitions(AGENTS)), import_yaml=yaml.safe_dump_all(parts)))
    talks = agent is not None and time.monotonic() - agent < 20
    state = "" if talks else "=False" if agent is None else "=Unknown: Registration agent stopped updating its lease"
    here.tell(one, "HubAcceptedManagedCluster", "ManagedClusterJoined" + ("=False" if agent is None else ""), "ManagedClusterConditionAvailable" + state)


@rule("Klusterlet.operator.open-cluster-management.io")
def agent(here, one):
    """It asks the hub of its first login, and works for it from then on."""
    if one["metadata"].get("deletionTimestamp"):
        return take_away(here, one)
    one["metadata"]["finalizers"] = [GONE]
    first, name = here.find("v1", "Secret", "bootstrap-hub-kubeconfig", one["spec"]["namespace"]), one["spec"]["clusterName"]
    boss = first and answering(here, decoded(first, "kubeconfig"))
    if not boss or HUB not in boss.kinds or not boss.find(HUB, "ManagedCluster", name) or decoded(first, "kubeconfig") != login(boss, name):
        return here.tell(one, "Available=False: the hub does not answer")
    boss.agents[name] = time.monotonic()
    own = here.have("v1", "Secret", "hub-kubeconfig-secret", one["spec"]["namespace"], data={})
    if own["data"] != first["data"]:
        here.put(dict(own, data=copy.deepcopy(first["data"])))
    return here.tell(one, "Available")


def answering(here, kubeconfig):
    """The cluster that a login leads to, or nothing."""
    try:
        return led(here.world, kubeconfig)
    except End:
        return None


def take_away(here, one):
    """The agent goes with its namespace."""
    if one:
        for path in [path for path in here.objects if "/namespaces/%s/" % AGENT_SPACE in path or path == "/api/v1/namespaces/" + AGENT_SPACE]:
            del here.objects[path]
        here.drop(one)


# --- The backups of the hub ----------------------------------------------------------------------------------------------------------

def bucket(here, place):
    """What the bucket of a storage location holds, or why nobody may look."""
    spec = place["spec"]
    secret, trust = here.find("v1", "Secret", spec["credential"]["name"], STORE), here.find("v1", "Secret", spec["objectStorage"]["caCertRef"]["name"], STORE)
    if not secret or not trust:
        return None, "a Secret is missing"
    keys = [re.search(r"^%s = (\S+)$" % field, decoded(secret, spec["credential"]["key"]), re.M)[1] for field in ("aws_access_key_id", "aws_secret_access_key")]
    host, name = urllib.parse.urlsplit(spec["config"]["s3Url"]).hostname, spec["objectStorage"]["bucket"]
    held, why = storage.reach(here.world, host, decoded(trust, spec["objectStorage"]["caCertRef"]["key"]), name, *keys)
    return held and (held, "/%s/%s/backups/" % (name, spec["objectStorage"]["prefix"])), why


def kept(found):
    """Every backup in the bucket with what it holds, the last one at the end."""
    held, folder = found
    return sorted((json.loads(content) for path, content in held.stored.items() if path.startswith(folder)), key=lambda one: one["backup"]["status"]["order"])


@rule("DataProtectionApplication.oadp.openshift.io", "redhat-oadp-operator")
def protection(here, one):
    here.have("apps/v1", "Deployment", "velero", STORE, owner=one, spec={"replicas": 1, "template": {"spec": {}}})
    for each in one["spec"]["backupLocations"]:
        given = {name: value for name, value in each["velero"].items() if name != "default"}
        here.have(VELERO, "BackupStorageLocation", each["name"], STORE, owner=one, spec=dict(given, default=True))
    here.tell(one, "Reconciled")


@rule("BackupStorageLocation.velero.io", "redhat-oadp-operator")
def location(here, one):
    """It shows every backup of the bucket, whoever made it."""
    found, why = bucket(here, one)
    here.tell(one, phase="Available" if found else "Unavailable", message="" if found else why)
    if found:
        there = {each["backup"]["metadata"]["name"]: each["backup"] for each in kept(found)}
        for each in here.every(VELERO, "Backup", STORE):
            if each["metadata"]["name"] not in there:
                here.drop(each)
        for name, each in there.items():
            here.have(VELERO, "Backup", name, STORE, labels=each["metadata"]["labels"], spec=each["spec"], status=each["status"])


HOUR = 90  # seconds from one backup to the next
BACKED = "cluster.open-cluster-management.io/backup"
PARTS = {  # by the schedule, what is in its backup
    "acm-credentials-schedule": lambda one: "cluster.open-cluster-management.io/type" in labels(one),
    "acm-managed-clusters-schedule": lambda one: one["kind"] == "ManagedCluster" or labels(one).get(BACKED) == "cluster-activation",
    "acm-resources-generic-schedule": lambda one: labels(one).get(BACKED, "cluster-activation") != "cluster-activation",
    "acm-resources-schedule": lambda one: one["apiVersion"].split("/")[0].endswith("open-cluster-management.io") and one["kind"] in (
        "Policy", "PlacementBinding", "Placement", "ManagedClusterSet", "ManagedClusterSetBinding") or one["kind"] in ("Application", "AppProject"),
    "acm-validation-policy-schedule": lambda one: False}


def labels(one):
    return one["metadata"].get("labels") or {}


@rule("BackupSchedule.cluster.open-cluster-management.io", "advanced-cluster-management")
def backup_schedule(here, one):
    """It makes a whole backup at once, and then one each hour. It stops when another hub was the last one in the bucket."""
    place = here.find(VELERO, "BackupStorageLocation", "default", STORE)
    found, why = bucket(here, place) if place else (None, "there is no BackupStorageLocation")
    if one["spec"].get("paused"):
        return here.tell(one, phase="Paused", lastMessage="BackupSchedule is paused.")
    if not found or one.get("status", {}).get("phase") == "BackupCollision":
        return None if found else here.tell(one, phase="FailedValidation", lastMessage="Backup storage location is not available: " + why)
    mark, identity = "cluster.open-cluster-management.io/backup-cluster", here.find(CONFIG, "ClusterVersion", "version")["spec"]["clusterID"]
    if here.every(VELERO, "Schedule", STORE):
        newest = kept(found)[-1]["backup"]
        if newest["metadata"]["labels"][mark] != identity:
            for each in here.every(VELERO, "Schedule", STORE):
                here.drop(each)
            return here.tell(one, phase="BackupCollision", lastMessage="Backup %s, from cluster with id %s, is using the same storage location." % (
                newest["metadata"]["name"], newest["metadata"]["labels"][mark]))
        if time.time() - newest["status"]["order"] > HOUR:
            back_up(here, found, {mark: identity})
        return here.tell(one, phase="Enabled", lastMessage="Velero schedules are enabled")
    for name in PARTS:
        here.make(VELERO, "Schedule", name, STORE, owner=one, labels={mark: identity}, spec={"schedule": one["spec"]["veleroSchedule"]},
                  status={"phase": "Enabled"})
    back_up(here, found, {mark: identity})
    return here.tell(one, phase="New", lastMessage="Velero schedules are created")


def back_up(here, found, mark):
    """One backup for each part, with what the cluster has now."""
    ends = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 4200))
    for name, chosen in PARTS.items():
        held = [each for each in here.objects.values() if chosen(each) and "velero.io/exclude-from-backup" not in labels(each)]
        about = {"metadata": {"name": name + time.strftime("-%Y%m%d%H%M%S", time.gmtime()), "labels": dict(mark, **{"velero.io/schedule-name": name})},
                 "spec": {"storageLocation": "default"},
                 "status": {"phase": "Completed", "startTimestamp": now(), "order": time.time(), "expiration": ends}}
        found[0].stored[found[1] + about["metadata"]["name"]] = json.dumps({"backup": about, "objects": held}).encode()
    for path in [path for path in found[0].stored if path.startswith(found[1])][:-2 * len(PARTS)]:
        del found[0].stored[path]  # The old ones end.


@rule("Restore.cluster.open-cluster-management.io", "advanced-cluster-management")
def restore(here, one):
    """It takes the last backup of each part. A cluster that it brings has to be asked to come."""
    if one.get("status", {}).get("phase"):
        return
    if any(each.get("status", {}).get("phase") not in ("Paused", "BackupCollision") for each in here.every(BACKUP, "BackupSchedule", STORE)):
        return here.tell(one, phase="FinishedWithErrors", lastMessage="This resource is ignored because BackupSchedule resource is currently active")
    found, why = bucket(here, here.find(VELERO, "BackupStorageLocation", "default", STORE))
    if not found:
        return here.tell(one, phase="Error", lastMessage=why)
    last = {each["backup"]["metadata"]["labels"]["velero.io/schedule-name"]: each["objects"] for each in kept(found)}
    for each in [each for objects in last.values() for each in objects]:
        about = {name: value for name, value in each["metadata"].items() if name in ("name", "namespace", "labels", "annotations")}
        if about.get("namespace"):
            here.have("v1", "Namespace", about["namespace"])
        if not here.find(each["apiVersion"], each["kind"], about["name"], about.get("namespace")):
            here.put(dict({part: value for part, value in each.items() if part != "status"}, metadata=about))
        if each["kind"] == "ManagedCluster":
            here.world.soon(3, bring, here, about["name"])
    return here.tell(one, phase="Finished", lastMessage="All Velero restores have run successfully")


def bring(here, name):
    """The hub imports a cluster by itself, with the login that is in the backup."""
    with here.world.lock:
        member = here.world.platforms.get(name)
        if member and member.up and AGENT in member.kinds and member.find(AGENT, "Klusterlet", "klusterlet"):
            secret = member.find("v1", "Secret", "bootstrap-hub-kubeconfig", AGENT_SPACE)
            member.put(dict(secret, data=encoded(kubeconfig=login(here, name))))


# --- Advanced Cluster Security -------------------------------------------------------------------------------------------------------

class Center(register.Center):
    """The central part of one hub: what the tests of `acs-member` know, with the login of this one."""

    def __init__(self):
        self.clusters, self.tickets, self.status, self.asked, self.number, self.loses, self.minute, self.alive = {}, [], 200, [], 0, False, 0, True
        self.login, self.authority = None, None

    def answer(self, handler, method, path, body):
        if handler.headers["Authorization"] != "Basic " + register.coded(self.login):
            return 401, {}, b"{}"
        if path == "/v1/auth/status":
            return 200, {}, b'{"userId": "admin"}'
        known = types.SimpleNamespace(headers={"Authorization": "Basic " + register.coded("admin:example-password")})
        return super().answer(known, method, path, body)

    def registers(self, name, ticket, uid):
        """A ticket is good for one cluster, and none for one that was heard before."""
        number = int(ticket.removeprefix(register.SECRET) or 0)
        known = next((one for one in self.clusters.values() if one["name"] == name), None)
        if not 0 < number <= len(self.tickets) or self.tickets[number - 1].get("used") or known and known["healthStatus"].get("lastContact"):
            return None
        self.tickets[number - 1]["used"] = True
        entry = known or self.clusters.setdefault("id-" + secrets.token_hex(8), {"name": name})
        entry["id"] = next(id_ for id_, one in self.clusters.items() if one is entry)
        self.hears(entry, uid)
        return entry["id"]


@rule("Central.platform.stackrox.io", "rhacs-operator")
def central(here, one):
    """The operator makes the identity, or takes the one that is there."""
    spec, space = one["spec"]["central"], one["metadata"]["namespace"]
    password, shown = (here.find("v1", "Secret", spec[name]["name"], space) for name in ("adminPasswordSecret", "defaultTLSSecret"))
    claim = spec["db"]["persistence"]["persistentVolumeClaim"]
    here.have("v1", "PersistentVolumeClaim", claim["claimName"], space, spec={"storageClassName": claim["storageClassName"], "resources": {
        "requests": {"storage": claim["size"]}}})
    volume, why = mount(here, claim["claimName"], space)
    identity = here.find("v1", "Secret", "central-tls", space)
    if identity and labels(identity).get("app.stackrox.io/managed-by") != "operator":
        return here.tell(one, "Deployed=False", "Irreconcilable=True: Secret central-tls is not of the operator")
    if not password or not shown or not volume or here.age(one) < 3:
        return here.tell(one, "Deployed", "Available=False: Deployment central is not ready: " + why)
    if not identity:
        identity = here.make("v1", "Secret", "central-tls", space, labels={"app.stackrox.io/managed-by": "operator"}, data=encoded(**{
            name: "%s-%s" % (name, secrets.token_hex(8)) for name in ("ca_pem", "ca-key_pem", "jwt-key_pem", "cert_pem", "key_pem")}))
    identity["metadata"]["ownerReferences"] = [{"apiVersion": one["apiVersion"], "kind": one["kind"], **{
        name: one["metadata"][name] for name in ("name", "uid")}}]
    # What it knows is on its volume.
    here.center = volume.content = volume.content or Center()
    here.center.login, here.center.authority = "admin:" + decoded(password, "password"), identity["data"]["ca.pem"]
    here.site(spec["exposure"]["route"]["host"], here.center.answer, *here.pair_of(shown))
    here.tell(one, "Deployed", "Available", "Irreconcilable=False", productVersion="5.0.2")


@rule("SecuredCluster.platform.stackrox.io", "rhacs-operator")
def secured_cluster(here, one):
    """The sensor asks the central part at its name. The first time it changes its ticket for a certificate."""
    spec, space = one["spec"], one["metadata"]["namespace"]
    ticket, own = (here.find("v1", "Secret", name, space) for name in ("cluster-registration-secret", "tls-cert-sensor"))
    if not ticket and not own:
        return here.tell(one, "Deployed=False: init-bundle or CRS is missing")
    here.tell(one, "Deployed", "Available")
    here.have("apps/v1", "Deployment", "sensor", space, owner=one, spec={"replicas": 1, "template": {"spec": {}}})
    host, uid = spec["centralEndpoint"].partition(":")[0], here.find("v1", "Namespace", "kube-system")["metadata"]["uid"]
    boss = next((other for other in here.world.platforms.values() if other.up and host in other.sites and other.ingress == here.world.names.get(host)), None)
    if not boss:
        return None
    if own and own["data"]["ca.pem"] == boss.center.authority:
        entry = boss.center.clusters.get(decoded(own, "id"))
        return boss.center.hears(entry, uid) if entry and entry.get("mostRecentSensorId", {}).get("systemNamespaceId") != uid else None
    entry = ticket and not own and boss.center.registers(spec["clusterName"], decoded(ticket, "crs"), uid)
    if entry:
        cert = here.world.certificate("sensors-of-" + boss.name, entry)[1]
        here.make("v1", "Secret", "tls-cert-sensor", space, data=dict(encoded(cert_pem=cert.read_text(), id=entry), **{"ca.pem": boss.center.authority}))
    return None


# --- The service mesh between clusters -----------------------------------------------------------------------------------------------

MESH, CHECK = "istio-system", "service-mesh-check"


@rule("Pod", "servicemeshoperator3")
def proof(here, one):
    """One of the two pods with which `service-mesh-peers` tries the way. That of the client is ready when the way works."""
    about, space = one["metadata"], one["metadata"]["namespace"]
    if space != CHECK:
        return
    good = here.age(one) > 1 and (about["labels"]["role"] == "server" or any(
        way(here, about["labels"]["app"], secret) for secret in here.every("v1", "Secret", MESH)))
    here.tell(one, "Ready" if good else "Ready=False: containers with unready status", phase="Running", **{
        field: [{"name": each["name"], "ready": good} for each in one["spec"][part]] for field, part in (
            ("containerStatuses", "containers"), ("initContainerStatuses", "initContainers")) if one["spec"].get(part)})


def way(here, app, secret):
    """Whether a request comes through the gateway of the cluster behind a login, to the workload that has a rule for it there."""
    if labels(secret).get("istio/multiCluster") != "true":
        return False
    text = decoded(secret, secret["metadata"]["annotations"]["networking.istio.io/cluster"])
    there = answering(here, text)
    if not there or not there.takes(json.loads(text)["users"][0]["user"]["token"]):
        return False
    roots = [decoded(side.find("v1", "Secret", "cacerts", MESH), "ca.crt") for side in (here, there)]
    front = there.find("gateway.networking.k8s.io/v1", "Gateway", "east-west", MESH)
    server, allowed = there.find("v1", "Pod", app + "-server", CHECK), there.find("security.istio.io/v1", "AuthorizationPolicy", app, CHECK)
    runs = server and server.get("status", {}).get("phase") == "Running"
    return bool(roots[0] == roots[1] and front and front["status"].get("addresses") and allowed and runs)
