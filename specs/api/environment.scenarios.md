# Environment: scenarios

Rules: [environment](environment.md).

### ENVIRONMENT-S1 Names from the domains

Proves: ENVIRONMENT-2, ENVIRONMENT-3.

- Given the `Environment` of the example
- And the Machine `store-01` does not declare its own FQDN
- When the operator runs `bootwright validate --effective`
- Then the FQDN of `store-01` is `store-01.machines.example.test`
- And the DNS domain of the cluster `east` is `east.clusters.example.test`

### ENVIRONMENT-S2 A default fills an omitted field

Proves: ENVIRONMENT-5, ENVIRONMENT-6, ENVIRONMENT-7, ENVIRONMENT-8.

- Given the `defaults` of the example
- And the `MachineOS` `storage-node` omits `ntp` and declares
  `egressProfileRef: null`
- And the `MachineOS` `controller` declares its own `ntp` list with one server
- When the operator runs `bootwright validate --effective`
- Then `storage-node` shows the servers `time-01` and `time-02`, and no proxy
- And `controller` shows only its own server

### ENVIRONMENT-S3 A site that is not declared

Proves: ENVIRONMENT-4.

- Given the Machine `store-01` names the site `dc4`, and `spec.sites` has no
  `dc4`
- When the operator runs `bootwright apply`
- Then Bootwright refuses the command with `input.unknown-reference` before
  any change
- And the diagnostic names `store-01` and `dc4`, and the exit code is 3

### ENVIRONMENT-S4 Two Environments

Proves: ENVIRONMENT-1.

- Given two input files in `blueprint` that each declare an `Environment`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.invalid`

### ENVIRONMENT-S5 A default that breaks a check

Proves: ENVIRONMENT-9, ENVIRONMENT-10.

- Given `spec.defaults.MachineOS.ntp` names the server `time-09`
- And no `NTPServer` named `time-09` exists
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.unknown-reference` for
  `storage-node`
- And the diagnostic names `spec.defaults` as the origin of the value

### ENVIRONMENT-S6 A build tool that is not available

Proves: ENVIRONMENT-14, ENVIRONMENT-15, ENVIRONMENT-16.

- Given `spec.buildTools.helm: 3.17.1`, and a catalog without `helm-3.17.1`
- When the operator selects a Helm step with `bootwright apply`
- Then the plan stops with `trust.content-unavailable` before writing
- And a separate selection that needs no Helm build can proceed

### ENVIRONMENT-S7 A new tool version and a done step

Proves: ENVIRONMENT-17.

- Given a done step whose step folder was built with Helm `3.17.1`
- When the operator changes `spec.buildTools.helm` and runs `bootwright apply`
- Then Bootwright skips the done step
- And it uses the new version for the next build

### ENVIRONMENT-S8 An install without a lifecycle key

Proves: ENVIRONMENT-18.

- Given a Machine that Bootwright installs, and an `Environment` without
  `remoteMachinesAccessKey`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.invalid`

### ENVIRONMENT-S9 Scope and origin

Proves: ENVIRONMENT-8, ENVIRONMENT-10, ENVIRONMENT-19, ENVIRONMENT-20,
ENVIRONMENT-22.

- Given a default for `Registry.port`, and a `Registry` that declares only a
  `url`
- When the operator runs `bootwright validate --effective`
- Then the port has no effect and the service stays external
- When a `Secret` instead inherits an invalid token length
- Then the diagnostic names the field of the `Secret`, the file and line of
  the `Environment` and `spec.defaults.Secret.generate.bytes`

### ENVIRONMENT-S10 A default that chooses a product

Proves: ENVIRONMENT-11, ENVIRONMENT-19, ENVIRONMENT-21.

- Given `spec.defaults.MachineProvider.extension: demo-rack`, or a `config`
  object under `spec.defaults.MachineProvider`
- When the operator runs `bootwright validate`
- Then Bootwright refuses each of them with `input.invalid` at that field
