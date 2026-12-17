package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

const accessSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func accessRecords() map[string][]engine.Access {
	return map[string][]engine.Access{
		"OpenShiftCluster/ocp-east": {
			{Name: "api", Value: "https://api.ocp-east.clusters.example.test:6443"},
			{Name: "apiInternal", Value: "https://api-int.ocp-east.clusters.example.test:6443"},
			{Name: "console", Value: "https://console-openshift-console.apps.ocp-east.clusters.example.test"},
			{Name: "node", Value: "master-1.ocp-east.clusters.example.test", Detail: "controlPlane"},
			{Name: "node", Value: "worker-1.ocp-east.clusters.example.test", Detail: "worker"},
			{Name: "login", Value: "kubeadmin", Detail: "kubeadmin-password", Secret: "OpenShiftCluster/ocp-east"},
		},
		"CephCluster/ceph-stretch": {
			{Name: "dashboard", Value: "https://ceph-1.machines.example.test:8443/", Detail: "reachable", Fingerprint: accessSHA, Secret: "ceph-stretch-dashboard-admin"},
			{Name: "monitor", Value: "192.0.2.11", Detail: "ceph-1"},
			{Name: "monitor", Value: "192.0.2.12", Detail: "ceph-2"},
			{Name: "adminCommand", Value: "bootwright cluster exec --name ceph-stretch --node ceph-1 -- sudo -n ceph --conf /var/lib/bootwright/ceph/fsid-1/ceph.conf --keyring /var/lib/bootwright/ceph/fsid-1/ceph.client.admin.keyring"},
			{Name: "monitoring", Value: "https://192.0.2.50:9443/", Detail: "reachable", Fingerprint: accessSHA, Secret: "ceph-stretch-monitoring-admin"},
		},
		"CephObjectGateway/rgw-default": {
			{Name: "objectGateway", Value: "https://s3.example.test/", Detail: "reachable", Fingerprint: accessSHA},
		},
	}
}

// Proves: STATE-81, STATE-82, OUTPUT-30, SECRETS-1
func TestGetShowsAccessFacts(t *testing.T) {
	var out, stderr bytes.Buffer
	app := App{Local: offlineRunner{}, Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &out, Err: &stderr}
	run := func(args string) string {
		t.Helper()
		out.Reset()
		stderr.Reset()
		if code := app.Run(t.Context(), strings.Fields(args)); code != 0 || stderr.Len() != 0 {
			t.Fatalf("%s: %d %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	src, err := (inputfs.Reader{}).ReadDirectory(t.Context(), "../../examples/cloud-platform/input-files")
	if err != nil {
		t.Fatal(err)
	}
	active, err := app.Store.Init(t.Context(), "lab", src.Files)
	if err != nil {
		t.Fatal(err)
	}
	run("context use --name lab")
	loader := command{App: app, options: options{context: "lab"}, path: "get"}
	b, head, err := loader.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	state := &engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Plan: graph, Complete: true}, Records: map[string]engine.Record{}}
	for id, access := range accessRecords() {
		state.Records[id] = engine.Record{Object: id, Action: "reconcile", Commit: head, Outcome: "done", Identity: "identity", Request: "request", Access: access}
	}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ golden, args string }{
		{"get-openshift-access", "get --kind OpenShiftCluster --name ocp-east --detailed"},
		{"get-ceph-access", "get --kind CephCluster --name ceph-stretch --detailed"},
		{"get-ceph-gateway-access", "get --kind CephObjectGateway --name rgw-default --detailed"},
	} {
		text := strings.ReplaceAll(run(tc.args), head, "<commit>")
		matchesAcceptanceGolden(t, tc.golden, text)
		if strings.Contains(text, "password:") || strings.Contains(strings.ToLower(text), "token") {
			t.Fatal("a secret value in", tc.golden)
		}
	}
	plain := run("get --kind OpenShiftCluster --name ocp-east")
	if strings.Contains(plain, "console-openshift-console") {
		t.Fatal("the table without --detailed lists facts", plain)
	}
	var document struct {
		Result struct {
			Objects []struct {
				Access []engine.Access `json:"access"`
			} `json:"objects"`
		} `json:"result"`
	}
	first := run("get --kind CephCluster --name ceph-stretch -o json")
	if first != run("get --kind CephCluster --name ceph-stretch -o json --detailed") {
		t.Fatal("--detailed changed the JSON document")
	}
	if err = json.Unmarshal([]byte(first), &document); err != nil || len(document.Result.Objects) != 1 || len(document.Result.Objects[0].Access) != 5 || document.Result.Objects[0].Access[0].Secret != "ceph-stretch-dashboard-admin" {
		t.Fatal(first, err)
	}
	if yaml := run("get --kind CephCluster --name ceph-stretch -o yaml"); !strings.Contains(yaml, "access:") || !strings.Contains(yaml, "fingerprint: "+accessSHA) {
		t.Fatal(yaml)
	}
}
