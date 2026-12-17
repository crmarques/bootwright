# rhel-ssh-sources

Limits SSH on a RHEL host to declared sources and to the controller. It is the
day-2 way to change the SSH sources that the install profile set
([DEC-99](../../specs/decisions.md)), and the way to set them on a
[provided](../../specs/base/machines.md) Machine
([OS-65](../../specs/base/os.md#day-2-host-settings)).

## What it installs

It installs no package and does not start firewalld. The step `sources` runs
as root on the target machine and:

1. Refuses unless `firewall-cmd --state` prints `running`.
2. Reads the client address of its own SSH session from `SSH_CONNECTION`
   before it takes root, finds the interface that carries the route to that
   address and the zone of that interface (the default zone when the interface
   has none).
3. In that zone, adds one rich rule per source and one for the session
   address, `rule priority="-200" family="ipv4" source address="<cidr>"
   service name="ssh" accept`, and then `rule priority="-100"
   service name="ssh" reject`. These are the rules that the Kickstart of the
   install profile writes, so a host that Bootwright installed already holds
   the same shape.
4. Removes every rule of exactly those two shapes that the declaration no
   longer holds, and leaves every other rich rule alone.
5. Does steps 3 and 4 for the permanent configuration and for the running one,
   so no reload is needed, and reads both back as proof.

A source with host bits set, such as `192.0.2.5/24`, a name or a list of more
than 64 is refused before any change.

The read-only observer answers `present` when both configurations hold
exactly the wanted rules, `absent` when they hold none of that shape and
`partial` otherwise. A host that cannot be read answers `unknown:<check>`.

## Inputs

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `sources` | value | list | yes | reaches Bootwright | One to 64 IP addresses or CIDRs, as strings. A bare address means that single host. |

## What it delivers

- Capability `sshSources` on the machine. It counts as delivered when the
  flow is done. A machine has no ready checks.
- No outputs.

## What a removal leaves behind

The rules stay. The add-on has no `undo`. To change the sources, bind the
add-on again with another `sources`. To open SSH again, remove the two rule
shapes with `firewall-cmd` on the host.

## Limits

- It takes addresses and CIDRs, not Machine names. Write the addresses of a
  Machine that must reach SSH.
- It keeps the controller by the address that sshd sees. A controller that
  reaches the host from another address on a later run needs that address in
  `sources` or the observer answers `partial`.
- It does not open listener ports of managed services; those are
  [SERVICES-10](../../specs/base/services.md).
- It does not start or install firewalld. On a provided machine its owner
  does.
- It checks the rules only when a run happens.

## Not verified

No part of this package has run against a host. Check these facts before the
first use:

- `firewall-cmd --list-rich-rules` prints each rule in the exact text that the
  step builds (`rule priority="-200" family="ipv4" source address="..."
  service name="ssh" accept`). A host that prints another spelling makes the
  observer answer `partial` and the step re-add the rule.
- The sshd of RHEL 9 sets `SSH_CONNECTION` for the command channel that
  Ansible opens, and a task without `become` sees it.
- `firewall-cmd --get-zone-of-interface=<dev>` prints `no zone` for an
  interface in no zone.
