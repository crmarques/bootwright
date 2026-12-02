package custody

import (
	"crypto/sha256"
	"slices"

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
	var refused []diagnostics.Diagnostic
	refuse := func(err error) {
		for _, found := range diagnostics.Of(err) {
			if !slices.ContainsFunc(refused, func(prior diagnostics.Diagnostic) bool { return prior.Message == found.Message }) {
				refused = append(refused, found)
			}
		}
	}
	digestOf := func(member, other secrets.KeyReference) ([sha256.Size]byte, bool) {
		if digest, found := digests[member.Name]; found {
			return digest, true
		}
		key, found := held[member.Name]
		if !found {
			refuse(absentKey(contextName, member, other))
			return [sha256.Size]byte{}, false
		}
		if key.kind != "sshKeyPair" {
			return [sha256.Size]byte{}, false
		}
		digest, ok := keys.PublicKeyDigest(key.material)
		if !ok {
			refuse(unreadableKey(contextName, member, other, key.declaration))
			return digest, false
		}
		digests[member.Name] = digest
		return digest, true
	}
	for _, pair := range distinct {
		if pair.First.Name == pair.Second.Name || changed != nil && !changed(pair.First.Name) && !changed(pair.Second.Name) {
			continue
		}
		first, firstRead := digestOf(pair.First, pair.Second)
		second, secondRead := digestOf(pair.Second, pair.First)
		if firstRead && secondRead && first == second {
			refuse(sharedKey(contextName, pair, held))
		}
	}
	if len(refused) == 0 {
		return nil
	}
	diagnostics.Sort(refused)
	return &diagnostics.Failure{Diagnostics: refused}
}

func absentKey(contextName string, member, other secrets.KeyReference) error {
	return secrets.Refusal("input",
		"Secret "+member.Name+" ("+string(member.Role)+" key) must hold a key distinct from Secret "+other.Name+", and this command holds no version of it to compare",
		contextName, member.Name, "run "+secrets.Command(contextName, "check")+" to see which Secrets are usable, then repeat the command")
}

func unreadableKey(contextName string, member, other secrets.KeyReference, declaration *secrets.Declaration) error {
	remedy := secrets.Command(contextName, "check")
	if declaration != nil {
		remedy = secrets.Remedy(contextName, *declaration, true)
	}
	return secrets.Refusal("input",
		"Secret "+member.Name+" ("+string(member.Role)+" key) holds no readable SSH public key, so it cannot be compared with Secret "+other.Name,
		contextName, member.Name, "replace Secret "+member.Name+" with a valid sshKeyPair, with "+remedy+", then repeat the command")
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
