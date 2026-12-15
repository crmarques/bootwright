package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

type fakePush struct{ err error }

func (p fakePush) Publish(context.Context) error { return p.err }

// Proves: OUTPUT-28
func TestFailureAfterFirstPushIsNotRefused(t *testing.T) {
	ctx := t.Context()
	report := func(pushes ...push) (int, string) {
		t.Helper()
		var out bytes.Buffer
		c := &command{App: App{Out: &out, Err: &out}, path: "git publish", options: options{output: "json"}}
		var err error
		for _, p := range pushes {
			if err = c.pushed(ctx, p); err != nil {
				break
			}
		}
		code := c.report(err)
		var doc struct {
			Diagnostics []struct{ Code, Class string }
		}
		if json.Unmarshal(out.Bytes(), &doc) != nil || len(doc.Diagnostics) != 1 || doc.Diagnostics[0].Code != "git.server-required" {
			t.Fatal(out.String())
		}
		return code, doc.Diagnostics[0].Class
	}
	lost := fakePush{fmt.Errorf("push: %w", workspace.RemoteUnavailable)}
	if code, class := report(lost); code != 3 || class != "refused" {
		t.Fatal("a failure before any push must be refused", code, class)
	}
	if code, class := report(fakePush{}, lost); code != 1 || class != "failed" {
		t.Fatal("a failure after a push must be failed", code, class)
	}
}
