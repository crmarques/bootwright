# Red Hat Enterprise Linux

- **Area:** `rhel` (rules `RHEL-n`, also `OS-30`, `OS-31` and `OS-37`; codes `rhel.*`)
- **Owns:** How the extension `rhel` implements `MachineOS`: the Kickstart, the report
  of the installer, the Satellite, disk encryption, the first login
- **Related:** `specs/infra/os.md` (what every install does), `specs/infra/disks.md`,
  `specs/infra/services.md` (artifact server, access log)
- **Background:** `knowledge_base/machines/installer-runtime.md`,
  `knowledge_base/machines/anaconda-satellite-registration.md`

## Model

RHEL is installed by its own installer, Anaconda, from the small boot image of the
vendor. The answers are in one file, the Kickstart. All packages come from the
Satellite, where the installer also registers the system. The activation key selects the
content view and the lifecycle environment there.

| Part of the Kickstart | When it runs | Its work |
| --- | --- | --- |
| Commands | | No question, no graphics; one network line; account, language, time; `poweroff` at the end |
| `%pre` | Before the installer looks at a disk | Network, report, proofs, private files. It writes the three include files below. |
| `%include` | After it | Registration, disk selection, partitions. They do not exist when `%pre` stopped, so nothing can be written. |
| `%pre-install` | The disk is divided, no package is there yet | Removes the includes with secrets, reports `installing` |
| `%packages` | | The declared packages, and those that Bootwright needs |
| `%post` | All packages are there | Encryption with the TPM, host key, login, clean-up, `finished` |

`create` does the rest over SSH, on the running system:

```
login ─► network ─► time, trust, proxy ─► repositories ─► SSH sources ─► updates
                                                                            │
           owner mark ◄── proof of everything ◄── login ◄── one restart ◄───┘
```

### The report

`GET <random path>/report/<stage>?<message>`. The message is one JSON object, percent
encoded. The Python code of this extension writes it in the installer and reads it in
`wait`.

| Stage | Sent | Members of the message |
| --- | --- | --- |
| `started` | `%pre`: the network is up | |
| `proved` | `%pre`: every check passed, nothing is written yet | `serialNumber`, `wwn`, `sizeBytes` of the root disk |
| `installing` | `%pre-install` | |
| `configuring` | The start of the first `%post` | |
| `disk` | Before `stopped` when a disk is the reason: one request for each disk | `name`, `model`, `serialNumber`, `wwn`, `sizeBytes`, `reason` |
| `log` | Before `stopped`: the last lines of a log | `file`, `part`, `text` |
| `stopped` | The installer does not go on | `code`, `message` |
| `finished` | The last act of the last `%post` | |

The message `{"serialNumber":"S4EVNX0"}` of the stage `proved` is sent as:

```
/<random path>/report/proved?%7B%22serialNumber%22%3A%22S4EVNX0%22%7D
```

## Rules

### What the input must say

- **RHEL-4** `validate` MUST refuse a `MachineOS` or its Machine when a condition of
  this table holds (`input.invalid`).

  | Subject | Condition |
  | --- | --- |
  | `version` | It is not `<major>.<minor>`, for example `9.8`. |
  | `artifactServer` | The address of the endpoint is a name. `%pre` has no name servers yet. |
  | `services.disabled` | It names `sshd`, `firewalld` with a declared firewall, or `chronyd` with `ntp`. |
  | Any text | It holds a character that would break its line in the Kickstart: a line break, a quote, a backslash or `#`. |

- **RHEL-54** With `security.fips.enabled`, `validate` MUST refuse a login key of the
  type Ed25519 (OS-42). The host key is always ECDSA P-256, which both modes accept.
- **RHEL-7** `validate` MUST refuse a proxy on the way to the Satellite that has an
  `https` address, a login or an authority of its own (OS-12). The installer can use
  only a plain `http` address.

### The medium

- **RHEL-1** `media` MUST build the medium with `mkksiso` from the declared image, with
  the Kickstart and the unchanged volume name. `fips=1` goes to the start line of the
  installer where it is declared (OS-40), and `inst.nosave=all`, so that the
  installed system keeps no copy of the Kickstart and no log of the installer. The logs
  can hold the activation key. `rd.live.check` goes out of the line: the image was
  checked before, and the check reads the whole medium over the network.
- **RHEL-59** `mkksiso` MUST run in its own mount namespace, and its temporary files
  MUST be on the disk beside the medium, never in memory. `media` first checks for free
  space of three times the image, and else fails (`rhel.no-space`).
- **RHEL-60** The private files MUST be `identity` (host key), `recovery` (passphrase),
  `organization` and `activation-key`. The Kickstart holds only their names.
- **RHEL-61** The scripts of the Kickstart MUST be files with a fixed text. Values reach
  them only as one block of data, never by putting them into program text.

### `%pre`: before the first write

- **RHEL-62** `%pre` MUST bring the network up itself, because the installer does it
  only later: with NetworkManager files that find each NIC by its permanent MAC address,
  then bond, VLAN, address and route (NETWORKS-41).
- **RHEL-63** Each NIC MUST have the name that the kernel gives it. When a declared name
  differs, `%pre` stops (`rhel.nic-name`) and reports the real name for each declared
  MAC address.
- **RHEL-64** `%pre` MUST read the identity of the machine from these places, and leave
  out the USB network device of the hardware controller (MACHINES-100).

  | What | Where |
  | --- | --- |
  | UUID | `/sys/class/dmi/id/product_uuid` |
  | MAC addresses | NICs with a `device`; in a bond, `bonding_slave/perm_hwaddr` |
  | WWN | `wwid` of the disk or its `device`, and the links in `/dev/disk/by-id` |
  | Serial number | `device/serial`, or `device/vpd_pg80` |
  | Size | `blockdev --getsize64` |

- **RHEL-9** `%pre` MUST look only at whole disks named `sd*` and `nvme*`, and
  `vd*` on a virtual machine, and skip hidden ones. It ignores every other block device, such as the memory disks of the
  installer or old logical volumes on a data disk. A disk without a readable serial
  number or WWN is never the declared one.
- **RHEL-65** The disk lines of the Kickstart MUST name the proved disk by a path below
  `/dev/disk/by-id`, in `ignoredisk --only-use` and in `clearpart --drives`. `%pre`
  writes them as its last act, after every proof and every fetch. Without them the
  installer stops.
- **RHEL-66** `%pre` MUST send `proved`, and get its answer, before it clears a data
  disk or writes the disk lines (DISKS-8). When the artifact server does not answer, it
  stops.

### The Satellite

- **OS-30** The installer MUST NOT download or run the script that a Satellite offers
  for registration. The Kickstart names the server with the prefix `not-satellite:`, and
  `%pre` sets path, port, authority and the check of the certificate itself.
- **RHEL-57** `%pre` MUST set the release that the installer asks for to the major of
  `version`, for example `9`. A content view often offers only this one. So the content
  view decides which minor is installed, and `create` compares it.
- **RHEL-67** When the installed `VERSION_ID` is not `version`, `create` MUST fail
  (`rhel.release-differs`) before it changes anything. The message names both, and the
  content view of the registration.
- **RHEL-56** `%post` MUST copy the authority of the Satellite to
  `/etc/rhsm/ca/satellite-ca.pem` of the installed system, because the installer does
  not.
- **RHEL-29** `noProxy` MUST cover the Satellite completely or not at all, since the
  Kickstart has no list of exceptions. When the Satellite is reached through the proxy,
  the installer (`rhsm --proxy`) and `rhsm.conf` of the system use it.
- **RHEL-68** When the Satellite refuses the registration because it knows the UUID of
  the machine from an earlier system, the unit MUST fail with `rhel.already-registered`.
  The message names the Satellite and the UUID. The installer reads the refusal from
  `/var/log/rhsm/rhsm.log`. No line of that file goes into a report, because it holds
  the organization and the activation key. So for any other refusal the message gives
  only the HTTP status.
- **OS-31** Bootwright MUST NOT use `subscription-manager clean`, `--force` or
  `--insecure`.
- **RHEL-69** Organization and activation key MUST NOT be an argument of a program, on
  the controller or on the machine. The installer reads them from an include in memory,
  which `%pre-install` removes.

### Reports of the installer

- **RHEL-70** A message MUST be one JSON object, percent encoded as RFC 3986 says, with
  only letters, digits and `-._~` left as they are, and at most 6,000 bytes long. A
  stage without members has an empty message.
- **RHEL-71** Every script MUST end with its next stage or with `stopped`, also after an
  error that nobody foresaw. `%onerror` sends `stopped` for a failure of the installer
  itself, such as a missing package. The Kickstart has the command `cmdline`, because
  with `text` an error of the installer waits for a person. After `stopped` a script
  never returns, and it shows the reason again every minute.
- **RHEL-72** Before `stopped`, the installer MUST send the last lines of its logs that
  belong to the failure, in at most 20 requests of `log`. It first replaces every value
  of a private file. A line that names an organization or an activation key, or that is
  too long, is left out as a whole and never cut.
- **RHEL-73** `wait` MUST read the access log every few seconds, show each new stage,
  and end when it meets `stopped` or `finished`. `stopped` becomes the failure of the
  unit, with its code and message, and with the disks and log lines as evidence.
- **RHEL-74** `wait` MUST save the disk of `proved` as the output `rootDisk` as soon as
  it meets it. `create` fails on a physical machine without it (`os.not-proved`).

### `%post`: before the first start

- **RHEL-75** With `security.diskEncryption`, `%post` MUST bind the disk to the TPM 2.0
  with `clevis`, open the disk once through this new slot, and build the start image
  again. Under FIPS the passphrase slot uses PBKDF2.
- **RHEL-76** `%post` MUST fetch the private host key, compare it with the public half
  in the medium, and make it the only host key that `sshd` shows. It writes the public
  half beside it, because other programs look for the host key there.
- **RHEL-77** The last `%post` MUST remove `/root/anaconda-ks.cfg` and
  `/root/original-ks.cfg`, which hold secret values, and then send `finished` (OS-10).

### After the first login

- **RHEL-78** `create` MUST wait at least 20 minutes for the first login and for the
  login after the restart, because physical hosts start slowly. It shows that it waits.
- **RHEL-12** `create` MUST apply the network with `nmstatectl apply --no-commit` in a
  transient `systemd` unit, and commit it over a new connection (OS-18). Each Ethernet
  interface is found by its permanent MAC address; a bond or VLAN has no such mark.
- **RHEL-5** The limit of `security.ssh` MUST be firewalld rich rules:
  one that accepts for each source, and one of lower priority that rejects the rest. The
  address from which the present connection comes is always a source.
- **RHEL-79** `create` MUST enable exactly the declared repositories in addition to
  those that the activation key gives. The proxy goes into `rhsm.conf`, never into
  `dnf.conf`.
- **RHEL-58** Before the update, `create` MUST set the release of the subscription to
  `version`. When the Satellite does not offer it, no release is set, and the content
  view alone decides.
- **RHEL-80** The update MUST be `dnf -y upgrade --refresh` in a transient `systemd`
  unit, so that a lost connection does not stop it.
- **OS-37** `create` MUST restart the system once after the network and the update, and
  know the new start by another `boot_id`.
- **RHEL-83** After the update and before the restart, `create` MUST enable and disable
  the declared units again, because an add-on of the installer or a package can change
  them. A unit that does not exist counts as disabled. The Kickstart turns the add-on
  `com_redhat_kdump` off when `services.disabled` names `kdump`, so that no memory is
  reserved for it.
- **RHEL-13** The proof of OS-45 MUST read these places:

  | Subject | Holds when |
  | --- | --- |
  | Version | `VERSION_ID` in `/etc/os-release` equals `version`. |
  | FIPS | `/proc/sys/crypto/fips_enabled` is `1`, and the crypto policy is `FIPS`. |
  | Encryption | The device of `/` lies on a LUKS2 device with a `tpm2` slot. |
  | SELinux | `getenforce` says `Enforcing`. The Kickstart always sets it. |
  | Registration | `subscription-manager identity` gives the UUID and the organization, which it asks the Satellite for. |

### Removal

- **RHEL-81** `remove` MUST run `subscription-manager unregister` and see that no
  identity is left, erase the key slots of an encrypted root disk (`cryptsetup
  erase`), then clear the partitions and the root disk with `wipefs --all
  --force`, then turn the system off (OS-50, OS-98). When the Satellite does not answer,
  it stops before the disk is touched.

### The runbook

- **RHEL-82** The pages of a Machine MUST build the medium with the same Kickstart and
  the same program as `media`, with the values as variables, and use the same order of
  commands as `create`. How the medium gets into the machine is on the page of the
  `MachineProvider`.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `rhel.no-space` | RHEL-59 | Free space below `/var/lib/bootwright`. |
| `rhel.medium` | `mkksiso` failed. | Read the named log. Check that `image.file` is the boot image of RHEL for x86_64. |
| `rhel.nic-name` | RHEL-63 | Correct `nics[].name` of the `BareMetalHost` and the names in the `MachineNetworkConfig` to the reported ones. |
| `rhel.no-tpm` | OS-43: the machine shows no TPM 2.0. | Turn the TPM on in the firmware, or declare no `diskEncryption`. |
| `rhel.fetch` | `%pre` or `%post` could not fetch a private file, or could not reach the Satellite. | Check the route, the firewall and the clock of the machine, and the named server. |
| `rhel.already-registered` | RHEL-68 | Look at the host with the named UUID on the Satellite. When it is a former system of this machine, delete it there and run `apply` again. When it is another machine that is in use, one of both needs another UUID. |
| `rhel.release-differs` | RHEL-67 | Publish a content view with the declared minor, or declare the installed one as `version`. |
| `rhel.installer` | RHEL-71: Anaconda or a script stopped for another reason. | Read the reported log lines with `bootwright logs --name <unit>`. |
| `rhel.unregister` | RHEL-81 | Make the Satellite reachable and run `destroy` again. If it is gone for ever, turn the machine off by hand first (OS-99). |
