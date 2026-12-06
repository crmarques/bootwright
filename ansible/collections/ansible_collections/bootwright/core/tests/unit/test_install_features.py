"""Private material and the controller proxy stay scoped to the installer build."""
from pathlib import Path

import yaml


def test_media_scopes_the_controller_route_and_secret_writer():
    role = Path(__file__).resolve().parents[2] / "roles/containercluster_media_agent"
    tasks = yaml.safe_load((role / "tasks/build.yml").read_text())[0]["block"]
    routed = [task for task in tasks if "environment" in task]
    assert len(routed) == 2
    assert {task["name"] for task in routed} == {"Build the image this cluster's nodes boot", "Generate native cluster manifests for encrypted installation"}
    assert all(task["environment"] == "{{ containercluster_media_agent_environment }}" for task in routed)
    defaults = yaml.safe_load((role / "defaults/main.yml").read_text())
    assert "request.buildEgress" in defaults["containercluster_media_agent_environment"]
    assert "bootwright_cluster_media_values.oc | dirname" in defaults["containercluster_media_agent_environment"]
    assert routed[0]["no_log"] is True
    writer = next(task for task in tasks if task["name"] == "Write the install configuration with its bound material")
    assert writer["no_log"] is True
    assert writer["diff"] is False
    assert "mode" not in writer["bootwright.core.private_file"]
    assert writer["bootwright.core.private_file"]["content"] == (
        "{{ bootwright_cluster_media_request | bootwright.core.installer_config(bootwright_cluster_media_material, bootwright_cluster_media_values) }}")
