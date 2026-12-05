# Machine management controller restart

`machine bmc restart --name <list>` restarts the management controller (BMC) of
each named physical Machine reached through Redfish and leaves its power as it
is. It exists for a controller that refuses every virtual-media attach until it
is restarted ([the observed recovery](../../.agents/knowledge/redfish-physical-bmc.md#a-controller-that-refuses-every-attach-is-recovered-by-restarting-it)).
It is one of the [Machine power operations](../cli.md#machine-power-operations):
a bounded operation, not desired state, that registers no lifecycle operation
and changes no ownership or continuation. `--name` follows the list rules, and
several Machines run as one concurrent batch under that section's rules,
confirmed once for the whole list.

## Selection and confirmation

Only the bare-metal arm has the operation. A Machine a libvirt, KubeVirt or
vSphere provider realizes, whose controller that substrate owns, is refused
`machine.power` before any confirmation or run, naming the Machine and the
remedy. The command asks the ordinary confirmation once, takes no `--force`,
and its question says that each controller becomes unreachable for minutes, that
its sessions, consoles and virtual media end, and that no Machine's power
changes. Its `--yes` is required in structured output. It takes the runtime the
other power commands take, so a context whose lifecycle another operation holds
refuses it and nothing runs.

## Proof before the request

The run holds the Machine to the proofs of any physical power operation first:
it is not the controller host, and it answers with the identity its apply
proved, or with exactly its declared MAC set when it has none, checked again
before the request is sent. It then refuses, writing nothing, a Machine that
reports power `on` while its virtual-media device presents media or does not
prove it presents none, because the host may be reading it; the remedy is
`machine media eject` or powering the Machine off. The run reads that power and
media again immediately before it sends.

A batch that names two Machines reached through one BMC authority (scheme, host
and port, the port defaulted) is refused before any confirmation, because
restarting it would restart both.

The Manager is the one the system's `Links.ManagedBy` names, by a reference of
the BMC's own authority and never another host's. The run refuses a system that
names no Manager or several, a Manager whose `Links.ManagerForServers` lists a
system but not this one, and one that lists more than one system, because the
restart would reach every server it manages. A Manager that lists none is
restarted only when the service's own Systems collection holds exactly this
one. The reset type is `GracefulRestart` when the Manager advertises it, in its
`#Manager.Reset` action or its `@Redfish.ActionInfo`, and otherwise
`ForceRestart`; no other type is sent. A Manager advertising neither, or no
`#Manager.Reset` action, is refused naming what it advertises, and so is a
reset target that is not the Manager's own path or beneath it.

## The request and its proof

The request is sent once, and a request that may have arrived is never sent
again. An answer of 200, 202 or 204 accepts it, including a 200 whose body is
error-shaped but whose message identifiers are all `Base.*.Success`, as the
observed iBMC answers. Any other status, or an error that is not that success,
refuses with the BMC's credential-free reason, and 401 and 403 end the run at
once as a privilege refusal.

The answer is not the evidence. The run polls the Manager, each probe bounded
by a short timeout, until it is unreachable for three probes in a row spanning
10 s, by a lost connection, a timeout, a certificate the declared trust refuses
or a 5xx, the loss beginning within 120 s; one lapse is not a restart. It then
polls until the Manager answers 200, with a `LastResetTime` different from the
one it reported before when it reported one, and the system answers 200 with
its power and UUID, within 600 s. It then reads the system again, which must
answer with a certificate the declared trust accepts, the same system UUID, the
recorded identity and the power it read before, and publishes `changed` only
then; the result reports the power before and after, which are the same. A power
that differs afterwards fails loudly. A BMC never seen to stay unreachable has
an unknown outcome and the run fails saying so, without sending the request
again; one that never returns fails naming its window. The windows are the
client's constants, which the substrate's controller-restart bound is derived
from and a test holds to them.
