"""What the operators of the add-ons do: the kinds that each one brings, and a rule for each object that somebody waits for."""

import copy
import ipaddress
import re
import secrets
import uuid

import box
import cluster
from cluster import ACCOUNT, OLM, decoded, encoded, rule, served

CRD = "apiextensions.k8s.io/v1"
# By package, in the form of `cluster.KINDS`.
PACKAGES = {
    "metallb-operator": "metallb.io/v1beta1 MetalLB IPAddressPool L2Advertisement",
    "kubernetes-nmstate-operator": """
        nmstate.io/v1 NMState! NodeNetworkConfigurationPolicy!
        nmstate.io/v1beta1 NodeNetworkConfigurationEnactment!""",
    "openshift-gitops-operator": """
        argoproj.io/v1alpha1 Application AppProject ApplicationSet
        argoproj.io/v1beta1 ArgoCD
        pipelines.openshift.io/v1alpha1 GitopsService!""",
    "openshift-cert-manager-operator": """
        operator.openshift.io/v1alpha1 CertManager!
        cert-manager.io/v1 Certificate CertificateRequest Issuer ClusterIssuer!""",
    "rhacs-operator": "platform.stackrox.io/v1alpha1 Central SecuredCluster",
    "servicemeshoperator3": """
        sailoperator.io/v1 Istio! IstioCNI! IstioRevision! ZTunnel!
        security.istio.io/v1 PeerAuthentication AuthorizationPolicy
        networking.istio.io/v1 DestinationRule Gateway VirtualService""",
}
STARTS = {}  # by package, what an operator makes as soon as it runs
BRINGS = {}  # by package, the other one that it needs, in the same version


def starts(package):
    def take(function):
        STARTS[package] = function
        return function
    return take


def definitions(table):
    """The definition of each kind in a table."""
    for version, kinds in served(table).items():
        group, _, short = version.partition("/")
        for name, kind, namespaced in kinds:
            yield {"apiVersion": CRD, "kind": "CustomResourceDefinition", "metadata": {"name": name + "." + group}, "spec": {
                "group": group, "names": {"plural": name, "singular": kind.lower(), "kind": kind, "listKind": kind + "List"},
                "scope": "Namespaced" if namespaced else "Cluster", "versions": [{"name": short, "served": True, "storage": True}]}}


def serve(here, table):
    for one in definitions(table):
        here.have(CRD, one["kind"], one["metadata"]["name"], spec=one["spec"])


# --- The manager of operators ------------------------------------------------------------------------------------------------------

@rule("Subscription.operators.coreos.com")
def subscription(here, one):
    """It asks every catalog, and then makes a plan that somebody has to approve."""
    spec, space = one["spec"], one["metadata"]["namespace"]
    if here.age(one) < 1 or "installPlanRef" in one.get("status", {}):
        return
    catalogs = {catalog["metadata"]["name"] for catalog in here.every(OLM, "CatalogSource", spec["sourceNamespace"])}
    silent = sorted(catalogs & here.silent)
    if silent or spec["source"] not in catalogs:
        here.tell(one, "ResolutionFailed=True: failed to populate resolver cache from source %s/openshift-marketplace: error using catalogsource"
                  " openshift-marketplace/%s: no answer" % (((silent or [spec["source"]])[0],) * 2))
        return
    if spec["name"] not in PACKAGES:
        here.world.wrong("nobody knows the operator `%s`" % spec["name"])
        PACKAGES[spec["name"]] = ""
    names, other = [spec["startingCSV"]], BRINGS.get(spec["name"])
    if other:
        names.append(other + names[0].removeprefix(spec["name"]))
    plan = here.make(OLM, "InstallPlan", "install-" + secrets.token_hex(3)[:5], space, owner=one, spec={
        "approval": spec.get("installPlanApproval", "Automatic"), "approved": spec.get("installPlanApproval") != "Manual",
        "clusterServiceVersionNames": names}, status={"phase": "RequiresApproval", "bundleLookups": [
            {"identifier": name, "catalogSourceRef": {"name": spec["source"], "namespace": spec["sourceNamespace"]}} for name in names]})
    here.tell(one, "ResolutionFailed=False", "InstallPlanPending", state="UpgradePending", currentCSV=spec["startingCSV"], installPlanRef={
        "apiVersion": OLM, "kind": "InstallPlan", "name": plan["metadata"]["name"], "namespace": space, "uid": plan["metadata"]["uid"]})


@rule("InstallPlan.operators.coreos.com")
def install_plan(here, one):
    if not one["spec"]["approved"] or one["status"]["phase"] == "Complete":
        return
    space, owner = one["metadata"]["namespace"], one["metadata"]["ownerReferences"][0]["name"]
    order = here.find(OLM, "Subscription", owner, space)
    if not order:
        return
    spec = order["spec"]
    for package, name in zip((spec["name"], BRINGS.get(spec["name"])), one["spec"]["clusterServiceVersionNames"]):
        if package != spec["name"]:  # what it needs gets a Subscription too
            order = here.make(OLM, "Subscription", "-".join((package, spec["channel"], spec["source"], spec["sourceNamespace"])), space,
                              spec=dict(spec, name=package, startingCSV=name), status=order["status"])
        serve(here, PACKAGES[package])
        here.have(OLM, "ClusterServiceVersion", name, space, labels={"operators.coreos.com/%s.%s" % (package, space): ""}, spec={"displayName": package},
                  status={"phase": "Installing", "message": "installing: waiting for deployment to become ready"})
        here.tell(order, "ResolutionFailed=False", "InstallPlanPending=False", state="AtLatestKnown", installedCSV=name)
    here.tell(one, phase="Complete")


@rule("ClusterServiceVersion.operators.coreos.com")
def service_version(here, one):
    if here.age(one) > here.slow:
        here.tell(one, phase="Succeeded", message="install strategy completed with no errors")
        STARTS.get(one["spec"]["displayName"], lambda *_: None)(here, one)


# --- What runs in pods ---------------------------------------------------------------------------------------------------------------

def wanted(node):
    """The Secrets and ConfigMaps that a pod names, each with the keys that it wants."""
    if isinstance(node, list):
        for one in node:
            yield from wanted(one)
    elif isinstance(node, dict):
        for field, kind in (("secret", "Secret"), ("secretRef", "Secret"), ("secretKeyRef", "Secret"), ("configMap", "ConfigMap"),
                            ("configMapRef", "ConfigMap"), ("configMapKeyRef", "ConfigMap")):
            one = node.get(field)
            if isinstance(one, dict) and not one.get("optional") and (one.get("name") or one.get("secretName")):
                yield kind, one.get("name") or one["secretName"], [one["key"]] if "key" in one else [item["key"] for item in one.get("items", [])]
        for one in node.values():
            yield from wanted(one)


def missing(here, one):
    """Why the pods of a workload do not start."""
    space, template = one["metadata"]["namespace"], one["spec"]["template"]["spec"]
    for kind, name, keys in wanted(template):
        found = here.find("v1", kind, name, space)
        if not found:
            return '%s "%s" not found' % (kind.lower(), name)
        for key in keys:
            if key not in found.get("data", {}):
                return "references non-existent %s key: %s" % (kind.lower(), key)
    claims = ["%s-%s-0" % (claim["metadata"]["name"], one["metadata"]["name"]) for claim in one["spec"].get("volumeClaimTemplates", [])]
    claims += [volume["persistentVolumeClaim"]["claimName"] for volume in template.get("volumes", []) if "persistentVolumeClaim" in volume]
    return next((why for _, why in (mount(here, name, space) for name in claims) if why), "")


@rule("Deployment.apps")
@rule("StatefulSet.apps")
@rule("DaemonSet.apps")
def workload(here, one):
    space, name = one["metadata"]["namespace"], one["metadata"]["name"]
    for claim in one["spec"].get("volumeClaimTemplates", []):
        here.have("v1", "PersistentVolumeClaim", "%s-%s-0" % (claim["metadata"]["name"], name), space, spec=claim["spec"])
    why, count = missing(here, one), one["spec"].get("replicas", 1)
    if why or here.age(one) < 1:
        here.tell(one, "Available=False: " + why, replicas=count, readyReplicas=0)
    else:
        here.tell(one, "Available", replicas=count, readyReplicas=count, updatedReplicas=count, availableReplicas=count, currentRevision=name + "-1",
                  observedGeneration=one["metadata"]["generation"], updateRevision=name + "-1", numberAvailable=len(here.on),
                  desiredNumberScheduled=len(here.on))


@rule("Secret")
def account_token(here, one):
    """The cluster makes the login of a service account. Without the account, it takes the Secret away."""
    if one.get("type") != ACCOUNT:
        return
    space = one["metadata"]["namespace"]
    if not here.find("v1", "ServiceAccount", one["metadata"]["annotations"]["kubernetes.io/service-account.name"], space):
        here.drop(one)
    elif "token" not in one.get("data", {}):
        here.put(dict(one, data=encoded(token="account-" + secrets.token_hex(16), ca_crt=here.keys["server"][1], namespace=space)))


# --- Volumes -------------------------------------------------------------------------------------------------------------------------

class Volume:
    """One in the storage: its files, what a stand-in knows of them, and the cluster whose pods had it last."""

    def __init__(self, handle):
        self.folder, self.content, self.user = box.WORLD / "volumes" / handle, None, None


@rule("PersistentVolumeClaim")
def claim(here, one):
    """It gets the volume that waits for it, or a new one of its class."""
    if one.get("status", {}).get("phase") == "Bound":
        return
    about, spec = {part: one["metadata"][part] for part in ("namespace", "name")}, one["spec"]
    kind = here.find("storage.k8s.io/v1", "StorageClass", spec.get("storageClassName") or "")
    volume = next((each for each in here.every("v1", "PersistentVolume") if about.items() <= each["spec"]["claimRef"].items()
                   and "uid" not in each["spec"]["claimRef"]), None)
    if not volume and kind:
        volume = here.make("v1", "PersistentVolume", "pvc-" + one["metadata"]["uid"], spec={
            "accessModes": spec.get("accessModes", []), "capacity": spec.get("resources", {}).get("requests", {}), "storageClassName": spec["storageClassName"],
            "persistentVolumeReclaimPolicy": kind["reclaimPolicy"], "claimRef": about, "csi": {
                "driver": kind["provisioner"], "volumeHandle": str(uuid.uuid4())}})
    if volume:
        volume["spec"]["claimRef"]["uid"], spec["volumeName"] = one["metadata"]["uid"], volume["metadata"]["name"]
        here.tell(volume, phase="Bound")
    here.tell(one, phase="Bound" if volume else "Pending")


@rule("PersistentVolume")
def volume_alone(here, one):
    """When its claim is gone, its policy says what comes."""
    owner = one["spec"]["claimRef"]
    found = here.find("v1", "PersistentVolumeClaim", owner["name"], owner["namespace"])
    if "uid" not in owner or found and found["metadata"]["uid"] == owner["uid"]:
        return
    if one["spec"]["persistentVolumeReclaimPolicy"] == "Retain":
        return here.tell(one, phase="Released")
    here.world.volumes.pop(one["spec"]["csi"]["volumeHandle"], None)
    here.drop(one)


def mount(here, claim, space):
    """The volume that a pod gets for a claim, or why the pod waits. Pods of two clusters on one volume destroy it."""
    found = here.find("v1", "PersistentVolumeClaim", claim, space)
    if not found or found.get("status", {}).get("phase") != "Bound":
        return None, "pod has unbound immediate PersistentVolumeClaims: " + claim
    handle = here.find("v1", "PersistentVolume", found["spec"]["volumeName"])["spec"]["csi"]["volumeHandle"]
    if here.on and not here.writers():
        return None, "MountVolume.MountDevice failed for volume %s: rbd: map failed: (108) Cannot send after transport endpoint shutdown" % handle
    volume = here.world.volumes.setdefault(handle, Volume(handle))
    other = volume.user
    if other not in (None, here) and other.up and any(
            each["spec"]["csi"]["volumeHandle"] == handle and each["status"].get("phase") == "Bound" for each in other.every("v1", "PersistentVolume")):
        here.world.wrong("pods of %s and of %s have the volume of %s at the same time" % (other.name, here.name, claim))
    volume.user = here
    return volume, ""


# --- The network -------------------------------------------------------------------------------------------------------------------

@rule("MetalLB.metallb.io", "metallb-operator")
def metallb(here, one):
    here.tell(one, "Available", "Progressing=False", "Degraded=False")


@rule("Service", "metallb-operator")
def service(here, one):
    """MetalLB gives an address of a pool, when an advertisement tells it to the network."""
    labels, notes = one["metadata"].get("labels") or {}, one["metadata"].get("annotations") or {}
    if one["spec"].get("type") != "LoadBalancer" or one.get("status", {}).get("loadBalancer", {}).get("ingress"):
        return
    used = {entry["ip"] for other in here.every("v1", "Service") for entry in other.get("status", {}).get("loadBalancer", {}).get("ingress", [])}
    told = {name for each in here.every("metallb.io/v1beta1", "L2Advertisement") for name in each["spec"]["ipAddressPools"]}
    for pool in here.every("metallb.io/v1beta1", "IPAddressPool"):
        chosen, selectors = notes.get("metallb.io/address-pool"), pool["spec"].get("serviceAllocation", {}).get("serviceSelectors", [])
        fits = chosen == pool["metadata"]["name"] or not chosen and pool["spec"].get("autoAssign", True)
        if fits and pool["metadata"]["name"] in told and (not selectors or any(each["matchLabels"].items() <= labels.items() for each in selectors)):
            for address in addresses(pool["spec"]["addresses"]):
                if address not in used:
                    return here.tell(one, loadBalancer={"ingress": [{"ip": address, "ipMode": "VIP"}]})


def addresses(ranges):
    for text in ranges:
        first, _, last = text.partition("-")
        whole = ipaddress.ip_network(first, False)
        low, high = (ipaddress.ip_address(first), ipaddress.ip_address(last)) if last else (whole[0], whole[-1])
        for number in range(int(low), int(high) + 1):
            yield str(ipaddress.ip_address(number))


ROUTER = "openshift-ingress"


@rule("IngressController.operator.openshift.io")
def ingress_controller(here, one):
    """The router of the platform, and one of its own for each other controller. Its pods have the certificate that the controller names."""
    name, spec = one["metadata"]["name"], one["spec"]
    if name == "default":
        key, cert = here.world.certificate("ingress-" + here.name, "*.apps." + here.domain)
        here.have("v1", "Secret", "router-certs-default", ROUTER, data=encoded(
            tls_key=key.read_text(), tls_crt=cert.read_text() + here.world.trust("ingress-" + here.name)))
        if here.stage == "done" and here.front:
            here.gate(here.ingress, 443, here.route, *here.front)
    certificate = spec.get("defaultCertificate", {}).get("name", "router-certs-" + name)
    secret = here.find("v1", "Secret", certificate, ROUTER)
    if not secret:
        return here.tell(one, "Admitted", "Available=False: secret %s not found" % certificate)
    pods = {"spec": {"volumes": [{"name": "default-certificate", "secret": {"secretName": certificate}}]}}
    router = here.have("apps/v1", "Deployment", "router-" + name, ROUTER, spec={"replicas": spec.get("replicas", 2), "template": pods})
    if router["spec"]["template"] != pods:
        router = here.put(dict(router, spec=dict(router["spec"], template=pods)))
    if name == "default":
        return platform_router(here, one, router, secret)
    front = here.have("v1", "Service", "router-" + name, ROUTER, spec={"type": "LoadBalancer", "ports": [{"port": 443}]}, labels={
        "ingresscontroller.operator.openshift.io/owning-ingresscontroller": name})
    given = front.get("status", {}).get("loadBalancer", {}).get("ingress")
    here.tell(one, "Admitted", "LoadBalancerReady" if given else "LoadBalancerReady=False: The LoadBalancer service is pending",
              "Available" if given else "Available=False: One or more status conditions indicate unavailable: LoadBalancerReady=False")
    if given:
        here.gate(given[0]["ip"], 443, here.route, *here.pair_of(secret))


def platform_router(here, one, router, secret):
    """The one that every cluster has. The file of its certificate is the trust for the ingress, at once and for everybody."""
    here.tell(one, "Admitted", "Available", "Degraded=False", domain="apps." + here.domain)
    trust = {"ca-bundle.crt": decoded(secret, "tls.crt")}
    told = here.have("v1", "ConfigMap", "default-ingress-cert", "openshift-config-managed", data=trust)
    if told["data"] != trust:
        here.put(dict(told, data=trust))
    if router.get("status", {}).get("observedGeneration") == router["metadata"]["generation"]:
        here.front = here.pair_of(secret)


@rule("StatefulSet.apps")
def balancer(here, one):
    """The first balancer that is ready holds the shared address, also for the other cluster. It leads each of its names to the cluster that has it."""
    space = one["metadata"]["namespace"]
    if space == "global-load-balancer" and one.get("status", {}).get("readyReplicas"):
        join = one["spec"]["template"]["spec"]["initContainers"][0]
        address = next(variable["value"] for variable in join["env"] if variable["name"] == "ADDRESS")
        here.gate(address, 80, lambda *_: (301, {"Location": "https://%s/" % address}, b""))
        here.shared = set(re.findall(r"ssl_sni -i (\S+) }", here.find("v1", "ConfigMap", "balancer", space)["data"]["haproxy.cfg"]))
        here.gate(address, 443, here.route, *here.front)


@rule("NMState.nmstate.io", "kubernetes-nmstate-operator")
def nmstate(here, one):
    here.have("apps/v1", "Deployment", "nmstate-webhook", "openshift-nmstate", spec={"replicas": 2, "template": {"spec": {}}})
    here.tell(one, "Available", "Progressing=False", "Degraded=False")


@rule("NodeNetworkConfigurationPolicy.nmstate.io", "kubernetes-nmstate-operator")
def node_policy(here, one):
    one["metadata"].setdefault("annotations", {}).setdefault("nmstate.io/webhook-mutating-timestamp", "1798594800000000000")
    for node in here.every("v1", "Node"):
        result = here.have("nmstate.io/v1beta1", "NodeNetworkConfigurationEnactment", "%s.%s" % (node["metadata"]["name"], one["metadata"]["name"]), owner=one)
        here.tell(result, "Available", "Failing=False", policyGeneration=one["metadata"]["generation"])
    here.tell(one, "Available", "Degraded=False", lastUnavailableNodeCountUpdate=cluster.now())


@rule("ClusterUserDefinedNetwork.k8s.ovn.org")
def user_network(here, one):
    """An attachment in each namespace with the labels, and later in each new one."""
    labels = one["spec"]["namespaceSelector"]["matchLabels"]
    for space in here.every("v1", "Namespace"):
        if labels.items() <= (space["metadata"].get("labels") or {}).items():
            here.have("k8s.cni.cncf.io/v1", "NetworkAttachmentDefinition", one["metadata"]["name"], space["metadata"]["name"], owner=one, spec={"config": "{}"})
    here.tell(one, "NetworkCreated")


# --- Argo CD -------------------------------------------------------------------------------------------------------------------------

ARGO = "openshift-gitops"


@starts("openshift-gitops-operator")
def gitops_operator(here, _):
    """It makes its instance itself, with much more in it than anybody asked for."""
    service = here.have("pipelines.openshift.io/v1alpha1", "GitopsService", "cluster", spec={})
    here.have("v1", "Namespace", ARGO)
    here.have("argoproj.io/v1beta1", "ArgoCD", ARGO, ARGO, owner=service, spec={
        "applicationSet": {"resources": {"limits": {"cpu": "2", "memory": "1Gi"}}, "webhookServer": {"ingress": {"enabled": False}}},
        "controller": {"processors": {}, "sharding": {}}, "grafana": {"enabled": False}, "ha": {"enabled": False}, "monitoring": {"enabled": False},
        "rbac": {"defaultPolicy": "", "policy": "g, system:cluster-admins, role:admin\ng, cluster-admins, role:admin\n", "scopes": "[groups]"},
        "redis": {}, "repo": {}, "server": {"autoscale": {"enabled": False}, "route": {"enabled": True}},
        "sso": {"provider": "dex", "dex": {"openShiftOAuth": True}},
        "resourceExclusions": "- apiGroups:\n  - tekton.dev\n  clusters:\n  - '*'\n  kinds:\n  - TaskRun\n  - PipelineRun\n"})


@rule("ArgoCD.argoproj.io", "openshift-gitops-operator")
def argocd(here, one):
    name, space = one["metadata"]["name"], one["metadata"]["namespace"]
    for what in ("argocd-cm", "argocd-rbac-cm", "argocd-tls-certs-cm"):
        here.have("v1", "ConfigMap", what, space, owner=one, data={})
    here.have("argoproj.io/v1alpha1", "AppProject", "default", space, spec={
        "sourceRepos": ["*"], "destinations": [{"namespace": "*", "server": "*"}], "clusterResourceWhitelist": [{"group": "*", "kind": "*"}]})
    here.have("v1", "ServiceAccount", name + "-argocd-application-controller", space, owner=one)
    here.have("apps/v1", "StatefulSet", name + "-application-controller", space, owner=one, labels={"app.kubernetes.io/component": "application-controller"},
              spec={"replicas": 1, "template": {"spec": {"serviceAccountName": name + "-argocd-application-controller"}}})
    for part in ("repo-server", "server", "redis", "applicationset-controller", "dex-server"):
        here.have("apps/v1", "Deployment", "%s-%s" % (name, part), space, owner=one, labels={"app.kubernetes.io/component": part},
                  spec={"replicas": 1, "template": {"spec": {}}})
    ready = here.age(one) > 3
    here.tell(one, phase="Available" if ready else "Pending", server="Running" if ready else "Pending", applicationController="Running", repo="Running")


# --- Certificates --------------------------------------------------------------------------------------------------------------------

@starts("openshift-cert-manager-operator")
def cert_manager(here, _):
    here.have("operator.openshift.io/v1alpha1", "CertManager", "cluster", spec={"managementState": "Managed"})
    here.have("v1", "Namespace", "cert-manager")
    for name in ("cert-manager", "cert-manager-cainjector", "cert-manager-webhook"):
        here.have("apps/v1", "Deployment", name, "cert-manager", spec={"replicas": 1, "template": {"spec": {}}})


@rule("Issuer.cert-manager.io", "openshift-cert-manager-operator")
def issuer(here, one):
    here.tell(one, "Ready")


@rule("Certificate.cert-manager.io", "openshift-cert-manager-operator")
def certificate(here, one):
    spec, space = one["spec"], one["metadata"]["namespace"]
    names = spec.get("dnsNames") or [spec["commonName"]]
    key, cert = here.world.certificate("ingress-" + here.name, *names)
    here.have("v1", "Secret", spec["secretName"], space, type="kubernetes.io/tls",
              data=encoded(tls_key=key.read_text(), tls_crt=cert.read_text(), ca_crt=cert.read_text()))
    here.tell(one, "Ready")


# --- The service mesh --------------------------------------------------------------------------------------------------------------

@rule("Istio.sailoperator.io", "servicemeshoperator3")
def istio(here, one):
    space = one["spec"]["namespace"]
    here.have("gateway.networking.k8s.io/v1", "GatewayClass", "istio-east-west", spec={"controllerName": "istio.io/unmanaged-gateway"})
    authority = here.find("v1", "Secret", "cacerts", space)
    if not authority:
        return here.tell(one, "Ready=False: secret cacerts not found")
    here.have("v1", "ServiceAccount", "istio-reader-service-account", space)
    here.have("apps/v1", "Deployment", "istiod", space, spec={"replicas": 1, "template": {"spec": {}}})
    here.tell(one, "Ready", "Reconciled", state="Healthy", activeRevisionName="default")


@rule("IstioCNI.sailoperator.io", "servicemeshoperator3")
@rule("ZTunnel.sailoperator.io", "servicemeshoperator3")
def istio_part(here, one):
    here.have("apps/v1", "DaemonSet", "istio-cni-node" if one["kind"] == "IstioCNI" else "ztunnel", one["spec"]["namespace"],
              owner=one, spec={"template": {"spec": {}}})
    here.tell(one, "Ready", "Reconciled", state="Healthy")


@rule("Gateway.gateway.networking.k8s.io", "servicemeshoperator3")
def gateway(here, one):
    name, space, spec = one["metadata"]["name"], one["metadata"]["namespace"], one["spec"]
    labels = {"gateway.networking.k8s.io/gateway-name": name}
    here.have("apps/v1", "Deployment", name, space, owner=one, labels=labels, spec={"replicas": 2, "template": {"spec": {
        "containers": [{"name": "istio-proxy", "image": "registry.redhat.io/openshift-service-mesh/istio-proxyv2-rhel9:1.27.3"}]}}})
    front = here.have("v1", "Service", name, space, owner=one, labels=labels, annotations=copy.deepcopy(spec.get("infrastructure", {}).get("annotations", {})),
                      spec={"type": "LoadBalancer", "ports": [{"port": each["port"]} for each in spec["listeners"]]})
    given = front.get("status", {}).get("loadBalancer", {}).get("ingress", [])
    here.tell(one, "Accepted", "Programmed" if given else "Programmed=False: address pending",
              addresses=[{"type": "IPAddress", "value": each["ip"]} for each in given])
