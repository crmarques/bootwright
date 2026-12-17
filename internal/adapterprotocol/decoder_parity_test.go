package adapterprotocol

import (
	"encoding/json"
	"os"
	"testing"
)

// decoderParity is shared with tests/test_adapter_protocol.py: the dispatch
// keeps exactly the warnings and progress this decoder admits.
const decoderParity = "testdata/decoder_parity.json"

type parityCase struct {
	Name     string
	Accepted bool
	JSON     string
}

func TestTheDecoderAdmitsWhatTheSharedParityCasesSay(t *testing.T) {
	data, err := os.ReadFile(decoderParity)
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string][]parityCase
	if err := json.Unmarshal(data, &cases); err != nil || len(cases["warning"]) == 0 || len(cases["progress"]) == 0 {
		t.Fatalf("read %s: %v", decoderParity, err)
	}
	line := map[string]func(string) string{
		"warning": func(entry string) string {
			return `{"evidence":{"ready":true},"outcome":"changed","phase":"completed","warnings":[` + entry + `]}`
		},
		"progress": func(value string) string {
			return `{"group":"x","phase":"group","progress":` + value + `,"status":"running"}`
		},
	}
	for kind, group := range cases {
		for _, c := range group {
			_, err := Decode([]byte(line[kind](c.JSON)), Lifecycle)
			if (err == nil) != c.Accepted {
				t.Errorf("%s %q: decoder accepted=%v, want %v (%v)", kind, c.Name, err == nil, c.Accepted, err)
			}
		}
	}
}
