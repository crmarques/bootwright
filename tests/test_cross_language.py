"""Cross-language agreement: names and tables that Go and the embedded collection each spell must still match.

Every check reads source text or imports the collection's pure helpers; nothing runs Ansible, a
network or a live platform. A disagreement that exists today stays visible in a GAPS table with a
"gap:" reason, so the later batch that repairs it deletes the entry and the check stays on.
"""

import ast
import itertools
import re
import sys
import unittest
import urllib.parse
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "ansible/collections"))
COLLECTION = ROOT / "ansible/collections/ansible_collections/bootwright/core"
PLAYBOOKS = COLLECTION / "playbooks"
PLUGINS = COLLECTION / "plugins"
UTILS = PLUGINS / "module_utils"
from ansible_collections.bootwright.core.plugins.module_utils import (  # noqa: E402
    adapter_protocol, ceph_distribution, ceph_prerequisites, ceph_tunnel, native_resolution,
)

PLAYBOOK_DIRS = "addons|containercluster|controller|infrastructureservices|machine|managedos|storage|substrate"

# Playbooks no Go code reaches today. Each entry is a disagreement between the embedded collection
# and its only caller; delete an entry when Go gains a caller or the playbook leaves the collection.
PENDING_PLAYBOOKS = {
    "addons/instance_apply.yml": "gap: no Go caller; add-on instance play, the add-on runner does not compose it",
    "addons/instance_destroy.yml": "gap: no Go caller; add-on instance play, the add-on runner does not compose it",
    "addons/instance_observe.yml": "gap: no Go caller; add-on instance play, the add-on runner does not compose it",
    "containercluster/admin_prepare_credentials.yml": "gap: no Go caller; admin credential play with no composed phase name",
    "containercluster/admin_update_credentials.yml": "gap: no Go caller; admin credential play with no composed phase name",
    "containercluster/install_destroy.yml": "gap: no Go caller; installProvider sends install only with apply and observe",
    "containercluster/network_apply.yml": "gap: no Go caller; no Go phase named network",
    "containercluster/network_destroy.yml": "gap: no Go caller; no Go phase named network",
    "containercluster/network_observe.yml": "gap: no Go caller; no Go phase named network",
    "controller/setup.yml": "gap: no Go caller; controller setup installs packages with dnf from Go, not this play",
    "infrastructureservices/mirror_files_apply.yml": "gap: no Go caller; runner/scratch.go lists the playbook but no provider composes it",
    "infrastructureservices/mirror_files_destroy.yml": "gap: no Go caller; runner/scratch.go lists the playbook but no provider composes it",
    "infrastructureservices/mirror_files_observe.yml": "gap: no Go caller; runner/scratch.go lists the playbook but no provider composes it",
    "infrastructureservices/mirror_images_apply.yml": "gap: no Go caller; no mirror provider composes it",
    "infrastructureservices/mirror_images_observe.yml": "gap: no Go caller; no mirror provider composes it",
    "infrastructureservices/mirror_release_apply.yml": "gap: no Go caller; runner/scratch.go lists the playbook but no provider composes it",
    "infrastructureservices/mirror_release_observe.yml": "gap: no Go caller; runner/scratch.go lists the playbook but no provider composes it",
    "machine/hardware_apply.yml": "gap: no Go caller; hardware play with no composed name",
    "machine/hardware_observe.yml": "gap: no Go caller; hardware play with no composed name",
    "machine/power_hardware_check.yml": "gap: no Go caller; power.go composes power and power_read only",
    "machine/privilege_observe.yml": "gap: no Go caller; privilege play with no composed name",
    "managedos/discovery_destroy.yml": "gap: no Go caller; disk discovery play with no composed name",
    "managedos/discovery_observe.yml": "gap: no Go caller; disk discovery play with no composed name",
    "storage/core_destroy.yml": "gap: no Go caller; ceph_install.go composes apply and observe only",
    "storage/core_observe_update.yml": "gap: no Go caller; ceph_install.go composes apply and observe only",
    "storage/core_update.yml": "gap: no Go caller; ceph_install.go composes apply and observe only",
    "storage/export_apply.yml": "gap: no Go caller; exports run as core units, not through this play",
    "storage/export_observe.yml": "gap: no Go caller; exports run as core units, not through this play",
    "storage/host_destroy.yml": "gap: no Go caller; ceph_install.go composes apply and observe only",
    "storage/image_apply.yml": "gap: no Go caller; Ceph image play with no composed name",
    "storage/image_observe.yml": "gap: no Go caller; Ceph image play with no composed name",
    "storage/replication_destroy.yml": "gap: no Go caller; replication.go composes apply and observe only",
    "storage/signon_resume.yml": "gap: no Go caller; sign-on play with no composed name",
    "storage/signon_suspend.yml": "gap: no Go caller; sign-on play with no composed name",
    "storage/signon_suspend_prepare.yml": "gap: no Go caller; sign-on play with no composed name",
    "storage/smb_destroy.yml": "gap: no Go caller; ceph_install.go composes apply and observe only",
    "substrate/baremetal_machine_apply.yml": "gap: no Go caller; physical.go composes baremetal observe only",
    "substrate/kubevirt_host_apply.yml": "gap: no Go caller; kubevirt.go composes host observe only",
    "substrate/kubevirt_host_destroy.yml": "gap: no Go caller; kubevirt.go composes host observe only",
    "substrate/kubevirt_machine_root_reset.yml": "gap: no Go caller; root reset play with no composed name",
    "substrate/libvirt_machine_root_reset.yml": "gap: no Go caller; root reset play with no composed name",
    "substrate/vsphere_machine_root_reset.yml": "gap: no Go caller; root reset play with no composed name",
}

# Registered warning codes the specifications never document.
WARNING_SPEC_GAPS = {}


def read(path):
    return Path(path).read_text(encoding="utf-8")


def go_sources():
    """Non-test Go files outside the collection, and the collection's own assets.go.

    The runner's books.go and scratch.go list playbooks as policy tables, not as callers."""
    found = {}
    tables = {ROOT / "internal/runner/books.go", ROOT / "internal/runner/scratch.go"}
    for top in ("internal", "cmd", "addons", "api"):
        for path in sorted((ROOT / top).rglob("*.go")):
            if not path.name.endswith("_test.go") and path not in tables:
                found[path] = read(path)
    found[ROOT / "ansible/assets.go"] = read(ROOT / "ansible/assets.go")
    return found


def playbook_files():
    return {str(path.relative_to(PLAYBOOKS)) for path in PLAYBOOKS.rglob("*") if path.is_file()}


def need(testcase, text, pattern, label):
    found = re.findall(pattern, text)
    testcase.assertTrue(found, "anchor for %s is gone: update the model in this test with the Go change" % label)
    return found


def composed_playbooks(testcase):
    """Every playbook name the Go source composes, read from the call sites that build it."""
    sources = go_sources()
    names = set()
    for text in sources.values():
        names.update(re.findall(r'"((?:%s)/[a-z0-9_]+\.yml)"' % PLAYBOOK_DIRS, text))
    providers = {path.name: text for path, text in sources.items() if path.parent == ROOT / "internal/providers"}

    install = providers["ceph_install.go"]
    kinds = need(testcase, install, r'"storage/(\w+)_"', "ceph_install.go book families")
    verbs = need(testcase, install, r'run(?:Core|Unit|Hosts)\(ctx, j(?:, \w+)?, "(\w+)"', "ceph_install.go verbs")
    names.update("storage/%s_%s.yml" % pair for pair in itertools.product(kinds, set(verbs)))
    for verb in need(testcase, providers["replication.go"], r'runPair\(ctx, j, req, "(\w+)"', "replication.go verbs"):
        names.add("storage/replication_%s.yml" % verb)
    need(testcase, providers["install_agent.go"], r'"containercluster/" \+ phase \+ "_" \+ verb', "install_agent.go book composition")
    phases = set()
    for text in providers.values():
        phases.update(re.findall(r'\.send\(ctx, [\w.]+, "(\w+)", "(\w+)"', text))
    testcase.assertTrue(phases, "no containercluster send call found")
    names.update("containercluster/%s_%s.yml" % pair for pair in phases)

    libvirt = providers["libvirt.go"] + providers["libvirt_network.go"]
    need(testcase, libvirt, r'"substrate/libvirt_" \+ kind \+ "_" \+ verb', "libvirt.go book composition")
    pairs = set(re.findall(r'effect\(ctx, s, r, "(\w+)", [^"\n]*?"(\w+)"\)', libvirt))
    pairs.update(re.findall(r'\.call\(ctx, "(\w+)", "(\w+)"', libvirt))
    pairs.update(("machine", book) for book in re.findall(r'book, request :?= "(\w+)"', libvirt))
    names.update("substrate/libvirt_%s_%s.yml" % pair for pair in pairs if pair[0] != "network")

    kubevirt = providers["kubevirt.go"]
    need(testcase, kubevirt, r'"substrate/kubevirt_" \+ subject \+ "_" \+ verb', "kubevirt.go book composition")
    names.update("substrate/kubevirt_host_%s.yml" % verb for verb in re.findall(r'invoke\(ctx, s, "host", "(\w+)"', kubevirt))
    names.update("substrate/kubevirt_machine_%s.yml" % verb for verb in re.findall(r'd\.invoke\(ctx, s, r, "(\w+)"\)', kubevirt))

    vsphere = providers["vsphere.go"]
    need(testcase, vsphere, r'"substrate/vsphere_" \+ book', "vsphere.go book composition")
    names.update("substrate/vsphere_%s.yml" % book for book in re.findall(r'h\.call\(ctx, vc, "(\w+)"', vsphere))
    names.update("substrate/vsphere_machine_%s.yml" % verb for verb in re.findall(r'd\.invoke\(ctx, s, r, "(\w+)"\)', vsphere))

    power = providers["power.go"]
    need(testcase, power, r'"machine/" \+ book \+ "\.yml"', "power.go book composition")
    names.update("machine/%s.yml" % book for book in re.findall(r'book :?= "(\w+)"', power))

    managed = sources[ROOT / "internal/services/managed.go"]
    need(testcase, managed, r'"infrastructureservices/" \+ d\.kind\.play \+ "_" \+ verb \+ "\.yml"', "managed.go book composition")
    plays = need(testcase, sources[ROOT / "internal/services/kinds.go"], r'\bplay: "(\w+)"', "kinds.go plays")
    service_verbs = need(testcase, managed, r'd\.invoke\(ctx, s, r, "(\w+)"\)', "managed.go verbs")
    names.update("infrastructureservices/%s_%s.yml" % pair for pair in itertools.product(plays, set(service_verbs)))

    assets = sources[ROOT / "ansible/assets.go"]
    for name in need(testcase, assets, r'\[\]string\{((?:"[\w.]+",? ?)+)\}', "assets.go retirement books"):
        names.update("storage/" + item for item in re.findall(r'"([\w.]+)"', name))
    names.update("storage/" + item for item in re.findall(r'playbooks/storage/([\w.]+)"', assets))
    return names


class Playbooks(unittest.TestCase):
    # Proves: ARCHITECTURE-2
    def test_every_composed_playbook_exists(self):
        missing = sorted(composed_playbooks(self) - playbook_files())
        self.assertEqual(missing, [], "Go composes a playbook the embedded collection lacks")

    # Proves: ARCHITECTURE-2
    def test_every_playbook_has_a_caller_or_a_pending_reason(self):
        files = playbook_files()
        orphans = files - composed_playbooks(self)
        self.assertEqual(sorted(orphans - set(PENDING_PLAYBOOKS)), [], "playbook with no Go caller and no pending entry")
        self.assertEqual(sorted(set(PENDING_PLAYBOOKS) - orphans), [], "pending entry names a playbook that is gone or has a caller now")
        for name, reason in PENDING_PLAYBOOKS.items():
            self.assertTrue(reason.startswith(("gap:", "pending:")) and len(reason) > 12, name)

    def test_scratch_list_names_playbooks(self):
        scratch = read(ROOT / "internal/runner/scratch.go")
        listed = need(self, scratch, r'scratchBooks = \[\]string\{\n((?:\t"[a-z_/.]+",\n)+)\}', "scratch.go book list")
        files = playbook_files()
        names = re.findall(r'"([a-z_/.]+)"', listed[0])
        self.assertTrue(names, "scratch.go lists no playbook")
        for name in names:
            self.assertIn(name, files, "scratch entry %s names no playbook" % name)


def string_tuple(path, name):
    for node in ast.walk(ast.parse(read(path))):
        if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == name for t in node.targets):
            return ast.literal_eval(node.value)
    raise AssertionError("%s has no %s" % (path, name))


class ServiceIds(unittest.TestCase):
    def go_ids(self):
        kinds = read(ROOT / "internal/services/kinds.go")
        implementations = set(re.findall(r'\bimplementation: "([a-z-]+-v[0-9]+)"', kinds))
        versions = set(re.findall(r'\bversion: "([a-z-]+-v[0-9]+)"', kinds)) - {"managed-service-v1"}
        self.assertEqual(len(implementations), 4, implementations)
        self.assertEqual(len(versions), 1, versions)
        return implementations, versions

    def vars_ids(self):
        vars_text = read(COLLECTION / "roles/infra_managed_service/vars/main.yml")
        block = vars_text.split("infra_managed_service_implementations:\n", 1)[1]
        return set(re.findall(r"^  ([a-z-]+-v[0-9]+):$", block, re.M))

    def test_implementation_ids_agree_across_go_vars_and_services(self):
        implementations, versions = self.go_ids()
        projection = UTILS / "managed_service_projection.py"
        services = set()
        for node in ast.walk(ast.parse(read(projection))):
            if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "SERVICES" for t in node.targets):
                services = {key.value for key in node.value.keys}
        self.assertEqual(self.vars_ids(), implementations | versions, "role vars and kinds.go")
        self.assertEqual(services, implementations | versions, "SERVICES rows and kinds.go")

    # The kinds table in Go is the one owner of the service kinds and their ids:
    # the role's argument spec admits any, and its vars table refuses an unknown id.
    # Only the request protocol version and the artifact server entry point's own
    # kind stay fixed in the spec, as observe asserts neither elsewhere.
    def test_argument_specs_name_no_service_kind_or_id(self):
        implementations, versions = self.go_ids()
        table = read(ROOT / "internal/services/kinds.go")
        kinds = set(re.findall(r"^\t\tapi\.(\w+): \{$", table, re.M))
        self.assertEqual(len(kinds), 5, kinds)
        owned = implementations | versions | kinds - {"ArtifactServer"}
        specs = read(COLLECTION / "roles/infra_managed_service/meta/argument_specs.yml")
        choices = set(re.findall(r"^\s+- (\S+)$", specs, re.M))
        self.assertEqual(choices & owned, set(), "argument_specs repeat the kinds table")

    # Proves: SERVICES-10
    def test_firewall_transports_match_the_sockets_each_kind_binds(self):
        table = read(ROOT / "internal/services/kinds.go")
        blocks = re.split(r"^\t\tapi\.(\w+): \{$", table, flags=re.M)[1:]
        go = {}
        for kind, body in zip(blocks[::2], blocks[1::2]):
            (listed,) = need(self, body, r'\btransports: \[\]string\{([^}]*)\}', "%s transports" % kind)
            go[kind] = tuple(re.findall(r'"(\w+)"', listed))
        transports = {}
        for node in ast.walk(ast.parse(read(UTILS / "infra_service.py"))):
            if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "TRANSPORTS" for t in node.targets):
                transports = ast.literal_eval(node.value)
        # The artifact server binds TCP only, as infra_service_ownership claims it.
        transports["ArtifactServer"] = ("tcp",)
        self.assertEqual({kind: tuple(sorted(value)) for kind, value in go.items()},
                         {kind: tuple(sorted(value)) for kind, value in transports.items()})

    def test_unit_check_reads_product_paths_from_service_rows(self):
        text = read(UTILS / "managed_service_projection.py")
        (function,) = [node for node in ast.walk(ast.parse(text))
                       if isinstance(node, ast.FunctionDef) and node.name == "runs_configuration"]
        literals = {node.value for node in ast.walk(function) if isinstance(node, ast.Constant) and isinstance(node.value, str)}
        self.assertEqual([value for value in literals if value.startswith(("/etc/", "/var/", "/usr/"))], [])

    def test_artifact_server_id_is_read_from_request_version(self):
        implementations, versions = self.go_ids()
        (artifact,) = versions
        role = COLLECTION / "roles/infra_managed_service/tasks"
        for name in ("artifact_server_apply.yml", "artifact_server_destroy.yml", "artifact_server_observe.yml"):
            self.assertEqual(re.findall(r"infra_managed_service_selected: (\S+)", read(role / name)), [artifact], name)
        for name in ("apply.yml", "destroy.yml"):
            text = read(role / name)
            self.assertEqual(set(re.findall(r"bootwright_managed_service_request\.version == '([^']+)'", text)),
                             {artifact, "managed-service-v1"}, name)
            self.assertIn("bootwright_managed_service_request.implementation", text, name)
        self.assertEqual(re.findall(r'^ARTIFACT_SERVER = "([^"]+)"', read(PLUGINS / "modules/infra_service_inspect.py"), re.M), [artifact])
        self.assertIn(artifact, read(PLUGINS / "modules/infra_service_ownership.py"))
        self.assertTrue(implementations.isdisjoint(versions))

    def test_no_file_spells_an_unknown_service_id(self):
        implementations, versions = self.go_ids()
        known = implementations | versions
        pattern = re.compile(r"\b(?:registry|artifact-server|ntp-server|proxy|dns-server)-[a-z]+-v[0-9]+\b")
        scanned = [path for top in (COLLECTION / "roles", PLUGINS) for path in top.rglob("*")
                   if path.is_file() and path.suffix in (".py", ".yml", ".j2") and "/tests/" not in str(path)]
        scanned += [path for path in go_sources() if path.parent == ROOT / "internal/services"]
        for path in scanned:
            for found in pattern.findall(read(path)):
                self.assertIn(found, known, "%s spells %s" % (path.relative_to(ROOT), found))


class CephRoots(unittest.TestCase):
    def grant(self, **extra):
        versions = {"ceph": "1-1", "ansible": "2-1", "license": "3-1"}
        versions.update(extra)
        return {"policy": "ceph-package-transaction-v1", "requirements": {"cephPackages": True}, "versions": versions}

    def roots(self, **extra):
        return {name for _key, name, _requested in native_resolution.selected_roots(self.grant(**extra))}

    def rows(self, conditions):
        return {row.package for row in ceph_prerequisites.rows(frozenset(conditions))}

    def test_selected_roots_match_prerequisite_rows(self):
        cases = ((set(), {}), ({"nfsGanesha"}, {"nfsGanesha": "4-1"}), ({"inheritedPolicy"}, {"inheritedPolicy": "5-1"}),
                 ({"encryptedOSD"}, {"encryptedOSD": "latest"}))
        for conditions, extra in cases:
            expected = self.rows(conditions)
            roots = self.roots(**extra)
            self.assertEqual(roots - expected, set(), "selected root with no prerequisite row for %s" % sorted(conditions))
            self.assertEqual(expected - roots, set(), "prerequisite row no selected root installs for %s" % sorted(conditions))

    def test_conditional_rows_have_a_version_selection(self):
        gated = {row.condition for row in ceph_prerequisites.ROWS if row.condition != ceph_prerequisites.ALWAYS}
        self.assertEqual(gated, {"nfsGanesha", "inheritedPolicy", "encryptedOSD"})

    def test_every_conditional_row_has_a_selected_root(self):
        every = self.rows(ceph_prerequisites.CONDITIONS - {ceph_prerequisites.ALWAYS})
        roots = self.roots(nfsGanesha="4-1", inheritedPolicy="5-1", encryptedOSD="latest")
        self.assertEqual(every - roots, set())


class CephDistribution(unittest.TestCase):
    """The Go distribution facts and the names the host transaction spells describe one vendor."""

    def go_fields(self):
        text = read(ROOT / "internal/providers/ceph_distribution.go")
        (current,) = need(self, text, r"func currentCephDistribution\(\) cephDistribution \{ return (\w+) \}", "current distribution")
        (body,) = need(self, text, r"var %s = cephDistribution\{\n((?:\t.+\n)+)\}" % current, "distribution value")
        return dict(re.findall(r"^\t(\w+):\s+(.+),$", body, re.M))

    def test_python_names_follow_the_go_distribution(self):
        fields = self.go_fields()
        self.assertEqual(set(fields), {"Repository", "LicenceRequired", "CallHomeEndpoint"})
        vendor = {urllib.parse.urlsplit(ast.literal_eval(fields[key])).hostname.split(".")[-2]
                  for key in ("Repository", "CallHomeEndpoint")}
        self.assertEqual(len(vendor), 1, vendor)
        (vendor,) = vendor
        names = {ceph_distribution.REPOSITORY, ceph_distribution.LICENCE_PACKAGE} | ceph_distribution.REPOSITORY_ROLES
        self.assertTrue(all(name.startswith(vendor + "-") for name in names), names)
        self.assertEqual(fields["LicenceRequired"], "true")
        self.assertIn(ceph_distribution.LICENCE_PACKAGE, {row.package for row in ceph_prerequisites.ROWS})

    def test_no_other_module_spells_the_distribution(self):
        names = (ceph_distribution.REPOSITORY, ceph_distribution.LICENCE_PACKAGE, "public.dhe.ibm.com")
        for path in sorted(UTILS.glob("*.py")):
            if path.name == "ceph_distribution.py":
                continue
            literals = {node.value for node in ast.walk(ast.parse(read(path)))
                        if isinstance(node, ast.Constant) and isinstance(node.value, str)}
            self.assertEqual([value for value in literals if any(name in value for name in names)], [], path.name)


class SSHCryptoPolicy(unittest.TestCase):
    """The controller client (internal/trust/sshpolicy.go) and the Ceph tunnel copy one crypto-policy boundary."""

    # Proves: ACCESS-50
    def test_go_and_the_tunnel_admit_the_same_policy_directives(self):
        text = read(ROOT / "internal/trust/sshpolicy.go")
        (table,) = need(self, text, r"var cryptoDirectives = map\[string\]string\{\n((?:\t.+\n)+)\}", "sshpolicy.go cryptoDirectives")
        go = set(re.findall(r'^\t"([a-z]+)":', table, re.M))
        self.assertEqual(go, set(ceph_tunnel.CRYPTO_DIRECTIVES))

    # Proves: ACCESS-50
    def test_both_pin_the_same_sha2_signatures_for_an_rsa_key(self):
        text = read(ROOT / "internal/trust/hostkeys.go")
        (listed,) = need(self, text, r'if k\.Type == "ssh-rsa" \{\n\t\treturn "([a-z0-9,-]+)"', "hostkeys.go RSA algorithms")
        self.assertEqual(tuple(name for name in listed.split(",") if name != "ssh-rsa"), ceph_tunnel.HOST_KEY_ALGORITHMS["ssh-rsa"])


class WarningCodes(unittest.TestCase):
    def test_go_and_python_register_the_same_codes(self):
        record = read(ROOT / "internal/adapterprotocol/record.go")
        (listed,) = need(self, record, r"var warningCodes = \[\]string\{([^}]*)\}", "record.go warningCodes")
        go = re.findall(r'"([a-z.-]+)"', listed)
        self.assertEqual(list(adapter_protocol.WARNING_CODES), go)
        self.assertEqual(len(set(go)), len(go))

    def test_go_and_python_bound_warnings_alike(self):
        record = read(ROOT / "internal/adapterprotocol/record.go")
        pairs = (("MaxWarnings", "MAX_WARNINGS"), ("MaxWarningMessage", "MAX_WARNING_MESSAGE"),
                 ("maxWarningKind", "MAX_WARNING_KIND"), ("maxWarningName", "MAX_WARNING_NAME"))
        for go, python in pairs:
            (value,) = need(self, record, r"\b%s\s*=\s*(\d+)" % go, "record.go " + go)
            self.assertEqual(int(value), getattr(adapter_protocol, python), python)

    def test_every_emitted_code_is_registered(self):
        emitted = set()
        for path in (PLUGINS / "action").glob("*.py"):
            emitted.update(re.findall(r'\{"code": "([a-z]+\.[a-z-]+)"', read(path)))
        self.assertTrue(emitted)
        self.assertEqual(emitted - set(adapter_protocol.WARNING_CODES), set())
        self.assertEqual(set(adapter_protocol.WARNING_CODES) - emitted, set(), "registered code no adapter emits")

    def test_every_code_is_documented(self):
        specs = "".join(read(path) for path in (ROOT / "specs").rglob("*.md"))
        undocumented = {code for code in adapter_protocol.WARNING_CODES if "`%s`" % code not in specs}
        self.assertEqual(undocumented, set(WARNING_SPEC_GAPS), "warning spec gap table is out of date")
        for reason in WARNING_SPEC_GAPS.values():
            self.assertTrue(reason.startswith("gap:"))


if __name__ == "__main__":
    unittest.main()
