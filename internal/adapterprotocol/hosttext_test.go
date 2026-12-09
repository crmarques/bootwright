package adapterprotocol

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type shortBound struct{}

func (shortBound) MaxBytes() int { return 8 }
func (shortBound) Unicode() bool { return false }

func TestHostTextWithholdsOversizedAndControlText(t *testing.T) {
	for _, test := range []struct {
		name, json, rendered string
		kept                 bool
	}{
		{"exact bound", `"` + strings.Repeat("a", 8) + `"`, strings.Repeat("a", 8), true},
		{"over the bound", `"` + strings.Repeat("a", 9) + `"`, "<withheld: 9 bytes>", false},
		{"empty", `""`, "", true},
		{"escape", `"\u001b[31mred"`, "<withheld: 8 bytes>", false},
		{"bell", `"a\u0007"`, "<withheld: 2 bytes>", false},
		{"nul", `"\u0000"`, "<withheld: 1 bytes>", false},
		{"newline", `"a\nb"`, "<withheld: 3 bytes>", false},
		{"carriage return", `"a\rb"`, "<withheld: 3 bytes>", false},
		{"unicode past an ASCII bound", `"café"`, "<withheld: 5 bytes>", false},
		{"lone surrogate", `"\ud800"`, "<withheld: 3 bytes>", false},
		{"invalid UTF-8", "\"a\xffb\"", "<withheld: 5 bytes>", false},
		{"a literal backslash escape", `"\\u001b"`, `\u001b`, true},
		{"a withheld literal", `"<withheld: 20480 bytes>"`, "<withheld: 20480 bytes>", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got HostText[shortBound]
			if err := json.Unmarshal([]byte(test.json), &got); err != nil {
				t.Fatalf("a string past its bound must still decode: %v", err)
			}
			if got.Render() != test.rendered || got.Withheld() == test.kept {
				t.Fatalf("got %q withheld=%v, want %q kept=%v", got.Render(), got.Withheld(), test.rendered, test.kept)
			}
			if _, kept := got.Text(); kept != test.kept || got.Equal(test.rendered) != test.kept {
				t.Fatalf("Text/Equal disagree with Withheld for %q", test.rendered)
			}
		})
	}
	for _, malformed := range []string{`1`, `true`, `null`, `{}`, `["a"]`, ``} {
		var got HostText[DefaultBound]
		if err := got.UnmarshalJSON([]byte(malformed)); err == nil {
			t.Fatalf("a non-string %q decoded as %+v", malformed, got)
		}
	}
}

func TestHostTextReencodesWithheldCanonically(t *testing.T) {
	var got Text
	if err := json.Unmarshal([]byte(`"`+strings.Repeat("\x1b", 20)+`"`), &got); err == nil {
		t.Fatal("a raw control byte is not JSON")
	}
	if err := json.Unmarshal([]byte(`"`+strings.Repeat(`\u001b`, 20480)+`"`), &got); err != nil {
		t.Fatal(err)
	}
	var buffer strings.Builder
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(got); err != nil || buffer.String() != "\"<withheld: 20480 bytes>\"\n" {
		t.Fatalf("%s %v", buffer.String(), err)
	}
	encoded := []byte(strings.TrimSpace(buffer.String()))
	var again Text
	if err := json.Unmarshal(encoded, &again); err != nil || again != got || strings.Contains(string(encoded), "\x1b") {
		t.Fatalf("a re-frozen copy is not canonical: %+v %v", again, err)
	}
	if got.Equal("<withheld: 20480 bytes>") {
		t.Fatal("withheld text must never equal an expected value")
	}
}

func TestIdentifiersAndEnumsRefuseOutOfGrammarValues(t *testing.T) {
	cases := []struct {
		name   string
		decode func(string) error
		valid  []string
		bad    []string
	}{
		{"UID", func(v string) error { var u UID; return u.UnmarshalText([]byte(v)) }, []string{"", "6c1f2b8e-0000-4000-8000-000000000001", "kube-system-uid"}, []string{"-a", "a b", "a\n", strings.Repeat("a", 129), "é"}},
		{"KubernetesName", func(v string) error { var n KubernetesName; return n.UnmarshalText([]byte(v)) }, []string{"", "guest-l2", "a.b-c"}, []string{"Guest", "a_b", "-a", "a-", strings.Repeat("a", 254), "a\n"}},
		{"Digest", func(v string) error { var d Digest; return d.UnmarshalText([]byte(v)) }, []string{"", strings.Repeat("a", 64)}, []string{strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 64) + "\n"}},
		{"Origin", func(v string) error { var o Origin; return o.UnmarshalText([]byte(v)) }, []string{"", "https://api.host.example.test:6443", "https://api.host.example.test/"}, []string{"http://a.example", "https://u@a.example", "https://a.example/x", "https://a.example?x=1", "https://a.example\n"}},
	}
	for _, test := range cases {
		for _, value := range test.valid {
			if err := test.decode(value); err != nil {
				t.Errorf("%s refused %q: %v", test.name, value, err)
			}
		}
		for _, value := range test.bad {
			if err := test.decode(value); err == nil {
				t.Errorf("%s accepted %q", test.name, value)
			}
		}
	}
	var mode closedForTest
	if err := mode.UnmarshalText([]byte("Block")); err != nil || mode != "Block" {
		t.Fatal(err)
	}
	if err := mode.UnmarshalText([]byte("Other")); err == nil {
		t.Fatal("an enum accepted a value outside its set")
	}
}

type closedForTest string

func (c *closedForTest) UnmarshalText(text []byte) error {
	return ParseEnum(c, text, []string{"Filesystem", "Block"})
}

const pythonUtils = "../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/"

func pythonConstant(t *testing.T, file, name string) int {
	t.Helper()
	data, err := os.ReadFile(pythonUtils + file)
	if err != nil {
		t.Fatal(err)
	}
	matched := regexp.MustCompile(`(?m)^` + name + ` = ([0-9]+)$`).FindSubmatch(data)
	if matched == nil {
		t.Fatalf("%s does not declare %s", file, name)
	}
	value, _ := strconv.Atoi(string(matched[1]))
	return value
}

func TestThePythonMirrorsDeclareTheSameBounds(t *testing.T) {
	for _, bound := range []struct {
		file, name string
		want       int
	}{
		{"host_text.py", "DEFAULT_BOUND", DefaultBound{}.MaxBytes()},
		{"host_text.py", "VALUE_BOUND", ValueBound{}.MaxBytes()},
		{"native_diagnostics.py", "MAX_COORDINATE", NativeCoordinateBound{}.MaxBytes()},
		{"native_diagnostics.py", "MAX_CAUSE", NativeCauseBound{}.MaxBytes()},
	} {
		if got := pythonConstant(t, bound.file, bound.name); got != bound.want {
			t.Errorf("%s %s = %d, the Go bound is %d", bound.file, bound.name, got, bound.want)
		}
	}
}

func TestTypedHostTextUsesTheBoundsOfItsField(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    int
		makeText func(string) boundedHostText
	}{
		{"address", 128, func(s string) boundedHostText { return NewAddressText(s) }},
		{"image", 512, func(s string) boundedHostText { return NewImageText(s) }},
		{"name", 253, func(s string) boundedHostText { return NewNameText(s) }},
		{"path", 4096, func(s string) boundedHostText { return NewPathText(s) }},
		{"value", 200, func(s string) boundedHostText { return NewValueText(s) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exact := strings.Repeat("a", tc.limit)
			if got := tc.makeText(exact); !IsHostText(got) || got.Withheld() || !got.Equal(exact) {
				t.Fatalf("text at its bound was not kept")
			}
			for _, raw := range []string{exact + "b", "café", "a\nb"} {
				if got := tc.makeText(raw); !got.Withheld() || got.Equal(raw) {
					t.Fatalf("unsafe or oversized text of %d bytes was kept", len(raw))
				}
			}
		})
	}
}

type boundedHostText interface {
	Withheld() bool
	Equal(string) bool
}

func TestHostTextDoesNotNormalizeAnInvalidSurrogatePair(t *testing.T) {
	if got := NewText("ordinary"); got.Withheld() || !got.Equal("ordinary") {
		t.Fatal("ordinary host text was withheld")
	}
	var native HostText[NativeCauseBound]
	if err := native.UnmarshalJSON([]byte(`"\ud800\u0000"`)); err != nil || !native.Withheld() {
		t.Fatalf("malformed surrogate pair = %q (%v), want withheld text", native.Render(), err)
	}
	if err := native.UnmarshalJSON([]byte(`"missing end`)); err == nil {
		t.Fatal("truncated JSON decoded as a host string")
	}
}
