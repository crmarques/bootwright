#!/usr/bin/env python3
"""Print one rule, scenario, decision, code, word, kind, field or operation, instead of its whole file.

    python3 -I scripts/lookup.py PLAN-6 PLAN-S1 DEC-161 apply.step-failed "owner mark"
    python3 -I scripts/lookup.py Machine Machine.hardware.firmware Registry.config MachineProvider.observe publish

A rule comes with the scenarios that prove it. A kind or a field comes from its
definition, with the fields below it. A `config` lists what each extension puts
there, and a `StorageResource` its types. An operation without its interface gives
every interface that has it. Exit status 1 when a name is not found.
"""
import argparse
import importlib.util
import pathlib
import re
import sys

HERE = pathlib.Path(__file__).resolve().parent.parent


def definitions(root):
    """What check-apis reads, from the file beside this one."""
    spec = importlib.util.spec_from_file_location("check_apis", pathlib.Path(__file__).resolve().parent / "check-apis.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.Definitions(root)


def item(lines, start):
    """A list item or a table row or a section, from its first line."""
    first, end = lines[start], start + 1
    if first.lstrip().startswith("|"):
        return [first]
    if first.startswith("#"):
        level = len(first) - len(first.lstrip("#"))
        while end < len(lines) and not re.match(r"#{1,%d} " % level, lines[end]):
            end += 1
    else:
        indent = len(first) - len(first.lstrip())
        while end < len(lines) and (not lines[end].strip() or len(lines[end]) - len(lines[end].lstrip()) > indent):
            end += 1
    while not lines[end - 1].strip():
        end -= 1
    return lines[start:end]


def in_specs(name, texts):
    """The places that define a name in the specs."""
    quoted = re.escape(name)
    pattern = re.compile(rf"\s*- \*\*{quoted}\*\*|#+ {quoted}\b|\| `?{quoted}`? \|", re.I if " " in name or name.islower() else 0)
    for path, lines in texts.items():
        for number, line in enumerate(lines):
            if pattern.match(line) and (path.name == "glossary.md" or path.parent.name == "decisions" or not line.startswith("|") or "." in name):
                yield path, number + 1, item(lines, number)


def shape(name, schema, required=False, change=None):
    """One line for a field. It has the change class of its parent, unless it names its own."""
    inner, change = schema.get("items") or {}, schema.get("x-change", change)
    about = [schema.get("type", "any") + (f" of {inner['type']}" if inner.get("type") else ""), "required" if required else "optional"]
    about += [change] if change else []
    about += [f"{key.removeprefix('x-')} {value}" for key, value in {**inner, **schema}.items()
              if key in ("x-ref", "x-secret", "default", "enum", "pattern", "minimum", "maximum", "const")]
    return f"  {name} ({'; '.join(about)}): {' '.join(schema.get('description', '').split())}"


def below(schema):
    """The fields below a field, through lists and maps."""
    while not schema.get("properties") and (schema.get("items") or isinstance(schema.get("additionalProperties"), dict)):
        schema = schema.get("items") or schema["additionalProperties"]
    return schema


def extended(kind, rest, found):
    """What each extension puts at a `config`, or below it: the place in the kind, then the fields."""
    for entry in found.implementations.values():
        shapes = [(place, schema) for place, schema in entry["config"].items() if place.split(".")[0] == kind]
        shapes += [(f"StorageResource.spec.config ({t})", r["schema"]) for t, r in entry["resources"].items() if kind == "StorageResource"]
        for place, schema in shapes:
            at = re.sub(r" \(.*|\[\]", "", place).split(".")[2:]
            if rest[:len(at)] == at or at[:len(rest)] == rest:
                for part in rest[len(at):]:
                    schema = below(schema).get("properties", {}).get(part, {})
                if schema:
                    inside = below(schema)
                    yield f"apis/{entry['path']}: {place}", [shape(n, s, n in inside.get("required", []), schema.get("x-change")) for n, s in inside.get("properties", {}).items()] or [shape(rest[-1], schema)]


def in_apis(name, found):
    """A kind, a field, an interface or an operation."""
    first, *rest = name.split(".")
    rest = rest[1:] if rest[:1] == ["spec"] else rest
    if first in found.kinds:
        kind = found.kinds[first]
        document, schema, lines = found.documents[kind["path"]]["spec"], kind["schema"], []
        change = schema.get("x-change")
        for part in rest:
            schema = below(schema)
            if part not in schema.get("properties", {}):
                break
            required, schema = part in schema.get("required", []), schema["properties"][part]
            lines, change = [shape(part, schema, required, change)], schema.get("x-change", change)
        else:
            if not rest:
                facts = ", ".join(f["name"] for f in document.get("facts", []))
                lines = [f"  {' '.join(document['description'].split())}", f"  step: {kind['step']}; facts: {facts or 'none'}"]
            inside = below(schema)
            yield f"apis/{kind['path']}", lines + [
                "  " * bool(rest) + shape(n, s, n in inside.get("required", []), change) for n, s in inside.get("properties", {}).items()]
    if first in found.kinds and (rest or first == "StorageResource"):
        yield from extended(first, rest, found)
    if first in found.interfaces.all and len(rest) < 2:
        operations = found.interfaces.all[first]["operations"]
        if not rest:
            yield f"apis/core/interfaces/{first}.yaml", [f"  {n} ({o['class']}{'; pure' if o['pure'] else ''}{'; optional' if o['optional'] else ''})" for n, o in operations.items()]
        elif rest[0] in operations:
            lines = [f"  {side[:-1]}{shape(n, s, not s.get('x-optional'))}" for side in ("inputs", "outputs") for n, s in operations[rest[0]][side].items()]
            yield f"apis/core/interfaces/{first}.yaml", lines or ["  no inputs or outputs of its own"]


def main():
    args = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    args.add_argument("names", nargs="+")
    args = args.parse_args()
    texts = {p: p.read_text().splitlines() for p in [*sorted((HERE / "specs").rglob("*.md")), *sorted((HERE / "knowledge_base/decisions").glob("*.md"))]}
    found, missing = None, False
    for name in args.names:
        places = [(f"{path.relative_to(HERE)}:{number}", lines) for path, number, lines in in_specs(name, texts)]
        if re.fullmatch(r"[A-Z][A-Z-]*-\d+", name):
            proofs = [f"{path.relative_to(HERE)}:{number + 1}: {line.lstrip('# ')}" for path, lines in texts.items() if path.name.endswith(".scenarios.md")
                      for number, line in enumerate(lines) if re.match(r"#+ [A-Z][A-Z-]*-S\d+", line)
                      and re.search(rf"\b{name}\b(?!\d)", " ".join(item(lines, number)).partition("Proves: ")[2].partition(". ")[0])]
            places += [("proved by", ["  " + p for p in proofs])] if proofs else []
        if re.match(r"[A-Z][A-Za-z]+(\.|$)", name):
            found = found or definitions(HERE / "apis")
            places += in_apis(name, found)
        elif re.fullmatch(r"[a-z][A-Za-z]+", name):
            found = found or definitions(HERE / "apis")
            places += [(f"{place}: {one}.{name}", lines) for one in found.interfaces.all for place, lines in in_apis(f"{one}.{name}", found)]
        missing |= not places
        print("\n".join(f"{place}\n" + "\n".join(lines) for place, lines in places) or f"{name}: not found", end="\n\n")
    return 1 if missing else 0


if __name__ == "__main__":
    sys.exit(main())
