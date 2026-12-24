#!/usr/bin/env python3
"""Derive the steps of an environment and their order from the definitions alone.

    python3 -I scripts/check-plan.py [--apis DIR] [--extension DIR]... [--addon DIR]... [--baseline FILE] [OBJECT_DIR]

A need comes only from the sources of PLAN-22: a marked reference, a
capability, the flow of an add-on, a binding, a release hop or the Git wiring.
This file names no product. --baseline is a recorded plan, one line
`<step> | needs | <step>` per need. The steps and the direct needs must be
exactly the same: a need more is a difference too, also when another step puts
the two in order anyway. Without OBJECT_DIR it checks every example that has a
recorded plan `plan.golden`, and prints one line for each: the plan stands
beside the folder `input-files`, and in the folder of a lab, which is itself the
input. --extension and --addon add the folder of one that lives elsewhere; those
that an example brings beside its input are found. Exit status 1 when a plan differs or its needs form a cycle.
"""
import argparse
import collections
import graphlib
import importlib.util
import pathlib
import re
import sys

HERE = pathlib.Path(__file__).resolve().parent.parent
found = importlib.util.spec_from_file_location("check_apis", pathlib.Path(__file__).with_name("check-apis.py"))
apis = importlib.util.module_from_spec(found)
found.loader.exec_module(apis)


class Plan(apis.Environment):
    def __init__(self, definitions, root):
        super().__init__(definitions, root)
        self.needs = collections.defaultdict(set)   # step or object -> what it waits for
        self.runs = {}                              # (binding, target) -> names of its steps, in order
        for key in self.objects:
            self.needs[self.name(*key)] = set()
        self.check()

    @staticmethod
    def name(kind, name):
        return f"{kind}/{name}"

    # ---------------------------------------------------------- what the definitions say
    def value(self, schema, value, path, around):
        if self.kind not in ("AddonBinding", "GitOpsBinding") and "x-ref" in schema and isinstance(value, dict):
            for kind, name in self.members(schema["x-ref"], value):
                self.wait(schema, kind, name, path)
        super().value(schema, value, path, around)

    @staticmethod
    def at(schema, path):
        for part in path.split("."):
            schema = schema.get("properties", {}).get(part, {})
        return schema

    def wait(self, schema, kind, name, path):
        """What the `image` of a MachineOS names is a need of its own step alone (PLAN-83)."""
        step = self.name(*self.key)
        if self.defs.kinds[self.kind]["step"] == "image" and path.startswith("spec.image."):
            step += "/image"
        if schema.get("x-order", True):
            self.needs[step].add(self.name(kind, name))

    def reference(self, schema, name, path, around):
        super().reference(schema, name, path, around)
        # The steps of a binding are wired below. The read login of a GitOpsBinding is a need of each of them.
        if self.kind == "AddonBinding" or self.kind == "GitOpsBinding" and schema.get("x-ref") != "Secret":
            return
        kind = schema.get("x-ref")
        kind = self.beside(around, "kind") if kind == ".kind" else kind
        target = kind and self.object(kind, name)
        if target:
            self.wait(schema, *target, path)
        entries = schema.get("x-ref-entry", [])
        for place in [entries] if isinstance(entries, str) else entries:
            self.entry_needs(place, name, around, path)

    def entry_needs(self, place, name, around, path):
        """What a named entry of another object names, this object needs."""
        head, _, rest = place.partition(":")
        if head in ("self", "Environment"):
            return
        wanted = self.beside(around, head[1:]) if head.startswith(".") else next(iter(self.follow(self.spec, head)), None)
        for (kind, other), spec in self.effective.items():
            for entries in self.follow(spec, rest) if other == wanted else []:
                fields = self.at(self.defs.kinds[kind]["schema"], rest).get("items", {}).get("properties", {})
                for item in [i for i in entries if i.get("name") == name]:
                    for field in set(item) & set(fields):
                        value, inner = item[field], fields[field]
                        for one in value if isinstance(value, list) else [value]:
                            shape = inner.get("items", inner)
                            if "x-ref" in shape:
                                self.wait({}, *self.object(shape["x-ref"], one), path)

    def silent(self):
        """The objects that have no step of their own (`step` of the definition). They give their values to other steps."""
        found = {}
        for kind, name in self.objects:
            when, spec = self.defs.kinds[kind]["step"], self.effective[(kind, name)]
            if when == "provider":
                served = self.implementation(kind, name)["spec"]
                acts = served["machines"] == "created" or served.get("emulated", False)
            else:
                acts = when not in ("never", "image") and (when != "managed" or spec.get("managed", True))
            if not acts:
                found[self.name(kind, name)] = kind
        return found

    # ---------------------------------------------------------- add-ons
    def derive(self):
        for secret, filler in self.filled.items():  # SECRETS-97: the Secret waits for the step that fills it
            self.needs[self.name(*filler)].discard(f"Secret/{secret}")
            self.needs[f"Secret/{secret}"].add(self.name(*filler))
        bindings = {n: self.effective[(k, n)] for k, n in self.objects if k == "AddonBinding"}
        delivered = collections.defaultdict(list)
        for name, spec in bindings.items():
            addon = self.defs.addons[spec["addon"]["name"]]
            part = f"{spec['addon']['name']}:{name}" if addon.get("repeatable") else spec["addon"]["name"]
            for target in self.members(spec["targets"]["kind"], spec["targets"]):
                run = [f"AddonBinding/{part} on {self.name(*target)}/{s['name']}" for s in addon["flow"]]
                self.runs[(name, target)] = run
                for item in addon.get("delivers", []):
                    delivered[(item["capability"], target)].append(run[-1])
        for kind, name in self.objects:
            if self.defs.kinds[kind]["step"] == "image" and "image" in self.effective[(kind, name)]:
                step = self.name(kind, name)
                self.needs[step].add(step + "/image")
                self.needs[step + "/image"] |= set()
        hops, machines = collections.defaultdict(list), collections.defaultdict(list)
        for (name, target), run in self.runs.items():
            spec = bindings[name]
            addon = self.defs.addons[spec["addon"]["name"]]
            for before, after in zip(run, run[1:]):
                self.needs[after].add(before)
            first = self.needs[run[0]]
            first.add(self.name(*target))
            inputs = [spec.get("inputs", {})] + [o["inputs"] for o in spec.get("overrides", []) if self.covers(o["targets"], target[1], target[0])]
            objects = {k: v for i in inputs for k, v in i.get("objects", {}).items()}
            kinds = {i["name"]: i["kind"] for i in addon.get("inputs", {}).get("objects", [])}
            chosen = {k: self.object(kinds[k], v) for k, v in objects.items()}
            first |= {self.name(*o) for o in chosen.values()}
            first |= {f"Secret/{v}" for i in inputs for v in i.get("secrets", {}).values()}
            before = [f["bindingRef"] for i in inputs for f in i.get("from", {}).values()] + spec.get("dependsOn", {}).get("sameTargetRefs", [])
            first |= {self.runs[(b, target)][-1] for b in before if (b, target) in self.runs}
            first |= {r[-1] for b in spec.get("dependsOn", {}).get("allTargetRefs", []) for (n, _), r in self.runs.items() if n == b}
            for wanted in addon.get("requires", []):
                places = [chosen[wanted["onInput"]]] if "onInput" in wanted else [target]
                if wanted.get("onFleet") == "activeHub":
                    places = [self.hub(target)]
                elif wanted.get("onFleet") == "members":
                    places = self.members("KubernetesCluster", self.effective[target].get("members", {}))
                first |= {step for place in places for step in delivered[(wanted["capability"], place)]}
            if addon.get("role") == "releaseHop":
                hops[self.name(*target)].append(run[-1])
            if target[0] == "Machine":
                machines[self.name(*target)] += run[-1:]
        for user, _, capabilities, host in self.capabilities:
            for capability in capabilities:
                self.needs[self.name(*user)] |= set(delivered[(capability, self.object("Cluster", host))])
        clusters = {self.name(k, n) for k, n in self.objects if k in self.defs.serving("Cluster")}
        self.machines(clusters)
        for step, needs in self.needs.items():
            own = {h for t in needs for h in hops[t]}
            if step in clusters:
                needs |= {r for t in set(needs) for r in machines[t]}
            elif step not in own:
                needs |= own
        self.wire(bindings)

    def machines(self, clusters):
        """The networks of a provider (NETWORKS-38), and the step before an install: a new virtual machine
        (MACHINES-74) or the disk list of a host (MACHINES-79)."""
        for kind, name in [k for k in self.objects if k[0] == "Machine"]:
            spec, step = self.effective[(kind, name)], self.name(kind, name)
            hardware = spec.get("hardware", {})
            self.needs[step] |= {self.name(k, n) for (k, n), s in self.effective.items() if k == "Network"
                                 and "providerRef" in hardware and s.get("providerRef") == hardware["providerRef"]}
            if "providerRef" in hardware and "install" in spec["os"]:
                self.needs[step + "/allocate"] = set(self.needs[step])
                self.needs[step].add(step + "/allocate")
            elif hardware.get("rootDisk", {}).get("onInstall") == "overwrite":
                own = {n for c in clusters if step in self.needs[c] for n in self.needs[c] if not n.startswith("Machine/")}
                self.needs[step + "/inventory"] = self.needs[step] | {n for n in own if step not in self.before({n})}
                self.needs[step].add(step + "/inventory")

    def hub(self, target):
        """The cluster that serves a target: itself, or the active hub of a fleet."""
        return self.object("KubernetesCluster", self.effective[target]["hubs"]["activeClusterRef"]) if target[0] == "Fleet" else target

    # ---------------------------------------------------------- Git
    def wire(self, bindings):
        """Publication, engines, pairs and the transfer (engine, ENGINE-12 to ENGINE-34, ENGINE-58)."""
        last = {name: [r[-1] for (b, _), r in self.runs.items() if b == name] for name in bindings}
        for (kind, name), (_, doc) in self.objects.items():
            binding = self.effective[(kind, name)].get("addonBindingRef")
            if kind == "GitServer" and binding:
                self.needs[f"GitServer/{name}"] = (self.needs[f"GitServer/{name}"] - {f"AddonBinding/{binding}"}) | set(last[binding])
        managed = {n for k, n in self.objects if k == "GitServer" and self.selected(k, self.effective[(k, n)]) and "extension" in self.effective[(k, n)]}
        bootstrap = self.before({f"GitServer/{n}" for n in managed})
        early = self.before({self.name(k, n) for k, n in self.objects if k in self.defs.serving("Cluster")})  # ENGINE-58
        pairs, wiring, content = {}, {}, collections.defaultdict(set)
        for (kind, name) in [k for k in self.objects if k[0] == "GitOpsBinding"]:
            spec = self.effective[(kind, name)]
            wired = self.effective[("GitOpsEngine", spec["engineRef"])]
            engine, login = wired["addonBindingRef"], {f"Secret/{wired['readCredentialsRef']}"} if "readCredentialsRef" in wired else set()
            for target in self.members(spec["destination"]["kind"], spec["destination"]):
                cluster = self.hub(target)
                pair = f"GitOpsBinding/{name} on {self.name(*cluster)}"
                running = f"GitOpsEngine/{spec['engineRef']} on {self.name(*cluster)}"
                self.needs[running] = {self.runs[(engine, cluster)][-1]}
                self.needs[pair] = {running, f"GitRepository/{spec['repositoryRef']}/stage", f"GitRepository/{wired['repositoryRef']}", self.name(*target)} | login | self.needs[f"{kind}/{name}"]
                pairs[(spec["repositoryRef"], cluster)] = pair
                wiring[(spec["repositoryRef"], cluster)] = wired["repositoryRef"]
            del self.needs[f"{kind}/{name}"]
        for (name, target), run in self.runs.items():
            spec = bindings[name]
            if "gitOps" not in spec:
                continue
            repository = spec["gitOps"]["repositoryRef"]
            cluster = self.hub(target)
            waits = any(self.effective[("GitRepository", r)].get("serverRef") in managed for r in (repository, wiring[(repository, cluster)]))
            for step, declared in zip(run, self.defs.addons[spec["addon"]["name"]]["flow"]):
                if "k8s" not in declared or declared["k8s"].get("applyBy") == "bootwright":
                    continue
                if step in bootstrap or waits and step in early:
                    self.needs[step + "/adopt"] = {run[-1], pairs[(repository, cluster)]}
                    content[(repository, cluster)].add(step + "/adopt")
                else:
                    self.needs[step].add(pairs[(repository, cluster)])
                    content[(repository, cluster)].add(step)
        for kind, name in [k for k in self.objects if k[0] == "GitRepository"]:
            step = f"GitRepository/{name}"
            if any(r == name for r, _ in pairs):
                self.needs[step + "/stage"] = self.needs[step]
                self.needs[step] = {step + "/stage"} | {s for (r, _), steps in content.items() if r == name for s in steps}
        for (repository, cluster), steps in content.items():
            self.needs[pairs[(repository, cluster)] + "/activate"] = steps | {f"GitRepository/{repository}"}
        for name in bindings:
            self.needs.pop(f"AddonBinding/{name}", None)
        for name in [n for k, n in self.objects if k == "GitOpsEngine"]:
            del self.needs[f"GitOpsEngine/{name}"]

    def before(self, steps):
        """Everything that must end before one of these steps."""
        seen, open_ = set(), list(steps)
        while open_:
            for need in self.needs[open_.pop()] - seen:
                seen.add(need)
                open_.append(need)
        return seen

    def only(self, steps):
        """The same needs, through the objects that have no step of their own."""
        result = {}
        for step in steps:
            seen, open_, result[step] = set(), list(self.needs.get(step, ())), set()
            while open_:
                need = open_.pop()
                if need in steps:
                    result[step].add(need)
                elif need not in seen:
                    seen.add(need)
                    open_ += self.needs.get(need, ())
        return result


def recorded(path):
    """The steps and needs of a recorded plan."""
    needs = collections.defaultdict(set)
    for line in path.read_text().splitlines():
        if not line.startswith("#"):
            step, what, value = (line.split(" | ", 2) + ["", ""])[:3]
            needs[step]
            if what == "needs" and value != "-":
                needs[step].add(value)
    return dict(needs)


def compare(definitions, root, baseline):
    """The problems of one environment, the line about its silent objects and its summary."""
    plan = Plan(definitions, root)
    problems = plan.defs.problems + plan.problems
    if problems:
        return problems, "", f"{len(problems)} problems, no plan"
    plan.derive()
    old, silent = recorded(baseline) if baseline else None, plan.silent()
    steps = set(plan.needs) - set(silent)
    needs = plan.only(set(old) if old else steps)
    if old:
        problems += [f"the definitions give no step {s}" for s in sorted(set(old) - steps)]
        problems += [f"only the definitions give the step {s}" for s in sorted(steps - set(old))]
        for step in sorted(old):
            problems += [f"{step}: the definitions miss the need {n}" for n in sorted(old[step] - needs[step])]
            problems += [f"{step}: only the definitions need {n}" for n in sorted(needs[step] - old[step])]
    sorter, waves = graphlib.TopologicalSorter(needs), 0
    try:
        sorter.prepare()
        while sorter.is_active():
            waves += 1
            sorter.done(*sorter.get_ready())
    except graphlib.CycleError as error:
        problems.append("the needs form a cycle: " + " -> ".join(error.args[1]))
    kinds = collections.Counter(silent.values())
    about = f"{len(silent)} objects have no step of their own: {', '.join(f'{kind} {count}' for kind, count in sorted(kinds.items()))}"
    return problems, about, f"{len(needs)} steps, {sum(map(len, needs.values()))} needs, {waves} waves, {len(problems)} differences"


def main():
    args = argparse.ArgumentParser()
    args.add_argument("--apis", type=pathlib.Path, default=HERE / "apis")
    args.add_argument("--extension", type=pathlib.Path, action="append", default=[])
    args.add_argument("--addon", type=pathlib.Path, action="append", default=[])
    args.add_argument("--baseline", type=pathlib.Path)
    args.add_argument("objects", type=pathlib.Path, nargs="?")
    parser, args = args, args.parse_args()
    if args.baseline and not args.objects:
        parser.error("--baseline needs OBJECT_DIR")
    outside, addons = [p.resolve() for p in args.extension], [p.resolve() for p in args.addon]
    definitions = apis.Definitions(args.apis.resolve(), outside, addons)

    def of(root):
        """The definitions for an example: with those that it brings itself."""
        mine = apis.own(root)
        return apis.Definitions(args.apis.resolve(), outside + mine[0], addons + mine[1]) if any(mine) else definitions
    if args.objects:
        problems, about, summary = compare(of(args.objects), args.objects, args.baseline)
        print("\n".join(problems))
        if about:
            print(about)
            print(summary)
        return 1 if problems else 0
    checked = differ = 0
    for root in filter(pathlib.Path.is_dir, apis.EXAMPLES):
        baseline = (root.parent if root.name == "input-files" else root) / "plan.golden"
        if not baseline.is_file():
            continue
        name = baseline.parent.relative_to(HERE)
        problems, _, summary = compare(of(root), root, baseline)
        for problem in problems:
            print(f"{name}: {problem}")
        print(f"{name}: {summary}")
        checked, differ = checked + 1, differ + bool(problems)
    print(f"{checked} examples, {differ} differ")
    return 1 if differ or not checked else 0


if __name__ == "__main__":
    sys.exit(main())
