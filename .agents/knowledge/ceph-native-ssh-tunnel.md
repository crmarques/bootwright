# Native cephadm SSH does not verify host keys, so Bootwright wraps it

The cephadm manager connects to each host with AsyncSSH and passes
`known_hosts=None` explicitly. AsyncSSH documents that this disables host-key
verification and that explicit arguments beat configuration. Setting
`StrictHostKeyChecking yes` in the native configuration therefore proves
nothing about manager-to-host verification. The same line is in the upstream
source.

[CEPH-72 and CEPH-77](../../specs/base/ceph.md#build) answer this: cephadm
reaches a host only through an outer, verified OpenSSH `ProxyCommand` that
forwards to that host's loopback sshd, with pinned host keys and no direct
fallback. The code is [`ceph_tunnel.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_tunnel.py) and
[`ceph_ssh_policy.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_ssh_policy.py).

Lessons that a simple test misses:

- **Keep fd 2 open.** AsyncSSH closes the connection on EOF from any proxy pipe,
  stderr included. Redirecting the proxy's stderr to `/dev/null` ends the
  native channel before forwarding starts. The outer command uses OpenSSH's own
  `-E /dev/null` log destination instead.
- **A policy line the parser does not know refuses the host.** The generated
  OpenSSH crypto-policy backend can carry `GSSAPIKeyExchange no`. The outer
  policy keeps only that disabling value, case-insensitively, and still
  refuses an enabling value after it. It admits no other boolean and no
  `Host` or `Match` context. Test against a generated backend file, not a
  hand-written policy.
- **A route probe must rebind its listener.** Closing an AsyncSSH listener
  leaves `TIME_WAIT`, so a replacement listener on the same endpoint needs
  `reuse_address=True` (the default is `False`). Keep `reuse_port=False` so a
  duplicate bind still fails ([`ceph_host_route_probe.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_host_route_probe.py)).
- **The manager caches a binary under the FSID data root.** It may be owned by
  the SSH account with mode 0744. Filename, owner and mode do not authenticate
  it. Compare its bytes with the expected payload before running it.
- **Key options cannot forbid listeners.** `restrict` in `authorized_keys`
  does not stop remote or Unix-socket forwards, so the guest sshd policy must.

Registry credentials have a similar trap: the vendor registry login puts the
password on a command line. Use the protected authfile route
(`/etc/ceph/podman-auth.json`, written by [`ceph_native.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native.py))
and confirm that the manager's stored registry key is absent.
