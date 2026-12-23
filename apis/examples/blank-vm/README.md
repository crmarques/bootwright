# A stopped KubeVirt machine

This example asks for one blank virtual machine on an existing OpenShift
Virtualization cluster. The machine gets a root disk. It gets no installation
media, network interface or login. No Bootwright build reads these files yet.
They use the [definitions](../../README.md).

## What it needs

- A cluster with KubeVirt and CDI that others run, and its kubeconfig.
- An existing namespace, and a storage class with ReadWriteMany.
- A login that may read the host and create, read and delete virtual machines
  in that namespace.
- The artifact `virtctl-1.10.0`, which the `kubevirt` extension lists. Add it
  with `bootwright catalog artifact add`.

## Files

| File in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The domain. |
| `virtualization-host.yaml` | The host cluster and the Secret with its kubeconfig. |
| `virtualization.yaml` | The provider, with `extension: kubevirt`: the host cluster, namespace, storage class and one size. |
| `guest.yaml` | The virtual machine. |
| `host-access.yaml` | The declaration of the kubeconfig Secret. It holds no value. |

`plan.golden` is the plan that today's repository records for this example.

## Run it

Set `config.namespace` and `config.storageClassName` in `virtualization.yaml`.
Keep the kubeconfig outside the input folder, in a file that only you can read.

```sh
bootwright controller install
bootwright catalog artifact add --name virtctl-1.10.0 --from-file <file>
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright secret set --name host-access --part kubeconfig --from-file "$KUBECONFIG"
bootwright apply --kind Machine --name guest --dry-run
```

After you review the preview, run the last command without `--dry-run`. The
machine stays off. `destroy` deletes the machine and its disk, so review
`bootwright destroy --kind Machine --name guest --dry-run` first.
