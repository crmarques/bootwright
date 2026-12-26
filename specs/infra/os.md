# Operating systems

- **Area:** `os` (rules `OS-n`, codes `os.*`)
- **Owns:** What every install of an operating system does, what the installer reports,
  the login of Bootwright, the proof that a system is done, its removal
- **Related:** [machines](machines.md), [disks](disks.md), [networks](networks.md),
  [services](services.md), [calls](../core/calls.md), [safety](../lifecycle/safety.md)
- **Background:** `knowledge_base/machines/waiting-for-an-install.md`

## Model

A **MachineOS** describes one operating system with its settings. Many Machines can name
the same one in `os.install.osRef`. An extension knows the product and does the work.

| Step | Operation | What happens |
| --- | --- | --- |
| 1 | `media` | The controller makes the SSH host key of the new system, and a medium for this one Machine from the declared `image`. |
| 2 | | The medium and the private files go below a random path of the [artifact server](services.md). The machine starts from the medium. |
| 3 | `wait` | The installer proves the machine and its disks, installs, reports, and turns the machine off. |
| 4 | | The medium goes out. The machine starts from its own disk. |
| 5 | `create` | Bootwright logs in, brings the system to the declared state, restarts it once, proves everything, and writes the owner mark. |
| 6 | `read` | It finds the owner mark and reads settings back. It must answer `present`. |

### What the installer gets

| In the medium | As private files of the random path |
| --- | --- |
| The settings, the network of the install address, the UUID, the MAC addresses and the disks to prove, the public key of the login, the address of the random path, the authority of the artifact server | The private half of the SSH host key, the recovery passphrase of the disk, the values of the registration |

A hardware controller can keep a copy of the medium. So nothing in it is secret.

### What the installer says

The installer cannot be reached. It speaks through the artifact server
([calls](../core/calls.md#the-report-of-an-installer)): when it starts, which disk it
will write, how far it is, why it stops, and that it ended. The spec of the extension
names the stages. `apply` shows each one as the present step of the Machine.

## Rules

### The medium

- **OS-2** The medium MUST be a copy of the declared `image` with the answers for one
  Machine inside. The installer never asks a question.
- **OS-59** Before each use, Bootwright MUST compare the SHA-256 of `image.file` with
  `image.sha256`, and refuse another one (`os.image`). `plan` and `apply` do this before
  the first effect too.
- **OS-12** When the installer or the system cannot use the selected proxy as the
  `EgressProfile` says, `validate` MUST refuse the `MachineOS`.

### In the installer

- **OS-88** The installer MUST work in this order: bring up the network of the install
  address; report the start; prove the machine and the disks (SAFETY-6); report the root
  disk (DISKS-8); fetch the private files; write. So a wrong machine never gets a secret
  value.
- **OS-14** The installer MUST verify the artifact server with the authority in the
  medium. It has no way around this check.
- **OS-89** `wait` MUST end well only after the installer reported its end. A machine
  that is off proves nothing: it could have lost its power.
- **OS-74** When the installer stops, it MUST report which check or step failed, with
  the found and the declared value. The same sentence stands on the console of the
  machine.
- **OS-90** A report MUST hold no secret value, because the access log keeps it. The
  installer replaces them in log lines before it sends them.
- **OS-91** When the medium was read but no report came within 45 minutes, `wait` MUST
  fail (`os.no-report`). The message names what can hide a report: address, VLAN and
  bond of the install, a firewall on the way, and a wrong clock of the machine, because
  then every certificate looks invalid.
- **OS-92** When reports came but no end within the time limit, `wait` MUST fail
  (`os.installer-unfinished`) with the last report and its time.
- **OS-101** While `wait` runs, the core MUST look at the machine every 5 minutes with
  the `read` of its provider, and end `wait` (`os.installer-unfinished`) when two looks
  in a row find it off. One look proves nothing: a machine can be off for a moment while
  it starts again. No answer proves nothing either. After any other answer than
  `present` or `partial`, such as a refused login, the core looks no more.
- **OS-40** With `security.fips.enabled`, the installer itself MUST run in FIPS mode,
  because it already makes keys.
- **OS-43** With `security.diskEncryption`, the root disk MUST be encrypted. The TPM 2.0
  of the machine opens it at each start, and the recovery passphrase opens it in a
  second key slot. The installer proves the first way before it ends. A machine without
  a usable TPM 2.0 stops before the first write.
- **OS-10** Before it reports the end, the installer MUST remove from the installed
  system every copy of its answers and every secret value that it was given.

### The login

- **OS-93** Bootwright MUST make the SSH host key of the system on the controller, new
  for each try. Only the installer gets the private half. So the first login already
  knows the machine (CALLS-20), and an old system that still answers on the address is
  never taken for the new one.
- **OS-26** The installed system MUST have exactly one way in: the account `lifecycle`,
  without a password, with the public key of `os.install.keyPairRef` as its only key,
  and with `sudo` without a password. `root` is locked. SSH accepts no password.
- **OS-42** When the security settings of the `MachineOS` do not allow the type of the
  login key, `validate` MUST refuse the Machine and name its Secret (`input.invalid`).
- **OS-72** Before anything is published, `media` MUST check that the SSH settings of
  the controller allow the types of the login key and of the host key (`os.key-type`).
  Otherwise the install ends in a system that nobody can enter.
- **OS-9** With `allowedCIDRs` or `allowedMachineRefs` in `security.ssh`, the firewall of
  the system MUST accept SSH only from these sources and from the controller.

- **OS-100** The medium of a physical machine MUST be good for 2 hours. As its last check
  before it writes a disk, the installer compares this end with the date that the
  artifact server gives in its answer, and stops after it (`os.medium-expired`). So a medium that a
  killed command left does nothing when somebody turns the machine on days later.

### After the first start

- **OS-94** Before `create` changes anything, it MUST prove the host key, the UUID and
  the MAC addresses of the machine (MACHINES-100).
- **OS-6** The host name of the system MUST be the `fqdn` of its Machine.
- **OS-18** `create` MUST apply the composed [network](networks.md) under a checkpoint
  that goes back by itself, and keep it only after a new login works.
- **OS-95** `create` MUST bring in every setting, also time, trust, proxy, registration
  and packages, then update the packages, and then restart the system once. The proof of
  OS-45 comes after this restart.
- **OS-45** A system MUST count as done only when all of this is read back from it:

  | Subject | Proof |
  | --- | --- |
  | Access | A login with the host key of OS-93, as `lifecycle`, and `root` through `sudo`. |
  | Start | It runs from its own disk, and started after the last change. |
  | Version | The installed release is `version`. |
  | Network | Interfaces, addresses, MTU and routes are as composed. |
  | Settings | Language, time zone, time servers, packages and units are as declared. |
  | Security | Each declared setting of `security` is active. |
  | Registration | The system is registered with the declared server, which answers it. |

  Otherwise the unit fails (`os.not-proved`), and the message names each difference.
- **OS-96** `create` MUST write the owner mark as its last act, after this proof. So a
  system with the mark was complete once.

### Reading

- **OS-97** `read` MUST answer with the first row that holds. Until the owner mark is
  written, the host key of the record is the native id of the system (SAFETY-1).

  | `read` finds | Answer |
  | --- | --- |
  | The record holds no host key. | `absent` |
  | Nothing answers on the address, or the login is refused. | `unknown` |
  | Another host key, or the owner mark of another context. | `foreign` |
  | The host key, but no owner mark. | `partial` |
  | The host key and the owner mark. The real values go into `declared` (CALLS-4). | `present` |

### Removal

- **OS-50** `remove` MUST first give back the registration of the system, and prove that
  the system has none any more. It does this only after the proof of OS-94.
- **OS-98** As its last act, `remove` MUST delete the owner mark, clear every signature
  of the root disk, and then turn the system off, in this order. So a system that lost
  its disk never answers `present`, the machine cannot start it again, and the next
  install finds a blank disk. It touches no other disk.
- **OS-99** When the system does not answer or refuses the login, its removal MUST go on
  without OS-50 and OS-98. MACHINES-106 then still protects a physical machine that is
  on. A note then names the entry of the system on its registration server (`os.left`),
  and another one the old system on the root disk of a physical machine
  (`destroy.not-cleared`). The record keeps the name of this disk until a new installer
  names its own (DISKS-8), or until the Machine is `done` without `os.install`: then the
  installer of a cluster writes its disks. Until then, each later removal MUST give these
  notes again, also when an `apply` made the first one (BUILD-15).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `os.image` | OS-59 | Copy the image again from the vendor, or correct `image.sha256`. |
| `os.key-type` | OS-72 | Declare a login key of a type that the message names. |
| `os.no-report` | OS-91 | Look at the console of the machine. Check the named address, VLAN, bond, route and clock. Turn the machine off, then run `apply` again. |
| `os.installer-unfinished` | OS-92, OS-101 | Look at `bootwright logs`. When the machine is on, look at its console, then turn it off. When it is off, look what turned it off. Then run `apply` again. |
| `os.medium-expired` | OS-100 | Turn the machine off, then run `apply` again. |
| `os.not-proved` | OS-45 | Correct the named difference in the input or in the network, then run `apply` again. |
| `os.left` | OS-99: a note | Delete the named entry on the registration server. |

## Kinds

- [MachineOS](../../apis/core/MachineOS.yaml), and `spec.os.install` of
  [Machine](../../apis/core/Machine.yaml)
