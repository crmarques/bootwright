package cli

import (
	"context"
	"os"
	"sync"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// retainOutput keeps each effect attempt's play output in the operation's
// log area (OUTPUT-34, STATE-79). A file that cannot open keeps nothing
// (STATE-33). Finish reports the kept path once.
func retainOutput(active workspace.Context, operation string) engine.OutputOpener {
	return func(ctx context.Context, step string) (context.Context, func() string) {
		var path string
		out := runner.NewOutput(func() (*os.File, error) {
			file, rel, err := active.OpenOutput(operation, step)
			path = rel
			return file, err
		}, runner.MaxOutputBytes)
		var once sync.Once
		return runner.WithOutput(ctx, out), func() string {
			kept := ""
			once.Do(func() {
				if done, err := out.Finish(); done && err == nil {
					kept = path
				}
			})
			return kept
		}
	}
}
