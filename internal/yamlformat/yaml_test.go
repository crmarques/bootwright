package yamlformat

import (
	"bytes"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Proves: YAML-1, YAML-3, YAML-4, YAML-5
func TestSelectionSpacing(t *testing.T) {
	doc := map[string]any{
		"destination": map[string]any{"kind": "Machine", "names": []any{"one", "two"}},
		"targets": []any{
			map[string]any{
				"kind": "OpenShiftCluster",
				"selector": map[string]any{
					"matchExpressions": []any{
						map[string]any{"key": "role", "operator": "In", "values": []any{"hub", "workload"}},
						map[string]any{"key": "site", "operator": "NotIn", "values": []any{"west"}},
					},
					"matchLabels": map[string]string{"tier": "platform"},
				},
			},
			map[string]any{"kind": "Machine", "names": []any{"node"}},
		},
	}
	const want = `destination:
  kind: Machine
  names:
    - one
    - two

targets:
  - kind: OpenShiftCluster
    selector:
      matchExpressions:
        - key: role
          operator: In
          values:
            - hub
            - workload

        - key: site
          operator: NotIn
          values:
            - west

      matchLabels:
        tier: platform

  - kind: Machine
    names:
      - node
`
	got, err := Marshal(doc)
	if err != nil || string(got) != want {
		t.Fatalf("Marshal error %v, got\n%s\nwant\n%s", err, got, want)
	}
}

// Only the direct fields of a list entry stay together.
// Proves: YAML-4, YAML-5
func TestListRecordSpacing(t *testing.T) {
	hosts := []any{
		map[string]any{"enabled": true, "labels": []any{"red", "blue"}, "machineRef": "one", "settings": map[string]any{
			"name": "group", "values": []any{"a", "b"},
		}},
		map[string]any{"labels": []any{"green"}, "machineRef": "two"},
	}
	const want = `- enabled: true
  labels:
    - red
    - blue
  machineRef: one
  settings:
    name: group

    values:
      - a
      - b

- labels:
    - green
  machineRef: two
`
	got, err := Marshal(hosts)
	if err != nil || string(got) != want {
		t.Fatalf("Marshal error %v, got\n%s\nwant\n%s", err, got, want)
	}
}

// The kind and the selector of a larger map are separate fields.
// Proves: YAML-4
func TestSelectionRequiresCompleteMatch(t *testing.T) {
	check := map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"selector":   map[string]any{"matchLabels": map[string]string{"app": "example"}},
	}
	const want = `apiVersion: v1
kind: Pod

selector:
  matchLabels:
    app: example
`
	got, err := Marshal(check)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected check spacing (%v)\n%s", err, got)
	}
}

// Proves: YAML-2, YAML-7
func TestScalarAndCollectionValues(t *testing.T) {
	for _, value := range []string{
		"status.history[0]", "[one, two]", "{key: value}", "false", "on", "null", "0123",
		"2025-01-01", "<<", "", "first\n\nlast", "first\n", "first\n\n", "\n",
		"next:\n  - item\n", "first\r\nlast", "a\u0085b", "a\u2028b", "👋",
		"\tprintf one\nnext\n", "a\u007fb", "a\u009fb",
	} {
		t.Run(value, func(t *testing.T) {
			want := map[string]any{
				"data": value,
				"spec": map[string]any{
					"diagnostics": []any{}, "generate": map[string]any{}, "proxy": nil,
					"number": 9007199254740993, "floats": []any{1.0, 1e6, 0.125},
				},
			}
			out, err := Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := yaml.Unmarshal(out, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip error %v, got %#v, want %#v\n%s", err, got, want, out)
			}
			again, err := Marshal(got)
			if err != nil || !bytes.Equal(out, again) {
				t.Errorf("unstable output %v\n%s", err, again)
			}
		})
	}
}
