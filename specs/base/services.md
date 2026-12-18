# Infrastructure services

- **Area:** `services` (rules `SERVICES-n`, codes `services.*`)
- **Owns:** Managed and external services, client routing through `EgressProfile` and
  image mirrors
- **Related:** [machines](machines.md), [networks](networks.md),
  [secrets](../trust/secrets.md), [trust](../trust/trust.md)

## Model

| Kind | Bootwright | What it serves | Vendor tool |
| --- | --- | --- | --- |
| `Proxy` | builds or uses | HTTP and HTTPS egress of Machines and installers | squid |
| `DNSServer` | builds or uses | names of Machines, clusters and object gateways | dnsmasq |
| `NTPServer` | builds or uses | time for Machines | chrony |
| `ArtifactServer` | builds only | files over HTTPS: install content and mirrored files | nginx |
| `Registry` | builds or uses | container images, and the release mirror of clusters | CNCF Distribution |
| `LoadBalancer` | uses only | the address in front of cluster endpoints | none |
| `OIDCProvider` | uses only | token sign-in for Ceph | none |
| `LDAPServer` | uses only | directory sign-in for Ceph | none |

`Proxy`, `DNSServer`, `NTPServer` and `Registry` each select one block.
With `spec.managed` Bootwright runs the service. With `spec.external` it
reads the connection settings for an existing service. An `ArtifactServer`
is always managed. A `LoadBalancer`, an `OIDCProvider` and an `LDAPServer`
are always external.

A consumer selects a service by the name of its object, and a managed service
also by an endpoint. It reaches a managed service at the address of that
endpoint. It reaches an external service at the address, URL or connection
that the object declares.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: ArtifactServer
metadata:
  name: artifact-server

spec:
  machineRef: controller

  tls:
    secretRef: artifact-server-tls

  endpoints:
    - name: ip-https
      addressRef: ip

    - name: server-name-https
      addressRef: dns-alias
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Run a managed service | `podman` container, one systemd unit (Quadlet) per service, on the network of the Machine (`Network=host`) |
| Proxy, DNS, NTP, files, registry | squid, dnsmasq, chrony, nginx, CNCF Distribution (its `htpasswd` authentication) |
| Install `podman` | The package manager of the Machine (`dnf`) |
| Open the ports | firewalld: one firewall service (`firewall-cmd --permanent --new-service`, `--add-port`, `--add-service`, `--reload`, `--get-zone-of-interface`) |
| Close the ports | `firewall-cmd --remove-service`, `--permanent --delete-service`; `firewall-offline-cmd` while firewalld does not run |
| Look at a service | `systemctl`, `podman inspect`, `firewall-cmd --info-service`, `ss` |
| Copy a release into a Registry | `oc-mirror`, the vendor's mirror tool, a client tool of that release ([controller](controller.md)) |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Unit of a managed service | The owner mark in the unit file | Positive answer that no unit file of that name exists. |
| Container | The owner mark as a label, and the recorded container id | Positive answer that no such container exists. |
| Service directory (configuration, certificate files, registry data, file content) | The owner mark in the directory | Positive answer that the directory does not exist. |
| Firewall service | The owner mark in its description | Positive answer that no firewall service of that name exists. |
| An external service, `LoadBalancer`, `OIDCProvider`, `LDAPServer` | Never owned | Bootwright makes no observation of it. |

`SAFETY-1` and `SAFETY-2` hold for every row. A Machine that does not answer
gives `unknown`, never `absent`.

## Rules

### Kinds and placement

- **SERVICES-57** For a Proxy, DNSServer, NTPServer or Registry, the
  declaration MUST select exactly one of `managed` and `external`. Defaults
  may fill safe fields only inside the selected block. Refuse an inherited
  mode, placement, source or trust exception. A mode switch is immutable.
- **SERVICES-58** Bootwright MUST resolve each endpoint by its stable name
  and `addressRef` on the selected Machine. Require unique names and fail
  unresolved selections before provisioning. Where a sole endpoint becomes
  ambiguous, require an explicit `endpointRef`. If no endpoints are declared,
  require a specific non-wildcard bind IP and use it for readiness. An
  ArtifactServer always needs at least one named endpoint.

- **SERVICES-1** Bootwright MUST run a managed service as one container under
  one systemd unit, on the network of its Machine, so that the declared bind
  address and port are the real sockets.
- **SERVICES-2** Bootwright MUST plan no step and make no check for an
  external service, a `LoadBalancer`, an `OIDCProvider` or an `LDAPServer`.
- **SERVICES-3** If the `machineRef` of a managed service names a Machine that
  is not the controller and whose operating system Bootwright does not install
  (`install`), Bootwright MUST refuse the command with
  `services.host-not-supported`.

A `provided` Machine and a cluster member stay in the hands of whoever
provides them. Bootwright opens ports only on a system that it installed or
on the controller, which `controller install` prepares.

- **SERVICES-4** When `podman` is missing on the Machine, Bootwright MUST
  install it with the package manager of the Machine before it builds the
  service. Run DNF only during the approved service apply on the target
  Machine, including when it is the controller. Verify the executable
  before claiming or starting the service. Leave existing installations
  and host packages in place on removal.
- **SERVICES-5** Bootwright MUST pull the image of a managed service through
  the proxy of its Machine: `spec.egressProfileRef` for the controller, else the
  `spec.egressProfileRef` of the Machine's `MachineInstallProfile`.

The pull follows `TRUST-1`. An image is a tag or a digest, as
[trust](../trust/trust.md) states. Without `image`, the Bootwright build
supplies the default image of the kind. Use a fully qualified registry,
repository and explicit version. The controller resolves each tag once
per operation and includes the digest in the approved request. Reuse it
on continuation and recovery. A changed digest requires a new trust
decision under [TRUST-31](../trust/trust.md).

- **SERVICES-68** Where a managed service declares `imageCredentialsRef`, a
  `usernamePassword` or `dockerConfigJson` Secret, or `imageTrustBundleRef`, a
  `caBundle` Secret, Bootwright MUST lend that login and trust anchor to the
  pull of its `image` alone. It MUST bind them to the registry host that the
  image names, refuse a pull whose Secret has no usable value before any
  effect, and never write them into the request, the state or a log. Both
  fields require `image`, which stays a declared source. The registry of the
  image is the operator's own, as an `Environment` carries no mirror field.

### Addresses and ports

- **SERVICES-6** Without `bindAddress`, Bootwright MUST require at least one
  endpoint. Bind the shared IP if all endpoints name one address, `::`
  for several IPv6 addresses, and `0.0.0.0` otherwise.
- **SERVICES-7** If `bindAddress` is a wildcard (`0.0.0.0` or `::`) and no
  endpoint is declared, or if it is not a wildcard and an endpoint names
  another IP address, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-8** If another process holds the port on the bind address,
  Bootwright MUST block the service with `safety.foreign` before any effect
  on it.
- **SERVICES-9** If the bind address is not an address of the Machine,
  Bootwright MUST block the service with `services.bind-address-unassigned`
  before any effect on it.

Readiness probes a service through its endpoints, so a wildcard needs at
least one. A service of another context on the same Machine counts as another
process.

### Firewall

- **SERVICES-10** While the firewall service of the Machine runs, Bootwright
  MUST open the ports of a managed service through one firewall service that
  it owns, permanently and at runtime, in the zone of each interface that
  carries an endpoint address, or the default zone for an interface that has
  none. It MUST read the opening back before it records the service, and
  MUST NOT open any other port or change another firewall service. On a
  `provided` Machine the ports of a declared service are part of that
  declaration ([DEC-79](../decisions.md)).
- **SERVICES-11** While the firewall service of the Machine does not run,
  Bootwright MUST give the note `services.firewall-inactive` and MUST NOT
  start the firewall service.

The ports are TCP for `Proxy`, `Registry` and `ArtifactServer`, UDP and TCP 53
for `DNSServer`, and UDP 123 for `NTPServer`. The firewall service takes the
name of the unit. The record of the service lists the zones and ports it
opened. A loopback endpoint needs no opening. When the firewall service
starts later, the next `apply` opens the ports.

### Ownership, readiness and removal

- **SERVICES-12** Bootwright MUST put the owner mark on the unit, the
  container, the service directory and the firewall service of a managed
  service.
- **SERVICES-13** If any one of the unit, container, service directory or
  firewall service exists without its ownership proof, Bootwright MUST report
  the whole service as `foreign` with `safety.foreign`.
- **SERVICES-14** Bootwright MUST NOT record a managed service as `done`
  before it answers on every address that it serves.
- **SERVICES-15** If a served address gives no answer within the time of the
  step, Bootwright MUST record the service as `unknown`.
- **SERVICES-16** When a file that a managed service runs from has changed,
  Bootwright MUST restart the service.
- **SERVICES-17** When `destroy` removes a managed service, Bootwright MUST
  remove only its unit, container, firewall service and service directory,
  and MUST NOT follow a link or remove an image. It takes the firewall
  service out of every zone that names it before it deletes it, with
  `firewall-offline-cmd` while the firewall service does not run. Once
  removal begins, retry MUST verify the same creator, claim and remaining resources.
  The partially removed service need no longer answer requests.
- **SERVICES-18** Bootwright MUST read a managed service as `absent` only when
  its unit, container, firewall service and service directory are all absent
  by positive proof.

A service answers when: a Proxy returns an HTTP status line, a DNSServer
answers each of its records over UDP and TCP, an NTPServer returns a time
reply, a Registry answers an authenticated `GET /v2/`, and an ArtifactServer
answers over HTTPS.

### Client routing

- **SERVICES-60** An EgressProfile MUST select a Proxy and one unambiguous endpoint. Each bypass entry MUST be a distinct host, domain suffix, wildcard domain (`*.example.test`, the suffix `.example.test`), CIDR or a lone `*`. An entry with a port, or a wildcard anywhere else, is refused.
- **SERVICES-61** The consumer MUST select one complete profile by reference. An explicit null suppresses inheritance and selects direct access. Profile changes follow each consumer's change class.
- **SERVICES-62** A registry consumer MUST use only pull access. A mirror route MUST preserve the approved origin and digest. With `NeverContactSource` require at least one mirror and refuse uncovered content before installation. For an OpenShift installer, [OPENSHIFT-56](openshift.md) decides whether the policy can be written.
- **SERVICES-63** Clients MUST own directory bind credentials, filters and OIDC registration. A shared provider supplies server identity and trust.

### Proxy behavior

- **SERVICES-19** Bootwright MUST configure a managed Proxy and a managed
  NTPServer to serve only the client set: loopback, the CIDR of each declared
  Network that a declared Machine uses, and each declared Machine address.
- **SERVICES-20** Bootwright MUST configure a managed Proxy to refuse every
  request to a loopback, unspecified or link-local address and to its own
  cache manager, whatever `allowedDestinations` says.
- **SERVICES-21** Where `allowedDestinations` is declared, Bootwright MUST
  configure a managed Proxy to admit only those destinations and the
  endpoints of every managed Registry and ArtifactServer.
- **SERVICES-22** Where `allowedDestinations` is absent, Bootwright MUST
  configure a managed Proxy to admit every remote destination that
  SERVICES-20 does not refuse.
- **SERVICES-23** Bootwright MUST configure a managed Proxy without client
  authentication and without a cache.

### DNS resolution

- **SERVICES-24** Bootwright MUST configure a managed DNSServer with a record
  for the name of each declared Machine, for the API name, internal API name
  and applications wildcard of each OpenShiftCluster, and for each Ceph object
  gateway that has a known address. The record of an object gateway answers
  every virtual IP of each ingress that fronts its service, whether the
  ingress gives `virtual_ip` or `virtual_ips_list`.
- **SERVICES-25** Bootwright MUST configure a managed DNSServer to answer the
  zone of each OpenShiftCluster (`<cluster>.` below the clusters domain of
  the environment) itself and MUST NOT let it forward a query in that zone.
- **SERVICES-26** If a `forwardZones` domain is equal to or below the zone of
  an OpenShiftCluster, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-27** Bootwright MUST configure a managed DNSServer to send a
  query inside a `forwardZones` domain only to the forwarders of that zone,
  and any other query only to `forwarders`.
- **SERVICES-28** Where `forwarders` is absent, Bootwright MUST configure a
  managed DNSServer to forward no query outside the forward zones.
- **SERVICES-29** Bootwright MUST NOT change the resolver of the Machine of a
  managed DNSServer.

### Time synchronization

- **SERVICES-30** Bootwright MUST NOT let a managed NTPServer change the clock
  of its Machine.
- **SERVICES-31** Bootwright MUST configure a managed NTPServer to answer from
  the clock of its Machine at local stratum 10 while no upstream source is
  synchronized.

Readiness of an NTPServer proves that it answers, not that it is synchronized.

### Image distribution

- **SERVICES-32** Bootwright MUST serve a managed Registry over HTTPS only.
- **SERVICES-33** Bootwright MUST make a managed Registry require
  authentication, with a password file that it derives from the
  `usernamePassword` Secret of `pullCredentialsRef`. The public endpoint is read-only. Reserve `credentialsRef` for the mirror fill (SERVICES-65).
- **SERVICES-34** Before the readiness check sends the credential, Bootwright
  MUST verify that the Registry presents the declared certificate.
- **SERVICES-35** When `destroy` removes a managed Registry, Bootwright MUST
  list the removal as a `data-loss` effect that names the Registry and its
  Machine.

The class is defined in [safety](../lifecycle/safety.md). After a rebuild the
Registry starts empty, and the fill of the mirror refills it.

### Artifact delivery

- **SERVICES-36** Bootwright MUST serve an ArtifactServer over HTTPS only.
- **SERVICES-37** Bootwright MUST let a step that publishes into an
  ArtifactServer write only below the path of its own consumer and object.
- **SERVICES-38** Before an ArtifactServer is removed, Bootwright MUST remove
  the path of each consumer that published into it.
- **SERVICES-39** Bootwright MUST publish private content below a path that
  holds a random token of at least 32 bytes, made for each attempt.
- **SERVICES-40** When the work that needed private content ends, Bootwright
  MUST remove that content.
- **SERVICES-41** Before a publication counts as done, Bootwright MUST fetch
  its first byte through the real port with verified TLS.

- **SERVICES-64** Bootwright MUST treat as private content the
  [installer's private files](os.md), every
  [OpenShift install or join image](openshift.md) and every install image whose
  Kickstart names a private path. Bootwright MUST publish such an image below
  the same unguessable path (SERVICES-39) as the material that it names, and
  MUST remove it with that material (SERVICES-40).

Fetch private content only over verified TLS, except where a BareMetalHost
declares the [media exception](machines.md#trust-of-the-bmc): its BMC then
fetches every image, private ones included, without verifying the server
(DEC-145). The unguessable path, the publication window and the removal of
SERVICES-39 and SERVICES-40 still apply.

### Serving certificates

- **SERVICES-42** If the certificate Secret of a managed Registry or
  ArtifactServer has a key that does not match, is expired, is a CA
  certificate, or does not cover an endpoint address, Bootwright MUST block
  the service with `secrets.value-unfit`.

The Secret of a generated serving certificate must declare the names of the
endpoints that it serves ([secrets](../trust/secrets.md)).

### Selection by consumers

- **SERVICES-43** Bootwright MUST NOT choose a service for a consumer by its
  name, by its order or because it is the only one.
- **SERVICES-44** If a consumer selects a managed service with several
  endpoints and names no `endpointRef`, or names an `endpointRef` on an
  external service, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-45** When an object selects a managed service, Bootwright MUST
  plan the service before the steps of that object.
- **SERVICES-46** If the Proxy that a consumer selects does not answer,
  Bootwright MUST NOT fall back to direct access.

A selection that makes a Machine wait for a service on itself is a dependency
cycle, refused as `plan.cycle`. An external service gives no order.

### Sensitive effects and declared sources

- **SERVICES-47** If an `LDAPServer` declares a URL that does not start with
  `ldaps://`, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-48** Where an external Proxy or Registry declares
  `external.tls.verification` as `unverified`, Bootwright MUST list the
  exception as a `trust` effect.
- **SERVICES-49** When a Registry or an ArtifactServer becomes a declared
  source of content for the first time, Bootwright MUST list it as a `trust`
  effect.

- **SERVICES-59** Before trusting a token the consumer MUST verify
  the issuer against the exact `issuerURL` in addition to verifying TLS.
  A trusted site that reports a different issuer never satisfies the check.
  Keep network checks in the consumer's readiness step.

### Mirrors

An image source binds a consumer to its canonical Registry and, through
`mirrors`, to the registries that serve copies of it. A source without
`mirrors` is a direct route: the consumer pulls from the canonical Registry
itself. An external Registry is then only a descriptor of a registry that
exists, such as a vendor registry: its URL, its login and its trust. A
connected install binds every source this way. A disconnected install names a
mirror, and only a managed Registry as the mirror of the release repository
makes Bootwright copy releases (SERVICES-50).

- **SERVICES-69** For an image source that declares no mirror, Bootwright
  MUST pull from the canonical Registry, with the login and trust of that
  Registry only, through the egress profile of the consumer. It MUST NOT
  write a mirror entry or a source policy for that source, copy a release for
  it, open a fill window, read a mirror to prove a release, or require the
  vendor mirror tool. An external Registry has no lifecycle step and
  Bootwright makes no observation of it.
- **SERVICES-50** Where a route of a cluster maps the release repository to a
  managed Registry, Bootwright MUST copy that release into the Registry with
  the vendor's mirror tool, keeping the release signatures with the release,
  before the install of the cluster starts.
- **SERVICES-51** Bootwright MUST mirror only the releases selected by
  [release planning](../gitops/versions.md). An installation needs the
  input release, or the Git target for `direct`. A `replay` also needs each
  target in the verified `ReleasePath`. For a running cluster with a release
  binding, mirror the pinned Git target. Never infer releases from history.
- **SERVICES-52** When the Registry already serves a release, Bootwright MUST
  change nothing for that release.
- **SERVICES-53** Bootwright MUST give the credentials of the origin and of
  the Registry to `oc-mirror` as [SECRETS-3](../trust/secrets.md) states.
- **SERVICES-54** If the origin of a release cannot be read, Bootwright MUST
  fail the fill with `apply.step-failed` and the reason that it reads from the
  message of the vendor tool, with no credential in it.
- **SERVICES-55** Bootwright MUST decide what to copy from what the Registry
  holds now, never from the record of an earlier fill.
- **SERVICES-56** Where an object names a managed ArtifactServer as its source
  of files, Bootwright MUST copy the files that the declared clusters need
  into the server before a consumer reads them.
- **SERVICES-65** Bootwright MUST write into a managed Registry only with the
  Secret of `credentialsRef`, and only while a fill runs. During the fill the
  Registry accepts that writer alone. Whether the fill succeeds, fails or is
  interrupted, Bootwright MUST restore the read-only configuration with the
  pull credential. While the window is open no consumer can pull from the
  Registry, so a fill on a Registry that running clusters pull from interrupts
  their pulls. A Registry that an interrupted fill left open accepts no
  consumer, so the next observation reports it `partial` and `apply` restores it.
- **SERVICES-66** Before an install depends on a mirror, Bootwright MUST read
  through the Registry, with the pull credential and verified TLS, the
  manifest of the release and the manifest of every component that the
  release names by digest. It MUST accept the mirror only if each of them is
  present at the digest that the release names, and the release manifest is
  present at the digest that release planning pins, when it pins one. A fill
  whose tool reports success proves nothing without this read.
- **SERVICES-67** Bootwright MUST derive the destination of the copy from the
  route, as the location of the Registry without the path of the origin, and
  MUST read the sources that the tool reports for the copy. Where a route that
  the cluster declares for the release repositories is not among them,
  Bootwright MUST refuse the install with `services.mirror-uncovered` before it
  starts.

The copy keeps every check of the vendor tool on, as
[trust](../trust/trust.md) states, and it takes files from a declared source
or the catalog (`TRUST-1`). The fill writes nothing to Git. How a cluster
without an update service gets its releases: see
[versions](../gitops/versions.md).

## Scenarios

### SERVICES-S1 The artifact server on the controller

Proves: SERVICES-1, SERVICES-3, SERVICES-10, SERVICES-12, SERVICES-14, SERVICES-42.

- Given the `artifact-server` object of the example, with the Secret `artifact-server-tls` declared for generation and signing by `internal-ca`
- When the operator runs `bootwright apply`
- Then the first observation accepts the frozen ArtifactServer request and verifies absence even while the serving certificate is pending
- And Bootwright builds one marked container under one marked unit, with an owned firewall service for TCP 8443
- And it records the service as `done` only after both endpoints answer over HTTPS
- And with a certificate in `artifact-server-tls` that does not cover `dns-alias`, Bootwright blocks `artifact-server` with `secrets.value-unfit`

### SERVICES-S2 A port is already taken

Proves: SERVICES-8.

- Given a process of another context that listens on the bind address of `artifact-server`, port 8443
- When the operator runs `bootwright apply`
- Then Bootwright blocks `artifact-server` with `safety.foreign` and changes nothing on the Machine
- And every object that does not need the service continues

### SERVICES-S3 A service on a provided Machine

Proves: SERVICES-3.

- Given a managed Proxy whose `machineRef` names a `provided` Machine that is not the controller
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `services.host-not-supported`, and the next step is to place the service elsewhere or declare it `external`

### SERVICES-S4 The release before a cluster install

Proves: SERVICES-50, SERVICES-51, SERVICES-52, SERVICES-55, SERVICES-65, SERVICES-66.

- Given a managed Registry as the release mirror of `ocp-east`, input
  `4.22.22`, a Git target of `4.22.27` and a verified route via `4.22.25`
- When the operator runs `bootwright apply --release-rebuild replay`
- Then Bootwright copies only those three releases and their signatures
  with `oc-mirror` before starting the install of `ocp-east`
- And the Registry accepts only the writer while the copy runs, and only the pull credential afterwards
- And the install starts only after each release and each of its components is present in the Registry at its digest
- And a second `apply --release-rebuild replay` copies nothing

### SERVICES-S13 A mirror that lacks a component

Proves: SERVICES-53, SERVICES-54, SERVICES-65, SERVICES-66, SERVICES-67.

- Given a managed Registry as the release mirror of `ocp-east`, and a copy whose tool reports success while one component of the release is missing from the Registry
- When the operator runs `bootwright apply`
- Then Bootwright refuses to start the install with `services.mirror-incomplete`, naming the component digest
- And the Registry is read-only again and accepts the pull credential
- And with a route whose repository the tool did not report, Bootwright refuses with `services.mirror-uncovered`
- And when the origin cannot be read, the fill fails with `apply.step-failed` and a reason that holds no credential, and the writer Secret and the pull Secret of the origin reach `oc-mirror` only through a private file

### SERVICES-S15 A connected install through vendor registries

Proves: SERVICES-69.

- Given external Registries `openshift-vendor` at `https://quay.io` with the pull secret and `ceph-vendor` at `https://cp.icr.io` with the IBM entitlement, no managed Registry, an `OpenShiftCluster` whose sources name both with no mirror, and a `CephCluster` whose images name `ceph-vendor` with no mirror
- When the operator runs `bootwright apply`
- Then the plan has no step for either Registry, the controller needs no `oc-mirror`, and no fill or mirror read runs
- And the install inputs of the cluster carry no `imageDigestSources`, the pull secret stays the login of `quay.io`, and the IBM entitlement is added for `cp.icr.io` alone
- And the Ceph hosts log in to `cp.icr.io` with the IBM entitlement and pull the daemon and auxiliary images from it, through the Ceph egress profile

### SERVICES-S5 Removing a managed Registry

Proves: SERVICES-17, SERVICES-18, SERVICES-35.

- Given a managed Registry `image-mirror` that holds a release
- When the operator runs `bootwright destroy --kind Registry --name image-mirror --dry-run`
- Then the plan shows a `data-loss` effect and an acceptance id
- And after the operator accepts it, Bootwright removes the unit, container, firewall service and directory, then observes `absent`

### SERVICES-S6 A unit without the owner mark

Proves: SERVICES-13.

- Given a unit of the expected name on the Machine without the owner mark of this context
- When the operator runs `bootwright apply`
- Then Bootwright reports the whole service as `foreign` with `safety.foreign` and changes none of its parts

### SERVICES-S7 A served address that does not answer

Proves: SERVICES-15.

- Given a managed NTPServer that gives no answer on one endpoint
- When the readiness check reaches the time of the step
- Then Bootwright records the service as `unknown` and blocks what needs it with `safety.unknown-state`
- And the next `apply` observes the service before it acts

### SERVICES-S8 A trusted server presents a different issuer

Proves: SERVICES-59.

- Given an OIDC provider with a trusted certificate
- When its advertised issuer differs from the configured URL
- Then the consumer refuses sign-in

### SERVICES-S9 An isolated time service

Proves: SERVICES-3, SERVICES-6, SERVICES-7, SERVICES-30, SERVICES-57, SERVICES-58.

- Given a local controller with a contact IP and one managed NTPServer
- When the operator applies its blueprint with no published repository
- Then the endpoint answers without a clock change, publication or hand-off
- And omitting both the endpoint and the bind address is refused

### SERVICES-S10 Separate credentials and client routes

Proves: SERVICES-60, SERVICES-61, SERVICES-62, SERVICES-63.

- Given two gateways sharing one directory and consumers sharing a profile
- When one client overrides its bind filter and suppresses inherited egress
- Then only that client changes and the server retains its original trust
- And a disconnected image source without a mirror is refused

### SERVICES-S11 An install image names a private path

Proves: SERVICES-39, SERVICES-40, SERVICES-64.

- Given the RHEL install image of `ceph-dc1-01` holds a Kickstart that names a private path
- When the operator runs `bootwright apply`
- Then Bootwright publishes the image below the same random-token path as the private files
- And no copy of the image stays on the artifact server after the install

### SERVICES-S12 A managed DNS server behind the host firewall

Proves: SERVICES-10, SERVICES-11, SERVICES-12, SERVICES-17.

- Given a managed DNSServer on an installed Machine whose endpoint address is on an interface in zone `internal`, and firewalld running
- When the operator runs `bootwright apply`
- Then Bootwright creates the firewall service named after the unit, marked in its description, with UDP and TCP 53, and adds it to `internal` permanently and at runtime
- And it reads the service back, records zone and ports, and leaves every other zone and firewall service, SSH included, unchanged
- And the same holds when the Machine is `provided`: the ports belong to the declared service, so no other port or firewall service changes
- And with firewalld stopped, the service is recorded with the note `services.firewall-inactive`, and firewalld stays stopped
- And `bootwright destroy` takes the service out of `internal` and deletes it

### SERVICES-S14 A service image on a registry that asks for a login

Proves: SERVICES-68.

- Given a managed `Proxy` whose `image` names a private registry, with `imageCredentialsRef` and `imageTrustBundleRef` naming a login and a CA Secret
- When the operator runs `bootwright apply`
- Then the pull on the Machine uses that login and that anchor for the registry of the image only, and no request, state or log holds their values
- Given instead that `imageCredentialsRef` is declared with no `image`
- Then `bootwright validate` refuses the object

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `services.host-not-supported` | refused | SERVICES-3 | Place the service on the controller or on a Machine that Bootwright installs, or declare it `external`. |
| `services.bind-address-unassigned` | blocked | SERVICES-9 | Give the address to the Machine or change `bindAddress`, then run `apply` again. |
| `services.firewall-inactive` | note | SERVICES-11 | None. Bootwright does not start the firewall service. |
| `services.mirror-incomplete` | blocked | SERVICES-66 | The Registry lacks the release or a component. Run `apply` again to copy it, or check the origin and the writer Secret. |
| `services.mirror-digest-mismatch` | blocked | SERVICES-66 | The Registry serves another release digest than the one that release planning pins. Remove the stray release from the Registry or correct the pin. |
| `services.mirror-uncovered` | refused | SERVICES-67 | Declare a route that matches the location of the copy, or copy the missing repository. |

## Fields

The mode and `machineRef` are `immutable`. Every other
field is `live`. A new version of a Secret counts as a change of the field
that names it.

### Fields of every managed service

The next table applies to Proxy, DNSServer, NTPServer and Registry.
Single-mode services declare their own fields below. Endpoint lists are
keyed by name. Reordering an endpoint list changes no selection.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed` | object | one of two | | immutable | Deploy the service on a Machine. |
| `spec.external` | object | one of two | | immutable | Use a pre-existing service. |
| `spec.managed.machineRef` | string | managed | | immutable | The Machine that runs the service. See SERVICES-3. |
| `spec.managed.image` | string | no | build default | live | Image reference, a tag or a digest. |
| `spec.managed.imageCredentialsRef` | string | no | | live | A `usernamePassword` or `dockerConfigJson` Secret that the registry of `image` asks for. Needs `image` (SERVICES-68). |
| `spec.managed.imageTrustBundleRef` | string | no | | live | A `caBundle` Secret that verifies the registry of `image`. Needs `image` (SERVICES-68). |
| `spec.managed.bindAddress` | string | no | derived | live | IP address to bind. See SERVICES-6. |
| `spec.managed.endpoints[].name` | string | yes | | live | Name of the endpoint, unique in the object. |
| `spec.managed.endpoints[].addressRef` | string | yes | | live | Name of an assignment or contact on the Machine. |

### EgressProfile

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.proxyRef` | string | yes | | live | The Proxy used by clients selecting this profile. |
| `spec.endpointRef` | string | no | sole endpoint | live | Required with multiple managed endpoints. |
| `spec.noProxy` | list of strings | no | | live | Explicit host names, domain suffixes and CIDRs reached directly. |

### Proxy

A managed Proxy serves egress for the client set. An external Proxy declares
an existing proxy.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed.port` | integer | no | `3128` | live | Port, 1 to 65535. Managed only. |
| `spec.managed.allowedDestinations[]` | string list | no | all remote | live | A name, a `.domain` suffix (the domain and every name below it) or an IP address, each with an optional `:port`. Without a port: 80 and 443. Managed only. |
| `spec.external.httpProxy` | string | at least one of the two URLs | | live | URL of the proxy for HTTP: scheme, host and port; no user, path, query or fragment. |
| `spec.external.httpsProxy` | string | at least one of the two URLs | | live | The same, for HTTPS. At least one of the two is required. |
| `spec.external.credentialsRef` | string | no | | live | `usernamePassword` Secret that the proxy asks for. External only. |
| `spec.external.tls.trustBundleRef` | string | no | system trust | live | `caBundle` Secret that verifies the proxy. External only. |
| `spec.external.tls.verification` | string | no | `verified` | live | `verified` or `unverified`. External only. `unverified` is a `trust` effect (SERVICES-48). |

### DNSServer

A managed DNSServer listens on port 53. An external one is a resolver that
exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.external.address` | string | external | | live | IP address of the resolver. The port is 53. |
| `spec.managed.forwarders[]` | string list | no | none | live | IP addresses of resolvers for queries outside every forward zone. Managed only. |
| `spec.managed.forwardZones[].domain` | string | yes | | live | Lower-case DNS suffix, no wildcard, no trailing dot, unique. Managed only. |
| `spec.managed.forwardZones[].forwarders[]` | string list | yes | | live | IP addresses that answer this zone. At least one. |

### NTPServer

A managed NTPServer listens on UDP port 123. An external one is a time server
that exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.external.address` | string | external | | live | IP address or DNS name of the time server. The port is 123. |
| `spec.managed.upstreamSources[]` | string list | no | none | live | IP addresses or DNS names that a managed NTPServer follows. Managed only. |

### ArtifactServer

A managed file server over HTTPS that consumers publish into.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.machineRef` | string | managed | | immutable | The Machine that runs the service. See SERVICES-3. |
| `spec.image` | string | no | build default | live | Image reference, a tag or a digest. |
| `spec.imageCredentialsRef` | string | no | | live | A `usernamePassword` or `dockerConfigJson` Secret that the registry of `image` asks for. Needs `image` (SERVICES-68). |
| `spec.imageTrustBundleRef` | string | no | | live | A `caBundle` Secret that verifies the registry of `image`. Needs `image` (SERVICES-68). |
| `spec.bindAddress` | string | no | derived | live | IP address to bind. See SERVICES-6. |
| `spec.endpoints[].name` | string | yes | | live | Name of the endpoint, unique in the object. An `ArtifactServer` needs at least one. |
| `spec.endpoints[].addressRef` | string | yes | | live | Name of an assignment or contact on the Machine. |
| `spec.tls.secretRef` | string | yes | | live | `tlsCertificate` Secret that the server presents. |
| `spec.tls.minVersion` | string | no | `TLSv1.2` | live | `TLSv1.2` or `TLSv1.3`. |
| `spec.port` | integer | no | `8443` | live | Port, 1 to 65535. |

### Registry

A managed Registry stores pushed images until `destroy`. Consumers reach it at
`https://<endpoint address>:<port>`. An external Registry is one that exists:
a descriptor of its URL, login and trust that image sources bind to, either
as the canonical registry of a direct route or as a mirror (SERVICES-69).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed.port` | integer | no | `5000` | live | Port, 1 to 65535. |
| `spec.managed.tls.secretRef` | string | yes | | live | `tlsCertificate` Secret presented by the Registry. |
| `spec.managed.tls.minVersion` | string | no | `TLSv1.2` | live | `TLSv1.2` or `TLSv1.3`. |
| `spec.managed.credentialsRef` | string | yes | | live | `usernamePassword` Secret for the mirror writer. The Registry accepts it only during a fill (SERVICES-65). |
| `spec.managed.pullCredentialsRef` | string | yes | | live | Separate read-only `usernamePassword` for consumers. |
| `spec.managed.trustBundleRef` | string | no | system trust | live | `caBundle` Secret for clients of this Registry. |
| `spec.external.url` | string | yes | | live | HTTPS endpoint without credentials. |
| `spec.external.credentialsRef` | string | no | | live | `usernamePassword` or `dockerConfigJson` Secret. |
| `spec.external.tls.trustBundleRef` | string | no | system trust | live | `caBundle` Secret used for verification. |
| `spec.external.tls.verification` | string | no | `verified` | live | `verified` or `unverified`. An exception is a `trust` effect (SERVICES-48). |

### LoadBalancer

A load balancer that exists, in front of cluster endpoints. A cluster
endpoint selects one of its addresses; see [openshift](openshift.md).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.bindAddresses[].address` | string | yes | | live | IP address that clients dial. At least one entry. |
| `spec.bindAddresses[].name` | string | with several | | live | Name of the address, unique. Required when there is more than one entry. |

### OIDCProvider

An OpenID Connect provider that exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.issuerURL` | string | yes | | live | The `https` URL that is exactly the `iss` value of its tokens: no user, query, fragment or trailing slash. |
| `spec.trustBundleRef` | string | no | system trust | live | `caBundle` Secret that verifies the provider. |

### LDAPServer

A directory that exists, Active Directory included. TLS verification is
always on.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.urls[]` | string list | yes | | live | `ldaps://host[:port]` URLs, in order of use, unique. No path, user, query or fragment. |
| `spec.trustBundleRef` | string | no | system trust | live | `caBundle` Secret that verifies the directory. |
| `spec.activeDirectory.realm` | string | with `activeDirectory` | | live | Declares an Active Directory domain with this realm. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: LDAPServer
metadata:
  name: ceph-ldap

spec:
  urls:
    - ldaps://dc-01.example.test:636
    - ldaps://dc-02.example.test:636

  trustBundleRef: ceph-ldap-ca-bundle

  activeDirectory:
    realm: EXAMPLE.TEST
```
