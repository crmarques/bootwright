# A stopped KubeVirt machine

This [blueprint](input-files) asks for one blank virtual machine on an
existing OpenShift Virtualization host. The machine has no installation
media, network interface or guest login. Bootwright checks the existing
namespace and a shared storage class and creates a VM with a root disk.
The namespace, credentials and storage class stay under operator control.

The [offline rehearsal](../../internal/cli/kubevirt_native_test.go) runs
the embedded Ansible collection against a synthetic Kubernetes API.
It exercises `machine check`, start, forced restart and graceful stop.
Power changes require access to the matching VM subresources. The test
simulates a running guest and a successful shutdown. A real blank disk
has no operating system to respond to a graceful shutdown. Live
qualification is pending. Use a disposable namespace and an independent
backup for any later acceptance run.

## Prepare a copy

Set `namespace` and `storageClassName` in [the provider](input-files/virtualization.yaml).
Use a class whose CDI storage profile offers ReadWriteMany. The host must
have a schedulable KVM node, CDI, an upload proxy and published ingress
trust. A dedicated login needs host discovery, access reviews and permission
to create, read and delete virtual machines and read their instances, data
volumes and claims in the selected namespace. The playbook also lists claims,
pods, VMs and VM instances in that namespace to identify disk consumers.
An incomplete list or another workload using the disk blocks allocation
and retirement.

Keep the kubeconfig outside the input tree in an owner-only file. It must
select one cluster and one user, with an HTTPS server, an embedded CA
and either a token or an embedded client certificate and key.

```sh
bootwright validate --from-dir input-files
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright secret set --name host-access --part kubeconfig --from-file "$KUBECONFIG"
bootwright apply --kind Machine --name guest --dry-run
```

## Verify the lifecycle

After reviewing the preview, repeat the apply command without `--dry-run`.
Verify that the VM stays off and that its root DataVolume succeeded. Apply
again and confirm that no second VM or disk appears. Run `recovery backup`
before losing the controller. Store the archive and passphrase separately.
See [recovery](../../specs/lifecycle/state.md) for the remaining checks
before resuming on a new controller.

Retirement deletes the VM and its disk. Review
`bootwright destroy --kind Machine --name guest --dry-run`. Verify the
object, identity and data-loss effect. Only then repeat without `--dry-run`
and enter the acceptance ID when prompted. Keep the declaration only if
a later apply should recreate the guest.
