"""One OpenShift cluster: its API, its nodes, the operators that it installs, its workloads, and its router.

The API is that of the fakes of `kubevirt` and `argocd` in one, so it knows virtual machines and the owners of fields. What
controllers do later is in rules: a function per kind that gets one object, and makes or changes others. `products` has those
of the add-ons.
"""

import base64
import functools
import hashlib
import json
import pathlib
import secrets
import ssl
import threading
import time
import traceback
import uuid

import yaml

import box
from world import End, fake

kubevirt, argocd = fake("extensions/kubevirt", "fake_host"), fake("extensions/argocd", "fake_argocd")
# What a new cluster serves. `!` stands for a kind without namespaces.
KINDS = """
v1 Namespace! Node! ConfigMap Secret Service ServiceAccount Pod PersistentVolumeClaim PersistentVolume! LimitRange ResourceQuota Endpoints
apps/v1 Deployment StatefulSet DaemonSet
batch/v1 Job CronJob
networking.k8s.io/v1 NetworkPolicy Ingress IngressClass!
policy/v1 PodDisruptionBudget
storage.k8s.io/v1 StorageClass! CSIDriver! CSINode!
scheduling.k8s.io/v1 PriorityClass!
rbac.authorization.k8s.io/v1 ClusterRole! ClusterRoleBinding! Role RoleBinding
authorization.k8s.io/v1 SubjectAccessReview! SelfSubjectAccessReview!
apiextensions.k8s.io/v1 CustomResourceDefinition!
admissionregistration.k8s.io/v1 ValidatingWebhookConfiguration! ValidatingAdmissionPolicy! ValidatingAdmissionPolicyBinding!
config.openshift.io/v1 ClusterVersion! ClusterOperator! Network! Infrastructure! Ingress! Proxy!
operator.openshift.io/v1 Network! IngressController Console!
machineconfiguration.openshift.io/v1 KubeletConfig! MachineConfig! MachineConfigPool!
operators.coreos.com/v1alpha1 CatalogSource Subscription InstallPlan ClusterServiceVersion
operators.coreos.com/v1 OperatorGroup OLMConfig!
route.openshift.io/v1 Route
security.openshift.io/v1 SecurityContextConstraints!
quota.openshift.io/v1 ClusterResourceQuota!
console.openshift.io/v1 ConsolePlugin! ConsoleLink!
monitoring.coreos.com/v1 ServiceMonitor PrometheusRule
k8s.cni.cncf.io/v1 NetworkAttachmentDefinition
k8s.ovn.org/v1 ClusterUserDefinedNetwork! UserDefinedNetwork
gateway.networking.k8s.io/v1 GatewayClass! Gateway HTTPRoute
"""
NAMESPACES = ["default", "kube-system", "kube-public", "openshift", "openshift-config", "openshift-config-managed", "openshift-ingress",
              "openshift-ingress-operator", "openshift-marketplace", "openshift-monitoring", "openshift-operators"]
OPERATORS = ["authentication", "console", "etcd", "ingress", "kube-apiserver", "machine-config", "marketplace", "network", "storage"]
CATALOGS = ["certified-operators", "community-operators", "redhat-operators"]
OLM, CONFIG, OPERATOR = "operators.coreos.com/v1alpha1", "config.openshift.io/v1", "operator.openshift.io/v1"
ACCOUNT = "kubernetes.io/service-account-token"
RULES = {}  # by `<kind>.<group>`: for each rule the operator that must run, and the function
MARK = "node-role.kubernetes.io/"


def rule(kind, operator=None):
    """`rule("MetalLB.metallb.io", "metallb-operator")` over a function: it acts only while that operator runs."""
    def take(function):
        RULES.setdefault(kind, []).append((operator, function))
        return function
    return take


def plural(kind):
    name = kind.lower()
    if name in ("endpoints", "securitycontextconstraints"):
        return name
    if name == "networkattachmentdefinition":
        return "network-attachment-definitions"
    return name[:-1] + "ies" if name.endswith("y") and name[-2] not in "aeiou" else name + ("es" if name.endswith("s") else "s")


def served(text):
    """The kinds in a table such as `KINDS`, as the API lists them."""
    return {line.split()[0]: [(plural(kind.strip("!")), kind.strip("!"), not kind.endswith("!")) for kind in line.split()[1:]]
            for line in text.strip().splitlines()}


def group(one):
    return (one["kind"] + "." + one["apiVersion"].rpartition("/")[0]).rstrip(".")


def addresses(host, whole=False):
    """Those of one host of `agent-config.yaml`, also with the length of the network."""
    given = [one for interface in host["networkConfig"]["interfaces"] for one in interface.get("ipv4", {}).get("address", [])]
    return given if whole else [one["ip"] for one in given]


def now():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def decoded(secret, key):
    return base64.b64decode(secret["data"][key]).decode()


def newer(release):
    """The next one."""
    line, _, patch = release.rpartition(".")
    return "%s.%d" % (line, int(patch) + 1)


def encoded(**values):
    """The data of a Secret. `_` in a name stands for a dot."""
    return {name.replace("_", "."): base64.b64encode(str(value).encode()).decode() for name, value in values.items()}


class Cluster(kubevirt.Host, argocd.FakeCluster):
    """`members` are the machines by the name of their node. The first one starts the rest."""

    def __init__(self, world, files, content, members):
        self.world, self.members, self.keys, self.kinds, self.born = world, members, content, {}, {}
        self.config, self.agent = files["install-config.yaml"], files["agent-config.yaml"]
        self.name, self.release = self.config["metadata"]["name"], content["version"]
        self.domain = "%s.%s" % (self.name, self.config["baseDomain"])
        self.folder = box.WORLD / "clusters" / content["token"]
        self.folder.mkdir(parents=True)
        for name, text in {"server.key": content["server"][0], "server.crt": content["server"][1], "admin.crt": content["admin"]}.items():
            (self.folder / name).write_text(text)
        world.authorities[content["token"]] = self.folder / "server.key", self.folder / "server.crt"
        self.pair = world.certificate(content["token"], "api." + self.domain)
        super().__init__(self.folder, *self.pair)
        self.rights = lambda asked: self.may(self.reviews[-1]["user"], asked)
        self.server.stop()
        self.objects.clear()
        self.kinds = served(KINDS)
        held = self.config["platform"].get("baremetal", {"apiVIPs": [self.agent["rendezvousIP"]], "ingressVIPs": [self.agent["rendezvousIP"]]})
        self.api, self.ingress = held["apiVIPs"][0], held["ingressVIPs"][0]
        self.first = next(name for name, machine in members.items() if self.agent["rendezvousIP"] in machine.addresses)
        self.stage, self.up, self.on = "bootstrap", False, set()
        # What `products`, `virtual`, `fleet` and `git` keep here.
        self.operators, self.guests, self.agents, self.redis = set(), {}, {}, None
        self.silent, self.back, self.slow = set(), 0, 1  # catalogs that give no answer, and how many seconds an operator needs
        self.sites, self.gates = {}, {}  # what answers behind the router by host name, and at which more addresses the cluster answers
        self.front = ()  # the key and the certificate that its router shows
        self.shared = set()  # the names that its balancer also finds on another cluster
        self.programs = {}  # what `oc exec` finds in a pod: by namespace and start of the name, `answer(command, input)`
        self.birth(files)
        world.platforms[self.name] = self
        threading.Thread(target=self.live, daemon=True).start()

    # What a new cluster has.

    def birth(self, files):
        config, version = self.config, "%s.%s" % tuple(self.release.split(".")[:2])
        for name in NAMESPACES:
            self.make("v1", "Namespace", name)
        networks = config["networking"]
        self.make(CONFIG, "ClusterVersion", "version", spec={"clusterID": str(uuid.uuid4()), "channel": "stable-" + version})
        self.make(CONFIG, "Infrastructure", "cluster", spec={}, status={
            "infrastructureName": self.name + "-" + secrets.token_hex(3)[:5], "platform": "BareMetal", "apiServerURL": "https://api.%s:6443" % self.domain,
            "platformStatus": {"type": "BareMetal", "baremetal": {"apiServerInternalIPs": [self.api], "ingressIPs": [self.ingress]}}})
        self.make(CONFIG, "Network", "cluster", spec={}, status={
            "clusterNetwork": networks.get("clusterNetwork", [{"cidr": "10.128.0.0/14", "hostPrefix": 23}]),
            "serviceNetwork": networks.get("serviceNetwork", ["172.30.0.0/16"]), "networkType": "OVNKubernetes"})
        self.make(CONFIG, "Ingress", "cluster", spec={"domain": "apps." + self.domain})
        self.make(CONFIG, "Proxy", "cluster", spec={"trustedCA": {"name": "user-ca-bundle" if "additionalTrustBundle" in config else ""}})
        self.make("operators.coreos.com/v1", "OLMConfig", "cluster", spec={})
        self.make(OPERATOR, "IngressController", "default", "openshift-ingress-operator", spec={})
        if "additionalTrustBundle" in config:
            self.make("v1", "ConfigMap", "user-ca-bundle", "openshift-config", data={"ca-bundle.crt": config["additionalTrustBundle"]})
        # The names between the authorities are not always ASCII.
        self.make("v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed", data={"ca-bundle.crt": "\n".join((
            "# Főtanúsítvány", self.world.trust("internet"), config.get("additionalTrustBundle", "")))})
        self.make("v1", "Secret", "pull-secret", "openshift-config", type="kubernetes.io/dockerconfigjson",
                  data={".dockerconfigjson": base64.b64encode(config["pullSecret"].encode()).decode()})
        for name in CATALOGS:
            self.make(OLM, "CatalogSource", name, "openshift-marketplace", spec={
                "sourceType": "grpc", "image": "registry.redhat.io/redhat/%s:v%s" % (name, version)})
        for name, one in files.items():
            if name.startswith("openshift/"):
                one["metadata"].setdefault("labels", {})
                self.put(one)
        # The network operator fills in what the manifest leaves out.
        given = self.find(OPERATOR, "Network", "cluster") or {"spec": {}}
        given = given["spec"].get("defaultNetwork", {}).get("ovnKubernetesConfig", {})
        self.make(OPERATOR, "Network", "cluster", spec={"defaultNetwork": {"type": "OVNKubernetes", "ovnKubernetesConfig": {
            "mtu": 1400, "genevePort": 6081, **given, "gatewayConfig": {"ipv4": {}, "ipv6": {}, "routingViaHost": False, **given.get("gatewayConfig", {})}}}})

    def member(self, machine):
        """A machine starts from its disk, and is a node of this cluster."""
        machine.answer_at(*addresses(self.host(next(name for name, one in self.members.items() if one is machine))))
        machine.runs = self

    def host(self, name):
        return next(one for one in self.agent["hosts"] if one["hostname"] == name)

    # The API.

    def put(self, one, **metadata):
        """Beside what the client gives, an object has what the server and the first controllers add to it."""
        path = self.path(one)
        old, one = self.objects.get(path), super().put(one, **metadata)
        about = one["metadata"]
        if not old:
            about.update(uid=str(uuid.uuid4()), creationTimestamp=now(), generation=1)
            self.born[about["uid"]] = time.monotonic()
        else:
            same = all(old.get(part) == one.get(part) for part in ("spec", "data", "stringData"))
            about.update(creationTimestamp=old["metadata"]["creationTimestamp"], generation=old["metadata"]["generation"] + (not same))
        if one["kind"] == "Namespace":
            about.setdefault("labels", {})["kubernetes.io/metadata.name"] = about["name"]
            one.setdefault("spec", {})["finalizers"] = ["kubernetes"]
            one["status"] = {"phase": "Active"}
        if one["kind"] == "CustomResourceDefinition":
            for version in one["spec"]["versions"]:
                names = self.kinds.setdefault(one["spec"]["group"] + "/" + version["name"], [])
                entry = one["spec"]["names"]["plural"], one["spec"]["names"]["kind"], one["spec"]["scope"] == "Namespaced"
                names += [entry] if entry not in names else []
        return one

    def path(self, one):
        if one["apiVersion"] not in self.kinds or one["kind"] not in [kind for _, kind, _ in self.kinds[one["apiVersion"]]]:
            raise LookupError("%s does not serve the kind %s of %s" % (self.name, one["kind"], one["apiVersion"]))
        return super().path(one)

    def answer(self, handler, method, path, body):
        with self.world.lock:
            if not self.up:
                return None
            if not self.knows(handler):
                return self.status(401, "Unauthorized", "Unauthorized")
            return super().answer(handler, method, path, body)

    def knows(self, handler):
        """The administrator has a certificate, and everybody else a token of a service account."""
        return handler.connection.getpeercert() or self.takes((handler.headers.get("Authorization") or "").removeprefix("Bearer "))

    def takes(self, token):
        return any(one.get("type") == ACCOUNT and "token" in one.get("data", {}) and decoded(one, "token") == token for one in self.every("v1", "Secret"))

    def _answer(self, method, path, query, body, content):
        if path == "/readyz":
            return {"kind": "Status", "status": "Success"}
        if method == "POST" and path.endswith("/selfsubjectaccessreviews"):
            return dict(json.loads(body), status={"allowed": True})
        if method == "POST" and path.endswith("/subjectaccessreviews"):
            return argocd.FakeCluster._answer(self, method, path, query, body, content)
        if path.partition("/namespaces/")[2].count("/") > 1 and method in ("POST", "PATCH", "PUT"):
            space = path.partition("/namespaces/")[2].partition("/")[0]
            if not self.find("v1", "Namespace", space):
                return self.status(404, "NotFound", 'namespaces "%s" not found' % space)
        found = super()._answer(method, path, query, body, content)
        if method == "DELETE" and path.rpartition("/")[0] == "/api/v1/namespaces":
            self.empty(path.rpartition("/")[2])
        return found

    def may(self, user, asked):
        """Whether somebody made this account an administrator, or gave this right to the agent of a hub."""
        roles = "rbac.authorization.k8s.io/v1"
        if any(one["roleRef"]["name"] == "cluster-admin" and any(
                "system:serviceaccount:%s:%s" % (each.get("namespace"), each["name"]) == user for each in one.get("subjects", []))
                for one in self.every(roles, "ClusterRoleBinding")):
            return True
        given = [each for one in self.every(roles, "ClusterRole") if "open-cluster-management.io/aggregate-to-work" in (one["metadata"].get("labels") or {})
                 for each in one["rules"]]
        return user == "system:serviceaccount:open-cluster-management-agent:klusterlet-work-sa" and any(
            asked["group"] in each["apiGroups"] and asked["resource"] in each["resources"] and asked["verb"] in each["verbs"] for each in given)

    def empty(self, space):
        """A namespace goes, with all that is in it."""
        for path in [path for path in self.objects if path == "/api/v1/namespaces/" + space or "/namespaces/%s/" % space in path]:
            del self.objects[path]

    # What rules use.

    def writers(self):
        """The nodes that are on, without those that the storage blocks."""
        return [name for name in sorted(self.on) if not self.world.blocked.intersection(addresses(self.host(name)))]

    def age(self, one):
        """Seconds since the object was made."""
        return time.monotonic() - self.born.get(one["metadata"]["uid"], 0)

    def every(self, version, kind, namespace=None):
        return [one for one in list(self.objects.values()) if (one["apiVersion"], one["kind"]) == (version, kind)
                and namespace in (None, one["metadata"].get("namespace"))]

    def have(self, version, kind, name, namespace=None, **more):
        """An object that a controller makes when it is missing, and leaves alone when it is there."""
        return self.find(version, kind, name, namespace) or self.make(version, kind, name, namespace, **more)

    def site(self, name, answer, *pair):
        """The router leads this name to `answer(handler, method, path, body)`, with a certificate of its own or with that of all.
        A rule says so in every round. Else it ends, like a gate."""
        self.sites_now[name] = answer, pair

    def gate(self, address, port, answer, *pair):
        """The cluster answers at one more address, unless another cluster does it already."""
        if (address, port) in self.gates or (address, port) not in self.world.servers:
            self.gates_now[address, port] = answer, pair

    def tell(self, one, *conditions, **status):
        """A controller writes what it sees. A condition is a text such as `Available` or `Degraded=False`."""
        before = one.get("status") or {}
        known, told = {condition["type"]: condition for condition in before.get("conditions", [])}, []
        for text in conditions:
            name, _, value = text.partition("=")
            value, _, message = (value or "True").partition(": ")
            old = known.pop(name, {})
            changed = old.get("status") != value
            told.append({"type": name, "status": value, "reason": "AsExpected", "message": message, "observedGeneration": one["metadata"]["generation"],
                         "lastTransitionTime": now() if changed else old["lastTransitionTime"]})
        found = dict(before, **status, **{"conditions": told + list(known.values())} if conditions else {})
        if found != before:
            one["status"] = found
            self.count += 1
            one["metadata"]["resourceVersion"] = str(self.count)

    # What happens by itself.

    def live(self):
        while self.world.platforms.get(self.name) is self:
            time.sleep(0.5)
            with self.world.lock:
                try:
                    self.power()
                    if self.up:
                        self.work()
                except Exception:
                    self.world.wrong("the cluster %s: %s" % (self.name, traceback.format_exc()))

    def rest(self, seconds):
        """The API starts again, and needs so long."""
        self.back = time.monotonic() + seconds

    def power(self):
        """Which nodes are on, and with it whether the API and the router answer."""
        on = {name for name, machine in self.members.items() if machine.runs is self}
        masters = [one["hostname"] for one in self.agent["hosts"] if one["role"] == "master"]
        up = len(on.intersection(masters)) * 2 > len(masters) or self.stage == "bootstrap" and bool(self.members[self.first].addresses)
        up = up and time.monotonic() > self.back
        if up != self.up:
            self.up = up
            self.world.say("the API of %s %s" % (self.name, "answers" if up else "is gone"))
            box.address("add" if up else "del", self.api)
            if up:
                self.secure(self.world.listen(self.api, 6443, self.answer, *self.pair), self.folder / "admin.crt")
            else:
                self.world.close(self.api, 6443)
                self.open({})
        self.on = on
        for guest in self.guests.values():
            guest.settle()

    @staticmethod
    def secure(server, clients):
        context = server.socket.context
        context.verify_mode = ssl.CERT_OPTIONAL
        context.load_verify_locations(clients)

    def work(self):
        self.nodes()
        self.sites_now, self.gates_now = {}, {}
        self.operators = {one["spec"]["displayName"] for one in self.every(OLM, "ClusterServiceVersion") if one["status"].get("phase") == "Succeeded"}
        for path, one in list(self.objects.items()):
            for operator, function in RULES.get(group(one), []):
                one = self.objects.get(path)  # as the rules before left it
                if one and (not operator or operator in self.operators):
                    function(self, one)
        self.sites = self.sites_now
        self.open(self.gates_now)

    def open(self, gates):
        """Opens and closes what leads into the cluster, beside its API."""
        before, self.gates = self.gates, gates
        for address, port in set(before) - set(gates):
            self.world.close(address, port)
            if address not in [other for other, _ in gates]:
                box.address("del", address)
        for place, (answer, pair) in gates.items():
            if place not in before:
                box.address("add", place[0])
                server = self.world.listen(*place, answer, *pair)
                if pair:
                    server.socket.context.sni_callback = functools.partial(self.show, place)
            if pair:
                self.world.servers[place].cert = pair[1]

    def show(self, place, connection, name, _):
        """The certificate of the route, or that of the router, which can change."""
        there, _, pair = self.behind(name)
        pair = pair or (self.gates[place][1] if there is self else there.front)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(pair[1], pair[0])
        connection.context = context

    def behind(self, name):
        """The cluster that has a name, what answers there, and with which certificate of its own."""
        others = [one for one in list(self.world.platforms.values()) if one.up] if name in self.shared else []
        return next(((one, *one.sites[name]) for one in [self, *others] if name in one.sites), (self, None, ()))

    def route(self, handler, method, path, body):
        """The router finds a server by its name."""
        _, answer, _ = self.behind(handler.headers.get("Host", "").partition(":")[0])
        return answer(handler, method, path, body) if answer else (503, {}, b"<h1>Application is not available</h1>")

    def pair_of(self, secret):
        """The files of the key and the certificate in a Secret. Other content has other files, so nobody reads one while it changes."""
        name = hashlib.sha256(decoded(secret, "tls.crt").encode()).hexdigest()[:16]
        files = [self.folder / (name + end) for end in (".key", ".crt")]
        for file, part in zip(files, ("tls.key", "tls.crt")):
            if not file.exists():
                file.write_text(decoded(secret, part))
        return files

    def take(self, *request):
        """The service that takes the content of a volume."""
        with self.world.lock:
            return self.upload(*request)

    def nodes(self):
        """The nodes, and how far the install is."""
        compute = sum(pool["replicas"] for pool in self.config["compute"])
        for name, machine in self.members.items():
            role = self.host(name)["role"]
            roles = {MARK + "master": "", MARK + "control-plane": ""} if role == "master" else {MARK + "worker": ""}
            if name in self.on and not self.find("v1", "Node", name):
                self.make("v1", "Node", name, labels={"kubernetes.io/hostname": name, **roles, **({} if compute else {MARK + "worker": ""})}, spec={}, status={
                    "allocatable": {"cpu": "16", "memory": "64Gi"}, "nodeInfo": {"kubeletVersion": "v1.35.2"},
                    "addresses": [{"type": "InternalIP", "address": addresses(self.host(name))[0]}, {"type": "Hostname", "address": name}]})
            node = self.find("v1", "Node", name)
            if node:
                self.tell(node, "Ready" if name in self.on else "Ready=Unknown: Kubelet stopped posting node status.")
        version, all_there = self.find(CONFIG, "ClusterVersion", "version"), len(self.on) == len(self.members)
        if self.stage == "bootstrap" and self.age(version) > 3:
            self.have("v1", "ConfigMap", "bootstrap", "kube-system", data={"status": "complete"})
            if self.on and self.first not in self.on:
                self.stage = "install"  # now only the masters themselves hold the API
        if self.stage == "install" and all_there:
            self.stage, self.done = "done", time.monotonic()
        done = self.stage == "done" and time.monotonic() - self.done > 2
        if done:  # the real one needs an hour for an update
            self.release = version["spec"].get("desiredUpdate", {}).get("version", self.release)
        for name in OPERATORS:
            one = self.have(CONFIG, "ClusterOperator", name, spec={})
            self.tell(one, "Available" if done else "Available=False: it starts", "Progressing=False" if done else "Progressing", "Degraded=False")
        self.tell(version, "Available" if done else "Available=False", "Progressing=False: Cluster version is " + self.release if done else
                  "Progressing=True: Working towards " + self.release, "Failing=False",
                  history=[{"state": "Completed" if done else "Partial", "version": self.release, "image": self.keys["release"]}])


# --- What only a node or a pod answers ---------------------------------------------------------------------------------------------

def led(world, kubeconfig):
    """The cluster that a kubeconfig leads to, when it answers. Else what the client says."""
    server = yaml.safe_load(kubeconfig)["clusters"][0]["cluster"]
    for one in world.platforms.values():
        if server["server"] == "https://api.%s:6443" % one.domain and one.up:
            if base64.b64decode(server["certificate-authority-data"]).decode() != one.keys["server"][1]:
                raise End(1, err="error: tls: failed to verify certificate: x509: certificate signed by unknown authority")
            return one
    raise End(1, err="Unable to connect to the server: dial tcp: connect: no route to host")


def behind(world, words):
    """The one of the kubeconfig in a command."""
    given = [word.partition("=")[2] or words[place + 1] for place, word in enumerate(words) if word.startswith("--kubeconfig")]
    return led(world, pathlib.Path(given[0]).read_text())


def debug(world, *words):
    """`oc debug node/NAME -- chroot /host COMMAND`."""
    one, name = behind(world, words), next(word for word in words if word.startswith("node/")).partition("/")[2]
    command = words[words.index("--") + 3:]
    if name not in one.on:
        raise End(1, err='Error from server (NotFound): nodes "%s" not found' % name)
    if command[0] == "shutdown":
        machine, life = one.members[name], one.members[name].life
        world.soon(int(command[2]) * 60 - 10, lambda: life.is_set() or machine.shut_down())  # another end of its power ends the plan too
    elif command[0] != "true":
        world.wrong("nobody knows `%s` on a node" % " ".join(command))


def execute(world, *words):
    """`oc exec -i --namespace NAMESPACE POD -- COMMAND`."""
    one, options, command = behind(world, words), words[:words.index("--")], words[words.index("--") + 1:]
    space = next(options[place + 1] for place, word in enumerate(options) if word in ("-n", "--namespace"))
    for (where, start), answer in one.programs.items():
        if where == space and any(word.startswith(start) for word in options):
            return answer(command, world.given() if {"-i", "--stdin"} & set(options) else "")
    raise End(1, err='Error from server (NotFound): pods "%s" not found' % options[-1])
