package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestRepoServerRead(t *testing.T) {
	commit := strings.Repeat("a", 40)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path != "/team/layer.git/info/refs" && r.URL.Path != "/team/public.git/info/refs") || r.URL.Query().Get("service") != "git-upload-pack" {
			w.WriteHeader(403)
			return
		}
		user, password, ok := r.BasicAuth()
		if !strings.Contains(r.URL.Path, "/public.git/") && (!ok || user != "fixture" || password != "private-fixture") {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		line := commit + " refs/heads/main\x00multi_ack\n"
		fmt.Fprintf(w, "001e# service=git-upload-pack\n0000%04x%s0000", len(line)+4, line)
	}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	remote := workspace.HTTPSRemote{URL: srv.URL + "/team/layer.git", Branch: "main", User: []byte("fixture"), Password: []byte("private-fixture")}
	for i, ok := range []bool{true, false, false} {
		if i == 2 {
			remote.URL = srv.URL + "/team/public.git"
		}
		data, args, err := repositoryRead(remote, ca)
		if err != nil {
			t.Fatal(err)
		}
		for _, arg := range args {
			if strings.Contains(arg, string(remote.Password)) {
				t.Fatal("credential in args")
			}
		}
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		cmd.Stdin = bytes.NewReader(data)
		out, err := cmd.Output()
		if (err == nil) != ok || ok && string(out) != commit+"\trefs/heads/main\n" {
			t.Fatalf("engine read valid=%v err=%v", ok, err)
		}
		remote.Password = []byte("wrong")
	}
	remote.Password = []byte("line\nbreak")
	if _, _, err := repositoryRead(remote, ca); err == nil {
		t.Fatal("accepted credential line break")
	}
}

type repoFixture struct {
	*testCluster
	pod      object
	calls    int
	revision string
}

func (f *repoFixture) Command(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	if args[0] == "exec" {
		f.calls++
		if !strings.Contains(string(in), "password=fixture") || args[3] != "pod/engine-repo-server-rs-1" || args[4] != "--container=argocd-repo-server" {
			return nil, grantRefused
		}
		return []byte(f.revision + "\trefs/heads/main\n"), nil
	}
	if in == nil && args[0] == "get" {
		return json.Marshal(object{"items": []object{f.pod}})
	}
	return f.testCluster.Command(ctx, in, args...)
}

func TestVerifiedEngineRead(t *testing.T) {
	f := &repoFixture{testCluster: &testCluster{objects: map[string]object{}}, revision: strings.Repeat("a", 40)}
	add := func(api, kind, name string, owner object) object {
		o := object{"apiVersion": api, "kind": kind, "metadata": object{"namespace": "engine", "name": name, "uid": "id-" + name, "generation": 1}}
		if owner != nil {
			metadata(o)["ownerReferences"] = []any{object{"controller": true, "kind": owner["kind"], "uid": uid(owner), "name": resource(owner).Name}}
		}
		f.objects[keyOf(resource(o))] = o
		return o
	}
	inst := add("argoproj.io/v1beta1", "ArgoCD", "engine", nil)
	inst["status"] = object{"phase": "Available"}
	dep := add("apps/v1", "Deployment", "engine-repo-server", inst)
	labels := object{"engine": "repo"}
	dep["spec"] = object{"selector": object{"matchLabels": labels}}
	dep["status"] = object{"observedGeneration": 1, "conditions": []any{object{"type": "Available", "status": "True"}}}
	rs := add("apps/v1", "ReplicaSet", "engine-repo-server-rs", dep)
	f.pod = add("v1", "Pod", "engine-repo-server-rs-1", rs)
	metadata(f.pod)["labels"] = labels
	f.pod["spec"] = object{"containers": []any{object{"name": "argocd-repo-server", "image": "fixture"}}}
	tpl := object{"spec": f.pod["spec"]}
	dep["spec"].(object)["template"] = tpl
	rs["spec"] = object{"template": tpl}
	f.pod["status"] = object{"conditions": []any{object{"type": "Ready", "status": "True"}}}
	a := routeAccess{cluster: cluster{f, "cluster"}, instance: engine.Receipt{Kind: "ArgoCD", Name: "engine", UID: uid(inst), Basis: "cluster"}}
	login := workspace.HTTPSRemote{URL: "https://git.example.test/team/layer.git", Branch: "main", User: []byte("reader"), Password: []byte("fixture")}
	a.access.reader = login
	a.target = f.revision
	if err := a.engineRead(t.Context(), "engine", login); err != nil {
		t.Fatal(err)
	}
	f.revision = strings.Repeat("b", 40)
	if err := a.engineRead(t.Context(), "engine", login); err == nil {
		t.Fatal("accepted another commit")
	}
	f.revision = a.target
	metadata(rs)["uid"] = "replacement"
	if err := a.engineRead(t.Context(), "engine", login); err == nil || f.calls != 2 {
		t.Fatal("lent credentials to a replacement")
	}
	metadata(rs)["uid"] = "id-engine-repo-server-rs"
	login.CA = []byte("missing")
	if err := a.engineRead(t.Context(), "engine", login); err == nil || f.calls != 2 {
		t.Fatal("lent credentials with missing trust")
	}
}
