"""Metro-DR: the orchestrator of Data Foundation makes two clusters a pair, and Ramen judges it. No workload is protected yet."""

import storage
from cluster import OLM, decoded, encoded, rule
from fleet import BACKED, GONE, HUB, WORK, labels, member
from products import BRINGS, PACKAGES, starts

ORCHESTRATOR, RAMEN, ON_MEMBERS, SPACE = "odf-multicluster-orchestrator", "odr-hub-operator", "odr-cluster-operator", "openshift-operators"
DR, NODES = "ramendr.openshift.io/v1alpha1", "csiaddons.openshift.io/v1alpha1"
BRINGS[ORCHESTRATOR] = RAMEN
PACKAGES.update({
    ORCHESTRATOR: "multicluster.odf.openshift.io/v1alpha1 MirrorPeer!",
    RAMEN: DR + " DRCluster! DRPolicy! DRPlacementControl",
    ON_MEMBERS: DR + " DRClusterConfig! VolumeReplicationGroup"})
PROFILES, LOGIN = "ramen-hub-operator-config", "login-of-the-object-store"


@starts(RAMEN)
def settings(here, _):
    """Where the object store of each member is."""
    here.have("v1", "ConfigMap", PROFILES, SPACE, labels={BACKED: "ramen"}, data={})


@rule("MirrorPeer.multicluster.odf.openshift.io", ORCHESTRATOR)
def mirror_peer(here, one):
    """The agent of each member brings the login of the object store there. With both, there is a `DRCluster` for each member."""
    names = [each["clusterName"] for each in one["spec"]["items"]]
    logins = [here.find("v1", "Secret", LOGIN, name) for name in names]
    if one["metadata"].get("deletionTimestamp"):
        used = any(set(names) == set(each["spec"]["drClusters"]) for each in here.every(DR, "DRPolicy"))
        if used or not all(member(here, name) for name in names):  # each agent has something to take away first
            return here.tell(one, phase="Deleting", message="Deletion failed" if used else "")
        for login in filter(None, logins):
            here.drop(login)
        here.drop(one)
        return here.collect(one)
    mark(one, "resource")
    for name in names:
        give(here, name)
    if not all(here.find(HUB, "ManagedCluster", name) for name in names):
        return here.tell(one, phase="Failed", message="Validation failed")
    if any(name in here.agents and not member(here, name) for name in names):
        return here.tell(one, phase="Configuring", message="Configuration failed")
    for name, login in zip(names, logins):
        if not login:
            return here.tell(one, phase="Configuring")
        known, place = here.find("v1", "ConfigMap", PROFILES, SPACE), {name: decoded(login, "s3CompatibleEndpoint")}
        if not place.items() <= known["data"].items():
            here.put(dict(known, data=dict(known["data"], **place)))
        made = here.have(DR, "DRCluster", name, spec={"s3ProfileName": name})
        made["metadata"]["ownerReferences"] = [{"apiVersion": one["apiVersion"], "kind": one["kind"], **{
            part: one["metadata"][part] for part in ("name", "uid")}}]
    return here.tell(one, phase="Ready", message="Setup is completed")


def mark(one, value):
    """It goes only after some work, and it is in every backup of the hub."""
    one["metadata"]["finalizers"] = [GONE]
    one["metadata"].setdefault("labels", {})[BACKED] = value


def give(here, name):
    """What the agent on a member does, when there is an object store."""
    there = member(here, name)
    store = there and there.find("route.openshift.io/v1", "Route", "s3", storage.SPACE)
    if store:
        login = encoded(s3CompatibleEndpoint="https://" + store["spec"]["host"], AWS_ACCESS_KEY_ID=store["metadata"]["uid"])
        known = here.have("v1", "Secret", LOGIN, name, labels={BACKED: ""}, data=login)
        if known["data"] != login:
            here.put(dict(known, data=login))


@rule("DRCluster.ramendr.openshift.io", RAMEN)
def dr_cluster(here, one):
    """Ramen brings its operator to the member, and looks at the object store and the addresses of the fence there."""
    name, spec = one["metadata"]["name"], one["spec"]
    place = here.find("v1", "Namespace", name)
    work = place and here.find(WORK, "ManifestWork", "ramen-dr-cluster", name)
    if one["metadata"].get("deletionTimestamp"):
        if work:
            work["metadata"]["deletionTimestamp"] = one["metadata"]["deletionTimestamp"]
        elif not spec.get("clusterFence"):  # else it looks for the other member, and only the policy names that one
            here.drop(one)
        return
    mark(one, "ramen")
    if place and not work:
        bring(here, name)
    why, new = judge(here, one, name) if place else ('namespaces "%s" not found' % name, [])
    told = ["Fenced=False: Cluster Clean", "Clean=True: Cluster Clean", "Validated=False: " + why if why else "Validated=True: Validated the cluster"]
    if "cidrs" in spec and (new or not why):  # without any address, it says nothing about them
        told.append("CIDRsValidated=False: detected CIDRs not configured: " + ", ".join(new) if new else "CIDRsValidated")
    here.tell(one, *told, phase="Available")


def bring(here, name):
    """The operator on the member comes from the catalog that has the name of the one here."""
    own = here.find(OLM, "Subscription", ORCHESTRATOR, SPACE)["spec"]
    spec = dict(own, name=ON_MEMBERS, startingCSV=own["startingCSV"].replace(ORCHESTRATOR, ON_MEMBERS), installPlanApproval="Automatic")
    here.make(WORK, "ManifestWork", "ramen-dr-cluster", name, spec={"workload": {"manifests": [
        {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "openshift-dr-system"}},
        {"apiVersion": OLM, "kind": "Subscription", "metadata": {"name": "ramen-dr-cluster-subscription", "namespace": "openshift-dr-system"}, "spec": spec}]}})


def judge(here, one, name):
    """Why a member is no good yet, and which of its addresses the fence lacks."""
    there, profile = member(here, name), one["spec"]["s3ProfileName"]
    host = here.find("v1", "ConfigMap", PROFILES, SPACE)["data"].get(profile, "").removeprefix("https://")
    trust = here.find("v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed")["data"]["ca-bundle.crt"]
    if not host:
        return "%s: failed to get profile" % profile, []
    if not here.world.trusts(trust, here.world.place(host), 443):
        return "%s: bucket does not exist or is not accessible: send request failed" % profile, []
    if not there or ON_MEMBERS not in there.operators:
        return "the cluster operator is not ready", []
    used = {cidr for each in there.every(NODES, "CSIAddonsNode") for client in each["status"]["networkFenceClientStatus"]
            for details in client["ClientDetails"] for cidr in details["cidrs"]}
    new = sorted(used.difference(one["spec"]["cidrs"])) if "cidrs" in one["spec"] else []
    return "CIDRs validation failed" if new else "", new


@rule("DRPolicy.ramendr.openshift.io", RAMEN)
def dr_policy(here, one):
    """It is valid with one good member. Which storage classes both have on the same storage comes only while both talk."""
    names = one["spec"]["drClusters"]
    if one["metadata"].get("deletionTimestamp"):
        if not any(each["spec"]["drPolicyRef"]["name"] == one["metadata"]["name"] for each in here.every(DR, "DRPlacementControl")):
            here.drop(one)
        return
    mark(one, "ramen")
    found, there = [here.find(DR, "DRCluster", name) for name in names], [member(here, name) for name in names]
    good = [each for each in filter(None, found) if any(
        (told["type"], told["status"]) == ("Validated", "True") for told in each.get("status", {}).get("conditions", []))]
    if not all(found) or not good:
        here.tell(one, "Validated=False: " + ("none of the DRClusters are validated" if all(found) else "failed to find DRClusters specified in policy"))
        return
    here.tell(one, "Validated=True: drpolicy validated")
    if all(there):
        first, second = ({labels(each)[storage.STORED]: each["metadata"]["name"] for each in cluster.every("storage.k8s.io/v1", "StorageClass")
                          if storage.STORED in labels(each)} for cluster in there)
        ids = [here.find(HUB, "ManagedCluster", name)["status"]["clusterClaims"][0]["value"] for name in names]
        here.tell(one, sync={"peerClasses": [
            {"storageClassName": first[same], "storageID": [same], "clusterIDs": ids} for same in sorted(set(first) & set(second))]})
