"""Check local documentation and agent entry points. Requires Git and PyYAML."""

import json
import os
import re
import shutil
import subprocess
import unittest
from pathlib import Path
from urllib.parse import unquote, urlsplit

import yaml

ROOT = Path(__file__).resolve().parents[1]
SPECS = Path("specs")
SKILLS = Path(".agents/skills")
BRIDGE = Path(".claude/skills")
DOCS = {
    "AGENTS.md",
    "BACKLOG.md",
    "CLAUDE.md",
    "HANDOVER.md",
    "LIFECYCLE.md",
    "PLAN.md",
    "PRODUCTION.md",
    "QUALIFICATION.md",
    "README.md",
    "TOOL-TRUST.md",
    ".agents",
    "specs",
    "api",
    "addons",
    "examples",
    "labs",
}


def git_paths(*args, stdin=None):
    data = subprocess.check_output(["git", *args], cwd=ROOT, input=stdin)
    return {Path(os.fsdecode(p)) for p in data.split(b"\0") if p}


def inventory():
    """Include prospective files, skip deleted entries and never follow links."""
    files, links = set(), set()
    for path in git_paths(
        "ls-files", "-z", "--cached", "--others", "--exclude-standard"
    ):
        if any((ROOT / p).is_symlink() for p in reversed(path.parents)):
            continue
        if (ROOT / path).is_symlink():
            links.add(path)
        elif (ROOT / path).is_file():
            files.add(path)
    return files, links


def markdown(path):
    content = (ROOT / path).read_text(encoding="utf-8")
    return re.sub(r"^```.*?^```[ \t]*$", "", content, flags=re.M | re.S)


def yaml_sources(files):
    """Yield static YAML, skill headers and examples with their line offsets."""
    templates = {p.parent / "templates" for p in files if p.name == "Chart.yaml"}
    fence = re.compile(r"^(```|~~~)ya?ml[ \t]*\n(.*?)^\1[ \t]*$", re.M | re.S | re.I)
    inline = re.compile(r"`([\w.-]+:\s*(?:\[[^`]*?\]|\{(?!\{)[^`]*?\}))`")
    for path in sorted(files):
        if path.suffix in {".yaml", ".yml"} and templates.isdisjoint(path.parents) and path.parts[0] != "labs":
            yield path, 0, (ROOT / path).read_text(encoding="utf-8")
        elif path.suffix == ".md":
            text = (ROOT / path).read_text(encoding="utf-8")
            if path.match(f"{SKILLS}/*/SKILL.md"):
                yield path, 1, text.split("---\n", 2)[1]
            for match in fence.finditer(text):
                yield path, text.count("\n", 0, match.start(2)), match[2]
            for match in inline.finditer(text):
                yield path, text.count("\n", 0, match.start(1)), match[1]


def collection(node):
    return isinstance(node, yaml.CollectionNode) and bool(node.value)


def entries(node):
    if isinstance(node, yaml.MappingNode):
        return node.value
    if isinstance(node, yaml.SequenceNode):
        return ((item, item) for item in node.value)
    return ()


def blank_lines_before(lines, line, indent):
    while line and lines[line - 1].startswith(" " * indent + "#"):
        line -= 1
    start = line
    while start and not lines[start - 1].strip():
        start -= 1
    return line - start


def headings(body):
    anchors = set()
    for title in re.findall(r"^#{1,6} (.+)$", body, re.M):
        base = re.sub(r"[^\w -]", "", title.strip().lower()).replace(" ", "-")
        anchor = base
        suffix = 0
        while anchor in anchors:
            suffix += 1
            anchor = f"{base}-{suffix}"
        anchors.add(anchor)
    return anchors


RULE_START = re.compile(r"^- \*\*([A-Z-]+-\d+)\*\*")


def rules(text):
    """Yield (id, body) for each numbered rule of a spec's Rules section."""
    section = text.partition("\n## Rules\n")[2].split("\n## ", 1)[0]
    current = None
    for line in section.split("\n"):
        match = RULE_START.match(line)
        if match:
            if current:
                yield current[0], "\n".join(current[1])
            current = (match[1], [line])
        elif current and (line.startswith(" ") or not line.strip()):
            current[1].append(line)
        elif line.strip() and current:
            yield current[0], "\n".join(current[1])
            current = None
    if current:
        yield current[0], "\n".join(current[1])


def table_cells(line):
    """Split a Markdown table row on unescaped pipes."""
    parts = re.split(r"(?<!\\)\|", line.strip())[1:-1]
    return [c.strip().replace("\\|", "|") for c in parts]


def expand_braces(path):
    match = re.search(r"\{([^}]*)\}", path)
    if not match:
        return [path]
    head, tail = path[: match.start()], path[match.end():]
    return [
        item
        for choice in match[1].split(",")
        for item in expand_braces(head + choice.strip() + tail)
    ]


def field_pattern(path):
    """Normalize a field path to dotted segments, with * for a map key."""
    return re.sub(r"<[^>]+>", "*", path.replace("[]", "")).rstrip(".")


def field_paths(specs):
    """Every path of every field table of every spec, with braces expanded."""
    paths = set()
    for text in specs.values():
        section = text.partition("\n## Fields\n")[2].split("\n## ", 1)[0]
        for line in section.split("\n"):
            if line.startswith("| `"):
                for name in table_cells(line)[0].split(", "):
                    paths.update(expand_braces(field_pattern(name.strip("` "))))
    return paths


def field_known(cited, paths):
    """True when the cited path is a documented path, or a prefix of one."""
    for path in expand_braces(field_pattern(cited)):
        cited_re = "^" + re.escape(path).replace(r"\*", "[^.]+") + r"(\.|$)"
        if not any(
            known == path
            or known.startswith(path + ".")
            or re.match(cited_re, known)
            or re.match(
                "^" + re.escape(known).replace(r"\*", "[^.]+") + "$", path
            )
            for known in paths
        ):
            return False
    return True


def command_table(commands):
    """Map each command path of commands.md to the flags its syntax shows."""
    table = {}
    for line in commands.split("\n"):
        if not line.startswith("| `"):
            continue
        syntax = table_cells(line)[0].strip("`")
        words = []
        for token in syntax.split():
            if not re.fullmatch(r"[a-z][a-z-]*", token):
                break
            words.append(token)
        flags = re.findall(r"(?<![\w-])(--?[a-z][a-z-]*)", syntax)
        table[" ".join(words)] = set(flags)
    return table


# The flags that cli.md "Model" gives to every command or to every command
# that belongs to a context.
GLOBAL_FLAGS = {
    "--context", "-o", "--output", "--color", "-h", "--help", "--kind",
    "--name", "-l", "--selector", "--dry-run", "--yes", "--accept",
}
# Fields cited in rules that belong to a native object, not to a Bootwright kind.
NATIVE_FIELDS = {
    "spec.backend_service": "a field of a cephadm service specification",
    "status.history": "the status of the OpenShift ClusterVersion",
    "status.plan": "the status of an OLM InstallPlan",
}
MARKS = {"R", "R (reveal)", "C", "S", "X"}
CONDITIONAL_MARK = re.compile(r"C; S when \S.*")


class Guidance(unittest.TestCase):
    # Keep diagnostics focused on the broken link or ID, without dumping the inventory.
    longMessage = False

    @classmethod
    def setUpClass(cls):
        cls.files, cls.links = inventory()
        cls.docs = {
            p: markdown(p)
            for p in cls.files
            if p.suffix == ".md" and p.parts[0] in DOCS
        }
        cls.skills = {p for p in cls.docs if p.match(f"{SKILLS}/*/SKILL.md")}
        cls.specs = {p: text for p, text in cls.docs.items() if SPECS in p.parents}

    def test_yaml_style(self):
        for path, offset, text in yaml_sources(self.files):
            with self.subTest(path=str(path), start=offset + 1):
                lines = text.splitlines()
                for i, line in enumerate(lines):
                    if i and line == "---":
                        self.assertEqual(
                            blank_lines_before(lines, i, 0),
                            1,
                            f"Line {offset+i+1}: separate documents",
                        )
                # Check play and task records, but let Ansible group module arguments.
                playbook = path.suffix != ".md" and "ansible" in path.parts
                for root in yaml.compose_all(text, Loader=yaml.SafeLoader):
                    self.check_yaml(root, lines, offset, spacing=not playbook)

    def test_rendered_yaml(self):
        if not shutil.which("helm"):
            if os.environ.get("BOOTWRIGHT_NATIVE"):
                self.fail("Helm is required by make native")
            self.skipTest("Helm is required to render templates")
        # Use the values passed to each subchart in the example. The initial
        # GitOps installation gets its Git host and trust from the controller.
        profiles = {
            "user-defined-networks-networks": [{"networks": [
                dict(name="tenant", namespaceLabels={"tenant": "test"}, role="Secondary",
                     topology="Layer2", subnet="10.11.0.0/24"),
                dict(name="private", namespaceLabels={"private": "test"}, role="Primary",
                     topology="Layer3", subnet="10.12.0.0/16", hostSubnet=24)
            ]}],
            "network-policies-policies": [{"policies": [
                dict(name="deny", namespace="test", kind=kind,
                     spec={"podSelector": {"matchLabels": {"role": "internal"}}}, **extra)
                for kind, extra in (("NetworkPolicy", {}), ("MultiNetworkPolicy", {"network": "tenant"}))
            ]}],
            "gitea-instance": [{"host": "git.example.test", "storageClass": "block"}],
            "gitlab-services-services": [
                {"databaseImage": "postgres:17.6", "redisImage": "redis:7.4.6", "storageClass": "block"}
            ],
            "openshift-gitops-instance": [
                {"gitHost": "git.example.test", "gitTrustBundle": {"ca.crt": "test"}, **options}
                for options in ({}, {"grantClusterAdmin": False}, {"grantClusterAdmin": True})
            ]
        }
        for path in sorted(self.files):
            if path.name == "values.yaml" and "gitops-repos" in path.parts:
                for name, values in yaml.safe_load((ROOT / path).read_text()).items():
                    profiles.setdefault(name, []).append(values)
        for path in (ROOT / "examples/metro-dr").glob("*/addonbinding-*.yaml"):
            spec = yaml.safe_load(path.read_text())["spec"]
            addon = spec["addon"]["name"]
            descriptor = yaml.safe_load((ROOT / "addons" / addon / "addon.yaml").read_text())
            for step in descriptor["spec"]["flow"]:
                k8s = step.get("k8s")
                if not k8s:
                    continue
                chart = ROOT / "addons" / addon / k8s["path"] / "Chart.yaml"
                if not chart.exists():
                    continue
                values = spec["inputs"]["values"]
                inputs = {key: values[key] for key in k8s.get("values", []) if key in values}
                for name, ref in spec["inputs"].get("from", {}).items():
                    if name in k8s.get("values", []):
                        producer = next((ROOT / "examples/metro-dr").glob(
                            f"*/addonbinding-{ref['bindingRef']}.yaml"))
                        package = yaml.safe_load(producer.read_text())["spec"]["addon"]["name"]
                        provided = yaml.safe_load((ROOT / "addons" / package / "addon.yaml").read_text())
                        inputs[name] = next(
                            output["value"] for cap in provided["spec"]["delivers"]
                            for output in cap.get("outputs", []) if output["name"] == ref["outputRef"]
                        )
                if "members" in k8s.get("target", {}).get("facts", []):
                    inputs["target"] = {"members": ["ocp-east", "ocp-west"]}
                profiles.setdefault(yaml.safe_load(chart.read_text())["name"], []).append(inputs)
        profiles["acm-ceph-backup-storage-storage"] = profiles["acm-backup-storage-storage"]
        # Exercise the list form as well as the fixture's matchLabels.
        edge = yaml.safe_load((ROOT / "examples/global-load-balancer/binding.yaml").read_text())
        values = edge["spec"]["inputs"]["values"]
        profiles["global-load-balancer-proxy"] = [
            dict(values, target={"name": name, "bindingName": edge["metadata"]["name"]})
            for name in values["sites"]
        ]
        values["networks"]["blue"]["monitoring"] = True
        networks = profiles["secondary-networks-networks"]
        sample = networks[0]["networks"][0]
        selector = {
            "matchExpressions": [
                {"key": "role", "operator": "In", "values": ["workload", "hub"]},
                {"key": "site", "operator": "Exists"},
            ]
        }
        networks.append({"networks": [dict(sample, namespaceSelector=selector)]})
        templates = {p.parent for p in self.files if p.parent.name == "templates"}
        for path in sorted(self.files):
            if path.name != "Chart.yaml" or path.parent / "templates" not in templates:
                continue
            with self.subTest(chart=str(path)):
                name = yaml.safe_load((ROOT / path).read_text())["name"]
                self.assertIn(name, profiles, "Missing example values for chart")
                for values in profiles[name]:
                    rendered = subprocess.check_output(
                        [
                            "helm",
                            "template",
                            "example",
                            str(ROOT / path.parent),
                            "-f",
                            "-",
                        ],
                        input=json.dumps(values),
                        text=True,
                    )
                    self.assertTrue(rendered.strip())
                    if name == "openshift-gitops-instance":
                        bindings = [obj for obj in yaml.safe_load_all(rendered)
                                    if obj and obj["kind"] == "ClusterRoleBinding"]
                        self.assertEqual(len(bindings), int(values.get("grantClusterAdmin", False)))
                        for binding in bindings:
                            self.assertEqual(binding["roleRef"]["name"], "cluster-admin")
                            self.assertEqual(binding["subjects"], [{
                                "kind": "ServiceAccount", "namespace": "openshift-gitops",
                                "name": "openshift-gitops-argocd-application-controller",
                            }])
                    lines = rendered.splitlines()
                    for root in yaml.compose_all(rendered, Loader=yaml.SafeLoader):
                        self.check_yaml(root, lines, 0)

    def check_yaml(
        self, node, lines, offset, indent=0, spacing=True, after_key=False, list_item=False
    ):
        if not collection(node):
            return
        self.assertFalse(
            node.flow_style,
            f"Line {offset + node.start_mark.line + 1}: use block style",
        )
        sequence = isinstance(node, yaml.SequenceNode)
        record = list_item and not sequence
        keys = [k.value for k, _ in node.value] if not sequence else []
        envelope = keys[:3] == ["apiVersion", "kind", "metadata"]
        selection = sorted(keys) in (
            ["kind", "names"],
            ["kind", "selector"],
            ["key", "operator", "values"],
        )
        previous = False
        for i, (key, value) in enumerate(entries(node)):
            line = key.start_mark.line
            where = f"Line {offset + line + 1}"
            # The first key of a list record starts immediately after its dash.
            if sequence:
                self.assertTrue(
                    lines[line].startswith("- ", indent), f"{where}: indent dash"
                )
                section = collection(value) and (
                    len(value.value) > 1
                    or any(collection(child) for _, child in entries(value))
                )
            else:
                section = collection(value)
            column = indent + 2 if sequence else indent
            self.assertEqual(
                key.start_mark.column, column, f"{where}: expected column {column + 1}"
            )
            if (i == 0 and after_key) or (i > 0 and (spacing or record)):
                together = record or selection or (envelope and i == 2)
                gap = int(i > 0 and (previous or section) and not together)
                self.assertEqual(
                    blank_lines_before(lines, line, indent),
                    gap,
                    f"{where}: expected {gap} blank lines",
                )
            previous = section
            self.check_yaml(
                value, lines, offset, indent + 2, spacing,
                after_key=not sequence, list_item=sequence,
            )

    def test_backlog(self):
        body = self.docs[Path("BACKLOG.md")]
        groups = re.findall(r"^## (.+)$", body, flags=re.M)
        self.assertEqual(groups, ["Critical", "High", "Medium", "Low"])
        ids = set()
        for row in body.splitlines():
            if not row.startswith("| ") or row.startswith(("| ID |", "| ---")):
                continue
            with self.subTest(row=row[:24]):
                fields = [cell.strip() for cell in row.strip("|").split("|")]
                self.assertEqual(len(fields), 3)
                item, outcome, evidence = fields
                self.assertRegex(item, r"^B[1-9]\d*$")
                self.assertNotIn(item, ids, f"Duplicate backlog item {item}")
                ids.add(item)
                self.assertIn("](specs/", outcome, f"Missing contract for {item}")
                self.assertTrue(evidence, f"Missing completion evidence for {item}")

    def test_spec_map(self):
        index = self.specs[SPECS / "README.md"]
        table = index.split("## Map\n", 1)[1].split("\n## ", 1)[0]
        listed = re.findall(r"^\| \[[^\]]+\]\(([^)]+\.md)\)", table, re.M)
        self.assertCountEqual([SPECS / name for name in listed], self.specs)

    def test_contract_structure(self):
        for path, text in self.specs.items():
            with self.subTest(path=path):
                area = re.search(r"^- \*\*Area:\*\* (`[\w-]+`|none)", text, re.M)
                self.assertIsNotNone(area)
                self.assertIn("- **Owns:** ", text)
                titles = re.findall(r"^#+ (.+)$", text, re.M)
                self.assertEqual(len(titles), len(set(titles)), "Ambiguous heading")
                if area[1] == "none":
                    self.assertNotRegex(text, r"(?m)^## (Rules|Scenarios|Diagnostics)$")
                    continue
                self.assertEqual(area[1], f"`{path.stem}`")
                rules = text.partition("\n## Rules\n")[2].split("\n## ", 1)[0]
                scenarios = text.partition("\n## Scenarios\n")[2].split("\n## ", 1)[0]
                prefix = f"- **{path.stem.upper()}-"
                self.assertIn(prefix, rules)
                self.assertEqual(text.count(prefix), rules.count(prefix))
                self.assertIn(f"### {path.stem.upper()}-S", scenarios)
                self.assertEqual(text.count("\nProves:"), scenarios.count("\nProves:"))

    def test_diagnostic_tables(self):
        # These rows are embedded by specs/diagnostics.go for the explain command.
        output = self.specs[SPECS / "cli/output.md"]
        section = output.split("### Classes\n", 1)[1].split("\n### ", 1)[0]
        classes = set(re.findall(r"^\| `([a-z]+)` \|", section, re.M))
        codes = set()
        for path, text in self.specs.items():
            section = text.partition("\n## Diagnostics\n")[2].split("\n## ", 1)[0]
            for line in section.splitlines():
                if not line.startswith("| ") or line.startswith(("| Code |", "| ---")):
                    continue
                with self.subTest(path=path, row=line[:45]):
                    self.assertEqual(path.parent.parent, SPECS)
                    self.assertTrue(line.endswith(" |"))
                    code, category, when, action = line[2:-2].split(" | ")
                    self.assertRegex(
                        code, rf"^`{re.escape(path.stem)}\.[a-z][a-z0-9]*(-[a-z0-9]+)*`$"
                    )
                    self.assertNotIn(code, codes)
                    codes.add(code)
                    self.assertIn(category, classes)
                    self.assertTrue(when.strip() and action.strip())

    def test_default_addons(self):
        packages = self.specs[SPECS / "gitops/packages.md"]
        table = packages.split("### The default add-ons\n", 1)[1].split("\n- **", 1)[0]
        names = []
        for line in table.splitlines():
            if not line.startswith("| [`"):
                continue
            link, target, requires, delivers, _ = map(str.strip, line.strip("|").split("|"))
            name = link.split("`")[1]
            names.append(name)
            with self.subTest(addon=name):
                path = Path("addons") / name / "addon.yaml"
                self.assertEqual(link, f"[`{name}`](../../{path})")
                descriptor = yaml.safe_load((ROOT / path).read_text())
                self.assertEqual(descriptor["metadata"]["name"], name)
                spec = descriptor["spec"]
                suffix = ", repeatable" if spec.get("repeatable") else ""
                self.assertEqual(target, spec["target"]["kind"] + suffix)
                for key, cell in (("requires", requires), ("delivers", delivers)):
                    self.assertCountEqual(
                        re.findall(r"`([^`]+)`", cell),
                        [entry["capability"] for entry in spec.get(key, [])],
                    )
        self.assertCountEqual(
            names, [p.parent.name for p in self.files if p.match("addons/*/addon.yaml")]
        )

    def test_spec_excerpts(self):
        # An excerpt can omit fields and trailing list items, but cannot change values.
        def compare(excerpt, source):
            self.assertIs(type(excerpt), type(source))
            if isinstance(excerpt, dict):
                self.assertTrue(excerpt.keys() <= source.keys())
                for key, value in excerpt.items():
                    compare(value, source[key])
            elif isinstance(excerpt, list):
                self.assertLessEqual(len(excerpt), len(source))
                for value, original in zip(excerpt, source):
                    compare(value, original)
            else:
                self.assertEqual(excerpt, source)

        for path, line, block in yaml_sources(self.specs):
            match = re.match(r"# excerpt of (\S+\.ya?ml)\n", block)
            if match:
                with self.subTest(path=path, line=line):
                    source = Path(match[1])
                    self.assertIn(source, self.files)
                    original = (ROOT / source).read_text(encoding="utf-8")
                    compare(yaml.safe_load(block), yaml.safe_load(original))

    def test_relative_links(self):
        targets = self.files | {d for p in self.files for d in p.parents}
        anchors = {p: headings(text) for p, text in self.docs.items()}
        for path, text in self.docs.items():
            for href in re.findall(r"\[[^\]]*\]\(([^()\s]+)\)", text):
                url = urlsplit(href)
                if url.scheme or url.netloc:
                    continue
                target = path
                if url.path:
                    target = Path(os.path.normpath(path.parent / unquote(url.path)))
                with self.subTest(path=str(path), href=href):
                    self.assertIn(target, targets, f"Missing {target}")
                    if url.fragment:
                        self.assertIn(
                            unquote(url.fragment),
                            anchors.get(target, set()),
                            f"Missing heading in {target}",
                        )

    def test_scenario_rules(self):
        rules = set()
        scenarios = {}
        for path, text in self.specs.items():
            for rule in re.findall(r"^- \*\*([A-Z-]+-\d+)\*\*", text, re.M):
                self.assertEqual(rule.rsplit("-", 1)[0], path.stem.upper(), rule)
                self.assertNotIn(rule, rules, f"Duplicate rule {rule}")
                rules.add(rule)
            for section in re.split(r"^### ", text, flags=re.M)[1:]:
                match = re.match(r"([A-Z-]+-S\d+)\b", section)
                if not match:
                    continue
                scenario = match[1]
                self.assertEqual(
                    scenario.rsplit("-", 1)[0], path.stem.upper(), scenario
                )
                self.assertNotIn(scenario, scenarios, f"Duplicate scenario {scenario}")
                scenarios[scenario] = section
        self.assertTrue(scenarios)
        areas = "|".join(p.stem.upper() for p in self.specs)
        reference = re.compile(rf"\b(?:{areas})-S?\d+\b")
        known = rules | scenarios.keys()
        for path, text in self.specs.items():
            for ref in set(reference.findall(text)):
                self.assertIn(ref, known, f"Unknown reference in {path}")
        self.assertEqual(
            len(scenarios),
            sum(text.count("\nProves:") for text in self.specs.values()),
            "Each scenario should have one Proves paragraph",
        )
        for scenario, section in scenarios.items():
            with self.subTest(scenario=scenario):
                proofs = re.findall(r"^Proves: (.*?)(?:\n\n|\Z)", section, re.M | re.S)
                self.assertEqual(len(proofs), 1)
                for ref in re.split(r",\s+", proofs[0].strip().rstrip(".")):
                    self.assertIn(ref, rules, f"Unknown rule {ref}")

    def test_open_decisions(self):
        log = self.specs[SPECS / "decisions.md"]
        section = log.split("## Proposed\n", 1)[1].split("\n## ", 1)[0]
        rows = re.findall(r"^\| (DEC-\d+) \|", log, re.M)
        self.assertEqual(len(rows), len(set(rows)), "Duplicate decision id")
        proposals = set(re.findall(r"^\| (DEC-\d+) \|", section, re.M))
        cited = set()
        known = set(rows)
        for path, body in self.specs.items():
            for ref in set(re.findall(r"\bDEC-\d+\b", body)):
                self.assertIn(ref, known, f"Unknown decision in {path}")
            if path != SPECS / "README.md":
                cited.update(re.findall(r"Rests on (DEC-\d+)\.", body))
        self.assertEqual(cited, proposals, "Reconcile rule assumptions with the log")

    def spec_ids(self):
        """Every rule and scenario ID of the specs."""
        ids = set()
        for text in self.specs.values():
            ids.update(RULE_START.match(line)[1] for line in text.split("\n") if RULE_START.match(line))
            ids.update(re.findall(r"^### ([A-Z-]+-S\d+)\b", text, re.M))
        return ids

    def test_see_decisions_are_settled(self):
        log = self.specs[SPECS / "decisions.md"]
        status = {}
        for section in log.split("\n## ")[1:]:
            title, _, body = section.partition("\n")
            for row in re.findall(r"^\| (DEC-\d+) \|", body, re.M):
                status[row] = title.strip().lower()
        offenders = []
        for path, text in sorted(self.specs.items()):
            if path == SPECS / "README.md":
                continue
            for ref in re.findall(r"\bSee (DEC-\d+)\b", text):
                if status.get(ref) in {"proposed", "later"}:
                    offenders.append(f"{path}: See {ref} is {status[ref]}")
        self.assertFalse(offenders, "See cites an unsettled decision:\n" + "\n".join(offenders))

    def test_rule_commands_exist(self):
        table = command_table(self.specs[SPECS / "cli/commands.md"])
        tops = {path.split()[0] for path in table}
        offenders = []
        for path, text in sorted(self.specs.items()):
            for rule, body in rules(text):
                for span in re.findall(r"`([^`\n]+)`", body):
                    tokens = span.split()
                    if tokens and tokens[0] == "bootwright":
                        tokens = tokens[1:]
                    # A lone word is more often a field or a noun than a command.
                    if len(tokens) < 2 or tokens[0] not in tops or "..." in span:
                        continue
                    words = []
                    for token in tokens:
                        if not re.fullmatch(r"[a-z][a-z-]*", token):
                            break
                        words.append(token)
                    name = " ".join(words)
                    # A command group such as `maintenance replace` is a prefix.
                    if name not in table and not any(c.startswith(name + " ") for c in table):
                        offenders.append(f"{path} {rule}: `{span}` is not a command")
                        continue
                    if name not in table:
                        continue
                    for token in tokens[len(words):]:
                        if token == "--":
                            break
                        flag = re.match(r"-{1,2}[a-z][a-z-]*", token)
                        if flag and flag[0] not in table[name] | GLOBAL_FLAGS:
                            offenders.append(f"{path} {rule}: `{span}` has no flag {flag[0]}")
        self.assertFalse(offenders, "Rules cite commands that commands.md lacks:\n" + "\n".join(offenders))

    def test_rule_fields_exist(self):
        paths = field_paths(self.specs)
        offenders = []
        for path, text in sorted(self.specs.items()):
            for rule, body in rules(text):
                for cited in re.findall(r"`((?:spec|status)\.[^`\s]*)`", body):
                    if cited.rstrip(".") in NATIVE_FIELDS or cited.split("[")[0] in NATIVE_FIELDS:
                        continue
                    if not field_known(cited, paths):
                        offenders.append(f"{path} {rule}: `{cited}` is in no field table")
        self.assertFalse(offenders, "Rules cite unknown fields:\n" + "\n".join(offenders))

    def test_banned_words(self):
        glossary = self.specs[SPECS / "glossary.md"]
        section = glossary.split("## Banned words\n", 1)[1]
        words = []
        for line in section.split("\n## ", 1)[0].split("\n"):
            if line.startswith("| ") and not line.startswith(("| Word", "| ---")):
                words += [w.strip() for w in table_cells(line)[0].split(",")]
        self.assertTrue(words)
        banned = re.compile(
            r"(?<![\w-])(?:%s)(?:s|ed|ing)?(?![\w-])" % "|".join(map(re.escape, words)),
            re.I,
        )
        offenders = []
        for path, text in sorted(self.specs.items()):
            if path == SPECS / "glossary.md":
                # The last column of a glossary table lists what not to write.
                head, _, tail = text.partition("\n## Banned words\n")
                text = "\n".join(
                    re.sub(r"\|[^|]*\|$", "|", line) if line.startswith("| ") else line
                    for line in head.split("\n")
                ) + "\n## " + tail.partition("\n## ")[2]
            text = re.sub(r"`[^`\n]*`", "", text)
            text = re.sub(r"\]\([^)\s]*\)", "]", text)
            for number, line in enumerate(text.split("\n"), 1):
                for match in banned.finditer(line):
                    offenders.append(f"{path}: {match[0]!r} in {line.strip()[:80]}")
        self.assertFalse(offenders, "Banned words outside code spans:\n" + "\n".join(offenders))

    def test_rule_sections_are_cited(self):
        offenders = []
        for path, text in sorted(self.specs.items()):
            section = text.partition("\n## Rules\n")[2].split("\n## ", 1)[0]
            body = " ".join(" ".join(b for _, b in rules(text)).split()).lower()
            for title in re.findall(r"^#### (.+)$", section, re.M):
                anchor = re.sub(r"[^\w -]", "", title.strip().lower()).replace(" ", "-")
                if title.lower() not in body and f"(#{anchor})" not in body and f"#{anchor})" not in body:
                    offenders.append(f"{path}: #### {title}")
        self.assertFalse(offenders, "No numbered rule cites the heading:\n" + "\n".join(offenders))

    def test_diagnostic_conditions_cite_rules(self):
        cites = re.compile(r"\b[A-Z]+(?:-[A-Z]+)*-\d+\b")
        ranges = re.compile(r"\b[A-Z]+(?:-[A-Z]+)*-\d+ to \S+")
        rules = {i for i in self.spec_ids() if not re.search(r"-S\d+$", i)}
        areas = {i.rsplit("-", 1)[0] for i in rules}
        offenders = []
        for path, text in sorted(self.specs.items()):
            section = text.partition("\n## Diagnostics\n")[2].split("\n## ", 1)[0]
            for line in section.split("\n"):
                if not line.startswith("| `"):
                    continue
                code, _, when, _ = table_cells(line)
                cited = cites.findall(when)
                if not rules.intersection(cited):
                    offenders.append(f"{path}: {code} cites no rule")
                for ref in sorted({c for c in cited if c.rsplit("-", 1)[0] in areas} - rules):
                    offenders.append(f"{path}: {code} cites the undefined rule {ref}")
                if ranges.search(when) or re.search(r"\b\d+ to \d+\b", when):
                    offenders.append(f"{path}: {code} uses a range")
        self.assertFalse(offenders, "Diagnostics When cells:\n" + "\n".join(offenders))

    def test_backlog_references(self):
        rows = set(re.findall(r"^\| (B\d+) \|", self.docs[Path("BACKLOG.md")], re.M))
        offenders = []
        for path, text in sorted(self.docs.items()):
            if path.parent != Path("."):
                continue
            for ref in sorted(set(re.findall(r"\bB\d+\b", text)) - rows):
                offenders.append(f"{path}: {ref}")
        self.assertFalse(offenders, "References to missing BACKLOG rows:\n" + "\n".join(offenders))

    def test_proves_comments_name_known_ids(self):
        known = self.spec_ids()
        offenders = []
        for path in sorted(self.files):
            python = path.suffix == ".py" and (path.parts[0] == "tests" or {"tests", "unit"} <= set(path.parts))
            if not (path.suffix == ".go" or python):
                continue
            text = (ROOT / path).read_text(encoding="utf-8")
            for match in re.finditer(r"^[ \t]*(?://|#) Proves: (.*)$", text, re.M):
                for ref in re.split(r",\s*", match[1].strip().rstrip(".")):
                    if ref not in known:
                        offenders.append(f"{path}: {ref}")
        self.assertFalse(offenders, "Proves comments name unknown IDs:\n" + "\n".join(offenders))

    def test_python_tests_are_gated(self):
        makefile = (ROOT / "Makefile").read_text(encoding="utf-8")
        ungated = {"tests/test_machine_ports.py"}
        offenders = []
        for path in sorted(self.files):
            if path.parent == Path("tests") and re.fullmatch(r"test_\w+\.py", path.name):
                if (f" {path}\n" in makefile) == (str(path) in ungated):
                    offenders.append(str(path))
        self.assertFalse(
            offenders,
            "Python test files that no Makefile target runs, or that run and are still listed as ungated:\n" + "\n".join(offenders),
        )

    def test_command_marks(self):
        offenders = []
        for line in self.specs[SPECS / "cli/commands.md"].split("\n"):
            if not line.startswith("| `"):
                continue
            command, _, mark, _ = table_cells(line)[:4]
            if mark not in MARKS and not CONDITIONAL_MARK.fullmatch(mark):
                offenders.append(f"{command}: {mark}")
        self.assertFalse(offenders, "Marks that the legend does not define:\n" + "\n".join(offenders))

    def test_agent_indexes(self):
        for directory in (SKILLS, Path(".agents/knowledge")):
            index = directory / "index.md"
            for page in self.docs:
                if page != index and directory in page.parents:
                    self.assertIn(f"]({page.relative_to(directory)})", self.docs[index])

    def test_shared_skills(self):
        self.assertTrue(self.skills)
        for path in self.skills:
            with self.subTest(path=str(path)):
                start, header, body = self.docs[path].split("---\n", 2)
                self.assertEqual(start, "")
                info = yaml.safe_load(header)
                self.assertEqual(info["name"], path.parent.name)
                self.assertRegex(info["name"], r"^[a-z0-9]+(-[a-z0-9]+)*$")
                self.assertIsInstance(info["description"], str)
                self.assertTrue(info["description"].strip())
                self.assertTrue(body.strip())
                link = BRIDGE / path.parent.name
                self.assertIn(link, self.links)
                self.assertEqual(
                    os.readlink(ROOT / link), os.path.relpath(path.parent, BRIDGE)
                )

    def test_shared_and_local_settings(self):
        private = {
            "AGENTS.override.md",
            "CLAUDE.local.md",
            ".mcp.json",
            ".claude/settings.local.json",
            ".claude/agents/local.md",
            ".claude/skills/local",
            ".codex/config.toml",
            ".codex/hooks.json",
            ".codex/agents/local.toml",
            ".codex/rules/local.rules",
        }
        shared = {".claude/settings.json", ".codex/rules/bootwright.rules"}
        shared.update(str(BRIDGE / p.parent.name) for p in self.skills)
        ignored = git_paths(
            "check-ignore",
            "--no-index",
            "--stdin",
            "-z",
            stdin=("\0".join(private | shared) + "\0").encode(),
        )
        self.assertEqual(ignored, {Path(name) for name in private})
        actual = {
            p for p in self.files | self.links if p.parts[0] in (".claude", ".codex")
        }
        self.assertEqual(actual, {Path(name) for name in shared})


if __name__ == "__main__":
    unittest.main()
