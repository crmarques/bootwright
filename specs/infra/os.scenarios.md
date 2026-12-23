# Operating systems: scenarios

Rules: [os](os.md). The `MachineOS` objects of these scenarios have
`extension: demo-os`.

### OS-S1 A machine is installed and registered

Proves: OS-1, OS-2, OS-6, OS-15, OS-16, OS-18, OS-22, OS-23, OS-24, OS-32,
OS-45.

- Given Machine `store-01` whose `MachineOS` registers the system
- When the operator runs `bootwright apply` and gives the acceptance id
- Then Bootwright starts the installer, ejects the medium after its power-off
  and applies the composed network settings
- And it records the install `done` with the install id and the identity of the
  registration
- And nothing of the install stays on the artifact server

### OS-S2 A `MachineOS` changes after the install

Proves: OS-4, OS-5.

- Given six Machines are installed with one `MachineOS`
- When a commit changes an `initial` field of that object and the operator
  runs `bootwright apply`
- Then the plan shows the note `apply.initial-field-changed` for each of the
  six Machines
- And no installer starts

### OS-S3 A machine is destroyed

Proves: OS-50, OS-51, OS-55.

- Given `store-03` is installed, registered and recorded
- When the operator runs `bootwright destroy --kind Machine --name store-03`
  and gives the acceptance id
- Then, after the Machine left the cluster `store`, Bootwright gives back the
  recorded registration
- And it removes the owner mark and the key of the lifecycle login, then powers
  the machine off
- And the system stays on the disk, because the disk declares no erase

### OS-S4 The system does not answer at destroy

Proves: OS-54, OS-55.

- Given an installed and registered Machine `store-03` whose system does not
  answer
- When the operator runs `bootwright destroy --kind Machine --name store-03`
  and gives the acceptance id
- Then Bootwright leaves the system registered, keeps its removal `unknown` and
  holds the claim
- And `os.registration-unreachable` names the recorded registration and its
  server

### OS-S5 The content source serves another version

Proves: OS-45, OS-46.

- Given a `MachineOS` that asks for version `9.8`, and a content source that
  serves only `9.6`
- When the install ends
- Then the step is `failed` with `os.install-not-proved`, and the message names
  the installed version `9.6`
- And no add-on run on that Machine starts

### OS-S7 A clone needs no installer

Proves: OS-1, OS-19, OS-20, OS-57.

- Given a Machine on provider `cloud` whose `MachineOS` selects a template and
  asks for an encrypted root disk
- When the operator runs `bootwright apply` without a medium or an artifact
  server
- Then the machine is cloned only from the pinned template
- And a missing encryption proof prevents completion, and no installer starts

### OS-S9 An image changes at a stable URL

Proves: OS-5, OS-59.

- Given a `MachineOS` whose `image.url` still points at the same file name
- When a plan resolves a different digest
- Then it reports the changed image and does not install an existing host again
- And a later mismatch with the approved digest blocks the install

### OS-S12 An install behind a proxy

Proves: OS-11, OS-12.

- Given a `MachineOS` with an `EgressProfile`, `noProxy` covering the internal
  package source and not the outside one
- When the operator runs `bootwright apply`
- Then the installed system reaches the outside source through the Proxy and
  the internal one directly
- Given instead that the Proxy asks for a login, and `demo-os` can use only a
  Proxy without one
- Then Bootwright refuses the install before it starts the machine
- Given instead that `noProxy` covers every destination, and the Proxy asks for
  a login
- Then the install is accepted and its request names no Proxy

### OS-S26 The installer proves the root disk

Proves: OS-17, OS-74.

- Given `store-02` with a recorded root disk, a data disk to clear, and one
  disk that reports no WWN or serial number
- When the installer starts
- Then it proves the root disk and ignores the disk without identity
- When instead a second disk reports the WWN or serial number of the root disk,
  or the data disk has another identity than the recorded one
- Then the installer stops before its first write, and the console and the
  refusal file name the failed check and the disk

### OS-S27 The registration of a system is not this context's

Proves: OS-52, OS-53, OS-56.

- Given an installed `store-03` that is off and was registered again by its
  administrator
- When the operator destroys it
- Then Bootwright powers it on, leaves the other registration in place and
  lists it with `destroy.left-in-place`
- Given instead `bootwright forget --kind Machine --name store-03`
- Then the output lists the recorded registration and its server as things that
  may still exist

### OS-S28 A changed declaration changes no installed system

Proves: OS-39, OS-66, OS-78.

- Given `store-01` is installed and `store-04` is `provided`
- When a commit changes the `MachineOS` of `store-01` and the gateway of the
  Network of both
- Then the plan has no step that changes either system, and no installer starts
- And no step updates packages on either Machine or registers `store-04`
