# The installed system has no VLAN, no jumbo frames, or loses its network

- **Rules:** RHEL-12, RHEL-62, RHEL-63, RHEL-64, OS-18, NETWORKS-41
- **Source:** "seen" means on physical servers with RHEL 9 and a bond of several cards
- **Code on main-v3:** `internal/anaconda/boot_network.go`, `tasks/network.yml` of the role
  `managedos_install_anaconda`

## The `network` line of a Kickstart

- Seen: `--device=bond0.300` alone tells Anaconda nothing about bond and VLAN. **One**
  line works, and `--device` names the parent:
  `network --device=bond0 --bondslaves=<nic1>,<nic2> --bondopts=mode=active-backup,miimon=100 --vlanid=300 --bootproto=static --ip=<address> --netmask=<mask> --activate --onboot=on`.
  Two lines with `--device=bond0` give a warning about a duplicate.
- Commas separate the options of `--bondopts`. In a value with a comma, such as that of
  `arp_ip_target`, write `;` (from the code, not tried).
- Seen: `--mtu` on this line sets only the VLAN. The bond stays at 1500. So set the MTU
  after the first login, with nmstate.

## NMState on the running system

- Seen: a card in a bond shows the MAC address of the bond. A policy that names a card
  by that address goes back. Write `identifier: mac-address` and
  `mac-address: <permanent address>` on each Ethernet interface, and not on a bond or
  VLAN. This needs nmstate 2.2.37 or newer.
- Seen: a wrong network cuts off the login.
  `nmstatectl apply --no-commit --timeout=180 <file>` inside `systemd-run` survives the
  lost connection. Then `nmstatectl commit <checkpoint>` over a **new** login. Without
  it, NetworkManager goes back by itself.
- `nmstatectl` prints the path of the checkpoint only as a log line on **stderr**. Take
  the last `/org/freedesktop/NetworkManager/Checkpoint/<n>` from there (seen in a
  virtual machine).
- An open checkpoint of a cut run blocks the next one. Run `nmstatectl rollback` first
  and ignore its error (read).

## Names of cards

Wrong names and VLAN ids in the input stopped an install, and the old system came back
(seen). `ifname=<name>:<mac>` on the start line gives a card its name in the installer.
Whether the installed system keeps that name is not verified. So use the names that the
kernel gives.
