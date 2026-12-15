package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// Proves: OUTPUT-13, OUTPUT-15, OUTPUT-22, OUTPUT-28
// The class comes from the
// owning row, the exit code from the class, and the phase only fills in for
// a code without a row.
func TestReportTakesClassFromOwningRow(t *testing.T) {
	for _, test := range []struct {
		err      error
		finished bool
		class    string
		exit     int
	}{
		{errors.New("safety.acceptance-required"), false, "refused", 3},
		{errors.New("safety.unknown-state: no answer"), false, "blocked", 1},
		{errors.New("apply.waiting-for-git"), true, "waiting", 4},
		{errors.New("cli.defect: impossible state"), true, "defect", 70},
		{errors.New("versions.release-not-accepted"), false, "blocked", 1},
		{errors.New("plain failure"), false, "refused", 3},
		{errors.New("plain failure"), true, "failed", 1},
		{errors.New("input.invalid"), true, "failed", 1},
		{fmt.Errorf("stopped: %w", context.Canceled), true, "failed", 130},
		{fmt.Errorf("%w: bad flag", usage), false, "usage", 2},
	} {
		var out bytes.Buffer
		c := &command{App: App{Out: &out, Err: &out}, path: "apply", finished: test.finished}
		c.output = "json"
		if code := c.report(test.err); code != test.exit {
			t.Errorf("%v: exit %d, want %d", test.err, code, test.exit)
		}
		var doc document
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Class != test.class || doc.Exit != test.exit {
			t.Errorf("%v: %s", test.err, out.String())
		}
	}
}
