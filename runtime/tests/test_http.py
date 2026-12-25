"""Proves: CALLS-13, SAFETY-3, TRUST-7, TRUST-8, TRUST-59 (the part of the HTTPS client)."""

import base64
import hashlib
import json
import os
import pathlib
import re
import socket
import ssl
import sys
import tempfile
import threading
import time
import unittest
import unittest.mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import Server, certificate

from bootwright import http
from bootwright.call import Failure, NoAnswer

PASSWORD = "example-password-1"


class Case(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.folder = pathlib.Path(folder.name)
        cls.key, cls.cert = certificate(folder.name)
        cls.ca = pathlib.Path(cls.cert).read_text()

    def setUp(self):
        self.answers = []
        self.server = Server(self.answer, self.key, self.cert)
        self.addCleanup(self.server.stop)
        self.addCleanup(setattr, http, "pause", http.pause)
        http.pause = lambda _: None

    def answer(self, handler, method, path, body):
        return self.answers.pop(0)

    def client(self, path="", **more):
        return http.Client(self.server.url + path, **dict({"ca": self.ca, "timeout": 5}, **more))

    def fails(self, kind, function, *arguments, **more):
        with self.assertRaises(kind) as raised:
            function(*arguments, **more)
        for text in (raised.exception.message, str(raised.exception.detail)):
            self.assertNotIn(PASSWORD, text)
            self.assertNotIn(base64.b64encode(("admin:" + PASSWORD).encode()).decode(), text)
        return raised.exception


class Requests(Case):
    def test_json_and_login(self):
        self.answers = [(201, {"ETag": "x"}, b'{"id": 7}')]
        found = self.client("/api", user="admin", password=PASSWORD).post("/things?a=b", json={"name": "é"})
        self.assertEqual((201, "x", {"id": 7}), (found.status, found.headers["etag"], found.json()))
        method, path, headers, body = self.server.requests[0]
        self.assertEqual(("POST", "/api/things?a=b", {"name": "é"}), (method, path, json.loads(body)))
        self.assertEqual("Basic " + base64.b64encode(("admin:" + PASSWORD).encode()).decode(), headers["Authorization"])

    def test_a_file_goes_out_in_pieces(self):
        self.answers = [(200, {}, b"")]
        file = self.folder / "large"
        file.write_bytes(os.urandom(3 << 20))
        with open(file, "rb") as stream:
            sizes, read = [], stream.read
            shown = unittest.mock.Mock(fileno=stream.fileno, read=lambda size: sizes.append(size) or read(size))
            self.client().post("/x", data=shown)
        _, _, headers, body = self.server.requests[0]
        self.assertEqual((str(3 << 20), None, file.read_bytes()), (headers["Content-Length"], headers.get("Transfer-Encoding"), body))
        self.assertLessEqual(max(sizes), 1 << 20)

    def test_token(self):
        self.answers = [(200, {}, b"{}")]
        self.client(token="abc").get()
        self.assertEqual("Bearer abc", self.server.requests[0][2]["Authorization"])

    def test_a_redirect_is_not_followed(self):
        self.answers = [(302, {"Location": "https://other.example.com/"}, b"")]
        error = self.fails(http.Status, self.client(token=PASSWORD).get, "/x")
        self.assertIn("refers to another address", error.message)
        self.assertEqual(1, len(self.server.requests))

    def test_a_refused_login_is_not_repeated(self):
        self.answers = [(401, {}, b"no"), (200, {}, b"{}")]
        error = self.fails(http.LoginRefused, self.client(user="admin", password=PASSWORD).get, "/x", tries=3)
        self.assertEqual(401, error.status)
        self.assertEqual(1, len(self.server.requests))

    def test_a_busy_server_is_asked_again(self):
        self.answers = [(503, {}, b""), None, (200, {}, b"{}")]
        self.assertEqual({}, self.client().get("/x", tries=3).json())
        self.answers = [(503, {}, b""), (200, {}, b"{}")]
        self.fails(http.Status, self.client().get, "/x")

    def test_expected_status(self):
        self.answers = [(404, {}, b"")]
        self.assertEqual(404, self.client().get("/x", expect=(200, 404)).status)

    def test_whole_addresses_only_of_this_server(self):
        self.answers = [(200, {}, b"{}")]
        client = self.client("/api/v1", user="admin", password=PASSWORD)
        client.get(self.server.url + "/other/1?x=1")
        self.assertEqual("/other/1?x=1", self.server.requests[0][1])
        for other in ("https://localhost:1/x", "http://localhost:%d/x" % self.server.server_port, "//evil.example.com/x"):
            self.assertIn("refers to another server", self.fails(Failure, client.get, other).message)
        self.assertEqual(1, len(self.server.requests))

    def test_no_json(self):
        self.answers = [(200, {}, b"<html>" + b"x" * 5000)]
        with self.assertRaises(NoAnswer) as raised:
            self.client().get("/x").json()
        # The core cuts it, after it has replaced the secret values.
        self.assertEqual("<html>" + "x" * 5000, raised.exception.detail)
        self.answers = [(400, {}, b"y" * 5000)]
        self.assertEqual("y" * 5000, self.fails(http.Status, self.client().get, "/x").detail)

    def test_no_proxy_of_the_environment(self):
        os.environ["https_proxy"] = "http://127.0.0.1:1"
        self.addCleanup(os.environ.pop, "https_proxy")
        self.answers = [(200, {}, b"{}")]
        self.client().get("/x")

    def test_an_answer_that_is_cut(self):
        self.answers = [(200, {"Content-Length": "100"}, b"half")]
        original = self.answer

        def cut(handler, *arguments):
            handler.close_connection = True
            return original(handler, *arguments)

        self.answer = cut
        server = Server(cut, self.key, self.cert)
        self.addCleanup(server.stop)
        self.assertEqual("lost", self.fails(http.Unreachable, http.Client(server.url, ca=self.ca, timeout=5).get, "/x").kind)

    def test_addresses(self):
        for wrong in ("http://host.example.com", "https://user:x@host.example.com", "host.example.com", "https://"):
            with self.assertRaises(ValueError):
                http.Client(wrong)


class Trust(Case):
    def test_an_unknown_authority(self):
        with tempfile.TemporaryDirectory() as folder:
            other = pathlib.Path(certificate(folder)[1]).read_text()
        for ca in (None, other):
            error = self.fails(http.Untrusted, self.client(ca=ca, user="admin", password=PASSWORD).get, "/x", tries=3)
            self.assertEqual("trust.tls-verification-failed", error.code)
            self.assertRegex(error.message, r"^The certificate of localhost:\d+ cannot be trusted: self.signed certificate\. "
                             r"It shows: subject=CN *= *localhost, issuer=CN *= *localhost, notBefore=.*GMT, notAfter=.*GMT\.$")
        self.assertEqual([], self.server.requests)
        self.addCleanup(os.environ.__setitem__, "PATH", os.environ["PATH"])
        os.environ["PATH"] = "/nothing"
        shown = hashlib.sha256(ssl.PEM_cert_to_DER_cert(self.ca)).hexdigest()
        self.assertIn(shown, self.fails(http.Untrusted, self.client(ca=other).get, "/x").message)

    def test_another_name(self):
        with tempfile.TemporaryDirectory() as folder:
            key, cert = certificate(folder, "other.example.com")
            server = Server(self.answer, key, cert)
            self.addCleanup(server.stop)
            self.fails(http.Untrusted, http.Client(server.url, ca=pathlib.Path(cert).read_text(), timeout=5).get, "/x")

    def test_one_exact_certificate(self):
        self.answers = [(200, {}, b"{}")] * 2
        # Neither the name nor the dates nor an issuer count.
        with tempfile.TemporaryDirectory() as folder:
            key, cert = certificate(folder, "other.example.com")
            # Its dates are those of the year 2020 now. So its own signature is wrong too.
            changed = re.sub(rb"\x17\x0d\d\d", b"\x17\x0d20", ssl.PEM_cert_to_DER_cert(pathlib.Path(cert).read_text()))
            text = ssl.DER_cert_to_PEM_cert(changed)
            pathlib.Path(cert).write_text(text)
            old = Server(self.answer, key, cert)
            self.addCleanup(old.stop)
            self.fails(http.Untrusted, http.Client(old.url, ca=text).get)
            http.Client(old.url, certificate="a comment\n" + text).get()
        error = self.fails(http.Untrusted, self.client(ca=None, certificate=text, user="admin", password=PASSWORD).get, tries=3)
        self.assertRegex(error.message, "shows another certificate than the declared one: subject=CN *= *localhost, ")
        self.assertEqual([], self.server.requests)
        self.client(ca=None, certificate=self.ca).get()
        for wrong in ("", "no certificate", self.ca * 2, "-----BEGIN CERTIFICATE-----\n*\n-----END CERTIFICATE-----"):
            with self.assertRaises(Failure) as raised:
                self.client(ca=None, certificate=wrong)
            self.assertEqual("input.invalid", raised.exception.code)
        for more in ({"ca": self.ca}, {"ca": None, "verify": False}):
            with self.assertRaises(ValueError):
                self.client(certificate=self.ca, **more)

    def test_no_check_only_when_asked(self):
        self.answers = [(200, {}, b"{}")]
        self.assertEqual(200, self.client(ca=None, verify=False).get("/x").status)

    def test_a_bundle_that_is_none(self):
        self.assertEqual("input.invalid", self.fails(Failure, http.Client, "https://host.example.com", ca="nonsense").code)

    def test_an_empty_bundle_is_not_the_trust_of_the_system(self):
        os.environ["SSL_CERT_FILE"] = self.cert
        self.addCleanup(os.environ.pop, "SSL_CERT_FILE")
        self.answers = [(200, {}, b"{}")]
        self.client(ca=None, token="t").get("/x")
        for empty in ("", "\n"):
            for more in ({}, {"verify": False}):
                self.assertEqual("input.invalid", self.fails(Failure, self.client, ca=empty, token="t", **more).code)
            with self.assertRaises(ValueError):
                self.client(ca=empty, certificate=self.ca)


class Unreachable(Case):
    def test_nothing_listens(self):
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
            # The socket keeps the port, so nobody else can listen there meanwhile.
            error = self.fails(http.Unreachable, http.Client("https://127.0.0.1:%d" % port, timeout=5).get)
        self.assertEqual(("refused", False), (error.kind, error.sent))

    def test_no_such_name(self):
        error = self.fails(http.Unreachable, http.Client("https://no-such-host.invalid", timeout=5).get)
        self.assertEqual(("name", False), (error.kind, error.sent))

    def test_a_server_that_says_nothing(self):
        released = threading.Event()
        self.addCleanup(released.set)
        server = Server(lambda *_: released.wait(20) and None, self.key, self.cert)
        self.addCleanup(server.stop)
        start = time.monotonic()
        error = self.fails(http.Unreachable, http.Client(server.url, ca=self.ca, timeout=0.5).post, "/x", json={})
        self.assertEqual(("timeout", True), (error.kind, error.sent))
        self.assertLess(time.monotonic() - start, 3)

    def test_a_server_that_trickles(self):
        def slowly(handler, *_):
            handler.send_response(200)
            handler.send_header("Content-Length", "1000")
            handler.end_headers()
            for _ in range(100):
                handler.wfile.write(b"x")
                handler.wfile.flush()
                time.sleep(0.05)

        server = Server(slowly, self.key, self.cert)
        self.addCleanup(server.stop)
        start = time.monotonic()
        self.assertEqual("timeout", self.fails(http.Unreachable, http.Client(server.url, ca=self.ca, timeout=0.6).get, "/x").kind)
        self.assertLess(time.monotonic() - start, 3)

    def test_the_limit_is_for_the_whole_request(self):
        """Each step of it is quick enough: the start of TLS, the head of the answer, each header."""
        def slowly(handler, *_):
            handler.wfile.write(b"HTTP/1.1 200 OK\r\n")
            for number in range(100):
                handler.wfile.write(b"X-%d: y\r\n" % number)
                handler.wfile.flush()
                time.sleep(0.2)

        def deaf():
            near, _ = listener.accept()
            with near:
                released.wait(20)

        server, listener, released = Server(slowly, self.key, self.cert), socket.create_server(("127.0.0.1", 0)), threading.Event()
        self.addCleanup(server.stop)
        self.addCleanup(listener.close)
        self.addCleanup(released.set)
        threading.Thread(target=deaf, daemon=True).start()
        for url, sent in ((server.url, True), ("https://127.0.0.1:%d" % listener.getsockname()[1], False)):
            start = time.monotonic()
            error = self.fails(http.Unreachable, http.Client(url, ca=self.ca).post, "/x", json={}, timeout=1)
            self.assertEqual(("timeout", sent), (error.kind, error.sent))
            self.assertLess(time.monotonic() - start, 3)

    def test_a_server_that_hangs_up(self):
        self.answers = [None]
        error = self.fails(http.Unreachable, self.client().post, "/x", json={})
        self.assertEqual(("lost", True), (error.kind, error.sent))


if __name__ == "__main__":
    unittest.main()
