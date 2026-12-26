# nginx

The file server from which machines start and install. It serves `ArtifactServer` with
`extension: nginx`. The rules are in `specs/extensions/nginx/nginx.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Place | The controller, as one container under `systemd` |
| Protocol | HTTPS with TLS 1.2 and 1.3, on the declared port. IPv6 when an endpoint needs it |
| Files | Whole files and ranges, below random paths. Folders are never listed. |
| Capture | Port and image are read back. |
| Not | HTTP without TLS, a login, uploads, another host than the controller |

## What it needs

- `config.image`: an nginx image that has `/usr/sbin/nginx`, for example
  `registry.access.redhat.com/ubi9/nginx-124@sha256:<digest>`. A digest keeps it the
  same for ever. A tag works too, but not `latest`. The registry must give it without a
  login. For an image of Red Hat, podman on RHEL also needs `access.redhat.com`, for the
  signature, and the hosts to which the registry sends it, such as `cdn01.quay.io`.
- A Secret of type `tlsCertificate` that covers the address of every endpoint, as IP
  address and as DNS name. Its part `ca.crt` is the authority that checks it. Without
  this part, the system trust of the controller must accept it.
- The port must be free on the controller. Hardware controllers and machines need a
  route to it.
- Free disk space for one medium for each machine that installs at the same time.
- `controller install` adds the packages `podman` and `iproute`.

## Owner mark

In three places: a comment in the unit file, a label of the container
(`bootwright.io/owner`), and the description of the firewalld service. The unit file
also stands for the folders `conf/` and `log/`: it is written first and removed last.
When one of them exists without the unit file and the container, it counts as foreign.

## Without Bootwright

The unit is `bootwright-<context>-<name>`. `systemctl list-units 'bootwright-*'` finds
it.

| Task | How |
| --- | --- |
| Start, stop | `systemctl start`, `stop` or `restart <unit>` |
| Look | `systemctl status <unit>`, `journalctl -u <unit>`, `curl --cacert <authority> https://<address>:<port>/ready` |
| New certificate | Put `tls.crt` and `tls.key` into `/var/lib/bootwright/services/<context>/<name>/conf/`, then restart the unit. Also `bootwright secret set`. |
| Update | Change `Image=` in `/etc/containers/systemd/<unit>.container`, then `systemctl daemon-reload` and restart the unit. Then `bootwright capture`. |
| Restore | Nothing in it is worth a backup. `destroy` and `apply` of the `ArtifactServer` build it again. |

It is needed only while machines or clusters are installed. You can stop it between
installs.

A file that you put into the served folder by hand answers 404 until it has the right
SELinux label: `chcon --reference <served folder> <file>`. Never use `restorecon` there.

## The firewall

The firewalld service is permanent, so it works from the next start of firewalld. Until
then the port itself is open in the same zones. `firewall-cmd --reload` would do both at
once, but it drops the rules that others added only for now, such as the forwarded ports
of other containers. While firewalld does not run, nothing is opened.

## What `destroy` leaves

The image and the package `podman`. The unit, the container, the firewalld service, the
certificate, the configuration and the log go.

## Vendor tools and APIs

| Used for | Tool | Document |
| --- | --- | --- |
| Run the container | Podman with a Quadlet unit | [podman-systemd.unit](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html) |
| Pull the image, find its digest | `podman pull`, `podman image inspect` | [podman-pull](https://docs.podman.io/en/latest/markdown/podman-pull.1.html) |
| Configuration | `nginx.conf` | [Core module](https://nginx.org/en/docs/http/ngx_http_core_module.html), [Log module](https://nginx.org/en/docs/http/ngx_http_log_module.html), [SSL module](https://nginx.org/en/docs/http/ngx_http_ssl_module.html) |
| See who holds the port | `ss` of the package `iproute` | [ss](https://man7.org/linux/man-pages/man8/ss.8.html) |
| Firewall | `firewall-cmd`, and `firewall-offline-cmd` while firewalld does not run | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |

## Not proved yet

Hardware controllers and installers read media from such a container in earlier
versions. In December 2026 this version ran as `root` on a controller with RHEL 9.8,
`systemd`, firewalld and SELinux enforcing. Seen there: `create`, `read` and `remove`; the
port from another host, before and after a restart of firewalld; a kernel without IPv6; a
certificate with an ECDSA key; three media at the same time; and a loss of power, after
which it gave the same files again. Still open:

- Whether the first nine log lines of a connection are enough to see that a hardware
  controller reads the medium. Some open a new connection for each piece: then each
  piece is logged, about 700,000 lines for one medium.
- A server certificate with an ECDSA key for a real hardware controller. Some took one
  with RSA 2048.
- The runbook followed by a person on a real controller. The tests paste it into a real
  `bash`, with fakes, and compare the result with that of `create`.
