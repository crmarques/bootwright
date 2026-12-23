# Global load balancer

- **Area:** `cluster-addons` (rules `CLUSTER-ADDONS-n`)
- **Owns:** The add-on `global-load-balancer`: HTTPS applications published
  across shared networks with shared virtual IPs
- **Related:** [networks](networks.md), [packages](../gitops/packages.md),
  [bindings](../gitops/bindings.md)
- **Background:** `knowledge_base/services/vrrp-keepalived.md`,
  `knowledge_base/openshift/secondary-networks.md`

## Model

| Add-on | Target | Requires | Delivers | Purpose |
| --- | --- | --- | --- | --- |
| `global-load-balancer` | KubernetesCluster (openshift), repeatable | | | Publish HTTPS applications across shared networks. |

Keepalived holds the virtual IPs (VIPs) with VRRP. HAProxy forwards to one
backend. Its `README.md` has the operating limits. See DEC-122.

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Run the proxy pairs | `Namespace`, `DaemonSet`, `SecurityContextConstraints`, `PodDisruptionBudget` | [DaemonSet](https://kubernetes.io/docs/concepts/workloads/controllers/daemonset/), [Security context constraints](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/authentication_and_authorization/managing-pod-security-policies), [PodDisruptionBudget](https://kubernetes.io/docs/tasks/run-application/configure-pdb/) |
| Attach the peer networks | `ClusterUserDefinedNetwork`, `NetworkAttachmentDefinition`, `NetworkPolicy` | [Multiple networks](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html-single/multiple_networks/index) |
| Route the peer networks in the pod | `ip route` and `ip rule` | [ip-rule(8)](https://man7.org/linux/man-pages/man8/ip-rule.8.html) |
| Hold the virtual IPs | Keepalived with `keepalived.conf` | [Keepalived quick start](https://www.keepalived.org/documentation/user-guide/quick-start/) |
| Forward HTTPS | HAProxy with `haproxy.cfg`, checked with `haproxy -c` | [HAProxy configuration](https://docs.haproxy.org/2.8/configuration.html) |
| Change routes or images | Master reload with `SIGUSR2`; a rolling update of the `DaemonSet` | [HAProxy management](https://docs.haproxy.org/2.8/management.html), [DaemonSet](https://kubernetes.io/docs/concepts/workloads/controllers/daemonset/) |
| Observe the proxies | `PodMonitor` | [Prometheus Operator](https://prometheus-operator.dev/docs/developer/getting-started/) |
| Remove the proxies | Deletion of the applied objects by the engine | [App deletion](https://argo-cd.readthedocs.io/en/stable/user-guide/app_deletion/) |

## Rules

### Proxies and elections

- **PACKAGES-49** The global load balancer MUST isolate each declared binding
  and network pair in a dedicated namespace, and schedule one proxy pair per
  enrolled node on that network. Both sites MUST derive identical per-VIP
  elections from the shared roster. It rejects ambiguous addresses, identifiers
  or targets.
- **CLUSTER-ADDONS-11** A frontend MUST use a separate subnet unless
  `sharedIngressSubnet` explicitly selects the common subnet of both
  ingresses. In that mode, the init container preserves both backend routes
  through the primary pod interface, and fails closed if it cannot verify
  either route.
- **CLUSTER-ADDONS-12** Only an explicit `localnet` mapping on a shared peer
  subnet MAY select `br-ex`. A dedicated OVN bridge MAY supply a separate peer
  segment through its existing mapping.
- **CLUSTER-ADDONS-13** The secondary Localnet network MUST be scoped to the
  binding namespace, with IPAM disabled. It never enslaves or replaces the
  machine uplink.
- **CLUSTER-ADDONS-14** The load balancer MUST require verified VRRP, ARP and
  return traffic before it serves traffic.
- **CLUSTER-ADDONS-15** A peer network MAY attach additional `vipNetworks` by
  name. A `virtualIPs` entry with a `networkRef` MUST use that attachment for
  the floating address and the return gateway, and without one the peer
  network. Unicast VRRP and router IDs stay on the peer network. Unknown
  references, overlapping attachments and unused bridges are rejected.
- **CLUSTER-ADDONS-16** The binding name MUST have at most 26 characters, so
  that the Helm release name fits.

### Bindings and images

- **CLUSTER-ADDONS-17** The load balancer MUST use static participant addresses
  and unicast VRRP. Bindings on the same clusters MUST reserve distinct
  participant addresses and VIPs, and distinct router IDs on a shared segment.
- **CLUSTER-ADDONS-18** Both cluster overlays and all affected bindings MUST be
  checked together before a Git commit is synced.
- **CLUSTER-ADDONS-19** Operators MUST select the HAProxy and Keepalived
  repositories, version tags and SHA-256 digests in the GitOps values, and both
  overlays MUST agree. Initialization and runtime are pinned to the same
  Keepalived build. An image change MUST roll the pods without changing the
  election order.

### Traffic

- **PACKAGES-50** Keepalived owns VIP availability. HAProxy MUST admit only the
  configured VIP and hostname combinations, and require exactly one eligible
  backend for single-active traffic. It forwards the original TLS stream. It
  uses the OpenShift injected trust bundle for backend checks, and preserves
  the client SNI and the encrypted HTTP Host.
- **CLUSTER-ADDONS-20** Neither Keepalived nor HAProxy MAY authorize storage
  ownership or trigger application recovery. A partition can produce two VIP
  owners, so fencing is verified separately before writes are served.
