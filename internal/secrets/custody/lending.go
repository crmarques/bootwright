package custody

import (
	"context"

	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// ReadCurrentRequest names the Secrets lent for one bounded call.
type ReadCurrentRequest struct {
	ContextName string
	Names       []string
}

// ReadCurrent uses Bind's selection under the shared store lock without
// publishing a binding or reserving an identity. It lends only the
// certificate of a caBundle. The caller owns and clears the material.
func (s Service) ReadCurrent(ctx context.Context, request ReadCurrentRequest) ([]secretstore.BoundMaterial, error) {
	selected, requested, err := s.requested(ctx, request.ContextName, request.Names)
	if err != nil {
		return nil, err
	}
	var result []secretstore.BoundMaterial
	err = s.access.View(ctx, selected, true, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		if session == nil {
			return secretstore.Uninitialized(selected.Name)
		}
		selection, err := s.readCurrent(ctx, session, selected.Name, requested)
		if err != nil {
			return err
		}
		result = make([]secretstore.BoundMaterial, 0, len(selection))
		for _, item := range selection {
			result = append(result, secretstore.BoundMaterial{Version: item.version, Material: item.material})
		}
		return nil
	})
	if err != nil {
		clearBound(result)
		return nil, err
	}
	narrowCABundles(result)
	return result, nil
}
