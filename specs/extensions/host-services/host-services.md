# Host services

- **Extension:** `host-services` (rules `HOST-SERVICES-n`)
- **Implements:** no interface. The extensions `nginx`, `dnsmasq`, `chrony`,
  `squid`, `haproxy`, `distribution` and `mirror-registry` require it
- **Owns:** How a service of these extensions runs as containers on a Machine:
  units, images, firewall and removal
- **Related:** `infra/services.md`,
  `trust/trust.md`, `trust/secrets.md`
- **Background:** `knowledge_base/services/containers-under-quadlet.md`

## Model

No object names this extension. It holds in `shared/` what the service
extensions have in common, so that each of them has only the configuration of
its program:

| Extension | Kind | Ports of the firewall service |
| --- | --- | --- |
| `nginx` | `ArtifactServer` | TCP, the declared port |
| `dnsmasq` | `DNSServer` | UDP and TCP 53 |
| `haproxy` | `LoadBalancer` | TCP, the port of each frontend. With several Machines also the protocol `vrrp` |
| `chrony` | `NTPServer` | UDP 123 |
| `squid` | `Proxy` | TCP, the declared port |
| `distribution`, `mirror-registry` | `Registry` | TCP, the declared port |

`mirror-registry` takes only the firewall from here (HOST-SERVICES-5), and names
its firewall service itself. Its containers come from the installer of the
vendor, so the rules about containers, images and removal do not hold for it.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Run a managed service | `podman` containers, one systemd unit (Quadlet) for each, on the network of the Machine (`Network=host`) | [Podman Quadlet units](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html) |
| Resolve a tag to a digest (HOST-SERVICES-3) | `skopeo inspect` on the controller | [skopeo inspect](https://github.com/containers/skopeo/blob/main/docs/skopeo-inspect.1.md) |
| Install `podman` when it is missing (SERVICES-4) | The package manager of the Machine (`dnf`) | [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html) |
| Pull the service image (SERVICES-68) | `podman pull`, with `--authfile` and `--cert-dir` | [podman-pull](https://docs.podman.io/en/latest/markdown/podman-pull.1.html) |
| Change a service | The new configuration and unit file, `systemctl daemon-reload` and a restart of the unit | [systemctl](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html) |
| Open the ports | firewalld: one firewall service (`firewall-cmd --permanent --new-service`, `--add-port`, `--add-service`, `--reload`, `--get-zone-of-interface`) | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |
| Close the ports | `firewall-cmd --remove-service`, `--permanent --delete-service`; `firewall-offline-cmd` while firewalld does not run | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html), [firewall-offline-cmd](https://firewalld.org/documentation/man-pages/firewall-offline-cmd.html) |
| Look at a service | `systemctl`, `podman inspect`, `firewall-cmd --info-service`, `ss` | [podman-inspect](https://docs.podman.io/en/latest/markdown/podman-inspect.1.html), [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |
| Remove a service | `systemctl stop`, `podman rm --force`, deletion of the unit file and of the service directory (HOST-SERVICES-7), `systemctl daemon-reload` | [podman-rm](https://docs.podman.io/en/latest/markdown/podman-rm.1.html), [Podman Quadlet units](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html) |

### Ownership proof

A service has these four parts. SERVICES-12, SERVICES-13 and SERVICES-18 hold
for all of them together.

| Native object | Proof | What absent means |
| --- | --- | --- |
| Each unit | The owner mark in the unit file | Positive answer that no unit file of that name exists. |
| Each container | The owner mark as a label, and the recorded container id | Positive answer that no such container exists. |
| Service directory (configuration, certificate files, registry data, file content) | The owner mark in the directory | Positive answer that the directory does not exist. |
| Firewall service | The owner mark in its description | Positive answer that no firewall service of that name exists. |

The container runs under podman's `conmon`, and systemd starts the unit. So
they never belong to the process namespace of a call. Only the observation
of the step shows whether they still run
(`lifecycle/evidence.md`).

## Rules

### Container and image

- **HOST-SERVICES-1** A managed service MUST run as containers, each under one
  systemd unit that starts with its Machine. The declared bind address and port
  are the real sockets on the Machine (SERVICES-1): each container uses the
  network of the Machine.
- **HOST-SERVICES-2** Without `config.image`, the implementation MUST
  use its default image of the service: a fully qualified registry, repository
  and explicit version. A declared image is a tag or a digest.
- **HOST-SERVICES-3** The controller MUST resolve each tag once per operation
  and include the digest in the approved request. A continuation and a
  recovery reuse it. A changed digest requires a new trust decision
  (TRUST-31).
- **SERVICES-68** Where a managed service declares `imageCredentialsRef`, a
  `usernamePassword` or `dockerConfigJson` Secret, or `imageTrustBundleRef`, a
  `caBundle` Secret, Bootwright MUST lend that login and trust anchor to the
  pull of its image alone. It MUST bind them to the registry host that the
  image names, refuse a pull whose Secret has no usable value before any
  effect, and never write them into the request, the state or a log.
- **HOST-SERVICES-4** Bootwright MUST refuse `imageCredentialsRef` or
  `imageTrustBundleRef` without `config.image` (`input.invalid`). The image
  stays a declared source.

The registry of a declared image is the operator's own: an `Environment`
carries no mirror field. The pull goes through the `EgressProfile` of the
Machine (SERVICES-5).

### Firewall and removal

- **HOST-SERVICES-5** While firewalld runs, Bootwright MUST open the ports of a
  managed service (SERVICES-10) through one firewalld service that it owns,
  permanently and at runtime. It adds it to the zone of each interface that
  carries an endpoint address, or to the default zone for an interface that
  has none. It changes no other firewall service.
- **HOST-SERVICES-6** The firewall service MUST take the name of the unit. The
  record of the service lists the zones and ports that it opened.
- **HOST-SERVICES-7** A removal MUST remove only the units, containers,
  firewall service and service directory of the service
  (SERVICES-17), and MUST NOT remove an image. It takes the firewall service out
  of every zone that names it before it deletes it, with `firewall-offline-cmd`
  while firewalld does not run.

## Without Bootwright

`systemctl list-units 'bootwright-*'` lists the units. The service
directory is below `/var/lib/bootwright-hosted/<context>/`
(`lifecycle/storage.md`).

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| A managed service: its containers and units | `systemctl start`, `stop` and `restart` of the unit | Nothing to renew, except what the spec of its extension names | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | Put back the unit file and the service directory, then the same two commands |
| Its firewalld service | `firewall-cmd --permanent --add-service` or `--remove-service`, then `--reload` | Nothing to renew | Nothing to upgrade | `firewall-cmd --permanent --new-service` with `--add-port` |
