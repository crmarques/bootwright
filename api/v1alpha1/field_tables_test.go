package v1alpha1

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type fieldRow struct {
	typ          string
	req          string
	meaning      string
	choices      []string
	arms         []string
	secondary    []string
	requirements map[string]string
}
type fieldTable map[string]fieldRow

// The same table syntax documents list items, groups of sibling fields
// and map entries. Keep a wildcard only for a genuinely open map key.
var mapKey = regexp.MustCompile(`<[^>]+>`)

func expandFields(table fieldTable, path string, row fieldRow) {
	if before, rest, ok := strings.Cut(path, "{"); ok {
		choices, after, _ := strings.Cut(rest, "}")
		for choice := range strings.SplitSeq(choices, ",") {
			expandFields(table, before+strings.TrimSpace(choice)+after, row)
		}
		return
	}
	table[path] = row
}

func readFieldTables(t *testing.T) map[string]fieldTable {
	t.Helper()
	tables := map[string]fieldTable{}
	err := filepath.WalkDir("../../specs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, section, ok := strings.Cut(string(b), "\n## Fields\n")
		if !ok {
			return nil
		}
		section, _, _ = strings.Cut(section, "\n## ")
		var table fieldTable
		for line := range strings.SplitSeq(section, "\n") {
			if name, ok := strings.CutPrefix(line, "### "); ok {
				table = fieldTable{}
				tables[name] = table
			}
			cols := strings.Split(line, " | ")
			if table == nil || len(cols) < 3 || !strings.HasPrefix(cols[0], "| `") {
				continue
			}
			row := fieldRow{typ: cols[1], req: cols[2], meaning: cols[len(cols)-1]}
			for name := range strings.SplitSeq(strings.TrimPrefix(cols[0], "| "), ", ") {
				field := strings.ReplaceAll(strings.Trim(name, "`"), "[]", "")
				field = strings.ReplaceAll(field, "<slot>", "{api,apiInternal,ingress}")
				field = strings.ReplaceAll(field, "inputs.*.", "inputs.{values,objects,secrets}.")
				expandFields(table, mapKey.ReplaceAllString(field, "*"), row)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tables
}

// Some tables define a shape once and refer to it from several kinds.
func documentedFields(tables map[string]fieldTable, k Kind) fieldTable {
	table := fieldTable{}
	maps.Copy(table, tables["Envelope"])
	maps.Copy(table, tables[string(k)])
	switch k {
	case Proxy, DNSServer, NTPServer, Registry:
		maps.Copy(table, tables["Fields of every managed service"])
	}
	include := func(path, heading, prefix string) {
		for key, row := range tables[heading] {
			if rest, ok := strings.CutPrefix(key, prefix); ok {
				table[path+"."+rest] = row
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(table)) {
		switch {
		case k == Addon && (path == "spec.flow.ready" || path == "spec.flow.failed" || path == "spec.delivers.ready"):
			include(path, "Add-on check", "")
		case strings.HasSuffix(path, ".machineProfiles"):
			include(path, "Machine profile", "")
		case table[path].typ == "selector":
			include(path, "Target set", "selector.")
		case path == "spec.overrides.inputs":
			include(path, "AddonBinding", "spec.inputs.")
		}
	}
	return table
}

func wireType(typ string) string {
	switch {
	case strings.Contains(typ, "list") || typ == "string[]":
		return "array"
	case strings.HasPrefix(typ, "map") || typ == "selector" || strings.HasPrefix(typ, "the form of "):
		return "object"
	case typ == "enum" || typ == "duration" || strings.HasPrefix(typ, "`"):
		return "string"
	case strings.HasPrefix(typ, "integer"):
		return "integer"
	}
	return typ
}

func requiredAlternatives(node schema) []string {
	variants, _ := node["oneOf"].([]any)
	var keys []string
	for _, v := range variants {
		branch, _ := v.(schema)
		req, _ := branch["required"].([]any)
		if len(req) != 1 {
			return nil
		}
		key, _ := req[0].(string)
		props, _ := branch["properties"].(schema)
		arm, _ := props[key].(schema)
		excluded, _ := arm["not"].(schema)
		if key == "" || excluded["type"] != "null" || slices.Contains(keys, key) {
			return nil
		}
		keys = append(keys, key)
	}
	return keys
}

func schemaFields(table fieldTable, node schema, path string, required bool) {
	if options, ok := node["anyOf"].([]any); ok {
		node = options[0].(schema)
	}
	typ, _ := node["type"].(string)
	req := "no"
	if required {
		req = "yes"
	}
	row := fieldRow{typ: typ, req: req}
	if values, ok := node["enum"].([]any); ok {
		for _, value := range values {
			row.choices = append(row.choices, value.(string))
		}
	}
	table[path] = row
	if path == "spec.defaults" {
		// Each default is a partial spec. Check fields against the complete
		// document of that kind instead of recursing through every copy.
		table[path+".*"] = fieldRow{typ: "object", req: "no"}
		return
	}
	if item, ok := node["additionalProperties"].(schema); ok {
		schemaFields(table, item, path+".*", false)
	}
	if item, ok := node["items"].(schema); ok {
		node = item
	}
	row.arms = requiredAlternatives(node)
	row.requirements = map[string]string{}
	clauses, _ := node["allOf"].([]any)
	for _, clause := range append(slices.Clone(clauses), node) {
		branch, _ := clause.(schema)
		if arms := requiredAlternatives(branch); len(arms) > 0 && !sameSet(row.arms, arms) {
			row.secondary = arms
		}
		guard, _ := branch["if"].(schema)
		then, _ := branch["then"].(schema)
		names, _ := guard["required"].([]any)
		if len(names) != 1 || names[0] != "namespaces" {
			continue
		}
		properties, _ := guard["properties"].(schema)
		condition, _ := properties["namespaces"].(schema)
		if condition["type"] != "array" {
			continue
		}
		constraint := "with `namespaces`"
		if condition["minItems"] == float64(2) {
			constraint = "several namespaces"
		} else if condition["minItems"] != nil {
			continue
		}
		required, _ := then["required"].([]any)
		for _, key := range required {
			row.requirements[key.(string)] = constraint
		}
	}
	table[path] = row
	props, _ := node["properties"].(schema)
	requiredFields, _ := node["required"].([]any)
	for name, child := range props {
		schemaFields(table, child.(schema), strings.TrimPrefix(path+"."+name, "."), slices.Contains(requiredFields, any(name)))
	}
}

// Compare every complete schema against the field tables in both directions.
// Intermediate containers are implicit in dotted paths.
func TestFieldTables(t *testing.T) {
	tables := readFieldTables(t)
	b, err := JSONSchema("")
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		OneOf []schema `json:"oneOf"`
	}
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	for _, doc := range root.OneOf {
		k := Kind(doc["properties"].(schema)["kind"].(schema)["const"].(string))
		t.Run(string(k), func(t *testing.T) {
			if len(tables[string(k)]) == 0 {
				t.Fatal("missing field table")
			}
			documented := documentedFields(tables, k)
			actual := fieldTable{}
			schemaFields(actual, doc, "", true)
			documentedPaths := slices.Sorted(maps.Keys(documented))
			for _, path := range documentedPaths {
				got, ok := actual[path]
				want := documented[path]

				if !ok {
					t.Errorf("%s missing in schema", path)
					continue
				}
				if got.typ != "" && wireType(want.typ) != got.typ {
					t.Errorf("%s is %s in schema and %s in table", path, got.typ, want.typ)
				}
				if (want.req == "yes" || want.req == "no") && got.req != want.req {
					t.Errorf("%s required in schema %q, table %q", path, got.req, want.req)
				}
			}
			for _, path := range slices.Sorted(maps.Keys(actual)) {
				if _, ok := documented[path]; ok || path == "" || strings.HasSuffix(path, ".*") {
					continue
				}
				next, _ := slices.BinarySearch(documentedPaths, path+".")
				if next == len(documentedPaths) || !strings.HasPrefix(documentedPaths[next], path+".") {
					t.Errorf("%s missing in table", path)
				}
			}
		})
	}
}

var enumLiteral = regexp.MustCompile("`([A-Za-z0-9.]+)`")

func enumValues(path string, row fieldRow, tables map[string]fieldTable) []string {
	if path == "spec.inputs.secrets.type" {
		row = tables["Secret"]["spec.type"]
	}
	if path == "spec.flow.ansible.outputs.type" {
		values := enumValues("spec.inputs.values.type", tables["Addon"]["spec.inputs.values.type"], tables)
		return append(slices.DeleteFunc(values, func(t string) bool { return t == "networkAttachments" || t == "addressPools" }), enumValues("spec.type", tables["Secret"]["spec.type"], tables)...)
	}
	text := row.meaning
	if strings.HasPrefix(row.typ, "`") {
		text = row.typ
	}
	var values []string
	for _, m := range enumLiteral.FindAllStringSubmatch(text, -1) {
		// These are cross-references in the explanation, not choices.
		switch m[1] {
		case "values", "k8s.path", "spec.subscription.entitlementRef", "trust", "cephfs", "install", "libvirt", "vlan", "baremetal":
			continue
		case "sshKeyPair":
			if path == "spec.generate.keyType" {
				continue
			}
		}
		values = append(values, m[1])
	}
	return values
}

func sameSet(a, b []string) bool {
	left, right := slices.Clone(a), slices.Clone(b)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(slices.Compact(left), slices.Compact(right))
}

func TestSchemaConstraints(t *testing.T) {
	tables := readFieldTables(t)
	for _, view := range []SchemaView{Authored, Effective} {
		data, err := SchemaFor("", view)
		if err != nil {
			t.Fatal(err)
		}
		var root struct {
			OneOf []schema `json:"oneOf"`
		}
		if err = json.Unmarshal(data, &root); err != nil {
			t.Fatal(err)
		}
		for _, doc := range root.OneOf {
			k := Kind(doc["properties"].(schema)["kind"].(schema)["const"].(string))
			documented := documentedFields(tables, k)
			actual := fieldTable{}
			schemaFields(actual, doc, "", true)
			for path, rule := range actual {
				if len(rule.choices) > 0 || documented[path].typ == "enum" {
					expected := enumValues(path, documented[path], tables)
					if !sameSet(expected, rule.choices) {
						t.Errorf("%s %s %s enum %v want %v", view, k, path, rule.choices, expected)
					}
				}
			}
			groups := map[string][]string{}
			for path, row := range documented {
				if strings.HasSuffix(path, ".defaultNamespace") && row.req == "several namespaces" {
					parent := strings.TrimSuffix(path, ".defaultNamespace")
					if !accessConstraints(parent, actual, documented) {
						t.Errorf("%s %s %s missing conditional namespace requirements", view, k, parent)
					}
				}
				if k == Addon && strings.HasSuffix(path, ".selector.matchLabels") && row.req == "with selector" {
					parent := strings.TrimSuffix(path, ".selector.matchLabels")
					arms := actual[parent].arms
					if strings.HasSuffix(parent, ".field") {
						arms = actual[parent].secondary
					}
					if !sameSet(arms, []string{"name", "selector"}) || actual[path].req != "yes" {
						t.Errorf("%s %s target alternatives drifted", view, parent)
					}
				}
				if !strings.HasPrefix(row.req, "one of") {
					continue
				}
				parts := strings.Split(path, ".")
				if len(parts) < 2 {
					continue
				}
				key := parts[len(parts)-1]
				parent := strings.Join(parts[:len(parts)-1], ".")
				if strings.HasSuffix(parent, ".fromStep") || key == "name" && k == Addon {
					continue
				}
				groups[parent] = append(groups[parent], key)
			}
			for parent, keys := range groups {
				if len(keys) < 2 {
					continue
				}
				if slices.Contains(keys, "inputRef") && actual[parent+".fromStep"].typ == "object" {
					keys = append(keys, "fromStep")
				}
				if view == Authored && (k == CephClient || k == CephNFSExport) {
					continue
				}
				if !sameSet(keys, actual[parent].arms) {
					t.Errorf("%s %s %s alternatives %v want %v", view, k, parent, actual[parent].arms, keys)
				}
			}
		}
	}
}

func accessConstraints(path string, actual, documented fieldTable) bool {
	row := actual[path]
	return sameSet(row.arms, []string{"admin", "namespaces"}) &&
		row.requirements["kinds"] != "" && row.requirements["kinds"] == documented[path+".kinds.kind"].req &&
		row.requirements["defaultNamespace"] != "" && row.requirements["defaultNamespace"] == documented[path+".defaultNamespace"].req
}

func TestConstraintMutations(t *testing.T) {
	tables := readFieldTables(t)
	for _, view := range []SchemaView{Authored, Effective} {
		data, err := SchemaFor(GitOpsBinding, view)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			OneOf []schema `json:"oneOf"`
		}
		if err = json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		root := doc.OneOf[0]
		spec := root["properties"].(schema)["spec"].(schema)["properties"].(schema)
		spec["destination"].(schema)["properties"].(schema)["kind"].(schema)["enum"] = []any{"Machine", "Fleet"}
		delete(spec["access"].(schema), "then")
		actual := fieldTable{}
		schemaFields(actual, root, "", true)
		fields := documentedFields(tables, GitOpsBinding)
		path := "spec.destination.kind"
		if sameSet(actual[path].choices, enumValues(path, fields[path], tables)) || accessConstraints("spec.access", actual, fields) {
			t.Fatalf("%s accepted a mutated constraint", view)
		}
	}
}

type changeRow struct {
	table, field, change string
}

// A table's introduction may give one class to every row with an empty Change.
var kindClass = regexp.MustCompile("(?:[Ee]very field(?: below)? is|[Aa] field is) `(live|immutable|initial)`")

// Tables whose fields have no class of their own, with the reason.
var noChangeClass = map[string]string{
	"Envelope":     "the envelope names the object; another name is another object (OBJECTS-9)",
	"Target set":   "the field that holds a target set states the class",
	"Add-on check": "a check is a field of Addon, whose introduction states immutable",
}

// Rows of these tables hold a class that depends on where an input goes.
var conditionalChange = map[string]string{
	"AddonBinding": "initial or live",
}

func tableCells(line string) []string {
	parts := strings.Split(strings.ReplaceAll(line, `\|`, "\x00"), "|")
	var cells []string
	for _, part := range parts[1 : len(parts)-1] {
		cells = append(cells, strings.TrimSpace(strings.ReplaceAll(part, "\x00", "|")))
	}
	return cells
}

func readChangeColumns(t *testing.T) (rows []changeRow, defaults map[string]string) {
	t.Helper()
	defaults = map[string]string{}
	err := filepath.WalkDir("../../specs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, section, ok := strings.Cut(string(b), "\n## Fields\n")
		if !ok {
			return nil
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for block := range strings.SplitSeq(section, "\n### ") {
			title, rest, _ := strings.Cut(block, "\n")
			title = strings.TrimPrefix(title, "### ")
			intro, _, _ := strings.Cut(rest, "\n| Field |")
			if match := kindClass.FindStringSubmatch(strings.Join(strings.Fields(intro), " ")); match != nil {
				defaults[title] = match[1]
			}
			column := -1
			for line := range strings.SplitSeq(rest, "\n") {
				if strings.HasPrefix(line, "| Field |") {
					column = slices.Index(tableCells(line), "Change")
					continue
				}
				if column < 0 || !strings.HasPrefix(line, "| `") {
					continue
				}
				cells := tableCells(line)
				if len(cells) <= column {
					t.Errorf("%s %s: row has no Change cell", title, cells[0])
					continue
				}
				rows = append(rows, changeRow{title, strings.Trim(cells[0], "`"), cells[column]})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return rows, defaults
}

func TestChangeColumnHoldsDefinedClasses(t *testing.T) {
	rows, defaults := readChangeColumns(t)
	if len(rows) < 300 {
		t.Fatalf("read only %d rows with a Change column", len(rows))
	}
	for _, row := range rows {
		switch {
		case row.change == "live" || row.change == "immutable" || row.change == "initial":
		case row.change == "" && (defaults[row.table] != "" || noChangeClass[row.table] != ""):
		case row.change != "" && row.change == conditionalChange[row.table]:
		default:
			t.Errorf("%s %s: Change %q is not live, immutable or initial, and the table gives no class", row.table, row.field, row.change)
		}
	}
}
