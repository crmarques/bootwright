package lifecycle

import "github.com/crmarques/bootwright/internal/secrets"

func BoundMaterial(execution Execution, secret string) (secrets.Material, error) {
	material, found := execution.Material[secret]
	if !found {
		return secrets.Material{}, secrets.UnboundRefusal(execution.Context, secret, "", ReopenBindings(execution.Context, execution.Continuation))
	}
	return material, nil
}

func BoundPart(execution Execution, secret string, part secrets.Part) ([]byte, error) {
	material, err := BoundMaterial(execution, secret)
	if err != nil {
		return nil, err
	}
	value, found := material.Part(part)
	if !found {
		return nil, secrets.UnboundRefusal(execution.Context, secret, part, ReopenBindings(execution.Context, execution.Continuation))
	}
	return value, nil
}
