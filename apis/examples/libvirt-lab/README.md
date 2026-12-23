# Managed networks on a lab hypervisor

This example declares one stopped virtual machine, one management network and
two VLANs on a shared trunk, all on the controller. The machine has two NICs.
The hypervisor routes between the two VLANs, because the network `data` names
`replica` in `config.routedNetworkRefs`. No network uses NAT. No Bootwright
build reads these files yet. They use the [definitions](../../README.md).

Use it only in a disposable lab. A guest on the trunk can send traffic on both
VLANs. The host firewall controls routed traffic, not the tags that a guest
sends.

## What it needs

- An isolated controller with KVM and access to package repositories.
- NetworkManager and firewalld.
- Addresses, routes and bridge names that are free there.

## Files

| File in `input-files/` | Holds |
| --- | --- |
| `environment.yaml` | The domain. |
| `controller.yaml` | The controller. |
| `virtualization.yaml` | The provider on the controller, with `extension: libvirt`, and one size. |
| `management.yaml`, `data.yaml`, `replica.yaml` | The three networks that the provider creates. |
| `guest.yaml` | The virtual machine. |

`plan.golden` is the plan that today's repository records for this example.

## Run it

Replace the documentation addresses. Check the offline result, then preview.

```sh
bootwright controller install
bootwright validate --from-dir input-files --effective
bootwright context init --name lab --from-dir input-files
bootwright context use --name lab
bootwright apply --kind Machine --name guest --dry-run
```

`apply` changes the hypervisor: it turns on forwarding and adds interfaces to
a firewall zone. Review the preview before you run it without `--dry-run`.
Configure VLANs 31 and 32 inside the guest when you install its system.
