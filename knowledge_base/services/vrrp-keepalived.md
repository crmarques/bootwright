# Two hosts hold the same virtual address

- **Rules:** CEPH-16
- **Source:** how the VRRP protocol works, and
  [keepalived.conf(5)](https://github.com/acassen/keepalived/blob/master/doc/man/man5/keepalived.conf.5.in).
  Not tried with a broken network.

keepalived runs in the `ingress` service of Ceph, and in the control plane that the
OpenShift installer makes for its virtual addresses. A load balancer that others run
often has it too. All of them speak VRRP.

## VRRP has no majority vote

The members of a VRRP group only listen to each other. When they stop hearing each
other, each one that is alone takes the addresses, also when clients still reach both.
This ends when the network is whole again. Nothing turns a member off.

So connect the members through the same network as the virtual addresses. Then a broken
link between them also cuts them from the clients.

## The group number must be free

A group is told apart by its `virtual_router_id` (1 to 255). It must be free in the
network of the addresses. A tool that sets up one group cannot see the groups of others.
Two groups with one number in one network disturb each other: an address can disappear
or jump between hosts. Ask who else uses VRRP there: other Ceph clusters, routers, load
balancers. In a `ceph orch` file, `first_virtual_router_id` of the `ingress` spec sets
the first number.

## A check that never runs counts as passed

Seen with keepalived 2.2.8 on 2026-12-27. Both cases give the address to a host whose
service is dead, and only the log shows it.

| Cause | In the log | What keepalived does |
| --- | --- | --- |
| It lacks the right to change groups (`CAP_SETGID`), as in a container with few rights | `Couldn't setgroups: 0 (Operation not permitted)` | Starts no `vrrp_script`, not even `/bin/false`, and says `succeeded` |
| `enable_script_security`, and the program or a folder above it has another owner or mode than it likes | `Disabling track script ... due to insecure` | Goes on without the check |

A `track_file` needs no right: another program writes a number there, and anything but 0
gives the address away. The add-on `global-load-balancer` does it this way.
