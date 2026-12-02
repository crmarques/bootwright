package custody

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/pem"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func sshKeyMaterial(t *testing.T, publicPart bool) secrets.Material {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	parts := map[secrets.Part][]byte{secrets.PrivateKeyPart: pem.EncodeToMemory(block)}
	if publicPart {
		key, err := ssh.NewPublicKey(public)
		if err != nil {
			t.Fatal(err)
		}
		parts[secrets.PublicKeyPart] = ssh.MarshalAuthorizedKey(key)
	}
	return secrets.NewMaterial(parts)
}

// putKeys stores each named sshKeyPair Secret's material as its current version.
func putKeys(t *testing.T, service *Service, session *serviceSession, materials map[string]secrets.Material) {
	t.Helper()
	_, declarations, err := service.resolve(context.Background(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range declarations {
		if material, found := materials[d.Name]; found {
			if _, err := session.PutBatch(context.Background(), []secretstore.Put{{Declaration: d, Material: material}}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func sharedKeyFixture(t *testing.T) (*Service, *serviceAccess) {
	t.Helper()
	service, access, _, _ := serviceFixture(t, typedDeclarationYAML("fleet", "sshKeyPair")+typedDeclarationYAML("host", "sshKeyPair")+typedDeclarationYAML("access", "sshKeyPair"))
	return service, access
}

func copied(material secrets.Material) secrets.Material {
	parts := map[secrets.Part][]byte{}
	for _, part := range material.Parts() {
		parts[part], _ = material.Part(part)
	}
	return secrets.NewMaterial(parts)
}

var fleetAndHost = []secrets.DistinctKeys{{First: secrets.KeyReference{Name: "fleet", Role: api.FleetKeyRole}, Second: secrets.KeyReference{Name: "host", Role: api.HostKeyRole}}}

// One key file imported under two Secret names whose roles must differ is
// refused at bind, naming both Secrets and roles and never the key; the
// binding is not written. Distinct keys, or the same key in roles that may
// share one, bind.
func TestBindRefusesTwoSecretsThatHoldOneKey(t *testing.T) {
	service, access := sharedKeyFixture(t)
	session := access.session
	shared := sshKeyMaterial(t, true)
	privateOnly, _ := shared.Part(secrets.PrivateKeyPart)
	putKeys(t, service, session, map[string]secrets.Material{
		"fleet":  shared,
		"host":   secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: privateOnly}),
		"access": shared,
	})
	_, err := service.Bind(context.Background(), BindRequest{Names: []string{"fleet", "host", "access"}, Distinct: fleetAndHost})
	want := []diagnostics.Diagnostic{{Severity: "error", Code: "secret.key-shared",
		Message:     "Secrets fleet (fleet key) and host (host-key key) hold one SSH key, and keys in these roles must differ",
		Object:      secretIdentity("host"),
		Remediation: "give Secret host a key of its own, distinct from Secret fleet, with bootwright secret set --context fixture --name host --private-key-file <path> [--public-key-file <path>], then repeat the command"}}
	if found := diagnostics.Of(err); !reflect.DeepEqual(found, want) || len(session.bound) != 0 {
		t.Fatalf("bind of one key in two roles = %+v with %d bound inputs, want %+v and none", found, len(session.bound), want)
	}
	public, _ := shared.Part(secrets.PublicKeyPart)
	fields := strings.Fields(string(public))
	if strings.Contains(err.Error(), fields[1]) || strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("the refusal disclosed the key: %v", err)
	}

	putKeys(t, service, session, map[string]secrets.Material{"host": sshKeyMaterial(t, true)})
	if _, err := service.Bind(context.Background(), BindRequest{Names: []string{"fleet", "host", "access"}, Distinct: fleetAndHost}); err != nil || len(session.bound) != 3 {
		t.Fatalf("distinct keys = %v with %d bound inputs", err, len(session.bound))
	}
}

// A rebind compares each replaced key with the keys its binding keeps, and
// refuses a rotation onto a key another role holds; a rotation onto a key of
// its own is admitted.
func TestRebindRefusesARotationOntoAKeyTheBindingKeeps(t *testing.T) {
	service, access := sharedKeyFixture(t)
	session := access.session
	fleet := sshKeyMaterial(t, true)
	putKeys(t, service, session, map[string]secrets.Material{"fleet": copied(fleet), "access": copied(fleet)})
	session.snapshot.Bindings = append(session.snapshot.Bindings, secretstore.Binding{ID: "binding-earlier"})
	keptVersion := secretstore.Version{Declaration: secrets.VersionDeclaration{Name: "fleet", Type: "sshKeyPair"}}
	rebinding := &rebindSession{serviceSession: session}
	service.access = sessionAccess{access, rebinding}
	distinct := []secrets.DistinctKeys{{First: secrets.KeyReference{Name: "access", Role: api.MachineAccessKeyRole}, Second: secrets.KeyReference{Name: "fleet", Role: api.FleetKeyRole}}}
	session.reopened = []secretstore.BoundMaterial{{Version: keptVersion, Material: copied(fleet)}}
	_, err := service.Rebind(context.Background(), RebindRequest{ContextName: "fixture", BindingID: "binding-earlier", Names: []string{"access"}, Distinct: distinct})
	if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "secret.key-shared" || found[0].Object.Name != "access" || len(rebinding.inputs) != 0 {
		t.Fatalf("a rotation onto the fleet key = %+v, rebound %+v", found, rebinding.inputs)
	}
	putKeys(t, service, session, map[string]secrets.Material{"access": sshKeyMaterial(t, false)})
	session.reopened = []secretstore.BoundMaterial{{Version: keptVersion, Material: copied(fleet)}}
	if _, err := service.Rebind(context.Background(), RebindRequest{ContextName: "fixture", BindingID: "binding-earlier", Names: []string{"access"}, Distinct: distinct}); err != nil || len(rebinding.inputs) != 1 {
		t.Fatalf("a rotation onto a key of its own = %v, rebound %+v", err, rebinding.inputs)
	}
}

func (m *serviceMaterial) PublicKeyDigest(material secrets.Material) ([sha256.Size]byte, bool) {
	if public, ok := material.Part(secrets.PublicKeyPart); ok && len(public) != 0 {
		if key, _, _, _, err := ssh.ParseAuthorizedKey(public); err == nil {
			return sha256.Sum256(key.Marshal()), true
		}
	}
	private, ok := material.Part(secrets.PrivateKeyPart)
	if !ok {
		return [sha256.Size]byte{}, false
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(signer.PublicKey().Marshal()), true
}

// An sshKeyPair whose public key cannot be read, and a partner this command
// holds no version of, refuse rather than pass unchecked; a partner a kept
// binding holds is compared like one read current.
func TestBindRefusesAKeyItCannotCompare(t *testing.T) {
	service, access := sharedKeyFixture(t)
	session := access.session
	fleet := sshKeyMaterial(t, true)
	putKeys(t, service, session, map[string]secrets.Material{
		"fleet": copied(fleet),
		"host":  secrets.NewMaterial(map[secrets.Part][]byte{secrets.PrivateKeyPart: []byte("not a key")}),
	})
	_, err := service.Bind(context.Background(), BindRequest{Names: []string{"fleet", "host"}, Distinct: fleetAndHost})
	if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "secret.input" || found[0].Object.Name != "host" || len(session.bound) != 0 {
		t.Fatalf("an unreadable host key = %+v with %d bound inputs", found, len(session.bound))
	}

	putKeys(t, service, session, map[string]secrets.Material{"host": copied(fleet)})
	_, err = service.Bind(context.Background(), BindRequest{Names: []string{"host"}, Distinct: fleetAndHost})
	if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "secret.input" || found[0].Object.Name != "fleet" || len(session.bound) != 0 {
		t.Fatalf("a partner held nowhere = %+v with %d bound inputs", found, len(session.bound))
	}

	session.snapshot.Bindings = append(session.snapshot.Bindings, secretstore.Binding{ID: "binding-kept"})
	session.reopened = []secretstore.BoundMaterial{{Version: secretstore.Version{Declaration: secrets.VersionDeclaration{Name: "fleet", Type: "sshKeyPair"}}, Material: copied(fleet)}}
	_, err = service.Bind(context.Background(), BindRequest{Names: []string{"host"}, Distinct: fleetAndHost, Kept: []string{"binding-kept"}})
	if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "secret.key-shared" || len(session.bound) != 0 {
		t.Fatalf("a host key the kept fleet key shares = %+v with %d bound inputs", found, len(session.bound))
	}
}
