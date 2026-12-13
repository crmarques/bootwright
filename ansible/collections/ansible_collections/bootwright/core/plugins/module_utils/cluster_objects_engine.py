"""Ordered object execution with one deadline and read-only observation."""
from __future__ import annotations

import json
import re
import time

from ansible_collections.bootwright.core.plugins.module_utils import cluster_objects_model as model


def olm_ref(kind, namespace, name):
    return {"apiVersion": "operators.coreos.com/v1alpha1", "kind": kind,
            "namespace": namespace, "name": name, "namespaced": True}


PLAN_FIELDS = ["spec", "metadata.ownerReferences", "status.bundleLookups"]
CSV_FIELDS = ["status.phase", "spec.version", "spec.replaces", "metadata.annotations"]


def fields(obj):
    selected = list(obj.get("body", {}))
    selected = [key for key in selected if key != "metadata"]
    selected += ["metadata." + key for key in obj.get("body", {}).get("metadata", {})]
    return selected


def maximum_openshift_version(csv):
    raw = csv.get("metadata", {}).get("annotations", {}).get("olm.properties")
    if raw is None:
        return ""
    try:
        properties = json.loads(raw)
    except (ValueError, TypeError):
        return "invalid"
    if not isinstance(properties, list) or any(not isinstance(prop, dict) for prop in properties):
        return "invalid"
    values = [prop.get("value") for prop in properties if prop.get("type") == "olm.maxOpenShiftVersion"]
    if not values:
        return ""
    if len(values) != 1 or not isinstance(values[0], str) or not values[0]:
        return "invalid"
    return model.native(values[0], "version")


class Refused(ValueError):
    """A bounded diagnostic containing only object identities and field names."""


class Engine:
    def __init__(self, request, read, write=None, clock=time.time, sleep=time.sleep):
        self.request, self.read, self.write = request, read, write
        self.clock, self.sleep = clock, sleep
        self.deadline = request["deadline"]
        request["receipts"] = [dict(receipt) for receipt in request.get("receipts") or []]
        self.state = {"receipts": [dict(receipt) for receipt in request["receipts"]], "observations": [], "olm": [], "dependents": [], "checks": []}
        self.changed = False
        self.unknown = False
        self.not_ready = False
        self.plan_readings = {}
        self.csv_readings = {}
        self.chains = {}
        self.gaps = {}
        self.unproved = False
        self.snapshot = None
        self.projections = {}
        self.unanswered = {}

    def pause(self, description):
        remaining = self.deadline - self.clock()
        if remaining <= 0:
            raise Refused("deadline reached: " + description)
        self.sleep(min(10, remaining))

    def probe(self, obj, selected=(), wait=False):
        key = model.identity(obj)
        if self.snapshot is not None and key in self.snapshot:
            return self.snapshot[key]
        while True:
            selected = sorted(set(selected) | set(self.projections.get(key, [])))
            result = self.read(obj, list(selected))
            if result.get("answered") is True:
                live = result.get("object")
                if self.snapshot is not None:
                    self.snapshot[key] = live
                return live
            reason = result.get("reason")
            self.unanswered[key] = reason if isinstance(reason, str) and re.fullmatch(r"[A-Z][A-Za-z]{0,63}", reason) else ""
            if not wait:
                self.unknown = self.unknown or self.snapshot is not None
                if self.snapshot is not None:
                    self.snapshot[key] = False
                return False
            self.pause(model.label(obj) + " read " + self.unread(obj))

    def unread(self, obj):
        reason = self.unanswered.get(model.identity(obj))
        return "unknown (" + reason + ")" if reason else "unknown"

    def keep_receipt(self, receipt):
        key = model.identity(receipt)
        self.state["receipts"] = [r for r in self.state["receipts"] if model.identity(r) != key]
        self.state["receipts"].append(receipt)

    def record(self, obj, live, own, equal):
        observation = dict(model.ref(obj), ownership=own, equal=equal)
        self.state["observations"].append(observation)
        if own == "own" and equal:
            receipt = dict(model.ref(obj), uid=live["metadata"]["uid"],
                           desiredDigest=obj["desiredDigest"], disposition="unchanged",
                           basis=model.basis(obj, live, self.request))
            self.keep_receipt(receipt)
            if not any(model.identity(r) == model.identity(obj) for r in self.request.get("receipts", [])):
                self.request.setdefault("receipts", []).append(receipt)
        return observation

    def object(self, obj, observe=False):
        while True:
            live = self.probe(obj, fields(obj), wait=not observe)
            own = "unknown" if live is False else model.ownership(obj, live, self.request)
            differing = model.compare(obj, live) if own == "own" else ""
            if observe:
                self.record(obj, live, own, own == "own" and not differing)
                return
            if own == "own":
                if differing:
                    raise Refused(model.label(obj) + " differs at " + differing)
                self.record(obj, live, own, True)
                return
            if own == "unknown":
                self.pause(model.label(obj) + " ownership unknown")
                continue
            if own != "absent":
                raise Refused(model.label(obj) + " ownership " + own)
            result = self.write("create", obj, {
                "owner": model.mark(self.request["operation"], self.request["block"], obj),
                "manager": model.field_manager(self.request["operation"], self.request["block"]),
                "fields": fields(obj)})
            if result.get("accepted") and result.get("object", {}).get("metadata", {}).get("uid"):
                created = result["object"]
                differing = model.compare(obj, created)
                if differing:
                    raise Refused(model.label(obj) + " differs at " + differing)
                receipt = dict(model.ref(obj), uid=created["metadata"]["uid"],
                               desiredDigest=obj["desiredDigest"], disposition="created", basis="created")
                self.request.setdefault("receipts", []).append(receipt)
                self.changed = True
                self.keep_receipt(receipt)
                self.state["observations"].append(dict(model.ref(obj), ownership="own", equal=True))
                return
            live = self.probe(obj, fields(obj), wait=True)
            own = model.ownership(obj, live, self.request)
            if own == "own":
                if model.compare(obj, live):
                    raise Refused(model.label(obj) + " differs after create")
                self.record(obj, live, own, True)
                return
            if own != "absent" or not result.get("retryable"):
                raise Refused(model.label(obj) + " create unproved: " + own)
            self.pause(model.label(obj) + " create not ready")

    def place(self, placement, observe=False):
        obj = {"apiVersion": "v1", "kind": "Secret", "namespace": placement["namespace"],
               "name": placement["name"], "namespaced": True, "desiredDigest": placement["desiredDigest"],
               "strings": placement.get("strings", {})}
        live = self.probe(obj, ["type", "metadata.labels"], wait=not observe)
        own = "unknown" if live is False else model.ownership(obj, live, self.request)
        keys = sorted([entry["key"] for entry in (placement.get("keys") or [])] + list(placement.get("strings", {}))
                      + ([placement["producedKey"]] if placement.get("produced") else []))
        equal = bool(live and own == "own" and live.get("type") == placement["type"]
                     and sorted(live.get("dataKeys", [])) == keys
                     and all(live.get("stringsEqual", {}).get(key) is True for key in placement.get("strings", {}))
                     and not model.difference(placement.get("labels", {}), model.labels(live)))
        if observe:
            self.record(obj, live, own, equal)
            return
        if own not in ("own", "absent"):
            raise Refused(model.label(obj) + " ownership " + own)
        while True:
            result = self.write("place", obj, {
                "placement": placement, "materials": self.request.get("materials", {}),
                "owner": model.mark(self.request["operation"], self.request["block"], obj),
                "manager": model.field_manager(self.request["operation"], self.request["block"]),
                "context": {key: self.request[key] for key in ("operation", "block", "registered", "receipts")}})
            if result.get("accepted"):
                break
            if result.get("difference"):
                raise Refused(model.label(obj) + " differs at " + result["difference"])
            if not (result.get("unknown") or result.get("retryable")):
                raise Refused(model.label(obj) + " unproved placement")
            self.pause(model.label(obj) + " placement unknown")
        receipt = dict(model.ref(obj), uid=result["uid"], desiredDigest=obj["desiredDigest"],
                       disposition="unchanged" if result.get("equal") else "created",
                       basis=result.get("basis", "mark-recovered"))
        self.changed = self.changed or not result.get("equal")
        self.keep_receipt(receipt)
        self.state["observations"].append(dict(model.ref(obj), ownership="own", equal=True))

    def check(self, check, index, observe=False):
        kind, value = next(iter(check.items()))
        if kind == "csvSucceeded":
            ready, last = self.csv(value, observe)
            return {"index": index, "satisfied": ready, "stale": False, "lastObservation": last}
        selected = ["status.conditions", "status.observedGeneration"] if kind == "condition" else []
        if kind == "statusPhase":
            selected = [value.get("path") or "status.phase"]
        live = self.probe(value, selected, wait=False)
        ready, stale, last, failed = False, False, "absent" if live is None else "unknown", False
        if live:
            if kind == "resourceExists":
                ready, last = True, "present"
            elif kind == "condition":
                ready, stale, last, failed = model.condition(value, live)
            elif kind == "statusPhase":
                phase = model.path_value(live, value.get("path") or "status.phase")
                ready = isinstance(phase, str) and phase in value["values"]
                last = model.native(phase)
        if failed and not observe:
            raise Refused(model.label(value) + " " + last)
        if live is False:
            last = self.unread(value)
        return {"index": index, "satisfied": ready, "stale": stale, "lastObservation": last, "unknown": live is False}

    def csv(self, value, observe):
        subscription = olm_ref("Subscription", value["namespace"], value["subscription"])
        live = self.probe(subscription, ["spec.startingCSV", "status.installedCSV"])
        if not live:
            return False, "absent" if live is None else self.unread(subscription)
        expected = value.get("csv") or live.get("spec", {}).get("startingCSV")
        installed = live.get("status", {}).get("installedCSV")
        if installed and self.chains.get((value["namespace"], value["subscription"])) == installed:
            expected = installed
        if installed != expected or model.native(installed, "name") == "invalid":
            if observe and installed and (value["namespace"], value["subscription"]) in self.gaps:
                self.unproved = True
            elif observe and installed:
                self.unknown = True
            return False, model.native(installed or "pending", "name")
        csv = self.probe(olm_ref("ClusterServiceVersion", value["namespace"], installed), CSV_FIELDS)
        if csv:
            self.csv_readings[(value["namespace"], installed)] = csv
        return bool(csv and csv.get("status", {}).get("phase") == "Succeeded"), "Succeeded" if csv else "pending"

    def checks(self, checks, observe=False, gate=False):
        offset = len(self.state["checks"])
        while True:
            results = [self.check(check, offset + index, observe) for index, check in enumerate(checks)]
            if observe or all(item["satisfied"] for item in results):
                self.not_ready = self.not_ready or not all(item["satisfied"] for item in results)
                if not gate:
                    self.state["checks"].extend(results)
                return
            last = "; ".join("check %d: %s" % (r["index"], r["lastObservation"])
                             for r in results if not r["satisfied"])
            self.pause(last)

    def dependent(self, expected, observe=False):
        obj = olm_ref("Subscription", expected["namespace"], expected["subscription"])
        creator = self.probe(expected["creator"], wait=not observe)
        creator_ownership = model.ownership(expected["creator"], creator, self.request) if creator is not False else "unknown"
        while True:
            live = self.probe(obj, ["spec", "status.conditions", "status.installedCSV", "status.currentCSV", "status.installPlanRef"], wait=not observe)
            if live is False and observe:
                return None
            if not live:
                if observe:
                    self.state["dependents"].append({"namespace": obj["namespace"], "subscription": obj["name"], "uid": ""})
                    return None
                self.pause(model.label(obj) + " absent")
                continue
            desired = {key: expected[key] for key in ("channel", "source", "sourceNamespace")}
            desired.update(name=expected["package"], startingCSV=expected["csv"], installPlanApproval="Manual")
            differing = model.difference(desired, live.get("spec", {}), "spec")
            try:
                older = (creator_ownership != "own" or not creator
                         or model.timestamp(live["metadata"]["creationTimestamp"])
                         < model.timestamp(creator["metadata"]["creationTimestamp"]))
            except (KeyError, TypeError, ValueError):
                older = True
            if differing or older:
                if observe:
                    self.unknown = True
                    return None
                raise Refused(model.label(obj) + " differs at " + (differing or "metadata.creationTimestamp"))
            return live

    def pinned_verdict(self, obj, live, csv, installed):
        """Read the installed CSV against the pinned plan without approving anything."""
        key = obj["namespace"], obj["name"]
        self.chains.pop(key, None)
        self.gaps.pop(key, None)
        if installed == csv:
            return "pinned", None, None
        if not installed:
            return "advancing", None, None
        chain = self.chain(obj, live, csv, installed) if model.native(installed, "name") == installed else None
        if chain:
            return "reached", chain, None
        gap = self.gaps.get(key)
        return ("gap" if gap else "foreign"), None, gap

    def subscription(self, step, dependent=False, observe=False):
        expected = step if dependent else step["object"]
        obj = olm_ref("Subscription", expected["namespace"], expected["subscription"]) if dependent else expected
        csv = step["csv"]
        approved = None
        if not dependent:
            self.object(obj, observe)
        while True:
            selected = ["spec", "status.conditions", "status.installedCSV", "status.currentCSV", "status.installPlanRef"]
            live = self.dependent(step, observe) if dependent else self.probe(obj, selected, wait=not observe)
            if not live:
                if observe and not dependent and live is not False:
                    self.state["olm"].append({"namespace": obj["namespace"], "subscription": obj["name"], "installedCSV": ""})
                return
            if not dependent and (model.ownership(obj, live, self.request) != "own" or model.compare(obj, live)):
                if observe:
                    self.unknown = True
                    return
                raise Refused(model.label(obj) + " differs at spec")
            managed = not dependent and step["approval"] == "operatorManaged"
            installed = live.get("status", {}).get("installedCSV", "")
            succeeded, last = (False, "pending")
            verdict, chain, gap = self.pinned_verdict(obj, live, csv, installed)
            if verdict in ("pinned", "reached"):
                succeeded, last = self.csv({"namespace": obj["namespace"], "subscription": obj["name"], "csv": installed}, observe)
                if chain and not succeeded:
                    if observe:
                        self.unknown = True
                        return
                    self.pause(model.label(obj) + " replacement CSV is still installing")
                    continue
            if not observe and verdict in ("reached", "gap", "foreign"):
                reason = ""
                if gap:
                    reason = "; approved plan history has gap " + gap["cause"]
                elif verdict == "foreign":
                    reason = "; installed CSV is outside the pinned plan chain"
                raise Refused(model.label(obj) + " installed " + model.native(installed, "name")
                              + ", pinned " + model.native(csv, "name") + reason)
            conditions = [] if succeeded or managed and installed == csv else live.get("status", {}).get("conditions") or []
            failed = next((c for c in conditions if c.get("type") == "ResolutionFailed" and c.get("status") == "True"), None)
            if failed is not None:
                if observe:
                    self.unknown = True
                    return
                message = model.native(failed.get("message", ""))
                reason = model.label(obj) + " resolution failed: " + message
                if not (message.startswith("error using catalogsource ")
                        or any(c.get("type") == "CatalogSourcesUnhealthy" and c.get("status") == "True" for c in conditions)):
                    raise Refused(reason)
                self.pause(reason + " while a catalog cannot be read")
                continue
            plan_name = (live.get("status", {}).get("installPlanRef") or {}).get("name", "")
            if chain or gap:
                approved = self.installed_plan(obj, live, csv)
            elif managed:
                approved = self.first_plan(obj, live, csv, observe) or approved
                if installed == csv and approved is None:
                    approved = self.installed_plan(obj, live, csv)
            elif installed == csv:
                approved = self.installed_plan(obj, live, csv)
            else:
                approved = self.plan(obj, live, csv, plan_name, observe) if plan_name else None
            if gap:
                self.unproved = True
                succeeded, last = False, model.native(installed, "name")
            elif installed != csv and not chain:
                succeeded, last = self.csv({"namespace": obj["namespace"], "subscription": obj["name"], "csv": csv}, observe)
            if observe or succeeded:
                self.not_ready = self.not_ready or not succeeded
                fact = {"namespace": obj["namespace"], "subscription": obj["name"],
                        "installedCSV": model.native(installed, "name") if installed else "", "installPlan": approved or {},
                        "chain": [{"plan": link["plan"], "csv": link["csv"]} for link in chain or []]}
                if gap:
                    fact["chainGap"] = dict(gap)
                if dependent:
                    fact["uid"] = live["metadata"]["uid"]
                    version = self.csv_readings.get((obj["namespace"], installed), {}).get("spec", {}).get("version", "")
                    fact["csvVersion"] = model.native(version)
                else:
                    fact.update(self.olm_facts(obj, live, chain[-1] if chain else approved, installed))
                    fact["upgradePending"] = live.get("status", {}).get("currentCSV", installed) != installed
                    if managed:
                        fact.update(self.operator_facts(obj["namespace"]))
                self.state["dependents" if dependent else "olm"].append(fact)
                return
            self.pause(model.label(obj) + " " + last)

    def listed(self, kind, namespace, selected):
        result = self.probe(olm_ref(kind, namespace, ""), selected)
        if not result or not isinstance(result.get("items"), list):
            return None
        return sorted(result["items"], key=lambda item: item.get("metadata", {}).get("name", ""))

    def first_plan(self, obj, live, csv, observe):
        if live.get("status", {}).get("installedCSV") == csv:
            return None
        plans = self.listed("InstallPlan", obj["namespace"], PLAN_FIELDS)
        if plans is None:
            return None
        candidate = None
        for plan in plans:
            owners = plan.get("metadata", {}).get("ownerReferences") or []
            if not any(owner.get("kind") == "Subscription" and owner.get("uid") == live["metadata"]["uid"] for owner in owners):
                continue
            csvs = plan.get("spec", {}).get("clusterServiceVersionNames") or []
            if csv not in csvs:
                continue
            if csvs != [csv]:
                if not observe:
                    raise Refused("InstallPlan/" + obj["namespace"] + "/" + model.native(plan.get("metadata", {}).get("name", ""), "name")
                                  + " approval proof differs; CSVs " + model.native(",".join(csvs)))
                self.unknown = True
                return None
            if candidate is None:
                candidate = plan
        if candidate is not None:
            # plan() re-reads the UID-owned plan and the patch tests the full proof.
            return self.plan(obj, live, csv, candidate["metadata"]["name"], observe)
        return None

    def installed_plan(self, obj, live, csv):
        # Later plans belong to the operator. Recover only initial install facts,
        # without approving or rejecting any current or subsequent plan.
        plans = self.listed("InstallPlan", obj["namespace"], PLAN_FIELDS)
        for plan in plans or []:
            spec, meta = plan.get("spec", {}), plan.get("metadata", {})
            lookups = plan.get("status", {}).get("bundleLookups") or []
            catalog = live.get("spec", {})
            if (spec.get("clusterServiceVersionNames") == [csv] and spec.get("approval") == "Manual"
                    and spec.get("approved") is True and meta.get("uid")
                    and lookups and all(lookup.get("catalogSourceRef", {}).get("name") == catalog.get("source")
                                        and lookup.get("catalogSourceRef", {}).get("namespace") == catalog.get("sourceNamespace") for lookup in lookups)
                    and any(r.get("kind") == "Subscription" and r.get("uid") == live["metadata"]["uid"] for r in meta.get("ownerReferences", []))):
                name = model.native(meta.get("name", ""), "name")
                if name and name != "invalid":
                    self.plan_readings[(obj["namespace"], name)] = plan
                    return {"name": name, "uid": meta["uid"], "csvs": [csv]}
        return None

    def chain(self, obj, live, csv, installed):
        # B1184: OLM records the replaced CSV as each upgrade's bundle lookup
        # `replaces`; every plan must survive, Manual, approved and from the source.
        # B1259: with a Succeeded installed CSV, a link OLM's gcInstallPlans
        # could have collected, two plans for one CSV or more than sixteen CSVs
        # is a retention gap; every other failure is not.
        root = self.installed_plan(obj, live, csv)
        plans = self.listed("InstallPlan", obj["namespace"], PLAN_FIELDS)
        head = self.probe(olm_ref("ClusterServiceVersion", obj["namespace"], installed), CSV_FIELDS)
        if plans is None or not head:
            return None

        def mentioned(name):
            return any(name in (plan.get("spec", {}).get("clusterServiceVersionNames") or [])
                       or any(lookup.get("identifier") == name for lookup in plan.get("status", {}).get("bundleLookups") or [])
                       for plan in plans)

        def gap(cause, **found):
            if head.get("status", {}).get("phase") == "Succeeded":
                self.gaps[(obj["namespace"], obj["name"])] = dict(found, cause=cause)

        def collected(name, oldest):
            # gcInstallPlans deletes only above five plans per namespace and
            # lowest generations first, so every survivor is no older than the
            # oldest proved link.
            generations = [plan.get("spec", {}).get("generation") for plan in plans]
            return (len(plans) >= 5 and not mentioned(name)
                    and all(isinstance(g, int) and not isinstance(g, bool) and g >= oldest for g in generations))
        catalog, uid = live.get("spec", {}), live["metadata"]["uid"]
        source = {"name": catalog.get("source"), "namespace": catalog.get("sourceNamespace")}
        links = {}
        for plan in plans:
            spec, meta = plan.get("spec", {}), plan.get("metadata", {})
            lookups = plan.get("status", {}).get("bundleLookups") or []
            if not (spec.get("approval") == "Manual" and spec.get("approved") is True and lookups
                    and isinstance(spec.get("generation"), int) and not isinstance(spec.get("generation"), bool)
                    and any(r.get("kind") == "Subscription" and r.get("uid") == uid for r in meta.get("ownerReferences") or [])
                    and all({key: (lookup.get("catalogSourceRef") or {}).get(key) for key in source} == source for lookup in lookups)):
                continue
            for lookup in lookups:
                if isinstance(lookup.get("identifier"), str) and lookup["identifier"] in (spec.get("clusterServiceVersionNames") or []):
                    links.setdefault(lookup["identifier"], []).append((plan, lookup.get("replaces")))
        chain, current, generation = [], installed, None
        while current != csv:
            if not isinstance(current, str) or not current or model.native(current, "name") != current:
                return None
            found = links.get(current) or []
            if len(chain) >= 15:
                return gap("chainTooLong")
            if not found:
                return gap("planCollected", csv=current) if chain and collected(current, generation) else None
            if len(found) > 1:
                names = [item[0]["metadata"].get("name") for item in found]
                if len(names) > 16 or any(model.native(name, "name") in ("", "invalid") or model.native(name, "name") != name for name in names):
                    return None
                return gap("duplicatePlans", csv=current, plans=names)
            plan, previous = found[0]
            name = model.native(plan["metadata"].get("name"), "name")
            if name != plan["metadata"].get("name") or generation is not None and plan["spec"]["generation"] >= generation:
                return None
            if not chain and head.get("spec", {}).get("replaces") != previous:
                return None
            self.plan_readings[(obj["namespace"], name)] = plan
            chain.insert(0, {"plan": name, "csv": current, "name": name})
            current, generation = previous, plan["spec"]["generation"]
        if root is None:
            return gap("planCollected", csv=csv) if chain and collected(csv, generation) else None
        pinned = self.plan_readings.get((obj["namespace"], root["name"]), {}).get("spec", {}).get("generation")
        if not chain or not isinstance(pinned, int) or isinstance(pinned, bool) or pinned >= generation:
            return None
        self.chains[(obj["namespace"], obj["name"])] = installed
        return [{"plan": root["name"], "csv": csv, "name": root["name"]}] + chain

    def operator_facts(self, namespace):
        plans = self.listed("InstallPlan", namespace, ["spec.clusterServiceVersionNames", "spec.approved"])
        csvs = self.listed("ClusterServiceVersion", namespace, ["spec.version", "status.phase"])
        if plans is None or csvs is None:
            self.unknown = True
        return {"plans": [{"name": model.native(item.get("metadata", {}).get("name", ""), "name"),
                           "csvs": [model.native(csv, "name") for csv in (item.get("spec", {}).get("clusterServiceVersionNames") or [])[:16]],
                           "approved": item.get("spec", {}).get("approved") is True} for item in (plans or [])[:16]],
                "csvs": [{"name": model.native(item.get("metadata", {}).get("name", ""), "name"),
                          "version": model.native(item.get("spec", {}).get("version", "")),
                          "phase": model.native(item.get("status", {}).get("phase", ""))} for item in (csvs or [])[:16]]}

    def plan(self, subscription, live, csv, name, observe):
        if model.native(name, "name") == "invalid":
            if observe:
                self.unknown = True
                return None
            raise Refused(model.label(subscription) + " invalid plan name")
        obj = olm_ref("InstallPlan", subscription["namespace"], name)
        plan = self.probe(obj, ["spec", "metadata.ownerReferences", "status.bundleLookups"], wait=not observe)
        if not plan:
            return None
        spec, metadata = plan.get("spec", {}), plan.get("metadata", {})
        references = (metadata.get("ownerReferences") or [])
        lookups = (plan.get("status", {}).get("bundleLookups") or [])
        catalog = live.get("spec", {})
        valid = (spec.get("approval") == "Manual" and spec.get("clusterServiceVersionNames") == [csv]
                 and any(r.get("uid") == live["metadata"]["uid"] and r.get("kind") == "Subscription" for r in references)
                 and bool(lookups) and all(lookup.get("catalogSourceRef", {}).get("name") == catalog.get("source")
                                           and lookup.get("catalogSourceRef", {}).get("namespace") == catalog.get("sourceNamespace")
                                           for lookup in lookups))
        if not valid:
            if observe:
                self.unknown = True
                return None
            raise Refused(model.label(obj) + " approval proof differs; CSVs " + model.native(",".join(spec.get("clusterServiceVersionNames", []))))
        if spec.get("approved") is not True and not observe:
            result = self.write("approve", obj, {"plan": plan})
            if not result.get("accepted"):
                return None
            self.changed = True
        self.plan_readings[(obj["namespace"], name)] = plan
        return {"name": name, "uid": metadata["uid"], "csvs": [csv]}

    def olm_facts(self, obj, subscription, approved, installed):
        csv = self.csv_readings.get((obj["namespace"], installed), {})
        spec = subscription["spec"]
        catalog = self.probe(olm_ref("CatalogSource", spec["sourceNamespace"], spec["source"]),
                             ["spec.image"], wait=self.snapshot is None)
        plan = self.plan_readings.get((obj["namespace"], (approved or {}).get("name")), {})
        bundles = (plan.get("status", {}).get("bundleLookups") or [])
        image = bundles[0].get("path", "") if bundles else ""
        maximum = maximum_openshift_version(csv)
        return {"csvVersion": model.native(csv.get("spec", {}).get("version", "")),
                "maxOpenShiftVersion": maximum,
                "catalogImage": model.native(catalog.get("spec", {}).get("image", ""), "image") if catalog else "",
                "bundleImage": model.native(image, "image") if image else ""}

    def add_projection(self, obj, selected):
        key = model.identity(obj)
        self.projections[key] = sorted(set(self.projections.get(key, [])) | set(selected))

    def prepare_projections(self, program):
        checks = list(program.get("checks", []))
        for step in program["steps"]:
            if step["kind"] == "create":
                obj = step["create"]
                self.add_projection(obj, fields(obj))
            elif step["kind"] == "subscribe":
                obj = step["subscribe"]["object"]
                self.add_projection(obj, fields(obj) + ["spec", "status.conditions", "status.installedCSV", "status.currentCSV", "status.installPlanRef"])
            elif step["kind"] == "approveDependent":
                dependent = step["approveDependent"]
                obj = olm_ref("Subscription", dependent["namespace"], dependent["subscription"])
                self.add_projection(obj, ["spec", "status.conditions", "status.installedCSV", "status.currentCSV", "status.installPlanRef"])
            elif step["kind"] == "catalogReady":
                self.add_projection(step["catalogReady"], ["spec.image", "status.connectionState.lastObservedState"])
            elif step["kind"] == "wait":
                checks.extend(step["wait"])
        for check in checks:
            kind, value = next(iter(check.items()))
            if kind == "condition":
                self.add_projection(value, ["status.conditions", "status.observedGeneration"])
            elif kind == "statusPhase":
                self.add_projection(value, [value.get("path") or "status.phase"])
            elif kind == "csvSucceeded":
                obj = olm_ref("Subscription", value["namespace"], value["subscription"])
                self.add_projection(obj, ["spec.startingCSV", "status.installedCSV"])

    def execute(self, observe=False):
        program = self.request["program"]
        if observe:
            self.snapshot = {}
            self.prepare_projections(program)
        if program.get("version") != model.VERSION:
            raise Refused("unsupported cluster object program")
        for step in program["steps"]:
            kind = step["kind"]
            if kind == "create":
                self.object(step[kind], observe)
            elif kind == "place":
                self.place(step[kind], observe)
            elif kind == "subscribe":
                if step[kind]["approval"] not in ("exact", "operatorManaged"):
                    raise Refused("unsupported approval policy")
                self.subscription(step[kind], observe=observe)
            elif kind == "approveDependent":
                self.subscription(step[kind], dependent=True, observe=observe)
            elif kind == "catalogReady":
                self.checks([{"statusPhase": dict(step[kind], path="status.connectionState.lastObservedState", values=["READY"])}], observe, gate=True)
            elif kind == "wait":
                self.checks(step[kind], observe)
            else:
                raise Refused("unsupported cluster object step")
        self.checks(program.get("checks", []), observe)
        complete = (not self.unknown and not self.unproved and not self.not_ready
                    and all(r["ownership"] == "own" and r["equal"] for r in self.state["observations"])
                    and all(c["satisfied"] for c in self.state["checks"])
                    and all(d.get("uid") for d in self.state["dependents"]))
        self.state.update(unknown=self.unknown, postcondition=complete)
        return {"changed": self.changed, "state": self.state}


DELETABLE_BASES = ("created", "uid-matched")
REVERTED_KINDS = ("NodeNetworkConfigurationPolicy",)


def program_position(program, receipt):
    for index, step in enumerate(program["steps"]):
        value = step.get(step["kind"])
        if step["kind"] == "subscribe":
            value = value["object"]
        if step["kind"] == "place":
            value = {"apiVersion": "v1", "kind": "Secret", "namespace": value["namespace"], "name": value["name"], "namespaced": True}
        if isinstance(value, dict) and model.identity(value) == model.identity(receipt):
            return index
    return -1


def removal_order(program, removal, receipts):
    """Declared pre-delete groups first, in their order, then every other receipt in reverse program order."""
    remaining = sorted(receipts, key=lambda receipt: -program_position(program, receipt))
    ordered = []
    for group in removal or []:
        kinds = [(kind["group"], kind["kind"]) for kind in group["kinds"]]
        for receipt in list(remaining):
            group_name = receipt["apiVersion"].split("/")[0] if "/" in receipt["apiVersion"] else ""
            if (group_name, receipt["kind"]) in kinds:
                ordered.append(receipt)
                remaining.remove(receipt)
    return ordered + remaining


class Remover(Engine):
    """Takes back only receipted objects, each by its recorded uid, and proves each absent by not-found."""

    def fresh(self):
        self.state = {"receipts": [], "observations": [], "olm": [], "dependents": [], "checks": [],
                      "removed": [], "retired": True, "unknown": False, "postcondition": False}

    def remove(self):
        receipts = [dict(receipt) for receipt in self.request["receipts"]]
        self.fresh()
        reverted = [model.identity(revert["object"]) for revert in self.request["program"].get("reverts") or []]
        for receipt in receipts:
            if receipt.get("basis") not in DELETABLE_BASES or not receipt.get("uid"):
                raise Refused(model.label(receipt) + " has no recorded uid that proves ownership")
            if receipt["kind"] in REVERTED_KINDS and model.identity(receipt) not in reverted:
                raise Refused(model.label(receipt) + " has no frozen revert, so deleting it would leave its node state in place")
        for receipt in removal_order(self.request["program"], self.request.get("removal"), receipts):
            self.delete_one(receipt)
            self.state["removed"].append(model.ref(receipt))
        self.state["postcondition"] = True
        return {"changed": self.changed, "state": self.state}

    def observe(self):
        """Reads each receipted object once: absent or under another uid is removed; anything else remains."""
        self.fresh()
        remaining = False
        for receipt in self.request["receipts"]:
            live = self.probe(receipt, [])
            if live is False:
                self.state["unknown"] = remaining = True
            elif live is None or live.get("metadata", {}).get("uid") != receipt.get("uid"):
                self.state["removed"].append(model.ref(receipt))
            else:
                remaining = True
        self.state["postcondition"] = not remaining
        return {"changed": False, "state": self.state}

    def delete_one(self, receipt):
        reverts = [r for r in self.request["program"].get("reverts") or [] if model.identity(r["object"]) == model.identity(receipt)]
        if reverts and not self.reverted(receipt, reverts[0]):
            return
        while True:
            result = self.write("delete", receipt, {"uid": receipt["uid"]})
            if result.get("accepted"):
                self.changed = self.changed or not result.get("absent")
                break
            if result.get("conflict"):
                live = self.probe(receipt, [], wait=True)
                if live is None:
                    return
                if live.get("metadata", {}).get("uid") == receipt["uid"]:
                    break
                raise Refused(model.label(receipt) + " holds another uid, so it is not the object this block created")
            if not result.get("retryable"):
                raise Refused(model.label(receipt) + " delete " + ("refused (" + result["reason"] + ")" if result.get("reason") else "unproved"))
            self.pause(model.label(receipt) + " delete not answered")
        while True:
            live = self.probe(receipt, ["status.phase", "status.conditions"] if receipt["kind"] == "Namespace" else [], wait=True)
            if live is None or live.get("metadata", {}).get("uid") != receipt["uid"]:
                return
            self.pause(model.label(receipt) + " still present" + terminating(live))

    def reverted(self, receipt, revert):
        """Restates the receipted object's native removal and waits until each target enacts it; False once it is absent.

        A restatement that leaves the generation where it was finds each target as an earlier attempt left it, and a target its
        tool retries only for a new generation, as kubernetes-nmstate does, never applies it again by itself: a target failing
        at that generation, or one gone while its object still shows no unmatched condition because the tool recomputes
        conditions only when the object reconciles, is asked once, through the revert's retrigger member, to apply it again."""
        retrigger = revert.get("retrigger")
        live = self.probe(receipt, [retrigger["path"]] if retrigger else [], wait=True)
        if live is None:
            return False
        if live.get("metadata", {}).get("uid") != receipt["uid"]:
            raise Refused(model.label(receipt) + " holds another uid, so it is not the object this block created")
        generation = self.restated(receipt, revert["path"], revert["value"])
        if generation is None:
            return False
        again = None
        if retrigger and generation == live.get("metadata", {}).get("generation"):
            values = retrigger["values"]
            value = values[1] if model.path_value(live, retrigger["path"]) == values[0] else values[0]
            again = (retrigger["path"], value)
        for target in revert["enacted"]:
            generation = self.enacted(receipt, target, generation, again)
            if generation is None:
                return False
            again = None
        return True

    def restated(self, receipt, path, value):
        """Writes one spec member under the receipt's uid; the generation it reaches, or None once the object is absent."""
        while True:
            result = self.write("revert", receipt, {"uid": receipt["uid"], "path": path, "value": value})
            if result.get("accepted"):
                if result.get("absent"):
                    return None
                self.changed = True
                return result["generation"]
            if not result.get("retryable"):
                live = self.probe(receipt, [], wait=True)
                if live is None:
                    return None
                if live.get("metadata", {}).get("uid") != receipt["uid"]:
                    raise Refused(model.label(receipt) + " holds another uid, so it is not the object this block created")
                raise Refused(model.label(receipt) + " revert " + ("refused (" + result["reason"] + ")" if result.get("reason") else "unproved"))
            self.pause(model.label(receipt) + " revert not answered")

    def enacted(self, receipt, target, generation, again=None):
        """Waits until the target enacts the generation; the generation it enacted, or None once the object is absent."""
        subject = model.native(target["subject"])
        while True:
            live = self.probe(target, ["status.conditions", target["generation"]], wait=True)
            if live is None and target.get("unmatched"):
                if self.unmatched(receipt, target, subject):
                    return None
                if again:
                    generation, again = self.retriggered(receipt, again), None
                    if generation is None:
                        return None
                    continue
            reached = model.path_value(live, target["generation"]) if live else None
            if isinstance(reached, int) and not isinstance(reached, bool) and reached >= generation:
                ready, ignored_stale, last, failed = model.condition(target, live)
                if failed and again:
                    generation, again = self.retriggered(receipt, again), None
                    if generation is None:
                        return None
                    continue
                if failed:
                    self.state["unenacted"] = {"object": model.ref(receipt), "enactment": model.ref(target), "subject": subject, "reason": last}
                    raise Refused(subject + " did not take back " + model.label(receipt) + ": " + last)
                if ready:
                    return generation
            self.pause(subject + " has not enacted the revert of " + model.label(receipt))

    def retriggered(self, receipt, again):
        """Applies the revert's retrigger once, recording it; the generation it reaches, or None once the object is absent."""
        generation = self.restated(receipt, *again)
        self.state.setdefault("retriggered", []).append(model.ref(receipt))
        return generation

    def unmatched(self, receipt, target, subject):
        """True once the object is absent; refuses once it reports that no target matches it: the target left, or its labels moved."""
        live = self.probe(receipt, ["status.conditions"], wait=True)
        if live is None:
            return True
        if live.get("metadata", {}).get("uid") != receipt["uid"]:
            raise Refused(model.label(receipt) + " holds another uid, so it is not the object this block created")
        ignored_ready, ignored_stale, last, failed = model.condition({"type": "", "status": "", "failOn": [target["unmatched"]]}, live)
        if failed:
            self.state["unenacted"] = {"object": model.ref(receipt), "enactment": model.ref(target), "subject": subject, "reason": last,
                                       "unmatched": True}
            raise Refused(subject + " no longer matches " + model.label(receipt) + ": " + last)
        return False


def terminating(live):
    status = live.get("status") or {}
    if status.get("phase") != "Terminating":
        return ""
    held = [model.native(condition.get("type", "")) for condition in (status.get("conditions") or [])[:8]
            if isinstance(condition, dict) and condition.get("status") == "True"]
    return " and terminating" + (": " + ", ".join(held) if held else "")
