package plan

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

// Proves: PACKAGES-54, PLAN-9
//
// Handing the gateway to the Data Foundation add-on changes only the steps
// of the add-on. Every Ceph object and Secret plans with the same request,
// immutable and initial digests with or without the hand-off.
func TestGatewayHandOffChangesOnlyTheAddonSteps(t *testing.T) {
	files := readSource(t, "../../examples/cloud-platform/input-files")
	const path = "addon-bindings/data-foundation.yaml"
	const hand = "      objectGateway: rgw-default\n\n    secrets:\n      gatewayTrust: internal-ca-bundle\n"
	var without []desiredstate.SourceFile
	for _, f := range files {
		if f.Path() != path {
			without = append(without, f)
			continue
		}
		text := string(f.Bytes())
		if strings.Count(text, hand) != 1 {
			t.Fatal("the example no longer hands over the gateway")
		}
		without = append(without, desiredstate.NewSourceFile(path, []byte(strings.Replace(text, hand, "", 1))))
	}
	notAddon := func(s Step) bool { return !strings.HasPrefix(s.Object, "AddonBinding/") }
	want := identityText(mustBuild(t, resolveSource(t, without)), notAddon)
	got := identityText(mustBuild(t, resolveSource(t, files)), notAddon)
	if want != got {
		t.Fatalf("a Ceph or Secret step moved:\n%s", lineDiff(want, got))
	}
}
