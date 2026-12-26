# A program or the network is missing in the installer of RHEL

- **Rules:** RHEL-9, RHEL-59, RHEL-61, RHEL-62, RHEL-70, RHEL-71, OS-88
- **Source:** seen in `%pre` scripts on physical servers with RHEL 9; the list of
  programs also read in `runtime-cleanup.tmpl` of Lorax
- **Code on main-v3:** `internal/anaconda/bootstrap_network.go`,
  `internal/anaconda/kickstart.go`

The installer environment is not a full Linux host. A test on a full host passes
whatever the installer lacks. Compare each program name of a script with the list below,
and try each change with a real boot image.

## Programs

| Missing | Present |
| --- | --- |
| `base64`, `install`, `truncate`, `nohup`, `timeout`, `usermod`, `ss`, and the files of `test`, `[` and `printf` (the built-ins of `bash` work) | `bash`, `python3` with `dasbus`, `curl`, `nmcli`, `mkdir`, `chmod`, `cat`, `lsblk`, `blockdev`, `findmnt`, `dmsetup`, `systemctl`, `chpasswd`, `sshd` |

Seen: a `%pre` died at its first `base64 --decode`. The file stayed at 0 bytes, and the
controller waited 20 minutes for nothing. `python3 -I` can decode. A function that began
with `install -d` returned at once and nobody saw it.

## The network is not up in `%pre`

- Anaconda applies the `network` line only after every `%pre` ended. The early start
  (dracut) reads only the first `network` line and ignores `--vlanid`. Seen: four cards
  up, but no bond, no VLAN and no address.
- A `%pre` that has to fetch something writes NetworkManager files to
  `/run/NetworkManager/system-connections` with mode 0600, then runs
  `nmcli connection load` and `nmcli --wait 60 connection up`.
- There are no name servers yet either. Use an address with the IP, and a certificate
  that contains it.
- A wrong clock of the server makes every certificate invalid. Nobody saw it yet, but
  nothing sets the clock before `%pre`.

## `sshd` in `%pre` starts with exit code 0 and is not there

`sshd` goes into the background first and binds its address afterwards. With a
`ListenAddress` that does not exist yet it ends, and the exit code was already 0.
`sshd -t` gives 0 too. In the foreground it says `Cannot bind any address`. Tried with
OpenSSH 10.2 on a workstation. `sshd` also refuses a key file below a folder that
everybody can write, such as `/tmp`; use `/run`. Bootwright has no `sshd` in the
installer: it reports through requests to the artifact server.

## Console

- A stopped `%pre` shows only `ScriptError`. Write the reason to stderr, to a file and
  to `/dev/console`, and set an `ERR` trap that names section and line.
- Without `--erroronfail`, a failed `%pre` or `%post` is only logged. The install goes
  on and ends as a success.
- `printf ... | grep -q` under `pipefail` fails now and then, because `grep` closes the
  pipe early. Use `grep -Fx ... > /dev/null`.
- Take `quiet` and `rhgb` out of the start line, or the console stays empty.

## Logs

They are only in memory: `/tmp/anaconda.log`, `storage.log`, `program.log`,
`packaging.log`, `/tmp/ks-script-*.log`, `/tmp/anaconda-tb-*` after a crash, and
`/tmp/dnf.librepo.log` for trouble with packages. The trace of a crash holds the local
variables, so also secrets. `/var/log/rhsm/rhsm.log` and `/tmp/syslog` hold request
paths with `owner=<organization>&activation_keys=<key>`.

The last `ERR` line of `packaging.log` is often wrong: `Failed to download metadata for
repo 'anaconda'` names the boot medium, and stands there after every good install too.
The real reason is a `WRN` entry before it: `Errors during downloading metadata for
repository '<name>'`, with `Status code` or `Curl error` on the next line (seen with a
RHEL 9.8 installer in a virtual machine).

## A test machine

- `/run` has 20 percent of the memory. Below about 7 GiB, the image of the installer is
  cut off and dracut halts with `Failed to find a root filesystem`. Give 8 GiB.
- RHEL 9 needs a CPU of the level x86-64-v2. A `qemu64` CPU panics in `/init`. Use
  `-cpu host`.
