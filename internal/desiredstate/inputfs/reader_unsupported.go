//go:build !(linux && amd64)

package inputfs

import (
	"context"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

func (Reader) Snapshot(ctx context.Context, _ string) (desiredstate.Sources, error) {
	if err := ctx.Err(); err != nil {
		return desiredstate.Sources{}, err
	}
	return desiredstate.Sources{}, diagnostics.NewFailure("input.read", "desired-state input requires Linux on amd64", "")
}

func (r Reader) ReadDirectory(ctx context.Context, path string) (desiredstate.Sources, error) {
	return r.Snapshot(ctx, path)
}

func (r Reader) ReadFile(ctx context.Context, path string, _ int) ([]byte, error) {
	_, err := r.Snapshot(ctx, path)
	return nil, err
}

func (r Reader) ReadPrivate(ctx context.Context, path string) ([]byte, error) {
	return r.ReadFile(ctx, path, desiredstate.MaxFileBytes)
}

func (r Reader) CopySource(ctx context.Context, source string) ([]string, []desiredstate.SourceFile, error) {
	_, err := r.Snapshot(ctx, source)
	return nil, nil, err
}
