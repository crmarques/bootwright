package compilation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

type authoredTemplateCase struct {
	refusalRow
	field, message string
	line           int
}

func authoredTemplates() []authoredTemplateCase {
	const network = "apiVersion: bootwright.io/v1alpha1\nkind: NetworkConfig\nmetadata: {name: probe}\nspec:\n  nmstate:\n"
	return []authoredTemplateCase{
		{
			refusalRow: refusalRow{"template delimiter in Environment default", environmentYAML +
				"  defaults:\n    Machine:\n      proxy: {direct: {}, noProxy: ['{{ " + refusalSentinel + " }}']}\n", ""},
			field: "$.spec.defaults.Machine.proxy.noProxy[0]", message: "template delimiter", line: 11,
		},
		{
			refusalRow: refusalRow{"template delimiter in native string", environmentYAML,
				network + "    interfaces: [{name: '${#marker}'}]\n"},
			field: "$.spec.nmstate[key 1][0][key 1]", message: "template delimiter", line: 6,
		},
		{
			refusalRow: refusalRow{"reserved native key", environmentYAML, network + "    __ansible_unsafe: true\n"},
			field:      "$.spec.nmstate.__ansible_unsafe", message: "reserved by ansible-core", line: 6,
		},
		{
			refusalRow: refusalRow{"template delimiter on a later line", environmentYAML,
				network + "    " + refusalSentinel + ": |\n      first\n      {% " + refusalSentinel + " %}\n"},
			field: "$.spec.nmstate[key 1]", message: "at line 2 of the value", line: 6,
		},
		{
			refusalRow: refusalRow{"template delimiter in a native key", environmentYAML,
				network + "    'bad {{ " + refusalSentinel + " }}': false\n"},
			field: "$.spec.nmstate", message: "a mapping key holds", line: 6,
		},
	}
}

func TestAnAuthoredTemplateDelimiterRefusesAtAdmission(t *testing.T) {
	for _, row := range authoredTemplates() {
		t.Run(row.name, func(t *testing.T) {
			state, report, err := refusalCompiler().Compile(context.Background(), refusalSources(row.refusalRow))
			found := diagnostics.Of(err)
			if state != nil || report != nil || len(found) != 1 {
				t.Fatalf("the input produced %d open diagnostics, want one: %+v", len(found), found)
			}
			issue := found[0]
			input, kind := strictYAMLProbePath, "NetworkConfig"
			if row.probe == "" {
				input, kind = "/synthetic/environment.yaml", "Environment"
			}
			if issue.Code != "api.value" || issue.Field != row.field || !strings.Contains(issue.Message, row.message) ||
				issue.Object == nil || issue.Object.Kind != kind || issue.Source == nil || issue.Source.Path != input ||
				issue.Source.Document < 1 || issue.Source.Line != row.line ||
				!strings.Contains(issue.Remediation, "bootwright context update --name <context> --input-dir <dir>") {
				t.Fatalf("diagnostic = %+v, source = %+v", issue, issue.Source)
			}
		})
	}
}

func TestASecretDescriptorIsNeverScannedForTemplateDelimiters(t *testing.T) {
	input := refusalSources(refusalRow{environment: environmentYAML, probe: "apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata: {name: probe, labels: {note: '{{ comment }}'}}\nspec: {type: opaque}\n"})
	if _, _, err := refusalCompiler().Compile(context.Background(), input); err != nil {
		t.Fatalf("Secret descriptor was refused: %+v", diagnostics.Of(err))
	}
}

func TestTemplateSyntaxInDescriptionsAndLabelsDoesNotAffectAdmission(t *testing.T) {
	input := refusalSources(refusalRow{
		environment: environmentYAML + "  sites: [{name: east, description: '{{ example }}'}]\n",
		probe: "apiVersion: bootwright.io/v1alpha1\nkind: Network\nmetadata: {name: probe, labels: {example: '{% sample %}'}}\n" +
			"spec: {provided: true, description: '{# keep the literal #}', ipv4: {cidr: 192.0.2.0/24}}\n",
	})
	if _, _, err := refusalCompiler().Compile(context.Background(), input); err != nil {
		t.Fatalf("description or metadata label was refused: %+v", diagnostics.Of(err))
	}
}

func TestTemplateRefusalBoundsThePathThroughNestedOpenKeys(t *testing.T) {
	const base = "apiVersion: bootwright.io/v1alpha1\nkind: NetworkConfig\nmetadata: {name: probe}\nspec:\n  nmstate: "
	probe := base + strings.Repeat("{privateKeyLabel: ", 36) + "'{{ sample }}'" + strings.Repeat("}", 36) + "\n"
	_, _, err := refusalCompiler().Compile(context.Background(), refusalSources(refusalRow{environment: environmentYAML, probe: probe}))
	issues := diagnostics.Of(err)
	if len(issues) != 1 || issues[0].Code != "api.value" || len(issues[0].Field) > 256 ||
		!strings.HasSuffix(issues[0].Field, "[...]") || strings.Contains(issues[0].Field, "privateKeyLabel") {
		t.Fatalf("bounded refusal = %+v", issues)
	}
}

func TestEveryAnsibleReservedMappingKeyRefusesAtAdmission(t *testing.T) {
	for _, key := range desiredstate.AnsibleReservedMappingKeys() {
		probe := "apiVersion: bootwright.io/v1alpha1\nkind: NetworkConfig\nmetadata: {name: probe}\nspec:\n  nmstate: {" + key + ": false}\n"
		_, _, err := refusalCompiler().Compile(context.Background(), refusalSources(refusalRow{environment: environmentYAML, probe: probe}))
		issues := diagnostics.Of(err)
		if len(issues) != 1 || issues[0].Code != "api.value" || issues[0].Field != "$.spec.nmstate."+key {
			t.Fatalf("admission of reserved key %q: %+v", key, issues)
		}
	}
}
