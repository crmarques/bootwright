"""Check the two committed overlays together and print the preferred VIP owners."""

import subprocess
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parent
ROOT = CHART.parents[1]


def claim(claims, key, binding):
    previous = claims.setdefault(key, binding)
    if previous != binding:
        raise SystemExit(f"GLB bindings {previous} and {binding} conflict on {key}")


def verify(root, claims):
    binding = root.name.removeprefix("global-load-balancer-")
    chart = root / "common/proxy"
    inputs = {}
    for file in sorted((root / "clusters").glob("*/proxy/values.yaml")):
        name = file.parents[1].name
        values = yaml.safe_load(file.read_text())["global-load-balancer-proxy"]
        if values.pop("target") != {"name": name, "bindingName": binding}:
            raise SystemExit(f"Wrong target in {file}")
        inputs[name] = values
    if len(inputs) != 2:
        raise SystemExit("Expected two cluster overlays")
    common, peer = inputs.values()
    if common != peer or set(inputs) != set(common["sites"]):
        raise SystemExit("Cluster overlays disagree on the GLB settings or enrolled sites")
    rankings = {}
    for site, values in inputs.items():
        result = subprocess.run(["helm", "template", "verify", str(chart), "-f", "-"],
                                input=yaml.safe_dump(dict(values, target={"name": site, "bindingName": binding})),
                                text=True, capture_output=True)
        if result.returncode:
            raise SystemExit(result.stderr)
        for doc in yaml.safe_load_all(result.stdout):
            if not doc or doc["kind"] != "ConfigMap" or not doc.get("immutable"):
                continue
            network = doc["metadata"]["labels"]["bootwright.io/network"]
            segment = common["networks"][network]
            for participant in common["sites"].values():
                for addresses in participant["nodes"].values():
                    claim(claims, (site, addresses[network]), binding)
            for vip in segment["virtualIPs"].values():
                claim(claims, (site, vip["address"]), binding)
            for node in values["sites"][site]["nodes"]:
                config = doc["data"]["vr-" + node]
                for line in config.splitlines():
                    fields = line.split()
                    if fields[:1] == ["vrrp_instance"]:
                        key = (network, fields[1].removeprefix("vip_"))
                    elif fields[:1] == ["virtual_router_id"]:
                        for domain in (segment["cidr"], segment["bridge"]):
                            claim(claims, (site, domain, "VRID", fields[1]), binding)
                    elif fields[:1] == ["priority"]:
                        rankings.setdefault(key, {})[node] = int(fields[1])
    nodes = {node for site in common["sites"].values() for node in site["nodes"]}
    for name, network in sorted(common["networks"].items()):
        for vip in sorted(network["virtualIPs"]):
            priority = rankings.get((name, vip), {})
            if set(priority) != nodes or len(set(priority.values())) != len(nodes):
                raise SystemExit(f"Incomplete election for {name}/{vip}")
            print(binding + "/" + name + "/" + vip, *sorted(nodes, key=priority.get, reverse=True))


if __name__ == "__main__":
    reservations = {}
    verify(ROOT, reservations)
    for sibling in sorted(ROOT.parent.glob("global-load-balancer-*")):
        if sibling != ROOT and (sibling / "common/proxy/Chart.yaml").is_file():
            verify(sibling, reservations)
