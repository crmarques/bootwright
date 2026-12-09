package architecture_test

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

const killPointsGolden = "internal/reconciliation/lifecycle/testdata/kill-points.golden"

// durableArea is one package whose durable writes the kill-point rule holds.
type durableArea struct {
	// name prefixes the area's registry keys.
	name string
	dir  string
	// files limits the writers that register to those declared in these
	// files; empty means every production file. Writers elsewhere still
	// propagate through calls.
	files []string
	// methods write durably when called on a value rather than a package.
	methods []string
	// calls write durably when called on the named imported package.
	calls map[string][]string
}

// durableAreas are the stores whose writes the kill harnesses judge: the
// operation store's area, the context store's lifecycle publications
// (evidence, bindings, reservations and the lease that carries them) and the
// local keyring's secret area. The context store writes by renaming, linking,
// unlinking and creating files; its directory creations are idempotent, hold
// no record, and are not counted. Its other publications have their own
// checkpoint harness and are outside this rule.
var durableAreas = []durableArea{
	{
		name:    "operationstore",
		dir:     "internal/reconciliation/operationstore",
		methods: []string{"EnsureDirectory", "WriteExclusive", "Replace", "Append", "RemoveDirectory", "RemoveRecord"},
	},
	{
		name:  "contextfs",
		dir:   "internal/workspace/contextfs",
		files: []string{"reconciliation_linux_amd64.go", "lifecycle_lock_linux_amd64.go"},
		calls: map[string][]string{
			"syscall":  {"Renameat", "Renameat2", "Unlinkat", "Linkat", "Symlinkat"},
			"nativefs": {"RenameNoReplace", "Symlink", "Unlink"},
		},
	},
	{
		name:    "localkeyring",
		dir:     "internal/secrets/localkeyring",
		methods: []string{"EnsureDirectory", "WriteExclusive", "Replace", "Prune", "PruneUnpublished"},
	},
}

// killPointRegistry names, by "<area>/<file>:<function>", every function of a
// durable area that writes, and the kill points that judge it: a pattern that
// must match a kill point of the reviewed list the lifecycle kill harness
// reaches (kill-points.golden), a test that kills there itself, or "owed: "
// and what no kill reaches yet.
//
// A function writes when it calls a durable write of its area or refers, by a
// call or as a value, to a function or package value of the same package that
// writes; a call through an interface reaches every method of the package
// that implements it. A helper therefore does not hide a write from its
// callers, and each of them registers. A durable method taken as a value is
// refused, because the rule cannot follow it. A pure delegating wrapper (a
// method of a struct embedding the area whose body only returns the embedded
// value's same method on its own parameters, possibly wrapped in one call)
// passes its caller's write on and is not itself a writer.
//
// A pattern must name its writer's own write: it spans a whole kill point
// name, from ^ to the # that numbers it, and every kill point it matches has
// one verb. No kill point may be matched by the patterns of two writers
// unless one reaches the other, both reach a common writer of the area, or
// both call a durable method on the same target expression: then both judge
// one write. A named test must exist and reach, directly or through the
// functions its package's test files declare, the writer or a writer that
// reaches it. Every owed entry is listed in reviewedOwedKillPoints and names
// what is missing in at least five words, none of them a deferral such as
// "later".
var killPointRegistry = map[string]string{
	// The lifecycle's own judgment of a workspace publication: the kill harness
	// interrupts the lifecycle at each of these calls, which the context store
	// commits with one rename its checkpoint harness interrupts in turn.
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.Bind":                        `^publish binding#`,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.Claim":                       "owed: the kill harness defines publish claim but no journey claims a reservation",
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.ClientArea":                  contextCheckpoints,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.ReleaseReservations":         `^release reservations#`,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.ReproveReservations":         `^reprove reservations#`,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.Reserve":                     `^publish reservations#`,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.RetainDependencies":          contextCheckpoints,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.RetireToolAreas":             contextCheckpoints,
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.SealClientArea":              contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:Store.AdmitLifecycle":                        "owed: no checkpoint scenario takes its lease through the admission check",
	"contextfs/reconciliation_linux_amd64.go:Store.MutateLifecycle":                       contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:Store.AwaitLifecycle":                        contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:Store.mutateLifecycle":                       contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:leasedLifecycle.admit":                       contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.Bind":                   `^publish binding#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.Claim":                  "owed: the kill harness defines publish claim but no journey claims a reservation",
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.PublishEvidence":        `^publish evidence#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.publishEvidence":        `^publish evidence#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.ReleaseReservations":    `^release reservations#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.ReproveReservations":    `^reprove reservations#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.Reserve":                `^publish reservations#`,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.initializeController":   contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.publishControllerState": contextCheckpoints,
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.publishReservations":    contextCheckpoints,
	// The keyring commits every mutation with one selector replacement. The
	// context store's checkpoint harness runs it through a secret area; the
	// lifecycle's kill harness interrupts each binding and produced-material
	// call it makes.
	"localkeyring/artifacts.go:session.collectArtifacts":                      contextCheckpoints,
	"localkeyring/initialization.go:Implementation.initializationKey":         keyringInitialization,
	"localkeyring/initialization.go:Implementation.initializationMarker":      keyringInitialization,
	"localkeyring/initialization.go:Implementation.initialize":                keyringInitialization,
	"localkeyring/initialization.go:Implementation.openInitialized":           keyringInitialization,
	"localkeyring/initialization.go:Implementation.reserveInitializationSeal": keyringInitialization,
	"localkeyring/initialization.go:Implementation.resumeInitialization":      keyringInitialization,
	"localkeyring/initialization.go:Implementation.retryInitialization":       keyringInitialization,
	"localkeyring/initialization.go:authenticateInitialization":               keyringInitialization,
	"localkeyring/localkeyring.go:Implementation.Initialize":                  keyringInitialization,
	"localkeyring/mutations.go:session.Bind":                                  `^publish secret binding#`,
	"localkeyring/mutations.go:session.Delete":                                "owed: no harness kills a secret deletion, only functional tests delete",
	"localkeyring/mutations.go:session.PutBatch":                              contextCheckpoints,
	"localkeyring/mutations.go:session.Rebind":                                `^publish secret binding#`,
	"localkeyring/mutations.go:session.Reselect":                              "TestReselectKeepsEveryPinnedVersionAcrossAnInterruptedPublication",
	"localkeyring/mutations.go:session.Release":                               `^release secret binding#`,
	"localkeyring/mutations.go:session.TrimCompactedReservations":             "TestAnInterruptedReservationTrimKeepsTheEarlierStore",
	"localkeyring/mutations.go:session.Rotate":                                contextCheckpoints,
	"localkeyring/mutations.go:session.commitSeals":                           contextCheckpoints,
	"localkeyring/mutations.go:session.publish":                               contextCheckpoints,
	"localkeyring/mutations.go:session.writeSealedParts":                      contextCheckpoints,
	"localkeyring/produced.go:session.Discard":                                "owed: no harness kills the discard of one produced entry",
	"localkeyring/produced.go:session.Produce":                                `^publish produced material#`,
	"localkeyring/produced.go:session.WithdrawBlocks":                         `^withdraw produced material#`,
	// A journal admission and its outcome are each one exclusive event; the
	// horizon moves before the trim it licenses (WP8.16).
	"operationstore/journal.go:Journal.Admit":                   "TestAJournalKilledBetweenItsWritesReadsWhatItProves",
	"operationstore/journal.go:Journal.Finish":                  "TestAJournalKilledBetweenItsWritesReadsWhatItProves",
	"operationstore/journal.go:Journal.append":                  "TestAJournalKilledBetweenItsWritesReadsWhatItProves",
	"operationstore/journal.go:Journal.compact":                 "TestACompactedJournalKeepsItsChain",
	"operationstore/renewal.go:Store.RenewProofWindow":          `^replace <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"operationstore/renewal.go:Store.finishRenewal":             `^replace <op>/blocks/[^/]+/state\.json#`,
	"operationstore/logs.go:AdapterOutput.Close":                adapterOutputRetry,
	"operationstore/logs.go:AdapterOutput.Write":                adapterOutputRetry,
	"operationstore/logs.go:AdapterOutput.flush":                adapterOutputRetry,
	"operationstore/logs.go:AdapterOutput.flushPending":         adapterOutputRetry,
	"operationstore/logs.go:AdapterOutput.publish":              adapterOutputRetry,
	"operationstore/logs.go:Log.Append":                         `^append <op>/blocks/[^/]+/attempt-\d{6}\.jsonl#`,
	"operationstore/logs.go:Log.Close":                          `^append <op>/operation\.jsonl#`,
	"operationstore/logs.go:Log.appendLine":                     `^append <op>/operation\.jsonl#`,
	"operationstore/logs.go:Log.markDropped":                    `^append <op>/operation\.jsonl#`,
	"operationstore/logs.go:Store.OpenLog":                      `^ensure <op>/blocks/[^/]+#`,
	"operationstore/power_intents.go:Store.PublishPowerIntents": `^replace power-intents\.json#`,
	"operationstore/store.go:Store.Claim":                       `^ensure <op>#`,
	"operationstore/store.go:Store.ClaimAdding":                 `^ensure <op>#`,
	// An outcome, an unknown one after a lost link included (audit 009 P1.8,
	// the lost-link journey). The kill host's b records its before-state as
	// the first replace of each apply attempt, which
	// TestTheKillHarnessKillsAroundTheApplyPreparation proves.
	"operationstore/store.go:Store.CompleteAttempt":            `^replace <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"operationstore/store.go:Store.CompleteAttemptWithFailure": `^replace <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"operationstore/store.go:Store.CompleteResolution":         `^replace <op>/blocks/[^/]+/attempt-\d{6}-resolution-\d{6}\.json#`,
	"operationstore/store.go:Store.Reclaim":                    `^remove <op>#`,
	"operationstore/store.go:Store.RecordPreparation":          `^replace <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"operationstore/store.go:Store.Register":                   `^write <op>/plan\.json#`,
	"operationstore/update.go:Store.RegisterUpdate":            "TestARegistrationKilledBeforePublishingTheUpdateLeavesThePriorIndex",
	"operationstore/store.go:Store.RollForward":                "TestARollForwardKilledBeforeItsBlockRecordLandsRollsAgain",
	"operationstore/store.go:Store.StartAttempt":               `^write <op>/blocks/[^/]+/attempt-\d{6}\.json#`,
	"operationstore/store.go:Store.StartResolution":            `^write <op>/blocks/[^/]+/attempt-\d{6}-resolution-\d{6}\.json#`,
	"operationstore/store.go:Store.UpdateOperation":            `^replace <op>/status\.json#`,
	"operationstore/store.go:Store.adopt":                      "TestAStartInterruptedBetweenItsWritesIsAdoptedByTheNext",
	"operationstore/store.go:Store.completeRecord":             `^replace <op>/blocks/[^/]+/attempt-\d{6}(-resolution-\d{6})?\.json#`,
	"operationstore/store.go:Store.ensureOperation":            `^ensure <op>#`,
	"operationstore/store.go:Store.publishBlock":               `^replace <op>/blocks/[^/]+/state\.json#`,
	"operationstore/summary.go:Store.Compact":                  "TestACompactionKilledAtAnyWriteConvergesOnTheNextRun",
	"operationstore/summary.go:Store.finishCompaction":         "TestACompactionKilledAtAnyWriteConvergesOnTheNextRun",
	"operationstore/summary.go:Store.removeStraySummaries":     "TestACompactionKilledAtAnyWriteConvergesOnTheNextRun",
	"operationstore/summary.go:Store.removeTree":               "TestACompactionKilledAtAnyWriteConvergesOnTheNextRun",
	"operationstore/summary.go:Store.writeSummary":             "TestACompactionKilledAtAnyWriteConvergesOnTheNextRun",
	"operationstore/root_reset.go:Store.RecordRootReset":       "TestARootResetRecordKilledBeforeItLandsIsRecordedByTheRepeat",
	"operationstore/suspension.go:Store.ClearSuspension":       "owed: no journey suspends a sign-on, so no kill reaches its clearing",
	"operationstore/suspension.go:Store.PublishSuspension":     "owed: no journey suspends a sign-on, so no kill reaches its publication",
}

const (
	// contextCheckpoints refuses, cancels and kills a real context store, and
	// the keyring through its secret area, at every catalogued checkpoint.
	contextCheckpoints = "TestAnInterruptedPublicationLeavesAUsableStoreAndItsRetryConverges"
	// keyringInitialization interrupts a keyring initialization at each durable
	// effect and resumes it.
	keyringInitialization = "TestFreshInitializationResumesEveryDurableEffect"
	adapterOutputRetry    = "TestAdapterOutputRetriesAFailedPublicationAfterItsDelay"
)

// reviewedOwedKillPoints pins every registry entry that is owed a kill point.
// A new owed entry fails until it is reviewed and added here; an entry that
// gains a kill point leaves this list.
var reviewedOwedKillPoints = []string{
	"contextfs/lifecycle_lock_linux_amd64.go:leasedLifecycle.Claim",
	"contextfs/reconciliation_linux_amd64.go:Store.AdmitLifecycle",
	"contextfs/reconciliation_linux_amd64.go:lifecycleTransaction.Claim",
	"localkeyring/mutations.go:session.Delete",
	"localkeyring/produced.go:session.Discard",
	"operationstore/suspension.go:Store.ClearSuspension",
	"operationstore/suspension.go:Store.PublishSuspension",
}

// vagueOwedWords make an owed reason that names no missing kill point.
var vagueOwedWords = []string{"later", "todo", "tbd", "fixme", "someday", "eventually"}

// TestEveryDurableWriteHasAKillPoint holds every durable write of the operation
// store, the context store's lifecycle publications and the local keyring to a
// kill point a harness judges.
func TestEveryDurableWriteHasAKillPoint(t *testing.T) {
	root := os.DirFS(filepath.Join("..", ".."))
	for _, found := range killPointViolations(t, root, durableAreas, killPointRegistry, reviewedOwedKillPoints) {
		t.Error(found)
	}
}

// TestTheKillPointRuleFindsPlantedViolations proves the rule against a planted
// module. It reports an unregistered write; a write through a registered
// helper, a func-typed variable and a package value; a durable method taken as
// a value; a wrapper that does not only delegate; a raw rename of the context
// store's kind in a listed file; an entry naming no write, no test, a test
// that never reaches its writer, or no kill point; a pattern short of a whole
// kill point, one spanning two writes and one judging an unrelated writer's
// write; an owed entry not reviewed, one with a vague reason, and a reviewed
// one no longer owed. A test file, a read, a strings.Replace, a pure
// delegating wrapper, a write in an unlisted file and two writers of one
// target are not reported, and a registry naming every write right is clean.
func TestTheKillPointRuleFindsPlantedViolations(t *testing.T) {
	module := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/fixture\n\ngo 1.24\n")},
		"internal/store/store.go": {Data: []byte(`package store

import (
	"context"
	"strings"
)

type Area interface {
	Read(context.Context, string, int) ([]byte, bool, error)
	Replace(context.Context, string, []byte, []byte) error
	Append(context.Context, string, []byte) error
}

type Store struct{ area Area }

func (s Store) Judged(ctx context.Context) error { return s.area.Replace(ctx, "index.json", nil, nil) }

func (s Store) SameTarget(ctx context.Context) error { return s.area.Replace(ctx, "index.json", nil, nil) }

func (s Store) Unjudged(ctx context.Context) error { return s.area.Append(ctx, "new", nil) }

func (s Store) Untested(ctx context.Context) error { return s.area.Append(ctx, "log", nil) }

func (s Store) Unrelated(ctx context.Context) error { return s.area.Append(ctx, "log", nil) }

func (s Store) Unreached(ctx context.Context) error { return s.area.Append(ctx, "other", nil) }

func (s Store) Broad(ctx context.Context) error { return s.area.Replace(ctx, "broad.json", nil, nil) }

func (s Store) Mixed(ctx context.Context) error { return s.area.Append(ctx, "mixed", nil) }

func (s Store) Foreign(ctx context.Context) error { return s.area.Replace(ctx, "foreign.json", nil, nil) }

func (s Store) Owed(ctx context.Context) error { return s.area.Append(ctx, "owed", nil) }

func (s Store) Reviewed(ctx context.Context) error { return s.area.Append(ctx, "reviewed", nil) }

func (s Store) ViaHelper(ctx context.Context) error { return s.Judged(ctx) }

func (s Store) ViaVariable(ctx context.Context) error {
	var write func(context.Context) error = s.Judged
	return write(ctx)
}

var deferred = func(ctx context.Context, s Store) error { return s.area.Append(ctx, "deferred", nil) }

func (s Store) Valued(ctx context.Context) error {
	write := s.area.Replace
	return write(ctx, "valued.json", nil, nil)
}

func (s Store) Reads(ctx context.Context) error {
	_, _, err := s.area.Read(ctx, strings.Replace("a", "a", "b", 1), 0)
	return err
}

type wrapped struct{ Area }

func note(err error) error { return err }

func (w wrapped) Replace(ctx context.Context, path string, data, expected []byte) error {
	return note(w.Area.Replace(ctx, path, data, expected))
}

func (w wrapped) Append(ctx context.Context, path string, data []byte) error {
	return w.Area.Append(ctx, "elsewhere", data)
}
`)},
		"internal/store/store_test.go": {Data: []byte(`package store

import (
	"context"
	"testing"
)

func planted(ctx context.Context, s Store) error { return s.area.Append(ctx, "test", nil) }

func TestKilledThere(t *testing.T) { killing(Store{}) }

func killing(s Store) { _ = s.Untested(context.Background()) }

func TestElsewhere(t *testing.T) { _ = Store{}.Reads(context.Background()) }
`)},
		"internal/ctx/rename.go": {Data: []byte(`package ctx

import "syscall"

func rename() error { return syscall.Renameat(0, "a", 0, "b") }
`)},
		"internal/ctx/publish.go": {Data: []byte(`package ctx

func Publish() error { return rename() }

func Unpublished() error { return rename() }
`)},
		killPointsGolden: {Data: []byte("a\n  replace index.json#1\n  append log#1\n  append mixed#1\n  write mixed#1\n  publish#1\n")},
	}
	areas := []durableArea{
		{name: "store", dir: "internal/store", methods: []string{"Replace", "Append"}},
		{name: "ctx", dir: "internal/ctx", files: []string{"publish.go"}, calls: map[string][]string{"syscall": {"Renameat"}}},
	}
	registry := map[string]string{
		"ctx/publish.go:Publish":          `^publish#`,
		"store/store.go:Store.Judged":     `^replace index\.json#`,
		"store/store.go:Store.SameTarget": `^replace index\.json#`,
		"store/store.go:Store.Untested":   "TestNoSuchKill",
		"store/store.go:Store.Unrelated":  "TestElsewhere",
		"store/store.go:Store.Unreached":  `^append other#`,
		"store/store.go:Store.Broad":      `^replace `,
		"store/store.go:Store.Mixed":      `^(append|write) mixed#`,
		"store/store.go:Store.Foreign":    `^replace index\.json#`,
		"store/store.go:Store.Owed":       "owed: later",
		"store/store.go:Store.Reviewed":   "owed: no journey reaches the reviewed write",
		"store/store.go:Store.Gone":       `^append gone#`,
	}
	reviewed := []string{"store/store.go:Store.Reviewed", "store/store.go:Store.Judged"}
	got := killPointViolations(t, module, areas, registry, reviewed)
	valued := "store/store.go:Store.Valued takes the durable write Replace as a value: call it where it writes"
	want := []string{
		"ctx/publish.go:Unpublished makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:Store.Broad and store/store.go:Store.Foreign both match kill point replace index.json: make each pattern name its own write",
		"store/store.go:Store.Broad and store/store.go:Store.Judged both match kill point replace index.json: make each pattern name its own write",
		"store/store.go:Store.Broad and store/store.go:Store.SameTarget both match kill point replace index.json: make each pattern name its own write",
		"store/store.go:Store.Broad names `^replace `, which does not span a whole kill point name from ^ to #",
		"store/store.go:Store.Foreign and store/store.go:Store.Judged both match kill point replace index.json: make each pattern name its own write",
		"store/store.go:Store.Foreign and store/store.go:Store.SameTarget both match kill point replace index.json: make each pattern name its own write",
		"store/store.go:Store.Gone is registered but makes no durable write: remove its entry",
		"store/store.go:Store.Judged is listed as owed but its entry is not owed: remove it from reviewedOwedKillPoints",
		"store/store.go:Store.Mixed names `^(append|write) mixed#`, which matches kill points of more than one write: name its own",
		"store/store.go:Store.Owed is owed a kill point but is not in reviewedOwedKillPoints: review it",
		"store/store.go:Store.Owed is owed a kill point for a vague reason: name what no kill reaches",
		"store/store.go:Store.Unjudged makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:Store.Unreached names `^append other#`, which no reviewed kill point matches",
		"store/store.go:Store.Unrelated names TestElsewhere, which never reaches it",
		"store/store.go:Store.Untested names TestNoSuchKill, which no test defines",
		valued,
		"store/store.go:Store.Valued makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:Store.ViaHelper makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:Store.ViaVariable makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:deferred makes a durable write with no kill point: register it in killPointRegistry",
		"store/store.go:wrapped.Append makes a durable write with no kill point: register it in killPointRegistry",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	owed := "owed: no planted journey kills this write at all"
	registry = map[string]string{
		"ctx/publish.go:Publish":           `^publish#`,
		"ctx/publish.go:Unpublished":       owed,
		"store/store.go:Store.Judged":      `^replace index\.json#`,
		"store/store.go:Store.SameTarget":  `^replace index\.json#`,
		"store/store.go:Store.ViaHelper":   `^replace index\.json#`,
		"store/store.go:Store.ViaVariable": `^replace index\.json#`,
		"store/store.go:Store.Untested":    "TestKilledThere",
		"store/store.go:Store.Unrelated":   `^append log#`,
		"store/store.go:Store.Mixed":       `^append mixed#`,
		"store/store.go:Store.Reviewed":    owed,
	}
	reviewed = []string{"ctx/publish.go:Unpublished", "store/store.go:Store.Reviewed"}
	for _, writer := range []string{"Unjudged", "Unreached", "Broad", "Foreign", "Owed", "Valued", "deferred", "wrapped.Append"} {
		key := "store/store.go:" + writer
		if !strings.Contains(writer, ".") && writer != "deferred" {
			key = "store/store.go:Store." + writer
		}
		registry[key] = owed
		reviewed = append(reviewed, key)
	}
	if got := killPointViolations(t, module, areas, registry, reviewed); !slices.Equal(got, []string{valued}) {
		t.Fatalf("a registry naming every write right reports %q", got)
	}
}

// standardSources type-checks the standard library once for every run of the
// rule, its planted modules included.
var standardSources = sync.OnceValue(func() types.Importer {
	return importer.ForCompiler(token.NewFileSet(), "source", nil)
})

// killPointViolations names every writer of the areas the registry does not
// judge, every entry naming no writer, every entry whose kill points do not
// exist or are not its own, every owed entry not reviewed or not specific, and
// every durable method taken as a value.
func killPointViolations(t *testing.T, root fs.FS, areas []durableArea, registry map[string]string, reviewedOwed []string) []string {
	t.Helper()
	golden, err := fs.ReadFile(root, killPointsGolden)
	if err != nil {
		t.Fatal(err)
	}
	var points []string
	for _, line := range strings.Split(string(golden), "\n") {
		if point, indented := strings.CutPrefix(line, "  "); indented {
			points = append(points, point)
		}
	}
	platform := build.Default
	platform.GOOS, platform.GOARCH, platform.CgoEnabled = "linux", "amd64", false
	platform.JoinPath = path.Join
	platform.OpenFile = func(name string) (io.ReadCloser, error) { return root.Open(name) }
	loader := newRequestLoader(t, root, moduleDeclaration(t, root), productionGoFiles(t, root), platform)
	loader.standard = standardSources()
	var found []string
	writers := map[string]*writerFacts{}
	for _, area := range areas {
		facts, misuses := durableWriters(t, loader, area)
		found = append(found, misuses...)
		for key, fact := range facts {
			writers[key] = fact
		}
	}
	for key := range writers {
		if _, registered := registry[key]; !registered {
			found = append(found, key+" makes a durable write with no kill point: register it in killPointRegistry")
		}
	}
	tests := testIndex{root: root, loader: loader, platform: platform, checked: map[string]*testPackage{}}
	claims := map[string][]string{}
	for key, judged := range registry {
		writer, known := writers[key]
		owed, isOwed := strings.CutPrefix(judged, "owed: ")
		switch {
		case !known:
			found = append(found, key+" is registered but makes no durable write: remove its entry")
		case isOwed:
			if !slices.Contains(reviewedOwed, key) {
				found = append(found, key+" is owed a kill point but is not in reviewedOwedKillPoints: review it")
			}
			if vagueOwed(owed) {
				found = append(found, key+" is owed a kill point for a vague reason: name what no kill reaches")
			}
		case strings.HasPrefix(judged, "Test"):
			switch named, defined := tests.reaches(t, judged); {
			case !defined:
				found = append(found, key+" names "+judged+", which no test defines")
			case !named.judges(writer, loader.modulePath):
				found = append(found, key+" names "+judged+", which never reaches it")
			}
		default:
			pattern, err := regexp.Compile(judged)
			if err != nil {
				found = append(found, key+" names `"+judged+"`, which does not compile")
				continue
			}
			if !strings.HasPrefix(judged, "^") || !strings.HasSuffix(judged, "#") {
				found = append(found, key+" names `"+judged+"`, which does not span a whole kill point name from ^ to #")
			}
			verbs := set{}
			for _, point := range points {
				if pattern.MatchString(point) {
					verbs[strings.Fields(point)[0]] = true
					claims[point] = append(claims[point], key)
				}
			}
			switch {
			case len(verbs) == 0:
				found = append(found, key+" names `"+judged+"`, which no reviewed kill point matches")
			case len(verbs) > 1:
				found = append(found, key+" names `"+judged+"`, which matches kill points of more than one write: name its own")
			}
		}
	}
	found = append(found, sharedClaims(points, claims, writers)...)
	for _, key := range reviewedOwed {
		if !strings.HasPrefix(registry[key], "owed: ") {
			found = append(found, key+" is listed as owed but its entry is not owed: remove it from reviewedOwedKillPoints")
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// sharedClaims names every pair of writers whose patterns match a common kill
// point and that are not related: neither reaches the other, they reach no
// common writer and they write no common target.
func sharedClaims(points []string, claims map[string][]string, writers map[string]*writerFacts) []string {
	var found []string
	for _, point := range points {
		claimed := slices.Clone(claims[point])
		slices.Sort(claimed)
		claimed = slices.Compact(claimed)
		for i, first := range claimed {
			for _, second := range claimed[i+1:] {
				if !writers[first].reach.overlaps(writers[second].reach) {
					found = append(found, first+" and "+second+" both match kill point "+strings.SplitN(point, "#", 2)[0]+": make each pattern name its own write")
				}
			}
		}
	}
	return found
}

func vagueOwed(reason string) bool {
	words := strings.Fields(strings.ToLower(reason))
	if len(words) < 5 {
		return true
	}
	return slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains(vagueOwedWords, strings.Trim(word, ".,;:"))
	})
}

// writerFacts is what the rule knows of one writer: the writers a test may
// reach it by (itself and the writers that reach it), what it reaches (itself,
// the writers it calls and the targets of its writes), and its package.
type writerFacts struct {
	reachers []*declaration
	reach    set
	pkg      *types.Package
}

type set map[string]bool

func (s set) overlaps(other set) bool {
	for key := range s {
		if other[key] {
			return true
		}
	}
	return false
}

// declaration is one production function or package value of an area.
type declaration struct {
	key, file, name string
	// qualified is "<package path>.<function>", as a test reaches it.
	qualified string
	// receiver is a method's receiver type, nil for a function or value.
	receiver types.Type
	direct   bool
	targets  []string
	uses     []types.Object
	callees  []*declaration
}

// durableWriters returns the area's writers, keyed as the registry keys them,
// and every durable method the area takes as a value. It type-checks the area
// for linux/amd64, so a call resolves to the declaration it names, and a call
// through an interface to every method of the area that implements it.
func durableWriters(t *testing.T, loader *requestLoader, area durableArea) (map[string]*writerFacts, []string) {
	t.Helper()
	files := loader.sources[area.dir]
	if len(files) == 0 {
		t.Fatalf("%s has no production source", area.dir)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	config := types.Config{Importer: loader, Error: func(error) {}, FakeImportC: true}
	pkg, _ := config.Check(path.Join(loader.modulePath, area.dir), loader.fset, files, info)
	declared := map[types.Object]*declaration{}
	var declarations []*declaration
	var misuses []string
	for _, file := range files {
		name := path.Base(loader.fset.Position(file.Pos()).Filename)
		imported := map[string]bool{}
		for _, spec := range file.Imports {
			local := path.Base(strings.Trim(spec.Path.Value, `"`))
			if spec.Name != nil {
				local = spec.Name.Name
			}
			imported[local] = true
		}
		embedding := embeddingStructs(file)
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil || delegates(decl, embedding, area.methods) {
					continue
				}
				d := &declaration{file: name, name: decl.Name.Name, key: area.name + "/" + name + ":" + functionName(decl)}
				d.qualified = pkg.Path() + "." + functionName(decl)
				object := info.Defs[decl.Name]
				if function, ok := object.(*types.Func); ok && function.Signature().Recv() != nil {
					d.receiver = function.Signature().Recv().Type()
					if pointer, ok := d.receiver.(*types.Pointer); ok {
						d.receiver = pointer.Elem()
					}
				}
				misuses = append(misuses, d.inspect(decl.Body, info, imported, area)...)
				declarations = append(declarations, d)
				if object != nil {
					declared[object] = d
				}
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					value, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, ident := range value.Names {
						d := &declaration{file: name, name: ident.Name, key: area.name + "/" + name + ":" + ident.Name}
						for _, expression := range value.Values {
							misuses = append(misuses, d.inspect(expression, info, imported, area)...)
						}
						declarations = append(declarations, d)
						if object := info.Defs[ident]; object != nil {
							declared[object] = d
						}
					}
				}
			}
		}
	}
	methods := map[string][]*declaration{}
	for _, d := range declarations {
		if d.receiver != nil {
			methods[d.name] = append(methods[d.name], d)
		}
	}
	for _, d := range declarations {
		for _, object := range d.uses {
			if callee, found := declared[object]; found {
				d.callees = append(d.callees, callee)
				continue
			}
			function, ok := object.(*types.Func)
			if !ok || function.Signature().Recv() == nil {
				continue
			}
			contract, ok := function.Signature().Recv().Type().Underlying().(*types.Interface)
			if !ok {
				continue
			}
			for _, method := range methods[function.Name()] {
				if types.Implements(method.receiver, contract) || types.Implements(types.NewPointer(method.receiver), contract) {
					d.callees = append(d.callees, method)
				}
			}
		}
	}
	writes := map[*declaration]bool{}
	for _, d := range declarations {
		writes[d] = d.direct
	}
	for changed := true; changed; {
		changed = false
		for _, d := range declarations {
			if !writes[d] && slices.ContainsFunc(d.callees, func(callee *declaration) bool { return writes[callee] }) {
				writes[d], changed = true, true
			}
		}
	}
	registers := func(d *declaration) bool {
		return writes[d] && (len(area.files) == 0 || slices.Contains(area.files, d.file))
	}
	facts := map[string]*writerFacts{}
	for _, d := range declarations {
		if !registers(d) {
			continue
		}
		reach := set{}
		var walk func(*declaration)
		walk = func(current *declaration) {
			if reach[current.key] {
				return
			}
			reach[current.key] = true
			for _, target := range current.targets {
				reach["target "+target] = true
			}
			for _, callee := range current.callees {
				if registers(callee) {
					walk(callee)
				}
			}
		}
		walk(d)
		facts[d.key] = &writerFacts{reachers: []*declaration{d}, reach: reach, pkg: pkg}
	}
	for _, d := range declarations {
		if !registers(d) {
			continue
		}
		for _, caller := range declarations {
			if caller != d && registers(caller) && facts[caller.key].reach[d.key] {
				facts[d.key].reachers = append(facts[d.key].reachers, caller)
			}
		}
	}
	return facts, misuses
}

// inspect records whether node writes directly, the targets of its durable
// method calls and the objects it refers to, and returns every durable method
// it takes as a value.
func (d *declaration) inspect(node ast.Node, info *types.Info, imported map[string]bool, area durableArea) []string {
	called := map[*ast.SelectorExpr]bool{}
	var misuses []string
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CallExpr:
			selector, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			called[selector] = true
			if pkg, named := selector.X.(*ast.Ident); named && imported[pkg.Name] {
				if slices.Contains(area.calls[pkg.Name], selector.Sel.Name) || creates(selector.Sel.Name, node) {
					d.direct = true
				}
			} else if slices.Contains(area.methods, selector.Sel.Name) {
				d.direct = true
				if len(node.Args) > 1 {
					d.targets = append(d.targets, types.ExprString(node.Args[1]))
				}
			}
		case *ast.SelectorExpr:
			if pkg, named := node.X.(*ast.Ident); named && imported[pkg.Name] {
				return true
			}
			if !called[node] && slices.Contains(area.methods, node.Sel.Name) {
				d.direct = true
				misuses = append(misuses, d.key+" takes the durable write "+node.Sel.Name+" as a value: call it where it writes")
			}
		case *ast.Ident:
			if object := info.Uses[node]; object != nil {
				d.uses = append(d.uses, object)
			}
		}
		return true
	})
	return misuses
}

// creates reports whether a call opens a file with a creating flag.
func creates(name string, call *ast.CallExpr) bool {
	if !strings.HasPrefix(name, "Open") {
		return false
	}
	found := false
	for _, argument := range call.Args {
		ast.Inspect(argument, func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && ident.Name == "O_CREAT" {
				found = true
			}
			return !found
		})
	}
	return found
}

// embeddingStructs names, for every struct type of the file, the types it
// embeds.
func embeddingStructs(file *ast.File) map[string][]string {
	embedding := map[string][]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.TypeSpec)
		if !ok {
			return true
		}
		structure, ok := spec.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, field := range structure.Fields.List {
			if len(field.Names) != 0 {
				continue
			}
			typ := field.Type
			if star, pointer := typ.(*ast.StarExpr); pointer {
				typ = star.X
			}
			switch typ := typ.(type) {
			case *ast.Ident:
				embedding[spec.Name.Name] = append(embedding[spec.Name.Name], typ.Name)
			case *ast.SelectorExpr:
				embedding[spec.Name.Name] = append(embedding[spec.Name.Name], typ.Sel.Name)
			}
		}
		return false
	})
	return embedding
}

// delegates reports whether a durable method only returns the same method of
// the value its struct embeds, called on its own parameters in order.
func delegates(function *ast.FuncDecl, embedding map[string][]string, methods []string) bool {
	if function.Recv == nil || len(function.Recv.List) != 1 || len(function.Recv.List[0].Names) != 1 || !slices.Contains(methods, function.Name.Name) {
		return false
	}
	receiver := function.Recv.List[0].Names[0].Name
	typ := function.Recv.List[0].Type
	if star, pointer := typ.(*ast.StarExpr); pointer {
		typ = star.X
	}
	named, ok := typ.(*ast.Ident)
	if !ok || len(function.Body.List) != 1 {
		return false
	}
	ret, ok := function.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	var parameters []string
	for _, field := range function.Type.Params.List {
		for _, name := range field.Names {
			parameters = append(parameters, name.Name)
		}
	}
	durable, delegated := 0, false
	ast.Inspect(ret.Results[0], func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !slices.Contains(methods, selector.Sel.Name) {
			return true
		}
		durable++
		inner, ok := selector.X.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != function.Name.Name || !slices.Contains(embedding[named.Name], inner.Sel.Name) {
			return true
		}
		if base, ok := inner.X.(*ast.Ident); !ok || base.Name != receiver || len(call.Args) != len(parameters) {
			return true
		}
		for i, argument := range call.Args {
			if ident, ok := argument.(*ast.Ident); !ok || ident.Name != parameters[i] {
				return true
			}
		}
		delegated = true
		return true
	})
	return durable == 1 && delegated
}

func functionName(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return function.Name.Name
	}
	receiver := function.Recv.List[0].Type
	if star, pointer := receiver.(*ast.StarExpr); pointer {
		receiver = star.X
	}
	if generic, indexed := receiver.(*ast.IndexExpr); indexed {
		receiver = generic.X
	}
	if named, ok := receiver.(*ast.Ident); ok {
		return named.Name + "." + function.Name.Name
	}
	return function.Name.Name
}

// testIndex finds a Test function under internal/ and what it reaches: every
// function and method it calls, directly or through the functions its own
// package's test files declare, type-checked for linux/amd64.
type testIndex struct {
	root      fs.FS
	loader    *requestLoader
	platform  build.Context
	locations map[string][]string
	checked   map[string]*testPackage
}

type testPackage struct {
	info      *types.Info
	functions map[types.Object]*ast.FuncDecl
	tests     map[string]*ast.FuncDecl
}

// testReach is what one test reaches: functions and methods of concrete
// types by "<package path>.<function>", and the methods of the module's
// interfaces it calls.
type testReach struct {
	concrete   set
	interfaces []*types.Func
}

// reaches returns what the named test reaches and whether any test file under
// internal/ defines it.
func (x *testIndex) reaches(t *testing.T, test string) (testReach, bool) {
	t.Helper()
	if x.locations == nil {
		x.locations = map[string][]string{}
		defined := regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]+)\(`)
		err := fs.WalkDir(x.root, "internal", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(name, "_test.go") {
				return err
			}
			data, err := fs.ReadFile(x.root, name)
			if err != nil {
				return err
			}
			for _, match := range defined.FindAllSubmatch(data, -1) {
				x.locations[string(match[1])] = append(x.locations[string(match[1])], path.Dir(name))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	dirs := x.locations[test]
	reach := testReach{concrete: set{}}
	for _, dir := range slices.Compact(slices.Sorted(slices.Values(dirs))) {
		pkg := x.check(t, dir)
		visited := map[*ast.FuncDecl]bool{}
		var walk func(*ast.FuncDecl)
		walk = func(function *ast.FuncDecl) {
			if visited[function] {
				return
			}
			visited[function] = true
			ast.Inspect(function.Body, func(node ast.Node) bool {
				ident, ok := node.(*ast.Ident)
				if !ok {
					return true
				}
				object := pkg.info.Uses[ident]
				if declared, found := pkg.functions[object]; found {
					walk(declared)
				}
				if called, ok := object.(*types.Func); ok && called.Pkg() != nil {
					reach.add(called)
				}
				return true
			})
		}
		if function, found := pkg.tests[test]; found {
			walk(function)
		}
	}
	return reach, len(dirs) != 0
}

func (r *testReach) add(called *types.Func) {
	receiver := called.Signature().Recv()
	if receiver == nil {
		r.concrete[called.Pkg().Path()+"."+called.Name()] = true
		return
	}
	typ := receiver.Type()
	if pointer, ok := typ.(*types.Pointer); ok {
		typ = pointer.Elem()
	}
	named, ok := typ.(*types.Named)
	if !ok {
		return
	}
	if types.IsInterface(named) {
		r.interfaces = append(r.interfaces, called)
		return
	}
	r.concrete[called.Pkg().Path()+"."+named.Obj().Name()+"."+called.Name()] = true
}

// judges reports whether the test reaches the writer or a writer that reaches
// it: by its function, or by a method of one of the module's interfaces the
// writer's type implements.
func (r testReach) judges(writer *writerFacts, modulePath string) bool {
	for _, candidate := range writer.reachers {
		if r.concrete[candidate.qualified] {
			return true
		}
		if candidate.receiver == nil {
			continue
		}
		for _, method := range r.interfaces {
			if method.Name() != candidate.name || !strings.HasPrefix(method.Pkg().Path(), modulePath+"/") {
				continue
			}
			if contract := writer.lookupInterface(method); contract != nil && (types.Implements(candidate.receiver, contract) || types.Implements(types.NewPointer(candidate.receiver), contract)) {
				return true
			}
		}
	}
	return false
}

// lookupInterface finds, in the writer's own type-check, the interface that
// declares method, so the writer's type can be compared with it.
func (w *writerFacts) lookupInterface(method *types.Func) *types.Interface {
	typ := method.Signature().Recv().Type()
	named, ok := typ.(*types.Named)
	if !ok {
		return nil
	}
	scopes := []*types.Package{w.pkg}
	scopes = append(scopes, w.pkg.Imports()...)
	for _, pkg := range scopes {
		if pkg.Path() != named.Obj().Pkg().Path() {
			continue
		}
		if object, ok := pkg.Scope().Lookup(named.Obj().Name()).(*types.TypeName); ok {
			contract, _ := object.Type().Underlying().(*types.Interface)
			return contract
		}
	}
	return nil
}

// check type-checks the production and in-package test files of dir.
func (x *testIndex) check(t *testing.T, dir string) *testPackage {
	t.Helper()
	if pkg, checked := x.checked[dir]; checked {
		return pkg
	}
	files := slices.Clone(x.loader.sources[dir])
	name := ""
	if len(files) != 0 {
		name = files[0].Name.Name
	}
	entries, err := fs.ReadDir(x.root, dir)
	if err != nil {
		t.Fatal(err)
	}
	var tests []*ast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		if matched, err := x.platform.MatchFile(dir, entry.Name()); err != nil {
			t.Fatal(err)
		} else if !matched {
			continue
		}
		data, err := fs.ReadFile(x.root, path.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(x.loader.fset, path.Join(dir, entry.Name()), data, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if name == "" {
			name = file.Name.Name
		}
		if file.Name.Name == name {
			tests = append(tests, file)
		}
	}
	pkg := &testPackage{
		info:      &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}},
		functions: map[types.Object]*ast.FuncDecl{},
		tests:     map[string]*ast.FuncDecl{},
	}
	config := types.Config{Importer: x.loader, Error: func(error) {}, FakeImportC: true}
	_, _ = config.Check(path.Join(x.loader.modulePath, dir), x.loader.fset, append(files, tests...), pkg.info)
	for _, file := range tests {
		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			if object := pkg.info.Defs[function.Name]; object != nil {
				pkg.functions[object] = function
			}
			if function.Recv == nil && strings.HasPrefix(function.Name.Name, "Test") {
				pkg.tests[function.Name.Name] = function
			}
		}
	}
	x.checked[dir] = pkg
	return pkg
}
