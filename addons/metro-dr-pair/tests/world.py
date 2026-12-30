"""Two hubs and two members as they are when a pair works, in the words of the vendor. The tests take parts of it away."""

import copy
import json
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parents[2] / "extensions/openshift/tests")]  # the first one for `programs`
import fake_api  # noqa: E402
from support import Server, certificate  # noqa: E402,F401

from bootwright import testing  # noqa: E402
from bootwright.testing import FakeCall, program  # noqa: E402

check, prove = (program(HERE.parent / "programs" / name) for name in ("check-members.py", "prove-pair.py"))
pair = prove.pair
UNIT = "AddonBinding/production-pair on ClusterGroup/hubs"
NAMES = ["east", "west"]
GROUPS = {"ClusterGroup/hubs": {"spec": {"clusterRefs": ["hub-a", "hub-b"], "primaryRef": "hub-a"}},
          "ClusterGroup/production": {"spec": {"clusterRefs": NAMES, "primaryRef": "east"}}}
RAMEN = "ramendr.openshift.io/v1alpha1"
HUB = {"multicluster.odf.openshift.io/v1alpha1": [("mirrorpeers", "MirrorPeer", False)],
       RAMEN: [("drclusters", "DRCluster", False), ("drpolicies", "DRPolicy", False), ("drplacementcontrols", "DRPlacementControl", True)],
       "apps.open-cluster-management.io/v1beta1": [("gitopsclusters", "GitOpsCluster", True)],
       "cluster.open-cluster-management.io/v1": [("managedclusters", "ManagedCluster", False)]}
CSI = "csiaddons.openshift.io/v1alpha1"
MEMBER = {CSI: [("csiaddonsnodes", "CSIAddonsNode", True)],
          "operator.open-cluster-management.io/v1": [("klusterlets", "Klusterlet", False)],
          "storage.k8s.io/v1": [("csinodes", "CSINode", False)],
          "route.openshift.io/v1": [("routes", "Route", True)],
          "authorization.k8s.io/v1": [("subjectaccessreviews", "SubjectAccessReview", False)]}
ADDRESSES = {"east": ["192.0.2.11/32", "192.0.2.12/32"], "west": ["198.51.100.11/32", "198.51.100.12/32"]}
MONITORS = "a=192.0.2.101:3300,b=198.51.100.101:3300,c=[2001:db8::3]:3300"


def true(*kinds):
    return [{"type": kind, "status": "True", "observedGeneration": 3} for kind in kinds]


def thing(version, kind, name, space=None, status=None, **more):
    metadata = {"name": name, "generation": 3, **({"namespace": space} if space else {})}
    return {"apiVersion": version, "kind": kind, "metadata": metadata, **({"status": status} if status else {}), **more}


def on_the_hub():
    clusters = [thing(RAMEN, "DRCluster", name, spec={"s3ProfileName": "s3profile-%s" % name, "cidrs": list(ADDRESSES[name])},
                      status={"phase": "Available", "conditions": true("Clean", "Validated", "CIDRsValidated")}) for name in NAMES]
    known = [thing("cluster.open-cluster-management.io/v1", "ManagedCluster", name, status={"clusterClaims": [
        {"name": "id.k8s.io", "value": "id-of-" + name}, {"name": "platform", "value": "Other"}]}) for name in [*NAMES, "local-cluster"]]
    return [*clusters, *known,
            thing("multicluster.odf.openshift.io/v1alpha1", "MirrorPeer", "metro-dr", spec={}, status={"phase": "Ready"}),
            thing("apps.open-cluster-management.io/v1beta1", "GitOpsCluster", "metro-dr", "openshift-gitops", spec={}, status={"phase": "successful"}),
            thing(RAMEN, "DRPolicy", "metro-dr", spec={"drClusters": NAMES}, status={"conditions": true("Validated"), "sync": {"peerClasses": [
                {"storageClassName": "of-one", "clusterIDs": ["id-of-east"]},
                {"storageClassName": "ocs-external-storagecluster-ceph-rbd", "clusterIDs": ["id-of-west", "id-of-east"]}]}})]


def on_a_member(name, host="store.example.test"):
    nodes = [thing("storage.k8s.io/v1", "CSINode", "%s-%d" % (name, number), spec={"drivers": [
        {"name": "other.example.test", "nodeID": "x"}, {"name": pair.DRIVER, "nodeID": "%s-%d" % (name, number)}]}) for number in (1, 2)]
    drivers = [thing(CSI, "CSIAddonsNode", node["metadata"]["name"] + "-" + kind, "openshift-storage", status=status, spec={"driver": {
        "name": pair.DRIVER, "nodeID": node["metadata"]["name"]}}) for node, address in zip(nodes, ADDRESSES[name]) for kind, status in [
            ("nodeplugin", {"networkFenceClientStatus": [{"networkFenceClassName": "rbd", "ClientDetails": [{"id": "x", "cidrs": [address]}]}]}),
            ("provisioner", {"state": "Connected"})]]
    return [*nodes, *drivers, thing("storage.k8s.io/v1", "CSINode", "without-storage", spec={"drivers": None}),
            thing("operator.open-cluster-management.io/v1", "Klusterlet", "klusterlet", spec={
                "workConfiguration": {"appliedManifestWorkEvictionGracePeriod": "24h0m0s"}}),
            thing("v1", "ConfigMap", pair.MONITORS, "openshift-storage", data={"data": MONITORS}),
            thing("route.openshift.io/v1", "Route", "s3", "openshift-storage", spec={"host": host})]


def answers(*denied):
    """What the member says to each question. The verbs in `denied` are refused."""
    return [dict(one, metadata={}, status={"allowed": one["spec"]["resourceAttributes"]["verb"] not in denied}) for one in pair.REVIEWS["items"]]


class Api(fake_api.Api):
    """`denied` has the verbs that the agent of the hub may not use there, `asked` the questions, and `writes` each change.
    A `silent` one gives no answer."""

    def __init__(self, folder, kinds, objects):
        super().__init__(folder, *certificate(folder), copy.deepcopy(kinds))
        self.denied, self.silent, self.asked, self.writes = [], False, [], []
        for one in objects:
            self.put(one)

    def takes(self, argv):
        return super().takes(argv) and argv[1] == "--kubeconfig=" + self.kubeconfig

    def path(self, one):
        return super().path(one) if one["kind"] not in ("List", "SubjectAccessReview") else "/apis/authorization.k8s.io/v1/subjectaccessreviews/"

    def answer(self, handler, method, path, body):
        return None if self.silent else super().answer(handler, method, path, body)

    def _answer(self, method, path, query, body, content):
        if method == "POST" and path.endswith("/subjectaccessreviews"):
            given = json.loads(body)
            given = given.get("items", [given])  # the stand-in sends them together, and gets what the real client prints
            self.asked += [one["spec"] for one in given]
            said = [dict(one, status={"allowed": one["spec"]["resourceAttributes"]["verb"] not in self.denied}) for one in given]
            return 201, {"Content-Type": "application/json"}, "\n".join(map(json.dumps, said)).encode()
        if method != "GET":
            self.writes.append((path.rpartition("/")[2], json.loads(body)))
        return super()._answer(method, path, query, body, content)


def inputs(login, logins, **values):
    return {"target": "ClusterGroup/hubs", "values": dict({"members": NAMES}, **values), "objects": {"pair": "ClusterGroup/production"},
            "cluster": {"kubeconfig": login("hub-a")}, "clusters": {"KubernetesCluster/" + name: {"kubeconfig": login(name)} for name in logins}}


def call(operation, apis, limit=0, client=fake_api.STAND_IN, **values):
    return FakeCall(operation, UNIT, inputs=inputs(lambda name: apis[name].kubeconfig, apis, **values), limit=limit, objects=copy.deepcopy(GROUPS),
                    tools={"kubectl": client})


def book(function, apis):
    """The pages of a step. A person has every cluster: a page never leaves out a lost one."""
    logins = {name: {"kubeconfig": pathlib.Path(api.kubeconfig).read_text()} for name, api in apis.items()}
    made = testing.Runbook()
    for operation in ("program", "read"):
        made.ask(function, operation, UNIT, secrets=logins, objects=copy.deepcopy(GROUPS),
                 inputs=inputs(lambda name: "${%s_FILE}" % name.upper().replace("-", "_"), apis))
    return made
