# Decisions of rhel

- **Extension:** `rhel`
- **Owns:** Choices about this product that had real alternatives

Status: `A` accepted, `D` decided, `P` proposed. † means "form proposed": the
owner stated the intent, not yet the form.

| Id | | Decision | Rejected, and why |
| --- | --- | --- | --- |
| DEC-75 | D | The registration with the vendor is part of the `MachineOS` (DEC-212), never of a cluster. Licence acceptance is on the Ceph cluster. | Credentials on every cluster. An object of its own: only one field ever named it. |
| DEC-78 | A | Upgrades are explicit machine add-on hops; `rhel-update` pins a Satellite minor release. | Updates implicit in apply. |
| DEC-80 | A | Install updates: `none`, `release` or `latest`. | A fourth policy; a package-manager plug-in. |
| DEC-147 | D | `rhel-update` may move a provided Machine to the declared Satellite. `reregisterFrom` names the old server; a `trust` effect. | A boolean: hides the old server. `--force`, `clean`, `/pub` certificates: drop the consumer or trust the network. |
| DEC-150 | D | Continue an interrupted Anaconda install from its recorded hand-off, start and power-on. Only `retry` installs again, with new consent. | `destroy` first: hours lost. Power state as proof. |
| DEC-151 | D | Type the Satellite login at the tool's prompts on a pseudo-terminal. | A pipe: the tool refuses it. Arguments: visible in `/proc`. |
| DEC-152 | D | On a failed install, read a report over a restricted `sshd`, then power off. Its host key is trusted on first use, for the attempt. | `inst.sshd`: a root shell with an empty password. Powering off at once: the logs are lost. |
