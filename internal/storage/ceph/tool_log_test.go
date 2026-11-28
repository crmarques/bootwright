package ceph

import (
	"context"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

func TestCephadmLogNoticeNamesTheBootstrapMachineAndDefaultPath(t *testing.T) {
	ctx := context.Background()
	var notice, progress string
	execution := lifecycle.Execution{
		Log: func(_ context.Context, record operationstore.LogRecord) error {
			if record.Event != "tool-log" {
				t.Errorf("event = %q", record.Event)
			}
			notice = record.Detail
			return nil
		},
		Progress: func(_ context.Context, _, _ string, progressNote lifecycle.ByteProgress) {
			progress = progressNote.ToolLog
		},
	}
	reportCephadmLog(ctx, execution, Request{Bootstrap: "seed", Hosts: []Host{
		{Name: "other", Machine: "another"},
		{Name: "seed", Machine: "ceph-bootstrap", Address: "192.0.2.4"},
	}})
	const want = "cephadm default log on Machine/ceph-bootstrap: /var/log/ceph/cephadm.log (host-wide; inspect on that host)"
	if notice != want || progress != want {
		t.Fatalf("log = %q, progress = %q", notice, progress)
	}
}

func TestCephadmBootstrapProgressMapsOnlyKnownEvents(t *testing.T) {
	for _, test := range []struct {
		group, detail, want string
	}{
		{"cephadm", "started", "Starting cephadm bootstrap"},
		{"cephadm", "checking-runtime", "Checking the container runtime"},
		{"cephadm", "creating-keys", "Creating initial Ceph keys"},
		{"cephadm", "creating-monitor", "Creating the Ceph monitor"},
		{"cephadm", "waiting-monitor", "Waiting for the Ceph monitor"},
		{"cephadm", "waiting-manager", "Waiting for the Ceph manager"},
		{"cephadm", "restarting-manager", "Waiting for the Ceph manager to restart"},
		{"cephadm", "bootstrap-complete", "cephadm reported bootstrap complete"},
		{"cephadm", "unknown", ""},
		{"other", "started", ""},
	} {
		if got, ok := cephadmBootstrapProgress(test.group, test.detail); got != test.want || ok != (test.want != "") {
			t.Errorf("group %q detail %q = %q, %v", test.group, test.detail, got, ok)
		}
	}
}
