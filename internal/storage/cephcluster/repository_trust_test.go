package cephcluster

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestPackageRepositoryTrustBundleRequiresAnAuthoredRepository(t *testing.T) {
	const field = "$.spec.packageRepositoryTrustBundleRef"
	refuses := func(name string, cluster api.Object, catalog api.Catalog) {
		t.Helper()
		bundled := cluster.WithSpec(cluster.Spec().WithPath(api.StringValue("ca"), "packageRepositoryTrustBundleRef"))
		issues := issuesAt(Validate(bundled, replace(catalog, bundled)), field)
		if len(issues) != 1 || issues[0].Code != "api.invariant" ||
			issues[0].Message != "spec.packageRepositoryTrustBundleRef verifies only an authored spec.packageRepository, and this CephCluster sets none" ||
			issues[0].Remediation != "set spec.packageRepository to the HTTPS repository this bundle verifies, or remove spec.packageRepositoryTrustBundleRef" {
			t.Fatalf("%s: %+v", name, issues)
		}
		authored := bundled.WithSpec(bundled.Spec().WithPath(api.StringValue("https://packages.example.test/ceph"), "packageRepository"))
		if issues := issuesAt(Validate(authored, replace(catalog, authored)), field); len(issues) != 0 {
			t.Fatalf("%s with an authored repository: %+v", name, issues)
		}
	}
	ibm, catalog := vendorCluster(t)
	refuses("ibm", ibm, catalog)
	oss := fixtureCatalog()
	refuses("oss", find(t, oss, api.CephCluster, "storage"), oss)
}

func TestPackageSignerRolesAdmitOnlyOpenPGPSigners(t *testing.T) {
	cluster, catalog := vendorCluster(t)
	catalog = replace(replace(catalog, object(api.TrustedSigner, "gpg", m("signedBy", m("keyData", "an armored block")))),
		object(api.TrustedSigner, "cosign", m("sigstoreSigned", m("keyData", "a PEM key"))))
	for _, role := range []string{"ceph", "platform"} {
		named := cluster.WithSpec(cluster.Spec().WithPath(api.StringList("gpg", "cosign"), "packages", role, "signerRefs"))
		issues := issuesAt(Validate(named, replace(catalog, named)), "$.spec.packages."+role+".signerRefs[1]")
		if len(issues) != 1 || issues[0].Code != "api.invariant" ||
			issues[0].Message != "TrustedSigner/cosign is a sigstoreSigned signer, and RPM package signatures verify only with an OpenPGP key" ||
			issues[0].Remediation != "name a TrustedSigner whose spec.signedBy holds the package publisher's OpenPGP key in spec.packages."+role+".signerRefs" {
			t.Fatalf("%s: %+v", role, issues)
		}
		if issues := issuesAt(Validate(named, replace(catalog, named)), "$.spec.packages."+role+".signerRefs[0]"); len(issues) != 0 {
			t.Fatalf("%s: an OpenPGP signer refused: %+v", role, issues)
		}
	}
}
