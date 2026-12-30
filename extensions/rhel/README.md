# rhel

Red Hat Enterprise Linux on physical and virtual machines. It serves `MachineOS` with
`extension: rhel`. The rules are in `specs/extensions/rhel/rhel.md`.

## What it supports

| Topic | Answer |
| --- | --- |
| Releases | RHEL 9 on x86_64, named as `<major>.<minor>`, for example `"9.8"` |
| Install | Unattended, from the boot image of the vendor. Packages come from a Satellite. |
| Security | SELinux always enforcing. As declared: FIPS mode, firewall, the ranges and Machines that may open SSH, root disk encrypted with LUKS2 and opened by the TPM 2.0 |
| Network | Whatever NMState describes. The install itself uses one IPv4 address, also on a bond and a VLAN. |
| Partitions | LVM on the root disk, without a separate `/home` |
| Crash dumps | On, as RHEL installs them, with some memory reserved for them. `services.disabled: [kdump]` turns both off. |
| Capture | Version, language, keyboard, time zone, FIPS mode, firewall and the name of the Satellite are read back. The rest of the settings is not. |
| Not | Red Hat's hosted service or a DVD as package source, own repositories, own partitions, updates of a finished system |

## What it needs

- The file "Boot ISO" of the release from the [Red Hat Customer
  Portal](https://access.redhat.com/downloads/content/rhel) on the controller, and its
  SHA-256 from the same page.
- On the Satellite: an activation key with a content view that has BaseOS and AppStream
  of the declared minor release, and no newer one. No older entry of the same machine
  may be left there.
- The Secrets for organization, activation key, authority of the Satellite, login key,
  and recovery passphrase. With FIPS, the login key is `ecdsaP256` or `rsa`.
- A route from the install address of the machine to the artifact server and to the
  Satellite (443). The endpoint of the artifact server is an IP address.
- Behind a proxy too, the installer of RHEL asks the Satellite once for each repository
  directly, and goes on without an answer. A firewall that drops this costs 46 seconds
  for each one. Let it reject the connection, or let it through.
- The clock of the machine must be right within the validity of the certificates.
- For encryption: the TPM 2.0 is turned on in the firmware. Many hosts are delivered
  with it off.
- The names of the NICs in the input are those that RHEL gives them. When one is wrong,
  the installer stops before it writes, and says the right ones.
- On the controller: the packages `lorax`, `xorriso`, `openssh` and `util-linux`, which
  `controller install` adds, and free disk space of three times the boot image for each
  machine that installs at the same time (about 5 GB each).

The pages of `bootwright runbook` need the same, and `jq` on the controller. They build
the medium with the same Kickstart and the same program in it, so the installer proves
the machine and the disks in the same way. The wait and the settings after it are
commands of the vendor tools below.

## Owner mark

`/etc/bootwright/owner.json` on the system. `create` writes it as its last act. Until
then, the SSH host key that the controller made identifies the system. `destroy` deletes
the mark before it clears the root disk, so an interrupted removal never looks like a
finished system.

`/boot/bootwright-owner.json` says on the disk itself whose install wrote it. The
installer writes it as soon as `/boot` exists, before the first package:

- A later try of the same context and Machine finds it and may write the disk again,
  also with `onInstall: requireBlank` and with `discover`. Nothing else allows that. A
  try that ended between the first write and the mark leaves a disk that is neither
  blank nor marked. Then you decide: clear the disk, or declare it with
  `onInstall: overwrite`.
- At its end, the installer adds the public host key of the system. When the machine
  starts from the same medium again, the installer finds the key and stops, so it never
  installs over the system that it finished.
- Right before `create` writes `/etc/bootwright/owner.json`, it takes the owner out of
  this file and leaves the host key. From then on the disk counts as one with data, also
  when the record of Bootwright is lost.

The medium of a physical machine is good for 2 hours. The time comes from the artifact
server, not from the clock of the machine.

## Without Bootwright

Nothing of Bootwright runs on the system. The account `lifecycle` with its key is an
ordinary login with `sudo`.

| Task | How |
| --- | --- |
| Start, stop | `systemctl reboot`, `systemctl poweroff` |
| Update | `dnf upgrade`, then `systemctl reboot`. Another minor release: `subscription-manager release --set <x.y>` first. Then `bootwright capture`. |
| Registration | It renews its certificate by itself. `subscription-manager refresh` after a change on the Satellite; `identity` and `unregister` to look and to leave. |
| Another login key | Add the new key to `/home/lifecycle/.ssh/authorized_keys`, log in with it, then remove the old one. |
| Another program needs the host key | `/etc/ssh/ssh_host_ecdsa_key.pub`, or what `sshd -T` names as `hostkey`. No other key is offered. |
| Time, firewall, network | `/etc/chrony.conf`, `firewall-cmd`, `nmstatectl` or `nmcli` |
| The disk does not open at start | Type the recovery passphrase at the console. After a change of the TPM: `clevis luks list -d <device>`, then `clevis luks regen -d <device> -s <slot>`. |
| Restore | Your own backup, or ReaR (`rear mkbackup`, `rear recover`). Without one: `destroy` and `apply` install it again, empty. |
| Installer stopped | The console of the machine shows the reason again every minute, and `bootwright logs --name Machine/<name>` has the last lines of each log. The machine stays on until somebody turns it off. See below for its shell. |

After a failed `apply` the medium is gone, so nearly every program of the installer gives
`Input/output error`. The shell in the second window of the console (Ctrl+B, 2) still
works, with what it can do alone. The logs are in memory: `anaconda.log`,
`packaging.log`, `storage.log`, `program.log` and `syslog` in `/tmp`, and what the
Satellite answered in `/var/log/rhsm/rhsm.log`. The last two hold the activation key.

```sh
echo /tmp/*                                                   # list the files
echo "$(</tmp/packaging.log)"                                 # show one
echo "$(</tmp/packaging.log)" > /dev/tcp/192.0.2.9/9999       # send it to `nc -l 9999`
```

The installed system has no logs of its installer, because they can hold the key too.
Everyone with an account on the machine can read the organization of the Satellite in
`/var/log/dnf.librepo.log`, where RHEL itself writes the address of each repository.

## What `destroy` leaves

When the system answers: a registration that is gone, a root disk without a partition
table, and a machine that is off. The content of the root disk can still be read by
somebody who has the disk. With disk encryption it is useless, because its key slots are
gone. Data disks stay as they are, and the report names each one that still holds
something.

When it does not answer: its entry on the Satellite, and for a physical machine the old
system on its disk. The report names both. By the source of Katello 4.16, a new install with
the same name takes the entry over. With another name, it is refused as long as the entry
exists (`rhel.already-registered`).

## Vendor tools and APIs

| Used for | Tool | Document |
| --- | --- | --- |
| Medium | `mkksiso`, in a mount namespace of `unshare` | [Lorax: mkksiso](https://weldr.io/lorax/mkksiso.html), [unshare(1)](https://man7.org/linux/man-pages/man1/unshare.1.html) |
| Host key, and the key types that the controller allows | `ssh-keygen`, `ssh -G` | [ssh-keygen(1)](https://man.openbsd.org/ssh-keygen.1), [ssh(1)](https://man.openbsd.org/ssh.1) |
| Install, registration in the installer | Kickstart: `network`, `rhsm`, `autopart`, `%pre`, `%post` | [Kickstart commands](https://pykickstart.readthedocs.io/en/latest/kickstart-docs.html), [Automatic installs of RHEL 9](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/automatically_installing_rhel/index) |
| Registration | `subscription-manager` `identity`, `repos`, `release`, `unregister` | [Register with command line tools](https://docs.redhat.com/en/documentation/subscription_central/1-latest/html/getting_started_with_rhel_system_registration/assembly-basic-reg-rhel-cli) |
| Settings of the Satellite in the installer | `rhsm.conf`, through the D-Bus service of RHSM | [RHSM D-Bus objects](https://www.candlepinproject.org/docs/subscription-manager/dbus_objects.html) |
| Network | `nmstatectl apply --no-commit`, `commit`, `rollback` | [nmstatectl](https://nmstate.io/cli_guide.html) |
| Update | `dnf upgrade --refresh` | [DNF commands](https://dnf.readthedocs.io/en/latest/command_ref.html) |
| Answers and logs that must not stay on the system | The start option `inst.nosave=all` | [Anaconda start options](https://anaconda-installer.readthedocs.io/en/latest/user-guide/boot-options.html) |
| FIPS mode | The start option `fips=1` of the installer | [Switching RHEL to FIPS mode](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/security_hardening/switching-rhel-to-fips-mode_security-hardening) |
| Disk encryption | `clevis luks bind`, `clevis luks pass`, `dracut` | [Policy-based decryption](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/security_hardening/configuring-automated-unlocking-of-encrypted-volumes-using-policy-based-decryption_security-hardening) |
| SSH sources | firewalld rich rules | [Rich language](https://firewalld.org/documentation/man-pages/firewalld.richlanguage.html) |
| Owner mark that can be read after a loss of power | The freeze of a file system, by its system call | [fsfreeze(8)](https://man7.org/linux/man-pages/man8/fsfreeze.8.html) |
| Clear the disk | `cryptsetup erase` for the key slots, then `wipefs` | [cryptsetup-erase(8)](https://man7.org/linux/man-pages/man8/cryptsetup-erase.8.html), [wipefs(8)](https://man7.org/linux/man-pages/man8/wipefs.8.html) |

`not-satellite:` as prefix of the server name, and `/etc/dnf/vars/releasever` in the
installer, are in the source of Anaconda for RHEL 9, not in its documents. Look at both
again for another major release.

## The other host keys

RHEL makes an Ed25519 and an RSA host key at the first start, because they are missing.
`sshd` never offers them, and only `root` can read the private halves. A program that
expects one of them gets no connection, and never a wrong one. So they are harmless and
stay. The service that makes them would also make a new ECDSA key if ours were lost.

## Not proved yet

Earlier versions of this install finished on physical hosts: boot image, bond with VLAN,
packages from a Satellite, encrypted root disk, power off at the end, pinned host key.

In December 2026 this version installed and removed RHEL 9.8 on virtual machines with
UEFI and TPM 2.0, behind stand-ins for an iBMC and for the Satellite. Seen there:

- A stopped installer shows its reason for 40 minutes, also without its medium.
- The mark in `/boot` is found after a loss of power, during the packages and right after
  `create`. A second start from the same medium stops before the first write, and so does
  a medium that is too old. The first write comes 13 seconds after the look at the disks.
- `rootDisk.discover`, `onInstall: overwrite`, and an NVMe root disk without a `wwn-`
  name. A data disk with a partition table that cannot be read is refused.
- FIPS, TPM 2.0, a bond with VLAN, the SSH source limits, and the Satellite through a
  proxy, all on one host. Three installs at the same time.
- The controller lost its power during three installs. The next `apply` built them again.

Still open:

- All of this on a physical host. Its disks have a write cache of their own.
- Secure Boot of a physical host from a medium of `mkksiso`.
- A data disk that leaves the bus or changes its name while the program has it open.
- A real Satellite, and a registration that it refuses: a known UUID, a wrong activation
  key or organization.
- The time limits, on slow hosts and with more installs at the same time.
- The runbook followed by a person. The tests paste it into a real `bash`, against a
  made-up system.
