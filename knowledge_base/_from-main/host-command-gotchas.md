# A host command succeeds, or fails, for the wrong reason

Two vendor behaviors that made a host step look right while it was wrong.

## SELinux keeps nft from reading systemd's standard input

A routing unit can exit 0 without loading a table when its confined `nft` cannot read
the memfd that systemd supplies for `StandardInputText=` or `StandardInputData=`. In
policies that transition `iptables_exec_t` into `iptables_t`, the process may not
inherit that `tmpfs_t` descriptor, so `nft -f -` reads nothing, loads nothing and
exits 0. An unprivileged namespace test does not exercise this boundary.

The routing unit loads an owned ruleset file under `/etc/bootwright/routing/` with
`nft -f <file>` and lists the table after each load, so a load that leaves nothing
fails the unit
([`libvirt_routing.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/libvirt_routing.py),
the one table in [the providers spec](../../specs/base/providers.md)). A ruleset created
in that directory takes the directory's default label, which `iptables_t` can read.
Feed no confined program its input through `StandardInput*=`, give it a file in a path
its domain reads, and never prove a load by an exit status alone.

## Podman's hidden `--signature-policy` is local to `pull`

Every image pull exited 125 with `Error: unknown flag: --signature-policy` although the
registry, credential and policy file were right. The flag is hidden on the `pull`
subcommand, not global: `podman --signature-policy P pull ...` is refused and
`podman pull --signature-policy P ...` is accepted. A fake engine that finds a flag
anywhere in argv hides the flaw, so make test engines match the subcommand position
(`argv[:2] == ["/usr/bin/podman", "pull"]`). The host runtime places the flag after
`pull` ([`ceph_host_runtime.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_host_runtime.py)).
`--hooks-dir` and `--default-mounts-file` are accepted on `podman create` before or
after the subcommand.
