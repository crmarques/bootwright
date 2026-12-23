# A disconnected or proxy-only site cannot pull a Ceph image

- **Rules:** CEPH-41, CEPH-42, CEPH-45, CEPH-117, CEPH-167
- **Source:** seen on hosts with the code on main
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
