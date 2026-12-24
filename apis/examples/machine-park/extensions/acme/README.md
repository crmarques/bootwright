# acme

`acme` teaches Bootwright the physical machines of the vendor acme. Their
hardware controller speaks Redfish, but it starts from a medium only with an
action of the vendor.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`). It extends `redfish`, and has only `boot` itself. |
| Limits | Those of `redfish`. No runbook: `provisioning: runbook` and `both` are refused (EXTENSIONS-26). |
| Rights | `network`: it talks to the Redfish API of each hardware controller (MACHINES-17). |
| On the controller | Nothing more. |
| From the operator | A login with the right to start a machine and to change its media, and one server certificate per controller. |
| After an interruption | Nothing of its own: `observe` of `redfish` reads the medium and the power. |
| A removal leaves | What `redfish` leaves. |

The rules are in `acme.md`.
