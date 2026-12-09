package operationstore

import (
	"context"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type UpdateReader interface {
	LineageReader
	BlockStates(context.Context, string, reconciliation.Plan) (reconciliation.BlockStates, error)
}

// LineageReader reads the frozen operation and plan.
type LineageReader interface {
	ReadOperation(context.Context, string) (Operation, error)
	ReadPlan(context.Context, string) (reconciliation.Plan, error)
}

type Entry struct {
	Name      string
	Directory bool
	Size      int64
	Modified  time.Time
}

// Area is a held, uninterpreted Workspace subtree for operation records or logs.
// Read reports absence separately from an I/O error so recovery can use missing evidence.
type Area interface {
	ContextOwnershipID() string
	Read(ctx context.Context, path string, maximum int) ([]byte, bool, error)
	Entries(ctx context.Context, path string) ([]Entry, error)
	Usage(ctx context.Context) (entries int, bytes int64, err error)
	// EnsureDirectory makes a directory and each newly created parent durable.
	EnsureDirectory(ctx context.Context, path string) error
	// WriteExclusive refuses an existing destination. On success the file
	// and its directory entry are durable.
	WriteExclusive(ctx context.Context, path string, data []byte) error
	// Replace atomically and durably publishes over exactly expected bytes.
	// A nil expectation requires the destination to be absent.
	Replace(ctx context.Context, path string, data, expected []byte) error
	// Append makes the appended bytes and any new log name durable on success.
	// An interrupted append can leave a partial tail. Logs are never evidence.
	Append(ctx context.Context, path string, data []byte) error
	// RemoveDirectory removes one empty directory, durably when it returns. It
	// refuses a directory that holds anything, a record and the area itself,
	// and a directory that is already absent is removed.
	RemoveDirectory(ctx context.Context, path string) error
	// RemoveRecord removes one record while it holds exactly expected, durably
	// when it returns, and leaves the directories above it. It refuses a
	// directory and a record holding other bytes, and a record that is already
	// absent is removed.
	RemoveRecord(ctx context.Context, path string, expected []byte) error
	// Location reports where this subtree is on the host, so a human result can
	// name a log an operator is able to open while it is still being written.
	// It is presentation material only: nothing resolves a path through it, and
	// an implementation with no host location reports the empty string.
	Location() string
	// Reference is this subtree's slash-separated path relative to the root
	// it lies under, the log root for a log area, which is how a structured
	// result names a log. Like Location it is presentation material only, and
	// an implementation that cannot place the subtree under its root reports
	// the empty string.
	Reference() string
}

// JournalLiveness holds an admission for its command and tests, under the journal lock, whether one does.
type JournalLiveness interface {
	HoldRecord(ctx context.Context, target string) (func(), error)
	RecordHeld(ctx context.Context, target string) (bool, error)
}

// LogRetention maintains logs after index publication. Its best-effort changes do not affect registration.
type LogRetention interface {
	Retain(ctx context.Context, keep []string)
	MarkCurrent(ctx context.Context, id string)
	Release(ctx context.Context, ids []string)
}
