# The agent installer refuses a platform, a virtual IP or a load balancer

- **Rules:** OPENSHIFT-70, OPENSHIFT-22, CLUSTERS-5, CLUSTERS-33
- **Source:** read in the sources of the installer, assisted-service and the agent
  (`main`); "seen" was seen in an install
- **Code on main-v3:** `internal/providers/openshift.go`

- One member alone: only the platform `none` or `external`. The refusal says
  `Only platform none and external supports 1 ControlPlane and 0 Compute nodes`.
- `baremetal` needs `apiVIPs` and `ingressVIPs`, two different addresses inside a
  machine network.
- The installer checks late with `nmap -sn` that they are free. Look yourself before the
  image is built. No host may have such an address already.
- **An external load balancer is dropped without a word.** The agent installers 4.20 to
  4.22 do not pass on `platform.baremetal.loadBalancer`, and keepalived starts anyway.
  Only the platform `none` works with one. Bootwright does not support it.
- `none` needs DNS, reverse records and a load balancer on 6443, 22623, 443 and 80.
- The keepalived of the installer uses unicast and `advert_int 1`.
- `provisioningNetwork: Disabled` for `baremetal`. No login of a hardware controller
  goes into the configuration.
- Ask names through the resolver of the system (`getent`), not a DNS library (seen).

**Not proved: `baremetal` on guests of KubeVirt.** The oldest code line used `none`
there. Only `baremetal` lets the cluster hold the virtual IPs itself. Build one such
cluster before all others. More: [virtual machines as
nodes](virtual-machines-as-nodes.md).
