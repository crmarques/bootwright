package driver

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

// Proves: GIT-6
func TestToolboxEnrollment(t *testing.T) {
	for _, mode := range []string{"ok", "foreign", "wrong-release", "unready", "ambiguous", "replaced", "reserved", "lost"} {
		t.Run(mode, func(t *testing.T) {
			account := gitserver.Account{Username: "manager", Email: "manager@example.test", DisplayName: "Manager"}
			reserved, executed := false, false
			installation := gitserver.Installation{Resources: map[string]string{instanceKey: "instance"}, Reserve: func() error {
				if mode == "reserved" {
					return grantRefused
				}
				reserved = true
				return nil
			}}
			installation.Command = func(_ context.Context, input []byte, args ...string) ([]byte, error) {
				if args[0] == "exec" {
					var a gitserver.Account
					if executed || !reserved || json.Unmarshal(input, &a) != nil || a != account || !slices.Equal(args, []string{"exec", "-i", "-n", systemNamespace, "gitlab-toolbox-1-a", "-c", "toolbox", "--", "/usr/local/bin/gitlab-rails", "runner", bootstrapOwner}) {
						t.Fatal("unexpected Toolbox invocation")
					}
					executed = true
					if mode == "lost" {
						return nil, grantRefused
					}
					return []byte(`{"user_id":2,"id":3,"token":"issued"}`), nil
				}
				if args[0] != "get" || reserved {
					t.Fatal("unexpected command")
				}
				meta := func(name, id, kind, parent, uid string) object {
					return object{"name": name, "uid": id, "namespace": systemNamespace, "ownerReferences": []object{{"controller": true, "kind": kind, "name": parent, "uid": uid}}}
				}
				var data object
				switch args[1] {
				case "gitlabs.apps.gitlab.com":
					id := "instance"
					if mode == "foreign" {
						id = "other"
					}
					data = object{"metadata": meta("gitlab", id, "", "", ""), "status": object{"phase": "Running"}, "spec": object{"chart": object{"version": "10.6.1"}}}
				case "deployments.apps":
					data = object{"metadata": meta("gitlab-toolbox", "deploy", "GitLab", "gitlab", "instance")}
				case "replicasets.apps":
					uid := "rs"
					if mode == "replaced" {
						uid = "other"
					}
					data = object{"metadata": meta("gitlab-toolbox-1", uid, "Deployment", "gitlab-toolbox", "deploy")}
				case "pods":
					image := toolboxImage
					if mode == "wrong-release" {
						image = "other"
					}
					pod := object{"metadata": meta("gitlab-toolbox-1-a", "pod", "ReplicaSet", "gitlab-toolbox-1", "rs"), "spec": object{"containers": []object{{"name": "toolbox", "image": image}}}, "status": object{"phase": "Running", "containerStatuses": []object{{"name": "toolbox", "ready": mode != "unready"}}}}
					items := []object{pod}
					if mode == "ambiguous" {
						items = append(items, pod)
					}
					data = object{"items": items}
				default:
					t.Fatal("unexpected resource")
				}
				return json.Marshal(data)
			}
			owner, err := (gitLab{}).Issue(t.Context(), installation, account)
			if (err == nil) != (mode == "ok") || (string(owner.Token) == "issued") != (mode == "ok") || executed != (mode == "ok" || mode == "lost") || reserved != executed {
				t.Fatal("unsafe dispatch or result")
			}
		})
	}
}

// Proves: GIT-6
func TestVerifyManagementIdentity(t *testing.T) {
	a := gitserver.Account{Username: "manager", Email: "manager@example.test", Expires: time.Now().UTC().AddDate(0, 0, 30).Format(time.DateOnly), Marker: "test-owner"}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("PRIVATE-TOKEN") != "issued" {
			t.Error("expected authenticated read")
		}
		switch r.URL.Path {
		case "/api/v4/user":
			json.NewEncoder(w).Encode(object{"id": 2, "username": a.Username, "email": a.Email, "state": "active", "can_create_group": true})
		case "/api/v4/personal_access_tokens/self":
			json.NewEncoder(w).Encode(apiToken{ID: 3, UserID: 2, Name: a.Marker, Active: true, Scopes: []string{"api"}, Expires: a.Expires})
		default:
			t.Error("unexpected endpoint")
		}
	}))
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	g := gitLab{Config: gitserver.Config{URL: server.URL, CA: ca}}
	issued := gitserver.IssuedOwner{Token: []byte("issued"), TokenID: 3, UserID: 2}
	if err := g.Verify(t.Context(), a, issued); err != nil {
		t.Fatal(err)
	}
	wrong := a
	wrong.Username = "other"
	if g.Verify(t.Context(), wrong, issued) == nil {
		t.Fatal("accepted foreign account")
	}
	issued.TokenID++
	if g.Verify(t.Context(), a, issued) == nil {
		t.Fatal("accepted foreign token")
	}
}
