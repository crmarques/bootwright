package definition

import (
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// demo gives the made-up build in testdata, with the formats of definitions of the real one.
func demo(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	add := func(from fs.FS, pattern string) {
		err := fs.WalkDir(from, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if pattern != "" && !strings.Contains(pattern, " "+name+" ") {
				return nil
			}
			data, err := fs.ReadFile(from, name)
			files[name] = &fstest.MapFile{Data: data}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(bootwright.Files, " apis/core/KindDefinition.yaml apis/core/InterfaceDefinition.yaml apis/core/Extension.yaml apis/core/Implementation.yaml apis/core/Addon.yaml ")
	add(os.DirFS("testdata/build"), "")
	return files
}

func load(t *testing.T) *Set {
	t.Helper()
	set, err := Load(demo(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func value(t *testing.T, text string) map[string]any {
	t.Helper()
	docs, err := yamltext.Parse("test.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	object, ok := docs[0].Root.Value().(map[string]any)
	if !ok {
		t.Fatalf("%q is no map", text)
	}
	return object
}

// Proves: EXTENSIONS-28, OBJECTS-36
func TestLoad(t *testing.T) {
	set := load(t)
	a, b := set.Extensions["demo-a"].Implementations["Shelf"], set.Extensions["demo-b"].Implementations["Shelf"]
	if b.Config["Shelf.spec.config"] == nil || !b.Repeatable || len(b.Reads) != 2 || len(b.Folders) != 2 ||
		!reflect.DeepEqual(b.Limits, map[string]string{"create": "1h", "validate": "1m"}) {
		t.Errorf("demo-b does not take over what it lacks: %+v", b)
	}
	if !b.ExtendsFrom(set, "demo-a") || !b.ExtendsFrom(set, "demo-b") || a.ExtendsFrom(set, "demo-b") {
		t.Error("wrong answer of ExtendsFrom")
	}
	if o := set.Interfaces["Shelf"].Operation("create"); o == nil || o.Outputs["code"].SecretTypes[0] != "token" {
		t.Error("the operation is missing")
	}
	hello := set.Addons["hello"]
	for name, want := range map[string]StepOutput{
		"letter": {"letter", "opaque", []string{"text"}}, "number": {Name: "number", Type: "value"},
		"words": {Name: "words", Type: "value"}, "postLogin": {Name: "postLogin", Type: "usernamePassword"},
	} {
		if got, ok := hello.Output(name); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	if _, ok := hello.Output("other"); ok || !hello.Provides("greetings") || hello.Provides("other") {
		t.Error("the add-on delivers something else")
	}
	if problems := set.Calls["Result"].Check("", map[string]any{"outputs": map[string]any{}}); len(problems) != 1 {
		t.Errorf("got %v", problems)
	}
}

// Proves: DEFINITIONS-2, DEFINITIONS-4, DEFINITIONS-29, DEFINITIONS-33, EXTENSIONS-27, EXTENSIONS-28, EXTENSIONS-30
func TestJoinedConfig(t *testing.T) {
	const file = "extensions/demo-b/Shelf/implementation.yaml"
	config := func(additional, field string) string {
		return `
  config:
    Shelf.spec.config:
      type: object
      description: What this product has beside the fields of the other one.
      additionalProperties: ` + additional + `

      required:
        - ` + field + `

      properties:
        ` + field + `:
          type: string
          description: The varnish.

        gloss:
          type: string
          description: How it shines.
          default: matt

      if:
        properties:
          wood:
            const: pine

      then:
        properties:
          ` + field + `:
            const: thick

        x-message: pine needs a thick varnish
`
	}
	with := func(text string) (*Set, error) {
		files := demo(t)
		files[file].Data = append(files[file].Data, text...)
		return Load(files, nil)
	}
	set, err := with(config("false", "varnish"))
	if err != nil {
		t.Fatal(err)
	}
	schema := set.Extensions["demo-b"].Implementations["Shelf"].Config["Shelf.spec.config"]
	for text, want := range map[string][]Problem{
		"{wood: oak, varnish: thin}":              nil,
		"{wood: oak}":                             {{"varnish", "this field is required"}},
		"{varnish: thin}":                         {{"wood", "this field is required"}},
		"{wood: pine, varnish: thin}":             {{"varnish", "pine needs a thick varnish"}},
		"{wood: oak, varnish: thin, finish: {}}":  nil,
		"{wood: oak, varnish: thin, finishes: 1}": {{"finishes", "there is no such field. Did you mean `finish`?"}},
	} {
		if got := schema.Check("", value(t, text)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q", text, got)
		}
	}
	filled, _ := schema.Fill("", value(t, "{wood: oak, varnish: thin, finish: {}}"), nil)
	if want := value(t, "{wood: oak, varnish: thin, gloss: matt, finish: {color: white}}"); !reflect.DeepEqual(filled, want) {
		t.Errorf("got %v", filled)
	}
	if own := set.Extensions["demo-a"].Implementations["Shelf"].Config["Shelf.spec.config"]; own.Properties["varnish"] != nil {
		t.Error("the extended one got the field too")
	}
	for text, message := range map[string]string{
		config("false", "wood"):   "the extension `demo-a` already has the field `wood` here",
		config("true", "varnish"): "both need `additionalProperties: false`",
	} {
		if _, err := with(text); err == nil || len(fail.All(err)) != 1 || !strings.Contains(err.Error(), message) || fail.All(err)[0].Line == 0 {
			t.Errorf("got %v", err)
		}
	}
}

// Proves: CONTROLLER-57, DEFINITIONS-2, DEFINITIONS-4, DEFINITIONS-29, DEFINITIONS-33, EXTENSIONS-28, EXTENSIONS-30
func TestWrongDefinitions(t *testing.T) {
	const shelf, box, extension = "apis/core/Shelf.yaml", "apis/core/Box.yaml", "extensions/demo-a/Shelf/implementation.yaml"
	for _, c := range []struct{ file, old, new, message string }{
		{shelf, "location: input", "location: moon", "this must be one of `input` or `definition`"},
		{shelf, "name: Shelf", "name: Chair", "this must be `Shelf`"},
		{shelf, "built: managed", "builds: managed", "Did you mean `built`?"},
		{shelf, "minItems: 1", "x-rules: []", "`x-rules` is no keyword of a schema here"},
		{shelf, "minItems: 1", "minItems: one", "`minItems` needs a whole number"},
		{shelf, "x-explicit: true", "x-explicit: false", "`x-explicit` can only be `true`"},
		{shelf, "type: boolean\n        description: Whether", "type: flag\n        description: Whether", "`type` is one of"},
		{shelf, "default: true", "default: 1", "the `default` does not fit: this must be `true` or `false`"},
		{shelf, "common.yaml#/$defs/Contact", "common.yaml#/$defs/Person", "`$ref: common.yaml#/$defs/Person` leads nowhere"},
		{shelf, "additionalProperties: true", "", "an object must say `additionalProperties`"},
		{shelf, "type: boolean\n        description: Whether", "type: array\n        description: Whether", "a list must say `items`"},
		{shelf, "description: Its place.", "", "the field `siteRef` has no `description`"},
		{shelf, "Environment:sites", "Environment:places", "leads to no list with `x-key`"},
		{shelf, "- side\n", "- corner\n", "`x-key` names `corner`"},
		{shelf, "rows: false", "row: false", "the condition names `row`"},
		{shelf, "default: true\n        x-explicit: true", "default: true", "depends on `managed`, which is not marked `x-explicit`"},
		{shelf, "- interface: Shelf", "- interface: Table", "the interface `Table`, which does not exist"},
		{box, "x-ref: Shelf", "x-ref: Shelve", "`x-ref: Shelve` is no kind of the input files"},
		{box, "x-ref: Shelf", "x-ref: Extension", "`x-ref: Extension` is no kind of the input files"},
		{box, "x-ref: Shelf", "x-ref: .sort", "names no field beside it"},
		{box, ".shelfRef:rows", ".shelfRef:owner", "leads to no list with `x-key`"},
		{box, "x-secret:\n          - token", "maxItems: 1", "`x-ref: Secret` and `x-secret` belong together"},
		{box, "- token", "- password", "`password` is no type of a Secret"},
		{box, "x-capability-on: shelfRef", "x-capability-on: rowRef", "names no reference beside it"},
		{box, "x-capability-on: shelfRef", "x-address-range: shelfRef", "`x-address-range` only counts in an input of an add-on"},
		{box, "memberOf: spec.shelfRef", "memberOf: spec.content", "`memberOf: spec.content` is no reference of this kind"},
		{box, "from: shelfRef", "from: lockRef", "finds no field `extension` through `lockRef`"},
		{"apis/core/common.yaml", "type: string\n    description: A short name in lower case.", "$ref: \"#/$defs/Contact\"", "leads back to itself"},
		{"apis/core/common.yaml", "^[a-z]+$", "^[a-z+$", "`pattern` is no regular expression"},
		{extension, "Shelf.spec.config:", "Box.spec.config:", "`Box.spec.config` is no place for settings"},
		{extension, "    - Shelf.spec.rows[].capacity", "    - Shelf.spec.rows[].size", "`Shelf.spec.rows[].size` is no field"},
		{"apis/core/interfaces/Shelf.yaml", "declared:", "found:", "`read` of this interface has no output `declared`"},
		{extension, "- code", "- key", "`key` is no output of this interface"},
		{extension, "repeatable: true", "tools:\n    - name: rack\n      image: registry.example.com/rack:1", "there is no such field. Possible are `name`, `package`"},
		{extension, "repeatable: true", "tools:\n    - name: rack\n      sha256: \"00\"", "there is no such field. Possible are `name`, `package`"},
		{extension, "create: 1h", "start: 1h", "`start` is no operation of this interface"},
		{extension, "create: 1h", "create: 1 hour", "the text does not have the right form"},
		{extension, "self:rows", "self:lines", "leads to no list with `x-key`"},
		{extension, "repeatable: true", "extends: demo-b", "`extends` leads back to the extension itself"},
		{"extensions/demo-b/Shelf/implementation.yaml", "extends: demo-a", "extends: demo-c", "the extension `demo-c` has no implementation of `Shelf`"},
		{"extensions/demo-b/extension.yaml", "- demo-b", "- demo-a", "`words` has `demo-a`, which is a word of `demo-a`"},
	} {
		files := demo(t)
		text := string(files[c.file].Data)
		if !strings.Contains(text, c.old) {
			t.Fatalf("%s does not hold %q", c.file, c.old)
		}
		files[c.file].Data = []byte(strings.Replace(text, c.old, c.new, 1))
		_, err := Load(files, nil)
		found := false
		for _, e := range fail.All(err) {
			found = found || strings.Contains(e.Message, c.message) && e.Line > 0 && e.File != ""
		}
		if !found {
			t.Errorf("%s with %q instead of %q: got %v", c.file, c.new, c.old, err)
		}
	}
	files := demo(t)
	delete(files, "extensions/demo-a/README.md")
	files["extensions/demo-a/Chair/implementation.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(string(files["extensions/demo-b/Shelf/implementation.yaml"].Data), "Shelf", "Chair", 1))}
	_, err := Load(files, nil)
	if all := fail.All(err); err == nil || !strings.Contains(err.Error(), "no `README.md`") || !strings.Contains(err.Error(), "there is no such interface") {
		t.Errorf("got %v", all)
	}
}

// Proves: ADDONS-21, DEFINITIONS-8, DEFINITIONS-39
func TestAddons(t *testing.T) {
	for _, c := range []struct{ old, new, message string }{
		{"kind: KubernetesCluster", "kind: Kubernetes", "`Kubernetes` is no kind of the input files"},
		{"kind: Box", "kind: Box\n        extension: demo-x", "there is no extension `demo-x`"},
		{"kind: Box", "kind: Box\n        requires:\n          - greetings", "only a `KubernetesCluster` or a `ClusterGroup` gets add-ons"},
		{"- name: box", "- name: target", "no input can have the name `target`"},
		{"- name: login\n        type", "- name: box\n        type", "the input `box` is also in `inputs.objects`"},
		{"type: usernamePassword", "type: opaque", "`parts` belongs to the type `opaque`"},
		{"type: usernamePassword", "type: usernamePassword\n        authority: true", "it belongs to the type `tlsCertificate`"},
		{"default: hello", "default: 5", "this must be a text: put it in quotes"},
		{"          - greeting", "          - words", "`words` is no input of `inputs.values`"},
		{"          - greeting", "          - greeting\n          - people", "a Kustomize step cannot take `people`"},
		{"default: hello", "required: false", "can be absent"},
		{"- address", "- weather", "`weather` is no fact of a `KubernetesCluster`"},
		{"path: ask.py", "path: tell.py", "there is no file `programs/tell.py`"},
		{"path: ask.py", "path: ../addon.yaml", "there is no file"},
		{"- step: ask\n          output: answer\n          namespace", "- step: later\n          output: answer\n          namespace", "`later` is no earlier step"},
		{"namespace: post\n          name: login", "namespace: post\n          nameFrom: word", "`word` is no input of `inputs.values`"},
		{"namespace: post\n          name: login", "namespace: post\n          nameFrom: people", "`nameFrom` needs an input of the type `string` that is required or has a default"},
		{"namespace: post\n          name: login", "namespace: post\n          name: login\n          nameFrom: greeting", "only one of these can stand here"},
		{"output: count", "output: sum", "the step `ask` has no output `sum`"},
		{"- name: base", "- name: other", "must hold either a `Chart.yaml` or a `kustomization.yaml`"},
		{"type: array", "type: object", "the `type` of the schema must be `array`"},
		{"default: hello", "default: hello\n        schema: {type: string, pattern: ^bye$, description: The last word.}", "The last word"},
		{"type: array", "x-rules: []\n          type: array", "`x-rules` is no keyword"},
		{"description: The name.", "description: The name.\n                x-ref: Boxes", "`x-ref: Boxes` is no kind of the input files"},
		{"description: The name.", "description: The name.\n                x-ref: Secret", "a Secret is an input of `inputs.secrets`"},
		{"description: Whether to shout.", "description: Whether to shout.\n                x-explicit: true", "only `x-ref`, `x-key`, `x-message` and `x-address-range` count here"},
		{"description: The name.", "description: The name.\n                x-address-range: loud", "`x-address-range` needs the name of a field beside it"},
		{"required: false\n        description: Who is greeted.\n        schema:\n          type: array\n\n          items:\n            type: object\n            additionalProperties: false\n\n            required:\n              - name\n\n            properties:\n              name:\n                type: string\n",
			"default: [{name: big}]\n        description: Who is greeted.\n        schema:\n          type: array\n\n          items:\n            type: object\n            additionalProperties: false\n\n            required:\n              - name\n\n            properties:\n              name:\n                type: string\n                x-ref: Box\n", "a `default` cannot name an object or a range of addresses"},
		{"        facts:", "        source: repository\n        facts:", "must be the only one"},
		{"        facts:", "        keepOutOfGit: true\n        facts:", "only an add-on that delivers `gitOpsEngine`"},
		{"          - greeting\n", "          - greeting\n\n        existing:\n          - {apiVersion: v1, kind: Namespace, name: post, fromRun: true}\n", "`fromRun` makes no sense in the first step"},
		{"  flow:", "  repeatable: maybe\n  flow:", "this must be `true` or `false`"},
		{"        facts:", "        placesRootOf: greeting\n        facts:", "`greeting` is no required input of the kind `ClusterGroup`"},
		{"        facts:", "        placesRootOf: box\n        facts:", "`box` is no required input of the kind `ClusterGroup`"},
		{"          - greeting\n", "          - greeting\n\n        placesRootOf: box\n", "a Kustomize step cannot place the root of a group: use a chart"},
	} {
		files := demo(t)
		text := string(files["addons/hello/addon.yaml"].Data)
		if !strings.Contains(text, c.old) {
			t.Fatalf("the add-on does not hold %q", c.old)
		}
		own := fstest.MapFS{}
		for name, file := range files {
			if rest, ok := strings.CutPrefix(name, "addons/hello/"); ok {
				own["addons/mine/"+rest] = &fstest.MapFile{Data: []byte(strings.Replace(string(file.Data), "name: hello", "name: mine", 1))}
			}
		}
		if set, err := Load(files, own); err != nil || set.Addons["mine"].Problems != nil || !set.Addons["mine"].Own || len(set.Addons["mine"].Flow) != 4 {
			t.Fatalf("the unchanged add-on is refused: %v %v", err, set.Addons["mine"].Problems)
		}
		own["addons/mine/addon.yaml"].Data = []byte(strings.Replace(string(own["addons/mine/addon.yaml"].Data), c.old, c.new, 1))
		set, err := Load(files, own)
		if err != nil {
			t.Fatalf("a wrong add-on of the operator breaks everything: %v", err)
		}
		if err := set.Addons["mine"].Problems.Err(); err == nil || !strings.Contains(err.Error(), c.message) || fail.Code(err) != "addons.invalid" {
			t.Errorf("%q: got %v", c.new, err)
		}
		// The same mistake in a shipped add-on stops the build.
		files["addons/hello/addon.yaml"].Data = []byte(strings.Replace(text, c.old, c.new, 1))
		if _, err := Load(files, nil); err == nil || !strings.Contains(err.Error(), c.message) {
			t.Errorf("%q in a shipped add-on: got %v", c.new, err)
		}
	}
	files := demo(t)
	own, _ := fs.Sub(files, ".")
	if set, err := Load(files, own); err != nil || !strings.Contains(set.Addons["hello"].Problems.Error(), "Bootwright has an add-on with this name") {
		t.Errorf("got %v", err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir+"/addons/mine", os.DirFS("testdata/build/addons/hello")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", dir+"/addons/mine/k8s/base/users.yaml"); err != nil {
		t.Fatal(err)
	}
	if set, err := Load(files, os.DirFS(dir)); err != nil || !strings.Contains(set.Addons["mine"].Problems.Error(), "symbolic link") {
		t.Errorf("got %v", err)
	}
}
