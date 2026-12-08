package mirrorfill

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

func testSigners() []ReleaseSigner {
	seed := sha256.Sum256([]byte("a throwaway signer the release tests generate"))
	der, err := x509.MarshalPKIXPublicKey(ed25519.NewKeyFromSeed(seed[:]).Public())
	if err != nil {
		panic(err)
	}
	packet := sha256.Sum256([]byte("a throwaway packet that is shaped as a public key"))
	packet[0] = 0x99
	armored := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n" + base64.StdEncoding.EncodeToString(packet[:]) + "\n-----END PGP PUBLIC KEY BLOCK-----\n"
	return []ReleaseSigner{
		{Name: "release", Type: SignerSigstore, KeyData: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))},
		{Name: "legacy", Type: SignerOpenPGP, KeyData: armored},
	}
}

func TestTheReleaseRequestCarriesTheDeclaredSignersAndStores(t *testing.T) {
	request, block := releaseRequest(t, "")
	want := ReleaseSignature{Identity: "quay.io/openshift-release-dev/ocp-release:4.21.15-x86_64", Signers: testSigners(), Stores: ReleaseSignatureStores()}
	data, _ := json.Marshal(request.Signature)
	expected, _ := json.Marshal(want)
	if string(data) != string(expected) {
		t.Fatalf("signature = %s", data)
	}
	if !strings.Contains(string(block.Request), "BEGIN PUBLIC KEY") || !strings.Contains(string(block.Request), "BEGIN PGP PUBLIC KEY BLOCK") {
		t.Fatal("the frozen request does not bind the declared public keys")
	}
	changed := clusterReleases("")
	moved := func(catalog api.Catalog) ([]Release, error) {
		releases, _ := changed(catalog)
		releases[0].Signers = releases[0].Signers[:1]
		return releases, nil
	}
	other, err := reconciliation.RequestDigest(plannedReleases(t, registryCatalog(), moved).Definitions[1])
	if err != nil || other == block.RequestDigest {
		t.Fatalf("dropping a signer kept the request digest %s: %v", other, err)
	}
}

func TestReleaseEvidenceWithoutAVerifiedSignatureIsNotAPostcondition(t *testing.T) {
	held := ReleaseEvidence{Digest: releaseDigest, Components: []ComponentEvidence{{Name: "cli", Digest: registryDigest}}, Postcondition: true}
	verified := held
	verified.Signature = &SignatureEvidence{Digest: releaseDigest, Signer: "release"}
	other := held
	other.Signature = &SignatureEvidence{Digest: registryDigest, Signer: "release"}
	if releaseProven(held) || releaseProven(other) || !releaseProven(verified) {
		t.Fatal("a release copy proved itself without a signature verified for the digest it holds")
	}
	released := ReleaseEvidence{Absent: true, Components: []ComponentEvidence{}, Postcondition: true}
	signedRemoval := released
	signedRemoval.Signature = verified.Signature
	if !releaseProven(released) || releaseProven(signedRemoval) {
		t.Fatal("a released fill does not prove itself by its absence alone")
	}
	request, block := releaseRequest(t, releaseDigest)
	for _, signature := range []SignatureEvidence{{Digest: "sha256:short", Signer: "release"}, {Digest: releaseDigest, Signer: "Not A Name"}} {
		evidence := held
		evidence.Request, evidence.Version, evidence.Signature = block.RequestDigest, ReleaseEvidenceVersion, &signature
		data, _ := json.Marshal(evidence)
		if _, err := decodeReleaseEvidence(data, block.RequestDigest); err == nil {
			t.Fatalf("evidence with signature %+v decoded", signature)
		}
	}
	if !slices.ContainsFunc(request.Signature.Signers, func(signer ReleaseSigner) bool { return signer.Name == "release" }) {
		t.Fatal("the request names no signer release")
	}
}

func TestEachSignatureRefusalNamesItsSourcesAndSigners(t *testing.T) {
	request, _ := releaseRequest(t, releaseDigest)
	refusals := releaseRefusals("lab", request)
	for reason, names := range map[string][]string{
		"signature-unreachable": {"quay.io/openshift-release-dev/ocp-release", "https://storage.googleapis.com/", "https://mirror.openshift.com/"},
		"signature-invalid":     {"TrustedSigner/release or TrustedSigner/legacy"},
		"signature-missing":     {"OpenShiftCluster/sno"},
		"signature-identity":    {request.Signature.Identity},
	} {
		text := refusalText(refusals[reason])
		for _, name := range names {
			if !strings.Contains(text, name) {
				t.Errorf("%s does not name %s: %s", reason, name, text)
			}
		}
	}
	sigstore := request
	sigstore.Signature.Signers = request.Signature.Signers[:1]
	if text := refusalText(releaseRefusals("lab", sigstore)["signature-unreachable"]); strings.Contains(text, "storage.googleapis.com") {
		t.Fatalf("a sigstore-only fill names the simple-signature stores: %s", text)
	}
}

// A signer reference the catalog cannot resolve to a usable key refuses by
// name instead of narrowing the declared set behind the user's back.
func TestReleaseSignersRefuseARefTheyCannotUse(t *testing.T) {
	keys := testSigners()
	signer := func(name, kind, key string) api.Object {
		return api.NewObject(api.TrustedSigner, name, api.Value{}, api.MapValue(api.FieldValue{Name: kind, Value: api.MapValue(api.FieldValue{Name: "keyData", Value: api.StringValue(key)})}))
	}
	cluster := func(refs ...string) api.Object {
		names := make([]api.Value, 0, len(refs))
		for _, ref := range refs {
			names = append(names, api.StringValue(ref))
		}
		return api.NewObject(api.OpenShiftCluster, "sno", api.Value{}, api.MapValue(api.FieldValue{Name: "distribution", Value: api.MapValue(
			api.FieldValue{Name: "release", Value: api.MapValue(api.FieldValue{Name: "signerRefs", Value: api.ListValue(names...)})})}))
	}
	objects := []api.Object{signer("release", SignerSigstore, keys[0].KeyData), signer("legacy", SignerOpenPGP, keys[1].KeyData),
		signer("broken", SignerSigstore, "not a key"), signer("crossed", SignerOpenPGP, keys[0].KeyData)}
	signers, err := ReleaseSigners(api.NewCatalog(append(objects, cluster("release", "legacy"))), cluster("release", "legacy"))
	if err != nil || len(signers) != 2 || signers[0].Name != "release" || signers[1].Type != SignerOpenPGP {
		t.Fatalf("signers = %+v, %v", signers, err)
	}
	for ref, code := range map[string]string{"absent": "api.reference", "broken": "api.invariant", "crossed": "api.invariant"} {
		signers, err := ReleaseSigners(api.NewCatalog(append(objects, cluster("release", ref))), cluster("release", ref))
		reported := diagnostics.Of(err)
		if signers != nil || len(reported) != 1 || reported[0].Code != code || !strings.Contains(reported[0].Message, "TrustedSigner/"+ref) ||
			!strings.Contains(reported[0].Message, "OpenShiftCluster/sno") {
			t.Errorf("%s: signers = %+v, err = %v", ref, signers, err)
		}
	}
}

func refusalText(err error) string {
	text := ""
	for _, reported := range diagnostics.Of(err) {
		text += reported.Message + " " + reported.Remediation
	}
	return text
}
