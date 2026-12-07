package operationstore

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestUnreadableOperationNamesItsRegisteringBuildWithoutAdoptingTheRecord(t *testing.T) {
	plan := testPlan(t, "alpha")
	operation := testOperation(t, plan)
	data, err := encode(operation, MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	// Removing a required member reproduces a record from a different format,
	// without keeping a reader or fixture for that format.
	data = bytes.Replace(data, []byte(`"contracts":{"artifact-server-nginx-v1":"`+strings.Repeat("4", 64)+`"},`), nil, 1)
	for name, running := range map[string]Executable{
		"another build":         {Version: "devel", Commit: "fedcba1"},
		"the registering build": operation.Executable,
	} {
		t.Run(name, func(t *testing.T) {
			store, area := newStore(t)
			store = store.Running(running)
			recordPath := operation.ID + "/operation.json"
			area.files[recordPath] = bytes.Clone(data)
			_, err := store.ReadOperation(context.Background(), operation.ID)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" || !strings.Contains(reported[0].Message, `build "devel" at commit "abcdef1"`) {
				t.Fatalf("refusal does not name the registering build: %+v", reported)
			}
			remedy := reported[0].Remediation
			if remedy == "" || strings.Contains(remedy, "bootwright status") {
				t.Fatalf("unreadable record sends the operator back to status: %q", remedy)
			}
			if running == operation.Executable {
				if strings.Contains(remedy, "backup") || remedy != damagedRecordRemedy {
					t.Fatalf("the registering build refuses without the context's deletion as its exit: %q", remedy)
				}
			} else if !strings.Contains(remedy, `build "devel" at commit "abcdef1"`) {
				t.Fatalf("remedy does not name the registering build: %q", remedy)
			}
			if !bytes.Equal(area.files[recordPath], data) || len(area.files) != 1 {
				t.Fatal("reading an unsupported record changed durable state")
			}
		})
	}
}

func TestAnUnsupportedOperationMemberStillNamesItsRegisteringBuild(t *testing.T) {
	data, err := encode(testOperation(t, testPlan(t, "alpha")), MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("{"), []byte(`{"unsupported":true,`), 1)
	var operation Operation
	reported := diagnostics.Of(decodeUnder(data, MaxOperationBytes, &operation, nil))
	if len(reported) != 1 || !strings.Contains(reported[0].Message, "malformed or unsupported") || !strings.Contains(reported[0].Remediation, `build "devel" at commit "abcdef1"`) {
		t.Fatalf("unsupported operation did not name its build: %+v", reported)
	}
}

func TestAnEarlierOperationStampNamesItsWriterWithoutProvingTheSameBinary(t *testing.T) {
	data, err := encode(testOperation(t, testPlan(t, "alpha")), MaxOperationBytes)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`,"sha256":"`+strings.Repeat("c", 64)+`","modified":false`), nil, 1)
	running := Executable{Version: "devel", Commit: "abcdef1", SHA256: strings.Repeat("a", 64)}
	var operation Operation
	reported := diagnostics.Of(decodeUnder(data, MaxOperationBytes, &operation, &running))
	if len(reported) != 1 || reported[0].Code != "operations.record-unsupported" ||
		!strings.Contains(reported[0].Remediation, `build "devel" at commit "abcdef1"`) ||
		strings.Contains(reported[0].Message, "this executable") {
		t.Fatalf("an earlier operation stamp failed to identify the registering build: %+v", reported)
	}
}

func TestUnreadableOperationDoesNotTrustAnAmbiguousExecutableHint(t *testing.T) {
	const executable = `{"version":"devel","commit":"abcdef1"}`
	for name, member := range map[string]string{
		"missing":                "",
		"empty":                  `"executable":{"version":"","commit":""},`,
		"case variant":           `"Executable":` + executable + `,`,
		"duplicate":              `"executable":` + executable + `,"executable":` + executable + `,`,
		"case variant duplicate": `"Executable":` + executable + `,"executable":` + executable + `,`,
		"noncanonical":           `"executable":{"commit":"abcdef1","version":"devel"},`,
		"oversized":              `"executable":{"version":"devel","commit":"` + strings.Repeat("a", maxIdentifier+1) + `"},`,
	} {
		t.Run(name, func(t *testing.T) {
			var operation Operation
			reported := diagnostics.Of(decodeUnder([]byte(`{`+member+`"version":1}`+"\n"), MaxOperationBytes, &operation, nil))
			if len(reported) != 1 || strings.Contains(reported[0].Message, "abcdef1") || reported[0].Remediation == "" || strings.Contains(reported[0].Remediation, "bootwright status") {
				t.Fatalf("ambiguous identity became a build hint or a status loop: %+v", reported)
			}
		})
	}
}

// A lifecycle record reads back only as the exact canonical bytes its type
// encodes, LF-terminated, and every other encoding refuses in its own words.
func TestTheLifecycleRecordRefusesEachNonCanonicalEncodingInItsOwnWords(t *testing.T) {
	const exact = `{"version":1,"current":"op-abababababababababababababababab"}` + "\n"
	var index Index
	if err := decode([]byte(exact), MaxIndexBytes, &index); err != nil {
		t.Fatalf("the canonical record refused: %v", err)
	}
	for name, tc := range map[string]struct{ data, message string }{
		"an undeclared member":  {`{"undeclared":true,"version":1,"current":"op-abababababababababababababababab"}` + "\n", "lifecycle record is malformed or unsupported"},
		"a case-variant member": {`{"Version":2,"version":1,"current":"op-abababababababababababababababab"}` + "\n", "lifecycle record is not canonical"},
		"a duplicate member":    {`{"version":2,"version":1,"current":"op-abababababababababababababababab"}` + "\n", "lifecycle record is not canonical"},
		"trailing data":         {exact + "x", "lifecycle record contains trailing data"},
		"a space after a colon": {`{"version": 1,"current":"op-abababababababababababababababab"}` + "\n", "lifecycle record is not canonical"},
		"a missing line feed":   {exact[:len(exact)-1], "lifecycle record is not canonical"},
		"a doubled line feed":   {exact + "\n", "lifecycle record is not canonical"},
	} {
		var index Index
		code := "operations.record-unsupported"
		if strings.Contains(tc.message, "trailing data") {
			code = "operations.record-invalid"
		}
		reported := diagnostics.Of(decode([]byte(tc.data), MaxIndexBytes, &index))
		if len(reported) != 1 || reported[0].Code != code || reported[0].Message != tc.message {
			t.Errorf("%s: refusal = %+v, want %s %q", name, reported, code, tc.message)
		}
	}
}

func TestPlanAndRemovalRecordEnvelopesFitTheReservedBytes(t *testing.T) {
	if needed := 2*MaxPlanBytes + 2*MaxOperationBytes + MaxIndexBytes; needed > ReservedBytes {
		t.Fatalf("apply and removal record envelopes need %d bytes, reserve holds %d", needed, ReservedBytes)
	}
}

// A record a later build wrote with a member this build does not know still
// refuses, and names the build its own build member names when exactly one
// member spelled build holds a valid build in its canonical encoding, so the
// remedy is the build that can read it, unless that build is this executable.
func TestARecordWithAnUnknownMemberNamesTheBuildThatWroteIt(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	named := &Build{AutomationDigest: digest, ContentDigest: digest, Executable: Executable{Version: "v0.9.0", Commit: "abc123", SHA256: strings.Repeat("e", 64)}}
	written := func(build *Build, member string) []byte {
		var recorded Build
		if build != nil {
			recorded = *build
		}
		data, err := encode(Attempt{Version: 1, Block: "alpha", Number: 1, Phase: "running", Build: recorded,
			Started: "2026-10-26T00:00:00Z", Updated: "2026-10-26T00:00:00Z"}, MaxAttemptBytes)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Replace(data, []byte("{"), []byte(`{"later":true,`+member), 1)
	}
	plain := "lifecycle record is malformed or unsupported"
	unsupported := operationsRecordUnsupported.Code
	writer := `build "v0.9.0" at commit "abc123" (sha256:` + strings.Repeat("e", 64) + ")"
	retry := "continue or remove this operation with " + writer + ", which reads the record"
	for name, tc := range map[string]struct {
		build                *Build
		member               string
		running              *Executable
		message, remediation string
	}{
		"a named build":          {named, "", nil, plain + "; " + writer + " wrote it", retry},
		"another running build":  {named, "", &Executable{Version: "v1.0.0", Commit: "def456"}, plain + "; " + writer + " wrote it", retry},
		"the running build":      {named, "", &named.Executable, plain + "; it names " + writer + ", this executable", damagedRecordRemedy},
		"an unidentified build":  {&Build{AutomationDigest: digest, ContentDigest: digest}, "", &Executable{}, plain, laterBuildRemedy},
		"an invalid build":       {&Build{AutomationDigest: "x", ContentDigest: digest}, "", nil, plain, laterBuildRemedy},
		"no build":               {nil, "", nil, plain, laterBuildRemedy},
		"a case-variant member":  {nil, `"Build":{"automationDigest":"` + digest + `","contentDigest":"` + digest + `","executable":{"version":"v0.9.0","commit":"abc123"}},`, nil, plain, laterBuildRemedy},
		"a second build member":  {named, `"build":{"automationDigest":"` + digest + `","contentDigest":"` + digest + `","executable":{"version":"v0.8.0","commit":"abc"}},`, nil, plain, laterBuildRemedy},
		"a non-canonical member": {nil, `"build":{"contentDigest":"` + digest + `","automationDigest":"` + digest + `","executable":{"version":"v0.9.0","commit":"abc123"}},`, nil, plain, laterBuildRemedy},
	} {
		var record Attempt
		reported := diagnostics.Of(decodeUnder(written(tc.build, tc.member), MaxAttemptBytes, &record, tc.running))
		if len(reported) != 1 || reported[0].Code != unsupported || reported[0].Message != tc.message || reported[0].Remediation != tc.remediation {
			t.Errorf("%s: refusal = %+v, want %s %q remedied by %q", name, reported, unsupported, tc.message, tc.remediation)
		}
	}
}

func TestAnEarlierAttemptNamesItsOwnWriterInsteadOfTheRegisteringBuild(t *testing.T) {
	digest := strings.Repeat("a", 64)
	registering := func() (Build, bool) {
		return Build{Executable: Executable{Version: "devel", Commit: "registering", SHA256: strings.Repeat("b", 64)}}, true
	}
	for _, modification := range []string{"", `,"modified":true`} {
		data := []byte(`{"build":{"automationDigest":"` + digest + `","contentDigest":"` + digest +
			`","executable":{"version":"devel","commit":"earlier"}` + modification + "}}\n")
		reports := diagnostics.Of(unsupportedRecord(data, "the attempt record is unsupported", &Attempt{}, nil, registering, false))
		if len(reports) != 1 || !strings.Contains(reports[0].Remediation, `commit "earlier"`) {
			t.Fatalf("an unreadable attempt's earlier writer was not identified: %+v", reports)
		}
		if err := decode(data, MaxAttemptBytes, &Attempt{}); err == nil {
			t.Fatal("a writer hint admitted a previous record shape")
		}
	}
}
