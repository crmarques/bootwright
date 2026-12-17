package toolpolicy

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/protected"
)

const (
	fpr1 = "A1B2C3D4E5F60718293A4B5C6D7E8F9001122334"
	fpr2 = "B1B2C3D4E5F60718293A4B5C6D7E8F9001122334"
	hex1 = "1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a"
)

const redhat = `{"signers":{"redhat":{"keyFile":"/etc/bootwright/trust/signers/redhat.asc","fingerprint":"` + fpr1 + `",
 "tools":["openshift-clients","openshift-install","oc-mirror"],"origins":["mirror.openshift.com"],
 "signedList":{"file":"sha256sum.txt.gpg"}}}}`

// Proves: CONTROLLER-34
func TestDecodeAcceptsEveryField(t *testing.T) {
	data := `{"signers":{"helm":{"keyFile":"/etc/bootwright/trust/signers/helm.asc","fingerprint":"` + fpr2 + `","tools":["helm"],"origins":["get.helm.sh"],"perFile":{"suffix":".asc"}}},
	"runningClients":{"4.22.3":{"version":"4.22.1","sha256":"` + hex1 + `"}},
	"virtualization":{"lab":{"version":"1.10.0","sha256":"` + hex1 + `","serverVersion":"v1.10.0"}},
	"downloads":{"kustomize-5.8.3":"` + hex1 + `"},"releaseImages":{"4.22.22":"` + hex1 + `"},"revoked":["` + hex1 + `"]}`
	p, err := Decode([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if p.Digest() == "" || !p.IsRevoked(hex1) || p.Signers["helm"].PerFile.Suffix != ".asc" {
		t.Fatalf("decoded %+v", p)
	}
	encoded, err := Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if twice, _ := Encode(again); string(twice) != string(encoded) || !strings.HasSuffix(string(encoded), "}\n") {
		t.Fatalf("encoding is not canonical:\n%s", encoded)
	}
}

// Proves: CONTROLLER-34, TRUST-47
func TestDecodeRefusesInvalidFields(t *testing.T) {
	signer := func(body string) string {
		return `{"signers":{"redhat":{"keyFile":"/etc/bootwright/trust/signers/redhat.asc","fingerprint":"` + fpr1 + `",` + body + `}}}`
	}
	list := `"checksumList":{"file":"sha256sum.txt","signature":"sha256sum.txt.gpg"}`
	scope := `"tools":["openshift-clients"],"origins":["mirror.openshift.com"],`
	for name, data := range map[string]string{
		"unknown member":      `{"approvals":{}}`,
		"repeated member":     `{"revoked":[],"revoked":[]}`,
		"trailing value":      `{} {}`,
		"short digest":        `{"downloads":{"helm-4.3.3":"abc"}}`,
		"upper-case digest":   `{"downloads":{"helm-4.3.3":"` + strings.ToUpper(hex1) + `"}}`,
		"virtctl download":    `{"downloads":{"virtctl-1.10.0":"` + hex1 + `"}}`,
		"minor download":      `{"downloads":{"helm-4.3":"` + hex1 + `"}}`,
		"repeated revocation": `{"revoked":["` + hex1 + `","` + hex1 + `"]}`,
		"other minor client":  `{"runningClients":{"4.22.3":{"version":"4.21.1","sha256":"` + hex1 + `"}}}`,
		"no server version":   `{"virtualization":{"lab":{"version":"1.10.0","sha256":"` + hex1 + `"}}}`,
		"bad name":            `{"signers":{"Red_Hat":{}}}`,
		"other key path":      strings.Replace(signer(scope+list), "/etc/bootwright/trust/signers/redhat.asc", "/etc/bootwright/keys/redhat.asc", 1),
		"short fingerprint":   strings.Replace(signer(scope+list), fpr1, "01122334", 1),
		"lower fingerprint":   strings.Replace(signer(scope+list), fpr1, strings.ToLower(fpr1), 1),
		"no tools":            signer(`"tools":[],"origins":["mirror.openshift.com"],` + list),
		"unknown family":      signer(`"tools":["virtctl"],"origins":["github.com"],` + list),
		"repeated family":     signer(`"tools":["helm","helm"],"origins":["get.helm.sh"],` + list),
		"no fixed host":       signer(`"tools":["helm"],"origins":["mirror.openshift.com"],` + list),
		"upper-case origin":   signer(`"tools":["helm"],"origins":["get.helm.sh","CDN.example.com"],` + list),
		"origin with port":    signer(`"tools":["helm"],"origins":["get.helm.sh","cdn.example.com:443"],` + list),
		"origin with path":    signer(`"tools":["helm"],"origins":["get.helm.sh","cdn.example.com/x"],` + list),
		"no layout":           signer(`"tools":["helm"],"origins":["get.helm.sh"]`),
		"two layouts":         signer(scope + list + `,"perFile":{"suffix":".asc"}`),
		"suffix without dot":  signer(scope + `"perFile":{"suffix":"asc"}`),
		"path in layout":      signer(scope + `"checksumList":{"file":"../sha256sum.txt","signature":"s.gpg"}`),
		"same layout files":   signer(scope + `"checksumList":{"file":"s.txt","signature":"s.txt"}`),
		"dot dot suffix":      signer(scope + `"perFile":{"suffix":".."}`),
		"signed and detached": signer(scope + `"signedList":{"file":"sha256sum.txt.gpg"},` + list),
		"signed list path":    signer(scope + `"signedList":{"file":"../sha256sum.txt.gpg"}`),
		"signed list empty":   signer(scope + `"signedList":{"file":""}`),
		"signed list extra":   signer(scope + `"signedList":{"file":"s.gpg","signature":"s.sig"}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode([]byte(data))
			if code, _ := diagnostics.Carried(err); code != "trust.content-unavailable" {
				t.Fatalf("Decode(%s) = %v", data, err)
			}
			if _, err = Encode(Policy{Downloads: map[string]string{"helm-4.3": hex1}}); err == nil {
				t.Fatal("Encode wrote an invalid policy")
			}
		})
	}
}

// Proves: TRUST-47
func TestSignersNeverShareAScope(t *testing.T) {
	data := `{"signers":{
	"a":{"keyFile":"/etc/bootwright/trust/signers/a.asc","fingerprint":"` + fpr1 + `","tools":["helm"],"origins":["get.helm.sh"],"perFile":{"suffix":".asc"}},
	"b":{"keyFile":"/etc/bootwright/trust/signers/b.asc","fingerprint":"` + fpr2 + `","tools":["helm"],"origins":["get.helm.sh"],"perFile":{"suffix":".sig"}}}}`
	if _, err := Decode([]byte(data)); err == nil {
		t.Fatal("two signers cover helm on get.helm.sh")
	}
	if _, err := Decode([]byte(strings.Replace(data, fpr2, fpr1, 1))); err == nil {
		t.Fatal("two signers share a fingerprint")
	}
	p, err := Decode([]byte(redhat))
	if err != nil {
		t.Fatal(err)
	}
	if p.Signers["redhat"].Layout() != LayoutSignedList || p.Signers["redhat"].SignedList.File != "sha256sum.txt.gpg" {
		t.Fatalf("signedList layout lost: %+v", p.Signers["redhat"])
	}
	if name, _, ok := p.SignerFor("openshift-clients", "mirror.openshift.com"); !ok || name != "redhat" {
		t.Fatal("the signer does not cover its family")
	}
	for _, scope := range [][2]string{{"helm", "get.helm.sh"}, {"openshift-clients", "get.helm.sh"}, {"kustomize", "mirror.openshift.com"}} {
		if _, _, ok := p.SignerFor(scope[0], scope[1]); ok {
			t.Fatalf("the signer covers %v", scope)
		}
	}
	// Proves: CONTROLLER-34, CONTROLLER-47
	cdn := `{"signers":{"k":{"keyFile":"/etc/bootwright/trust/signers/k.asc","fingerprint":"` + fpr1 + `","tools":["kustomize"],"origins":["github.com","objects.githubusercontent.com"],"perFile":{"suffix":".asc"}}}}`
	if p, err = Decode([]byte(cdn)); err != nil || !slices.Contains(p.Signers["k"].Origins, "objects.githubusercontent.com") {
		t.Fatalf("an extra origin that a fixed location redirects to was refused: %v", err)
	}
}

func TestFamiliesAndLocations(t *testing.T) {
	if got := strings.Join(Families(), ","); got != "helm,kustomize,oc-mirror,openshift-clients,openshift-install" {
		t.Fatal(got)
	}
	if u, ok := VendorURL("openshift-clients", "4.22.23"); !ok || u != "https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/4.22.23/openshift-client-linux-4.22.23.tar.gz" {
		t.Fatal(u)
	}
	if _, ok := VendorURL("helm", "4.3"); ok {
		t.Fatal("a minor has a vendor location")
	}
	if Origin("helm") != "get.helm.sh" || Origin("kustomize") != "github.com" || Origin("virtctl") != "github.com" {
		t.Fatal("origins")
	}
	if f, v, ok := SplitArtifact("openshift-install-fips-4.22.1"); ok {
		t.Fatal(f, v)
	}
}

// Proves: CONTROLLER-34, SAFETY-54
func TestReadChecksKeyFiles(t *testing.T) {
	dir := protected.Sandbox(t)
	if p, err := Read(); err != nil || p.Digest() != "" {
		t.Fatalf("an absent file is no policy: %v", err)
	}
	data := strings.Replace(redhat, `}}}}`, `}}},"downloads":{"helm-4.3.10":"`+hex1+`"}}`, 1)
	if err := os.WriteFile(filepath.Join(dir, File), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	// An unusable key marks only its signer; the rest of the policy stays.
	unusable := func(want string) {
		t.Helper()
		p, err := Read()
		if err != nil || p.Key("redhat") != nil || !strings.Contains(p.KeyProblem("redhat"), want) || p.Downloads["helm-4.3.10"] != hex1 || len(p.Signers) != 1 {
			t.Fatalf("Read = %+v, %q, %v", p.Signers, p.KeyProblem("redhat"), err)
		}
	}
	unusable("is missing")
	keys := filepath.Join(dir, SignerDir)
	if err := os.MkdirAll(keys, 0755); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(keys, "redhat.asc")
	if err := os.WriteFile(key, []byte("not a key"), 0644); err != nil {
		t.Fatal(err)
	}
	unusable("not one ASCII-armored public key block")
	armored := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nxjMEZQ==\n-----END PGP PUBLIC KEY BLOCK-----\n"
	if err := os.WriteFile(key, []byte(armored), 0644); err != nil {
		t.Fatal(err)
	}
	p, err := Read()
	if err != nil || string(p.Key("redhat")) != armored || p.KeyProblem("redhat") != "" {
		t.Fatalf("Read = %v", err)
	}
	if err = os.Chmod(key, 0664); err != nil {
		t.Fatal(err)
	}
	unusable("is unsafe")
	if err = os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(key, []byte(strings.Repeat("x", MaxKeySize+1)), 0644); err != nil {
		t.Fatal(err)
	}
	unusable("larger than 64 KiB")
	if err = os.Chmod(filepath.Join(dir, File), 0664); err != nil {
		t.Fatal(err)
	}
	if _, err = Read(); err == nil {
		t.Fatal("a group-writable tools.json was accepted")
	}
}

func TestDearmor(t *testing.T) {
	good := "-----BEGIN PGP PUBLIC KEY BLOCK-----\nComment: synthetic\n\nxjMEZQ==\n=" + crcText([]byte{0xc6, 0x33, 0x04, 0x65}) + "\n-----END PGP PUBLIC KEY BLOCK-----"
	if b, ok := dearmor([]byte(good)); !ok || len(b) != 4 {
		t.Fatal("a valid block was refused")
	}
	for name, data := range map[string]string{
		"bad checksum": strings.Replace(good, "\n=", "\n=AAAA", 1),
		"two blocks":   good + "\n" + good,
		"private":      strings.ReplaceAll(good, "PUBLIC KEY", "PRIVATE KEY"),
		"junk after":   good + "\nmore",
	} {
		if _, ok := dearmor([]byte(data)); ok {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Proves: CONTROLLER-49
func TestKeyBlock(t *testing.T) {
	block := "-----BEGIN PGP PUBLIC KEY BLOCK-----\nVersion: GnuPG v2.0.22 (GNU/Linux)\n\nxjMEZQ==\n=" + crcText([]byte{0xc6, 0x33, 0x04, 0x65}) + "\n-----END PGP PUBLIC KEY BLOCK-----"
	want := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\nxjMEZQ==\n=" + crcText([]byte{0xc6, 0x33, 0x04, 0x65}) + "\n-----END PGP PUBLIC KEY BLOCK-----\n"
	header := "pub   4096R/FD431D51 2009-10-22\n      Key fingerprint = 567E 347A D004 4ADE 55BA  8A5F 199E 2F91 FD43 1D51\nuid                  Vendor <security@example.com>\n\n"
	for name, data := range map[string]string{
		"bare":        block,
		"text before": header + block + "\n",
		"text around": header + strings.ReplaceAll(block, "\n", "\r\n") + "\r\nsee the vendor page\n",
	} {
		got, err := KeyBlock([]byte(data))
		if err != nil || string(got) != want || !armoredPublicKey(got) {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	long := make([]byte, 100)
	if got, err := KeyBlock(armor(long)); err != nil || !bytes.Equal(got, armor(long)) || strings.Count(string(got), "\n") != 7 {
		t.Errorf("re-encoding a block changed it: %q %v", got, err)
	}
	private := strings.ReplaceAll(block, "PUBLIC KEY", "PRIVATE KEY")
	for name, tc := range map[string]struct{ data, reason string }{
		"two blocks":      {block + "\n" + block, "armor line other than"},
		"private after":   {block + "\n" + private, "secret key material"},
		"private alone":   {private, "secret key material"},
		"signature after": {block + "\n-----BEGIN PGP SIGNATURE-----\n\nxjMEZQ==\n-----END PGP SIGNATURE-----", "armor line other than"},
		"marker in text":  {"the key follows -----BEGIN PGP PUBLIC KEY BLOCK-----\n" + block, "armor line other than"},
		"nested marker":   {strings.Replace(block, "\n\n", "\n\n-----BEGIN PGP MESSAGE-----\n", 1), "armor line other than"},
		"no end":          {header + strings.TrimSuffix(block, "-----END PGP PUBLIC KEY BLOCK-----"), "not one ASCII-armored"},
		"bad checksum":    {header + strings.Replace(block, "\n=", "\n=AAAA", 1), "not one ASCII-armored"},
		"oversize":        {strings.Repeat("x", MaxKeySize) + block, "larger than 64 KiB"},
	} {
		got, err := KeyBlock([]byte(tc.data))
		if err == nil || got != nil || !errors.Is(err, diagnostics.ErrSignerKeyRefused) || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func crcText(data []byte) string {
	c := crc24(data)
	return b64([]byte{byte(c >> 16), byte(c >> 8), byte(c)})
}
