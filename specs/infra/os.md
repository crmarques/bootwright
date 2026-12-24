# Operating systems

- **Area:** `os` (rules `OS-n`, codes `os.*`)
- **Owns:** The contract of an operating system install, for any
  `MachineOS` implementation: from the image to the proof, and back to removal
- **Related:** [interfaces](../core/interfaces.md), [disks](disks.md),
  [networks](networks.md), [services](services.md),
  [interrupted installs](os-interrupted.md)

## Model

| Kind | Declares | Used by |
| --- | --- | --- |
| `MachineOS` | One operating system: its `extension`, `version`, `image` or `template`, artifact server, egress, time servers, system settings and the `config` of its extension. | A Machine with `spec.os.install.osRef` or `spec.hardware.maintenanceOSRef` ([disks](disks.md#the-ram-only-system)). |

An install is one [step](../lifecycle/plan.md). It needs the Machine and what
its `MachineOS` names: with an image, also an `ArtifactServer` and the step
`MachineOS/<name>/image` (PLAN-83). The parts of an install have a fixed order:

1. Record a new install id as intent. Generate the SSH host keys.
2. `prepare`: build the boot medium with the installer's answers.
3. Publish the medium and the private files.
4. Start the installer. It installs, writes the owner mark and powers off.
5. Eject the medium. Start the installed disk.
6. `act`: apply the network and other settings to the running system.
7. `observe`: prove the install, record it, withdraw what was published.

With a template, a [clone](#template) replaces parts 2 to 5.

The **owner mark** is a file on the installed system that only root can read.
It holds the context id, the Machine name and the **install id**. Medium,
private files and keys of an install are private files of its step on the
controller. DATAFLOW-5 says how a machine gets them.

Bootwright owns only a system that it installed, never a `provided` one.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Installed system | The owner mark. It must match any recorded install id. | Proof that the virtual machine or root disk does not exist, a fresh root disk (MACHINES-59), or verified removal of this installation on the same hardware (OS-55) with no use in between. |
| Registration | The identity that Bootwright recorded. The system must report the same one. | The system reports no registration. |
| Published content | The recorded path below this context's own folder. | The path does not exist. |

A live system without the expected mark is `foreign`, unless a verified
removal accounts for it. Power state and missing records never prove absence.

## Rules

### Image and template

- **OS-1** For `spec.os.install`, Bootwright MUST use exactly the `MachineOS`
  implementation of the extension that the named `MachineOS` selects, and
  exactly one source: an `image` or a `template`. Rules about media, answers
  and the start of an installer hold only for an image.
- **OS-2** The installer MUST build the boot medium from the declared `image`
  of the `MachineOS` and put its answers inside it.
- **OS-59** During planning, Bootwright MUST show the resolved digest and
  source of each `spec.image` and compare both with the recorded values.
  Changed bytes at the same URL are a changed input. Before use, it MUST
  verify the image against the approved digest and block on a mismatch.

  | Subject | Behavior |
  | --- | --- |
  | `image.sha256` | Always identifies the selected image. |
  | Packed `image.artifact` | `catalog artifact add --sha256` identifies the download. Verify both digests before staging. |
  | `image.url` | Gives the raw image, stored as `machine-image-<sha256>` once verified. With a pinned digest, matching catalog bytes come first. Without one, hash the current response when a new operation is planned. |
  | Redirect, query | Only `https` on the same authority. The query never appears in a diagnostic or in catalog metadata. |

- **OS-5** When an `initial` field of the `MachineOS`, or of an object that
  it names, changes after an install, Bootwright MUST report
  `apply.initial-field-changed` and MUST NOT install again. The change acts at
  the next install: after a verified `destroy`, or after a `forget` with what
  DESTROY-46 asks.

### Disks

- **OS-4** Bootwright MUST start an installer only on a Machine whose
  installed system observes as `absent`, or as the continuation `retry` of
  OS-70, or whose install was given up with `forget`, under DESTROY-46.
- **OS-17** Bootwright MUST give the installer the recorded identity of every
  disk that the install overwrites or clears: the root disk, and each data
  disk with `onInstall: metadataClear`. The installer MUST stop before its
  first write to a disk whose identity does not match (SAFETY-6). It proves
  the root disk positively: one whole, fixed, writable disk has the recorded
  WWN, serial number and exact size, and no other disk reports either number.
  It ignores a device whose identity it cannot read.
- **OS-74** A check of the installer that stops the installation MUST say
  which check failed, and on which disk or address, in one line before it
  ends: on the console of the machine, in its own log, and in a file that
  keeps the first refusal of the attempt. A command that fails outside a named
  check names its section and line.

### Private content and media

- **OS-3** Bootwright MUST NOT put a secret value in the installer's answers
  or in the boot medium. The one exception is the host key of a RAM-only
  system (MACHINES-96): it serves one boot, and its medium is private content.
- **OS-13** Bootwright MUST give the installer the private host keys, and any
  other secret value that it needs, only as private content of an artifact
  server ([services](services.md#artifact-delivery)).
- **OS-14** The installer MUST verify the artifact server with the CA
  certificate that Bootwright put into the medium.
- **OS-10** The installer MUST remove every copy of its answers from the
  installed system as its last part.
- **OS-15** When the install is done, Bootwright MUST remove from the artifact
  server everything that it published for that install.
- **OS-16** When the installer has powered the machine off, Bootwright MUST
  eject the medium before it starts the installed disk.

### Network and egress

- **OS-6** Bootwright MUST set the host name of the installed system to the
  Machine's fully qualified name ([machines](machines.md)).
- **OS-18** After the installed system first starts, Bootwright MUST apply the
  composed [network settings](networks.md) of the Machine under a checkpoint
  that rolls back by itself. It MUST NOT commit the checkpoint before the
  lifecycle login answers again.
- **OS-11** Where the `MachineOS` selects an `EgressProfile`, Bootwright MUST
  configure its Proxy, without credentials, for each package source and
  registration that goes through it. A source whose host `noProxy` covers is
  configured for direct access.
- **OS-12** Bootwright MUST apply the selected `EgressProfile` to each
  destination of the installer on its own. If the installer cannot use that
  Proxy, or cannot split destinations as `noProxy` asks, Bootwright MUST
  refuse the install before it starts the machine. A Proxy that no
  destination takes is not examined and does not appear in the request.

The installer brings up one static address of the Machine before it reads
files from the artifact server.

### Access to the installed system

- **OS-22** Before Bootwright starts an installer or makes a clone, it MUST
  record a new install id, and the version of the lifecycle key that the system
  gets.
- **OS-23** The installer MUST write the owner mark on the installed system.
- **OS-24** Before an install, Bootwright MUST generate the SSH host key pairs
  of the system and keep them in the keyring as the value `ssh-host-keys`
  that the Machine produces.
- **OS-25** Bootwright MUST connect to an installed system only when the
  system presents one of the host keys that Bootwright generated for it or,
  under OS-87, the one that `machine trust` recorded.
- **OS-87** After a restore, a running system can be newer than the record of
  its install, with an install id and host keys that this context does not
  know. Then Bootwright MUST offer to take it back: `bootwright machine trust`
  records its host key, and the next plan has a `trust` effect that names both
  install ids (SAFETY-9). Before that, the step is blocked with
  `trust.host-key-not-trusted`.
- **OS-26** The installer MUST create the lifecycle login: the account
  `lifecycle`, with no password, the public part of the key pair that
  `os.install.keyPairRef` of the Machine names as its only key, and `sudo`
  without a password. That pair is the **lifecycle key** of the Machine.
- **OS-27** Bootwright MUST reach an installed system for its own steps only
  through the lifecycle login.
- **OS-7** Bootwright MUST lock the root account of the installed system.
- **OS-8** Bootwright MUST turn off SSH password login on the installed system.
- **OS-9** Where the `MachineOS` declares `security.ssh.allowedSources`, the
  firewall of the installed system MUST accept SSH only from those sources
  and from the controller (DEC-99).
- **OS-41** Bootwright MUST generate only host keys of a type that the
  security settings of the `MachineOS` accept.
- **OS-42** If the security settings of the `MachineOS` do not accept the type
  of the lifecycle key of a Machine, Bootwright MUST refuse that Machine
  (`os.invalid`) and name its Secret.
- **OS-72** Before an install publishes or starts anything, Bootwright MUST
  check that the SSH crypto policy of the controller admits the types of the
  lifecycle key and of the host keys. It names each key by its reference:
  `Secret/<name>` as given, and `Machine/<name>/ssh-host-keys`. A type that
  the policy excludes, or a policy that cannot be read, refuses the install
  (OS-73).

A controller without a backup reaches the system only through
[recovery](../lifecycle/recovery.md).

### Template

- **OS-19** Where the `MachineOS` selects a template, Bootwright MUST install
  the Machine as a clone of it (feature `clone` of the provider) and MUST NOT
  start an installer on it. It never falls back to an installer when the
  clone or its proof is not available.
- **OS-57** For a template, `validate` MUST refuse fields that only an
  installer can honor. Bootwright MUST pin the identity of the template when
  it plans, check it again before the clone, and block when it changed. The
  template supplies packages and security settings, which OS-45 proves.
- **OS-20** Bootwright MUST give a clone its host keys, lifecycle login,
  network and owner mark for its first start, and only to the clone that this
  context's allocation record names. They hold a private key. So after that
  start, and in a removal, it MUST delete them from the provider and prove it.

The powered-off clone and its enrollment have separate records.

### Proof of an install

- **OS-45** Bootwright MUST record an install `done` only when all of these
  hold:

  | Subject | Proof |
  | --- | --- |
  | Access | The system answers through the lifecycle login, with a host key of OS-25. |
  | Identity | The owner mark holds this context id and the recorded install id. |
  | Start | The medium is ejected and the machine runs from its installed disk. |
  | Network | The composed interfaces, addresses and routes read back as declared. |
  | Version | The installed version is one that the `MachineOS` admits. |
  | Security | Each security setting that the `MachineOS` asks for reads back as active. |
  | Registration | Its identity is recorded, where the `MachineOS` registers the system. |

- **OS-32** When a registered system first answers, Bootwright MUST record the
  identity and the server of its registration.
- **OS-46** If a proof of OS-45 is missing after the installer ended,
  Bootwright MUST record the step `failed` (`os.install-not-proved`).
- **OS-47** If the machine has not powered off when the time limit of the
  installer passes, Bootwright MUST record the step `unknown`
  (`os.installer-unfinished`).
- **OS-48** When an install that is not `done` has the owner mark with this
  context id and the recorded install id, but not the complete proof,
  Bootwright MUST answer `partial` and MUST NOT start an installer.
- **OS-49** For an install that is recorded `done`, Bootwright MUST NOT compare
  the installed version with the `MachineOS`. It records the version that it
  finds, so a later update leaves the install `present`.
- **OS-60** Bootwright MUST turn an `unknown` install into `absent` only by
  positive proof of the disk state: verified absence of the virtual machine
  or root disk, or a fresh root disk (MACHINES-59). `forget`, time, an
  acceptance or a power state never do. A new install on that disk is a
  `data-loss` effect with its own acceptance. There are two exceptions: `retry`
  (OS-70), and a new install after a `forget` (DESTROY-46). Both look for an
  owner mark first (MACHINES-98).

### Day 2

- **OS-39** Bootwright MUST NOT update the packages of an installed system
  after its install step, except through an add-on run on that Machine
  (DEC-78).
- **OS-66** Bootwright MUST NOT register, register again or unregister a
  `provided` Machine, except through an add-on whose binding asks for exactly
  that change.
- **OS-78** Once the install is done, Bootwright MUST change the operating
  system only through a declared [add-on](../gitops/bindings.md) run on its
  Machine, never through a step of the core, and never start an installer for a
  changed declaration (DEC-78, DEC-79). The one exception is the lifecycle key
  of the Machine (SECRETS-103).

Such changes are, for example, packages, registration, firewall, host name or
time servers, on an installed or a `provided` Machine.

### Removal

- **OS-50** When `destroy` removes an installed Machine, Bootwright MUST give
  back its recorded registration (`undo`) before it removes the installed
  system or the machine.
- **OS-51** Bootwright MUST give back a registration only when the system
  reports the recorded identity and its own registration record names the
  same install request. It MUST verify afterwards that the registration is
  gone from the system.
- **OS-52** If the system reports another registration, Bootwright MUST leave
  it in place and list it (`destroy.left-in-place`).
- **OS-53** When the system is off at `destroy`, Bootwright MUST power it on to
  give back the registration, and power it off once that completes. A system
  that did not answer stays on for the next `destroy`.
- **OS-54** If an installed system does not answer at `destroy`, Bootwright
  MUST NOT give back its registration and MUST NOT continue the removal of
  that Machine. It names the recorded registration and its server
  (`os.registration-unreachable`). Independent, safe removal steps continue.
- **OS-55** After the registration and before it releases a physical Machine,
  Bootwright MUST remove the owner mark and the key of the lifecycle login,
  prove both gone in the same session (`undo` of the installer), and record
  the identities of machine, disk and installation. If the system cannot be
  reached, the removal stays `unknown` and the claim stays held. For an
  install that was never `done`, OS-86 holds.
- **OS-86** When an install that was never `done` and recorded no registration
  is removed, there is no system to reach. With its stop admitted (SAFETY-56)
  and the machine off, the removal MUST eject this install's medium, then
  erase what `onRemoval` says, then release the claim. A virtual machine goes
  with its disks (MACHINES-68). Before an erase, the RAM-only system proves
  the recorded root disk again and looks for an owner mark (MACHINES-98):
  another disk blocks with `safety.identity-mismatch`, no answer with
  `safety.unknown-state`, and `forget` is the way out. For a virtual machine
  whose record is older than the last restore, the effect says that its disks
  may hold a finished system. A disk with `onRemoval: retain` gets a
  `data-loss` line that says that it may hold an unfinished system.
- **OS-56** When `forget` drops an installed Machine, Bootwright MUST list as
  things that may still exist its recorded registration and its server, and each
  key that its lifecycle login still accepts, by Secret and version.

On a physical Machine the installed system stays on the disk, unless
`onRemoval` erases it. A virtual machine is deleted with its disks.

### Sensitive effects

| Effect | Class |
| --- | --- |
| An install on a root disk, with its [disk proof](machines.md) or the creation request of a new virtual machine. | `data-loss` |
| A new or changed `image.url` of a `MachineOS`, or another content source of it. | `trust` |
| Taking back an installed system with this context's owner mark, and no record or an older one (OS-87). | `trust` |

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `os.invalid` | refused | OS-42, or a check of the selected installer | Correct the `MachineOS` as the message says, then run `bootwright validate`. For a refused lifecycle key, declare another type and run `bootwright secret generate --name <secret> --renew`. |
| `os.registration-unreachable` | blocked | OS-54, OS-55, MACHINES-68: the system did not answer at `destroy`, or its virtual machine is already gone. | Make the system answer, leave it on and run the same `destroy` again. If it never can, remove the named registration with the tools of its server, then run `bootwright forget --kind Machine --name <m>`: its disks are not erased. |
| `os.install-not-proved` | failed | OS-46 | When the system is good and only could not be reached, repair that, turn the machine on (`bootwright machine power start --name <m>`) and run `bootwright apply`: it finishes the install. Else correct the input and run `bootwright apply` with the machine off: it installs again (OS-70). |

## Kinds

- [MachineOS](../../apis/core/MachineOS.yaml): every field is `initial`.
  For its own step, `image` is `live` (PLAN-83).
