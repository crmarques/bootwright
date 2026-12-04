package contextfs

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// What one operation-record publication costs on this host's filesystem: a
// start publishes two records and a completion two more, so a block step pays
// about four of them (audit 009 S1-06). It measures and asserts nothing, so it
// runs only when BOOTWRIGHT_MEASURE is set.
func TestMeasureAnOperationRecordPublication(t *testing.T) {
	if os.Getenv("BOOTWRIGHT_MEASURE") == "" {
		t.Skip("a measurement; set BOOTWRIGHT_MEASURE to run it")
	}
	ctx := context.Background()
	store, _ := lifecycleFixture(t)
	const rounds = 200
	record := []byte("{\"version\":1,\"state\":\"running\",\"attempts\":1,\"padding\":\"" + strings.Repeat("x", 400) + "\"}\n")
	var elapsed time.Duration
	err := store.MutateLifecycle(ctx, "example", func(tx lifecycle.Transaction) error {
		area := tx.Operations()
		started := time.Now()
		for round := range rounds {
			if err := area.WriteExclusive(ctx, "record-"+strconv.Itoa(round)+".json", record); err != nil {
				return err
			}
		}
		previous := record
		for round := range rounds {
			next := []byte(strings.Replace(string(record), "running", "done"+strconv.Itoa(round%10), 1))
			if err := area.Replace(ctx, "record-0.json", next, previous); err != nil {
				return err
			}
			previous = next
		}
		elapsed = time.Since(started)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d publications in %s: %s each", 2*rounds, elapsed, elapsed/(2*rounds))
}
