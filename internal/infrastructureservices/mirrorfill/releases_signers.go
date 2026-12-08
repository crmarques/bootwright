package mirrorfill

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	SignerSigstore = "sigstoreSigned"
	SignerOpenPGP  = "signedBy"
	MaxSigners     = 8
)

var releaseSignatureStores = []string{"https://storage.googleapis.com/openshift-release/official/signatures/openshift/release",
	"https://mirror.openshift.com/pub/openshift-v4/signatures/openshift/release"}

type ReleaseSigner struct {
	KeyData string `json:"keyData"`
	Name    string `json:"name"`
	Type    string `json:"type"`
}

type ReleaseSignature struct {
	Identity string          `json:"identity"`
	Signers  []ReleaseSigner `json:"signers"`
	Stores   []string        `json:"stores"`
}

func ReleaseSignatureStores() []string { return slices.Clone(releaseSignatureStores) }

func ReleaseSigners(catalog api.Catalog, cluster api.Object) ([]ReleaseSigner, error) {
	var signers []ReleaseSigner
	field := "spec.distribution.release.signerRefs on " + cluster.Identity()
	for _, name := range cluster.Spec().Get("distribution", "release", "signerRefs").Strings() {
		object, found := catalog.Find(api.TrustedSigner, name)
		if !found {
			return nil, refusal("api.reference", "TrustedSigner/"+name+", which "+field+" names, is not declared, so the release fill could not verify the release with it",
				"declare TrustedSigner/"+name+" or remove it from "+field)
		}
		spec := object.Spec()
		sigstore, sigstoreOK := api.PublicKeyBlock(spec.Get(SignerSigstore, "keyData").Text())
		openPGP, openPGPOK := api.OpenPGPKeyBlock(spec.Get(SignerOpenPGP, "keyData").Text())
		switch {
		case spec.Has(SignerSigstore) && !spec.Has(SignerOpenPGP) && sigstoreOK:
			signers = append(signers, ReleaseSigner{KeyData: sigstore, Name: name, Type: SignerSigstore})
		case spec.Has(SignerOpenPGP) && !spec.Has(SignerSigstore) && openPGPOK:
			signers = append(signers, ReleaseSigner{KeyData: openPGP, Name: name, Type: SignerOpenPGP})
		default:
			return nil, refusal("api.invariant", "TrustedSigner/"+name+", which "+field+" names, holds no public key its signature type reads, so the release fill could not verify the release with it",
				"set spec.sigstoreSigned.keyData to a PEM public key or spec.signedBy.keyData to an armored OpenPGP public key block on TrustedSigner/"+name)
		}
	}
	return signers, nil
}

func SignsWith(signers []ReleaseSigner, kind string) bool {
	return slices.ContainsFunc(signers, func(signer ReleaseSigner) bool { return signer.Type == kind })
}

func (s ReleaseSignature) names(name string) bool {
	return slices.ContainsFunc(s.Signers, func(signer ReleaseSigner) bool { return signer.Name == name })
}

func (s ReleaseSignature) valid(identity string) bool {
	if s.Identity != identity || !slices.Equal(s.Stores, releaseSignatureStores) || len(s.Signers) == 0 || len(s.Signers) > MaxSigners {
		return false
	}
	seen := map[string]bool{}
	for _, signer := range s.Signers {
		if seen[signer.Name] || !api.ValidLexical(api.LexicalName, signer.Name) || !signer.validKey() {
			return false
		}
		seen[signer.Name] = true
	}
	return true
}

func (s ReleaseSigner) validKey() bool {
	switch s.Type {
	case SignerSigstore:
		key, ok := api.PublicKeyBlock(s.KeyData)
		return ok && key == s.KeyData
	case SignerOpenPGP:
		key, ok := api.OpenPGPKeyBlock(s.KeyData)
		return ok && key == s.KeyData
	}
	return false
}

func (s ReleaseSignature) sources(repository string) string {
	sources := []string{repository}
	if SignsWith(s.Signers, SignerOpenPGP) {
		sources = append(sources, s.Stores...)
	}
	return joinSources(sources)
}

func joinSources(sources []string) string {
	out := ""
	for index, source := range sources {
		switch {
		case index == 0:
			out = source
		case index == len(sources)-1:
			out += " and " + source
		default:
			out += ", " + source
		}
	}
	return out
}
