# Lab: emulated physical hosts

One hypervisor machine shows a virtual machine as a physical host with a
hardware controller. Bootwright then installs it like real hardware: power,
virtual media, inventory and firmware go through the same extension `redfish`.
It is for labs and tests. It never proves that real hardware works. No
Bootwright build reads these files yet. They use the
[definitions](../../../../README.md).

## What it needs

- An isolated controller with KVM. The emulated host takes 8 CPUs, 32 GiB of
  memory and a disk of 120 GiB.
- The RHEL DVD image. The machine is not registered and gets no updates.
- An address of the controller for the endpoint, and a free subnet for the lab
  network.

## Files

| File | Holds |
| --- | --- |
| `environment.yaml` | The domain, and the key pair of the lifecycle login. |
| `controller.yaml` | The controller, which is also the hypervisor. |
| `virtualization.yaml`, `network.yaml` | The provider `libvirt`, and the lab network that it makes. |
| `provider.yaml` | The provider with `extension: emulated-baremetal`, and the endpoint of the emulated hardware controllers. |
| `host.yaml` | The emulated host. Its `config` has the CPUs, the memory and the disk. |
| `machine.yaml`, `network-config.yaml`, `os.yaml` | The machine on that host, its network and its system. |
| `artifact-server.yaml` | The server that offers the boot medium. |
| `secrets.yaml` | The Secret declarations. They hold no values: Bootwright generates each one. |
| `plan.golden` | The plan that is derived from the definitions. |

## Run it

Replace the addresses with your own. Run these in this folder.

```sh
bootwright controller install
bootwright catalog artifact add --name rhel-9.8-dvd --from-file <iso> \
  --sha256 <sha256>
bootwright validate --from-dir .
bootwright context init --name lab --from-dir .
bootwright context use --name lab
bootwright secret generate
bootwright apply --dry-run
```

After you review the preview, run `bootwright apply`.
