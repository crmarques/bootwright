# A disconnected or proxy-only site cannot pull a Ceph image

- **Rules:** CEPH-41, CEPH-42, CEPH-45, CEPH-83, CEPH-168
- **Source:** seen on hosts with the code on main; the login read in the upstream
  branches `main`, `tentacle` and `squid` on 2026-12-23
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_registry.py`

## The pull does not use the proxy

Symptom: the build ends at a time limit after the hosts joined.
`/var/log/ceph/cephadm.log` repeats `cephadm --image <digest> pull` with
`dial tcp ...:443: i/o timeout` about every two minutes, although your own pull worked.
The manager pulls through its own SSH session and does not see your variables.

- Write a file into `/etc/containers/containers.conf.d/` on **every** host: below
  `[engine]`, `env = ["HTTPS_PROXY=...", "HTTP_PROXY=...", "NO_PROXY=..."]`; below
  `[containers]`, `http_proxy = false`. Without the second line podman copies the proxy
  into every container.
- `NO_PROXY` must not cover the registry, unless it is reached directly.
- A controller with a direct way out hides this fault.

## The first pull stands still

A registry dropped the packets, and a `podman run` stood for 31 minutes (seen). Put a
time limit around each `podman` and `cephadm`. `timeout` then ends with 124: this means
"no answer" and not "refused". `pinging container registry ...: EOF` within seconds
means that something on the way closed the connection. A `502` for a layer says nothing
about the login.

## Images that nobody named

- cephadm has built-in names for the images of haproxy, keepalived, Prometheus, Grafana
  and others, with tags that move. Set
  `ceph config set mgr mgr/cephadm/container_image_<name> <image>` **before** the
  service starts. The names: `prometheus`, `grafana`, `alertmanager`, `node_exporter`,
  `haproxy`, `keepalived`, `nginx`, `oauth2_proxy`.
- The bootstrap does not fix the image of later daemons. Set
  `ceph config set global container_image <image>` right after it.
- cephadm runs `podman run` without a pull of its own, so a missing image is pulled
  then. Pull all images on all hosts before the bootstrap. That also finds a wrong login
  early.
- `cephadm list-images` prints these images of a release. It needs no network.
- Go programs, podman too, trust every file in `/etc/pki/tls/certs` for each server. An
  authority for one registry only goes to `/etc/containers/certs.d/<registry>/`.
- The page "Upgrade" of the dashboard shows 401 when `mgr/cephadm/container_image_base`
  names another registry. Nothing else depends on it.
- The running digest is in `container_image_digests` of `ceph orch ps --format json`.

## The registry login

- `ceph cephadm registry-login` sends the password on standard input. On each host,
  cephadm then runs `podman login -u <user> -p <password>`: every account there can read
  it for that moment. `--registry-json` and `--registry-password` of `cephadm bootstrap`
  take the same way. On `tentacle` and `squid` the manager also writes the input into
  its debug log.
- The manager keeps that login in `mgr/cephadm/registry_credentials` and logs in again
  by itself while it is there.
- cephadm gives podman `--authfile=/etc/ceph/podman-auth.json` for `pull` and `run`
  whenever this file exists. **No document says so.** Look again at each new release.
  `cephadm shell` does not use the file. It counts for one registry, so all images must
  lie there.
- `cephadm rm-cluster` deletes the file with the last cluster of the host.
