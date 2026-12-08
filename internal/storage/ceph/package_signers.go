package ceph

import (
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	PackageSignerCeph     = api.PackageSignerRoleCeph
	PackageSignerPlatform = api.PackageSignerRolePlatform
	MaxPackageSigners     = 8
)

type PackageSigner struct {
	KeyData string `json:"keyData"`
	Name    string `json:"name"`
}

type PackageSigners struct {
	Ceph     []PackageSigner `json:"ceph"`
	Platform []PackageSigner `json:"platform"`
}

func PackageSignerRoles() []string { return []string{PackageSignerCeph, PackageSignerPlatform} }

func (s PackageSigners) role(name string) []PackageSigner {
	if name == PackageSignerCeph {
		return s.Ceph
	}
	return s.Platform
}

func DeclaredPackageSigners(catalog api.Catalog, cluster api.Object, role string) ([]PackageSigner, error) {
	signers := []PackageSigner{}
	field := "spec.packages." + role + ".signerRefs on " + cluster.Identity()
	for _, name := range cluster.Spec().Get("packages", role, "signerRefs").Strings() {
		object, found := catalog.Find(api.TrustedSigner, name)
		if !found {
			return nil, failure("api.reference", "TrustedSigner/"+name+", which "+field+" names, is not declared, so its packages could not be verified",
				"declare TrustedSigner/"+name+" or remove it from "+field)
		}
		key, ok := api.OpenPGPKeyBlock(object.Spec().Get("signedBy", "keyData").Text())
		if !object.Spec().Has("signedBy") || object.Spec().Has("sigstoreSigned") || !ok {
			return nil, failure("api.invariant", "TrustedSigner/"+name+", which "+field+" names, holds no OpenPGP public key, and RPM package signatures verify only with one",
				"set spec.signedBy.keyData on TrustedSigner/"+name+" to the package publisher's armored OpenPGP public key block")
		}
		signers = append(signers, PackageSigner{KeyData: key, Name: name})
	}
	return signers, nil
}

func packageSigners(catalog api.Catalog, cluster api.Object) (PackageSigners, error) {
	var result PackageSigners
	for _, role := range PackageSignerRoles() {
		signers, err := DeclaredPackageSigners(catalog, cluster, role)
		if err != nil {
			return PackageSigners{}, err
		}
		if role == PackageSignerCeph {
			result.Ceph = signers
		} else {
			result.Platform = signers
		}
	}
	for _, role := range PackageSignerRoles() {
		if len(result.role(role)) == 0 {
			noun := map[string]string{PackageSignerCeph: "Ceph product", PackageSignerPlatform: "RHEL platform"}[role]
			return PackageSigners{}, failure("api.required", cluster.Identity()+" names no TrustedSigner in spec.packages."+role+".signerRefs, so its "+noun+" packages could not be verified before they are installed",
				"declare a TrustedSigner whose spec.signedBy holds the "+noun+" package publisher's key, and name it in spec.packages."+role+".signerRefs on "+cluster.Identity())
		}
		if len(result.role(role)) > MaxPackageSigners {
			return PackageSigners{}, failure("api.invariant", cluster.Identity()+" names more than "+strconv.Itoa(MaxPackageSigners)+" TrustedSigners in spec.packages."+role+".signerRefs",
				"keep at most "+strconv.Itoa(MaxPackageSigners)+" signers in spec.packages."+role+".signerRefs")
		}
	}
	return result, nil
}

func (s PackageSigners) valid() bool {
	for _, role := range PackageSignerRoles() {
		signers := s.role(role)
		if len(signers) == 0 || len(signers) > MaxPackageSigners {
			return false
		}
		seen := map[string]bool{}
		for _, signer := range signers {
			key, ok := api.OpenPGPKeyBlock(signer.KeyData)
			if seen[signer.Name] || !api.ValidLexical(api.LexicalName, signer.Name) || !ok || key != signer.KeyData {
				return false
			}
			seen[signer.Name] = true
		}
	}
	return true
}
