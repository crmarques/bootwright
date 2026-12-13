# openshift-virtualization

An `AddonBinding` can select `direct` with an explicit access grant or
`gitOps` with a repository for this package.

## What it installs

OpenShift Virtualization (KubeVirt), so that the cluster can run virtual
machines.

- Step `operator`: the namespace `openshift-cnv`, an OperatorGroup for it, and
  the Subscription `hco-operatorhub` (package `kubevirt-hyperconverged`,
  source namespace `openshift-marketplace`). The Subscription is `Manual`.
  Bootwright approves only the first install plan, and only when it matches
  the three values below. The step is done when the CRD
  `hyperconvergeds.hco.kubevirt.io` is `Established`.
- Step `instance`: the `HyperConverged` resource `kubevirt-hyperconverged` in
  `openshift-cnv`, with the operator's default settings. The step is done when
  it is `Available` and not `Degraded`.

## Inputs

| Name | Group | Type | Required | Where it goes | Meaning |
| --- | --- | --- | --- | --- | --- |
| `catalogSource` | values | string | yes | goes to Git | The catalog source that offers the operator, for example `redhat-operators`. A disconnected site names its mirror. |
| `channel` | values | string | yes | goes to Git | The channel of the Subscription. |
| `startingCSV` | values | string | yes | goes to Git | The operator version that the first install plan installs. |

The add-on takes no object input, no Secret input and no target fact.

## What it delivers

- Capability `virtualization`. It holds when `HyperConverged`
  `kubevirt-hyperconverged` in `openshift-cnv` is `Available` and not
  `Degraded`.
- No outputs.

## What a removal leaves behind

The add-on has no `undo` playbook. destroy deletes the HyperConverged, the
Subscription, the OperatorGroup and the namespace `openshift-cnv`. With the
default uninstallStrategy `BlockUninstallIfWorkloadsExist`, the operator
refuses to delete the HyperConverged while virtual machines or data volumes
exist, and the removal waits. OLM leaves the CRDs. The removal does not delete
the virtual machines, the disks and the networks that people created, and it
does not clean up what the operator made on the nodes. Remove those by hand
before you remove the add-on.

## Limits

- Later operator versions are not approved by Bootwright. Change the step
  folder in Git, and approve the new install plan as [versions](../../specs/gitops/versions.md)
  describes.
- The `HyperConverged` resource has an empty `spec`. The add-on offers no
  input for its settings. A person who needs other settings changes the
  folder in Git.
- The add-on does not create the roles that a virtual-machine provider needs
  in the namespaces that host machines. The provider that uses the capability
  owns them.
- It needs a catalog source that offers the package `kubevirt-hyperconverged`.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- The Subscription `spec.name` `kubevirt-hyperconverged` and the Subscription
  name `hco-operatorhub` are the OLM package name and the name that the
  current product uses. They are not checked against a live catalog.
- The catalog source `redhat-operators` of the example binding is the default
  of the current product. Check that this catalog offers the package
  `kubevirt-hyperconverged`.
- The channel `stable` and the CSV `kubevirt-hyperconverged-operator.v4.22.0`
  in the example binding are placeholders. Replace them with values that the
  catalog offers. Check that this CSV exists in the channel `stable` of the
  4.22 catalog.
- `sourceNamespace: openshift-marketplace` is fixed in the Subscription. Check
  that the catalog source of the cluster is in that namespace.
- The operator accepts an OperatorGroup whose `targetNamespaces` contains
  only its own namespace, `openshift-cnv` (OwnNamespace).
- The CRD `hyperconvergeds.hco.kubevirt.io` exists, and the HyperConverged
  resource reports the conditions `Available` (True) and `Degraded` (False).
- The namespace `openshift-cnv` takes the label
  `openshift.io/cluster-monitoring: "true"`.
- The `instance` step starts only after the operator's CRD is `Established`,
  so the `HyperConverged` resource carries no sync option
  `SkipDryRunOnMissingResource=true`. If the engine can sync the `instance`
  folder before the CRD exists, the first sync fails; add the option then.
- The empty `spec: {}` of the HyperConverged resource is accepted. Check it
  against the defaulting of the operator.
- The default `uninstallStrategy` of the HyperConverged resource is
  `BlockUninstallIfWorkloadsExist`: the operator refuses the deletion while
  virtual machines or data volumes exist.
