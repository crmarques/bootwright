# Emulated bare metal

- **Extension:** `emulated-baremetal` (rules `EMULATED-BAREMETAL-n`). It
  requires `redfish` and `libvirt`
- **Implements:** `MachineProvider`, with `machines: physical`,
  `emulated: true`, `mediaBy: url`. It `extends` `redfish`. Features:
  `firmware`, `leftovers` and `trustMedia`
- **Owns:** Physical hosts that are emulated for a lab, with their hardware
  controller
- **Related:** the extension `redfish`,
  the extension `libvirt`, `infra/providers.md`,
  `infra/machines.md`

## Model

A lab without physical machines runs the same steps as production: a declared
`BareMetalHost`, a hardware controller, virtual media, a disk inventory, an
erase. Behind them is one libvirt domain per host, and one Redfish endpoint
(`sushy-emulator` of the sushy-tools project) per provider.

| Part | Comes from |
| --- | --- |
| `validate`, `observe`, `act`, `undo`, `leftovers` | This extension |
| `inventory`, `power`, `trustMedia`, `boot`, `eject`, `firmware` | `redfish`, unchanged |
| Domain, disks, TPM state and media pool | The `shared/` content of `libvirt` |

When others run the emulated hosts and their endpoint, use the extension
`redfish` instead. Bootwright then makes and removes none of them. It cannot
know that they are emulated, so whoever reports a result says it.

The **hypervisor Machine** is the Machine that `config.machineRef` names. The
**endpoint** is the listener that `config.endpoint` declares there.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: BareMetalHost
metadata:
  name: lab-01

spec:
  providerRef: lab
  uuid: 6f0c1c52-2f0b-4a41-9d5c-0a5f3b1d7c01

  bmc:
    address: https://192.0.2.10:8443/redfish/v1/Systems/6f0c1c52-2f0b-4a41-9d5c-0a5f3b1d7c01

  nics:
    - name: eno1
      macAddress: 00:00:5e:00:53:21

  config:
    cpu: 8
    memoryMiB: 32768

    disks:
      - serialNumber: LAB01ROOT
        sizeGiB: 120
```

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Domain, its disks and its TPM state | The owner mark in the domain, and its UUID in the record. | The hypervisor answers that no such domain exists. A silent one is `unknown`. |
| Endpoint: unit, container and directory | The owner mark in each of them. | A positive answer that none of them exists. |

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Run the endpoint | `sushy-emulator` in one `podman` container under a Quadlet unit | [Podman Quadlet units](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html), [sushy-tools dynamic emulator](https://docs.openstack.org/sushy-tools/latest/user/dynamic-emulator.html) |
| Pull the image of the endpoint | `podman pull` | [podman-pull](https://docs.podman.io/en/latest/markdown/podman-pull.1.html) |
| Open the port of the endpoint | firewalld: `firewall-cmd --permanent --add-port`, then `--reload` | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html) |
| Configure login, certificate, domains and media | `sushy-emulator --config` with `SUSHY_EMULATOR_*` options | [Configuring emulators](https://docs.openstack.org/sushy-tools/latest/admin/index.html) |
| Create a host | `virsh define` of a domain, `qemu-img create`, `swtpm` | [virsh](https://libvirt.org/manpages/virsh.html), [domain XML](https://libvirt.org/formatdomain.html), [qemu-img](https://www.qemu.org/docs/master/tools/qemu-img.html) |
| Create and remove the media pool | `virsh pool-define`, `pool-build`, `pool-start`; `pool-destroy`, `pool-undefine` | [virsh](https://libvirt.org/manpages/virsh.html), [libvirt storage](https://libvirt.org/storage.html) |
| Inventory, power, boot, media and firmware | The Redfish resources that `sushy-emulator` serves (extension `redfish`) | [sushy-tools dynamic emulator](https://docs.openstack.org/sushy-tools/latest/user/dynamic-emulator.html) |
| Observe a host and the endpoint | `virsh` reads, `systemctl`, `podman inspect` | [virsh](https://libvirt.org/manpages/virsh.html), [podman-inspect](https://docs.podman.io/en/latest/markdown/podman-inspect.1.html) |
| Remove a host | `virsh undefine --tpm`, `pool-refresh` and `vol-delete` | [virsh](https://libvirt.org/manpages/virsh.html), [libvirt storage](https://libvirt.org/storage.html) |
| Remove the endpoint | `systemctl stop`, `podman rm`, deletion of the unit file, `firewall-cmd --remove-port` | [podman-rm](https://docs.podman.io/en/latest/markdown/podman-rm.1.html), [Podman Quadlet units](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html) |

## Rules

### Declaration

- **EMULATED-BAREMETAL-1** `validate` MUST refuse a host without `uuid`, and
  one whose `bmc.address` is not
  `https://<endpoint address>:<port>/redfish/v1/Systems/<uuid>` of its own
  provider (`input.invalid`).
- **EMULATED-BAREMETAL-2** `validate` MUST refuse a provider without
  `defaults.bmc.credentialsRef`, and a host with a `bmc.credentialsRef` of its
  own (`input.invalid`). The endpoint has one login.
- **EMULATED-BAREMETAL-3** `validate` MUST refuse two hosts of one hypervisor
  Machine with the same `uuid`, MAC address or disk serial number
  (`input.invalid`).
- **EMULATED-BAREMETAL-9** A port connects to an existing `bridge`, or with
  `networkRef` to a managed Network. `validate` MUST refuse a `networkRef`
  whose Network is not managed by a provider on the same hypervisor Machine
  (`input.invalid`). The provider waits for that Network.

### Endpoint and hosts

- **EMULATED-BAREMETAL-4** The step of the provider MUST run the endpoint as
  one container under one systemd unit that starts with its Machine, with the
  declared certificate and login. It MUST show only the domains of this
  provider that carry the owner mark of the context.
- **EMULATED-BAREMETAL-10** For the endpoint, Bootwright MUST install `podman`
  on the hypervisor Machine like the packages of PROVIDERS-14, pull the image
  that the implementation names by digest, and open the declared port where
  firewalld runs. The removal closes the port and leaves the packages.
- **EMULATED-BAREMETAL-5** The step of a host MUST create its domain powered
  off, with the declared UUID, MAC addresses, disk serial numbers and hardware,
  before it claims the host. The hardware that `inventory` reads through the
  endpoint MUST equal the declaration, else the step fails
  (`apply.step-failed`).
- **EMULATED-BAREMETAL-6** If the hypervisor Machine lacks the memory or the
  disk space of a new host, Bootwright MUST block that host
  (`providers.host-not-ready`).
- **EMULATED-BAREMETAL-7** From then on the core MUST treat the host like any
  physical one: the same flows, checks and codes. Only output and evidence say
  that it is emulated (PROVIDERS-11).

### Removal

- **EMULATED-BAREMETAL-8** Bootwright made this host, so `undo` MUST remove the
  domain with its disks, under PROVIDERS-7 to PROVIDERS-9. The plan shows it as
  a `data-loss` effect. The endpoint goes after the last host.

The login of the endpoint gives power over every host of the provider. Keep the
endpoint on a lab network.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The endpoint: its container and unit | `systemctl start`, `stop` and `restart` of the unit | New files at `SUSHY_EMULATOR_SSL_CERT`, `SUSHY_EMULATOR_SSL_KEY` and `SUSHY_EMULATOR_AUTH_FILE`, then `systemctl restart` | A new `Image=` in the Quadlet file, `systemctl daemon-reload`, `systemctl restart` | Put back the unit file and its folder |
| Each emulated host: a libvirt domain with its disks and TPM state | `virsh start` and `shutdown`, or `ComputerSystem.Reset` at the endpoint. After a restart of the hypervisor it stays off, like a physical host without a power policy; `virsh autostart` changes that (PRODUCT-21). | Nothing to renew | `dnf upgrade` on the hypervisor Machine. A host uses it after a restart. | `virsh dumpxml` and copies of its disks and TPM state; `virsh define` |

## Kinds

- `MachineProvider`, `BareMetalHost`
- `MachineProvider/implementation.yaml`: the implementation, with its `config`
  schemas
- a lab with one host (`examples/lab/environment.yaml`)
