"""GitLab with a real Git behind it, the database and Redis that it needs, and Argo CD, which reads from there."""

import base64
import hashlib
import pathlib
import re
import socketserver
import ssl
import subprocess
import threading
import time
import urllib.parse

import yaml

import storage
from cluster import argocd, behind, decoded, rule
from products import ARGO, mount
from world import End, ceph, fake

gitlab = fake("extensions/gitlab", "fake_gitlab")
BACKEND = pathlib.Path(subprocess.run(["git", "--exec-path"], capture_output=True, text=True, check=True).stdout.strip(), "git-http-backend")
GITALY = "repo-data-gitlab-gitaly-0"  # the volume with the repositories
QUIET = {"PATH": "/usr/bin", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_TERMINAL_PROMPT": "0"}
argocd.SPACE = ARGO


def git(*words, **more):
    return subprocess.run(["git", *map(str, words)], env=QUIET, capture_output=True, **more)


# --- GitLab ----------------------------------------------------------------------------------------------------------------------------

class GitLab(gitlab.GitLab):
    """What the tests of the extension know of it, and for each project a repository of the real Git."""

    def __init__(self, folder):
        super().__init__(None, None)
        self.server.stop()
        self.folder = folder

    def answer(self, handler, method, path, body):
        name, cut, _ = path.lstrip("/").partition(".git/")
        if not cut:
            return super().answer(handler, method, path, body)
        project = next((one for one in self.projects if one["path_with_namespace"] == name), None)
        given = base64.b64decode((handler.headers.get("Authorization") or "").partition(" ")[2]).decode()
        if not project or not self.may(project, given, "git-receive-pack" in path):
            return 401, {"WWW-Authenticate": 'Basic realm="GitLab"'}, b"HTTP Basic: Access denied.\n"
        place, (path, _, query) = self.folder / (name + ".git"), path.partition("?")
        if not place.exists():
            git("init", "--bare", "--initial-branch=main", place, check=True)
        for setting in ("denyNonFastForwards", "denyDeletes"):
            git("-C", place, "config", "receive." + setting, "true", check=True)
        found = subprocess.run([BACKEND], input=body, capture_output=True, env={
            **QUIET, "GIT_PROJECT_ROOT": str(self.folder), "GIT_HTTP_EXPORT_ALL": "1", "REMOTE_USER": "git", "REQUEST_METHOD": method, "PATH_INFO": path,
            "QUERY_STRING": query, "CONTENT_TYPE": handler.headers.get("Content-Type", ""), "CONTENT_LENGTH": str(len(body)),
            "HTTP_CONTENT_ENCODING": handler.headers.get("Content-Encoding", ""), "GIT_PROTOCOL": handler.headers.get("Git-Protocol", "")})
        head, _, rest = found.stdout.partition(b"\r\n\r\n")
        headers = dict(line.split(": ", 1) for line in head.decode().splitlines())
        return int(headers.pop("Status", "200").split()[0]), headers, rest

    def may(self, project, given, writes):
        """A deploy token reads one project. The token of its owner writes too, with any name of a user."""
        if any(given == "%s:%s" % (one["username"], one["token"]) and not one["revoked"] for one in project["deploy_tokens"]):
            return not writes
        return any(one["token"] == given.partition(":")[2] and "write_repository" in one["scopes"] for one in self.active(project["owner"]))


def named(node):
    """Each Secret that the values of the chart name, with its keys."""
    if isinstance(node, list):
        for one in node:
            yield from named(one)
    elif isinstance(node, dict):
        if "secret" in node or "secretName" in node:
            yield node.get("secret") or node["secretName"], [value for name, value in node.items() if name not in ("secret", "secretName", "enabled")]
        for one in node.values():
            yield from named(one)


def service(here, host):
    """The volume of the workload behind a name in the cluster, when it runs."""
    name, space = host.split(".")[:2]
    one = here.find("apps/v1", "StatefulSet", name, space)
    return mount(here, "data-%s-0" % name, space)[0] if one and one.get("status", {}).get("readyReplicas") else None


def trouble(here, chart, space):
    """Why GitLab does not start with these values, or nothing."""
    found = {}
    for name, keys in named(chart):
        found[name] = here.find("v1", "Secret", name, space)
        lost = [key for key in keys if found[name] and key not in found[name]["data"]]
        if not found[name] or lost:
            return 'secret "%s" %s' % (name, "has no key %s" % lost[0] if lost else "not found")
    psql, redis, store = chart["global"]["psql"], chart["global"]["redis"], chart["global"]["appConfig"]
    login, trust = found[psql["password"]["secret"]], found[psql["ssl"]["secret"]]
    data = service(here, psql["host"])
    if not data or not data.content or not data.content.takes(*(decoded(login, part) for part in ("password", "client.crt"))):
        return "PG::ConnectionBad: connection to server at %s failed" % psql["host"]
    if decoded(trust, "ca.crt") != data.content.trust:
        return "PG::ConnectionBad: SSL error: certificate verify failed"
    if not service(here, redis["host"]) or decoded(found[redis["auth"]["secret"]], "password") != here.redis.password:
        return "RedisClient::AuthenticationError: WRONGPASS invalid username-password pair"
    given = yaml.safe_load(decoded(found[store["object_store"]["connection"]["secret"]], "connection"))
    for name in [one["bucket"] for one in store["object_store"].values() if isinstance(one, dict) and "bucket" in one] + [store["backups"]["bucket"]]:
        held, why = storage.reach(here.world, urllib.parse.urlsplit(given["endpoint"]).hostname, decoded(found["gitlab-trust"], "ca.crt"), name,
                                  given["aws_access_key_id"], given["aws_secret_access_key"])
        if not held:
            return "Excon::Error: %s: %s" % (name, why)
    return ""


@rule("GitLab.apps.gitlab.com")
def instance(here, one):
    """Its operator is no part of a catalog, but a Deployment of its own. What GitLab knows is on its volume."""
    space, chart = one["metadata"]["namespace"], one["spec"]["chart"]["values"]
    operator, ran = here.find("apps/v1", "Deployment", "gitlab-controller-manager", space), one.get("status", {}).get("phase") == "Running"
    if not operator or not operator.get("status", {}).get("readyReplicas"):
        if ran:
            here.world.say("GitLab of %s stops: its operator is gone (%s)" % (here.name, operator and operator.get("status")))
        return
    here.have("v1", "PersistentVolumeClaim", GITALY, space, spec={
        "storageClassName": chart["gitlab"]["gitaly"]["persistence"]["storageClass"], "resources": {"requests": {"storage": "50Gi"}}})
    volume, why = mount(here, GITALY, space)
    why = "it starts" if here.age(one) < 5 else why or trouble(here, chart, space)
    if why:
        if ran:
            here.world.say("GitLab of %s stops: %s" % (here.name, why))
        return here.tell(one, "Available=False: " + why, phase="Preparing", version=one["spec"]["chart"]["version"])
    known = volume.content = volume.content or GitLab(volume.folder)
    here.have("v1", "Pod", "gitlab-toolbox-7f9c", space, labels={"app": "toolbox"}, status={"containerStatuses": [{"name": "toolbox", "ready": True}]})
    here.programs[space, "gitlab-toolbox"] = lambda command, text: toolbox(known, command, text)
    here.site(chart["global"]["hosts"]["gitlab"]["name"], known.answer, *here.pair_of(here.find("v1", "Secret", "gitlab-tls", space)))
    here.tell(one, "Available", phase="Running", version=one["spec"]["chart"]["version"])


@rule("Pod")
def alone(here, one):
    """The pod of the Toolbox goes with its GitLab."""
    if one["metadata"].get("labels", {}).get("app") == "toolbox" and not here.every("apps.gitlab.com/v1beta1", "GitLab"):
        here.drop(one)


def toolbox(known, command, text):
    done = known.client(["oc", "", "", "exec", "-i", "-n", "gitlab-system", "toolbox-1", "-c", "toolbox", "--", *command], text)
    if done.code:
        raise End(done.code, err=done.err)
    return done.out


# --- The database and Redis --------------------------------------------------------------------------------------------------------------

class Database:
    """What the first start wrote into the volume. A later one changes no password."""

    def __init__(self, password, trust):
        self.password, self.trust = password, trust

    def takes(self, password, certificate):
        """`clientcert=verify-full` in its rules: also the name in the certificate counts."""
        said = subprocess.run(["openssl", "x509", "-noout", "-subject", "-nameopt", "multiline"], input=certificate, capture_output=True, text=True).stdout
        return password == self.password and re.search(r"commonName\s+= gitlab$", said, re.M) and self.signed(certificate)

    def signed(self, certificate):
        command = 'openssl verify -no-CAfile -no-CApath -partial_chain -trusted <(printf %s "$1") <(printf %s "$2")'
        return not subprocess.run(["bash", "-c", command, "verify", self.trust, certificate], capture_output=True).returncode


class Redis(socketserver.ThreadingTCPServer):
    """Redis with TLS and a password, at a port that `oc port-forward` tells."""

    daemon_threads = allow_reuse_address = True

    def __init__(self, password, pair):
        self.password, outer = password, self

        class Handler(socketserver.StreamRequestHandler):
            def handle(self):
                known = False
                for line in iter(self.rfile.readline, b""):
                    words = []
                    for _ in range(int(line[1:])):
                        words.append(self.rfile.read(int(self.rfile.readline()[1:]) + 2)[:-2].decode())
                    if words[0] == "AUTH":
                        known = words[1:] == [outer.password]
                        self.wfile.write(b"+OK\r\n" if known else b"-WRONGPASS invalid username-password pair or user is disabled.\r\n")
                    else:
                        self.wfile.write(b"+PONG\r\n" if known else b"-NOAUTH Authentication required.\r\n")
        super().__init__(("127.0.0.1", 0), Handler)
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(pair[1], pair[0])
        self.socket = context.wrap_socket(self.socket, server_side=True, do_handshake_on_connect=False)
        threading.Thread(target=self.serve_forever, daemon=True).start()


@rule("StatefulSet.apps")
def data_service(here, one):
    """PostgreSQL and Redis of GitLab, by the names of the Secrets in their pods."""
    space, name = one["metadata"]["namespace"], one["metadata"]["name"]
    if name not in ("postgres", "redis") or not one.get("status", {}).get("readyReplicas"):
        return
    volumes = one["spec"]["template"]["spec"]["volumes"]
    held = {each["name"]: here.find("v1", "Secret", each["secret"]["secretName"], space) for each in volumes if "secret" in each}
    if name == "redis" and not here.redis:
        here.redis = Redis(decoded(held["login"], "password"), here.pair_of(held["tls"]))
    if name == "postgres":
        login = next(each["valueFrom"]["secretKeyRef"] for each in one["spec"]["template"]["spec"]["containers"][0]["env"] if each["name"] == "GITLAB_PASSWORD")
        volume, _ = mount(here, "data-postgres-0", space)
        if volume:
            volume.content = volume.content or Database(decoded(here.find("v1", "Secret", login["name"], space), login["key"]), decoded(held["trust"], "ca.crt"))
            here.programs[space, "statefulset/postgres"] = lambda command, text: query(volume.content, text)


def query(database, text):
    """The client in the pod, with the password and the certificate on its standard input."""
    password, certificate, _ = (base64.b64decode(line).decode() for line in text.splitlines())
    if not database.takes(password, certificate):
        return 'psql: error: connection to server failed: FATAL:  password authentication failed for user "gitlab"\n'
    return "plpgsql\namcheck\nbtree_gist\npg_trgm\ncomplete\n"


def forward(world, *words):
    """The port at which `oc port-forward` leads to Redis."""
    here = behind(world, words)
    if "service/redis" not in words or not here.redis:
        raise End(1, err='Error from server (NotFound): services "%s" not found' % words[-2])
    return "%d\n" % here.redis.server_address[1]


ceph.PROGRAMS["oc-port-forward"] = forward


# --- Argo CD -----------------------------------------------------------------------------------------------------------------------------

LOOK, POLL = 5, 30  # seconds between two looks at all applications, and at a branch
PENDING = {"Deployment": "readyReplicas", "StatefulSet": "readyReplicas", "Subscription": "installedCSV"}  # what these kinds have when they are healthy


class Argo(argocd.Argo):
    """It reads over HTTPS with the logins and authorities of its cluster, and the real Kustomize and Helm render."""

    def __init__(self, cluster):
        super().__init__(cluster)
        self.seen, self.rendered, self.last = {}, {}, 0

    def look(self, one):
        self.now = one["metadata"]["name"], one["spec"]["destination"].get("namespace", "default")
        self.health[self.now[0]] = "Healthy"
        return super().look(one)

    def compare(self, one, target):
        found, live = super().compare(one, target), self.cluster.objects.get(self.cluster.path(target))
        if live is None or live["kind"] in PENDING and not live.get("status", {}).get(PENDING[live["kind"]]) and live["spec"].get("replicas") != 0:
            self.health[one["metadata"]["name"]] = "Progressing"
        return found

    def render(self, spec, known=None):
        source, here = spec["source"], self.cluster
        project = here.find(argocd.API, "AppProject", spec["project"], ARGO)
        if not project or source["repoURL"] not in project["spec"]["sourceRepos"]:
            raise ValueError("application repo %s is not permitted in project '%s'" % (source["repoURL"], spec["project"]))
        branches, commit = self.branches(source["repoURL"], not known), source["targetRevision"]
        commit = branches.get(commit, commit)
        key = commit, source["path"], self.now
        if key not in self.rendered:
            self.rendered[key] = self.build(source["repoURL"], commit, source["path"], "directory" in source)
        return commit, self.rendered[key]

    def store(self, url):
        return self.cluster.folder / "argo" / hashlib.sha256(url.encode()).hexdigest()[:12]

    def branches(self, url, fresh):
        """The branches of a repository, with their commits. It asks the server when somebody wants it, and from time to time."""
        when, found = self.seen.get(url, (0, {}))
        if time.monotonic() - when < (1 if fresh else POLL):
            return found
        here, host, store = self.cluster, urllib.parse.urlsplit(url).hostname, self.store(url)
        logins = [{part: decoded(one, part) for part in one["data"]} for one in here.every("v1", "Secret", ARGO)
                  if (one["metadata"].get("labels") or {}).get("argocd.argoproj.io/secret-type") == "repository"]
        login = next((one for one in logins if one.get("url") == url and one.get("type") == "git"), {"username": "", "password": ""})
        trust, words = here.find("v1", "ConfigMap", "argocd-tls-certs-cm", ARGO).get("data", {}).get(host), []
        if trust:
            here.folder.joinpath("argo.crt").write_text(trust)
            words = ["-c", "http.sslCAInfo=%s" % (here.folder / "argo.crt")]
        if not store.exists():
            git("init", "--bare", store, check=True)
        words += ["-c", "http.extraHeader=Authorization: Basic " + base64.b64encode(("%(username)s:%(password)s" % login).encode()).decode()]
        done = git("-C", store, *words, "fetch", "--quiet", "--prune", url, "+refs/heads/*:refs/heads/*")
        if done.returncode:
            raise ValueError("Failed to load target state: failed to list refs: " + done.stderr.decode().strip())
        said = git("-C", store, "for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads", check=True).stdout.decode()
        self.seen[url] = time.monotonic(), dict(line.split() for line in said.splitlines())
        return self.seen[url][1]

    def build(self, url, commit, path, plain):
        """The objects of a folder at a commit."""
        tree = self.store(url).with_name(commit)
        if not tree.exists():
            tree.mkdir()
            if git("-C", self.store(url), "--work-tree", tree, "checkout", "--quiet", "--force", commit, "--", ".").returncode:
                tree.rmdir()
                raise ValueError("unable to resolve '%s' to a commit SHA" % commit)
        place = tree / path
        if not place.is_dir():
            raise ValueError("%s: app path does not exist" % path)
        if (place / "Chart.yaml").exists() and not plain:
            self.tool("helm", "dependency", "build", place)
            text = self.tool("helm", "template", self.now[0], place, "--namespace", self.now[1], "--include-crds")
        elif (place / "kustomization.yaml").exists() and not plain:
            text = self.tool("kustomize", "build", place)
        else:
            text = "\n---\n".join(file.read_text() for file in sorted(place.glob("*.yaml")))
        return [one for one in yaml.safe_load_all(text) if one]

    @staticmethod
    def tool(*words):
        done = subprocess.run(words, capture_output=True, text=True, env={"PATH": "/usr/bin", "HOME": "/root"})
        if done.returncode:
            raise ValueError("Failed to load target state: `%s %s` failed: %s" % (*words[:2], done.stderr.strip()))
        return done.stdout


@rule("ArgoCD.argoproj.io", "openshift-gitops-operator")
def engine(here, one):
    """It works by itself, also when nobody asks it."""
    if not isinstance(here.argo, Argo):
        here.argo, here.rights = Argo(here), lambda _: administrator(here, here.reviews[-1]["user"])
        versions = {"argocd": "argocd: v3.1.9+fixture\n", "kustomize": "v5.7.1\n"}
        here.programs[ARGO, "deployment/%s-repo-server" % one["metadata"]["name"]] = lambda command, _: versions[command[0]]
    controller = here.find("apps/v1", "StatefulSet", one["metadata"]["name"] + "-application-controller", ARGO)
    here.argo.stopped = not controller or not controller.get("status", {}).get("readyReplicas")
    if time.monotonic() - here.argo.last > LOOK:
        here.argo.work()
        here.argo.last = time.monotonic()


def administrator(here, user):
    """Whether somebody made this service account an administrator of the cluster."""
    return any(one["roleRef"]["name"] == "cluster-admin" and any(
        "system:serviceaccount:%s:%s" % (each.get("namespace"), each["name"]) == user for each in one.get("subjects", []))
        for one in here.every("rbac.authorization.k8s.io/v1", "ClusterRoleBinding"))
