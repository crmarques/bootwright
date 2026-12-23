# Infrastructure services: scenarios

Rules: [services](services.md).

### SERVICES-S1 The artifact server on the controller

Proves: SERVICES-1, SERVICES-3, SERVICES-10, SERVICES-12, SERVICES-14,
SERVICES-42.

- Given a managed ArtifactServer `files` on the controller with two endpoints,
  and its certificate Secret declared for generation and signing by a declared
  CA
- When the operator runs `bootwright apply`
- Then the first observation accepts the frozen request and verifies absence,
  also while the certificate is pending
- And Bootwright builds the marked service, with an owned firewall opening for
  TCP 8443
- And it records the service as `done` only after both endpoints answer over
  HTTPS
- And with a certificate that does not cover one endpoint, Bootwright blocks
  `files` with `secrets.value-unfit`

### SERVICES-S2 A port is already taken

Proves: SERVICES-8.

- Given a process of another context that listens on the bind address of
  `files`, port 8443
- When the operator runs `bootwright apply`
- Then Bootwright blocks `files` with `safety.foreign` and changes nothing on
  the Machine
- And every object that does not need the service continues

### SERVICES-S3 A service on a provided Machine

Proves: SERVICES-3.

- Given a managed `proxy` whose `machineRef` names a `provided` Machine with a
  login that cannot become root
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `services.host-not-supported`, and the next step
  is to give the Machine another login, to place the service elsewhere, or to
  let others run it

### SERVICES-S4 The mirror before a cluster install

Proves: SERVICES-50, SERVICES-51, SERVICES-52, SERVICES-55, SERVICES-65,
SERVICES-66.

- Given a managed Registry as the mirror of cluster `east`, whose plan needs
  releases `1.2.0`, `1.3.0` and `1.4.0`
- When the operator runs `bootwright apply`
- Then Bootwright copies only those three releases and their signatures before
  the install of `east` starts
- And no other login than that of the writer can write at any time, and a
  Registry whose product can be closed accepts no write afterwards
- And the install starts only after each release and each of its images is
  present in the Registry at its digest
- And a second `apply` copies nothing

### SERVICES-S13 A mirror that lacks an image

Proves: SERVICES-53, SERVICES-54, SERVICES-65, SERVICES-66, SERVICES-67.

- Given a managed Registry as the mirror of `east`, and a copy whose tool
  reports success while one image of the release is missing
- When the operator runs `bootwright apply`
- Then Bootwright does not start the install (`services.mirror-incomplete`) and
  names the missing digest
- And the Registry accepts the pull login, and is read-only again where its
  product can be closed
- And with a route whose repository the tool did not report, Bootwright refuses
  with `services.mirror-uncovered`
- And when the origin cannot be read, the fill fails with `apply.step-failed`
  and a reason that holds no login, and both logins reach the tool only through
  a private file

### SERVICES-S15 Clusters that pull from external registries

Proves: SERVICES-2, SERVICES-69.

- Given two external Registries with their own logins, no managed Registry,
  cluster `east` with an image source that names the first with no mirror, and
  cluster `store` whose images name the second
- When the operator runs `bootwright apply`
- Then the plan has no step for either Registry, no mirror tool is needed, and
  no fill or mirror read runs
- And the install inputs of `east` hold no mirror entry
- And each cluster uses the login of its own Registry only, through its own
  `EgressProfile`

### SERVICES-S5 Removing a managed Registry

Proves: SERVICES-17, SERVICES-18, SERVICES-35.

- Given a managed Registry `image-mirror` that holds a release
- When the operator runs
  `bootwright destroy --kind Registry --name image-mirror --dry-run`
- Then the plan shows a `data-loss` effect and an acceptance id
- And after the operator accepts it, Bootwright removes every part of the
  service, then observes `absent`

### SERVICES-S6 A part without the owner mark

Proves: SERVICES-13.

- Given a unit of the expected name on the Machine without the owner mark of
  this context
- When the operator runs `bootwright apply`
- Then Bootwright reports the whole service as `foreign` with `safety.foreign`
  and changes none of its parts

### SERVICES-S7 A served address that does not answer

Proves: SERVICES-15.

- Given the managed NTPServer `time-01`, which gives no answer on one endpoint
- When the readiness check reaches the time of the step
- Then Bootwright records the service as `unknown` and blocks what needs it
  with `safety.unknown-state`
- And the next `apply` observes the service before it acts

### SERVICES-S8 A trusted server presents a different issuer

Proves: SERVICES-59.

- Given an `OIDCProvider` with a trusted certificate
- When its advertised issuer differs from the configured URL
- Then the consumer refuses sign-in

### SERVICES-S9 An isolated time service

Proves: SERVICES-3, SERVICES-6, SERVICES-7, SERVICES-30, SERVICES-57,
SERVICES-58.

- Given a local controller with a contact address and the managed NTPServer
  `time-01`
- When the operator applies its blueprint with no published repository
- Then the endpoint answers without a clock change, publication or hand-off
- And omitting both the endpoint and the bind address is refused

### SERVICES-S10 Separate credentials and client routes

Proves: SERVICES-60, SERVICES-61, SERVICES-62, SERVICES-63.

- Given two clients that share one directory, and consumers that share one
  `EgressProfile`
- When one client overrides its bind filter and stops the inherited egress
- Then only that client changes, and the server keeps its original trust
- And an image source with `NeverContactSource` and no mirror is refused

### SERVICES-S11 A medium names a private path

Proves: SERVICES-39, SERVICES-40, SERVICES-64.

- Given the boot medium of `store-01` holds answers that name a private path
- When the operator runs `bootwright apply`
- Then Bootwright publishes the medium below the same random path as the
  private files
- And no copy of the medium stays on the artifact server after the install

### SERVICES-S12 A managed DNS server behind the host firewall

Proves: SERVICES-10, SERVICES-11, SERVICES-12, SERVICES-17.

- Given a managed DNSServer on an installed Machine whose firewall runs
- When the operator runs `bootwright apply`
- Then Bootwright makes one marked opening for UDP and TCP 53, only for the
  interface of the endpoint address, now and after a restart
- And it reads the opening back, records it, and leaves every other rule, SSH
  included, unchanged
- And the same holds on the controller, whose Machine is `provided`
- And with the firewall stopped, the service is recorded with the note
  `services.firewall-inactive`, and the firewall stays stopped
- And `bootwright destroy` closes the opening and deletes it

### SERVICES-S16 Publishing into an external artifact server

Proves: SERVICES-70.

- Given an external ArtifactServer that a `MachineOS` names for its private
  files
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `input.invalid`, and the next step is
  to declare a managed ArtifactServer
- And an object that only reads files from it is accepted

### SERVICES-S17 A managed service that lost a part

Proves: SERVICES-71.

- Given the managed NTPServer `time-01`, whose record is `done`
- When somebody stopped its program, and the operator runs `bootwright apply`
- Then the observation answers `partial`, and the step starts the program
  again
- And when another program took its port since, the answer is `foreign`, and
  Bootwright blocks `time-01` with `safety.foreign`
- And when every part runs but the address gives no answer, the answer is
  `unknown`: Bootwright blocks it with `safety.unknown-state` and changes
  nothing

### SERVICES-S18 A service on a machine that others provide

Proves: SERVICES-3, SERVICES-4, SERVICES-17, SAFETY-58.

- Given a `provided` Machine `bastion-01` with a login that can become root, and
  a managed `DNSServer` whose `machineRef` names it
- When the operator runs `bootwright apply`
- Then the plan names the packages and the parts that the service adds to
  `bastion-01`
- And Bootwright claims the Machine, adds only these, and leaves its other
  services, its users and its other firewall rules unchanged
- When the operator runs `destroy` for the service
- Then its parts are gone, and the installed packages are listed as left
- And a service on a Machine that a cluster installs is blocked with
  `services.host-not-supported`

### SERVICES-S19 A load balancer before its cluster

Proves: SERVICES-45, SERVICES-72, SERVICES-73.

- Given a managed `LoadBalancer` on `bastion-01` with a frontend for the port
  of the API, the three Machines of `east` and the plain address `192.0.2.99`
  behind it, and `east`, whose API endpoint selects its address
- When the operator runs `bootwright apply`
- Then the load balancer is `present` before the first member of `east`
  starts: it accepts connections and its configuration names the four targets,
  although none of them answers yet
- When a fourth Machine joins the frontend
- Then the load balancer changes in place, and `east` does not

### SERVICES-S20 A load balancer that is an appliance

Proves: SERVICES-74.

- Given a managed `LoadBalancer` of a product without a Machine, whose `config`
  names an appliance that another context uses too
- When the operator runs `bootwright apply`
- Then the plan installs no package and claims no machine, and Bootwright
  makes only its own objects there, with the owner mark
- When the appliance stops answering
- Then the object is `unknown`, and no step makes it again
- When the operator runs `bootwright destroy` for it
- Then only these objects are gone, and those of the other context stay
