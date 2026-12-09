package managedservice

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const pythonInfraService = "../../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/infra_service.py"

func hostileEvidence(t *testing.T, field, value string) (Evidence, error) {
	t.Helper()
	document := map[string]any{
		"absent": false, "answers": []map[string]any{{"address": "192.0.2.1", "answer": "ok", "port": 3128}}, "container": "image",
		"contentRoot": true, "postcondition": true, "request": strings.Repeat("a", 64), "startedAfterFiles": true, "unit": "active",
	}
	switch field {
	case "answer", "address", "fingerprint":
		document["answers"].([]map[string]any)[0][field] = value
	default:
		document[field] = value
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return DecodeEvidence(data)
}

func TestManagedServiceEvidenceRefusesHostileText(t *testing.T) {
	hostile := map[string]string{
		"large": strings.Repeat("a", 30000), "escape": "\x1b[31mred", "newline": "a\nb", "nul": "a\x00b", "non-ASCII": "café",
		"one over the bound": strings.Repeat("a", 201),
	}
	for name, value := range hostile {
		for _, field := range []string{"answer", "address", "container"} {
			evidence, err := hostileEvidence(t, field, value)
			if err != nil {
				t.Fatalf("%s %s: host text must still decode: %v", field, name, err)
			}
			rendered := evidence.Container.Render()
			if field != "container" {
				rendered = evidence.Answers[0].Answer.Render()
				if field == "address" {
					rendered = evidence.Answers[0].Address.Render()
				}
			}
			if !strings.HasPrefix(rendered, "<withheld: ") && !(name == "one over the bound" && field != "answer") {
				t.Fatalf("%s %s rendered %q, want a withheld marker", field, name, rendered)
			}
		}
	}
	for field, values := range map[string][]string{
		"request": {"", "not a digest", strings.Repeat("A", 64), strings.Repeat("a", 65), "\x1b[31m"},
		"unit":    {"running", "ACTIVE", "active\n", "\x00"},
	} {
		for _, value := range values {
			if value == "" && field == "unit" {
				continue
			}
			if value == "" {
				if _, err := hostileEvidence(t, field, value); err != nil {
					t.Fatalf("an empty %s decodes as unset: %v", field, err)
				}
				continue
			}
			if _, err := hostileEvidence(t, field, value); err == nil {
				t.Fatalf("%s %q decoded; an identifier outside its grammar refuses the evidence", field, value)
			}
		}
	}
	if _, err := hostileEvidence(t, "fingerprint", "bound"); err == nil {
		t.Fatal("a fingerprint outside its grammar decoded")
	}
}

func TestThePythonUnitStatesAreTheGoUnitStates(t *testing.T) {
	data, err := os.ReadFile(pythonInfraService)
	if err != nil {
		t.Fatal(err)
	}
	tuple := regexp.MustCompile(`(?m)^UNIT_STATES = \((.*)\)$`).FindStringSubmatch(string(data))
	if tuple == nil {
		t.Fatal("infra_service.py declares no UNIT_STATES tuple")
	}
	var python []string
	for _, quoted := range regexp.MustCompile(`"([a-z]+)"`).FindAllStringSubmatch(tuple[1], -1) {
		python = append(python, quoted[1])
	}
	if !slices.Equal(python, UnitState("").Values()) {
		t.Fatalf("Python unit states %v differ from Go %v", python, UnitState("").Values())
	}
}
