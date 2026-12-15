"""Exercise the same chart on both sides of a shared network."""
from copy import deepcopy
from pathlib import Path
import os
import re
import shutil
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "addons/global-load-balancer/k8s/proxy"
EXAMPLE = ROOT / "examples/global-load-balancer/binding.yaml"


def render(values, target="ocp-east", reject=False, chart=CHART, binding="edge"):
    result = subprocess.run(["helm", "template", "edge", str(chart), "-f", "-"],
                            text=True, capture_output=True,
                            input=yaml.safe_dump(dict(values, target=dict(name=target, bindingName=binding))))
    if reject:
        if result.returncode == 0:
            raise AssertionError("unsafe configuration accepted")
        return result.stderr
    if result.returncode:
        raise AssertionError(result.stderr)
    return {(doc["kind"], doc["metadata"]["name"]): doc
            for doc in yaml.safe_load_all(result.stdout) if doc}


class GlobalLoadBalancer(unittest.TestCase):
    def setUp(self):
        self.values = yaml.safe_load(EXAMPLE.read_text())["spec"]["inputs"]["values"]

    # Proves: PACKAGES-49, PACKAGES-50
    def test_machine_localnet_requires_explicit_mapping_and_shared_ingress(self):
        net = self.values["networks"]["blue"]
        net.update(bridge="br-ex", localnet="machine-link")
        render(self.values, reject=True)
        net["sharedIngressSubnet"] = True
        for site, address in zip(self.values["sites"].values(), ("192.0.2.61", "192.0.2.62")):
            site["ingress"] = address
        name = "glb-edge--blue"
        objects = render(self.values)
        self.assertNotIn(("NetworkAttachmentDefinition", name), objects)
        network = objects["ClusterUserDefinedNetwork", name]["spec"]
        self.assertEqual(network["namespaceSelector"]["matchLabels"], {"kubernetes.io/metadata.name": name})
        self.assertEqual(network["network"]["localnet"],
                         dict(role="Secondary", physicalNetworkName="machine-link", ipam=dict(mode="Disabled")))
        self.assertIn(("NetworkAttachmentDefinition", "glb-edge--green"), objects)
        cm = objects["ConfigMap", name + "-trust"]
        self.assertEqual(cm["metadata"]["labels"]["config.openshift.io/inject-trusted-cabundle"], "true")
        net["bridge"] = "br-blue"
        render(self.values, reject=True)
        for site, address in zip(self.values["sites"].values(), ("203.0.113.11", "203.0.113.12")):
            site["ingress"] = address
        del net["sharedIngressSubnet"]
        self.assertIn(("ClusterUserDefinedNetwork", name), render(self.values))

    # Proves: PACKAGES-49, PACKAGES-50
    def test_shared_ingress_is_explicit_and_preserves_tls(self):
        net = self.values["networks"]["blue"]
        for site, address in zip(self.values["sites"].values(), ("192.0.2.61", "192.0.2.62")):
            site["ingress"] = address
        render(self.values, reject=True)
        net["sharedIngressSubnet"] = True
        for target in self.values["sites"]:
            objects = render(self.values, target)
            pod = objects["DaemonSet", "glb-edge--blue"]["spec"]["template"]["spec"]
            env = {e["name"]: e.get("value") for e in pod["initContainers"][0]["env"]}
            self.assertEqual(env["INGRESS_IPS"], "192.0.2.61 192.0.2.62")
            cfg = objects["ConfigMap", "glb-edge--blue-routes"]["data"]["haproxy.cfg"]
            state = objects["ConfigMap", "glb-edge--blue-routes"]["data"]["initial-state"].splitlines()
            self.assertEqual(state[0], "1")
            self.assertEqual(len(state), 3)
            for row in state[1:]:
                fields = row.split()
                self.assertEqual(fields[5:7], ["0", "0"])
                self.assertEqual(fields[10:14], ["1", "0", "0", "6"])
            self.assertIn("mode tcp", cfg)
            self.assertIn("req.ssl_sni -i portal.blue.example.com", cfg)
            self.assertNotIn("set-header", cfg)
            for ip in env["INGRESS_IPS"].split():
                self.assertIn(ip + ":443 weight 50 check", cfg)
        for bad in ("192.0.2.40", "192.0.2.11", "192.0.2.0", "198.51.100.21"):
            self.values["sites"]["ocp-west"]["ingress"] = bad
            render(self.values, reject=True)

    # Proves: PACKAGES-49
    def test_backend_routes_fail_closed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "ip-node").write_text("192.0.2.11")
            script = (CHART / "scripts/network.sh").read_text().replace("/election/", tmp + "/")
            ip = root / "ip"
            ip.write_text("""#!/bin/sh
echo "$*" >> "$LOG"
case "$*" in
  "-4 route show default dev eth0") echo "$ROUTE" ;;
  "-4 route get "*) echo "$4 via 198.51.100.1 dev $DEVICE src 198.51.100.2" ;;
esac
""")
            ip.chmod(0o700)
            log = root / "commands"
            env = dict(os.environ, PATH=tmp + ":" + os.environ["PATH"], LOG=str(log), NODE_NAME="node",
                       SUBNET="192.0.2.0/25", GATEWAY="192.0.2.1", INGRESS_IPS="192.0.2.61 192.0.2.62",
                       ROUTE="default via 198.51.100.1 dev eth0", DEVICE="eth0")

            def run(**changes):
                return subprocess.run(["sh", "-e"], input=script, env=env | changes, text=True, capture_output=True)

            self.assertEqual(run().returncode, 0)
            for address in env["INGRESS_IPS"].split():
                self.assertIn(f"route replace {address}/32 via 198.51.100.1 dev eth0", log.read_text())
            self.assertEqual(run(VIP_NETWORKS="net2 203.0.113.0/24 203.0.113.1 121").returncode, 0)
            self.assertIn("route replace default via 203.0.113.1 dev net2 table 121", log.read_text())
            self.assertIn("rule add priority 121 from 203.0.113.0/24 table 121", log.read_text())
            self.assertNotIn("address replace 203.0.113", log.read_text())
            self.assertNotEqual(run(ROUTE="").returncode, 0)
            self.assertNotEqual(run(DEVICE="net1").returncode, 0)
            self.assertEqual(run(INGRESS_IPS="", ROUTE="").returncode, 0)

    # Proves: PACKAGES-31, PACKAGES-49
    def test_peer_addresses_cover_multiple_vip_segments_per_binding(self):
        net = self.values["networks"]["blue"]
        net["vipNetworks"] = {
            "apps": dict(bridge="br-apps", cidr="203.0.113.0/25", gateway="203.0.113.1"),
            "edge": dict(bridge="br-edge", cidr="203.0.113.128/25", gateway="203.0.113.129"),
        }
        net["virtualIPs"]["public"].update(networkRef="apps", address="203.0.113.41")
        net["virtualIPs"]["private"].update(networkRef="edge", address="203.0.113.141")
        for binding in ("primary", "secondary"):
            for target, site in self.values["sites"].items():
                objects = render(self.values, target, binding=binding)
                name = f"glb-{binding}--blue"
                pod = objects["DaemonSet", name]["spec"]["template"]
                links = pod["metadata"]["annotations"]["k8s.v1.cni.cncf.io/networks"].split(",")
                self.assertEqual(len(links), 3)
                for i, link in enumerate(links, 1):
                    nad, device = link.split("@")
                    self.assertRegex(nad, "^[a-z0-9][-a-z0-9]{0,61}[a-z0-9]$")
                    self.assertEqual(device, f"net{i}")
                    obj = objects["NetworkAttachmentDefinition", nad]
                    self.assertEqual(obj["metadata"]["namespace"], name)
                env = {e["name"]: e.get("value") for e in pod["spec"]["initContainers"][0]["env"]}
                self.assertEqual(env["VIP_NETWORKS"].splitlines(), [
                    "net2 203.0.113.0/25 203.0.113.1 121", "net3 203.0.113.128/25 203.0.113.129 122"])
                data, = [o["data"] for (kind, key), o in objects.items()
                         if kind == "ConfigMap" and key.startswith(name) and "network.sh" in o.get("data", {})]
                for node, addresses in site["nodes"].items():
                    cfg = data["vr-" + node]
                    self.assertEqual(cfg.count("interface net1"), 2)
                    self.assertEqual(cfg.count("unicast_src_ip " + addresses["blue"]), 2)
                    self.assertIn("203.0.113.41/32 dev net2", cfg)
                    self.assertIn("203.0.113.141/32 dev net3", cfg)
        for field, value in (("cidr", net["cidr"]), ("bridge", net["bridge"]), ("gateway", "203.0.113.41")):
            other = deepcopy(self.values)
            other["networks"]["blue"]["vipNetworks"]["apps"][field] = value
            render(other, reject=True)
        net["virtualIPs"]["public"]["networkRef"] = "missing"
        render(self.values, reject=True)

    # Proves: PACKAGES-31, PACKAGES-49
    def test_binding_isolates_every_resource(self):
        render(self.values, binding="x" * 27, reject=True)
        first = render(self.values)
        second = render(self.values, binding="other")
        self.assertTrue(first.keys().isdisjoint(second))
        for (kind, name), obj in second.items():
            self.assertTrue(name.startswith("glb-other--"))
            if kind == "SecurityContextConstraints":
                self.assertEqual(obj["users"], [f"system:serviceaccount:{name}:{name}"])
            if kind == "DaemonSet":
                pod = obj["spec"]["template"]
                self.assertEqual(pod["spec"]["serviceAccountName"], name)
                self.assertEqual(pod["metadata"]["annotations"]["openshift.io/required-scc"], name)

    # Proves: PACKAGES-49
    def test_isolated_daemonsets(self):
        for target, site in self.values["sites"].items():
            objects = render(self.values, target)
            for name in self.values["networks"]:
                key = "glb-edge--" + name
                daemon = objects["DaemonSet", key]
                self.assertEqual(daemon["metadata"]["namespace"], key)
                pod = daemon["spec"]["template"]["spec"]
                self.assertFalse(pod.get("hostNetwork"))
                self.assertFalse(pod["automountServiceAccountToken"])
                self.assertEqual(len(pod["containers"]), 2)
                terms = pod["affinity"]["nodeAffinity"]["requiredDuringSchedulingIgnoredDuringExecution"]
                self.assertCountEqual(terms["nodeSelectorTerms"][0]["matchFields"][0]["values"], site["nodes"])

    # Proves: PACKAGES-49
    def test_git_image_updates_only_change_pod_images(self):
        for role in ("proxy", "router"):
            values = deepcopy(self.values)
            pin = values["images"][role]
            pin.update(repository="mirror.example.org:5000/team/" + role,
                       version="v4.0.1-r2", digest="sha256:" + "f" * 64)
            for site in values["sites"]:
                before = render(self.values, site)
                after = render(values, site)
                for network in values["networks"]:
                    pod = before["DaemonSet", "glb-edge--" + network]["spec"]["template"]["spec"]
                    current = self.values["images"][role]
                    containers = pod["initContainers"] + pod["containers"]
                    selected = [c for c in containers if c["image"] ==
                                "{repository}:{version}@{digest}".format(**current)]
                    self.assertEqual(len(selected), 2 if role == "router" else 1)
                    for container in selected:
                        container["image"] = "{repository}:{version}@{digest}".format(**pin)
                self.assertEqual(before, after)

    # Proves: PACKAGES-49
    def test_distribution_and_site_loss(self):
        from collections import Counter, defaultdict
        values = self.values
        values.pop("distribution")
        for network in values["networks"].values():
            for i, vip in enumerate(network["virtualIPs"].values()):
                vip["routerID"] = 100 + i
            base = int(network["gateway"].split(".")[-1])
            for i in range(6 - len(network["virtualIPs"])):
                network["virtualIPs"][f"vip-{i}"] = dict(address=f"192.0.2.{base+50+i}", routerID=50+i)
        orders = defaultdict(dict)
        for cluster, site in values["sites"].items():
            objects = render(values, cluster)
            for (kind, name), obj in objects.items():
                if kind != "ConfigMap" or not obj.get("immutable"):
                    continue
                for node in site["nodes"]:
                    config = obj["data"]["vr-" + node]
                    for block in config.split("vrrp_instance ")[1:]:
                        vip = re.search(r"virtual_ipaddress \{\s+(\S+)", block)[1]
                        orders[vip][node] = int(re.search(r"priority (\d+)", block)[1])
                        peers = re.search(r"unicast_peer \{([^}]+)", block)[1].split()
                        self.assertEqual(len(set(peers)), 5)
                        self.assertNotIn(obj["data"]["ip-" + node], peers)
                        self.assertIn("preempt_delay 3", block)
        self.assertEqual(len(orders), 12)
        for candidates in orders.values():
            self.assertEqual(len(set(candidates.values())), 6)
        for sites in (["ocp-east"], ["ocp-west"], list(values["sites"])):
            nodes = [node for site in sites for node in values["sites"][site]["nodes"]]
            owners = Counter(max(nodes, key=priority.get) for priority in orders.values())
            self.assertEqual(set(owners), set(nodes))
            self.assertEqual(set(owners.values()), {12 // len(nodes)})

    # Proves: PACKAGES-49
    def test_review_committed_overlays(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "global-load-balancer-edge"
            chart = shutil.copytree(CHART, root / "common/proxy")
            for site in self.values["sites"]:
                values = dict(self.values, target=dict(name=site, bindingName="edge"))
                path = root / "clusters" / site / "proxy/values.yaml"
                path.parent.mkdir(parents=True)
                path.write_text(yaml.safe_dump({"global-load-balancer-proxy": values}))
            cmd = ["python3", "-I", str(chart / "verify.py")]
            report = subprocess.run(cmd, text=True, capture_output=True)
            self.assertEqual(report.returncode, 0, report.stderr)
            self.assertEqual(len(report.stdout.splitlines()), 3)
            other = shutil.copytree(root, root.parent / "global-load-balancer-other")
            for overlay in other.glob("clusters/*/proxy/values.yaml"):
                overlay.write_text(overlay.read_text().replace("bindingName: edge", "bindingName: other"))
            conflict = subprocess.run(cmd, text=True, capture_output=True)
            self.assertNotEqual(conflict.returncode, 0)
            self.assertIn("conflict", conflict.stderr)
            path.write_text(path.read_text().replace("192.0.2.41", "192.0.2.42"))
            report = subprocess.run(cmd, text=True, capture_output=True)
            self.assertNotEqual(report.returncode, 0)
            self.assertIn("disagree", report.stderr)

    # Proves: PACKAGES-49
    def test_manual_and_weighted(self):
        nodes = sorted(node for s in self.values["sites"].values() for node in s["nodes"])
        self.values["distribution"] = dict(policy="manual", rebalance="manual")
        for net in self.values["networks"].values():
            for vip in net["virtualIPs"].values():
                vip["order"] = list(reversed(nodes))
        objects = render(self.values, "ocp-west")
        for (kind, _), obj in objects.items():
            if kind == "ConfigMap" and obj.get("immutable"):
                block = obj["data"]["vr-west-c"]
                self.assertIn("priority 240", block)
                self.assertIn("nopreempt", block)
                self.assertNotIn("preempt_delay", block)
        self.values["networks"]["blue"]["virtualIPs"]["public"]["order"].pop()
        render(self.values, reject=True)
        self.values["distribution"] = dict(policy="weighted", rebalance="immediate")
        for net in self.values["networks"].values():
            for vip in net["virtualIPs"].values():
                del vip["order"]
        self.values["networks"]["green"]["virtualIPs"]["applications"]["weight"] = 90
        objects = render(self.values)
        election = next(v["data"] for (kind, name), v in objects.items()
                        if kind == "ConfigMap" and name.startswith("glb-edge--green-") and v.get("immutable"))
        self.assertIn("priority 240", election["vr-east-a"])
        self.assertNotIn("preempt_delay", election["vr-east-a"])

    # Proves: PACKAGES-49, PACKAGES-50
    def test_fail_closed(self):
        for key, value in (
                ("networks.blue.virtualIPs.public.address", "192.0.2.11"),
                ("networks.blue.virtualIPs.public.address", "192.0.2.128"),
                ("networks.blue.gateway", "192.0.2.127"),
                ("networks.green.bridge", "br-blue"),
                ("networks.blue.bridge", "br-ex"),
                ("networks.blue.cidr", "192.0.2.0/24"),
                ("sites.ocp-west.nodes.west-a.blue", "192.0.2.11"),
                ("sites.ocp-west.ingress", "192.0.2.40"),
                ("networks.blue.applications.portal.destinations", {"unknown": 1}),
                ("networks.blue.applications.portal.virtualIPRef", "absent"),
                ("networks.blue.applications.portal.host", "bad\nbackend injected"),
                ("images.proxy.version", "latest"),
                ("images.router.digest", "sha256:abcd"),
                ("images.router.repository", "example.org/router:stable"),
                ("images.router", "registry.example.com/router:latest")):
            with self.subTest(key=key):
                values = deepcopy(self.values)
                path = key.split(".")
                parent = values
                for part in path[:-1]:
                    parent = parent[part]
                parent[path[-1]] = value
                render(values, reject=True)
        render(self.values, target="unrelated", reject=True)
        for vip in self.values["networks"]["blue"]["virtualIPs"].values():
            vip["routerID"] = 42
        render(self.values, reject=True)

    # Proves: PACKAGES-49, PACKAGES-50
    def test_git_only_route_change(self):
        before = render(self.values)
        with tempfile.TemporaryDirectory() as tmp:
            chart = shutil.copytree(CHART, Path(tmp) / "chart")
            path = chart / "applications/green/orders.yaml"
            path.parent.mkdir(parents=True)
            app = dict(self.values["networks"]["green"]["applications"]["payments"])
            path.write_text(yaml.safe_dump(app))
            render(self.values, reject=True, chart=chart)
            app["host"] = "orders.green.example.com"
            path.write_text(yaml.safe_dump(app))
            after = render(self.values, chart=chart)
            self.assertEqual(before.keys(), after.keys())
            self.assertEqual([key for key in after if before[key] != after[key]],
                             [("ConfigMap", "glb-edge--green-routes")])
            cfg = after["ConfigMap", "glb-edge--green-routes"]["data"]["haproxy.cfg"]
            for expected in ("dst 192.0.2.170", "req.ssl_sni -i orders.green.example.com",
                             "reject unless { nbsrv(app_orders) eq 1 }",
                             "verify required verifyhost orders.green.example.com"):
                self.assertIn(expected, cfg)
            for field, bad in (("healthPath", "/ok\nserver other"), ("mode", "anything"),
                               ("destinations", {"ocp-west": "-1"})):
                path.write_text(yaml.safe_dump(dict(app, **{field: bad})))
                render(self.values, reject=True, chart=chart)

    # Proves: PACKAGES-49
    def test_health_gate(self):
        # Drive the shipped supervisor with a local process and a deterministic
        # sequence of probe outcomes. No interfaces or system files are touched.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            script = (CHART / "scripts/router.sh").read_text().replace("/run/proxy-health", str(root / "state"))
            script = script.replace("/usr/bin/curl", "probe").replace("sleep 2", "sample")
            setup = """
keepalived() {
    if [ "$1" != --config-test ]; then
        exec sleep 5
    fi
}
probe() {
    case $i in
        3|4|5) return 1 ;;
        *) return 0 ;;
    esac
}
sample() {
    cat "$STATE"
    i=$((i + 1))
    if [ "$i" -eq 9 ]; then
        kill "$router"
        wait "$router" 2>/dev/null || true
        exit 0
    fi
}
i=0
"""
            result = subprocess.run(["sh", "-c", setup + script], capture_output=True, text=True,
                                    env=dict(os.environ, STATE=str(root / "state"), NODE_NAME="fixture"),
                                    check=True, timeout=10)
            self.assertEqual(result.stdout.split(), list("110001110"))

    # Proves: PACKAGES-49, PACKAGES-50
    def test_native_configuration(self):
        net = self.values["networks"]["blue"]
        net["monitoring"] = True
        net["vipNetworks"] = {"apps": dict(bridge="br-apps", cidr="203.0.113.0/24", gateway="203.0.113.1")}
        net["virtualIPs"]["public"].update(networkRef="apps", address="203.0.113.41")
        for site in self.values["sites"]:
            for (kind, name), obj in render(self.values, site).items():
                if kind != "ConfigMap":
                    continue
                for key, config in obj.get("data", {}).items():
                    if key.endswith(".sh"):
                        subprocess.run(["sh", "-n"], input=config, text=True, check=True)
                    if key == "haproxy.cfg" and os.getenv("GLB_HAPROXY"):
                        with tempfile.NamedTemporaryFile(mode="w") as f, tempfile.NamedTemporaryFile(mode="w") as state:
                            state.write(obj["data"]["initial-state"])
                            state.flush()
                            config = config.replace("/run/initial-state", state.name)
                            f.write(config.replace("/trust/ca-bundle.crt", "/etc/ssl/certs/ca-certificates.crt"))
                            f.flush()
                            subprocess.run([os.environ["GLB_HAPROXY"], "-c", "-f", f.name],
                                           env=dict(os.environ, POD_IP="127.0.0.1"), check=True)
                    if key.startswith("vr-"):
                        self.assertIn("track_file local_proxy", config)
                        self.assertNotIn("track_script", config)
                        if not os.getenv("GLB_KEEPALIVED"):
                            continue
                        # Syntax-only host test. The live pod creates the file and net1.
                        with tempfile.NamedTemporaryFile(mode="w") as f, tempfile.NamedTemporaryFile() as health:
                            health.write(b"1\n")
                            health.flush()
                            f.write("global_defs {\n    dynamic_interfaces\n}\n")
                            f.write(config.replace("/run/proxy-health", health.name) + "\n")
                            f.flush()
                            subprocess.run([os.environ["GLB_KEEPALIVED"], "-t", "-f", f.name], check=True)

    # Proves: PACKAGES-50
    @unittest.skipUnless(os.getenv("GLB_HAPROXY"), "requires HAProxy and loopback")
    def test_single_active_tls(self):
        self.exercise_tls(False)

    @unittest.skipUnless(os.getenv("GLB_HAPROXY"), "requires HAProxy and loopback")
    def test_active_active_preserves_host_and_sni(self):
        self.exercise_tls(True)

    def exercise_tls(self, active_active):
        import http.server
        import socket
        import ssl
        import threading
        import time

        host = "payments.green.example.com"
        if active_active:
            app, = self.values["networks"]["green"]["applications"].values()
            app["mode"] = "activeActive"
        manifest = render(self.values)["ConfigMap", "glb-edge--green-routes"]
        cfg = manifest["data"]["haproxy.cfg"]

        class Ingress(http.server.BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path == "/ready/active":
                    self.send_response(200 if self.server.active and self.headers.get("Host") == host else 503)
                    self.end_headers()
                    return
                self.send_response(200)
                self.end_headers()
                if self.headers.get("Host") == host and self.connection.observed_sni == host:
                    self.wfile.write(self.server.site)

        with tempfile.TemporaryDirectory() as tmp:
            cert = str(Path(tmp) / "ca.pem")
            key = str(Path(tmp) / "key.pem")
            subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                            "-days", "1", "-subj", "/CN=" + host, "-addext", "subjectAltName=DNS:" + host + ",DNS:unknown.example.com",
                            "-keyout", key, "-out", cert], check=True, capture_output=True)
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            context.load_cert_chain(cert, key)
            context.set_servername_callback(lambda sock, name, ctx: setattr(sock, "observed_sni", name))
            state_text = manifest["data"]["initial-state"]
            servers = []
            for site, details in self.values["sites"].items():
                server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Ingress)
                self.addCleanup(server.server_close)
                server.active, server.site = False, site.encode()
                server.socket = context.wrap_socket(server.socket, server_side=True)
                threading.Thread(target=server.serve_forever, daemon=True).start()
                self.addCleanup(server.shutdown)
                servers.append(server)
                state_text = state_text.replace(details["ingress"], "127.0.0.1").replace(
                    " 443 -", f" {server.server_port} -", 1)
                cfg = cfg.replace(details["ingress"] + ":443", "127.0.0.1:" + str(server.server_port))
            with socket.socket() as listener:
                listener.bind(("127.0.0.1", 0))
                port = listener.getsockname()[1]
            cfg = cfg.replace("0.0.0.0:443", "127.0.0.1:" + str(port)).replace("192.0.2.170", "127.0.0.1")
            cfg = cfg.replace("/trust/ca-bundle.crt", cert).replace("inter 3s", "inter 100ms")
            cfg = cfg[:cfg.index("frontend local")] + cfg[cfg.index("frontend tls"):]
            state = Path(tmp) / "initial-state"
            state.write_text(state_text)
            cfg = cfg.replace("/run/initial-state", str(state))
            path = Path(tmp) / "haproxy.cfg"
            path.write_text(cfg)
            client = ssl.create_default_context(cafile=cert)

            def request(sni=host):
                try:
                    with socket.create_connection(("127.0.0.1", port), timeout=1) as conn:
                        with client.wrap_socket(conn, server_hostname=sni) as tls:
                            tls.sendall(f"GET / HTTP/1.0\r\nHost: {sni}\r\n\r\n".encode())
                            return tls.makefile("rb").read().split(b"\r\n\r\n")[-1]
                except OSError:
                    return b""

            with subprocess.Popen([os.environ["GLB_HAPROXY"], "-db", "-f", str(path)],
                                  stdout=subprocess.DEVNULL) as proxy:
                try:
                    for east, west, expected in ((False, False, b""), (True, False, b"ocp-east"),
                                                 (True, True, b""), (False, True, b"ocp-west"),
                                                 (False, False, b"")):
                        servers[0].active, servers[1].active = east, west
                        time.sleep(0.65)
                        self.assertIsNone(proxy.poll())
                        if active_active and east and west:
                            self.assertEqual({request() for _ in range(4)}, {b"ocp-east", b"ocp-west"})
                        else:
                            self.assertEqual(request(), expected)
                        self.assertEqual(request("unknown.example.com"), b"")
                finally:
                    proxy.terminate()


if __name__ == "__main__":
    unittest.main()
