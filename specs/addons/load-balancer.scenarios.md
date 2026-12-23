# Global load balancer: scenarios

Rules: [Global load balancer](load-balancer.md).

### PACKAGES-S12 Shared application VIPs

Proves: PACKAGES-49, PACKAGES-50.

- Given two bindings with the same network name on both sites
- When both are rendered
- Then they have separate Git paths, namespaces, security grants and workloads
- And duplicate IPs or router IDs on a shared segment are refused
- And every candidate's full priority order, and the distribution after the
  removal of one site, are checked
- And a duplicate reservation, a malformed image pin or an unknown backend is
  rejected
- When each image is changed in Git
- Then the pod templates and priorities are compared on both sites
- And a pod failure, a partition, recovery and a Git-only route edit are
  exercised on real infrastructure
- Given shared ingress
- Then both backend addresses use the primary pod interface after the secondary
  address is attached
- And a partial overlap, a duplicate participant or a missing primary route is
  rejected
- And the original client hostname reaches both ingress routers
- Given several VIP segments on one peer roster
- Then unicast stays on the peer interface, the elected addresses use their
  assigned links, and a second binding creates separate pods
- And VIP movement and replies on each VLAN are tested on live infrastructure
