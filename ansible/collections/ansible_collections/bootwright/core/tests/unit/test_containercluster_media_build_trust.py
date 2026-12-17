"""The image build verifies the release's registry against the cluster's trust.

`openshift-install agent create image` reads the release payload through
`oc adm release info` and `oc image extract`, each with --insecure=true
(pkg/asset/agent/image/releaseextract.go in 4.20 and 4.21,
pkg/asset/rhcos/releaseextract.go in 4.22 and later, and
DetermineReleaseImageArch in pkg/asset/agent/common.go, openshift/installer),
and oc then hands
library-go's registry client a transport that skips certificate verification
(SecurityOptions.NewContext in pkg/cli/image/manifest/manifest.go, openshift/oc;
Context.Ping in pkg/image/registryclient/client.go, openshift/library-go). The
installer runs oc by name with its own environment (ExecuteOC in
pkg/asset/agent/oc.go), so the build leads its search path with a wrapper that
drops that flag and ends with --insecure=false, and names in SSL_CERT_DIR,
which Go's crypto/x509 reads on Linux beside the system bundle file, a private
directory holding the trust bundles the cluster selects. A base-image read
that fails only warns, and the installer then downloads the base image from
its compiled stream URL (retrieveBaseIso in pkg/asset/agent/image/baseiso.go
for 4.20 and 4.21, pkg/asset/rhcos/iso.go for 4.22), so the build refuses when
the installer's log records that fallback. These cases render the role's real
tasks: the build steps name the lent bundle, the wrapper drops only the flag
and leaves insecure reads off whatever follows, the lent file is written
private in private directories, the build's always section removes it whether
or not the build succeeded, and a logged fallback refuses the build.

Rendering the task files needs Ansible's controller (DataLoader and Templar),
which ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import contextlib
import json
import os
import pathlib
import socket
import stat
import subprocess
import threading

import pytest
from ansible.module_utils.testing import patch_module_args
from ansible.modules import file as file_module
from ansible.modules import find as find_module
from ansible.template import Templar

from ansible_collections.bootwright.core.plugins.modules import private_file
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

MEDIA = pathlib.Path(__file__).resolve().parents[2] / "roles" / "containercluster_media_agent"
WORK = "/var/lib/bootwright-hosted/lab/clusters/sno"
OC = "/var/lib/bootwright/tools/oc/4.21.15/oc"
ROUTED = ("Build the image this cluster's nodes boot", "Generate native cluster manifests for encrypted installation")
LEND = "Lend the cluster's selected trust bundles to the build"
WRAP = "Write the client wrapper the installer finds as oc"
CREATE = "Create the private directories the build's trust and client wrapper live in"
REMOVE = "Remove the trust and client wrapper lent to the build"


def build():
    loaded = LOADER.load_from_file(str(MEDIA / "tasks" / "build.yml"), trusted_as_template=True)
    blocks = [task for task in loaded if isinstance(task, dict) and "block" in task]
    assert len(blocks) == 1
    return blocks[0]


def task(section, name):
    matches = [entry for entry in build().get(section) or [] if isinstance(entry, dict) and entry.get("name") == name]
    assert len(matches) == 1, "build.yml has %d tasks named %r in its %s" % (len(matches), name, section)
    return matches[0]


def certificate(index):
    """A PEM block standing for one CA bundle; rendering never parses it."""
    return "-----BEGIN CERTIFICATE-----\nQ0EtYnVuZGxl%02d\n-----END CERTIFICATE-----" % index


def scope(work=WORK, bundles=(), **variables):
    values = dict(LOADER.load_from_file(str(MEDIA / "defaults" / "main.yml"), trusted_as_template=True))
    request = {"workRoot": work, "buildEgress": {"HTTPS_PROXY": "http://proxy.example.test:3128"}, "installConfig": {}}
    material = {}
    runtime = {"oc": OC, "installer": "/installer"}
    if bundles:
        request["trustBundleRefs"] = ["ca-%d" % index for index in range(len(bundles))]
        material.update(("trustBundle%d" % index, str(path)) for index, path in enumerate(bundles))
    values.update(bootwright_cluster_media_request=request, bootwright_cluster_media_material=material, bootwright_cluster_media_values=runtime)
    values.update(variables)
    return values


def render(value, variables):
    return Templar(loader=LOADER, variables=variables).template(value)


def lent(tmp_path, count):
    bundles = []
    for index in range(count):
        bundle = tmp_path / ("trust-%d" % index)
        bundle.write_text("\n" + certificate(index) + "\n\n")
        bundles.append(bundle)
    return bundles


def test_every_build_step_names_the_lent_bundle_and_leads_with_the_wrapper(tmp_path):
    variables = scope(bundles=lent(tmp_path, 2))
    for name in ROUTED:
        assert task("block", name)["environment"] == "{{ containercluster_media_agent_environment }}"
    environment = render(task("block", ROUTED[0])["environment"], variables)
    trust = WORK + "/.bootwright-build/trust"
    assert environment["SSL_CERT_DIR"].split(":") == [trust, "/etc/pki/tls/certs", "/etc/ssl/certs"]
    assert environment["PATH"].split(":") == [WORK + "/.bootwright-build/bin", os.path.dirname(OC), "/usr/bin", "/usr/sbin"]
    assert environment["HTTPS_PROXY"] == "http://proxy.example.test:3128"
    lend = task("block", LEND)
    destination = render(lend["bootwright.core.private_file"]["path"], variables)
    assert destination == trust + "/selected.pem"
    assert render(task("block", WRAP)["ansible.builtin.copy"]["dest"], variables) == WORK + "/.bootwright-build/bin/oc"


def test_concurrent_cluster_builds_never_share_the_installers_cache():
    """The installer removes and extracts the base image into its user cache.

    Two clusters building under one HOME raced on the same
    image_cache/coreos-x86_64.iso, and one build failed at random.
    """
    first = render(task("block", ROUTED[0])["environment"], scope())
    second = render(task("block", ROUTED[0])["environment"], scope(work="/var/lib/bootwright-hosted/lab/clusters/other"))
    assert first["XDG_CACHE_HOME"] == WORK + "/.bootwright-build/cache"
    assert second["XDG_CACHE_HOME"] == "/var/lib/bootwright-hosted/lab/clusters/other/.bootwright-build/cache"
    created = [render(entry, scope()) for entry in task("block", CREATE)["loop"]]
    assert first["XDG_CACHE_HOME"] in created
    assert render(task("always", REMOVE)["ansible.builtin.file"]["path"], scope()) == WORK + "/.bootwright-build"


def test_an_installer_failure_publishes_its_closed_reason():
    built = task("block", "Build the image this cluster's nodes boot")
    assert built["failed_when"] is False
    refusal = task("block", "Refuse a build the installer failed")

    def ended(rc):
        return scope(bootwright_cluster_media_request={"workRoot": WORK, "identity": {"cluster": "sno"}},
                     containercluster_media_agent_built={"rc": rc},
                     containercluster_media_agent_budget_spent_codes=[124, 137, -9])

    def refuses(rc):
        rendering = Templar(loader=LOADER, variables=ended(rc))
        return [rendering.evaluate_conditional(condition) for condition in refusal["when"]]

    assert refuses(1) == [True, True]
    assert refusal["ansible.builtin.include_tasks"] == "refuse.yml"
    assert refusal["vars"]["containercluster_media_agent_refusal"] == "build-refused"
    for rc in (0, 124, 137, -9):
        assert False in refuses(rc), rc


def test_the_lent_bundle_holds_the_selected_bundles_in_order(tmp_path):
    """Eleven bundles, so ordering them by variable name, which puts
    trustBundle10 before trustBundle2, differs from the order the cluster
    selects them in; the same order as the install configuration's
    additionalTrustBundle."""
    lend = task("block", LEND)
    variables = scope(bundles=lent(tmp_path, 11))
    variables.update(lend["vars"])
    assert Templar(loader=LOADER, variables=variables).evaluate_conditional(lend["when"]) is True
    content = render(lend["bootwright.core.private_file"]["content"], variables)
    assert content == "\n".join(certificate(index) for index in range(11)) + "\n"


def test_a_cluster_selecting_no_trust_bundle_lends_none():
    lend = task("block", LEND)
    variables = scope()
    assert Templar(loader=LOADER, variables=variables).evaluate_conditional(lend["when"]) is False


def run(module, arguments, capsys):
    capsys.readouterr()
    with patch_module_args(arguments), pytest.raises(SystemExit):
        module.main()
    return json.loads(capsys.readouterr().out)


def test_the_lent_bundle_is_private_and_removed_after_the_build(tmp_path, capsys):
    work = tmp_path / "work"
    work.mkdir(mode=0o700)
    variables = scope(work=str(work), bundles=lent(tmp_path, 1))
    create = task("block", CREATE)
    arguments = render({key: value for key, value in create["ansible.builtin.file"].items() if key != "path"}, variables)
    assert (arguments.pop("owner"), arguments.pop("group"), arguments["mode"]) == ("root", "root", "0700")
    for item in render(create["loop"], variables):
        run(file_module, dict(arguments, path=item), capsys)
        assert stat.S_IMODE(os.stat(item).st_mode) == 0o700
    lend = task("block", LEND)
    variables.update(lend["vars"])
    written = render(lend["bootwright.core.private_file"], variables)
    assert "mode" not in written
    private_file.write(written["path"], written["content"], "0600", os.getuid(), os.getgid())
    assert stat.S_IMODE(os.stat(written["path"]).st_mode) == 0o600

    removal = render(task("always", REMOVE)["ansible.builtin.file"], variables)
    assert removal["state"] == "absent"
    assert pathlib.Path(written["path"]).is_relative_to(removal["path"])
    run(file_module, removal, capsys)
    assert not os.path.lexists(written["path"])
    assert sorted(os.listdir(work)) == []


def test_the_build_block_removes_what_it_lent_on_every_outcome():
    """The always section runs after a failed or stopped build too, and it is
    the block's only one, so nothing lent outlives the attempt."""
    block = build()
    assert [entry["name"] for entry in block["always"]] == [REMOVE]
    names = [entry["name"] for entry in block["block"]]
    for name in ROUTED:
        assert names.index(CREATE) < names.index(LEND) < names.index(WRAP) < names.index(name)


def wrapper(tmp_path):
    client = tmp_path / "client"
    client.write_text("#!/bin/sh\nfor argument do printf '%s\\n' \"$argument\"; done\n")
    client.chmod(0o700)
    variables = scope(bundles=(), bootwright_cluster_media_material={}, bootwright_cluster_media_values={"oc": str(client)})
    content = render(task("block", WRAP)["ansible.builtin.copy"]["content"], variables)
    script = tmp_path / "oc"
    script.write_text(content)
    script.chmod(0o700)
    return script


def test_the_wrapper_drops_the_installers_insecure_flag_and_mirror_file_and_keeps_every_other_argument(tmp_path):
    """The installer's own extraction call, as extractFileFromImage builds it, of an image no entry maps."""
    script = wrapper(tmp_path)
    arguments = ["image", "extract", "--path=/coreos/coreos-x86_64.iso:/cache", "--filter-by-os=linux/amd64",
                 "--insecure=true", "--confirm", "--icsp-file=/tmp/icsp-file 1", "--insecure",
                 "quay.io/openshift-release-dev/ocp-v4.0-art-dev@sha256:" + "a" * 64, "--registry-config=/tmp/registry-config"]
    finished = subprocess.run([str(script)] + arguments, capture_output=True, text=True, check=True)
    kept = [argument for argument in arguments if argument not in ("--insecure=true", "--insecure", "--icsp-file=/tmp/icsp-file 1")]
    assert finished.stdout.splitlines() == kept + ["--insecure=false"]


def insecure(arguments):
    """The value pflag gives a boolean flag: its last occurrence wins, a bare
    flag is true, and a value is read as strconv.ParseBool reads it."""
    value = False
    for argument in arguments:
        if argument == "--insecure":
            value = True
        elif argument.startswith("--insecure="):
            spelled = argument.split("=", 1)[1]
            assert spelled in ("1", "t", "T", "TRUE", "true", "True", "0", "f", "F", "FALSE", "false", "False")
            value = spelled in ("1", "t", "T", "TRUE", "true", "True")
    return value


@pytest.mark.parametrize("spelling", ["--insecure=True", "--insecure=1", "--insecure=TRUE", "--insecure=t", "--insecure=true", "--insecure"])
def test_no_later_spelling_turns_insecure_reads_back_on(tmp_path, spelling):
    script = wrapper(tmp_path)
    arguments = ["adm", "release", "info", "--insecure=true", "quay.io/openshift-release-dev/ocp-release@sha256:" + "b" * 64, spelling]
    assert insecure(arguments) is True
    finished = subprocess.run([str(script)] + arguments, capture_output=True, text=True, check=True)
    assert insecure(finished.stdout.splitlines()) is False
    assert finished.stdout.splitlines()[-1] == "--insecure=false"


def test_an_explicit_insecure_false_ends_the_call_once(tmp_path):
    script = wrapper(tmp_path)
    arguments = ["image", "info", "--insecure=false", "registry.example.test/release@sha256:" + "c" * 64]
    finished = subprocess.run([str(script)] + arguments, capture_output=True, text=True, check=True)
    assert finished.stdout.splitlines() == ["image", "info", "registry.example.test/release@sha256:" + "c" * 64, "--insecure=false"]


FALLBACK_READ = "Read whether the installer fell back from the release's base image"
FALLBACK_REFUSAL = "Refuse an image built from a downloaded base image"
EXTRACTED = 'level=info msg="Extracting base ISO from release payload"\nlevel=info msg="Generated ISO at agent.x86_64.iso"\n'
WARNED = 'level=warning msg="Failed to extract base ISO from release payload - check registry configuration"\n'
DOWNLOADED = 'level=info msg="Downloading base ISO"\n'


def fallback(tmp_path, capsys, log):
    """The read run by the real find module over one installer log, then
    whether the build refuses after it."""
    work = tmp_path / "work"
    work.mkdir()
    (work / ".openshift_install.log").write_text(log)
    (work / "install-config.yaml").write_text("Downloading base ISO\n")
    variables = scope(work=str(work))
    read = task("block", FALLBACK_READ)
    variables[read["register"]] = run(find_module, render(read["ansible.builtin.find"], variables), capsys)
    return Templar(loader=LOADER, variables=variables).evaluate_conditional(task("block", FALLBACK_REFUSAL)["when"])


@pytest.mark.parametrize("log", [EXTRACTED + WARNED + DOWNLOADED, EXTRACTED + DOWNLOADED, WARNED])
def test_a_logged_fallback_to_a_downloaded_base_image_refuses_the_build(tmp_path, capsys, log):
    assert fallback(tmp_path, capsys, log) is True


def test_a_base_image_read_from_the_release_builds(tmp_path, capsys):
    """Another file of the work area naming the message is not the log."""
    assert fallback(tmp_path, capsys, EXTRACTED) is False


def test_the_fallback_is_read_after_the_build_and_before_anything_is_published():
    names = [entry["name"] for entry in build()["block"]]
    assert names.index(ROUTED[0]) < names.index(FALLBACK_READ) < names.index(FALLBACK_REFUSAL) < names.index("Find the image the installer produced")
    refusal = task("block", FALLBACK_REFUSAL)
    assert refusal["ansible.builtin.include_tasks"] == "refuse.yml"
    assert refusal["vars"]["containercluster_media_agent_refusal"] == "build-source-unreachable"


def test_the_wrapper_runs_the_published_client_by_its_path(tmp_path):
    content = render(task("block", WRAP)["ansible.builtin.copy"]["content"],
                     scope(bootwright_cluster_media_values={"oc": "/var/lib/bootwright/tools/o c/oc"}))
    assert content.splitlines()[0] == "#!/usr/bin/python3 -I"
    assert content.splitlines()[-1] == "raise SystemExit(main('/var/lib/bootwright/tools/o c/oc', [], sys.argv[1:]))"
    copy = task("block", WRAP)["ansible.builtin.copy"]
    assert (copy["owner"], copy["group"], copy["mode"]) == ("root", "root", "0700")


RELEASE = "quay.io/openshift-release-dev/ocp-release@sha256:" + "d" * 64
COMPONENT = "quay.io/openshift-release-dev/ocp-v4.0-art-dev@sha256:" + "e" * 64
ARCH_TEMPLATE = ('-o=go-template={{if and .metadata.metadata (index . "metadata" "metadata" "release.openshift.io/architecture")}}'
                 '{{index . "metadata" "metadata" "release.openshift.io/architecture"}}{{else}}{{.config.architecture}}{{end}}')
ICSP = "--icsp-file=/tmp/icsp-file1234"
REGISTRY_CONFIG = "--registry-config=/tmp/registry-config5678"
# Every oc call each qualified installer release makes, as its source builds
# it: DetermineReleaseImageArch (pkg/asset/agent/common.go) passes no mirror
# file; getImageFromRelease and extractFileFromImage add --icsp-file when the
# configuration has mirrors (pkg/asset/agent/image/releaseextract.go in 4.20
# and 4.21, getMirrorArg in pkg/asset/rhcos/releaseextract.go in 4.22), and
# ExecuteOC (pkg/asset/agent/oc.go) appends the registry configuration.
CALL_SHAPES = {
    release: {
        "architecture": ["adm", "release", "info", RELEASE, ARCH_TEMPLATE, "--insecure=true", REGISTRY_CONFIG],
        "image-for": ["adm", "release", "info", "--image-for=machine-os-images", "--filter-by-os=linux/amd64", "--insecure=true", ICSP,
                      RELEASE, REGISTRY_CONFIG],
        "extract": ["image", "extract", "--path=/coreos/coreos-x86_64.iso:/root/.cache/agent/image_cache", "--filter-by-os=linux/amd64",
                    "--insecure=true", "--confirm", ICSP, COMPONENT, REGISTRY_CONFIG],
    }
    for release in ("4.20", "4.21", "4.22")
}
EXACT = [
    {"source": "quay.io/openshift-release-dev/ocp-release", "sourcePolicy": "NeverContactSource",
     "mirrors": ["first.example.test:5000/mirror/ocp-release", "second.example.test/mirror/ocp-release"]},
    {"source": "quay.io/openshift-release-dev/ocp-v4.0-art-dev", "sourcePolicy": "NeverContactSource",
     "mirrors": ["first.example.test:5000/mirror/ocp-v4.0-art-dev", "second.example.test/mirror/ocp-v4.0-art-dev"]},
]
PREFIX = [
    {"source": "quay.io/openshift-release-dev", "sourcePolicy": "NeverContactSource",
     "mirrors": ["first.example.test:5000/mirror", "second.example.test/mirror"]},
]


def routed(tmp_path, sources, failing=()):
    """The wrapper built for these sources over a recording client that fails a reference on a failing host."""
    log = tmp_path / "calls.jsonl"
    client = tmp_path / "client"
    client.write_text("#!/usr/bin/python3 -I\nimport json, os, sys\n"
                      "with open(os.environ['ROUTE_LOG'], 'a') as log:\n    log.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                      "failing = [host for host in os.environ.get('ROUTE_FAILING', '').split(',') if host]\n"
                      "sys.stdout.write('answer\\n')\n"
                      "raise SystemExit(3 if any(argument.startswith(host + '/') for argument in sys.argv[1:] for host in failing) else 0)\n")
    client.chmod(0o700)
    variables = scope(bootwright_cluster_media_values={"oc": str(client)})
    variables["bootwright_cluster_media_request"]["installConfig"] = {"imageDigestSources": sources}
    script = tmp_path / "oc"
    script.write_text(render(task("block", WRAP)["ansible.builtin.copy"]["content"], variables))
    script.chmod(0o700)

    def call(arguments):
        environment = {"PATH": "/usr/bin", "ROUTE_LOG": str(log), "ROUTE_FAILING": ",".join(failing)}
        finished = subprocess.run([str(script)] + arguments, capture_output=True, text=True, env=environment, check=False)
        calls = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
        log.unlink(missing_ok=True)
        return finished, calls
    return call


@pytest.mark.parametrize("release", sorted(CALL_SHAPES))
@pytest.mark.parametrize("sources", [EXACT, PREFIX], ids=["exact", "prefix"])
@pytest.mark.parametrize("failing,tried", [((), 1), (("first.example.test:5000",), 2), (("first.example.test:5000", "second.example.test"), 2)],
                         ids=["first-mirror", "second-mirror", "no-mirror"])
def test_every_release_read_goes_to_the_mirrors_in_order_and_never_to_a_mapped_source(tmp_path, release, sources, failing, tried):
    call = routed(tmp_path, sources, failing)
    for name, arguments in CALL_SHAPES[release].items():
        finished, calls = call(arguments)
        assert len(calls) == tried, name
        assert (finished.returncode == 0) == (tried == 1 or len(failing) == 1), name
        reference = RELEASE if RELEASE in arguments else COMPONENT
        repository, suffix = reference.split("@")
        tail = repository[len("quay.io/openshift-release-dev"):]
        for index, argv in enumerate(calls):
            assert not any("quay.io" in argument for argument in argv), name
            assert not any(argument.startswith("--icsp-file") for argument in argv), name
            assert argv[-1] == "--insecure=false" and "--insecure=true" not in argv, name
            mirror = ("first.example.test:5000/mirror", "second.example.test/mirror")[index]
            expected = [mirror + tail + "@" + suffix if argument == reference else argument
                        for argument in arguments if argument not in ("--insecure=true", ICSP)]
            assert argv == expected + ["--insecure=false"], name
        if finished.returncode == 0:
            assert finished.stdout == "answer\n"


@pytest.mark.parametrize("arguments", [
    ["image", "info", RELEASE, REGISTRY_CONFIG],
    ["adm", "release", "extract", "--to=/tmp/out", RELEASE, REGISTRY_CONFIG],
    ["adm", "release", "info", "--image-for=installer", "--idms-file=/tmp/idms", RELEASE, REGISTRY_CONFIG],
    ["image", "extract", "--path=/a:/b", "--confirm", "--from=" + COMPONENT, "registry.example.test/other@sha256:" + "f" * 64],
    ["adm", "release", "info", RELEASE, COMPONENT],
    ["image", "info", "QUAY.IO/openshift-release-dev/ocp-release@sha256:" + "d" * 64],
    ["image", "info", "quay.io:443/openshift-release-dev/ocp-release@sha256:" + "d" * 64],
    ["image", "extract", "--path=/a:/b", "--from=Quay.io:443/openshift-release-dev/ocp-v4.0-art-dev@sha256:" + "e" * 64,
     "registry.example.test/other@sha256:" + "f" * 64],
], ids=["image-info", "release-extract", "idms-file", "source-in-a-flag", "two-references", "upper-case-host", "default-port",
        "spelled-source-in-a-flag"])
def test_an_unknown_call_naming_a_mapped_source_refuses_and_runs_nothing(tmp_path, arguments):
    finished, calls = routed(tmp_path, EXACT)(arguments)
    assert finished.returncode == 2 and calls == []
    assert ("names a mapped source" in finished.stderr or "a shape this build does not route" in finished.stderr) and "quay" not in finished.stderr.lower()


def test_a_source_that_allows_contact_is_read_after_its_mirrors(tmp_path):
    sources = [dict(EXACT[0], sourcePolicy="AllowContactSource"), EXACT[1]]
    finished, calls = routed(tmp_path, sources, ("first.example.test:5000", "second.example.test"))(CALL_SHAPES["4.21"]["image-for"])
    assert finished.returncode == 0
    assert [argv[-3] for argv in calls] == [
        "first.example.test:5000/mirror/ocp-release@sha256:" + "d" * 64, "second.example.test/mirror/ocp-release@sha256:" + "d" * 64, RELEASE]


def test_a_source_under_no_entry_is_read_as_named_with_no_mirror_file(tmp_path):
    arguments = ["image", "extract", "--path=/a:/b", "--insecure=true", "--confirm", ICSP, "registry.example.test/other@sha256:" + "f" * 64]
    finished, calls = routed(tmp_path, EXACT)(arguments)
    assert finished.returncode == 0
    assert calls == [[argument for argument in arguments if argument not in ("--insecure=true", ICSP)] + ["--insecure=false"]]


def connect_recorder():
    """A loopback HTTP proxy that records each CONNECT authority and refuses it, so nothing leaves the host."""
    listener = socket.create_server(("127.0.0.1", 0))
    seen, stop = [], threading.Event()

    def serve():
        listener.settimeout(0.2)
        while not stop.is_set():
            try:
                connection, unused = listener.accept()
            except OSError:
                continue
            with connection:
                connection.settimeout(5)
                request = b""
                with contextlib.suppress(OSError):
                    while b"\r\n\r\n" not in request and len(request) < 65536:
                        chunk = connection.recv(4096)
                        if not chunk:
                            break
                        request += chunk
                    line = request.split(b"\r\n", 1)[0].decode("latin-1").split()
                    if len(line) >= 2:
                        seen.append((line[0], line[1]))
                    connection.sendall(b"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")

    worker = threading.Thread(target=serve, daemon=True)
    worker.start()
    return listener, seen, stop, worker


@pytest.mark.skipif(not os.environ.get("BOOTWRIGHT_TEST_OC"), reason="set BOOTWRIGHT_TEST_OC to a pinned oc client to run it")
def test_the_pinned_oc_through_the_wrapper_never_dials_a_mapped_source_past_a_failing_mirror(tmp_path):
    """The real client, as the installer calls it with a mirror file, behind a proxy that records every CONNECT.

    Unwrapped, oc dials the source after the mirror fails, which proves the
    recorder sees a source dial; through the wrapper the mirrors are the only
    hosts dialled and the read fails."""
    oc = os.environ["BOOTWRIGHT_TEST_OC"]
    registry_config = tmp_path / "registry-config"
    registry_config.write_text('{"auths":{}}')
    sources = [dict(entry, mirrors=[mirror.replace("first.example.test:5000", "first.mirror.test:5000").replace("second.example.test", "second.mirror.test")
                                    for mirror in entry["mirrors"]]) for entry in EXACT]
    icsp = tmp_path / "icsp-file"
    icsp.write_text(json.dumps({"apiVersion": "operator.openshift.io/v1alpha1", "kind": "ImageContentSourcePolicy", "metadata": {"name": "image-policy"},
                                "spec": {"repositoryDigestMirrors": [{"source": entry["source"], "mirrors": entry["mirrors"]} for entry in sources]}}))
    arguments = ["adm", "release", "info", "--image-for=machine-os-images", "--filter-by-os=linux/amd64", "--insecure=true",
                 "--icsp-file=" + str(icsp), RELEASE, "--registry-config=" + str(registry_config)]
    listener, seen, stop, worker = connect_recorder()
    environment = {"PATH": "/usr/bin", "HOME": str(tmp_path), "HTTPS_PROXY": "http://127.0.0.1:%d" % listener.getsockname()[1],
                   "HTTP_PROXY": "http://127.0.0.1:%d" % listener.getsockname()[1], "NO_PROXY": ""}
    try:
        subprocess.run([oc] + arguments, capture_output=True, env=environment, timeout=120, check=False)
        unwrapped = sorted({authority for method, authority in seen})
        seen.clear()
        variables = scope(bootwright_cluster_media_values={"oc": oc})
        variables["bootwright_cluster_media_request"]["installConfig"] = {"imageDigestSources": sources}
        script = tmp_path / "oc"
        script.write_text(render(task("block", WRAP)["ansible.builtin.copy"]["content"], variables))
        script.chmod(0o700)
        finished = subprocess.run([str(script)] + arguments, capture_output=True, env=environment, timeout=240, check=False)
        wrapped = sorted({authority for method, authority in seen})
    finally:
        stop.set()
        worker.join(timeout=5)
        listener.close()
    assert "quay.io:443" in unwrapped
    assert finished.returncode != 0
    assert wrapped == ["first.mirror.test:5000", "second.mirror.test:443"]


@pytest.mark.parametrize("spelling", ["QUAY.IO", "quay.io:443", "Quay.Io:443"])
def test_a_source_spelled_with_another_case_or_its_default_port_is_still_read_from_the_mirrors(tmp_path, spelling):
    call = routed(tmp_path, EXACT, ("first.example.test:5000",))
    for name, arguments in CALL_SHAPES["4.21"].items():
        spelled = [spelling + argument[len("quay.io"):] if argument.startswith("quay.io/") else argument for argument in arguments]
        finished, calls = call(spelled)
        assert finished.returncode == 0 and len(calls) == 2, name
        assert not any("quay" in argument.lower() for argv in calls for argument in argv), name
        assert any(argument.startswith("second.example.test/mirror/") for argument in calls[1]), name


@pytest.mark.parametrize("arguments", [
    ["adm", "release", "extract", "--command=oc", "--to=/tmp/out", "registry.example.test/other@sha256:" + "f" * 64],
    ["adm", "release", "extract", "--tools", "--to=/tmp/out", RELEASE],
    ["adm", "release", "info", "--commits", "registry.example.test/other@sha256:" + "f" * 64],
    ["adm", "release", "mirror", "--from=registry.example.test/other@sha256:" + "f" * 64, "--to=registry.example.test/copy"],
], ids=["extract-command", "extract-tools", "info-commits", "mirror"])
def test_an_unknown_release_call_refuses_whatever_it_names_while_a_source_is_never_contacted(tmp_path, arguments):
    finished, calls = routed(tmp_path, EXACT)(arguments)
    assert finished.returncode == 2 and calls == []
    assert "oc adm release is called in a shape this build does not route" in finished.stderr


def test_an_unknown_release_call_naming_no_source_runs_when_every_source_may_be_contacted(tmp_path):
    sources = [dict(entry, sourcePolicy="AllowContactSource") for entry in EXACT]
    arguments = ["adm", "release", "info", "--commits", "registry.example.test/other@sha256:" + "f" * 64]
    finished, calls = routed(tmp_path, sources)(arguments)
    assert finished.returncode == 0 and calls == [arguments + ["--insecure=false"]]
