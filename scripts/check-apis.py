#!/usr/bin/env python3
"""Check the API definitions and objects written with them: the row `Definitions` of HARNESS-5.

    python3 -I scripts/check-apis.py [--apis DIR] [--specs DIR] [--extension DIR]... [--addon DIR]... [OBJECT_DIR]...

--specs is only read for what the definitions own: flows, diagnostics, the
fields that a rule names and the tables of add-ons.
--extension and --addon add the folder of one that lives elsewhere. Each
OBJECT_DIR is one environment; without one, all examples beside the definitions
are checked. The folders `extensions` and `addons` beside an `input-files` count
for that environment. Needs PyYAML and jsonschema.
It reads YAML as strictly as Bootwright does. This is a model of admission, not
a part of Bootwright: it runs no operation `validate`, and it cannot check a
`sha256`, which needs the archive. Exit status 1 when a check fails.
"""
import argparse
import copy
import pathlib
import re
import sys

import yaml
from jsonschema import Draft202012Validator

HERE = pathlib.Path(__file__).resolve().parent.parent
# In a runbook: the commands of a page, and the mark of a variable in a file.
BLOCK, MARK = re.compile(r"^```sh\n(.*?)^```$", re.S | re.M), re.compile(r"@@(?:base64:|json:)?([A-Z][A-Z0-9_]*)@@")
EXAMPLES = [*sorted((HERE / "apis/examples").glob("*/input-files")), *sorted((HERE / "apis/extensions").glob("*/examples/*"))]
LOADER = getattr(yaml, "CSafeLoader", yaml.SafeLoader)
# What every document has (objects). A definition can have a name in upper case.
ENVELOPE = {"type": "object", "additionalProperties": False, "required": ["apiVersion", "kind", "metadata", "spec"], "properties": {
    "apiVersion": {"type": "string"}, "kind": {"type": "string"}, "spec": {"type": "object"},
    "metadata": {"type": "object", "additionalProperties": False, "required": ["name"], "properties": {
        "name": {"type": "string"}, "labels": {"type": "object", "additionalProperties": {"type": "string"}}}}}}
LABEL = re.compile(r"[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?")
# The types of a value input, as YAML gives them.
VALUES = {"string": str, "integer": int, "boolean": bool, "object": dict, "list": list, "addressRanges": list, "addressPools": list, "networkAttachments": list}
# A field that a spec names: `spec.x`, `config.x`, `facts.x`, also with the kind before it or a value after it.
FIELD = re.compile(r"`(?:([A-Z][A-Za-z]+)\.)?(spec|config|facts)((?:\.(?!yaml\b)[A-Za-z][A-Za-z0-9]*(?:\[\])?)+)(?:: [^`]*)?`")


class Unreadable(Exception):
    """A file that OBJECTS-2 or OBJECTS-3 refuses."""


class Strict(LOADER):
    def construct_mapping(self, node, deep=False):
        keys = [key.value for key, _ in node.value]
        for key in keys:
            if key == "<<" or keys.count(key) > 1:
                raise Unreadable(f"{node.start_mark.line + 1}: " + ("a merge key" if key == "<<" else f"the key {key} stands twice"))
        for key, _ in node.value:
            if key.tag == "tag:yaml.org,2002:bool":  # Ansible reads YAML 1.1, where `no` and `on` are no text
                raise Unreadable(f"{key.start_mark.line + 1}: the key {key.value} is a truth value for a reader of YAML 1.1 (DEFINITIONS-28)")
        return super().construct_mapping(node, deep)


def read_all(path):
    text = path.read_text()
    try:
        # Only a text with one of these signs can have an anchor, an alias or a tag.
        for event in yaml.parse(text, LOADER) if re.search(r"(^|[\s\[{,])[&*!]", text, re.M) else ():
            if isinstance(event, yaml.AliasEvent) or getattr(event, "anchor", None) or getattr(event, "tag", None):
                raise Unreadable(f"{event.start_mark.line + 1}: an anchor, an alias or a tag")
        return list(yaml.load_all(text, Strict))
    except Unreadable as error:
        raise Unreadable(f"{path}:{error}") from None
    except yaml.YAMLError as error:
        raise Unreadable(f"{path}: {' '.join(str(error).split())[:200]}") from None


def read(path):
    documents = read_all(path)
    if len(documents) != 1:
        raise Unreadable(f"{path}: holds {len(documents)} documents, not one")
    return documents[0]


def envelope(document):
    """What is wrong with the outer fields of a document (OBJECTS-1)."""
    return [f"{error.json_path}: {error.message[:160]}" for error in Draft202012Validator(ENVELOPE).iter_errors(document)]


# ------------------------------------------------------------------ CEL, the part that x-rules use
class Missing(Exception):
    pass


class Rule:
    TOKEN = re.compile(r"\s*(?:(\d+)|'([^']*)'|([A-Za-z_]\w*)|(&&|\|\||==|!=|<=|>=|[!<>()\[\].,?:]))")
    WORDS = {"contains": lambda text, word: word in text, "startsWith": str.startswith, "endsWith": str.endswith}
    COMPARE = {
        "==": lambda a, b: a == b, "!=": lambda a, b: a != b, "<=": lambda a, b: a <= b, ">=": lambda a, b: a >= b,
        "<": lambda a, b: a < b, ">": lambda a, b: a > b, "in": lambda a, b: a in b,
    }

    def __init__(self, text):
        self.tokens, self.at, start, text = [], 0, 0, text.strip()
        while start < len(text):
            found = self.TOKEN.match(text, start)
            if not found:
                raise ValueError(f"cannot read the rule at: {text[start:]}")
            start = found.end()
            number, string, name, sign = found.groups()
            self.tokens.append(("value", int(number)) if number else ("value", string) if string is not None
                               else ("name", name) if name else ("sign", sign))
        self.run = self.choice()
        if self.at != len(self.tokens):
            raise ValueError(f"cannot read the rule after token {self.at}")

    def holds(self, value):
        return self.run({"self": value})

    def next_is(self, *signs):
        return self.at < len(self.tokens) and self.tokens[self.at] in [("sign", s) for s in signs] + [("name", s) for s in signs if s == "in"]

    def take(self, sign=None):
        if self.at == len(self.tokens):
            raise ValueError("it ends too early")
        token = self.tokens[self.at]
        if sign and token[1] != sign:
            raise ValueError(f"expected {sign}, found {token[1]}")
        self.at += 1
        return token

    def choice(self):
        test = self.either()
        if not self.next_is("?"):
            return test
        self.take(); yes = self.choice(); self.take(":"); no = self.choice()
        return lambda env: yes(env) if test(env) else no(env)

    def either(self):
        parts = [self.both()]
        while self.next_is("||"):
            self.take(); parts.append(self.both())
        return parts[0] if len(parts) == 1 else lambda env: any(p(env) for p in parts)

    def both(self):
        parts = [self.compare()]
        while self.next_is("&&"):
            self.take(); parts.append(self.compare())
        return parts[0] if len(parts) == 1 else lambda env: all(p(env) for p in parts)

    def compare(self):
        left = self.negate()
        if not self.next_is(*self.COMPARE):
            return left
        test, right = self.COMPARE[self.take()[1]], self.negate()
        return lambda env: test(left(env), right(env))

    def negate(self):
        if self.next_is("!"):
            self.take(); inner = self.negate()
            return lambda env: not inner(env)
        return self.members(self.primary())

    def primary(self):
        kind, value = self.take()
        if kind == "value":
            return lambda env: value
        if value == "(":
            inner = self.choice(); self.take(")")
            return inner
        if value == "[":
            items = []
            while not self.next_is("]"):
                items.append(self.choice())
                if self.next_is(","):
                    self.take()
            self.take()
            return lambda env: [i(env) for i in items]
        if value in ("true", "false"):
            return lambda env: value == "true"
        if value in ("has", "size") and self.next_is("("):
            self.take(); inner = self.choice(); self.take(")")
            if value == "size":
                return lambda env: len(inner(env))

            def has(env):
                try:
                    inner(env)
                    return True
                except Missing:
                    return False
            return has

        def variable(env):
            if value not in env:
                raise Missing(value)
            return env[value]
        return variable

    def members(self, box):
        while self.next_is("."):
            self.take(); name = self.take()[1]
            box = self.call(box, name) if self.next_is("(") else self.field(box, name)
        return box

    def field(self, box, name):
        def get(env):
            value = box(env)
            if not isinstance(value, dict) or name not in value:
                raise Missing(name)
            return value[name]
        return get

    def call(self, box, name):
        self.take("(")
        if name == "size":
            self.take(")")
            return lambda env: len(box(env))
        if name in self.WORDS:
            word = self.choice(); self.take(")")
            return lambda env: self.WORDS[name](box(env), word(env))
        item = self.take()[1]; self.take(","); test = self.choice(); self.take(")")

        def chosen(env):
            return [v for v in box(env) if test({**env, item: v})]
        return {"filter": chosen, "exists": lambda env: bool(chosen(env)),
                "all": lambda env: len(chosen(env)) == len(box(env))}[name]


# ------------------------------------------------------------------ interfaces
class Interfaces:
    """The contracts of apis/core/interfaces, each with what it inherits."""

    def __init__(self, folder):
        documents = {p.stem: read(p) for p in sorted(folder.glob("*.yaml"))}
        self.shared = {name + ".yaml": documents.pop(name)["$defs"] for name in ("types", "protocol")}
        self.own = {name: doc["spec"] for name, doc in documents.items()}
        self.example = read((folder / "examples/boot.yaml"))
        self.problems, self.used = [], {}
        self.all = {name: self.complete(name, self.inherited(name)) for name in self.own}

    def complete(self, name, spec):
        """With `inputsOf`, an operation also gets the inputs of another one. Each of them can be absent."""
        operations = spec["operations"]
        for operation, detail in operations.items():
            other = detail["inputsOf"]
            if other and other not in operations:
                self.problems.append(f"{name}.{operation}: `inputsOf` names {other}, which is no operation")
            elif other:
                detail["inputs"] = {**{k: {**v, "x-optional": True} for k, v in operations[other]["inputs"].items()}, **detail["inputs"]}
        return spec

    def inherited(self, name):
        spec = self.own[name]
        base = self.inherited(spec["extends"]) if "extends" in spec else {"operations": {}, "codes": [], "facts": [], "features": []}
        operations = {n: o for n, o in base["operations"].items() if n not in spec.get("without", [])}
        for absent in set(spec.get("without", [])) - set(base["operations"]):
            self.problems.append(f"{name}: it leaves out {absent}, which it does not inherit")
        for operation in spec.get("operations", []):
            old = operations.get(operation["name"], {})
            shapes = {side: {**old.get(side, {}), **{k: self.schema(name, v, f"{name}.{operation['name']}.{k}") for k, v in operation.get(side, {}).items()}}
                      for side in ("inputs", "outputs")}
            operations[operation["name"]] = {**{k: operation.get(k, old.get(k, False)) for k in ("optional", "pure", "inputsOf")}, "class": operation["class"],
                                             "points": operation.get("points", old.get("points", [])), **shapes}
        return {"operations": operations, "features": base["features"] + [f["name"] for f in spec.get("features", [])],
                "codes": base["codes"] + spec.get("codes", []), "facts": base["facts"] + spec.get("facts", [])}

    def schema(self, name, node, where, seen=()):
        """The schema without $ref. A name in `seen` is being resolved."""
        if isinstance(node, list):
            return [self.schema(name, n, where, seen) for n in node]
        if not isinstance(node, dict):
            return node
        rest = {k: self.schema(name, v, where, seen) for k, v in node.items() if k not in ("$ref", "$defs")}
        if "$ref" not in node:
            return rest
        file, _, shape = node["$ref"].partition("#/$defs/")
        inside = file or (name if name in self.shared else "")
        place = self.shared.get(inside) if inside else self.own[name].get("$defs", {})
        if place is None or shape not in place or (inside, shape) in seen:
            self.problems.append(f"{where}: {node['$ref']} leads nowhere")
            return rest
        if inside != "protocol.yaml":
            self.used.setdefault((inside or name, shape), set()).add(where.split(".")[0])
        return {**self.schema(inside or name, place[shape], where, seen + ((inside, shape),)), **rest}

    def bases(self, name):
        """An interface with those that it extends."""
        found = []
        while name in self.own and name not in found:
            found.append(name)
            name = self.own[name].get("extends")
        return found or [name]

    @staticmethod
    def closed(shapes, relaxed=False):
        return {"type": "object", "additionalProperties": False, "properties": shapes,
                "required": [n for n, s in shapes.items() if not (relaxed or s.get("x-optional"))]}

    def optional(self, interface):
        spec = self.all[interface]
        return {n for n, o in spec["operations"].items() if o["optional"]} | set(spec["features"])

    def check(self, kinds, specs):
        # Each schema once, as it is written: inlining it gives many copies of the same shapes.
        for shapes in [*self.shared.values(), *(spec.get("$defs", {}) for spec in self.own.values())]:
            Draft202012Validator.check_schema({"$defs": shapes})
        for operation in [o for spec in self.own.values() for o in spec.get("operations", [])]:
            for side in ("inputs", "outputs"):
                Draft202012Validator.check_schema(self.closed(operation.get(side, {})))
        for name, spec in self.all.items():
            for operation, detail in spec["operations"].items():
                for side in ("inputs", "outputs"):
                    self.shapes(detail[side], f"{name}.{operation}.{side}")
                    for value, shape in detail[side].items():
                        if "x-secret" in shape and (side == "inputs" or detail["pure"]):
                            self.problems.append(f"{name}.{operation}: {value} is a secret value where none can be")
            for fact in spec["facts"]:
                output = spec["operations"]["observe"]["outputs"].get(fact)
                if output is None:
                    self.problems.append(f"{name}: the fact {fact} is no output of `observe`")
                for kind, definition in kinds.items():
                    if name in definition["own"] and fact not in definition["facts"] and not (output or {}).get("x-optional"):
                        self.problems.append(f"{definition['path']}: the interface {name} needs the fact {fact}")
        for name, spec in self.own.items():
            for shape in spec.get("$defs", {}):
                if (name, shape) not in self.used:
                    self.problems.append(f"{name}: nothing uses the shape {shape}")
        for shape in self.shared["types.yaml"]:
            users = self.used.get(("types.yaml", shape), set())
            if len(users) < 2:
                self.problems.append(f"types.yaml: {shape} belongs into the file of {sorted(users) or 'no interface'}")
        self.call(kinds)
        if specs.is_dir():
            self.text(specs)

    def shapes(self, node, where):
        """Every object is closed or a map, and every value says what it is."""
        for name, shape in node.items():
            here = f"{where}.{name}"
            if "description" not in shape:
                self.problems.append(f"{here}: has no description")
            for inner in (shape, shape.get("items") or {}, shape.get("additionalProperties") or {}):
                if isinstance(inner, dict) and inner.get("type") == "object" and "additionalProperties" not in inner:
                    self.problems.append(f"{here}: is an open object")
                if isinstance(inner, dict) and inner.get("properties"):
                    self.shapes(inner["properties"], here)

    def call(self, kinds):
        """The example is a valid call of the operation that it names, for valid objects."""
        request, records = self.example["request"], self.example["records"]
        operation = self.all["MachineProvider"]["operations"][request["operation"]]
        ends = [r["phase"] in ("completed", "refused") for r in records]
        for what, schema, value in (
            ("request", self.schema("protocol.yaml", {"$ref": "#/$defs/Request"}, "protocol.yaml"), request),
            ("inputs", self.closed(operation["inputs"]), request["inputs"]), ("outputs", self.closed(operation["outputs"]), self.example["outputs"]),
            ("records", {"type": "array", "items": self.schema("protocol.yaml", {"$ref": "#/$defs/Record"}, "protocol.yaml")}, records),
        ):
            for error in Draft202012Validator(schema).iter_errors(value):
                self.problems.append(f"examples/boot.yaml: {what}{error.json_path[1:]}: {error.message[:160]}")
        for place, item in {"object": request["object"], **request["objects"]}.items():
            for error in Draft202012Validator(kinds[item["kind"]]["schema"]).iter_errors(item.get("spec", {})):
                self.problems.append(f"examples/boot.yaml: {place}{error.json_path[1:]}: {error.message[:160]}")
        if [r["point"] for r in records if "point" in r] != [p["name"] for p in operation["points"]]:
            self.problems.append("examples/boot.yaml: the records do not reach each point of the operation in its order (PROTOCOL-17)")
        if ends.count(True) != 1 or not ends[-1] or records[0]["phase"] != "loaded":
            self.problems.append("examples/boot.yaml: the records do not start with `loaded` and end with one final record")

    def text(self, specs):
        """The flows name operations that exist, and `codes` name core codes."""
        letters = {"P": "MachineProvider", "A": "ArtifactServer", "I": "MachineOS", "C": "KubernetesCluster", "G": "GitServer",
                   "E": "GitOpsEngine", "R": "Registry"}
        for letter, operation in re.findall(r"`([PAICGER])\.(\w+)`", (specs / "core/interfaces.md").read_text()):
            if operation not in self.all[letters[letter]]["operations"]:
                self.problems.append(f"specs/core/interfaces.md: {letters[letter]} has no operation {operation}")
        table = (specs / "lifecycle/dataflow.md").read_text().partition("### Where an input comes from\n")[2].partition("\n### ")[0]
        sources = {name for cell in re.findall(r"^\| (`[^|]*`) \|", table, re.M) for name in re.findall(r"`(\w+)`", cell)}
        inputs = {i: f"{n}.{o}" for n, s in self.own.items() for o, d in ((d["name"], d) for d in s.get("operations", [])) for i in d.get("inputs", {})}
        for name in sorted(set(inputs) - sources):
            self.problems.append(f"{inputs[name]}: lifecycle/dataflow.md does not say where the input {name} comes from (DATAFLOW-1)")
        for name in sorted(sources - set(inputs)):
            self.problems.append(f"lifecycle/dataflow.md: no operation has the input {name}")
        rows = set()
        for path in specs.rglob("*.md"):
            if not {"extensions", "addons"} & set(path.relative_to(specs).parts) and not path.name.endswith(".scenarios.md"):
                rows |= set(re.findall(r"^\| `([a-z]+\.[a-z-]+)` \| (?:refused|blocked|failed|note|waiting|usage|defect) \|", path.read_text(), re.M))
        for name, spec in self.own.items():
            for code in spec.get("codes", []):
                if not any(row == code or code.endswith(".*") and row.startswith(code[:-1]) for row in rows):
                    self.problems.append(f"{name}: no core spec defines the code {code}")


# ------------------------------------------------------------------ definitions
class Definitions:
    def __init__(self, root, outside=(), addons=()):
        self.problems, self.kinds, self.implementations, self.addons = [], {}, {}, {}
        self.common = read((root / "core/common.yaml"))["$defs"]
        self.folders = {p.name: p for p in sorted(root.glob("extensions/*")) if p.is_dir()} | {p.name: p for p in outside}
        self.outside, self.guests = {p.name for p in outside}, {p.name for p in addons}
        self.documents = {f"core/{p.relative_to(root / 'core')}": read(p) for p in self.files(root / "core")}
        for name, folder in self.folders.items():
            self.documents |= {f"extensions/{name}/{p.relative_to(folder)}": read(p) for p in self.files(folder)}
        self.extensions = {path.split("/")[1]: doc for path, doc in self.documents.items() if doc["kind"] == "Extension"}
        self.interfaces = Interfaces(root / "core/interfaces")
        for path, doc in self.documents.items():
            self.problems += [f"{path}: {wrong}" for wrong in envelope(doc)]
            if path.startswith("extensions/") and doc["kind"] not in ("Extension", "Implementation"):
                self.problems.append(f"{path}: an extension brings no {doc['kind']} (EXTENSIONS-22)")
        if self.problems:
            return
        for path, doc in self.documents.items():
            if doc["kind"] == "KindDefinition":
                spec, name = doc["spec"], doc["metadata"]["name"]
                by = spec.get("servedBy", [])
                self.kinds[name] = {
                    "schema": self.schema(path, spec["schema"]), "by": by, "path": path, "step": spec.get("step", "never"),
                    # The interface that has the kind's own name or role, with those that it extends.
                    "own": {b for e in by if "from" not in e for b in self.interfaces.bases(e["interface"])},
                    "facts": {f["name"] for f in spec.get("facts", [])}}
                if ("step" in spec) != (spec["location"] == "input"):
                    self.problems.append(f"{path}: only a kind of the input says when it has a step (`step`), and each of them does")
        for path, doc in self.documents.items():
            if doc["kind"] == "Implementation":
                spec, (_, extension, *folder) = doc["spec"], path.split("/")
                if folder[1:] != ["implementation.yaml"]:
                    self.problems.append(f"{path}: an implementation is in `<Interface>/implementation.yaml` (EXTENSIONS-22)")
                self.implementations[(folder[0], extension)] = {
                    "extension": extension, "interface": folder[0], "spec": spec, "path": path,
                    "config": {place: self.schema(path, s) for place, s in spec.get("config", {}).items()},
                    "resources": {r["type"]: {"schema": self.schema(path, r["config"]), "facts": {f["name"] for f in r.get("facts", [])}} for r in spec.get("resources", [])}}
        for path in [*sorted((root / "addons").glob("*/addon.yaml")), *(p / "addon.yaml" for p in addons)]:
            doc = read(path)
            self.addons[doc["metadata"]["name"]] = doc["spec"]

    @staticmethod
    def files(folder):
        return [p for p in sorted(folder.rglob("*.yaml")) if p.name not in ("common.yaml", "types.yaml", "protocol.yaml")
                and not {"shared", "examples", "tests", "roles"} & set(p.relative_to(folder).parts) and "kind" in (read(p) or {})]

    def shared(self, extension):
        """The shapes that the files of one extension share, by the name that a `$ref` gives them."""
        return {"shared/" + p.name: read(p)["$defs"] for p in (self.folders[extension] / "shared").glob("*.yaml")}

    def schema(self, path, node):
        shared = self.shared(path.split("/")[1]) if path.startswith("extensions/") else {}
        return self.inline(node, {**shared, "common.yaml": self.common, "": node.get("$defs", {})})

    def inline(self, node, files):
        """The schema without $ref."""
        if isinstance(node, list):
            return [self.inline(n, files) for n in node]
        if not isinstance(node, dict):
            return node
        rest = {k: {n: self.inline(s, files) for n, s in v.items()} if k == "properties" else self.inline(v, files)
                for k, v in node.items() if k not in ("$ref", "$defs")}
        if "$ref" not in node:
            return rest
        file, _, name = node["$ref"].partition("#/$defs/")
        inner = {**files, "": files[file]}
        return {**self.inline(inner[""][name], inner), **rest}

    def config(self, entry, place, resource=None):
        """The config schema of an implementation at a place, with that of the one it extends."""
        base = self.extended(entry)
        if resource:
            return (entry["resources"].get(resource) or base and base["resources"].get(resource) or {}).get("schema")
        own, base = entry["config"].get(place), base and base["config"].get(place)
        if own and base:
            return {**own, "required": base.get("required", []) + own.get("required", []), "properties": {**base["properties"], **own["properties"]},
                    "x-rules": base.get("x-rules", []) + own.get("x-rules", [])}
        return own or base

    def extended(self, entry):
        """The implementation of the same interface that another one names in `extends`."""
        return self.implementations.get((entry["interface"], entry["spec"].get("extends", {}).get("extension")))

    def family(self, interface, extension, wanted):
        """Whether an extension is the wanted one, or its implementation extends that one (OBJECTS-36)."""
        entry = self.implementations.get((interface, extension))
        return extension == wanted or bool(entry) and entry["spec"].get("extends", {}).get("extension") == wanted

    def kinds_of(self, entry):
        """The kinds whose objects name the extension of this implementation themselves, or belong to its cluster."""
        return entry["spec"].get("kinds") or [k for k, d in self.kinds.items() if any(e["interface"] == entry["interface"] and "from" not in e for e in d["by"])]

    def facts(self, kind):
        """The facts of a kind, with those that only one product has."""
        found = set(self.kinds[kind]["facts"])
        for entry in self.implementations.values():
            found |= {f["name"] for f in entry["spec"].get("facts", []) if f["kind"] == kind}
            if kind == "StorageResource":
                found |= {f for r in entry["resources"].values() for f in r["facts"]}
        return found

    def required(self, name):
        """An extension with all that it requires."""
        found, open_ = [], [name]
        while open_:
            one = open_.pop()
            if one not in found:
                found.append(one)
                open_ += [r["extension"] for r in self.extensions.get(one, {"spec": {}})["spec"].get("requires", [])]
        return found

    def has(self, schema, parts):
        """Whether the field path exists below the schema. A `config` has the fields of every type."""
        if not parts:
            return True
        if schema.get("x-config"):
            return any(self.has(s, parts) for e in self.implementations.values() for s in [*e["config"].values(), *(r["schema"] for r in e["resources"].values())])
        if schema.get("type") == "array":
            return self.has(schema["items"], parts)
        for option in [schema] + [o for key in ("allOf", "anyOf", "oneOf") for o in schema.get(key, [])]:
            fields, more = option.get("properties", {}), option.get("additionalProperties")
            if parts[0] in fields and self.has(fields[parts[0]], parts[1:]) or isinstance(more, dict) and self.has(more, parts[1:]):
                return True
            if option.get("type") == "object" and not fields and more in (None, True):
                return True
        return False

    def pages(self, specs):
        """The spec files with their names in the tree, also those of an extension from another folder."""
        found = {p: p.relative_to(specs) for p in sorted(specs.rglob("*.md"))}
        for name in sorted(self.outside):
            found |= {p: pathlib.Path("extensions", name, p.relative_to(self.folders[name] / "specs")) for p in sorted((self.folders[name] / "specs").rglob("*.md"))}
        return found

    def cited(self, specs):
        """A field that a spec names exists."""
        for path, place in self.pages(specs).items():
            if path.name.endswith(".scenarios.md"):
                continue
            for kind, start, rest in sorted(set(FIELD.findall(re.sub(r"^```.*?^```", "", path.read_text(), flags=re.S | re.M)))):
                parts, name = rest.replace("[]", "").split(".")[1:], f"{kind and kind + '.'}{start}{rest}"
                if kind and kind not in self.kinds:
                    if place.parts[0] not in ("extensions", "addons"):
                        self.problems.append(f"{place}: {name}: {kind} is no kind")
                elif start == "config":
                    if not self.has({"x-config": True}, parts):
                        self.problems.append(f"{place}: no definition has the field {name}")
                elif not any(parts[0] in self.facts(k) if start == "facts" else self.has(self.kinds[k]["schema"], parts) for k in ([kind] if kind else self.kinds)):
                    self.problems.append(f"{place}: no definition has the field {name}")

    def listed(self, specs):
        """The tables of add-ons in the specs say what the descriptors say, and hold each add-on once."""
        found = []
        for path, place in self.pages(specs).items():
            if place.parts[0] not in ("addons", "extensions"):
                continue
            columns = []
            for line in path.read_text().splitlines():
                cells = [c.strip() for c in line.strip().strip("|").split("|")] if line.startswith("|") else []
                if not cells or cells[0] == "Add-on":
                    columns = [c.strip("`").removeprefix("spec.").lower() for c in cells]
                elif columns and cells[0].startswith("`"):
                    name = cells[0].strip("`")
                    found.append(name)
                    spec = self.addons.get(name)
                    if not spec:
                        self.problems.append(f"{place}: the add-on {name} does not exist")
                        continue
                    says = dict(zip(columns, cells))
                    target = spec["target"]["kind"] + (f" ({spec['target']['extension']})" if "extension" in spec["target"] else "") + (", repeatable" if spec.get("repeatable") else "")
                    true = {"target": target, "role": spec.get("role", ""), **{
                        key: sorted(entry["capability"] for entry in spec.get(key, [])) for key in ("requires", "delivers")}}
                    for key in true.keys() & says.keys():
                        spans = re.findall(r"`([^`]+)`", says[key])
                        if (says[key] if key == "target" else "".join(spans) if key == "role" else sorted(spans)) != true[key]:
                            self.problems.append(f"{place}: {name}: `{key}` is {says[key] or 'empty'}, the descriptor says {true[key]}")
        for name in sorted(set(self.addons) - self.guests):
            if found.count(name) != 1:
                self.problems.append(f"the add-on {name} is in {found.count(name)} tables of the specs, not in one")

    def serving(self, name):
        """The kinds that a kind name or an interface name stands for."""
        return {k for k, d in self.kinds.items() if k == name or name in d["own"]}

    def check(self, specs):
        if self.problems:
            return
        self.interfaces.check(self.kinds, specs)
        self.cited(specs)
        self.listed(specs)
        self.problems += self.interfaces.problems
        types = {t for e in self.implementations.values() for t in e["resources"]}
        for path, doc in self.documents.items():
            own = self.kinds[doc["kind"]]["schema"]
            for error in Draft202012Validator(own).iter_errors(doc["spec"]):
                self.problems.append(f"{path}: {error.json_path}: {error.message[:160]}")
        if self.problems:
            return
        self.packages()
        Draft202012Validator.check_schema({"$defs": self.common})
        for name, kind in self.kinds.items():
            Draft202012Validator.check_schema(self.documents[kind["path"]]["spec"]["schema"])
            self.node(kind["schema"], name, None, True, types)
        for entry in self.implementations.values():
            interface = entry["interface"]
            contract = self.interfaces.all.get(interface)
            if not contract or interface in {s.get("extends") for s in self.interfaces.own.values()}:
                self.problems.append(f"{entry['path']}: {interface} is no interface that an extension implements")
                continue
            if entry["spec"]["interfaceVersion"] != self.interfaces.own[interface]["version"]:
                self.problems.append(f"{entry['path']}: the interface {interface} has another version")
            optional, features = self.interfaces.optional(interface), set(entry["spec"].get("features", []))
            if features - optional:
                self.problems.append(f"{entry['path']}: unknown features {sorted(features - optional)}")
            sort = {f: entry["spec"][f] for f in ("machines", "mediaBy", "emulated") if f in entry["spec"]}
            fits = "machines" in sort and ("mediaBy" in sort) == ("boot" in features) and (not sort.get("emulated") or sort["machines"] == "physical")
            if not (fits if interface == "MachineProvider" else not sort):
                self.problems.append(f"{entry['path']}: `machines`, `mediaBy` and `emulated` do not fit its interface")
            if interface == "MachineProvider" and not {"boot", "clone"} & features or "clone" in features and sort.get("machines") != "created":
                self.problems.append(f"{entry['path']}: a provider starts its machines from a medium (`boot`), or creates them from a template (`clone`) (PROVIDERS-65)")
            if "startsOnCreation" in features and "clone" not in features:
                self.problems.append(f"{entry['path']}: only a provider with `clone` has the feature `startsOnCreation` (PROVIDERS-66)")
            if (sort.get("mediaBy") == "url") != ("trustMedia" in features):
                self.problems.append(f"{entry['path']}: a provider has the feature `trustMedia` exactly with `mediaBy: url` (MACHINES-76)")
            self.served(entry, contract)
            has = {n for n, o in contract["operations"].items() if not o["optional"]} | features
            for field in ("exclusive", "limits", "provesStop"):
                unknown = set(entry["spec"].get(field, [])) - has
                if unknown:
                    self.problems.append(f"{entry['path']}: {field} names operations that it does not have: {sorted(unknown)}")
            calm = {o for o in entry["spec"].get("provesStop", []) if o in has and contract["operations"][o]["class"] == "read"}
            if calm:
                self.problems.append(f"{entry['path']}: provesStop names operations that change nothing: {sorted(calm)} (SAFETY-67)")
            group = self.interfaces.own[interface].get("hosts")
            if not entry["spec"].get("rights") and not entry["spec"].get("extends"):
                self.problems.append(f"{entry['path']}: has no `rights`, so none of its calls reaches a machine or a product (PROTOCOL-12)")
            for right in entry["spec"].get("rights", []):
                gives = {"network", "root", group} | ({"cluster"} if self.reaches_cluster(entry, contract) else set()) | ({"host"} if right.get("operations") == ["leftovers"] else set())
                if right["name"] not in gives:
                    self.problems.append(f"{entry['path']}: the right {right['name']} is for something that its interface and its fields do not give")
                wrong = {o for o in right.get("operations", []) if o not in has or contract["operations"][o]["pure"]}
                if wrong:
                    self.problems.append(f"{entry['path']}: the right {right['name']} is for operations that it does not have or that are pure: {sorted(wrong)}")
            for place, schema in entry["config"].items():
                Draft202012Validator.check_schema(entry["spec"]["config"][place])
                self.node(schema, f"{entry['extension']}:{place}", None, True, types)
                if not self.has(self.kinds.get(place.split(".")[0], {"schema": {}})["schema"], place.replace("[]", "").split(".")[2:]):
                    self.problems.append(f"{entry['path']}: the kind of {place} has no such field")
            for kind, resource in entry["resources"].items():
                Draft202012Validator.check_schema(resource["schema"])
                self.node(resource["schema"], f"{entry['extension']}:{kind}", None, True, types)
        for name, spec in self.addons.items():
            for error in Draft202012Validator(self.kinds["Addon"]["schema"]).iter_errors(spec):
                self.problems.append(f"add-on {name}: {error.json_path}: {error.message[:160]}")
            self.own_entries(name, self.kinds["Addon"]["schema"], spec, spec, "spec")

    def reaches_cluster(self, entry, contract):
        """An operation gets a `Target`, or a field of `config` or of a kind that it serves names a Kubernetes cluster."""
        named = [*entry["config"].values(), *(self.kinds[k]["schema"] for k in self.kinds_of(entry) if k in self.kinds)]
        return entry["interface"] == "KubernetesCluster" or any("target" in o["inputs"] for o in contract["operations"].values()) or any(
            "'x-ref': 'KubernetesCluster'" in str(schema) for schema in named)

    def packages(self):
        """What EXTENSIONS-3 and EXTENSIONS-6 ask of an extension and of all of them together."""
        speaks = self.interfaces.shared["protocol.yaml"]["Request"]["properties"]["protocol"]["const"]
        tools = {}
        for name, folder in self.folders.items():
            if name not in self.extensions:
                self.problems.append(f"extensions/{name}: has no extension.yaml")
                continue
            doc, path = self.extensions[name], f"extensions/{name}/extension.yaml"
            spec = doc["spec"]
            idle = not any(e["extension"] == name for e in self.implementations.values()) and not any(
                r["extension"] == name for d in self.extensions.values() for r in d["spec"].get("requires", []))
            stated = {right["name"] for e in self.implementations.values() if e["extension"] == name for right in e["spec"].get("rights", [])}
            for wrong, message in (
                (doc["metadata"]["name"] != name, f"is in the folder {name} and has the name {doc['metadata']['name']}"),
                (name == "core", "has the reserved name core (EXTENSIONS-22)"),
                (misplaced(folder, self.interfaces.own), f"holds what the layout of an extension does not have: {misplaced(folder, self.interfaces.own)} (EXTENSIONS-22)"),
                (spec.get("protocol") != speaks, f"speaks the protocol {spec.get('protocol')}, not {speaks}"),
                (idle and name not in self.outside, "implements no interface, and no extension requires it"),
                (not (folder / "README.md").is_file(), "has no README.md"),
                (rights_in(folder / "README.md") not in (None, stated), f"needs the rights {sorted(stated)}, and its README.md names others"),
                (any(name in self.required(r["extension"]) for r in spec.get("requires", [])), "requires itself through another one"),
            ):
                if wrong:
                    self.problems.append(f"{path}: {message}")
            for need in spec.get("requires", []):
                other = self.extensions.get(need["extension"])
                if not other:
                    self.problems.append(f"{path}: requires the extension {need['extension']}, which does not exist")
                elif not within(other["spec"]["version"], need["version"]):
                    self.problems.append(f"{path}: requires {need['extension']} {need['version']}, and it is {other['spec']['version']}")
        for entry in self.implementations.values():
            for tool in entry["spec"].get("tools", []):
                if tools.setdefault(tool["name"], entry["extension"]) != entry["extension"]:
                    self.problems.append(f"{entry['path']}: the client tool {tool['name']} belongs to {tools[tool['name']]} (EXTENSIONS-3)")
        for path, doc in self.documents.items():
            if doc["kind"] in ("KindDefinition", "Implementation", "InterfaceDefinition"):
                place = pathlib.PurePosixPath(path)
                folder = place.parent.name if doc["kind"] == "Implementation" else place.stem
                if folder != doc["metadata"]["name"]:
                    self.problems.append(f"{path}: holds the name {doc['metadata']['name']}")

    def served(self, entry, contract):
        """The kinds, fields and the other implementation that an implementation names."""
        spec, path, interface = entry["spec"], entry["path"], entry["interface"]
        named, base = spec.get("extends"), self.extended(entry)
        by_cluster = {k for k, d in self.kinds.items() if any(e["interface"] == interface for e in d["by"])}
        if ("kinds" in spec) != (interface == "StorageObject"):
            self.problems.append(f"{path}: an implementation of `StorageObject` names its `kinds`, and no other one does")
        for kind in sorted(set(spec.get("kinds", [])) - by_cluster):
            self.problems.append(f"{path}: {interface} does not serve the kind {kind}")
        kinds, types = self.kinds_of(entry), set(entry["resources"]) | set(base["resources"] if base else ())
        if entry["resources"] and "StorageResource" not in kinds:
            self.problems.append(f"{path}: has `resources` and does not serve `StorageResource`")
        for tool in spec.get("tools", []):
            field = tool.get("versionFrom", "").split(".")[1:]
            for kind in kinds:
                if field and not self.has(self.kinds[kind]["schema"], field):
                    self.problems.append(f"{path}: `versionFrom` of {tool['name']} names no field of {kind}: {tool['versionFrom']}")
        for value in spec.get("produces", []):
            for kind in set(value.get("kinds", [])) - set(kinds) - types:
                self.problems.append(f"{path}: {value['name']} is produced for {kind}, which it does not serve")
            if "public" in value and value["type"] != "usernamePassword":
                self.problems.append(f"{path}: {value['name']} is a {value['type']}, which has no `public` part (SECRETS-100)")
            for kind in sorted(value.get("kinds", kinds)) if "into" in value else []:
                native, config = self.kinds.get(kind, self.kinds["StorageResource"])["schema"], self.config(entry, f"{kind}.spec.config", kind if kind in types else None)
                field = {**native, "properties": {**native["properties"], "config": config or {}}}
                for part in value["into"].split("."):
                    field = field.get("properties", {}).get(part, {})
                if field.get("x-ref") != "Secret" or value["type"] not in field["x-secret"]:
                    self.problems.append(f"{path}: `into` of {value['name']} names no field of {kind} for a Secret of the type {value['type']} (SECRETS-97)")
        for fact in spec.get("facts", []):
            if fact["kind"] not in kinds or fact["name"] in self.kinds[fact["kind"]]["facts"]:
                self.problems.append(f"{path}: the fact {fact['name']} is for a kind that it does not serve, or the kind has it already")
        if not named:
            return
        near = self.required(entry["extension"])
        for wrong, message in (
            (not base, f"extends the {interface} of {named['extension']}, which does not exist"),
            (named["extension"] not in near, f"extends an implementation of {named['extension']}, which its extension does not require"),
            (base and "extends" in base["spec"], "extends one that extends another one (INTERFACES-12)"),
            (base and any(spec.get(f) != base["spec"].get(f) for f in ("machines", "mediaBy") if f != "mediaBy" or "boot" not in named.get("operations", [])),
             "has another `machines` or `mediaBy` than the implementation that it extends"),
            (set(named.get("operations", [])) - set(contract["operations"]), f"names operations that its interface lacks: {sorted(set(named.get('operations', [])) - set(contract['operations']))}"),
        ):
            if wrong:
                self.problems.append(f"{path}: {message}")
        inherited = set(spec.get("features", [])) - set(named.get("operations", [])) - set(base["spec"].get("features", []) if base else [])
        for feature in sorted(inherited & set(contract["operations"])):
            self.problems.append(f"{path}: the feature {feature} is neither its own operation nor one of the implementation that it extends")
        for place in entry["config"].keys() & (base["config"].keys() if base else set()):
            both = entry["config"][place].get("properties", {}).keys() & base["config"][place].get("properties", {}).keys()
            if both:
                self.problems.append(f"{path}: {place} has fields of the implementation that it extends: {sorted(both)}")

    def own_entries(self, name, schema, value, spec, path):
        """Each name in an add-on that must be an entry of the add-on itself."""
        if isinstance(value, dict):
            for key, child in value.items():
                inner = (schema.get("properties") or {}).get(key) or schema.get("additionalProperties")
                if isinstance(inner, dict):
                    self.own_entries(name, inner, child, spec, f"{path}.{key}")
        elif isinstance(value, list):
            for number, child in enumerate(value):
                self.own_entries(name, schema.get("items", {}), child, spec, f"{path}[{number}]")
        else:
            paths = schema.get("x-ref-entry", [])
            paths = [paths] if isinstance(paths, str) else paths
            if paths and all(p.startswith("self:") for p in paths) and not any(
                    value in (item.get("name") for entries in Environment.follow(spec, p[5:]) for item in entries) for p in paths):
                self.problems.append(f"add-on {name}: {path}: {value} is no entry of {', '.join(paths)}")

    def node(self, node, where, change, top, types):
        change = node.get("x-change", change)
        reference = node.get("x-ref")
        for wrong, message in (
            (not top and "description" not in node, "has no description"),
            (not change, "has no change class"),
            (node.get("type") == "object" and not node.get("x-config") and "additionalProperties" not in node, "is an open object"),
            (reference == "Secret" and "x-secret" not in node, "names a Secret without its types"),
            ("x-login" in node and node.get("x-secret") != ["usernamePassword"], "has `x-login` on another Secret type than `usernamePassword`"),
            (re.search(r"\(\?[=!<P]|\\[1-9uU]", node.get("pattern", "")), "has a `pattern` that Go cannot compile"),
            ("x-in-place" in node and (reference != "Secret" or node["x-in-place"] not in ("object", "kind")), "has a wrong `x-in-place`"),
            (node.get("x-exclusive", True) not in (True, "host"), "has an unknown value of `x-exclusive`"),
            (node.get("x-exclusive") == "host" and (reference or node.get("type") != "string"), "compares hosts, but is no address"),
            (reference and reference != ".kind" and reference not in self.kinds, f"refers to an unknown kind {reference}"),
            (set(node.get("x-kind", [])) - set(self.kinds), f"names unknown kinds in `x-kind`: {sorted(set(node.get('x-kind', [])) - set(self.kinds))}"),
            ((reference == "StorageResource") != ("x-ref-type" in node) or node.get("x-ref-type", None) not in types | {None}, "has a wrong `x-ref-type`"),
        ):
            if wrong:
                self.problems.append(f"{where}: {message}")
        for rule in node.get("x-rules", []):
            try:
                Rule(rule["rule"])
            except (ValueError, IndexError, SyntaxError) as error:
                self.problems.append(f"{where}: the rule `{rule['rule']}` does not parse: {error}")
        for name, child in (node.get("properties") or {}).items():
            inner = child.get("items") or {}
            if re.search(r"(?<!output)Refs?$", name) and not {"x-ref", "x-ref-entry"} & (set(child) | set(inner)):
                self.problems.append(f"{where}.{name}: is a reference without x-ref")
            self.node(child, f"{where}.{name}", change, False, types)
        for branch in node.get("oneOf", []) + node.get("anyOf", []):
            if "properties" in branch:
                self.node(branch, where, change, True, types)
        if isinstance(node.get("items"), dict):
            self.node(node["items"], where + "[]", change, True, types)
        if isinstance(node.get("additionalProperties"), dict) and "properties" in node["additionalProperties"]:
            self.node(node["additionalProperties"], where + ".<key>", change, True, types)


LAYOUT = {"extension.yaml", "README.md", "shared", "python", "specs", "knowledge", "examples", "tests"}


def misplaced(folder, interfaces):
    """What the layout of an extension does not have, and the folders of `shared/` that are no part of a collection."""
    return sorted({p.name for p in folder.iterdir()} - LAYOUT - set(interfaces)
                  | {f"shared/{p.name}" for p in (folder / "shared").glob("*") if p.is_dir() and p.name not in ("roles", "plugins")})


def rights_in(readme):
    """The rights that the row `Rights` of a README.md explains, each as `name`: and why."""
    if not readme.is_file():
        return None
    row = next((line for line in readme.read_text().splitlines() if line.startswith("| Rights |")), "")
    return set(re.findall(r"`(network|cluster|machine|members|host|root)`: ", row))


def within(version, wanted):
    """Whether a version is in a range such as `>=1.2.0 <2.0.0`."""
    def number(text):
        return [int(n) for n in text.split("-")[0].split(".")]
    compare = {">=": lambda a, b: a >= b, "<=": lambda a, b: a <= b, ">": lambda a, b: a > b, "<": lambda a, b: a < b, "=": lambda a, b: a == b, "": lambda a, b: a == b}
    return all(compare[sign](number(version), number(bound)) for sign, bound in re.findall(r"(>=|<=|>|<|=|)\s*(\d+\.\d+\.\d+\S*)", wanted))


# ------------------------------------------------------------------ objects of one environment
def without_null(value):
    if isinstance(value, dict):
        return {k: without_null(v) for k, v in value.items() if v is not None}
    return [without_null(v) for v in value] if isinstance(value, list) else value


def form(schema, value):
    """The part of the definition that holds for this object: `then` when Bootwright runs it, else `else`."""
    return schema.get("then" if value.get("managed", True) else "else", {}).get("properties", {}) if "if" in schema else {}


def with_defaults(own, defaults):
    result = copy.deepcopy(own)
    for key, value in defaults.items():
        if key not in result:
            result[key] = copy.deepcopy(value)
        elif isinstance(result[key], dict) and isinstance(value, dict):
            result[key] = with_defaults(result[key], value)
    return result


def variables(top, book, names):
    """The pages below one start page: each variable gets a value there or on a page, and no value of the start page stands elsewhere."""
    where, start = top.relative_to(book.parents[2]), (top / "README.md").read_text()
    folder = top / "build" if top == book else top
    texts = {p: p.read_text() for p in sorted(folder.rglob("*")) if p.is_file() and p not in (top / "README.md", top / "functions.sh")}
    commands = "".join(BLOCK.findall(start) + [block for p, text in texts.items() if p.suffix == ".md" for block in BLOCK.findall(text)])
    needed = " ".join(" ".join(one) for one in re.findall(r"^(?:need|page \S+) ((?:[A-Z0-9_ ]|\\\n)+)|\$\((?:raw|as_file|encode \w+) ([A-Z0-9_]+)\)", commands, re.M))
    used = {*re.findall(r"\$\{?([A-Z][A-Z0-9_]+)", commands), *re.findall(r"[A-Z][A-Z0-9_]+", needed), *(name for text in texts.values() for name in MARK.findall(text))}
    given = {"HOME", "HERE", "ANSWER", *re.findall(r"\b([A-Z][A-Z0-9_]*)=", commands), *re.findall(r"\b(?:take|secret|made) @?([A-Z][A-Z0-9_]*)", commands), *(["PASS"] if "\nnew_pass\n" in commands else [])}
    bad = [f"{where}: nothing gives a value to {name} (RUNBOOK-11)" for name in sorted(used - given)]
    for name, value in re.findall(r"^([A-Z][A-Z0-9_]*)=([^$\s]\S*)", "".join(BLOCK.findall(start)), re.M):
        if len(value) > 3 and value not in names and name != "ENVIRONMENT":  # the name of an object is no value
            bad += [f"{p.relative_to(book.parents[2])}: it shows the value of {name} (RUNBOOK-37)" for p, text in texts.items() if value in text]
    return bad


def own(root):
    """The extensions and add-ons of others that an example brings beside its input."""
    beside = root.resolve().parent if root.name == "input-files" else root.resolve()
    return [[p for p in sorted((beside / part).glob("*")) if p.is_dir()] for part in ("extensions", "addons")]


def runbooks(definitions, apis):
    """Each shipped implementation can write its part of a runbook, and the runbook of an example fits its input."""
    bad = [f"extensions/{name}/{interface}: it lacks the feature `runbook` (EXTENSIONS-26)" for (interface, name), one in definitions.implementations.items() if name not in definitions.outside and "runbook" not in one["spec"].get("features", [])]
    bad += [f"extensions/{name}/{interface}: it has its own changing operations and no own `runbook` (INTERFACES-12)" for (interface, name), one in definitions.implementations.items()
            if name not in definitions.outside and (anew := set(one["spec"].get("extends", {}).get("operations", []))) & {"act", "undo", "prepare", "power", "boot"} and "runbook" not in anew]
    for book in sorted(apis.glob("examples/*/input-files/runbook")):
        root, what = book.parent, str(book.relative_to(apis))
        authored = [d for p in root.rglob("*.yaml") if book not in p.parents for d in read_all(p)]
        kept, key = read_all(book / "input.yaml"), lambda d: (d["kind"], d["metadata"]["name"])
        if sorted(authored, key=key) != sorted(kept, key=key):
            bad.append(f"{what}/input.yaml is not the input beside it (STATE-127)")
        pages = {str(p.relative_to(book / "build").with_suffix("")) for p in (book / "build").glob("*/*.md")}
        plan = {line.split(" | ")[0].split("#")[0] for line in (root.parent / "plan.golden").read_text().splitlines() if line and not line.startswith("#")}
        first = (book / "README.md").read_text()
        told = {step for step in plan if step.startswith("Secret/") and f"| `{step[7:]}` |" in first}  # a Secret has its place on the start page
        if pages | told != plan:
            bad.append(f"{what}: these steps have no page, or these pages no step: {sorted((pages | told) ^ plan)} (RUNBOOK-5)")
        for top in (book, *sorted((book / "changes").glob("*"))):
            bad += variables(top, book, {step.partition("/")[2] for step in plan})
        for page in book.rglob("*.md"):
            for target in re.findall(r"\]\(([^)#]+)", page.read_text()):
                there = (page.parent / target).resolve()
                change = book / "changes" in page.parents and book / "changes" / page.relative_to(book).parts[1]
                if not there.exists():
                    bad.append(f"{page.relative_to(apis)}: the link {target} leads nowhere")
                if change and change.resolve() not in there.parents:
                    bad.append(f"{page.relative_to(apis)}: a change leads to a page that can be rewritten: {target} (RUNBOOK-31)")
            for name in re.findall(r"(?:\$\(fill |\"\$HERE/)([A-Za-z0-9/._-]+)", page.read_text()):
                if not (page.with_suffix("") / name).is_file():
                    bad.append(f"{page.relative_to(apis)}: the file {name} is missing")
    print("\n".join(bad))
    return len(bad)


class Environment:
    def __init__(self, definitions, root):
        self.defs, self.root, self.problems, self.objects, self.references = definitions, root, [], {}, 0
        self.capabilities = []
        for path in sorted(root.rglob("*.yaml")):
            if path.relative_to(root).parts[0] == "runbook":  # it is written from the input (INPUT-3)
                continue
            self.path, documents = path.relative_to(root), read_all(path)
            if len(documents) > 1 and {d.get("kind") for d in documents if isinstance(d, dict)} != {"Secret"}:
                self.bad("holds more than one object, and not only Secrets (OBJECTS-4)")
            for doc in documents:
                wrong = envelope(doc)
                if not wrong and not LABEL.fullmatch(doc["metadata"]["name"]):
                    wrong = [f"the name {doc['metadata']['name']} is no DNS label (OBJECTS-7)"]
                for message in wrong:
                    self.bad(message)
                if wrong:
                    continue
                key = (doc["kind"], doc["metadata"]["name"])
                if key in self.objects:
                    self.bad(f"{'/'.join(key)} is already in {self.objects[key][0]} (OBJECTS-5)")
                self.objects[key] = (self.path, doc)
        self.path = "Environment"
        if [k for k, _ in self.objects].count("Environment") != 1:
            self.bad("there is not exactly one (ENVIRONMENT-1)")
        clusters = {}
        for kind, name in [k for k in self.objects if k[0] in definitions.serving("Cluster")]:
            self.path = self.objects[(kind, name)][0]
            if clusters.setdefault(name, kind) != kind:
                self.bad(f"the {clusters[name]} {name} has the same name (OBJECTS-8)")
        self.environment = next((d["spec"] for (k, _), (_, d) in self.objects.items() if k == "Environment"), {})
        defaults = self.environment.get("defaults", {})
        self.effective = {}
        for key, (_, doc) in self.objects.items():
            # A default never fills a field that the form of the object excludes (ENVIRONMENT-22).
            shut = form(definitions.kinds.get(key[0], {"schema": {}})["schema"], doc["spec"])
            fill = {k: v for k, v in defaults.get(key[0], {}).items() if shut.get(k) is not False}
            self.effective[key] = without_null(with_defaults(doc["spec"], fill))

    def bad(self, message):
        self.problems.append(f"{self.path}: {message}")

    def check(self):
        if self.problems:
            return
        for self.key, (self.path, doc) in self.objects.items():
            kind, name = self.key
            definition = self.defs.kinds.get(kind)
            if not definition or doc["apiVersion"] != "bootwright.io/v1alpha1":
                self.bad(f"unknown kind {doc['apiVersion']} {kind}")
                continue
            self.kind, self.spec = kind, self.effective[(kind, name)]
            errors = list(Draft202012Validator(definition["schema"]).iter_errors(self.spec))
            for error in errors:
                self.bad(f"{error.json_path}: {error.message[:180]}")
            if not errors and self.supported():
                self.value(definition["schema"], self.spec, "spec", [])
        if not self.problems:
            self.bindings()
            self.members_once()
            self.abilities()
            self.filled = self.fillers()
        self.path = "Environment"
        for kind, partial in self.environment.get("defaults", {}).items():
            if kind not in self.defs.kinds:
                self.bad(f"defaults for the unknown kind {kind}")
            elif {"extension", "config"} & set(partial):
                self.bad(f"the defaults of {kind} choose an extension or hold a `config` (ENVIRONMENT-21)")
            else:
                self.defaulted(self.defs.kinds[kind]["schema"], partial, kind)

    def defaulted(self, schema, value, path):
        """No default fills a field that only its object may state (`x-explicit`)."""
        for name, child in value.items() if isinstance(value, dict) else ():
            inner = (schema.get("properties") or {}).get(name)
            if inner is None or inner.get("x-explicit"):
                self.bad(f"the default {path}.{name} is for no field, or for one that only the object states")
            else:
                self.defaulted(inner, child, f"{path}.{name}")

    def selected(self, kind, spec):
        """The interface and the name of the extension that serve an object (OBJECTS-34). None: others run it."""
        interface, by = self.product(kind, spec) or (None, {})
        return (interface, by["extension"]) if by.get("managed", True) and by else None

    def product(self, kind, spec):
        """The interface, and the object that names the extension: the object itself or the one it belongs to."""
        for entry in self.defs.kinds[kind]["by"]:
            by = self.along(kind, spec, entry["from"].split(".")) if "from" in entry else spec
            if by.get("extension"):
                return entry["interface"], by
        return None

    def along(self, kind, spec, path):
        """The object at the end of a path of references."""
        schema, value = self.defs.kinds[kind]["schema"], spec
        for number, part in enumerate(path):
            schema, value = (schema.get("properties") or {}).get(part, {}), value.get(part) if isinstance(value, dict) else None
            if isinstance(value, str) and "x-ref" in schema:
                target = self.effective.get((schema["x-ref"], value), {})
                return self.along(schema["x-ref"], target, path[number + 1:]) if path[number + 1:] else target
        return {}

    def supported(self):
        """EXTENSIONS-1: the extension that the object names exists and serves its kind."""
        interface, by = self.product(self.kind, self.spec) or (None, None)
        chosen, runs = by and (interface, by["extension"]), self.selected(self.kind, self.spec)
        entry = chosen and self.defs.implementations.get(chosen)
        if chosen and not entry:
            self.bad(f"no extension {chosen[1]} has the interface {chosen[0]}" if chosen[1] in self.defs.extensions else f"the catalog has no extension {chosen[1]}")
            return False
        if entry and self.kind not in entry["spec"].get("kinds", [self.kind]):
            self.bad(f"the extension {chosen[1]} does not serve {self.kind} (interfaces.unsupported)")
            return False
        if entry and runs and entry["interface"] in self.defs.kinds[self.kind]["own"] and "config" not in self.spec:
            needed = (self.defs.config(entry, f"{self.kind}.spec.config") or {}).get("required")
            if needed:
                self.bad(f"spec.config: the extension {chosen[1]} needs {needed} there (DEFINITIONS-27)")
        return True

    def implementation(self, kind, name):
        """The implementation that serves an object, or None."""
        spec = self.effective.get((kind, name))
        return self.defs.implementations.get(self.selected(kind, spec)) if spec is not None else None

    def members_once(self):
        """CLUSTERS-1 and CLUSTERS-2: which cluster has which Machine."""
        owner = {}
        for kind, name in [k for k in self.objects if k[0] in self.defs.serving("Cluster")]:
            self.path, served = self.objects[(kind, name)][0], self.implementation(kind, name)
            machines = set(self.named(self.defs.kinds[kind]["schema"], self.effective[(kind, name)], "Machine"))
            boots = served and "bootsMembers" in served["spec"].get("features", [])
            for machine in sorted(machines):
                if machine in owner:
                    self.bad(f"the Machine {machine} is also a member of {owner[machine]} (CLUSTERS-1)")
                owner[machine] = f"{kind}/{name}"
                if boots != ("clusterInstalled" in self.effective[("Machine", machine)]["os"]):
                    self.bad(f"the Machine {machine} and the cluster disagree on who installs its operating system (CLUSTERS-2)")

    def fillers(self):
        """SECRETS-97: each Secret that a step fills, with the one object of that step."""
        found = {}
        for key, (self.path, _) in self.objects.items():
            served = self.implementation(*key)
            base = self.defs.extended(served) if served else None
            for made in [m for e in (served, base) if e for m in e["spec"].get("produces", []) if "into" in m and {key[0], self.effective[key].get("type")} & set(m.get("kinds", [key[0]]))]:
                for name in self.follow(self.effective[key], made["into"]):
                    if "generate" in self.effective[("Secret", name)]:
                        self.bad(f"it fills the Secret {name}, which has a `generate` block (SECRETS-97)")
                    if name in found:
                        self.bad(f"it fills the Secret {name}, which {'/'.join(found[name])} fills too (SECRETS-97)")
                    found[name] = key
        return found

    def named(self, schema, value, kind):
        """Every object of a kind that a value names."""
        if isinstance(value, dict):
            for key, child in value.items():
                inner = (schema.get("properties") or {}).get(key) or schema.get("additionalProperties")
                if isinstance(inner, dict):
                    yield from self.named(inner, child, kind)
        elif isinstance(value, list):
            for child in value:
                yield from self.named(schema.get("items", {}), child, kind)
        elif schema.get("x-ref") == kind:
            yield value

    def abilities(self):
        """INTERFACES-2: the optional operations that the objects need."""
        for (kind, name), (self.path, _) in self.objects.items():
            spec, needs = self.effective[(kind, name)], []
            if kind == "Network" and "providerRef" in spec:
                needs = [("MachineProvider", spec["providerRef"], ["network"])]
            hardware = spec.get("hardware", {}) if kind == "Machine" else {}
            install = spec["os"].get("install") if kind == "Machine" else None
            profile = self.effective.get(("MachineOS", install["osRef"])) if install else None
            if "firmware" in hardware:
                needs.append(("MachineProvider", self.effective[("BareMetalHost", hardware["hostRef"])]["providerRef"], ["firmware"]))
            if "providerRef" in hardware:
                needs.append(("MachineProvider", hardware["providerRef"], ["clone" if profile and "template" in profile else "boot"]))
            disks = [hardware.get("rootDisk", {}), *hardware.get("dataDisks", [])]
            if "hostRef" in hardware and "clusterInstalled" in spec["os"] and hardware["rootDisk"].get("onInstall", "requireBlank") == "requireBlank" \
                    and "maintenanceOSRef" not in hardware:
                self.bad(f"nobody can say that the root disk of {name} is blank: it needs `maintenanceOSRef` or `onInstall: overwrite` (MACHINES-29)")
            if any(d.get("onRemoval", "retain") != "retain" for d in disks):
                system = install["osRef"] if install else hardware.get("maintenanceOSRef")
                if not system:
                    self.bad(f"the erase of {name} needs `maintenanceOSRef` (MACHINES-29)")
                else:
                    needs.append(("MachineOS", system, ["inventoryMedium", "inventoryReport"]))
            for served, by, features in needs:
                entry = self.implementation(served, by)
                for feature in features:
                    if entry and feature not in entry["spec"].get("features", []):
                        self.bad(f"{kind}/{name} needs {feature}, which the extension {entry['extension']} does not have (interfaces.unsupported)")

    def value(self, schema, value, path, around):
        for rule in schema.get("x-rules", []):
            try:
                if not Rule(rule["rule"]).holds(value):
                    self.bad(f"{path}: {rule['message']}")
            except Missing as name:
                self.bad(f"{path}: a rule reads the absent field {name}: {rule['rule']}")
        if schema.get("x-config"):
            place = f"{self.kind}." + re.sub(r"\[\d+\]", "[]", path)
            entry = self.defs.implementations.get(self.selected(self.kind, self.spec))
            config = entry and self.defs.config(entry, place, self.spec["type"] if self.kind == "StorageResource" else None)
            if config is None:
                return self.bad(f"{path}: this extension takes no config here" if self.kind != "StorageResource" else
                                f"spec.type: the extension {entry['extension']} has no {self.spec['type']} (interfaces.unsupported)")
            for error in Draft202012Validator(config).iter_errors(value):
                self.bad(f"{path}{error.json_path[1:]}: {error.message[:180]}")
            schema = config
        if isinstance(value, dict):
            fields = dict(schema.get("properties") or {})
            for field, more in form(schema, value).items():
                if more is not False:
                    fields[field] = {**fields[field], **more}
            for branch in schema.get("oneOf", []):
                mark = (branch.get("properties") or {}).get("service_type")
                if mark and value.get("service_type") in mark.get("enum", [mark.get("const")]):
                    fields.update(branch["properties"])
            for name, child in value.items():
                inner = fields.get(name) or schema.get("additionalProperties")
                if isinstance(inner, dict):
                    self.value(inner, child, f"{path}.{name}", around + [value])
        elif isinstance(value, list):
            key = schema.get("x-key")
            if key:
                keys = [tuple(v.get(f) for f in ([key] if isinstance(key, str) else key)) for v in value]
                if len(set(keys)) != len(keys):
                    self.bad(f"{path}: two entries have the same key")
            if "x-capability-on" in schema:
                self.capabilities.append((self.key, path, value, self.spec["config"][schema["x-capability-on"]]))
            for number, child in enumerate(value):
                self.value(schema.get("items", {}), child, f"{path}[{number}]", around + [value])
        elif "x-ref" in schema or "x-ref-entry" in schema:
            self.reference(schema, value, path, around)

    def reference(self, schema, name, path, around):
        self.references += 1
        kind, entries = schema.get("x-ref"), schema.get("x-ref-entry")
        if entries:
            entries = [entries] if isinstance(entries, str) else entries
            if any(self.entry(e, name, around) for e in entries):
                return
            if not kind or self.effective.get((kind, name), {}).get("providerRef") != self.spec["hardware"]["providerRef"]:
                self.bad(f"{path}: {name} is no entry of {', '.join(entries)}")
            return
        if kind == ".kind":
            kind = self.beside(around, "kind")
        found = self.object(kind, name)
        if not found:
            self.bad(f"{path}: no {kind} has the name {name}")
        elif self.effective[found].get("type") != schema.get("x-ref-type", self.effective[found].get("type")):
            self.bad(f"{path}: {name} is no {schema['x-ref-type']}")
        elif kind == "Secret" and self.effective[found]["type"] not in schema["x-secret"]:
            self.bad(f"{path}: the Secret {name} has the type {self.effective[found]['type']}")

    def object(self, kind, name):
        return next(((k, name) for k in self.defs.serving(kind) if (k, name) in self.objects), None)

    @staticmethod
    def beside(around, field):
        return next((box[field] for box in reversed(around) if isinstance(box, dict) and field in box), None)

    @staticmethod
    def follow(box, path):
        found = [box]
        for part in path.split("."):
            step = []
            for item in found:
                step += [i[part] for i in (item if isinstance(item, list) else [item]) if isinstance(i, dict) and part in i]
            found = step
        return found

    def entry(self, path, name, around):
        head, _, rest = path.partition(":")
        if head == "self":
            target = self.spec
        elif head == "Environment":
            target = self.environment
        else:
            wanted = self.beside(around, head[1:]) if head.startswith(".") else next(iter(self.follow(self.spec, head)), None)
            targets = [spec for (_, n), spec in self.effective.items() if n == wanted and self.follow(spec, rest)]
            target = targets[0] if targets else {}
        for entries in self.follow(target, rest):
            for item in entries if isinstance(entries, list) else []:
                service = ".".join(str(item[f]) for f in ("service_type", "service_id") if f in item)
                if name in (item.get("name"), item.get("address"), service):
                    return True
        return False

    def given(self, name, spec, addon):
        """BINDINGS-8, BINDINGS-9 and BINDINGS-12: the inputs of each add-on run."""
        wanted = {i["name"]: (group, i) for group in ("values", "objects", "secrets") for i in addon.get("inputs", {}).get(group, [])}
        targets, boxes = self.members(spec["targets"]["kind"], spec["targets"]), [(None, spec.get("inputs", {}))]
        boxes += [(o["targets"], o["inputs"]) for o in spec.get("overrides", [])]
        for only, _ in boxes[1:]:
            outside = sorted(set(only.get("names", [])) - {t for _, t in targets})
            if outside:
                self.bad(f"an override names {outside}, which the binding does not select (BINDINGS-15)")
        refs = [r for group in spec.get("dependsOn", {}).values() for r in group]
        for ref in sorted({r for r in refs if refs.count(r) > 1}):
            self.bad(f"`dependsOn` names {ref} twice (BINDINGS-20)")
        for ref in spec.get("dependsOn", {}).get("sameTargetRefs", []):
            other = self.effective[("AddonBinding", ref)]["targets"]
            for kind, target in targets:
                if (kind, target) not in self.members(other["kind"], other):
                    self.bad(f"{ref} has no add-on run on {target} (BINDINGS-20)")
        for only, box in boxes:
            names = [i for group in box.values() for i in group]
            for item in sorted({i for i in names if names.count(i) > 1}):
                self.bad(f"the input {item} is given twice (BINDINGS-8)")
            for group, items in box.items():
                for item, value in items.items():
                    place, declared = wanted.get(item, (None, None))
                    if not place or group != "from" and place != group or group == "from" and place == "objects":
                        self.bad(f"unknown input {item}" if not place else f"the input {item} belongs to `{place}` (BINDINGS-8)")
                    elif group == "values" and (type(value) is not VALUES[declared["type"]]):
                        self.bad(f"the input {item} is no {declared['type']} (BINDINGS-9)")
                    elif group == "objects" and not self.fits(declared, self.object(declared["kind"], value)):
                        self.bad(f"input {item}: no {declared['kind']} {'of ' + declared['extension'] + ' ' if 'extension' in declared else ''}has the name {value}")
                    elif group == "secrets" and self.effective[("Secret", value)]["type"] != declared["type"]:
                        self.bad(f"input {item}: the Secret {value} has the type {self.effective[('Secret', value)]['type']}, not {declared['type']}")
                    elif group == "from":
                        covered = [t for t in targets if not only or self.covers(only, t[1], t[0])]
                        self.delivery(item, declared, value["bindingRef"], value["outputRef"], covered)
        for kind, target in targets:
            has = {i for only, box in boxes if not only or self.covers(only, target, kind) for group in box.values() for i in group}
            missing = sorted(n for n, (_, i) in wanted.items() if i.get("required", True) and n not in has and i.get("onMissing") != "prompt")
            if missing:
                self.bad(f"{name} on {target} leaves out the required inputs {missing} (BINDINGS-8)")

    def delivery(self, item, declared, binding, output, targets):
        """An input takes an output of another binding that runs on the same target."""
        spec = self.effective[("AddonBinding", binding)]
        addon = self.defs.addons.get(spec["addon"]["name"], {})
        found = next((o for c in addon.get("delivers", []) for o in c.get("outputs", []) if o["name"] == output), None)
        if not found:
            return self.bad(f"input {item}: the add-on of {binding} delivers no output {output} (BINDINGS-12)")
        source = {"type": "string"}
        if "inputRef" in found:
            source = next(i for group in ("values", "secrets") for i in addon["inputs"].get(group, []) if i["name"] == found["inputRef"])
        elif "fromStep" in found:
            step = next(s for s in addon["flow"] if s["name"] == found["fromStep"]["stepRef"])
            source = next(o for o in step["ansible"]["outputs"] if o["name"] == found["fromStep"]["outputRef"])
        if (source["type"], sorted(source.get("parts", []))) != (declared["type"], sorted(declared.get("parts", []))):
            self.bad(f"input {item}: the output {output} of {binding} is {source['type']}, not {declared['type']} (BINDINGS-12)")
        for kind, target in targets:
            if spec["targets"]["kind"] != kind or not self.covers(spec["targets"], target, kind):
                self.bad(f"input {item}: {binding} has no add-on run on {target} (BINDINGS-12)")

    def bindings(self):
        delivered = {}
        for (kind, name), (self.path, _) in self.objects.items():
            if kind != "AddonBinding":
                continue
            spec = self.effective[(kind, name)]
            addon, targets = self.defs.addons.get(spec["addon"]["name"]), spec["targets"]
            if not addon or addon["version"] != spec["addon"]["version"]:
                self.bad(f"no add-on {spec['addon']}")
                continue
            if targets["kind"] != addon["target"]["kind"]:
                self.bad(f"the add-on takes {addon['target']['kind']}, not {targets['kind']}")
            for target in self.members(targets["kind"], targets):
                if not self.fits(addon["target"], target):
                    self.bad(f"the add-on takes only a {targets['kind']} of the extension {addon['target']['extension']}, and {target[1]} is none (PACKAGES-3)")
                elif addon.get("role") in ("clusterRelease", "releaseHop", "hostUpdate") and not self.effective[target].get("managed", True):
                    self.bad(f"others run {target[1]}, so its release is theirs (CLUSTERS-26)")
            self.given(name, spec, addon)
            for step in addon["flow"]:
                for gate in step.get("gates", []):
                    if ("Gate", gate["extension"]) not in self.defs.implementations:
                        self.bad(f"the step {step['name']} of {spec['addon']['name']} needs the gate of {gate['extension']}, which no extension has (EXTENSIONS-1)")
            for item in addon.get("delivers", []):
                delivered.setdefault(item["capability"], []).append(targets)
        for key, path, capabilities, host in self.capabilities:
            self.path = self.objects[key][0]
            for capability in capabilities:
                if not any(self.covers(t, host) for t in delivered.get(capability, [])):
                    self.bad(f"{path}: no binding delivers {capability} on {host}")

    def fits(self, wanted, key):
        """Whether an object exists and is of the extension that an add-on asks for (OBJECTS-36)."""
        if not key or "extension" not in wanted:
            return bool(key)
        interface, by = self.product(key[0], self.effective[key]) or (None, None)
        return bool(by) and self.defs.family(interface, by["extension"], wanted["extension"])

    def members(self, kind, choice):
        """The objects that a set of names or a selector chooses."""
        return [(k, n) for k, n in self.objects if k in self.defs.serving(kind) and self.covers(choice, n, k)]

    def covers(self, choice, name, kind="Cluster"):
        labels = self.objects[self.object(kind, name)][1]["metadata"].get("labels", {})
        return name in choice.get("names", []) or "selector" in choice and self.matches(choice["selector"], labels)

    @staticmethod
    def matches(selector, labels):
        tests = {"In": lambda v, e: v in e["values"], "NotIn": lambda v, e: v not in e["values"],
                 "Exists": lambda v, e: v is not None, "DoesNotExist": lambda v, e: v is None}
        return all(labels.get(k) == v for k, v in selector.get("matchLabels", {}).items()) and all(
            tests[e["operator"]](labels.get(e["key"]), e) for e in selector.get("matchExpressions", []))


def main():
    args = argparse.ArgumentParser()
    args.add_argument("--apis", type=pathlib.Path, default=HERE / "apis")
    args.add_argument("--specs", type=pathlib.Path, default=HERE / "specs")
    args.add_argument("--extension", type=pathlib.Path, action="append", default=[])
    args.add_argument("--addon", type=pathlib.Path, action="append", default=[])
    args.add_argument("objects", type=pathlib.Path, nargs="*")
    try:
        return checked(args.parse_args())
    except Unreadable as error:
        print(error)
        return 1


def checked(args):
    outside, addons = [p.resolve() for p in args.extension], [p.resolve() for p in args.addon]
    definitions = Definitions(args.apis.resolve(), outside, addons)
    definitions.check(args.specs)
    print("\n".join(definitions.problems))
    failed = len(definitions.problems)
    print(f"{len(definitions.kinds)} kinds, {len(definitions.implementations)} implementations, {len(definitions.addons)} add-ons, {failed} problems")
    if failed:
        return 1
    failed += runbooks(definitions, args.apis)
    roots = args.objects or [p for p in EXAMPLES if p.is_dir()]
    for root in roots:
        mine = own(root)
        there = Definitions(args.apis.resolve(), outside + mine[0], addons + mine[1]) if any(mine) else definitions
        if any(mine):
            there.check(args.specs)
            if there.problems:
                print("\n".join(f"{root}: {problem}" for problem in there.problems))
                failed += len(there.problems)
                continue
        environment = Environment(there, root)
        environment.check()
        print("\n".join(environment.problems))
        print(f"{root}: {len(environment.objects)} objects, {environment.references} references, {len(environment.problems)} problems")
        failed += len(environment.problems)
    print(f"{len(roots)} environments, {failed} problems")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
