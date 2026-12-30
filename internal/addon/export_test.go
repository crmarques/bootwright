package addon

import (
	"context"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/kube"
)

func (r *Run) Content(ctx context.Context, s *definition.Step, secret secrets) ([]kube.Object, error) {
	return r.content(ctx, s, secret)
}

var (
	Parse    = parse
	Patience = &patience
)
