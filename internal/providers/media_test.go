package providers

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestMachineMedia(t *testing.T) {
	ctx := t.Context()
	var bytes atomic.Value
	bytes.Store("version one")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(bytes.Load().(string))) }))
	defer server.Close()
	source, _ := url.Parse(server.URL + "/image.iso?private=hidden")
	spec := &api.MachineImageSpec{URL: source.String(), TrustBundleRef: "test"}
	rt := &runtime{store: workspace.Store{Root: t.TempDir()}, op: &engine.Operation{ID: "one"}}
	rt.read = func(name, other string) (map[string][]byte, map[string][]byte, error) {
		if name != "test" || other != "" {
			t.Fatal("wrong CA request")
		}
		return map[string][]byte{"ca.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})}, nil, nil
	}
	d := machineMedia{rt, spec, source}
	step := plan.Step{ID: "MachineImage/test", Request: "initial"}
	preview, err := d.Observe(ctx, step, engine.Record{})
	if err != nil || preview.State != "absent" || len(preview.Pin) != 64 || strings.Contains(preview.Note, "hidden") {
		t.Fatal("preview", err)
	}
	r := engine.Record{ApprovedPin: preview.Pin, Outcome: "unknown", Request: step.Request, Operation: "one"}
	bytes.Store("version two")
	if err = d.Act(ctx, step, r); err == nil {
		t.Fatal("admitted changed bytes")
	}
	if entries, err := rt.store.Artifacts(true); err != nil || len(entries) != 0 {
		t.Fatal("preview or refusal admitted content", err)
	}
	bytes.Store("version one")
	if err = d.Act(ctx, step, r); err != nil {
		t.Fatal(err)
	}
	got, err := d.Observe(ctx, step, r)
	if err != nil || !got.Verified || got.Identity != preview.Pin {
		t.Fatal(got, err)
	}
	r.Identity, r.Outcome = got.Identity, "done"
	rt.op.ID = "two"
	bytes.Store("version two")
	if _, err = d.Observe(ctx, step, r); !errors.Is(err, changedMedia) {
		t.Fatal("missed changing media", err)
	}
	server.Close()
	spec.SHA256 = r.Identity
	if pin, err := d.resolve(ctx); err != nil || pin != r.Identity {
		t.Fatal("catalog reuse", err)
	}
}
