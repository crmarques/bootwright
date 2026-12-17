package providers

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
)

func TestInstallResumeCustody(t *testing.T) {
	nodes := []object{{"machine": "one"}, {"machine": "two"}}
	none, one := []any{}, []any{"one"}
	base := object{"identity": "build", "cluster": "", "release": "", "booted": true, "inserted": true, "powered": one, "media": one, "ownMedia": one}
	for _, tc := range []struct {
		name    string
		changes object
		want    string
	}{
		{"original media", nil, "continue"},
		{"before first insert", object{"powered": none, "media": none, "ownMedia": none, "inserted": false}, "unstarted"},
		{"matching API after ejection", object{"cluster": "build", "release": "4.22.1", "media": none, "ownMedia": none}, "wait"},
		{"rejected trust", object{"cluster": "foreign"}, ""},
		{"different build", object{"identity": "changed"}, ""},
		{"different release", object{"cluster": "build", "release": "4.22.2"}, ""},
		{"missing mark", object{"booted": false}, ""},
		{"unrecorded insertion", object{"inserted": false}, ""},
		{"all off after possible handoff", object{"powered": none}, ""},
		{"foreign media", object{"media": []any{"one", "two"}}, ""},
		{"different node", object{"powered": []any{"other"}}, ""},
		{"possible live installer without media", object{"powered": []any{"one", "two"}}, ""},
		{"malformed power proof", object{"powered": nil}, ""},
		{"duplicate", object{"media": []any{"one", "one"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obs := maps.Clone(base)
			maps.Copy(obs, tc.changes)
			got, err := resumeMode(obs, "build", "4.22.1", nodes)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("mode %q, %v", got, err)
			}
		})
	}
	r := engine.Record{Attempt: 1, Creator: "original", Request: "same"}
	id := installAttempt(r)
	r.Attempt++
	if id == "" || id != installAttempt(r) {
		t.Fatal("changed boot attempt")
	}
	r.Request = "different"
	if id == installAttempt(r) {
		t.Fatal("request reuse")
	}
}

func installerKubeconfig(header, ca, cert string) []byte {
	return []byte(header + `clusters:
- cluster:
    certificate-authority-data: ` + ca + `
    server: https://api.east.example.com:6443
  name: east
contexts:
- context:
    cluster: east
    user: admin
  name: admin
current-context: admin
preferences: {}
users:
- name: admin
  user:
    client-certificate-data: ` + cert + `
    client-key-data: a2V5
`)
}

// Proves: OPENSHIFT-30, OPENSHIFT-S23
func TestInstallResumeAcceptsRewrittenKubeconfig(t *testing.T) {
	stored := installerKubeconfig("", "Y2E=", "Y2VydA==")
	rewritten := installerKubeconfig("apiVersion: v1\nkind: Config\n", "cm91dGVyLWNhCmNh", "Y2VydA==")
	if !sameAccess(stored, rewritten) {
		t.Fatal("refused the installer's rewrite of the same client")
	}
	if sameAccess(stored, installerKubeconfig("", "Y2E=", "b3RoZXI=")) {
		t.Fatal("accepted another client certificate")
	}
	moved := []byte(strings.Replace(string(stored), "api.east", "api.west", 1))
	if sameAccess(stored, moved) || sameAccess(stored, []byte("not: [yaml")) {
		t.Fatal("accepted another API server")
	}
}

func TestInstallImageCustody(t *testing.T) {
	root := t.TempDir()
	owner := nativefs.Ownership{Owners: nativefs.AccountOwner(uint32(os.Getuid())), Top: root}
	path := func(dir string) string { return filepath.Join(root, dir, "agent.iso") }
	for _, dir := range []string{"source", "insert"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path("source"), []byte("image"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path("source"), path("insert")); err != nil {
		t.Fatal(err)
	}
	frozen, err := imageDigest(root, true, owner)
	if err != nil || len(frozen) != 64 {
		t.Fatal(err)
	}
	if err := os.WriteFile(path("insert"), []byte("replacement"), 0640); err != nil {
		t.Fatal(err)
	}
	if changed, err := imageDigest(root, true, owner); err != nil || changed == frozen {
		t.Fatal("accepted changed content", err)
	}
	if err := os.Remove(path("insert")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path("insert"), []byte("replacement"), 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := imageDigest(root, true, owner); err == nil {
		t.Fatal("accepted a separate file")
	}
	if err := os.Remove(path("insert")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path("source"), path("insert")); err != nil {
		t.Fatal(err)
	}
	if _, err := imageDigest(root, true, owner); err == nil {
		t.Fatal("accepted a link")
	}
}

func TestInstallCleanupRequiresSameClusterAndNodes(t *testing.T) {
	live := engine.Observation{Verified: true, Identity: "cluster", Receipts: []engine.Receipt{{Kind: "Node", Name: "first", UID: "node-one"}}}
	saved := installProof{cluster: live.Identity, pin: "pin", members: stableIdentities(live.Receipts)}
	if !matchesCheckpoint(live, saved, "pin") || matchesCheckpoint(live, saved, "other") {
		t.Fatal("pin")
	}
	live.Receipts[0].UID = "replaced"
	if matchesCheckpoint(live, saved, "pin") {
		t.Fatal("accepted replacement node")
	}
}

func TestClusterPublicationLayout(t *testing.T) {
	media := clusterPublication("/var/lib/bootwright-hosted/sample/services/artifact-server/artifacts/public", "https://assets.example.test", "cluster")
	if media["url"] != "https://assets.example.test/private/clusters/cluster" {
		t.Fatal("wrong token base")
	}
	cmd := exec.Command("python3", "-I", "-B", "-c", `
import sys
sys.path.insert(0,"../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils")
from containercluster_publication import split
above,below=split(sys.argv[1])
assert below == ["artifacts","public","private","clusters","cluster"]
`, textField(media, "path"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}
