//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func TestTheContextJournalIsSeparateFromOperationRecords(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	admission := operationstore.JournalAdmission{
		Verb: "apply", Actor: operationstore.JournalActor{UID: 1234, Login: "operator"},
		Confirmation: "interactive",
	}
	writer := operationstore.Executable{Version: "devel", SHA256: strings.Repeat("a", 64)}
	entropy := func(p []byte) (int, error) { return len(p), nil }
	var expired operationstore.Area
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		if err := tx.(*leasedLifecycle).WriteContextJournal(ctx, func(area operationstore.Area) error {
			expired = area
			journal := operationstore.NewJournal(area, clock).Writing(writer, entropy)
			sequence, err := journal.Admit(ctx, admission)
			if err != nil {
				return err
			}
			return journal.Finish(ctx, sequence, operationstore.InvocationSucceeded)
		}); err != nil {
			return err
		}
		if _, err := expired.Entries(ctx, ""); err == nil {
			t.Fatal("the journal escaped its lock while the context was held")
		}
		entries, size, err := tx.Operations().Usage(ctx)
		if err != nil || entries != 0 || size != 0 {
			t.Fatalf("operation records charge %d entries and %d bytes for the journal: %v", entries, size, err)
		}
		if want := filepath.Join("state", "journal"); !strings.HasSuffix(expired.Reference(), want) {
			t.Fatalf("journal path = %q, want below %q", expired.Reference(), want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := expired.Entries(ctx, ""); err == nil {
		t.Fatal("the journal escaped its held context view")
	}
	unpublished := filepath.Join(expired.Location(), "pending-"+strings.Repeat("a", 32)+".json")
	if err := os.WriteFile(unpublished, []byte("interrupted publication"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.ReadLifecycle(ctx, record.Name, func(view lifecycle.View) error {
		v := view.(*lifecycleView)
		if err := v.WriteContextJournal(ctx, func(operationstore.Area) error { return nil }); err == nil {
			t.Fatal("a snapshot without a context lease wrote the journal")
		}
		return v.ReadContextJournal(ctx, func(area operationstore.Area) error {
			journal := operationstore.NewJournal(area, clock).Writing(writer, entropy)
			_, receipts, err := journal.Receipts(ctx)
			if err != nil || len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationSucceeded {
				t.Fatalf("journal receipts = %+v (%v)", receipts, err)
			}
			if _, err := journal.Admit(ctx, admission); err == nil {
				t.Fatal("the shared view wrote to the journal")
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReadHistory(ctx, record.Name, "", func(_ lifecycle.ContextIdentity, _ contexts.SelectionHistory, _ operationstore.Area, journal lifecycle.JournalRead) error {
		return journal(ctx, func(area operationstore.Area) error {
			_, receipts, err := operationstore.NewJournal(area, nil).Receipts(ctx)
			if err != nil || len(receipts) != 1 || receipts[0].Build != writer {
				t.Fatalf("history read the journal as %+v (%v)", receipts, err)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unpublished); err != nil {
		t.Fatalf("shared history collected a stage: %v", err)
	}
	if err := store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error {
		return tx.(*leasedLifecycle).WriteContextJournal(ctx, func(operationstore.Area) error { return nil })
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unpublished); !os.IsNotExist(err) {
		t.Fatalf("next journal writer did not collect a proved abandoned stage: %v", err)
	}
	if err := deleteContext(t, store, record); err != nil {
		t.Fatalf("context deletion refused its own journal: %v", err)
	}
}

// A closing event lands while another command holds the context lease
// exclusively, and never on a context that was replaced since.
func TestAJournalClosesBesideAnExclusiveLeaseHolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	writer := operationstore.Executable{Version: "devel", SHA256: strings.Repeat("a", 64)}
	entropy := func(p []byte) (int, error) { return len(p), nil }
	var identity lifecycle.ContextIdentity
	var ticket operationstore.JournalTicket
	if err := store.ReadLifecycleUnderLease(ctx, record.Name, func(view lifecycle.View) error {
		identity = view.Identity()
		return view.(*lifecycleView).WriteContextJournal(ctx, func(area operationstore.Area) error {
			var err error
			ticket, err = operationstore.NewJournal(area, clock).Writing(writer, entropy).Admit(ctx, operationstore.JournalAdmission{
				Verb: "power-off", Actor: operationstore.JournalActor{UID: 1234, Login: "operator"}, Confirmation: "unattended",
			})
			return err
		})
	}); err != nil {
		t.Fatal(err)
	}
	holder, err := os.Open(filepath.Join(store.options.Root, "contexts", record.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	finish := func(area operationstore.Area) error {
		return operationstore.NewJournal(area, clock).Writing(writer, entropy).Finish(ctx, ticket, operationstore.InvocationSucceeded)
	}
	replaced := identity
	replaced.Incarnation = "another"
	if err := store.CloseContextJournal(ctx, replaced, finish); err == nil {
		t.Fatal("a replaced context received the closing event")
	}
	if err := store.CloseContextJournal(ctx, identity, finish); err != nil {
		t.Fatalf("the closing event was refused beside an exclusive lease holder: %v", err)
	}
	if err := store.ReadHistory(ctx, record.Name, "", func(_ lifecycle.ContextIdentity, _ contexts.SelectionHistory, _ operationstore.Area, journal lifecycle.JournalRead) error {
		return journal(ctx, func(area operationstore.Area) error {
			_, receipts, err := operationstore.NewJournal(area, nil).Receipts(ctx)
			if err != nil || len(receipts) != 1 || receipts[0].Outcome != operationstore.InvocationSucceeded {
				t.Fatalf("closed journal = %+v (%v)", receipts, err)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSharedContextLeasesSerializeOnlyTheJournalCallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- store.ReadLifecycleUnderLease(ctx, record.Name, func(view lifecycle.View) error {
			return view.(*lifecycleView).WriteContextJournal(ctx, func(operationstore.Area) error {
				close(entered)
				<-release
				return nil
			})
		})
	}()
	select {
	case <-entered:
	case err := <-first:
		t.Fatalf("first shared context lease failed: %v", err)
	}
	defer func() {
		close(release)
		if err := <-first; err != nil {
			t.Error(err)
		}
	}()
	if err := store.ReadLifecycleUnderLease(ctx, record.Name, func(view lifecycle.View) error {
		// This callback is reachable while another shared lease writes its
		// journal. Only the journal publication is serialized.
		ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		return view.(*lifecycleView).WriteContextJournal(ctx, func(operationstore.Area) error {
			return errors.New("second journal writer entered during publication")
		})
	}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended journal did not honor the short write deadline: %v", err)
	}
}

// An open admission reads interrupted once its command lets it go, never while
// that command holds it, even between its leases, and never once it finished.
func TestAnOpenAdmissionReadsInterruptedOnlyOnceItsCommandLetsItGo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	writer := operationstore.Executable{Version: "devel", SHA256: strings.Repeat("a", 64)}
	entropy := func(p []byte) (int, error) { return len(p), nil }
	admit := func(verb string, finish bool) operationstore.JournalTicket {
		t.Helper()
		var ticket operationstore.JournalTicket
		write := func(view lifecycle.View) error {
			writerView := view.(interface {
				WriteContextJournal(context.Context, func(operationstore.Area) error) error
			})
			return writerView.WriteContextJournal(ctx, func(area operationstore.Area) error {
				journal := operationstore.NewJournal(area, clock).Writing(writer, entropy)
				var err error
				ticket, err = journal.Admit(ctx, operationstore.JournalAdmission{
					Verb: verb, Actor: operationstore.JournalActor{UID: 1234, Login: "operator"}, Confirmation: "unattended",
				})
				if err == nil && finish {
					err = journal.Finish(ctx, ticket, operationstore.InvocationSucceeded)
				}
				return err
			})
		}
		var err error
		if verb == "apply" {
			err = store.MutateLifecycle(ctx, record.Name, func(tx lifecycle.Transaction) error { return write(tx) })
		} else {
			err = store.ReadLifecycleUnderLease(ctx, record.Name, write)
		}
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	read := func() []operationstore.JournalReceipt {
		t.Helper()
		var receipts []operationstore.JournalReceipt
		if err := store.ReadHistory(ctx, record.Name, "", func(_ lifecycle.ContextIdentity, _ contexts.SelectionHistory, _ operationstore.Area, journal lifecycle.JournalRead) error {
			return journal(ctx, func(area operationstore.Area) error {
				view, err := operationstore.NewJournal(area, nil).Read(ctx)
				receipts = view.Receipts
				if err != nil || len(view.Contradictions) != 0 {
					t.Fatalf("journal = %+v (%v)", view, err)
				}
				return nil
			})
		}); err != nil {
			t.Fatal(err)
		}
		return receipts
	}
	running := admit("power-off", false)
	admit("power-on", true).Release()
	receipts := read()
	if len(receipts) != 2 || receipts[0].Outcome != operationstore.InvocationOpen || receipts[0].Interrupted {
		t.Fatalf("an admission its live command holds between leases reads %+v", receipts)
	}
	if receipts[1].Outcome != operationstore.InvocationSucceeded || receipts[1].Interrupted {
		t.Fatalf("a finished command reads %+v", receipts[1])
	}
	admit("apply", true).Release()
	if receipts = read(); len(receipts) != 3 || receipts[0].Interrupted {
		t.Fatalf("the held admission beside a later exclusive one reads %+v", receipts)
	}
	running.Release()
	if receipts = read(); !receipts[0].Interrupted || receipts[1].Interrupted {
		t.Fatalf("an admission no command holds reads %+v", receipts)
	}
}

// A command no lifecycle admission journals is admitted at its first context
// step, before that step's effect, once, and closed after it returns.
func TestACommandIsAdmittedAtItsFirstContextStepBeforeItsEffect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, record := lifecycleFixture(t)
	clock := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	writer := operationstore.Executable{Version: "devel", SHA256: strings.Repeat("a", 64)}
	entropy := func(p []byte) (int, error) { return len(p), nil }
	policy := filepath.Join(store.options.Root, "contexts", record.Name, "state", trustSubtree, sessionPolicyFile)
	var steps []string
	command := func(verb string, step func(context.Context) error) {
		t.Helper()
		journal := operationstore.NewCommandJournal(func(ctx context.Context, area operationstore.Area) (operationstore.JournalTicket, error) {
			_, err := os.Stat(policy)
			steps = append(steps, verb+" admitted, policy present "+strconv.FormatBool(err == nil))
			return operationstore.NewJournal(area, clock).Writing(writer, entropy).Admit(ctx, operationstore.JournalAdmission{
				Verb: verb, Actor: operationstore.JournalActor{UID: 1234, Login: "operator"}, Confirmation: "not-required",
			})
		})
		if err := step(operationstore.WithCommandJournal(ctx, journal)); err != nil {
			t.Fatal(err)
		}
		journal.Finish(ctx, func(ctx context.Context, area operationstore.Area, ticket operationstore.JournalTicket) error {
			return operationstore.NewJournal(area, clock).Writing(writer, entropy).Finish(ctx, ticket, operationstore.InvocationSucceeded)
		})
	}
	command("secret-set", func(ctx context.Context) error {
		for range 2 {
			if err := store.MutateSecrets(ctx, secretToken(record), func(secretstore.Area) error {
				steps = append(steps, "secret effect")
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	command("policy-set", func(ctx context.Context) error {
		return store.ReplaceSessionPolicy(ctx, record, []byte("apiVersion: bootwright.io/v1alpha1\n"))
	})
	command("machine-exec", func(ctx context.Context) error { return store.AdmitCommand(ctx, record.Name) })
	want := []string{"secret-set admitted, policy present false", "secret effect", "secret effect",
		"policy-set admitted, policy present false", "machine-exec admitted, policy present true"}
	if !slices.Equal(steps, want) {
		t.Fatalf("steps = %q, want %q", steps, want)
	}
	if err := store.ReadHistory(ctx, record.Name, "", func(_ lifecycle.ContextIdentity, _ contexts.SelectionHistory, _ operationstore.Area, journal lifecycle.JournalRead) error {
		return journal(ctx, func(area operationstore.Area) error {
			view, err := operationstore.NewJournal(area, nil).Read(ctx)
			if err != nil || len(view.Contradictions) != 0 || len(view.Receipts) != 3 {
				t.Fatalf("journal = %+v (%v)", view, err)
			}
			for index, verb := range []string{"secret-set", "policy-set", "machine-exec"} {
				if receipt := view.Receipts[index]; receipt.Admission.Verb != verb || receipt.Outcome != operationstore.InvocationSucceeded {
					t.Fatalf("receipt %d = %+v, want %s succeeded", index, receipt, verb)
				}
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
}
