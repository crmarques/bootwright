# Ceph dependencies from a subscription

A Ceph host takes its RHEL dependency packages from the source its Machine was
installed and last updated from. A profile that selects
[`subscription`](managed-os-subscription-source.md) lends the Satellite the
installer registered the host with. A profile whose package source selects
`hostedTree` and that [updates within its release](managed-os.md#update-within-release)
from a managed Entitlement declaring `spec.rhsm.satellite` lends that
Satellite too, because the update moved the host past the DVD's packages and a
solve against the DVD would be a downgrade. Either way BaseOS and AppStream
come from that host's own subscription repositories, and the IBM repository,
the decision, the solve, the signature verification and the package journal
are unchanged. A `hostedTree` profile that
[updates to its release](managed-os.md#to-release) or
[to the newest release of its major](managed-os.md#to-latest) never lends its
hosted DVD, which may hold an earlier minor, so any solve against it would be a
downgrade or would not match the installed release: it lends a managed Satellite it updates from, as above, and every
other shape refuses at plan. Any other `hostedTree` profile lends its hosted DVD as
[frozen release and trust](ceph.md#frozen-release-and-trust) states. Everything
this page does not state follows [frozen release and trust](ceph.md#frozen-release-and-trust).

## Selection and request

Each host's source follows its own Machine's install profile, so one cluster
may mix hosted-DVD and subscription hosts. Any other package source refuses
`ceph.package-source-unsupported` at plan, naming both sources as the remedy. A provided
host takes the source the bootstrap Machine's install profile selects. Under a subscription-sourced
bootstrap profile that is the profile's Satellite, reached through the
registration the host's operator made, because this executable registers no
provided host and unregisters none. Under a Satellite-updated `hostedTree`
profile a provided host keeps the bootstrap Machine's hosted DVD. A provided
Machine that declares a
[provided registration](managed-os.md#provided-registration) takes its own
Entitlement's Satellite under either bootstrap profile, after that
registration converged. A subscription host holding no repository the
[Repositories](#repositories) section admits beneath its content root refuses
`packages`, its remedy naming the Machine, the Satellite and
`spec.os.provided.subscription`. A subscription
profile whose Entitlement is external, or declares no `spec.rhsm.satellite`
with its `trustBundleRef`, refuses at plan. A `hostedTree` profile updating within its release from the CDN, an external
registration or a configured repository keeps its hosted DVD, and one updating
from a managed Satellite and a configured repository takes the Satellite alone;
a host holding a newer package than its DVD fails `package-resolution` on a
downgrade at host preparation.

A `hostedTree` profile updating `toRelease` from the CDN, an external
registration or a configured repository alone refuses
`ceph.package-source-unsupported` at plan with `Machine/<host> installs from
the hosted DVD of <profile>, which updates to its release from an earlier
minor's DVD without a managed Satellite, so Ceph dependencies have no source
at the installed release`, remedied by `name a managed Entitlement that
declares spec.rhsm.satellite in spec.subscription.entitlementRef on <profile>,
or set spec.updates.policy to withinRelease there with the DVD of its release,
or select subscription`. A provided host whose bootstrap profile is such a
profile, and which declares no provided registration of its own, refuses with
`Machine/<host> would take its Ceph dependencies from the hosted DVD of the
bootstrap profile <profile>, which updates to its release from an earlier
minor's DVD, so a solve against that DVD would be a downgrade`, remedied by
`declare spec.os.provided.subscription on Machine/<host> with a managed
Entitlement that declares spec.rhsm.satellite, or set spec.updates.policy to
withinRelease on <profile> with the DVD of its release`; it never keeps that
DVD, even under a Satellite-updated bootstrap profile.
`TestATreeHostUpdatedToItsReleaseNeverLendsItsHostedDVD` holds this.

A `hostedTree` profile updating `toLatest` refuses the same way, with the
message reading `which updates to the newest release of its major from the
DVD's minor` where the `toRelease` one reads `which updates to its release from
an earlier minor's DVD`, the provided host's ending `so a solve against that
DVD would not match the installed release`, and the remedy
`or set spec.updates.policy to withinRelease there and spec.os.version to the
DVD's exact release` in place of `with the DVD of its release`.
`TestATreeHostUpdatedToTheNewestReleaseNeverLendsItsHostedDVD` holds this.

A provided host updating [`toLatest`](managed-os.md#provided-update-to-latest)
that declares no provided subscription of its own, and whose bootstrap profile
is a `hostedTree` one, refuses the same way, whatever update policy that
profile declares, with `Machine/<host> updates to the newest release of its major and
would take its Ceph dependencies from the hosted DVD of the bootstrap profile
<profile>, which a solve against the updated host would find older than the
installed release`, remedied by `declare spec.os.provided.subscription on
Machine/<host> with a managed Entitlement that declares spec.rhsm.satellite, or
set spec.os.provided.updates.policy to toRelease on Machine/<host> with the
DVD's exact release`. A provided host declaring its own subscription takes that
Entitlement's Satellite as above.
`TestAProvidedHostUpdatedToTheNewestReleaseRefusesTheBootstrapHostedDVD` holds
this.

Not yet met: a `hostedTree` host updated within its release takes its RHEL
dependencies from the source that updated it, or refuses at plan before any
effect; tracked as [B1552](milestones/backlog.md#b1552).

The frozen source of a subscription host carries its host, its profile (a
provided host's names the bootstrap Machine's profile), the
Satellite's `hostname` and `contentBaseURL` and, as `certificateRef`, the
Entitlement's `spec.rhsm.satellite.trustBundleRef`; it carries no media,
publication or tree URL, and binding it needs no DVD proof. A host block waits
for a profile's hosted tree only when that profile publishes one, so a cluster
whose profiles all install from a subscription plans with no tree block. The CA bundle's
certificate part reaches the host worker as the hosted DVD's certificate does,
a trust anchor that names no credential. The worker admits exactly the hosted
tree's members or these, with a DNS name or IP literal as the host name and an
`https` content root with no query, fragment or user information.

## Repositories

The worker reads the registered host's subscription repositories from
`/etc/yum.repos.d/redhat.repo`, which
[subscription-manager writes](https://github.com/candlepin/subscription-manager/blob/main/src/subscription_manager/repolib.py),
through the host's dnf library, so `$releasever` and `$basearch` expand as
[dnf's repository configuration](https://dnf.readthedocs.io/en/latest/conf_ref.html#repo-options)
expands them, the variables directory first and the installed release
otherwise. It reads no other repository file. It considers only a repository
that is enabled, has exactly one base URL beginning with the content root and
`/`, verifies TLS, and names as `sslclientcert` and `sslclientkey` regular
files directly under `/etc/pki/entitlement/`, owned by root and writable by no
group or other user, in a root-owned directory of the same protection. Among
them exactly one URL path ending in `/baseos/os` and exactly one ending in
`/appstream/os` become `rhel-baseos` and `rhel-appstream`, each verified
against Red Hat's signer. None or more than one of either, such as an EUS and
a standard BaseOS both enabled, or an unreadable file, refuses `packages`
before any download, with no text from the host.

## Transport

Each of the two repositories, its metadata and its payloads, is fetched by an
opener that verifies the Satellite's certificate and host name against the
lent CA bundle alone, without system roots, presents that repository's
entitlement certificate and key, which only the TLS library opens by path,
follows no redirect, uses no proxy and requires TLS 1.2 or later.
`packageRepositoryProxy` stays the IBM repository's route alone. Repository
metadata is bounded by `METADATA_MEMBER_BYTES` stored per member,
`METADATA_OPEN_MEMBER_BYTES` decompressed per member and `METADATA_OPEN_BYTES`
decompressed in total (`ceph_package_sources`), sized for a full-history
BaseOS and AppStream pair of one release. A member whose declared stored size
passes the first refuses `packages`; a member or total passing either of the
others refuses with the token `package-limit`.
`test_a_full_history_subscription_repository_pair_is_within_the_metadata_bounds`
and `test_the_open_bound_admits_the_full_history_pair_and_refuses_past_it` hold
the bounds. A download
admits only a URL under one of the two repositories, the IBM repository or its
publisher key. A lost connection is retried as the
[acquisition classification](ceph.md#frozen-release-and-trust) says. A
Satellite certificate the bundle does not verify fails the package phase
naming the Satellite host, its content root and the CA bundle Secret, never a
credential. No entitlement key is copied, logged or passed as an argument.

## Decision

The [package decision](ceph.md#frozen-release-and-trust) is frozen as for a
hosted tree: repository metadata and every payload by digest, each BaseOS and
AppStream package under Red Hat's signer. A resume reads the host's
repositories again before any download, for the entitlement and the route
alone, and fetches the URLs and digests the decision froze. A frozen package
URL under the Satellite content root that matches neither of the host's
current repositories refuses `package-source-moved`. Restore the earlier
release or content view on the host and repeat the apply, or take back the
operation with `bootwright destroy --context <context>`. The decision stays
frozen. A detected entitlement denial names the Satellite source and the
access failure. The DVD route retains `packages` for a URL outside its
declared sources.

A host the Satellite already updated past the hosted DVD's packages takes
them from the same content here, so the solve meets no downgrade.
