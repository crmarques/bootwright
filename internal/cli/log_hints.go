package cli

import (
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

type logHints struct {
	events string
	follow bool
	raw    map[string]string
}

// Context names and operation IDs are validated by the workspace. A binding
// step can include spaces. Only print IDs that survive a shell round trip.
var printableStep = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/@ -]*$")

func logCommand(context, operation string) string {
	return "bootwright logs --context " + context + " --operation " + operation
}

// Inspect only the recorded operation. Never infer a failed attempt from the
// newest directory entry, which can belong to another run or step.
func (c *command) loadLogHints(active workspace.Context, state *engine.State) {
	c.hints = logHints{}
	op := state.Last
	if op == nil || c.dry {
		return
	}
	base := logCommand(active.Name, op.ID)
	if active.HasEvents(op.ID) {
		c.hints.events = base
		c.hints.follow = (c.path == "status" || c.path == "operation show") && active.RunningOperation(op.ID)
	}
	for id, r := range state.Records {
		if r.Operation != op.ID || r.Outcome == "done" || r.Output == "" || !printableStep.MatchString(id) {
			continue
		}
		operation, attempt := recordedOutput(state, id, 0)
		if operation != op.ID || attempt < 1 {
			continue
		}
		f, rel, err := active.ReadOutput(operation, id, attempt)
		if err != nil {
			continue
		}
		f.Close()
		if rel != r.Output {
			continue
		}
		arg := id
		if strings.Contains(id, " ") {
			arg = "'" + id + "'"
		}
		if c.hints.raw == nil {
			c.hints.raw = map[string]string{}
		}
		c.hints.raw[id] = fmt.Sprintf("%s --raw --step %s --attempt %d", base, arg, attempt)
	}
}

// Print each command once, including when a diagnostic already uses it as
// the recovery action. Never relay output bytes into the result.
func (c *command) logFields(stream io.Writer, ds []diagnostic) []field {
	var fields []field
	line := func(label, command string) {
		if command == "" || slices.ContainsFunc(ds, func(d diagnostic) bool { return d.Next == command }) {
			return
		}
		fields = append(fields, field{label, c.style(stream, "1", command)})
	}
	if c.hints.follow {
		line("Follow", c.hints.events+" --follow")
	} else {
		line("Logs", c.hints.events)
	}
	for _, id := range slices.Sorted(maps.Keys(c.hints.raw)) {
		line("Step", c.hints.raw[id])
	}
	return fields
}
