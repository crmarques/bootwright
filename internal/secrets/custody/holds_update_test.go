package custody

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

// Reselect models the keyring: a pinned version whose material equals the
// candidate becomes current, with no new version.
func (s *serviceSession) Reselect(_ context.Context, name string, candidates []string, material secrets.Material) (bool, error) {
	for _, id := range candidates {
		stored, ok := s.materials[id]
		if !ok || !equalMaterial(stored, material) {
			continue
		}
		s.writes++
		for index := range s.snapshot.Current {
			if s.snapshot.Current[index].Name == name {
				s.snapshot.Current[index].Version = id
			}
		}
		return true, nil
	}
	return false, nil
}

var _ secretstore.Reselector = (*serviceSession)(nil)

// fileValues acquires the name of its value file as the value, so two sets
// store different material.
type fileValues struct{ Materializer }

func (fileValues) Acquire(_ context.Context, _ secrets.Declaration, input secrets.Input) (secrets.Material, error) {
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(input.ValueFile)}), nil
}

// updatablePair is the generated pair over a lineage at rest whose holders all
// update recovery and passphrase in place; recovery holds pinnedValue.
func updatablePair(t *testing.T) (*Service, *serviceAccess, *hookConfirmer, *fixedHolds) {
	t.Helper()
	service, access, confirmer, reader := generatedPair(t)
	reader.holds.AtRest = true
	service.material = fileValues{service.material}
	return service, access, confirmer, reader
}

const pinnedValue = "synthetic-value"

func setRecovery(service *Service, value string, yes bool) (*MutationResult, error) {
	return service.Set(context.Background(), SetRequest{Name: "recovery", Input: secrets.Input{ValueFile: value}, SkipConfirmation: yes})
}

// Every holder updating the Secret in place over a lineage at rest admits a
// new version, which the next apply places; a renewal of generated effect
// material is admitted alike.
func TestAHeldSecretEveryHolderUpdatesAcceptsANewVersion(t *testing.T) {
	service, access, _, _ := updatablePair(t)
	recovery, passphrase := currentOf(access, "recovery"), currentOf(access, "passphrase")
	if result, err := setRecovery(service, "second", false); err != nil || result.Changed != 1 || currentOf(access, "recovery") == recovery {
		t.Fatalf("the set of an updatable held Secret = %+v (%v)", result, err)
	}
	if _, err := service.Generate(context.Background(), GenerateRequest{Name: "passphrase", Renew: true, SkipConfirmation: true}); err != nil || currentOf(access, "passphrase") == passphrase {
		t.Fatalf("the renewal of an updatable held Secret = %v", diagnostics.Of(err))
	}
}

// A holder step that cannot place a new version in place refuses the set,
// naming the step and the smallest take-back the lifecycle found, and writes
// nothing.
func TestSecretSetRefusesALeaflessHolderAndWritesNothing(t *testing.T) {
	for _, yes := range []bool{true, false} {
		service, access, _, reader := updatablePair(t)
		reader.holds.Bindings[0].Unleafed = map[string][]string{"recovery": {"gateway"}}
		exit := "bootwright destroy --context fixture --object CephObjectGateway/gateway (1 steps, impact none)"
		reader.holds.Exits = map[string]string{"recovery": exit}
		recovery, writes := currentOf(access, "recovery"), access.session.writes
		_, err := setRecovery(service, "second", yes)
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "secret.held" || !strings.Contains(reported[0].Message, "step gateway cannot place a new version") ||
			!strings.Contains(reported[0].Remediation, exit) || access.session.writes != writes || currentOf(access, "recovery") != recovery {
			t.Fatalf("a set over a leafless holder (--yes %v) reported %#v and wrote %d", yes, reported, access.session.writes-writes)
		}
		if _, err := service.Generate(context.Background(), GenerateRequest{Name: "passphrase", Renew: true, SkipConfirmation: true}); err != nil {
			t.Fatalf("a Secret the leafless step does not hold was refused: %v", diagnostics.Of(err))
		}
	}
}

// A held Secret of a lineage with an unfinished operation refuses before any
// prompt, naming the command that finishes it.
func TestSecretSetOnAHeldSecretOfAnUnfinishedLineageRefuses(t *testing.T) {
	service, access, confirmer, reader := generatedPair(t)
	reader.holds.Finish = "bootwright apply --context fixture"
	recovery, writes, calls := currentOf(access, "recovery"), access.session.writes, confirmer.calls
	_, err := setRecovery(service, "second", false)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "secret.held" || !strings.Contains(reported[0].Message, "unfinished operation") ||
		!strings.Contains(reported[0].Remediation, "finish it with bootwright apply --context fixture") ||
		confirmer.calls != calls || access.session.writes != writes || currentOf(access, "recovery") != recovery {
		t.Fatalf("a set over an unfinished lineage reported %#v, asked %d and wrote %d", reported, confirmer.calls-calls, access.session.writes-writes)
	}
}

// Staging the bytes a holder pins again makes its version current with no new
// version, which leaves nothing to update; a leafless holder admits only that.
func TestStagingThePinnedBytesAgainClearsThePendingUpdateWithoutANewVersion(t *testing.T) {
	service, access, _, reader := updatablePair(t)
	pinned := currentOf(access, "recovery")
	if _, err := setRecovery(service, "second", true); err != nil {
		t.Fatal(err)
	}
	versions := len(access.session.snapshot.Versions)
	if result, err := setRecovery(service, pinnedValue, true); err != nil || result.Changed != 1 || currentOf(access, "recovery") != pinned || len(access.session.snapshot.Versions) != versions {
		t.Fatalf("staging the pinned bytes = %+v (%v), current %s over %d versions, want %s over %d", result, err, currentOf(access, "recovery"), len(access.session.snapshot.Versions), pinned, versions)
	}
	if _, err := setRecovery(service, "second", true); err != nil {
		t.Fatal(err)
	}
	reader.holds.Bindings[0].Unleafed = map[string][]string{"recovery": {"gateway"}}
	versions = len(access.session.snapshot.Versions)
	if result, err := setRecovery(service, pinnedValue, true); err != nil || result.Changed != 1 || currentOf(access, "recovery") != pinned || len(access.session.snapshot.Versions) != versions {
		t.Fatalf("staging the bytes a leafless holder pins = %+v (%v)", result, diagnostics.Of(err))
	}
}

func TestRestagingAFormerVersionCannotMoveAnotherHolderBackward(t *testing.T) {
	service, access, _, reader := updatablePair(t)
	if _, err := setRecovery(service, "second", true); err != nil {
		t.Fatal(err)
	}
	active := currentOf(access, "recovery")
	binding := secretstore.Binding{ID: "moved", Versions: []string{active}}
	access.session.snapshot.Bindings = append(access.session.snapshot.Bindings, binding)
	reader.holds.Bindings[0].Unleafed = map[string][]string{"recovery": {"leafless"}}
	reader.holds.Bindings = append(reader.holds.Bindings, Hold{
		Binding: binding.ID, Operation: "completed update", Secrets: []string{"recovery"}, Presenting: []string{"recovery"},
	})
	writes := access.session.writes
	_, err := setRecovery(service, pinnedValue, true)
	if reported := diagnostics.Of(err); !heldSecret(reported, "recovery") || access.session.writes != writes || currentOf(access, "recovery") != active {
		t.Fatalf("restoring a former version with two active pins reported %#v and wrote %d", reported, access.session.writes-writes)
	}
}

// A delete of a held Secret still refuses, even when every holder could update
// it: a deletion is not an update.
func TestDeleteStillRefusesAHeldSecret(t *testing.T) {
	service, access, _, _ := updatablePair(t)
	recovery := currentOf(access, "recovery")
	_, err := service.Delete(context.Background(), DeleteRequest{Name: "recovery", SkipConfirmation: true})
	if reported := diagnostics.Of(err); !heldSecret(reported, "recovery") || currentOf(access, "recovery") != recovery {
		t.Fatalf("a delete of an updatable held Secret reported %#v", reported)
	}
}

// bindDuringPrompt issues a binding of a Secret while a write prompts, as an
// apply or an update registering then would.
func bindDuringPrompt(t *testing.T, service *Service, confirmer *hookConfirmer, name string) {
	confirmer.during = func() {
		if _, err := service.Bind(context.Background(), BindRequest{Names: []string{name}}); err != nil {
			t.Fatal(err)
		}
	}
}

// The holder check runs again under the exclusive lease: a binding issued
// after the holds were read refuses the write.
func TestTheHolderCheckIsReprovedUnderTheExclusiveLease(t *testing.T) {
	service, access, confirmer, _ := updatablePair(t)
	bindDuringPrompt(t, service, confirmer, "recovery")
	recovery := currentOf(access, "recovery")
	_, err := setRecovery(service, "second", false)
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "secret.held" || !strings.Contains(reported[0].Message, "an apply still registering") || currentOf(access, "recovery") != recovery {
		t.Fatalf("a set racing a new binding reported %#v", reported)
	}
}

// A write racing an update's registration, which issues the bindings the
// update moves to, refuses rather than overtaking the version it places.
func TestAWriteRacingAnUpdateRegistrationRefuses(t *testing.T) {
	service, access, confirmer, _ := updatablePair(t)
	bindDuringPrompt(t, service, confirmer, "passphrase")
	passphrase := currentOf(access, "passphrase")
	_, err := service.Generate(context.Background(), GenerateRequest{Name: "passphrase", Renew: true})
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != "secret.held" || currentOf(access, "passphrase") != passphrase {
		t.Fatalf("a renewal racing an update registration reported %#v", reported)
	}
}
