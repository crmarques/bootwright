package ceph

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func throwawayPackageKey(label string) string {
	body := sha256.Sum256([]byte("a throwaway package signer the Ceph tests generate: " + label))
	packet := append([]byte{0x99, 0x00, byte(len(body))}, body[:]...)
	return "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + base64.StdEncoding.EncodeToString(packet) + "\n-----END PGP PUBLIC KEY BLOCK-----\n"
}

func packageSignerObjects() []api.Object {
	return []api.Object{
		api.NewObject(api.TrustedSigner, "ceph-packages", api.Value{}, requestMap("signedBy", requestMap("keyData", throwawayPackageKey("ceph")))),
		api.NewObject(api.TrustedSigner, "platform-packages", api.Value{}, requestMap("signedBy", requestMap("keyData", throwawayPackageKey("platform")))),
	}
}

func testPackageSigners() PackageSigners {
	return PackageSigners{Ceph: []PackageSigner{{KeyData: throwawayPackageKey("ceph"), Name: "ceph-packages"}},
		Platform: []PackageSigner{{KeyData: throwawayPackageKey("platform"), Name: "platform-packages"}}}
}

func packageSignerRefs() api.Value {
	return requestMap("ceph", requestMap("signerRefs", api.StringList("ceph-packages")), "platform", requestMap("signerRefs", api.StringList("platform-packages")))
}

func withCatalogObject(catalog api.Catalog, replacement api.Object) api.Catalog {
	objects := catalog.Objects()
	for i, object := range objects {
		if object.Identity() == replacement.Identity() {
			objects[i] = replacement
		}
	}
	return api.NewCatalog(objects)
}

func packagesOf(t *testing.T, catalog api.Catalog) (*PackageRequest, error) {
	t.Helper()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	r, err := baseRequest(catalog, cluster, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	r.Controller = "controller"
	return packageSources(catalog, r, "synthetic", "ctx-cccccccccccccccccccccccccccccccc")
}

func TestThePackageRequestBindsEachSignerRolesDeclaredKeys(t *testing.T) {
	packages, err := packagesOf(t, packageCatalog())
	if err != nil {
		t.Fatal(err)
	}
	want := PackageSigners{Ceph: []PackageSigner{{KeyData: throwawayPackageKey("ceph"), Name: "ceph-packages"}},
		Platform: []PackageSigner{{KeyData: throwawayPackageKey("platform"), Name: "platform-packages"}}}
	if !slices.Equal(packages.Signers.Ceph, want.Ceph) || !slices.Equal(packages.Signers.Platform, want.Platform) || !packages.Signers.valid() {
		t.Fatalf("signers %+v", packages.Signers)
	}
}

func TestAClusterWithoutAPackageSignerRoleRefusesAtPlan(t *testing.T) {
	catalog := packageCatalog()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	for _, role := range []string{"ceph", "platform"} {
		for name, edit := range map[string]api.Value{
			"empty":   cluster.Spec().WithPath(api.StringList(), "packages", role, "signerRefs"),
			"omitted": cluster.Spec().WithPath(requestMap(otherRole(role), requestMap("signerRefs", api.StringList(otherRole(role)+"-packages"))), "packages"),
		} {
			_, err := packagesOf(t, withCatalogObject(catalog, cluster.WithSpec(edit)))
			var refusal *diagnostics.Failure
			if !errors.As(err, &refusal) || len(refusal.Diagnostics) != 1 || refusal.Diagnostics[0].Code != "api.required" ||
				refusal.Diagnostics[0].Message != "CephCluster/example names no TrustedSigner in spec.packages."+role+".signerRefs, so its "+roleNoun(role)+" packages could not be verified before they are installed" ||
				refusal.Diagnostics[0].Remediation != "declare a TrustedSigner whose spec.signedBy holds the "+roleNoun(role)+" package publisher's key, and name it in spec.packages."+role+".signerRefs on CephCluster/example" {
				t.Fatalf("%s %s: %v", role, name, err)
			}
		}
	}
}

func TestAPackageSignerRefThatHoldsNoOpenPGPKeyRefusesNamingIt(t *testing.T) {
	catalog := packageCatalog()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	sigstore := api.NewObject(api.TrustedSigner, "cosign", api.Value{}, requestMap("sigstoreSigned", requestMap("keyData", "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n")))
	broken := api.NewObject(api.TrustedSigner, "broken", api.Value{}, requestMap("signedBy", requestMap("keyData", "not a key")))
	catalog = api.NewCatalog(append(catalog.Objects(), sigstore, broken))
	for ref, code := range map[string]string{"absent": "api.reference", "cosign": "api.invariant", "broken": "api.invariant"} {
		edited := cluster.WithSpec(cluster.Spec().WithPath(api.StringList("ceph-packages", ref), "packages", "ceph", "signerRefs"))
		_, err := packagesOf(t, withCatalogObject(catalog, edited))
		var refusal *diagnostics.Failure
		if !errors.As(err, &refusal) || len(refusal.Diagnostics) != 1 || refusal.Diagnostics[0].Code != code ||
			!strings.Contains(refusal.Diagnostics[0].Message, "TrustedSigner/"+ref) || !strings.Contains(refusal.Diagnostics[0].Message, "spec.packages.ceph.signerRefs on CephCluster/example") {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

func TestARoleWithMoreSignersThanTheFrozenRequestHoldsRefusesAtPlan(t *testing.T) {
	catalog := packageCatalog()
	cluster, _ := catalog.Find(api.CephCluster, "example")
	objects := catalog.Objects()
	var names []string
	for index := range MaxPackageSigners + 1 {
		name := "ceph-" + strconv.Itoa(index)
		names = append(names, name)
		objects = append(objects, api.NewObject(api.TrustedSigner, name, api.Value{}, requestMap("signedBy", requestMap("keyData", throwawayPackageKey(name)))))
	}
	edited := cluster.WithSpec(cluster.Spec().WithPath(api.StringList(names...), "packages", "ceph", "signerRefs"))
	_, err := packagesOf(t, withCatalogObject(api.NewCatalog(objects), edited))
	var refusal *diagnostics.Failure
	if !errors.As(err, &refusal) || len(refusal.Diagnostics) != 1 || refusal.Diagnostics[0].Code != "api.invariant" ||
		!strings.Contains(refusal.Diagnostics[0].Message, "more than 8 TrustedSigners in spec.packages.ceph.signerRefs") {
		t.Fatalf("nine signers: %v", err)
	}
}

func otherRole(role string) string {
	if role == "ceph" {
		return "platform"
	}
	return "ceph"
}

func roleNoun(role string) string {
	if role == "ceph" {
		return "Ceph product"
	}
	return "RHEL platform"
}

func TestAChangedSignerKeyMovesTheHostRequest(t *testing.T) {
	canonical := func(catalog api.Catalog) []byte {
		t.Helper()
		packages, err := packagesOf(t, catalog)
		if err != nil {
			t.Fatal(err)
		}
		r := packageRequest(t)
		r.Packages = packages
		data, err := HostRequest{Version: HostVersion, Cluster: scopeOf(r), Host: r.Hosts[0].Name, ImagesSeconds: hostImagesBudget}.canonical()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	catalog := packageCatalog()
	before := canonical(catalog)
	signer, _ := catalog.Find(api.TrustedSigner, "platform-packages")
	after := canonical(withCatalogObject(catalog, signer.WithSpec(requestMap("signedBy", requestMap("keyData", throwawayPackageKey("rotated"))))))
	if bytes.Equal(before, after) {
		t.Fatal("a changed package signer key did not move the frozen host request")
	}
}

func TestAFrozenPackageSignerSetMustBeComplete(t *testing.T) {
	valid := PackageSigners{Ceph: []PackageSigner{{KeyData: throwawayPackageKey("ceph"), Name: "a"}}, Platform: []PackageSigner{{KeyData: throwawayPackageKey("platform"), Name: "b"}}}
	if !valid.valid() {
		t.Fatal("a complete signer set refused")
	}
	for name, signers := range map[string]PackageSigners{
		"no platform": {Ceph: valid.Ceph},
		"no ceph":     {Platform: valid.Platform},
		"not a key":   {Ceph: []PackageSigner{{KeyData: "a key", Name: "a"}}, Platform: valid.Platform},
		"duplicate":   {Ceph: []PackageSigner{valid.Ceph[0], valid.Ceph[0]}, Platform: valid.Platform},
		"unnamed":     {Ceph: []PackageSigner{{KeyData: valid.Ceph[0].KeyData}}, Platform: valid.Platform},
		"uncanonical": {Ceph: []PackageSigner{{KeyData: "Comment: x\n" + valid.Ceph[0].KeyData, Name: "a"}}, Platform: valid.Platform},
		"too many":    {Ceph: make([]PackageSigner, MaxPackageSigners+1), Platform: valid.Platform},
	} {
		if signers.valid() {
			t.Fatalf("%s: accepted", name)
		}
	}
}
