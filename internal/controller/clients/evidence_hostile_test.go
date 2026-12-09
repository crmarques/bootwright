package clients

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func hostileDocument(path []string, value string) []byte {
	document := map[string]any{
		"area": strings.Repeat("a", 64), "libvirt": false, "packages": []any{map[string]any{"package": "p-1.x86_64", "repository": "r", "requirement": "q"}},
		"request": strings.Repeat("e", 64), "retained": false,
		"tools": []any{map[string]any{"kind": "helm", "sha256": strings.Repeat("b", 64), "version": "3.14.0"}},
	}
	switch path[0] {
	case "packages", "tools":
		document[path[0]].([]any)[0].(map[string]any)[path[1]] = value
	default:
		document[path[0]] = value
	}
	data, _ := json.Marshal(document)
	return data
}

func TestControllerPrerequisitesEvidenceRefusesHostileText(t *testing.T) {
	hostile := []string{strings.Repeat("a", 30000), "\x1b[31mred", "a\nb", "a\x00b", "café", strings.Repeat("a", 254)}
	for _, path := range [][]string{{"packages", "package"}, {"packages", "repository"}, {"packages", "requirement"}} {
		for _, value := range hostile {
			evidence, err := reconciliation.DecodeEvidence[Evidence](hostileDocument(path, value), maxEvidenceBytes, "controller prerequisites")
			if err != nil {
				t.Fatalf("%v %q: host text must still decode: %v", path, value[:min(len(value), 8)], err)
			}
			if rendered := evidence.Packages[0].Package.Render() + evidence.Packages[0].Repository.Render() + evidence.Packages[0].Requirement.Render(); !strings.Contains(rendered, "<withheld: ") {
				t.Fatalf("%v rendered %q, want a withheld marker", path, rendered)
			}
		}
	}
	for _, path := range [][]string{{"request"}, {"area"}, {"tools", "sha256"}, {"tools", "kind"}, {"tools", "version"}} {
		for _, value := range append(hostile, "a b", "not a digest") {
			if _, err := reconciliation.DecodeEvidence[Evidence](hostileDocument(path, value), maxEvidenceBytes, "controller prerequisites"); err == nil {
				t.Fatalf("%v %q decoded; an identifier outside its grammar refuses the evidence", path, value[:min(len(value), 8)])
			}
		}
	}
}
