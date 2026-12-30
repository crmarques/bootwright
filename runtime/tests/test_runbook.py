"""What the operation `runbook` of a module gets, and the program that follows its answer."""

import ipaddress
import json
import pathlib
import sys
import time
import unittest

sys.path[:0] = [str(pathlib.Path(__file__).resolve().parent.parent)]

from bootwright import wait  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

SPEC = {"cidr": "192.0.2.17/24", "cores": 4, "title": 'The "first" \\ $one', "machineRef": "files-01", "mode": "fast", "loginRef": "login"}


def runbook(call):
    """The module of a made-up server. Its settings are a file on a machine."""
    prefix, name = call.inputs["prefix"], call.object["metadata"]["name"]
    if call.inputs["operation"] == "read":
        return {"instructions": [{"title": "Check the server", "run": """
found=$(on %s cat "$WORK/%s")
jq -e --arg id "%s" --argjson cores "%s" '.id == $id and .cores == $cores' <<< "$found"
jq -e --rawfile key "%s" '.key == ($key | rtrimstr("\\n"))' <<< "$found"
""" % (call.spec["machineRef"], name, call.record["serverID"], call.spec["cores"], call.record["key"])}]}
    network = ipaddress.ip_interface(call.real.spec["cidr"]).network
    return {
        "programs": ["jq"],
        "variables": [{"name": prefix + "_MASK", "value": str(network.netmask), "about": "the netmask of the server"}],
        "outputs": {"serverID": "${%s_ID}" % prefix, "key": "${%s_KEY_FILE}" % prefix},
        "instructions": [
            {"title": "Choose the ID and the key", "makes": [prefix + "_ID", prefix + "_KEY"],
             "run": "once %s_ID openssl rand -hex 4\nonce %s_KEY openssl rand -hex 8" % (prefix, prefix)},
            {"title": "Write the settings of the server", "about": "They go to the machine `%s`." % call.spec["machineRef"],
             "files": {"settings.json": json.dumps({
                 "id": "${%s_ID}" % prefix, "key": "${%s_KEY}" % prefix, "mask": "${%s_MASK}" % prefix, "cores": call.spec["cores"], "title": call.spec["title"],
                 "password": call.secret(call.spec["loginRef"], "password"), "file": call.secret_file(call.spec["loginRef"], "password")})},
             "run": 'on %s tee "$WORK/%s" < "$FILES/settings.json" > "$FILES/written"' % (call.spec["machineRef"], name)}]}


def book(function=runbook, **change):
    made = Runbook(machines={"files-01": "local"}, visible=("mode",))
    about = {"spec": dict(SPEC, **change), "secrets": {"login": {"username": "admin", "password": 'p"w\\'}}}
    outputs = made.ask(function, "create", "Server/web-1", secret_outputs=("key",), **about)["outputs"]
    made.ask(function, "read", "Server/web-1", record=outputs, **about)
    return made


class Follow(unittest.TestCase):
    # Proves: RUNBOOK-7, RUNBOOK-14
    def test_a_person_gets_what_the_module_says(self):
        made = book()
        self.assertEqual([], made.follow(), made.printed)
        self.assertEqual([], made.follow(times=2, shells=True), made.printed)

    # Proves: RUNBOOK-38
    def test_other_values_give_the_same_blocks(self):
        one, other = book(), book(cidr="198.51.100.9/25", cores=8, title="x")
        self.assertEqual(one.blocks, other.blocks)
        self.assertEqual("255.255.255.128", other.values["WEB_1_MASK"])

    # Proves: RUNBOOK-37
    def test_a_number_loses_its_quotes_only_in_json_and_yaml(self):
        texts = {"a.json": '{"n": "${WEB_1_CORES}"}', "b.yaml": 'n: "${WEB_1_CORES}"', "c.xml": '<n v="${WEB_1_CORES}"/>', "d.ini": 'n="${WEB_1_CORES}"'}
        made = book(lambda call: {"outputs": {"key": "${WEB_1_KEY_FILE}"}, "instructions": [{
            "title": "Look", "files": texts, "run": 'cat "$FILES/a.json" "$FILES/b.yaml" "$FILES/c.xml" "$FILES/d.ini"'}]})
        self.assertEqual([], made.follow())
        self.assertIn('{"n": 4}n: 4<n v="4"/>n="4"', made.printed[1][1])

    # Proves: RUNBOOK-4, RUNBOOK-29, RUNBOOK-38
    def test_an_optional_part_can_be_absent(self):
        def look(call):
            return {"instructions": [{"title": "Look", "run": """
if [ -s "%s" ]; then echo "the authority is $(cat "%s")"; else echo "no authority"; fi
""" % ((call.secret_file("tls", "ca.crt"),) * 2)}]}
        made = {}
        for name, parts in (("with", {"tls.crt": "a", "tls.key": "b", "ca.crt": "c"}), ("without", {"tls.crt": "a", "tls.key": "b"})):
            made[name] = Runbook()
            made[name].ask(look, "create", "Server/web-1", secrets={"tls": parts})
            self.assertEqual([], made[name].follow())
        self.assertEqual(made["with"].blocks, made["without"].blocks)
        self.assertEqual(["the authority is c\n\nok\n", "no authority\n\nok\n"], [one.printed[1][1] for one in made.values()])

    # Proves: RUNBOOK-45
    def test_a_secret_of_an_addon_has_its_name_of_the_keyring(self):
        def give(call):
            name = call.inputs["prefix"] + "_LOGIN"
            return {"outputs": {"login": {"username": "${%s_NAME_FILE}" % name, "password": "${%s_PASSWORD_FILE}" % name}}, "instructions": [
                {"title": "Make a login", "makes": [name + "_NAME", name + "_PASSWORD"], "run": 'printf ann > "${%s_NAME_FILE}"\nonce %s_PASSWORD openssl rand -hex 8' % (name, name)},
                {"title": "Use it", "run": '[ "$(cat "${%s_NAME_FILE}")" = ann ]\n[ -s "${%s_PASSWORD_FILE}" ]' % (name, name)}]}
        made = Runbook()
        made.ask(give, "program", "AddonBinding/web-shop on KubernetesCluster/west", secret_outputs=("login",))
        self.assertEqual({"WEB_SHOP_WEST_LOGIN_NAME": ("web-shop@west/step/login", "username"),
                          "WEB_SHOP_WEST_LOGIN_PASSWORD": ("web-shop@west/step/login", "password")}, made.later)
        self.assertEqual([], made.follow(times=2, shells=True), made.printed)

    # Proves: RUNBOOK-29
    def test_an_empty_variable_is_named(self):
        made = book()
        made.values["WEB_1_TITLE"] = ""
        self.assertIn("These variables have no value: WEB_1_TITLE.", made.follow()[0][1])

    # Proves: RUNBOOK-12, RUNBOOK-37
    def test_a_wrong_answer_is_found(self):
        for change, message in (
                ({"run": "echo 192.0.2.17/24"}, "holds the value of WEB_1_CIDR"), ({"run": 'curl -u "${LOGIN_PASSWORD}"'}, "shows the secret LOGIN_PASSWORD"),
                ({"run": "echo\tx"}, "tab"), ({"run": 'echo "${WEB_1_CORS}"'}, "unknown variable WEB_1_CORS"), ({"makes": ["ID"]}, "does not begin with WEB_1_"),
                ({"run": "jq --arg end 5 .x"}, r"jq variable \$end"), ({"files": {"a": "${HOME}"}}, "has a file with HOME"),
                ({"on": "files-01"}, "on")):
            with self.subTest(change), self.assertRaisesRegex(AssertionError, message):
                book(lambda call: {"instructions": [dict({"title": "Do it", "run": "true"}, **change)], "outputs": {"key": "${WEB_1_KEY_FILE}"}})


class Request(unittest.TestCase):
    def test_values_and_secrets(self):
        call = FakeCall("runbook", "Server/web-1", spec={"cores": "${WEB_1_CORES}"}, secrets={"login": {"token": "${LOGIN}"}},
                        inputs={"real": {"object": {"spec": {"cores": 4}}}})
        self.assertEqual(("${WEB_1_CORES}", 4), (call.spec["cores"], call.real.spec["cores"]))
        self.assertEqual(("${LOGIN}", "${LOGIN_FILE}"), (call.secret("login"), call.secret_file("login", "token")))


class SlowComputer(unittest.TestCase):
    """Each look takes longer than the whole limit. There are two all the same, and never a third one."""

    def test_a_page(self):
        looks = 'look() { echo >> "$FILES/looks"; /usr/bin/sleep 1.1; [ "$(wc -l < "$FILES/looks")" -eq %d ]; }\nretry 1 look'
        made = Runbook()
        made.blocks = [("The second look", looks % 2, {}, [], []), ("The third look", looks % 3, {}, [], [])]
        self.assertEqual(["The third look"], [title for title, _ in made.follow(shells=True)], made.printed)

    def test_a_program(self):
        for wanted in 2, 3:
            looks = []

            def look():
                looks.append(time.sleep(0.2))
                return len(looks) == wanted
            try:
                wait.until(FakeCall(limit=0.1), "it is true", look, every=0.06)
            except Failure:
                self.assertEqual(3, wanted)
            self.assertEqual(2, len(looks))


if __name__ == "__main__":
    unittest.main()
