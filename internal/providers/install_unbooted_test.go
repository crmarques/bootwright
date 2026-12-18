package providers

import (
	"errors"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Proves: OPENSHIFT-67, OPENSHIFT-33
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
	r.ApprovedPin = "other"
	if _, err = d.unbooted(t.Context(), s, r); !errors.Is(err, installUnverified) {
		t.Fatal("a changed approval must not restart", err)
	}
	r.ApprovedPin = "pin"
	if err = saveBootIntent(d.active, s.ID, installAttempt(r), bootIntent{identity: "x", imageSHA256: "y", imageIdentity: "z", machines: map[string]string{"Machine/one": "id"}, roots: map[string][]byte{}}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.unbooted(t.Context(), s, r); !errors.Is(err, installUnverified) {
		t.Fatal("a recorded boot intent must never restart", err)
	}
}
