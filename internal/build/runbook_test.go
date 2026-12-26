package build_test

import (
	"context"
	"io/fs"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/runbook"
)

func init() {
	build.MakeRunbook = func(ctx context.Context, b *build.Builder, commit string, files fs.FS, model *input.Model) (map[string][]byte, error) {
		return runbook.Make(ctx, runbook.Input{Context: b.Context.Name, ID: b.Context.ID, Repository: b.Context.Repository, Commit: commit,
			Files: files, Model: model, Calls: b.Calls, Services: b.Services})
	}
}
