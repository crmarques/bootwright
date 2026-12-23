# Emulated bare metal: scenarios

Rules: [Emulated bare metal](emulated-baremetal.md).

### EMULATED-BAREMETAL-S1 A lab runs the production steps

Proves: EMULATED-BAREMETAL-4, EMULATED-BAREMETAL-5, EMULATED-BAREMETAL-7.

- Given a provider `lab` with `extension: emulated-baremetal` on the
  controller, and the host `lab-01` with one disk `LAB01ROOT`
- When the operator runs `bootwright apply`
- Then the endpoint shows only `lab-01`
- And the Machine is installed with the same steps, in the same order, as one
  whose provider has `extension: redfish`
- And the evidence names the emulated controller and proves no `[hardware]` rule

### EMULATED-BAREMETAL-S2 A host that does not match its endpoint

Proves: EMULATED-BAREMETAL-1, EMULATED-BAREMETAL-2, EMULATED-BAREMETAL-3.

- Given the host `lab-01` whose `bmc.address` names another UUID than
  `spec.uuid`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `input.invalid` and names the expected address
- And it refuses a host with a login of its own, and a second host with the
  same MAC address

### EMULATED-BAREMETAL-S3 Not enough memory

Proves: EMULATED-BAREMETAL-6.

- Given a hypervisor Machine with 48 GiB of free memory and two new hosts with
  32 GiB each
- When the operator runs `bootwright apply`
- Then the second host is blocked with `providers.host-not-ready`

### EMULATED-BAREMETAL-S4 Removal of an emulated host

Proves: EMULATED-BAREMETAL-8.

- Given the installed Machine `lab-01` on the host `lab-01`
- When the operator runs `bootwright destroy --kind BareMetalHost --name lab-01`
- Then the plan shows the domain and its disks as a `data-loss` effect with the
  UUID of the domain
- And after the accepted removal the endpoint no longer shows `lab-01`
