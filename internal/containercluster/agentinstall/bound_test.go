package agentinstall

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Both Agent capabilities hand the engine their run bound. The media build is
// held to MaxDeadline; an installation's deadline grows with its rounds of
// nodes and is uncapped (D235 (3)), so the engine never refuses its size.
func TestEveryAgentRequestHandsTheEngineItsBound(t *testing.T) {
	media, install, _ := onlyRequests(t, largeCatalog(29))
	for name, check := range map[string]struct {
		capability any
		request    interface{ Canonical() ([]byte, error) }
		want       lifecycle.Bound
	}{
		"media":   {MediaCapability{}, media, lifecycle.Bound{Work: media.Deadline(), Ceiling: lifecycle.MaxDeadline}},
		"install": {InstallCapability{}, install, lifecycle.Bound{Work: install.Deadline() - install.Termination.Grace(), Grace: install.Termination.Grace(), Uncapped: true}},
	} {
		t.Run(name, func(t *testing.T) {
			bounded, ok := check.capability.(lifecycle.Bounded)
			if !ok {
				t.Fatalf("the %s capability hands the engine no bound", name)
			}
			canonical, err := check.request.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			got, err := bounded.RunBound(reconciliation.BlockDefinition{Request: canonical})
			if err != nil || got != check.want {
				t.Fatalf("the %s bound is %+v (%v), want %+v", name, got, err, check.want)
			}
		})
	}
}
