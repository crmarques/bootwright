package keyring

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/crmarques/bootwright/internal/fail"
)

var declared = map[string]Spec{
	"serving":  {Type: "tlsCertificate", Generate: &Generate{IssuerRef: "ca", CommonName: "files.example.com", DNSNames: []string{"files.example.com"}, IPAddresses: []string{"192.0.2.7", "2001:db8::7"}, ValidityDays: 3650}},
	"bundle":   {Type: "caBundle", Generate: &Generate{AuthorityRefs: []string{"other-ca", "ca"}}},
	"ca":       {Type: "tlsCertificate", Generate: &Generate{Authority: true, CommonName: "ca", ValidityDays: 30}},
	"other-ca": {Type: "tlsCertificate", Generate: &Generate{Authority: true, CommonName: "other", ValidityDays: 60}},
	"signer":   {Type: "tlsCertificate", Generate: &Generate{Authority: true, IssuerRef: "ca", CommonName: "signer", ValidityDays: 3650}},
	"token":    {Type: "token", Generate: &Generate{Bytes: 32}},
	"login":    {Type: "usernamePassword", Generate: &Generate{Bytes: 16, Username: "root"}},
	"key":      {Type: "sshKeyPair", Generate: &Generate{KeyType: "ed25519", Comment: "op@example.com"}},
	"key-ec":   {Type: "sshKeyPair", Generate: &Generate{KeyType: "ecdsaP256"}},
	"key-rsa":  {Type: "sshKeyPair", Generate: &Generate{KeyType: "rsa"}},
	"given":    {Type: "token"},
}

func generated(t *testing.T, names ...string) Ring {
	t.Helper()
	ring := Ring{}
	if _, err := ring.Generate(declared, names...); err != nil {
		t.Fatal(err)
	}
	return ring
}

func leaf(t *testing.T, data []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(data)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func wantInvalid(t *testing.T, err error, part, text string) {
	t.Helper()
	all := fail.All(err)
	if len(all) != 1 || all[0].Code != "secrets.value-invalid" || all[0].Path != part || !strings.Contains(all[0].Message, text) {
		t.Fatalf("got %v, want part %q with %q", err, part, text)
	}
}

// Proves: SECRETS-17, SECRETS-15, SECRETS-118
func TestGenerateMakesAuthoritiesFirstAndReplacesNothing(t *testing.T) {
	ring := Ring{}
	made, err := ring.Generate(declared, "serving", "bundle", "token")
	if err != nil || !slices.Equal(made, []string{"ca", "serving", "other-ca", "bundle", "token"}) {
		t.Fatal(made, err)
	}
	if want := string(ring["Secret/other-ca"].Parts["tls.crt"]) + string(ring["Secret/ca"].Parts["tls.crt"]); string(ring["Secret/bundle"].Parts["ca.crt"]) != want {
		t.Fatal("the bundle holds something else")
	}
	before := maps.Clone(ring)
	if made, err = ring.Generate(declared, "serving", "bundle", "token", "ca"); err != nil || len(made) != 0 {
		t.Fatal(made, err)
	}
	for name, v := range ring {
		if v.From != Generated || !bytes.Equal(before[name].Parts["tls.key"], v.Parts["tls.key"]) {
			t.Fatal(name, v.From)
		}
	}
	_, err = ring.Generate(declared, "given")
	wantInvalid(t, err, "", "does not say how")
	_, err = ring.Generate(declared, "undeclared")
	wantInvalid(t, err, "", "does not say how")
	_, err = ring.Generate(map[string]Spec{"token": declared["login"]}, "token")
	wantInvalid(t, err, "", "never replaced")
	_, err = Ring{}.Generate(map[string]Spec{"x": {Type: "token", Generate: &Generate{}}}, "x")
	wantInvalid(t, err, "", "below 16")
}

// Proves: SECRETS-11, SECRETS-112, SECRETS-16, SECRETS-72, SECRETS-30
func TestGeneratedCertificates(t *testing.T) {
	ring := generated(t, "serving", "bundle")
	ca, cert := leaf(t, ring["Secret/ca"].Parts["tls.crt"]), leaf(t, ring["Secret/serving"].Parts["tls.crt"])
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	for _, when := range []time.Time{time.Now(), time.Now().Add(-23 * time.Hour)} {
		for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
			for _, name := range []string{"files.example.com", "192.0.2.7", "2001:db8::7"} {
				if _, err := cert.Verify(x509.VerifyOptions{DNSName: name, Roots: pool, CurrentTime: when, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
					t.Fatal(name, err)
				}
			}
		}
	}
	if cert.NotAfter.After(ca.NotAfter) || cert.IsCA || len(cert.DNSNames) != 1 || len(cert.IPAddresses) != 2 {
		t.Fatal(cert.NotAfter, cert.DNSNames, cert.IPAddresses)
	}
	if !ca.IsCA || ca.CheckSignatureFrom(ca) != nil {
		t.Fatal("no authority")
	}
	for _, c := range []*x509.Certificate{ca, cert} {
		if key, ok := c.PublicKey.(*rsa.PublicKey); !ok || key.N.BitLen() != 2048 || c.SignatureAlgorithm != x509.SHA256WithRSA {
			t.Fatal(c.PublicKeyAlgorithm, c.SignatureAlgorithm)
		}
	}
	if _, err := tls.X509KeyPair(ring["Secret/serving"].Parts["tls.crt"], ring["Secret/serving"].Parts["tls.key"]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ring["Secret/serving"].Parts["ca.crt"], ring["Secret/ca"].Parts["tls.crt"]) || !ring["Secret/bundle"].Expires.Equal(ca.NotAfter) {
		t.Fatal(ring["Secret/bundle"].Expires, ca.NotAfter)
	}
}

// Proves: SECRETS-11, SECRETS-120
func TestAnIntermediateAuthority(t *testing.T) {
	ring := generated(t, "signer")
	parts := ring["Secret/signer"].Parts
	root, signer := leaf(t, ring["Secret/ca"].Parts["tls.crt"]), leaf(t, parts["tls.crt"])
	if !bytes.Equal(parts["ca.crt"], ring["Secret/ca"].Parts["tls.crt"]) || signer.NotAfter.After(root.NotAfter) || signer.PublicKey.(*rsa.PublicKey).Equal(root.PublicKey) {
		t.Fatal(signer.NotAfter, root.NotAfter)
	}
	pair, err := tls.X509KeyPair(parts["tls.crt"], parts["tls.key"])
	if err != nil {
		t.Fatal(err)
	}
	signs := func(authority bool, parent *x509.Certificate, key any) (*x509.Certificate, any) {
		own, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"a.example.test"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
			BasicConstraintsValid: true, IsCA: authority, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
		der, err := x509.CreateCertificate(rand.Reader, cert, parent, own.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		made, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return made, own
	}
	roots, between := x509.NewCertPool(), x509.NewCertPool()
	roots.AddCert(root)
	between.AddCert(signer)
	options := x509.VerifyOptions{DNSName: "a.example.test", Roots: roots, Intermediates: between, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}
	cert, _ := signs(false, signer, pair.PrivateKey)
	if _, err := cert.Verify(options); err != nil {
		t.Error(err)
	}
	second, key := signs(true, signer, pair.PrivateKey)
	between.AddCert(second)
	cert, _ = signs(false, second, key)
	if _, err := cert.Verify(options); err == nil {
		t.Error("it can sign another authority")
	}
	// An operator can set an authority that may not sign another one.
	ring["Secret/ca"] = ring["Secret/signer"]
	delete(ring, "Secret/signer")
	if _, err := ring.Generate(declared, "signer"); err == nil || !strings.Contains(err.Error(), "the name of its authority") {
		t.Error(err)
	}
	other := maps.Clone(declared)
	other["signer"] = Spec{Type: "tlsCertificate", Generate: &Generate{Authority: true, IssuerRef: "ca", CommonName: "another", ValidityDays: 3650}}
	if _, err := ring.Generate(other, "signer"); err == nil || !strings.Contains(err.Error(), "path length 0") {
		t.Error(err)
	}
}

// Proves: SECRETS-10, SECRETS-19
func TestGeneratedLogins(t *testing.T) {
	ring := generated(t, "token", "login", "key", "key-ec", "key-rsa")
	for name, size := range map[string]int{"token": 32, "login": 16} {
		v := ring[Name(name)]
		text := string(slices.Concat(v.Parts["token"], v.Parts["password"]))
		if data, err := base64.RawURLEncoding.DecodeString(text); err != nil || len(data) != size {
			t.Fatal(name, len(data), err)
		}
	}
	if string(ring["Secret/login"].Parts["username"]) != "root" {
		t.Fatal("another user name")
	}
	for name, kind := range map[string]string{"key": ssh.KeyAlgoED25519, "key-ec": ssh.KeyAlgoECDSA256, "key-rsa": ssh.KeyAlgoRSA} {
		v := ring[Name(name)]
		signer, err := ssh.ParsePrivateKey(v.Parts["ssh-privatekey"])
		if err != nil || signer.PublicKey().Type() != kind || !bytes.HasPrefix(v.Parts["ssh-privatekey"], []byte("-----BEGIN OPENSSH PRIVATE KEY-----")) {
			t.Fatal(name, err)
		}
		_, comment, _, _, err := ssh.ParseAuthorizedKey(v.Parts["ssh-publickey"])
		if err != nil || comment != declared[name].Generate.Comment {
			t.Fatal(name, comment, err)
		}
	}
}

// Proves: SECRETS-45, SECRETS-46, SECRETS-48
func TestSetChecksTheWholeValue(t *testing.T) {
	made := generated(t, "serving", "other-ca", "key", "key-ec")
	serving, other, key := made["Secret/serving"].Parts, made["Secret/other-ca"].Parts, made["Secret/key"].Parts
	_, private, err := func() (*rsa.PublicKey, *rsa.PrivateKey, error) {
		k, err := rsa.GenerateKey(rand.Reader, 1024)
		return nil, k, err
	}()
	if err != nil {
		t.Skip("this build of Go makes no short RSA key:", err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	if err != nil {
		t.Fatal(err)
	}
	short := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	shortKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(private)})
	signer, err := ssh.ParseRawPrivateKey(key["ssh-privatekey"])
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(signer, "", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	locked := pem.EncodeToMemory(block)
	type parts = map[string][]byte
	text := func(s string) []byte { return []byte(s) }
	for _, c := range []struct {
		kind       string
		given      parts
		part, text string
	}{
		{"token", parts{}, "token", "missing"},
		{"token", parts{"token": text("\n")}, "token", "missing"},
		{"token", parts{"token": text("a\nb")}, "token", "line break"},
		{"token", parts{"password": text("a")}, "password", "no such part"},
		{"usernamePassword", parts{"password": text("a")}, "username", "missing"},
		{"usernamePassword", parts{"": text("a")}, "", "several parts"},
		{"caBundle", parts{"": text("x")}, "ca.crt", "PEM"},
		{"caBundle", parts{"": serving["tls.key"]}, "ca.crt", "PEM"},
		{"caBundle", parts{"": slices.Concat(other["tls.crt"], text("rest"))}, "ca.crt", "PEM"},
		{"caBundle", parts{"": short}, "ca.crt", "2048"},
		{"caBundle", parts{"": other["tls.crt"][:200]}, "ca.crt", "PEM"},
		{"caBundle", parts{"": slices.Concat(other["tls.crt"], serving["tls.crt"][:200], text("\n"), other["tls.crt"])}, "ca.crt", "PEM"},
		{"caBundle", parts{"": slices.Concat(serving["tls.key"][:200], text("\n"), other["tls.crt"])}, "ca.crt", "PEM"},
		{"caBundle", parts{"": slices.Concat(serving["tls.key"][1:], other["tls.crt"])}, "ca.crt", "PEM"},
		{"caBundle", parts{"": slices.Concat(serving["tls.crt"][1:], other["tls.crt"])}, "ca.crt", "PEM"},
		{"caBundle", parts{"": bytes.Replace(other["tls.crt"], text("-----\n"), text("-----\nX: hidden\n\n"), 1)}, "ca.crt", "PEM"},
		{"tlsCertificate", parts{"tls.crt": serving["tls.crt"]}, "tls.key", "missing"},
		{"tlsCertificate", parts{"tls.crt": serving["tls.crt"], "tls.key": other["tls.key"]}, "tls.key", "not the key"},
		{"tlsCertificate", parts{"tls.crt": serving["tls.crt"], "tls.key": serving["tls.key"], "ca.crt": text("x")}, "ca.crt", "PEM"},
		{"tlsCertificate", parts{"tls.crt": serving["tls.crt"], "tls.key": pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: text("x")})}, "tls.key", "passphrase"},
		{"sshKeyPair", parts{"ssh-publickey": key["ssh-publickey"]}, "ssh-privatekey", "missing"},
		{"sshKeyPair", parts{"ssh-privatekey": key["ssh-privatekey"], "ssh-publickey": made["Secret/key-ec"].Parts["ssh-publickey"]}, "ssh-publickey", "another"},
		{"sshKeyPair", parts{"ssh-privatekey": locked}, "ssh-privatekey", "passphrase"},
		{"sshKeyPair", parts{"ssh-privatekey": shortKey}, "ssh-privatekey", "2048"},
		{"dockerConfigJson", parts{"": text("[]")}, ".dockerconfigjson", "JSON"},
		{"other", parts{}, "", "unknown"},
	} {
		ring := Ring{}
		wantInvalid(t, ring.Set("Secret/x", Spec{Type: c.kind}, c.given), c.part, c.text)
		if len(ring) != 0 {
			t.Fatal("a refused value was stored")
		}
	}
	wantInvalid(t, Ring{}.Set("Secret/x", Spec{Type: "opaque", Parts: []string{"../x"}}, parts{"../x": text("a")}), "../x", "this name")

	ring := Ring{}
	set := func(name string, spec Spec, given parts) Value {
		t.Helper()
		if err := ring.Set(name, spec, given); err != nil {
			t.Fatal(err)
		}
		return ring[name]
	}
	if v := set("Secret/t", Spec{Type: "token"}, parts{"": text("abc\r\n")}); string(v.Parts["token"]) != "abc" || v.From != Operator {
		t.Fatalf("%q", v.Parts)
	}
	login := Spec{Type: "usernamePassword"}
	// Only the certificates stay: everybody may see this part.
	if v := set("Secret/b", Spec{Type: "caBundle"}, parts{"": slices.Concat(text("# one\n"), other["tls.crt"], text("\n# two\n"), other["tls.crt"])}); !bytes.Equal(v.Parts["ca.crt"], slices.Repeat(other["tls.crt"], 2)) {
		t.Fatalf("%q", v.Parts["ca.crt"])
	}
	set("Secret/l", login, parts{"username": text("ada\n"), "password": text(" one ")})
	if v := set("Secret/l", login, parts{"password": text("two")}); string(v.Parts["username"]) != "ada" || string(v.Parts["password"]) != "two" {
		t.Fatalf("%q", v.Parts)
	}
	pair := Spec{Type: "sshKeyPair"}
	set("Secret/k", pair, key)
	if v := set("Secret/k", pair, parts{"ssh-privatekey": made["Secret/key-ec"].Parts["ssh-privatekey"]}); !bytes.Equal(v.Parts["ssh-publickey"], made["Secret/key-ec"].Parts["ssh-publickey"]) {
		t.Fatalf("%q", v.Parts["ssh-publickey"])
	}
	opaque := Spec{Type: "opaque", Parts: []string{"a", ".b"}}
	set("Secret/o", opaque, parts{"a": text("1\n"), ".b": text("2")})
	if v := set("Secret/o", Spec{Type: "opaque", Parts: []string{"a", "c"}}, parts{"c": text("3")}); len(v.Parts) != 2 || string(v.Parts["a"]) != "1\n" {
		t.Fatalf("%q", v.Parts)
	}
	// Another type starts anew.
	set("Secret/o", Spec{Type: "token"}, parts{"token": text("t")})
	if got := ring.Missing("Secret/o", opaque); !slices.Equal(got, []string{"a", ".b"}) {
		t.Fatal(got)
	}
	if got := ring.Missing("Secret/o", Spec{Type: "token"}); len(got) != 0 {
		t.Fatal(got)
	}
}

// Proves: SECRETS-114, SECRETS-115
func TestValuesOfUnits(t *testing.T) {
	ring := generated(t, "token")
	opaque := Spec{Type: "opaque", Parts: []string{"kubeconfig"}}
	unit, name := "KubernetesCluster/hub", "KubernetesCluster/hub/kubeconfig"
	end := time.Now().Add(time.Hour)
	for _, text := range []string{"one", "two"} {
		if err := ring.Give(name, opaque, unit, map[string][]byte{"kubeconfig": []byte(text)}, end); err != nil {
			t.Fatal(err)
		}
	}
	if v := ring[name]; string(v.Parts["kubeconfig"]) != "two" || !v.Expires.Equal(end) || v.From != unit {
		t.Fatal(v)
	}
	if err := ring.Give("Secret/filled", Spec{Type: "token"}, unit, map[string][]byte{"token": []byte("x")}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	wantInvalid(t, ring.Give("Secret/token", Spec{Type: "token"}, unit, map[string][]byte{"token": []byte("x")}, time.Time{}), "", "there already")
	wantInvalid(t, ring.Give("Secret/filled", Spec{Type: "token"}, "GitServer/main", map[string][]byte{"token": []byte("x")}, time.Time{}), "", unit)
	ring["KubernetesCluster/hub2/kubeconfig"] = Value{Type: "opaque", From: "KubernetesCluster/hub2"}
	if err := ring.Set("storage@hub/login/token", Spec{Type: "token"}, map[string][]byte{"": []byte("by hand")}); err != nil {
		t.Fatal(err)
	}
	given := []string{"storage@hub/login/token", "Secret/token"}
	kept := maps.Clone(ring)
	if kept.Drop(unit, given, "storage@hub/login/token"); kept["storage@hub/login/token"].Parts == nil {
		t.Fatal("a value is gone that should stay")
	}
	// The record says that the unit gave them, so they go, although the operator has replaced them since.
	first, second := ring.Drop(unit, given), ring.Drop(unit, nil)
	if names := slices.Sorted(maps.Keys(ring)); !first || second || !slices.Equal(names, []string{"KubernetesCluster/hub2/kubeconfig"}) {
		t.Fatal(first, second, names)
	}
}

// A page of a runbook stores a value for its unit. Only one of the same unit is replaced.
//
// Proves: RUNBOOK-45, SECRETS-114
func TestValuesOfPages(t *testing.T) {
	ring, unit := generated(t, "login"), "ObjectUser/user"
	spec := Spec{Type: "usernamePassword"}
	parts := func(password string) map[string][]byte {
		return map[string][]byte{"username": []byte("root"), "password": []byte(password)}
	}
	for _, text := range []string{"one", "two"} {
		if err := ring.SetFor(unit, "Secret/key", spec, parts(text)); err != nil {
			t.Fatal(err)
		}
	}
	if v := ring["Secret/key"]; v.From != unit || string(v.Parts["password"]) != "two" {
		t.Fatal(v)
	}
	wantInvalid(t, ring.SetFor(unit, "Secret/other", spec, map[string][]byte{"username": []byte("root")}), "password", "missing")
	if err := ring.Set("Secret/theirs", spec, parts("mine")); err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]string{"Secret/theirs": Operator, "Secret/login": Generated, "Secret/key": unit} {
		before := maps.Clone(ring)
		of := "ObjectUser/another"
		err := ring.SetFor(of, name, spec, parts("new"))
		wantInvalid(t, err, "", of+" gives this value, but another one is there already (from: "+from+")")
		if next := fail.All(err)[0].Next; !strings.Contains(next, "`bootwright secret set --name "+name+"`") {
			t.Errorf("the message does not say what to do: %s", next)
		}
		// The operator can store the value of the page. Then the page goes on, and the value stays that of the operator.
		if err := ring.SetFor(of, name, spec, ring[name].Parts); err != nil {
			t.Error(name, err)
		}
		if !reflect.DeepEqual(ring, before) {
			t.Errorf("a refusal changes %s: %v", name, ring[name].From)
		}
	}
}

// Proves: SECRETS-22, SECRETS-26
func TestSealedKeyring(t *testing.T) {
	ring := generated(t, "serving", "token")
	key := NewKey()
	sealed, err := ring.Seal(key, "context-a")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, ring["Secret/token"].Parts["token"]) {
		t.Fatal("a value is readable")
	}
	opened, err := Open(key, sealed, "context-a")
	if err != nil || len(opened) != len(ring) || !bytes.Equal(opened["Secret/serving"].Parts["tls.key"], ring["Secret/serving"].Parts["tls.key"]) || !opened["Secret/serving"].Expires.Equal(ring["Secret/serving"].Expires) {
		t.Fatal(err)
	}
	for i := range sealed {
		sealed[i] ^= 4
		if _, err := Open(key, sealed, "context-a"); err == nil {
			t.Fatal("a changed byte was accepted", i)
		}
		sealed[i] ^= 4
	}
	for name, open := range map[string]func() (Ring, error){
		"another context": func() (Ring, error) { return Open(key, sealed, "context-b") },
		"another key":     func() (Ring, error) { return Open(NewKey(), sealed, "context-a") },
		"a short key":     func() (Ring, error) { return Open(key[:16], sealed, "context-a") },
		"a cut file":      func() (Ring, error) { return Open(key, sealed[:len(sealed)-1], "context-a") },
		"an empty file":   func() (Ring, error) { return Open(key, nil, "context-a") },
	} {
		if _, err := open(); err == nil {
			t.Fatal(name, "was accepted")
		}
	}
}

// Proves: CONTEXT-9
func TestFoundIn(t *testing.T) {
	ring := generated(t, "serving", "login")
	if err := ring.Set("Secret/short", Spec{Type: "token"}, map[string][]byte{"token": []byte("west")}); err != nil {
		t.Fatal(err)
	}
	serving, login := ring["Secret/serving"].Parts, ring["Secret/login"].Parts
	for text, want := range map[string]string{
		"west root files.example.com":                              "",
		string(serving["tls.crt"]):                                 "",
		"x" + string(login["password"]) + "y":                      "Secret/login",
		string(serving["tls.key"]):                                 "Secret/serving",
		strings.ReplaceAll(string(serving["tls.key"]), "\n", `\n`): "Secret/serving",
		base64.StdEncoding.EncodeToString(login["password"]):       "Secret/login",
	} {
		if got := ring.FoundIn([]byte(text)); got != want {
			t.Errorf("%q: found %q, want %q", text[:20], got, want)
		}
	}
	if v := ring["Secret/login"]; v.IsSecret("username") || !v.IsSecret("password") || !v.IsSecret("unknown") {
		t.Fatal("wrong secret parts")
	}
}

func TestParseSpec(t *testing.T) {
	spec, err := ParseSpec(map[string]any{"type": "token", "generate": map[string]any{"bytes": 32}})
	if err != nil || spec.Generate == nil || spec.Generate.Bytes != 32 {
		t.Fatal(spec, err)
	}
	if _, err = ParseSpec(map[string]any{"type": "token", "size": 1}); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}
