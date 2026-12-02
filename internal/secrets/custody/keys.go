package custody

import (
	"crypto/sha256"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type heldKey struct {
	kind        string
	declaration *secrets.Declaration
	material    secrets.Material
}

func refuseSharedKeys(keys Materializer, contextName string, distinct []secrets.DistinctKeys, held map[string]heldKey, changed func(string) bool) error {
	digests := map[string][sha256.Size]byte{}
	digestOf := func(name string) ([sha256.Size]byte, bool) {
		if digest, found := digests[name]; found {
			return digest, true
		}
		key, found := held[name]
		if !found || key.kind != "sshKeyPair" {
			return [sha256.Size]byte{}, false
		}
		digest, ok := keys.PublicKeyDigest(key.material)
		if ok {
			digests[name] = digest
		}
		return digest, ok
	}
	var refused []diagnostics.Diagnostic
	for _, pair := range distinct {
		if pair.First.Name == pair.Second.Name || changed != nil && !changed(pair.First.Name) && !changed(pair.Second.Name) {
			continue
		}
		first, ok := digestOf(pair.First.Name)
		if !ok {
			continue
		}
		second, ok := digestOf(pair.Second.Name)
		if !ok || first != second {
			continue
		}
		refused = append(refused, diagnostics.Of(sharedKey(contextName, pair, held))...)
	}
	if len(refused) == 0 {
		return nil
	}
	diagnostics.Sort(refused)
	return &diagnostics.Failure{Diagnostics: refused}
}

func sharedKey(contextName string, pair secrets.DistinctKeys, held map[string]heldKey) error {
	replace, other := pair.Second.Name, pair.First.Name
	if held[replace].declaration == nil && held[other].declaration != nil {
		replace, other = other, replace
	}
	remedy := secrets.Command(contextName, "check")
	if declaration := held[replace].declaration; declaration != nil {
		remedy = secrets.Remedy(contextName, *declaration, true)
	}
	return secrets.Refusal("key-shared",
		"Secrets "+pair.First.Name+" ("+string(pair.First.Role)+" key) and "+pair.Second.Name+" ("+string(pair.Second.Role)+" key) hold one SSH key, and keys in these roles must differ",
		contextName, replace,
		"give Secret "+replace+" a key of its own, distinct from Secret "+other+", with "+remedy+", then repeat the command")
}

func heldCurrent(selection []current) map[string]heldKey {
	held := make(map[string]heldKey, len(selection))
	for _, item := range selection {
		declaration := item.declaration
		held[item.declaration.Name] = heldKey{kind: item.declaration.Type, declaration: &declaration, material: item.material}
	}
	return held
}

func heldBound(bound []secretstore.BoundMaterial, held map[string]heldKey) {
	for _, item := range bound {
		if _, replaced := held[item.Version.Declaration.Name]; !replaced {
			held[item.Version.Declaration.Name] = heldKey{kind: item.Version.Declaration.Type, material: item.Material}
		}
	}
}
