package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// The truncation line of a cut output fits in this margin.
const rawReadLimit = runner.MaxOutputBytes + 4096

type rawOutput struct {
	Operation string `json:"operation"`
	Step      string `json:"step"`
	Attempt   int    `json:"attempt"`
	Path      string `json:"path"`
	Bytes     int    `json:"bytes"`
	Output    string `json:"output"`
}

// rawLogs prints one effect attempt's retained output (STATE-80, OUTPUT-34).
// Text escapes each line under OUTPUT-26; JSON carries the bytes as a string.
func (c *command) rawLogs(ctx context.Context, active workspace.Context, state *engine.State) error {
	if !c.raw || c.step == "" {
		return invalid("--raw requires --step, and --step and --attempt require --raw")
	}
	if c.attempt < 0 {
		return invalid("--attempt requires a positive number")
	}
	if c.follow && c.output == "yaml" {
		return invalid("logs --follow writes text or JSON lines; use -o json")
	}
	id, attempt := c.operation, c.attempt
	if id == "" {
		id, attempt = recordedOutput(state, c.step, attempt)
	}
	if id == "" {
		return fmt.Errorf("state.no-output: no recorded operation kept output for step %s", c.step)
	}
	if attempt == 0 {
		attempts, err := active.Attempts(id, c.step)
		if err != nil {
			return err
		}
		if len(attempts) == 0 {
			return fmt.Errorf("state.no-output: operation %s kept no output for step %s", id, c.step)
		}
		attempt = attempts[len(attempts)-1]
	}
	file, rel, err := active.ReadOutput(id, c.step, attempt)
	if err != nil {
		if errors.Is(err, workspace.ErrNoOutput) {
			return fmt.Errorf("state.no-output: operation %s kept no output for attempt %d of step %s", id, attempt, c.step)
		}
		return err
	}
	defer file.Close()
	result := rawOutput{Operation: id, Step: c.step, Attempt: attempt, Path: active.OutputPath(rel)}
	var kept bytes.Buffer
	var pending []byte
	emit := func(final bool) error {
		for {
			line, rest, found := bytes.Cut(pending, []byte("\n"))
			if !found && !(final && len(pending) > 0) {
				return nil
			}
			pending = rest
			if !found {
				pending = nil
			}
			if !c.follow {
				continue
			}
			var err error
			if c.output == "text" {
				_, err = fmt.Fprintln(c.Out, plain(string(line)))
			} else {
				err = writeJSONLine(c.Out, map[string]any{"operation": id, "step": c.step, "attempt": attempt, "line": string(line)})
			}
			if err != nil {
				return err
			}
		}
	}
	chunk := make([]byte, 32<<10)
	for {
		running := c.follow && active.RunningOperation(id)
		for kept.Len() < rawReadLimit {
			n, err := file.Read(chunk[:min(len(chunk), rawReadLimit-kept.Len())])
			kept.Write(chunk[:n])
			pending = append(pending, chunk[:n]...)
			if err == io.EOF || n == 0 {
				break
			}
			if err != nil {
				return err
			}
		}
		if err := emit(!running); err != nil {
			return err
		}
		if !running {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if c.output == "text" {
		if !c.follow {
			for _, line := range strings.SplitAfter(kept.String(), "\n") {
				if line == "" {
					continue
				}
				if _, err := fmt.Fprintln(c.Out, plain(strings.TrimSuffix(line, "\n"))); err != nil {
					return err
				}
			}
		}
		c.path = ""
		return nil
	}
	result.Bytes, result.Output = kept.Len(), kept.String()
	c.result = result
	return nil
}

// recordedOutput reads the step's record for the operation and attempt of
// its last kept output (STATE-79).
func recordedOutput(state *engine.State, step string, attempt int) (string, int) {
	path := state.Records[step].Output
	if state.Last != nil && state.Last.Stops[step].Output != "" && state.Records[step].Operation != state.Last.ID {
		path = state.Last.Stops[step].Output
	}
	if history := state.Retired[step]; path == "" && len(history) > 0 {
		path = history[len(history)-1].Output
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) != 4 || parts[0] != "operations" {
		if state.Last != nil {
			return state.Last.ID, attempt
		}
		return "", attempt
	}
	if attempt == 0 {
		digits := strings.TrimSuffix(strings.TrimPrefix(parts[3], "attempt-"), ".output")
		attempt, _ = strconv.Atoi(digits)
	}
	return parts[1], attempt
}

func writeJSONLine(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}
