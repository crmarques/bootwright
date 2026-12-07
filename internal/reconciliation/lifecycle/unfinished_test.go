package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// context list reads the operation a context has not completed, with the
// build that registered it, and nothing once that operation completed.
func TestReadUnfinishedNamesTheRegisteringBuild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h := newHarness(t, "alpha")
	registeredDigest := strings.Repeat("a", 64)
	h.reconfigure(func(c *TestConfig) {
		c.Options.Executable = Executable{Version: "0.4.0", Commit: "abcdef1", SHA256: registeredDigest}
	})
	if _, found, err := ReadUnfinished(ctx, h.workspace, h.service.options.Operations, testContextName); err != nil || found {
		t.Fatalf("a context with no operation reported one unfinished (%v)", err)
	}
	h.capability.errorFor = map[string]error{"alpha": errors.New("the apply failed")}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err == nil {
		t.Fatal("an apply whose block failed reported no failure")
	}
	record, _ := durableOperation(t, h)
	h.reconfigure(func(c *TestConfig) {
		c.Options.Executable = Executable{Version: "0.5.0", Commit: "1234567", SHA256: strings.Repeat("b", 64)}
	})
	found, unfinished, err := ReadUnfinished(ctx, h.workspace, h.service.options.Operations, testContextName)
	if err != nil || !unfinished || found != (UnfinishedOperation{ID: record.ID, Verb: "apply", State: "failed", Build: "0.4.0 (abcdef1) sha256:" + registeredDigest}) {
		t.Fatalf("the failed apply read as %+v, %v (%v)", found, unfinished, err)
	}
	planFile := record.ID + "/plan.json"
	saved := h.workspace.area.files[planFile]
	delete(h.workspace.area.files, planFile)
	unreadable, proved, readErr := ReadUnfinished(ctx, h.workspace, h.service.options.Operations, testContextName)
	h.workspace.area.files[planFile] = saved
	if readErr == nil || proved || unreadable.State != "unreadable" || unreadable.Build != found.Build || unreadable.ID != record.ID {
		t.Fatalf("the unreadable plan reported %+v, %t (%v)", unreadable, proved, readErr)
	}
	h.capability.errorFor = nil
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the continuation failed: %v", err)
	}
	if found, unfinished, err := ReadUnfinished(ctx, h.workspace, h.service.options.Operations, testContextName); err != nil || unfinished {
		t.Fatalf("a completed apply read as unfinished %+v (%v)", found, err)
	}
}
