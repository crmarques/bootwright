# Native Ceph service input

This page owns the target for the native service model approved in D133.
[Storage admission](api/ceph.md) and the closed schemas own accepted input.
The core request lists the RGW, ingress and NFS services for core observation,
and planning refuses an ingress until its auxiliary images can be selected.
The [feature matrix](ceph-coverage.md#feature-matrix) holds each family's
status. The [review](storage-api-review.md) records the approved before/after
decision.

Admission's closed records are Bootwright's fixed member sets, read from IBM's
python3-ceph-common 20.2.1-405 ServiceSpec schema. The selected release's
schema is authoritative for defaults and for acceptance, so a member that
release lacks or rejects refuses through `nativeError`.

## Cluster and service ownership

Not yet met: native projection, the additional families and protected leaf
registries are not complete for each [service](ceph-coverage.md#feature-matrix);
tracked as [B474](milestones/m2.md#b474).

Not yet met: the tested-journey record of each service is not complete; tracked
as [B472](milestones/m2.md#b472).

Keep `CephCluster`'s management, distribution, exact release/package/
image coordinates, entitlement, bootstrap/SSH, networks, security, native
cluster config and manager-module fields. Keep topology's Machine bindings,
hostnames and sites. One native service path replaces daemon-specific helpers:
`spec.services` contains complete native ServiceSpec mappings, including
DriveGroupSpec for OSDs.

The [Tentacle ServiceSpec](https://docs.ceph.com/en/tentacle/cephadm/services/)
is the comparison format; the selected release's native schema is
authoritative. Native names and nesting are retained, including
`service_type`, `service_id`, `placement`, `networks`, `config`, `spec`,
`extra_container_args`, `extra_entrypoint_args` and `custom_configs` where
qualified. Bootwright fields remain camel case outside native payloads.
Keeping a field's format does not authorize every value or side effect.

`services` is required and nonempty for the target managed Ceph arm. The final
MON and MGR services are explicit. A data-bearing cluster also declares OSD
services and the resources that use them. The native tools judge service
counts and topology and report a refusal through `nativeError`; no fixed lab
size becomes an admission limit.
Service-list order does not order effects: resource/service dependencies do.

An optional daemon family absent from the list is not requested. Bootstrap
suppresses automatic optional service stacks, then realizes declared services.
The bootstrap seed MON/MGR are temporary bootstrap-owned state that converges
to the declared final services; they are not separate permanent owners.
Any unavoidable native-created helper has a named derived owner and planned
effects.

### Verified native orchestration transport

D135 approves optional `cephadm.clusterSSH.transport: verifiedTunnel`.
The outer OpenSSH connection verifies the original installation host key at
the frozen address and port before offering the cluster key. It forwards only
to that authenticated host's loopback SSH endpoint. The inner native connection
has no direct fallback, ambient agent, alternate credentials or arbitrary
proxy command. Unknown destinations and missing, writable or changed bundles
refuse. A transport qualification belongs to one immutable provider image;
it cannot promote `native` for that image.

Bootwright owns the protected key/config/proxy bundle and read-only mounts on
every eligible MGR. The cluster key belongs to the fleet user, which holds
`NOPASSWD` sudo, so it is root-equivalent on each host and no guest sshd policy
confines it (`sshd_config(5)` `AllowTcpForwarding` limits a session, not a user
who can edit the policy). The confinement is the client's: the pinned
installation host key, the fixed `-W 127.0.0.1:22` forward and no direct
fallback. The exact guest sshd policy Bootwright installs, which restricts TCP
forwarding to local loopback SSH and forbids remote listeners, Unix-socket
forwarding and tunnels, is hygiene, not a boundary. Foreign conditional sshd
configuration or an unproved include/alias closure still refuses before
publication, and no general sshd configuration editor is authorized. The
include closure is proved file by file, each include opened without following
links, every directory on its path root-owned and closed to others, and the
file regular, root-owned and closed to others; a root-owned symbolic link on
such a public root-only path, as RHEL's
`/etc/crypto-policies/back-ends/opensshserver.config` is, is followed through
the same proof under a bound of eight links, and such a file may carry a
package's hard links, as that back-end's target does. Every other native
source refuses a link and is the only name of its inode. The guest policy,
its reload and its include-closure proof remain required hygiene; the owner
retained them under [D179](milestones/backlog.md#d179). Candidate alias
resolution is deliberately closed pending the RHEL configuration
qualification.

The bundle manifest binds the validated cluster public key and hashes only
nonsecret configuration and code. Original private material remains in
root-only custody outside the manager mount. Prove original descriptor identity
before reading it and compare materialized copies privately; matching bytes
cannot establish ownership of an unbound file. Read-only manager mounts must
have no alternate alias exposing those originals: each bind source is
identified as the directory or file it resolves to, a root-owned symbolic link
as a directory on its path, as RHEL's `/var/run` under cephadm's
`/var/run/ceph/<fsid>` is, followed under a bound of eight, and any other link
refuses. An observation reports a manager or initial seed daemon whose
container is absent or not running as pending rather than refused; tunnel
mount, enrollment and cache publication still require it running, and a
running container that contradicts the request refuses either way. The proxy
proves that its
private key derives the bound public identity with the provider's qualified
parser before opening SSH. Manager keyring/configuration retention follows
the same original-material rule before redeployment. A qualified SELinux
relabel is an explicit owned transition; it does not permit accepting
arbitrary metadata drift on replay.

### Bootstrap and enrollment fences

Bootstrap first creates its frozen MON/MGR pair with zero native host inventory
and SSH setup skipped. It imports key/config/user while that inventory is empty,
then redeploys the initial MGR locally over Bootwright's verified fleet channel
with the protected read-only mount, preserving its exact native metadata and
ports. Enrollment follows current bundle, native config and mount proofs.
Subsequent native MGR specifications retain the generated mount. Public
[`cephadm deploy`](https://docs.ceph.com/en/tentacle/man/8/cephadm/#deploy)
is documented but deprecated in the inspected IBM source; the initial
redeploy route still requires provider artifact qualification. Private native
orchestrator interfaces are not substituted.

The pre-enrollment candidate recovery protocol distinguishes unclaimed,
prepared, exact initial MON/MGR seed, configured and mounted states. Its
Bootwright custody proof never creates directories, records custody or settles
relabels during observation.
Attempt fences precede native effects; original bootstrap configuration and
administrator keyring enter protected custody
([native-side retention](secrets.md#native-side-retention)) before consumption.
Lost replies allow only exact-result observation and completion of missing receipts. A
missing result after an attempt, a host data directory other than the exact
FSID, a daemon of a legacy layout
([host directory ownership](#host-directory-ownership)), changed scope or
foreign daemon refuses, except Call Home initialization: its
`orch enable-call-home --raise-automation-warning` only sets values and enables
a module, so when its attempt matches the current intent, no Call Home
acceptance or configured-tunnel record exists and the needs-acceptance flag is
absent, or set with `call_home_agent` disabled, a mutating apply reissues it
once and then requires the flag and module as the first issue does;
observation never issues it, and a cleared flag or any acceptance record still
refuses. The four cephadm SSH settings only store their config-key
([source](../.agents/knowledge/version-specializations.md#ceph-tunnel-setters-store-only)):
a mutating apply reissues one whose attempt matches the current intent and
whose key is absent once, writing `tunnel-config~reissue~<setting>` first and
requiring the exact readback, only while no reissue receipt, configured-tunnel,
redeploy, mount or enrollment record exists and the orchestrator lists no host,
service or OSD. Drift, another intent, a second absence or an observation
still refuses. One version specialization adopts a native bootstrap
failure: when the verified host cephadm's bootstrap makes the IBM license call,
an exit whose private native output is exactly that call's zero-host refusal
continues the attempted seed in the same apply, after the exact owned-seed proof
the next apply would run
([catalog](../.agents/knowledge/version-specializations.md#ceph-bootstrap-license-call-continues));
every other bootstrap failure keeps its attempt record and remains a native
failure. Tunnel configuration writes a Call Home initialization fence
(`tunnel-config-attempt-call_home_initialize.json`) before its
`orch enable-call-home`, a separate acceptance fence before the Call Home
acceptance and, with a frozen Call Home proxy, a route fence before the
[Call Home route](ceph.md#call-home-route) is set. Enrollment starts a separate durable fence and, once every host is
enrolled and labelled, runs `orch accept-license --image` for the selected
image at the end of the enroll step when the image carries the IBM license
contract and the provider's MON acceptance entry is absent, then requires that
entry. Enrollment interruption and the `partial-cluster` refusal follow the
[interruption table](ceph.md#interruptions-and-their-exits).

Enrollment continuation follows [enrollment continuation](#enrollment-continuation).
Candidate daemon inventory follows the [host directory ownership](#host-directory-ownership)
proofs.

Admission uses the
verifiedTunnel path and authored artifact selection of the [storage API](api/ceph.md): the image digest is
frozen before any native effect, and each host proves the native SSH class
route at host preparation, with correct-key forwarding and zero direct contact
for changed keys, unknown destinations, unavailable proxies and missing native
configuration. That probe does not prove the complete MGR lifecycle or the
guest sshd policy: correct and wrong key behavior through actual manager
connections, actual MGR UID, permissions and SELinux, reconnection, restart and
failover, interrupted-state recovery and removal.

Host preparation uses the invocation-local [registry broker](ceph.md#registry-broker).
Bootstrap never receives the registry login, and cephadm's own registry login,
which would store it in the cluster's configuration, never runs: each host's
retained authfile, which holds that registry login, is its only native copy
([native-side retention](secrets.md#native-side-retention)). Core authorization reserves an
anonymous inode and durably binds it to the frozen scope before linking the
host's protected registry login file `/etc/ceph/podman-auth.json`, which
cephadm reads for its image pulls. A crash before linking leaves no named credential.
After linking, recovery and removal prove the descriptor against that record.
Records contain no credential or secret-derived digest. A foreign authfile or
stored native registry credentials refuse.

### Core OSD projection

For example, this partial cluster declares core services using labels attached
to its already-declared hosts. It omits provider coordinates and topology, so
it is not a complete cluster document:

```yaml
spec:
  services:
    - service_type: mon
      placement:
        label: monitors
        count: 3

    - service_type: mgr
      placement:
        label: managers
        count: 2

    - service_type: osd
      service_id: data
      placement:
        label: storage
      spec:
        data_devices:
          paths:
            - /dev/disk/by-id/example-data
```

Every selected host in this OSD example must prove that path's distinct,
eligible device identity. The label is not permission to discover new hosts
or disks after the authorization is frozen.

The core OSD projection preserves explicit `db_devices.paths`,
`wal_devices.paths`, `encrypted`, `tpm2` and `crush_device_class`, and
refuses by name an `osds_per_device` above its native 1
([device contract](ceph.md#devices-and-destructive-ownership)).
Every selected data, DB and WAL path receives the same independent identity
proof before its per-host stable alias enters the native service document.
Only data devices count as OSDs in readiness evidence.

### SSH source admission

Each eligible MGR, including the bootstrap and standby managers, must reach
the fleet SSH endpoints. Plan checks that any authored
[Machine SSH source policy](api/machines.md#ssh-ingress) admits the declared
numeric SSH addresses of all eligible managers. The operator includes any
different source addresses selected by routing or NAT.

### Service identity and references

The service registry keys each entry by its qualified native canonical service
name: the native service type plus its service ID where that type uses one,
or the native singleton name. Thus `rgw.objects`, `nfs.files`,
`ingress.files`, `mon`, `mgr` and `grafana` have separate identities.
Do not impose global uniqueness on the bare `service_id`. Any authored native
`service_name` must agree with the identity computed by the provider schema.

`service_id` follows one table keyed by service type, with three states.
Forbidden: `mon`, `mgr`, `prometheus`, `alertmanager`, `grafana`,
`node-exporter`, `ceph-exporter`, `snmp-gateway`, `mgmt-gateway`,
`loki`, `alloy`, `promtail` and `rbd-mirror`, the native singletons that cephadm refuses with an ID because
they are not in `REQUIRES_SERVICE_ID` (IBM's python3-ceph-common 20.2.1-405
`ServiceSpec.validate`). Native-required: `mds`, `rgw`, `ingress`, `nfs` and `nvmeof`; every row in this state is a type in cephadm's
`REQUIRES_SERVICE_ID` (container, ingress, iscsi, mds, nfs, nvmeof, rgw, smb,
[upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L804-L813)),
and later family slices add their rows. Bootwright-required: `osd`, which
cephadm admits with or without an ID; Bootwright requires one for a stable
qualified OSD service identity. Every ID uses `[A-Za-z0-9][A-Za-z0-9_.-]*`, and
an `mds` ID never starts with a digit, which cephadm's
[MDS specification](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L2833-L2859)
refuses. An `mds` service binds exactly one CephFilesystem of the same
cluster whose name is its `service_id`, because cephadm sets `mds_join_fs` to
the service ID
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/cephadmservice.py#L950-L960));
an MDS service that no filesystem of its cluster binds refuses at admission.
`CephFilesystem.spec.mdsServiceRef` is exactly `mds.<filesystem>`, derived
when omitted; another authored target refuses at that field, and admission checks that the
service places enough daemons for the filesystem's active ranks and standbys
([CephFilesystem](ceph-resources.md#cephfilesystem)).

The cluster block applies MON, MGR, OSD and MDS services in its one services
batch. Core observation admits a daemon only through its type's row in one
daemon-type table, which names the executor, the host rule, whether the daemon
counts toward readiness and the image rule. MON and MGR daemons map to their
hosts through their native identity; OSD and ceph-exporter daemons run on any
frozen request host; an MDS daemon is admitted only on a host of the one
declared MDS service its native daemon ID
`<service_id>.<host short name>.<six lowercase letters>` names
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/module.py#L922-L966)).
An MDS service is ready when as many daemons as its placement `count`, or else
one per frozen placement host, run with the frozen image; no active rank is
required before its filesystem exists.

The monitoring services (`prometheus`, `alertmanager`, `grafana`,
`node-exporter`, `ceph-exporter`, `snmp-gateway`, `loki`, `alloy` and
`promtail`) run in one service-unit block. cephadm names their daemons
`<type>.<host short name>` without a random suffix
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/module.py#L922-L966)).
Listed auxiliary singletons’ host directories follow the
[image-user ownership rules](#host-directory-ownership).

The `rbd-mirror` service runs in its own service-unit block. Its document
carries only placement and optional `networks`:
cephadm has no `rbd-mirror` ServiceSpec subclass, so the generic ServiceSpec
takes no `spec` member for it, and it refuses a `service_id` for it. cephadm
names its daemons `rbd-mirror.<host short name>.<six lowercase letters>`
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/module.py#L922-L966)),
and the daemon binds no listener of its own. Its unit block requires it to run
the frozen Ceph image. In the host layout it is identified
by that listed singleton, and its directory keeps the root-or-Ceph-user owner
rule. Bootwright realizes only the daemon: no pool or image mirroring, peer or
replication relationship comes from this service.

Crash collection runs in its own service-unit block
`ceph-service-<cluster>-crash`, which Bootwright derives for every
CephCluster; it is never authored. Its one document is
`{"placement": {"hosts": [...]}, "service_type": "crash"}`, placing every
cluster host's native name in name order, with no `service_id`, `spec`,
`networks` or binding: cephadm has no `crash` ServiceSpec subclass, and
`crash` is not among the types it assigns a `service_id`
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L801-L813)).
It is applied through `orch apply -i -` and read back like every unit. The
unit block requires one crash daemon running the frozen Ceph image on every
placed host, since cephadm runs crash on the Ceph image
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/utils.py#L23-L26)).
In the host layout it is identified by that listed singleton and keeps the
root-or-Ceph-user owner rule. The bootstrap passes `--skip-ssh`, so cephadm's
bootstrap never applies crash; the unit is its one owner.

`serviceRef` is a scalar exact reference to this registry in the already
selected cluster. It is not a Bootwright object name, may contain native dots,
and is resolved through the registry rather than guessed by splitting an
arbitrary string. An absent, ambiguous or wrong-type target is a field error.
Native backend-service names similarly resolve declared owners and create
dependency edges; they cannot target a foreign service merely by name.

An explicitly declared service has one owner. Resource objects bind it rather
than copy its placement, TLS, ports or daemon configuration. For example, a
filesystem binds its MDS service; an object gateway binds RGW and optional
ingress. Native manager-generated SMB services remain derived children of the
SMB resource owner and cannot also appear as independently managed entries.
An authored `service_type: smb` refuses at its `service_type` because the SMB
manager module generates that service from a CephSMBResource, and
`service_type: iscsi` refuses because Bootwright does not realize the iSCSI
gateway; block access over the network goes through the NVMe-oF gateway
([B481](milestones/delivered.md#x58--iscsi-refusal)). `service_type: cephfs-mirror` refuses because
Bootwright does not realize CephFS snapshot mirroring
([B483](milestones/m2.md#b483)).
The [resource contract](ceph-resources.md) owns those relationships.

### Delegated services

An NFS service and the ingress that fronts it run in one service-unit block;
RGW and its ingress run in the gateway block. Neither is a block the cluster
block owns. The core request lists each service another block executes in its
`delegated` member with its eligible native hostnames, and carries nothing
else of its document:

- `rgw`, `nfs`, `nvmeof` and every `ingress`, the keepalived-only one that
  fronts the management gateway included, by its qualified name;
- each declared monitoring service, `mgmt-gateway` and `rbd-mirror` by its
  singleton service name, its type;
- `oauth2-proxy` with every host when the cluster declares a `mgmt-gateway`
  and sets `spec.images.oauth2_proxy`, whether or not a
  [CephSignOn](ceph-resources.md#cephsignon) names it, so the request does not
  depend on a sign-on ([sign-on addition](ceph.md#sign-on-addition));
- `crash` with every host;
- each declared SMB cluster's `smb.<cluster_id>`, as [the SMB rule](ceph.md#resources-readiness-and-access) lists it.

`delegatedFamilies`, `GatewayTypes`, `MonitoringTypes` and `MirrorTypes`
select them (`TestDelegatedServicesProjectIntoDelegated`,
`TestTheManagementGatewayAndNVMeOFServicesProjectIntoDelegated`). A frozen
host request never carries the member. The removal of a retained-root host,
and its removal observation, add to its request the original cluster
request's entries that name the host, each narrowed to it, to prove its daemon
layout ([devices and destructive ownership](ceph.md#devices-and-destructive-ownership);
`frozenHostDelegation`,
`TestRetainedHostDestroyAndReadonlyRemovalUseNativeProof`).

In the daemon-type table, a daemon of a delegated type (`DELEGATED_TYPES`) is
admitted only when its `service_name` is listed, names its cephadm service
type (`ingress` for `haproxy` and `keepalived`), equals that type for a
singleton, and its host is among that entry's hosts; any other is a foreign
service. An `oauth2-proxy` daemon is admitted only on a host that the
sign-on block's unit attempt record `service-oauth2-proxy-attempt.json`,
read from the bootstrap host's marker directory and bound to this cluster's
bootstrap scope, places it on; without that record every one is foreign
(`test_the_cluster_tolerates_an_oauth2_proxy_only_on_a_host_its_sign_on_record_placed`).
A sign-on unit's document places oauth2-proxy within its entry's hosts, where
every other unit's document lists exactly them. The host layout of a retained
host's removal narrows the entry to that host and admits an oauth2-proxy
directory there without the record. A delegated daemon is never counted toward core readiness and never
compared with the Ceph image there; its executing block checks both
(`test_gateway_tables_agree`,
`test_host_layout_types_match_the_daemon_type_table`). `ceph-exporter` keeps
its cluster row: it runs the Ceph image on any frozen request host. In the host
layout, a listed daemon's directory is admitted on a host of its
entry, identified by its `unit.meta` `service_name` or, before unit files
exist, by the one listed service whose ID prefixes its daemon name
`<service_id>.[<rank>.<generation>.]<host short name>.<six lowercase letters>`
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/module.py#L922-L966));
none or more than one such service refuses.

### Service families

`TestNativeServiceFamilyTableMatchesAdmission` holds this closed admission
list to `nativeServiceTypes`. The records below own each family's fields;
admission claims no lifecycle beyond its owning refusal table.

| Family | Service ID |
| --- | --- |
| `mon` | forbidden |
| `mgr` | forbidden |
| `osd` | Bootwright-owned |
| `mds` | required native ID |
| `rgw` | required native ID |
| `ingress` | required native ID |
| `nvmeof` | required native ID |
| `nfs` | required native ID |
| `prometheus` | forbidden |
| `alertmanager` | forbidden |
| `grafana` | forbidden |
| `node-exporter` | forbidden |
| `ceph-exporter` | forbidden |
| `snmp-gateway` | forbidden |
| `mgmt-gateway` | forbidden |
| `loki` | forbidden |
| `alloy` | forbidden |
| `promtail` | forbidden |
| `rbd-mirror` | forbidden |

### RGW, ingress and NFS records

Admission accepts `rgw`, `ingress` and `nfs` documents under closed records
whose members and spelling follow the [ServiceSpec schema](#native-ceph-service-input)
the page opening names. The
core request lists each of them by name and hosts
([service identity](#service-identity-and-references)). Planning realizes an
rgw service a CephObjectGateway binds through the gateway block and an nfs
service through its unit; an ingress plans once its auxiliary images are
authored under `spec.images` and refuses at planning without them
([refusal table](ceph.md#refusal-table)).

| Type | Admitted `spec` members |
| --- | --- |
| `rgw` | `rgw_realm`, `rgw_zonegroup`, `rgw_zone`, `rgw_frontend_port` (1-65535), `rgw_frontend_type`, `ssl`, `certificate_source`, `only_bind_port_on_networks`, `rgw_exit_timeout_secs` (at least 1) |
| `ingress` | required `backend_service` and `virtual_ip`; `frontend_port`, `monitor_port`, `first_virtual_router_id` (1-255), `virtual_interface_networks`, `health_check_interval`, `keepalive_only`, `enable_haproxy_protocol`, `haproxy_peer_communication_port`, `ssl`, `certificate_source` |
| `nfs` | `port`, `monitoring_port`, `virtual_ip`, `enable_haproxy_protocol` |

`rgw_exit_timeout_secs` starts at 1 because the schema stores only truthy
members and cephadm applies the option only when it is set
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/cephadmservice.py#L1323-L1324)).
Every other member of the schema refuses at its own field with an owner:

- Inline TLS material (`ssl_cert`, `ssl_key`) never appears in a native
  document; the RGW legacy `rgw_frontend_ssl_certificate` refuses because the
  schema migrates it into `ssl_cert` and `ssl_key`, so the stored service
  would not match the document. Both bind through
  [secret bindings](#secret-bindings).
- Parked by D160 (OD26): cephadm-signed certificates (`generate_cert`,
  `custom_sans`, `certificate_source: cephadm-signed`), RGW virtual-hosted
  style (`wildcard_enabled`, `zonegroup_hostnames`), NFSv3 (`enable_nfsv3`,
  `enable_nlm`), Kerberos and ID mapping (`idmap_conf`), NFS over TLS (`ssl`,
  `ssl_*`, `certificate_source`, `custom_sans`, `tls_*`), kmip (`kmip_*`) and
  NFS cluster QoS (`cluster_qos_*`).
- NFS RDMA (`enable_rdma`, `rdma_port`) refuses at its member: Bootwright
  realizes no RDMA transport (D160, OD27).
- RGW multisite (`zone_endpoints`, `rgw_realm_token`, `update_endpoints`,
  `disable_multisite_sync_traffic`) belongs to
  [B483](milestones/m2.md#b483); `data_pool_attributes` belongs to
  CephPool objects with role `rgw`.
- Ingress credentials (`monitor_user`, `monitor_password`,
  `keepalived_password`) stay derived confidential children cephadm
  generates; Bootwright never authors or reads them. One ingress serves one
  `virtual_ip`, so `virtual_ips_list` refuses.
- Members with no qualified effect contract refuse: RGW
  `rgw_frontend_extra_args`, `subcluster`, the counters caches, `d3n_cache`,
  `qat` and `concentrator*`; ingress keepalived transport, HAProxy statistics
  endpoint, backend TLS and cipher options; NFS `enable_virtual_server`,
  `colocation_ports`, `monitoring_networks`, `monitoring_ip_addrs` and
  `ip_addrs`.

RGW value rules: `certificate_source` admits only `inline` (`reference` is not
qualified) and only with `ssl: true`; `rgw_frontend_type` admits only `beast`;
`rgw_realm` and `rgw_zone` appear together
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L1338-L1342));
`placement.count_per_host` is at most 1; `only_bind_port_on_networks: true`
needs service `networks`; `ssl: true` needs the `/spec/ssl_cert` and
`/spec/ssl_key` bindings of one `tlsCertificate` Secret unless an ingress
fronts the service.

NFS value rules from the same schema: `placement.count_per_host` refuses, and
`virtual_ip` refuses together with service `networks`. `virtual_ip` is a bare
address without a prefix length, zone or IPv4-mapped form, because cephadm
binds the text verbatim
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/nfs.py#L105-L107)).

Ingress value rules: `health_check_interval` is digits followed by `s`, `m`
or `h`, as IBM's `IngressSpec.validate` requires; `virtual_ip` is
`address/prefix` without a zone or IPv4-mapped form, except for an ingress
whose backend is the management gateway, where it is a bare address; each
`virtual_interface_networks` entry is a network prefix without host bits,
because cephadm compares it with the host's network keys as text
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/ingress.py#L322-L325)),
and lies inside the declared public CIDRs; `keepalive_only` and
`enable_haproxy_protocol` exclude each other. Unless `keepalive_only: true`,
`frontend_port` and `monitor_port` are required, and the frontend, monitor
and peer ports differ (NFS ingress uses the
[HAProxy peer default](api/ceph.md#listener-registry) unless
`haproxy_peer_communication_port` names another). The ingress placement
selects at least two eligible hosts.

The ingress record is a per-backend arm table (program C8). `backend_service`
resolves by exact qualified name, never by splitting on `.`, to one declared
service of the same cluster whose type has an arm; one ingress serves each
backend service in this build. An arm-only member that the resolved arm does
not list refuses at its field.

| Arm | Arm-only members | Meaning |
| --- | --- | --- |
| `rgw` | `ssl`, `certificate_source` | TLS terminates at the ingress through the `/spec/ssl_cert` and `/spec/ssl_key` [bindings](#secret-bindings), with the RGW `certificate_source` rules |
| `nfs` | `keepalive_only`, `enable_haproxy_protocol`, `haproxy_peer_communication_port` | the NFS mode below |
| `mgmt-gateway` | `keepalive_only` (must be true) | keepalived only: no HAProxy, so `frontend_port` and `monitor_port` refuse; `virtual_ip` is the gateway's bare address, equal after parsing |

A backend of any other type refuses. An arm-only member that several arms
list names each of them in its refusal. An RGW service behind an ingress selects at least two
eligible hosts, its `placement.count` is absent or at least 2, and it keeps
`ssl` false: TLS terminates at the ingress (IBM's high-availability guide for
the Ceph Object Gateway).

An NFS service's mode follows the ingress that fronts it:

| Mode | Ingress | NFS service |
| --- | --- | --- |
| direct | none | no `virtual_ip`, no `enable_haproxy_protocol` |
| keepalive-only | `keepalive_only: true` | `placement.count: 1` over at least two eligible hosts; `virtual_ip` required and equal to the ingress virtual IP address; no `enable_haproxy_protocol` |
| haproxy-protocol | `enable_haproxy_protocol: true` | `enable_haproxy_protocol: true`; `placement.count` present and below the eligible host count; `virtual_ip` optional and, when present, equal to the ingress virtual IP address |
| haproxy-standard | neither flag | refuses at the ingress `enable_haproxy_protocol` |

HAProxy without the PROXY protocol hides client addresses, so IP level
restrictions on NFS exports would not function
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/doc/mgr/nfs.rst#L111-L128)).
The native NFS module sets the NFS `virtual_ip` in both ingress modes
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/nfs/cluster.py#L77-L97)),
and cephadm adds it to Ganesha's HAProxy hosts
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/nfs.py#L133-L136)).

Every virtual IP comparison uses parsed addresses, and later renderings use
the canonical form. An ingress `virtual_ip` lies inside a declared public CIDR
and carries that CIDR's prefix length; it is neither the CIDR's network
address nor, for IPv4 below `/31`, its broadcast address; and its address
equals no declared Machine address and no other ingress `virtual_ip` of any
CephCluster. A management gateway ingress's bare `virtual_ip` instead lies
inside a declared public CIDR of any prefix length; that containing CIDR is
its network for the network and broadcast rule and for keepalived virtual
router ID overlap. Diagnostics name the field, never the authored address.

The `nfs` manager module is derived from the declared NFS services (D159
clause 9): `spec.mgrModules` refuses it at its entry, and Bootwright
enables it for a declared `nfs` service through the cluster's settings block.
The `prometheus` manager module is derived from the declared prometheus
service: cephadm enables it itself when it deploys that service (D159 clause
9), so `spec.mgrModules` refuses it at its entry, with or without the
service. `mirroring` in `spec.mgrModules` refuses at its entry because it
serves CephFS snapshot mirroring, which Bootwright does not realize.
Bootwright realizes no cephadm workaround (D160, OD25): the closed schema has no
workaround list.

### NVMe-oF gateway record

Admission accepts an `nvmeof` document, one NVMe-oF gateway group, under a
closed record spelled as cephadm's `NvmeofServiceSpec`
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L1375-L1811)).
The native worker realizes this gateway and its
[subsystems](ceph-resources.md#cephnvmeofsubsystem) after qualifying the
selected runtime commands and verified management TLS.

The native `service_id` retains its qualified name grammar; the gateway's
lifecycle block identity uses a fixed-length hash of that ID
([block identity](ceph.md#nvme-of-subsystems)), and a CephCluster name follows
the [one name rule](api.md#object-names) whatever services it declares.

| Member | Rule |
| --- | --- |
| `pool` | Required: the `metadata.name` of a same-cluster replicated CephPool with role `rbd`. cephadm refuses to deploy a gateway whose pool is absent and does not retry ([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/nvmeof.py#L28-L39)); the gateway keeps its state in omap there, which an erasure-coded pool does not support. |
| `group` | Required, `[A-Za-z0-9][A-Za-z0-9_.-]*`: cephadm accepts an empty group, but Bootwright requires a named one. `group` is unique among the cluster's nvmeof services. |
| `port`, `discovery_port` | Optional, 1-65535; omitted values follow the [listener registry](api/ceph.md#listener-registry). |
| `transports` | Optional; only `tcp`, the one value the native validation admits. |
| `enable_auth` | Optional; true requires the five gateway mTLS [binding rows](#secret-bindings). Omitted or false selects native managed certificates through derived `enable_mtls: true`; no plaintext fallback is allowed. |

`server_key`, `server_cert`, `client_key`, `client_cert`, `root_ca_cert` and
`encryption_key` refuse, naming the member, because native documents never
carry key or certificate material inline; `addr`, `addr_map`,
`discovery_addr` and `discovery_addr_map` refuse because the gateway binds its
host's registered address, which its subsystem listeners also use;
`enable_prometheus_exporter` and `prometheus_port` refuse with no qualified
effect contract. Every other `NvmeofServiceSpec` member refuses as a field
outside the supported schema.

The placement selects at least two eligible hosts, because a group with one gateway
raises `NVMEOF_SINGLE_GATEWAY`
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/mon/NVMeofGwMap.cc#L1010-L1016))
and the cluster would never report `HEALTH_OK`. A `count` below the eligible
host count and a `count_per_host` above 1 refuse: every eligible host runs one
gateway, which serves that host's subsystem listeners. The eligible hosts of
two nvmeof services are disjoint, because cephadm places no gateway on a host
that runs a gateway of another nvmeof service
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/nvmeof.py#L281-L295)).
NVMe-oF service observation adds a bounded native gateway read for each placed
host to the shared cluster observation budget; its readiness retry window and
adapter deadline include that complete observation.
Each gateway host reserves the [NVMe-oF listeners](api/ceph.md#listener-registry):
cephadm reserves exactly these daemon ports, checks them free and opens them
in the host firewall
([`get_port_start`](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py#L1672-L1673),
[cephadm](https://github.com/ceph/ceph/blob/v20.2.1/src/cephadm/cephadm.py#L888-L899), [firewall](https://github.com/ceph/ceph/blob/v20.2.1/src/cephadm/cephadm.py#L978-L983)).
On a cluster that declares `topology.stretch`, an nvmeof service refuses at
its entry ([stretch services](ceph.md#stretch-services-and-front-doors)).

### Observability and management gateway records

Admission accepts `prometheus`, `alertmanager`, `grafana`, `node-exporter`,
`ceph-exporter`, `snmp-gateway` and `mgmt-gateway` documents
under closed records that follow the
[ServiceSpec schema](#native-ceph-service-input). It accepts the log collection types `loki`,
`alloy` and `promtail` under a `port`-only record: cephadm's `MonitoringSpec`
takes `port` and `networks` for loki and promtail
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/python-common/ceph/deployment/service_spec.py)),
and alloy gets the same record because its build's signature was not read; a
build whose alloy specification differs refuses the document natively. Each
is a singleton whose `service_id` is
forbidden ([service identity](#service-identity-and-references)). Each that
needs an auxiliary image plans once it is authored under `spec.images`
and refuses at planning without it
([refusal table](ceph.md#refusal-table)); `ceph-exporter` runs the Ceph
image, and it and the other monitoring services realize through the
[monitoring unit](ceph.md#resources-readiness-and-access).

| Type | Admitted `spec` members |
| --- | --- |
| `prometheus` | `port` (1-65535), `retention_time`, `retention_size`, `only_bind_port_on_networks` |
| `alertmanager` | `port` (1-65535), `only_bind_port_on_networks`, `user_data` with only `default_webhook_urls` |
| `grafana` | `port` (1-65535), `protocol` (`http` or `https`), `anonymous_access`, `only_bind_port_on_networks` |
| `node-exporter` | `port` (1-65535) |
| `ceph-exporter` | `port` (1-65535), `prio_limit` (at least 0), `stats_period` (at least 1) |
| `snmp-gateway` | required `snmp_version` (`V2c` or `V3`) and `snmp_destination`; `port` (1-65535), `engine_id`, `auth_protocol` (`MD5` or `SHA`), `privacy_protocol` (`DES` or `AES`) |
| `mgmt-gateway` | required `port` (1-65535); `ssl`, `enable_auth`, `ssl_protocols` (`TLSv1.2`, `TLSv1.3`), `ssl_ciphers`, `virtual_ip`, `enable_health_check_endpoint` |
| `loki` | `port` (1-65535) |
| `alloy` | `port` (1-65535) |
| `promtail` | `port` (1-65535) |

The management gateway's default port differs between builds, so `port` is
required and the endpoint never depends on a release default. Every other
member of the schema refuses at its own field with an owner:

- Inline credentials (grafana `initial_admin_password`, snmp-gateway
  `credentials`) and inline TLS material (mgmt-gateway `ssl_cert` and
  `ssl_key`) never
  appear in a native document; their [secret binding rows](#secret-bindings) own them.
- Parked by D160 (OD26): cephadm-signed certificates (`custom_sans`) and the
  management gateway's `certificate_source`.
- `ssl` and `certificate_source` refuse on `prometheus`, `alertmanager`,
  `grafana`, `node-exporter` and `ceph-exporter`. Grafana's TLS
  follows `protocol`; the others serve the selected release's native default.
- Members with no qualified effect contract refuse: prometheus and
  node-exporter `targets`, `remote_write_url` and
  `remote_write_allowed_metrics`; alertmanager `secure`; ceph-exporter
  `addrs`; and the management gateway's session, stapling and server-token
  options. ceph-exporter `sock_dir` refuses because cephadm discards it, so
  the stored service would not match the document.
- Service `networks` refuses on `ceph-exporter` and `snmp-gateway`, whose
  ServiceSpec has no `networks` field, so cephadm would reject the document
  before it is stored; the monitoring unit's worker refuses the same request.
- `service_type: oauth2-proxy` refuses at its `service_type` with the remedy
  to declare a [CephSignOn](ceph-resources.md#cephsignon), whose record holds
  the oauth2-proxy rules; its `serviceBindings` entries refuse with it.
- Every service refuses `custom_configs`.
- An alertmanager `user_data` key other than `default_webhook_urls` refuses
  at that key, because cephadm reads only that one
  ([upstream](https://github.com/ceph/ceph/blob/v20.2.1/src/pybind/mgr/cephadm/services/monitoring.py#L314-L324)).

Native field rules: prometheus `retention_time` is digits and one of `y`, `w`, `d`, `h`,
`m`, `s`, and `retention_size` digits and one of `B`, `KB`, `MB`, `GB`, `TB`,
`PB`, `EB`, in exactly that form; alertmanager `port` cannot equal its fixed
[cluster listener](api/ceph.md#listener-registry);
each `default_webhook_urls` entry is an `http` or `https` URL without user information; snmp-gateway
`snmp_destination` is an IPv4 address or DNS name and a port, `engine_id` is
10 to 64 hexadecimal characters of even length, and `snmp_version: V3` needs
an `engine_id`; `only_bind_port_on_networks` needs service `networks`.
Bootwright adds: the management gateway refuses `ssl: false`, because it would
carry dashboard credentials in plaintext, and an empty `ssl_ciphers`; its
`virtual_ip` is a bare address inside a declared public network.

Across services, an snmp-gateway needs an alertmanager service. A
mgmt-gateway's `enable_auth` is admitted either way with no rule across
services: cephadm reads it nowhere, and the gateway signs users in exactly
while a CephSignOn's oauth2-proxy runs. An `alloy` or
`promtail` log agent ships logs only to a `loki` service of its cluster, so
either without a declared `loki` refuses at its `service_type`; `alloy` and
`promtail` together refuse at the `promtail` entry, because both would ship
the same Ceph logs. A `loki` alone is admitted. The management
gateway is a singleton, so a second one refuses as a duplicate identity.
A grafana with `anonymous_access: false` needs the
`/spec/initial_admin_password` binding, as IBM's `GrafanaSpec.validate`
requires; the other required and refused binding leaves are in the
[binding rows](#secret-bindings). A
mgmt-gateway `virtual_ip` needs exactly one ingress with `backend_service:
mgmt-gateway`, `keepalive_only: true` and an equal bare `virtual_ip`, compared
after parsing, because "the `virtual_ip` parameter must be identical in both"
([upstream](https://github.com/ceph/ceph/blob/v20.2.1/doc/cephadm/services/mgmt-gateway.rst#L81-L107));
the gateway's `virtual_ip` without such an ingress refuses at that field, and
the ingress refuses at its own `virtual_ip` when the gateway declares none or
a different address. That ingress runs keepalived only, so it refuses
`frontend_port` and `monitor_port`.

Log collection runs `loki` with one agent, `alloy` or `promtail`, in the
monitoring unit, each on its image authored under `spec.images`. The
selected build's cephadm judges whether it knows each type: normalization runs
the selected image's own `ServiceSpec`, and an unknown type surfaces as
`nativeError` before any write. Ceph daemons reach Loki only once they log to
files (`log_to_file` and `mon_cluster_log_to_file`
([upstream](https://docs.ceph.com/en/latest/cephadm/services/monitoring/))).
The monitoring unit derives both options as `true` when an agent is declared;
they are not authored through `spec.config`. Its
[configuration ownership](ceph.md#resources-readiness-and-access) proves
each write and readback. A unit without an agent owns neither option.

Some native types refuse by type at `service_type`. `crash` is a derived child of the CephCluster
that Bootwright applies on every host through its crash unit (above), so an
authored one would be its second owner (D160, OD25). Tracing (`jaeger-*`, `elasticsearch`),
`node-proxy`, `agent` and `container` are not realized.

## Enrollment continuation

Enrollment commits at these points, each a record on the bootstrap host
written before the effect it fences: E1 `bootstrap~enrollment`, the recovery
scope, before the first host document; E2 `enrollment~attempt~<host>`, the
scope and the host's document, before that document is submitted; E3
`enrollment~complete~<host>`, the same intent, after the readback shows the
host with its exact address and labels; S1 `service~attempt~<key>` before the
services `orch apply`; S2 `service~complete~<key>` after its readback. A host
is `enrolled` when E2 and E3 equal the current intent, `attempted` with E2
alone and `none` without E2; any receipt of another intent refuses
`ownership`, so a changed request never continues. A cluster interrupted while
enrolling (E1 equal to the current scope, the cluster not ready) continues
from these receipts and live proofs: the bootstrap host's state read observes
the cluster, which proves its FSID, that the orchestrator inventory holds only
frozen hosts and that every daemon is one the frozen request places, and names
each non-bootstrap host enrolled whose inventory row has its exact address and
labels and whose MON, MGR and MDS daemons each belong to a service with an S1
record; a read that did not reach the daemon list, such as one a manager
failover cut short, names no host enrolled. A non-bootstrap host whose own stage is `prepared` continues, the next
enrollment submitting or re-proving it; one carrying daemons continues, re-proved
and never re-enrolled, only when that state read names it enrolled; any other
host state (`unclaimed`, `claimed`, or daemons on a host that is not enrolled)
stays unknown and refuses `partial-cluster`. The apply then runs enrollment,
license, devices, OSD preparation and the services calls again, and its
readiness wait; a cluster still not ready after them refuses `not-ready`.

## Host directory ownership

Candidate daemon inventory uses bounded direct filesystem, systemd and Podman
inspection instead of `cephadm ls`, whose inspected logging initialization can
create shared native files. It holds and re-proves protected directory and
metadata bindings, checks the exact original FSID, unit and immutable image,
and projects only existing public daemon fields. The admitted daemon
directory types follow the [daemon-type table](#service-identity-and-references): MON, MGR, OSD, MDS
and ceph-exporter, and the delegated types, crash among them. Beside the daemon
directories, the cluster directory may hold only cephadm's cache binary, its
`config`, `crash` and `removed` directories and the root-owned `selinux`
directory it makes for OSD and ceph-volume containers on an SELinux host.
The FSID directory may also belong to the user of one of its existing
auxiliary-image singleton daemon directories. A holder without such a
directory refuses; while a declared singleton is being created, an unresolved
holder triggers bounded re-observation, never acceptance. The directory must
remain non-link, closed to group/other writes and unchanged in device, inode
and mode across use. A daemon of the exact FSID that cephadm has not yet written unit files for, whose
systemd instance is not yet installed, or whose removed-on-exit container does
not exist is reported not running rather than refused, and while its forking
unit is still starting or stopping its container may run or not. Foreign layouts,
replacement paths, contradictory state, a container without proved unit files
and failed reads refuse. RPM verification disables
verification scripts. These source and boundary proofs do not establish the
complete native touch closure or qualify actual guest/runtime observations;
that evidence remains [B79](milestones/m2.md#b79).

In the host layout, a
listed monitoring singleton's, `mgmt-gateway`'s or a CephSignOn's `oauth2-proxy`'s daemon directory is admitted on a host of its
entry and, as cephadm makes it, may be owned by the user of its own image; it
is still a directory that is not a link and that neither group nor others may
write, re-proved unchanged after use. Its `unit.meta` and `unit.image` keep the
root-or-Ceph-user owner rule, and no other daemon type gains this.

## Hosts, placement and CRUSH

Topology nodes retain `name`, `machineRef`, optional `fqdn` and `labels`,
plus a native `location` map for qualified CRUSH bucket types and
names. `location` retains the native HostSpec spelling and string values.
Host identity and address are derived from the proved Machine/address binding;
the registered hostname must agree with the installed host's native hostname,
and a node's `site` is its Machine's `site`, never authored on the
node ([normalization](api/ceph.md#normalization)). The cluster block and
each resource block read every host's hostname before any effect of their
own; a host that reports another hostname refuses `hostname-mismatch`, whose
native error names the Machine, the reported hostname and the registered one.
The same read proves each host's clock: a host where `timedatectl` does not
report `NTPSynchronized=yes` refuses `time-unsynchronized`, whose native
error names the Machine and the value it reported. Ceph requires SELinux
enforcing the targeted policy on every host: the cluster block, each resource
block and each host block's package step, on every apply before any effect,
and the image's shared-label probe run the read-only proof the
[host SELinux](managed-os.md#host-selinux) preparation ends with, and a host
that does not hold it refuses `selinux-not-enforcing`, whose native error names
the Machine, the first part that does not hold and the host's `selinux`
management; its remedy for an `external` host names the setting to make, and
for a `managed` one the apply that converges it.
Apply sets a provided Machine's hostname when it opts in. A provided
tiebreaker without `spec.os.provided.hostname` refuses
`unsupported-topology` at plan, naming the Machine
([provided hostname](managed-os.md#provided-hostname)). Apply synchronizes its
clock first when it declares `spec.os.provided.ntp`
([provided time synchronization](managed-os.md#provided-time-synchronization)).
The generated native HostSpec is visible as non-secret plan intent. A raw
`service_type: host` entry in `services` refuses because it would create a
second infrastructure owner.

Native [HostSpec location](https://docs.ceph.com/en/tentacle/cephadm/host-management/#setting-the-initial-crush-location-of-host)
describes initial hierarchy placement, not a live hierarchy-edit API: later
changes to it are ignored. Native `host` identity is generated, not
overridden through `location`. Each site is a Machine's `site`,
which names an Environment site. `location` is admitted only on a stretch
topology and names only its failure-domain bucket, whose value is the node's
site ([stretch topology](ceph.md#stretch-topology)); it cannot put the host in
a second site. The enrollment spec adds `root: default` beside it
([activation](ceph.md#stretch-topology)).

Native service placement is the authority for daemon membership. Node labels retain their native meaning; a label named
after a daemon is not a second role declaration.
Reserved labels with orchestration effects require explicit qualification;
a label cannot silently disable owned scheduling or export administrative keys.
A node label is a name of at most 128 characters (letters, digits, `_`, `.`
and `-`, starting with a letter or digit) or `_admin`, the one qualified
[special host label](https://docs.ceph.com/en/tentacle/cephadm/host-management/#special-host-labels):
declaring it is the explicit request that cephadm keep the cluster's
configuration and admin keyring under `/etc/ceph` on that host, so the
cluster can be administered there while the bootstrap host is down. Bootstrap's
`--skip-admin-label` leaves cephadm's distribution rule unset, so the
cluster block sets `orch client-keyring set client.admin label:_admin` once
any node declares the label, and refuses `ownership` for a `client.admin`
rule placed otherwise. Any other
label beginning with `_` refuses at admission.

Placement preserves the provider's qualified native grammar, including
`hosts`, `label`, `host_pattern`, `count` and `count_per_host`. Explicit host
tokens resolve to declared registered hostnames. Executed service placements
refuse tokens carrying a network/address or daemon-name decorator because
those decorations have no realized frozen representation. Pattern matching uses
the registered native hostname, not an unrelated Machine display name.
As in cephadm, `count_per_host` requires `hosts`, `label` or `host_pattern`,
and cannot combine with host tokens that carry a network or daemon name.

Freeze the eligible host set, provider placement constraints and cardinality,
not the instantaneous daemon-to-host assignment. Native placement may move
or restart daemons within that owned set as its qualified HA mechanism needs.
It may not enroll additional hosts, consume additional disks, or escape a
site restriction. The runtime projection bounds selectors to eligible hosts
while retaining native count and placement semantics. If a native mechanism
cannot express or enforce that boundary, refuse that combination with the
unmet constraint; do not silently change its scheduling meaning.

Empty resolved placement, impossible counts, unsupported combinations of
selectors, or missing failure-domain capacity refuse before effects. A host
outage changes observed availability, not desired membership or authorization.
Stretch rules apply to resolved placement, including MON-only tiebreaker
constraints and service-specific data-site counts
([stretch services](ceph.md#stretch-services-and-front-doors)).

## Secret bindings

Native documents contain no secret bytes. `serviceBindings` is an
optional set keyed by `serviceRef`; every entry binds exactly one declared
service and contains a nonempty `secrets` collection. Each `secrets` entry is
the same closed pair used by native resource wrappers:

| Field | Contract |
| --- | --- |
| `path` | Required nonempty JSON Pointer to one confidential leaf of the target's qualified leaf record, relative to the native document root. Exact member names, `~0`/`~1` escapes and qualified array indices only; no wildcards, append token, expressions or parent/root replacement. |
| `secretRef` | Required scalar reference to a declared `Secret` with a type accepted by that target leaf. No literal value, file source, arbitrary part selector, template or transformation expression. |

The collection is a set keyed by path. Duplicate paths, parent/child overlap,
an unsupported path, wrong Secret type or an authored value at the same leaf
refuse. Binding locations are not a generic patch facility. A path may name
a leaf missing from the public payload; the qualified schema determines its
required parents, native type and confidential serialization. Arrays must
already have the addressed structural element; bindings cannot grow arrays or
choose resource identities. Whole-secret documents are not injected into
arbitrary maps.

The core cluster request never carries a binding. Planning routes each
`serviceBindings` entry by its service type to the block that executes it:

| Service type | Executing block | Bound leaves |
| --- | --- | --- |
| `rgw` that a CephObjectGateway binds, and the `ingress` that fronts it | gateway block | its TLS leaves, and the derived LDAP leaves `/custom_configs/0/content` and `/custom_configs/2/content` and the STS key leaf `/spec/config/rgw_sts_key` from the gateway's `authentication`, never a `serviceBindings` entry |
| `grafana`, `snmp-gateway` | monitoring unit | grafana's `/spec/initial_admin_password`; snmp-gateway's `/spec/credentials/` `snmp_community`, `snmp_v3_auth_username`, `snmp_v3_auth_password` and `snmp_v3_priv_password` |
| `mgmt-gateway` | management gateway unit | the gateway's `/spec/ssl_cert` and `/spec/ssl_key` |
| `nvmeof` | nvmeof unit | the five mTLS leaves of the [rows below](#secret-bindings), as effect material |
| `nfs`, and the `ingress` that fronts it | none: the entry refuses at validation as well | — |

Any other entry, and an entry naming a leaf its row does not list, refuses at
planning.

For a native resource wrapper, `spec.secrets` uses this same pair and resolves
paths relative to that resource's `native` payload. No `serviceRef` is needed
there because the resource envelope already identifies the owner. The
CephSMBResource wrapper qualifies these leaves, each taking the value part
of an `opaque` or `token` Secret:

| Resource type | Path | Secret type and part | Required |
| --- | --- | --- | --- |
| `ceph.smb.join.auth` | `/auth/password` | value | required |
| `ceph.smb.usersgroups` | `/values/users/<i>/password` for an existing user `<i>` | value | required for every user |

An authored password at either leaf refuses; binding time refuses
`ceph.secret-invalid` unless the value is one line of 1 to 1024 bytes of UTF-8
text.

This partial cluster binds Grafana's initial password without changing the
native placement or authentication field names:

```yaml
spec:
  services:
    - service_type: grafana
      placement:
        hosts:
          - host-a
      spec:
        anonymous_access: false

  serviceBindings:
    - serviceRef: grafana
      secrets:
        - path: /spec/initial_admin_password
          secretRef: grafana-admin
```

The [native Grafana leaf](https://docs.ceph.com/en/tentacle/cephadm/services/monitoring/#setting-the-initial-admin-password)
receives the validated UTF-8 value of an `opaque` or `token` Secret. Invalid
encoding or provider restrictions refuse before invocation without echoing
the material. The cluster's core services and the Secret declaration are
omitted from this partial example.

The binding registry is fixed per qualified service/resource schema. It names
accepted Secret types, required parts, native encoding, byte bounds and
related-field requirements. For example, the qualified RGW leaves
`/spec/ssl_cert` (the certificate part, chain allowed) and `/spec/ssl_key`
(the private-key part) consume one `tlsCertificate` Secret together. A binding row with a
condition is admitted only on a service that meets it: on a service whose `ssl`
is false or absent, an RGW or RGW-ingress TLS leaf refuses at its `path`, and
on a service without `enable_auth: true`, an nvmeof leaf refuses at its `path`.
The legacy
[`/spec/rgw_frontend_ssl_certificate`](https://docs.ceph.com/en/tentacle/cephadm/services/rgw/#setting-up-https)
leaf refuses because IBM's python3-ceph-common 20.2.1-405 ServiceSpec schema migrates it into those two leaves. NFS services
and the ingress that fronts one take no bindings: NFS over TLS and kmip are
parked by D160 (OD26). The adapter
never guesses from a field's suffix or permits an operator
to splice arbitrary secrets into command arguments or custom config. An
authored `config` or `custom_configs` on an rgw service refuses as on any other
service; the gateway block derives both, with the secret only at its fixed
leaves, from its CephObjectGateway's
[`authentication`](ceph-resources.md#cephobjectgateway-authentication).

The services below bind their credentials and
TLS material through these rows. "Value" means the value part of an `opaque`
or `token` Secret.

| Service | Path | Secret type and part | Pair | Required | Refused |
| --- | --- | --- | --- | --- | --- |
| `rgw` | `/spec/ssl_cert` | `tlsCertificate` certificate (chain allowed) | `/spec/ssl_key` | with `ssl: true`, at `ssl`, unless an ingress fronts the service | unless `ssl: true` |
| `rgw` | `/spec/ssl_key` | `tlsCertificate` private key | `/spec/ssl_cert` | with its pair | unless `ssl: true` |
| `ingress` with an RGW backend | `/spec/ssl_cert` | `tlsCertificate` certificate (chain allowed) | `/spec/ssl_key` | with `ssl: true`, at `ssl` | unless `ssl: true` |
| `ingress` with an RGW backend | `/spec/ssl_key` | `tlsCertificate` private key | `/spec/ssl_cert` | with its pair | unless `ssl: true` |
| `nvmeof` | `/spec/root_ca_cert` | `caBundle` certificate | | with `enable_auth: true` | unless `enable_auth: true` |
| `nvmeof` | `/spec/server_cert` | `tlsCertificate` certificate | `/spec/server_key` | with `enable_auth: true` | unless `enable_auth: true` |
| `nvmeof` | `/spec/server_key` | `tlsCertificate` private key | `/spec/server_cert` | with `enable_auth: true` | unless `enable_auth: true` |
| `nvmeof` | `/spec/client_cert` | `tlsCertificate` certificate | `/spec/client_key` | with `enable_auth: true` | unless `enable_auth: true` |
| `nvmeof` | `/spec/client_key` | `tlsCertificate` private key | `/spec/client_cert` | with `enable_auth: true` | unless `enable_auth: true` |
| `grafana` | `/spec/initial_admin_password` | value | | with `anonymous_access: false`, at that field | |
| `snmp-gateway` | `/spec/credentials/snmp_community` | value | | with `snmp_version: V2c`, at `snmp_version` | unless `snmp_version: V2c` |
| `snmp-gateway` | `/spec/credentials/snmp_v3_auth_username` | `usernamePassword` username | `/spec/credentials/snmp_v3_auth_password` | with `snmp_version: V3`, at `snmp_version` | unless `snmp_version: V3` |
| `snmp-gateway` | `/spec/credentials/snmp_v3_auth_password` | `usernamePassword` password | `/spec/credentials/snmp_v3_auth_username` | with its pair | unless `snmp_version: V3` |
| `snmp-gateway` | `/spec/credentials/snmp_v3_priv_password` | value | | with `snmp_version: V3` and a `privacy_protocol`, at `privacy_protocol` | unless both hold |
| `mgmt-gateway` | `/spec/ssl_cert` | `tlsCertificate` certificate | `/spec/ssl_key` | no: without the pair cephadm generates the certificate | |
| `mgmt-gateway` | `/spec/ssl_key` | `tlsCertificate` private key | `/spec/ssl_cert` | with its pair | |

cephadm reads these credential keys per SNMP version: V2c needs
`snmp_community`, V3 needs the two auth keys and, with a `privacy_protocol`,
`snmp_v3_priv_password` (IBM's `SNMPGatewaySpec.validate`). The two SNMP V3
auth leaves take the username and password parts of one `usernamePassword`
Secret, and each pair of leaves binds one Secret together. A CephSignOn's
oauth2-proxy leaves are its own `spec.secrets`
([CephSignOn](ceph-resources.md#cephsignon)), never `serviceBindings` rows. The
management gateway's ingress takes no binding, because cephadm generates its
keepalived password. Admission checks the leaf, the Secret type, the pairing
and these required and refused conditions, and only for whole documents,
because a later file of partial input may add the binding. Binding time, not
admission, checks the part's byte bound, the UTF-8 encoding of value parts,
and PEM certificate parsing.

Admission validates descriptor/reference types and the native payload with
the declared binding slots. It does not open the secret store. Required native
secret fields are satisfied only by compatible bindings, not by skipping
native validation. Material is bound to one version during authorized
execution and injected only into private, bounded runtime input; serialized
effective YAML, ordinary projection, logs and evidence contain descriptors,
never secret bytes or their hashes. Native tools' secret-bearing responses
are filtered at their output boundary and captured through produced custody
where applicable.

Native generated credentials/certificates are derived confidential outputs,
not an excuse to invent an authored Secret value or a fresh identity on retry.
Each consuming item qualifies their custody and removal. A generated option
conflicting with an authored Secret binding refuses rather than choosing one.
Public access/export remains [B489](milestones/m2.md#b489)'s explicit boundary.

For a generated pool-scoped client, retain the original confidential key and
capabilities before native authorization. Bind its protected file to the
original operation, FSID, bootstrap host and native pool ID with
secret-independent ownership and descriptor metadata. Replays and protected
recapture prove that original file before reading it, then compare the native
principal with the retained material privately. A matching name, replacement
file or key digest does not supply ownership. The lost-reply adoption and the
foreign-principal refusal belong to
[CephClient](ceph-resources.md#cephclient).

## Native preservation, defaults and diagnostics

The common [input grammar](api.md#yaml-streams-and-decoding) still applies,
including the null, alias and duplicate-key prohibitions. No implicit file
include, environment expansion, shell evaluation or template execution is
introduced. A native field that deliberately accepts structured values keeps
those values and types under the pinned native schema.

Compilation preserves the authored native document and outputs deterministic
effective desired state with binding descriptors. The lifecycle separately
freezes its execution projection: resolved eligible hosts, proved devices,
reference-derived names, immutable images, qualified defaults and protected
material slots. It records why any field differs; it never silently drops or
overrides authored data. The effective service list keeps authored order, so
a diagnostic names the authored service; the execution projection orders
services MON, MGR, OSD, then by native service name, so authored order never
changes a frozen request. Binding sets sort by their canonical key; native
ordered lists retain order. Complete-graph validation is independent of
file/document order.

Resolve defaults that affect topology, protection, ports, VRRP ranges,
security, native-generated resources or lifecycle before graph conflicts and
capacity checks. The native schema owns ordinary native defaults; the release
record freezes the effects they imply. Omission, `false`, explicit zero and
an empty collection retain their field-specific meanings; there is no global
"zero means absent" rule.

For every qualified field, B474's ledger identifies one of native preservation,
reference expansion, frozen default, explicit effect restriction or unsupported
capability. A binding-derived native name may be omitted by the operator; if
copied from an existing native file, it must agree with the reference. Resource
bindings supply identity rather than adding an arbitrary override layer.

Unknown native fields, unsupported service types, inline credentials,
conflicting ownership, `unmanaged` owned services and unsafe container/mount
options refuse before registration. Native-valid but unsupported input gets
a different explanation from a schema error. Diagnostics name the cluster or
resource, field/binding path, unmet requirement and correction without echoing
untrusted scalar values. `validate` remains pure; lifecycle support refusal
does not masquerade as a successful deployment.

## Consumer promotion

The native input lives in `bootwright.io/v1alpha1`; no alias version or dual
authoring mode exists. Closed schema, aggregate admission, effective
rendering, diagnostics, runnable examples and tests change together.

| Concern | Native owner |
| --- | --- |
| Daemon membership and placement | Explicit native `services[]` entries (`service_type`, `service_id`, native placement); node labels, Machine/site binding and verified topology stay under `topology`. |
| OSD devices | Native OSD ServiceSpec/DriveGroupSpec, retaining proved data/DB/WAL allocations and encryption intent. |
| Monitoring and management gateway | Native monitoring, management, OAuth and ingress services plus required endpoint/resource and Secret bindings; retention, networks and ports stay in native fields, passwords use bindings. Ingress is optional where the provider permits direct service access. |
| Filesystem MDS | The CephCluster's `mds` service entry owns placement and service spec; rank and standby policy stay on the filesystem, bound by `spec.mdsServiceRef`. |
| RGW | The logical object gateway keeps resource ownership; native RGW/ingress services own daemon config and placement. |
| NFS | Native NFS/ingress services and individually named CephNFSExport resources with native JSON projection. |
| Service identity | Uniqueness by qualified native service name and checked reference type. |

Each consumer's common binding and admission machinery is shared; a family adds
its qualified resource/service fields, projections and effects without
implementing another native-input path. An admitted family whose lifecycle is
not delivered still refuses execution before registration. New resource kinds
are registered with their owning schema change, not accepted as arbitrary
generic objects in advance.

Before each consumer's promotion, freeze the applicable native schema,
binding registry, default ledger, immutable dependencies, ownership and
readiness/removal evidence. In-tree gates include native projection fixtures,
equivalent-intent determinism, wrong-cluster/service/Secret
references, inline-secret refusal, field collision and no-effect tests.
OSD tests additionally prove finite device authorization; HA acceptance proves
rescheduling inside the owned candidate set. Operator qualification follows
the existing M2b to M2e profiles.

## NVMe-oF gateway service

An `nvmeof` service follows the [gateway record](#nvme-of-gateway-record),
which owns its admission rules. Its frozen native document selects exactly one
verified management TLS mode. The authored `images.nvmeof` artifact is required
and frozen by digest (OD28).

For `enable_auth`, all five native leaves are mandatory service bindings
([rows](#secret-bindings)). Only apply borrows these values;
observation uses the retained native service and its verified manager client.
Inline values and verification bypasses are forbidden. `enable_mtls` selects
the native build's managed certificates and takes none of these bindings.
The selected SDK must accept the exact mode before applying the service.
Unsupported build capabilities refuse rather than silently using plaintext.

The registered manager CLI, not an invented command transport, owns the
resource API: `ceph nvmeof gateway info`, `gateway listener_info`,
`subsystem list/add`, `namespace list/add`, `listener list/add` and
`host list/add`. Source registration is `NvmeofCLICommand(DBCLICommand)` in
Ceph's `src/pybind/mgr/dashboard/services/nvmeof_cli.py`, with decorators in
`src/pybind/mgr/dashboard/controllers/nvmeof.py`; JSON models are in
`src/pybind/mgr/dashboard/model/nvmeof.py`. Before effects the worker checks
the actual selected runtime's help for every required command prefix. It
always specifies the frozen group and uses only fixed admitted arguments.
Boolean command arguments use `--flag=true` or `--flag=false`. Namespace
creation explicitly disables image creation, trashing and force; listeners
require native host verification. Per-gateway routing is proved unambiguous
against the native dashboard gateway registry before the client's address
selector runs. No arbitrary CLI, SDK or gRPC invocation is public.
