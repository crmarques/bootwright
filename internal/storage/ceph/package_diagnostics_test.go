package ceph

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestAnOversizedCephadmPayloadNamesTheBuildBound(t *testing.T) {
	for _, refusals := range []map[string]error{hostRefusals(), adapterRefusals()} {
		got := diagnostics.Of(refusals["cephadm-payload-size"])
		if len(got) != 1 || got[0].Code != "ceph.cephadm-payload-bound" || got[0].Cause != diagnostics.CauseBound ||
			got[0].Certainty != diagnostics.CertaintyPossible || !strings.Contains(got[0].Message, "8 MiB") ||
			!strings.Contains(got[0].Remediation, "a build that supports the selected payload size") {
			t.Fatalf("cephadm payload bound reports %+v", got)
		}
	}
}

func TestAMovedSubscriptionPackageSourceNamesItsExits(t *testing.T) {
	for _, refusals := range []map[string]error{hostRefusals(), adapterRefusals()} {
		got := diagnostics.Of(refusals["package-source-moved"])
		if len(got) != 1 || got[0].Code != "ceph.package-source-moved" || got[0].Cause != diagnostics.CauseTarget ||
			got[0].Certainty != diagnostics.CertaintyUnproved || !strings.Contains(got[0].Message, "a package URL frozen") ||
			!strings.Contains(got[0].Remediation, "restore the earlier Satellite release or content view") ||
			!strings.Contains(got[0].Remediation, "bootwright destroy --context <context>") {
			t.Fatalf("moved subscription source reports %+v", got)
		}
	}
}
