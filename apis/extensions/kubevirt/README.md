# kubevirt

`kubevirt` teaches Bootwright virtual machines on a Kubernetes cluster with
KubeVirt.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`). |
| Limits | The root storage class must offer ReadWriteMany (PROVIDERS-43). No tagged Network can be attached (KUBEVIRT-1). Machines start with EFI without Secure Boot (PROVIDERS-44). `destroy` is refused while the namespace holds machines, volumes or claims that it does not cover (PROVIDERS-49). |
| Rights | `cluster`: network and the login of the host cluster, to use its Kubernetes API and to upload media with `virtctl` (PROVIDERS-40, PROVIDERS-47). |
| On the controller | `virtctl` 1.10.0. |
| From the operator | A host cluster with KubeVirt, CDI and the networks (PROVIDERS-42). The `virtctl` artifact, added with `catalog artifact add`. For an external cluster, its kubeconfig and an existing namespace (PROVIDERS-41). |
| After an interruption | The next command that mints a token or removes the provider deletes the token Secrets left behind. If it cannot, the removal is blocked (KUBEVIRT-2). |
| A removal leaves | A namespace with `namespaceSource: existing`. On an external host cluster nothing was created, so the provider is only released (PROVIDERS-57). |

The rules are in `kubevirt.md`.
