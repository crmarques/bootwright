package operationstore

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// A record the closed decoder, the canonical proof or the version check
// refuses is one stop, whatever its kind and whichever way it is damaged.
func TestEveryUnreadableRecordRefusesRecordUnsupported(t *testing.T) {
	ctx := context.Background()
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	attempt := Attempt{Version: AttemptVersion, Block: "alpha", Number: 1, Phase: "running", Build: testBuild, Started: "2026-09-11T12:00:00Z", Updated: "2026-09-11T12:00:00Z"}
	records := map[string]struct {
		target string
		record any
		limit  int
		read   func(*Store) error
	}{
		"operation": {operation.ID + "/operation.json", operation, MaxOperationBytes, func(s *Store) error { _, err := s.ReadOperation(ctx, operation.ID); return err }},
		"attempt": {operation.ID + "/blocks/alpha/attempt-000001.json", attempt, MaxAttemptBytes, func(s *Store) error {
			_, err := s.Attempt(ctx, operation.ID, "alpha", 1)
			return err
		}},
		"index": {indexPath, Index{Version: IndexVersion}, MaxIndexBytes, func(s *Store) error { _, err := s.Index(ctx); return err }},
	}
	damage := map[string]func([]byte) []byte{
		"an unknown member":  func(data []byte) []byte { return bytes.Replace(data, []byte("{"), []byte(`{"later":true,`), 1) },
		"another version":    func(data []byte) []byte { return bytes.Replace(data, []byte(`"version":1`), []byte(`"version":2`), 1) },
		"noncanonical bytes": func(data []byte) []byte { return bytes.Replace(data, []byte(`"version":1`), []byte(`"version": 1`), 1) },
	}
	for kind, record := range records {
		for name, damaged := range damage {
			t.Run(kind+" with "+name, func(t *testing.T) {
				store, area := newStore(t)
				data, err := encode(record.record, record.limit)
				if err != nil {
					t.Fatal(err)
				}
				changed := damaged(data)
				if bytes.Equal(changed, data) {
					t.Fatal("the damage left the record as it was")
				}
				area.files[record.target] = changed
				if err := record.read(store); !refusedAs(err, "operations.record-unsupported") {
					t.Fatalf("refusal = %+v, want operations.record-unsupported", diagnostics.Of(err))
				}
			})
		}
	}
}

func TestAnUnsupportedAttemptNamesItsWriterBuild(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	build := Build{AutomationDigest: digest, ContentDigest: digest, Executable: Executable{Version: "v0.9.0", Commit: "abc123"}}
	data, err := encode(Attempt{Version: AttemptVersion + 1, Block: "alpha", Number: 1, Phase: "running", Build: build,
		Started: "2026-10-26T00:00:00Z", Updated: "2026-10-26T00:00:00Z"}, MaxAttemptBytes)
	if err != nil {
		t.Fatal(err)
	}
	for name, running := range map[string]*Executable{"another build": {Version: "v1.0.0", Commit: "def456"}, "no build": nil} {
		var record Attempt
		reported := diagnostics.Of(decodeUnder(data, MaxAttemptBytes, &record, running))
		if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
			!strings.Contains(reported[0].Message, `build "v0.9.0" at commit "abc123" wrote it`) ||
			!strings.Contains(reported[0].Remediation, `continue or remove this operation with build "v0.9.0" at commit "abc123"`) {
			t.Errorf("%s: refusal = %+v", name, reported)
		}
	}
}

func TestAnUnsupportedOperationNamingThisExecutableOffersTheReport(t *testing.T) {
	operation := testOperation(t, testPlan(t, "alpha"))
	operation.Version = OperationVersion + 1
	data, err := encode(operation, MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	var record Operation
	reported := diagnostics.Of(decodeUnder(data, MaxOperationBytes, &record, &operation.Executable))
	if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
		!strings.Contains(reported[0].Message, `it names build "devel" at commit "abcdef1", this executable`) ||
		!strings.Contains(reported[0].Remediation, "report the refusal") || !strings.Contains(reported[0].Remediation, "context delete --name <context> --purge --allow-orphans") {
		t.Fatalf("refusal = %+v", reported)
	}
}

func TestTrailingDataStaysRecordInvalid(t *testing.T) {
	data, err := encode(Index{Version: IndexVersion}, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	var index Index
	if err := decode(append(data, '{', '}'), MaxIndexBytes, &index); !refusedAs(err, "operations.record-invalid") {
		t.Fatalf("refusal = %+v", diagnostics.Of(err))
	}
}
