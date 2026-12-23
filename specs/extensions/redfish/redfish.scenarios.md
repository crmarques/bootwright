# Redfish: scenarios

Rules: [Redfish](redfish.md).

### MACHINES-S11 A BMC login without certificate rights boots private media

Proves: MACHINES-18, MACHINES-19, MACHINES-20, REDFISH-2, REDFISH-3.

- Given a BareMetalHost with `virtualMedia.verification: unverified` whose BMC
  login may change the media verification setting but not write certificates,
  and whose BMC reads that verification on
- When the operator runs `bootwright apply` for its disk inventory, an OS
  install or the install of its cluster
- Then the plan shows the exception on that Machine with its warning
- And before each insert Bootwright turns the BMC's verification off, reads
  it back off and attaches the image, writing no certificate and importing
  no authority into the security service
- And after the eject it leaves the verification off, or turns it on again
  when the host declares `restoreVerification: true`
- And a BMC that refuses to turn its verification off blocks the Machine with
  `machines.media-trust-unavailable` before any image is attached
- And `unverified` in an environment default, or `restoreVerification` beside
  `verified`, is refused at validation

### MACHINES-S13 Verified BMC defaults

Proves: MACHINES-11, MACHINES-16, MACHINES-17, PROVIDERS-10, REDFISH-1.

- Given a host with a login of its own, and a provider with a different default
  login and a default CA
- When Bootwright connects to the BMC
- Then it uses the host login and the provider CA, directly
- And a redirect to another host stops the request before credentials are
  forwarded
- And without both login references, validation fails
- Given instead `bmc.tls.verification: certificate`
- Then a host without its own trust reference is refused, also with a provider
  CA
- And a valid pin accepts that exact BMC certificate at the declared address,
  even when the name differs
- And a replacement certificate blocks the first HTTP request until the
  operator updates the pin

### MACHINES-S21 A BMC left at its vendor default trusts the artifact server

Proves: MACHINES-19, MACHINES-66, REDFISH-4, REDFISH-5, REDFISH-6.

- Given a physical Machine with the default `virtualMedia.verification`
  whose BMC does not yet hold the artifact server's certificate and does not
  verify media fetches
- When the operator runs `bootwright apply`
- Then Bootwright imports the certificate into the BMC, enables
  verification, reads both back and then attaches the installer image
- And a BMC that publishes only a security service import receives the
  serving certificate with its issuer and trusts that issuer
- And a BMC whose security service still trusts the issuer of an earlier
  context imports this context's issuer into a free slot and keeps the
  earlier one, while a BMC with no free file-transfer slot refuses before
  any write and names the removal of an unused authority on the BMC
- And after the media is ejected Bootwright removes the authority it
  imported and leaves the earlier one
- And a BMC that publishes no certificate collection and no security service
  import blocks the Machine with `machines.media-trust-unavailable` before
  the image is attached

### REDFISH-S1 A powered-off BMC reports its drives sparsely

Proves: REDFISH-7, REDFISH-9, REDFISH-10, REDFISH-11, REDFISH-12, REDFISH-13,
MACHINES-33, MACHINES-44, MACHINES-89.

- Given a powered-off physical Machine whose BMC lists two drives with
  protocol `Unknown` and no state, serial number, capacity, media type or
  chassis link
- When the operator runs `bootwright machine discover --dry-run`
- Then Bootwright plans the RAM-only inventory boot and names the unproved
  evidence, for example `protocol not reported as SAS, SATA or NVMe`
- And `Removable: true`, a protocol such as `USB` or `iSCSI`, `Critical`
  health, a spare designation or a link from another chassis is refused before
  any boot
- And a qualified Redfish inventory that selects the declared disks skips the
  boot
- And an inventory boot whose listener returns HTTP 403 stops with `disk
  discovery stopped during private HTTPS media delivery` and the HTTP 403
  description first, and its `next` names the apply of the `ArtifactServer`
- And `bootwright machine bmc info` shows each protocol and media type as a
  Redfish enum value or as `missing`, `empty` or `unrecognized`, and each
  identity as `reported`, `missing`, `placeholder` or `invalid`

### REDFISH-S2 A RAID root and a failing drive

Proves: REDFISH-8, REDFISH-9, REDFISH-10, MACHINES-91.

- Given a Machine with an explicit root overwrite on a verified local RAID
  volume
- When the powered-off host reports the volume and its members
- Then the installer selects the volume by WWN, and a change of its backing
  drives before the boot is refused
- And a powered-off direct drive with a missing state needs the inventory boot
- And a later drive with `Critical` health blocks discovery even after an
  entry with a missing state
- And if Redfish lacks the volume serial, an approved RAM boot must show the
  same WWN, serial number and capacity before the installer selects it
