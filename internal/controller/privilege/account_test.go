package privilege

import (
	"context"
	"testing"
)

func TestInvokingAccount(t *testing.T) {
	d := accountFiles{passwd: []byte("root:x:0:0::/root:/bin/sh\noperator:x:1024:1024::/home/operator:/bin/sh\n"), groups: []byte("root:x:0:\noperator:x:1024:\nusers:x:1025:operator\n")}
	req := accountRequest{trustedParent: true, selfCommand: true, sudoUID: "1024", sudoGID: "1024", sudoUser: "operator"}
	account, err := accountFrom(context.Background(), d, req)
	if err != nil || account.Name != "operator" || len(account.Groups) != 2 {
		t.Fatal(account, err)
	}
	req.sudoUser = "root"
	if _, err = accountFrom(context.Background(), d, req); err == nil {
		t.Fatal("accepted inconsistent account metadata")
	}
	req.sudoUser = "operator"
	req.trustedParent = false
	if _, err = accountFrom(context.Background(), d, req); err == nil {
		t.Fatal("trusted environment without parent")
	}
}

// Proves: SECRETS-55.
func TestElevatedOnAnySudoVariable(t *testing.T) {
	keys := []string{"SUDO_UID", "SUDO_GID", "SUDO_USER"}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	if (Resolver{}).Elevated() {
		t.Fatal("elevated without sudo metadata")
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "1000")
			if !(Resolver{}).Elevated() {
				t.Fatalf("%s alone is not elevated", key)
			}
		})
	}
}
