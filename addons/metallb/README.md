# metallb

Installs the MetalLB Operator, one instance and layer-2 address pools. Then a Service of
the type `LoadBalancer` gets an address of the machine network. It delivers
`loadBalancer`.

| Step | Does |
| --- | --- |
| `operator` | Namespace `metallb-system`, OperatorGroup, Subscription |
| `approve` | Approves exactly `startingCSV`, then waits for the CRD |
| `instance` | `MetalLB` `metallb`. Its webhook checks the pools. |
| `pool` | One `IPAddressPool` and one `L2Advertisement` per entry of `pools` |

## What must exist before

- The catalog of `catalogSource` offers the package `metallb-operator` in `channel`,
  with `startingCSV`.
- Free addresses in the machine network. Nothing checks them: no address of a pool may
  be that of a node, of `endpoints` of a cluster, or in a DHCP range.

With `autoAssign: false`, a Service gets an address only when it asks for the pool, with
the annotation `metallb.io/address-pool`.

## Limits

- One node answers for each address. When it fails, another one takes over in some
  seconds.
- An address is announced on all interfaces of that node.
- Layer 2 only, no BGP.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OLM and Kubernetes keep it running. |
| Renew | Nothing |
| Upgrade | Change `channel` and `startingCSV` in the folder of the cluster in Git. Then approve the new plan: `oc patch installplan <name> -n metallb-system --type merge -p '{"spec":{"approved":true}}'`. `UpgradePending` is normal until then. |
| Change a pool | A commit. A Service keeps its address as long as a pool holds it. |
| Restore | The same content from Git. Services can get other addresses, unless they name one with `metallb.io/loadBalancerIPs`. |

Vendor: [Load balancing with
MetalLB](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/ingress_and_load_balancing/load-balancing-with-metallb).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. After a removal, every
Service of the type `LoadBalancer` has no address any more. The CRDs stay.

## Not proved yet

Channel and CSV come from vendor documents. This package never ran on a cluster.
