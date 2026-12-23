# A disconnected or proxy-only site cannot pull a Ceph image

- **Rules:** CEPH-41, CEPH-42, CEPH-45, CEPH-117, CEPH-167, CEPH-168, CEPH-176
- **Source:** seen on hosts with the code on main; the login read in the
  upstream branches `main`, `tentacle` and `squid` on 2026-12-23
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
  (`ceph_native_registry.py`, `ceph_pull_broker.py`)

## Auxiliary images

haproxy, keepalived, Prometheus, Grafana and others run images that are not
the Ceph daemon image. With none configured, cephadm falls back to its
built-in vendor reference, which fails at deploy on a site that mirrors or
forbids the vendor registry.

- A floating tag such as `latest` is not a pin. Freeze the digest that it
  resolves to: two operations a day apart may hold different digests.
- cephadm runs `podman run --authfile=/etc/ceph/podman-auth.json` when that
  file exists, and calls no explicit pull, so a missing image is pulled then.
  The file admits one registry only. Every auxiliary reference must sit under
  that same authority.
- The manager runs `cephadm pull` only while it converts a tag to a digest.
- A registry bearer token covers one repository, and each auxiliary image is
  in its own.
- A known service type is not vendor support. Check the vendor's documentation
  for each daemon type.

## The registry login

- `ceph cephadm registry-login` sends the password to each host on standard
  input, but cephadm there runs `podman login -u <user> -p <password>`. Every
  user of the host can read it in the process list for that moment. The options
  `--registry-json` and `--registry-password` of `cephadm bootstrap` take the
  same path. On `tentacle` and `squid` the manager also writes the input to its
  debug log.
- The manager keeps that login in `mgr/cephadm/registry_credentials`. While it
  is set, the manager logs in again on each host, on the same way.
- cephadm gives podman `--authfile=/etc/ceph/podman-auth.json` for `pull` and
  `run` whenever the file exists. No document says so. `cephadm shell` does not
  use the file.
- `cephadm rm-cluster` deletes the file with the last cluster of the host, on
  all three branches. A host that leaves a cluster never runs it.

## Behind a proxy

The manager pulls through its own SSH session to each host. A proxy given only
to the process that starts the pull does not reach it. Symptom: the step ends
in a timeout after the hosts joined, and `/var/log/ceph/cephadm.log` of the
bootstrap host repeats `cephadm --image <digest> pull` with `i/o timeout`.

A `containers.conf.d` drop-in gives podman the proxy for engine pulls. Set
`[containers] http_proxy = false` in it: while it is true, podman copies its
own proxy variables into every container. An engine variable whose name the
process already defines is skipped, so a caller's own `HTTPS_PROXY`,
`HTTP_PROXY` and empty `NO_PROXY` stand.

Also check that `noProxy` does not cover the registry. A controller with
direct egress hides these failures: only a host without a direct route proves
a fix.

## What the container client does on a pull

This matters to anything that stands between podman or the image library and
a registry.

| Behaviour | Effect |
| --- | --- |
| It reads every file in its `--cert-dir`. | A `.key` without a `.cert` fails the load before any traffic. |
| It sends one `Accept` header per manifest media type. | A parser that refuses repeated headers closes the connection: `EOF` after TLS succeeded. |
| The registry redirects a blob to a delivery host (Quay: `302`). | The hop must be followed, without credentials. |
| It reads `registries.d` from `HOME`, then `/etc/containers`. | A signature lookaside that answers anything but 404 fails the pull. |
| It discards the body of a non-4xx error. | A `502` says nothing about the cause. Do not infer authentication or rate limits from it. |

`pinging container registry ...: EOF` within seconds means that something
between the client and the registry closed the connection. In the code on main
it was the pull broker, whose own direct connection to the registry failed. A
client that itself dials an unreachable registry showed `i/o timeout`.
