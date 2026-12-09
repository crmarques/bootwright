package kubevirt

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func hostWithFailures(t *testing.T, failures string) (HostRequest, string, []byte) {
	t.Helper()
	block, request := hostBlock(t), hostRequest(t)
	var members map[string]json.RawMessage
	if err := json.Unmarshal(provedHostEvidence(t, block, "cluster-1").Evidence, &members); err != nil {
		t.Fatal(err)
	}
	members["failures"] = json.RawMessage(failures)
	data, err := json.Marshal(members)
	if err != nil {
		t.Fatal(err)
	}
	return request, block.RequestDigest, data
}

func TestHostileHostFailureDetailIsWithheld(t *testing.T) {
	hostile := strings.Repeat(`\u001b[31m`, 4096)
	request, digest, data := hostWithFailures(t, `[{"cause":"read-refused","detail":"`+hostile+`"}]`)
	err := ValidateHostPresence(data, request, digest)
	found := diagnostics.Of(err)
	if len(found) != 1 || found[0].Code != "kubevirt.host-unproved" {
		t.Fatalf("got %v", err)
	}
	message := found[0].Message
	if !strings.Contains(message, "the host refused a read (host detail: <withheld: 20480 bytes>)") {
		t.Fatalf("the cause or its withheld detail is missing: %q", message)
	}
	if strings.ContainsAny(message, "\x1b") || strings.Contains(message, "HTTP 500") || strings.Contains(message, "[31m") {
		t.Fatalf("the message carries detail bytes: %q", message)
	}
	request, digest, data = hostWithFailures(t, `[{"cause":"namespace-absent","detail":"guests"}]`)
	if message := diagnostics.Of(ValidateHostPresence(data, request, digest))[0].Message; !strings.HasSuffix(message, "the operator creates it (host detail: guests)") {
		t.Fatalf("a bounded detail was not kept: %q", message)
	}
}

func TestEveryHostCauseRendersItsSentence(t *testing.T) {
	seen := map[string]bool{}
	for _, cause := range HostCause("").Values() {
		if seen[cause] || strings.ContainsAny(cause, " _ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			t.Fatalf("cause %q is duplicated or not kebab-case", cause)
		}
		seen[cause] = true
		request, digest, data := hostWithFailures(t, `[{"cause":"`+cause+`","detail":""}]`)
		message := diagnostics.Of(ValidateHostPresence(data, request, digest))[0].Message
		want := HostFailure{Cause: HostCause(cause)}.Sentence()
		if want == "" || strings.Contains(want, "unknown cause") || !strings.HasSuffix(message, want) || strings.Contains(message, "host detail") {
			t.Fatalf("cause %q rendered %q, want the sentence %q", cause, message, want)
		}
	}
	if sentence := (HostFailure{Cause: credentialRefused}).Sentence(); !strings.Contains(sentence, "--authorize rebind=<kubeconfig Secret>") {
		t.Fatalf("the credential cause lost its remedy: %q", sentence)
	}
}

func TestAnUnknownOrMissingHostCauseIsMalformedEvidence(t *testing.T) {
	for _, failures := range []string{`[{"cause":"invented","detail":""}]`, `[{"cause":"","detail":""}]`, `[{"detail":"x"}]`,
		`[{"cause":"read-refused","detail":1}]`, `[{"cause":"read-refused","detail":"x","extra":1}]`, `["the namespace guests does not exist"]`} {
		request, digest, data := hostWithFailures(t, failures)
		err := ValidateHostPresence(data, request, digest)
		if found := diagnostics.Of(err); len(found) != 1 || found[0].Code != "records.evidence-unreadable" {
			t.Errorf("failures %s: %v", failures, err)
		}
	}
}

func TestHostileEvidenceTextWithholdsOnlyTextFields(t *testing.T) {
	block, request := hostBlock(t), hostRequest(t)
	var members map[string]json.RawMessage
	if err := json.Unmarshal(provedHostEvidence(t, block, "cluster-1").Evidence, &members); err != nil {
		t.Fatal(err)
	}
	hostile, _ := json.Marshal("\x1b[31m" + strings.Repeat("v", 1<<10))
	members["version"], members["uploadProxy"] = hostile, hostile
	data, _ := json.Marshal(members)
	if err := ValidateHostPresence(data, request, block.RequestDigest); err != nil {
		t.Fatalf("hostile informational text refused the proof: %v", diagnostics.Of(err))
	}
	var evidence HostEvidence
	if err := json.Unmarshal(data, &evidence); err != nil || !evidence.Version.Withheld() || evidence.Version.Render() != "<withheld: 1029 bytes>" {
		t.Fatalf("version = %+v %v", evidence.Version, err)
	}
	for field, value := range map[string]string{"kubeSystemUID": "a\nb", "server": "https://api.host.example.test/\x1b", "storageClass": "Guest Block",
		"macPool": "sideways", "rootVolumeMode": "Tape", "request": strings.Repeat("A", 64)} {
		members := map[string]json.RawMessage{}
		_ = json.Unmarshal(data, &members)
		members[field], _ = json.Marshal(value)
		changed, _ := json.Marshal(members)
		if found := diagnostics.Of(ValidateHostPresence(changed, request, block.RequestDigest)); len(found) != 1 || found[0].Code != "records.evidence-unreadable" {
			t.Errorf("field %s = %q was not refused as unreadable: %+v", field, value, found)
		}
	}
}

func TestThePythonCauseTupleIsTheGoCauseListInOrder(t *testing.T) {
	data, err := os.ReadFile("../../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/kubevirt_causes.py")
	if err != nil {
		t.Fatal(err)
	}
	tuple := regexp.MustCompile(`(?s)HOST_CAUSES = \((.*?)\n\)`).FindSubmatch(data)
	if tuple == nil {
		t.Fatal("kubevirt_causes.py declares no HOST_CAUSES tuple")
	}
	var python []string
	for _, quoted := range regexp.MustCompile(`"([a-z-]+)"`).FindAllSubmatch(tuple[1], -1) {
		python = append(python, string(quoted[1]))
	}
	if !slices.Equal(python, HostCause("").Values()) {
		t.Fatalf("Python causes %v differ from Go %v", python, HostCause("").Values())
	}
}
