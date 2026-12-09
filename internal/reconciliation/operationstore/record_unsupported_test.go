package operationstore

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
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
	build := Build{AutomationDigest: digest, ContentDigest: digest, Executable: Executable{Version: "v0.9.0", Commit: "abc123", SHA256: strings.Repeat("e", 64)}}
	data, err := encode(Attempt{Version: AttemptVersion + 1, Block: "alpha", Number: 1, Phase: "running", Build: build,
		Started: "2026-10-26T00:00:00Z", Updated: "2026-10-26T00:00:00Z"}, MaxAttemptBytes)
	if err != nil {
		t.Fatal(err)
	}
	for name, running := range map[string]*Executable{"another build": {Version: "v1.0.0", Commit: "def456"}, "no build": nil} {
		var record Attempt
		reported := diagnostics.Of(decodeUnder(data, MaxAttemptBytes, &record, running))
		writer := `build "v0.9.0" at commit "abc123" (sha256:` + strings.Repeat("e", 64) + ")"
		if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
			!strings.Contains(reported[0].Message, writer+" wrote it") ||
			!strings.Contains(reported[0].Remediation, "continue or remove this operation with "+writer) {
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
		!strings.Contains(reported[0].Message, `it names build "devel" at commit "abcdef1" (sha256:`+strings.Repeat("c", 64)+"), this executable") ||
		reported[0].Remediation != damagedRecordRemedy || strings.Contains(reported[0].Remediation, "continue or remove") {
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

// A record whose version moved was written by a build that writes that
// version, so its remedy names that build, or the version, and never the
// context's deletion that would abandon what that build could still remove.
func TestAVersionMovedRecordNamesTheBuildThatWritesIt(t *testing.T) {
	ctx := context.Background()
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	operation.Executable = Executable{Version: "v0.9.0", Commit: "abc123", SHA256: strings.Repeat("e", 64)}
	written := func(t *testing.T, record any, maximum int) []byte {
		data, err := encode(record, maximum)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, tc := range map[string]struct {
		files           func(*testing.T) map[string][]byte
		read            func(*Store) error
		message, remedy string
	}{
		"an index of another version": {
			func(t *testing.T) map[string][]byte {
				return map[string][]byte{indexPath: written(t, Index{Version: IndexVersion + 1}, MaxIndexBytes)}
			},
			func(s *Store) error { _, err := s.Index(ctx); return err },
			"index version 2", "continue or remove the operation with the build that writes index version 2",
		},
		"a block record of another version in another build's operation": {
			func(t *testing.T) map[string][]byte {
				return map[string][]byte{
					operation.ID + "/operation.json":          written(t, operation, MaxOperationBytes),
					operation.ID + "/blocks/alpha/state.json": written(t, BlockRecord{Version: BlockRecordVersion + 1, Block: "alpha", State: "pending"}, MaxAttemptBytes),
				}
			},
			func(s *Store) error { _, _, err := s.readBlockRecord(ctx, operation.ID, "alpha"); return err },
			"block record version 2", `continue or remove this operation with build "v0.9.0" at commit "abc123"`,
		},
		"an unreadable plan of another build's operation": {
			func(t *testing.T) map[string][]byte {
				return map[string][]byte{
					operation.ID + "/operation.json": written(t, operation, MaxOperationBytes),
					operation.ID + "/plan.json":      bytes.Replace(written(t, plan, MaxPlanBytes), []byte("{"), []byte(`{"later":true,`), 1),
				}
			},
			func(s *Store) error { _, err := s.ReadPlan(ctx, operation.ID); return err },
			`build "v0.9.0" at commit "abc123"`, `continue or remove this operation with build "v0.9.0" at commit "abc123"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			store = store.Running(Executable{Version: "v1.0.0", Commit: "def456"})
			for target, data := range tc.files(t) {
				area.files[target] = data
			}
			reported := diagnostics.Of(tc.read(store))
			if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" || !strings.Contains(reported[0].Message, tc.message) ||
				!strings.Contains(reported[0].Remediation, tc.remedy) || strings.Contains(reported[0].Remediation, "context delete") {
				t.Fatalf("refusal = %+v, want record-unsupported naming %q remedied by %q", reported, tc.message, tc.remedy)
			}
		})
	}
}

// Damage at this build's own version, by no identified writer, is the one
// case whose exit is the context's deletion, abandoning only as the fallback.
func TestADamagedRecordAtThisVersionOffersDeletionWithOrphansAsTheFallback(t *testing.T) {
	data, err := encode(Index{Version: IndexVersion}, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	store, area := newStore(t)
	area.files[indexPath] = bytes.Replace(data, []byte(`"version":1`), []byte(`"version": 1`), 1)
	_, err = store.Index(context.Background())
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" || reported[0].Remediation != damagedRecordRemedy ||
		!strings.Contains(damagedRecordRemedy, "--purge, adding --allow-orphans unless its evidence is pristine") {
		t.Fatalf("refusal = %+v", reported)
	}
}

func TestTheStoreNamesTheWriterOfAnUnknownSchema(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	writer := Executable{Version: "future", Commit: "abc123", SHA256: strings.Repeat("a", 64)}
	reader := Executable{Version: "reader", Commit: "def456", SHA256: strings.Repeat("b", 64)}
	store.Running(reader)
	index := Index{Version: IndexVersion, Current: "a-future-operation-identity", Executable: writer, SchemaDigest: strings.Repeat("c", 64)}
	encoded, err := encode(index, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	area.files[indexPath] = encoded
	_, err = store.Index(ctx)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
		!strings.Contains(reported[0].Message, "wrote it") || !strings.Contains(reported[0].Remediation, `build "future" at commit "abc123"`) {
		t.Fatalf("unrecognized schema lost its writer: %+v", reported)
	}
	index.Current, index.SchemaDigest = "", storeSchemaDigest()
	encoded, err = encode(index, MaxIndexBytes)
	if err != nil {
		t.Fatal(err)
	}
	area.files[indexPath] = encoded
	if read, err := store.Index(ctx); err != nil || read != index {
		t.Fatalf("a compatible writer should still read: %+v (%v)", read, err)
	}
}

// Publishing a before-state or completing an attempt rewrites the record it
// read, so one of another version refuses rather than being rewritten with
// that version kept.
func TestAnAttemptOfAnotherVersionIsNeitherPreparedNorCompleted(t *testing.T) {
	ctx := context.Background()
	operation := testOperation(t, testPlan(t, "alpha"))
	data, err := encode(Attempt{Version: AttemptVersion + 1, Block: "alpha", Number: 1, Phase: "running", Build: testBuild,
		Started: "2026-09-11T12:00:00Z", Updated: "2026-09-11T12:00:00Z"}, MaxAttemptBytes)
	if err != nil {
		t.Fatal(err)
	}
	target := operation.ID + "/blocks/alpha/attempt-000001.json"
	for name, write := range map[string]func(*Store) error{
		"a preparation": func(s *Store) error { return s.RecordPreparation(ctx, operation.ID, "alpha", 1, json.RawMessage(`{}`)) },
		"a completion": func(s *Store) error {
			return s.CompleteAttempt(ctx, operation.ID, "alpha", 1, reconciliation.OutcomeChanged, reconciliation.EffectCompleted, reconciliation.BlockDone, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			area.files[target] = bytes.Clone(data)
			if err := write(store); !refusedAs(err, "operations.record-unsupported") {
				t.Fatalf("refusal = %+v", diagnostics.Of(err))
			}
			if !bytes.Equal(area.files[target], data) {
				t.Fatal("the attempt of another version was rewritten")
			}
		})
	}
}

// A later build may add an optional member without moving a record's
// version, so an unknown member at this version is not proved damage: the
// remedy offers that later build before the context's deletion.
func TestAnUnknownMemberAtThisVersionOffersALaterBuildBeforeDeletion(t *testing.T) {
	ctx := context.Background()
	operation := testOperation(t, testPlan(t, "alpha"))
	widened := func(t *testing.T, record any, maximum int) []byte {
		data, err := encode(record, maximum)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Replace(data, []byte("{"), []byte(`{"later":true,`), 1)
	}
	for name, tc := range map[string]struct {
		files func(*testing.T) map[string][]byte
		read  func(*Store) error
	}{
		"an index": {
			func(t *testing.T) map[string][]byte {
				return map[string][]byte{indexPath: widened(t, Index{Version: IndexVersion}, MaxIndexBytes)}
			},
			func(s *Store) error { _, err := s.Index(ctx); return err },
		},
		"a block record of an operation this build registered": {
			func(t *testing.T) map[string][]byte {
				operationData, err := encode(operation, MaxOperationBytes)
				if err != nil {
					t.Fatal(err)
				}
				return map[string][]byte{
					operation.ID + "/operation.json":          operationData,
					operation.ID + "/blocks/alpha/state.json": widened(t, BlockRecord{Version: BlockRecordVersion, Block: "alpha", State: "pending"}, MaxAttemptBytes),
				}
			},
			func(s *Store) error { _, _, err := s.readBlockRecord(ctx, operation.ID, "alpha"); return err },
		},
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			store = store.Running(operation.Executable)
			for target, data := range tc.files(t) {
				area.files[target] = data
			}
			reported := diagnostics.Of(tc.read(store))
			if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
				!strings.HasPrefix(reported[0].Remediation, "if a later build wrote the record, continue or remove the operation with that build; otherwise ") ||
				!strings.HasSuffix(reported[0].Remediation, damagedRecordRemedy) {
				t.Fatalf("refusal = %+v", reported)
			}
		})
	}
}
