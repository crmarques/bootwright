package providers

import (
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: OPENSHIFT-67, OPENSHIFT-33, OPENSHIFT-S29
func TestAnInstallCutBeforeItsClusterAccessStartsAgainOrNamesTheRemoval(t *testing.T) {
	d, books, _ := withdrawnCluster(t)
	s := plan.Step{ID: "OpenShiftCluster/west", Object: "OpenShiftCluster/west", Action: "install", Request: "req"}
	r := engine.Record{Object: s.Object, Action: "install", Request: "req", Creator: "op-1", Operation: "op-1", Attempt: 1, Outcome: "unknown", ApprovedPin: "pin"}
	books.image = false
	o, err := d.unbooted(t.Context(), s, r)
	if err != nil || o.State != "partial" || o.Continuation != "restart" || !o.Stopped || !o.RetrySafe || o.Pin != "pin" {
		t.Fatal("an attempt that published nothing and saved no access starts again", o, err)
	}
	books.image = true
	o, err = d.unbooted(t.Context(), s, r)
	var remedy engine.Remedy
	if !errors.As(err, &remedy) || remedy.Next != "bootwright destroy --context <context> --kind OpenShiftCluster --name west" || o.State != "" || o.Note == "" {
		t.Fatal("published media without access must name its removal", o, err)
	}
	if !strings.Contains(err.Error(), "published part of its media") || errors.Is(err, installUnverified) {
		t.Fatal("published media must block with its own note", err)
	}
	r.ApprovedPin = "other"
	if _, err = d.unbooted(t.Context(), s, r); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal("a work folder of other inputs must not restart", err)
	}
	if code, _ := diagnostics.RefusalCode(err); code != "safety.identity-mismatch" {
		t.Fatal("the apply decision must name the mismatch", code)
	}
	r.ApprovedPin = "pin"
	books.image = false
	for name, change := range map[string]func(){"boot mark": func() { books.booted = true }, "insert record": func() { books.inserted = true }} {
		books.booted, books.inserted = false, false
		change()
		o, err = d.unbooted(t.Context(), s, r)
		if !errors.As(err, &remedy) || remedy.Next != "bootwright forget --context <context> --name OpenShiftCluster/west --dry-run" || o.Continuation != "" || o.State != "" || !strings.Contains(o.Note, "a node may hold its image") {
			t.Fatal(name, "a work folder a node may have booted from must not restart", o, err)
		}
		if code, _ := diagnostics.RefusalCode(err); code != "" {
			t.Fatal(name, "the apply decision must stay safety.unknown-state", code)
		}
	}
	books.booted, books.inserted = false, false
	if err = saveBootIntent(d.active, s.ID, installAttempt(r), bootIntent{identity: strings.Repeat("a", 64), imageSHA256: "y", imageIdentity: "z", machines: map[string]string{"Machine/one": "id"}, roots: map[string][]byte{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.unbooted(t.Context(), s, r); !errors.Is(err, installUnverified) {
		t.Fatal("a recorded boot intent must never restart", err)
	}
}
