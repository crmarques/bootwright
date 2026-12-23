# A unit loads no nftables table and still exits 0

- **Rules:** PROVIDERS-19, PROVIDERS-20
- **Source:** recorded with the routing unit of main; where it was seen was not
  written down
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/libvirt_routing.py`

SELinux can keep a confined `nft` from reading the standard input that systemd
supplies with `StandardInputText=` or `StandardInputData=`. systemd passes a
memfd, which is `tmpfs_t`. In policies that move `iptables_exec_t` into the
domain `iptables_t`, the process may not inherit that descriptor. Then
`nft -f -` reads nothing, loads nothing and exits 0. A test in an unprivileged
namespace does not cross this boundary.

What to do:

- Load a file with `nft -f <file>`, from a directory whose default label
  `iptables_t` can read. A file created there takes that label.
- Feed no confined program through `StandardInput*=`.
- List the table after each load, and fail the unit when it is not there. Never
  prove a load by an exit status alone.
