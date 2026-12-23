# A platform, virtual address or load balancer is refused by the agent installer

Which `platform` the agent installer accepts for a topology, how it treats the API
and ingress virtual addresses, and what an external load balancer needs. The rules are
[OPENSHIFT-S3](../../specs/base/openshift.md#openshift-s3-a-virtual-ip-is-already-in-use)
and
[OPENSHIFT-S15](../../specs/base/openshift.md#openshift-s15-a-single-node-or-a-load-balancer-answers-for-the-endpoints);
the install config is built in
[`openshift.go`](../../internal/providers/openshift.go). Facts were read in the
installer, assisted-service and agent sources at their main branches.

- A single-node cluster (one control-plane node, no compute) is accepted only with
  platform `none` or `external` and OVNKubernetes. The refusal reads `Only platform
  none and external supports 1 ControlPlane and 0 Compute nodes`.
- On `baremetal`, `apiVIPs` and `ingressVIPs` are required: each list holds at most
  two addresses inside a machine network, and the API address may equal the ingress
  address only when `loadBalancer.type` is `UserManaged`.
- The agent installer's 4.20 to 4.22 branches never forward
  `platform.baremetal.loadBalancer`: `UserManaged` is dropped and keepalived is
  deployed anyway. Its development branch forwards it. An external load balancer
  therefore means platform `none`, which is the choice the install config makes.
- `none` and `external` are user-managed networking. They need external DNS, reverse
  records and a layer-4 load balancer on 6443, 22623, 443 and 80, and the assisted DNS
  validations run for them.
- Installer-owned keepalived uses unicast peers with `advert_int 1`. The assisted agent
  checks that each virtual address is free with `nmap -sn -n -oX - <vip>`.
- A load-balancer-held address needs an interface that answers ARP for it: binding
  HAProxy to the address alone left it unreachable in an earlier build. An
  installer-owned address must not be assigned on any host.
