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

Ceph chooses each host's dependency source from its
[managed-OS package origin](managed-os.md#update-within-release). A cluster
can mix hosted-DVD and subscription hosts.

| RHEL package origin | Ceph dependency source |
| --- | --- |
| Hosted DVD | The DVD of the installed release. |
| Managed Satellite | The selected Entitlement's Satellite. |
| Red Hat CDN | Refuse at plan. |
| External registration | Refuse at plan. |
| Configured RHEL repository | Refuse at plan. |
| Multiple RHEL update sources | Refuse at plan. |
| No proved RHEL source | Refuse at plan. |

A hosted-tree installation that updates using the CDN, an external
registration, or a configured repository fails planning before a Ceph
package solve could downgrade the installed set. An update using both a
managed Satellite and configured RHEL repositories also refuses. A
configured repository that uses the frozen Ceph package and signer URLs
with GPG verification enabled contributes only Ceph packages to this
source decision.

A provided Machine's own [registration](managed-os.md#provided-registration)
supplies its managed Satellite when that is its sole RHEL source. Without
its own registration or declared repository selection, a provided host
uses the bootstrap profile's subscription source or its hosted DVD of the
matching installed release. A hosted DVD used by the bootstrap profile to
reach `toRelease` or `toLatest` cannot establish that fallback. A provided update can retain the fallback DVD only when its package-tree
pin names that profile and the update targets the DVD's exact release.
A package-tree pin beside the host's own Satellite supplies competing
authorities, so the planner refuses the mixed origin.

The `ceph.package-source-unsupported` diagnostic names the Machine, its
profile, and its RHEL package origin. Select `subscription` with a managed
Satellite, update from a managed Satellite alone, or select
`spec.updates.policy: none` with the DVD of the installed release. A
provided host may instead use its own `spec.os.provided.subscription`
with a managed Satellite or match its installed release to the hosted DVD.
Satellite access requires an admitted repository beneath the frozen
content root and an Entitlement with a `trustBundleRef`.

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
