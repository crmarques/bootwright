package cli

import (
	"bytes"
	"strings"
	"testing"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/runner"
)

// Proves: OUTPUT-26.
func TestPlayReasonIsNeitherCodeNorRaw(t *testing.T) {
	var out, stderr bytes.Buffer
	c := command{App: App{Out: &out, Err: &stderr}, path: "apply", options: options{output: "text"}}
	err := &runner.PlayError{Ending: protocol.Incomplete, Reason: protocol.NewText(`safety.foreign: x\y`)}
	c.report(err)
	text := out.String() + stderr.String()
	if strings.Contains(text, "[safety.foreign]") || !strings.Contains(text, `reason: safety.foreign: x\\y`) {
		t.Fatal(text)
	}
}
