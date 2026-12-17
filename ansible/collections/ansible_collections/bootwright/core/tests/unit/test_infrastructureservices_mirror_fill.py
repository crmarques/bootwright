"""Check artifact mirror fill request projection and role wiring."""
from __future__ import annotations

import os
import pathlib

import pytest
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.plugins.action import infrastructureservices_mirror_files_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import hosted_area
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "infrastructureservices_mirror_fill"
DIGEST = "0123456789abcdef" * 4
REQUEST = {
    "egress": {"noProxy": []},
    "files": [
        {"bytes": 5, "path": "helm/v4.3.1/helm-v4.3.1-linux-amd64.tar.gz", "sha256": DIGEST, "source": "https://get.helm.sh/helm-v4.3.1-linux-amd64.tar.gz"},
        {"bytes": 7, "path": "kubectl/v1.37.2/kubectl", "sha256": DIGEST, "source": "https://dl.k8s.io/release/v1.37.2/bin/linux/amd64/kubectl"},
    ],
    "identity": {"context": "lab", "environment": "lab", "ownershipId": "ctx-" + "c" * 32, "server": "mirror"},
    "placement": {"connection": "ssh", "machine": "mirror"},
    "root": "/var/lib/bootwright-hosted/lab/services/artifact-server/mirror/public/mirror/lab/ctx-" + "c" * 32,
    "servedRoot": "/var/lib/bootwright-hosted/lab/services/artifact-server/mirror/public",
    "version": "mirror-files-v1",
}


def tasks(name):
    return LOADER.load_from_file(str(ROLE / "tasks" / (name + ".yml")), trusted_as_template=True)


def templar(request):
    variables = dict(LOADER.load_from_file(str(ROLE / "defaults" / "main.yml"), trusted_as_template=True))
    variables.update(bootwright_mirror_files_request=request, bootwright_mirror_files_digest=DIGEST,
                     bootwright_mirror_files_values={"creator": "op-" + "b" * 32})
    return Templar(loader=LOADER, variables=variables)


def download():
    block = next(task for task in tasks("apply") if "block" in task)
    return block, next(task for task in block["block"] if "bootwright.core.infrastructureservices_mirror_file" in task)


def test_the_request_names_its_root_beneath_the_servers_served_root_and_every_parent_directory():
    values = templar(REQUEST)
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_root }}")) == REQUEST["root"]
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_served_root }}")) == REQUEST["servedRoot"]
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_directories }}")) == [
        REQUEST["root"] + "/helm/v4.3.1", REQUEST["root"] + "/kubectl/v1.37.2"]
    for valid in ("paths", "digests", "sources", "sizes"):
        assert len(values.template(trust_as_template("{{ infrastructureservices_mirror_fill_valid_%s }}" % valid))) == 2


def test_the_fill_proves_the_same_private_ancestors_as_the_artifact_server(tmp_path):
    values = templar(REQUEST)
    content_root = REQUEST["servedRoot"].rsplit("/", 1)[0]
    defaults = role_tasks.role_defaults(ROLE.parent / "infra_managed_service")
    defaults["bootwright_managed_service_request"] = {"contentRoot": content_root}
    server = Templar(loader=LOADER, variables=defaults)
    expected = server.template(trust_as_template("{{ infra_managed_service_area }}"))

    root = str(tmp_path / "hosted")
    owner = os.getuid()
    hosted_area.ensure("lab", expected, root, owner)
    content = tmp_path / "hosted" / "lab" / "services" / "artifact-server" / "mirror"
    content.mkdir()
    content.chmod(0o755)

    area = values.template(trust_as_template("{{ infrastructureservices_mirror_fill_area }}"))
    assert hosted_area.prove("lab", area, root, owner)
    assert area == expected == ["services", "artifact-server"]


@pytest.mark.parametrize("verb", ("apply", "observe", "destroy"))
@pytest.mark.parametrize("unsafe", (
    {"isdir": False, "islnk": True}, {"isdir": False}, {"uid": 1000}, {"mode": "0775"},
))
@pytest.mark.parametrize("level", ("content", "served"))
def test_unsafe_server_directories_refuse_before_descending(verb, unsafe, level):
    served = REQUEST["servedRoot"]
    content = str(pathlib.Path(served).parent)
    expected = [content] if level == "content" else [content, served]
    stat_reads = []

    def execute(task, values):
        if "bootwright.core.infrastructureservices_mirror_files_protocol" in task:
            return {}
        if "bootwright.core.hosted_area" in task:
            assert values.template(task["bootwright.core.hosted_area"])["path"] == ["services", "artifact-server"]
            return {}
        if "ansible.builtin.stat" in task:
            args = values.template(task["ansible.builtin.stat"])
            assert args["follow"] is False
            stat_reads.append(args["path"])
            normal = {"exists": True, "isdir": True, "islnk": False, "uid": 0, "mode": "0755"}
            return {"stat": dict(normal, **unsafe) if args["path"] == expected[-1] else normal}
        return None

    runner = role_tasks.Interpreter(ROLE, dict(templar(REQUEST).available_variables), execute)
    with pytest.raises(role_tasks.TaskFailed, match=f"Refuse an unsafe artifact server {level} root"):
        runner.run(verb + ".yml")
    assert stat_reads == expected


@pytest.mark.parametrize("exists", (True, False))
def test_apply_requires_an_existing_served_root(exists):
    def execute(task, values):
        if "ansible.builtin.stat" in task:
            path = values.template(task["ansible.builtin.stat"]["path"])
            assert path in (REQUEST["servedRoot"], str(pathlib.Path(REQUEST["servedRoot"]).parent))
            normal = {"exists": True, "isdir": True, "islnk": False, "uid": 0, "mode": "0755"}
            return {"stat": normal if exists else {"exists": False}}
        if "bootwright.core.hosted_area" in task or "bootwright.core.infrastructureservices_mirror_files_protocol" in task:
            return {}
        return None

    runner = role_tasks.Interpreter(ROLE, dict(templar(REQUEST).available_variables), execute)
    requirement = "Require the served root before creating mirror directories"
    if exists:
        assert runner.run("apply.yml", through=requirement)
    else:
        with pytest.raises(role_tasks.TaskFailed, match=requirement):
            runner.run("apply.yml")


def test_a_file_that_could_leave_the_root_or_names_no_digest_is_not_valid():
    files = [dict(REQUEST["files"][0], path="../escape/file"), dict(REQUEST["files"][1], sha256="abc", source="http://dl.k8s.io/kubectl")]
    values = templar(dict(REQUEST, files=files))
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_valid_paths }}")) == [files[1]["path"]]
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_valid_digests }}")) == [DIGEST]
    assert values.template(trust_as_template("{{ infrastructureservices_mirror_fill_valid_sources }}")) == [REQUEST["files"][0]["source"]]


def test_each_file_is_published_only_at_its_pinned_digest_over_verified_tls():
    task = download()[1]
    arguments = task["bootwright.core.infrastructureservices_mirror_file"]
    assert arguments["source"] == {
        "id": "{{ item.sha256 }}", "url": "{{ item.source }}", "bytes": "{{ item.bytes }}", "sha256": "{{ item.sha256 }}",
    }
    assert arguments["dest"] == "{{ infrastructureservices_mirror_fill_root }}/{{ item.path }}"
    assert arguments["egress"] == "{{ bootwright_mirror_files_request.egress }}"
    assert "environment" not in task


def test_the_refusal_named_is_the_closed_code_a_download_returned_and_one_the_protocol_admits():
    block = download()[0]
    named = next(task for task in block["block"] if "bootwright.core.infrastructureservices_mirror_files_protocol" in task)
    reason = named["bootwright.core.infrastructureservices_mirror_files_protocol"]["reason"]
    for codes, expected in ((["file-unreachable", "file-digest-mismatch"], "file-digest-mismatch"), (["file-unreachable"], "file-unreachable"),
                            (["file-unreachable", "file-unreachable"], "file-unreachable")):
        values = templar(REQUEST)
        values.available_variables = dict(values.available_variables, infrastructureservices_mirror_fill_downloaded={
            "results": [{"refused": code} for code in codes] + [{"changed": True}]})
        assert values.template(reason) == expected
        assert expected in protocol.REFUSALS
    assert block["block"][-1].get("ansible.builtin.fail"), "a refused file must still fail the run"
    assert "rescue" not in block, "only a download's own closed code may be named as a refusal"
    pruned = block["always"][-1]
    label = pruned["block"][0]["bootwright.core.hosted_publication_owner"]
    assert label["kind"] == "mirror-files" and label["state"] == "labeled", "a partial fill's published files must be labeled to be served"
    assert_names_the_foreign_entry(pruned)
    assert not [task for task in tasks("apply") + block["always"] if "ansible.builtin.command" in task], "no relabel follows the subtree"


def walked(failing, refused=None):
    """The fill's apply tasks run over fixed host answers, with one module failing, as (tasks that ran, what failed)."""
    variables = role_tasks.role_defaults(ROLE)
    catalog = {"bytes": 9, "path": "ocp/oc", "sha256": "f" * 64, "source": "", "catalogArtifact": "oc"}
    variables.update(bootwright_mirror_files_request=dict(REQUEST, files=REQUEST["files"] + [catalog]), bootwright_mirror_files_digest=DIGEST,
                     bootwright_run_scratch="/run/x", bootwright_mirror_files_public_files={"local_" + "f" * 64: "/run/lent/oc"})
    ran = []

    def execute(task, _templar):
        module = next(key for key in task if key.startswith(("ansible.builtin.", "bootwright.core.")))
        if module in ("ansible.builtin.assert", "ansible.builtin.fail", "ansible.builtin.set_fact", "ansible.builtin.include_tasks",
                      "ansible.builtin.import_tasks"):
            return None
        ran.append(module + ":" + str(task[module].get("phase")) if module.endswith("_protocol") else module)
        if module == failing:
            return {"failed": True, "msg": "No space left on device"}
        if module == "ansible.builtin.stat":
            return {"stat": {"exists": True, "isdir": True, "islnk": False, "isreg": False, "uid": 0, "mode": "0755"}}
        if module == "bootwright.core.infrastructureservices_mirror_file":
            return {"changed": False, "refused": refused} if refused else {"changed": True}
        return {"changed": False}

    failure = None
    try:
        role_tasks.Interpreter(ROLE, variables, execute).run("apply.yml")
    except role_tasks.TaskFailed as failed:
        failure = failed.task.get("name")
    return ran, failure


def test_a_full_disk_while_staging_catalog_bytes_names_no_refusal_and_fails_the_run():
    for failing in ("bootwright.core.lifecycle_scratch", "ansible.builtin.copy"):
        ran, failure = walked(failing)
        assert failing in ran and "bootwright.core.infrastructureservices_mirror_files_protocol:refused" not in ran, failing
        assert failure is not None, failing


def test_a_download_that_returned_a_closed_code_is_named_and_fails_the_run():
    ran, failure = walked(None, refused="file-digest-mismatch")
    assert "bootwright.core.infrastructureservices_mirror_files_protocol:refused" in ran
    assert failure == "Refuse the fill after naming why"
    ran, failure = walked(None)
    assert "bootwright.core.infrastructureservices_mirror_files_protocol:refused" not in ran and failure is None


def assert_names_the_foreign_entry(guarded):
    """The step that prunes or removes the mirror names mirror-files-foreign as a closed refusal, then still fails."""
    named, refused = guarded["rescue"]
    assert named["bootwright.core.infrastructureservices_mirror_files_protocol"] == {"phase": "refused", "reason": "mirror-files-foreign"}
    assert "mirror-files-foreign" in protocol.REFUSALS and "mirror-files-foreign" in named["when"]
    assert refused.get("ansible.builtin.fail")


def test_a_removal_deletes_only_the_environments_manifest_entries_and_nothing_beside_it():
    guard = "bootwright.core.hosted_publication_owner"
    guarded = next(task for task in tasks("destroy") if "block" in task and guard in task["block"][0])
    assert_names_the_foreign_entry(guarded)
    removals = [task[guard] for task in tasks("destroy") + guarded["block"] if task.get(guard, {}).get("state") == "absent"]
    assert removals == [{"kind": "mirror-files", "state": "absent",
                         "request": "{{ bootwright_mirror_files_request }}",
                         "creator": "{{ bootwright_mirror_files_values.creator }}"}]
    assert not [task for task in tasks("destroy") if "ansible.builtin.file" in task or "ansible.builtin.command" in task]
