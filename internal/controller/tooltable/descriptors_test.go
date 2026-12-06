package tooltable

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactcatalog"
)

var update = flag.Bool("update", false, "rewrite testdata/tool_vocabulary.golden and the collection's copy")

const collectionGoldens = "../../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens"

type vocabularyEntry struct {
	Kind            string   `json:"kind"`
	Compatibilities []string `json:"compatibilities"`
	Archive         string   `json:"archive"`
	Members         []string `json:"members"`
}

func matchesFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if !bytes.Equal(want, data) {
		t.Errorf("%s differs; rerun with -update if the change is intended, then run the collection's controller files tests:\ngolden %s\ngot    %s", path, want, data)
	}
}

// The descriptor table is the one owner of each client's kind,
// compatibilities, archive and members; its golden is what a reviewer reads.
func TestTheToolVocabularyGoldenMatchesTheDescriptors(t *testing.T) {
	var entries []vocabularyEntry
	for _, descriptor := range Descriptors() {
		entries = append(entries, vocabularyEntry{descriptor.Kind, descriptor.Compatibilities, descriptor.Archive, descriptor.Members})
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	matchesFile(t, filepath.Join("testdata", "tool_vocabulary.golden"), append(data, '\n'))
}

// The collection keeps its own copy of the vocabulary on purpose and its
// tests read this compact copy of the golden, so a kind, compatibility, archive
// or member either side changes fails a collection test, not a live stage.
// Run with -update twice after testdata/tool_vocabulary.golden changes.
func TestTheCollectionAcceptsTheToolVocabularyGoFreezes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "tool_vocabulary.golden"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		t.Fatal(err)
	}
	matchesFile(t, filepath.Join(collectionGoldens, "controller_tool_vocabulary.json"), append(compact.Bytes(), '\n'))
}

// The artifact catalog's sourced clients are the descriptors whose publisher
// has a release repository; that package may not import the controller, so
// it keeps the list and this test holds it to the descriptors.
func TestTheSourcedToolsAreTheDescriptorsWithARepository(t *testing.T) {
	var kinds []string
	for _, descriptor := range Descriptors() {
		if descriptor.Repository != "" {
			kinds = append(kinds, descriptor.Kind)
		}
	}
	if !slices.Equal(kinds, artifactcatalog.SourcedTools) {
		t.Fatalf("the descriptors with a release repository are %v, the artifact catalog sources %v", kinds, artifactcatalog.SourcedTools)
	}
}
