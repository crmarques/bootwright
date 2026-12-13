# nmstate

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

This add-on installs the Kubernetes NMState operator on an OpenShift cluster
and starts it. With it, a person can declare the network of the nodes as
Kubernetes resources, for example a node network configuration policy.

## What it installs

- Step `operator`: the namespace `openshift-nmstate`, an OperatorGroup that
  watches that namespace, and the Subscription `kubernetes-nmstate-operator`.
  The Subscription needs a manual approval. Bootwright approves the first
  install plan only, and only when it matches the three values below.
- Step `instance`: the `NMState` resource named `nmstate`. It starts the
  handler and the webhook of the operator.

## Inputs

| Name | Group | Type | Required | Goes where | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | goes to Git | The catalog source of the operator, for example `redhat-operators`. A site without internet names its mirror catalog. |
| `channel` | values | string | yes | goes to Git | The channel of the operator in that catalog. |
| `startingCSV` | values | string | yes | goes to Git | The operator version that the first install plan installs. |

The add-on has no object input, no Secret input and no playbook.

## What it delivers

- The capability `nmstate`. It holds when the `NMState` resource `nmstate`
  is `Available` and the deployment `nmstate-webhook` in `openshift-nmstate`
  is `Available`.
- No outputs.

Other add-ons can require the capability. `secondary-networks` does.

## What a removal leaves behind

destroy deletes the Applications of the two steps with Argo CD's resources
finalizer, so the engine deletes the NMState resource `nmstate`, the
Subscription, the OperatorGroup and the namespace `openshift-nmstate`, and
with it the operator, its handler and its webhook. OLM leaves the CRDs. Node
network configuration that policies already enacted stays on the nodes;
Bootwright does not undo it.

## Limits

- It installs the operator only. It does not declare any node network. The
  `secondary-networks` add-on or the people of the platform do that.
- It follows one channel and one starting version. Bootwright approves only
  the first install plan. A later operator version is a hop: approve the later
  install plan and move `startingCSV` in the step folder in Git in the same
  change ([versions](../../specs/gitops/versions.md)).
- The Subscription uses the namespace `openshift-marketplace` for the catalog
  source. A catalog source in another namespace is not supported.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The Subscription package name `kubernetes-nmstate-operator`, the namespace
  `openshift-nmstate`, the OperatorGroup name `openshift-nmstate` with
  `targetNamespaces` (OwnNamespace) and the catalog source `redhat-operators`
  come from the current product. They are not checked against the Red Hat
  catalog.
- The channel `stable` and the CSV
  `kubernetes-nmstate-operator.4.22.0-202611031655` in the example binding are
  placeholders. Replace them with values that the catalog offers. Check that
  the catalog offers this exact CSV in the channel `stable`.
- The CRD `nmstates.nmstate.io`, the condition `Available` of the `NMState`
  resource `nmstate` and the Deployment `nmstate-webhook` in
  `openshift-nmstate` are not checked against the vendor's documentation.
- The operator is expected to run in a Namespace that has no annotation
  `workload.openshift.io/allowed: management` and no label
  `openshift.io/cluster-monitoring`. The vendor's documentation may ask for
  both. The Namespace of this package has neither.
- `sourceNamespace: openshift-marketplace` is fixed in the Subscription. Check
  that the catalog source of the cluster is in that namespace.
