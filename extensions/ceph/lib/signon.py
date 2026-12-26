"""The sign-on to the dashboard and to Grafana through an identity provider (CEPH-50, CEPH-51, CEPH-170, CEPH-173)."""

import glob
import json
import os
import re
import urllib.parse

from bootwright import run
from bootwright.call import Failure
from bootwright.http import Client
from bootwright.network import spec
from lib import disks, layout, member, shell
from lib.waiting import wait_for

TEMPLATE = "services/mgmt-gateway/external_server.conf"
FOLDER = "/usr/share/ceph/mgr/cephadm/templates/"
# The dashboard never checks the signature of a token, and takes the name and the roles from it. It believes its own
# cookie more than the header of the gateway. And the role of Grafana is a header that the browser itself can send.
TOKEN = "        proxy_set_header X-Access-Token $token;\n"
COOKIE = '        proxy_set_header Cookie "";\n'
ROLE = "        proxy_set_header X-WEBAUTH-ROLE $http_x_auth_request_role;\n"
VIEWER = '        proxy_set_header X-WEBAUTH-ROLE "Viewer";\n'
# The web page shows its token here in the body, to learn who its user is. So the gateway writes this body itself.
ROOT = "    location / {\n"
CHECK = """\
    location ~ ^/api/auth/check {
        proxy_pass {{ dashboard_scheme }}://dashboard_servers;
        proxy_next_upstream error timeout invalid_header http_500 http_502 http_503 http_504;
        {% if enable_oauth2_proxy %}
        auth_request /oauth2/auth;
        error_page 401 = /oauth2/sign_in;
        auth_request_set $auth_cookie $upstream_http_set_cookie;
        add_header Set-Cookie $auth_cookie;
        auth_request_set $token $upstream_http_x_auth_request_access_token;
        proxy_set_header X-Access-Token $token;
        proxy_set_header Cookie "";
        proxy_set_header Content-Type "application/json";
        proxy_set_body '{"token": "$token"}';
        set $args "";
        {% endif %}
    }

"""
# What the file of each gateway then has. The manager replaces the other lines.
LINES = sorted({line.strip() for line in (COOKIE + CHECK).splitlines() if line and not re.search("{[{%]", line)})


def enable(call, ceph, fsid):
    """Step 10 of the build. Before its last command, the dashboard believes nothing that a gateway says of a user."""
    ceph.run("ceph", "config-key", "set", "mgr/cephadm/" + TEMPLATE, "-i", "-",
             input=corrected(ceph.run("cat", FOLDER + TEMPLATE + ".j2", secret=True).out))
    ceph.apply([document(call)])
    wait_for(call, "the program for the sign-on runs", lambda: ceph.short(["oauth2-proxy"]), limit=600, ceph=ceph)
    ceph.run("ceph", "orch", "reconfig", "mgmt-gateway")
    wait_for(call, "nobody can go around the sign-on", lambda: exposed(call, fsid), limit=300, code="ceph.sign-on",
             ceph=ceph)
    ceph.run("ceph", "dashboard", "sso", "enable", "oauth2")
    wait_for(call, "the gateway leads to the provider", lambda: astray(call, fsid), limit=300, code="ceph.sign-on")


def corrected(template):
    if [template.count(one) for one in (TOKEN, ROLE, ROOT)] != [1, 1, 1] or "proxy_set_header Cookie" in template:
        raise Failure("ceph.sign-on", "The template `%s` of this Ceph image is unknown. "
                      "A user who signs in could become an administrator." % TEMPLATE)
    found = template.replace(TOKEN, TOKEN + COOKIE).replace(ROLE, VIEWER).replace(ROOT, CHECK + ROOT)
    # `$host` has no port. So each sign-in would end at the port 443, where maybe nobody listens.
    return found.replace(" Host $host;", " Host $http_host;").replace("://$host$", "://$http_host$")


def document(call):
    oidc = layout.sign_on(call)
    provider, gateway = spec(call, "OIDCProvider", oidc["providerRef"]), layout.services(call, "mgmt-gateway")[0]
    found = {"service_type": "oauth2-proxy", "placement": gateway["placement"], "spec": {
        **oidc["serviceSpec"], "oidc_issuer_url": provider["issuerURL"], "client_id": oidc["clientId"],
        "client_secret": call.secret(oidc["clientSecretRef"]), "cookie_secret": call.secret(oidc["cookieSecretRef"])}}
    if "trustBundleRef" in provider:
        # The program in the container trusts every file of this folder.
        found["custom_configs"] = [{"mount_path": "/etc/pki/tls/certs/oauth2-proxy-provider.pem",
                                    "content": call.secret(provider["trustBundleRef"], "ca.crt")}]
    return found


def missing(call, ceph, fsid):
    found = [] if ceph.options().get("mgr/dashboard/sso_oauth2") == "true" else ["the sign-on is off"]
    return found + exposed(call, fsid) + astray(call, fsid)


def exposed(call, fsid):
    """What does not hold of CEPH-170 on the members with a gateway and of CEPH-173 on those with a manager."""
    gateways, managers = layout.running(call, "mgmt-gateway"), layout.running(call, "mgr")
    found = list(zip(gateways, shell.everywhere(call, gateways, unprotected, lambda one: {"fsid": fsid})))
    found += zip(managers, shell.everywhere(call, managers, member.without_rules, lambda one: {
        "rules": layout.only_gateway(call)}))
    return ["`%s`: %s" % (one.fqdn, reason) for one, reasons in found for reason in reasons]


def astray(call, fsid):
    """What each gateway does that does not send a stranger to the provider."""
    oidc, members = layout.sign_on(call), layout.running(call, "mgmt-gateway")
    targets = shell.everywhere(call, members, leads_to, lambda one: {
        "fsid": fsid, "url": layout.gateway(call, one)})
    wanted, found = {"client_id": [oidc["clientId"]], "redirect_uri": [oidc["serviceSpec"]["redirect_url"]]}, []
    for one, target in zip(members, targets):
        address, _, query = target.partition("?")
        if not address.startswith("https://") or not wanted.items() <= urllib.parse.parse_qs(query).items():
            found.append("`%s` does not lead to the provider: %s" % (one.fqdn, address))
    return found


# --- On a member with a gateway -------------------------------------------------------------------

def unprotected(fsid):
    """Why a gateway here can still let a user in as somebody else."""
    shown, name = json.loads(run.command(["podman", "ps", "--format", "json"]).out), "ceph-%s-mgmt-gateway" % fsid
    started = [one["StartedAt"] for one in shown if one["Names"][0].startswith(name)]
    paths = glob.glob("/var/lib/ceph/%s/mgmt-gateway.*/etc/nginx_external_server.conf" % fsid)
    found = [] if started and paths else ["no gateway runs here, or its configuration is at another place"]
    for path in paths:
        lines, changed = {line.strip() for line in disks.read(path).splitlines()}, int(os.stat(path).st_mtime)
        if set(LINES) - lines or ROLE.strip() in lines or started and min(started) < changed:
            found.append("the gateway does not use the corrected template yet")
    return found


def leads_to(fsid, url):
    """Where the gateway here sends a request without a login, or why it does not. It must show its certificate."""
    paths = glob.glob("/var/lib/ceph/%s/mgmt-gateway.*/etc/**/nginx.crt" % fsid, recursive=True)
    first = re.search("-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----",
                      "".join(map(disks.read, paths)), re.DOTALL)
    try:
        return Client(url, certificate=first and first.group()).get("/", expect=(302,)).headers.get("location", "")
    except Failure as failure:
        return failure.message
