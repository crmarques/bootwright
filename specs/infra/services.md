# Infrastructure services

- **Area:** `services` (rules `SERVICES-n`, codes `services.*`)
- **Owns:** Service kinds, managed or external, their placement, ports and
  readiness, client routing with `EgressProfile`, artifacts and image mirrors
- **Related:** [interfaces](../core/interfaces.md), [machines](machines.md),
  [networks](networks.md), [secrets](../trust/secrets.md),
  [trust](../trust/trust.md)

## Model

A service object is first the description of a component that its consumers
use. A **managed** service names an `extension`, and Bootwright runs it with
that product. An **external** one has `managed: false`: others run it, and the
object holds its address, login and trust ([objects](../api/objects.md)).

| Kind | Forms | Serves | Default port | It answers when |
| --- | --- | --- | --- | --- |
| `Proxy` | managed, external | HTTP and HTTPS egress of Machines, installers and clusters | TCP 3128 | It returns an HTTP status line. |
| `DNSServer` | managed, external | Names of Machines and clusters | UDP and TCP 53, fixed | It answers each of its records over UDP and TCP. |
| `NTPServer` | managed, external | Time | UDP 123, fixed | It returns a time reply. This does not prove that it is synchronized. |
| `ArtifactServer` | managed, external | Files over HTTPS: install media, private files, mirrored files | TCP 8443 | It answers over HTTPS. |
| `Registry` | managed, external | Container images, also as a mirror | TCP 5000 | It answers an authenticated `GET /v2/`. |
| `LoadBalancer` | managed, external | The address in front of cluster endpoints | TCP, each declared port | It accepts a connection on each port, and its configuration forwards to the declared targets. |
| `OIDCProvider` | external | Sign-in with tokens | | |
| `LDAPServer` | external | Sign-in with a directory, Active Directory included | | |

Another product for a service is another value of `extension`. The consumers of
the service do not change, and the fields outside of `config` stay the same.

An `EgressProfile` joins a Proxy with the destinations that clients reach
directly. An **image source** joins a consumer with a canonical `Registry`
and, through `mirrors`, with registries that hold copies.

A consumer names the object, and for a managed service also an endpoint. It
reaches a managed service at the address of that endpoint, for example
`https://<endpoint address>:<port>`.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Each part of a managed service: container, unit, directory, firewall opening | The owner mark on that part, and the recorded native id where it has one | A positive answer that no part of that name exists. |
| An installed package | Never a part of a service (SERVICES-4) | It says nothing about the service. |
| An external service | Never owned | Bootwright does not observe it. |

SAFETY-1 and SAFETY-2 hold for every row. A Machine that does not answer gives
`unknown`, never `absent`.

## Rules

The core checks at admission what native fields alone decide: SERVICES-3,
SERVICES-6, SERVICES-7, SERVICES-26, SERVICES-44 and SERVICES-58. What only
the Machine shows, such as a bind address, the implementation finds and ends
with `refused` and the code of the rule.

### Forms and placement

- **SERVICES-57** A `Proxy`, `DNSServer`, `NTPServer`, `ArtifactServer` or
  `Registry` MUST declare either an `extension` and where it runs, or `managed:
  false` and its address (OBJECTS-35). Defaults may fill only safe fields of the
  declared form (ENVIRONMENT-22). An inherited form, placement, source or trust
  exception is refused. A change of the form or of the Machines is `immutable`.
- **SERVICES-2** Bootwright MUST plan no step for an external service and never
  look for an owner of it. The operation that uses the service proves its
  connection, certificate and login when it connects.
- **SERVICES-3** A managed service MAY run on the controller, on a Machine that
  Bootwright installs, or on a `provided` one that it reaches with root rights.
  On a `provided` Machine Bootwright MUST take the claim of
  [SAFETY-58](../lifecycle/safety.md) first, and the plan MUST name the packages
  and the parts that the service adds there. It MUST refuse
  (`services.host-not-supported`) a Machine with `clusterInstalled`, one without
  a login that can become root, and one whose system the implementation does
  not support.
- **SERVICES-4** When a program that the implementation needs is missing on
  the Machine, Bootwright MUST install it with the package manager of the
  Machine, only during the approved apply of the service, also on the
  controller. It verifies the program before it claims or starts the service.
  A removal leaves installed packages in place.
- **SERVICES-5** On the Machine, Bootwright MUST download the content of a
  managed service through the `EgressProfile` of that Machine: the one of the
  controller, else the one of its `MachineOS`. The download follows TRUST-1
  and [TRUST-31](../trust/trust.md).

A Machine that others provide stays in the hands of its owner: Bootwright adds
the parts of the service and changes nothing else (DEC-79). A cluster member
belongs to its cluster.

### Addresses and ports

- **SERVICES-1** The declared bind address and port of a managed service MUST
  be the real sockets on its Machine.
- **SERVICES-58** Bootwright MUST resolve each endpoint by its stable name and
  its `addressRef` on the selected Machine. Names are unique, and a name that
  resolves to nothing fails before any change. Without endpoints, a specific
  bind address is required. It is used for readiness, and the output
  `endpoints` names it `default`. An `ArtifactServer` always needs at least one
  named endpoint.
- **SERVICES-6** Without `bindAddress`, Bootwright MUST require at least one
  endpoint. It binds the shared address if all endpoints name one, `::` for
  several IPv6 addresses, and `0.0.0.0` otherwise.
- **SERVICES-7** If `bindAddress` is a wildcard (`0.0.0.0` or `::`) and no
  endpoint is declared, or if it is not a wildcard and an endpoint names
  another address, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-8** If another process holds the port on the bind address,
  Bootwright MUST block the service with `safety.foreign` before any effect on
  it. A service of another context counts as another process.
- **SERVICES-9** If the bind address is not an address of the Machine,
  Bootwright MUST block the service with `services.bind-address-unassigned`
  before any effect on it.

### Firewall

- **SERVICES-10** While the firewall of the Machine runs, Bootwright MUST open
  the ports of a managed service through one opening that it owns, now and
  after a restart, only where an endpoint address is reached. It MUST read the
  opening back before it records the service with its ports, and MUST NOT open
  another port or change another rule. On a `provided` Machine the ports of a
  declared service are part of that declaration (DEC-79).
- **SERVICES-11** While the firewall of the Machine does not run, Bootwright
  MUST give the note `services.firewall-inactive` and MUST NOT start it.

A loopback endpoint needs no opening. When the firewall starts later, the
next `apply` opens the ports.

### Ownership, readiness and removal

- **SERVICES-12** Bootwright MUST put the owner mark on every part of a
  managed service, the firewall opening included.
- **SERVICES-13** If one part of a managed service exists without its
  ownership proof, Bootwright MUST report the whole service as `foreign`
  (`safety.foreign`).
- **SERVICES-71** `observe` of a managed service MUST answer with the first
  row that holds.

  | It finds | Answer |
  | --- | --- |
  | The Machine gives no answer, or not on every question below. | `unknown` |
  | A part without its ownership proof, or another process on the port. | `foreign` |
  | No part of the service. | `absent` |
  | A part is missing, stopped or differs from the request. The firewall opening counts only while the firewall runs. | `partial` |
  | Every part runs as requested, but an address gives no answer. | `unknown` |
  | Every address answers. | `present` |

- **SERVICES-14** Bootwright MUST NOT record a managed service as `done`
  before it answers on every address that it serves, seen from the client
  side.
- **SERVICES-15** If a served address gives no answer within the time of the
  step, Bootwright MUST record the service as `unknown`.
- **SERVICES-16** When a file that a managed service runs from has changed,
  Bootwright MUST restart the service.
- **SERVICES-17** When `destroy` removes a managed service, Bootwright MUST
  remove only the parts of that service, and MUST NOT follow a link. It closes
  the firewall opening everywhere before it deletes it, also while the
  firewall does not run. Once a removal began, a retry verifies the same
  creator, claim and remaining parts. The service need not answer any more.
- **SERVICES-18** Bootwright MUST read a managed service as `absent` only when
  all its parts are absent by positive proof.

### Load balancers

- **SERVICES-72** A `LoadBalancer` MUST declare the addresses that clients
  dial, in both forms. A managed one also declares its `frontends`: each with
  a name, a port, what is behind it and the port there. Behind it are
  `machines` of the declaration, or plain `addresses` of servers that
  Bootwright does not know, or both. Bootwright never fills them in from the
  clusters that use the address.
- **SERVICES-73** The step of a managed `LoadBalancer` MUST need only the
  declared addresses behind it, never the installation of a Machine there. So
  it can stand before the cluster that it serves. A cluster that selects it
  waits for it (SERVICES-45). `observe` reads the configuration back to prove
  where it forwards. A target that does not answer is no failure and never
  `partial` or `unknown`.
- **SERVICES-75** A managed `LoadBalancer` MAY name several Machines in
  `machineRefs`. They serve the same addresses, so that one Machine can fail.
  Then SERVICES-9 does not hold: the spec of the extension says which Machine
  holds the addresses, and when they move. An extension that cannot do this
  refuses it (INTERFACES-15). The rules about the Machine of a service hold for
  each of them. The list is `live`. The parts on a Machine that left it are
  removed, also on one that only a cut attempt used. When that one does not
  answer, the object is blocked until the operator runs `forget` for that
  Machine, which gives up its parts too.
- **SERVICES-74** A managed `LoadBalancer` or `Network` of a product that
  needs no Machine, such as an appliance, has no `machineRefs`. Its `config`
  names the endpoint and the login of the product. For it, these rows MUST
  replace the rules about the Machine:

  | Question | Answer |
  | --- | --- |
  | Where does it run? | Bootwright installs and claims nothing (SERVICES-3 and SERVICES-4 do not apply). |
  | What does Bootwright own? | Each object that it makes in the product, by its owner mark, or where it can hold none by the recorded native id. Never the product itself. |
  | Who else uses it? | Two contexts can share it. Neither touches an object of the other (SAFETY-2). |
  | What does `observe` ask? | The product, with the rows of SERVICES-71. No answer of its API is `unknown`. |
  | What does a removal leave? | Everything that Bootwright did not make there. |

A cluster names the ports that it needs in the spec of its extension. The
check before its first member starts (CLUSTERS-5) finds a frontend that is
missing.

### Selection by consumers

- **SERVICES-43** Bootwright MUST NOT choose a service for a consumer by its
  name, by its order or because it is the only one.
- **SERVICES-44** If a consumer selects a managed service with several
  endpoints and names no `endpointRef`, or names an `endpointRef` on an
  external service, Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-45** When an object selects a managed service, Bootwright MUST
  plan the service before the steps of that object.

A Machine that waits for a service on itself is a cycle (`plan.cycle`). An
external service gives no order.

### Client routing

- **SERVICES-60** An `EgressProfile` MUST select a Proxy and one unambiguous
  endpoint. Each `noProxy` entry is one distinct host, domain suffix, wildcard
  domain (`*.example.test`, the same as the suffix `.example.test`), CIDR or a
  lone `*`. An entry with a port, or a wildcard anywhere else, is refused.
- **SERVICES-61** A consumer MUST select one complete profile by reference. An
  explicit null stops inheritance and selects direct access. A change of a
  profile follows the change class of each consumer.
- **SERVICES-46** If the Proxy that a consumer selects does not answer,
  Bootwright MUST NOT fall back to direct access.
- **SERVICES-63** A client of an `OIDCProvider` or `LDAPServer` MUST own its
  bind credentials, filters and client registration. The shared object
  supplies the identity and trust of the server.
- **SERVICES-59** Before it trusts a token, the consumer MUST verify that the
  issuer is exactly the `issuerURL`, in addition to TLS. The consumer's own
  readiness step makes the network checks.
- **SERVICES-47** If an `LDAPServer` declares a URL that does not start with
  `ldaps://`, Bootwright MUST refuse the input with `input.invalid`.

### Proxy

- **SERVICES-19** A managed Proxy and a managed NTPServer MUST serve only the
  client set: loopback, the CIDR of each declared Network that a declared
  Machine uses, and each declared Machine address.
- **SERVICES-20** A managed Proxy MUST refuse every request to a loopback,
  unspecified or link-local address and to its own management interface,
  whatever `allowedDestinations` says.
- **SERVICES-21** Where `allowedDestinations` is declared, a managed Proxy
  MUST admit only those destinations and the endpoints of every managed
  Registry and ArtifactServer.
- **SERVICES-22** Where `allowedDestinations` is absent, a managed Proxy MUST
  admit every remote destination that SERVICES-20 does not refuse.
- **SERVICES-23** A managed Proxy MUST have no client authentication and no
  cache.

### DNS

- **SERVICES-24** A managed DNSServer MUST have a record for the name of each
  declared Machine, and for each name that a declared cluster or one of its
  objects gives to an endpoint with a known address, wildcard names included.
  A name with several addresses gets all of them.
- **SERVICES-25** A managed DNSServer MUST itself answer the zone of each
  Kubernetes cluster that Bootwright builds (`<cluster>.` below the clusters
  domain of the environment), and MUST NOT forward a query in that zone.
- **SERVICES-26** If a `forwardZones` domain is equal to or below such a zone,
  Bootwright MUST refuse the input with `input.invalid`.
- **SERVICES-27** A managed DNSServer MUST send a query inside a
  `forwardZones` domain only to the forwarders of that zone, and any other
  query only to `forwarders`.
- **SERVICES-28** Where `forwarders` is absent, a managed DNSServer MUST
  neither forward nor resolve a query outside the forward zones.
- **SERVICES-29** Bootwright MUST NOT change the resolver of the Machine that
  runs a managed DNSServer.

A managed DNSServer answers every client that reaches its address. The
network decides who can.

### Time

- **SERVICES-30** A managed NTPServer MUST NOT change the clock of its Machine.
- **SERVICES-31** A managed NTPServer MUST answer from the clock of its Machine
  at local stratum 10 while no upstream source is synchronized.

### Artifact delivery

- **SERVICES-36** A managed ArtifactServer MUST serve over HTTPS only.
- **SERVICES-37** A step that publishes into an ArtifactServer MUST write only
  below the path of its own consumer and object.
- **SERVICES-38** Before an ArtifactServer is removed, Bootwright MUST remove
  the path of each consumer that published into it.
- **SERVICES-39** Bootwright MUST publish private content below a path that
  holds a random token of at least 32 bytes, made for each attempt. The core
  makes that path before it builds the medium, so that the medium can name it.
- **SERVICES-40** When the work that needed private content ends, Bootwright
  MUST remove that content.
- **SERVICES-64** Private content MUST include the [installer's private
  files](os.md#private-content-and-media), every boot medium that a cluster's
  `prepare` gives, every medium of a RAM-only system (MACHINES-48) and every
  medium that names a private path. Where such a medium is published, it goes
  below the same random path as the content that it names, and is removed with
  it.
- **SERVICES-41** Before a publication counts as done, Bootwright MUST fetch
  its first byte through the real port with verified TLS.
- **SERVICES-56** Where an object names a managed ArtifactServer as its source
  of files, Bootwright MUST copy the files that the declared clusters need
  into the server before a consumer reads them.
- **SERVICES-70** An external ArtifactServer is for reading only. If a step
  must publish into it, private content included, Bootwright MUST refuse the
  input with `input.invalid` and name a managed one as the way out.

Private content is fetched only over verified TLS. The one exception is a
`BareMetalHost` that declares the [media exception](machines.md): its hardware
controller then fetches every medium without verifying the server (DEC-145).
SERVICES-39 and SERVICES-40 still apply.

### Registry

- **SERVICES-32** A managed Registry MUST serve over HTTPS only.
- **SERVICES-33** A managed Registry MUST require authentication, with the
  login of the Secret of `pullCredentialsRef`. That login can only read, and it
  reads every image. `credentialsRef` is only for the fill (SERVICES-65).
- **SERVICES-34** Before the readiness check sends the login, Bootwright MUST
  verify that the Registry presents the declared certificate.
- **SERVICES-42** If the certificate Secret of a managed Registry or
  ArtifactServer has a key that does not match, is expired, is a CA
  certificate, or does not cover an endpoint address, Bootwright MUST block
  the service with `secrets.value-unfit`.
- **SERVICES-35** When `destroy` removes a managed Registry, Bootwright MUST
  list a `data-loss` effect that names the Registry and its Machine.

A Registry that was built again starts empty. The next fill completes it.

### Image sources and mirrors

- **SERVICES-69** For an image source without a mirror, the consumer MUST pull
  from the canonical Registry, with the login and trust of that Registry only,
  through its own `EgressProfile`. Bootwright MUST NOT write a mirror entry or
  policy for that source, fill or read a mirror for it, or require a mirror
  tool.
- **SERVICES-62** A consumer of a Registry MUST use only pull access. A mirror
  route keeps the approved origin and digest. With `NeverContactSource`, at
  least one mirror is required, and content that no mirror covers is refused
  before the install.
- **SERVICES-50** Where a cluster routes the images that its implementation
  copies (`mirror`) to a managed Registry, Bootwright MUST copy them into it
  before the cluster starts to need them, with their signatures where the
  documented copy of the vendor keeps them. The Registry then needs the feature
  `fill` (INTERFACES-2). No other route makes Bootwright copy an image: those of
  an add-on or of an operator are copied by the operator of the platform.
- **SERVICES-51** Bootwright MUST copy only the images that the plan of a
  declared consumer needs, for the releases that
  [release planning](../gitops/versions.md) selects. It never infers a release
  from history.
- **SERVICES-52** When the Registry already serves a release, Bootwright MUST
  change nothing for that release.
- **SERVICES-55** Bootwright MUST decide what to copy from what the Registry
  holds now, never from the record of an earlier fill.
- **SERVICES-53** Bootwright MUST give the logins of the origin and of the
  Registry to the copy tool as [SECRETS-3](../trust/secrets.md) states.
- **SERVICES-54** If the origin cannot be read, Bootwright MUST fail the fill
  with `apply.step-failed` and the reason from the message of the copy tool,
  with no login in it.
- **SERVICES-65** Bootwright MUST write into a managed Registry only with the
  Secret of `credentialsRef`, and only while a fill runs. No other login can
  write at any time. Outside of a fill the Registry accepts no write from
  anyone, where its product can be closed. The spec of its extension says
  whether it can, and whether readers can go on during a fill. Whether the fill
  succeeds, fails or is interrupted, Bootwright MUST restore the read-only
  configuration of such a product. A Registry that an interrupted fill left
  open observes as `partial`, and `apply` restores it.
- **SERVICES-66** Before a consumer depends on a mirror, Bootwright MUST read
  through the Registry, with the pull login and verified TLS, the manifest of
  each image that the consumer needs. It accepts the mirror only if each is
  present at the digest that its release names, and the release at the digest
  that release planning pins, when it pins one. The success of the copy tool
  proves nothing.
- **SERVICES-67** Bootwright MUST derive the destination of the copy from the
  declared route and read the sources that the copy tool reports. If a
  declared route is not among them, Bootwright MUST refuse the install with
  `services.mirror-uncovered` before it starts.

Where readers cannot go on during a fill, it interrupts running clusters that
pull from the same Registry, and the plan says so. The copy keeps every check
of the tool on, and writes nothing to Git.

### Sensitive effects

- **SERVICES-48** Where an external Proxy or Registry declares
  its TLS `verification` as `unverified`, Bootwright MUST list the
  exception as a `trust` effect.
- **SERVICES-49** When a Registry or an ArtifactServer becomes a declared
  source of content for the first time, Bootwright MUST list it as a `trust`
  effect.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `services.host-not-supported` | blocked | SERVICES-3 | Read the reason in the message. Give the Machine a login that can become root, place the service on another Machine, or let others run it and declare it with `managed: false`. |
| `services.bind-address-unassigned` | blocked | SERVICES-9 | Give the address to the Machine or change `bindAddress`, then run `apply` again. |
| `services.firewall-inactive` | note | SERVICES-11 | None. Bootwright does not start the firewall. |
| `services.mirror-incomplete` | blocked | SERVICES-66 | The Registry lacks a needed image. Run `apply` again to copy it, or check the origin and the writer Secret. |
| `services.mirror-digest-mismatch` | blocked | SERVICES-66 | The Registry serves another release digest than the pinned one. Remove the stray release from the Registry or correct the pin. |
| `services.mirror-uncovered` | refused | SERVICES-67 | Declare a route that matches the location of the copy, or copy the missing repository. |

## Kinds

Except `managed`, `extension` and `machineRef`, every field is `live`. A new
version of a Secret counts as a change of the field that names it.

- [Proxy](../../apis/core/Proxy.yaml),
  [EgressProfile](../../apis/core/EgressProfile.yaml)
- [DNSServer](../../apis/core/DNSServer.yaml)
- [NTPServer](../../apis/core/NTPServer.yaml)
- [ArtifactServer](../../apis/core/ArtifactServer.yaml)
- [Registry](../../apis/core/Registry.yaml)
- [LoadBalancer](../../apis/core/LoadBalancer.yaml)
- [OIDCProvider](../../apis/core/OIDCProvider.yaml)
- [LDAPServer](../../apis/core/LDAPServer.yaml)
