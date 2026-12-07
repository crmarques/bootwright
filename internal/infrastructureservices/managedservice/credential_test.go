package managedservice

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

func TestAPasswordFileOverAnUnboundCredentialRefusesNamingTheReopen(t *testing.T) {
	derived := 0
	definition := Definition{PasswordFile: func(username, password []byte) ([]byte, error) { derived++; return []byte("line"), nil }}
	request := Request{CredentialsRef: "registry-client"}
	for name, material := range map[string]map[string]secrets.Material{
		"no Secret":   {},
		"no password": {"registry-client": secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("client")})},
	} {
		_, err := definition.passwordFile(lifecycle.Execution{ApplyOperation: testCreator, Context: "lab", Continuation: "bootwright apply --context lab", Material: material}, request)
		reported := diagnostics.Of(err)
		if len(reported) != 1 || !strings.HasPrefix(reported[0].Code, "secret.") || !strings.Contains(reported[0].Remediation, "reopens this operation's Secret bindings") {
			t.Errorf("%s: the password file was derived with %+v", name, reported)
		}
	}
	if derived != 0 {
		t.Fatalf("a password file was derived %d times from an unbound credential", derived)
	}
}
