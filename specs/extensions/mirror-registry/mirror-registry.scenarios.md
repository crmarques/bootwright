# Mirror registry: scenarios

Rules: [Mirror registry](mirror-registry.md).

### MIRROR-REGISTRY-S1 A mirror for both vendors

Proves: MIRROR-REGISTRY-1, MIRROR-REGISTRY-3, MIRROR-REGISTRY-4,
MIRROR-REGISTRY-5, SERVICES-33, SECRETS-3.

- Given a `Registry` with `extension: mirror-registry` on an installed Machine,
  with a writer, a reader and a server certificate, and the installer in the
  catalog
- When the operator runs `bootwright apply`
- Then the units and containers run under one marked account that cannot become
  root
- And no command line on the Machine ever held a declared password, and no key
  opens the account any more
- And the reader pulls, a pull without a login is refused, a push of the reader
  is refused, and nobody can sign up, also not as `admin`
- And with a writer password of 7 characters the plan refuses with
  `secrets.value-unfit`, and nothing starts on the Machine

### MIRROR-REGISTRY-S2 A first start that was cut

Proves: MIRROR-REGISTRY-6, MIRROR-REGISTRY-7, MIRROR-REGISTRY-12.

- Given a first start that lost its Machine after the writer was created and
  before the reader was
- When the Machine is back and the operator runs `bootwright apply`
- Then Bootwright deletes the account of the cut attempt with all that is in it,
  makes it again and runs the installer again
- And an older `config.version` is accepted for that new start
- And after the first start was complete, no `apply` runs `install` or deletes
  a volume, also when the login of the reader fails

### MIRROR-REGISTRY-S3 Consumers pull during a fill

Proves: MIRROR-REGISTRY-10, SERVICES-65.

- Given a cluster that pulls from the Registry, and a new release that its plan
  needs
- When Bootwright fills the Registry
- Then the cluster can pull at every moment of the fill
- And a push of the reader is refused, to its own name and to a new
  organization
- And no step beside the fill gets the login of the writer

### MIRROR-REGISTRY-S4 A new certificate, a new version, an old version

Proves: MIRROR-REGISTRY-8, MIRROR-REGISTRY-9, MIRROR-REGISTRY-11.

- Given a `done` Registry with images
- When the operator stores a new certificate and a newer `config.version`, and
  runs `bootwright apply`
- Then the plan says that nobody can pull for a while, the installer upgrades
  the registry, and the images, both users and the six values are as before
- And an older `config.version` blocks the object with
  `mirror-registry.version-older`, and a new password of the reader with
  `mirror-registry.login-refused`, each while the registry keeps running

### MIRROR-REGISTRY-S7 An upgrade that was cut

Proves: MIRROR-REGISTRY-9, MIRROR-REGISTRY-13.

- Given a `done` Registry, and an upgrade to a newer `config.version` that lost
  its Machine half-way
- When the operator declares the old version again and runs `bootwright apply`
- Then the object is blocked with `mirror-registry.version-older`
- When the operator declares the newer one and runs `bootwright apply`
- Then the upgrade runs again, the images and both users are as before, and no
  key opens the account any more

### MIRROR-REGISTRY-S5 What the installer cannot do

Proves: MIRROR-REGISTRY-2.

- Given a Registry with two endpoints, one with an IPv6 endpoint address, one
  with the `bindAddress` of its endpoint, one without a `bindAddress`, and one
  with port 443
- When the operator runs `bootwright validate`
- Then each is refused with `input.invalid`, and the message names the field

### MIRROR-REGISTRY-S6 Removal beside another Quay

Proves: MIRROR-REGISTRY-12, SERVICES-17.

- Given a `done` Registry, and a second Quay that the owner of the Machine set
  up under another account on another port
- When the operator runs `bootwright destroy` for the Registry and confirms the
  `data-loss` effect
- Then the firewall service, the account, its home directory and the service
  directory are gone
- And the other Quay still runs
