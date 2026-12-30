# global-load-balancer

One address for the applications of several clusters. DNS leads each name there, and
HAProxy sends it to the cluster that has the application now. keepalived keeps the
address alive. It delivers `globalLoadBalancer` with the output `address`.

Bind it to **every** cluster that shares the address, with the same inputs:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: AddonBinding
metadata:
  name: applications

spec:
  addon: global-load-balancer

  targets:
    kind: KubernetesCluster
    names:
      - apps-east
      - apps-west

  gitOps:
    repositoryRef: base

  inputs:
    values:
      address: 192.0.2.10
      subnet: 192.0.2.0/24
      gateway: 192.0.2.1
      bridge: br-services
      routerID: 77

      clusters:
        apps-east:
          ingress: 198.51.100.10
          peers:
            - 192.0.2.11
            - 192.0.2.12

        apps-west:
          ingress: 198.51.100.20
          peers:
            - 192.0.2.21
            - 192.0.2.22

      applications:
        - host: git.example.test

        - host: shop.example.test
          path: /health

      # Only with a gateway that finds its applications itself, as in a service mesh.
      domains:
        - domain: mesh.example.test

          gateways:
            apps-east: 198.51.100.11
            apps-west: 198.51.100.21

      proxyImage: registry.example.test/haproxy@sha256:<digest>
      keepalivedImage: registry.example.test/keepalived@sha256:<digest>

    secrets:
      trustBundle: internal-ca-bundle
```

| Step | Does |
| --- | --- |
| `names` | The program `check-names.py`: every name and every domain leads to `address`, and no address has two uses. It changes nothing. |
| `balancer` | The namespace `global-load-balancer` with one pod for each entry of `peers`, each on another node |
| `trust` | The authorities of `trustBundle` as the Secret `trust`. The pods wait for it. |
| `answers` | The program `check-address.py`: every balancer here is ready, and `address` answers. It changes nothing. |

## A list of names, or a domain

| | `applications` | `domains` |
| --- | --- | --- |
| For | Applications behind the ingress of the cluster, such as GitLab | Applications behind a gateway that also reaches those on the other clusters, such as [the one of a service mesh](../service-mesh/README.md#how-users-reach-an-application) |
| A new application needs | An entry here, and its route | Only its route at the gateway of each cluster |
| The balancer asks | Each cluster for each name | Each gateway for a certificate that is valid for `balancer-check.<domain>`. Every name below the domain has the same one. |
| A connection goes to | A cluster that has the application | The gateway of the cluster whose balancer has the address. To the one of another cluster only when this gateway shows no valid certificate. |
| No copy runs | The connection is closed | The gateway answers, usually with 503 |
| Nobody knows the name | The connection is closed | The gateway answers, usually with 404 |

A name in `applications` counts first. But give it no name below a domain: a browser that has
a connection to the gateway uses it for this name too, because the certificate fits, and gets
a 404. The domain itself, here `mesh.example.test`, does not go to the gateway.

## What must exist before

- **One layer-2 network that reaches every cluster**, also between the sites. It is the
  network of `address`. With a routed network between the sites this add-on does not
  work.
- In this network the switches let through VRRP (IP protocol 112) between the `peers`,
  and an address that moves from one port to another one (gratuitous ARP).
- **Nobody else in this network.** Whoever is there can take the address and answer the
  clients. Give it a VLAN of its own, without virtual machines.
- The bridge `bridge` on the nodes of each cluster, made by the install, as for
  [guest-bridge](../guest-bridge/README.md), and OpenShift Virtualization, which shows
  the bridges of a node to the scheduler. A balancer without such a node stays
  `Pending`.
- Free addresses: `address` and one for each balancer. No DHCP range and no pool of
  MetalLB holds them.
- A `routerID` that nothing else uses for VRRP there, such as a router or the `ingress`
  service of Ceph.
- A DNS record that leads to `address`, for each name and for `*.<domain>` of each domain.
- On each cluster, a route for the name with a certificate that `trustBundle` signs. On a
  cluster without the application the route can be missing.
- For a domain, a gateway on each cluster, at an address that stays, with a certificate for
  `*.<domain>` that `trustBundle` signs. It can come later than the balancers. Until then,
  the connections are closed.
- Images with HAProxy 2.8 or later and bash, and with keepalived, iproute and bash. The
  release of OpenShift has both: `oc adm release info --image-for=haproxy-router` and
  `--image-for=keepalived-ipfailover`.

## What a client notices

These times were measured with real HAProxy and keepalived on one computer, not on a
cluster.

| Event | New connections work again after about |
| --- | --- |
| The application moved to another cluster and runs there | 3 seconds |
| HAProxy, keepalived or the whole site of the holder is gone | 3 seconds |
| HAProxy hangs, or the holder reaches no cluster any more | 6 to 10 seconds |
| The pod is stopped in order, as in an upgrade | 1 second |
| The gateway of a domain is gone on the cluster that has the address | 5 seconds, or 9 when its address does not even refuse |
| A name was added | No break. The name works after about 4 seconds, plus up to a minute until the cluster gives the change to the pods. |

Connections through the holder end when it goes, and clients connect again. After a
change of the names, an old connection ends after one hour at the latest.

## See who has the address

Do this after the build, and when something is wrong. Look at every balancer of
**every** cluster:

```
oc exec -n global-load-balancer balancer-0 -c keepalived -- ip -4 -o address show dev net1
```

| Balancers with the shared address, in all clusters together | Means |
| --- | --- |
| One | As it should be |
| One in each cluster | VRRP does not get through between the sites. Bootwright cannot see this: each cluster answers. |
| None | No balancer reaches a cluster, or none is in the network. `oc logs` of the containers `join`, `haproxy` and `keepalived` say which. |

## Limits

- **An application that runs twice gets clients in both places**, also when a lost site
  comes back with its old copy. For one that may only write in one place, such as
  GitLab, clean the old copy up before its site gets its network back.
- An application of the list without a running copy means a connection that is closed, and
  no page with an error. An expired certificate looks the same.
- **The balancer does not see whether a gateway reaches the other cluster.** When it does
  not, it still counts, and an application that runs only there answers 503. One that runs
  on both can lose requests ([more](../service-mesh/README.md#how-users-reach-an-application)).
  You can send everybody to the other gateway: see the table below.
- A cluster counts as without the application when it answers 404. When yours answers
  404 for `/`, give another `path`.
- With HTTP/2, a browser can use one connection for two names that share a wildcard
  certificate, and then asks the wrong cluster. OpenShift has HTTP/2 off for routes
  without a certificate of their own. Give each application its own certificate.
- An application sees the address of the balancer and not that of its client.
- Only HTTPS, found by its name. Port 80 leads to HTTPS. No SSH and no other protocol.
- IPv4 only, and one shared address.
- **When the network between the sites breaks, each site has a holder** (VRRP has no
  majority). Clients reach the one on their side. It protects no data: that is the work
  of the storage and of the product that moves the application.
- The balancer cannot see whether a cluster that was cut off still serves an
  application. Cut a lost site off first, then move the application.
- The holder works as long as it reaches one cluster. The applications of another
  cluster, which only it cannot reach, are gone until it reaches them again.
- After the loss of a node, its balancer comes back with the node, or after somebody
  removes the node from the cluster.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | OpenShift starts the pods. |
| Add a name | First the DNS record, then `applications` in the folder of **every** cluster in Git, in one commit |
| Send a domain to one cluster only | Take the other gateways out of its `gateways`, in the folder of **every** cluster. What runs only where the last gateway does not reach is then gone. |
| See whether a gateway counts | `oc logs -n global-load-balancer balancer-0 -c haproxy` has a line `domain:<domain>/<cluster> is DOWN` with the reason, or `is UP` |
| Renew the authorities | Put the old **and** the new ones into `ca.crt` of the Secret `trust`, on every cluster. Take the old one out only when every certificate comes from the new one. Else all names stop within seconds. |
| A pod is not ready | `oc logs` of `haproxy` says it when a new configuration or `ca.crt` is refused. The last good one works on. Correct it before a node restarts: a new pod has no good one. |
| Upgrade | Change the images in the folder of one cluster, look at it, then the other one |
| Look at it | `oc logs -n global-load-balancer balancer-0 -c haproxy`, and `-c keepalived` for who holds the address |
| Restore | The content from Git, and the Secret `trust` from your own copy |

Vendor: [HAProxy](https://docs.haproxy.org/2.8/configuration.html),
[keepalived](https://keepalived.readthedocs.io/en/latest/). Red Hat describes IP failover
only [inside of one
cluster](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/configuring_network_settings/configuring-ipfailover).
Ask there whether your support covers one address over two clusters.

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. When it is removed from one
cluster, the balancers of the others hold the address alone. Take the cluster out of
`clusters` there afterwards. With the last one, no name works any more.

## Not proved yet

This package never ran on a cluster. HAProxy 3.0 and keepalived 2.2 ran with exactly
these files in network namespaces of one computer, with two fake clusters: failures,
moves, changes and a broken link between the sites. Look at these first on real
clusters:

- That the pods start under their `SecurityContextConstraints`, with the network `net1`
- That the switches between the sites carry VRRP and gratuitous ARP
- That the image of the release has all named programs, and HAProxy 2.8 takes this
  configuration
- That the ingress of a cluster answers 503 or 404 for a name without a running
  application
- A domain with the real gateway of a mesh. The gateway in the trial was a fake one with a
  certificate for `*.<domain>`.
- That a node with the bridge offers `bridge.network.kubevirt.io/<bridge>` to a pod that
  is no virtual machine
