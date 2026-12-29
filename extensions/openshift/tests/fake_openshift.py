"""The API of the cluster that the input of `platform_input` describes, complete unless a test changes it."""

import copy

from fake_api import Api
from platform_input import MARK, VERSION

CONFIG, OPERATOR, MACHINES = "config.openshift.io/v1", "operator.openshift.io/v1", "machineconfiguration.openshift.io/v1"
OLM = "operators.coreos.com/v1"
KINDS = {"v1": [("nodes", "Node", False)],
         CONFIG: [("clusterversions", "ClusterVersion", False), ("clusteroperators", "ClusterOperator", False),
                  ("networks", "Network", False),
                  ("infrastructures", "Infrastructure", False), ("ingresses", "Ingress", False)],
         OPERATOR: [("networks", "Network", False)], MACHINES: [("kubeletconfigs", "KubeletConfig", False)],
         OLM: [("olmconfigs", "OLMConfig", False)]}
ID = "11111111-2222-4333-8444-555555555555"
READY = [{"type": "Ready", "status": "True"}]


class OpenShift(Api):
    knows_aggregation = True  # whether its release can turn off the rights on the objects of operators

    def __init__(self, folder, key, cert, names):
        super().__init__(folder, key, cert, copy.deepcopy(KINDS))
        self.make(OLM, "OLMConfig", "cluster")
        self.make(CONFIG, "ClusterVersion", "version", spec={"clusterID": ID, "channel": "stable-4.22"},
                  status={
            "history": [{"state": "Completed", "version": VERSION}],
            "conditions": [{"type": "Available", "status": "True"},
                           {"type": "Progressing", "status": "False", "message": "Cluster version is "
                            + VERSION}]})
        for name in names:
            self.make("v1", "Node", name, labels={"node-role.kubernetes.io/master": "",
                                                  "node-role.kubernetes.io/control-plane": "",
                                                  "node-role.kubernetes.io/worker": ""},
                                                  status={"conditions": READY})
        for name in ("etcd", "ingress"):
            self.make(CONFIG, "ClusterOperator", name, status={"conditions": [
                {"type": "Available", "status": "True"}, {"type": "Degraded", "status": "False"}]})
        self.make("v1", "Namespace", "kube-system")
        self.make("v1", "ConfigMap", "bootwright-owner", "kube-system", data={"owner": MARK})
        self.make(CONFIG, "Infrastructure", "cluster", status={"platformStatus": {"baremetal": {
            "apiServerInternalIPs": ["203.0.113.100"], "ingressIPs": ["203.0.113.101"]}}})
        self.make(CONFIG, "Network", "cluster",
                  status={"clusterNetwork": [{"cidr": "198.18.0.0/17", "hostPrefix": 23}],
                          "serviceNetwork": ["198.19.0.0/20"]})
        self.make(CONFIG, "Ingress", "cluster", spec={"domain": "apps.east.clusters.example.com"})
        self.make(OPERATOR, "Network", "cluster", spec={"defaultNetwork": {"ovnKubernetesConfig": {
            "mtu": 1400, "genevePort": 6081, "gatewayConfig": {"routingViaHost": True,
                "ipForwarding": "Global", "ipv4": {}}}}})
        for role in ("master", "worker"):
            self.make(MACHINES, "KubeletConfig", "bootwright-kubelet-" + role,
                      spec={"autoSizingReserved": True, "machineConfigPoolSelector": {
                "matchLabels": {"pools.operator.machineconfiguration.openshift.io/" + role: ""}}})

    def make(self, version, kind, name, namespace=None, labels=None, **fields):
        metadata = {"name": name, "labels": labels or {}}
        if namespace:
            metadata["namespace"] = namespace
        return self.put(dict({"apiVersion": version, "kind": kind, "metadata": metadata}, **fields))

    def put(self, one, **metadata):
        """An API server drops a field that the definition of the kind does not have."""
        if one["kind"] == "OLMConfig" and not self.knows_aggregation:
            one.get("spec", {}).get("features", {}).pop("roleAggregation", None)
        return super().put(one, **metadata)

    @property
    def aggregation(self):
        """What the cluster says about the rights on the objects of operators."""
        return self.find(OLM, "OLMConfig", "cluster").get("spec", {}).get("features", {}).get("roleAggregation")

    @property
    def version(self):
        return self.find(CONFIG, "ClusterVersion", "version")
