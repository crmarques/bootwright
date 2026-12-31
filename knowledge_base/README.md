# Knowledge base

What we learned and do not want to learn again: how products and tools really behave,
what went wrong and why, and why Bootwright is designed as it is. What Bootwright must
do is in the [specs](../specs/README.md). When the two disagree, the specs decide, and
one of them has to be corrected.

Search this page for an error text or a symptom, then read that one note. If nothing
fits, search the notes for a short part of the text, because lines wrap:
`grep -rniF '<text>' knowledge_base`.

| Folder | Holds |
| --- | --- |
| [Ceph](#ceph) | Ceph, IBM Storage Ceph and Data Foundation |
| [Controller](#controller) | The Linux host where Bootwright runs: processes, SSH, `sudo`, Git, files, terminal |
| [GitOps](#gitops) | GitLab, Argo CD and the hand-over |
| [Machines](#machines) | Hardware controllers, boot media, disks, installs of RHEL, Satellite |
| [OpenShift](#openshift) | Install, operators, networks, virtual machines |
| [Services](#services) | Web server, containers under systemd, virtual addresses; for later: registry, DNS, time, proxy |
| [Operations](#operations) | Guides for people who design and run a platform |
| [Decisions](#decisions) | Choices that had real alternatives, and why the others were rejected |

A note with **For later** is about something that the first version does not do.

## Ceph

| Note | Search words |
| --- | --- |
| [`cephadm bootstrap` refuses, crashes or looks stuck](ceph/bootstrap.md) | `public CIDR network`, `--skip-prepare-host`, `/etc/ceph/ceph.conf`, `MON_CLOCK_SKEW`, 895 seconds, `crun: systemd failed to install eBPF device filter`, exit 126, failed bootstrap |
| [A build of IBM Storage Ceph behaves differently from the tested one](ceph/builds-that-ran.md) | 9.9.0.3, 9.9.1.1, 9.9.1.2, 9.9.2, 20.1.0-221, 20.2.1-324, 20.2.1-405, 20.2.2-349, FIPS, never proved |
| [A client reports `Malformed input [buffer:3]` for a CephX key](ceph/cephx-key-types.md) | `aes256k`, `monclient: keyring not found`, `insecure key type ("aes") not allowed`, `auth_allowed_ciphers`, Data Foundation 4.21 |
| [With OAuth2 sign-on the dashboard accepts an unsigned token](ceph/dashboard-sign-on.md) | OAuth2, `JwtManager`, `mgmt-gateway` 502 or configured again every 30 seconds, port 8443, `Login failed - origin not allowed`, oauth2-proxy, `EPERM` |
| [Data Foundation is attached to external Ceph, but storage does not work](ceph/data-foundation-external.md) | ODF, external Ceph, `failed to get controller publish secret`, exporter exits 0, `PermissionDeniedError errno 13`, `no matches for kind "StorageCluster"`, NooBaa `x509`, `REQUESTS_CA_BUNDLE` |
| [In FIPS mode, cephadm fails or a file system does not mount](ceph/fips-mode.md) | `[digital envelope routines] unsupported`, `MGR_MODULE_ERROR`, `md5_hash`, `usedforsecurity`, `libceph: cannot prepare key: -65`, `No route to host`, `AUTH_INSECURE_CLIENT_KEY_TYPE` |
| [A gateway or monitoring daemon dies with `host not found in upstream`](ceph/host-names.md) | `CEPHADM_FAILED_DAEMON`, `getent ahosts`, `--expect-hostname`, full name, short name |
| [A disconnected or proxy-only site cannot pull a Ceph image](ceph/images-and-registries.md) | `i/o timeout` at a pull, `pinging container registry ...: EOF`, `podman run` stands still, 124, `container_image_<name>`, `podman-auth.json`, `containers.conf.d` and the proxy, 401 at "Upgrade" |
| [Licence acceptance returns success but the cluster is not accepted](ceph/licence-and-call-home.md) | `IBM_LICENSE_NOT_ACCEPTED`, `mon_config_key_max_entry_size`, `Error EINVAL: no hosts defined`, `ValueError` MD5 on FIPS, `CHA_ERROR_SENDING_REPORT`, `call_home_agent` |
| [Monitoring logins default to admin, and manager ports go missing](ceph/monitoring.md) | `admin`/`admin`, `get-credentials`, Grafana password, `CephMgrPrometheusModuleInactive`, port 9283, firewalld |
| [A gateway makes its own zone, crashes in a loop or refuses every sign-in](ceph/object-gateway.md) | `unable to stat SSL certificate from file haproxy.pem`, `404 NoSuchBucketPolicy`, `rgw_ldap_secret`, `rgw_sts_key`, `@USERNAME@`, `CEPHADM_INVALID_CONFIG_OPTION`, `ceph orch redeploy` |
| [`ceph orch apply` ends with 0, but a host, label or daemon is missing](ceph/orch-apply-and-waits.md) | `Service Spec is not an (JSON or YAML) object`, `Filtered out host`, `CEPHADM_STRAY_DAEMON`, `_admin`, `last_refresh`, time limits, `HEALTH_OK` |
| [No OSD appears on a disk, and there is no error](ceph/osds.md) | `Has a FileSystem, Insufficient space, LVM detected`, NVMe without `wwn-*`, `{"id": N}`, `tpm2`, `osd_memory_target` |
| [Encrypted OSDs stay closed after a restart or a new kernel](ceph/osds-with-tpm2.md) | `tpm2`, `bdev open stat got: (1) Operation not permitted`, `tpm2-hash-pcrs`, `luksAddKey --token-only`, `systemd-cryptenroll` |
| [The Ceph packages refuse to install on a real host](ceph/packages.md) | `ACCEPT_EULA`, `%pretrans`, `.el9cp`, epoch, lower a version, `userdel -r cephadm`, `openssl-fips-provider` |
| [A pool is not made, or making a file system stops the leading monitor](ceph/pools-and-file-systems.md) | exit code 34, too many placement groups, `.rgw.root`, `--yes-i-really-mean-it`, `allow_standby_replay`, `subvolumegroup` `csi` |
| [A Ceph read fails on output that a test double never produced](ceph/reading-tool-output.md) | `ENOENT` "No orchestrator configured", `ENOTSUP`, `Inferring fsid`, exit 125, `config get global`, `orch ls --export` lacks a value |
| [A cleaned Ceph host holds files of the FSID again](ceph/removal.md) | `rm-cluster`, `--zap-osds`, `ceph.cluster_fsid`, `KillMode=none`, manager writes the files again |
| [cephadm's own SSH does not verify host keys or follow the crypto policy](ceph/ssh-to-hosts.md) | AsyncSSH, `known_hosts=None`, `set-ssh-config`, FIPS, `!requiretty`, `ceph orch host add` by hand |
| [Stretch mode enables with every OSD outside both sites](ceph/stretch-clusters.md) | tiebreaker, arbiter, `mon set_location`, short-name bucket, `stretch_rule`, `getcrushmap`, `host_check_interval` |

## Controller

| Note | Search words |
| --- | --- |
| [After Ctrl+C, a shell goes on with its next line](controller/ctrl-c-in-bash.md) | `SIGINT`, `SIGQUIT`, 130, `trap`, `retry`, a test fails only behind `&`, `ShdPnd` |
| [A stopped or cut call leaves processes or private files behind](controller/ending-processes.md) | `setsid`, process group, `SIGKILL`, cgroup, `cgroup.kill`, `PR_SET_CHILD_SUBREAPER`, `Pdeathsig`, `WaitDelay`, `/dev/shm` |
| [`fatal: detected dubious ownership`, or a repository that its owner cannot write](controller/git-as-root.md) | `safe.directory`, `SUDO_UID`, `GIT_CONFIG_GLOBAL`, `getent passwd`, `CGO_ENABLED=0` |
| [The log of a running step stays empty, or shows a secret](controller/output-of-a-running-tool.md) | buffer, Python `-u`, `PYTHONUNBUFFERED`, `stdbuf`, secret gets through the filter |
| [Steps that run together collide on names that no need orders](controller/parallel-steps.md) | `EEXIST`, `O_EXCL`, `known_hosts` loses entries, `.rgw.root`, manager restarts |
| [An SSH client loses or overrides the crypto policy of the system](controller/ssh-client-crypto-policy.md) | `ssh -F`, `HostKeyAlgorithms`, `PubkeyAcceptedAlgorithms`, `rsa-sha2-512`, `ssh-keyscan`, FIPS |
| [`sudo` drops a proxy variable, refuses to set it, or hangs at the password](controller/sudo-environment-assignments.md) | `HTTPS_PROXY` lost, `env_reset`, `SETENV`, `sorry, you are not allowed to set the following environment variables`, `sudo -n` |
| [A live progress area grows lines, overwrites text or leaves a stale row](controller/terminal-output.md) | repeated rows, smeared rows, resize, wrapped row, cursor movement |
| [A command runs twice, or a time limit does not end it](controller/timeouts-and-retries.md) | GNU `timeout`, 124, 137, `-9`, `ssh` exits 255, `ConnectTimeout`, `ControlMaster`, `requiretty` |
| [One changed value rewrites the whole YAML file](controller/yaml-edit-keeps-layout.md) | comments, blank lines, `yaml.Node`, `yaml.Encoder`, `Node.Column` |

## GitOps

| Note | Search words |
| --- | --- |
| [Argo CD fails a sync, or fights another tool over an object](gitops/argocd-applications.md) | `the server could not find the requested resource`, `Unknown`, `SharedResourceWarning`, `argocd-tls-certs-cm`, sync waves, `prune`, finalizer, `sourceNamespaces` |
| [What a GitLab instance needs around its operator](gitops/gitlab-dependencies.md) | `webhook-server-cert`, `configureCertmanager`, bucket, PostgreSQL, Redis, Routes |
| [A new GitLab gives no API token for the password of `root`](gitops/gitlab-first-token.md) | `grant_type=password`, OAuth, `gitlab-rails runner`, Toolbox, deploy token, 365 days |
| [A GitLab operator install is refused, stuck or leaves objects behind](gitops/gitlab-operator.md) | `chart version <v> not supported`, `Running` but no access, `initial-root-password`, deleted `GitLab` leaves volumes |
| [OpenShift GitOps stays `Pending` or answers `Forbidden`](gitops/openshift-gitops.md) | `GitopsService`, `Forbidden` on a CRD, `grantClusterAdmin`, `DISABLE_DEFAULT_ARGOCD_INSTANCE`, `disableAdmin` |
| [After Git takes over, an Application stays `OutOfSync` or a removed field stays](gitops/taking-content-over.md) | hand-over, server-side apply, field manager, `argocd-controller`, `--show-managed-fields`, `ServerSideDiff`, `ignoreDifferences`, `targetRevision` |

## Machines

| Note | Search words |
| --- | --- |
| [Anaconda runs unverified code, or fails, when it registers with a Satellite](machines/anaconda-satellite-registration.md) | `rhsm --server-hostname`, `katello-rhsm-consumer`, `not-satellite:`, `releasever` |
| [`mkksiso` fills the disk, refuses, or leaves a mount behind](machines/boot-medium-with-mkksiso.md) | `inst.ks`, `rd.live.check`, `--skip-mkefiboot`, `TMPDIR`, `losetup`, `.discinfo`, boot image or DVD |
| [An encrypted system waits for a passphrase at the console](machines/disk-encryption-with-tpm.md) | LUKS, `clevis luks bind`, `tpm2`, `pcr_ids`, `dracut`, `--pbkdf=pbkdf2`, `/dev/tpmrm0` |
| [A declared disk is not found, or two disks look the same](machines/disk-identity.md) | serial number, WWN, `eui.`, NVMe, RAID volume, `/dev/disk/by-id` |
| [A hardware controller answers 200 with an `error`, or 400 for a missing right](machines/hardware-controller-answers.md) | Redfish, iBMC, `Base.1.0.Success`, `InsufficientPrivilege`, `PropertyModificationNeedPrivilege`, `ETag`, `If-Match`, 412, 501, proxy 403 |
| [A program or the network is missing in the installer of RHEL](machines/installer-runtime.md) | `%pre`, `base64`, `ScriptError`, bond and VLAN not up, `sshd`, `Failed to find a root filesystem`, `packaging.log`, `qemu64` |
| [A Kickstart leaves secrets behind, takes a wrong disk or breaks a line](machines/kickstart-traps.md) | `/root/anaconda-ks.cfg`, `ignoredisk`, `clearpart`, `zerombr`, `autopart`, `cannot change locale`, `timesource`, `ksvalidator` |
| [The installed system has no VLAN, no jumbo frames, or loses its network](machines/network-of-an-install.md) | `--vlanid`, `--bondslaves`, `--mtu`, `nmstatectl apply --no-commit`, `mac-address`, `ifname=` |
| [A cleared disk still counts as used, or cannot be cleared](machines/old-data-on-disks.md) | `wipefs`, BlueStore label at 1, 10, 100 GiB, LVM, device-mapper, `dmsetup remove`, `O_EXCL` |
| [A server is on, but it starts the old system instead of the medium](machines/power-and-boot-choice.md) | `BootSourceOverrideTarget`, `Once`, `Cd`, `PowerState` `On`, `ResetType`, `ForceOff`, TPM |
| [The Satellite refuses a machine again, or `dnf` does not reach its content](machines/satellite-registration.md) | `HTTP 422`, `DMI UUID`, `release --set`, `proxy = _none_`, `rhsm.conf`, `unable to get local issuer certificate`, `subscription-manager` |
| [Virtual media ends with `ConnectionFailed`, `ConnectionOccupied` or a 400](machines/virtual-media.md) | `TransferProtocolType`, `ActionParameterUnknown`, `VmmControl`, `HEAD` without `GET`, `Inserted`, `ConnectedVia`, restart of the controller |
| [An install looks hung, or counts as done on weak proof](machines/waiting-for-an-install.md) | power off, port 22, guest agent, SSH host key, how long, first login |

## OpenShift

| Note | Search words |
| --- | --- |
| [A cluster does not connect to ACS, or the central part moves to another hub](openshift/acs.md) | `cluster with ID`, `does not exist`, `central-tls`, `cluster-registration-secret`, `tls-cert-sensor`, `additional-ca` |
| [An ACM hub install stalls, is refused or will not delete](openshift/acm-hub.md) | `MultiClusterHub`, `mce-subscription-spec`, `found more than one multicluster-engine catalogSource`, `cannot delete MultiClusterHub resource because` |
| [The installer's kubeconfig changes, lasts ten years and cannot be revoked](openshift/administrator-access.md) | `auth/kubeconfig`, `kubeadmin`, `system:admin`, `apiVersion` missing, authority of the router, `namedCertificates` |
| [A write to the cluster is refused, a wait ends too early, or a delete hits another object](openshift/cluster-objects.md) | `ensure CRDs are installed first`, `failed calling webhook`, `Too long`, `409`, `observedGeneration`, `oc wait`, `Precondition failed: UID`, infra nodes |
| [Another OpenShift version is installed, or the FIPS installer refuses](openshift/getting-the-installer.md) | `openshift-install version`, `openshift-install-fips`, `sha256sum.txt.gpg`, `Downloading base ISO`, `install nmstate package`, `VersionNotFound` |
| [An agent install input does not do what its name suggests](openshift/install-inputs.md) | `install-config.yaml`, `agent-config.yaml`, `enableOn`, `timed out creating manifests`, `pool 0.rhel.pool.ntp.org`, `1e3`, `HTTP 400`, `9283: i/o timeout` |
| [An agent install waits for an hour, never starts or ends one node short](openshift/install-waits.md) | `agent wait-for`, 60 minutes, `Waiting for all hosts to be ready`, Joined, `SQUASHFS error`, `Agent Rest API never initialized`, `The authentication token has expired`, `validations_info` |
| [A MetalLB address does not answer on OpenShift](openshift/metallb.md) | `L2Advertisement` interfaces, `IncorrectMetalLBResourceName`, `routingViaHost`, `ipForwarding` |
| [A node does not get the network or the root disk that it was given](openshift/nodes-and-their-networks.md) | `br-ex`, 15 characters, `rendezvousIP`, `minSizeGigabytes`, `PermanentMACAddress`, RAID, `oc debug node` restarts again and again |
| [An OLM install approves the wrong plan, or never moves](openshift/operators-and-olm.md) | `InstallPlan`, `startingCSV`, `UpgradePending`, `ResolutionFailed`, `BundleUnpackFailed`, `attenuated service account query failed`, `priority`, `olm.maxOpenShiftVersion` |
| [The agent installer refuses a platform, a virtual IP or a load balancer](openshift/platforms-and-virtual-ips.md) | `Only platform none and external supports 1 ControlPlane and 0 Compute nodes`, `apiVIPs`, `loadBalancer`, `nmap`, keepalived |
| [The install ignores a mirror, a proxy setting or a private CA](openshift/proxy-mirrors-and-trust.md) | `noProxy`, `imageDigestSources`, `NeverContactSource`, `ocp-v4.0-art-dev`, `--insecure=true`, `--icsp-file`, `ErrImagePull` |
| [Two clusters of one service mesh do not reach each other](openshift/service-mesh.md) | `no healthy upstream`, `allow policies exist, but none allowed`, `cacerts`, `istio-remote-secret`, `istio.io/global`, `Multi root is disabled`, ambient, ztunnel, 15008, `AuthorizationPolicy` |
| [A localnet secondary network does not reach the outside](openshift/secondary-networks.md) | `ClusterUserDefinedNetwork`, `foreign NetworkAttachmentDefinition`, `NodeNetworkConfigurationPolicy`, `nnce`, `root-servers.net`, `allow-extra-patch-ports`, MTU |
| [An update of a disconnected cluster is refused, or its path is unknown](openshift/updates-without-the-update-service.md) | For later. `DesiredReleaseUnavailable`, `ImageVerificationFailed`, `UnknownUpdate`, `MultipleMinorVersionsUpdate`, `signatures-managed` |
| [The agent ISO does not boot or join on a KubeVirt machine](openshift/virtual-machines-as-nodes.md) | `Writing image to disk did not sufficiently progress`, `No DataVolume is associated with the existing PVC`, `CDINoDefaultStorageClass`, 406, 503, `macspoofchk`, `runStrategy`, `bootOrder` |
| [The agent ISO does not boot or join on a vSphere machine](openshift/vsphere-machines-as-nodes.md) | For later. `disk.EnableUUID isn't enabled`, `must specify a folder for agent-based installs`, VMware |

## Services

| Note | Search words |
| --- | --- |
| [A container is active under systemd but does not serve](services/containers-under-quadlet.md) | Quadlet, `--sdnotify=conmon`, `unknown flag: --signature-policy`, SELinux, `StandardInputText=` |
| [The mirror registry for Red Hat OpenShift: support, traps and unknowns](services/mirror-registry.md) | For later. Quay, `mirror-registry`, `config.yaml`, `container_manage_cgroup` |
| [The image `ubi9/nginx-124` prints its usage, or answers 404 for a file that exists](services/nginx-image.md) | `getgrnam("default") failed`, `daemon off;`, `chcon --reference`, `restorecon`, `container_file_t`, 403, ranges |
| [squid, dnsmasq or chrony in a container fails or takes the wrong socket](services/squid-dnsmasq-chrony-images.md) | For later. squid `403`, `bind-interfaces`, `0.0.0.0:123`, `Wrong permissions on /run/chrony` |
| [Two hosts hold the same virtual address](services/vrrp-keepalived.md) | VRRP, `virtual_router_id`, Ceph `ingress`, keepalived |

## Operations

| Note | Search words |
| --- | --- |
| [Operating without Bootwright](operations/handover.md) | hand-over, last way in, rehearse, backup, `secret reveal`, what people need |
| [Metro disaster recovery with Data Foundation](operations/metro-dr.md) | Not part of Bootwright. `DRCluster`, `DRPolicy`, `MirrorPeer`, passive hub, fail-over |
| [One application moves by itself with Metro-DR](operations/one-application.md) | `ApplicationSet`, `Placement`, `DRPlacementControl`, `clusterDecisionResource`, without a cluster group |
| [How to design the networks of a platform](operations/network-design.md) | MAC address, VLAN, default route, storage traffic, return routing |
| [Renewing the Git login of a GitOps engine by hand](operations/renew-git-reader.md) | deploy token, `bootwright-read`, `repository-<GitRepository>`, new authority of the Git server |
| [Whom Bootwright trusts, and what it does not protect against](operations/threat-model.md) | Threat model, attacker, trusted, hostile package, stolen login, root on the controller, is this unsafe |

## Decisions

| File | Holds the decisions on |
| --- | --- |
| [general](decisions/general.md) | The core: safety, records, Git, commands, trust |
| [extensions](decisions/extensions.md) | The generic core, interfaces, extensions and the runner |
| [products](decisions/products.md) | One product each |

## Write a note

Write one when a fact cost time to find and the code or a spec does not show it. A rule
belongs into the specs, and a task into the plan of the work.

1. One subject in one file, in the folder of the product or tool, below 9 KB. The title
   is the fact or the symptom, for example "A directory check fails only on btrfs".
2. Below the title: `Rules` (the rules that rest on it), `Source` and, if it helps to
   move code, `Code on main-v3`. In `Source`, say honestly whether you saw it, read it in a
   source or a vendor document, or only assume it. Name the version.
3. Then symptom, cause and what to do. Keep error texts and option names exact.
4. Add one row above, with the words that somebody would search for.
5. Correct or delete a note as soon as it is wrong. Git keeps the history.

In the notes, "main-v3" and "the old code" mean the code before the first version: the
branch `main-v3` at commit `4bdc049bf`. Those paths do not exist here.

A note holds no private data: no real host names, addresses, accounts or values. A spec
names a note in its header line `Background`.
