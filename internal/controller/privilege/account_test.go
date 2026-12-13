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
