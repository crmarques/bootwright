package driver

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/addons/gitserver"
)

func fixture(t *testing.T, handler http.HandlerFunc) server {
	t.Helper()
	endpoint := httptest.NewTLSServer(handler)
	t.Cleanup(endpoint.Close)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: endpoint.Certificate().Raw})
	return New(gitserver.Config{URL: endpoint.URL, CA: cert, Namespace: "platform", Token: "synthetic", Marker: "fixture"}).(server)
}

func TestUnrecordedOrganization(t *testing.T) {
	s := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token synthetic" || r.Method != "GET" {
			t.Errorf("unexpected %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v1/user":
			json.NewEncoder(w).Encode(object{"id": 4, "login": "operator", "is_admin": true, "active": true})
		case "/api/v1/orgs/platform":
			json.NewEncoder(w).Encode(object{"id": 7, "username": "platform", "visibility": "private", "description": "fixture"})
		default:
			t.Error("continued after lost creation response")
		}
	})
	store := &memory{}
	if _, err := s.Reconcile(t.Context(), store, strings.Repeat("a", 64), true); err == nil || store.id != 0 {
		t.Fatal("adopted an unrecorded organization")
	}
}

func TestProtectedBranchEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(object)
	}{
		{"force", func(o object) { o["enable_force_push"] = true }},
		{"extra writer", func(o object) { o["push_whitelist_usernames"] = []string{"someone"} }},
		{"all branches", func(o object) { o["rule_name"] = "*" }},
		{"missing evidence", func(o object) { delete(o, "push_whitelist_deploy_keys") }},
		{"wrong team", func(o object) { o["push_whitelist_teams"] = []string{"bw-reader"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/v1/repos/platform/layer/branch_protections" {
					t.Error("unexpected request")
				}
				o := object{"rule_name": "main", "enable_push": true, "enable_force_push": false, "enable_push_whitelist": true, "push_whitelist_teams": []string{"bw-writer"}, "push_whitelist_deploy_keys": false}
				tc.mutate(o)
				json.NewEncoder(w).Encode([]object{o})
			})
			p := repository{s, gitserver.Project{Path: "platform/layer", Branch: "main"}}
			if ok, err := p.protection(t.Context()); err == nil || ok {
				t.Fatal("unverified policy")
			}
		})
	}
}

func TestServerRedirectRefused(t *testing.T) {
	s := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user" {
			t.Error("followed a redirect with a management credential")
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	if _, err := s.namespace(t.Context(), true); err == nil {
		t.Fatal("accepted a redirect")
	}
}
