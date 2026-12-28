"""A plain Git server over HTTPS with two logins: one reads, one also writes. `git http-backend` does the work.

It has the projects of examples/single-node-openshift, empty at first, in `git/` of the lab.
"""

import base64
import os
import ssl
import subprocess
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import authority
from place import GIT, GIT_READER, GIT_WRITER, HOME, PROJECTS

FOLDER = HOME / "git"
BACKEND = os.path.join(subprocess.check_output(["git", "--exec-path"], text=True).strip(), "git-http-backend")


def login(words):
    return "Basic " + base64.b64encode(":".join(words).encode()).decode()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def content(self):
        """The body. Git sends a large one in parts, and without a length."""
        if self.headers.get("Transfer-Encoding", "").lower() != "chunked":
            return self.rfile.read(int(self.headers.get("Content-Length", 0)))
        parts = []
        while size := int(self.rfile.readline().split(b";")[0], 16):
            parts.append(self.rfile.read(size))
            self.rfile.readline()
        self.rfile.readline()
        return b"".join(parts)

    def answer(self):
        body, given = self.content(), self.headers.get("Authorization")
        path, _, query = self.path.partition("?")
        if given not in (login(GIT_READER), login(GIT_WRITER)):
            return self.send(401, {"WWW-Authenticate": 'Basic realm="lab"'}, b"Log in.\n")
        if "git-receive-pack" in self.path and given != login(GIT_WRITER):
            return self.send(403, {}, b"This login only reads.\n")
        found = subprocess.run([BACKEND], input=body, capture_output=True, env={
            "PATH": os.environ["PATH"], "GIT_PROJECT_ROOT": str(FOLDER), "GIT_HTTP_EXPORT_ALL": "1",
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "REMOTE_USER": "lab",
            "REQUEST_METHOD": self.command, "PATH_INFO": path, "QUERY_STRING": query,
            "CONTENT_TYPE": self.headers.get("Content-Type", ""), "CONTENT_LENGTH": str(len(body)),
            "HTTP_CONTENT_ENCODING": self.headers.get("Content-Encoding", ""),
            "GIT_PROTOCOL": self.headers.get("Git-Protocol", "")})
        head, _, rest = found.stdout.partition(b"\r\n\r\n")
        headers = dict(line.split(": ", 1) for line in head.decode().splitlines())
        self.send(int(headers.pop("Status", "200").split()[0]), headers, rest)

    do_GET = do_POST = answer

    def send(self, status, headers, body):
        self.send_response(status)
        for name, text in {**headers, "Content-Length": len(body)}.items():
            self.send_header(name, str(text))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, text, *words):
        print(time.strftime("%H:%M:%S"), self.client_address[0], text % words, flush=True)


def main():
    for name in PROJECTS:
        project = FOLDER / (name + ".git")
        if not project.exists():
            subprocess.run(["git", "init", "--quiet", "--bare", "--initial-branch=main", str(project)], check=True)
            subprocess.run(["git", "-C", str(project), "config", "receive.denyNonFastForwards", "true"], check=True)
    trust = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    certificate = authority.server("git", "git")
    trust.load_cert_chain(certificate[1], certificate[0])
    server = ThreadingHTTPServer((GIT, 443), Handler)
    # The handshake belongs to the thread of the connection, so that a silent client holds up nobody.
    server.socket = trust.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    server.serve_forever()


if __name__ == "__main__":
    main()
