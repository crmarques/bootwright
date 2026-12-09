package artifactserver

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
)

func listenerDocument(field, value string) string {
	listener := map[string]string{
		"address": `"192.0.2.1"`, "fingerprint": `""`, "name": `"https"`, "port": `443`, "protocol": `"http"`, "status": `"HTTP/1.1 404 Not Found"`,
	}
	listener[field] = value
	var members []string
	for key, text := range listener {
		members = append(members, `"`+key+`":`+text)
	}
	return `{"absent":false,"container":"image","contentRoot":true,"listeners":[{` + strings.Join(members, ",") +
		`}],"postcondition":true,"request":"` + strings.Repeat("a", 64) + `","startedAfterFiles":true,"unit":"active"}`
}

func TestArtifactServerEvidenceRefusesHostileText(t *testing.T) {
	for name, text := range map[string]string{
		"large": strings.Repeat("a", 30000), "escape": `\u001b[31m`, "newline": `a\nb`, "nul": `a\u0000b`, "non-ASCII": "café", "over": strings.Repeat("a", 201),
	} {
		for _, field := range []string{"status", "name", "address"} {
			evidence, err := managedservice.DecodeKindEvidence[Evidence](noun, []byte(listenerDocument(field, `"`+text+`"`)))
			if err != nil {
				t.Fatalf("%s %s: host text must still decode: %v", field, name, err)
			}
			listener := evidence.Listeners[0]
			if httpStatus(listener.Status) && field == "status" {
				t.Fatalf("a withheld status %s must not read as an HTTP status line", name)
			}
			if field == "name" && listener.Name.Equal("https") {
				t.Fatalf("a hostile name %s equals a declared one", name)
			}
		}
	}
	for field, values := range map[string][]string{
		"protocol": {`"ftp"`, `"HTTP"`, `"http\n"`}, "fingerprint": {`"bound"`, `"` + strings.Repeat("A", 64) + `"`, `"\u001b"`},
	} {
		for _, value := range values {
			if _, err := managedservice.DecodeKindEvidence[Evidence](noun, []byte(listenerDocument(field, value))); err == nil {
				t.Fatalf("%s %s decoded; an identifier outside its grammar refuses the evidence", field, value)
			}
		}
	}
}
