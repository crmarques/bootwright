package lifecycle

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
)

// compile reads the frozen input once, so no decision compiles one revision twice.
func (s Service) compile(ctx context.Context, view View) (*compilation.State, error) {
	return s.compileSources(ctx, view.Inputs())
}

type compilations struct {
	compiler Compiler
	mutex    sync.Mutex
	states   map[string]*compilation.State
}

func newCompilations(compiler Compiler) *compilations {
	return &compilations{compiler: compiler, states: map[string]*compilation.State{}}
}

func (c *compilations) compile(ctx context.Context, view View) (*compilation.State, error) {
	return c.compileSources(ctx, view.Inputs())
}

func (c *compilations) hasCompiled() bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return len(c.states) != 0
}

func (c *compilations) cached(sources desiredstate.Sources) *compilation.State {
	key, keyed := compiledKey(sources)
	if !keyed {
		return nil
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.states[key]
}

func compiledKey(sources desiredstate.Sources) (string, bool) {
	order := make([]string, 0, len(sources.Files)+len(sources.Markers))
	for _, file := range slices.Concat(sources.Files, sources.Markers) {
		order = append(order, file.Path())
	}
	key, err := json.Marshal([]any{digestOf(sources), len(sources.Files), order, sources.Roots, sources.SkippedSecrets})
	return string(key), err == nil
}

func (s Service) compileSources(ctx context.Context, sources desiredstate.Sources) (*compilation.State, error) {
	return compileWith(ctx, s.compiler, sources)
}

func (c *compilations) compileSources(ctx context.Context, sources desiredstate.Sources) (*compilation.State, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, keyed := compiledKey(sources)
	if !keyed {
		return compileWith(ctx, c.compiler, sources)
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if state, found := c.states[key]; found {
		return state, nil
	}
	state, err := compileWith(ctx, c.compiler, sources)
	if err != nil {
		return nil, err
	}
	c.states[key] = state
	return state, nil
}

func compileWith(ctx context.Context, compiler Compiler, sources desiredstate.Sources) (*compilation.State, error) {
	state, report, err := compiler.Compile(ctx, sources)
	if err != nil {
		return nil, err
	}
	if state == nil || report == nil {
		return nil, planInputUncompilable.Fail("the frozen desired state could not be compiled", "")
	}
	return state, nil
}
