//go:build linux && amd64

package contextfs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// A registry of any version but RegistryVersion is another build's, even one
// whose body this build could otherwise read, so every access refuses and
// nothing in the store is rewritten.
func TestSupersededRegistryFormatsRefuseWithoutRewriting(t *testing.T) {
	t.Parallel()
	for _, number := range []int{contexts.RegistryVersion - 1, contexts.RegistryVersion + 1} {
		version := strconv.Itoa(number)
		t.Run("v"+version, func(t *testing.T) {
			store, sources := fixture(t)
			record := publish(t, store, "example", sources)
			path := filepath.Join(store.options.Root, "registry.json")
			before := []byte("{\"version\":" + version + ",\"contexts\":[]}\n")
			writePrivate(t, path, before)
			ctx := context.Background()
			for _, operation := range []func() error{
				func() error { _, _, err := store.View(ctx); return err },
				func() error { _, err := store.ReadInputs(ctx, record.Name); return err },
				func() error {
					return store.Transact(ctx, false, nil, func(contexts.Transaction) error { return nil })
				},
			} {
				expectState(t, operation())
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("refused registry was rewritten: %q %v", after, err)
			}
		})
	}
}

func TestRegistryCanonicalFields(t *testing.T) {
	t.Parallel()
	version := "\"version\":" + strconv.Itoa(contexts.RegistryVersion)
	valid := []byte("{" + version + ",\"contexts\":[]}\n")
	for _, data := range [][]byte{
		bytes.Replace(valid, []byte("\"contexts\":[]"), []byte("\"contexts\":null"), 1),
		bytes.Replace(valid, []byte(version+","), nil, 1),
		bytes.Replace(valid, []byte("\"contexts\":[]"), []byte("\"identities\":[],\"contexts\":[]"), 1),
		bytes.Replace(valid, []byte("\"contexts\":[]"), []byte("\"contexts\":[],\"nextIdentity\":1"), 1),
		bytes.Replace(valid, []byte(version), []byte(version+","+version), 1),
	} {
		var registry contexts.Registry
		expectState(t, decodeRecord(data, maxRegistry, &registry))
	}
	var registry contexts.Registry
	if err := decodeRecord(valid, maxRegistry, &registry); err != nil {
		t.Fatal(err)
	}
	if err := validateRegistry(registry); err != nil {
		t.Fatal(err)
	}
	actual, err := encodeRecord(registry, len(valid))
	if err != nil || !bytes.Equal(actual, valid) {
		t.Fatalf("canonical round trip: %q %v", actual, err)
	}
	if _, err := encodeRecord(registry, len(valid)-1); err == nil {
		t.Fatal("canonical size bound was not enforced")
	}
}

// The controller descriptor is absent until confirmed setup introduces it, so a
// store that never had one encodes without the member.
func TestRegistryOmitsAnAbsentControllerDescriptor(t *testing.T) {
	t.Parallel()
	registry := emptyRegistry()
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil || bytes.Contains(data, []byte("controller")) {
		t.Fatalf("empty registry named a controller subtree: %q %v", data, err)
	}
	registry.Controller = contexts.ControllerDescriptor{Version: 1, Mode: "initializing"}
	data, err = encodeRecord(registry, maxRegistry)
	if err != nil || !bytes.Contains(data, []byte("\"controller\":{\"version\":1")) {
		t.Fatalf("declared controller subtree was not recorded: %q %v", data, err)
	}
	var decoded contexts.Registry
	if err := decodeRecord(data, maxRegistry, &decoded); err != nil || decoded.Controller != registry.Controller {
		t.Fatalf("controller descriptor round trip: %#v %v", decoded, err)
	}
}

func TestRegistryRefusesUnorderedOrDuplicateNames(t *testing.T) {
	t.Parallel()
	ready := func(name string) contexts.Record {
		return contexts.Record{Name: name, Mode: contexts.Ready, SecretStoreType: "local-keyring", DirectoryDevice: 1, DirectoryInode: 2, DirectoryBirth: "b1761490000.000000005"}
	}
	for name, records := range map[string][]contexts.Record{
		"unordered": {ready("second"), ready("first")},
		"duplicate": {ready("same"), ready("same")},
		"invalid":   {ready("Not-A-Label")},
	} {
		t.Run(name, func(t *testing.T) {
			registry := emptyRegistry()
			registry.Contexts = records
			expectState(t, validateRegistry(registry))
		})
	}
}

// An interrupted reservation leaves the name reserved and creates no directory;
// the retry resumes that exact name rather than reserving a second one.
func TestRegistryReservationRetryResumesItsReservedName(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	publish(t, store, "example", sources)
	ctx := context.Background()
	reserve := func() error {
		return store.Transact(ctx, false, nil, func(tx contexts.Transaction) error {
			_, err := tx.Reserve(ctx, "another", "", contexts.DefaultConfiguration("another").Canonical())
			return err
		})
	}
	store.fail = func(point string) error {
		if point == "after-context-reservation" {
			return errors.New("synthetic reservation publication interruption")
		}
		return nil
	}
	expectState(t, reserve())
	store.fail = nil
	before, _, err := store.View(ctx)
	if err != nil || len(before.Contexts) != 2 || before.Contexts[0].Name != "another" || before.Contexts[0].Mode != contexts.Initializing ||
		!identifier(before.Contexts[0].OwnershipID, "ctx-") {
		t.Fatalf("interrupted reservation state: %#v %v", before, err)
	}
	if _, err := os.Stat(filepath.Join(store.options.Root, "contexts", "another")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("directory creation preceded durable reservation")
	}
	if err := reserve(); err != nil {
		t.Fatal(err)
	}
	after, _, err := store.View(ctx)
	if err != nil || len(after.Contexts) != 2 || after.Contexts[0].Name != before.Contexts[0].Name ||
		after.Contexts[0].OwnershipID != before.Contexts[0].OwnershipID {
		t.Fatalf("retry changed the reservation: %#v %v", after, err)
	}
}

func TestReservationRetryRecoversATornMarkerForItsOwnStage(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	stageOpened := false
	store.fail = func(point string) error {
		switch checkpoint(point) {
		case checkpointAfterContextDirectory:
			stageOpened = true
		case checkpointWriteFile:
			if stageOpened {
				return errors.New("interrupted before writing the stage owner")
			}
		}
		return nil
	}
	_, err := tryPublish(store, "example", sources)
	expectState(t, err)
	store.fail = nil
	registry, _, err := store.View(t.Context())
	if err != nil || len(registry.Contexts) != 1 || !stageOpened {
		t.Fatalf("the interrupted owner was not reserved: %+v (%v)", registry, err)
	}
	ctx := t.Context()
	if err := store.Transact(ctx, false, sources.Roots, func(tx contexts.Transaction) error {
		_, err := tx.Reserve(ctx, "example", sources.Roots[0], contexts.DefaultConfiguration("example").Canonical())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	recovered := publish(t, store, "example", sources)
	if recovered.OwnershipID != registry.Contexts[0].OwnershipID || recovered.Mode != contexts.Ready {
		t.Fatalf("retry changed the reserved ownership: %+v", recovered)
	}
}

func TestRegistryRefusesMissingMalformedAndDuplicateOwnership(t *testing.T) {
	t.Parallel()
	first := contexts.Record{Name: "alpha", Mode: contexts.Initializing, SecretStoreType: "local-keyring",
		OwnershipID: "ctx-0123456789abcdef0123456789abcdef"}
	second := first
	second.Name = "bravo"
	registry := emptyRegistry()
	for _, owner := range []string{"", "ctx-0123456789ABCDEF0123456789abcdef", first.OwnershipID} {
		second.OwnershipID = owner
		registry.Contexts = []contexts.Record{first, second}
		expectState(t, validateRegistry(registry))
	}
	second.OwnershipID = "ctx-fedcba9876543210fedcba9876543210"
	registry.Contexts = []contexts.Record{first, second}
	if err := validateRegistry(registry); err != nil {
		t.Fatal(err)
	}
}

func TestAMixedRegistryCannotBeDiscardedAsAnotherBuildsStore(t *testing.T) {
	t.Parallel()
	registry := emptyRegistry()
	registry.Contexts = []contexts.Record{
		{Name: "alpha", OwnershipID: "ctx-0123456789abcdef0123456789abcdef", Mode: contexts.Initializing, SecretStoreType: "local-keyring"},
		{Name: "bravo", OwnershipID: "ctx-fedcba9876543210fedcba9876543210", Mode: contexts.Initializing, SecretStoreType: "local-keyring"},
	}
	data, err := encodeRecord(registry, maxRegistry)
	if err != nil {
		t.Fatal(err)
	}
	mixed := bytes.Replace(data, []byte(`"ownershipId":"ctx-fedcba9876543210fedcba9876543210",`), nil, 1)
	var read contexts.Registry
	if err := decodeRecord(mixed, maxRegistry, &read); err == nil || isAnotherBuilds(err) {
		t.Fatalf("missing owner was treated as an older store: %v", err)
	}
}

func TestReinitializationMintsANewOwnerForTheSameName(t *testing.T) {
	t.Parallel()
	store, sources := fixture(t)
	prior := publish(t, store, "example", sources)
	if err := deleteContext(t, store, prior); err != nil {
		t.Fatal(err)
	}
	again := publish(t, store, prior.Name, sources)
	if !identifier(again.OwnershipID, "ctx-") || again.OwnershipID == prior.OwnershipID {
		t.Fatalf("reinitialization reused ownership identity %q", again.OwnershipID)
	}
	token := secretToken(again)
	token.OwnershipID = prior.OwnershipID
	for _, access := range []func(context.Context, secretstore.Context, func(secretstore.Area) error) error{store.ReadSecrets, store.MutateSecrets} {
		err := access(t.Context(), token, func(secretstore.Area) error {
			t.Fatal("an older context's token opened the new context's secrets")
			return nil
		})
		if got := diagnostics.Of(err); len(got) != 1 || got[0].Code != "secret.store.conflict" {
			t.Fatalf("stale secret access: %+v", got)
		}
	}
	other, otherSources := fixture(t)
	independent := publish(t, other, prior.Name, otherSources)
	if independent.OwnershipID == prior.OwnershipID || independent.OwnershipID == again.OwnershipID {
		t.Fatal("independent stores shared ownership for the same context name")
	}
}

func TestInitializingDeletionRefusesAForeignReservationOnItsRecordedInode(t *testing.T) {
	t.Parallel()
	store, _ := fixture(t)
	ctx := t.Context()
	var initializing contexts.Record
	if err := store.Transact(ctx, true, nil, func(tx contexts.Transaction) error {
		var err error
		initializing, err = tx.Reserve(ctx, "example", "", contexts.DefaultConfiguration("example").Canonical())
		return err
	}); err != nil || initializing.DirectoryInode == 0 {
		t.Fatalf("initializing context lacks its directory identity: %+v (%v)", initializing, err)
	}
	foreign, err := encodeRecord(reservation{Version: ReservationVersion, Name: initializing.Name,
		OwnershipID: "ctx-0123456789abcdef0123456789abcdef"}, maxRecord)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.options.Root, "contexts", initializing.Name, "state", "reservation.json")
	writePrivate(t, path, foreign)
	expectState(t, deleteContext(t, store, initializing))
	if remained, err := os.ReadFile(path); err != nil || !bytes.Equal(remained, foreign) {
		t.Fatalf("deletion changed the foreign reservation: %s (%v)", remained, err)
	}
}
