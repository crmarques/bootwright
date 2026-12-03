package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// A damaged sign-on suspension record refuses the resume with a remedy that
// names the destroy, and that destroy is admitted: it takes the context back
// completely, after which an apply, a suspension and a resume run again.
func TestADamagedSuspensionRecordLeavesTheDestroyItNames(t *testing.T) {
	h, _ := appliedSignOn(t)
	ctx := context.Background()
	if _, err := h.service.SignOn().Suspend(ctx, signOnAsked()); err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	h.workspace.area.mutex.Lock()
	damaged := false
	for name, data := range h.workspace.area.files {
		if strings.HasSuffix(name, "/suspensions/"+signOnBlock+".json") {
			h.workspace.area.files[name] = []byte(strings.Replace(string(data), `"request":"`, `"request":"0`, 1)[:len(data)-2] + "\"}\n")
			damaged = true
		}
	}
	h.workspace.area.mutex.Unlock()
	if !damaged {
		t.Fatal("no suspension record was written to damage")
	}
	_, err := h.service.SignOn().Resume(ctx, signOnAsked())
	signOnRefused(t, err, "engine.sign-on-suspension-damaged")
	if remedy := diagnostics.Of(err)[0].Remediation; !strings.Contains(remedy, "bootwright destroy --context <context>") || !strings.Contains(remedy, "Ceph cluster with its data") {
		t.Fatalf("the refusal names %q, want the destroy that takes back the Ceph cluster with its data", remedy)
	}
	result, err := h.service.Destroy(ctx, DestroyRequest{ContextName: testContextName, SkipConfirmation: true})
	if err != nil || result.Receipt.State != string(reconciliation.OperationDone) {
		t.Fatalf("the destroy the refusal names = %+v, %v", result, diagnostics.Of(err))
	}
	if _, err := h.service.Apply(ctx, ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("apply after the destroy: %v", diagnostics.Of(err))
	}
	if _, err := h.service.SignOn().Suspend(ctx, signOnAsked()); err != nil {
		t.Fatalf("suspend after the apply: %v", diagnostics.Of(err))
	}
	if _, err := h.service.SignOn().Resume(ctx, signOnAsked()); err != nil {
		t.Fatalf("resume after the apply: %v", diagnostics.Of(err))
	}
}
