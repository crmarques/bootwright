package material

import (
	"crypto/ed25519"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"golang.org/x/crypto/ssh"
)

func authorizedKeyBase(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(key)), "\n")
}

func TestAuthorizedKeyRefusesOptionsAndUnsafeComments(t *testing.T) {
	base := authorizedKeyBase(t)
	for name, line := range map[string]string{
		"unquoted option":             "restrict " + base,
		"comment with a backslash":    base + ` back\slash`,
		"comment with a control":      base + " bell\x07comment",
		"comment with a double quote": base + ` say"hi`,
	} {
		t.Run(name, func(t *testing.T) {
			material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(line)})
			got, err := AuthorizedKey(material, "admin-key")
			if err == nil || got != "" {
				t.Fatalf("AuthorizedKey(%q) = %q, %v", line, got, err)
			}
			found := diagnostics.Of(err)
			if len(found) != 1 || found[0].Code != "secret.part" || found[0].Object == nil || found[0].Object.Kind != "Secret" || found[0].Object.Name != "admin-key" || !strings.Contains(found[0].Remediation, "Secret/admin-key") {
				t.Fatalf("refusal = %#v", found)
			}
		})
	}
}

func TestAuthorizedKeyAcceptsPublicPartAndOpaqueLine(t *testing.T) {
	base := authorizedKeyBase(t)
	pair := secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: []byte(base + "\n"), secrets.PrivateKeyPart: []byte("private")})
	got, err := AuthorizedKey(pair, "admin-key")
	if err != nil || got != base {
		t.Fatalf("sshKeyPair public part = %q, %v", got, err)
	}
	opaque := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(base + " admin@example.test\n")})
	got, err = AuthorizedKey(opaque, "admin-key")
	if err != nil || got != base+" admin@example.test" {
		t.Fatalf("opaque key = %q, %v", got, err)
	}
}

// One key reads as one digest from its public part and from its private part
// alone, and another key reads as another.
func TestPublicKeyDigestReadsOneKeyFromEitherPart(t *testing.T) {
	material := func() (secrets.Material, secrets.Material) {
		public, private, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		key, err := ssh.NewPublicKey(public)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(private, "")
		if err != nil {
			t.Fatal(err)
		}
		return secrets.NewMaterial(map[secrets.Part][]byte{secrets.PublicKeyPart: ssh.MarshalAuthorizedKey(key)}),
			secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: pem.EncodeToMemory(block)})
	}
	service := &Service{}
	publicOnly, privateOnly := material()
	fromPublic, publicRead := service.PublicKeyDigest(publicOnly)
	fromPrivate, privateRead := service.PublicKeyDigest(privateOnly)
	other, _ := material()
	otherDigest, _ := service.PublicKeyDigest(other)
	if !publicRead || !privateRead || fromPublic != fromPrivate || otherDigest == fromPublic {
		t.Fatalf("digests read %v %v, equal %v, distinct from another key %v", publicRead, privateRead, fromPublic == fromPrivate, otherDigest != fromPublic)
	}
	if _, read := service.PublicKeyDigest(secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("x")})); read {
		t.Fatal("a value Secret read as a key")
	}
}
