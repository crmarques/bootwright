# RHEL installs

- **Extension:** `rhel` (rules `RHEL-n`; it raises the core codes `os.*`)
- **Implements:** `MachineOS`, with the features `inventoryMedium`,
  `inventoryReport` and `report`
- **Owns:** What Anaconda and Kickstart add to an install: the medium, the
  disk checks, the proof, the evidence endpoint and the RAM-only image
- **Related:** `infra/os.md`,
  interrupted installs (`infra/os-interrupted.md`),
  `infra/disks.md`, [updates](updates.md)
- **Background:** `knowledge_base/machines/installer-runtime.md`,
  `knowledge_base/machines/inventory-image-build.md`,
  `knowledge_base/machines/waiting-for-an-install.md`

## Model

The core owns the order, the records and the continuation of an install. This
file says how RHEL does each part.

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Install the system | Anaconda with a Kickstart (`autopart`, `clearpart`, `network`, `rhsm`, `%pre`, `%post`). | [Kickstart commands](https://pykickstart.readthedocs.io/en/latest/kickstart-docs.html) |
| Put the Kickstart into the install image | Lorax `mkksiso`. | [mkksiso](https://weldr.io/lorax/mkksiso.html) |
| Configure the network of the installed system | `nmstatectl apply` with a checkpoint, `nmstatectl show`. | [nmstate CLI](https://nmstate.io/cli_guide.html) |
| Read the installed version | `VERSION_ID` in `/etc/os-release`. | [os-release](https://www.freedesktop.org/software/systemd/man/latest/os-release.html) |
| Read a stopped installer | The installer environment's own `sshd`, started by the `%pre` with a forced read-only command; `ssh` through the Machine of the artifact server (OS-76). | [sshd_config ForceCommand](https://man.openbsd.org/sshd_config), [Kickstart commands](https://pykickstart.readthedocs.io/en/latest/kickstart-docs.html) |
| List or erase disks without an installed system | A RAM-only image, made from the boot medium with Lorax `mkksiso`. | [mkksiso](https://weldr.io/lorax/mkksiso.html) |
| Clear disk metadata or erase disks (MACHINES-30, MACHINES-46) | Own: zero writes with `dd` in the Kickstart `%pre`, or by the worker of the RAM-only image, after `lsblk` and `blockdev` checked the disk (MACHINES-30, DEC-180) | [dd(1)](https://man7.org/linux/man-pages/man1/dd.1.html), [blockdev(8)](https://man7.org/linux/man-pages/man8/blockdev.8.html) |

`act` applies the network first, then the [updates](updates.md#update-mode).
The proof comes last.

With `config.packageSource: image`, packages come from the install medium.
With `subscription`, they come from the content that the activation key selects.
An installed system without declared time servers keeps the vendor's default.

## Rules

### Medium, Kickstart and declaration

- **RHEL-1** The implementation MUST install with Anaconda and a Kickstart
  that it derives from the pinned declaration. It puts the Kickstart into the
  declared `image` of the `MachineOS` with Lorax `mkksiso` (OS-1, OS-2).
- **RHEL-2** The implementation MUST give the registration values, the
  recovery passphrase and the private host keys to the installer only as
  `privateFiles`, never in the Kickstart (OS-3, OS-13).
- **RHEL-3** `validate` MUST refuse a `baseURL` or `gpgKeyURL` of an entry of
  `config.repositories.configure` that is not an absolute `https` URL without
  user information (`os.invalid`). GPG checking stays on for each such
  repository. Without a `gpgKeyURL`, the key must already be on the system.
- **RHEL-4** `validate` MUST refuse a `MachineOS` with `os.invalid` when a
  condition of this table holds.

  | Subject | Condition |
  | --- | --- |
  | Release | `version` is not `<major>.<minor>`, for example `9.8`. |
  | Subscription content | `config.packageSource` is `subscription`, or a subscription repository is enabled or disabled, without `config.subscription`. |
  | Firewall | `security.firewall.enabled` is `true` without `firewalld` in `packages.install`. |
  | SSH sources | `security.ssh.allowedSources` without `security.firewall.enabled: true`. |
  | Services | `services.disabled` names `sshd`, which is always enabled. |
  | Template (OS-57) | `artifactServer`, `localization`, `packages`, `services`, `security`, or a `config` field that only the installer honors: `packageSource`, `partitioning`, `packages`, `repositories`, `selinux`. |

- **RHEL-5** Where the `MachineOS` declares `security.ssh.allowedSources`, the
  Kickstart MUST write firewalld rich rules that accept SSH only from those
  sources and from the controller (OS-9, DEC-99).

The Kickstart removes its own copies in its last part (OS-10).

### Proxy

- **RHEL-6** Where the `MachineOS` selects an `EgressProfile`, the Kickstart
  MUST write the address of its Proxy, without credentials, as `proxy=` into
  the `.repo` file of each configured repository. A repository whose host
  `noProxy` covers gets an empty `proxy=` (OS-11).
- **RHEL-7** The implementation MUST refuse, before boot, a Proxy that a
  destination takes and that asks for a login, presents its own CA or is
  addressed over `https`. The Kickstart and `rhsm.conf` carry only an `http`
  address without credentials (OS-12).

When all repositories and the registration of a `MachineOS` bypass the Proxy,
the Kickstart carries no proxy text. The install request, and the pin of a host
installed from it, stay what they were. The login, CA and scheme of that Proxy
are not examined. The registration has its own [rules](updates.md#registration).

The installer brings up its one static IPv4 address from its boot options,
before it fetches its files from the artifact server.

### Disk checks of the installer

- **RHEL-8** Before the first write, the `%pre` MUST prove the root disk
  (OS-17, MACHINES-90) by all of this:

  | Subject | Condition |
  | --- | --- |
  | Path | The `/dev/disk/by-id/wwn-` path of its WWN resolves to a whole, fixed, writable disk that is not removable and not on USB. |
  | Identity | That disk reports that WWN, the recorded serial number and the exact size. |
  | Unique | No other whole SCSI or NVMe disk reports that WWN or serial number. |

  The recorded identity is the one of the inventory, or of the Linux report
  where Linux decided (MACHINES-33): the installer reads the same attributes.
- **RHEL-9** The `%pre` MUST take only whole `sd` and `nvme` disks that are
  not hidden as candidates. It ignores every other block device: the
  device-mapper, loop, zram and optical devices of its own environment, and a
  logical volume left on a data disk. It also ignores a disk whose WWN or
  serial number it cannot read. Such a disk is neither the root disk nor a
  second disk with its identity.
- **RHEL-10** The installer MUST touch only the declared disks and ignore the
  others. An undeclared disk does not block it.
- **RHEL-11** A check of the `%pre` that stops the installation MUST write its
  line (OS-74) before the script exits non-zero: to the console of the
  machine, to the log of the script and to
  `/tmp/bootwright-install-refusal`, which keeps the first refusal of the
  attempt. A command that fails outside a named check names its section and
  line.
- **RHEL-22** The implementation MUST report a failed disk read apart from a
  failed check of the system's identity.

An operator reads the refusal on the installer's shell console with
`cat /tmp/bootwright-install-refusal`, or on the console of the hardware
controller.

### Network and proof

- **RHEL-12** `act` MUST apply the composed NMState of the Machine with
  `nmstatectl apply` under a checkpoint, and commit it only under OS-18.
- **RHEL-13** The proof of an install (OS-45) MUST include all of this:

  | Subject | Proof |
  | --- | --- |
  | Network | The interfaces, addresses and routes of the composed NMState read back as declared. |
  | Version | `VERSION_ID` equals the `version` of the `MachineOS` under the update modes `none` and `release`, or has its major under `latest`. |
  | FIPS | FIPS mode is on, where `security.fips.enabled` or `config.template.requireFIPS` asks for it. |
  | Root disk | The root device is LUKS2 with a `tpm2` binding, where `security.diskEncryption` or `config.template.requireDiskEncryption` asks for it. |
  | Registration | The consumer UUID is recorded, where the `MachineOS` registers. |

Under `latest` the installed minor can be newer than `version`. OS-49 records
the minor that it finds.

### Evidence of a stopped installer

- **RHEL-14** Before its first check, the `%pre` MUST start the evidence
  endpoint of OS-75 as an `sshd` of the installer environment, on port 22 of
  the install address only. It admits only the collection key of the attempt,
  for `root`, and only from the IPv4 address of the artifact server that
  serves the installation. It runs only a fixed read-only report command, and
  refuses passwords, terminals and forwarding.
- **RHEL-15** Once Anaconda has read the Kickstart, a `%pre-install` MUST
  remove the generated includes that hold the recovery passphrase and the
  registration material, before any package is installed (OS-82).
- **RHEL-16** The report MUST say whether the installer stopped: with a
  refusal in `/tmp/bootwright-install-refusal`, or with an Anaconda traceback
  `/tmp/anaconda-tb-*`. Once it stopped, the report gives:

  | Content | Limit |
  | --- | --- |
  | The refusal line | |
  | The traceback | Up to its local variables. |
  | `anaconda.log`, `storage.log`, `program.log`, `packaging.log` and the four newest `ks-script-*.log` in `/tmp` | The last 200 lines of each, at most 64 KiB in whole lines. |

- **RHEL-17** The cause of a failed install (OS-85) MUST name the refusal
  line, or `Anaconda stopped with a traceback:` and the exception line.

A `%pre` refusal stopped before storage. A traceback may come after the
installer wrote the disk. A `%post` that fails, or an installer that stops
without a refusal or a traceback, is not recognized and ends at the time limit
(`os.installer-unfinished`). Remove a host that this installer registered with
the tools of the Satellite or of Red Hat.

### The RAM-only image

- **RHEL-18** The implementation MUST build the image that lists or clears the
  disks from the RHEL boot medium that is the `image` of the `MachineOS` of
  MACHINES-48, with Lorax `mkksiso`, as an image that runs only in RAM.
- **RHEL-19** The inventory image MUST answer the controller with SSH on port
  22 at the Machine's install address, the port that reaches the installed
  system there. It runs no other SSH server.
- **RHEL-55** `prepare` and `inventoryMedium` MUST change nothing outside the
  controller. So both are in `provesStop`, and a cut while a medium is built
  needs no confirmation that it stopped (SAFETY-67).
- **RHEL-20** An inventory boot MUST require a host that is reserved or held,
  powered off and without an installed system, a trusted RHEL medium and a
  ready managed HTTPS artifact server. The dependencies of its step
  (MACHINES-79) prepare the last two first.
- **RHEL-21** From the Linux report, only disks on local SCSI or NVMe
  transport MUST count for MACHINES-86, never removable, USB or network
  storage. A hardware RAID volume is one Linux disk over several member
  drives, so the number of Linux disks never has to equal the number of drives
  of the controller.

### The reading of the root disk

The RAM-only system of `inventoryMedium` holds the read-only collector
`shared/inspect-root.py`. `inventoryReport` gives its result as `blank` of the
disk (MACHINES-60).

- **RHEL-23** The collector MUST check that it runs in RAM and on the expected
  hardware, and read the selected disk in full.
- **RHEL-24** The collector MUST report a disk as blank only when it is all
  zero and has no holders or partitions. A read error is a failure, never
  "blank".

### Controller packages

- **RHEL-25** The implementation MUST declare these `hostPackages`: `lorax` and
  `xorriso` for `prepare` and `inventoryMedium`, and `squashfs-tools`,
  `e2fsprogs`, `binutils` and `dracut` for `inventoryMedium` alone, which only
  a physical Machine with an install or maintenance image needs. These two
  operations have the right `root`, because `mkksiso` mounts file systems.
- **RHEL-26** The paths of `unsquashfs` MUST be `/usr/bin`, then `/usr/sbin`
  (CONTROLLER-60). With a trusted `/usr/sbin/unsquashfs` alone, Bootwright
  does not install `squashfs-tools`.

`unsquashfs` extracts the file system of the installer for the SSH runtime of
the inventory image.

## Without Bootwright

| Stays running | Start and stop | Renew | Upgrade | Restore |
| --- | --- | --- | --- | --- |
| The installed host | `systemctl poweroff` and `reboot`, and the provider's power | The key of the login: add the new one to `authorized_keys`, log in with it, then remove the old one | `dnf upgrade`, then `systemctl reboot` | ReaR (`rear mkbackup`, `rear recover`), set up by the operator |
| The registration | Nothing to start | `subscription-manager` renews its certificate by itself; `refresh` after a change | `subscription-manager release --set` | `subscription-manager register` with the activation key |
| The root disk encryption (LUKS2 and TPM2) | Opens at boot | `clevis luks bind` again after the TPM2 values changed | Nothing to upgrade | The recovery passphrase at the console (OS-43) |
| The settings of the day-2 add-ons | `systemctl restart chronyd`, `firewall-cmd`, `tuned-adm profile`, `hostnamectl` | Nothing to renew | With the host | The same commands |

Vendor documents: [DNF
commands](https://dnf.readthedocs.io/en/latest/command_ref.html), [Register with
command line
tools](https://docs.redhat.com/en/documentation/subscription_central/1-latest/html/getting_started_with_rhel_system_registration/assembly-basic-reg-rhel-cli),
[Policy-based
decryption](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/security_hardening/configuring-automated-unlocking-of-encrypted-volumes-using-policy-based-decryption_security-hardening),
[Recovering a
system](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/configuring_basic_system_settings/assembly_recovering-and-restoring-a-system_configuring-basic-system-settings).

## Kinds

- `MachineOS/implementation.yaml`: the implementation, with the `config` of a
  `MachineOS` of this extension.
- `MachineOS`: the core kind that it reads.
