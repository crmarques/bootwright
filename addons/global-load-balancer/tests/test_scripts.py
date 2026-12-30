"""The scripts of the pod, with real processes and files on this computer. HAProxy, keepalived and `ip` are fakes here;
`scripts/lab/balancer.py` runs the real ones.

Proves: CLUSTER-ADDONS-36, CLUSTER-ADDONS-37, CLUSTER-ADDONS-38.
"""

import pathlib
import select
import signal
import socket
import subprocess
import tempfile
import threading
import time
import unittest

FILES = pathlib.Path(__file__).resolve().parents[1] / "k8s/balancer/files"


class Service:
    """What HAProxy answers to `hold.sh`: `good`, `bad`, `silent`, or nothing at all."""

    def __init__(self):
        self.listener = socket.create_server(("127.0.0.1", 0))
        self.port, self.mode, self.open = self.listener.getsockname()[1], "good", []
        threading.Thread(target=self.serve, daemon=True).start()

    def serve(self):
        while True:
            try:
                connection, _ = self.listener.accept()
            except OSError:
                return
            if self.mode == "silent":
                self.open.append(connection)
                continue
            with connection:
                connection.recv(100)
                connection.sendall(b"HTTP/1.0 200 OK\r\n\r\n" if self.mode == "good" else b"HTTP/1.0 503 No\r\n\r\n")


class Scripts(unittest.TestCase):
    def setUp(self):
        self.folder = pathlib.Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.folder / "bin").mkdir()

    def fake(self, name, text):
        (self.folder / "bin" / name).write_text("#!/bin/bash\n%s\n" % text)
        (self.folder / "bin" / name).chmod(0o755)

    def start(self, name, changes, **env):
        text = (FILES / name).read_text()
        for old, new in changes.items():
            self.assertIn(old, text)
            text = text.replace(old, str(new))
        (self.folder / name).write_text(text)
        process = subprocess.Popen(["bash", self.folder / name], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                                   env=dict(env, PATH="%s:/usr/bin:/bin" % (self.folder / "bin")), start_new_session=True)
        self.addCleanup(process.stdout.close)
        self.addCleanup(process.wait)
        self.addCleanup(lambda: process.poll() is None and process.kill())
        return process

    def until(self, look, limit=20):
        end = time.monotonic() + limit
        while not look():
            self.assertLess(time.monotonic(), end)
            time.sleep(0.05)

    def swap(self, path, text):
        """Changes a file in one step, as Kubernetes does in a volume. The script never sees it empty."""
        (self.folder / "next").write_text(text)
        (self.folder / "next").replace(path)

    def line(self, process):
        """The next line that it prints. A script that says nothing fails the test instead of holding it up."""
        self.assertTrue(select.select([process.stdout], [], [], 20)[0], "it says nothing")
        return process.stdout.readline()

    def test_the_address_goes_with_haproxy(self):
        service, health = Service(), self.folder / "health"
        self.addCleanup(service.listener.close)
        self.fake("keepalived", "echo $$ > %s/pid; exec sleep 300" % self.folder)
        service.mode = "bad"
        process = self.start("hold.sh", {"/run/keepalived": self.folder, "8404": service.port, "sleep 1 &": "sleep 0.1 &"}, INDEX="0")

        def says(number):
            return lambda: health.exists() and health.read_text() == "%d\n" % number
        self.until(says(1))
        time.sleep(1)
        self.assertTrue(says(1)())
        for mode in "good", "silent", "good", "bad", "good":
            service.mode = mode
            self.until(says(0 if mode == "good" else 1))
        service.listener.shutdown(socket.SHUT_RDWR)
        service.listener.close()
        self.until(says(1))
        # In order: keepalived gets the signal, so another one has the address at once.
        process.send_signal(signal.SIGTERM)
        self.assertEqual(0, process.wait(10))
        self.assertFalse(pathlib.Path("/proc/" + (self.folder / "pid").read_text().strip()).exists())

    def test_without_keepalived_the_pod_ends(self):
        self.fake("keepalived", "exit 3")
        self.assertEqual(1, self.start("hold.sh", {"/run/keepalived": self.folder, "sleep 1 &": "sleep 0.1 &"}, INDEX="0").wait(20))

    def test_a_change_of_the_configuration(self):
        run, config, trust, told = (self.folder / name for name in ("run", "config", "trust", "told"))
        for one in run, config, trust:
            one.mkdir()
        (config / "haproxy.cfg").write_text("first\n")
        (trust / "ca.crt").write_text("one\n")
        self.fake("haproxy", '[ "$1" != -c ] || { ! grep -q wrong "${@: -1}"; exit; }\n'
                             'trap \'echo "again $(< %s/haproxy.cfg) $(< %s/ca.crt)" >> %s\' USR2\nwhile :; do sleep 0.1; done' % (run, run, told))
        state, changes = Service(), {"/run/balancer": run, "/config": config, "/trust": trust, "sleep 5": "sleep 0.2"}
        self.addCleanup(state.listener.close)
        process = self.start("run.sh", dict(changes, **{"8405": state.port}))
        self.until((run / "haproxy.cfg").exists)
        time.sleep(1)
        self.assertFalse(told.exists())
        self.assertTrue(self.ready(run, state))

        self.swap(config / "haproxy.cfg", "wrong\n")
        self.assertIn("The last good one stays", self.line(process))
        time.sleep(1)
        self.assertEqual("first\n", (run / "haproxy.cfg").read_text())
        self.assertFalse(self.ready(run, state))
        # Back to the good one, without any other change.
        self.swap(config / "haproxy.cfg", "first\n")
        self.until(lambda: self.ready(run, state))

        def reloads():
            """When the good one came back between its look and its copy, it starts again with the same, which cuts nothing."""
            return [line for line in told.read_text().splitlines() if line != "again first one"] if told.exists() else []
        self.assertEqual([], reloads())
        self.swap(config / "haproxy.cfg", "second\n")
        self.until(reloads)
        self.assertTrue(self.ready(run, state))
        self.swap(trust / "ca.crt", "two\n")
        self.until(lambda: len(reloads()) == 2)
        self.assertEqual(["again second one", "again second two"], reloads())
        # What it knew about the clusters goes to the new process.
        self.assertIn("200 OK", (run / "servers").read_text())
        self.assertIsNone(process.poll())

    def test_a_restart_with_a_wrong_configuration(self):
        run, config, trust = (self.folder / name for name in ("run", "config", "trust"))
        for one in run, config, trust:
            one.mkdir()
        (config / "haproxy.cfg").write_text("wrong\n")
        (trust / "ca.crt").write_text("one\n")
        self.fake("haproxy", '[ "$1" != -c ] || { ! grep -q wrong "${@: -1}"; exit; }\necho "runs $(< %s/haproxy.cfg)"\nexec sleep 300' % run)
        changes = {"/run/balancer": run, "/config": config, "/trust": trust}
        process = self.start("run.sh", changes)
        self.assertIn("is refused", self.line(process))
        self.assertEqual(1, process.wait(20))
        # The files of a container stay when it starts again in its pod.
        (run / "haproxy.cfg").write_text("good\n")
        process = self.start("run.sh", changes)
        self.assertIn("is refused", self.line(process))
        self.assertEqual("runs good\n", self.line(process))

    def ready(self, run, service):
        text = (FILES / "ready.sh").read_text().replace("/run/balancer", str(run)).replace("8404", str(service.port))
        return subprocess.run(["bash", "-c", text], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=20).returncode == 0

    def test_ready(self):
        service = Service()
        self.addCleanup(service.listener.close)
        for service.mode, good in ("good", True), ("bad", False), ("silent", False):
            self.assertEqual(good, self.ready(self.folder, service))

    def test_nobody_joins_before_the_router_answers(self):
        there = self.folder / "there"
        (self.folder / "peers").write_text("192.0.2.11\n192.0.2.12\n")
        self.fake("ip", 'echo "$*" >> %s/calls; [ "$1" != neigh ] || { [ ! -e %s ] || echo "192.0.2.1 lladdr 00:00:5e:00:53:01 REACHABLE"; }' % (self.folder, there))
        process = self.start("join.sh", {"/config/peers": self.folder / "peers", "/dev/udp/$GATEWAY/9": "/dev/udp/127.0.0.1/9", "sleep 2": "sleep 0.1"},
                             INDEX="1", ADDRESS="192.0.2.10", SUBNET="192.0.2.0/24", GATEWAY="192.0.2.1")
        self.assertIn("Waiting for 192.0.2.1", self.line(process))
        time.sleep(0.5)
        self.assertIsNone(process.poll())
        there.touch()
        process.communicate(timeout=10)
        self.assertEqual(0, process.returncode)
        calls = (self.folder / "calls").read_text()
        self.assertIn("address replace 192.0.2.12/24 dev net1 noprefixroute", calls)
        self.assertIn("rule add from 192.0.2.10 table 120", calls)


if __name__ == "__main__":
    unittest.main()
