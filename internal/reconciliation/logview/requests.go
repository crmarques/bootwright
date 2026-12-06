package logview

import (
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const NewestInstall = "newest"

type Selection struct {
	Context    string
	Operation  string
	Block      string
	Raw        bool
	Tools      bool
	Attempt    int
	Resolution int
	Run        string
	Install    string
	FullTimes  bool
}

type Event struct {
	Time       string
	Block      string
	Attempt    int
	Resolution int
	Event      string
	Group      string
	Detail     string
}

// Select returns the reader selection that names the output.
func Select(ref operationstore.OutputRef, contextName string) Selection {
	switch ref.Kind {
	case operationstore.OutputAttempt:
		return Selection{Context: contextName, Operation: ref.Operation, Block: ref.Block, Raw: true, Attempt: ref.Attempt, Resolution: ref.Resolution}
	case operationstore.OutputRun:
		return Selection{Context: contextName, Run: ref.Run}
	case operationstore.OutputInstall:
		return Selection{Install: ref.Install}
	}
	return Selection{}
}

// Command renders the same selection as a standalone CLI invocation.
func Command(ref operationstore.OutputRef, contextName string) string {
	if _, err := ref.Path(); err != nil {
		return ""
	}
	selection := Select(ref, contextName)
	if validate(selection) != nil {
		return ""
	}
	if selection.Install != "" {
		return "bootwright logs --install=" + selection.Install
	}
	if len(selection.Context) > 63 || !reconciliation.ValidSegment(selection.Context) {
		return ""
	}
	args := []string{"bootwright", "logs", "--context", selection.Context}
	if selection.Run != "" {
		return strings.Join(append(args, "--run", selection.Run), " ")
	}
	args = append(args, "--operation", selection.Operation, "--block", selection.Block, "--raw", "--attempt", strconv.Itoa(selection.Attempt))
	if selection.Resolution != 0 {
		args = append(args, "--resolution", strconv.Itoa(selection.Resolution))
	}
	return strings.Join(args, " ")
}

type Raw struct {
	Source    operationstore.OutputRef
	Path      string
	Bytes     int64
	Truncated bool
	Content   []byte
}

type Result struct {
	Context   string
	Operation string
	Verb      string
	State     string
	Events    []Event
	Raw       *Raw
	Warnings  []diagnostics.Diagnostic
}

type Line struct {
	Source string
	Text   string
}

type Summary struct {
	Context   string
	Operation string
	Run       string
	Install   string
	State     string
	Warnings  []diagnostics.Diagnostic
}
