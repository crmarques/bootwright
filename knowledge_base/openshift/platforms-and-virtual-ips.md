# The agent installer refuses a platform, a virtual IP or a load balancer

- **Rules:** OPENSHIFT-5, OPENSHIFT-6, OPENSHIFT-23, OPENSHIFT-70
- **Source:** read in the installer, assisted-service and agent sources (main);
  the last point seen in an earlier build
- **Code on main:** `internal/providers/openshift.go`

- A single-node cluster (one control-plane node, no compute) is accepted only
  with the platform `none` or `external` and OVNKubernetes. The refusal reads
  `Only platform none and external supports 1 ControlPlane and 0 Compute
  nodes`.
- On `baremetal`, `apiVIPs` and `ingressVIPs` are required. Each list holds at
  most two addresses inside a machine network. The API address may equal the
  ingress address only when `loadBalancer.type` is `UserManaged`.
- The 4.20 to 4.22 branches of the agent installer never forward
  `platform.baremetal.loadBalancer`: `UserManaged` is dropped and keepalived is
  deployed anyway. The development branch forwards it. So an external load
  balancer means the platform `none`.
- `none` and `external` are user-managed networking. They need external DNS,
  reverse records and a layer-4 load balancer on 6443, 22623, 443 and 80. The
  assisted DNS validations run for them.
- The installer's own keepalived uses unicast peers with `advert_int 1`.
- The assisted agent checks that each virtual IP is free with
  `nmap -sn -n -oX - <vip>`.
- A virtual IP that the installer owns must not be set on any host.
- An address that a load balancer holds needs an interface that answers ARP for
  it. Binding HAProxy to the address alone left it unreachable.

Virtual machine platforms: [virtual machines as
nodes](virtual-machines-as-nodes.md).
