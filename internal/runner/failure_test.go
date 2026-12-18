package runner

import (
	"errors"
	"strings"
	"syscall"
	"testing"

	protocol "github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

// Proves: OUTPUT-26.
func TestPlayFailureCarriesBoundedReason(t *testing.T) {
	ending := protocol.Ending{Kind: protocol.Incomplete, Exit: "exit status 2", Reason: "safety.foreign: x", Warnings: []protocol.Warning{{Code: "ceph.unhealthy", Message: "private"}}}
	err := error(playFailure(ending, protocol.Text{}))
	text := err.Error()
	if !strings.HasPrefix(text, "playbook did not return verified evidence (incomplete, exit status 2)") ||
		!strings.Contains(text, "reason: safety.foreign: x") || !strings.Contains(text, "warnings: ceph.unhealthy") || strings.Contains(text, "private") {
		t.Fatal(text)
	}
	if _, coded := diagnostics.RefusalCode(err); coded {
		t.Fatal("an adapter reason became a diagnostic code")
	}
	var play *PlayError
	if !errors.As(err, &play) || play.Ending != protocol.Incomplete || !play.Reason.Equal("safety.foreign: x") {
		t.Fatal("untyped play failure", err)
	}
	ending.Reason = "\x1b[2J" + strings.Repeat("r", 200)
	if text = playFailure(ending, protocol.Text{}).Error(); strings.ContainsAny(text, "\x1b\n") || strings.Contains(text, "rrr") || !strings.Contains(text, "<withheld: 204 bytes>") {
		t.Fatal("unbounded reason", text)
	}
	named := protocol.Ending{Kind: protocol.Named, Failure: diagnostics.ErrForeign}
	if code, _ := diagnostics.RefusalCode(playFailure(named, protocol.NewText("anything"))); code != "safety.foreign" {
		t.Fatal("the judge's own failure was lost")
	}
	if text = playFailure(named, protocol.NewText("adapter-said")).Error(); !strings.HasSuffix(text, "; failure: safety.foreign; reason: adapter-said") {
		t.Fatal(text)
	}
}

// Proves: OUTPUT-33.
func TestPlayFailureNamesTheStoppedTask(t *testing.T) {
	h := &handoff{loaded: true}
	h.Judge(t.Context(), protocol.Record{Phase: "stopped", Stop: &protocol.Stop{Task: "Prove the hostname", Role: "ceph_host", Host: "managed", Kind: "failed"}}, protocol.Moment{Open: true})
	failed := playFailure(protocol.Ending{Kind: protocol.FailedExit, Exit: "exit status 2"}, h.reason)
	failed.Stop = h.stop
	want := "playbook did not return verified evidence (failed-exit, exit status 2); task: Prove the hostname (role ceph_host) failed on host managed"
	if got := failed.ActionCause(); got != want {
		t.Fatal(got)
	}
}

// Proves: OUTPUT-33, SECRETS-1.
func TestPlayFailureKeepsTheStoppedMessage(t *testing.T) {
	release := register(map[string][]byte{"password": []byte("fixture-lent-0043")}, minRedactedValue)
	defer release()
	stop := &protocol.Stop{Task: "Stop at discovery", Host: "localhost", Kind: "failed", Message: "disk discovery stopped during owned discovery power-on (phase power-on): fixture-lent-0043"}
	failed := playFailure(protocol.Ending{Kind: protocol.FailedExit, Exit: "exit status 2"}, protocol.Text{})
	failed.Stop = redactStop(stop)
	text := failed.Error()
	if !strings.HasSuffix(text, "task: Stop at discovery failed on host localhost: disk discovery stopped during owned discovery power-on (phase power-on): [redacted]") ||
		failed.StopMessage() == "" || strings.Contains(text, "fixture-lent-0043") {
		t.Fatal(text)
	}
}

// Proves: OUTPUT-33, SECRETS-1.
func TestPlayFailureKeepsTheRedactedNativeRefusal(t *testing.T) {
	release := register(map[string][]byte{"password": []byte("fixture-lent-0042")}, minRedactedValue)
	defer release()
	h := &handoff{loaded: true}
	h.Judge(t.Context(), protocol.Record{Phase: "refused", Reason: "hostname-mismatch", NativeError: protocol.NewNativeError("hostname of Ceph host ceph-1",
		"the host reports the hostname node-a, and the cluster registers it as ceph-1.example.com; fixture-lent-0042")}, protocol.Moment{Open: true})
	failed := playFailure(protocol.Ending{Kind: protocol.FailedExit}, h.reason)
	failed.Native = redactNative(h.native)
	text := failed.Error()
	if !strings.Contains(text, "reason: hostname-mismatch; hostname of Ceph host ceph-1: the host reports the hostname node-a, and the cluster registers it as ceph-1.example.com; [redacted]") ||
		strings.Contains(text, "fixture-lent-0042") {
		t.Fatal(text)
	}
}

func TestHandoffKeepsRefusedReason(t *testing.T) {
	h := &handoff{loaded: true}
	h.Judge(t.Context(), protocol.Record{Phase: "refused", Reason: "unsupported-release", Detail: "private"}, protocol.Moment{Open: true})
	if !h.reason.Equal("unsupported-release") {
		t.Fatal("refusal reason discarded")
	}
}

func TestPackageFailureReportsExit(t *testing.T) {
	for _, c := range []struct {
		result nativeexec.Result
		want   string
	}{
		{nativeexec.Result{Outcome: nativeexec.Exited, ExitCode: 2}, "package playbook failed (exit status 2)"},
		{nativeexec.Result{Outcome: nativeexec.Signalled, Signal: syscall.SIGKILL}, "package playbook failed (signal killed)"},
		{nativeexec.Result{Outcome: nativeexec.Deadline}, "package playbook failed (deadline exceeded)"},
	} {
		if got := packageFailure(c.result).Error(); got != c.want {
			t.Fatal(got)
		}
	}
}
