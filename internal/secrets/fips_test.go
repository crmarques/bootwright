package secrets

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func TestFIPSRefusesOnlyEd25519Keys(t *testing.T) {
	generated := func(fields ...api.FieldValue) api.Object {
		return api.NewObject(api.Secret, "key", api.Value{}, api.MapValue(api.FieldValue{Name: "source", Value: api.MapValue(api.FieldValue{Name: "generated", Value: api.MapValue(fields...)})}))
	}
	typed := func(keyType string) api.Object {
		return generated(api.FieldValue{Name: "keyType", Value: api.StringValue(keyType)})
	}
	for object, refused := range map[*api.Object]bool{ptr(generated()): true, ptr(typed("ed25519")): true, ptr(typed("rsa")): false, ptr(typed("ecdsaP384")): false,
		ptr(api.NewObject(api.Secret, "supplied", api.Value{}, api.MapValue())): false} {
		if FIPSRefusesGenerated(*object) != refused {
			t.Errorf("%v refused %v", object.Spec(), !refused)
		}
	}
	for line, refused := range map[string]bool{"ssh-ed25519 AAAA key\n": true, "  ssh-ed25519 AAAA": true, "ecdsa-sha2-nistp256 AAAA": false, "ssh-rsa AAAA": false} {
		if FIPSRefusesAuthorizedKey([]byte(line)) != refused {
			t.Errorf("%q refused %v", line, !refused)
		}
	}
}

func ptr(object api.Object) *api.Object { return &object }
