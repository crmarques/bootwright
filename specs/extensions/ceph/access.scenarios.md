# Access to a Ceph cluster: scenarios

Rules: [Access to a Ceph cluster](access.md).

`ceph-stretch` is a `StorageCluster` of `ibm-ceph` with a dashboard login,
monitoring logins and a `mgmt-gateway` service.

### CEPH-S8 Operate without the controller

Proves: CEPH-72, CEPH-77.

- Given a running cluster with two eligible managers, and the controller
  disconnected
- When the active manager fails over to the other one
- Then the new manager reaches every Ceph host with the cluster credentials and
  OpenSSH
- And Bootwright has verified the configuration and the read-only files on both
  managers
- And a destination that the pinned SSH configuration does not name is refused
- And the manager needs neither the keyring of the controller nor a custom SSH
  program

### CEPH-S14 A renewed login

Proves: CEPH-49, CEPH-131.

- Given `ceph-stretch` is `done`, and the operator ran
  `bootwright secret generate --name ceph-stretch-dashboard-admin --renew`
- When the operator runs `bootwright apply`
- Then the plan shows an update of `StorageCluster/ceph-stretch` and asks for
  no service review
- And Bootwright sets the new dashboard password with
  `ceph dashboard ac-user-set-password`, proves it against the account of the
  dashboard and records the new version
- Given instead that the controller stopped after the password changed
- When the operator runs `bootwright apply` again
- Then Bootwright resumes the same change from its recorded guard and sets
  nothing twice
- Given instead that no login Secret has a new version
- Then the plan shows `StorageCluster/ceph-stretch` unchanged

### CEPH-S20 The SSH sessions of a FIPS cluster

Proves: CEPH-8, CEPH-91, CEPH-92, CEPH-127, CEPH-128, CEPH-129, CEPH-130.

- Given `ceph-stretch` with `security.fips.enabled: true`, whose image
  reports the FIPS crypto policy on the manager host, and an ECDSA cluster key
- When the operator runs `bootwright apply`
- Then the configuration that `ceph cephadm get-ssh-config` returns names the
  ciphers, MACs and key exchange of the policy, and its signature list as
  `HostKeyAlgorithms`, and no Ed25519 or ChaCha20 algorithm
- And the OpenSSH hop pins `ecdsa-sha2-nistp256` for an ECDSA host key
- Given instead a host policy whose key exchange also names an algorithm that
  the image's AsyncSSH lacks
- Then the configuration leaves that name out and keeps the others in the order
  of the policy, and the host evidence names the name it left out
- Given instead that the image's AsyncSSH implements no key exchange of the
  policy
- Then the Ceph step fails with `fips-policy` before any tunnel is written
- Given instead a Ceph host whose pinned host key is Ed25519
- Then the Ceph step fails with `tunnel-host-key-excluded`, naming the host and
  `ssh-ed25519`, before any tunnel is written
- Given instead a supplied Ed25519 cluster key
- Then the Ceph step fails with `tunnel-identity-excluded` before any tunnel is
  written
- Given instead a cluster key Secret that generates the default key type
- Then `bootwright validate` refuses the cluster with `ceph.invalid`
- Given instead a configured cluster whose journal holds no narrowing record
- Then the Ceph step refuses with `ownership` and changes nothing

### CEPH-S25 The identity provider is down

Proves: CEPH-97, CEPH-98, CEPH-99, CEPH-133, CEPH-134.

- Given `ceph-stretch` is `done` with its sign-on applied, and its identity
  provider does not answer
- When the operator sets `spec.config.dashboard.oidc.suspended: true` and runs
  `bootwright apply`
- Then the plan shows an update of `StorageCluster/ceph-stretch`, Bootwright
  removes `oauth2-proxy`, proves that the single sign-on of the dashboard is off
  and that the local `admin` login works through the management gateway, and
  never contacts the identity provider
- And `bootwright diff --observe` shows the cluster unchanged with a note that
  its sign-on is suspended
- Given instead that the controller stopped after the removal
- When the operator runs `bootwright apply` again
- Then Bootwright finishes the suspension with the baseline it recorded
- Given instead that someone deploys `oauth2-proxy` again while suspended
- Then the next `bootwright apply` plans an update that suspends it again
- When the operator sets `suspended: false` while the identity provider still
  does not answer, and runs `bootwright apply`
- Then the step fails with `sign-on-provider-unreachable` before any change, and
  the sign-on stays suspended
- When the identity provider answers and the operator runs `bootwright apply`
- Then Bootwright applies the sign-on again, enables it after the proxy and the
  gateway are ready, and records it active

### CEPH-S65 A signed-in user sends a token of their own

Proves: CEPH-134, CEPH-170, CEPH-171, CEPH-172.

- Given `ceph-stretch` with `config.dashboard.oidc`, and a user without rights
  that the identity provider lets in
- When that user sends the dashboard a cookie `token` that names `admin` and
  has no signature, through the management gateway
- Then the gateway passes on no cookie, and the dashboard takes the user for who
  they are
- And a header `X-Auth-Request-Role: Admin` of that user leaves them `Viewer` in
  Grafana
- Given instead a daemon image whose gateway template has another form
- When the operator runs `bootwright apply`
- Then the step fails with `sign-on-gateway-template`, and the sign-on is off
- Given instead a `ceph-upgrade` binding to such an image
- Then the hop is refused before a package or a daemon changes
- Given instead that the sign-on is suspended
- Then the local sign-in works through the gateway, and a hop to a known image
  completes with the override of that image stored
- Given instead a cluster without a `grafana` service
- Then the sign-on is turned on after the change of the dashboard is proved

### CEPH-S30 Only the gateway reaches the dashboard

Proves: CEPH-100, CEPH-101, CEPH-102, CEPH-103, CEPH-135, CEPH-136, CEPH-173.

- Given a cluster with a `mgmt-gateway`, `config.dashboard.oidc` and
  `spec.config.allowedSources` that names the CIDR `192.0.2.64/26`, on Ceph
  hosts whose `MachineOS` enables the firewall
- When the operator runs `bootwright apply`
- Then each `mgr` host rejects TCP 8443 and 9283 from every source but the Ceph
  hosts, the controller and the virtual IP of the gateway, in every zone,
  permanently and at runtime
- And each gateway host also rejects its front port from every source outside
  `192.0.2.64/26`, the Ceph hosts and the controller
- And the SSH rule, the openings of cephadm and every other firewall service
  stay as they were
- Given instead a `provided` Ceph host that runs a `mgr` and whose firewalld is
  stopped
- Then the host step refuses with `listener-firewall` before it changes the
  firewall of that host, and firewalld stays stopped
- Given instead an installed Ceph host that runs a `mgr` and whose `MachineOS`
  does not enable the firewall
- Then `bootwright validate` refuses the cluster with `ceph.invalid`
- Given instead that someone removes one rich rule after the build
- Then `bootwright diff --observe` reports a live change of the cluster, and the
  next `apply` restores the rule as an update
- Given instead a cluster with that sign-on that the current build made without
  `spec.config.allowedSources`
- Then each `mgr` host already rejects TCP 8443 from every source but the Ceph
  hosts, the controller and the virtual IP of the gateway, TCP 9283 stays open,
  and the plan is unchanged
- And once the operator declares the field, `apply` plans an update that narrows
  each listener host and records its receipt
- When the operator destroys the cluster
- Then the marked rules, IP sets and services of each host are gone before
  `cephadm rm-cluster` runs there

### CEPH-S43 Reaching a built Ceph cluster

Proves: CEPH-80, CEPH-140, STATE-81, STATE-82.

- Given `ceph-stretch` is built and verified
- When the operator runs
  `bootwright get --kind StorageCluster --name ceph-stretch -o yaml`
- Then the `access` member lists the dashboard URL with the SHA-256 of its
  certificate and whether it answered, each monitor, the administrator command
  prefix and the Secret of each login
- And no value of a password, key or token appears in the output

### CEPH-S45 A Ceph cluster after the loss of the controller

Proves: CEPH-141, CEPH-142.

- Given a context that `recovery reconstruct --from-git` made, and
  `ceph-stretch` with one `StorageResource` of the type `client` still running
- When the operator runs `bootwright diff --observe` before any key is stored
- Then `ceph-stretch` is `unknown`
- When the operator stores the saved key pair of each host, runs
  `bootwright machine trust` and stores the saved admin keyring with
  `bootwright secret set --of StorageCluster/ceph-stretch`
- Then Bootwright can verify the owner mark and the FSID, and the cluster can be
  taken back
- And that resource is `foreign` and blocked, and Bootwright does not remove
  its user
