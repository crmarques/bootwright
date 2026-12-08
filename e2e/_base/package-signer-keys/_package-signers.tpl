{{/*
The Ceph package signers of a case: cephPackageSigners.ceph and
cephPackageSigners.platform hold the ASCII-armored OpenPGP public keys the
operator declares (a --values file). Unset, each falls back to a throwaway
placeholder whose private half was destroyed, so a live apply refuses its
packages until the publishers' keys are declared.
*/}}
{{- define "e2e.cephPackageSigner" -}}
{{- $declared := dig "cephPackageSigners" .role "" .root.Values.AsMap -}}
{{- $placeholder := ternary (include "e2e.placeholderCephKey" .) (include "e2e.placeholderPlatformKey" .) (eq .role "ceph") -}}
{{- if not $declared }}
# A throwaway placeholder key: declare cephPackageSigners.{{ .role }} with the
# key the Ceph cluster page of the API reference links before a live apply.
{{- end }}
apiVersion: bootwright.io/v1alpha1
kind: TrustedSigner
metadata:
  name: {{ .name }}

spec:
  signedBy:
    keyData: |
{{ $declared | default $placeholder | trim | indent 6 }}
{{- end }}

{{- define "e2e.placeholderCephKey" -}}
-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEaxhy3BYJKwYBBAHaRw8BAQdAE0HYTShGKhB/PKHV1gBETWiMlf1m7qD+BqNp
R6HZ2Aa0UUJvb3R3cmlnaHQgZXhhbXBsZSB0aHJvd2F3YXkgQ2VwaCBwYWNrYWdl
IHNpZ25lciA8dGhyb3dhd2F5LWNlcGhAZXhhbXBsZS5pbnZhbGlkPoiTBBMWCgA7
FiEEEPW9JAzkFsU9JX9MaiPDmDKaOGoFAmsYctwCGwMFCwkIBwICIgIGFQoJCAsC
BBYCAwECHgcCF4AACgkQaiPDmDKaOGrHjgEAgeFRAoj4WonMvaJ1GfU/cvB3BeS1
cisEWvUX7IqZZsEBAOZOHg2VZBFhrHuBPCtsM3V0DwC/BxtVPtSwR8K16DYI
=UyYi
-----END PGP PUBLIC KEY BLOCK-----
{{- end }}

{{- define "e2e.placeholderPlatformKey" -}}
-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEaxhy3BYJKwYBBAHaRw8BAQdAbzBi3C0/OWFej2IxMGR4B638h2Ro9PM+LOXz
4GkJ2Oe0UUJvb3R3cmlnaHQgZXhhbXBsZSB0aHJvd2F3YXkgUkhFTCBwYWNrYWdl
IHNpZ25lciA8dGhyb3dhd2F5LXJoZWxAZXhhbXBsZS5pbnZhbGlkPoiTBBMWCgA7
FiEE0N0Yi5bSRm0exwKFgDWYI5KxA5sFAmsYctwCGwMFCwkIBwICIgIGFQoJCAsC
BBYCAwECHgcCF4AACgkQgDWYI5KxA5vqOgD/UFmUmAn37P8sePMb4hRfvj3U7Ioo
wrP5KymzmSp4hw0A/1KH4BWh6tVwIvc1sspDEqsUDHzGUoEJdmYpdNOa/FEG
=P2Dq
-----END PGP PUBLIC KEY BLOCK-----
{{- end }}
