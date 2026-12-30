# service-mesh

Installs Red Hat OpenShift Service Mesh in ambient mode: a proxy on each node, and none in
the pods of the workloads. It is ready for one mesh over several clusters. The add-on
[service-mesh-peers](../service-mesh-peers/README.md) then connects them. It delivers
`serviceMesh`.

| Step | Does |
| --- | --- |
| `namespaces` | `istio-system`, `istio-cni` and `ztunnel` for the mesh, and the empty `service-mesh-check` for the proof of `service-mesh-peers`. The cluster is a network of its own in the mesh. |
| `identity` | The authority of this cluster as `Secret/cacerts` in `istio-system`. It never goes to Git. |
| `operator`, `approve` | The operator in the namespace `servicemesh-operator`, in exactly one version. |
| `mesh` | `Istio`, `IstioCNI` and `ZTunnel`, each with the name `default`. |
| `gateway` | The way of the other clusters into this one, at port 15008 of an address of `addressPool`, with two pods. And the rule that every connection in the mesh proves who asks. |

## What must exist before

- An authority for each cluster, signed by one root for the whole mesh. Bootwright makes
  both:

  ```yaml
  apiVersion: bootwright.io/v1alpha1
  kind: Secret
  metadata:
    name: mesh-root

  spec:
    type: tlsCertificate

    generate:
      authority: true
      commonName: Example mesh
      validityDays: 7300
  ---
  apiVersion: bootwright.io/v1alpha1
  kind: Secret
  metadata:
    name: mesh-east

  spec:
    type: tlsCertificate

    generate:
      authority: true
      issuerRef: mesh-root
      commonName: Example mesh, ocp-east
  ```

  Every cluster has another one, so use one binding, with an entry in `overrides` for each
  cluster. The key of the root never leaves the controller. It lasts longer than the others,
  because a running mesh takes no other root. An authority ends with its root at the latest.
- The cluster was installed with `gatewayConfig.routingViaHost: true`. Without it, the looks
  of a node at its pods fail as soon as these join the mesh.
- No node with RHEL 10 or RHEL CoreOS 10. For those, `Istio` and `IstioCNI` need
  `values.global.nativeNftables: true`, which this add-on does not set.
- A pool of the add-on `metallb` with the name `addressPool`. The nodes of the other clusters
  reach port 15008 of its addresses.
- No other Istio on the cluster. The one that OpenShift installs for a `GatewayClass` of its
  own is separate and can stay.

## How a workload joins

This is content of the workload, not of this add-on:

| Want | Do |
| --- | --- |
| The pods of a namespace join | Label the namespace `istio.io/dataplane-mode: ambient` |
| Another cluster reaches a Service | Label the Service `istio.io/global: "true"`, on every cluster |
| A cluster without pods for it reaches it too | Create the namespace and the Service there, without `selector` |
| Only some may ask | An `AuthorizationPolicy` with their service accounts, the same on every cluster |
| Something outside of the mesh must reach a workload | A `PeerAuthentication` with `PERMISSIVE` in its namespace |

## How users reach an application

Users come in through a gateway. It is content of yours too, in Git: one `Gateway` for each
domain, and a route for each application. The gateway sends a request to a copy of the
application on any cluster of the mesh, so it does not matter which gateway takes it. The
add-on [global-load-balancer](../global-load-balancer/README.md) gives the gateways of all
clusters one address, with an entry in its `domains`.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: users
  namespace: mesh-users

spec:
  gatewayClassName: istio

  infrastructure:
    annotations:
      metallb.io/address-pool: services
      # Another one on each cluster. The balancer names it.
      metallb.io/loadBalancerIPs: 198.51.100.11

    # For two pods. Copy the ConfigMap of `k8s/gateway/` with this name in all its places.
    parametersRef:
      group: ""
      kind: ConfigMap
      name: users

  listeners:
    - name: https
      port: 443
      protocol: HTTPS
      hostname: "*.mesh.example.test"

      tls:
        certificateRefs:
          - name: mesh-users

      allowedRoutes:
        namespaces:
          from: Selector

          selector:
            matchLabels:
              users: mesh
```

- **Certificate:** one for `*.mesh.example.test`, as a `kubernetes.io/tls` Secret in this
  namespace on each cluster, for example from cert-manager. It does not go to Git. With it, a
  new application needs none of its own.
- **On every cluster the same,** also where no copy runs: the `HTTPRoute` of an application
  with `users` as its parent, its namespace, and its Service with the label
  `istio.io/global: "true"`. A gateway without the route answers 404, although the application
  runs on the other cluster.
- **Rules:** an `AuthorizationPolicy` of the application also names the service account
  `users-istio` of `mesh-users`. That is who asks now.
- **No copy that it reaches:** the gateway answers 503. By itself, it shares the requests out
  over all copies of all clusters. A `DestinationRule` can prefer the own cluster, and leave
  copies out that fail
  ([how](https://istio.io/latest/docs/ambient/install/multicluster/failover/)).

A gateway finds the copies on other clusters only with the switch
`AMBIENT_ENABLE_MULTI_NETWORK_INGRESS`. Istio itself has it off. This add-on sets it, as the
steps of Red Hat do for a mesh over several clusters, which is generally available since
Service Mesh 3.5. The tables of supported features do not name the switch.

Leave these outside of the mesh: the Git server, Argo CD, the hubs, storage, cert-manager and
the scanner of the security center. They must work before the mesh does, or bring their own
encryption.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator and Kubernetes keep it running. |
| Renew | Istio renews the certificates of the workloads by itself, but not its authority. `bootwright secret list` shows when that one ends. Before that, declare another Secret with the same `issuerRef`, and run `bootwright secret generate`. Then write its parts (`bootwright secret reveal`) into `Secret/cacerts`. Istio takes them while it runs. Name the new Secret in the binding and run `bootwright capture`, so that a rebuild takes it too. |
| Upgrade | One cluster after the other. First the operator: change `channel` and `startingCSV` in Git, and approve the plan: `oc patch installplan <name> -n servicemesh-operator --type merge -p '{"spec":{"approved":true}}'`. Then `version` in the files of the step `mesh`, to one that this operator knows: `Istio`, then `IstioCNI`, then `ZTunnel`, each one after the last one is ready. With `ZTunnel`, the proxy of each node starts again, which ends its open connections. |
| Restore | The same content from Git, and `Secret/cacerts` before the operator starts |

Vendor: [Red Hat OpenShift Service
Mesh](https://docs.redhat.com/en/documentation/red_hat_openshift_service_mesh/3.5).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. `Istio`, `IstioCNI`, `ZTunnel`
and the namespaces have the options `Prune=false` and `Delete=false`, so Argo CD never
deletes them.

Before `destroy`, take the label `istio.io/dataplane-mode` away from every namespace. Else
its pods send their traffic to a proxy that is gone.

## Not proved yet

This package never ran on OpenShift. Its channel and CSV come from the source of the vendor.
A gateway for users was only read in the documents and the source of the vendor. Ask it for an
application that runs only on the other cluster before users depend on it.
