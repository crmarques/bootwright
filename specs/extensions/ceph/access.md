# Access to a Ceph cluster

- **Extension:** `ceph` (rules `CEPH-n`, codes `ceph.*`)
- **Implements:** the access part of `StorageCluster`
- **Owns:** Logins, dashboard sign-on, listener sources, the SSH sessions of
  cephadm, access facts and access after a reconstruction
- **Related:** [cluster](cluster.md), [build](build.md),
  `trust/access.md`, `trust/secrets.md`,
  `lifecycle/reconstruction.md`
- **Background:** `knowledge_base/ceph/ssh-to-hosts.md`,
  `knowledge_base/ceph/dashboard-sign-on.md`,
  `knowledge_base/ceph/monitoring.md`,
  `knowledge_base/operations/ceph-ssh-trust.md`

## Model

| Term | Meaning |
| --- | --- |
| Eligible manager | A Ceph host that the placement of the `mgr` service selects. |
| Tunnel | The SSH path from a manager to a Ceph host. cephadm opens a session with AsyncSSH, over an OpenSSH hop with pinned host keys. Its files are read-only on each eligible manager. |
| Sign-on | Single sign-on of the dashboard through an `OIDCProvider`, declared in `config.dashboard.oidc`. |
| Listener | A port of the dashboard or of the monitoring stack (the [table](#listener-sources)). |

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Logins | `ceph dashboard ac-user-set-password <user> -i <file>`; `ceph orch prometheus set-credentials -i -`; `ceph orch alertmanager set-credentials -i -`. | [Ceph Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/), [Monitoring services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/) |
| Grafana login (CEPH-48, CEPH-49) | `initial_admin_password` of the `grafana` document; `PUT /api/user/password` of each daemon; `ceph dashboard set-grafana-api-password` | [Monitoring services](https://docs.ceph.com/en/latest/cephadm/services/monitoring/), [Grafana User API](https://grafana.com/docs/grafana/latest/developer-resources/api-reference/http-api/user/), [Manager commands (Reef)](https://docs.ceph.com/en/reef/api/mon_command_api/) |
| Sign-on | The cephadm `oauth2-proxy` service; `ceph dashboard sso enable oauth2`. | [OAuth2 Proxy](https://docs.ceph.com/en/latest/cephadm/services/oauth2-proxy/), [Ceph Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/) |
| Keep the cookies and the role of a client from the dashboard and Grafana (CEPH-170) | `ceph config-key set mgr/cephadm/services/mgmt-gateway/external_server.conf -i <file>`; `ceph orch reconfig mgmt-gateway` | [Custom configuration files](https://docs.ceph.com/en/latest/cephadm/services/monitoring/#using-custom-configuration-files) |
| Suspend and resume the sign-on | `ceph orch rm oauth2-proxy` and, where cephadm left it on, `ceph dashboard sso disable`. Resuming applies the `oauth2-proxy` service and `ceph dashboard sso enable oauth2` again. | [Service management](https://docs.ceph.com/en/latest/cephadm/services/), [Ceph Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/) |
| Limit the listener sources | firewalld: `firewall-cmd --permanent --new-service`, `--new-ipset`, `--add-rich-rule` and `--reload`; `firewall-cmd --remove-rich-rule`, `--delete-ipset` and `--delete-service`; or `firewall-offline-cmd` while firewalld does not run. | [firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html), [firewall-offline-cmd](https://firewalld.org/documentation/man-pages/firewall-offline-cmd.html) |
| Dashboard TLS certificate | `ceph orch certmgr generate-certificates dashboard`; `ceph dashboard set-ssl-certificate` and `set-ssl-certificate-key`, or `create-self-signed-cert`; read back with `ceph config-key get` | [Certificate management](https://docs.ceph.com/en/latest/cephadm/certmgr/), [Ceph Dashboard](https://docs.ceph.com/en/latest/mgr/dashboard/) |
| Redeploy the dashboard daemons | `ceph orch daemon redeploy` and `ceph mgr fail`; the pending action is read with `ceph config-key get mgr/cephadm/host.<name>` | [Manager commands](https://docs.ceph.com/en/latest/api/mon_command_api/), [ceph(8)](https://docs.ceph.com/en/latest/man/8/ceph/) |

A **reason**, such as `fips-policy`, is a fixed word that the message of the
failed step shows.

## Rules

### SSH sessions of the cluster

- **CEPH-72** After a manager restart or failover, cephadm MUST reach every
  managed Ceph host with the cluster credentials, the native SSH configuration
  and OpenSSH. It needs no Bootwright executable and no route to the
  controller. Bootwright MUST configure this, and verify the configuration and
  the read-only files on every eligible manager.
- **CEPH-76** `spec.ssh.keyPairRef` is a cluster key of
  SECRETS-9 and SECRETS-70 (`trust/secrets.md`). When it builds the
  install job, Bootwright MUST compare the key again with the login key of each
  host, also under another Secret name, and refuse an equal one
  (`secrets.value-unfit`).
- **CEPH-77** Bootwright MUST give cephadm only pinned host keys, and MUST
  refuse a destination that the pinned SSH configuration does not name.

### Crypto policy of these sessions

The policy is the crypto policy that the selected Ceph image reports on the
manager host. ACCESS-50 admits the same directives on
the controller.

- **CEPH-91** The SSH configuration that Bootwright sets with
  `ceph cephadm set-ssh-config` MUST carry the `Ciphers`, `MACs` and
  `KexAlgorithms` of the policy. Its `HostKeyAlgorithms` are those of the
  policy, or its `PubkeyAcceptedAlgorithms` when the first is absent.
  Bootwright MUST prove the stored configuration by reading it back with
  `ceph cephadm get-ssh-config` on every eligible manager.
- **CEPH-127** Each of these four lists MUST keep only the names of the policy
  that the image's AsyncSSH reports it implements, in the order of the policy.
  Bootwright MUST record the names that it leaves out in the host evidence.

  | A list | Result |
  | --- | --- |
  | The image cannot report it | Stays at the default of AsyncSSH, except under CEPH-129. |
  | Keeps no name | Refused with `tunnel-algorithms-excluded`; under CEPH-129 with `fips-policy`. |

- **CEPH-128** The OpenSSH hop MUST pin only the algorithms of each pinned host
  key that the list of the policy admits, and refuse with
  `tunnel-host-key-excluded` when none is left.
- **CEPH-129** Where `security.fips.enabled` is `true`, Bootwright MUST refuse
  with
  `fips-policy`, before it writes the tunnel, a manager policy that does not
  state each of the four as an explicit list, a list that the image cannot
  report, and a list that keeps no name.
- **CEPH-130** Bootwright MUST record the narrowing in the journal of the
  cluster before its first `set-ssh-config`. It MUST refuse with `ownership` a
  configured cluster whose journal holds no such record, or one that does not
  match the published files of the tunnel.
- **CEPH-92** Bootwright MUST refuse with `tunnel-identity-excluded`, before it
  writes the tunnel, a cluster key whose type the `PubkeyAcceptedAlgorithms` of
  the policy excludes and, where `security.fips.enabled` is `true`, an Ed25519
  cluster key.

AsyncSSH reads only its own SSH configuration, never the crypto policy of the
host. A host policy can also name an algorithm that the image's AsyncSSH lacks,
such as a newer hybrid key exchange, so Bootwright never gives it such a name.

### Logins

- **CEPH-17** `validate` MUST refuse a `prometheus` or `alertmanager` service
  without `spec.config.monitoringRef`, and a `grafana` service without
  `spec.config.grafanaRef` (`ceph.invalid`).
- **CEPH-46** Bootwright MUST set the password of the dashboard user that the
  Secret of `spec.adminRef` names in `username`, right after
  the bootstrap, before it applies any service.
- **CEPH-47** Bootwright MUST set the Prometheus and Alertmanager logins from
  `spec.config.monitoringRef` before it applies a `mgmt-gateway` service.
- **CEPH-48** Bootwright MUST fill `spec.config.grafanaRef` into the
  `initial_admin_password` of the `grafana` document.
- **CEPH-49** When a new version of one of these Secrets exists, or `adminRef`
  or `monitoringRef` names another Secret, the next `apply` MUST plan an update
  of the cluster that changes the running login in place. An unchanged version
  plans no update.

  | Login | Path of the vendor |
  | --- | --- |
  | Dashboard, `adminRef` | `ceph dashboard ac-user-set-password`, with the value on standard input |
  | Monitoring, `monitoringRef` | `ceph orch prometheus set-credentials -i -` and `ceph orch alertmanager set-credentials -i -` |
  | Grafana, `grafanaRef` | The password change of each Grafana daemon through its HTTP API, the stored `initial_admin_password` of the `grafana` document, and `ceph dashboard set-grafana-api-password` |

- **CEPH-131** Bootwright MUST prove each change by a login or the vendor's
  read-back before it records the new version. It MUST resume an interrupted
  change from the guard that it recorded before the first change.
- **CEPH-132** Bootwright MUST refuse as unverified a `done` cluster whose
  record holds no receipt of one of its logins. Only the first observation
  after the creation records them.

Bootwright leaves no vendor default login in place. To rotate a login, run
`secret generate --renew` or `secret set`, then `apply`. A login Secret that
only its cluster consumes needs no service review. One that another object
also consumes stays under SECRETS-62.

### Sign-on

- **CEPH-18** Where `config.dashboard.oidc` is declared, `validate` MUST refuse
  a cluster without a `mgmt-gateway` service that sets `enable_auth: true`
  (`ceph.invalid`).
- **CEPH-19** `validate` MUST refuse a `config.dashboard.oidc.serviceSpec`
  that holds `client_id`, `oidc_issuer_url` or a secret value: Bootwright fills
  them (`ceph.invalid`).
- **CEPH-50** Where `config.dashboard.oidc` is declared, Bootwright MUST deploy
  an `oauth2-proxy` service on the Ceph hosts of the `mgmt-gateway` service,
  with the issuer and the CA bundle of the `OIDCProvider`, and the members of
  `config.dashboard.oidc.serviceSpec` as they are written.
- **CEPH-51** Bootwright MUST run `ceph dashboard sso enable oauth2` only after
  the `oauth2-proxy` and `mgmt-gateway` services are ready.
- **CEPH-170** Where `config.dashboard.oidc` is declared, Bootwright MUST
  override the template `external_server.conf` of the `mgmt-gateway`. The
  override is the template in the daemon image of the cluster, with these two
  changes and no other. Both stand inside the part of the template that applies
  only while the `oauth2-proxy` runs. So the override can stay while the sign-on
  is suspended, and the local sign-in keeps its cookie. See DEC-234.

  | Location | The gateway sends | Because |
  | --- | --- | --- |
  | The dashboard | An empty `Cookie` header | With OAuth2 the dashboard checks no signature, and takes a cookie `token` before the token of the gateway. So a signed-in user could become administrator with a token that they wrote. |
  | Grafana | `X-WEBAUTH-ROLE` with the fixed role `Viewer` | The template passes on a role that the client sends. |

- **CEPH-171** Before CEPH-51, and in the readiness proof of the sign-on,
  Bootwright MUST read in the running configuration of every `mgmt-gateway`
  daemon the change of the dashboard and, where the cluster has a `grafana`
  service, that of Grafana. While the sign-on is suspended, it reads instead
  that the stored override is the one of CEPH-170. If the template of the image
  does not have the two places in the form that the implementation knows, the
  step MUST fail before the sign-on is on (`sign-on-gateway-template`). No
  release version decides this.
- **CEPH-172** For a cluster with a sign-on, a hop of `ceph-upgrade` MUST make
  the override again from the template of the target image. It checks the form
  of that template before it changes anything, and refuses the hop when it does
  not know it (`sign-on-gateway-template`). The former override stays until
  every manager runs the target image. Then Bootwright writes the new one,
  before it waits for the other daemons: the manager fills the template, and a
  new one may not know a variable of the old text. The hop is complete only
  after CEPH-171.

Who may sign in is decided at the identity provider. Restrict the client there.

### Suspend and resume

- **CEPH-97** While `spec.config.dashboard.oidc.suspended` is `true`, `apply`
  MUST suspend the sign-on without contact with the identity provider and
  without lending a sign-on Secret. It runs `ceph orch rm oauth2-proxy` only
  for the proxy that the sign-on of this cluster applied. A first build with
  `suspended: true` builds the sign-on and suspends it in the same step.
- **CEPH-133** Before any change of a suspension, Bootwright MUST read, on the
  bootstrap Machine, the configuration time of each `mgmt-gateway`, `grafana`,
  `prometheus` and `alertmanager` daemon, and record that baseline. A repeat
  after an interruption MUST use the same baseline.
- **CEPH-134** After the removal, Bootwright MUST wait until all of these hold.
  A wait that ends MUST fail the step and name what it waited for
  (`sign-on-suspend-unproved`).

  1. cephadm lists no `oauth2-proxy` service or daemon.
  2. The manager option `mgr/dashboard/sso_oauth2` reads false. Bootwright runs
     `ceph dashboard sso disable` once if cephadm left it on.
  3. Each daemon of CEPH-133 was configured after its baseline time.
  4. The local sign-in of the dashboard answers through the management gateway
     with the login of `spec.adminRef`.

- **CEPH-98** When `suspended` is `false` or absent again, `apply` MUST resume
  the sign-on. Before any change, every `oauth2-proxy` host reads the discovery
  document of the issuer. While the identity provider does not answer, the step
  fails (`sign-on-provider-unreachable`) and the sign-on stays suspended. Then
  Bootwright applies the same sign-on under CEPH-50 and CEPH-51, lends the
  client and cookie secrets only as SECRETS-3 states,
  and records it active only after its readiness proof.
- **CEPH-99** While the sign-on is suspended, an observation MUST read, without
  contact with the identity provider, that no `oauth2-proxy` service or daemon
  came back and that the single sign-on is off. It MUST report the cluster with
  a note that names the suspension. If either came back, the next `apply` MUST
  plan an update that suspends the sign-on again.

### Listener sources

The dashboard and the monitoring stack listen on every host that runs them,
and cephadm opens their ports in firewalld for every source. While the sign-on
is OAuth2, the dashboard accepts an unsigned token. So a client that reaches
the port of a manager directly can sign in as the administrator: CEPH-173
closes that port. `spec.config.allowedSources` narrows who reaches the other
listeners.

| Listener | Hosts | Ports |
| --- | --- | --- |
| Dashboard | the `mgr` hosts | TCP 8443 |
| Prometheus manager module | the `mgr` hosts | TCP 9283 |
| `prometheus` | its hosts | TCP `port` of its service, else 9095 |
| `alertmanager` | its hosts | TCP `port` of its service, else 9093; TCP and UDP 9094 |
| `grafana` | its hosts | TCP `port` of its service, else 3000 |
| `mgmt-gateway`, front | its hosts | TCP `port` of its service, else 443 |
| `mgmt-gateway`, internal | its hosts | TCP `internal_port` of its service, else 29443 |

| Source set | Holds | Applies with a `mgmt-gateway` | Applies without one |
| --- | --- | --- | --- |
| Client | The entries of `spec.config.allowedSources`, every address that the Machine of a Ceph host declares, and the addresses of the controller | to its front port | to every listener |
| Internal | The addresses of the Ceph hosts and of the controller, and the virtual IP of the `mgmt-gateway` and of its ingress | to every other listener | to none |

So with a `mgmt-gateway`, a client reaches the dashboard and the monitoring
stack only through the gateway.

- **CEPH-100** Where `spec.config.allowedSources` is declared, `validate` MUST
  refuse (`ceph.invalid`) an entry that is neither a CIDR with a nonzero prefix
  length nor a Machine that declares an address. It MUST also refuse an
  installed Ceph host that runs a listener of the table and whose `MachineOS`
  does not enable the firewall.
- **CEPH-101** Where `spec.config.allowedSources` is declared, Bootwright MUST,
  on each Ceph host that runs a listener, make firewalld reject the ports of
  each listener from every source outside its source set, in every zone,
  permanently and at runtime. Per source set it MUST use these parts:

  | Part | Holds |
  | --- | --- |
  | One firewall service | Those ports. The owner mark of the cluster in its description. |
  | One IP set per address family | Those sources. The owner mark in its description. |
  | One rich rule per zone and family | Rejects the service from sources outside the set. |

- **CEPH-135** Bootwright MUST read these parts back. It MUST NOT accept any
  traffic itself, and MUST NOT change another firewall service, IP set, zone
  entry or rule. The SSH rule stays as the installer wrote it.
- **CEPH-102** On a Ceph host of CEPH-101, the host step MUST refuse before any
  change of the firewall when firewalld does not run (`listener-firewall`), and
  MUST NOT start firewalld. It MUST also refuse a service or IP set of the same
  name without the owner mark.
- **CEPH-103** Bootwright MUST record, per Ceph host, a receipt of the
  narrowing that it proved. When the declared narrowing of a host differs from
  its receipt, or an observation finds a part of CEPH-101 missing or different,
  the next `apply` MUST plan an update that narrows or widens only the hosts
  concerned, and MUST NOT refuse it. A host without a narrowing and without a
  receipt plans nothing.
- **CEPH-173** Where `config.dashboard.oidc` is declared without
  `spec.config.allowedSources`, Bootwright MUST do CEPH-101 for the listener
  "Dashboard" alone, with the source set "Internal". This counts as a declared
  narrowing for CEPH-100, CEPH-102, CEPH-103, CEPH-135 and CEPH-136, on the
  `mgr` hosts only. It stays while the sign-on is suspended. With or without
  `allowedSources`, Bootwright MUST have proved the narrowing of that listener
  on every `mgr` host before CEPH-51. See DEC-238.
- **CEPH-136** The removal of the cluster MUST remove, on each Ceph host and
  before `cephadm rm-cluster`, every rule, IP set and service of CEPH-101 that
  has its owner mark, through `firewall-offline-cmd` while firewalld does not
  run.

Without `spec.config.allowedSources`, Bootwright writes no listener rule but the
one of CEPH-173. The other listeners stay reachable from every source that the
host firewall and the openings of cephadm admit. The rules only narrow; what
cephadm opens stays cephadm's.

### Sessions and names

- **CEPH-137** For ACCESS-25, the implementation MUST
  name the cephadm administrator host as the administration member.
  `cluster rsh` and `cluster exec` without `--node` use it.
- **CEPH-138** The implementation MUST list no client program. So
  `cluster client` is refused for a Ceph cluster with `access.not-applicable`
  (ACCESS-28).
- **CEPH-139** For SERVICES-24, the name of an
  object gateway MUST resolve to every virtual IP of each ingress that fronts
  its service, whether the ingress gives `virtual_ip` or `virtual_ips_list`.

### Access facts

- **CEPH-80** When Bootwright verifies an object of this table, it MUST record
  these facts under STATE-81. An empty
  cell is an absent member. The fingerprint is that of the leaf certificate
  that the proof read.

  | Kind | `name` | `value` | `detail` | `fingerprint` | `secret` |
  | --- | --- | --- | --- | --- | --- |
  | `StorageCluster` | `dashboard` | URL | `reachable` or `unreachable` | leaf certificate | `spec.adminRef` |
  | `StorageCluster` | `monitor`, one per monitor | monitor address | host that it runs on | | |
  | `StorageCluster` | `adminCommand` | prefix of `cluster exec` that runs `ceph` as the administrator | | | |
  | `StorageCluster` with a `mgmt-gateway` | `monitoring` | management gateway URL | `reachable` or `unreachable` | leaf certificate | `spec.config.monitoringRef` |
  | `ObjectGateway` | `objectGateway` | endpoint URL | `reachable` or `unreachable` | leaf certificate | |
  | `StorageResource` of the type `nfsExport` | `nfs` | `nfs://` endpoint of its service | the service | | |

- **CEPH-140** The `adminCommand` MUST run on the bootstrap Machine with the
  configuration and keyring that Bootwright keeps there. The `nfs` endpoint
  MUST be the virtual IP and port of the ingress, else the virtual IP of the
  service, else each placement host, at the port of the service (default 2049).

### After a reconstruction

- **CEPH-141** After `recovery reconstruct --from-git`, Bootwright reaches a
  Ceph cluster only through its hosts: with the saved lifecycle key pair
  (`secret set`) and after `machine trust`. The operator stores the saved admin
  keyring with `secret set --of StorageCluster/<name>`. Until then the cluster
  MUST stay `unknown`. Then Bootwright MUST verify the mark and the identity
  before it takes the cluster back (`lifecycle/safety.md`).
- **CEPH-142** A Ceph user cannot carry an owner mark. After a reconstruction
  it is `foreign`: its object MUST be blocked, and Bootwright MUST NOT remove
  it. A person removes it with the vendor tool; then `apply` creates it again.

## Kinds

- `StorageCluster`
- `StorageCluster/implementation.yaml`
