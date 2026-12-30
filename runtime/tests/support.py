"""What the tests of this folder share."""

import base64
import contextlib
import http.server
import os
import pathlib
import secrets
import socket
import socketserver
import ssl
import subprocess
import sys
import threading
import time

HERE = pathlib.Path(__file__).resolve().parent
RUNTIME = HERE.parent
sys.path[:0] = [str(RUNTIME), str(HERE / "modules")]


def long():
    """A time for `sleep` that no other run on this computer uses. So a test finds, and ends, only its own processes. When
    the test itself is killed, they end alone after some minutes."""
    return "%d.%d" % (180 + secrets.randbelow(120), 1 + secrets.randbelow(10 ** 12))


def running(argument):
    """The processes that have exactly this argument. It asks `/proc` itself, not the code under test."""
    found = []
    for name in os.listdir("/proc"):
        if name.isdigit() and int(name) != os.getpid():
            with contextlib.suppress(OSError):
                state = pathlib.Path("/proc", name, "stat").read_text().rpartition(")")[2].split()[0]
                if state != "Z" and argument.encode() in pathlib.Path("/proc", name, "cmdline").read_bytes().split(b"\0"):
                    found.append(int(name))
    return found


def gone(argument, seconds=5):
    """Whether no such process runs, or stops to run within some seconds."""
    end = time.monotonic() + seconds
    while running(argument):
        if time.monotonic() > end:
            return False
        time.sleep(0.05)
    return True


def certificate(folder, name="localhost", *signer):
    """A key and a certificate, made by `openssl`. It signs itself, or `signer` does: `-CA`, a file, `-CAkey`, a file."""
    key, cert = os.path.join(folder, name + ".key"), os.path.join(folder, name + ".crt")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-keyout", key,
                    "-out", cert, "-days", "2", "-subj", "/CN=" + name, "-addext", "subjectAltName=DNS:%s" % name, *signer],
                   check=True, capture_output=True)
    return key, cert


class Proxy(socketserver.ThreadingTCPServer):
    """A proxy on this host that asks for a login. It brings each connection to one port here, and `hosts` has who was wanted."""

    daemon_threads = True

    def __init__(self, login, port):
        self.hosts, outer = [], self

        class Handler(socketserver.StreamRequestHandler):
            def handle(self):
                host, given = self.rfile.readline().decode().split()[1], ""
                for line in iter(self.rfile.readline, b"\r\n"):
                    name, _, value = line.decode().strip().partition(": ")
                    given = base64.b64decode(value.partition(" ")[2]).decode() if name.lower() == "proxy-authorization" else given
                if given != login:
                    self.wfile.write(b"HTTP/1.1 407 Login\r\nProxy-Authenticate: Basic realm=\"x\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                    return
                outer.hosts.append(host)
                with socket.create_connection(("localhost", port)) as server:
                    self.wfile.write(b"HTTP/1.1 200 Connected\r\n\r\n")
                    threading.Thread(target=self.copy, args=(self.connection, server), daemon=True).start()
                    self.copy(server, self.connection)

            @staticmethod
            def copy(one, other):
                with contextlib.suppress(OSError):
                    for data in iter(lambda: one.recv(65536), b""):
                        other.sendall(data)
                    other.shutdown(socket.SHUT_WR)

        super().__init__(("localhost", 0), Handler)
        threading.Thread(target=self.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def stop(self):
        self.shutdown()
        self.server_close()


class Server(http.server.ThreadingHTTPServer):
    """An HTTPS server on this host, or one for HTTP when `key` is `None`. `answer(handler, method, path, body)` gives
    `(status, headers, body)`."""

    daemon_threads = True

    def __init__(self, answer, key, cert):
        self.requests = []
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"
            disable_nagle_algorithm = True  # else each answer waits 40 ms

            def _any(self):
                body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
                if self.headers.get("Transfer-Encoding") == "chunked":
                    while True:
                        size = int(self.rfile.readline(), 16)
                        body += self.rfile.read(size)
                        self.rfile.readline()
                        if not size:
                            break
                outer.requests.append((self.command, self.path, dict(self.headers), body))
                found = answer(self, self.command, self.path, body)
                if found is None:
                    self.close_connection = True
                    return
                status, headers, content = found
                self.send_response(status)
                for field, value in headers.items():
                    self.send_header(field, value)
                if "Content-Length" not in headers:
                    self.send_header("Content-Length", str(len(content)))
                self.end_headers()
                self.wfile.write(content)

            do_HEAD = do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = _any

            def log_message(self, *_):
                pass

        super().__init__(("localhost", 0), Handler)
        if key:
            context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            context.load_cert_chain(cert, key)
            # The handshake belongs to the thread of the request, so that a bad one does not stop the server.
            self.socket = context.wrap_socket(self.socket, server_side=True, do_handshake_on_connect=False)
        self.name = "localhost:%d" % self.server_port
        self.url = ("https://" if key else "http://") + self.name
        self.thread = threading.Thread(target=self.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
        self.thread.start()

    def handle_error(self, *_):
        pass

    def stop(self):
        self.shutdown()
        self.server_close()
