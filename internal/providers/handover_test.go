package providers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestNativeReaderRenewal(t *testing.T) {
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	parts := map[string][]byte{"expires": []byte(expiry.Format(time.RFC3339)), "id": []byte("12"), "project": []byte("7"), "identity": []byte("reader"), "password": []byte("private")}
	m := managedRepair{project: repairProject{ProjectID: "7"}}
	m.key.Identity = "reader"
	state := grantState{ReaderID: 12, ReaderExpires: expiry}
	if !m.validGrant(parts, state) {
		t.Fatal("matching grant refused")
	}
	state.ReaderExpires = expiry.Add(-time.Minute)
	if m.validGrant(parts, state) {
		t.Fatal("live expiration differs")
	}
	d := gitRoute{namespace: "gitops"}
	d.name = "apps"
	grant, err := gitserver.DecodeReaderGrant(parts)
	if err != nil {
		t.Fatal(err)
	}
	secret := d.readerSecret("owner", &grant)
	annotations := metadata(secret)["annotations"].(object)
	if len(annotations) != 3 || annotations[ownerMark] != "owner" || annotations[readerIDMark] != "12" || annotations[readerExpiryMark] != expiry.Format(time.RFC3339) {
		t.Fatal("renewal metadata missing or unexpected")
	}
	raw, _ := json.Marshal(secret)
	var live object
	if json.Unmarshal(raw, &live) != nil || !sameContent(live, secret) {
		t.Fatal("cannot verify placed secret")
	}
	delete(metadata(live)["annotations"].(object), readerExpiryMark)
	if sameContent(live, secret) {
		t.Fatal("lost expiry ignored")
	}
	external := d.readerSecret("owner", nil)
	if len(metadata(external)["annotations"].(object)) != 1 {
		t.Fatal("invented GitLab metadata for external reader")
	}
}

func TestIndependentCephManagerKey(t *testing.T) {
	host, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string][]byte{"knownHosts": []byte("pins"), "sshKey0": host["ssh-privatekey"]}
	if !independentManagerKey(manager["ssh-publickey"], keys) {
		t.Fatal("rejected separate key")
	}
	if independentManagerKey(host["ssh-publickey"], keys) {
		t.Fatal("manager depends on controller login")
	}
	keys["sshKey1"] = []byte("unknown")
	if independentManagerKey(manager["ssh-publickey"], keys) {
		t.Fatal("unverified lifecycle key")
	}
}
