# Two load balancer hosts hold the same virtual address

- **Rules:** HAPROXY-1, HAPROXY-2
- **Source:** how the VRRP protocol works

## VRRP has no quorum

The members of a VRRP group only listen to each other. When they no longer hear
each other, each one that is alone takes the addresses, also when clients still
reach both. This ends when the network is whole again. There is no majority vote
and no fencing.

So connect the members through the same network as the virtual addresses. Then a
broken link between them also cuts them from the clients.

## The group number must be free

A group is told apart by its `virtualRouterID`. It must be free in the networks
of the addresses. Other VRRP groups there have numbers too, for example Ceph's
`ingress` service, which runs keepalived. A tool that sets up one group cannot
see the groups of others.

keepalived options:
[keepalived.conf(5)](https://github.com/acassen/keepalived/blob/master/doc/man/man5/keepalived.conf.5.in).
