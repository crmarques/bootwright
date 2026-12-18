package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// retainOutput keeps the play output of each execution of a step, its
// observation and effect attempt, in the operation's log area (OUTPUT-34,
// STATE-79). A file that cannot open keeps nothing (STATE-33). The first
// finish decides: it reports the kept path, or discards the file.
func retainOutput(active workspace.Context, operation string) engine.OutputOpener {
	return func(ctx context.Context, step string) (context.Context, func(bool) string) {
		var path string
		out := runner.NewOutput(func() (*os.File, error) {
			file, rel, err := active.OpenOutput(operation, step)
			path = rel
			return file, err
		}, runner.MaxOutputBytes)
		var once sync.Once
		kept := ""
		note := func(line string) { _, _ = out.Write([]byte(line)) }
		return engine.WithOutputNote(runner.WithOutput(ctx, out), note), func(keep bool) string {
			once.Do(func() {
				done, err := out.Finish()
				switch {
				case done && err == nil && keep:
					kept = path
				case path != "":
					_ = os.Remove(active.OutputPath(path))
					_ = os.Remove(filepath.Dir(active.OutputPath(path)))
				}
			})
			return kept
		}
	}
}
