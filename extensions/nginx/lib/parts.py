"""What the file server consists of: its names, the text of its files, and its addresses. In a runbook the values in
them are variables."""

import collections
import os
import re

UNITS = "/etc/containers/systemd"
SERVICES = "/var/lib/bootwright/services"

OWNER, IMAGE = "# bootwright.io/owner: ", "# bootwright.io/image: "
# The registry is `localhost`, or it has a dot or a port. Without one of them, podman asks other registries.
IMAGE_NAME = re.compile(r"(?P<repository>(localhost|[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)+|[a-zA-Z0-9-]+(?=:))"
                        r"(:[0-9]+)?(/[a-z0-9._-]+)+)"
                        r"(:(?P<tag>[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}))?(@(?P<digest>sha256:[0-9a-f]{64}))?")

UNIT = """\
{owner}{mark}
{image_line}{declared} {image}
[Unit]
Description=File server for installs
Wants=network-online.target
After=network-online.target

[Container]
Image={image}
ContainerName={unit}
Label=bootwright.io/owner={mark}
Label=bootwright.io/content={content}
Network=host
User=0
Entrypoint=/usr/sbin/nginx
Exec=-g "daemon off;"
Pull=missing
Volume={conf}:/etc/bootwright-nginx:ro,Z
Volume={conf}/nginx.conf:/etc/nginx/nginx.conf:ro,Z
Volume={served}:/srv/bootwright:ro,Z
Volume={log}:/var/log/nginx:rw,Z

[Service]
Restart=always
TimeoutStartSec=180

[Install]
WantedBy=multi-user.target
"""

# NGINX-6. It has braces of its own, so only `<port>` is replaced.
IPV6 = "        listen [::]:<port> ssl;\n"
CONFIGURATION = """\
user default root;                      # the files are readable for the group `root`
worker_processes auto;
error_log /dev/stderr warn;
pid /run/nginx.pid;
events { worker_connections 1024; }

http {
    default_type application/octet-stream;
    server_tokens off;
    sendfile on;

    map $connection_requests $early { default 0; ~^[1-9]$ 1; }

    log_format bootwright escape=json
        '{"time":"$time_iso8601","client":"$remote_addr","method":"$request_method",'
        '"path":"$uri","query":"$args","range":"$http_range","status":"$status",'
        '"bytes":"$body_bytes_sent"}';
    access_log /var/log/nginx/access.log bootwright;

    server {
        listen <port> ssl;
""" + IPV6 + """\
        ssl_certificate /etc/bootwright-nginx/tls.crt;       # with its whole chain
        ssl_certificate_key /etc/bootwright-nginx/tls.key;
        ssl_protocols TLSv1.2 TLSv1.3;
        root /srv/bootwright;                                # the folder `served/`
        autoindex off;

        location = /ready { access_log off; return 200; }
        location ~ ^/[0-9a-f]+/report/[a-z]+$ {
            limit_except GET { deny all; }
            return 204;
        }
        location / {
            access_log /var/log/nginx/access.log bootwright if=$early;
            limit_except GET { deny all; }
            try_files $uri =404;
        }
    }
}
"""

Place = collections.namedtuple("Place", "unit file folder conf log")


def place(call):
    name = call.object["metadata"]["name"]
    unit, folder = "bootwright-%s-%s" % (call.context, name), os.path.join(SERVICES, call.context, name)
    return Place(unit, os.path.join(UNITS, unit + ".container"), folder,
                 os.path.join(folder, "conf"), os.path.join(folder, "log"))


def configuration(call, port):
    """`call` holds the endpoints. A kernel without IPv6 refuses the line for it, so it is there only for an endpoint that
    is a name or an IPv6 address."""
    ipv4 = all(re.fullmatch(r"[0-9.]+", address) for address in addresses(call).values())
    return (CONFIGURATION.replace(IPV6, "") if ipv4 else CONFIGURATION).replace("<port>", str(port))


def unit_file(call, at, image, content):
    """`content` is the digest of all that the container starts with. A container with another one needs a restart."""
    return UNIT.format(owner=OWNER, image_line=IMAGE, mark=call.mark, declared=call.spec["config"]["image"],
                       image=image, unit=at.unit, content=content, conf=at.conf, log=at.log,
                       served=call.inputs["served"])


def addresses(call):
    """Per endpoint, its address."""
    machine = call.objects["Machine/" + call.spec["machineRef"]]["spec"]
    contacts = {contact["name"]: contact["address"] for contact in machine["network"]["contacts"]}
    return {endpoint["name"]: contacts[endpoint["addressRef"]] for endpoint in call.spec["endpoints"]}


def urls(call, port):
    return {name: "https://%s:%d" % ("[%s]" % address if ":" in address else address, port)
            for name, address in addresses(call).items()}


def tls(call, part):
    """One part of the certificate. `ca.crt` is optional: `None` when it is not there."""
    name = call.spec["tls"]["secretRef"]
    return call.secret(name, part) if part in call.secrets[name] else None


def chain(call):
    """The certificate and its authority. Some hardware controllers want to see both."""
    certificate, authority = (tls(call, part) or "" for part in ("tls.crt", "ca.crt"))
    if authority.strip() not in certificate:
        certificate = certificate.rstrip("\n") + "\n" + authority
    return certificate.rstrip("\n") + "\n"
