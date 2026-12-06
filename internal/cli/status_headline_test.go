package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusOpensWithItsVerdict(t *testing.T) {
	headlines := map[string]string{
		"cli-status":                        "  ! Context lab: Apply failed",
		"cli-status-another-build":          "  ! Context lab: Apply failed",
		"cli-status-unresolved":             "  ! Context lab: Apply unknown",
		"cli-status-idle":                   "  ✓ Context lab",
		"cli-status-destroyed":              "  ✓ Context lab",
		"cli-status-unprepared":             "  ✓ Context lab",
		"cli-status-handoff-apply-not-done": "  ! Context example: Apply interrupted at read time",
		"cli-status-live":                   "  ○ Context lab: Apply running at read time",
	}
	for name, want := range headlines {
		data, err := os.ReadFile(filepath.Join("testdata", name+".golden"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		if lines[0] != want {
			t.Errorf("%s opens with %q, want %q", name, lines[0], want)
		}
		for _, line := range lines {
			if strings.Contains(line, "· ok") {
				t.Errorf("%s keeps the hard-coded state: %q", name, line)
			}
		}
	}
}

func TestStatusPrintsTheCauseBeforeTheSteps(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "cli-status-unresolved.golden"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	unresolved, failed, steps := strings.Index(text, "\n  Unresolved "), strings.Index(text, "\n  Failed "), strings.Index(text, "\n  Next steps\n")
	if unresolved < 0 || failed < 0 || steps < 0 || unresolved > steps || failed > steps || !strings.Contains(text, "Explain  bootwright explain --code ") {
		t.Fatalf("the cause does not precede the steps or names no explain: %q", text)
	}
}
