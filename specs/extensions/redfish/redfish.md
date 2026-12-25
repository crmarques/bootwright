# Redfish

- **Area:** `redfish` (rules `REDFISH-n`, codes `redfish.*`)
- **Owns:** `MachineProvider` for physical machines behind a hardware controller that
  speaks Redfish: how it is asked, the start from virtual media, power
- **Related:** `specs/infra/machines.md`,
  `specs/infra/providers.md`, `specs/lifecycle/safety.md`,
  `specs/core/calls.md`

## Model

The **BMC** is the hardware controller of a `BareMetalHost`. `bmc.address` names one
system on it: `https://<host>[:<port>]/redfish/v1/Systems/<id>`. Everything goes through
its Redfish API over HTTPS, with the login on every request and without a session.

| Operation | What it does here |
| --- | --- |
| `read` | Identity, power, medium device, and the disks that the BMC lists |
| `create` | Proves the identity. Creates nothing. |
| `start` | The table of [the start](#the-start) |
| `eject` | Takes our medium out, and selects the disk when the machine is off |
| `power` | One reset, then waits for the state |
| `remove` | `power` `off`, when Bootwright turned the machine on (MACHINES-106), and `eject` |

| Answer of `read` | When |
| --- | --- |
| `present` | The declared machine answers, and our medium is not in it. |
| `partial` | The declared machine answers, and our medium is still in it. |
| `foreign` | Another machine answers: other MAC addresses, or another UUID than in the record. |
| `unknown` | No answer, a refused login, or an incomplete identity. |

### The start

Each step proves its result by reading, never by the status code of a request.

| # | Step | Proof | Limit |
| --- | --- | --- | --- |
| 1 | Fetch the first byte of the medium from the controller, at exactly the address that the BMC gets | Status 200 or 206, certificate verified | 30 s |
| 2 | Read identity and power | The declared machine (SAFETY-16), and `Off` | 30 s |
| 3 | Find the medium device and read it | It is empty. Ours of an earlier try: eject it. Of others: stop. | 2 min to be empty |
| 4 | Read how the BMC checks the media server | As `virtualMedia.verification` declares | |
| 5 | Save the mark of the medium, do step 2 again, insert | The BMC accepts it | 5 min |
| 6 | Read the device until it shows our medium | The address is equal (REDFISH-20) | 4 min |
| 7 | Select the CD for one start | `Cd` and `Once`, both read back | 1 min |
| 8 | Save "turned on", do step 2 again, turn on | `On` | 2 min |

After step 8 only the installer decides. `On` proves nothing about the start: the log of
the artifact server shows whether the medium is read (CALLS-27).

## Rules

### Requests

- **MACHINES-12** An address that does not have the form above, down to one system, MUST
  be refused (`input.invalid`). Bootwright never takes the first system of a list.
- **REDFISH-1** With `verification: certificate`, the BMC MUST show exactly the declared
  server certificate, compared byte by byte before the login is sent. Only here the
  host name is not compared.
- **REDFISH-16** A reference in an answer MUST be followed only when scheme, host and
  port stay the same. One that leads to another system than the declared one is refused.
- **REDFISH-17** An answer MUST be handled by this table. The message gives the status,
  the message id of the BMC and the path in one short line, never a body, a login or
  the address of a medium.

  | Class | Which | What happens |
  | --- | --- | --- |
  | Not trusted | The certificate does not fit. | Ends at once (`redfish.not-trusted`). |
  | Refused | 401, 403, or a message id that names a missing privilege, with any status | Ends at once (`redfish.refused`). |
  | Busy | On a read: a lost connection, 429, 500, 502, 503, 504 | Asked again after 2 and 4 seconds, at most 30 seconds in all. Then `redfish.no-answer`. |
  | Busy | On an insert, an eject or a reset: 409, 429, 503 | The state is read and the request sent again after 5 and 10 seconds, at most three times in all. |
  | Changed meanwhile | On a change of `Boot`: 409, 412, 429, 503 | Read again, with the new `ETag`, after 5 and 10 seconds. |
  | Success with an `error` body | Its message id says success. | It is a success. |
  | Anything else | | Ends (`redfish.failed`). |

- **REDFISH-18** After a request that changes something got no answer, the state MUST be
  read before anything is sent again. A reset is sent again only when the connection
  failed before the request left.

### Medium

- **REDFISH-19** The medium device MUST be the first CD or DVD among the devices of the
  system and of each manager that the system names. A manager that also manages another
  system does not count, because the medium could go into that one. One that does not
  say what it manages counts only when the BMC lists exactly one system. When one of these
  lists cannot be read, the call ends. It never means "no device" or "empty".
- **REDFISH-20** A medium is ours only when the path of its address has the SHA-256 that
  was saved before the insert. Host and port do not count, because some BMCs give them
  back changed. A device without `Inserted` and `Image` that says `NotConnected` is
  empty. Any other one that does not say what it holds counts as one with a medium of
  others. Only right after our own eject, `eject` waits until the device says "empty".
- **REDFISH-21** An insert MUST go only into a device that was read as empty. When the
  BMC cannot fetch the medium, Bootwright ejects it, reads "empty", and tries again
  after 15, 30, 60 and 120 seconds. After the fifth failure the call ends
  (`redfish.no-medium`).
- **REDFISH-22** `virtualMedia.verification` MUST be what the BMC really does. With
  `verified`, the BMC reports that it checks the certificate of the media server. With
  `unverified`, it must not report that it does. Else the call ends before the insert
  (`redfish.media-verification`).
- **REDFISH-28** `virtualMedia.verification` of the MachineProvider MUST count for each
  of its hosts that declares none, and the value of the host wins. Without both, it is
  `verified`.
- **REDFISH-23** Bootwright MUST NOT write a setting of the BMC or of the firmware, and
  no certificate. The only writes are: insert, eject, reset, and the choice of the
  device for one start.

### Boot and power

- **REDFISH-24** While the machine is on, Bootwright MUST NOT write to `Boot`. The
  firmware reads the choice minutes after `On`, and a new value starts the old disk.
- **REDFISH-25** `eject` MUST take out our medium and read the device as empty within 2
  minutes. When the machine is off, it then selects `Hdd` for one start, if the BMC
  offers this value. When the BMC refuses that, the call only gives a note: without the
  medium, the machine starts from its disk anyway. A medium of others stays.
- **REDFISH-26** `on`, `stop` and `off` MUST use only a reset type that the BMC offers
  for exactly this: `ForceOn` or `On`, `GracefulShutdown`, `ForceOff`. No type stands
  in for another. The state must come within 2 minutes, for `stop` within 5
  (`redfish.no-power-change`). After a refusal with the status 409, 429 or 503,
  Bootwright reads the state and sends the request again, up to three times.

### For people

- **REDFISH-27** `disks` of `read` MUST show what the BMC lists, and "not reported" for
  each missing value or placeholder such as `Unknown`, `N/A` or a size of 0. It never
  refuses and never proves a disk.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `redfish.not-trusted` | REDFISH-17, REDFISH-1 | Compare the certificate of the BMC with `bmc.tls`. Declare the right authority or certificate. |
| `redfish.refused` | REDFISH-17 | Check the login and its rights: read, virtual media, power. Do not repeat it often, the BMC can lock the account. |
| `redfish.no-answer` | REDFISH-17 | Check address, route and firewall between the controller and the BMC. |
| `redfish.failed` | REDFISH-17 | Read the status and message id in the message. Look into the log of the BMC. |
| `redfish.medium-server` | Step 1 of the start | Check the `ArtifactServer`: does it run, and is its certificate valid for this address? |
| `redfish.no-device` | REDFISH-19: no CD or DVD device | Turn virtual media on in the BMC. It may need a licence of the vendor. |
| `redfish.foreign-medium` | Step 3 of the start | Take the medium out with the console of the BMC, when nobody needs it. |
| `redfish.media-verification` | REDFISH-22 | Change the setting on the BMC, or `virtualMedia.verification` of the host. For `verified`, the BMC also needs the authority of the artifact server. |
| `redfish.no-medium` | REDFISH-21, step 6 of the start | Check route and firewall from the BMC to the artifact server. When other machines work, restart this BMC with its own console. |
| `redfish.no-boot-choice` | Step 7 of the start | Look on the BMC whether a start from virtual media is allowed. |
| `redfish.no-power-change` | REDFISH-26 | Look at the machine with the console of the BMC. |

## Kinds

- `MachineProvider`, `BareMetalHost`; the schema of `config` is in
  `extensions/redfish/MachineProvider/implementation.yaml`
