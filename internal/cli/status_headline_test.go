package cli

import (
	"bytes"
	"context"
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
	for _, fixture := range cliGoldens() {
		want, selected := headlines[fixture.golden]
		if !selected {
			continue
		}
		delete(headlines, fixture.golden)
		t.Run(fixture.golden, func(t *testing.T) {
			text := renderTextFixture(t, fixture)
			lines := strings.Split(text, "\n")
			if lines[0] != want {
				t.Errorf("opens with %q, want %q", lines[0], want)
			}
			for _, line := range lines {
				if strings.Contains(line, "· ok") {
					t.Errorf("keeps the hard-coded state: %q", line)
				}
			}
		})
	}
	if len(headlines) != 0 {
		t.Fatalf("missing fixtures for %v", headlines)
	}
}

func renderTextFixture(t *testing.T, fixture cliGolden) string {
	t.Helper()
	record := &dispatchRecord{}
	fixture.record(record)
	var out, errOut bytes.Buffer
	code := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record)}).Run(context.Background(), strings.Fields(fixture.args))
	if code != fixture.code || errOut.String() != fixture.stderr {
		t.Fatalf("fixture %s exits %d with stderr %q", fixture.golden, code, errOut.String())
	}
	return out.String()
}

func TestStatusPrintsTheCauseBeforeTheSteps(t *testing.T) {
	var text string
	for _, fixture := range cliGoldens() {
		if fixture.golden == "cli-status-unresolved" {
			text = renderTextFixture(t, fixture)
			break
		}
	}
	unresolved, failed, steps := strings.Index(text, "\n  Unresolved "), strings.Index(text, "\n  Failed "), strings.Index(text, "\n  Next steps\n")
	if unresolved < 0 || failed < 0 || steps < 0 || unresolved > steps || failed > steps || !strings.Contains(text, "Explain  bootwright explain --code ") {
		t.Fatalf("the cause does not precede the steps or names no explain: %q", text)
	}
}
