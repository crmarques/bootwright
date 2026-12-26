"""A stretch cluster with FIPS, a sign-on, and an arbiter that others installed. What must stop its last steps."""

import os
import pathlib
import re
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import cluster_input as given  # noqa: E402
from cluster_case import Case, Hosts  # noqa: E402

from lib import shell, signon, stretch  # noqa: E402


CHECK = re.compile(r"    location ~ \^/api/auth/check \{\n(.*?)\n    \}\n\n", re.S)


def everything():
    return given.give_away(given.with_fips(given.signed_on(given.small(given.platform(True)))), "ceph-05")


class Stretch(Case):
    @classmethod
    def setUpClass(cls):
        """Builds the cluster once, and keeps a copy of all hosts before the last steps."""
        super().setUpClass()
        cls.end, cls.before = Hosts(cls.addClassCleanup, everything()), {}

        def step(text):
            if text.startswith("Turns "):
                cls.before[text] = Hosts(cls.addClassCleanup, cls.end.objects, source=cls.end)
        cls.end.create(step)

    def copy(self, source):
        return self.hosts(source.objects, source=source)

    def test_the_good_way(self):
        # Proves: CEPH-5, CEPH-7, CEPH-23, CEPH-50, CEPH-51, CEPH-91, CEPH-170, CEPH-173, CEPH-182, CEPH-190
        found = self.end.read()
        self.assertEqual(("present", "", given.declared(self.end.objects)),
                         (found.name, found.reason, found.outputs.get("declared")))
        cluster, commands = self.end.cluster, self.end.commands()
        self.assertEqual("192.0.2.0/24", cluster["minimal"].split("public_network = ")[1].split("\n")[0])
        self.assertEqual("192.0.2.0/24,198.51.100.0/24", cluster["config"]["global/public_network"])
        self.assertIn("KexAlgorithms ecdh-sha2-nistp256", cluster["ssh_config"])
        self.assertEqual({"ceph-01": "dc1", "ceph-02": "dc1", "ceph-03": "dc2", "ceph-04": "dc2"}, cluster["crush"])
        self.assertEqual({**cluster["crush"], "ceph-05": "dc3"}, cluster["locations"])
        self.assertEqual({"size": 4, "min_size": 2, "rule": 1}, cluster["pools"][".mgr"])

        with self.subTest("sign-on"):
            gateway, proxy = cluster["specs"]["mgmt-gateway"]["spec"], cluster["specs"]["oauth2-proxy"]
            self.assertTrue(gateway["enable_auth"])
            self.assertEqual({"label": "web"}, proxy["placement"])
            wanted = {
                "provider_display_name": "Example", "redirect_url": "https://console.example.com/oauth2/callback",
                "allowlist_domains": ["console.example.com"], "client_id": "ceph-console",
                "oidc_issuer_url": "https://login.example.com/realms/people",
                "client_secret": given.PASSWORDS["client"], "cookie_secret": given.PASSWORDS["cookie"]}
            self.assertEqual(wanted, proxy["spec"])
            for path in self.end.folder.glob("*/var/lib/ceph/*/mgmt-gateway.*/etc/nginx_external_server.conf"):
                text = path.read_text()
                self.assertIn('proxy_set_header X-Access-Token $token;\n        proxy_set_header Cookie "";\n', text)
                self.assertIn('proxy_set_header X-WEBAUTH-ROLE "Viewer";\n', text)
                # Both programs lead the browser back to the address that they get here, and it needs its port.
                self.assertEqual((2, 1, 0), tuple(map(text.count, (
                    "Host $http_host;", "Redirect $scheme://$http_host$request_uri;", "Host $host;"))))
                # The dashboard believes a token here that nobody signed. So no word of the browser may get through.
                lines = {line.strip() for line in CHECK.search(text)[1].splitlines()}
                self.assertLessEqual({"auth_request /oauth2/auth;", "proxy_set_body '{\"token\": \"$token\"}';",
                                      "proxy_set_header X-Access-Token $token;", 'proxy_set_header Cookie "";',
                                      'set $args "";'}, lines)
            changes = [line for line in self.end.effects() if line.startswith("ceph-01: ")]
            self.assertEqual("ceph-01: dashboard sso enable oauth2", changes[-1])
            self.assertFalse([line for line in commands if "get-credentials" in line])

        with self.subTest("firewall"):
            port = 'port port="8443" protocol="tcp"'
            sources = "192.0.2.11", "192.0.2.12", "192.0.2.13", "192.0.2.14", "198.51.100.15", given.VIRTUAL
            accept = 'rule priority="-1" family="ipv4" source address="%s" %s accept'
            rules = [accept % (one, port) for one in sources] + ["rule %s reject" % port]
            opened = {name: host["firewall"][2:] for name, host in self.end.world.hosts.items()}
            both = ['rule port port="29443" protocol="tcp" accept'] + rules
            self.assertEqual({"ceph-01": both, "ceph-02": [], "ceph-03": both, "ceph-04": [], "ceph-05": []}, opened)

    def stopped(self, step, change, function, code):
        """What a step says that begins with these hosts after a change, and the commands of Ceph until then."""
        hosts = self.copy(self.before[step])
        with hosts.world as world:
            change(world, hosts.cluster)
        call, fsid = hosts.call("create", hosts.record), hosts.record["clusterID"]
        return self.fails(code, function, call, shell.Shell(call, fsid), fsid), " ".join(hosts.commands())

    def test_what_stops_stretch_mode(self):
        # Proves: CEPH-23
        def forgetful(world, cluster):
            for command in ("osd crush move ceph-03", "mon set_location ceph-05", "osd setcrushmap",
                            "mon set election_strategy"):
                world.faults["forgets " + command] = True

        def smaller(world, cluster):
            del cluster["osds"][next(number for number, one in cluster["osds"].items() if one["host"] == "ceph-04")]
        cases = [
            (forgetful, ["the data of `ceph-03` is not below the site `dc2`",
                         "the monitor of `ceph-05` is not at the site `dc3`",
                         "the rule `stretch_rule` does not put two copies on two hosts of each site",
                         "the election strategy is not `connectivity`"]),
            (smaller, ["the sites have the weights dc1: 512, dc2: 256"])]
        for change, reasons in cases:
            with self.subTest(change.__name__):
                message, commands = self.stopped(
                    "Turns stretch mode on", change, lambda call, ceph, fsid: stretch.enable(call, ceph),
                    "ceph.command")
                self.assertEqual([], [reason for reason in reasons if reason not in message], message)
                self.assertNotIn("enable_stretch_mode", commands)

    def test_what_stops_the_sign_on(self):
        # Proves: CEPH-51, CEPH-170, CEPH-173
        def other_template(old, new):
            def change(world, cluster):
                self.assertIn(old, world.state["template"])
                world.state["template"] = world.state["template"].replace(old, new)
            return change

        def open_door(world, cluster):
            world.hosts["ceph-03"]["firewall"].pop()
            world.faults["gateway-stands"] = True
            world.remove("/var/lib/ceph/*/mgmt-gateway.*/etc/nginx_external_server.conf", "ceph-03")
        unknown = ["The template `services/mgmt-gateway/external_server.conf` of this Ceph image is unknown."]
        cases = [
            (other_template("X-WEBAUTH-ROLE $http", "X-Another-Role $http"), False, unknown),
            (other_template("location / {", "location /dashboard {"), False, unknown),
            (other_template("Access-Token $token;", 'Access-Token $token;\n        proxy_set_header Cookie "a=b";'),
             False, unknown),
            (open_door, False, [
                "`%s`: the gateway does not use the corrected template yet" % given.fqdn(1),
                "`%s`: no gateway runs here, or its configuration is at another place" % given.fqdn(3),
                "`%s`: firewalld does not have the rule `rule port port=" % given.fqdn(3), 'protocol="tcp" reject`']),
            (lambda world, cluster: world.faults.update(astray=True), True, [
                "`%s` does not lead to the provider: /login" % given.fqdn(1)])]

        def check(case):
            change, enabled, reasons = case
            message, commands = self.stopped("Turns the sign-on on", change, signon.enable, "ceph.sign-on")
            return ([], enabled), ([one for one in reasons if one not in message], "sso enable" in commands)
        self.together(check, cases)

    def test_what_somebody_changed_is_a_difference_and_not_half_made(self):
        # Proves: CEPH-40, CEPH-193, CALLS-4
        """Another arbiter that no Machine declares, also beside the first one, and a gateway that runs elsewhere or
        not at all."""
        def other_arbiter(world, cluster):
            cluster["hosts"]["ceph-06" + given.DOMAIN] = cluster["hosts"].pop(given.fqdn(5))
            cluster["locations"]["ceph-06"] = cluster["locations"].pop("ceph-05")
            cluster["stretch"] = "ceph-06"
            next(one for one in world.hosts["ceph-05"]["containers"] if one["type"] == "mon")["id"] = "ceph-06"

        def both_arbiters(world, cluster):
            cluster["hosts"]["ceph-06" + given.DOMAIN] = cluster["hosts"][given.fqdn(5)]
            cluster["locations"]["ceph-06"] = "dc4"
            cluster["stretch"] = "ceph-06"
            monitor = next(one for one in world.hosts["ceph-05"]["containers"] if one["type"] == "mon")
            world.hosts["ceph-05"]["containers"].append(dict(monitor, id="ceph-06"))

        def moved(world, cluster):
            cluster["specs"]["mgmt-gateway"]["placement"] = {"hosts": [given.fqdn(1)]}
            stop(world, "ceph-03")

        def gone(world, cluster):
            cluster["specs"].pop("mgmt-gateway")
            for host in "ceph-01", "ceph-03":
                stop(world, host)

        def stop(world, host):
            world.hosts[host]["containers"] = [
                one for one in world.hosts[host]["containers"] if one["type"] != "mgmt-gateway"]
            world.remove("/var/lib/ceph/*/mgmt-gateway.*", host)
        cases = [(other_arbiter, {"stretch.arbiterMachineRef", "nodes"}),
                 (both_arbiters, {"stretch.arbiterMachineRef", "nodes"}),
                 (moved, {"config.services"}), (gone, {"config.services", "config.auxiliaryImages"})]

        def check(case):
            change, fields = case
            hosts = self.copy(self.end)
            with hosts.world as world:
                world.faults["manager-stands"] = True
                change(world, hosts.cluster)
            found = hosts.read()
            return ("present", "", fields), (found.name, found.reason, found.name == "present"
                                             and set(hosts.changed(found)))
        self.together(check, cases)

    def test_what_makes_it_partial(self):
        # Proves: CEPH-40, CEPH-51, CEPH-190
        def no_stretch(world, cluster):
            cluster["stretch"] = None
            cluster["pools"]["fast"] = {"size": 3, "min_size": 2, "rule": 0}

        def no_sign_on(world, cluster):
            cluster["config"].pop("mgr/mgr/dashboard/sso_oauth2")
            world.hosts["ceph-01"]["firewall"].clear()

        def older_template(world, cluster):
            """The gateway of one member has all changes but that of the check."""
            world.faults["gateway-stands"] = True
            file, = (pathlib.Path(world.folder) / "ceph-03/var/lib/ceph").glob("*/mgmt-gateway.*/etc/nginx_ext*")
            text, changed = file.read_text(), file.stat().st_mtime
            file.write_text(CHECK.sub("", text))
            os.utime(file, (changed, changed))
            self.assertNotEqual(text, file.read_text())
        cases = [
            (older_template, ["`%s`: the gateway does not use the corrected template yet" % given.fqdn(3)]),
            (no_stretch, ["stretch mode is off",
                          "the pool `fast` is not on `stretch_rule` with size 4 and minimum 2"]),
            (no_sign_on, ["the sign-on is off", "`%s`: firewalld does not have the rule" % given.fqdn(1)])]

        def check(case):
            change, reasons = case
            hosts = self.copy(self.end)
            with hosts.world as world:
                change(world, hosts.cluster)
            found = hosts.read()
            return ("partial", []), (found.name, [one for one in reasons if one not in found.reason])
        self.together(check, cases)


if __name__ == "__main__":
    unittest.main()
