package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Proves: TRUST-48, TRUST-S20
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
