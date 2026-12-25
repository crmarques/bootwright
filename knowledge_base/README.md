# Knowledge base

What we learned and do not want to learn again: how products and tools really
behave, what went wrong and why, and why Bootwright is designed as it is. What
Bootwright must do is in the [specs](../specs/README.md). When the two
disagree, the specs decide, and one of them has to be corrected.

Search this page for an error text or a symptom, then read that one note. If
nothing fits, search the notes for a short part of the text, because lines wrap:
`grep -rniF '<text>' knowledge_base`.

| Folder | Holds |
| --- | --- |
| [Ansible](#ansible) | How Ansible itself behaves in the work of Bootwright. |
| [Ceph](#ceph) | Ceph, IBM Storage Ceph and Data Foundation. |
| [Controller](#controller) | The Linux host where Bootwright runs: SSH, `sudo`, files, processes, terminal. |
| [GitOps](#gitops) | Git servers and GitOps engines. |
| [Machines](#machines) | Hypervisors, hardware controllers, operating system installs. |
| [OpenShift](#openshift) | Install, operators, networks, fleets. |
| [Services](#services) | DNS, time, proxy, registries, web server, load balancer. |
| [Operations](#operations) | Guides for people who design and run a platform. |
| [Decisions](#decisions) | Choices that had real alternatives, and why the others were rejected. |

## Ansible

| Note | Search words |
| --- | --- |
| [A cancelled Ansible run leaves workers or commands running](ansible/cancelled-run-leaves-processes.md) | cancel or Ctrl-C leaves ansible workers, orphan module processes, process group, PR_SET_CHILD_SUBREAPER, SIGUSR2, TaskQueueManager |
| [Ansible renders the strings of an `--extra-vars` file as templates](ansible/extra-vars-are-templates.md) | --extra-vars @file rendered as template, trusted_as_template, __ansible_unsafe, __ansible_vault, __ansible_type, template injection |
| [A module that reads its own source fails with a syntax error](ansible/module-source-from-a-zip.md) | `inspect.getsource`, module utilities from a ZIP, `linecache`, U+2028, invalid Python only in the forked worker |
| [`no_log` prints a secret, or hides a word that is no secret](ansible/no-log-and-censored-results.md) | no_log, censored result prints a secret, `********-foreign`, `VALUE_SPECIFIED_IN_NO_LOG_PARAMETER`, `Unable to access the file`, stdout_callback, looped hidden task, failed_when_suppressed_exception |
| [A wait in Ansible retries once, never shrinks, or leaves a process behind](ansible/retries-and-timeouts.md) | until retries once, `An 'until' expression failed.`, timeout: leaves the process running, GNU timeout rc -9, ssh retries repeat a command, ANSIBLE_SSH_RETRIES, ssh exit 255 |
| [A role entry point runs unchecked, or refuses a field that nobody sent](ansible/role-argument-specs.md) | argument_specs, validate_argument_spec, `Validating arguments against arg spec`, tasks_from with .yml, required accepts empty, type error prints a secret |

## Ceph

| Note | Search words |
| --- | --- |
| [A client reports `Malformed input [buffer:3]` for a CephX key](ceph/cephx-key-types.md) | `Malformed input [buffer:3]`, `aes256k`, `monclient: keyring not found`, `insecure key type ("aes") not allowed`, `auth_allowed_ciphers` |
| [With OAuth2 sign-on the dashboard accepts an unsigned token](ceph/dashboard-sign-on.md) | unsigned JWT, `alg: none`, dashboard administrator, `mgmt-gateway`, `Login failed - origin not allowed`, `Error parsing Prometheus Alertmanager response`, oauth2-proxy `EPERM` |
| [Data Foundation is attached to external Ceph, but storage does not work](ceph/data-foundation-external.md) | ODF / Fusion Data Foundation external mode, `failed to get controller publish secret`, `Both [name and namespace] must be specified`, exporter exits 0, `no matches for kind "StorageCluster"`, NooBaa `x509`, `dial tcp <mgr>:9283: i/o timeout` |
| [A gateway or monitoring daemon dies with `host not found in upstream`](ceph/host-names.md) | `host not found in upstream`, `CEPHADM_FAILED_DAEMON`, name resolution on Ceph hosts |
| [A disconnected or proxy-only site cannot pull a Ceph image](ceph/images-and-registries.md) | `pinging container registry ...: EOF`, `i/o timeout` on `cephadm pull`, proxy-only host, disconnected site, auxiliary image, `podman-auth.json`, `502` on a blob |
| [Licence acceptance returns success but the cluster is not accepted](ceph/licence-and-call-home.md) | `IBM_LICENSE_NOT_ACCEPTED`, `mon_config_key_max_entry_size`, `Error EINVAL: no hosts defined`, MD5 on FIPS, `CHA_ERROR_SENDING_REPORT` |
| [Monitoring logins default to admin, and manager ports go missing](ceph/monitoring.md) | `admin`/`admin`, `get-credentials`, Grafana password, dashboard port missing, `CephMgrPrometheusModuleInactive`, firewalld, `mgr services` |
| [A changed bind password or STS key does not reach a running gateway](ceph/object-gateway.md) | LDAP bind password, `rgw_ldap_secret`, `rgw_sts_key`, `@USERNAME@`, `custom_configs`, `CEPHADM_INVALID_CONFIG_OPTION`, `ceph orch redeploy` |
| [The Ceph packages refuse to install on a real host](ceph/packages.md) | `ACCEPT_EULA`, `<!DOCTYPE comps`, `rpmkeys --checksig`, `cephadm-ansible` not found, `userdel -r cephadm`, crypto-policies hard link |
| [A Ceph read fails on output that a test double never produced](ceph/reading-tool-output.md) | `ENOENT` "No orchestrator configured", `ENOTSUP`, blank line before a value, `lsblk`, exit 125, `host is offline`, keepalived disabled, unmanaged service nobody applied |
| [A cleaned Ceph host holds files of the FSID again](ceph/removal.md) | `rm-cluster` leaves files of the FSID, second destroy passes, `/tmp/cephadm-<fsid>` |
| [cephadm's own SSH does not verify host keys or follow the crypto policy](ceph/ssh-to-hosts.md) | AsyncSSH, `known_hosts=None`, `StrictHostKeyChecking`, `GSSAPIKeyExchange`, FIPS algorithms, ProxyCommand, `registry-login` password on the command line |
| [Stretch mode enables with every OSD outside both sites](ceph/stretch-clusters.md) | stretch mode, OSDs outside both sites, short host name, CRUSH bucket, tiebreaker, `set_location`, `getcrushmap`, `--yes-i-really-mean-it` |

## Controller

| Note | Search words |
| --- | --- |
| [A directory check fails only on btrfs](controller/directory-checks-on-btrfs.md) | Passes on tmpfs, fails on btrfs, `os.listdir(fd)` empty, `rewinddir`, `st_dev` changes after reboot, subvolume, "directory was replaced" |
| [The output file of a running step stays empty until the step ends](controller/output-of-a-running-tool.md) | output file empty while the step runs, no live log, block buffering, display.py no flush, python -u, PYTHONUNBUFFERED ignored with -I |
| [Steps that run together collide on names that no need orders](controller/parallel-steps.md) | `EEXIST`, `O_EXCL`, two parallel steps write one name, claim, `ExclusiveResource`, `.rgw.root`, `ceph mgr module enable` restarts the manager, staging name disappears |
| [An SSH client loses or overrides the system crypto policy](controller/ssh-client-crypto-policy.md) | `access.host-key-excluded`, `access.crypto-policy-invalid`, FIPS SSH, `ssh -F`, `HostKeyAlgorithms`, `PubkeyAcceptedAlgorithms`, `rsa-sha2-512`, `ssh-keyscan` |
| [`sudo` drops a proxy variable, or refuses to set it](controller/sudo-environment-assignments.md) | `HTTPS_PROXY` lost under `sudo`, `env_reset`, `SETENV`, `NAME=value`, `sorry, you are not allowed to set the following environment variables`, `/proc/<pid>/exe`, `sudo -l` usage text, `http.Transport` without proxy |
| [A live progress area grows lines, overwrites text or leaves a stale row](controller/terminal-output.md) | progress rows repeat every second, smeared rows, stale meter after Enter, terminal resize, wrapped row, cursor movement, echo |

## GitOps

| Note | Search words |
| --- | --- |
| [Argo CD fails a sync, or fights another tool over an object](gitops/argocd-applications.md) | `the server could not find the requested resource`, sync waves and CRDs, `FailOnSharedResource`, `argocd-tls-certs-cm`, finalizer, app of apps |
| [What a GitLab instance needs around its operator](gitops/gitlab-dependencies.md) | `webhook-server-cert` not found, `configureCertmanager`, GitLab object storage buckets, PostgreSQL and Redis versions, Routes, disconnected mirror of GitLab images |
| [A GitLab operator install is refused, stuck or leaves objects behind](gitops/gitlab-operator.md) | `chart version <v> not supported`, `gitlab-operator-kubernetes`, GitLab `Running` but no access, lost GitLab token reply, deleted `GitLab` leaves PVCs and Secrets |
| [OpenShift GitOps stays `Pending` or answers `Forbidden`](gitops/openshift-gitops.md) | `ArgoCD` phase `Pending`, `GitopsService`, `Forbidden` on a CRD, `managed-by`, `DISABLE_DEFAULT_ARGOCD_INSTANCE`, `disableAdmin` |

## Machines

| Note | Search words |
| --- | --- |
| [Anaconda runs unverified code, or fails, when it registers with a Satellite](machines/anaconda-satellite-registration.md) | `rhsm --server-hostname`, `katello-rhsm-consumer`, `not-satellite:`, Satellite CA missing after install, `releasever` `9.8` path, content view synced only for the major, dasbus `Config` `SetAll` |
| [A RAM-only installer image boots, but its worker never answers](machines/installer-runtime.md) | RAM-only image boots but worker never answers, `base64` not found in `%pre`, payload file of 0 bytes, `systemd.zram=0`, `ip=` `bond=` `vlan=` in dracut, `Failed to find a root filesystem`, `qemu64` panics `/init` |
| [Building a RAM-only image runs out of space, or a tool refuses](machines/inventory-image-build.md) | Inventory image build fills scratch space, `mkksiso --add`, `xorriso -rm_r`, `unsquashfs` `File exists`, `/usr/share/empty.sshd`, `EXDEV` |
| [A unit loads no nftables table and still exits 0](machines/nftables-stdin-under-selinux.md) | Unit exits 0 but no nftables table, `nft -f -`, `StandardInputText=`, SELinux `iptables_t`, `tmpfs_t` memfd |
| [An install looks hung, or counts as done on weak proof](machines/waiting-for-an-install.md) | `apply` looks hung while the machine shows a login prompt, install resolves `done` without proof, guest agent before `sshd`, Ansible `include_tasks` loop never stops early |

## OpenShift

| Note | Search words |
| --- | --- |
| [An ACM hub install stalls, is refused or will not delete](openshift/acm-hub.md) | ACM `MultiClusterHub`, `mce-subscription-spec`, `found more than one multicluster-engine catalogSource`, `no matches for kind "MultiClusterHub"`, `cannot delete MultiClusterHub resource because`, `local-cluster`, hub backup bucket |
| [The installer's kubeconfig changes, lasts ten years and cannot be revoked](openshift/administrator-access.md) | `auth/kubeconfig`, `kubeadmin` password, `system:admin`, ten-year certificate, kubeconfig changes after `wait-for`, router CA prepended, named serving certificate |
| [An object is not proven ours, or a delete removes the wrong one](openshift/cluster-objects.md) | `uid` precondition, `oc delete --raw`, `Precondition failed: UID`, `ensure CRDs are installed first`, `Too long` annotation, `oc wait` stale condition, `observedGeneration`, infra taint leaves ingress unschedulable, namespace stuck terminating |
| [An agent install input does not do what its name suggests](openshift/install-inputs.md) | `openshift-install agent create image`, FIPS refused, `ssh-ed25519`, disk encryption `enableOn`, `timed out creating manifests`, chrony public pool stays, hostname `y` or `1e3` read as boolean or number |
| [An agent install waits for an hour, never starts or ends one node short](openshift/install-waits.md) | `agent wait-for` timeout, `bootstrap process timed out: context deadline exceeded`, exit code 5, `Waiting for all hosts to be ready`, host stuck in Joined, pending CSR, node-image token 48 hours, `validations_info` |
| [A MetalLB address does not answer on OpenShift](openshift/metallb.md) | MetalLB address does not answer, `L2Advertisement` interfaces, `IncorrectMetalLBResourceName`, `routingViaHost`, `ipForwarding`, secondary interface pool |
| [A node does not get the network or the root disk that it was given](openshift/nodes-and-their-networks.md) | `nmstatectl gc`, `ovs-bridge`, `br-ex`, VLAN name cut, `rootDeviceHints`, bond MAC, leftover TPM keys, node reboot loop after `oc debug node` `systemctl reboot`, `ContainerStatusUnknown` |
| [An OLM install approves the wrong plan, or never moves](openshift/operators-and-olm.md) | OLM, `InstallPlan`, `startingCSV`, `UpgradePending`, `RequiresApproval`, `ResolutionFailed`, `BundleUnpackFailed`, `attenuated service account query failed`, default catalog reverted, `olm.maxOpenShiftVersion` |
| [The agent installer refuses a platform, a virtual IP or a load balancer](openshift/platforms-and-virtual-ips.md) | `Only platform none and external supports 1 ControlPlane and 0 Compute nodes`, `apiVIPs`, `ingressVIPs`, `UserManaged` load balancer dropped, keepalived, virtual IP in use |
| [An update of a disconnected cluster is refused, or its path is unknown](openshift/updates-without-the-update-service.md) | `DesiredReleaseUnavailable`, `ImageVerificationFailed`, `The update cannot be verified`, `UnknownUpdate`, `NoChannel`, `MultipleMinorVersionsUpdate`, `signatures-managed`, `openshift-config-managed`, `metadata.previous`, OSUS, Cincinnati |
| [The install ignores a mirror, a proxy setting or a private CA](openshift/proxy-mirrors-and-trust.md) | proxy `noProxy`, private mirror CA, `imageDigestSources`, `NeverContactSource`, `ocp-v4.0-art-dev`, `oc --insecure=true`, `--icsp-file`, image builds but nodes fail on the mirror, offline build downloads base image |
| [A localnet secondary network does not reach the outside](openshift/secondary-networks.md) | localnet `ClusterUserDefinedNetwork`, `foreign NetworkAttachmentDefinition`, `NodeNetworkConfigurationPolicy` rollback, `root-servers.net`, `allow-extra-patch-ports`, MTU, egress IP |
| [The agent ISO does not boot or join on a KubeVirt or vSphere machine](openshift/virtual-machines-as-nodes.md) | KubeVirt or vSphere node does not boot, `disk.EnableUUID isn't enabled`, `must specify a folder for agent-based installs`, `CloneInProgress`, `Writing image to disk did not sufficiently progress`, virt-api `406`, `bootOrder`, `runStrategy` |

## Services

| Note | Search words |
| --- | --- |
| [A service container starts but does not serve](services/containers-under-quadlet.md) | Container starts but does not serve, `Type=notify` `--sdnotify=conmon`, `unknown flag: --signature-policy`, podman exit 125 |
| [The mirror registry for Red Hat OpenShift: support, traps and unknowns](services/mirror-registry.md) | mirror registry support for IBM images, Quay password change, `config.yaml` overwritten, anonymous sign-up, `container_manage_cgroup`, installer as non-root |
| [The image `ubi9/nginx-124` prints its usage instead of serving](services/nginx-image.md) | `ubi9/nginx-124` prints usage, `getgrnam("default") failed`, file unreadable by nginx workers, `CERTIFICATE_VERIFY_FAILED`, status `-1` |
| [squid, dnsmasq or chrony in a container fails or takes the wrong socket](services/squid-dnsmasq-chrony-images.md) | squid `403` or `400`, dnsmasq wildcard socket, `bind-interfaces`, `host-record` PTR, chrony `0.0.0.0:123`, `Wrong permissions on /run/chrony`, `local stratum 10` |
| [Two load balancer hosts hold the same virtual address](services/vrrp-keepalived.md) | Two load balancers hold one address, VRRP split brain, `virtualRouterID` collision, Ceph `ingress` keepalived |

## Operations

| Note | Search words |
| --- | --- |
| [Adding a Ceph host or changing its host key by hand](operations/ceph-ssh-trust.md) | Add a Ceph host or change its host key without Bootwright, `set-ssh-config`, pinned host keys |
| [Operating without Bootwright](operations/handover.md) | Handover, run without the controller, retire Bootwright, rehearsal of native administration |
| [Metro disaster recovery: support, gates and drills](operations/metro-dr.md) | Metro disaster recovery, FDF, Multicluster Orchestrator, `DRCluster`, `DRPolicy`, passive hub, failover drill |
| [How to design the networks of a platform](operations/network-design.md) | Design of networks, MAC binding, VLAN tag, default route, storage traffic, return routing |
| [Renewing the Git login of a GitOps engine by hand](operations/renew-git-reader.md) | Renew or replace an engine's Git login, deploy token expires, `git-reader-expires-at` |
| [Whom Bootwright trusts, and what it does not protect against](operations/threat-model.md) | Threat model, attacker, trusted, hostile package, stolen login, root on the controller, is this unsafe |

## Decisions

| File | Holds the decisions on |
| --- | --- |
| [general](decisions/general.md) | The core: safety, records, Git, commands, trust. |
| [extensions](decisions/extensions.md) | The generic core, interfaces, extensions and the runner. |
| [products](decisions/products.md) | One product each. |

## Write a note

Write one when a fact cost time to find and the code or a spec does not show
it. A rule belongs into the specs, and a task into the plan of the work.

1. One subject in one file, in the folder of the product or tool. The title is
   the fact or the symptom, for example "A directory check fails only on
   btrfs".
2. Below the title: `Rules` (the rules that rest on it), `Source` and, if it
   helps to move code, `Code on main`. In `Source`, say honestly whether you
   saw it, read it in a source or a vendor document, or only assume it. Name
   the version.
3. Then symptom, cause and what to do. Keep error texts and option names exact.
4. Add one row above, with the words that somebody would search for.
5. Correct or delete a note as soon as it is wrong. Git keeps the history.

In the notes, "main" and "the old code" mean the code before the refactoring:
the branch `main` at commit `4bdc049bf`. Those paths do not exist here.

A note holds no private data: no real host names, addresses, accounts or
values. A spec names a note in its header line `Background`.
