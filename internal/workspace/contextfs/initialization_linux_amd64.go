//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"syscall"

	"github.com/crmarques/bootwright/internal/workspace/contextfs/kernel"

	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

func (t *transaction) Reserve(ctx context.Context, name, environment string, config []byte) (contexts.Record, error) {
	if err := t.writable(ctx); err != nil {
		return contexts.Record{}, err
	}
	if !contextName(name) || environment != "" && (!canonicalPath(environment) || beneath(environment, t.root.Path)) || len(config) == 0 || len(config) > maxRecord {
		return contexts.Record{}, state("context reservation request is invalid")
	}
	configuration, err := contexts.ParseConfiguration(name, config)
	if err != nil {
		return contexts.Record{}, err
	}
	if !bytes.Equal(configuration.Canonical(), config) {
		return contexts.Record{}, state("context configuration is not canonical")
	}
	record, fresh, err := t.reserveContextName(ctx, name, environment, configuration.SecretStore.Type)
	if err != nil {
		return contexts.Record{}, err
	}
	dir, err := t.openContextReservation(ctx, record, fresh)
	if err != nil {
		if ctx.Err() != nil {
			return contexts.Record{}, ctx.Err()
		}
		return contexts.Record{}, initializationDamage(name, err)
	}
	defer dir.File.Close()
	if err := verifyContextLayout(ctx, dir); err != nil {
		return contexts.Record{}, err
	}
	if record.DirectoryInode == 0 {
		if err := t.store.syncDirectory(ctx, t.container); err != nil {
			return contexts.Record{}, err
		}
		record.DirectoryDevice = uint64(dir.Identity.Dev)
		record.DirectoryInode = dir.Identity.Ino
		record.DirectoryBirth, err = directoryBirthOf(dir)
		if err != nil {
			return contexts.Record{}, err
		}
		registry := cloneRegistry(t.registry)
		for i := range registry.Contexts {
			if registry.Contexts[i].Name == record.Name {
				registry.Contexts[i] = record
			}
		}
		if err := t.save(ctx, registry); err != nil {
			return contexts.Record{}, err
		}
	}
	if err := t.populateContextReservation(ctx, dir, config); err != nil {
		return contexts.Record{}, err
	}
	return record, nil
}

func (t *transaction) reserveContextName(ctx context.Context, name, environment, secretStoreType string) (contexts.Record, bool, error) {
	var record contexts.Record
	for _, existing := range t.registry.Contexts {
		if existing.Name == name {
			record = existing
			break
		}
	}
	if record.Name != "" {
		if record.Mode != contexts.Initializing || record.SecretStoreType != secretStoreType {
			return contexts.Record{}, false, state("context name is already reserved")
		}
		if err := t.syncIntent(ctx); err != nil {
			return contexts.Record{}, false, err
		}
		return record, false, nil
	}
	if len(t.registry.Contexts) >= maxContexts {
		return contexts.Record{}, false, state("active context limit exceeded")
	}
	if t.container == nil {
		container, err := kernel.OpenDirectory(t.root, "contexts")
		if err != nil && !errors.Is(err, syscall.ENOENT) {
			return contexts.Record{}, false, err
		}
		t.container = container
	}
	if t.container != nil && !absentWithin(t.container, name) {
		return contexts.Record{}, false, contexts.StateErrorWithRemediation("context "+name+" already has a directory that cannot be adopted",
			"have the administrator isolate contexts/"+name+" without deleting its contents, then repeat bootwright context init --name "+name)
	}
	if _, err := directoryBirthOf(t.root); err != nil {
		return contexts.Record{}, false, err
	}
	owner, err := t.allocateOwnershipID()
	if err != nil {
		return contexts.Record{}, false, err
	}
	registry := cloneRegistry(t.registry)
	record = contexts.Record{Name: name, OwnershipID: owner, EnvironmentDirectory: environment, Mode: contexts.Initializing, SecretStoreType: secretStoreType}
	registry.Contexts = append(registry.Contexts, record)
	if err := t.save(ctx, registry); err != nil {
		return contexts.Record{}, false, err
	}
	if err := t.store.checkpoint(ctx, checkpointAfterContextReservation); err != nil {
		return contexts.Record{}, false, err
	}
	return record, true, nil
}

func (t *transaction) allocateOwnershipID() (string, error) {
	for range 16 {
		owner, err := t.store.candidate("ctx-")
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(t.registry.Contexts, func(record contexts.Record) bool { return record.OwnershipID == owner }) {
			return owner, nil
		}
	}
	return "", state("context ownership identity exhausted its allocation attempts")
}

func (t *transaction) openContextReservation(ctx context.Context, record contexts.Record, fresh bool) (*directory, error) {
	if t.container == nil {
		container, err := t.store.ensureDirectory(ctx, t.root, "contexts")
		if err != nil {
			return nil, err
		}
		t.container = container
	}
	if err := t.collectInitializationStages(ctx, record); err != nil {
		return nil, err
	}
	dir, err := kernel.OpenDirectory(t.container, record.Name)
	if errors.Is(err, syscall.ENOENT) && record.DirectoryInode == 0 {
		return t.createContextDirectory(ctx, record)
	}
	if err != nil {
		return nil, err
	}
	if fresh {
		dir.File.Close()
		return nil, state("context directory already exists and cannot be adopted")
	}
	if record.DirectoryInode != 0 && !recordedDirectory(dir, record.DirectoryInode, record.DirectoryBirth) {
		dir.File.Close()
		return nil, state("initializing context directory was replaced")
	}
	if err := verifyReservation(ctx, dir, record); err != nil {
		dir.File.Close()
		return nil, err
	}
	return dir, nil
}

func (t *transaction) createContextDirectory(ctx context.Context, record contexts.Record) (*directory, error) {
	name := record.Name
	stageName, err := t.store.candidate(initializationStagePrefix(record))
	if err != nil {
		return nil, err
	}
	dir, err := t.store.newDirectory(ctx, t.container, stageName)
	if err != nil {
		return nil, err
	}
	defer dir.File.Close()
	if _, err := t.store.newDirectoryBirth(ctx, dir); err != nil {
		return nil, err
	}
	if err := t.store.checkpoint(ctx, checkpointAfterContextDirectory); err != nil {
		return nil, err
	}
	runtime, makeErr := t.store.newDirectory(ctx, dir, "state")
	if makeErr == nil {
		data, _ := encodeRecord(reservation{Version: ReservationVersion, Name: name, OwnershipID: record.OwnershipID}, maxRecord)
		// The registry does not yet record this directory's identity, so
		// only its reservation lets a retry attribute it and record the
		// identity deletion requires: an interrupted write keeps it.
		_, makeErr = t.store.writeExclusiveIdentity(ctx, runtime, "reservation.json", data, true)
		runtime.File.Close()
	}
	if makeErr != nil {
		return nil, makeErr
	}
	if err := t.store.checkpoint(ctx, checkpointBeforeContextPublish); err != nil {
		return nil, err
	}
	if err := dir.Verify(); err != nil {
		return nil, err
	}
	if err := renameNoReplaceAt(t.container, stageName, name); err != nil {
		return nil, err
	}
	if err := t.store.checkpoint(ctx, checkpointAfterContextPublish); err != nil {
		return nil, err
	}
	published, err := kernel.OpenDirectory(t.container, name)
	if err != nil {
		return nil, err
	}
	if !kernel.SameIdentity(dir.Identity, published.Identity) {
		published.File.Close()
		return nil, state("initializing context directory changed during publication")
	}
	if err := verifyReservation(ctx, published, record); err != nil {
		published.File.Close()
		return nil, err
	}
	if err := t.store.syncDirectory(ctx, t.container); err != nil {
		published.File.Close()
		return nil, err
	}
	return published, nil
}

func (t *transaction) populateContextReservation(ctx context.Context, dir *directory, config []byte) error {
	existing, err := readBounded(ctx, dir, "context.yaml", maxRecord, true)
	if errors.Is(err, syscall.ENOENT) {
		err = t.store.writeExclusive(ctx, dir, "context.yaml", config)
	} else if err == nil && !bytes.Equal(existing, config) {
		err = state("initializing context configuration does not match this retry")
	}
	if err != nil {
		return err
	}
	for _, name := range []string{"desired-state", "secrets"} {
		child, err := t.store.ensureDirectory(ctx, dir, name)
		if err != nil {
			return err
		}
		if name == "desired-state" {
			revisions, err := t.store.ensureDirectory(ctx, child, "revisions")
			if err != nil {
				child.File.Close()
				return err
			}
			revisions.File.Close()
		}
		child.File.Close()
	}
	runtime, err := kernel.OpenDirectory(dir, "state")
	if err != nil {
		return err
	}
	defer runtime.File.Close()
	evidence := []byte(pristineMutation)
	old, err := readBounded(ctx, runtime, "mutation.json", maxRecord, true)
	if errors.Is(err, syscall.ENOENT) {
		err = t.store.writeExclusive(ctx, runtime, "mutation.json", evidence)
	} else if err == nil && !bytes.Equal(old, evidence) {
		err = state("initializing context mutation evidence is not pristine")
	}
	return err
}

func (t *transaction) Configuration(ctx context.Context, name string) ([]byte, error) {
	if err := t.available(ctx); err != nil {
		return nil, err
	}
	dir, err := t.contextDirectory(ctx, name)
	if err != nil {
		return nil, err
	}
	defer dir.File.Close()
	record, err := t.record(name)
	if err != nil {
		return nil, err
	}
	if err := verifyReservation(ctx, dir, record); err != nil {
		return nil, err
	}
	data, err := readBounded(ctx, dir, "context.yaml", maxRecord, true)
	if err != nil {
		return nil, err
	}
	parsed, err := contexts.ParseConfiguration(record.Name, data)
	if err != nil || !bytes.Equal(data, parsed.Canonical()) || parsed.SecretStore.Type != record.SecretStoreType {
		return nil, state("persisted context configuration is inconsistent")
	}
	return data, nil
}

func (t *transaction) InitializeSecrets(ctx context.Context, id string, callback func(secretstore.Area) error) error {
	if err := t.writable(ctx); err != nil {
		return err
	}
	if callback == nil {
		return state("secret initialization callback is missing")
	}
	record, err := t.record(id)
	if err != nil {
		return err
	}
	if record.Mode != contexts.Initializing {
		return state("secret initialization requires an initializing context")
	}
	if _, err := t.MutationState(ctx, id); err != nil {
		return err
	}
	dir := t.leases[id]
	area := &secretArea{store: t.store, root: t.root, context: dir, expected: t.expected, token: secretContext(record), active: true, mutable: make(map[string]secretExpectation)}
	defer func() {
		area.close()
		if area.secrets != nil {
			area.secrets.File.Close()
		}
	}()
	area.secrets, err = kernel.OpenDirectory(dir, "secrets")
	if err != nil {
		return err
	}
	if _, _, err := area.scan(ctx); err != nil {
		return err
	}
	return callback(area)
}
