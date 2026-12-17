# Knowledge index

These observations are reproducible from the current packages and example.
They describe offline evidence. Consult the linked contract for required
behavior and the [backlog](../../BACKLOG.md) for outstanding live checks.

| Symptom or search term | Start here |
| --- | --- |
| ACM, `multicluster-engine`, `approve`, missing Subscription in a render | [The approval target comes from an operator](acm-subscription.md) |
| Ceph dashboard `alg: none`, forged token, direct port 8443, `JwtManager.decode` | [The dashboard accepts an unsigned token](ceph-forged-dashboard-token.md) |
| FDF, `ceph-details`, `pending`, missing `details`, `unknown` after export | [A user exists but the export is missing](ceph-export.md) |
| GitLab `Running`, Owner token, Ingress, failed engine fetch | [Readiness and publication evidence](gitlab-readiness.md) |
| `shop`, Namespace, `platform-apps`, AppProject denies a kind | [The namespace belongs to another layer](delegated-namespace.md) |

## Ceph

| Symptom or search term | Start here |
| --- | --- |
| Image pull `EOF`, `502` on a blob, signature lookaside error, repeated `Accept`, `--cert-dir` | [A native image pull fails at the broker](ceph-image-pull-broker.md) |
| `pinging container registry ... EOF`, `native-timeout` after enrollment, repeated `pull` in `cephadm.log`, `registryProxy`, proxy-only host | [A Ceph pull fails or hangs behind a proxy](ceph-pull-through-a-proxy.md) |
| `known_hosts=None`, AsyncSSH, `ProxyCommand`, `GSSAPIKeyExchange`, `EADDRINUSE`, tunnel, route probe | [Native cephadm SSH does not verify host keys](ceph-native-ssh-tunnel.md) |
| Dashboard port missing, `mgr fail`, `mgr services`, manager redeploy, `last_refresh`, `host.<name>;0` | [The dashboard port is missing after a manager redeploy](ceph-dashboard-port-publication.md) |
| `not-removed`, `rm-cluster`, destroy stops on a host without a manager, FSID files again | [A cleaned Ceph host holds FSID files again](ceph-removal-with-a-live-manager.md) |
| `ceph orch ls` shows unmanaged `mon` or `mgr`, `--export`, `unmanaged: true` | [A bootstrap daemon shows up as an unmanaged service](ceph-inferred-unmanaged-services.md) |
| `mgmt-gateway`, `standby@mgmt-gateway`, `origin not allowed`, oauth2-proxy, `sso enable oauth2`, forged `token` cookie, `X-WEBAUTH-ROLE` | [The management gateway misroutes or trusts the wrong caller](ceph-gateway-and-sign-on.md) |
| `admin`/`admin`, `get-credentials`, `set-credentials`, Grafana password, `CephMgrPrometheusModuleInactive`, `ports@mgr`, 9283 | [Monitoring logins default to admin, one manager not scraped](ceph-monitoring-logins-and-ports.md) |
| `host not found in upstream`, `CEPHADM_FAILED_DAEMON`, `getent ahosts` | [A daemon dies with `host not found in upstream`](ceph-peer-host-names.md) |
| `Malformed input [buffer:3]`, `aes256k`, `cephx-policy`, key type | [A client reports `Malformed input` for a CephX key](ceph-cephx-key-types.md) |
| Stretch mode, `enable_stretch_mode`, CRUSH bucket, `getcrushmap`, tiebreaker, `crush_location` | [A stretch cluster enables with every OSD outside both sites](ceph-stretch-crush-facts.md) |
| `native-refusal:packages`, `ACCEPT_EULA`, comps `DOCTYPE`, `gpg-pubkey`, `cephadm-ansible` not found | [The first Ceph package call refuses before it solves](ceph-package-acquisition.md) |
| RGW LDAP, `@USERNAME@`, `rgw_sts_key`, bind password, `ceph orch redeploy` | [A changed bind password or STS key does not reach a running gateway](ceph-object-gateway-secrets.md) |
| `IBM_LICENSE_NOT_ACCEPTED`, `no hosts defined`, `mon_config_key_max_entry_size`, FIPS `md5` | [Licence acceptance returns success but is not stored](ceph-licence-acceptance.md) |
| `spec.auxiliaryImages`, disconnected site, haproxy, keepalived, `latest` tag | [A disconnected site cannot pull a Ceph auxiliary image](ceph-auxiliary-images.md) |
| `--format json` blank line, `lsblk` `FSTYPE`, `--rm` containers, host offline status -1, `ENOTSUP` after module enable | [A Ceph read refuses on output the fixture never produced](ceph-host-tool-output.md) |
| `StorageCluster`, `ocs-operator`, `ImportScheduled`, `controller-publish-secret`, NooBaa `x509`, exporter exit 0 | [Data Foundation attached but storage does not work](data-foundation-external-ceph.md) |

## Controller, runner and CLI

| Symptom or search term | Start here |
| --- | --- |
| A failed or `unknown` step after an `ansible/` fix, "do I destroy?", `apply.replan-required`, `partial-cluster` | [A fix to a failed or unknown step does not need a destroy](continuation-after-a-fix.md) |
| `EEXIST`, `ExclusiveResource`, two steps write one name, claim, throttle | [Steps that run together collide on a name](parallel-steps-share-names.md) |
| `until` fails at the first attempt, `timeout:`, rc `-9`, ssh `retries`, `ConnectionAttempts` | [An Ansible wait retries once](ansible-retries-and-timeouts.md) |
| `no_log`, `VALUE_SPECIFIED_IN_NO_LOG_PARAMETER`, `********`, `censored`, `failed_when: false` | [A secret or an empty result where `no_log` should hide or inform](ansible-no-log-output.md) |
| `argument_specs`, `tasks_from`, `Validating arguments against arg spec`, `__ansible_unsafe` | [A role entry point runs unvalidated](ansible-role-argument-specs.md) |
| Ansible run cancelled, orphan worker, `SIGUSR2`, subreaper | [A cancelled Ansible run leaves workers running](ansible-worker-session-isolation.md) |
| Passes on tmpfs, fails on btrfs, `os.listdir(fd)` empty, `st_dev`, "directory was replaced" | [A directory proof fails only on btrfs](directory-checks-on-btrfs.md) |
| `access.host-key-excluded`, `access.crypto-policy-invalid`, FIPS SSH, `ssh -F`, `HostKeyAlgorithms`, `ssh-keyscan` | [An SSH session offers an algorithm the crypto policy forbids](ssh-client-crypto-policy.md) |
| `HTTPS_PROXY` lost under `sudo`, `SETENV`, `NAME=value`, `/proc/<pid>/exe`, `sudo -l` usage | [A proxy variable does not reach the elevated process](sudo-environment-assignments.md) |
| `[RUNNING]` row with an empty `attempt-*.output`, `-u -I -B`, buffered output | [A running step's output file stays empty](adapter-output-live-retention.md) |
| Install looks hung, `await-installation`, a poll takes its whole budget, observation says `done` early | [A managed installation looks hung or completes on weak evidence](installation-completion-proof.md) |
| Progress rows repeat, smear or overwrite the transcript, stale meter after Enter | [The live progress area grows lines](terminal-progress-redraw.md) |

## OpenShift

| Symptom or search term | Start here |
| --- | --- |
| FIPS, `openshift.fips-key-incompatible`, `diskEncryption`, proxy, `imageDigestSources`, `--icsp-file`, `manifests`, chrony pool, `additionalNTPSources` | [An agent install input does not do what its name suggests](openshift-agent-install-inputs.md) |
| `bootstrap process timed out`, `Waiting for all hosts to be ready`, stranded `Joined` host, exit code 5, CSR approval | [An agent install waits for an hour or never starts](openshift-agent-install-waits.md) |
| `metadata.json`, empty cluster id, `auth/kubeconfig` rewritten, `MAX_KUBECONFIG`, truncated kubeconfig | [The installer's kubeconfig changes under the identity check](openshift-agent-work-area.md) |
| `kubeadmin`, `system:admin`, ten-year certificate, named serving certificate, kubeconfig CA | [The administrator kubeconfig is long-lived and its CA changes](openshift-agent-admin-kubeconfig.md) |
| `Only platform none and external`, `apiVIPs`, `loadBalancer.type`, keepalived, `nmap` | [A platform or virtual address is refused by the installer](openshift-agent-vips-and-platforms.md) |
| `nmstatectl gc`, `networkConfig`, bond, `rootDeviceHints`, `machines.disk-ambiguous`, TPM clear | [A node's network or root disk is not what the installer was given](openshift-agent-host-networking.md) |
| KubeVirt `runStrategy`, `bootOrder`, `406 Not Acceptable`, `disk.EnableUUID`, vSphere ISO boot | [An agent ISO does not boot or join on a virtual machine](virtual-agent-node-boot.md) |
| `oc debug node`, `systemctl reboot`, node reboots repeatedly, `bootID` | [A node reboots again and again after a debug-pod reboot](openshift-node-reboot-from-a-debug-pod.md) |
| A string read as a number, `y` as `true`, `to_installer_yaml`, `UnmarshalStrict`, hostname `1e3` | [A string the installer reads as a number or a boolean](installer-input-yaml-scalars.md) |
| `startingCSV`, `RequiresApproval`, `UpgradePending`, `ResolutionFailed`, `olm.maxOpenShiftVersion`, `CatalogSource` priority | [An OLM install approves the wrong plan or never moves](olm-exact-install-approval.md) |
| `uid` precondition, `oc delete --raw`, `managedFields`, `observedGeneration`, `resource mapping not found`, node taint patch | [An object is not proven ours, or a delete removes the wrong one](oc-cluster-objects.md) |
| MetalLB, `IncorrectMetalLBResourceName`, `L2Advertisement`, `routingViaHost`, address does not answer | [A MetalLB address does not answer on OpenShift](metallb-on-openshift.md) |
| CUDN, `Localnet`, NNCP, NAD `SyncError`, `physicalNetworkName`, `probeConfiguration`, `allow-extra-patch-ports` | [A localnet secondary network does not reach the outside](ovn-localnet-secondary-networks.md) |
| `MultiClusterHub`, `mce-subscription-spec`, `cannot delete MultiClusterHub`, `RequirementsNotMet`, `local-cluster` | [An ACM hub install stalls, is refused or will not delete](acm-hub-install.md) |
| `ArgoCD` phase `Pending`, `GitopsService`, `Forbidden` on a CRD, `managed-by`, `DISABLE_DEFAULT_ARGOCD_INSTANCE` | [The GitOps engine is not ready, is not allowed or fights another tool](openshift-gitops-and-argocd-handoff.md) |
| `gitlab-operator-kubernetes`, `chart version not supported`, `webhook-server-cert`, `configureCertmanager`, object storage buckets | [A GitLab operator install is refused, stuck or leaves objects behind](gitlab-operator-on-openshift.md) |

## Machines, installers and managed services

| Symptom or search term | Start here |
| --- | --- |
| Erase worker `worker-unreachable`, `%pre` never returns, `base64: not found`, `systemd.zram=0`, empty console | [An erase or installer image boots but its worker never answers](installer-runtime-boot-limits.md) |
| `rhsm --server-hostname`, `not-satellite:`, `katello-rhsm-consumer`, `server.prefix`, `releasever`, `Error setting up software source` | [An installer registers with a Satellite and fails or runs unverified code](anaconda-satellite-registration.md) |
| Inventory image size, `mkksiso`, `xorriso -rm_r`, `unsquashfs` `File exists`, `empty.sshd` | [The inventory image build exhausts scratch space or a tool refuses](discovery-media-space.md) |
| nginx `getgrnam("default")`, squid `400`, dnsmasq `host-record`, chrony `:123`, `Entrypoint`, `Type=notify` | [A managed service container starts but does not serve](managed-service-container-runtimes.md) |
| `nft -f -` exits 0 with no table, SELinux `iptables_t`, `unknown flag: --signature-policy` | [A host command succeeds or fails for the wrong reason](host-command-gotchas.md) |

Keep one durable lesson per page. Record the symptom, affected implementation,
evidence, implication and limits. Link the code and controlling specification.
Use synthetic examples and omit private operational data. Correct or retire
the page when its evidence changes.
