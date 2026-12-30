# The install ignores a mirror, a proxy setting or a private CA

- **Rules:** OPENSHIFT-59, OPENSHIFT-64, OPENSHIFT-78, OPENSHIFT-137, OPENSHIFT-139,
  TRUST-10
- **Source:** read in the sources of the installer and assisted-service; the calls of
  `oc` read on `main` and `release-4.22` on 2026-12-23; "seen" was seen in an install

## Proxy

- `httpProxy` has the scheme `http`; `httpsProxy` may have either.
- `noProxy` has no spaces and no wildcards, except the single value `*`.
- A proxy address inside the pod, service or OVN join network is refused.
- User and password are percent-encoded in the URL. They stand in the configuration, in
  the image and in the `Proxy` object of the cluster.
- The build on the controller needs the proxy too, in `HTTP_PROXY`, `HTTPS_PROXY` and
  `NO_PROXY`, also in small letters.

## Private authorities

- `additionalTrustBundle` reaches the nodes, the live system and the cluster
  (`user-ca-bundle`). `additionalTrustBundlePolicy` only decides whether
  `Proxy.spec.trustedCA` is set.
- Put in the authorities of the mirror, the proxy **and the object gateway** at the
  install. An older release restarted every node after a later change (seen). The
  [documents of
  4.22](https://github.com/openshift/openshift-docs/blob/enterprise-4.22/modules/customize-certificates-replace-default-router.adoc)
  say that no node restarts, and that each one is not ready for a short time, because its
  kubelet and CRI-O start again.

## Mirrors

- `imageDigestSources` needs both `quay.io/openshift-release-dev/ocp-release` and
  `quay.io/openshift-release-dev/ocp-v4.0-art-dev`. With the first one only, the nodes
  look for the components in the internet.
- `sourcePolicy: NeverContactSource` is refused by older installers. Ask the program:
  `openshift-install explain`.
- The installer refuses a pull secret without an entry in `auths`, or an entry without
  `auth` and `credsStore`.
- A missing login shows only much later, as `ErrImagePull` (seen with `cp.icr.io`).
- The mirror must also give the signature of each image of the release, under the tag
  `sha256-<hex>.sig`. With 404 for it, `machine-config-daemon-pull` on the first start
  from the disk says `A signature was required, but no signature exists`, once each
  second and without an end. The installer shows nothing of it (seen with 4.22.22).
- When the mirror does not answer, a member takes the image from its source (seen).

## The image build trusts more than the nodes

Symptom: the image builds, and the nodes then fail at the mirror.

- The build calls `oc adm release info` and `oc image extract` with `--insecure=true`,
  fixed in the installer. So `oc` checks no certificate, and ignores
  `--certificate-authority` and `SSL_CERT_DIR`.
- With `--icsp-file`, `oc` asks the source after the mirrors. A mirror with a wrong CA
  then builds from `quay.io`. `sourcePolicy` never reaches these calls.
- The content is safe, because it is named by digest. **The login for the registry is
  not:** somebody on the network path could read it. Use logins that can only pull.
  Bootwright runs the installer unchanged (DEC-236).
- [PR 10826](https://github.com/openshift/installer/pull/10826) would keep the flag
  wherever a mirror is declared.
