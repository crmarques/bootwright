# `cephadm bootstrap` refuses, crashes or looks stuck

- **Rules:** CEPH-25, CEPH-28, CEPH-30, CEPH-182, CEPH-198
- **Source:** seen on hosts with IBM Storage Ceph 9 (20.1.0 to 20.2.1), except where
  marked
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_tunnel_staging.py`

| Symptom | Cause | What works |
| --- | --- | --- |
| It crashes at the start | `--skip-prepare-host` on 20.2.1 | Never pass it. |
| `public CIDR network ... is not configured locally` | `public_network` in the file of `--config` names a network that the bootstrap host does not have, for example that of the arbiter. | Only the local network there. Set the full list right after the bootstrap. |
| `Error EINVAL: no hosts defined` | `--skip-ssh`: the acceptance of the licence needs a host in the inventory. | Do not use `--skip-ssh`. |
| It refuses because of `/etc/ceph/ceph.conf` | An earlier try or another cluster | Never overwrite it. Look at the FSID first. |
| Default monitoring starts with images of the vendor | It is part of the bootstrap. | `--skip-monitoring-stack` |
| It looks stuck | The manager restarts at least three times. A gap of more than 8 minutes was seen. | A limit of 30 minutes |
| `MON_CLOCK_SKEW`; later the OSDs hang until a limit of 895 seconds, and none is made | One host has no time service. Seen on a host that others had installed: `chronyd` was off. | On **every** host: `chronyc makestep`, `chronyc waitsync 30 0 0 2`, then `timedatectl show -p NTPSynchronized --value` must say `yes`. |
| A daemon does not start: port 9100 is used | A `node_exporter` of the host | Look at the ports first. |

One old note says that a network that is not local is refused. Two code lines wrote the
full list into the file, and their stretch clusters were built. Whether the arbiter had
another subnet there was not written down. The way of the table is right in both cases.

## Options that help

- `--image` stands before `bootstrap`: `cephadm --image <image> bootstrap ...`.
- `--fsid <uuid>`: choose it and save it first. A failed try can then be found and
  removed.
- `--allow-fqdn-hostname`, else a host with a full name is refused.
- `--skip-pull`, when the image was already pulled on this host.
- `--no-cleanup-on-failure` keeps the evidence.
- The bootstrap prints the password of the dashboard. `--initial-dashboard-password`
  would show it in the process list. Let Ceph make one, drop the output, and set your
  own with `ceph dashboard ac-user-set-password <user> -i <file>`.

## After a failed bootstrap

It looks like this: `/etc/ceph/ceph.conf` and an admin key exist, `cephadm ls` shows one
monitor and one manager with the FSID, and `ceph orch status` may not answer. cephadm
cannot continue it. [Remove](removal.md) the FSID on **every** host, because some may
have joined already, then start again with a new one.

When the bootstrap ended well and only a later step failed, the later steps can run
again on the same cluster.

## The container runtime of the host

- Under Secure Boot the kernel locks itself down. Seen on a virtual host:
  `crun: systemd failed to install eBPF device filter`, exit 126, no container starts.
  Test it before the bootstrap:
  `podman run --rm --entrypoint stat <image> -c '%u %g' /var/lib/ceph` answers
  `167 167`. When it works only with `--cgroup-manager=cgroupfs`, write
  `cgroup_manager = "cgroupfs"` below `[engine]` in a file of
  `/etc/containers/containers.conf.d/`.
- cephadm opens the ports of its daemons in firewalld, but not the protocol `vrrp` and
  not 29443/tcp, the inner port of the `mgmt-gateway`.
