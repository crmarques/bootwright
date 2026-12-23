# KubeVirt: scenarios

Rules: [KubeVirt](kubevirt.md).

`cloud` is a KubeVirt provider on the installed host cluster `west`.

### KUBEVIRT-S1 The first apply of a KubeVirt provider

Proves: PROVIDERS-37, PROVIDERS-39, PROVIDERS-42.

- Given `cloud`, whose capabilities are delivered on `west`
- When the operator runs `bootwright apply`
- Then Bootwright creates the namespace with its label, the owner mark and the
  service account
- And it checks the host cluster, and only then creates the virtual machines,
  powered off

### PROVIDERS-S2 A namespace that Bootwright did not create

Proves: PROVIDERS-37, SAFETY-2.

- Given a namespace `virtual-clusters` on `west` without the owner mark
- When the operator runs `bootwright apply`
- Then Bootwright blocks the provider with `safety.foreign`
- And it changes nothing in the namespace

### PROVIDERS-S3 A storage class without shared access

Proves: PROVIDERS-43.

- Given a root storage class that offers only ReadWriteOnce
- When the operator runs `bootwright apply`
- Then Bootwright blocks the provider with `providers.host-not-ready`
- And no virtual machine is created

### KUBEVIRT-S2 Renew the access to an external host cluster

Proves: PROVIDERS-41, PROVIDERS-46, KUBEVIRT-3.

- Given an external host cluster with recorded cluster and namespace identities
- When the operator renews its kubeconfig
- Then Bootwright verifies rights and both identities before it switches
- And a different namespace UID blocks the change without recreating the
  virtual machine

### PROVIDERS-S10 A token that dies with its run

Proves: PROVIDERS-40, KUBEVIRT-2.

- Given an effect on a virtual machine of `cloud`
- When Bootwright mints the service account token
- Then the token is bound to a marked Secret of the namespace
- And the Secret is deleted by UID when the effect returns
- And a Secret that an interrupted run left is deleted by the next run

### PROVIDERS-S9 Removing a KubeVirt provider

Proves: PROVIDERS-49, PROVIDERS-57, KUBEVIRT-5.

- Given `cloud`, whose namespace Bootwright created and whose Machines are
  removed
- When the operator runs `bootwright destroy` for the provider
- Then Bootwright deletes the recorded roles, bindings, service account and
  namespace by UID, the namespace last
- And it records the removal after the host cluster answers `NotFound` for each
- And a virtual machine or claim that remains in the namespace refuses the
  `destroy` with `destroy.in-use` before any deletion
