//go:build !linux || !amd64

package contextfs

import (
	"context"
	"io"

	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactcatalog"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/managedos/media"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/logview"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/catalogpurge"
)

func unsupported(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return state("durable context storage requires qualified Linux/amd64")
}

func (*Store) ReadController(ctx context.Context, _ string, _ func(prerequisites.StorageView) error) error {
	return unsupported(ctx)
}

func (*Store) RebindController(ctx context.Context, _, _ evidence.InstalledHostIdentity) (prerequisites.RebindResult, error) {
	return prerequisites.RebindResult{}, unsupported(ctx)
}

func (*Store) Uninstall(ctx context.Context, _ func(prerequisites.UninstallTransaction) error) error {
	return unsupported(ctx)
}

func (*Store) CheckInputDirectory(ctx context.Context, _ string) error { return unsupported(ctx) }

func (*Store) CheckInputFile(ctx context.Context, _ string) error { return unsupported(ctx) }

func (*Store) View(ctx context.Context) (contexts.Registry, []contexts.Damage, error) {
	return contexts.Registry{}, nil, unsupported(ctx)
}

func (*Store) ReadInputs(ctx context.Context, _ string) (desiredstate.Sources, error) {
	return desiredstate.Sources{}, unsupported(ctx)
}

func (*Store) Transact(ctx context.Context, _ bool, _ []string, _ func(contexts.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) TransactDeletion(ctx context.Context, _ string, _ func(contexts.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) Inspect(ctx context.Context, _ string, _ func(contexts.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) SecretContext(ctx context.Context, _ string) (secretstore.ContextSnapshot, error) {
	return secretstore.ContextSnapshot{}, unsupported(ctx)
}

func (*Store) ReadSecrets(ctx context.Context, _ secretstore.Context, _ func(secretstore.Area) error) error {
	return unsupported(ctx)
}

func (*Store) MutateSecrets(ctx context.Context, _ secretstore.Context, _ func(secretstore.Area) error) error {
	return unsupported(ctx)
}

func (*Store) ReadHostKeys(ctx context.Context, _ string) ([]byte, error) {
	return nil, unsupported(ctx)
}

func (*Store) ReplaceHostKeys(ctx context.Context, _ string, _, _ []byte) error {
	return unsupported(ctx)
}

func (*Store) ReadMedia(ctx context.Context, _ func(media.View) error) error {
	return unsupported(ctx)
}

func (*Store) MutateMedia(ctx context.Context, _ func(media.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) ReadHistory(ctx context.Context, _, _ string, _ func(lifecycle.ContextIdentity, contexts.SelectionHistory, operationstore.Area, lifecycle.JournalRead) error) error {
	return unsupported(ctx)
}

func (*Store) ReadLifecycle(ctx context.Context, _ string, _ func(lifecycle.View) error) error {
	return unsupported(ctx)
}

func (*Store) CloseContextJournal(ctx context.Context, _ lifecycle.ContextIdentity, _ func(operationstore.Area) error) error {
	return unsupported(ctx)
}

func (*Store) RunLifecycle(ctx context.Context, _ string, _ func(lifecycle.RunView) error) error {
	return unsupported(ctx)
}

func (*Store) AdmitLifecycle(ctx context.Context, _ string, _ func(lifecycle.View) error, _ func(lifecycle.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) MutateLifecycle(ctx context.Context, _ string, _ func(lifecycle.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) AwaitLifecycle(ctx context.Context, _ string, _ func(lifecycle.Transaction) error) error {
	return unsupported(ctx)
}

func (*Store) ReadLogs(ctx context.Context, _ string, _ func(logview.View) error) error {
	return unsupported(ctx)
}

func (*Store) OpenRun(ctx context.Context, _, _ string) (logview.Stream, bool, error) {
	return nil, false, unsupported(ctx)
}

func (*Store) OpenSetup(ctx context.Context, _ string) (logview.Stream, bool, error) {
	return nil, false, unsupported(ctx)
}

func (*Store) Paths(ctx context.Context, _ string) ([]lifecycle.ContextPath, []diagnostics.Diagnostic, error) {
	return nil, nil, unsupported(ctx)
}

func (*Store) ReadSessionPolicy(ctx context.Context, _ string) ([]byte, error) {
	return nil, unsupported(ctx)
}

func (*Store) ReplaceSessionPolicy(ctx context.Context, _ contexts.Record, _ []byte) error {
	return unsupported(ctx)
}

func (*Store) RemoveSessionPolicy(ctx context.Context, _ contexts.Record, _ []byte) (bool, error) {
	return false, unsupported(ctx)
}

func (*Store) HoldSessionAdmission(ctx context.Context) (func(), error) {
	return nil, unsupported(ctx)
}

func (*Store) AddArtifact(ctx context.Context, _ artifactcatalog.Entry, _ io.Reader) (artifactcatalog.Entry, bool, error) {
	return artifactcatalog.Entry{}, false, unsupported(ctx)
}

func (*Store) ListArtifacts(ctx context.Context) ([]artifactcatalog.Row, error) {
	return nil, unsupported(ctx)
}

func (*Store) DeleteArtifact(ctx context.Context, _ artifactcatalog.Entry) error {
	return unsupported(ctx)
}

func (*Store) ResolveArtifact(ctx context.Context, _ string) (artifactcatalog.Entry, string, error) {
	return artifactcatalog.Entry{}, "", unsupported(ctx)
}

func (*Store) PlanCatalogPurge(ctx context.Context, _ catalogpurge.Kind, _ bool, _ catalogpurge.References) (catalogpurge.Plan, error) {
	return catalogpurge.Plan{}, unsupported(ctx)
}

func (*Store) CommitCatalogPurge(ctx context.Context, _ catalogpurge.Plan, _ catalogpurge.References) (int, error) {
	return 0, unsupported(ctx)
}
