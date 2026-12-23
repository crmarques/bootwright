# The install ignores a mirror, a proxy setting or a private CA

- **Rules:** OPENSHIFT-13, OPENSHIFT-56, OPENSHIFT-59, OPENSHIFT-64,
  OPENSHIFT-78, OPENSHIFT-130, OPENSHIFT-134, TRUST-10
- **Source:** read in the installer and assisted-service sources (main, not per
  release); the calls of `oc` read again on `main` and `release-4.22` on
  2026-12-23
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/filter/oc_route_wrapper.py`

## Proxy

- `proxy` becomes `AgentClusterInstall.spec.proxy` and `InfraEnv.spec.proxy`.
  The second one configures the live ISO.
- The machine network that holds the rendezvous address is appended to
  `noProxy`. assisted-service generates the cluster `Proxy` object and its
  in-cluster `noProxy` entries.
- `httpProxy` or `httpsProxy` is required. `httpProxy` is `http`; `httpsProxy`
  is `http` or `https`.
- `noProxy` has no spaces. Each element is an IP, a CIDR or a domain without a
  wildcard. The single value `*` is the only exception.
- A proxy address inside the cluster network, the service network or the OVN
  join subnet is refused.
- `additionalTrustBundlePolicy` only controls whether
  `Proxy.spec.trustedCA` is set.

## Mirrors and trust

- `user-ca-bundle` always reaches the nodes through the machine config
  operator. So a private mirror CA does not need the policy `Always`. In the
  ISO the bundle serves the agent's registry pulls.
- `imageDigestSources` becomes `registries.conf` in the ISO and an
  `ImageDigestMirrorSet` in the cluster.
- `sourcePolicy: NeverContactSource` exists in newer installers only. An
  installer without it refuses the field.
- Release components live in `quay.io/openshift-release-dev/ocp-v4.0-art-dev`.
  With a mirror of `ocp-release` only, disconnected nodes resolve components
  past the mirror.

## The image build does not use the mirror the way the nodes do

Symptom: the image builds, and the nodes then fail on the mirror.

- The build runs `oc adm release info` and `oc image extract` with
  `--insecure=true`. So `oc` verifies no registry certificate and ignores a
  certificate-authority flag.
- With `--icsp-file`, `oc` tries the source repository after the mirrors. So a
  mirror with a wrong CA can build from `quay.io` while the nodes cannot.
- `sourcePolicy` of `imageDigestSources` never reaches these calls: the
  installer hands `oc` only the source and its mirrors. The check of the
  release's architecture gets no mirror at all.
- No setting changes that. `--insecure=true` is fixed in the installer
  (`pkg/asset/rhcos/releaseextract.go`, `pkg/asset/agent/common.go`), and `oc`
  then ignores `--certificate-authority`, `SSL_CERT_DIR` and the system trust. It
  may even use plain HTTP. Without the flag, `oc` still checks no certificate of
  a mirror that it got from `--icsp-file` (`client_mirrored.go` of library-go).
- `oc` checks a certificate with a custom CA only when a call names the registry
  itself and has no `--insecure`.
- At risk is the login of the registry that is contacted. Content named by digest
  is compared with its digest also with `--insecure`; one gap in the check of the
  layers was read in the code and not tried.
- [PR 10826](https://github.com/openshift/installer/pull/10826) would keep the
  flag wherever a mirror is declared. Read on 2026-12-23, `main` and
  `release-4.22`.
- The installer takes files from two images of the release:
  `machine-os-images` (`/coreos/coreos-<arch>.iso`; the checksum is beside it,
  as `.iso.sha256`) and `agent-installer-utils` (`agent-tui`,
  `libnmstate.so.*`). It keeps them below the user's cache folder, in
  `agent/image_cache` and `agent/files_cache`. OPENSHIFT-130 compares them.
- What the old code did: an `oc` wrapper dropped `--icsp-file` and the insecure
  flags, sent each read to the mirrors itself, and gave the trust bundles
  through `SSL_CERT_DIR`. The owner chose the unmodified installer instead
  (DEC-236).
- The installer refuses a pull secret with no entry in `auths` (`auths
  required`), or with an entry that has neither `auth` nor `credsStore`
  (`ImagePullSecret` in `pkg/validate/validate.go`, `main`, 2026-12-23).
- Not read: whether the pod of `oc adm node-image create`, which makes the image
  of a `join`, skips the certificate checks too. It runs code of the installer,
  so expect it.

## Without `oc`

An offline build with no `oc` on the path falls back, without saying so, to a
network download of the base image. A failed base image extraction, other than a
missing file, only warns before it downloads. The address of that download is
fixed in the installer (`retrieveBaseIso` in `pkg/asset/rhcos/iso.go`): no
mirror and no `NeverContactSource` stops it.
