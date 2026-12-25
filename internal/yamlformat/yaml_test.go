package yamlformat

import (
	"bytes"
	"math"
	"reflect"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// YAML-S1. A command has ordered fields, flat records and nested diagnostics.
func TestCommand(t *testing.T) {
	type diagnostic struct {
		Code string   `json:"code"`
		Next []string `json:"next,omitzero"`
	}
	result := struct {
		Schema      string         `json:"schemaVersion"`
		Command     string         `json:"command"`
		OK          bool           `json:"ok"`
		ExitCode    int            `json:"exitCode"`
		Result      map[string]any `json:"result"`
		Diagnostics []diagnostic   `json:"diagnostics"`
	}{
		Schema: "v1alpha1", Command: "apply", ExitCode: 4,
		Result: map[string]any{"objects": []map[string]string{
			{"kind": "Machine", "name": "worker-a"},
			{"kind": "Machine", "name": "worker-b"},
		}},
		Diagnostics: []diagnostic{
			{Code: "apply.waiting-for-git", Next: []string{"bootwright status", "bootwright apply"}},
			{Code: "apply.undeclared-owned"},
		},
	}
	const want = `schemaVersion: v1alpha1
command: apply
ok: false
exitCode: 4

result:
  objects:
    - kind: Machine
      name: worker-a

    - kind: Machine
      name: worker-b

diagnostics:
  - code: apply.waiting-for-git
    next:
      - bootwright status
      - bootwright apply

  - code: apply.undeclared-owned
`
	got, err := Marshal(result)
	if err != nil || string(got) != want {
		t.Fatalf("Marshal error %v, got\n%s\nwant\n%s", err, got, want)
	}
}

// YAML-S3. Keep each selection together and retain the boundaries around it.
func TestSelectionSpacing(t *testing.T) {
	doc := map[string]any{
		"destination": map[string]any{"kind": "Machine", "names": []string{"one", "two"}},
		"targets": []any{
			map[string]any{
				"kind": "OpenShiftCluster",
				"selector": map[string]any{
					"matchExpressions": []any{
						map[string]any{"key": "role", "operator": "In", "values": []string{"hub", "workload"}},
						map[string]any{"key": "site", "operator": "NotIn", "values": []string{"west"}},
					},
					"matchLabels": map[string]string{"tier": "platform"},
				},
			},
			map[string]any{"kind": "Machine", "names": []string{"node"}},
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

// YAML-S4. The exception applies to the item's fields, not its child maps.
func TestListRecordSpacing(t *testing.T) {
	type host struct {
		MachineRef string         `json:"machineRef"`
		Labels     []string       `json:"labels"`
		Settings   map[string]any `json:"settings,omitzero"`
		Enabled    bool           `json:"enabled"`
	}
	hosts := []host{
		{MachineRef: "one", Labels: []string{"red", "blue"}, Settings: map[string]any{
			"name": "group", "values": []string{"a", "b"},
		}, Enabled: true},
		{MachineRef: "two", Labels: []string{"green"}},
	}
	const want = `- machineRef: one
  labels:
    - red
    - blue
  settings:
    name: group

    values:
      - a
      - b
  enabled: true

- machineRef: two
  labels:
    - green
  enabled: false
`
	got, err := Marshal(hosts)
	if err != nil || string(got) != want {
		t.Fatalf("Marshal error %v, got\n%s\nwant\n%s", err, got, want)
	}
}

func TestSelectionRequiresCompleteMatch(t *testing.T) {
	// The kind and selector in a larger readiness check stay separate.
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

// YAML-S2. Spacing must not affect the string preceding a new section.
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

func TestUnsupportedValue(t *testing.T) {
	var loop any
	loop = &loop
	for _, v := range []any{math.NaN(), loop, map[int]string{1: "invalid"}, make(chan int)} {
		if out, err := Marshal(v); err == nil || len(out) != 0 {
			t.Errorf("expected failure without partial output for %T", v)
		}
	}
}

func TestTimestamp(t *testing.T) {
	stamp := time.Date(2026, 1, 1, 12, 30, 1, 12000000, time.UTC)
	data, err := Marshal(map[string]any{"observedAt": stamp})
	var result map[string]string
	if err != nil || yaml.Unmarshal(data, &result) != nil || result["observedAt"] != stamp.Format(time.RFC3339Nano) {
		t.Fatalf("lost observation time %s %v", data, err)
	}
}
