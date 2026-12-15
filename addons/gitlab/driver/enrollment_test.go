package driver

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

// Proves: GIT-6
func TestOwnerIssuance(t *testing.T) {
	for _, mode := range []string{"ok", "human", "admin", "bot", "lost", "wrong-user", "reserved"} {
		t.Run(mode, func(t *testing.T) {
			reserved, posted := false, false
			expiry := time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("PRIVATE-TOKEN") != "temporary" {
					t.Error("missing authorization")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v4/users/42":
					entry := object{"id": 42, "username": "operator", "state": "active", "is_admin": mode == "admin", "bot": mode == "bot", "can_create_group": true}
					if mode == "human" {
						delete(entry, "bot")
					}
					json.NewEncoder(w).Encode(entry)
				case "GET /api/v4/users":
					if r.URL.Query().Get("humans") != "true" || r.URL.Query().Get("username") != "operator" {
						t.Error("missing regular user filter")
					}
					json.NewEncoder(w).Encode([]object{{"id": 42}})
				case "POST /api/v4/users/42/personal_access_tokens":
					posted = true
					var req apiToken
					if !reserved || json.NewDecoder(r.Body).Decode(&req) != nil || req.Name != "owner-test" || req.Expires != expiry || len(req.Scopes) != 1 || req.Scopes[0] != "api" {
						t.Error("unsafe request")
					}
					if mode == "lost" {
						http.Error(w, "sensitive response", 500)
						return
					}
					id := 42
					if mode == "wrong-user" {
						id++
					}
					json.NewEncoder(w).Encode(object{"id": 7, "user_id": id, "name": req.Name, "expires_at": req.Expires, "active": true, "scopes": req.Scopes, "token": "issued"})
				default:
					t.Error("unexpected endpoint")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
			issuer := New(gitserver.Config{URL: server.URL, Token: "temporary", Marker: "owner-test", CA: ca}).(gitserver.OwnerIssuer)
			data, err := issuer.IssueOwner(context.Background(), 42, expiry, func() error {
				if mode == "reserved" {
					return grantRefused
				}
				reserved = true
				return nil
			})
			success := mode == "ok" || mode == "human"
			if (err == nil) != success || (string(data) == "issued") != success || posted != (success || mode == "lost" || mode == "wrong-user") {
				t.Fatal("unexpected enrollment outcome")
			}
		})
	}
}
