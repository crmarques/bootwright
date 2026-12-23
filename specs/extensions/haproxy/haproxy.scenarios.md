# HAProxy: scenarios

Rules: [HAProxy](haproxy.md).

### HAPROXY-S1 Two Machines share an address

Proves: HAPROXY-1, HAPROXY-2, HAPROXY-4, HAPROXY-5, SERVICES-75.

- Given a `LoadBalancer` with `machineRefs` `lb-01` and `lb-02`, a free bind
  address in their network, and `virtualRouterID: 51`
- When the operator runs `bootwright apply`
- Then HAProxy and keepalived run on both, `lb-01` holds the address, and a
  client reaches each frontend through it
- And the plan names the kernel setting, and on both Machines the firewall
  service holds the ports and the protocol `vrrp`
- When `lb-01` loses its power
- Then `lb-02` holds the address, and a new connection of a client works
- When `lb-01` is back
- Then `lb-02` still holds the address

### HAPROXY-S2 HAProxy stops, the Machine does not

Proves: HAPROXY-2, HAPROXY-6.

- Given the pair of HAPROXY-S1, and an HAProxy on the holder that no longer
  answers
- Then the other Machine takes the address
- And `status` shows the load balancer as `partial`, and the next `apply` starts
  that HAProxy again and does not move the address
- When HAProxy is stopped on both Machines, so that nobody holds the address
- Then the next `apply` starts both, and one Machine takes the address
- When HAProxy hangs on both Machines while its containers run
- Then the next `apply` restarts both, and one Machine takes the address

### HAPROXY-S3 An address that is not free

Proves: HAPROXY-1, HAPROXY-3.

- Given a printer in the network that answers for the declared bind address
- When the operator runs `bootwright apply`
- Then the load balancer is blocked with `haproxy.address-in-use`, which names
  the hardware address of the printer, and nothing starts
- And a bind address that `lb-01` declares as its own, two Machines without
  `config.keepalived`, and one Machine with it are refused with `input.invalid`

### HAPROXY-S5 A Machine is lost for good

Proves: HAPROXY-6, HAPROXY-9, SERVICES-75.

- Given the pair of HAPROXY-S1, and `lb-02` whose disks are destroyed
- When the operator runs `bootwright apply`
- Then the load balancer is `unknown`, the message names `lb-02`, and clients
  still reach it through `lb-01`
- When the operator puts `lb-03` in the place of `lb-02` in the input files,
  runs `bootwright forget --kind Machine --name lb-02`, and then `bootwright
  apply`
- Then `lb-01` knows its new partner before `lb-03` starts, and at no moment two
  Machines hold the address
- When the operator later puts `lb-04` in the place of `lb-01`, which works and
  holds the address
- Then keepalived on `lb-01` stops only after `lb-03` passed its check, `lb-03`
  takes the address, and nothing of the load balancer is left on `lb-01`, also
  when the apply was cut half-way and run again

### HAPROXY-S4 A change moves the address once

Proves: HAPROXY-7, HAPROXY-8.

- Given the pair of HAPROXY-S1 with a frontend for the API of three control
  plane nodes and `healthPath: /readyz`
- When one API server answers `/readyz` with 500
- Then HAProxy sends it no new connection
- When the operator adds a frontend and runs `bootwright apply`
- Then the Machine without the address changes first, the holder second, and
  the address moves at most once
