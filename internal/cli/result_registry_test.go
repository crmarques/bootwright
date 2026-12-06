package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	stateencoding "github.com/crmarques/bootwright/internal/desiredstate/encoding"
	"github.com/spf13/cobra"
)

func TestCommandResultFieldRegistryMatchesSpec(t *testing.T) {
	registry := map[string][]reflect.Type{}
	used := map[reflect.Type]bool{}
	for _, spec := range commandCatalog() {
		for _, shown := range spec.results {
			typ := reflect.TypeOf(shown)
			if !slices.Contains(cliResults, typ) {
				t.Fatalf("%s names an unregistered result type %s", spec.path, typ)
			}
			used[typ] = true
			registry[spec.path] = append(registry[spec.path], typ)
		}
	}
	for _, typ := range cliResults {
		if !used[typ] {
			t.Errorf("result %s has no command in the field registry", typ)
		}
	}
	root, err := newCommandTree(New(Config{}))
	if err != nil {
		t.Fatal(err)
	}
	available := map[string]bool{}
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		path := strings.TrimSpace(strings.TrimPrefix(command.CommandPath(), "bootwright"))
		spec := specFor(path)
		if len(command.Commands()) == 0 && !command.Hidden && !spec.session && (spec.implemented || presentationCommand(path)) {
			available[path] = true
			if len(registry[path]) == 0 {
				t.Errorf("available command %q has no result-field row", path)
			}
		}
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(root)
	for path := range registry {
		if !available[path] {
			t.Errorf("registry command %q is absent, unavailable or a session", path)
		}
	}
	for _, fixture := range cliGoldens() {
		path := fixture.path()
		variants := registry[path]
		words := strings.Fields(fixture.args)
		// These modes intentionally expose only a text stream.
		if fixture.code != 0 || len(variants) == 0 || slices.Contains(words, "--short") || slices.Contains(words, "--follow") {
			continue
		}
		t.Run("emitted/"+fixture.golden, func(t *testing.T) {
			record := &dispatchRecord{}
			if fixture.record != nil {
				fixture.record(record)
			}
			var out, errOut bytes.Buffer
			record.out = &out
			args := append([]string{"--output=json"}, words...)
			code := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record),
				EncodeEffectiveYAML: stateencoding.YAML, EncodeEffectiveJSON: stateencoding.JSON,
				Acquisitions: goldenAcquisitions}).Run(context.Background(), args)
			if code != 0 {
				t.Fatalf("structured fixture failed: %d, %s, %s", code, out.String(), errOut.String())
			}
			var document struct {
				Result map[string]json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(out.Bytes(), &document); err != nil {
				t.Fatal(err)
			}
			for _, typ := range variants {
				if resultRegistryMatches(document.Result, typ) {
					return
				}
			}
			t.Fatalf("%s emits fields outside its registered DTO variants: %s", path, out.String())
		})
	}
	grouped := map[reflect.Type][]string{}
	for path, variants := range registry {
		for _, typ := range variants {
			grouped[typ] = append(grouped[typ], "`"+path+"`")
		}
	}
	type row struct{ commands, kind, required, optional string }
	var rows []row
	for typ, commands := range grouped {
		slices.Sort(commands)
		required, optional := resultRegistryFields(typ)
		rows = append(rows, row{strings.Join(commands, ", "), reflect.Zero(typ).Interface().(jsonResult).resultKind(),
			strings.Join(required, ", "), strings.Join(optional, ", ")})
	}
	slices.SortFunc(rows, func(a, b row) int {
		if c := strings.Compare(a.commands, b.commands); c != 0 {
			return c
		}
		return strings.Compare(a.kind, b.kind)
	})
	var table strings.Builder
	const header = "| Command | Result kind | Required members | Optional members |"
	table.WriteString(header + "\n| --- | --- | --- | --- |\n")
	for _, row := range rows {
		table.WriteString("| " + row.commands + " | `" + row.kind + "` | " + row.required + " | " + row.optional + " |\n")
	}

	file := "../../specs/cli/output.md"
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, header)
	if start < 0 {
		t.Fatal("result registry table is absent")
	}
	end := start + strings.Index(text[start:], "\n\n")
	want := strings.TrimSuffix(table.String(), "\n")
	if *update {
		if err := os.WriteFile(file, []byte(text[:start]+want+text[end:]), 0o644); err != nil {
			t.Fatal(err)
		}
		data, err = os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text = string(data)
		end = start + strings.Index(text[start:], "\n\n")
	}
	if text[start:end] != want {
		t.Fatal("result fields differ from CLI DTO tags; run TestCommandResultFieldRegistryMatchesSpec with -update")
	}
}

func resultRegistryFields(typ reflect.Type) (required, optional []string) {
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "" || name == "-" {
			continue
		}
		name = "`" + name + "`"
		if strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero") {
			optional = append(optional, name)
		} else {
			required = append(required, name)
		}
	}
	return required, optional
}

func resultRegistryMatches(result map[string]json.RawMessage, typ reflect.Type) bool {
	if result == nil {
		return false
	}
	var kind string
	if json.Unmarshal(result["kind"], &kind) != nil || kind != reflect.Zero(typ).Interface().(jsonResult).resultKind() {
		return false
	}
	fields := map[string]bool{"kind": true}
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "" || name == "-" {
			continue
		}
		fields[name] = true
		if !strings.Contains(options, "omitempty") && !strings.Contains(options, "omitzero") {
			if _, present := result[name]; !present {
				return false
			}
		}
	}
	for name := range result {
		if !fields[name] {
			return false
		}
	}
	return true
}
