package operationstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLogOpensBeforeItsEffectAndReportsFailure(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := OperationLogPath("op-" + strings.Repeat("ab", 16))
	log, err := store.OpenLog(ctx, target)
	if err != nil || log.Path() != target {
		t.Fatalf("open = %v (%v)", log, err)
	}
	if len(area.logs.files[target]) == 0 {
		t.Fatal("opening the log wrote no durable record")
	}
	area.logs.fail["append "+target] = errors.New("no space")
	if err := log.Append(ctx, LogRecord{Event: "started"}); err == nil {
		t.Fatal("a failed log append reported success")
	}
	delete(area.logs.fail, "append "+target)
	area.logs.fail["ensure "+strings.TrimSuffix(target, "/operation.jsonl")] = errors.New("denied")
	if _, err := store.OpenLog(ctx, target); err == nil {
		t.Fatal("a log opened without its directory")
	}
}

// A failed write leaves a gap, so nothing is appended past it once the cause
// clears, not even the truncation marker closing would otherwise add. A record
// that could not be stamped is as lost as one the area refused.
func TestAFailedLogWriteIsSticky(t *testing.T) {
	for name, fail := range map[string]func(log *Log, area *memoryArea) (heal func()){
		"the area refuses it": func(log *Log, area *memoryArea) func() {
			area.logs.fail["append "+log.Path()] = errors.New("no space")
			return func() { delete(area.logs.fail, "append "+log.Path()) }
		},
		"it cannot be stamped": func(log *Log, _ *memoryArea) func() {
			stamp := log.stamp
			log.stamp = func() (string, error) { return "", errors.New("no clock") }
			return func() { log.stamp = stamp }
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, area := newStore(t)
			target := OperationLogPath("op-" + strings.Repeat("ab", 16))
			log, err := store.OpenLog(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			log.dropped = 1
			heal := fail(log, area)
			if err := log.Append(ctx, LogRecord{Event: "lost"}); err == nil || !log.Failed() {
				t.Fatalf("a failed write = %v, failed %t", err, log.Failed())
			}
			heal()
			written := string(area.logs.files[target])
			if err := log.Append(ctx, LogRecord{Event: "after"}); err == nil {
				t.Fatal("a log accepted a record after a failed write")
			}
			if err := log.Close(ctx); err != nil {
				t.Fatal(err)
			}
			if string(area.logs.files[target]) != written {
				t.Fatalf("a failed log was written past its gap: %s", area.logs.files[target])
			}
		})
	}
}

func TestLogRecordsAreBoundedAndSanitized(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := OperationLogPath("op-" + strings.Repeat("ab", 16))
	log, err := store.OpenLog(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Append(ctx, LogRecord{Event: "step\x1b[31m", Detail: "a\nb\x00c"}); err != nil {
		t.Fatal(err)
	}
	written := string(area.logs.files[target])
	for _, forbidden := range []string{"\x1b", "\x00", `a\nb`} {
		if strings.Contains(written, forbidden) {
			t.Fatalf("the log retained %q", forbidden)
		}
	}
	if !strings.Contains(written, `"event":"step[31m"`) || !strings.Contains(written, `"detail":"abc"`) {
		t.Fatalf("sanitized record = %s", written)
	}
	if err := log.Append(ctx, LogRecord{Event: ""}); err == nil {
		t.Fatal("a log record without an event was accepted")
	}
	if err := log.Append(ctx, LogRecord{Event: strings.Repeat("x", maxLogDetail+64)}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(area.logs.files[target]), strings.Repeat("x", maxLogDetail+1)) {
		t.Fatal("an oversized field was not truncated")
	}
}

func TestATruncatedLogIsMarkedWhenCutNotAtClose(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := OperationLogPath("op-" + strings.Repeat("ab", 16))
	log, err := store.OpenLog(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	log.written = MaxLogBytes - 2*truncationMarkerBytes
	if err := log.Append(ctx, LogRecord{Event: "dropped"}); err != nil {
		t.Fatal(err)
	}
	first := `{"truncated":true,"dropped":1}` + "\n"
	if !strings.HasSuffix(string(area.logs.files[target]), first) {
		t.Fatalf("the live log has no first-drop marker: %s", area.logs.files[target])
	}
	for range 3 {
		if err := log.Append(ctx, LogRecord{Event: "dropped"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(ctx); err != nil {
		t.Fatal(err)
	}
	final := `{"truncated":true,"dropped":3}` + "\n"
	if !strings.HasSuffix(string(area.logs.files[target]), first+final) {
		t.Fatalf("the closed log did not count all four drops: %s", area.logs.files[target])
	}
	if err := log.Append(ctx, LogRecord{Event: "after close"}); err == nil {
		t.Fatal("a closed log accepted a record")
	}
}

func TestAttemptLogPathsAreNumbered(t *testing.T) {
	id := "op-" + strings.Repeat("ab", 16)
	attempt, err := AttemptLogPath(id, "alpha", 2, 0)
	if err != nil || attempt != id+"/blocks/alpha/attempt-000002.jsonl" {
		t.Fatalf("attempt log = %q (%v)", attempt, err)
	}
	resolution, err := AttemptLogPath(id, "alpha", 2, 5)
	if err != nil || resolution != id+"/blocks/alpha/attempt-000002-resolution-000005.jsonl" {
		t.Fatalf("resolution log = %q (%v)", resolution, err)
	}
	if _, err := AttemptLogPath(id, "alpha", 0, 0); err == nil {
		t.Fatal("an out-of-range attempt produced a log path")
	}
}

// A structured result names each log relative to the log root, so the area's
// own place under it leads every path, and an area that cannot say where it is
// names none rather than a path that reads as relative to the state root.
func TestLogPathsFollowFrozenPlanOrder(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	const reference = "contexts/lab/operations"
	area.logs.reference = reference
	plan := testPlan(t, "bravo", "alpha")
	id := "op-" + strings.Repeat("ab", 16)
	if _, err := store.OpenLog(ctx, OperationLogPath(id)); err != nil {
		t.Fatal(err)
	}
	for _, block := range []string{"alpha", "bravo"} {
		for _, attempt := range []int{1, 2} {
			target, err := AttemptLogPath(id, block, attempt, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.OpenLog(ctx, target); err != nil {
				t.Fatal(err)
			}
		}
	}
	paths, err := store.LogPaths(ctx, id, plan)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		reference + "/" + OperationLogPath(id),
		reference + "/" + id + "/blocks/alpha/attempt-000001.jsonl",
		reference + "/" + id + "/blocks/alpha/attempt-000002.jsonl",
		reference + "/" + id + "/blocks/bravo/attempt-000001.jsonl",
		reference + "/" + id + "/blocks/bravo/attempt-000002.jsonl",
	}
	if len(paths) != len(want) {
		t.Fatalf("log paths = %v", paths)
	}
	for index := range want {
		if paths[index] != want[index] {
			t.Fatalf("log paths = %v, want %v", paths, want)
		}
	}
	area.logs.reference = ""
	if paths, err := store.LogPaths(ctx, id, plan); err != nil || len(paths) != 0 {
		t.Fatalf("an area with no place under the state root named %v (%v)", paths, err)
	}
}

// Listing the logs tests that the operation log exists from its directory's
// entries rather than by reading up to its whole bound and discarding it.
func TestLogPathsReadNoLog(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	area.logs.reference = "contexts/lab/operations"
	plan := testPlan(t, "alpha")
	id := "op-" + strings.Repeat("ab", 16)
	log, err := store.OpenLog(ctx, OperationLogPath(id))
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Append(ctx, LogRecord{Event: "group", Detail: strings.Repeat("x", maxLogDetail)}); err != nil {
		t.Fatal(err)
	}
	reads := area.logs.reads
	paths, err := store.LogPaths(ctx, id, plan)
	if err != nil || len(paths) != 1 || paths[0] != "contexts/lab/operations/"+OperationLogPath(id) {
		t.Fatalf("log paths = %v (%v), want the operation log", paths, err)
	}
	if read := area.logs.reads - reads; read != 0 {
		t.Fatalf("listing the logs read %d logs, want none", read)
	}
}

func TestAdapterOutputIsRetainedBesideItsAttemptLog(t *testing.T) {
	id := "op-" + strings.Repeat("ab", 16)
	attempt, err := AttemptLogPath(id, "alpha", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	target, err := AdapterOutputPath(attempt)
	if err != nil || target != id+"/blocks/alpha/attempt-000001.output" {
		t.Fatalf("adapter output path = %q (%v)", target, err)
	}
	if _, err := AdapterOutputPath(id + "/blocks/alpha/attempt-000001"); err == nil {
		t.Fatal("a path that is not an attempt log produced an output path")
	}
}

// A run's output reaches disk while it runs, so a wedged adapter is readable
// before it ends, and stops at the bound without failing the run it records.
func TestAdapterOutputStreamsWhileItRunsAndBoundsWhatItKeeps(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	if n, err := output.Write([]byte(strings.Repeat("x", (8 << 10)))); n != (8<<10) || err != nil {
		t.Fatalf("write = %d (%v)", n, err)
	}
	if len(area.logs.files[target]) != (8 << 10) {
		t.Fatalf("a full buffer was not published: %d bytes", len(area.logs.files[target]))
	}
	if n, err := output.Write([]byte("tail")); n != 4 || err != nil {
		t.Fatalf("write = %d (%v)", n, err)
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if bytes, truncated := output.Retained(); bytes != (8<<10)+4 || truncated {
		t.Fatalf("retained = %d bytes, truncated %v", bytes, truncated)
	}
	if !strings.HasSuffix(string(area.logs.files[target]), "tail") {
		t.Fatal("closing the output dropped its tail")
	}
}

// The bound is this store's own truncation, and neither it nor a failed write
// ever reports an error to the adapter it is recording.
func TestAdapterOutputTruncatesAndNeverFailsItsRun(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	area.logs.fail["append "+target] = errors.New("no space")
	if n, err := output.Write([]byte(strings.Repeat("x", (8 << 10)))); n != (8<<10) || err != nil {
		t.Fatalf("a failed retention reported a short write: %d (%v)", n, err)
	}
	delete(area.logs.fail, "append "+target)
	if n, err := output.Write([]byte(strings.Repeat("y", MaxAdapterOutputBytes))); n != MaxAdapterOutputBytes || err != nil {
		t.Fatalf("write past the bound = %d (%v)", n, err)
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
	bytes, truncated := output.Retained()
	if bytes != MaxAdapterOutputBytes || !truncated {
		t.Fatalf("retained = %d bytes, truncated %v", bytes, truncated)
	}
	if len(area.logs.files[target]) != MaxAdapterOutputBytes {
		t.Fatalf("published %d bytes, want the bound", len(area.logs.files[target]))
	}
	if n, err := output.Write([]byte("after close")); n != 11 || err != nil {
		t.Fatalf("a closed output reported a short write: %d (%v)", n, err)
	}
}

// An attempt's retained output never takes the context's log area past
// MaxContextLogBytes: it keeps what fits beneath the bound and reports itself
// cut short, and the outputs of one store share what is left, so a later
// attempt keeps nothing. The JSONL logs are never cut by that bound, and a
// bounded run's output keeps only its own bound.
func TestAttemptOutputIsCutAtTheContextLogBound(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	const room = 10
	area.logs.files["filled/output"] = make([]byte, MaxContextLogBytes-room)
	id := "op-" + strings.Repeat("ab", 16)
	first, second := id+"/blocks/one/attempt-000001.output", id+"/blocks/two/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, first)
	for _, line := range []string{"TASK [serve one]\n", "ok: [controller]\n"} {
		if n, err := output.Write([]byte(line)); n != len(line) || err != nil {
			t.Fatalf("an output at the line reported a short write: %d (%v)", n, err)
		}
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, truncated := output.Retained(); kept != room || !truncated || string(area.logs.files[first]) != "TASK [serv" {
		t.Fatalf("the output kept %d bytes %q, truncated %t, want the %d beneath the line", kept, area.logs.files[first], truncated, room)
	}
	later := store.OpenAdapterOutput(ctx, second)
	if _, err := later.Write([]byte("TASK [serve two]\n")); err != nil {
		t.Fatal(err)
	}
	if err := later.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, truncated := later.Retained(); kept != 0 || !truncated {
		t.Fatalf("a later attempt kept %d bytes, truncated %t, want nothing past the line", kept, truncated)
	}
	if _, found := area.logs.files[second]; found {
		t.Fatalf("a later attempt published %q past the line", area.logs.files[second])
	}
	log, err := store.OpenLog(ctx, OperationLogPath(id))
	if err != nil || log.Append(ctx, LogRecord{Event: "group", Detail: "beyond the bound"}) != nil {
		t.Fatalf("a JSONL log at the bound refused: %v", err)
	}
	if !strings.Contains(string(area.logs.files[OperationLogPath(id)]), "beyond the bound") {
		t.Fatal("the context log bound cut a JSONL log")
	}
	runs := emptyArea()
	run := "run-000001.output"
	bounded := OpenRunOutput(ctx, runs, run)
	if _, err := bounded.Write([]byte("TASK [read the power state]\n")); err != nil {
		t.Fatal(err)
	}
	if err := bounded.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, truncated := bounded.Retained(); kept != 28 || truncated || string(runs.files[run]) != "TASK [read the power state]\n" {
		t.Fatalf("a bounded run kept %d bytes %q, truncated %t, want all it printed", kept, runs.files[run], truncated)
	}
}

// Output has to reach disk while the run is still going, or the file an
// operator was told to follow stays empty until the work is already over. The
// first byte still pending starts the delay that publishes it, so the final
// line reaches disk even when the adapter wedges without another write.
func TestAdapterOutputPublishesItsFinalLineWithoutWaitingForAnother(t *testing.T) {
	ctx := context.Background()
	area := newArea()
	store := New(area, area.logs, time.Now)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	output.delay = time.Millisecond
	for _, line := range []string{"TASK [boot the machine]\n", "ok: [rhel-01]\n"} {
		if _, err := output.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for published(area.logs, target) != "TASK [boot the machine]\nok: [rhel-01]\n" {
		if time.Now().After(deadline) {
			t.Fatalf("the final line is buffered until another write: %q", published(area.logs, target))
		}
		time.Sleep(time.Millisecond)
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// An adapter prints roughly a line per pipe read, and each publication is an
// fsync of the log area, so the lines a delay collects publish as one append,
// and the attempt's end publishes what is still pending before it records the
// file.
func TestAdapterOutputPublishesTheWritesOfOneDelayAsOneAppend(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	output.delay = time.Hour
	for range 50 {
		if _, err := output.Write([]byte("ok: [rhel-01]\n")); err != nil {
			t.Fatal(err)
		}
	}
	if appends := area.logs.appends; appends != 0 {
		t.Fatalf("50 lines within one delay published %d appends, want none before it ends", appends)
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if appends, kept := area.logs.appends, published(area.logs, target); appends != 1 || kept != strings.Repeat("ok: [rhel-01]\n", 50) {
		t.Fatalf("closing published %d appends holding %q, want one holding every line", appends, kept)
	}
}

// An interrupted run closes its output with the run's own canceled context;
// what the adapter printed before the interrupt still reaches disk, because
// the output publishes beyond that cancellation.
func TestAdapterOutputClosedUnderACanceledContextKeepsEveryByte(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store, area := newStore(t)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	output.delay = time.Hour
	for range 3 {
		if _, err := output.Write([]byte("ok: [rhel-01]\n")); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err := output.Close(ctx); err != nil {
		t.Fatalf("closing under a canceled context = %v", err)
	}
	if kept := published(area.logs, target); kept != strings.Repeat("ok: [rhel-01]\n", 3) {
		t.Fatalf("an output closed under a canceled context kept %q", kept)
	}
}

// A publication that fails leaves its bytes pending and the delay running
// again, so a full buffer whose write failed still reaches disk once the area
// accepts it, with no further write from the adapter.
func TestAdapterOutputRetriesAFailedPublicationAfterItsDelay(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := "op-" + strings.Repeat("ab", 16) + "/blocks/one/attempt-000001.output"
	output := store.OpenAdapterOutput(ctx, target)
	output.delay = time.Millisecond
	area.logs.mutex.Lock()
	area.logs.fail["append "+target] = errors.New("no space")
	area.logs.mutex.Unlock()
	full := strings.Repeat("x", adapterOutputBatch)
	if _, err := output.Write([]byte(full)); err != nil {
		t.Fatal(err)
	}
	area.logs.mutex.Lock()
	delete(area.logs.fail, "append "+target)
	area.logs.mutex.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for published(area.logs, target) != full {
		if time.Now().After(deadline) {
			t.Fatalf("a failed publication was never retried: %d bytes on disk", len(published(area.logs, target)))
		}
		time.Sleep(time.Millisecond)
	}
	if err := output.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func published(area *memoryArea, target string) string {
	area.mutex.Lock()
	defer area.mutex.Unlock()
	return string(area.files[target])
}

// An attempt's or resolution's log keeps, with its truncation marker, at most
// the bytes its admission counted, so what it writes after its attempt starts
// never takes the area past what AdmitAttempt kept free for it; the
// operation's own log keeps its larger bound the same way, marker included.
func TestEachLogKeepsItsMarkerWithinItsBound(t *testing.T) {
	ctx := context.Background()
	id := "op-" + strings.Repeat("ab", 16)
	attempt, err := AttemptLogPath(id, "alpha", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	resolution, err := AttemptLogPath(id, "alpha", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	detail := strings.Repeat("x", maxLogDetail)
	for target, bound := range map[string]int{attempt: AttemptLogBytes, resolution: AttemptLogBytes, OperationLogPath(id): MaxLogBytes} {
		store, area := newStore(t)
		log, err := store.OpenLog(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		for log.dropped == 0 {
			if err := log.Append(ctx, LogRecord{Event: "custody-failed", Block: detail, Group: detail, Detail: detail}); err != nil {
				t.Fatal(err)
			}
		}
		if err := log.Close(ctx); err != nil {
			t.Fatal(err)
		}
		written := area.logs.files[target]
		filled, filledArea := newStore(t)
		last, err := filled.OpenLog(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		opening := len(filledArea.files[target])
		last.written = bound - opening
		if err := last.Append(ctx, LogRecord{Event: "opened"}); err != nil || last.dropped != 1 {
			t.Fatalf("%s kept a record that leaves no room for its marker: dropped %d (%v)", target, last.dropped, err)
		}
		if len(written) > bound || len(written) < bound-4*maxLogDetail-truncationMarkerBytes {
			t.Fatalf("%s holds %d bytes with its marker, want at most and close to %d", target, len(written), bound)
		}
		if !strings.HasSuffix(string(written), `{"truncated":true,"dropped":1}`+"\n") {
			t.Fatalf("%s ends without its truncation marker", target)
		}
	}
}

// A log another invocation already wrote is reopened at its size, so the
// bound holds across invocations: the operation log of an operation continued
// many times never grows past it, its marker included.
func TestAReopenedLogKeepsItsBoundAcrossInvocations(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	target := OperationLogPath("op-" + strings.Repeat("ab", 16))
	area.logs.files[target] = []byte(strings.Repeat("x", MaxLogBytes-100) + "\n")
	log, err := store.OpenLog(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := log.Append(ctx, LogRecord{Event: "rebound", Detail: strings.Repeat("y", maxLogDetail)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if written := area.logs.files[target]; len(written) > MaxLogBytes || !strings.HasSuffix(string(written), `{"truncated":true,"dropped":1}`+"\n"+`{"truncated":true,"dropped":3}`+"\n") {
		t.Fatalf("the reopened log holds %d bytes ending %q, want at most %d with its marker", len(written), written[max(len(written)-40, 0):], MaxLogBytes)
	}
}

// Progress records stop short of an attempt log's bound, so the records that
// end the attempt, its outcome among them, still land after any amount of
// progress.
func TestTheRecordsThatEndAnAttemptLogOutliveItsProgress(t *testing.T) {
	for _, progress := range []string{"group", "tool-log", "tool-progress"} {
		t.Run(progress, func(t *testing.T) {
			ctx := context.Background()
			store, area := newStore(t)
			target, err := AttemptLogPath("op-"+strings.Repeat("ab", 16), "alpha", 1, 0)
			if err != nil {
				t.Fatal(err)
			}
			log, err := store.OpenLog(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			detail := strings.Repeat("x", maxLogDetail)
			for log.dropped == 0 {
				if err := log.Append(ctx, LogRecord{Event: progress, Group: detail, Detail: detail}); err != nil {
					t.Fatal(err)
				}
			}
			for _, event := range []string{"adapter-output", "custody-failed", "outcome"} {
				if err := log.Append(ctx, LogRecord{Event: event, Block: "alpha", Detail: detail}); err != nil {
					t.Fatal(err)
				}
			}
			if err := log.Close(ctx); err != nil {
				t.Fatal(err)
			}
			written := string(area.logs.files[target])
			if len(written) > AttemptLogBytes || !strings.Contains(written, `"event":"outcome"`) || !strings.Contains(written, `"event":"custody-failed"`) {
				t.Fatalf("the attempt log holds %d bytes, its outcome %t, want at most %d with the records that end it", len(written), strings.Contains(written, `"event":"outcome"`), AttemptLogBytes)
			}
		})
	}
}

// retainingArea records what a registration asks its log area to retain and
// name current.
type retainingArea struct {
	*memoryArea
	kept     [][]string
	current  []string
	released [][]string
}

func (a *retainingArea) Release(_ context.Context, ids []string) {
	a.released = append(a.released, ids)
}

func (a *retainingArea) Retain(_ context.Context, keep []string) { a.kept = append(a.kept, keep) }

func (a *retainingArea) MarkCurrent(_ context.Context, id string) {
	a.current = append(a.current, id)
}

// A registration asks a log area that retains to keep the logs of the
// operation the index named and of the one registering, and to name the new
// one current, only once the index names it; an area that does not retain
// is left as it is.
func TestRegistrationRetainsTheLogsOfTheCurrentOperations(t *testing.T) {
	ctx := context.Background()
	area := newArea()
	logs := &retainingArea{memoryArea: area.logs}
	store := New(area, logs, fixedClock())
	plan := testPlan(t, "alpha")
	first := testOperation(t, plan)
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	area.fail["replace "+indexPath] = errors.New("interrupted")
	if err := registerFixture(store, ctx, first, plan); err == nil || len(logs.kept) != 0 || len(logs.current) != 0 {
		t.Fatalf("an interrupted registration = %v, retained %v and marked %v", err, logs.kept, logs.current)
	}
	delete(area.fail, "replace "+indexPath)
	store = New(area, logs, fixedClock())
	if _, err := store.Index(ctx); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = "op-" + strings.Repeat("cd", 16)
	if err := registerFixture(store, ctx, second, plan); err != nil {
		t.Fatal(err)
	}
	third := first
	third.ID = "op-" + strings.Repeat("ef", 16)
	if err := registerFixture(store, ctx, third, plan); err != nil {
		t.Fatal(err)
	}
	if len(logs.kept) != 2 || !slices.Equal(logs.kept[0], []string{second.ID}) || !slices.Equal(logs.kept[1], []string{second.ID, third.ID}) ||
		!slices.Equal(logs.current, []string{second.ID, third.ID}) {
		t.Fatalf("registrations retained %v and marked %v", logs.kept, logs.current)
	}
}

func TestLatestOutputPicksTheHighestAttemptThenResolution(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	id := "op-" + strings.Repeat("ab", 16)
	for name, data := range map[string]string{
		"attempt-000001.output": "1", "attempt-000002.output": "22", "attempt-000002-resolution-000001.output": "333",
		"attempt-000002.jsonl": "{}\n", "attempt-02.output": "x", "notes.output": "x",
	} {
		area.logs.files[id+"/blocks/dns/"+name] = []byte(data)
	}
	newest, found, err := store.LatestOutput(ctx, id, "dns", 0)
	if err != nil || !found || newest != (OutputFile{Path: id + "/blocks/dns/attempt-000002-resolution-000001.output", Attempt: 2, Resolution: 1, Size: 3}) {
		t.Fatalf("newest = %+v %t %v", newest, found, err)
	}
	first, found, err := store.LatestOutput(ctx, id, "dns", 1)
	if err != nil || !found || first.Path != id+"/blocks/dns/attempt-000001.output" || first.Resolution != 0 {
		t.Fatalf("attempt 1 = %+v %t %v", first, found, err)
	}
	if _, found, err := store.LatestOutput(ctx, id, "dns", 3); found || err != nil {
		t.Fatalf("attempt 3 = %t %v, want none", found, err)
	}
	if _, found, err := store.LatestOutput(ctx, id, "web", 0); found || err != nil {
		t.Fatalf("a block with no directory = %t %v, want none", found, err)
	}
}

func TestDecodeLogLineAcceptsOnlyARecordOrTheTruncationMarker(t *testing.T) {
	record, valid := DecodeLogLine([]byte(`{"time":"2026-11-08T09:00:00Z","event":"group","group":"install","detail":"ok"}`))
	if !valid || record != (LogLine{Record: LogRecord{Time: "2026-11-08T09:00:00Z", Event: "group", Group: "install", Detail: "ok"}}) {
		t.Fatalf("record = %+v %t", record, valid)
	}
	if marker, valid := DecodeLogLine([]byte(`{"truncated":true,"dropped":4}`)); !valid || marker != (LogLine{Truncated: true, Dropped: 4}) {
		t.Fatalf("marker = %+v %t", marker, valid)
	}
	for _, line := range []string{
		``, `not json`, `{"time":"2026-11-08T09:00:00Z"}`, `{"time":"2026-11-08 09:00:00","event":"opened"}`,
		`{"time":"2026-11-08T09:00:00Z","event":"opened","extra":true}`, `{"time":"2026-11-08T09:00:00Z","event":"opened"} {}`,
		`{"time":"2026-11-08T09:00:00Z","event":"opened","detail":"\u001b[2J"}`, `{"truncated":false,"dropped":4}`, `{"truncated":true,"dropped":0}`,
	} {
		if decoded, valid := DecodeLogLine([]byte(line)); valid {
			t.Errorf("%q decoded as %+v", line, decoded)
		}
	}
	for name, want := range map[string]AttemptFile{
		"attempt-000003.jsonl": {Attempt: 3}, "attempt-000003-resolution-000002.output": {Attempt: 3, Resolution: 2, Output: true},
	} {
		if got, valid := ParseAttemptFile(name); !valid || got != want {
			t.Errorf("%s = %+v %t", name, got, valid)
		}
	}
	for _, name := range []string{"attempt-3.jsonl", "attempt-000003.json", "attempt-000000.output", "attempt-000003-resolution-.output"} {
		if got, valid := ParseAttemptFile(name); valid {
			t.Errorf("%s parsed as %+v", name, got)
		}
	}
}

func TestLogLinesCarryMillisecondsAndOldLinesStillDecode(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, area := newStore(t)
	stamp := time.Date(2026, time.November, 8, 9, 0, 0, 123456789, time.UTC)
	store.clock = func() time.Time { return stamp }
	target := OperationLogPath("op-" + strings.Repeat("ab", 16))
	log, err := store.OpenLog(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close(ctx)
	line, valid := DecodeLogLine(area.logs.files[target])
	if !valid || line.Record.Time != "2026-11-08T09:00:00.123Z" {
		t.Fatalf("log time = %q (%t)", line.Record.Time, valid)
	}
	for _, example := range []struct {
		stamp string
		valid bool
	}{
		{"2026-11-08T09:00:00Z", true},
		{"2026-11-08T09:00:00.5Z", true},
		{"2026-11-08T09:00:00.1230Z", false},
		{"2026-11-08T09:00:00+01:00", false},
		{"2026-11-08T09:00:00z", false},
	} {
		_, valid := DecodeLogLine([]byte(`{"time":"` + example.stamp + `","event":"opened"}`))
		if valid != example.valid {
			t.Errorf("%q valid = %t, want %t", example.stamp, valid, example.valid)
		}
	}
	if time, err := store.now(); err != nil || time != "2026-11-08T09:00:00Z" {
		t.Fatalf("operation record time = %q (%v)", time, err)
	}
}

func TestOutputReferencesNeverMixOwnershipAreas(t *testing.T) {
	operation := "op-" + strings.Repeat("ab", 16)
	install := "install-" + strings.Repeat("ab", 16)
	for _, tc := range []struct {
		ref  OutputRef
		want string
	}{
		{OutputRef{Kind: OutputAttempt, Operation: operation, Block: "alpha", Attempt: 2, Resolution: 5}, operation + "/blocks/alpha/attempt-000002-resolution-000005.output"},
		{OutputRef{Kind: OutputRun, Run: "run-000002"}, "run-000002.output"},
		{OutputRef{Kind: OutputInstall, Install: "install-000002"}, "install-000002.output"},
		{OutputRef{Kind: OutputInstall, Install: install}, install + ".output"},
		{OutputRef{Kind: OutputAttempt, Operation: operation, Block: "alpha", Attempt: 0}, ""},
		{OutputRef{Kind: OutputAttempt, Operation: operation, Block: "../alpha", Attempt: 2}, ""},
		{OutputRef{Kind: OutputRun, Run: "run-000002", Operation: operation}, ""},
		{OutputRef{Kind: OutputRun, Run: "run-000002", Install: install}, ""},
		{OutputRef{Kind: OutputInstall, Install: "install-../other"}, ""},
	} {
		got, err := tc.ref.Path()
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("path of %+v = %q (%v), want %q", tc.ref, got, err, tc.want)
		}
	}
}
