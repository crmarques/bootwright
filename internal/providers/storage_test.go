package providers

import (
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestResourceIncarnation(t *testing.T) {
	id := "CephPool/data"
	live := object{"fsid": "cluster", "resource": object{"id": "42", "path": ""}}
	o, err := resourceEvidence(id, live, engine.Observation{Verified: true}, engine.Record{})
	if err != nil || o.Identity == "" || len(o.Receipts) != 1 {
		t.Fatal(o, err)
	}
	rec := engine.Record{Identity: o.Identity, Receipts: o.Receipts}
	for _, candidate := range []object{
		{"fsid": "replacement", "resource": live["resource"]},
		{"fsid": "cluster", "resource": object{"id": "43"}},
		{"fsid": "cluster", "resource": object{"id": "42", "path": "changed"}},
		{"fsid": "cluster", "resource": object{"id": ""}},
	} {
		got, err := resourceEvidence(id, candidate, engine.Observation{Verified: true}, rec)
		if err == nil && got.State != "foreign" {
			t.Fatal("accepted a foreign resource", candidate)
		}
	}
}

func TestCephClientOutput(t *testing.T) {
	ctx := t.Context()
	c, err := (workspace.Store{Root: t.TempDir(), Account: "operator"}).Init(ctx, "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	op := &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{{Object: "CephClient/reader"}}}}
	if err = c.PinCredentials(op, false); err != nil {
		t.Fatal(err)
	}
	d := cephInstall{storage: storage{runtime: &runtime{active: c, op: op, read: credentials(c, op.SecretVersions)}}}
	request := object{"client": object{"name": "reader", "caps": map[string]string{"osd": "allow r"}}}
	altered := []byte(`[{"caps":{"osd":"allow rw"},"entity":"client.reader","key":"YWJj"}]`)
	if d.clientOutput(request, "apply", altered) == nil {
		t.Fatal("broader capabilities accepted")
	}
	exact := []byte(`[{"caps":{"osd":"allow r"},"entity":"client.reader","key":"YWJj"}]`)
	for _, verb := range []string{"apply", "observe", "apply"} {
		if err = d.clientOutput(request, verb, exact); err != nil {
			t.Fatal(err)
		}
	}
	swapped := []byte(`[{"caps":{"osd":"allow r"},"entity":"client.reader","key":"eHl6"}]`)
	if d.clientOutput(request, "apply", swapped) == nil || d.clientOutput(request, "observe", swapped) == nil {
		t.Fatal("key changed while client exists")
	}
}
