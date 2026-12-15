# Shared application VIPs

Use `global-load-balancer` for IPv4 HTTPS applications on two physical
OpenShift clusters with shared Layer 2 networks. Each peer network gets its own
namespace, bridge attachment and DaemonSet. Each enrolled node runs one
HAProxy and one Keepalived container per network. Any number of application
hostnames can share a VIP within the configuration size limit.

Start with the [synthetic binding](../../examples/global-load-balancer/binding.yaml).
This GitOps-only package is optional. The example reserves three nodes on
each side and illustrates two isolated networks. The images are placeholders.
Cross-cluster VRRP needs live qualification and vendor support review.

## Before enabling

1. For Linux bridge attachments reserve a separate bridge on every
   participant. Check cabling, bond state, tagging, MTU and MAC learning.
   The add-on attaches an unnumbered Multus bridge interface named `net1`.
   It does not modify the host uplink or configure VLANs. Never point it at
   an OVN bridge when using the Linux bridge CNI. Order after the bridge provisioning binding if one exists.
2. Reserve globally distinct addresses for all participants and VIPs.
   Exclude them from DHCP, IPAM, MetalLB, machine and cluster allocations.
   Allow VRRP protocol 112 between the listed peers and gratuitous ARP on the
   shared segment. Verify return routing and anti-spoofing at both sites.
   Traffic from the frontend subnet uses routing table 120 via its gateway.
3. Provide distinct ingress IPv4 addresses reachable from the primary pod
   network. Expose the shared hostname with a trusted certificate on every
   intended destination. Use dedicated ingress shards or equivalent isolation
   between environments. SNI filtering cannot verify the encrypted HTTP Host.
   The NetworkPolicy restricts primary egress to the two ingress addresses.
   Enforce separate VLAN ACLs for secondary traffic. Never use the global
   hostname to resolve a backend.
4. Build and approve digest-pinned Linux images. The sample
   [proxy](../../examples/global-load-balancer/Containerfile.proxy) and
   [router](../../examples/global-load-balancer/Containerfile.router) recipes
   take an operator-approved base digest as the `BASE` build argument.
   Use HAProxy with OpenSSL, shell, readlink, sed, cmp and curl.
   HAProxy loads a version 1 server state file with each backend down until
   its TLS readiness checks pass. Test both start and reload on new image pins.
   OpenShift injects the cluster trust bundle into the proxy pod. Include the backend issuer
   in cluster trust and qualify the exact image and configuration. The router
   needs Keepalived, iproute2, grep, shell and `/usr/bin/curl`. Check image
   provenance, restricted execution and actual CNI behavior before rollout.
5. Use the protected administrative cluster lifecycle layer. Reserve each
   `glb-<binding>--<network>` namespace and resource name. Each SCC
   names one ServiceAccount. No token or host network is mounted. Only the
   init and election containers run as root with network administration and
   raw socket privileges. HAProxy runs non-root with low-port binding.
   Restrict both namespace writers and changes to the entire Git layer.

## Shared ingress subnet

By default the frontend subnet must exclude both backend addresses.
Set `sharedIngressSubnet: true` on a network only when both ingresses
share that subnet. On a separate peer segment, `localnet` can name the
mapping on its dedicated OVS bridge instead of using a Linux bridge.
For the machine subnet use a dedicated Linux bridge on the VLAN or
select `bridge: br-ex` with `localnet` set to an existing OVN bridge
mapping name. The latter creates a secondary Localnet CUDN scoped to the
GLB namespace with IPAM disabled. The mapping must expose the untagged
machine segment as seen at br-ex. Never transfer the uplink to a Linux
bridge. Verify peer traffic, gratuitous ARP, IP movement and return paths
in isolation before serving traffic. A successful render cannot prove them. The init container pins both ingress destinations to the IPv4
gateway on `eth0` before adding the connected route on `net1`. It verifies
both routes and refuses startup if either is missing. Test access from the
primary pod network to both routers and check return paths before advertising.

HAProxy selects the configured VIP and TLS SNI, then forwards the original
TCP stream to port 443. Each ingress receives the original SNI and HTTP Host.
The health probe has a separate TLS session and sends the configured host.

## One peer address for several VLANs

Each entry under `networks` defines a peer network. Its pods use `net1`
for all VRRP messages. A VIP uses that link unless `networkRef` names
an additional entry in the same group's `vipNetworks`. For example, add
the following fields beside the peer network's bridge, CIDR and gateway.

```yaml
vipNetworks:
  services:
    bridge: br-services
    cidr: 203.0.113.0/24
    gateway: 203.0.113.1

virtualIPs:
  public:
    address: 203.0.113.40
    networkRef: services
```

Provide one dedicated Linux bridge per additional segment on every
participant. Keepalived tracks the VIP link and assigns the floating
address there only while elected. No permanent pod IP is needed on that
link. Source routing tables 121 through 136 send replies through the
corresponding gateway. Reserve VRIDs on the peer subnet, even for VIPs
on different VLANs. Verify link loss, gratuitous ARP and return traffic on
every segment. Peer reachability alone cannot prove a remote client path.
Use separate bindings when applications need independent failure domains.

## Independent bindings

Use one `AddonBinding` for a group of VIPs that can share image pins,
participant nodes and Git ownership. Each network in that binding gets its
own pods. For separate production and non-production workloads on the same
cluster pair, create two bindings with distinct `metadata.name` values.
Use at most 26 characters per binding so `global-load-balancer-<binding>-proxy`
fits Helm's 53-character release name limit. Bindings may reuse network
names and physical machines. Namespace, security grant, workload and Git
identities include the binding name. Names containing `--` use a stable
hash in the resource prefix to avoid ambiguous names.

List only participating nodes in `sites`. Reserve one static IPv4 address
per node, network and binding. Keepalived uses unicast peers. There is no
dynamic allocation. On a shared VLAN reserve distinct participant IPs,
VIPs and VRRP IDs across bindings. A shared bridge does not isolate
network traffic. Use separate VLANs when that isolation is required.

The binding name is part of the Git path and the default VRRP ID.
Treat renames as replacement. Before activating a new binding, withdraw
any old deployment that owns its addresses. Pruning is disabled.

## Inputs and ownership

| Input | Meaning |
| --- | --- |
| `sites` | Two maps keyed by the exact target names, one cluster per site. Each provides a private ingress address and `nodes` keyed by distinct Kubernetes node names. Each node maps every network name to its stable address. |
| `networks` | Each peer network names a bridge, CIDR, gateway, `virtualIPs` and optional `vipNetworks` and `applications`. Up to 32 nodes per site and 64 VIPs per network. |
| `distribution.policy` | Default `balanced` spreads preferred owners by node load then site load. `weighted` assigns larger VIP weights first. `manual` requires a complete ordered list of node names in each VIP's `order`. |
| `distribution.rebalance` | Default `delayed` allows preferred owners to preempt after `delaySeconds` (300 by default) plus a deterministic 0–29 second offset. `immediate` uses ordinary preemption. `manual` keeps the surviving owner until withdrawal. |
| `virtualIPs` | Each key identifies a VIP with an `address`, optional `routerID` and placement `weight` or manual `order`. Reserve distinct VRIDs on the VLAN, including other appliances. Explicitly set an ID if generated IDs collide. |
| `images` | Each of `proxy` and `router` requires `repository`, `version` and `digest`. |

Preview with `bootwright apply --kind AddonBinding --name edge --dry-run`.
The controller seeds the chart and both overlays. Git owns all subsequent
configuration. When enrolling a server, add its addresses to both overlays
before expecting a pod. A DaemonSet selects only enrolled node identities.
Each network has an independent election per VIP. The chart ranks local
backups first and balances the surviving site's takeover preferences.
These are election preferences. Runtime owners can differ after failures.

## Git-only changes

In the layer's `global-load-balancer-<binding>/common/proxy` directory, add one file
such as `applications/blue/catalog.yaml` for a new application on network
`blue`. Change an existing seeded application in both cluster overlays
or move it into a shared file in the same commit.

```yaml
virtualIPRef: public
host: catalog.blue.example.com
mode: activeActive
healthPath: /ready

destinations:
  ocp-east: 70
  ocp-west: 30
```

The weights here allocate connections among healthy backends. A
`singleActive` application admits new connections only when exactly one
destination passes the HTTPS readiness check. Require an authoritative
active-role endpoint and independent write fencing. Readiness is sampled,
and existing sessions can outlive a transition. ACM and the storage
provider own recovery, relocation and fencing.

Run `python3 -I common/proxy/verify.py` from the add-on folder in the
GitOps checkout with Helm and PyYAML. It compares both overlays per
binding, renders both targets, lists each VIP's preference order and
checks reservations across sibling GLB folders. Check other repositories
and external devices separately. Pin the reviewed
checker in CI. Review the rendered resources and run HAProxy and Keepalived
configuration checks using the approved images. Promote the same revision
to both sites, staggering disruptive infrastructure changes. Argo CD
reconciles the resources. ConfigMap projection eventually delivers route
changes. HAProxy validates and reloads them while draining old workers.
New workers start backends down until health checks succeed. Allow for a
brief gap for new connections. The election pods stay in place during
route-only changes.

## Upgrade the runtime images

Seed both pins in `spec.inputs.values.images`. After handoff edit
`global-load-balancer-proxy.images` in both
`global-load-balancer-<binding>/clusters/<cluster>/proxy/values.yaml` files in one
review. Select `proxy` for HAProxy or `router` for Keepalived and its init
container. Use a registry path without a tag, a quoted version tag starting
with a digit or `v` and a digit, and the corresponding `sha256:` digest.
Verify that the registry resolves the tag to the approved digest. The pod
uses `repository:version@digest`. Changing the tag alone leaves the same
binary running after rollout.

Run the two-overlay check above. Sync one site first, wait for the DaemonSet
rollout, check ownership and test traffic before syncing its peer. Each
DaemonSet replaces at most one pod at once. Priorities stay fixed, but
elections during restart can interrupt connections. Revert both pins in
Git to roll back. Keep the last approved builds available for recovery.
The add-on package version changes independently of these runtime pins.

## Operation and recovery

Set `monitoring: true` on an individual network for a PodMonitor.
This needs the OpenShift user workload monitoring stack, an IPv4 pod IP
and HAProxy built with Prometheus support. Metrics bind the primary pod
address only. Allow the monitoring namespace through the primary policy.

Verify every DaemonSet has the expected number of available pods. Check
the pod logs, secondary addresses and actual VIP owner from outside
each site. Probe the shared hostname and confirm traffic reaches the
authorized backend. Alert on missing or duplicate owners, failed checks,
rejected reloads and degraded redundancy. Run pod, node and site loss
drills and test the loss of GitLab and both management hubs.

The election container starts in FAULT and monitors the local HAProxy
listener every two seconds. Three consecutive good probes enable the
election. Three failures withdraw the VIPs through Keepalived file tracking.
Loss of one backend changes only that application's eligibility.

VRRP provides no quorum. Isolation can create two owners. Confirm the
site isolation procedure before enabling protected traffic. Do not
promote a writer or infer storage safety from VIP ownership. Recover
application authority separately, isolate the stale advertiser, verify a
single owner and only then restore traffic. Failing over a VIP can reset
connections.

To roll back, revert the reviewed Git change and verify native health on
both sites. To retire a network, first drain traffic and withdraw DNS, then
coordinate both sites. Pruning is disabled. Verify all advertisements
have stopped before releasing IPs or explicitly removing obsolete
ConfigMaps, attachments, SCCs and dedicated namespaces. The administrator
retains the physical bridges, DNS records and network reservations.
