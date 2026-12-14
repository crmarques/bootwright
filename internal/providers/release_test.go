package providers

import (
	"context"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
)

type images map[string]map[string][]byte

func (i images) Files(_ context.Context, name string, keep func(string) bool) (map[string][]byte, error) {
	out := map[string][]byte{}
	for path, bytes := range i[name] {
		if keep(path) {
			out[path] = bytes
		}
	}
	return out, nil
}
func TestPinnedVendorExport(t *testing.T) {
	catalog := "icr.io/cpopen/isf-data-foundation-catalog@sha256:fixture"
	operator := "icr.io/cpopen/rook-ceph-operator@sha256:child"
	data := images{catalog: {"configs/odf-operator/catalog.json": []byte(`{"schema":"olm.bundle","package":"odf-operator","image":"example.test/bundle@sha256:pinned","name":"odf-operator.v1","relatedImages":[{"image":"icr.io/cpopen/rook-ceph-operator@sha256:child"}]}`)}, operator: {"scripts/create-external-cluster-resources.py": []byte("verified bytes")}}
	got, err := exportScript(t.Context(), data, catalog, "odf-operator.v1")
	if err != nil || string(got) != "verified bytes" {
		t.Fatal(err)
	}
	if _, err = exportScript(t.Context(), data, catalog, "odf-operator.v2"); err == nil {
		t.Fatal("accepted a different CSV")
	}
	data[operator]["second/create-external-cluster-resources.py"] = []byte("conflict")
	if _, err = exportScript(t.Context(), data, catalog, "odf-operator.v1"); err == nil {
		t.Fatal("ambiguous script")
	}
	if verifyAttempt(engine.Record{ApprovedPin: "before"}, "changed") == nil {
		t.Fatal("release changed after approval")
	}
}

func TestRegistryCredentialScope(t *testing.T) {
	p := runtime{read: func(ref, other string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{".dockerconfigjson": []byte(`{"auths":{"a.test:5000":{"auth":"dTpw"},"b.test":{"auth":"Yjp5"}}}`)}, nil, nil
	}}
	loc := api.PullLocation{Repository: "a.test:5000/release", Verification: "verified", CredentialsRef: "pull"}
	login, err := p.registry(loc)
	if err != nil || string(login.Username) != "u" || string(login.Password) != "p" {
		t.Fatal("host auth selection", err)
	}
	loc.Repository = "a.test/release"
	if _, err = p.registry(loc); err == nil {
		t.Fatal("used another endpoint's credentials")
	}
}

func TestExportUsesControllerRoute(t *testing.T) {
	rt := platformRuntime(t)
	const ref = "icr.io/cpopen/isf-data-foundation-catalog@sha256:fixture"
	login, err := rt.catalogLogin(ref)
	if err != nil || login.Proxy == "" || len(login.Username)+len(login.Password) != 0 {
		t.Fatal("missing controller proxy or leaked credentials", err)
	}
	profile := rt.index["EgressProfile/platform"].Spec.(*api.EgressProfileSpec)
	profile.NoProxy = append(profile.NoProxy, "icr.io")
	login, err = rt.catalogLogin(ref)
	if err != nil || login.Proxy != "" {
		t.Fatal("lost controller bypass", err)
	}
	if _, err := rt.catalogLogin("other.invalid/registry"); err == nil {
		t.Fatal("untrusted catalog host")
	}
}
