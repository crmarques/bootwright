# Adding a Ceph host or changing its host key by hand

- **Rules:** CEPH-72, CEPH-76, CEPH-77, CEPH-91, CEPH-130
- **Source:** the handover guide of main; not rehearsed on this design
- **Code on main:** mounts the tunnel files at `/run/bootwright-ceph-ssh`

The managers reach each host only through pinned host keys. A host that the
pinned SSH configuration does not name is refused, so `ceph orch host add` alone
is not enough.

- Keep the cluster's SSH account and key, also when the same account accepts the
  controller's login: retire only the controller's authorization. The two keys
  are different ones.
- Inspect `ceph cephadm get-ssh-config` and the read-only tunnel files on each
  eligible manager.
- Before you add a host or replace its key, verify the key independently,
  prepare the authorized account, and update the pinned hosts and the SSH
  configuration on every eligible manager. Set the cluster configuration with
  `ceph cephadm set-ssh-config`. It replaces the whole configuration: start from
  the output of `get-ssh-config` and keep its algorithm lists (CEPH-91). After a
  change by hand, Bootwright refuses the cluster with `ownership`, because its
  journal no longer matches the tunnel files (CEPH-130).
- Test a manager failover, and the refusal of an unknown destination.
- Never turn host verification off to add a host.

See
[cephadm host management](https://docs.ceph.com/en/latest/cephadm/host-management/).
