# cert-manager

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

This add-on installs the cert-manager Operator for Red Hat OpenShift on an
OpenShift cluster. The operator then installs cert-manager itself in the
namespace `cert-manager`.

It installs the operator only. It creates no Issuer, no ClusterIssuer and no
Certificate. People keep those in Git, or another add-on creates them.

The step `operator` writes the namespace `cert-manager-operator`, an
OperatorGroup and a Subscription. The Subscription is `Manual`: Bootwright
approves the first install plan when it matches `catalogSource`, `channel` and
`startingCSV`, and no later one. A later operator version needs a new
`startingCSV` in Git and a new approval ([versions](../../specs/gitops/versions.md)).

## Inputs

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | Git | The catalog source that offers the operator, for example `redhat-operators`. A disconnected site names its mirror catalog. |
| `channel` | values | string | yes | Git | The channel of the operator in that catalog, for example `stable-v1`. |
| `startingCSV` | values | string | yes | Git | The operator version to install first, for example `cert-manager-operator.v1.19.0`. |

All three are first values: after Bootwright writes them to Git, Git owns
them.

## What it delivers

- Capability `certManager`. It holds when the Deployment `cert-manager-webhook`
  in the namespace `cert-manager` is `Available`.
- No outputs.

The step is done when the CRDs `certmanagers.operator.openshift.io` and
`certificates.cert-manager.io` are `Established` and the webhook is
`Available`.

## What a removal leaves behind

Removal deletes the step's Application, and the engine deletes the namespace
`cert-manager-operator`, the OperatorGroup and the Subscription. That stops the
operator.

It leaves behind:

- the cert-manager CRDs (`certificates.cert-manager.io` and the others);
- the namespace `cert-manager` and what the operator ran there, as far as the
  engine did not apply it;
- every Issuer, ClusterIssuer and Certificate that people or other add-ons
  made, and the Secrets that cert-manager wrote from them.

Remove these with the cluster's own tools when they must go.

## Limits

- It installs one operator on the target cluster. It sets no issuer and no
  trust.
- The operator takes the whole cluster, with the namespace `cert-manager` for
  its operands. Two bindings on one cluster are refused.
- It needs the operator catalog on the cluster: `redhat-operators`, or the
  mirror that `catalogSource` names.
- No playbooks. The package has no `ansible/` folder.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The Subscription and package name `openshift-cert-manager-operator` in the
  namespace `cert-manager-operator` are not confirmed against the catalog.
- The channel `stable-v1` of the operator is not confirmed. The value in the
  example binding is a placeholder and must be replaced by a channel that the
  catalog offers.
- The startingCSV `cert-manager-operator.v1.19.0` is a placeholder that fits
  the OpenShift 4.22 timeframe. Check the CSV name format. Replace the value
  in the example binding with a CSV that the catalog offers.
- The catalog source `redhat-operators` in `openshift-marketplace` is the
  standard OpenShift name. It is not confirmed on a cluster.
- The OperatorGroup lists only `cert-manager-operator` in `targetNamespaces`.
  The vendor's documentation may use an empty target list or an
  `upgradeStrategy` field. Check which install mode the operator supports.
- The vendor's documentation may ask for a label such as
  `openshift.io/cluster-monitoring: "true"` on the namespace
  `cert-manager-operator`. The add-on sets no label. Check whether the
  operator needs one.
- The CRD `certmanagers.operator.openshift.io` (the operator's own resource,
  singleton `cluster`) is not confirmed against the vendor's documentation.
- The CRD `certificates.cert-manager.io`, the namespace `cert-manager` and the
  Deployment `cert-manager-webhook` are installed by the operator after it
  starts. Check these names.
- The operator, not Bootwright, creates the namespace `cert-manager`. Check
  whether a removal of the Subscription or of the namespace
  `cert-manager-operator` also removes it. The README says it may stay.
