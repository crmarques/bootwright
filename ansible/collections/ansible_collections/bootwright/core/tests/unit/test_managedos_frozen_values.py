"""Check frozen managed OS inputs across the Go and Ansible boundary.

Proof requirements and worker session budgets preserve the old role's Jinja
derivations. Hosted artifact paths now include the context incarnation, so
the frozen served root is the server's public directory, independent of the
publication's depth. The goldens travel from Go's testdata as one document
(collection_requests_test.go).

Rendering needs Ansible's controller (DataLoader and Templar), which
ansible-test does not offer to unit tests under tests/unit/plugins.
"""

from __future__ import annotations

import json
import pathlib
import urllib.parse

import pytest
from ansible.template import Templar, trust_as_template
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER

GOLDENS = json.loads((pathlib.Path(__file__).resolve().parent / "goldens" / "managedos_request_goldens.json").read_text(encoding="utf-8"))["requests"]
INSTALLS = {name: request for name, request in GOLDENS.items() if name.startswith("request-")}
INSTALLS.update({name + ".install": request["install"] for name, request in GOLDENS.items() if "install" in request})
TREES = {name: request for name, request in GOLDENS.items() if name.startswith("tree-")}
R = "bootwright_os_install_request"

# The installation role's former derivations, verbatim.
FORMER_INSTALL = {
    "fips": "{{ 'fips=1' in (%s.installerArguments) }}" % R,
    "rootEncryption": "{{ %s.diskEncryption is defined }}" % R,
    "rootWWN": """{{ (%(r)s.target.physical | default(false) | bool)
         and (%(r)s.target.hardware.serialNumber | default('') | length > 0)
         and (%(r)s.target.hardware.rootDevice | default('') | length == 0)
         and %(r)s.target.hardware.rootVolumeRef is not defined }}""" % {"r": R},
    "registration": "{{ %s.registration is defined }}" % R,
    "update": "{{ 'update' in %s }}" % R,
}
FORMER_REGISTRATION = """{{ (750 if 'update' in %(r)s else 630)
         + (60 if 'satellite' in %(r)s.registration else 0)
         + (60 if %(r)s.registration.satellite.contentView | default('') else 0) }}""" % {"r": R}


def hosted_public_root(request):
    root = pathlib.PurePosixPath(request["servedRoot"])
    assert request["servedRoot"] == str(root)
    scope = pathlib.PurePosixPath("/var/lib/bootwright-hosted") / request["identity"]["context"] / "services/artifact-server"
    server, leaf = root.relative_to(scope).parts
    assert server not in ("", ".", "..") and leaf == "public"
    return root


def assert_publication(publication, root, relative):
    assert publication["path"] == str(root / relative)
    assert urllib.parse.urlsplit(publication["url"]).path == "/" + str(relative)


def render(expression, **variables):
    return Templar(loader=LOADER, variables=variables).template(trust_as_template(expression))


def test_every_request_golden_is_read():
    assert len(INSTALLS) == 20 and len(TREES) == 1
    assert any(request["requires"]["registration"] for request in INSTALLS.values())
    assert any(request["requires"]["update"] for request in INSTALLS.values())
    assert any(request["requires"]["fips"] for request in INSTALLS.values())
    assert any(request["requires"]["rootEncryption"] for request in INSTALLS.values())


@pytest.mark.parametrize("name", sorted(INSTALLS))
def test_the_frozen_requirements_are_what_the_role_derived(name):
    request = INSTALLS[name]
    derived = {key: render(expression, **{R: request}) for key, expression in FORMER_INSTALL.items()}
    if "cloudInit" in request:
        derived["cloudInit"] = True
    if request["target"].get("tpm2"):
        derived["tpm2"] = True
    assert request["requires"] == derived


@pytest.mark.parametrize("name", sorted(INSTALLS))
def test_the_frozen_sessions_are_what_the_role_chose(name):
    request = INSTALLS[name]
    registering, updating = "registration" in request, "update" in request
    chosen = {
        "registration": int(render(FORMER_REGISTRATION, **{R: request})) if registering else 0,
        "unregistration": 330 if registering else 0,
        "update": 1800 if updating else 0,
        "updateCompletion": 120 if updating else 0,
    }
    # registration_observe.yml and update_observe.yml each ran 120 s; a request
    # that observes neither omits the session.
    if registering or updating:
        chosen["inspection"] = 120
    assert request["budgets"]["sessions"] == chosen


@pytest.mark.parametrize("name", sorted(INSTALLS))
def test_the_frozen_install_publication_is_relative_to_the_served_root(name):
    request = INSTALLS[name]
    if "cloudInit" in request:
        assert not request["servedRoot"] and "image" not in request and "private" not in request
        return

    identity = request["identity"]
    publication = request.get("image") or request["private"]
    if name == "request-physical-literal":
        assert request["servedRoot"] == "/srv"
        assert_publication(publication, pathlib.PurePosixPath("/srv"), pathlib.PurePosixPath("private/os") / identity["object"])
        return

    relative = pathlib.PurePosixPath("os/machines") / identity["object"]
    owner = identity["ownershipId"]
    if owner:
        relative /= owner + ("-erase" if name == "erase-request-physical.install" else "")
    if "image" in request:
        relative /= "install.iso"
    else:
        relative = pathlib.PurePosixPath("private") / relative
    assert_publication(publication, hosted_public_root(request), relative)


@pytest.mark.parametrize("name", sorted(TREES))
def test_the_frozen_tree_publication_uses_its_exact_service_scope(name):
    request = TREES[name]
    root = hosted_public_root(request)
    assert request["server"] == str(root.parent)
    assert request["area"] == ["services", "artifact-server"]
    identity = request["identity"]
    assert identity["ownershipId"]
    relative = pathlib.PurePosixPath("os/trees") / identity["profile"] / identity["ownershipId"] / "tree"
    assert_publication(request["publication"], root, relative)
