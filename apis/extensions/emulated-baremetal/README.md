# emulated-baremetal

`emulated-baremetal` teaches Bootwright physical machines emulated on one KVM
hypervisor behind a Redfish endpoint, for labs.

| Topic | Answer |
| --- | --- |
| Gives | Machines (`MachineProvider`). It extends `redfish` and requires the extensions `libvirt` and `redfish`. |
| Limits | Its evidence never counts for physical hardware (PROVIDERS-11). The endpoint has one login for all hosts, so keep it on a lab network (EMULATED-BAREMETAL-2). Each host needs a `uuid` and a matching `bmc.address` (EMULATED-BAREMETAL-1). |
| Rights | `host`: network and root on the hypervisor Machine, to run the endpoint and to make and remove domains (EMULATED-BAREMETAL-4, EMULATED-BAREMETAL-8). Operations taken from `redfish` keep its `network` right (INTERFACES-12). |
| On the controller | Nothing more. |
| From the operator | A hypervisor Machine, existing bridges, an address and TLS certificate for the endpoint, and `defaults.bmc.credentialsRef` (EMULATED-BAREMETAL-2). |
| After an interruption | A made host follows the same flows and checks as a physical one (EMULATED-BAREMETAL-7). |
| A removal leaves | The hypervisor packages (LIBVIRT-11). A host's domain and disks are removed, and the endpoint goes after the last host (EMULATED-BAREMETAL-8). |

The rules are in `emulated-baremetal.md`.
