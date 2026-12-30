"""What others run: the servers for names and time, the directory, the sign-on, and the proxy with the internet behind it."""

import base64
import http.server
import ipaddress
import json
import pathlib
import re
import socket
import socketserver
import struct
import threading
import time

import box
from inputs import PASSWORD

SITES = {}  # by host name, `answer(handler, method, path, body)` of a server in the internet


def udp(address, port, answer):
    """A server for one packet at a time."""
    box.address("add", address)
    server = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    server.bind((address, port))

    def serve():
        while True:
            question, sender = server.recvfrom(4096)
            server.sendto(answer(question), sender)
    threading.Thread(target=serve, daemon=True).start()


def names(world):
    """A name server: `*.` in `world.names` counts for every name below."""
    def answer(question):
        labels, at = [], 12
        while question[at]:
            labels.append(question[at + 1:at + 1 + question[at]].decode().lower())
            at += 1 + question[at]
        end, kind = at + 5, struct.unpack(">H", question[at + 1:at + 3])[0]
        name = ".".join(labels)
        address = world.names.get(name) or world.names.get("*." + ".".join(labels[1:]))
        if not address and name.endswith("in-addr.arpa"):
            pass  # `ssh` and others like to know the name of an address
        elif not address:
            world.unknown.add(name)
        found = b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x05\x00\x04" + ipaddress.ip_address(address).packed if address and kind == 1 else b""
        flags = 0x8580 if address else 0x8583  # 3: there is no such name
        return question[:2] + struct.pack(">HHHHH", flags, 1, 1 if found else 0, 0, 0) + question[12:end] + found
    return answer


def clock(question):
    """The time, in the form of NTP."""
    now = struct.pack(">II", int(time.time()) + 2208988800, 0)
    return bytes([4 << 3 | 4, 2, 6, 0xec]) + bytes(8) + b"TEST" + now + question[40:48] + now + now


class Proxy(socketserver.ThreadingTCPServer):
    """The only way to the internet. It takes no login."""

    allow_reuse_address = daemon_threads = True

    def __init__(self, world, address, port):
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_CONNECT(self):
                name = self.path.partition(":")[0]
                if name not in SITES:
                    world.wrong("somebody wants `%s` in the internet" % self.path)
                    return self.send_error(502)
                with socket.create_connection((world.internet, 443)) as server:
                    self.send_response(200)
                    self.end_headers()
                    threading.Thread(target=self.copy, args=(self.connection, server), daemon=True).start()
                    self.copy(server, self.connection)
                self.close_connection = True

            def do_GET(self):
                self.send_error(400)

            @staticmethod
            def copy(one, other):
                try:
                    for data in iter(lambda: one.recv(65536), b""):
                        other.sendall(data)
                    other.shutdown(socket.SHUT_WR)
                except OSError:
                    pass

            def log_message(self, *_):
                pass
        super().__init__((address, port), Handler)
        threading.Thread(target=self.serve_forever, daemon=True).start()


def registry(handler, method, path, body):
    """The part that says whether a login is good. Podman and the clusters pull from no real registry here."""
    login = "Basic " + base64.b64encode(("cp:" + PASSWORD).encode()).decode()
    if path != "/v2/":
        return 404, {}, b""
    return (200, {}, b"{}") if handler.headers.get("Authorization") == login else (401, {"WWW-Authenticate": 'Basic realm="registry"'}, b"")


def internet(world):
    """One server for all names. Each call to `site` adds one before the first request."""
    def answer(handler, method, path, body):
        return SITES[handler.headers["Host"].partition(":")[0]](handler, method, path, body)
    world.internet = world.outside("the-internet")
    world.listen(world.internet, 443, answer, *world.certificate("internet", *sorted(SITES)))


def furnish(world, inputs):
    """Each service that the input only names."""
    for place in box.TRUST:
        pathlib.Path("/etc", place).write_text(world.trust("internet"))
    pathlib.Path("/etc/nsswitch.conf").write_text("passwd: files\ngroup: files\nhosts: files dns\n")
    servers = [spec["address"] for _, spec in inputs.all("DNSServer")]
    pathlib.Path("/etc/resolv.conf").write_text("".join("nameserver %s\n" % server for server in servers))
    for server in servers:
        udp(server, 53, names(world))
    for _, spec in inputs.all("NTPServer"):
        udp(spec["address"], 123, clock)
    for _, spec in inputs.all("LDAPServer"):
        for url in spec["urls"]:
            host, port = re.fullmatch(r"ldaps://([^:/]+)(?::(\d+))?", url).groups()
            world.listen(world.outside(host), int(port or 636), lambda *_: None, *world.certificate(spec["trustBundleRef"], host))
    for _, spec in inputs.all("OIDCProvider"):
        host, _, path = spec["issuerURL"].removeprefix("https://").partition("/")
        document = json.dumps({"issuer": spec["issuerURL"], "authorization_endpoint": spec["issuerURL"] + "/protocol/openid-connect/auth"}).encode()
        world.listen(world.outside(host), 443, lambda _, method, asked, __, path=path, document=document: (
            (200, {"Content-Type": "application/json"}, document) if asked == "/%s/.well-known/openid-configuration" % path else (404, {}, b"")),
            *world.certificate("internet", host))
    for _, spec in inputs.all("Registry"):
        SITES[spec["url"].removeprefix("https://")] = registry
    for _, spec in inputs.all("Proxy"):
        host, port = spec["httpsProxy"].removeprefix("http://").split(":")
        Proxy(world, world.outside(host), int(port))
    internet(world)
