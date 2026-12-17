# metallb

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

MetalLB gives services of type `LoadBalancer` an address on a bare-metal
OpenShift cluster. This add-on installs it in layer-2 mode.

## What it installs

- Step `operator`: the namespace `metallb-system`, an OperatorGroup for all
  namespaces, and the Subscription `metallb-operator-sub` for the package
  `metallb-operator`. The Subscription is `Manual`. Bootwright approves the
  first install plan only, and only when it installs `startingCSV` from
  `catalogSource` in `channel`.
- Step `instance`: the `MetalLB` resource `metallb` in `metallb-system`.
- Step `pool`: for each entry of `pools`, one `IPAddressPool` with the
  `addresses`, and one `L2Advertisement` of the same name for it. The
  advertisement lists the pool's `interfaces` when it has any, and otherwise
  uses every interface. A pool's `serviceAllocation` goes to its
  `IPAddressPool`.

The `pool` step is a Helm chart. The other two steps are kustomize.

## Inputs

All inputs are values. All of them go to Git, as first values of the step
folders. After the first write, Git owns them. A later change in the binding
is a note, and the change itself is made in Git.

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | Git | The catalog source of the operator, for example `redhat-operators`. A disconnected site names its mirror. |
| `channel` | values | string | yes | Git | The OLM channel of the operator. |
| `startingCSV` | values | string | yes | Git | The operator version that OLM installs first. |
| `pools` | values | addressPools | yes | Git | One to 16 pools, described below. |

A pool has these fields ([PACKAGES-53](../../specs/gitops/packages.md)):

| Field | Required | Meaning |
| --- | --- | --- |
| `name` | yes | The name of the pool and of its advertisement. A DNS label, unique in the list. |
| `addresses` | yes | One to 16 CIDRs or `first-last` ranges. They lie in the pool's Network and hold no machine address, virtual IP or address of another pool. |
| `autoAssign` | no | Whether MetalLB assigns addresses of the pool by itself. Absent means `true`. |
| `networkRef` | no | The `Network` that holds the addresses. Absent, a machine network of the cluster. The Network must be available at the site of every node. |
| `interfaces` | no | The node interface names that announce the pool. Absent, every interface announces it. A pool in a Network that is no machine network of the cluster needs them, and every node declares an address in that Network. |
| `serviceAllocation` | no | The Services that the pool serves by itself: `namespaces`, `namespaceSelectors` and `serviceSelectors`, each at most 16 entries (selectors are `{matchLabels}`). It selects at least one. |

`interfaces` never name `br-ex` or an interface that carries a default route or
an install address. The cluster declares
`ovnKubernetesConfig.gatewayConfig.routingViaHost: true` for them, and
`ipForwarding: Global` for an IPv6 pool. Bootwright does not enable
forwarding on an interface: the [node-networks](../node-networks/README.md)
add-on or the estate's Git owns that, for IPv4 only. An IngressController's
Service takes a pool when a `serviceSelectors` entry matches its label
`ingresscontroller.operator.openshift.io/owning-ingresscontroller`.

No input reaches Bootwright only. The add-on has no playbook and no Secret.

## What it delivers

- The capability `loadBalancer`. It holds when the `MetalLB` resource
  `metallb` has the condition `Available`.
- No outputs.

## What a removal leaves behind

`destroy` removes the Applications of the three steps, and Argo CD removes
what they applied: the pool, the advertisement, the instance and the
namespace. After that, services of type `LoadBalancer` on the cluster have no
address. The CustomResourceDefinitions of MetalLB are not part of the step
folders, so OLM may leave them on the cluster.

## Limits

- Layer 2 only. There is no BGP and no BFD.
- At most 16 pools per cluster, in one binding: the add-on is not repeatable.
- Bootwright reads no interface name from a node. A name that no node has
  announces nothing.
- Bootwright sets no forwarding on an interface.
- The operator is installed for all namespaces.
- Only the first install plan is approved. A later operator upgrade needs a
  new `startingCSV` in Git and a hop ([versions](../../specs/gitops/versions.md)).

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The Subscription package name `metallb-operator`, its default catalog
  `redhat-operators` and `sourceNamespace: openshift-marketplace` come from
  the current product. The real catalog was not read.
- The channel `stable` for `metallb-operator` on OpenShift 4.22 is not
  confirmed. The channel in the example binding is a placeholder and must be
  replaced by one that the catalog offers.
- The CSV `metallb-operator.v4.22.0-202611031655` in the example binding is a
  placeholder. Replace it with a CSV that the catalog offers.
- The OperatorGroup has no `spec` (all namespaces, OLM `AllNamespaces`), as in
  the current product. Check that the MetalLB operator CSV supports that
  install mode.
- The namespace `metallb-system` has no labels, as in the current product. Red
  Hat documents optional labels such as `openshift.io/cluster-monitoring:
  "true"` for it. Check whether the operator needs them.
- The CRD names `metallbs.metallb.io`, `ipaddresspools.metallb.io` and
  `l2advertisements.metallb.io` and the condition `Available` on `MetalLB`
  come from the current product and are not confirmed on a cluster.
- `L2Advertisement` accepts `interfaces` and `IPAddressPool` accepts
  `serviceAllocation` with `namespaces`, `namespaceSelectors` and
  `serviceSelectors` as written. This comes from the current product.
- A pool on a secondary network answers on the named interfaces only when the
  node carries an address in that network and forwards between its interfaces.
  Nothing in the package proves this on a cluster.
- `metallb.io/v1beta1` `IPAddressPool` accepts `autoAssign` and `addresses` as
  written. This comes from the current product.
- MetalLB's admission webhook is ready when `MetalLB` is `Available`, so the
  `pool` step may create its objects right after. This is assumed from the
  order of the current product, which waits for `Available` and the two CRDs.
- `destroy` removes the namespace and leaves the CRDs, as the README states in
  its removal section. This is inferred from OLM behavior and from the
  resources finalizer on the Applications. Check it on a cluster.
