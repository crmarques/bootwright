package controller

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/workspace"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden from the current output")

// The unit text for the store root the binary uses, with a synthetic
// executable path.
func TestUnitTemplatesGolden(t *testing.T) {
	h := &Host{store: workspace.Store{Root: "/var/lib/bootwright"}, exe: "/usr/local/bin/bootwright"}
	templates := h.templates()
	var b strings.Builder
	for _, name := range []string{serviceTemplate, timerTemplate} {
		b.WriteString("--- " + name + "\n" + templates[name])
	}
	path := filepath.Join("testdata", "units.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Fatalf("unit text differs from %s:\n%s", path, b.String())
	}
}

func TestUnitEnvironmentFollowsStoreRoot(t *testing.T) {
	h := &Host{store: workspace.Store{Root: "/srv/bootwright-test"}, exe: "/usr/local/bin/bootwright"}
	if !strings.Contains(h.templates()[serviceTemplate], "\nEnvironmentFile=/srv/bootwright-test/sync/%i\n") {
		t.Fatal(h.templates()[serviceTemplate])
	}
}
