"""The check of the balancers, with the real client, a fake API and an answer on this computer.

Proves: CLUSTER-ADDONS-35, ADDONS-44 (global-load-balancer), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import http.server
import pathlib
import sys
import threading
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from fake_cluster import CLIENT, Case  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/check-address.py")
UNIT = "AddonBinding/applications on KubernetesCluster/west"


class Address(Case):
    def setUp(self):
        super().setUp()
        outer = self
        self.answer = (301, "https://127.0.0.1/")

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(outer.answer[0])
                self.send_header("Location", outer.answer[1])
                self.send_header("Content-Length", "0")
                self.end_headers()

            def log_message(self, *_):
                pass

        self.balancer = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.balancer.serve_forever, daemon=True).start()
        self.addCleanup(self.balancer.server_close)
        self.addCleanup(self.balancer.shutdown)
        port, main.PORT = main.PORT, self.balancer.server_address[1]
        self.addCleanup(setattr, main, "PORT", port)
        self.api.kinds["apps/v1"] = [("statefulsets", "StatefulSet", True)]
        self.pods(2)

    def pods(self, ready, seen=1, old=False):
        self.api.put({"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": {"name": "balancer", "namespace": "global-load-balancer", "generation": 1},
                      "spec": {"replicas": 2}, "status": {"readyReplicas": ready, "observedGeneration": seen, "updateRevision": "b", "currentRevision": "a" if old else "b"}})

    def check(self):
        main.program(FakeCall("program", UNIT, limit=0.5, tools={"oc": CLIENT},
                              inputs={"values": {"address": "127.0.0.1"}, "cluster": {"kubeconfig": self.api.kubeconfig}}))

    def refused(self):
        with self.assertRaises(Failure) as raised:
            self.check()
        return raised.exception.message

    def test_it_answers(self):
        self.check()
        main.remove(FakeCall())

    def test_not_ready(self):
        self.pods(1)
        self.assertIn("1 of 2 are ready", self.refused())
        # What the cluster says is about an older form.
        for change in {"seen": 0}, {"old": True}:
            self.pods(2, **change)
            self.assertIn("the cluster still replaces the balancers", self.refused())
        self.api.objects = {}
        self.assertIn("there is no StatefulSet balancer", self.refused())

    def test_somebody_else_answers(self):
        for self.answer in (200, ""), (301, "http://127.0.0.1/login"), (301, "https://www.example.com/"), (302, "https://127.0.0.1/"):
            self.assertIn("something else answers at 127.0.0.1", self.refused())

    def test_nobody_answers(self):
        self.balancer.shutdown()
        self.balancer.server_close()
        self.assertIn("127.0.0.1 does not answer this computer", self.refused())

    def test_by_hand(self):
        book = Runbook()
        book.ask(main.runbook, "program", UNIT, secrets={"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}},
                 inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}, "values": {"address": "127.0.0.1"}})
        book.check_shell(self)


if __name__ == "__main__":
    unittest.main()
