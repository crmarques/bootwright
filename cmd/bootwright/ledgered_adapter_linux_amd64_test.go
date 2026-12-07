//go:build linux && amd64

package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/controller/stagelocal"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/ansiblerunner"
)

// ledgeredAct is what one adapter run does after it marks its start: wait
// until each peer of its operation has started and each block it follows has
// ended it, linger, then end with its outcome and evidence, fail, or hold
// until its run is cancelled.
type ledgeredAct struct {
	Outcome     reconciliation.Outcome
	Evidence    string
	Preparation string
	Peers       []string
	Follows     []string
	Linger      time.Duration
	Fail        bool
	Hold        bool
}

// ledgeredAdapters build /bin/sh adapters that speak the adapter protocol and
// append "start", then "end", "fail" or "lost" with their block and operation
// to one shared ledger, and "timeout" for a wait that gave up after about a
// minute. An adapter whose own scratch witness is gone at its
// end marks "lost" instead of "end". The privilege proof a sudo placement runs
// first answers root and marks nothing.
type ledgeredAdapters struct {
	ledger string
	act    func(block, operation string) ledgeredAct
}

type ledgerMark struct {
	Kind, Block, Operation string
}

const ledgeredScript = `ledger=$1 block=$2 operation=$3 mode=$4 result=$5 linger=$6 preparation=$7; shift 7
printf '{"ack":"0123456789abcdef","phase":"loaded"}\n' >&3; read -r reply <&4
if [ "$mode" = proof ]; then printf '%s\n' "$result" >&3; exit 0; fi
printf 'start %s %s\n' "$block" "$operation" >> "$ledger"
witness="$TMPDIR/ledgered-witness"; : > "$witness"
awaited=start
for peer in "$@"; do
	if [ "$peer" = -- ]; then awaited=end; continue; fi
	tries=0
	until grep -qxF "$awaited $peer $operation" "$ledger"; do
		if [ "$tries" -ge 2400 ]; then printf 'timeout %s %s\n' "$block" "$operation" >> "$ledger"; break; fi
		tries=$((tries + 1)); sleep 0.025
	done
done
sleep "$linger"
case "$mode" in
hold) read -r reply <&4; exit 1 ;;
fail) printf 'fail %s %s\n' "$block" "$operation" >> "$ledger"; exit 1 ;;
esac
if [ -n "$preparation" ]; then
	printf '%s\n' "$preparation" >&3; read -r reply <&4 || exit 3
fi
if [ -e "$witness" ]; then mark=end; else mark=lost; fi
printf '%s %s %s\n' "$mark" "$block" "$operation" >> "$ledger"
printf '%s\n' "$result" >&3`

func newLedgeredAdapters(t *testing.T, act func(block, operation string) ledgeredAct) *ledgeredAdapters {
	t.Helper()
	ledger := filepath.Join(t.TempDir(), "ledger")
	if err := os.WriteFile(ledger, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return &ledgeredAdapters{ledger: ledger, act: act}
}

func (a *ledgeredAdapters) command(block, operation string, arguments []string) *exec.Cmd {
	if len(arguments) != 0 && strings.HasSuffix(arguments[len(arguments)-1], "/machine/privilege_observe.yml") {
		return exec.Command("/bin/sh", "-c", ledgeredScript, "ledgered", a.ledger, block, operation, "proof",
			`{"evidence":{"uid":0},"outcome":"unchanged","phase":"completed"}`, "0", "")
	}
	act := a.act(block, operation)
	mode := "complete"
	switch {
	case act.Hold:
		mode = "hold"
	case act.Fail:
		mode = "fail"
	}
	evidence := act.Evidence
	if evidence == "" {
		evidence = "{}"
	}
	result := `{"evidence":` + evidence + `,"outcome":"` + string(act.Outcome) + `","phase":"completed"}`
	linger := strconv.FormatFloat(act.Linger.Seconds(), 'f', 3, 64)
	var preparation string
	if act.Preparation != "" {
		preparation = `{"ack":"fedcba9876543210","phase":"prepared","preparation":` + act.Preparation + `}`
	}
	script := append([]string{"-c", ledgeredScript, "ledgered", a.ledger, block, operation, mode, result, linger, preparation}, act.Peers...)
	return exec.Command("/bin/sh", append(append(script, "--"), act.Follows...)...)
}

func (a *ledgeredAdapters) marks(t *testing.T) []ledgerMark {
	t.Helper()
	file, err := os.Open(a.ledger)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var marks []ledgerMark
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 {
			t.Fatalf("the ledger holds a malformed mark %q", scanner.Text())
		}
		marks = append(marks, ledgerMark{Kind: fields[0], Block: fields[1], Operation: fields[2]})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return marks
}

// position is the index of the first mark of kind for block and operation, or
// -1 when the ledger holds none.
func position(marks []ledgerMark, kind, block, operation string) int {
	return slices.Index(marks, ledgerMark{Kind: kind, Block: block, Operation: operation})
}

func TestLedgeredAdaptersMarkTheirBlocksThroughTheIsolatedRunner(t *testing.T) {
	t.Parallel()
	adapters := newLedgeredAdapters(t, func(block, operation string) ledgeredAct {
		switch block {
		case "first":
			return ledgeredAct{Outcome: reconciliation.OutcomeChanged, Evidence: `{"absent":false}`, Peers: []string{"second"}}
		case "second":
			return ledgeredAct{Outcome: reconciliation.OutcomeChanged, Evidence: `{"absent":false}`, Peers: []string{"first"}}
		case "failing":
			return ledgeredAct{Fail: true}
		}
		return ledgeredAct{Hold: true}
	})
	stager := stagelocal.NewAutomationStager(filepath.Join(t.TempDir(), "staging"))
	scratch := t.TempDir()
	if err := os.Chmod(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	runner := ansiblerunner.Isolated(map[string]string{"artifact-server-nginx-v1/apply": "apply.yml"}, t.TempDir(), scratch, stager, adapters.command)
	bounded, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	invocation, release := runner.BeginInvocation(bounded)
	defer release()
	run := func(ctx context.Context, block string) error {
		request := composedRequest(t, nil)
		request.Block = block
		result, err := runner.Run(ctx, request)
		if err == nil && (result.Outcome != reconciliation.OutcomeChanged || string(result.Evidence) != `{"absent":false}`) {
			t.Errorf("block %s completed with %s and evidence %s", block, result.Outcome, result.Evidence)
		}
		return err
	}
	var group sync.WaitGroup
	errs := make([]error, 2)
	for index, block := range []string{"first", "second"} {
		group.Go(func() { errs[index] = run(invocation, block) })
	}
	group.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal("peer runs failed:", errs)
	}
	if err := run(invocation, "failing"); len(diagnostics.Of(err)) == 0 {
		t.Fatalf("a failing adapter's run reported %v", err)
	}
	ctx, cancel := context.WithTimeout(invocation, 3*time.Second)
	defer cancel()
	if err := run(ctx, "held"); err == nil {
		t.Fatal("a held adapter's cancelled run reported success")
	}
	marks := adapters.marks(t)
	for _, block := range []string{"first", "second"} {
		for _, peer := range []string{"first", "second"} {
			if start, end := position(marks, "start", block, "apply"), position(marks, "end", peer, "apply"); start < 0 || end < 0 || start > end {
				t.Fatalf("peer runs did not overlap: %v", marks)
			}
		}
	}
	if position(marks, "fail", "failing", "apply") < 0 || position(marks, "end", "failing", "apply") >= 0 {
		t.Fatalf("the failing adapter's marks are wrong: %v", marks)
	}
	if position(marks, "start", "held", "apply") < 0 || position(marks, "end", "held", "apply") >= 0 {
		t.Fatalf("the held adapter's marks are wrong: %v", marks)
	}
	if slices.ContainsFunc(marks, func(mark ledgerMark) bool { return mark.Kind == "lost" || mark.Kind == "timeout" }) {
		t.Fatalf("an adapter lost its scratch or gave up waiting while it ran: %v", marks)
	}
}
