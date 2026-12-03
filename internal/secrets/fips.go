package secrets

import (
	"bytes"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const FIPSKeyTypes = "ecdsaP256, ecdsaP384, ecdsaP521 or rsa"

func FIPSRefusesGenerated(secret api.Object) bool {
	if !secret.Spec().Has("source", "generated") {
		return false
	}
	keyType := secret.Spec().Get("source", "generated", "keyType").Text()
	return keyType == "" || keyType == "ed25519"
}

func FIPSRefusesAuthorizedKey(authorized []byte) bool {
	return bytes.HasPrefix(bytes.TrimSpace(authorized), []byte("ssh-ed25519 "))
}
