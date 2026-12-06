//go:build linux && amd64

package main

import (
	"strings"
	"testing"
)

func TestTheAnySizeExamplePreviewsThroughTheService(t *testing.T) {
	t.Parallel()
	services, _ := productionExampleContext(t, "lab-anysize", "lab-anysize")
	out, errOut := contextRun(t, services, 4, "apply", "--dry-run", "--context", "lab-anysize", "--output", "json")
	if strings.Contains(errOut, "records.plan-invalid") || !strings.Contains(out, "\"steps\"") {
		t.Fatalf("the any-size example does not preview:\n%s\n%s", out, errOut)
	}
}
