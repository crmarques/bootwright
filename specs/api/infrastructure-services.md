# Infrastructure services

`Proxy`, `DNSServer`, `NTPServer`, `ArtifactServer`, `Registry`,
`LoadBalancer`, `OIDCProvider`, and `LDAPServer` each declare one shared service. Consumers refer directly to
its `metadata.name`; there is no Environment catalog or intermediate component
identity. [Kind defaults](environment.md#kind-defaults) apply before service
defaults and reference validation. [The compiler boundary](../api.md#compiler-boundary)
applies throughout: admission performs no connection, readiness check or effect.

Every service kind names its objects under the [one name rule](../api.md#object-names).

## Kinds

| Kind | Declares |
| --- | --- |
| `Proxy` | One HTTP(S) proxy service its consumers select, managed or external. |
| `DNSServer` | One DNS service its consumers select, managed or external. |
| `NTPServer` | One time service its consumers select, managed or external. |
| `ArtifactServer` | One artifact server that publishes installer media and package trees; Bootwright manages it. |
| `Registry` | One container image registry its consumers mirror from, managed or external. |
| `LoadBalancer` | One load balancer in front of cluster endpoints, managed or external. |
| `OIDCProvider` | One external OpenID Connect identity provider its consumers trust. |
| `LDAPServer` | One external LDAP directory service, Microsoft Active Directory included, its consumers authenticate users against. |

## Management and placement

Every service has a flat `spec` with required `management: managed|external`.
There is no service arm, `type`, `componentRef`, `default` flag, or separate
managed/external wrapper. A managed declaration supplies deployment intent;
an external declaration supplies access facts and never grants Bootwright
ownership of the external service.

| Field | Type | Applies to | Rule |
| --- | --- | --- | --- |
| `spec.management` | string | All services | Required `managed` or `external`. |
| `spec.machineRef` | string | Managed services | Required global `Machine` placement reference; forbidden for external. |
| `spec.implementation` | string | Managed Proxy, DNSServer, NTPServer, Registry, LoadBalancer | Required implementation listed below; forbidden for external and ArtifactServer. With the kind it selects the lifecycle definition that realizes the service. |
| `spec.image` | object | Managed container services | Optional image pins, forbidden for external. |
| `spec.image.local` | string | With `image` | Digest-pinned image reference, used first when set. |
| `spec.image.public` | string | With `image` | Digest-pinned image reference, used when `local` is absent. |

A managed service plans one lifecycle block, `artifact-server-<name>`,
`proxy-<name>`, `dns-<name>`, `ntp-<name>` or `registry-<name>`, whose identity
[hashes a tail that overflows](../state-reconciliation.md#durable-identities-and-private-paths)
63 bytes; an external service plans no block.

An image block sets at least one reference. For every managed kind the image
is `local`, else `public`, else the executable's compiled default. Each
reference is pinned by content digest, `<repository>@sha256:<64 hex>`, whose
digest normalizes to lowercase, because planning resolves no tag; validate
refuses a tag at that reference, in kind defaults too. The selected image belongs to this service; fleet defaults
can supply it through the corresponding kind entry.
Image declarations neither select an executable adapter nor claim anything
about the image's release.

Every managed service runs as a container, so its placement Machine is a
container-runtime host by that placement, with no role declared on the Machine
([hardware and substrate](machines.md#hardware-and-substrate)). That Machine also has effective
`os.provided: {}`, or Bootwright installs it through
`os.install`, because a managed service runs only where the
operating system is ready or after its installation; validate refuses any
other placement, such as a cluster node, at `spec.machineRef`.
An external service forbids managed placement, implementation, image and
listener configuration. Managed-only intrinsic defaults do not materialize on
external declarations. An explicit management choice suppresses incompatible
inherited fields under the ordinary
[variant-default rules](environment.md#kind-defaults).

Effective service fields emit in this order, omitting inapplicable fields:

| Kinds | Field order |
| --- | --- |
| Proxy | `management`, `machineRef`, `image`, `implementation`, `bindAddress`, `port`, `endpoints`, `connection`, `allowedDestinations`. |
| DNSServer | `management`, `machineRef`, `image`, `implementation`, `bindAddress`, `port`, `endpoints`, `address`, `additionalIngressHosts`, `forwarders`, `forwardZones`. |
| NTPServer | `management`, `machineRef`, `image`, `implementation`, `bindAddress`, `port`, `endpoints`, `address`, `upstreamSources`. |
| ArtifactServer | `management`, `machineRef`, `image`, `bindAddress`, `retention`, `tls`, `listeners`, `endpoints`. |
| Registry | `management`, `machineRef`, `image`, `implementation`, `bindAddress`, `port`, `endpoints`, `tls`, `url`, `credentialsRef`, `trustBundleRef`, `tlsVerification`. |
| LoadBalancer | `management`, `machineRef`, `image`, `implementation`, `bindAddresses`. |
| OIDCProvider | `management`, `issuerURL`, `trustBundleRef`. |
| LDAPServer | `management`, `urls`, `trustBundleRef`, `bindDN`, `bindPasswordRef`, `users`, `activeDirectory`. |

## Proxy, DNS, NTP and registry deployment

The four managed kinds use these deployment defaults:

| Kind | Required implementation | `bindAddress` default | `port` default |
| --- | --- | --- | --- |
| `Proxy` | `squid` | derived | `3128` |
| `DNSServer` | `dnsmasq` | derived | `53` |
| `NTPServer` | `chrony` | derived | `123` |
| `Registry` | `distribution` | derived | `5000` |

An omitted `bindAddress` of a managed service, `ArtifactServer` included, is
derived: when every endpoint names one IP address on the placement Machine, the
service binds that address; several IPv6-only addresses derive `::`; no
endpoints, DNS names or other address sets derive `0.0.0.0`.
DNS names require no lookup. A wildcard reservation collides with any other
listener on that port, such as another resolver on the host; the apply then
refuses before starting the service and names the socket under
[host reservations](../infrastructure-services.md#host-reservations). An
authored `bindAddress` overrides the derivation and keeps the endpoint
comparison below.

`bindAddress` is an IP literal. A port is in `1..65535`; DNSServer permits
only `53` and NTPServer only `123`, because their consumers configure a
resolver or a time server by address alone. Each optional `endpoints[]` record
has required unique `name` and required `addressRef` resolving to
`Machine.spec.network.addresses[].name` on the placement Machine. Consumers
select one named endpoint. Endpoint addresses are derived values, not another
authored copy of Machine addresses.

A DNSServer endpoint names an IP address on its Machine, because a resolver is
configured by address. When `bindAddress` is not a wildcard (`0.0.0.0` or
`::`), every endpoint whose address is an IP equals it, because nothing answers
on another address; a DNS-name endpoint is not compared, since admission
performs no lookup. Every IP endpoint must match a wildcard's family: IPv4
(including mapped IPv6 literals) for `0.0.0.0`, IPv6 for `::`. Mixed families
refuse at the endpoint field.

A managed Proxy, DNSServer, NTPServer or Registry bound to a wildcard declares
at least one endpoint, because readiness probes the service through its
endpoint addresses; none refuses `api.invariant` at `$.spec.endpoints`
(`validateWildcardProbes`, held by
`TestAWildcardBindWithoutAnEndpointRefusesAtTheEndpointsField`). It
declares at most 61 distinct endpoint addresses, its
[host reservation's](../infrastructure-services.md#host-reservations) bound.
An ArtifactServer states its own rule in the `endpoints` row of the
[ArtifactServer](#artifactserver) table.

Managed Proxy additionally accepts optional `allowedDestinations[]`, a
non-empty set of the destinations it admits; absent, it admits every remote
destination, as [managed network services](../infrastructure-services.md#managed-network-services)
states. Each entry is a host name, such as `registry.redhat.io`; a `.domain`
suffix, such as `.redhat.com`, which admits that domain and every name beneath
it, as squid's `dstdomain` reads it; or an IP address, which admits only a
request that names that address, never a name that resolves to it. Each optionally ends in `:<port>`, `1..65535` without a
leading zero, with an IPv6 address bracketed before one; an entry without a
port admits ports 80 and 443, one with a port admits that port alone. Names are
lowercase, with no trailing dot and no `*`; a CIDR block, a URL and a path are
outside the grammar. Validate refuses another entry at
`allowedDestinations[<i>]` with the `proxy-destination` grammar's diagnostic,
an entry naming a loopback, unspecified or link-local address, which the proxy
refuses before it reads any entry, and the field on an external Proxy.

Managed DNSServer additionally accepts optional `additionalIngressHosts[]`,
`forwarders[]` and `forwardZones[]`. General forwarders are IP resolver
addresses. Each forwarding zone is a closed `{domain, forwarders}` record:
`domain` is a lowercase DNS suffix without a wildcard or trailing dot, and
`forwarders` is a non-empty set of resolver IP addresses using port 53.
There are at most 16 zones with distinct domains and 16 addresses per zone.
Addresses normalize to canonical IP text. A target equal to the service's
explicit listener refuses. Omitting the zones or authoring `[]` adds none;
there is no implicit upstream or change to a client's operating-system DNS.

The [managed DNS implementation](../infrastructure-services.md#managed-network-services)
realizes the suffix routes. A zone selects its domain and subdomains on label
boundaries; a more specific zone wins over a broader one. Its queries use
only that zone's forwarders, without falling back to general forwarders if
those targets are unavailable. Forwarding does not require the target to be
ready while the service is installed, so an explicit route can precede a
resolver provisioned by another context. Operators must avoid forwarding
cycles across those contexts. A forwarding zone equal to or beneath a selected
container cluster's `<cluster>.<container-cluster-domain>` suffix refuses at
its `domain`; the [realization](../infrastructure-services.md#managed-network-services)
owns that suffix locally, derived from the graph with no authored field
(`TestDNSLocalZonesRefuseForwardingBackOut`). Broader forwarding zones remain
valid.
Managed NTPServer
accepts optional `upstreamSources[]` containing IP or DNS NTP sources. With
none declared or none reachable it answers from its host's clock at a fixed
local stratum, so its [readiness](../infrastructure-services.md#managed-network-services)
proves that it answers, not that it is synchronized with an upstream source.

External forms have these exact connection fields:

| Kind | Fields | Rule |
| --- | --- | --- |
| `Proxy` | `connection.httpProxy`, `connection.httpsProxy`, `connection.auth.proxyAuthRef`, `connection.trustBundleRef`, `connection.tlsVerification` | `connection` sets at least one bare HTTP(S) proxy endpoint: at most 4096 ASCII bytes with a host and no userinfo, path, query or fragment; validate refuses another at that field, naming the field and never the value. Authentication names a `usernamePassword` Secret; trust names a `caBundle` or `trustBundle` Secret. `proxyAuthRef` names an access credential and `trustBundleRef` a trust anchor. |
| `DNSServer` | `address`, optional `additionalIngressHosts[]` | Required resolver IP, canonicalized in effective state. |
| `NTPServer` | `address` | Required IP or DNS hostname. |
| `Registry` | `url` | Required registry location without embedded credentials. |

Service IP literals normalize to canonical text in external DNS/NTP addresses,
managed bind addresses, load-balancer bind addresses, DNS forwarders and NTP
upstream sources. DNS names and list order remain unchanged.

Proxy bypass policy belongs to the consumer's proxy choice, never to
`Proxy.spec.connection`. Registry additionally accepts `credentialsRef` to a
`usernamePassword` or `dockerConfigJson` Secret and `trustBundleRef` to a
`caBundle` or `trustBundle` Secret in either management mode, an access credential and a trust
anchor of the consumers that reach the registry. Those fields are service facts; consumers do
not duplicate them. A managed Registry adds the fields of the
[managed registry](#managed-registry) below.

## Managed registry

A managed Registry runs [CNCF Distribution](https://distribution.github.io/distribution/)
on its placement Machine and serves HTTPS alone, to clients that authenticate,
from storage it keeps until destroy
([realization](../infrastructure-services.md#managed-registry)). Beside the
common deployment fields above it takes:

| Field | Type | Required | Default or rule |
| --- | --- | --- | --- |
| `tls` | object | yes | Forbidden for external. |
| `tls.secretRef` | string | yes | `tlsCertificate` Secret supplying certificate and key. A [generated](secrets.md#generated-source) Secret derives its names as that section states; an authored list names the address of every endpoint, or that endpoint refuses at `$.spec.endpoints[i]` naming the Secret and the address. Effect material: the registry serves it. |
| `tls.minVersion` | string | no | `TLSv1.2` by default, or `TLSv1.3`. |
| `credentialsRef` | string | yes | A `usernamePassword` Secret: every push and pull authenticates with it, and the controller derives the registry's password file from it. A `dockerConfigJson` Secret, which an external Registry accepts, refuses at `$.spec.credentialsRef`, because no password file can be derived from a registry document. Effect material: the password file is derived from it. |

A managed Registry without `tls` or `credentialsRef` refuses at that field,
`api.invariant`, with the remedy naming the Secret type it takes. No field
selects plain HTTP, an insecure registry, a pull-through cache or deletion.
`trustBundleRef` stays the trust anchor its consumers dial it with, normally
the authority that signed `tls.secretRef`.

Registry `tlsVerification` and Proxy `connection.tlsVerification` select
[client TLS trust](../secrets.md#client-tls-trust), defaulting to `full`.
Registry `tls` still
configures the serving certificate, independently of client verification.

## ArtifactServer

A managed ArtifactServer accepts these fields after `management`:

| Field | Type | Required | Default or rule |
| --- | --- | --- | --- |
| `machineRef` | string | yes | Global placement Machine. |
| `bindAddress` | string | no | IP literal; derived as the [deployment defaults](#proxy-dns-ntp-and-registry-deployment) state. |
| `retention` | string | no | `persistent`, the default and only value: published content is kept until destroy. |
| `tls` | object | conditional | Required when any effective listener uses HTTPS; forbidden for HTTP-only listeners. |
| `tls.secretRef` | string | with TLS | `tlsCertificate` Secret supplying certificate and key. A [generated](secrets.md#generated-source) Secret derives its names as that section states; an authored list names the address of every HTTPS endpoint, or that endpoint refuses at `$.spec.endpoints[i]` naming the Secret and the address. Effect material: the server serves it. |
| `tls.minVersion` | string | no | `TLSv1.2` by default, or `TLSv1.3`. |
| `listeners` | array | no | Non-empty; defaults to `[{name: https, protocol: https, port: 8443}]`. |
| `listeners[].name` | string | yes | Unique listener name. |
| `listeners[].protocol` | string | yes | `http` or `https`. |
| `listeners[].port` | integer | yes | Unique port in `1..65535`. |
| `endpoints` | array | no | Set keyed by required unique `name`. Under a wildcard `bindAddress`, every effective listener, the default one included, has an endpoint naming it; under any other, every endpoint whose address is an IP equals `bindAddress`. Its listeners and, under a wildcard `bindAddress`, the distinct endpoint addresses of each listener claim at most 62 sockets, its [host reservation's](../infrastructure-services.md#host-reservations) bound. |
| `endpoints[].listenerRef` | string | yes | Local listener name. |
| `endpoints[].addressRef` | string | yes | Address name on the placement Machine. |
| `image` | object | no | Managed image pins under the common rules above. |

An ArtifactServer kind-default fragment that contains `endpoints` must state
`management` even though other partial fragments may omit it. The external
URL and managed listener/address endpoint records are different shapes;
endpoint defaults are not inherited across an explicit management change.

An external ArtifactServer instead requires non-empty `endpoints[]` with
unique `name` and absolute HTTP(S) `url`. It forbids deployment, retention and
TLS-serving configuration, and `spec.management: external` is refused at
admission, `api.invariant` at `$.spec.management`, because every consumer
publishes into the server it selects.

An `artifactServerEndpoint` consumer has required scalar `serverRef` to an
ArtifactServer followed by required scalar `endpointRef` to one of its
endpoints. Neither is inferred from available services or endpoint count.
No consumer accepts an external ArtifactServer, because each publishes into the
server it selects; selecting one refuses at `serverRef`. A hosted package tree
selects HTTP or verified HTTPS under the install profile's
[bootstrap trust rule](../managed-os.md#https-package-sources); every server retains its content
as `persistent`. It must satisfy
those requirements after kind defaults have supplied any omitted fields.

## LoadBalancer

A managed LoadBalancer requires `implementation: haproxy`, `machineRef`, and
non-empty `bindAddresses[]`; `image` is optional. An external LoadBalancer
has `management: external` and the same required bind-address list, without
placement, implementation or image fields.

Each bind-address entry emits required IP `address` then optional `name`. Its
`name` is required
when more than one entry exists and is unique when supplied. A cluster
endpoint selects it through `source.loadBalancerRef` and optional
`source.bindAddressRef`. Omission of the local reference is valid only for a
single bind address. [Container endpoints](openshift-clusters.md#endpoints)
own address, topology and VIP constraints.

No capability realizes a managed LoadBalancer. It is admitted with an
[`api.unrealized`](../api.md#admitted-but-unrealized) warning, and refuses at
plan as an unclaimed managed service whose remedy names `management: external`
([unclaimed objects](../state-reconciliation.md#unrealizable-objects));
declare `management: external` to use one.

## OIDCProvider and LDAPServer

An `OIDCProvider` and an `LDAPServer` declare an identity service the operator
runs. Both are external: `spec.management: managed` is refused at admission,
`api.invariant` at `$.spec.management`, with the remedy `declare management:
external; Bootwright does not run an identity provider`. Each plans no block and
no readiness edge, and an unconsumed one is retained by
[Environment selection](environment.md#cluster-selection) like every other
service. A `CephSignOn`, a
[`CephObjectGateway`'s authentication](../ceph-resources.md#cephobjectgateway-authentication)
(its LDAP sign-in names an `LDAPServer`; its STS trust lists `OIDCProvider`
objects for the plan only and refuses one with `trustBundleRef`, because RGW
verifies an issuer against the image's system trust store alone) and an Active
Directory SMB cluster consume them (its
[`ldapServerRef`](../ceph-resources.md#cephsmbresource) names an `LDAPServer`
that declares `activeDirectory`, whose realm the cluster's omitted
`domain_settings.realm` takes; the join uses neither the bind credentials nor
the URLs); their consumers' pages own the effects, and
neither kind claims that a consumer exists or that the service answers.

| Field | Type | Required | Default or rule |
| --- | --- | --- | --- |
| `management` | string | yes | `external` is the only realized value. |
| `issuerURL` | string | OIDCProvider | The issuer's `https` URL, exactly the `iss` value its tokens carry: at most 2048 bytes, no userinfo, query, fragment or trailing slash. A value outside that form refuses at the field, naming the field and never the value. |
| `urls` | array | LDAPServer | Non-empty ordered set of `ldaps://host[:port]` URIs, host a DNS name or IP address, with no path, userinfo, query or fragment; a duplicate refuses. An `ldap://` entry refuses at its index with the remedy `use ldaps://`, because a bind password never travels in cleartext and no StartTLS option exists. |
| `trustBundleRef` | string | no | `caBundle` or `trustBundle` Secret: the only anchor a consumer verifies the service's TLS with; omitted, each consumer's system trust store. A trust anchor, the class of a [Registry's](#managed-registry) `trustBundleRef`; no `tlsVerification` exists, because verification is always `full`. |
| `bindDN` | string | LDAPServer | The DN a consumer binds as, such as `CN=svc ceph,OU=Service Accounts,DC=example,DC=com`: non-empty, at most 1024 bytes, spaces allowed, no control characters. It is a plain field, so it is frozen with its consumer's input and shown in plans; a bind password belongs in `bindPasswordRef`. |
| `bindPasswordRef` | string | LDAPServer | `opaque` or `token` Secret whose value part is the bind DN's password. An access credential at the directory, the class of a Registry's `credentialsRef`; a consumer that places it on a host holds it as effect material. A consumer checks the value when the apply binds it. |
| `users` | object | LDAPServer | Closed record locating the users. |
| `users.baseDN` | string | yes | The search base DN, non-empty, at most 1024 bytes, without control characters. |
| `users.nameAttribute` | string | yes | The attribute a sign-in name matches: letters, digits and hyphens, starting with a letter, such as `uid` for an LDAP directory and `sAMAccountName` or `cn` for Active Directory. |
| `users.filter` | string | no | An LDAP filter that further restricts users, for example by testing `memberOf` against a group DN: parenthesized with balanced parentheses, at most 1024 bytes, holding no `@USERNAME@` token, which a consumer's own search supplies. |
| `activeDirectory` | object | no | Presence block declaring the directory an Active Directory domain. |
| `activeDirectory.realm` | string | yes | The domain's DNS name, in any case. A consumer that joins the domain compares it without case. |

An OIDC provider carries no client credential, because each consumer registers
its own client. A consumer binds the trust anchor and the access credential above
under those classes; one that places either on a host states that in its own page.
The object gateway does, so both are effect material in its block.
Admission reads no Secret, resolves no name and contacts no service.

## Consumer selections

Service references always name the expected kind directly. Declaration order,
a service named `default`, and the presence of a sole service never select a
service. Kind defaults can supply explicit references. The effective consumer
retains its references rather than copying connection data, credentials or
trust from the selected object.

### Proxy choice

A proxy choice is an atomic closed record with exactly one of scalar
`proxyRef` to a Proxy or `direct: {}`. The proxy arm also permits optional
`endpointRef` and ordered unique `noProxy[]` strings. `direct` accepts neither
field. Empty objects, null, empty references and conflicting choices are invalid. Each `noProxy[]` entry is `*`, a host
name, a `.domain` or `*.domain` suffix, an IP address or a CIDR block, each
name or address optionally with `:port` and an IPv6 address bracketed before
one, in at most 1024 bytes. An IP or CIDR matches an IP literal without
DNS. A bare host matches itself and its subdomains. A leading dot or
wildcard dot matches subdomains. An optional port restricts the match to
that port, including the URL scheme's default. Both matchers, the planner's and
the collection's, compare parsed addresses, so `[2001:db8:0::1]:443` and
`2001:db8::1` name one host, and one table of rules and targets in the
collection's test goldens holds them to the same answers; a frozen request
carries each entry as authored. Validate refuses another at
`noProxy[<i>]` of
whichever consumer declares the choice: a Machine, a MachineInstallProfile or a
OpenShiftCluster installation.

An external Proxy forbids `endpointRef`. A managed Proxy requires an explicit
endpoint or exactly one declared endpoint, in which case normalization
materializes its name. Applicable consumers with no authored or inherited
choice normalize to `direct: {}`. No environment variable selects, overrides or
supplements a declared choice; the only route read from the invoking
environment is the
[context-free one](../controller.md#the-context-free-acquisition-route), which
no desired state can name.
A choice overrides the complete inherited choice, including bypass entries;
defaults never combine two proxy selections. Unavailable proxies never cause
fallback to direct access.

Machine egress, including the selected controller's, follows
[Machine.spec.proxy](machines.md#machine-proxy). Install-profile and
container-installation choices retain their own consumer scopes, and a
container choice does not mutate Machine policy.

### DNS and NTP selection lists

DNS and NTP consumers use ordered arrays of records containing required
scalar `serverRef` followed by optional scalar `endpointRef`. The consumer
field fixes the target kind to DNSServer or NTPServer. Pairs are unique;
order is retained. External services forbid `endpointRef`. Managed services
require an explicit endpoint or exactly one endpoint, whose name normalization
materializes. A consumer reaches a managed service at its selected endpoint's
address and an external one at its declared `address`. An omitted list requests its owning consumer's fallback; an
explicit empty list clears inherited selections. Empty NTP selections do not
request disabling time synchronization.

### Registry selection

A registry selection contains required scalar `registryRef` followed by
optional scalar `endpointRef`. External Registry selections forbid an
endpoint reference. Managed selections require an explicit endpoint or exactly
one declared endpoint, whose name normalization materializes. The cluster's
[registry policy](openshift-clusters.md#registry-policy) owns mirror use and
image-source mapping.

## Selection and bootstrap

Selected services remain desired roots even when unconsumed, and a
managed service retains its placement closure under
[Environment selection](environment.md#cluster-selection).
External services add no managed host or removal obligation. Managed service
placement on the controller is explicit and obeys the same capability and
endpoint rules as other hosts. Controller selection does not imply placement,
create a service, or install its runtime.

Reference resolution is not a readiness edge. An installation that selects a
managed DNSServer or NTPServer waits for it, and a container installation
waits for a managed Proxy too
([installation](../openshift-clusters.md#installation)), while an OS
installation's repositories use only an external Proxy that declares a URL
([managed OS](../managed-os.md#supported-shape)); one that selects an
external service uses its declared `address` or connection and gains no
readiness edge, because no block of this product realizes it. The runtime edges between a
service, its host and its consumers belong to
[infrastructure services](../infrastructure-services.md#selection-and-refusal)
and the [dependency DAG](../state-reconciliation.md#plan-and-execution), whose
[reference edges](../state-reconciliation.md#reference-edges) catalog lists
them.
Admission rejects a proven self-hosted artifact bootstrap cycle at the
consuming field when the service requires the very Machine OS installation it
serves. It does not equate every declaration-reference cycle with an executable
cycle or claim to prove live availability.
