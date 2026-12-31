"""A hub, the two members of a group and their object stores, and what the controllers there do, in the words of the vendors.

The controllers work as the real ones did in a lab (Ramen 4.22, Open Cluster Management 2.11, Argo CD 3.3), also where that loses
data: the end of a root deletes its content, and a claim that goes while its member is the primary one takes the copies with it.
Each of them looks once before each look of the program, and does one step.
"""

import copy
import json
import pathlib
import re
import sys
import tempfile
import threading
import unittest
import urllib.parse
from unittest import mock

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parents[2] / "extensions/openshift/tests")]  # the first one for `programs`
import fake_api  # noqa: E402
from support import Server, certificate  # noqa: E402

from bootwright import kube, run, testing, wait  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, program  # noqa: E402

protect = program(HERE.parent / "programs/protect-group.py")
protection = protect.protection
from programs.protection import ARGO, CASCADE, PLACED, RAMEN, SPACE, TRACKING, WORK, field  # noqa: E402

UNIT, GROUP, DATA = "AddonBinding/production-placement on ClusterGroup/hubs", "production", "shop"
NAMES = ["east", "west"]
GROUPS = {"ClusterGroup/hubs": {"spec": {"clusterRefs": ["hub-a", "hub-b"], "primaryRef": "hub-a"}},
          "ClusterGroup/production": {"spec": {"clusterRefs": NAMES, "primaryRef": "east"}}}
MARK = "0123456789abcdef/ClusterGroup/production"
OCM, JOINED = "cluster.open-cluster-management.io/v1beta1", "cluster.open-cluster-management.io/v1"
HUB = {RAMEN: [("drplacementcontrols", "DRPlacementControl", True), ("drpolicies", "DRPolicy", False), ("drclusters", "DRCluster", False)],
       ARGO: [("applications", "Application", True), ("applicationsets", "ApplicationSet", True), ("appprojects", "AppProject", True)],
       OCM: [("placements", "Placement", True), ("placementdecisions", "PlacementDecision", True)], WORK: [("manifestworks", "ManifestWork", True)],
       JOINED: [("managedclusters", "ManagedCluster", False)]}
MEMBER = {RAMEN: [("volumereplicationgroups", "VolumeReplicationGroup", True)],
          ARGO: [("applications", "Application", True), ("appprojects", "AppProject", True)],
          "v1": [("persistentvolumeclaims", "PersistentVolumeClaim", True), ("persistentvolumes", "PersistentVolume", False), ("services", "Service", True)],
          "apps/v1": [("deployments", "Deployment", True), ("statefulsets", "StatefulSet", True)]}
# What the workloads of the group have in Git, by application.
CONTENT = {"shop": [("apps/v1", "Deployment", "web"), ("v1", "PersistentVolumeClaim", "data"), ("v1", "Service", "web")],
           "cache": [("apps/v1", "StatefulSet", "cache")]}
CLAIMS = {"data": {}, "data-cache-0": {"ownerReferences": [{"apiVersion": "apps/v1", "kind": "StatefulSet", "name": "cache", "uid": "uid-cache"}]}}
CHART = yaml.safe_load((HERE / "render.yaml").read_text())[0]["objects"]


def merge(one, wanted):
    """A merge patch: `None` takes a field away."""
    if not isinstance(wanted, dict):
        return wanted
    found = dict(one if isinstance(one, dict) else {})
    for name, value in wanted.items():
        if value is None:
            found.pop(name, None)
        else:
            found[name] = merge(found.get(name), value)
    return found


class Cut(BaseException):
    """The program ends here, as when somebody kills it."""


def thing(version, kind, name, space=None, **more):
    metadata = dict({"name": name, "generation": 1}, **({"namespace": space} if space else {}), **more.pop("metadata", {}))
    return {"apiVersion": version, "kind": kind, "metadata": metadata, **more}


class Api(fake_api.Api):
    """`silent` gives no answer. `writes` has each change that the program made, not those of the controllers: the operations of a
    patch, or what a deletion does with the dependents."""

    def __init__(self, world, name, kinds):
        folder = world.folder()
        super().__init__(folder, *certificate(folder), copy.deepcopy(kinds))
        self.world, self.name, self.silent, self.writes = world, name, False, []

    def takes(self, argv):
        return super().takes(argv) and argv[1] == "--kubeconfig=" + self.kubeconfig

    def answer(self, handler, method, path, body):
        with self.world.lock:
            return None if self.silent else super().answer(handler, method, path, body)

    def _answer(self, method, path, query, body, content):
        if method == "GET":
            if path.endswith("/drplacementcontrols/" + GROUP):  # each look begins with it
                self.world.turn()
            return super()._answer(method, path, query, body, content)
        self.world.count += 1
        if self.world.cut == (self.world.count, "before"):
            raise Cut()
        if method == "DELETE":
            self.world.too_early(path)
        before = copy.deepcopy(self.objects.get(path)) or {}
        found = super()._answer(method, path, query, body, content)
        now = self.objects.get(path)
        if now and method == "PATCH":
            now["metadata"]["generation"] = before["metadata"].get("generation", 1) + (now.get("spec") != before.get("spec"))
        if not isinstance(found, tuple):  # else it was refused
            said = json.loads(body)
            self.writes.append((path.rpartition("/")[2], method, [one for one in said if one["op"] != "test"] if method == "PATCH" else said["propagationPolicy"]))
        if self.world.cut == (self.world.count, "after"):
            raise Cut()
        return found

    def all(self, version, kind, space=None):
        return [one for one in list(self.objects.values()) if (one["apiVersion"], one["kind"]) == (version, kind)
                and space in (None, one["metadata"].get("namespace"))]

    def change(self, found, wanted):
        """What a controller writes. An object that is the same already stays as it is."""
        new = merge(found, wanted)
        if new != found:
            new["metadata"]["generation"] = found["metadata"].get("generation", 1) + (new.get("spec") != found.get("spec"))
            self.put(new)
        return self.objects[self.path(found)]

    def ensure(self, one, **more):
        one, known = dict(one, **more), self.objects.get(self.path(one))
        return self.change(known, one) if known else self.put(merge({"metadata": {"generation": 1}}, one))


class Store:
    """The bucket of a member. It gives two names at a time."""

    def __init__(self, world, name):
        self.name, self.keys, self.status = name, set(), 200
        key, self.cert = certificate(world.folder())
        self.server = Server(self.answer, key, self.cert)

    def answer(self, handler, method, path, _):
        where, _, query = path.partition("?")
        query = dict(urllib.parse.parse_qsl(query))
        login = re.match("AWS4-HMAC-SHA256 Credential=(.*?)/", handler.headers.get("authorization", ""))
        if self.status != 200 or method != "GET" or where != "/bucket-" + self.name or not login or login[1] != "key-of-" + self.name:
            return self.status if self.status != 200 else 403, {}, b"<Error><Code>AccessDenied</Code></Error>"
        left = sorted(key for key in self.keys if key.startswith(query["prefix"]) and key > query.get("marker", ""))
        listed = "".join("<Contents><Key>%s</Key></Contents>" % key for key in left[:2])
        return 200, {}, ("<ListBucketResult><IsTruncated>%s</IsTruncated>%s</ListBucketResult>" % (str(len(left) > 2).lower(), listed)).encode()


class World:
    """At the start, the workloads run on `east`, and nothing protects them. No engine reads Git yet."""

    def __init__(self, case, folder):
        self.folder, self.lock = folder, threading.RLock()
        self.stores = {name: Store(self, name) for name in NAMES}
        self.apis = {"hub-a": Api(self, "hub-a", HUB), **{name: Api(self, name, MEMBER) for name in NAMES}}
        self.hub = self.apis["hub-a"]
        for one in [*self.stores.values(), *self.apis.values()]:
            case.addCleanup(one.server.stop)
        for api in self.apis.values():
            self._patch(case, api.client())
        real = run.command

        def local(argv, input=None, **more):
            if argv[0] == fake_api.STAND_IN and "--local" in argv:
                return run.Result(0, json.dumps(yaml.safe_load(input)), "")
            return real(argv, input=input, **more)

        self._patch(case, mock.patch.object(run, "command", local))
        self.reset()

    def reset(self):
        self.count, self.cut, self.still = 0, None, False  # with `still`, no controller works
        self.slow, self.clock = (), 0  # the controllers that work only in each fifth turn
        self.early = []  # what the program deleted before its time
        self.git = {name: True for name in CONTENT}  # each engine file, and whether it has the finalizer
        self.reads = set()  # the members whose engine has its login
        self.gone = []  # volumes that nobody can bring back
        self.late = False  # whether one writing of a work is still on its way when the label goes
        for api in self.apis.values():
            api.objects, api.silent, api.writes = {}, False, []
        for store in self.stores.values():
            store.keys, store.status = set(), 200
        self._pair()
        self.workloads("east")

    @staticmethod
    def _patch(case, patch):
        patch.start()
        case.addCleanup(patch.stop)

    def _pair(self):
        profiles = [{"s3ProfileName": "s3profile-%s-ocs" % name, "s3Bucket": "bucket-" + name, "s3Region": "noobaa", "s3CompatibleEndpoint": store.server.url,
                     "s3SecretRef": {"name": "secret-" + name}} for name, store in self.stores.items()]
        settings = {"apiVersion": "ramendr.openshift.io/v1alpha1", "kind": "RamenConfig", "ramenControllerType": "dr-hub", "s3StoreProfiles": profiles}
        trust = "# Főtanúsítvány\n" + "".join("\n# %s\n%s" % (name, pathlib.Path(one.cert).read_text()) for name, one in self.stores.items())
        for one in [*(thing(JOINED, "ManagedCluster", name, status={"conditions": [
                        {"type": kind, "status": "True", "message": "of " + kind} for kind in ("ManagedClusterJoined", "ManagedClusterConditionAvailable")]})
                      for name in NAMES),
                    thing(RAMEN, "DRPolicy", "metro-dr", spec={"drClusters": NAMES}),
                    *(thing(RAMEN, "DRCluster", name, spec={"s3ProfileName": "s3profile-%s-ocs" % name}) for name in NAMES),
                    thing("v1", "ConfigMap", "ramen-hub-operator-config", "openshift-operators", data={"ramen_manager_config.yaml": yaml.safe_dump(settings)}),
                    thing("v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed", data={"ca-bundle.crt": trust}),
                    *(thing("v1", "Secret", "secret-" + name, "openshift-operators", data={
                        "AWS_ACCESS_KEY_ID": base64(b"key-of-" + name.encode()), "AWS_SECRET_ACCESS_KEY": base64(b"example")}) for name in NAMES)]:
            self.hub.put(one)

    def workloads(self, name):
        """What `apply` brings to the primary before the group is placed."""
        for content in CONTENT.values():
            for version, kind, one in content:
                if kind != "PersistentVolumeClaim":
                    self.apis[name].put(thing(version, kind, one, DATA))
        for claim, metadata in CLAIMS.items():
            self.claim(name, claim, "pvc-of-" + claim, metadata=metadata)

    def claim(self, name, claim, volume, space=DATA, **more):
        self.apis[name].put(thing("v1", "PersistentVolumeClaim", claim, space, spec={"volumeName": volume}, **more))
        if not self.volume(name, volume):
            self.apis[name].put(thing("v1", "PersistentVolume", volume, spec={"persistentVolumeReclaimPolicy": "Delete"}))

    def ran_before(self, name="east"):
        """The group was built before anything placed it: the engine wrote the root, and its files have the finalizer since."""
        self.reads.add(name)
        self.apis[name].put(thing(ARGO, "Application", "root-production-" + name, SPACE, spec=copy.deepcopy(self.part("ApplicationSet")["spec"]["template"]["spec"]),
                                  metadata={"labels": {kube.OWNER: kube.owner(MARK)}}))
        self.apis[name].put(dict(copy.deepcopy(self.part("AppProject")), metadata={
            "name": "root-production", "namespace": SPACE, "labels": {kube.OWNER: kube.owner(MARK)}}))
        self.engines()

    # --- What the tests ask ---

    @staticmethod
    def part(kind):
        return next(one for one in CHART if one["kind"] == kind)

    def control(self):
        return self.hub.find(RAMEN, "DRPlacementControl", GROUP, SPACE)

    def says(self):
        return {name: field(self.control(), "spec", name) for name in protection.HOME if field(self.control(), "spec", name)}

    def guard(self, name):
        return self.apis[name].find(RAMEN, "VolumeReplicationGroup", GROUP, DATA)

    def root(self, name):
        return self.apis[name].find(ARGO, "Application", "root-production-" + name, SPACE)

    def children(self, name):
        return {one["metadata"]["name"]: one for one in self.apis[name].all(ARGO, "Application", SPACE) if "production" not in one["metadata"]["name"]}

    def volume(self, name, volume):
        return self.apis[name].find("v1", "PersistentVolume", volume)

    def policies(self, name="east"):
        return {one["metadata"]["name"]: one["spec"]["persistentVolumeReclaimPolicy"] for one in self.apis[name].all("v1", "PersistentVolume")}

    def works(self, name="east"):
        return [one for one in self.hub.all(WORK, "ManifestWork", name) if PLACED in one["metadata"].get("annotations", {})]

    def runs(self, name="east"):
        """Each object of the workloads and the engine with its UID. The same answer later means: nothing was made anew."""
        found = [*self.apis[name].all("v1", "PersistentVolumeClaim"), *self.apis[name].all("apps/v1", "Deployment"),
                 *self.apis[name].all("apps/v1", "StatefulSet"), *self.apis[name].all(ARGO, "Application")]
        return {"%s/%s" % (one["kind"], one["metadata"]["name"]): one["metadata"]["uid"] for one in found}

    def writes(self):
        return [(name, *one) for name, api in sorted(self.apis.items()) for one in api.writes]

    def turns(self, number=12):
        """The controllers work on while nobody looks."""
        for _ in range(number):
            self.turn()

    # --- What the add-on and the engine do ---

    def apply(self):
        """The step `placement`: a server-side apply of the chart. It waits until an old object is gone."""
        for one in CHART:
            while field(self.hub.objects.get(self.hub.path(one)), "metadata", "deletionTimestamp"):
                self.turn()
            self.hub.ensure(copy.deepcopy(one))

    def clear(self):
        """What the core deletes after the program: the objects of the step, the last one first."""
        for one in reversed(CHART):
            if self.hub.objects.get(self.hub.path(one)):
                self.delete("hub-a", one)
                self.turns(2)

    def delete(self, name, one):
        api = self.apis[name]
        live = api.objects.get(api.path(one))
        if live and live["metadata"].get("finalizers"):
            live["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
        elif live:
            api.drop(one)

    def hand_over(self, name="east"):
        """The engine of a member gets its login, reads Git, and takes the content over."""
        self.reads.add(name)
        self.turns(3)

    # --- The controllers ---

    def turn(self):
        with self.lock:
            self.clock += 1
            for look in (self.sets, self.pull, self.agents, self.operator, self.guards, self.engines):
                if not self.still and (look.__name__ not in self.slow or self.clock % 5 == 0):
                    look()

    def too_early(self, path):
        """The root would keep the finalizer for ever, or the hub would bring it back, or take it away."""
        held = [one["metadata"]["name"] for one in self.hub.all(ARGO, "Application") if protect.PULL in one["metadata"].get("labels", {})]
        if "/manifestworks/" in path and (held or CASCADE in json.dumps([self.root(name) for name in NAMES] + self.works())):
            self.early.append("the work of the root")
        if "/drplacementcontrols/" in path and (held or self.works()):
            self.early.append("the protection")

    def sets(self):
        """The ApplicationSet makes an application on the hub for each member of the decision. Without a decision, it does nothing."""
        maker, decision = self.hub.find(ARGO, "ApplicationSet", GROUP, SPACE), self.hub.find(OCM, "PlacementDecision", GROUP + "-decision-1", SPACE)
        if decision and maker:
            wanted = [one["clusterName"] for one in decision["status"]["decisions"]]
            keeps = field(maker, "spec", "syncPolicy", "preserveResourcesOnDeletion")
            for name in wanted:
                text = json.dumps(maker["spec"]["template"]).replace("{{name}}", name).replace("{{server}}", "https://%s.example.test:6443" % name)
                one = json.loads(text)
                known = self.hub.find(ARGO, "Application", one["metadata"]["name"], SPACE) or {"metadata": {}}
                gone = {label: None for label in known["metadata"].get("labels", {}) if label not in one["metadata"].get("labels", {})}
                self.hub.ensure(dict(one, apiVersion=ARGO, kind="Application", metadata=dict(
                    one["metadata"], namespace=SPACE, finalizers=None if keeps else [CASCADE], labels=dict(one["metadata"].get("labels", {}), **gone),
                    ownerReferences=[{"kind": "ApplicationSet", "name": GROUP}])))
        else:
            wanted, keeps = NAMES if maker else [], False
        for one in self.hub.all(ARGO, "Application", SPACE):
            name = one["metadata"]["name"].rpartition("-")[2]
            if name not in wanted:
                self.hub.drop(one)
                for work in self.works(name) if not keeps else []:  # also when the application had no finalizer, some seconds later
                    self.delete("hub-a", work)

    def pull(self):
        """An application with the label goes to its member as a work. Each time, the whole work is written."""
        for one in self.hub.all(ARGO, "Application", SPACE):
            name, root = one["metadata"]["name"].rpartition("-")[2], one["metadata"]["name"]
            if protect.PULL in one["metadata"].get("labels", {}):
                self.last = name, root, [{"apiVersion": ARGO, "kind": "Application", "spec": dict(one["spec"], destination={
                    "server": "https://kubernetes.default.svc", "namespace": SPACE}), "metadata": {
                        "name": root, "namespace": SPACE, "finalizers": one["metadata"].get("finalizers"), "annotations": {PLACED: "%s/%s" % (SPACE, GROUP)}}},
                    self.hub.find(ARGO, "AppProject", "root-production", SPACE)]
                self.work(*self.last)
            elif self.late and not self.works(name):
                self.late = False
                self.work(*self.last)

    def work(self, name, root, manifests):
        one = thing(WORK, "ManifestWork", root + "-5f2c1", name, metadata={"finalizers": ["cluster.open-cluster-management.io/manifest-work-cleanup"], "annotations": {
            PLACED: "%s/%s" % (SPACE, GROUP), "apps.open-cluster-management.io/hub-application-name": root}})
        known = self.hub.objects.get(self.hub.path(one))
        if not known and "deletionTimestamp" in (self.control() or {"metadata": {}})["metadata"]:
            self.early.append("the protection, and then the hub brought the root back")
        if not known or not known["metadata"].get("deletionTimestamp"):
            self.hub.ensure(one, spec={"workload": {"manifests": copy.deepcopy(manifests)}, "deleteOption": None})

    def agents(self):
        """The agent of the hub on each member brings what its works name, and takes it away with them, unless they say `Orphan`."""
        for name in NAMES:
            api = self.apis[name]
            for work in self.works(name):
                application, project = work["spec"]["workload"]["manifests"]
                if api.silent:
                    continue
                if work["metadata"].get("deletionTimestamp"):
                    if field(work, "spec", "deleteOption", "propagationPolicy") == "Orphan":
                        for one in (application, project):
                            live = api.objects.get(api.path(one))
                            if live:
                                api.change(live, {"metadata": {"ownerReferences": None}})
                    else:  # the project stays there, and nobody takes it away
                        self.end_of_a_root(name, application["metadata"]["name"])
                    self.hub.drop(work)
                    continue
                for one in (application, project):
                    metadata = {part: value for part, value in one["metadata"].items() if part in ("name", "namespace", "annotations")}
                    api.ensure({"apiVersion": ARGO, "kind": one["kind"], "spec": one["spec"], "metadata": dict(
                        metadata, finalizers=one["metadata"].get("finalizers"), ownerReferences=[{"kind": "AppliedManifestWork", "name": "x"}])})

    def end_of_a_root(self, name, root):
        """With the finalizer, its applications go with it, and with theirs, their content."""
        live = self.apis[name].find(ARGO, "Application", root, SPACE)
        if not live:
            return
        if CASCADE in live["metadata"].get("finalizers", []):
            for child, one in self.children(name).items():
                if CASCADE in one["metadata"].get("finalizers", []):
                    for version, kind, part in CONTENT[child]:
                        self.end_of_a_claim(name, part) if kind == "PersistentVolumeClaim" else self.delete(name, thing(version, kind, part, DATA))
                        if kind == "StatefulSet":
                            self.end_of_a_claim(name, "data-cache-0")
                self.apis[name].drop(one)
        self.apis[name].drop(live)

    def end_of_a_claim(self, name, claim):
        """While its member is the primary one, the operator takes this for the end of the protection of the volume."""
        api = self.apis[name]
        live, guard = api.find("v1", "PersistentVolumeClaim", claim, DATA), self.guard(name)
        if not live:
            return
        volume = live["spec"]["volumeName"]
        api.drop(live)
        if guard and guard["spec"]["replicationState"] == "primary":
            self.forget(volume, claim)
            self.back_to_the_class(name, volume)
        if self.policies(name)[volume] == "Delete":
            api.drop(self.volume(name, volume))
            self.gone.append(volume)

    def forget(self, volume, claim):
        for store in self.stores.values():
            store.keys = {key for key in store.keys if not key.endswith(("/" + volume, "/" + claim))}

    def back_to_the_class(self, name, volume):
        live = self.volume(name, volume)
        if protect.KEPT in live["metadata"].get("annotations", {}):
            self.apis[name].change(live, {"spec": {"persistentVolumeReclaimPolicy": "Delete"}, "metadata": {"annotations": {protect.KEPT: None}}})

    def operator(self):
        """The operator on the hub: from where the group is said to be, it makes the protection on both members, and the decision."""
        control = self.control()
        guards = {name: self.guard(name) for name in NAMES}
        works = [one for one in self.hub.all(WORK, "ManifestWork") if one["metadata"]["name"] == "production-shop-vrg-mw"]
        for work in works:  # the agents of both members, for this work
            if work["metadata"].get("deletionTimestamp") and not self.apis[work["metadata"]["namespace"]].silent:
                self.end_of_a_guard(work["metadata"]["namespace"])
                self.hub.drop(work)
        if not control:
            return
        if control["metadata"].get("deletionTimestamp"):
            for work in works:
                self.delete("hub-a", work)
            if not works and not any(guards.values()):
                self.hub.drop(control)
            return
        control["metadata"].setdefault("finalizers", ["drplacementcontrols.ramendr.openshift.io/finalizer"])
        says, first = self.says(), [name for name, one in guards.items() if one and one["spec"]["replicationState"] == "primary"]
        if "preferredCluster" not in says:
            return self.status("WaitForUser", "Paused") if any(guards.values()) else self.status("", "Initialization")
        action, place = says.get("action"), says["preferredCluster"]
        place = says.get("failoverCluster") if action == "Failover" else place
        if any(one["metadata"].get("deletionTimestamp") for one in works):  # it takes the old work for a new one, and never looks again
            self.decide(place)
            return self.status("Deployed", "Completed", Protected="Unknown")
        if not any(guards.values()):
            for name in NAMES:
                self.guard_work(name, "primary" if name == place else "secondary", action)
            return self.status("Deploying", "CreatingMW")
        if first != [place] or field(guards[place], "spec", "action") != action:
            return self.status("FailingOver", "WaitForFencing") if action == "Failover" else self.status("WaitForUser", "Paused")
        self.decide(place)
        if [field(guards[name], "status", "state") for name in (place, *(one for one in NAMES if one != place))] == ["Primary", "Secondary"]:
            return self.status({"Failover": "FailedOver", "Relocate": "Relocated"}.get(action, "Deployed"), "Completed")
        return self.status("Deployed", "SettingUpVolRep", PeerReady="False")

    def status(self, phase, progression, **conditions):
        control = self.control()
        state = "True" if progression == "Completed" else "False"
        control["status"] = {"phase": phase, "progression": progression, "observedGeneration": control["metadata"]["generation"], "conditions": [
            {"type": kind, "status": conditions.get(kind, state), "observedGeneration": control["metadata"]["generation"], "message": "of " + kind}
            for kind in ("Available", "PeerReady", "Protected")], "resourceConditions": {"resourceMeta": {
                "namespace": control["metadata"]["annotations"]["drplacementcontrol.ramendr.openshift.io/app-namespace"]}}}

    def decide(self, *names):
        self.hub.ensure(thing(OCM, "PlacementDecision", GROUP + "-decision-1", SPACE, metadata={"labels": {
            "cluster.open-cluster-management.io/placement": GROUP}}), status={"decisions": [{"clusterName": name, "reason": name} for name in names]})

    def guard_work(self, name, state, action=None):
        self.hub.ensure(thing(WORK, "ManifestWork", "production-shop-vrg-mw", name, metadata={"finalizers": ["x"]}), spec={"workload": {}})
        self.apis[name].ensure(thing(RAMEN, "VolumeReplicationGroup", GROUP, DATA, metadata={"finalizers": ["x"]}), spec=dict(
            {"replicationState": state}, **({"action": action} if action else {})))

    def guards(self):
        """The operator on each member."""
        for name in NAMES:
            guard, claims = self.guard(name), self.apis[name].all("v1", "PersistentVolumeClaim", DATA)
            if not guard or self.apis[name].silent:
                continue
            if guard["spec"]["replicationState"] != "primary":
                guard["status"] = {"state": "Unknown" if claims else "Secondary"}
                continue
            for claim in claims:
                volume = self.volume(name, claim["spec"]["volumeName"])
                if volume["spec"]["persistentVolumeReclaimPolicy"] != "Retain":
                    self.apis[name].change(volume, {"spec": {"persistentVolumeReclaimPolicy": "Retain"}, "metadata": {"annotations": {protect.KEPT: "retained"}}})
                known = [one["name"] for one in field(guard, "status", "protectedPVCs") or []]
                if claim["metadata"]["name"] not in known:  # once: it trusts its own mark from then on
                    for store in self.stores.values():
                        store.keys |= {"shop/production/v1.PersistentVolume/" + volume["metadata"]["name"],
                                       "shop/production/v1.PersistentVolumeClaim/shop/" + claim["metadata"]["name"],
                                       "shop/production/v1alpha1.VolumeReplicationGroup/a"}
            guard["status"] = {"state": "Primary", "protectedPVCs": [{"name": one["metadata"]["name"], "namespace": DATA} for one in claims]}

    def end_of_a_guard(self, name):
        guard = self.guard(name)
        if guard and guard["spec"]["replicationState"] == "primary":
            for claim in self.apis[name].all("v1", "PersistentVolumeClaim", DATA):
                self.back_to_the_class(name, claim["spec"]["volumeName"])
            for store in self.stores.values():
                store.keys = {key for key in store.keys if not key.startswith("shop/production/")}
        if guard:
            self.apis[name].drop(guard)

    def engines(self):
        """The root of the group brings the engine files, and each application its content. Argo CD marks what it applied."""
        for name in self.reads:
            api, root = self.apis[name], self.root(name)
            if not root or api.silent:
                continue
            for child, cascades in self.git.items():
                api.ensure(thing(ARGO, "Application", child, SPACE, metadata={
                    "finalizers": [CASCADE] if cascades else None,
                    "annotations": {TRACKING: "%s:argoproj.io/Application:%s/%s" % (root["metadata"]["name"], SPACE, child)}},
                    spec={"project": "content-apps", "syncPolicy": {"automated": {"selfHeal": True}}}, status={"resources": [
                        dict({"kind": kind, "version": version.rpartition("/")[2], "namespace": DATA, "name": one, "status": "Synced"},
                             **({"group": version.partition("/")[0]} if "/" in version else {})) for version, kind, one in CONTENT[child]]}))
                for version, kind, one in CONTENT[child]:
                    if kind == "PersistentVolumeClaim" and not api.find(version, kind, one, DATA):
                        self.claim(name, one, "pvc-new-and-empty")
                    live = api.find(version, kind, one, DATA) or api.put(thing(version, kind, one, DATA))
                    api.change(live, {"metadata": {"annotations": {TRACKING: "%s:%s/%s:%s/%s" % (child, version.rpartition("/")[0], kind, DATA, one)}}})


def brought(version, kind, name, space=DATA):
    return {"apiVersion": version, "kind": kind, "namespace": space, "name": name}


def base64(text):
    return protection.base64.b64encode(text).decode()


# --- The calls ------------------------------------------------------------------------------------------------------------


def inputs(login, logins, more=(), space=DATA):
    """`more` has other objects that the workloads have in Git. On a page (`None`), nobody knows any of them."""
    objects = [brought(*one) for content in CONTENT.values() for one in content]
    return {"target": "ClusterGroup/hubs", "values": {"namespace": space}, "objects": {"group": "ClusterGroup/production"},
            "places": {"name": GROUP, "mark": MARK, "objects": [] if more is None else [*objects, *more]}, "cluster": {"kubeconfig": login("hub-a")},
            "clusters": {"KubernetesCluster/" + name: {"kubeconfig": login(name)} for name in logins}}


def call(operation, world, limit=600, client=fake_api.STAND_IN, lost=(), **more):
    apis = {name: api for name, api in world.apis.items() if name not in lost}
    return FakeCall(operation, UNIT, inputs=inputs(lambda name: apis[name].kubeconfig, apis, **more), limit=limit, objects=copy.deepcopy(GROUPS),
                    tools={"kubectl": client})


def book(world):
    """The page of the step. A person has every cluster: a page never leaves out a lost one."""
    logins = {name: {"kubeconfig": pathlib.Path(api.kubeconfig).read_text()} for name, api in world.apis.items()}
    made = testing.Runbook()
    for operation in ("program", "read"):
        made.ask(protect.runbook, operation, UNIT, secrets=logins, objects=copy.deepcopy(GROUPS),
                 inputs=inputs(lambda name: "${%s_FILE}" % name.upper().replace("-", "_"), world.apis, more=None))
    return made


# --- The tests ---------------------------------------------------------------------------------------------------------


class Case(unittest.TestCase):
    def setUp(self):
        for patch in (mock.patch.object(wait, "pause", lambda _: setattr(wait.time, "now", wait.time.now + 5)),
                      mock.patch.object(kube, "pause", lambda _: None)):
            patch.start()
            self.addCleanup(patch.stop)
        self.world = World(self, self.folder)

    def folder(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        return folder.name

    def run_it(self, operation="program", limit=900, **more):
        asked = call(operation, self.world, limit, **more)
        getattr(protect, operation)(asked)
        return asked

    def refused(self, *texts, operation="program", writes=(), limit=900, **more):
        """It fails, says this, and has changed only what is given."""
        for api in self.world.apis.values():
            api.writes.clear()
        with self.assertRaises(Failure) as raised:
            self.run_it(operation, limit, **more)
        self.assertEqual("addons.not-ready", raised.exception.code)
        for text in texts:
            self.assertIn(text, raised.exception.message)
        self.assertEqual(list(writes), [one[1] for one in self.world.writes()])
        return " ".join(raised.exception.message.split())  # a person sees it in one line

    def read(self, **more):
        return protect.read(call("read", self.world, **more))

    def placed(self):
        """Everything is built, and the hub places the group."""
        self.world.apply()
        self.run_it()
        self.world.hand_over()
        self.assertEqual("present", self.read().name)
        return self.world.runs()

    def on_west(self, action):
        """The group ran on `west` for a long time, and then the hub was lost: only the members know it."""
        for name in ("Deployment", "StatefulSet"):
            for one in self.world.apis["east"].all("apps/v1", name):
                self.world.apis["east"].drop(one)
        for claim in self.world.apis["east"].all("v1", "PersistentVolumeClaim"):
            self.world.apis["east"].drop(claim)
        self.world.workloads("west")
        self.world.guard_work("west", "primary", action)
        self.world.guard_work("east", "secondary")
        for work in self.world.hub.all(WORK, "ManifestWork"):
            self.world.hub.drop(work)
        self.world.ran_before("west")
        self.world.apply()
