# Machines

- **Area:** `machines` (rules `MACHINES-n`, codes `machines.*`)
- **Owns:** `Machine` and `BareMetalHost`: who installs the system, what identifies a
  physical machine, when a medium goes in and out, the `machine` commands
- **Related:** [providers](providers.md), [disks](disks.md), [networks](networks.md),
  [os](os.md), [safety](../lifecycle/safety.md), [calls](../core/calls.md)

## Model

A **Machine** is one computer. A cluster gives it a role by naming it. A
**BareMetalHost** is the inventory of one physical computer: its hardware controller
(`bmc`) and all its network ports.

| `os` | Who writes the operating system | What Bootwright does |
| --- | --- | --- |
| `install` | Bootwright ([os](os.md)) | Identifies or creates the machine, installs it, logs in |
| `clusterInstalled` | The installer of its [cluster](clusters.md) | Identifies or creates it. The cluster starts it. |
| `provided` | Others, before | Only logs in |

| `hardware` names | The machine is | Its ports and disks are |
| --- | --- | --- |
| `hostRef` | Physical. It is declared and identified, never owned. | The `nics` of the `BareMetalHost`; `rootDisk` and `dataDisks` of the Machine |
| `providerRef` and `profileRef` | Virtual. The [provider](providers.md) creates it, and Bootwright owns it. | The `nics` of the Machine; one empty disk of the profile |

### The life of a physical machine

```
 off, as the operator left it
  │ prove MAC addresses, UUID and "off" ──► insert medium ──► prove again ──► on
  ▼
 installer runs from the medium
  │ it ends: system install ─► the machine is off     cluster ─► the cluster is complete
  ▼
 medium out ──► the machine starts from its own disk
```

Nothing before the first arrow changes the machine. The proof of the disks follows on
the machine itself ([disks](disks.md)).

## Rules

### Declaration

- **MACHINES-57** A `BareMetalHost` MUST name a provider of physical machines, and
  `hardware.providerRef` one that creates virtual machines (`input.invalid`).
- **MACHINES-15** Two NICs of one Machine or `BareMetalHost` MUST NOT have the same
  name or MAC address (`input.invalid`).
- **MACHINES-9** A second Machine with `access.local` MUST be refused
  (`input.invalid`). The one that has it is the controller.

### The hardware controller

- **MACHINES-77** Bootwright MUST verify the hardware controller as `bmc.tls` declares
  before it sends the login. It connects directly to the host of `bmc.address`: no
  proxy, no redirect to another host, no fallback to other trust.
- **MACHINES-99** A login that the hardware controller refuses MUST NOT be sent again
  in the same call, because repeated tries lock the account.

### Identity of a physical machine

These rules say what SAFETY-16 and SAFETY-6 compare.

- **MACHINES-100** The MAC addresses of a machine MUST be the permanent addresses of
  all its Ethernet ports, whether they are used or not. A port that is a member of a
  bond counts with its own address, not that of the bond. Three do not count: the
  internal link between the hardware controller and the operating system, seen from
  either side, an InfiniBand port, and a virtual function of a port (SR-IOV).
- **MACHINES-23** When the hardware controller leaves out a port, an address or a part
  of the answer, the identity MUST be `unknown` (`safety.unknown`), never equal and
  never different.
- **MACHINES-101** A UUID MUST be compared without blanks and in lower case. One that
  only says "not set" is no identity, and the machine is refused (`safety.identity`):
  all zeros, all `f`, or `03000200-0400-0500-0006-000700080009`.
- **MACHINES-102** A machine that reports the UUID or a MAC address of the controller
  host itself MUST be refused (`safety.identity`).

### Start and end of an install

- **MACHINES-103** Bootwright MUST NOT turn off a machine that runs so that it can
  install it. The operator turns it off, and so shows that nothing on it is needed.
- **MACHINES-104** A medium device that holds a medium of others MUST stop the unit.
  Bootwright does not eject it. Machines behind one hardware controller can share its
  device, so they get their medium one after the other.
- **MACHINES-105** Before a start, Bootwright MUST save first which medium it inserts,
  then that it turns the machine on: each one before the effect, in the record of the
  Machine.
- **MACHINES-106** Bootwright MUST cut the power of a physical machine only in these
  cases:

  - Bootwright turned it on less than 6 hours ago, and our medium is still in it. An
    install can last that long. Later, somebody can have forgotten the medium there.
  - The operator asks for it (MACHINES-111).

  A record alone is not enough: others can have installed the machine since. When it is
  on in any other case, the clean-up of a failed try and `destroy` wait as MACHINES-113
  says, and then stop (`safety.machine-on`). The message first says to look what runs
  there, and names `bootwright forget` for a machine that others use now. One that
  Bootwright never turned on stays as it is.
- **MACHINES-113** The removal of a system (OS-98) or of a cluster shuts its machines
  down from inside, because only what we can log in to is proved ours. Bootwright MUST
  then wait up to 5 minutes until a machine is off by itself. So the last writes reach
  the data disks that stay. A machine that is still on then is `safety.machine-on`.
  When the system could not be told to go off, the step says why, beside what it waits
  for.
- **MACHINES-107** The medium MUST stay in until the installer no longer reads it: until
  the machine is off after a system install, and until the cluster is complete for a
  member. Then it goes out, before the machine starts again.
- **MACHINES-108** `read` never answers `absent` for a physical machine. Its removal
  MUST count as proved when it is off and holds no medium of this context. With
  MACHINES-106, a machine that Bootwright never turned on only needs the second.

### A provided machine

- **MACHINES-109** A `provided` Machine MUST be `done` when its login works: over SSH
  with the declared host key, or directly for `access.local`, and with the rights of
  `root` without a password. Bootwright reads this, and changes nothing for it.

### The `machine` commands

- **MACHINES-110** `machine inspect` MUST show what the hardware controller or provider
  reports beside what is declared: MAC addresses, UUID, power, medium and disks. It
  names each difference and each missing value. Some controllers give the size of a disk
  only in whole GB. When it is less than 1% beside the declared size, the serial number or
  the WWN is as declared, and the declared size is not in whole GB, it is `rounded` and no
  difference. The command works before the first `apply` and records nothing.
- **MACHINES-41** `machine power` and `machine eject` MUST refuse a `provided` Machine
  (`machines.refused`). On any other they need the proof of its identity, not a record.
- **MACHINES-42** A power command MUST report the state that it reads afterwards. When
  the asked state does not come within the time limit, the command fails.
- **MACHINES-111** `machine power --off` MUST ask the operating system to stop first,
  and cut the power when the machine is still on after 5 minutes. The question to the
  operator says so.
- **MACHINES-112** `machine eject` MUST take out only a medium of this context, and
  MUST refuse while the machine is on and the unit that started it is not `done`
  (`machines.refused`).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `machines.refused` | MACHINES-41, MACHINES-112 | Use the tools of the owner for a `provided` machine. Turn the machine off before its medium goes out. |

## Kinds

- [Machine](../../apis/core/Machine.yaml),
  [BareMetalHost](../../apis/core/BareMetalHost.yaml)
