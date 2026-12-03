"""The content digest a unit's label carries is the one its inspection computes."""
from __future__ import annotations

import hashlib

import pytest
from ansible.errors import AnsibleFilterError

from ansible_collections.bootwright.core.plugins.filter.run_content_digest import run_content_digest
from ansible_collections.bootwright.core.plugins.module_utils import unit_content

UNIT = "[Container]\nContainerName=example\nLabel=run-content-sha256=\n"
CONFIGURATION = "/var/lib/example/config/example.conf"
KEY = "/var/lib/example/tls/tls.key"


def measured(path, content, **stat):
    return {"item": path, "stat": dict({"exists": True, "isreg": True, "checksum": hashlib.sha256(content).hexdigest()}, **stat)}


def test_the_filter_names_the_content_the_inspection_reads():
    files = [measured(CONFIGURATION, b"conf\n"), measured(KEY, b"key\n")]
    assert run_content_digest(UNIT, files) == unit_content.content_digest(UNIT, {
        CONFIGURATION: hashlib.sha256(b"conf\n").hexdigest(), KEY: hashlib.sha256(b"key\n").hexdigest()})
    assert run_content_digest(UNIT, files) == run_content_digest(UNIT, files[::-1])


# The label is part of the unit it names, and the role renders the unit through
# a lookup whose trailing newline and line ends may differ from the file the
# template module writes.
def test_the_label_line_and_trailing_space_are_not_content():
    files = [measured(CONFIGURATION, b"conf\n")]
    stamped = UNIT.replace("run-content-sha256=", "run-content-sha256=" + "a" * 64)
    assert run_content_digest(stamped + "\n\n", files) == run_content_digest(UNIT.rstrip("\n"), files)
    assert run_content_digest(UNIT.replace("example\n", "example  \n"), files) == run_content_digest(UNIT, files)


@pytest.mark.parametrize("changed", ["unit", "content", "path"])
def test_any_change_of_what_the_unit_runs_from_moves_the_digest(changed):
    unit, content, path = UNIT, b"conf\n", CONFIGURATION
    if changed == "unit":
        unit += "Network=host\n"
    if changed == "content":
        content = b"conf again\n"
    if changed == "path":
        path = KEY
    assert run_content_digest(unit, [measured(path, content)]) != run_content_digest(UNIT, [measured(CONFIGURATION, b"conf\n")])


@pytest.mark.parametrize("files", [
    [measured(CONFIGURATION, b"conf\n", isreg=False)],
    [{"item": CONFIGURATION, "stat": {"exists": False}}],
    [measured(CONFIGURATION, b"conf\n"), measured(CONFIGURATION, b"conf\n")],
    [measured("relative/example.conf", b"conf\n")],
    [measured(CONFIGURATION, b"conf\n", checksum="not a digest")],
], ids=["not a regular file", "missing", "measured twice", "relative path", "not a sha256"])
def test_a_file_that_cannot_be_named_by_its_content_refuses(files):
    with pytest.raises(AnsibleFilterError):
        run_content_digest(UNIT, files)


@pytest.mark.parametrize("stat", [{"isreg": False, "islnk": True}, {"exists": False}], ids=["a link", "missing"])
def test_a_file_that_is_not_a_regular_file_names_it_and_the_exit(stat):
    with pytest.raises(AnsibleFilterError) as refused:
        run_content_digest(UNIT, [{"item": CONFIGURATION, "stat": stat}])
    message = str(refused.value)
    assert CONFIGURATION in message
    assert "remove" in message and "bootwright apply" in message
