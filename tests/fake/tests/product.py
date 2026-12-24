"""The fake product: stores over HTTP, and one machine that keeps files.

It prints one line when it is ready (HARNESS-9), and ends with its standard input."""
import base64
import http.server
import json
import pathlib
import socketserver
import sys
import tempfile
import threading
import uuid

STORES, FILES = {}, {}
LOGIN = "Basic " + base64.b64encode(b"admin:synthetic-password").decode()
KEY, HOST_KEY = uuid.uuid4().hex, uuid.uuid4().hex


class Product(http.server.BaseHTTPRequestHandler):
    """`/stores/<name>`, `/stores/<name>/<volume>` to remove one volume, and `/stores/<name>/keys/<id>` for a key pair.

    The caller names a key pair, and the product makes its secret, again for a name that exists."""

    def answer(self):
        name, _, volume = self.path.removeprefix("/stores/").partition("/")
        key = volume.removeprefix("keys/") if volume.startswith("keys/") else ""
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or "{}")
        if self.headers.get("Authorization") != LOGIN:
            return self.reply(401, {})
        if key and name in STORES:
            STORES[name]["keys"].pop(key, None)
            if self.command == "PUT":
                STORES[name]["keys"][key] = uuid.uuid4().hex
        elif self.command == "PUT":
            store = STORES.setdefault(name, {**body, "uuid": str(uuid.uuid4()), "volumes": {}, "keys": {}})
            store["sizeGiB"] = body["sizeGiB"]
            store["volumes"] = {**{v: str(uuid.uuid4()) for v in body["volumes"]}, **store["volumes"]}  # it removes none
        store = STORES.get(name)
        if self.command == "DELETE" and store and not key:
            store["volumes"].pop(volume, None) if volume else STORES.pop(name)
        return self.reply(200 if store else 404, store or {})

    do_GET = do_PUT = do_DELETE = answer

    def reply(self, status, document):
        data = json.dumps(document).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_):
        pass


class Machine(socketserver.StreamRequestHandler):
    """It shows its host key, then obeys whoever has the lent key: one order per line."""

    def handle(self):
        self.wfile.write(f"{HOST_KEY}\n".encode())
        if self.rfile.readline().decode().strip() != KEY:
            return
        for line in self.rfile:
            order = json.loads(line)
            old = FILES.get(order["path"])
            if order["do"] == "write":
                FILES[order["path"]] = order["text"]
            if order["do"] == "remove":
                FILES.pop(order["path"], None)
            self.wfile.write((json.dumps({"text": old}) + "\n").encode())


with tempfile.TemporaryDirectory() as folder:
    for name_, text in (("key", KEY), ("known_hosts", HOST_KEY)):
        (pathlib.Path(folder) / name_).write_text(text + "\n")
    store_, machine = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Product), socketserver.ThreadingTCPServer(("127.0.0.1", 0), Machine)
    store_.daemon_threads = machine.daemon_threads = True
    for server in (store_, machine):
        threading.Thread(target=server.serve_forever, daemon=True).start()
    host = {"name": "clock-01", "address": "127.0.0.1", "port": machine.server_address[1], "user": "core", "privateKey": f"{folder}/key", "knownHosts": f"{folder}/known_hosts"}
    print(json.dumps({"url": f"http://127.0.0.1:{store_.server_port}", "machines": {"host": [host]}}), flush=True)
    sys.stdin.read()
