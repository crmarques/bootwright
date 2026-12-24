# acme

- **Area:** `acme`
- **Owns:** How a host of the vendor acme starts from a medium
- **Related:** the spec of the extension `redfish`; MACHINES-66, MACHINES-78,
  PROTOCOL-17

## Model

Everything but the start from a medium is done by `redfish`: identity, disks,
firmware, power, the trust of the media server and the eject.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Insert the medium | `VirtualMedia` `InsertMedia` | [VirtualMedia schema](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json) |
| Start from the medium once | The action `Oem/Acme/System.StartFromMedia` | [Controller guide of the vendor](https://docs.example.com/acme/controller) |

## Rules

- **ACME-1** `boot` MUST prove the identity of the host, and that it is off,
  right before the first request that changes something.
- **ACME-2** `boot` MUST give `prepared` with the point `inserted` after the
  controller shows the medium, and with the point `started` after the task of
  the vendor is `Completed`.

## Diagnostics

It has no code of its own.

## Without Bootwright

Nothing stays running.

## Kinds

- `MachineProvider/implementation.yaml`: the implementation. It serves
  `MachineProvider` and `BareMetalHost`, with the `config` of `redfish`.
