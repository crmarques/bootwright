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
- Step `pool`: one `IPAddressPool` named `poolName`, with the `addresses`, and
  one `L2Advertisement` of the same name for it.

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
| `poolName` | values | string | yes | Git | The name of the pool and of its advertisement. A DNS label. |
| `addresses` | values | addressRanges | yes | Git | The pool addresses: CIDRs or `first-last` ranges. They lie in a declared network and hold no machine address or virtual IP. |
| `autoAssign` | values | boolean | no | Git | Whether MetalLB assigns addresses of the pool by itself. Absent means `true`. |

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

- Layer 2 only. There is no BGP, no BFD and no pool selector for namespaces or
  services.
- One pool and one advertisement per cluster: the add-on is not repeatable. A
  second pool needs a new package version, or content that a person adds in
  the step folder in Git.
- The advertisement has no interface limit. It uses every interface.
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
- `metallb.io/v1beta1` `IPAddressPool` accepts `autoAssign` and `addresses` as
  written. This comes from the current product.
- MetalLB's admission webhook is ready when `MetalLB` is `Available`, so the
  `pool` step may create its objects right after. This is assumed from the
  order of the current product, which waits for `Available` and the two CRDs.
- `destroy` removes the namespace and leaves the CRDs, as the README states in
  its removal section. This is inferred from OLM behavior and from the
  resources finalizer on the Applications. Check it on a cluster.
