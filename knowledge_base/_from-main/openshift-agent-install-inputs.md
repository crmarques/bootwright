# An agent install input does not do what its name suggests

How FIPS, disk encryption, a proxy, registry mirrors, install-time manifests and
time servers reach the agent installer, and what each does when wrong. The rules
are in [the OpenShift spec](../../specs/base/openshift.md#install-inputs-and-secrets).
Facts about assisted-service behavior were read from its main branch, not per
release, and are no version rule.

## FIPS

- `fips: true` reaches the agent as an `AgentClusterInstall` install-config
  override and as the `fips=1` kernel argument of the ISO.
- The installer refuses it unless its binary is FIPS-capable and the host is in
  FIPS mode. A static binary always refuses, with a message naming the
  FIPS-capable installer. A documented bypass downgrades the check to a warning
  and marks the configuration. Bootwright never sets it.
- Bootwright selects a separate exact-release `openshift-install-fips` tool for
  a FIPS cluster, verifies its RHEL 9 archive against the publisher checksum, and
  requires a positive host FIPS observation before apply
  ([`install_agent.go`](../../internal/providers/install_agent.go)). The archive
  holds one member. A passing checksum shows artifact identity, not that the
  tool runs on a given host.
- With `fips: true` the installer rejects an `ssh-ed25519` node key and accepts
  `ssh-rsa` and ECDSA. A generated key defaults to Ed25519, so
  [OPENSHIFT-S18](../../specs/base/openshift.md#openshift-s18-a-fips-cluster-with-an-ed25519-node-key)
  refuses the pair (`openshift.fips-key-incompatible`,
  [`cluster_networks.go`](../../api/v1alpha1/cluster_networks.go)) before any
  installer runs. Without that refusal the image build stops later with the
  installer's own text.

## Disk encryption

- The only route is `diskEncryption` in `agent-cluster-install.yaml`. The
  install config and the agent config have no field for it.
- `enableOn` accepts `none`, `all`, `masters` or `workers`. A newer CRD lists
  `arbiters` and combinations, but the installer's own validation rejects them,
  so an arbiter-only or combined selector cannot be built.
- `agent create cluster-manifests` deletes `install-config.yaml` and
  `agent-config.yaml` and replaces them with generated manifests, so any later
  edit is made to those.
- Leftover TPM keys from a previous system can leave a deployment stuck. The
  remedy is a TPM reset in firmware before booting the ISO.

## Proxy

- `proxy` becomes `AgentClusterInstall.spec.proxy` and `InfraEnv.spec.proxy`,
  which configures the live ISO. The machine network that holds the rendezvous
  address is appended to `noProxy`.
- Validation: `httpProxy` or `httpsProxy` is required; `httpProxy` is `http`,
  `httpsProxy` is `http` or `https`; `noProxy` has no spaces, each element is an
  IP, a CIDR or a domain without wildcards (except the single value `*`); a proxy
  address inside the cluster or service networks, or the OVN join subnet, is
  refused. The cluster `Proxy` object and its in-cluster `noProxy` entries are
  generated inside assisted-service.
- `additionalTrustBundlePolicy` only controls whether `Proxy.spec.trustedCA` is set.

## Mirrors and trust

- `user-ca-bundle` always reaches the nodes through the machine config operator,
  so `Always` is not needed for a private mirror CA. In the ISO the bundle serves
  the agent's registry pulls.
- `imageDigestSources` becomes `registries.conf` in the ISO and an
  `ImageDigestMirrorSet` in the cluster. `sourcePolicy: NeverContactSource`
  exists in newer installers only, so a pinned installer that lacks it refuses
  ([OPENSHIFT-S14](../../specs/base/openshift.md#openshift-s14-an-isolated-mirror-and-an-installer-without-the-source-policy)).
- Release components live in `quay.io/openshift-release-dev/ocp-v4.0-art-dev`.
  A mirror of only `ocp-release` lets disconnected nodes resolve components past
  the mirror ([OPENSHIFT-S19](../../specs/base/openshift.md#openshift-s19-a-mirror-of-the-release-repository-without-its-components)).
- The image build's `oc adm release info` and `oc image extract` run with
  `--insecure=true`, so `oc` verifies no registry certificate and ignores a
  certificate-authority flag. With `--icsp-file`, `oc` tries the source
  repository after the mirrors, so a mirror with a wrong CA can build from
  `quay.io` while the nodes fail on the mirror. The media role's wrapper drops
  `--icsp-file` and the insecure flags, routes each read to the mirrors itself
  and lends the trust bundles through `SSL_CERT_DIR`
  ([`oc_route_wrapper.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/filter/oc_route_wrapper.py)).
- An offline build without `oc` on the path silently falls back to a network
  download of the base image, and a failed base-image extraction other than a
  missing file only warns before downloading.

## Install-time manifests

- The installer loads only top-level `openshift/*.yaml` and `openshift/*.yml`
  files, sorted by name.
- The bootstrap creates each manifest and skips one that exists. An unknown
  kind is retried for up to 60 minutes, then bootstrap fails with `timed out
  creating manifests`. A manifest whose CRD arrives from an OLM Subscription in
  the same set succeeds only if OLM installs the operator inside the window, which
  depends on catalog reachability.

## Time servers

- `additionalNTPSources` only adds servers. The live ISO's `chrony.conf` holds
  one `server <source> iburst` line per source and no pool, so those sources
  are the booted installer's only ones.
- The installed nodes' time comes from the installer's own `MachineConfig` per
  pool, `50-<role>s-chrony-configuration`. It always starts from the default
  content, `pool 0.rhel.pool.ntp.org iburst`, and appends a `server` line per
  source, so the pool stays beside the selected servers. A later name wins the
  same path in the machine config merge, so servers alone need a `MachineConfig`
  sorting after it, such as `99-<role>-bootwright-chrony`, which replaces the
  file whole ([`chrony.go`](../../internal/providers/chrony.go),
  [OPENSHIFT-S17](../../specs/base/openshift.md#openshift-s17-nodes-use-only-the-selected-time-servers)).
