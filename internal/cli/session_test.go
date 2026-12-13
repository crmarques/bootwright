package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

func TestSessionRefusals(t *testing.T) {
	var buf bytes.Buffer
	app := App{Store: workspace.Store{Root: t.TempDir(), Account: "tester"}, Out: &buf, Err: &buf}
	for _, args := range [][]string{
		{"cluster", "oc", "--name", "east", "--", "get", "nodes", "--server=https://wrong.test"},
		{"cluster", "kubectl", "--name", "east", "--", "get", "nodes", "-s", "https://wrong.test"},
		{"machine", "exec", "--name", "host", "uptime"},
		{"machine", "exec", "--name", "host", "--"},
		{"machine", "rsh", "--name", "host,other"},
		{"cluster", "rsh", "--node", "a,b", "--name", "east"},
		{"cluster", "exec", "-o", "json", "--name", "east", "--", "uptime"},
	} {
		buf.Reset()
		if code := app.Run(t.Context(), args); code != 255 {
			t.Fatal(args, code, buf.String())
		}
	}
	for _, cmd := range []string{"login", "logout", "config", "plugin", "--namespace=x config", "get nodes --certificate_authority=other", "get nodes --user=other", "get nodes --token=other", "get nodes -Asother", "get nodes --insecure-skip-tls-verify"} {
		if clientArgs(strings.Fields(cmd)) == nil {
			t.Fatal(cmd)
		}
	}
	if err := clientArgs([]string{"get", "nodes", "-o", "json"}); err != nil {
		t.Fatal(err)
	}
	c := &command{App: app, options: options{dir: "../../examples/cloud-platform/input-files"}}
	b, _, err := c.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names, err := clusterNodes(b, "ocp-east", "", false)
	if err != nil || len(names) != 1 || names[0] != "ocp-east-01" {
		t.Fatal(names, err)
	}
	if _, err = clusterNodes(b, "ocp-east", "ocp-east-01,missing", false); err == nil {
		t.Fatal("unknown node")
	}
	if _, err = clusterNodes(b, "ceph-stretch", "", true); err == nil {
		t.Fatal("Ceph client")
	}
}
