# Blueprint design

Start with the [kind index](../../specs/api/kinds.md) for the complete API.
The [cloud blueprint](../../examples/cloud-platform/input-files) combines
the choices below. The [plan](../../PLAN.md) tracks runtime coverage.

## Choose the owner of each fact

| Object | Responsibility |
| --- | --- |
| [MachineProvider](../../specs/base/providers.md) | Shared connection settings, backend-specific network attachments and VM profiles. One bare-metal provider can serve many hosts. |
| [BareMetalHost](../../specs/base/machines.md) | One physical system, its provider, Redfish address, login and trust references, expected hardware identity and physical NICs. Inventory may remain unclaimed. |
| [Machine](../../specs/base/machines.md) | Requested lifecycle, OS, storage, access and addressing. A physical machine claims one `hardware.hostRef`. A VM chooses `hardware.providerRef`, a profile and virtual NICs. A provided OS omits hardware. |
| Network | A named network shared by providers, machines and clusters. |
| MachineNetworkConfig | Reusable host interfaces, bonds, VLANs, routes and DNS. Each machine supplies the addresses and matches its interfaces to NICs. |

A provider advertises `networkAttachments` under its backend. An attachment
names an untagged network, tagged networks or both, subject to the backend's
limits. A NIC's `attachmentRef` selects that path. A VLAN carried over a bond
must be available on every participating NIC.

Keep the host inventory when replacing an OS. A changed controller, host or
physical identity requires a new decision before reuse. Credential rotation
alone leaves the claim intact.

## Choose references by cardinality

Use an exact reference when one dependency, credential, host or owner must
remain stable across plans. Use `names` for a fixed target set or `selector`
for a group whose membership follows labels. Every object can carry
`metadata.labels`. Only fields that explicitly support selection expand labels.

Review the resolved members before applying. An empty selector reports
`objects.empty-selection`. Continuing an operation retains the selected
revision. A new plan can pick up membership changes.

## Configure each client

- [EgressProfile](../../specs/base/services.md) joins a proxy endpoint to
  its `noProxy` list. Reuse a profile through `egressProfileRef`. Omission
  permits inheritance and explicit `null` suppresses the default.
- `LDAPServer` owns directory URLs, trust and an optional directory realm.
  `CephObjectGateway.spec.authentication.ldap` owns the bind identity,
  password reference and user search settings.
- `OIDCProvider` owns the issuer and trust. The dashboard client under
  `CephCluster.spec.access.dashboard.oidc` owns its login configuration.
  A separate [add-on binding](../../specs/gitops/packages.md) can configure
  another client with its own credentials.

Use `validate --effective` to inspect inherited settings, their sources and
the permitted image routes. Keep credentials in Secret references.

## Separate release identity from delivery

Declare vendor endpoints and local mirrors as `Registry` objects. Choose
`external` for an existing service and `managed` for one Bootwright provisions.
Managed pulls use a separate read credential. A source defines the canonical
repository. Mirrors supply ordered alternative locations with their own
credentials and trust. `NeverContactSource` requires a mirror and excludes
the origin from pull attempts.

This [Ceph](../../specs/base/ceph.md) fragment routes one release through
a mirror. The relative image stays the same when the mirror changes.

```yaml
spec:
  release:
    daemonImage: ceph-9-rhel9:v9.9.1-27200
    hostPackageVersion: "20.2.1-405.el9cp"

  sources:
    images:
      registryRef: ceph-vendor
      repositoryPrefix: cp/ibm-ceph
      sourcePolicy: NeverContactSource

      mirrors:
        - registryRef: local-mirror
          repositoryPrefix: mirrored/ceph
```

`release` defines the installation pair. Each [upgrade](../../specs/gitops/versions.md)
uses the same pair of fields under `from` and `to`. Verify the FSID, canonical
repository and pinned digest before accepting another location for a completed
hop. A change to `auxiliaryImages` leaves the daemon release alone. The host
package repository belongs under `sources.packageRepository`.

Group placement and stretch settings in `topology`, cluster networks and
egress in `networking`, FIPS in `security`, SSH and logins in `access`,
native service documents and secret injections in `orchestration` and vendor
choices in `vendor`. Each field retains its own change rules.

Follow the [YAML layout](../../specs/api/yaml.md) for examples and generated
documents. Keep the fields within each list entry together.
