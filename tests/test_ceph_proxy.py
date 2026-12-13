"""Local HTTPS origin and HTTPS CONNECT proxy with independent trust roots."""

from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import select
import socket
import ssl
import subprocess
import sys
import tempfile
import unittest
import urllib.error
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native
from ansible_collections.bootwright.core.plugins.module_utils import ceph_package_sources as sources


def certificate(directory, name):
    key = str(directory / (name + ".key"))
    cert = directory / (name + ".pem")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-keyout", key, "-out", str(cert), "-subj", "/CN=" + name,
                    "-addext", "subjectAltName=IP:127.0.0.1,DNS:" + name],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    return context, cert.read_text()


def headers(sock):
    data = b""
    while not data.endswith(b"\r\n\r\n"):
        block = sock.recv(1024)
        if not block or len(data) > 16384:
            raise ValueError("missing headers")
        data += block
    return data


class PackageProxy(unittest.TestCase):
    def test_material(self):
        for endpoint in ("", "http://proxy.example.test:3128"):
            with self.assertRaises(ceph_native.Refusal):
                ceph_native.package_proxy_material(dict(repositoryProxy=endpoint, repositoryProxyCredentialsRef="auth"))
        with self.assertRaises(ceph_native.Refusal):
            sources.RepositoryHTTPS("https://proxy.example.test:3128", ssl.create_default_context(),
                                    {"packageProxyAuth": "invalid\nheader"})

    def test_connect(self):
        with tempfile.TemporaryDirectory() as directory:
            proxy, proxy_ca = certificate(Path(directory), "proxy.test")
            origin, origin_ca = certificate(Path(directory), "repo.test")

        def serve_origin(sock):
            with origin.wrap_socket(sock, server_side=True) as conn:
                data = headers(conn)
                self.assertTrue(data.startswith(b"GET /packages HTTP/1.1"))
                self.assertNotIn(b"Authorization", data)
                self.assertNotIn(b"Zml4dHVyZTpwdw==", data)
                conn.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 65536\r\nConnection: close\r\n\r\n" + b"x" * 65536)

        def serve_proxy(listener, pool):
            raw, _ = listener.accept()
            raw.settimeout(5)
            try:
                with proxy.wrap_socket(raw, server_side=True) as conn:
                    data = headers(conn)
                    self.assertTrue(data.startswith(b"CONNECT repo.test:443 HTTP/1.1"))
                    if b"Proxy-Authorization: Basic Zml4dHVyZTpwdw==\r\n" not in data:
                        conn.sendall(b"HTTP/1.1 407 echo-private-value\r\n\r\n")
                        return
                    conn.sendall(b"HTTP/1.1 200 OK\r\n\r\n")
                    upstream, endpoint = socket.socketpair()
                    endpoint.settimeout(5)
                    server = pool.submit(serve_origin, endpoint)
                    with upstream:
                        while True:
                            ready, _, _ = select.select([conn, upstream], [], [], 5)
                            if not ready:
                                raise TimeoutError()
                            source = ready[0]
                            chunk = source.recv(32768)
                            if not chunk:
                                break
                            (conn if source is upstream else upstream).sendall(chunk)
                    server.result(timeout=5)
            except ssl.SSLError:
                return

        for scenario in ("good", "wrong-auth", "wrong-proxy-ca", "wrong-origin-ca"):
            with self.subTest(scenario=scenario), socket.socket() as listener, ThreadPoolExecutor(max_workers=2) as pool:
                listener.bind(("127.0.0.1", 0))
                listener.settimeout(5)
                listener.listen(1)
                worker = pool.submit(serve_proxy, listener, pool)
                endpoint = "https://127.0.0.1:" + str(listener.getsockname()[1])
                private = {"packageProxyCA": origin_ca if scenario == "wrong-proxy-ca" else proxy_ca,
                           "packageProxyAuth": "YmFk" if scenario == "wrong-auth" else "Zml4dHVyZTpwdw=="}
                trust = ssl.create_default_context(cadata=proxy_ca if scenario == "wrong-origin-ca" else origin_ca)
                route = sources.RepositoryHTTPS(endpoint, trust, private)
                client = urllib.request.build_opener(urllib.request.ProxyHandler({}), route)
                if scenario == "good":
                    with client.open("https://repo.test/packages", timeout=5) as response:
                        self.assertEqual(response.read(), b"x" * 65536)
                else:
                    with self.assertRaises(urllib.error.URLError) as result:
                        client.open("https://repo.test/packages", timeout=5)
                    self.assertNotIn("echo-private-value", str(result.exception))
                worker.result(timeout=6)


if __name__ == "__main__":
    unittest.main()
