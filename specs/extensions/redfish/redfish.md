# Redfish

- **Extension:** `redfish` (rules `REDFISH-n`; it raises the core codes
  `machines.*`)
- **Implements:** `MachineProvider`, with `machines: physical`, `mediaBy: url`,
  and the features `firmware`, `restartController` and `trustMedia`
- **Owns:** Physical hosts behind a Redfish BMC: address, trust, virtual
  media, disk inventory and firmware settings
- **Related:** `infra/machines.md`,
  `infra/disks.md`, `infra/providers.md`,
  `infra/services.md`

## Model

The **BMC** is the hardware controller of a `BareMetalHost`. Bootwright calls
it only through the Redfish API. In this file `virtualMedia` is
`BareMetalHost.spec.config.virtualMedia`.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Read the identity | `ComputerSystem` (`UUID`, `SerialNumber`, `PowerState`) and its `EthernetInterfaces` | [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| Read the disks | `Storage`, `Volume` and `Drive` | [Storage schema](https://redfish.dmtf.org/schemas/v1/Storage.json) |
| Set or prove firmware | `Bios` with its settings object, `SecureBoot`, `Boot.BootSourceOverrideMode` | [Bios schema](https://redfish.dmtf.org/schemas/v1/Bios.json), [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| Turn media certificate verification on or off (REDFISH-2, REDFISH-3) | `VirtualMedia.VerifyCertificate`, or the vendor property `HttpsTransferCertVerification` of the `SecurityService` | [VirtualMedia schema](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json), [Huawei iBMC: modify the security service](https://support.huawei.com/enterprise/en/doc/EDOC1000126992/38fba778/modifying-security-service-resource-collection-information) |
| Import the certificate or authority of the artifact server (MACHINES-66, REDFISH-4) | The `Certificates` collection of the virtual media, or the vendor action `SecurityService.ImportRemoteHttpsServerRootCA` | [CertificateCollection schema](https://redfish.dmtf.org/schemas/v1/CertificateCollection.json), [Huawei iBMC: import the root CA of an HTTPS server](https://support.huawei.com/enterprise/en/doc/EDOC1000126992/6ceb7220/importing-the-root-certificate-of-a-remote-https-server) |
| Remove that trust (REDFISH-6) | `DELETE` of the certificate, or the vendor action `SecurityService.DeleteRemoteHttpsServerRootCA` | [CertificateCollection schema](https://redfish.dmtf.org/schemas/v1/CertificateCollection.json), [Huawei iBMC: import the root CA of an HTTPS server](https://support.huawei.com/enterprise/en/doc/EDOC1000126992/6ceb7220/importing-the-root-certificate-of-a-remote-https-server) |
| Insert and eject media | `VirtualMedia` `InsertMedia` and `EjectMedia` | [VirtualMedia schema](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json) |
| Boot from the media | `Boot.BootSourceOverrideTarget`, then `ComputerSystem.Reset` | [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| `machine power start` | `ComputerSystem.Reset` `On` | [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| `machine power stop`, with `--hard` | `GracefulShutdown`, `ForceOff` | [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| `machine power restart`, with `--hard` | `GracefulRestart`, `ForceRestart` | [ComputerSystem schema](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json) |
| `machine bmc restart` | `Manager.Reset` | [Manager schema](https://redfish.dmtf.org/schemas/v1/Manager.json) |

| `bmc.tls.verification` | Trust of the BMC | `bmc.tls.trustBundleRef` |
| --- | --- | --- |
| `verified` (default) | A certificate authority (MACHINES-16). | Optional. Only this value inherits the default of the provider (PROVIDERS-10). |
| `certificate` | One exact certificate, the **pin** (REDFISH-1). | Required on the host itself: one server certificate. |
| `unverified` | None. A new or changed value is a `trust` effect. | Refused. |

`bmc.credentialsRef` of the host and `defaults.bmc.credentialsRef` of the
provider are access logins (SECRETS-71).

## Rules

### Address and trust of the BMC

- **MACHINES-12** Bootwright MUST refuse a BMC address that is not
  `https://<host>[:<port>]/redfish/v1/Systems/<id>` or the same with
  `http://` (`machines.invalid`), and MUST NOT rewrite the address.
- **MACHINES-13** Bootwright MUST refuse an `http://` BMC address unless the
  BareMetalHost declares `bmc.tls.verification: unverified`
  (`machines.invalid`).
- **MACHINES-16** For `verified`, Bootwright MUST verify the BMC's HTTPS
  hostname and certificate against the first configured source of this order:
  the host's trust bundle, the provider default, system trust. It never falls
  back to another source. This policy does not change the verification of
  virtual media.
- **REDFISH-1** For `certificate`, Bootwright MUST require HTTPS and a
  host-specific Secret with exactly one valid non-CA server certificate, and
  refuse a missing or shared pin. On every connection it validates the
  certificate and matches its exact DER bytes before it sends credentials.
  Only for this pin it omits hostname matching. A certificate rotation
  requires a new pin through the controller's Secret store. The pin does not
  change the verification of virtual media.
- **MACHINES-17** Bootwright MUST connect to a BMC directly at the host of
  `bmc.address`, never through a proxy, and MUST NOT follow a redirect to
  another host.

### Trust of virtual media

- **MACHINES-18** With `virtualMedia.verification: verified`, the default,
  Bootwright MUST make the BMC verify the artifact server's TLS certificate
  before it attaches media (MACHINES-66). A BareMetalHost MAY declare
  `virtualMedia.verification: unverified` as the explicit exception of
  MACHINES-76. It covers every medium that the host boots: private, inventory,
  erase, OS install and `clusterInstalled` media (DEC-145).
  `[hardware]`
- **REDFISH-2** Under that exception, Bootwright MUST import, enable and remove
  no certificate. Before each insert it MUST turn the BMC's media certificate
  verification off where it reads on, and prove by read-back that it reads
  off, over a verified HTTPS management connection.
  `[hardware]`
- **REDFISH-3** With `virtualMedia.restoreVerification: true`, Bootwright MUST
  turn that verification on again once the BMC reports the media ejected.
  Otherwise it leaves it off. Bootwright MUST refuse `restoreVerification`
  beside `verified` (`input.invalid`).
  `[hardware]`
- **MACHINES-19** Where verification is required and a BMC can neither verify
  the artifact server nor import its CA certificate, Bootwright MUST block the
  Machine before it publishes or inserts media
  (`machines.media-trust-unavailable`). Under `unverified`, a BMC that refuses
  to turn its verification off, or whose read-back does not prove it off,
  blocks the Machine the same way. The message says to make the BMC trust the
  CA of the artifact server, or, under `unverified`, to give the BMC login the
  right to change that setting or to turn it off on the BMC.
- **MACHINES-20** Bootwright MUST refuse `unverified` and
  `restoreVerification` in a default of a provider or of the environment
  (`machines.invalid`). They are valid only on the BareMetalHost itself.
- **MACHINES-66** For `virtualMedia.verification: verified`, before it attaches
  media, Bootwright MUST import the certificate that the `ArtifactServer`
  serves with into the BMC, unless the BMC already holds it. It gives the BMC
  that certificate followed by its issuer chain, the Secret's `ca.crt`. It
  MUST then enable the BMC's verification of that server and read both back.
- **REDFISH-4** Bootwright MUST choose the import route from the resources and
  actions that the BMC publishes, never from a vendor or firmware version: the
  certificate collection of the virtual-media device, or the manager's
  security service where the device publishes none. A BMC that publishes
  neither, or refuses the write, falls under MACHINES-19, with the missing
  capability in the message.
- **REDFISH-5** The security service trusts the authority at the end of the
  chain. Through it, Bootwright MUST import that issuer into a file-transfer
  slot that no authority holds, leave every other slot as it found it, and
  prove that the issuer arrived in a slot that was free.

  | Case | Result |
  | --- | --- |
  | The BMC already trusts another authority, such as the issuer of an earlier context | It does not block the import (DEC-144). |
  | Every file-transfer slot holds another authority | Refuse before the write. The remedy is to remove an unused authority on the BMC. |
  | The import replaced another authority | Refuse. |

- **REDFISH-6** Once the BMC reports the media of that boot ejected,
  Bootwright MUST remove the certificate or authority that it imported, found
  by its fingerprint, and nothing else. So the BMC keeps no trust for a
  context that ends.

### Disk inventory

These rules say when the inventory of MACHINES-33 and MACHINES-84 is complete.

- **REDFISH-7** An inventory MUST qualify only with positive evidence for every
  listed drive:

  | Subject | Evidence |
  | --- | --- |
  | State, health | `Enabled`, and no health but `OK` |
  | Spare | No spare designation |
  | Identity | A serial number and an exact capacity |
  | Fixed | `Removable: false`, or `HDD`, `SSD` or `SMR` media |
  | Protocol | `SAS`, `SATA` or `NVMe` |
  | Chassis | A link that matches the system. A reverse link from the system chassis to the exact drive stands for an omitted forward link. |

- **REDFISH-8** A logical volume MUST qualify only as the one local RAID root
  of MACHINES-91: one healthy, enabled volume with its own unique NAA WWN,
  exact capacity, complete local member links and retention on removal. The
  identities of volume and members are bound to the approval and checked again
  before the boot. Otherwise the root is the disk with that WWN in the report
  of the RAM-only medium.
- **REDFISH-9** Any other Redfish answer MUST lead to the RAM-only medium,
  never to a refusal: a missing, null or placeholder value (`Unknown`, `N/A`,
  `NA` or `0` in any case, blank text or zero capacity), a malformed or
  unrecognized value, a missing state, health or chassis link, an unproved
  volume or an incomplete collection.
- **REDFISH-10** Only a positive contradiction of this table MUST refuse before
  a boot. A gap in one controller, volume or drive never ends the walk: every
  readable drive of every controller is checked first. The second reading
  right before the installer boot (MACHINES-90) looks only for these
  contradictions when the RAM-only medium gave the report.

  | Evidence | Contradiction |
  | --- | --- |
  | Removable | `Removable: true` |
  | Connection | A network link, or one of the protocols `USB`, `UHCI`, `FC`, `FCoE`, `FCP`, `FICON`, `iSCSI`, `NVMeOverFabrics`, `SMB`, `NFSv3`, `NFSv4`, `HTTP`, `HTTPS`, `FTP`, `SFTP`, `TFTP`, `iWARP`, `RoCE`, `RoCEv2`, `InfiniBand`, `Ethernet`, `TCP`, `UDP`, `GenZ` |
  | Health | `Critical` health, or a predicted failure, of a drive or volume |
  | Spare | `Dedicated`, `Global` or `Chassis`. A missing, null or `None` `HotspareType` is no spare designation. |
  | Chassis | A forward link to another chassis, or links from more than one chassis |

- **REDFISH-11** The message MUST name the unproved or contradicting evidence
  and the power, state and health in a bounded vocabulary, for example
  `protocol not reported as SAS, SATA or NVMe`, never a raw BMC value.

### `machine bmc info`

- **REDFISH-12** `machine bmc info` MUST report drive protocol, media type,
  state, health and hot spare designation separately. A drive protocol or
  media type is its Redfish enum value, or `missing`, `empty` or
  `unrecognized`, never another BMC string.
- **REDFISH-13** `machine bmc info` MUST report the identity of a drive, from
  its serial number and capacity, as `reported`, `missing`, `placeholder` or
  `invalid`, the worst of the two, never the values.

A sparse report only means that `machine discover` needs the inventory medium.

### Firmware

- **REDFISH-14** Bootwright MUST write BIOS attributes through the `Bios`
  settings object, which applies at a firmware setup boot, in the pre-boot
  proof of the powered-off machine. `firmware.biosAttributes` maps a BIOS
  attribute name to a string, integer or boolean, passed as it is.
  `[hardware]`

## Without Bootwright

Nothing stays running.

Bootwright starts no program here: the hosts and their BMCs are the
operator's own, and the hardware vendor's tools show and change their
firmware and BMC settings, such as a media certificate verification that
stays off (REDFISH-3).

## For a vendor that extends this one

A vendor whose BMCs differ in one operation writes only that operation
(`core/interfaces.md`). It uses this content of `shared/`
instead of its own copy:

| Content | Does | Rules |
| --- | --- | --- |
| Module `redfish_call` | One request with verified trust and login, without proxy and without a redirect to another host. | MACHINES-16, MACHINES-17, REDFISH-1 |
| Role `target_proof` | Proves the identity and the power state of the host right before a write. | SAFETY-6, SAFETY-26 |
| Role `media_trust` | `trustMedia`: makes the BMC verify the artifact server. In `eject`: takes its certificate back. | MACHINES-18, MACHINES-19, MACHINES-66, REDFISH-2 to REDFISH-6 |

- **REDFISH-15** Before `trustMedia` changes the BMC, it MUST give in
  `prepared` what `eject` needs to take the change back, also after a cut
  (PROTOCOL-15, `unverified`): `importedCertificate`, the fingerprint of what
  REDFISH-6 removes, and `mediaVerification`, the value that REDFISH-3 turns on
  again. When `unverified` already holds one of these members, a repeated
  `trustMedia` gives the same value again. An implementation that has only one
  of these two operations itself keeps these members.

## Kinds

- `MachineProvider`, `BareMetalHost`
- `MachineProvider/implementation.yaml`: the implementation, with the `config`
  of a `BareMetalHost`
