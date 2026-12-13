package providers

import (
	"bytes"
	"testing"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

// SECRETS-S10. The engine needs only the named bundle. No transferable
// candidate may invoke the credential reader, even before first handover.
func TestEngineTrustIsolation(t *testing.T) {
	rt, p := cloudRuntime(t)
	local, transferable := 0, 0
	for _, s := range p.Steps {
		if s.Candidate == nil || s.Binding == nil {
			continue
		}
		d, err := rt.packageStep(s)
		if err != nil {
			t.Fatal(err)
		}
		trust := s.Action == "k8s" && len(d.step.K8s.Secrets) > 0
		calls := 0
		rt.read = func(ref, other string) (map[string][]byte, map[string][]byte, error) {
			calls++
			if !trust || ref != "internal-ca-bundle" || other != "" {
				t.Fatalf("unexpected credential access by %s", s.ID)
			}
			return map[string][]byte{"ca.crt": []byte("engine-only-certificate"), "tls.key": []byte("private-sentinel")}, nil, nil
		}
		c, err := d.prepare()
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		seen := false
		for _, data := range c.Files {
			if bytes.Contains(data, []byte("private-sentinel")) {
				t.Fatalf("private key reached %s", s.ID)
			}
			seen = seen || bytes.Contains(data, []byte("engine-only-certificate"))
		}
		if seen != trust || trust && calls != 1 {
			t.Fatalf("invalid trust projection for %s", s.ID)
		}
		if trust {
			local++
		} else if s.Action != "k8s" {
			transferable++
		}
	}
	if local == 0 || transferable == 0 {
		t.Fatal("need local and transferable steps")
	}
}

func cloudRuntime(t *testing.T) (*runtime, *plan.Plan) {
	t.Helper()
	ctx := t.Context()
	src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := blueprint.Resolve(ctx, src.Files, catalog)
	if err != nil {
		t.Fatal(err)
	}
	p, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	rt := newRuntime(workspace.Context{}, b, &engine.Operation{Plan: p})
	return rt, p
}
