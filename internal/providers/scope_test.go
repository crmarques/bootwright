package providers

import (
	"context"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type scopeDiscovery string

func (d scopeDiscovery) Command(_ context.Context, _ []byte, args ...string) ([]byte, error) {
	if !slices.Equal(args, []string{"get", "--raw", "/api/v1"}) {
		return nil, grantRefused
	}
	return []byte(d), nil
}

// Proves: ENGINE-23
func TestConfirmDelegatedScope(t *testing.T) {
	grant := api.ProjectAccess{Namespaces: []string{"demo"}, Kinds: []api.ResourceKind{{Group: "core", Kind: "ConfigMap"}}}
	for i, raw := range []string{
		`{"groupVersion":"v1","resources":[{"kind":"ConfigMap","name":"configmaps","namespaced":true}]}`,
		`{"groupVersion":"v1","resources":[{"kind":"ConfigMap","name":"configmaps","namespaced":false}]}`,
		`{"groupVersion":"v1","resources":[]}`, `{}`,
	} {
		c := cluster{clusterCommand: scopeDiscovery(raw)}
		if err := c.confirmScope(t.Context(), grant); (err == nil) != (i == 0) {
			t.Errorf("%d: %v", i, err)
		}
	}
}
