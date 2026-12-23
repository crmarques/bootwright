# A disconnected site cannot pull a Ceph auxiliary image

Daemons such as haproxy, keepalived, Prometheus and Grafana run auxiliary
images that are not the Ceph daemon image, and cephadm falls back to its
built-in vendor reference when none is configured. On a site that mirrors or
forbids the vendor registry, that fallback fails at deploy. The operator
declares every auxiliary image under `spec.auxiliaryImages`, and
[`validate` refuses a missing one](../../specs/base/ceph.md#ceph-s16-an-auxiliary-image-that-a-disconnected-site-cannot-pull)
(CEPH-83). Bootwright keeps no image default, pin table or per-release
profile.

Facts that matter when authoring or investigating:

- **Every auxiliary repository differs from the Ceph image's.** The pull broker
  serves one frozen repository, and a registry bearer token is scoped to one
  repository, so each auxiliary pull gets its own broker, its own journal
  (`auxiliary-<name>-attempt-<n>.json`) and its own three bounded attempts per
  preparation run. A later apply pulls again within its own budget.
- **A floating tag such as `latest` is not a pin.** Whatever selects one must
  freeze the digest it resolves, since two operations a day apart may hold
  different digests.
- **A native deploy pulls a missing image itself.** It runs `podman run` with
  `--authfile=/etc/ceph/podman-auth.json` when that file exists and calls no
  explicit pull. That file admits exactly one registry entry, so every frozen
  auxiliary reference must sit under the same authority. Host preparation
  pre-pulls each frozen digest, so a deploy normally pulls nothing.
- **A tag already converted to a digest is skipped.** The manager runs `cephadm
  pull` only while converting a tag.
- **oauth2-proxy verification depends on the template.** Some builds write
  `ssl_insecure_skip_verify=true` only when the spec says so, others skip
  verification always. Prove IdP verification from the deployed daemon's
  rendered configuration, not from the spec.

A known service type is not vendor support. Check the vendor's documentation
before declaring a daemon type. The code is
[`ceph_host_runtime.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_host_runtime.py)
and the registry rules are [CEPH-41](../../specs/base/ceph.md#registry-licence-and-call-home).
For the broker's own failures see [the pull broker](ceph-image-pull-broker.md).
