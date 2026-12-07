package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"testing"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// An operation records the build the version command reports, including the
// development version derived from an untagged checkout's commit.
func TestAnOperationRecordsTheBuildTheVersionCommandReports(t *testing.T) {
	const revision = "9f2c1ab0123456789abcdef0123456789abcdef0"
	injected, stamped, stamp := version, commit, buildStamp
	t.Cleanup(func() { version, commit, buildStamp = injected, stamped, stamp })
	version, commit = "", ""
	buildStamp = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: revision}}}, true
	}
	process, _ := interactiveProcess(cli.ClassifyInvocation([]string{"status"}), []string{"status"}, io.Discard, io.Discard, controller.Route{})
	if want := (lifecycle.Executable{Version: "devel+" + revision, Commit: revision}); process.Executable != want {
		t.Fatalf("an operation records the build %+v, want %+v", process.Executable, want)
	}
	version, commit = "1.4.0", "abcdef1"
	process, _ = interactiveProcess(cli.ClassifyInvocation([]string{"status"}), []string{"status"}, io.Discard, io.Discard, controller.Route{})
	if want := (lifecycle.Executable{Version: "1.4.0", Commit: "abcdef1"}); process.Executable != want {
		t.Fatalf("a release build records %+v, want %+v", process.Executable, want)
	}
	version, commit = "", ""
	buildStamp = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: revision}, {Key: "vcs.modified", Value: "true"}}}, true
	}
	process, _ = interactiveProcess(cli.ClassifyInvocation([]string{"status"}), []string{"status"}, io.Discard, io.Discard, controller.Route{})
	if want := (lifecycle.Executable{Version: "devel+" + revision + ".dirty", Commit: revision, Modified: true}); process.Executable != want {
		t.Fatalf("a build stamped with a modified source records %+v, want %+v", process.Executable, want)
	}
}

func TestRunningBuildDigestUsesTheExecutingBinary(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("running executable digest is recorded on Linux amd64")
	}
	data, err := os.ReadFile(nativeexec.SelfExecutable)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	if got, err := privilege.OperationExecutableDigest(true); err != nil || got != want {
		t.Fatalf("running executable digest = %s (%v), want %s", got, err, want)
	}
}
