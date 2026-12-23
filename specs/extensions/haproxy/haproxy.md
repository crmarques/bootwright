# HAProxy

- **Extension:** `haproxy` (rules `HAPROXY-n`, codes `haproxy.*`)
- **Implements:** `LoadBalancer`
- **Owns:** Balancing cluster endpoints with HAProxy on one Machine, or on
  several that share addresses with keepalived
- **Related:** the extension `host-services`, `infra/services.md`
- **Background:** `knowledge_base/services/vrrp-keepalived.md`

## Model

A `LoadBalancer` with `extension: haproxy` is one HAProxy container in TCP mode
on each Machine of `machineRefs`. It listens on the port of each declared
frontend.

| `machineRefs` | Addresses | When a Machine fails |
| --- | --- | --- |
| One Machine | They are its own. | Nobody forwards until it is back. |
| Two or more | They are **virtual**: no Machine has them as its own. A second container, keepalived, puts all of them on one Machine at a time. | Another Machine takes them within seconds. Open connections end, and clients connect again. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: LoadBalancer
metadata:
  name: front

spec:
  extension: haproxy

  bindAddresses:
    - address: 192.0.2.10

  machineRefs:
    - lb-01
    - lb-02

  frontends:
    - name: api
      port: 6443
      healthPath: /readyz
      machines:
        - cp-01
        - cp-02
        - cp-03

  config:
    keepalived:
      virtualRouterID: 51
```

The extension `host-services` runs the containers, opens the firewall and
removes everything again (HOST-SERVICES-1 to HOST-SERVICES-7). This extension
holds only what is special for HAProxy and keepalived.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Configure HAProxy | `haproxy.cfg`, checked with `haproxy -c` | [HAProxy configuration manual](https://docs.haproxy.org/3.0/configuration.html) |
| Share the addresses | `keepalived.conf`, checked with `keepalived --config-test` | [keepalived.conf(5)](https://github.com/acassen/keepalived/blob/master/doc/man/man5/keepalived.conf.5.in), [active/standby clustering](https://www.haproxy.com/documentation/haproxy-enterprise/administration/high-availability/active-standby/) |
| Listen on an address that another Machine holds | `net.ipv4.ip_nonlocal_bind`, `net.ipv6.ip_nonlocal_bind` in a file below `/etc/sysctl.d` | [active/standby clustering](https://www.haproxy.com/documentation/haproxy-enterprise/administration/high-availability/active-standby/) |
| Let the Machines hear each other | The protocol `vrrp` in the firewall service (`firewall-cmd --add-protocol`) | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |

## Rules

### One Machine or several

- **HAPROXY-1** With one Machine, each bind address MUST be an address of that
  Machine (SERVICES-9), and `config.keepalived` is refused. With two or more,
  `config.keepalived` is required and each bind address is virtual. `validate`
  MUST refuse with `input.invalid` a wildcard address there, an address that a
  Machine declares as its own, and two load balancers that share a Machine and
  a `virtualRouterID`.
- **HAPROXY-2** With two or more Machines, the implementation MUST run
  keepalived beside HAProxy on each, on the network of the Machine, with only
  the rights that change addresses and send VRRP (`NET_ADMIN`, `NET_RAW`). All
  bind addresses move together. The configuration holds these values:

  | Setting | Value | Why |
  | --- | --- | --- |
  | `state`, `nopreempt` | `BACKUP` on every Machine | A Machine that comes back does not take the addresses again. So one failure cuts connections once, not twice. |
  | `priority` | Falls in the order of `machineRefs` | It decides only when several start together. |
  | `unicast_src_ip`, `unicast_peer`, `check_unicast_src` | The addresses of the Machines | It needs no multicast in the network, and ignores packets of anyone else. |
  | `track_script`, without a weight | Asks the HAProxy on the same Machine each second, over its `stats socket` in the service directory and never through a bind address. Two failures give the addresses up. | A Machine whose HAProxy hangs holds no address. A bind address would lead to the holder, or at the first start to nobody. |
  | `virtual_ipaddress`, `virtual_ipaddress_excluded` | Every bind address, the second for the other IP family | One group holds only one family. |

- **HAPROXY-3** Before it first puts a virtual address anywhere, Bootwright MUST
  prove on each Machine that an interface has an address in the network of that
  virtual address, else it blocks with `services.bind-address-unassigned`. It
  also asks the network. When something that is no Machine of this object
  answers for the address, it blocks with `haproxy.address-in-use`.
- **HAPROXY-4** HAProxy listens on the virtual addresses on every Machine, also
  where they are not. The kernel setting that this needs MUST stand in a marked
  file of its own, and the plan names it. A removal first sets
  these two keys alone (`sysctl -w`): to the value that another file of the
  sysctl configuration gives them, else to `0`, the default of the kernel. Then
  it deletes the file.
- **HAPROXY-5** With two or more Machines, the implementation MUST open the
  firewall on each of them, whether or not it holds an address now. The ports
  are opened in the zone of the interface that HAPROXY-3 found. The protocol
  `vrrp` is opened in the zone of the interface that leads to the other Machines
  (`unicast_src_ip`). So a Machine that takes over is reachable at once.

### Health, changes and observation

- **HAPROXY-6** For several Machines, `observe` MUST answer with the first row
  that holds. Foreign and absent parts follow SERVICES-71.

  | It finds | Answer |
  | --- | --- |
  | A Machine does not answer. | `unknown`, which names it. The others go on serving. |
  | On a Machine a container is missing or stopped, or its HAProxy fails its check. Or no Machine holds the addresses. Or a Machine that left `machineRefs` still has a part of this object. | `partial`. The next `act` starts what does not run and restarts what fails its check. When all run and nobody holds the addresses, it restarts keepalived. |
  | More than one Machine holds an address, or an address gives no answer. | `unknown`, which names the Machines. |
  | One Machine holds all addresses, and each answers. | `present` |
- **HAPROXY-7** `act` MUST change one Machine at a time: first those that hold
  no address, the holder last, and the next only after HAProxy and keepalived
  answer on the one before. So a change moves the addresses at most once, and
  the plan says that open connections then end.
- **HAPROXY-9** When `machineRefs` changes, `act` MUST follow this order, so
  that at no moment two Machines hold an address:

  1. Repair the Machines that stay. When there are any, go on only after one of
     them passes its check.
  2. Stop keepalived on each Machine that left the list.
  3. Give the Machines that stay the new `unicast_peer` list, as HAPROXY-7
     states.
  4. Start both containers on each new Machine.
  5. Remove the other parts on each Machine that left.

  The addresses can be without a holder for some seconds, and the plan says so.
  When no Machine stays, nobody serves until step 4 is done, and the plan names
  that interruption. After a cut, `act` starts again at the first of these
  steps.
- **HAPROXY-8** HAProxy MUST send no new connection to a target that fails its
  check: a TCP connection, or with `healthPath` a `GET` of that path over HTTPS
  (`option httpchk`). The check does not verify the certificate of the target.
  It reads only the status, and the clients verify the target themselves,
  because HAProxy does not open their TLS.

**A Machine that is lost for good.** While it is declared and does not answer,
Bootwright changes nothing of the load balancer. Take it out of the input files,
put another one in its place in `machineRefs`, run `forget` for the lost
Machine, and then `apply` (SERVICES-75). Make sure first that it is off: a
Machine that still runs without Bootwright can hold the address too. The other
Machine serves, except for some seconds while it learns the new group
(HAPROXY-9).

**Two holders are possible** in one case: when the Machines no longer hear each
other but the clients still reach both, both hold the addresses until the
network is whole again. Both forward to the same targets, so this harms no data.
Connect the Machines through the same network as the addresses.

A `virtualRouterID` must be free in the networks of the addresses, also among
the VRRP groups of other objects, such as the `ingress` service of a storage
cluster, and among those that others run there. `validate` compares only load
balancers that share a Machine (HAPROXY-1), and Bootwright cannot see the groups
of others.

### Ownership proof

The containers, their units, the service directory and the firewall service are
the parts of `host-services`, on each Machine.

| Native object | Proof | What absent means |
| --- | --- | --- |
| File below `/etc/sysctl.d` | The owner mark in it | Positive answer that no such file exists. |
| Virtual address | The keepalived of this object holds it | No Machine of `machineRefs` has the address. |

## Without Bootwright

The service lives like every service of `host-services`. Its spec says how to
start, stop, upgrade and restore a container. Keepalived goes on without the
controller.

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| HAProxy | `systemctl start`, `stop` and `restart` of the unit | Nothing to renew | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart`, one Machine after the other | The unit file and `haproxy.cfg` from your copy, then the same two commands |
| keepalived | The same. A stop moves the addresses to another Machine. | Nothing to renew | The same, the holder last | The unit file and `keepalived.conf` from your copy |

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `haproxy.address-in-use` | blocked | HAPROXY-3 | Choose a free address, or remove it from the host that answers. The message names its hardware address. |

## Kinds

- `LoadBalancer`: `LoadBalancer/implementation.yaml`
