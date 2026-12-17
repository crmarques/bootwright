package cli

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/nativegate"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// Exercise the actual embedded playbooks over verified TLS. The only
// substitute is a synthetic in-memory Kubernetes API on loopback.
func TestNativeKubeVirt(t *testing.T) {
	lock, err := runtimelock.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat("../controller/runtimelock/wheels/" + lock.Installer().Filename); os.IsNotExist(err) {
		nativegate.Missing(t, "the runtime wheels (run make wheels)")
	}
	type obj = map[string]any
	var vm, dv, pvc, instance obj
	restarts := 0
	var competingPod bool
	var mu sync.Mutex
	create := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("bad authentication")
			w.WriteHeader(401)
			return
		}
		path := r.URL.Path
		var response any
		switch {
		case r.Method == "POST" && strings.HasSuffix(path, "/selfsubjectaccessreviews"):
			response = obj{"status": obj{"allowed": true}}
		case r.Method == "POST" && strings.HasSuffix(path, "/virtualmachines"):
			if vm != nil {
				t.Error("duplicate creation")
				w.WriteHeader(409)
				return
			}
			create++
			if err := json.NewDecoder(r.Body).Decode(&vm); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			meta := vm["metadata"].(obj)
			meta["uid"] = "vm"
			meta["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
			spec := vm["spec"].(obj)
			if spec["runStrategy"] != "Manual" {
				t.Error("VM started automatically")
			}
			dv = spec["dataVolumeTemplates"].([]any)[0].(obj)
			volume := dv["metadata"].(obj)
			volume["uid"] = "disk"
			volume["namespace"] = "guests"
			volume["ownerReferences"] = []obj{{"uid": "vm", "controller": true}}
			dv["status"] = obj{"phase": "Succeeded"}
			pvc = obj{"status": obj{"phase": "Bound"}, "metadata": obj{"name": volume["name"], "uid": "claim", "ownerReferences": []obj{{"uid": "disk", "controller": true}}}}
			response = vm
			w.WriteHeader(http.StatusCreated)
		case r.Method == "PUT" && strings.Contains(path, "/subresources.kubevirt.io/") && vm != nil:
			var options obj
			if r.ContentLength > 0 {
				if err := json.NewDecoder(r.Body).Decode(&options); err != nil {
					t.Error(err)
				}
			}
			switch {
			case strings.HasSuffix(path, "/start") && instance == nil:
				instance = obj{"metadata": obj{"uid": "first", "ownerReferences": []obj{{"uid": "vm", "controller": true}}}, "status": obj{"phase": "Running"}}
			case strings.HasSuffix(path, "/restart") && instance != nil && options["gracePeriodSeconds"] == float64(0):
				restarts++
				instance["metadata"].(obj)["uid"] = "second"
			case strings.HasSuffix(path, "/stop") && instance != nil:
				instance = nil
			default:
				t.Error("unexpected power operation", path)
			}
			w.WriteHeader(http.StatusAccepted)
			response = obj{}
		case r.Method == "DELETE" && strings.Contains(path, "/virtualmachines/"):
			var opts struct{ Preconditions struct{ UID string } }
			if err := json.NewDecoder(r.Body).Decode(&opts); err != nil || opts.Preconditions.UID != "vm" {
				t.Error("missing UID precondition")
				w.WriteHeader(409)
				return
			}
			vm, dv, pvc = nil, nil, nil
			response = obj{"status": "Success"}
		case r.Method != "GET":
			t.Error("unexpected write", path)
			w.WriteHeader(405)
			return
		case path == "/version":
			response = obj{"gitVersion": "v1.33.0"}
		case strings.HasSuffix(path, "/version"):
			response = obj{"gitVersion": "v1.6.0"}
		case path == "/api/v1/namespaces/kube-system" || path == "/api/v1/namespaces/guests":
			response = obj{"metadata": obj{"uid": strings.TrimPrefix(path, "/api/v1/namespaces/")}}
		case strings.HasSuffix(path, "/cdiconfigs/config"):
			response = obj{"status": obj{"uploadProxyURL": "https://upload.example.test"}}
		case strings.HasSuffix(path, "/default-ingress-cert"):
			response = obj{"data": obj{"ca-bundle.crt": "-----BEGIN CERTIFICATE-----"}}
		case strings.HasSuffix(path, "/storageprofiles/shared"):
			response = obj{"status": obj{"claimPropertySets": []obj{{"volumeMode": "Block", "accessModes": []string{"ReadWriteMany"}}}}}
		case strings.HasSuffix(path, "/nodes"):
			response = obj{"items": []obj{{"metadata": obj{"labels": obj{"kubevirt.io/schedulable": "true"}}, "status": obj{"allocatable": obj{"devices.kubevirt.io/kvm": "4"}}}}}
		case strings.HasSuffix(path, "/pods"):
			pods := []obj{}
			if competingPod && pvc != nil {
				name := pvc["metadata"].(obj)["name"]
				pods = append(pods, obj{"spec": obj{"volumes": []obj{{"persistentVolumeClaim": obj{"claimName": name}}}}})
			}
			response = obj{"items": pods}
		case strings.HasSuffix(path, "/virtualmachines"):
			items := []obj{}
			if vm != nil {
				items = append(items, vm)
			}
			response = obj{"items": items}
		case strings.Contains(path, "/virtualmachineinstances/") && instance != nil:
			response = instance
		case strings.HasSuffix(path, "/virtualmachineinstances"):
			response = obj{"items": []obj{}}
		case strings.HasSuffix(path, "/persistentvolumeclaims"):
			items := []obj{}
			if pvc != nil {
				items = append(items, pvc)
			}
			response = obj{"items": items}
		case strings.Contains(path, "/virtualmachines/") && vm != nil:
			response = vm
		case strings.Contains(path, "/datavolumes/") && strings.HasSuffix(path, "-root") && dv != nil:
			response = dv
		case strings.Contains(path, "/persistentvolumeclaims/") && strings.HasSuffix(path, "-root") && pvc != nil:
			response = pvc
		default:
			w.WriteHeader(404)
			response = obj{"code": 404, "reason": "NotFound"}
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	config, _ := json.Marshal(obj{"clusters": []obj{{"name": "cluster", "cluster": obj{"server": server.URL, "certificate-authority-data": ca}}},
		"users": []obj{{"name": "account", "user": obj{"token": "synthetic"}}}, "current-context": "test", "contexts": []obj{{"name": "test", "context": obj{"user": "account", "cluster": "cluster"}}}})
	local := &runner.Ansible{}
	defer local.Close()
	var out bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "operator"}, Local: local, Out: &out, Err: &out}
	const password = "test-only passphrase for offline rehearsal"
	run := func(expected int, args ...string) string {
		t.Helper()
		out.Reset()
		app.In = strings.NewReader(password + "\n")
		if args[0] == "secret" {
			app.In = bytes.NewReader(config)
		}
		code := app.Run(t.Context(), append(args, "-o", "json"))
		if strings.Contains(out.String(), "synthetic") || strings.Contains(out.String(), password) {
			t.Fatal("credential disclosed")
		}
		if code != expected {
			t.Fatalf("%v: %d %s", args, code, out.String())
		}
		var result struct {
			Operation struct {
				ID string `json:"acceptanceId"`
			}
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Operation.ID
	}
	run(0, "context", "init", "--name", "test", "--from-dir", "../../examples/blank-vm/input-files", "--yes")
	run(0, "context", "use", "--name", "test")
	run(0, "secret", "set", "--name", "host-access", "--part", "kubeconfig", "--yes")
	run(0, "apply", "--kind", "Machine", "--name", "guest", "--yes")
	// A profile edit changes future allocations only. Exercise the
	// modified blueprint through repeat apply, restore and retirement.
	revised := t.TempDir()
	if err := os.CopyFS(revised, os.DirFS("../../examples/blank-vm/input-files")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(revised, "virtualization.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, bytes.Replace(data, []byte("diskGiB: 16"), []byte("diskGiB: 32"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	run(0, "git", "update", "--from-dir", revised, "--yes")
	run(0, "apply", "--dry-run")
	if !strings.Contains(out.String(), "apply.initial-field-changed") {
		t.Fatal("no initial value note", out.String())
	}
	run(0, "apply", "--yes")
	archive := filepath.Join(t.TempDir(), "backup")
	run(0, "recovery", "backup", "--output-file", archive)
	active, err := app.Store.Open("test")
	if err != nil {
		t.Fatal(err)
	}
	state, err := active.Records()
	if err != nil {
		t.Fatal(err)
	}
	if p := state.Records["Machine/guest"].Profile; p == nil || p.DiskGiB != 16 {
		t.Fatal("allocation lost", p)
	}
	status, err := active.BackupStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	app.Store.Root = t.TempDir()
	app.reviewController = isolatedController
	consent := run(0, "recovery", "restore", "--from-file", archive, "--dry-run")
	run(0, "recovery", "restore", "--from-file", archive, "--accept", consent)
	run(0, "context", "use", "--name", "test")
	if len(status.Point.Survivors) == 0 || len(status.Point.Gaps) != 0 {
		t.Fatal(status.Point)
	}
	mu.Lock()
	previous := vm
	vm = nil
	mu.Unlock()
	if approval := run(0, "recovery", "activate", "--point", status.Point.ID, "--dry-run"); approval != "" {
		t.Fatal("approved replacement of a missing survivor")
	}
	mu.Lock()
	vm = previous
	mu.Unlock()
	id := run(0, "recovery", "activate", "--point", status.Point.ID, "--dry-run")
	if id == "" {
		t.Fatal(out.String())
	}
	run(0, "recovery", "activate", "--point", status.Point.ID, "--accept", id)
	run(0, "machine", "check", "--name", "guest")
	if !strings.Contains(out.String(), `"media":"none"`) || !strings.Contains(out.String(), `"power":"off"`) {
		t.Fatal(out.String())
	}
	run(3, "machine", "bmc", "restart", "--name", "guest", "--yes")
	run(0, "machine", "power", "start", "--name", "guest", "--dry-run")
	run(0, "machine", "power", "start", "--name", "guest", "--yes")
	run(0, "machine", "power", "restart", "--name", "guest", "--hard", "--yes")
	run(0, "machine", "power", "stop", "--name", "guest", "--yes")
	id = run(0, "destroy", "--kind", "Machine", "--name", "guest", "--dry-run")
	if id == "" {
		t.Fatal("disk removal missing consent")
	}
	run(3, "destroy", "--kind", "Machine", "--name", "guest", "--yes")
	mu.Lock()
	competingPod = true
	mu.Unlock()
	run(3, "destroy", "--kind", "Machine", "--name", "guest", "--accept", id)
	mu.Lock()
	competingPod = false
	lost := vm == nil || dv == nil || pvc == nil
	mu.Unlock()
	if lost {
		t.Fatal("deleted a disk shared with another workload")
	}
	run(0, "destroy", "--kind", "Machine", "--name", "guest", "--accept", id)
	mu.Lock()
	defer mu.Unlock()
	if restarts != 1 || create != 1 || vm != nil || dv != nil || pvc != nil {
		t.Fatal("incorrect lifecycle")
	}
}
