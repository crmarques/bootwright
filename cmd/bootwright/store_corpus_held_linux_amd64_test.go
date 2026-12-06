package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestContextDeletionOverTheCorpusNamesWhatTheRecordsHold(t *testing.T) {
	for shape, want := range map[string]string{
		"apply-interrupted": "'s apply op-",
		"apply-failed":      " is failed, and a change would alter the input it continues from",
		"destroy-running":   "'s destroy op-",
		"apply-done":        "context alpha still owns realized objects",
	} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			copyTree(t, filepath.Join(corpusDirectory, shape), base, true)
			engine := newCorpusEngine(t, base, &corpusHost{root: t.TempDir()})
			var out, errOut strings.Builder
			code := runServices(t.Context(), []string{"context", "delete", "--name", "alpha", "--purge", "--yes"}, &out, &errOut, engine.services)
			text := strings.Join(strings.Fields(out.String()+errOut.String()), " ")
			if code == 0 || !strings.Contains(text, "context.unsafe-delete") || !strings.Contains(text, want) {
				t.Fatalf("deletion over %s exited %d:\n%s", shape, code, text)
			}
		})
	}
}
