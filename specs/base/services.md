# Infrastructure services

Eight kinds declare the basic services of the platform: `Proxy`, `DNSServer`,
`NTPServer`, `ArtifactServer`, `Registry`, `LoadBalancer`, `OIDCProvider` and
`LDAPServer`. Bootwright builds five of them as containers on a Machine. For
`Proxy`, `DNSServer`, `NTPServer` and `Registry` it can also use an existing
one. It only uses the other three. This file also owns how a managed mirror is
filled.

- **Area:** `services` (rules `SERVICES-n`, codes `services.*`)
- **Owns:** which services Bootwright builds and which it only uses; what each service serves; where a managed service may run; its ports and its firewall service; how a consumer selects a service; mirrors as declared sources and the fill of a managed mirror; the fields of the eight kinds.
- **Related:** [machines](machines.md), [networks](networks.md), [os](os.md), [openshift](openshift.md), [ceph-resources](ceph-resources.md), [controller](controller.md), [versions](../gitops/versions.md), [safety](../lifecycle/safety.md), [trust](../trust/trust.md), [secrets](../trust/secrets.md), [environment](../api/environment.md)

## Scope

Out of this file:

- The Machine and its addresses: [machines](machines.md). Networks and their CIDRs: [networks](networks.md).
- The fields with which a Machine, an install profile or a cluster selects a service, and how a cluster uses a mirror: [machines](machines.md), [os](os.md), [openshift](openshift.md).
- Secret types, generated certificates and the check that a stored value fits its use: [secrets](../trust/secrets.md). The classes of sensitive effects: [safety](../lifecycle/safety.md).
- Image references, declared sources and the record of what was used: [trust](../trust/trust.md).
- The controller as a declared Machine, client tools of a product version, and `install`: [controller](controller.md).
- Release folders and versions in Git: [versions](../gitops/versions.md). The Git server: [git](../gitops/git.md).
- How a Ceph object gateway uses `LDAPServer` and `OIDCProvider`: [ceph-resources](ceph-resources.md).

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

`Proxy`, `DNSServer`, `NTPServer` and `Registry` have `spec.management`:
`managed` (Bootwright builds it) or `external` (it exists, and Bootwright only
reads its declaration). An `ArtifactServer` is always managed. A
`LoadBalancer`, an `OIDCProvider` and an `LDAPServer` are always external.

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
| Open the ports | firewalld: one firewall service (`firewall-cmd --permanent --new-service`, `--add-port`, `--add-service`, `--reload`) |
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

- **SERVICES-1** Bootwright MUST run a managed service as one container under
  one systemd unit, on the network of its Machine, so that the declared bind
  address and port are the real sockets.
- **SERVICES-2** Bootwright MUST plan no step and make no check for an
  external service, a `LoadBalancer`, an `OIDCProvider` or an `LDAPServer`.
- **SERVICES-3** If the `machineRef` of a managed service names a Machine that
  is not the controller and whose operating system Bootwright does not install
  (`install`), Bootwright MUST refuse the command with
  `services.host-not-supported`.
  Rests on DEC-92.

A `provided` Machine and a cluster member stay in the hands of whoever
provides them. Bootwright opens ports only on a system that it installed or
on the controller, which `install` prepares.

- **SERVICES-4** When `podman` is missing on the Machine, Bootwright MUST
  install it with the package manager of the Machine before it builds the
  service.
- **SERVICES-5** Bootwright MUST pull the image of a managed service through
  the proxy of its Machine: `spec.proxy` for the controller, else the
  `spec.proxy` of the Machine's `MachineInstallProfile`.

The pull follows `TRUST-1`. An image is a tag or a digest, as
[trust](../trust/trust.md) states. Without `image`, the Bootwright build
supplies the default image of the kind.

### Addresses and ports

- **SERVICES-6** Where `bindAddress` is absent, Bootwright MUST bind the one IP
  address that every endpoint names, `::` when the endpoints are several IPv6
  addresses, and `0.0.0.0` in every other case.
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
  it owns, in the default zone, and MUST NOT open any other port.
- **SERVICES-11** While the firewall service of the Machine does not run,
  Bootwright MUST give the note `services.firewall-inactive` and MUST NOT
  start the firewall service.

The ports are TCP for `Proxy`, `Registry` and `ArtifactServer`, UDP and TCP 53
for `DNSServer`, and UDP 123 for `NTPServer`.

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
  and MUST NOT follow a link or remove an image.
- **SERVICES-18** Bootwright MUST read a managed service as `absent` only when
  its unit, container, firewall service and service directory are all absent
  by positive proof.

A service answers when: a Proxy returns an HTTP status line, a DNSServer
answers each of its records over UDP and TCP, an NTPServer returns a time
reply, a Registry answers an authenticated `GET /v2/`, and an ArtifactServer
answers over HTTPS.

### Proxy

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

### DNSServer

- **SERVICES-24** Bootwright MUST configure a managed DNSServer with a record
  for the name of each declared Machine, for the API name, internal API name
  and applications wildcard of each OpenShiftCluster, and for each Ceph object
  gateway that has a known address.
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

### NTPServer

- **SERVICES-30** Bootwright MUST NOT let a managed NTPServer change the clock
  of its Machine.
- **SERVICES-31** Bootwright MUST configure a managed NTPServer to answer from
  the clock of its Machine at local stratum 10 while no upstream source is
  synchronized.

Readiness of an NTPServer proves that it answers, not that it is synchronized.

### Registry

- **SERVICES-32** Bootwright MUST serve a managed Registry over HTTPS only.
- **SERVICES-33** Bootwright MUST make a managed Registry require
  authentication, with a password file that it derives from the
  `usernamePassword` Secret of `credentialsRef`.
- **SERVICES-34** Before the readiness check sends the credential, Bootwright
  MUST verify that the Registry presents the declared certificate.
- **SERVICES-35** When `destroy` removes a managed Registry, Bootwright MUST
  list the removal as a `data-loss` effect that names the Registry and its
  Machine.

The class is defined in [safety](../lifecycle/safety.md). After a rebuild the
Registry starts empty, and the fill of the mirror refills it.

### ArtifactServer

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

Private content is the secret install material of a Machine. Only the
installer fetches it, over verified TLS ([os](os.md)). Where a Machine
declares `virtualMedia.verification: unverified`, its BMC fetches the install
image, which holds no secret, without verification.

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
  `tlsVerification: unverified`, Bootwright MUST list that declaration as a
  `trust` effect.
- **SERVICES-49** When a Registry or an ArtifactServer becomes a declared
  source of content for the first time, Bootwright MUST list it as a `trust`
  effect.

### Mirrors

- **SERVICES-50** Where a cluster takes its release from a managed Registry,
  Bootwright MUST copy that release into the Registry with the vendor's mirror
  tool, keeping the release signatures with the release, before the install
  of the cluster starts.
  Rests on DEC-93.
- **SERVICES-51** Bootwright MUST mirror only the releases selected by
  [release planning](../gitops/versions.md). An installation needs the
  input release, or the Git target for `direct`. A `replay` also needs each
  target in the verified `ReleasePath`. For a running cluster with a release
  binding, mirror the pinned Git target. Never infer releases from history.
- **SERVICES-52** When the Registry already serves a release, Bootwright MUST
  change nothing for that release.
- **SERVICES-53** Bootwright MUST give the credentials of the origin and of
  the Registry only to the copy process, in a file that only it reads, and
  MUST NOT put them on a command line.
- **SERVICES-54** If the origin of a release cannot be read, Bootwright MUST
  fail the fill with `apply.step-failed` and the message of the vendor tool.
- **SERVICES-55** Bootwright MUST decide what to copy from what the Registry
  holds now, never from the record of an earlier fill.
- **SERVICES-56** Where an object names a managed ArtifactServer as its source
  of files, Bootwright MUST copy the files that the declared clusters need
  into the server before a consumer reads them.

The copy keeps every check of the vendor tool on, as
[trust](../trust/trust.md) states, and it takes files from a declared source
or the catalog (`TRUST-1`). The fill writes nothing to Git. How a cluster
without an update service gets its releases: see
[versions](../gitops/versions.md).

## Scenarios

### SERVICES-S1 The artifact server on the controller

Proves: SERVICES-1, SERVICES-3, SERVICES-10, SERVICES-12, SERVICES-14, SERVICES-42.

- Given the `artifact-server` object of the example, with the Secret `artifact-server-tls` generated and signed by `internal-ca`
- When the operator runs `bootwright apply`
- Then Bootwright builds one marked container under one marked unit, with an owned firewall service for TCP 8443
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

Proves: SERVICES-50, SERVICES-51, SERVICES-52, SERVICES-55.

- Given a managed Registry as the release mirror of `ocp-east`, input
  `4.22.22`, a Git target of `4.22.27` and a verified route via `4.22.25`
- When the operator runs `bootwright apply --release-rebuild replay`
- Then Bootwright copies only those three releases and their signatures
  with `oc-mirror` before starting the install of `ocp-east`
- And a second `apply --release-rebuild replay` copies nothing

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

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `services.host-not-supported` | refused | SERVICES-3 | Place the service on the controller or on a Machine that Bootwright installs, or declare it `external`. |
| `services.bind-address-unassigned` | blocked | SERVICES-9 | Give the address to the Machine or change `bindAddress`, then run `apply` again. |
| `services.firewall-inactive` | note | SERVICES-11 | None. Bootwright does not start the firewall service. |

## Fields

Change class: `management` and `machineRef` are `immutable`. Every other
field is `live`. A new version of a Secret counts as a change of the field
that names it.

### Fields of every managed service

`management` exists on `Proxy`, `DNSServer`, `NTPServer` and `Registry`. The
other fields apply to an `ArtifactServer` and to a managed `Proxy`,
`DNSServer`, `NTPServer` and `Registry`, and are forbidden when `external`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.management` | string | yes, where it exists | | immutable | `managed` or `external`. `ArtifactServer` is always managed; `LoadBalancer`, `OIDCProvider` and `LDAPServer` are always external; these four have no such field. |
| `spec.machineRef` | string | managed | | immutable | The Machine that runs the service. See SERVICES-3. |
| `spec.image` | string | no | build default | live | Image reference, a tag or a digest. |
| `spec.bindAddress` | string | no | derived | live | IP address to bind. See SERVICES-6. |
| `spec.endpoints[].name` | string | yes | | live | Name of the endpoint, unique in the object. An `ArtifactServer` needs at least one. |
| `spec.endpoints[].addressRef` | string | yes | | live | Name of an address that the Machine declares. |

### Proxy

A managed Proxy serves egress for the client set. An external Proxy declares
an existing proxy.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.port` | integer | no | `3128` | live | Port, 1 to 65535. Managed only. |
| `spec.allowedDestinations[]` | string list | no | all remote | live | A name, a `.domain` suffix (the domain and every name below it) or an IP address, each with an optional `:port`. Without a port: 80 and 443. Managed only. |
| `spec.connection.httpProxy` | string | external | | live | URL of the proxy for HTTP: scheme, host and port; no user, path, query or fragment. |
| `spec.connection.httpsProxy` | string | external | | live | The same, for HTTPS. At least one of the two is required. |
| `spec.connection.credentialsRef` | string | no | | live | `usernamePassword` Secret that the proxy asks for. External only. |
| `spec.connection.trustBundleRef` | string | no | system trust | live | `caBundle` Secret that verifies the proxy. External only. |
| `spec.connection.tlsVerification` | string | no | `verified` | live | `verified` or `unverified`. External only. `unverified` is a `trust` effect (SERVICES-48). |

### DNSServer

A managed DNSServer listens on port 53. An external one is a resolver that
exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.address` | string | external | | live | IP address of the resolver. The port is 53. |
| `spec.forwarders[]` | string list | no | none | live | IP addresses of resolvers for queries outside every forward zone. Managed only. |
| `spec.forwardZones[].domain` | string | yes | | live | Lower-case DNS suffix, no wildcard, no trailing dot, unique. Managed only. |
| `spec.forwardZones[].forwarders[]` | string list | yes | | live | IP addresses that answer this zone. At least one. |

### NTPServer

A managed NTPServer listens on UDP port 123. An external one is a time server
that exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.address` | string | external | | live | IP address or DNS name of the time server. The port is 123. |
| `spec.upstreamSources[]` | string list | no | none | live | IP addresses or DNS names that a managed NTPServer follows. Managed only. |

### ArtifactServer

A managed file server over HTTPS that consumers publish into.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.tls.secretRef` | string | yes | | live | `tlsCertificate` Secret that the server presents. |
| `spec.tls.minVersion` | string | no | `TLSv1.2` | live | `TLSv1.2` or `TLSv1.3`. |
| `spec.port` | integer | no | `8443` | live | Port, 1 to 65535. |

### Registry

A managed Registry stores pushed images until `destroy`. Consumers reach it at
`https://<endpoint address>:<port>`. An external Registry is one that exists.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.port` | integer | no | `5000` | live | Port, 1 to 65535. Managed only. |
| `spec.tls.secretRef` | string | managed | | live | `tlsCertificate` Secret that the Registry presents. Managed only. |
| `spec.tls.minVersion` | string | no | `TLSv1.2` | live | `TLSv1.2` or `TLSv1.3`. Managed only. |
| `spec.credentialsRef` | string | managed | | live | Managed: `usernamePassword` Secret of the push and pull login. External: `usernamePassword` or `dockerConfigJson`, optional. |
| `spec.trustBundleRef` | string | no | system trust | live | `caBundle` Secret that consumers use to verify the Registry. |
| `spec.url` | string | external | | live | Location of the Registry, without credentials. |
| `spec.tlsVerification` | string | no | `verified` | live | `verified` or `unverified`. External only. `unverified` is a `trust` effect (SERVICES-48). |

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
| `spec.bindDN` | string | yes | | live | The DN that a consumer binds as. |
| `spec.bindPasswordRef` | string | yes | | live | `token` Secret whose part `token` is the password of `bindDN`. |
| `spec.users.baseDN` | string | yes | | live | Search base of the users. |
| `spec.users.nameAttribute` | string | yes | | live | Attribute that a sign-in name matches, for example `uid` or `sAMAccountName`. |
| `spec.users.filter` | string | no | none | live | Extra LDAP filter in balanced parentheses. It holds no `@USERNAME@` token. |
| `spec.activeDirectory.realm` | string | no | | live | Declares an Active Directory domain with this realm. |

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
  bindDN: "CN=svc ceph,OU=Service Accounts,DC=example,DC=test"
  bindPasswordRef: ceph-ldap-bind-password

  users:
    baseDN: "OU=People,DC=example,DC=test"
    nameAttribute: sAMAccountName
    filter: "(memberOf=CN=ceph-object-users,OU=Groups,DC=example,DC=test)"

  activeDirectory:
    realm: EXAMPLE.TEST
```
