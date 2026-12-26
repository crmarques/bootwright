# redfish

Physical machines behind a hardware controller (BMC) that speaks Redfish. It serves
`MachineProvider` with `extension: redfish`. The rules are in
`specs/extensions/redfish/redfish.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Address | `https://<host>[:<port>]/redfish/v1/Systems/<id>`: exactly one system |
| Machines | One `BareMetalHost` per system. A BMC with several systems needs one object for each, with its own address, and a CD or DVD device of its own. |
| Start | From virtual media (CD or DVD) that the BMC fetches over HTTPS from the artifact server |
| Power | On, stop by the operating system, cut |
| Trust of the BMC | An authority, one exact certificate, or none (`bmc.tls`) |
| Capture | Nothing. The MAC addresses are proved. When they differ, it is another machine. |
| Not | Firmware settings, certificates and settings of the BMC, a restart of the BMC, RAID volumes, updates |

## What it needs

- A BMC login that may read, use virtual media and switch the power. The right to
  change security settings is not needed.
- A route from the controller to the BMC (443) and from the BMC to the artifact server.
  Neither uses a proxy. Name the endpoint of the artifact server by IP address when the
  BMC has no DNS.
- `virtualMedia.verification: verified` needs a BMC that checks the certificate of the
  media server, and that already trusts the authority of the artifact server. A person
  sets that on the BMC. Else declare `unverified`: in the `config` of the
  `MachineProvider` for all its hosts, or in that of one host, which wins. The medium of
  a cluster holds secrets, so use then a network that nobody else can reach.
- Each MAC address of the machine in `nics`, also of unused ports. InfiniBand ports,
  virtual ports and the internal link to the BMC do not count.
  `bootwright machine inspect --name <machine>` shows the others.
- The machine must be off before the first install.

## Owner mark

A physical machine has none: it is declared, not owned. The record holds the system
UUID, the SHA-256 of the path of our medium, and when Bootwright turned the machine on.
The owner mark is in the operating system or in the cluster.

## Without Bootwright

Use the console or the tools of the vendor. Nothing of Bootwright runs on the BMC. The
runbook does the same as `apply` with `curl`: it proves the machine, puts the medium in,
starts from it, takes it out and turns the machine on. It never turns a machine off.

| Task | How |
| --- | --- |
| Power, console, virtual media | The web console of the BMC |
| Start from a medium by hand | Insert the medium, choose CD for one start, turn the machine on. Do not change the boot device again before the installer runs. |
| "Cannot fetch the medium" on one machine while its siblings work | Restart the BMC itself in its console. It does not change the power of the machine. |
| Firmware, RAID, TPM | The tools of the vendor. Clear old TPM keys before an install with disk encryption. |

After a changed network card, `bootwright machine inspect` shows the difference. Correct
`nics` in the input.

## What `destroy` leaves

The machine without our medium, and off when Bootwright had turned it on.

- Bootwright turned it on less than 6 hours ago, and our medium is still in it: our
  installer runs there, and Bootwright cuts the power.
- Else others can have installed it since. Bootwright waits up to 5 minutes until it is
  off by itself. When it is still on, `destroy` stops with `safety.machine-on`. Look
  what runs there. When others use the machine now, run `bootwright forget`. Else turn
  it off, and run `destroy` again.
- Bootwright never turned it on: it stays as it is.

The settings of the BMC and the medium of others are not touched. Disks: see `DISKS-13`.

## Vendor tools and APIs

| Used for | Resource | Document |
| --- | --- | --- |
| Identity, power, one start from CD | `ComputerSystem`, `EthernetInterfaces`, `ComputerSystem.Reset` | [ComputerSystem](https://redfish.dmtf.org/schemas/v1/ComputerSystem.json), [EthernetInterface](https://redfish.dmtf.org/schemas/v1/EthernetInterface.json) |
| Medium | `VirtualMedia` with `InsertMedia` and `EjectMedia`, `Task` | [VirtualMedia](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json), [Task](https://redfish.dmtf.org/schemas/v1/Task.json) |
| Whether the media server is checked | `VirtualMedia.VerifyCertificate`; when a manager has it, `HttpsTransferCertVerification` of its `SecurityService` decides | [VirtualMedia](https://redfish.dmtf.org/schemas/v1/VirtualMedia.json), [Huawei iBMC security service](https://support.huawei.com/enterprise/en/doc/EDOC1000126992/38fba778/modifying-security-service-resource-collection-information) |
| Disks, for people | `Storage`, `Volume`, `Drive` | [Storage](https://redfish.dmtf.org/schemas/v1/Storage.json) |
| How requests and errors work | | [Redfish specification DSP0266](https://www.dmtf.org/sites/default/files/standards/documents/DSP0266_1.15.0.pdf) |

## Not proved yet

Only one family of BMCs was used on real hardware: Huawei and xFusion iBMC, firmware
3.08.

- Any other vendor, such as iDRAC, iLO, Supermicro or OpenBMC.
- A fetch of the medium with `verification: verified`. Only `unverified` over HTTPS
  worked.
- An artifact server certificate with another key than RSA 2048, for a complete fetch.
- `Hdd` for one start: one iBMC refused it once with 412 and took it after a new read.
- A complete physical install with this code. Its parts ran in earlier versions. In
  December 2026 whole installs ran behind a stand-in for an iBMC: medium over HTTPS, one
  start from CD, power, eject.
- Whether an empty iBMC device reports `Inserted: false`, or only `NotConnected`.
- How the task of a good insert ends. Only failed ones were recorded. An insert whose
  task still runs after 4 minutes counts as failed, also when the device shows the
  medium.
- How long a BMC says `Off` while a machine starts again. An install ends when two looks,
  5 minutes apart, both find the machine off.
- The network ports while the machine is off. A BMC that leaves them out then makes the
  machine `unknown`, and nothing is done with it.
- `bmc.tls` with `verification: certificate` on real hardware.
- A BMC with several systems. A manager counts only when it names this system alone, or
  names none and the BMC lists one system. Whether each system has a CD device of its own
  is not known.
- Whether a BMC marks a virtual port with `EthernetInterfaceType: Virtual`, and gives an
  InfiniBand port its address of 20 bytes. Else the port counts, and the machine is
  refused until the port is declared or gone.
- What a BMC does after 409, 429 or 503 to an insert, an eject or a reset. Only for the
  boot choice was a second try seen to work.
- Units that need the vendor's own action `VmmControl` for a medium. An old note names
  some of xFusion. Only the standard actions are used here.
- The runbook followed by a person on a real BMC.

The tests run against a fake controller on loopback that repeats the recorded answers of
iBMC. They prove the order and the limits, not what another firmware does. The runbook
is pasted into a real `bash` with the real `curl`.
