package secretstore

import (
	"context"

	"github.com/crmarques/bootwright/internal/secrets"
)

// Workspace provides a coherent input snapshot and confines every store effect
// to its context. Mutate holds the root lock followed by the context lease.
type Workspace interface {
	SecretContext(context.Context, string) (ContextSnapshot, error)
	ReadSecrets(context.Context, Context, func(Area) error) error
	MutateSecrets(context.Context, Context, func(Area) error) error
}

// Area is valid only during its Workspace callback. Paths contain at most two
// safe segments. Implementations bound enumeration to 32768 entries and total
// physical bytes to 256 MiB. Read-only areas refuse every mutation.
type Area interface {
	Read(context.Context, string, int) ([]byte, bool, error)
	// ReadMutable remembers the opened inode and bytes (or verified absence).
	// Replace requires that same identity, not only equal content.
	ReadMutable(context.Context, string, int) ([]byte, bool, error)
	Entries(context.Context, string) ([]Entry, error)
	EnsureDirectory(context.Context, string) error
	// WriteExclusive reserves the final path before streaming. Backends use it
	// only for artifacts whose names are attributable during crash recovery and
	// remain hidden until a later selector publication.
	WriteExclusive(context.Context, string, []byte) error
	Replace(ctx context.Context, path string, replacement, expected []byte) (Outcome, error)
	// Prune removes only previously observed files or empty directories after
	// verifying and synchronizing the exact current store.json. It may run
	// before publication writes or after a durably committed store replacement;
	// uncertain publication and read-only access refuse cleanup. General writes
	// remain forbidden after store publication.
	Prune(ctx context.Context, expectedStore []byte, paths []string) error
	// PruneUnpublished removes attributable unpublished artifacts only while
	// store.json remains absent. Guards are exact prior ReadMutable snapshots
	// of 1..8 root files, bounded to 8 MiB together, synchronized before cleanup
	// and revalidated at every removal. Guard files cannot be cleanup targets.
	PruneUnpublished(ctx context.Context, guards []RecordExpectation, paths []string) error
	// SyncFile establishes file and parent durability only for the exact object
	// previously observed by Entries or ReadMutable. Read-only access and
	// committed or uncertain metadata publication refuse this effect.
	SyncFile(context.Context, string) error
	Sync(context.Context, string) error
}

// SessionMaterial is an invocation-owned, non-serializable unlock capability.
// No raw credential is carried by a command request, selector, or result.
type SessionMaterial interface{ Close() error }

type SessionMaterialSource interface {
	Acquire(context.Context, Context, Selection, []SessionRequirement) (SessionMaterial, error)
}

type SecretStoreImplementation interface {
	Backend() string
	Selection() Selection
	Requirements() []SessionRequirement
	// Initialize may resume attributable initialization or finish cleanup of
	// authenticated published state. Unknown nonempty state is never an
	// uninitialized store.
	Initialize(context.Context, Context, Area, SessionMaterial) (StoreSession, error)
	Open(context.Context, Context, Area, Selector, SessionMaterial) (StoreSession, error)
}

// StoreSession has read-only queries and atomic mutations within a selected backend.
type StoreSession interface {
	Inspect(context.Context) (Snapshot, error)
	Verify(context.Context) error
	Read(context.Context, string) (secrets.Material, error)
	PutBatch(context.Context, []Put) ([]Version, error)
	Delete(context.Context, string) (bool, error)
	Bind(context.Context, []BoundInput) (Binding, error)
	Reopen(context.Context, string) ([]BoundMaterial, error)
	Release(context.Context, string) (bool, error)
	Rotate(context.Context) (string, error)
	// Produce keeps one block's outputs in one publication. An output whose
	// bytes equal its entry's changes nothing but a proved capture's clearing
	// of the entry's unproved mark; different bytes replace the entry's
	// version, and the block's entries of other names stay. An unproved
	// output never replaces an entry that exists.
	Produce(ctx context.Context, block string, outputs []ProducedInput) ([]Produced, error)
	// WithdrawBlocks removes every produced entry of the named blocks in one
	// publication, and reports false without publishing when there is none.
	WithdrawBlocks(context.Context, []string) (bool, error)
	Discard(ctx context.Context, block, name string) (bool, error)
	ReadProduced(ctx context.Context, block, name string) (ProducedMaterial, bool, error)
	Close() error
}

// ReservationTrimmer retires version IDs absent from authenticated store metadata
// after lifecycle proves that the complete prior operation lineage is gone.
type ReservationTrimmer interface {
	TrimCompactedReservations(context.Context) (bool, error)
}

type Rebinder interface {
	Rebind(ctx context.Context, binding string, replacements []BoundInput) (Binding, error)
}

// Reselector makes the first matching retained version current by comparing material within the session.
type Reselector interface {
	Reselect(ctx context.Context, name string, candidates []string, material secrets.Material) (bool, error)
}

type ImplementationResolver interface {
	Types() []string
	Select(string) (SecretStoreImplementation, error)
	Reopen(string) (SecretStoreImplementation, error)
}
