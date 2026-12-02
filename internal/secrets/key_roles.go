package secrets

import api "github.com/crmarques/bootwright/api/v1alpha1"

type KeyReference struct {
	Name string
	Role api.KeyRole
}

type DistinctKeys struct{ First, Second KeyReference }
