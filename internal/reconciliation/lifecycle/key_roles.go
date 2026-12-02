package lifecycle

import (
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

func (s Service) distinctKeys(blocks []reconciliation.Block) ([]secrets.DistinctKeys, error) {
	roles := map[string][]api.KeyRole{}
	add := func(name string, role api.KeyRole) {
		if name != "" && !slices.Contains(roles[name], role) {
			roles[name] = append(roles[name], role)
		}
	}
	for _, block := range blocks {
		capability, found := s.capabilities.Resolve(block.Kind, block.Implementation)
		if !found {
			continue
		}
		if referencer, ok := capability.(KeyRoleReferencer); ok {
			references, err := referencer.KeyRoles(block)
			if err != nil {
				return nil, err
			}
			for _, reference := range references {
				add(reference.Name, reference.Role)
			}
		}
		if classifier, ok := capability.(SecretClassifier); ok {
			classes, err := classifier.SecretClasses(block)
			if err != nil {
				return nil, err
			}
			for _, name := range classes.Named(secrets.AccessCredential) {
				add(name, api.MachineAccessKeyRole)
			}
		}
	}
	names := slices.Sorted(maps.Keys(roles))
	var distinct []secrets.DistinctKeys
	for i, first := range names {
		for _, second := range names[i+1:] {
			if pair, differ := differingRoles(first, roles[first], second, roles[second]); differ {
				distinct = append(distinct, pair)
			}
		}
	}
	return distinct, nil
}

func differingRoles(first string, firstRoles []api.KeyRole, second string, secondRoles []api.KeyRole) (secrets.DistinctKeys, bool) {
	for _, a := range api.KeyRoles() {
		if !slices.Contains(firstRoles, a) {
			continue
		}
		for _, b := range api.KeyRoles() {
			if slices.Contains(secondRoles, b) && api.KeyRolesDiffer(a, b) {
				return secrets.DistinctKeys{First: secrets.KeyReference{Name: first, Role: a}, Second: secrets.KeyReference{Name: second, Role: b}}, true
			}
		}
	}
	return secrets.DistinctKeys{}, false
}
