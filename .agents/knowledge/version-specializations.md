# Version specializations

The catalog of every deviation from a component's general flow, and of the
cases deliberately kept general. The rule is owned by
[architecture](../../specs/architecture.md#implementations-and-version-variation)
(D162): one general flow per component, and a small specialization only
where the general flow is known to fail on an artifact that lacks or has a
provable capability. Rows are tested scope, never approved versions
([release qualification](../../specs/ceph-coverage.md#release-qualification)).
The catalog records no version pairing or compatibility rule between
components, and choosing versions is the operator's responsibility (D163).
A registry and this page are kept equal by `TestDocsVersionSpecializationCatalogMatchesRegistries` in
`test/architecture`, which `make docs-check` runs. A registry is any tracked
Python or Go source outside the tests that constructs a `Specialization`; the
test finds each one by that constructor, and the registry column names it. The ids a run applied
appear in the refusal coordinate, in the `specializations` member of the Ceph
core and ceph-host block evidence, and on the full `cluster info` line.

Path abbreviations in the code and test cells: `P/` is
`ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/`
and `T/` is
`ansible/collections/ansible_collections/bootwright/core/tests/unit/plugins/module_utils/`.

## Active specializations

One row per registry record. The first four are one root cause: IBM Storage
Ceph `20.1.0-221` is not an IBM licensing build, so its cephadm and MGR lack
the licensing, opt-out Call Home and sudo-hardening mechanics the `20.2.x`
builds carry. The fifth is a `20.2.x` workaround. The monitoring row recognizes
one exact qualified native source contract; a byte change, even one retaining
the defect, leaves the fact unknown. The two gateway rows instead witness their
defects on exact template anchors, because the run's own image could not be
read; any other shape leaves a fact unknown or false. Each fact below is derived
from the bytes of an artifact the operation has already frozen and proved; the
release label and the image tag key nothing.

| id | registry | component | when | builds matched / not matched | kind | seam to variant | why | general flow on matched builds | evidence | code | test |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `ceph-bootstrap-without-license-flag` | P/native_specializations.py | ceph-cephadm (host RPM zipapp) | `host-cephadm.license-flag` is False | matched `20.1.0-221.el9cp`; not matched `20.2.1-405.el9cp`, `20.2.2-349.el9cp`, `20.2.2-349.el10cp` | workaround | `ceph.bootstrap.license-flag` to `omit` | The bootstrap parser of `20.1.0-221` does not declare `--automatically-accept-license`, and cephadm parses strictly. | Cannot have completed: cephadm exits 2 on the unrecognized option before any effect. | [cephadm-20.1.0-221.el9cp RPM](https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64/cephadm-20.1.0-221.el9cp.noarch.rpm) sha256 `af0e7053c765de766abb3c81991cfa31af425c1cfca31985320b4623afe75a45`; its `/usr/sbin/cephadm` zipapp sha256 `8898bc07ddb5a44684cfd3b4e5681dae6cd1b62d242cebe4a565cc6512f5b33e`; `__main__.py:5559` bootstrap parser, `:5781` its last IBM option `--enable-ibm-call-home`, `:6050` strict `parse_args`, no `--automatically-accept-license` anywhere; `20.2.1-405` declares it at `:6454` (RPM sha256 `7acf50c99cf3263c64a103476dcf67a3fd93a7b918472db7df660541ea987287`, zipapp sha256 `027222324b11d1af53b72b4ebb17134f58e477f63c39e9d07be40ba1fc2aabc1`), `20.2.2-349.el9cp` at `:6557` (RPM sha256 `1d323901a72b7b56554278f31b53e0400c8b14382daf22efdbdb2f94644a4994`, zipapp sha256 `381a5d2e5b3332f7604de0e7f9118ced26ffeae6e21b07372835a4d2a05c5bfc`); declared-name lists `T/data/cephadm_declared/20.1.0-221.el9cp.json`, `20.2.1-405.el9cp.json`, `20.2.2-349.el9cp.json`, `20.2.2-349.el10cp.json` | P/native_specializations.py (record); P/ceph_tunnel_staging.py `bootstrap_argv` (seam `ceph.bootstrap.license-flag`); wiring in P/ceph_native.py `Worker.__init__`, `verified_tool` and `image_payload` | T/test_native_specializations.py (detector, selection and every signed build's list); T/test_ceph_tunnel_staging.py `test_every_twenty_two_build_keeps_todays_bootstrap_argv`, `test_a_twenty_one_host_cephadm_bootstraps_without_the_license_flag`, `test_an_unanchored_host_cephadm_keeps_the_general_license_flag`; T/test_ceph_tunnel_native.py `test_a_twenty_two_host_cephadm_bootstraps_with_todays_argv`, `test_a_twenty_one_host_cephadm_bootstraps_without_the_license_flag_and_continues_to_capture` |
| `ceph-mgr-without-license-contract` | P/native_specializations.py | ceph-image (MGR modules, image cephadm payload) | `image-cephadm.ibm-build` is False | matched `20.1.0-221` payload; not matched the `20.2.1-405`, `20.2.2-349.el9cp` and `20.2.2-349.el10cp` payloads | workaround | `ceph.mgr.license-contract` to `absent` | `20.1.0-221` has no IBM build mode, so `orch accept-license` is an invalid MGR command and `IBM_LICENSE_NOT_ACCEPTED` never exists or clears. | Cannot have completed: enrollment fails on the invalid command, and readiness would wait on a license key that is never written. | Signed zipapp (sha256 `8898bc07ddb5a44684cfd3b4e5681dae6cd1b62d242cebe4a565cc6512f5b33e`) has no `cephadmlib/override_vars.py`; the `20.2.1` and `20.2.2` zipapps hold it with line 1 `IBM_BUILD = True`, read through `cephadmlib/context.py:17-20`, gating `orch accept-license` at `__main__.py:3445-3447` (`20.2.1`, only with the auto-accept flag) and `:3534-3535` (`20.2.2`, always). MGR side from the SRPM [ceph-20.1.0-221.el9cp.src.rpm](https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/source/ceph-20.1.0-221.el9cp.src.rpm) sha256 `36703945be8e34502496362957ee9a03f7e98b2a327b0971dc0090a21f346652`, downstream changes archive: `src/pybind/mgr/orchestrator/module.py` has no `orch accept-license` (0 hits in 2617 lines; registered at `20.2.1` line 2668 and `20.2.2` line 2773, followed by the IBM Call Home commands `orch enable-call-home` and `orch accept call-home-enabled` at 2677 and 2686, and at 2782 and 2791) and `src/pybind/mgr/cephadm/module.py` has no `IBM_LICENSE_NOT_ACCEPTED` (`20.2.2` lines 5248-5288). Read from signed artifacts, not from the entitled image | P/native_specializations.py (record); P/ceph_native.py `Worker.enroll` and `Worker.observe_cluster` (seam `ceph.mgr.license-contract`) | T/test_native_specializations.py; T/test_ceph_bootstrap_finalization.py `test_a_manager_without_the_license_contract_enrolls_without_accepting_a_license`, `test_an_ibm_or_unknown_manager_still_accepts_its_license_at_enrollment`; T/test_ceph_core.py `test_a_manager_without_the_license_contract_is_ready_without_license_keys`, `test_the_managers_own_license_check_still_blocks_a_cluster_without_the_contract` |
| `ceph-call-home-opt-in` | P/native_specializations.py | ceph-cephadm and ceph-image | `host-cephadm.call-home-opt-out` is False and `image-cephadm.ibm-build` is False | matched `20.1.0-221`; not matched the three `20.2.x` builds | behavior | `ceph.call-home-model` to `opt-in` | Call Home on `20.1.0-221` is opt-in (`--enable-ibm-call-home` plus customer identity) and its MGR lacks the commands the `20.2.x` opt-out flow drives. | Cannot have completed: with `enabled` the first `orch enable-call-home` is an invalid command; with `disabled` the general `--disable-ibm-call-home` is an undeclared option, refused before any effect. | Zipapp sha256 `8898bc07ddb5a44684cfd3b4e5681dae6cd1b62d242cebe4a565cc6512f5b33e`: `__main__.py:2795-2830` `verify_call_home_settings` requires contact identity only with `--enable-ibm-call-home`, `:2864-2866` skips the integration otherwise and `:2870-2884` enables `call_home_agent` only when enabled; `20.2.x` declares `--disable-ibm-call-home` (`:6449` in `20.2.1-405`, zipapp sha256 `027222324b11d1af53b72b4ebb17134f58e477f63c39e9d07be40ba1fc2aabc1`; `:6552` in `20.2.2-349`), runs `orch enable-call-home` (`:3157`, `:3246`) and sets `call_home_needs_acceptance` (`:3506-3508`, `:3594-3596`); MGR `orchestrator/module.py:2677-2703` (`20.2.1`) from the SRPM sha256 `4f17060f724aa5b1fd06e4c915b3db376c8062c99d5e583c01f723a7333651d4`, absent in `20.1.0-221` (SRPM sha256 `36703945be8e34502496362957ee9a03f7e98b2a327b0971dc0090a21f346652`) | P/native_specializations.py (record); P/ceph_native.py `Worker.require_call_home_path` (in `claim` and P/ceph_native_bootstrap.py `Bootstrap.tunnel_bootstrap`) and P/ceph_tunnel_staging.py `bootstrap_argv` (seam `ceph.call-home-model`) | T/test_native_specializations.py; T/test_ceph_tunnel_native.py `test_claim_refuses_an_unqualified_call_home_path_before_any_cluster_marker`, `test_a_twenty_one_manager_is_configured_without_pre_steps_or_any_call_home_step`, `test_an_enabled_call_home_agent_on_an_opt_in_manager_is_drift`; T/test_ceph_bootstrap_finalization.py `test_disabled_call_home_has_no_step_marker_or_effect_on_any_model_and_proves_its_module_off`, `test_enabled_intent_on_an_opt_in_manager_keeps_the_general_call_home_step`; T/test_ceph_tunnel_staging.py `test_disabled_call_home_passes_the_opt_out_flag_except_on_an_opt_in_build`; T/test_ceph_core.py `test_an_enabled_call_home_agent_on_an_opt_in_cluster_is_drift`; T/test_ceph_bootstrap_recovery.py `test_a_refusal_before_the_attempt_record_continues_under_a_corrected_selection` |
| `ceph-set-user-without-pre-steps` | P/native_specializations.py | ceph-image (MGR modules, image cephadm payload) | `image-cephadm.ssh-user-setup` is False | matched `20.1.0-221` payload; not matched the `20.2.1-405`, `20.2.2-349.el9cp` and `20.2.2-349.el10cp` payloads | workaround | `ceph.mgr.set-user-pre-steps` to `absent` | `cephadm set-user` of `20.1.0-221` has no `--skip-pre-steps` because it has no pre-steps, so the extra argument is rejected. | Cannot have completed: the MGR command parser rejects the undeclared option (`EINVAL`) before any effect. | SRPM [ceph-20.1.0-221.el9cp.src.rpm](https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/source/ceph-20.1.0-221.el9cp.src.rpm) sha256 `36703945be8e34502496362957ee9a03f7e98b2a327b0971dc0090a21f346652`, changes archive `src/pybind/mgr/cephadm/module.py:1353-1355` `set_ssh_user(self, user)`; `20.2.1` `:1506-1507` and `20.2.2` `:1574-1575` `set_ssh_user(self, user, skip_pre_steps=False)` running sudo hardening unless skipped (`20.2.2` `:1587`); the `20.2.x` cephadm zipapps add the `setup-ssh-user` and `prepare-host-sudo-hardening` subcommands, absent from the `20.1.0-221` zipapp (sha256 `8898bc07ddb5a44684cfd3b4e5681dae6cd1b62d242cebe4a565cc6512f5b33e`) | P/native_specializations.py (record); P/ceph_native_bootstrap.py `Bootstrap.configure_values`, the `set-user` command tuple (seam `ceph.mgr.set-user-pre-steps`) | T/test_native_specializations.py; T/test_ceph_tunnel_native.py `test_a_twenty_two_manager_receives_set_user_with_skip_pre_steps`, `test_a_twenty_one_manager_is_configured_without_pre_steps_or_any_call_home_step`, `test_an_unanchored_image_payload_keeps_skip_pre_steps` |
| `ceph-bootstrap-license-call-continues` | P/native_specializations.py | ceph-cephadm (host RPM zipapp) | `host-cephadm.bootstrap-license-call` is True | matched `20.2.1-405.el9cp`, `20.2.2-349.el9cp`, `20.2.2-349.el10cp`; not matched `20.1.0-221.el9cp` | workaround | `ceph.bootstrap.license-call-refusal` to `continue-seed` | The bootstrap of the IBM `20.2.x` builds calls `orch accept-license --image`, which the MGR refuses with `no hosts defined` on the zero-host seed after the seed exists; the exact owned seed continues in the same apply. | Bootstrap exits 1 after the seed exists; the attempt record and the seed remain and the next apply continues them at stage `seed` (no version move). | RPM [cephadm-20.2.1-405.el9cp](https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64/cephadm-20.2.1-405.el9cp.noarch.rpm) sha256 `7acf50c99cf3263c64a103476dcf67a3fd93a7b918472db7df660541ea987287`, zipapp sha256 `027222324b11d1af53b72b4ebb17134f58e477f63c39e9d07be40ba1fc2aabc1`, the call at `__main__.py:3445-3447`; RPM [cephadm-20.2.2-349.el9cp](https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64/cephadm-20.2.2-349.el9cp.noarch.rpm) sha256 `1d323901a72b7b56554278f31b53e0400c8b14382daf22efdbdb2f94644a4994`, zipapp sha256 `381a5d2e5b3332f7604de0e7f9118ced26ffeae6e21b07372835a4d2a05c5bfc`, the call at `__main__.py:3534-3535`; the output shape `cephadmlib/call_wrappers.py:280-310` and `cephadmlib/logging.py:118-160`; the MGR refusal `src/pybind/mgr/cephadm/serve.py:2696-2703` (`20.2.2` source RPM, changes archive); the committed lists `T/data/cephadm_declared/20.1.0-221.el9cp.json`, `20.2.1-405.el9cp.json`, `20.2.2-349.el9cp.json`, `20.2.2-349.el10cp.json`. The live operation is unqualified, so no operation id is cited | P/native_specializations.py (record, fact `host-cephadm.bootstrap-license-call`); P/ceph_tunnel_staging.py `license_call_refusal`; P/ceph_native.py `Worker.command` (`recover`), P/ceph_native_bootstrap.py `Bootstrap.tunnel_bootstrap` and `Bootstrap.license_call_continues` (the one consult of the seam) | T/test_native_specializations.py `test_bootstrap_license_call_true_on_an_ibm_build_that_lists_it`, `test_twenty_two_shaped_artifacts_keep_the_general_flow_but_continue_the_license_call_refusal`; T/test_ceph_tunnel_staging.py `test_the_ibm_license_call_refusal_is_recognized_exactly`; T/test_ceph_bootstrap_finalization.py `test_ibm_license_call_refusal_continues_the_owned_seed_in_the_same_apply` |
| `ceph-monitoring-plaintext-exporters` | P/native_specializations.py | ceph-image monitoring templates and service discovery | `image-monitoring.blanket-https-scrapes` is True | matched the six source fingerprints from `20.2.1-405.el9cp`; other bytes unknown | workaround | `ceph.monitoring.scrape-template` to `plaintext-exporters` | The secure template selects HTTPS for plaintext metrics, discovery includes keepalive-only ingress, and HAProxy gates its exporter on unset statistics. | Can complete deployment with unhealthy scrapes; the current core request freezes the corrected monitoring sources. | Immutable `cp.icr.io/cp/ibm-ceph/ceph-9-rhel9@sha256:8dae4b5b8f07c7fa95bd1d68b22d4c1dd4c2d323d533d807dc1ceae4e329cb7f`; source locations and fingerprints below; [native template overrides](https://docs.ceph.com/en/tentacle/cephadm/services/monitoring/#using-custom-configuration-files) | P/ceph_monitoring_template.py `QUALIFIED`, `blanket_https`, `desired`, `corrected`; P/ceph_native.py `Worker.__init__` wires the confined source getter | T/test_ceph_monitoring_template.py; T/test_native_specializations.py |
| `ceph-gateway-grafana-sessions` | P/native_specializations.py | ceph-image management gateway templates | `image-gateway.grafana-unrouted` is True, each template then corrected only when it witnesses its own defect | matched both templates of `20.2.1-405.el9cp`, `v9.9.1-25074` and `v9.9.2-26947` (rhel10); other shapes unknown or false | workaround | `ceph.gateway.grafana-route` to `host-and-affinity` | Without an oauth2-proxy the gateway proxies `/grafana` with `Host: grafana_servers`, which Grafana's CSRF check refuses as `origin not allowed`, and balances the Grafanas round-robin while each keeps its own sessions. | Can complete with Grafana sign-in refused through the gateway. An automation fix: no intent, digest or contract moves, so it reaches a gateway block this build runs, including a continued operation whose gateway block has not completed ([continuation](continuation-after-a-fix.md#rule)). | `/usr/share/ceph/mgr/cephadm/templates/services/mgmt-gateway/nginx.conf.j2:45-51` sha256 `589d8e1a802b0d1adb26d27ccff99cb7cfd67d3c36de027ab06730a261f2f990` and `external_server.conf.j2:117-147` sha256 `fec000edde5fba3db28f953601188f87c6a4a3ae2a4e237ceacbb59807cba444`, identical in the three builds; [Grafana behind the gateway](ibm-ceph-monitoring.md#grafana-behind-the-gateway) | P/ceph_monitoring_template.py `gateway_witness`, `grafana_unrouted`, `gateway_plans`, `routed_upstream`, `routed_location`; P/ceph_native.py `Worker.__init__` wires the confined source getter | T/test_ceph_gateway_grafana_routes.py; T/test_native_specializations.py |
| `ceph-gateway-sign-on-headers` | P/native_specializations.py | ceph-image management gateway templates | `image-gateway.sign-on-forwarded` is True, each line then corrected only when it witnesses its own defect | matched `external_server.conf.j2` of `v9.9.1-25074` and `v9.9.2-26947` (rhel10); other shapes unknown or false | workaround | `ceph.gateway.sign-on-headers` to `gateway-identity` | With an oauth2-proxy the gateway forwards the client's cookies to the dashboard, which in OAuth2 mode reads a `token` cookie before the gateway's `X-Access-Token` and decodes it unverified, and sends Grafana the client's own `X-Auth-Request-Role` header as its role. | Completes with any signed-in user able to act as the dashboard's local `admin` and to choose their Grafana role. An automation fix: no intent, digest or contract moves, and a gateway without an oauth2-proxy keeps the Grafana routes' override bytes ([continuation](continuation-after-a-fix.md#rule)). | `/usr/share/ceph/mgr/cephadm/templates/services/mgmt-gateway/external_server.conf.j2:78-113` (dashboard) and `:117-147` (Grafana, the role line at `:135`), sha256 `fec000edde5fba3db28f953601188f87c6a4a3ae2a4e237ceacbb59807cba444`, identical in both builds; [IBM Ceph sign-on](ibm-ceph-sign-on.md) | P/ceph_monitoring_template.py `sign_on_witness`, `gateway_facts`, `gateway_corrections`, `gateway_plans`, `cleared_cookie`, `viewer_role`; P/ceph_native.py `Worker.__init__` wires the confined source getter | T/test_ceph_gateway_sign_on_headers.py; T/test_native_specializations.py |

### Record notes

What each variant does at its seam, and where control returns to the general
flow. These headings are the anchors of the ids above.

#### ceph-bootstrap-without-license-flag

The bootstrap argument vector omits `--automatically-accept-license`. The next
line is the general flow, which proves the seed exactly as for any build.

#### ceph-mgr-without-license-contract

Enrollment skips `orch accept-license` and readiness treats the license as not
applicable. The MGR's own `IBM_LICENSE_NOT_ACCEPTED` health check stays the
safety net: a wrongly chosen variant on a build that has the contract is still
blocked by it.

#### ceph-call-home-opt-in

The Call Home path is checked in the cluster block's claim, before the cluster
is claimed but after the ceph-host blocks ran from the frozen input. A wrong
`callHome` is therefore an input change: destroy the operation, update the
context and apply again. On this model `disabled` is the native default, so
`bootstrap_argv` omits the general flow's `--disable-ibm-call-home`, which this
parser does not declare. `enabled` refuses `call-home-unqualified` because
Bootwright does not model the contact identity that enabling needs. The
[storage API](../../specs/api/ceph.md) owns the realization.

`disabled` is the same on both variants after bootstrap: `initialize_call_home`,
`configure_call_home` and `accept_call_home` do not apply, and the worker proves
that `call_home_agent` is not enabled. The general flag is the signed `20.2.1-405`
and `20.2.2-349` zipapps' own (`action='store_true'`, help suppressed), tested at
three points: `verify_call_home_settings` is skipped, `apply_call_home_settings`
returns before `orch enable-call-home`, and `call_home_needs_acceptance` is never
set (`20.2.2` `__main__.py:3319-3322`, `:3240-3242`, `:3594-3596`; `20.2.1`
`:3230-3232`, `:3152-3153`, `:3507`). `call_home_agent` is not an always-on
module, so it stays off. An anchored host parser that lacks the flag while the
image is an IBM build refuses `native-option-undeclared` before the bootstrap
attempt record.

#### ceph-set-user-without-pre-steps

The MGR `set-user` command is sent without `--skip-pre-steps`. The key is
causal: a payload without the `setup-ssh-user` subcommand cannot run pre-steps,
so omitting the option causes no host sudoers effect, provided the parser is
anchored. An unanchored or unreadable parser makes the fact unknown, and
unknown keeps `--skip-pre-steps`.

#### ceph-tunnel-setters-store-only

Not a specialization: the four cephadm SSH settings the tunnel configures
behave alike on every tested build, so their reissue-idempotent fence
([bootstrap and enrollment fences](../../specs/ceph-native-api.md#bootstrap-and-enrollment-fences))
is general. In the MGR module source of `20.1.0-221` (`module.py` sha256
`1f9b4f4b3d1dbfb27fda5e627f979125f56080b6641fa2c746da1c3f95156eed`),
`20.2.1-405` (`fe45b0e9d91cb57cdf3a109322ba11a355119d812dabe941ef112dbfbdadceec`)
and `20.2.2-349` (`b676526e41cefef386f3c6ca86a8e06ac9eda654bbae129da64edc5d4e4730ca`),
`set-priv-key`, `set-pub-key` and `set-ssh-config` (`20.2.2` `:1497-1507`,
`:1510-1519`, `:1412-1423`; `20.1.0` `:1277-1288`, `:1290-1299`,
`:1207-1218`) answer "value unchanged" for an equal value and otherwise call
`_validate_and_set_ssh_val` (`20.2.2` `:1397-1408`, `20.1.0` `:1192-1204`),
which stores the config-key, reloads the MGR's SSH configuration and checks a
connection only when the host inventory is nonempty. `set-user`
(`20.2.2` `:1574-1601`, `20.1.0` `:1353-1370`) stores `ssh_user` the same way
and rewrites the stored `ssh_config` `User` line to the same user, which is
idempotent too; on `20.2.x` without `--skip-pre-steps` its pre-steps
(`_setup_user_on_all_hosts`, `20.2.2` `:1345-1359`) loop over the host
inventory and skip an empty one. So with no orchestrator host a repeat stores
the same values and reaches no host; the reissue guard requires that empty
inventory.

#### ceph-bootstrap-license-call-continues

A bootstrap that exits 1 at the provider's license call on the zero-host seed
continues in the same apply. The worker recognizes exactly that refusal in the
bootstrap's private native output, never in the published or redacted cause,
proves the exact owned seed as the next apply would, and then runs the general
capture of the bootstrap outputs. Any other failure, an unproved seed or an
unknown fact keeps the failed native command and its attempt record, and the
next apply's continuation proves the same seed.

#### ceph-monitoring-plaintext-exporters

The source getter uses the existing confined executor on the held immutable
image, without mounts or network. Raw source has its own bounded parser;
zipapp detectors retain their argparse anchor. The selected variant inserts
target relabels into the packaged Prometheus template and a metrics-only
HAProxy conditional when `enable_stats` is unset or false. The original HAProxy
statistics and authentication block stays byte-identical. Exact service names come
from the general frozen ingress map, so later ingress deployment is covered.
Unknown or changed source bytes keep the native variant. Ownership and replay
are outside this seam, as [monitoring templates](../../specs/ceph.md#monitoring-scrape-templates)
requires; the existing default flow could complete, so this delivery moves
the core contract version.

The immutable artifact above holds these SHA-256 source fingerprints. Paths
are image paths; no provider source bytes are shipped in the repository.

| Source | SHA-256 |
| --- | --- |
| `template` | `4d2df8cb2afdcd35de5da1bb25c83fbc01649d6f1bd93e1f961a337922cefbbb` |
| `discovery` | `0c059d38817e0955f1a20b4b160e4d8aa011169c439ba136aad142ee4cdb2915` |
| `serviceSpec` | `9bf96caa421d680b3bd550897ddc8490309a83b8aa870c4a2b6e5d6621f11dde` |
| `haproxy` | `5f5142705ab6daf20c822115baae6ac4f447dec3edf4a765e967688f63e0f0f9` |
| `nfs` | `df37113bb7cf533a997060597a5674f2573ea93f5c4d88740ef04626dd9defdb` |
| `smb` | `aba61b29639d66c731d24d1e349eee7972ad810f3d67799d4b723266fc01a4ab` |

The `SOURCES` table in P/ceph_monitoring_template.py owns the fixed paths.
The native Prometheus template's scrape loop applies `scheme: https` whenever
`security_enabled`; the SDK defaults ingress `monitor_ssl` to false, and the
HAProxy template only adds TLS to the statistics bind when that flag is true.
Its exporter line is inside the `enable_stats` block, while the SDK defaults
that option to unset. The correction adds an exporter line only for a mapped
ingress when native statistics are disabled; it enables no statistics UI.
The NFS and SMB service renderers configure plaintext metrics. Discovery
labels ingress targets with the native `ingress` service name and does not
exclude keepalive-only services. These facts qualify this exact source
contract, not another build sharing its release label.

#### ceph-gateway-grafana-sessions

The same confined getter reads the two gateway templates (`GATEWAY_SOURCES` in
P/ceph_monitoring_template.py) from the held image, and each template has its
own witness: `upstream grafana_servers` names no balancing directive, and
`location /grafana` opens with its `proxy_pass` and sets Host only inside its
one `{% if enable_oauth2_proxy %}` branch. A fixed template is False and an
absent, repeated or nested anchor is unknown; either keeps that native
template. The fact is True when either template witnesses its defect. The
variant then inserts one `ip_hash;` line into a witnessed upstream and one
`{% if not enable_oauth2_proxy %}` Host line into a witnessed location; every
other byte stays native, and an image that fixed one template keeps the
other's correction. Ownership, the deployed-file proof and the one
reconfigure are outside this seam, as
[Grafana routes](../../specs/ceph.md#grafana-routes) requires. The records
are named after their override keys in the declared attempt and completion
families, so no intent, digest or execution contract moves and the record
continues a live operation, as the
[continuation rule](continuation-after-a-fix.md#rule) states.

| Source | SHA-256 | Anchor lines |
| --- | --- | --- |
| `nginx` (`nginx.conf.j2`) | `589d8e1a802b0d1adb26d27ccff99cb7cfd67d3c36de027ab06730a261f2f990` | 45-51 |
| `external` (`external_server.conf.j2`) | `fec000edde5fba3db28f953601188f87c6a4a3ae2a4e237ceacbb59807cba444` | 117-147 |

The digests identify the read bytes only; the witness never compares them.

#### ceph-gateway-sign-on-headers

The source getter and parser are the Grafana routes' own: one read of the two
gateway templates gives both facts, each from its own witnesses, so either
record is selected independently. Its seam is consulted only for a unit that
declares an oauth2-proxy. The dashboard witness needs `location /` to open
with its `proxy_pass`, set no Cookie header and hold the template's one
`X-Access-Token` line inside its one unnested oauth2-proxy branch; the role
witness needs `location /grafana` to hold the template's one
`$http_x_auth_request_role` role line there and no other role line. A role
line taking no client header, or a set Cookie header, is False; any other
shape is unknown; either keeps that line native. The variant inserts
`proxy_set_header Cookie "";` after the `X-Access-Token` line and replaces the
role line with `proxy_set_header X-WEBAUTH-ROLE "Viewer";`, the latter only
for a unit that fronts Grafana. Both join the Grafana routes' host correction
in the one `external_server.conf` override, so ownership, the deployed-file
proof and the one reconfigure are the
[Grafana routes](../../specs/ceph.md#grafana-routes) protocol, as
[gateway sign-on headers](../../specs/ceph.md#gateway-sign-on-headers) states.

### General topology rule (OpenShift)

The one rule of a Go-owned component. It is not a specialization: it applies
to every release minor, and no per-minor record exists. Decided in D162 clause
(c). A per-minor installer difference is either absorbed by this rule, the
installer judging the release, or detected at plan from the operation's frozen
installer artifact, as
[architecture](../../specs/architecture.md#implementations-and-version-variation)
requires of every fact; admission never keys a record on the authored release
label.

| id | registry | component | rule | read from | code | test |
| --- | --- | --- | --- | --- | --- | --- |
| `openshift-general-topology` | none | openshift-installer | master counts 1, 3, 4, 5 for every minor without a specialization; the installer judges the release | `openshift/installer` agent control plane, release-4.21 [installconfig.go lines 217-232](https://github.com/openshift/installer/blob/release-4.21/pkg/asset/agent/installconfig.go#L217-L232), [lines 234-263](https://github.com/openshift/installer/blob/release-4.21/pkg/asset/agent/installconfig.go#L234-L263); release-4.22 [lines 220-305](https://github.com/openshift/installer/blob/release-4.22/pkg/asset/agent/installconfig.go#L220-L305); release-4.23 [lines 220-305](https://github.com/openshift/installer/blob/release-4.23/pkg/asset/agent/installconfig.go#L220-L305) | `internal/containercluster/openshift/topology.go` `generalTopology`, consulted by `validateTopology` | `internal/containercluster/openshift/admission_test.go` `TestTopologyAppliesTheGeneralRuleToEveryReleaseMinor`, `TestTopologyAdmitsOnlyTheControlPlaneCountsItsReleaseAccepts`, `TestTopologyTableMatchesSpec`, `TestEveryExampleReleaseHasATopologyRow` |

## Seams

A seam is one named decision point in a general flow with a closed set of
variants, one of them general. The code asks the seam and never branches on a
version. A refusal seam is one whose variants change which intents the adapter
admits; what such a variant may refuse is owned by
[architecture](../../specs/architecture.md#implementations-and-version-variation),
and the `refusal` column below marks each one. The Call Home case is owned by
D162 clause (b) and the [storage API](../../specs/api/ceph.md).

| seam | variants | general | refusal | call sites |
| --- | --- | --- | --- | --- |
| `ceph.monitoring.scrape-template` | `native`, `plaintext-exporters` | `native` | no | P/ceph_monitoring_template.py `desired` |
| `ceph.gateway.grafana-route` | `native`, `host-and-affinity` | `native` | no | P/ceph_monitoring_template.py `gateway_corrections` |
| `ceph.gateway.sign-on-headers` | `native`, `gateway-identity` | `native` | no | P/ceph_monitoring_template.py `gateway_corrections` |
| `ceph.bootstrap.license-flag` | `pass`, `omit` | `pass` | no | P/ceph_tunnel_staging.py `bootstrap_argv` |
| `ceph.mgr.license-contract` | `ibm`, `absent` | `ibm` | no | P/ceph_native.py `Worker.enroll`, `Worker.observe_cluster` |
| `ceph.call-home-model` | `opt-out`, `opt-in` | `opt-out` | yes | P/ceph_native.py `Worker.require_call_home_path`; P/ceph_tunnel_staging.py `bootstrap_argv` |
| `ceph.mgr.set-user-pre-steps` | `skip`, `absent` | `skip` | no | P/ceph_native_bootstrap.py `Bootstrap.configure_values` |
| `ceph.bootstrap.license-call-refusal` | `fail`, `continue-seed` | `fail` | no | P/ceph_native_bootstrap.py `Bootstrap.license_call_continues` |

## Decided general

Cases examined and kept in the general flow. Do not re-propose them as
specializations without new evidence. Each line names the case and links the
page that owns its reasoning.

| Case | Owner |
| --- | --- |
| A version gate on the AsyncSSH release, removed in favor of a behavioral proof | [SSH SDK and provider imports](ibm-ceph-version-constraints.md#ssh-sdk-and-provider-imports) |
| The `accept-license` call differing between `20.2.1` and `20.2.2` | [Bootstrap license call](ibm-ceph-version-constraints.md#bootstrap-license-call-and-diagnostics) |
| `--skip-prepare-host`, never passed | [Bootstrap container-engine initialization](ceph-native-pull-boundaries.md#bootstrap-container-engine-initialization) |
| The `rhel9` versus `rhel10` container repository and cephadm's default image | [Current authored example](ibm-ceph-version-constraints.md#current-authored-example) |
| The `20.2.2` relative `cephadm.utils` imports of the MGR SSH layer | [Provider runtime and package imports](ibm-ceph-native-ssh.md#provider-runtime-and-package-imports) |
| Listener address reuse across AsyncSSH `2.13.2` and `2.17.0` | [Listener replacement](ibm-ceph-native-ssh.md#listener-replacement-and-socket-reuse) |
| `ACCEPT_EULA` and the license package, one value satisfying every hook | [Package acquisition](ibm-ceph-package-acquisition.md) |
| The cephadm-ansible release suffix `.el9cp` | [Authored cephadm-ansible RPM release](ibm-ceph-package-acquisition.md#authored-cephadm-ansible-rpm-release) |
| Hard-linked crypto-policies files and the sshd include layout | [Guest facts after the solve](ibm-ceph-package-acquisition.md#guest-facts-the-packages-phase-meets-after-the-solve) |
| Output-shape unions (`config-key get` newline, `orch ls` sentinel, Podman inspect shapes) | [Tool output shapes](ibm-ceph-live-host-facts.md#tool-output-shapes) |
| MGR restarts, readiness budgets and health ceilings | [Timing and health](ibm-ceph-live-host-facts.md#timing-and-health) |
| Dashboard endpoint and port publication | [Dashboard ports](ceph-dashboard-port-publication.md) |
| Whether a build's cephadm knows the `loki`, `alloy` or `promtail` service type: normalization runs the selected image's own `ServiceSpec`, and an unknown type surfaces as `nativeError` before any write | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| Auxiliary image selection is not a version specialization; its contract belongs to B479 | [B479](../../specs/milestones/m2.md#b479) |
| The default package repository `rhel9`, a source default | [Storage API](../../specs/api/ceph.md) |
| The selected image's OpenSSH default host-key list and its crypto policy's `+`, `^` and `-` `HostKeyAlgorithms` forms, evaluated generally by the tunnel's per-host intersection | [Network, remote systems, and privilege](../../specs/security.md#network-remote-systems-and-privilege) |
| Native transport stays refused; no specialization lifts it | [Release qualification](../../specs/ceph-coverage.md#release-qualification) |
| The zone pools and placement shape a build's `zone get` reports: a subset of the planned derived and declared pools is accepted, a pool outside them refuses, `placement_pools` reads as a list or a mapping | [CephObjectGateway field record](../../specs/ceph-resources.md#cephobjectgateway-field-record) |
| A build's `orch ls --export` keeps a gateway service's inline `ssl_cert` and `ssl_key` or omits both: either is accepted when the stored leaves equal the bound ones, and the served leaf's SHA-256 is the postcondition | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| The NFS export and CephFS CephClient readback: `fs subvolume getpath` prints the path with or without one trailing newline, `nfs export info` reads `{}` for an absent pseudo path, and the filtered readback projection, never the apply's answer alone, is the postcondition | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| The S3 key pair `radosgw-admin user create` generates (20 characters of `0-9A-Z` and 40 of `A-Za-z0-9` at `v20.2.1`) and the members `user info` adds: Bootwright retains any key of 1 to 128 visible ASCII characters other than `&`, `<` and `>` and proves only the members it froze, so no build's key format or user shape is pinned | [CephObjectUser field record](../../specs/ceph-resources.md#cephobjectuser-field-record) |
| The bucket ID and the other members `bucket stats` prints, and RGW's S3 error documents: Bootwright records any bucket ID of 1 to 256 characters of `A-Za-z0-9_.:-`, proves only the bucket's name, tenant, owner, zone group and recorded ID, and reads only an error's `Code` and `Message`, so no build's ID format or stats shape is pinned | [CephObjectBucket field record](../../specs/ceph-resources.md#cephobjectbucket-field-record) |
| Whether a build's NFS manager reads an RGW export's S3 keys on update or requires the stored pair: at `v20.2.1` an add reads the user's first key itself and an update must carry the stored pair unchanged; the worker sends the user's one key pair, which equals the stored one, on an update only, and either rule accepts that | [CephNFSExport field record](../../specs/ceph-resources.md#cephnfsexport) |
| Whether a build's cephadm opens daemon ports in firewalld: upstream opens each daemon's TCP endpoints in the default zone and never VRRP; the ingress check reads the zone's runtime state before effects instead | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| The SMB resource readback: a build's `smb show` answers one named resource itself or in a `resources` list, may emit or omit unset optional leaves, may spell placement hosts as names or host objects and may add leaves Bootwright does not author; every admitted leaf after the manager's defaults, every refused leaf unset and every password masked is the postcondition | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| A build's `orch ls --export` keeps a monitoring service's bound credential leaves (grafana `initial_admin_password`, snmp-gateway `credentials`) or omits them: either is accepted when the stored leaves equal the bound ones at apply | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| Whether a build's cephadm renders oauth2-proxy with `ssl_insecure_skip_verify` or mounts its `custom_configs`: the deployed container's arguments, environment, mounted `--config` file and CA mount, read on its host after the apply, are the postcondition | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| A build infers the management gateway's `certificate_source` (`inline` with bound leaves, `cephadm-signed` without) and may keep or omit the leaves in `orch ls --export`: normalization runs the selected image's own `ServiceSpec`, and the served leaf's SHA-256 is the postcondition | [Resources, readiness and access](../../specs/ceph.md#resources-readiness-and-access) |
| `imageDigestSources[].sourcePolicy` is rendered exactly when authored and the installer judges the release | [B724](../../specs/milestones/m3.md#b724) |
| Disk encryption renders only `none`, `all`, `masters` and `workers`, the selectors the installer's validation accepts in the 4.20 to 4.23 branches read (RV R6:C13); the installer judges the release | [B720](../../specs/milestones/delivered.md#x302--two-isolated-environments-on-one-node) |

## Adding a specialization

Evidence first, then at most four touch points, usually three.

0. Reproduce the difference against the real artifact and record the evidence:
   URL and sha256, file and line, or the live operation id. Then decide general
   first: can the general flow absorb it safely, as a union of output shapes
   with a postcondition or as a behavioral probe? If yes, fix the general flow,
   add a Decided general row and stop.
1. Registry: add the record. Add a fact detector only when no existing fact
   discriminates, and a variant only when no existing one fits. A newly read
   build also gets its committed declared-name list in
   `T/data/cephadm_declared`, before its first run.
2. Call site, only for a new variant or seam: one branch at the seam, reviewed at
   the reasoning tier. A seam never sits in trust, host-key, signature,
   redaction or credential code.
3. Unit test: the detector over a minimal archive built in the test, with and
   without the feature, plus the build's name list; never commit provider
   bytes. Also test the selection and the call-site behavior.
4. Catalog row, including the general-flow column. If the general flow could
   have completed the step on a build the record matches, the change also moves
   the implementation version
   ([continuation](continuation-after-a-fix.md#rule)).

Then `make build`; the operator runs `bootwright apply --stage <same>`, which an
agent only proposes and runs when the owner asks ([AGENTS.md](../../AGENTS.md)).
Gates are `make focus` while iterating, `./scripts/ansible-check --suite units`,
`make docs-check` and `make check` before integration.
