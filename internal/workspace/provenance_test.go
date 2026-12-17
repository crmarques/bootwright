package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Proves: TRUST-28, TRUST-48, TRUST-S20
func TestAnEntryWithoutProvenanceIsRefused(t *testing.T) {
	ctx := t.Context()
	s := Store{Root: t.TempDir(), Account: "operator"}
	if _, err := importFixture(t, s, "helm-4.3.10", rendererBinary(t, "4.3.10"), Packaging{Format: "auto"}); err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(s.artifactDir(), "helm-4.3.10", "identity")
	data, err := os.ReadFile(identity)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err = json.Unmarshal(data, &record); err != nil || record["provenance"] == nil {
		t.Fatal("admission records no provenance", err)
	}
	delete(record, "provenance")
	if data, err = json.Marshal(record); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(identity, data, 0o600); err != nil {
		t.Fatal(err)
	}
	refused := func(err error) bool {
		code, _ := diagnostics.Carried(err)
		return code == "trust.content-unavailable" && strings.Contains(err.Error(), "helm-4.3.10 has no recorded provenance") && strings.Contains(err.Error(), "catalog artifact delete")
	}
	if _, err = s.VerifiedArtifact("helm-4.3.10", ""); !refused(err) {
		t.Fatal("use", err)
	}
	for _, verify := range []bool{true, false} {
		if _, err = s.ArtifactsContext(ctx, verify); err == nil || !strings.Contains(err.Error(), "helm-4.3.10 has no recorded provenance") {
			t.Fatal("listing", verify, err)
		}
	}
	if _, err = importFixture(t, s, "helm-4.3.10", rendererBinary(t, "4.3.10"), Packaging{Format: "auto"}); !refused(err) {
		t.Fatal("a second admission over it", err)
	}
	if _, err = s.VerifiedArtifact("helm-4.3.10", ""); !strings.Contains(err.Error(), "add it again, after any context that uses it releases it") {
		t.Fatal("the remedy omits the context that holds the entry", err)
	}
	image := desiredstate.NewSourceFile("os/image.yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: MachineImage\nmetadata:\n  name: tools\n\nspec:\n  artifact: helm-4.3.10\n"))
	env := desiredstate.NewSourceFile("env.yaml", []byte("apiVersion: bootwright.io/v1alpha1\nkind: Environment\nmetadata:\n  name: test\n\nspec:\n  domains:\n    base: example.test\n"))
	prd, err := s.Init(ctx, "prd", []desiredstate.SourceFile{env, image})
	if err != nil {
		t.Fatal(err)
	}
	err = s.DeleteCatalog(ctx, "helm-4.3.10", "", func(CatalogRemoval) error { return nil }, false)
	if want := "destroy.in-use: catalog artifact helm-4.3.10 is used by context prd (MachineImage/tools in the blueprint); remove that use, or delete the context with bootwright context delete --name prd (--abandon gives it up with what it owns; preview with --dry-run), then run the same command again"; err == nil || err.Error() != want {
		t.Fatal("the refusal does not name the context and its use", err)
	}
	removal, err := s.InspectDeletion(ctx, prd)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx, prd, removal); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteCatalog(ctx, "helm-4.3.10", "", func(CatalogRemoval) error { return nil }, false); err != nil {
		t.Fatal("deletion is the remedy", err)
	}
	if _, err = importFixture(t, s, "helm-4.3.10", rendererBinary(t, "4.3.10"), Packaging{Format: "auto"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VerifiedArtifact("helm-4.3.10", ""); err != nil {
		t.Fatal(err)
	}
}
