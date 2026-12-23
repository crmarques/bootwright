# RHEL installs: scenarios

Rules: [RHEL installs](install.md).

### OS-S23 The installer proves a RAID volume root among its own devices

Proves: OS-17, OS-74, MACHINES-65, RHEL-8, RHEL-9, RHEL-11.

- Given `store-02`, whose root is a hardware RAID logical volume that the
  Linux report recorded with an NAA type 6 WWN, its serial number and size,
  beside a data disk with a logical volume left on it and a disk that reports
  no WWN or serial number
- When its installer runs the `%pre`, with the installer's own device-mapper,
  loop, zram and optical devices present
- Then the `%pre` proves the volume and writes the storage include that names
  only its by-id path
- When instead the by-id path resolves to the data disk, or a second disk
  reports the volume's WWN or serial number
- Then the `%pre` stops before storage, and the installer's shell console
  shows the failed check and the disk in `/tmp/bootwright-install-refusal` and
  on the machine's console

### OS-S25 Repository transport

Proves: RHEL-3, TRUST-1.

- Given a `MachineOS` with HTTP as its repository or signing key URL
- When the operator validates the blueprint
- Then validation reports `os.invalid` at that URL and accepts the HTTPS pair

### RHEL-S1 A machine is installed and registered with the Satellite

Proves: OS-15, OS-16, OS-28, OS-30, OS-35, OS-37, RHEL-1, RHEL-12, RHEL-13,
RHEL-30.

- Given `store-01` with the `MachineOS` `rhel-node`, whose
  `config.subscription` names a Satellite
- When the operator runs `bootwright apply` and gives the acceptance id
- Then the installer registers the system with the activation key and does not
  run the Satellite's provisioning script
- And Bootwright ejects the medium, applies the composed NMState, pins release
  `9.8`, runs `dnf upgrade --refresh` and reboots
- And it records the install `done` with the install id and the consumer UUID
- And nothing of the install stays on the artifact server

### RHEL-S2 The content view serves another minor

Proves: OS-45, OS-46, RHEL-13.

- Given a `MachineOS` with `config.updates.policy: release` and
  `version: "9.8"`, and an activation key whose content view serves only 9.6
- When the install ends
- Then the step is `failed` with `os.install-not-proved`, and the message
  names `VERSION_ID` 9.6

### RHEL-S3 An install behind a proxy

Proves: OS-11, OS-12, RHEL-6, RHEL-7, RHEL-27, RHEL-28, RHEL-29.

- Given a `MachineOS` that selects an `EgressProfile` with a managed Proxy,
  `noProxy` covering the internal repository host and not the Satellite, and a
  configured repository on each side
- When the operator runs `bootwright apply`
- Then the Kickstart writes `proxy=<Proxy address>` for the outside repository
  and an empty `proxy=` for the internal one, the installer registers with
  `rhsm --proxy`, and the registration worker writes the same proxy into
  `rhsm.conf`
- Given instead that `noProxy` covers the Satellite host but not its content
  host
- Then Bootwright refuses the installation before boot
- Given instead that the Proxy asks for a login
- Then Bootwright refuses the installation before boot
- Given instead that `noProxy` covers the Satellite host, its content host and
  every configured repository, and the Proxy asks for a login
- Then the installation is accepted, and the Kickstart and the registration
  carry no proxy

### RHEL-S4 A stopped installer is read, powered off and installed again

Proves: OS-75, OS-77, OS-84, RHEL-8, RHEL-11, RHEL-14, RHEL-16, RHEL-17.

- Given `store-02`, whose by-id root path resolves to a data disk, so its
  `%pre` refuses before storage
- When the operator runs `bootwright apply --context lab` and gives the
  acceptance id
- Then within about a minute Bootwright reads the refusal from the evidence
  endpoint, and the step is `failed` with `os.install-failed` and the refusal
  line as its cause
- And no lent value, private URL token, recovery passphrase or activation key
  appears in the retained output
- Given instead an installer that stops with a traceback after it wrote the
  disk
- Then the cause starts with `Anaconda stopped with a traceback:` and names
  the exception line, and the next `apply` is the same `retry`

### RHEL-S5 The controller has only the second path of a tool

Proves: CONTROLLER-60, RHEL-25, RHEL-26.

- Given a physical Machine with an install image, and a controller with a
  trusted `/usr/sbin/unsquashfs` and no `/usr/bin/unsquashfs`
- When the operator checks and prepares the controller
- Then Bootwright does not install `squashfs-tools`
- Given instead an unsafe `/usr/bin/unsquashfs` beside the trusted second path
- Then the check blocks
