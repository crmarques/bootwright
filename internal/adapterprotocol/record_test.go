package adapterprotocol

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func refuses(t *testing.T, admission Admission, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if record, err := Decode([]byte(line), admission); err == nil {
			t.Errorf("accepted %q as %+v", line, record)
		}
	}
}

func accepts(t *testing.T, admission Admission, lines ...string) []Record {
	t.Helper()
	var records []Record
	for _, line := range lines {
		record, err := Decode([]byte(line), admission)
		if err != nil {
			t.Errorf("refused %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func TestDecodeRefusesCaseVariantDuplicateMembers(t *testing.T) {
	for _, admission := range []Admission{Lifecycle, Controller} {
		refuses(t, admission,
			`{"ack":"0123456789abcdef","phase":"loaded","Phase":"loaded"}`,
			`{"Phase":"loaded","phase":"loaded"}`,
			`{"ack":"0123456789abcdef","phase":"loaded","phase":"loaded"}`,
			`{"ack":"0123456789abcdef","phase":"loaded","phase":"continue"}`,
			`{"evidence":{"A":1,"a":2},"outcome":"changed","phase":"completed"}`,
			`{"evidence":{"x":{"Key":1,"kEY":2}},"outcome":"changed","phase":"completed"}`,
		)
	}
	refuses(t, Controller, `{"ack":"fedcba9876543210","phase":"prepared","preparation":{"addedSources":[],"inventorySHA256":"x","inventorySHA256":"y"}}`)
}

func TestDecodeRefusesNullOrNonObjectEvidence(t *testing.T) {
	for _, evidence := range []string{`null`, `"x"`, `1`, `[]`, `[{"a":1}]`, `{}`, `true`} {
		for _, admission := range []Admission{Lifecycle, Controller} {
			refuses(t, admission, `{"evidence":`+evidence+`,"outcome":"changed","phase":"completed"}`)
		}
	}
	accepts(t, Lifecycle, `{"evidence":{"absent":false},"outcome":"changed","phase":"completed"}`)
}

func TestAProjectionReadingBelongsOnlyToALifecycleCompletion(t *testing.T) {
	const line = `{"evidence":{"proof":true},"outcome":"unchanged","phase":"completed","projection":{"version":"1"}}`
	got := accepts(t, Lifecycle, line)[0]
	if string(got.Evidence) != `{"proof":true}` || string(got.Projection) != `{"version":"1"}` {
		t.Fatalf("the projection was not separate from evidence: %+v", got)
	}
	refuses(t, Controller, line)
	refuses(t, Lifecycle, `{"ack":"0123456789abcdef","phase":"loaded","projection":{"version":"1"}}`,
		`{"evidence":{"proof":true},"outcome":"unchanged","phase":"completed","projection":[]}`)
}

func TestAnOversizedProjectionRecordIsRefused(t *testing.T) {
	projection := `{"label":"` + strings.Repeat("a", MaxProjection) + `"}`
	line := `{"evidence":{"proof":true},"outcome":"unchanged","phase":"completed","projection":` + projection + `}`
	if _, err := Decode([]byte(line), Lifecycle); err == nil {
		t.Fatal("accepted a projection outside the bound")
	}
}

func TestDecodeRefusesNonCanonicalSpacing(t *testing.T) {
	for _, line := range []string{
		`{"phase": "loaded"}`,
		`{"phase" :"loaded"}`,
		`{"group":"boot", "phase":"group","status":"running"}`,
		` {"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"ack":"0123456789abcdef","phase":"loaded"} `,
		"{\"phase\":\t\"loaded\"}",
		"{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\r",
		"{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n",
		`{"evidence":{"a": 1},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":[1, 2]},"outcome":"changed","phase":"completed"}`,
		`{"ack":"0123456789abcdef","phase":"loaded"} {"ack":"0123456789abcdef","phase":"loaded"}`,
	} {
		refuses(t, Lifecycle, line)
	}
	records := accepts(t, Lifecycle,
		`{"group":"pull the image","phase":"group","status":"running"}`,
		`{"evidence":{"a":"one, two: \"three\" \\ four"},"outcome":"changed","phase":"completed"}`,
	)
	if len(records) != 2 || records[0].Group != "pull the image" {
		t.Fatalf("records = %+v, want a group whose name holds spaces", records)
	}
}

func TestDecodeRefusesUnsortedMembersAndNonASCII(t *testing.T) {
	refuses(t, Lifecycle,
		`{"phase":"group","group":"boot","status":"running"}`,
		`{"group":"boot","status":"running","phase":"group"}`,
		`{"outcome":"changed","evidence":{"a":1},"phase":"completed"}`,
		`{"evidence":{"b":1,"a":2},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":[{"z":1,"y":2}]},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":"caf`+"\u00e9"+`"},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":"`+"\x7f"+`"},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":"`+"\x01"+`"},"outcome":"changed","phase":"completed"}`,
	)
	refuses(t, Controller, `{"phase":"refused","source":"tool-helm","reason":"timeout"}`)
	accepts(t, Lifecycle,
		`{"evidence":{"A":1,"B":2,"c":3},"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":"caf\u00e9"},"outcome":"changed","phase":"completed"}`,
	)
}

func TestDecodeAdmitsEachRunnersPhasesOnly(t *testing.T) {
	refuses(t, Lifecycle,
		`{"phase":"native"}`,
		`{"ack":"13579bdf2468ace0","phase":"continue"}`,
		`{"phase":"refused","reason":"timeout","source":"tool-helm"}`,
		`{"phase":"unknown"}`,
		`{"phase":1}`,
		`{"phase":null}`,
	)
	refuses(t, Controller,
		`{"group":"boot","phase":"group","status":"running"}`,
		`{"host":"node-1","kind":"failed","phase":"stopped","task":"wait"}`,
		`{"phase":"unknown"}`,
	)
	lifecycle := accepts(t, Lifecycle,
		`{"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"group":"pull-image","phase":"group","status":"running"}`,
		`{"phase":"refused","reason":"identity-mismatch"}`,
		`{"evidence":{"absent":false},"outcome":"changed","phase":"completed"}`,
	)
	controller := accepts(t, Controller,
		`{"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":{"addedSources":[],"inventorySHA256":"`+sha+`"}}`,
		`{"phase":"native"}`,
		`{"ack":"13579bdf2468ace0","phase":"continue"}`,
		`{"phase":"refused","reason":"release-stamp"}`,
		`{"phase":"refused","reason":"timeout","source":"tool-helm"}`,
		`{"evidence":{"absent":false},"outcome":"unchanged","phase":"completed"}`,
	)
	phases := func(records []Record) []string {
		var names []string
		for _, record := range records {
			names = append(names, record.Phase)
		}
		return names
	}
	if got := phases(lifecycle); !slices.Equal(got, []string{"loaded", "group", "refused", "completed"}) {
		t.Fatalf("lifecycle phases = %v", got)
	}
	if got := phases(controller); !slices.Equal(got, []string{"loaded", "prepared", "native", "continue", "refused", "refused", "completed"}) {
		t.Fatalf("controller phases = %v", got)
	}
	if controller[5].Source != "tool-helm" || controller[5].Reason != "timeout" || controller[4].Source != "" {
		t.Fatalf("controller refusals = %+v and %+v", controller[4], controller[5])
	}
}

func TestAStoppedRecordNamesOnlyATaskARoleAHostAndAKind(t *testing.T) {
	stopped := accepts(t, Lifecycle,
		`{"host":"node-1","kind":"failed","phase":"stopped","role":"bootwright.core.managed_os","task":"wait for the installer"}`,
		`{"host":"node-1.lab","kind":"unreachable","phase":"stopped","task":"gather"}`,
	)
	if got := *stopped[0].Stop; got != (Stop{Task: "wait for the installer", Role: "bootwright.core.managed_os", Host: "node-1", Kind: "failed"}) {
		t.Fatalf("the stop reads %+v", got)
	}
	refuses(t, Lifecycle,
		`{"host":"node-1","kind":"refused","phase":"stopped","task":"wait"}`,
		`{"host":"node 1","kind":"failed","phase":"stopped","task":"wait"}`,
		`{"host":"node-1","kind":"failed","phase":"stopped","task":""}`,
		`{"host":"node-1","kind":"failed","phase":"stopped","task":"`+strings.Repeat("t", maxStopTask+1)+`"}`,
		`{"host":"node-1","kind":"failed","phase":"stopped","task":"a\u0007b"}`,
		`{"host":"node-1","kind":"failed","phase":"stopped","role":"a/b","task":"wait"}`,
		`{"host":"node-1","kind":"failed","msg":"x","phase":"stopped","task":"wait"}`,
		`{"kind":"failed","phase":"stopped","task":"wait"}`,
		`{"host":"node-1","kind":"unreachable","message":"x","phase":"stopped","task":"wait"}`,
		`{"host":"node-1","kind":"failed","message":"","phase":"stopped","task":"wait"}`,
		`{"host":"node-1","kind":"failed","message":"a\nb","phase":"stopped","task":"wait"}`,
		`{"host":"node-1","kind":"failed","message":"`+strings.Repeat("m", maxStopMessage+1)+`","phase":"stopped","task":"wait"}`,
	)
}

// Proves: OUTPUT-33.
func TestAStoppedRecordMayCarryABoundedMessage(t *testing.T) {
	stopped := accepts(t, Lifecycle,
		`{"host":"node-1","kind":"failed","message":"disk discovery stopped during owned discovery power-on (phase power-on): a management-controller request failed","phase":"stopped","task":"Stop"}`,
	)
	if got := stopped[0].Stop.Message; !strings.HasPrefix(got, "disk discovery stopped during owned discovery power-on") {
		t.Fatalf("the stop message reads %q", got)
	}
}

func TestPreparedIsAdmittedForLifecycleRuns(t *testing.T) {
	records := accepts(t, Lifecycle,
		`{"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":{"marker":"aaaaaaaa"}}`,
	)
	if len(records) != 2 || records[1].Phase != "prepared" || string(records[1].Preparation) != `{"marker":"aaaaaaaa"}` {
		t.Fatalf("records = %+v, want the preparation as written", records)
	}
	refuses(t, Lifecycle,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":"marker"}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":{"marker":"a"},"reason":"x"}`,
		`{"ack":"fedcba9876543210","phase":"prepared"}`,
	)
}

func TestDecodeHoldsEachPhaseToItsExactFields(t *testing.T) {
	refuses(t, Lifecycle,
		`{"evidence":{"a":1},"group":"boot","outcome":"changed","phase":"completed"}`,
		`{"group":"boot","phase":"group","status":"bogus"}`,
		`{"group":"boot","phase":"group","status":""}`,
		`{"group":"","phase":"group","status":"running"}`,
		`{"group":1,"phase":"group","status":"running"}`,
		`{"phase":"refused","reason":""}`,
		`{"extra":1,"phase":"loaded"}`,
		`{"evidence":{"a":1},"phase":"loaded"}`,
		`{"ack":"0123456789abcdef","phase":"loaded","reason":"identity-mismatch"}`,
		`{"group":"pull-image","phase":"group"}`,
		`{"group":"pull-image","phase":"group","reason":"identity-mismatch","status":"running"}`,
		`{"evidence":{"a":1},"outcome":"done","phase":"completed"}`,
		`{"outcome":"changed","phase":"completed"}`,
		`{"evidence":{"a":1},"outcome":"changed","phase":"completed","reason":"identity-mismatch"}`,
		`{"phase":"refused"}`,
		`{"outcome":"changed","phase":"refused","reason":"identity-mismatch"}`,
		`{"group":"read-state","phase":"refused","reason":"identity-mismatch"}`,
		`not json`,
		`{"ack":"0123456789abcdef","phase":"loaded"}}`,
		`{"ack":"0123456789abcdef","phase":"loaded"}]`,
		`{"ack":"0123456789abcdef","phase":"loaded"}{"ack":"0123456789abcdef","phase":"loaded"}`,
		`["phase","loaded"]`,
		`"loaded"`,
		`{}`,
		``,
	)
	refuses(t, Controller,
		`{"evidence":{},"phase":"continue"}`,
		`{"outcome":"changed","phase":"prepared","preparation":{"addedSources":null,"inventorySHA256":"x"}}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":null}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":[]}`,
		`{"ack":"fedcba9876543210","phase":"prepared"}`,
		`{"phase":"refused","reason":"timeout","source":""}`,
		`{"phase":"refused","reason":"release-stamp","outcome":"changed"}`,
	)
	nested := `{"evidence":` + strings.Repeat(`{"a":`, 15) + `1` + strings.Repeat(`}`, 15) + `,"outcome":"changed","phase":"completed"}`
	accepts(t, Lifecycle, nested)
	refuses(t, Lifecycle, `{"evidence":`+strings.Repeat(`{"a":`, 16)+`1`+strings.Repeat(`}`, 16)+`,"outcome":"changed","phase":"completed"}`)
}

func read(input string, admission Admission) ([]Record, error) {
	out := make(chan Record, 8192)
	err := Read(strings.NewReader(input), admission, nil, out)
	close(out)
	var records []Record
	for record := range out {
		records = append(records, record)
	}
	return records, err
}

func TestReadIsBoundedInRecordsAndLength(t *testing.T) {
	for _, bound := range []struct {
		admission Admission
		records   int
	}{{Lifecycle, 64}, {Controller, 132}} {
		if records, err := read(strings.Repeat("{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n", bound.records), bound.admission); err != nil || len(records) != bound.records {
			t.Fatalf("%d records read %d (%v)", bound.records, len(records), err)
		}
		if _, err := read(strings.Repeat("{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n", bound.records+1), bound.admission); err == nil {
			t.Fatalf("record %d was read", bound.records+1)
		}
	}
	running := strings.Repeat(`{"group":"erase-1","phase":"group","progress":{"completed":1,"total":2},"status":"running"}`+"\n", 4096)
	if records, err := read(strings.Repeat("{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n", 64)+running, Lifecycle); err != nil || len(records) != 64+4096 {
		t.Fatalf("64 records and 4096 running groups read %d (%v)", len(records), err)
	}
	if records, err := read(running+`{"group":"erase-1","phase":"group","status":"running"}`+"\n", Lifecycle); err != nil || len(records) != 4096 {
		t.Fatalf("running group record 4097 was refused or sent on: %d (%v)", len(records), err)
	}
	if records, err := read(strings.Repeat(`{"group":"erase-1","phase":"group","status":"ok"}`+"\n", 100)+`{"evidence":{"unit":"active"},"outcome":"changed","phase":"completed"}`+"\n", Lifecycle); err != nil || len(records) != 101 {
		t.Fatalf("100 settled group records and a completion read %d (%v)", len(records), err)
	}
	if _, err := read(running+`{"group":"erase-1","phase":"group","status":"running","x":1}`+"\n", Lifecycle); err == nil {
		t.Fatal("a malformed running group record past the group bound was not refused")
	}
	settled := `{"group":"erase-1","phase":"group","status":"ok"}` + "\n"
	if records, err := read(running+running+settled+`{"group":"erase-2","phase":"group","status":"failed"}`+"\n", Lifecycle); err != nil || len(records) != 4096+2 {
		t.Fatalf("settled groups after the running bound read %d (%v), want both forwarded", len(records), err)
	}
	if _, err := read(strings.Repeat(settled, 4097), Lifecycle); err == nil {
		t.Fatal("more settled group records than the group bound were read")
	}
	if _, err := read(`{"group":"erase-1","phase":"group","status":"running"}`+"\n", Controller); err == nil {
		t.Fatal("the controller runner read a group record")
	}
	prefix, suffix := `{"evidence":{"a":"`, `"},"outcome":"changed","phase":"completed"}`
	padded := func(length int) string {
		return prefix + strings.Repeat("x", length-len(prefix)-len(suffix)) + suffix
	}
	if records, err := read(padded(MaxLine-1)+"\n", Lifecycle); err != nil || len(records) != 1 {
		t.Fatalf("a record of 64 KiB with its newline was refused: %d (%v)", len(records), err)
	}
	if _, err := read(padded(MaxLine)+"\n", Lifecycle); err == nil {
		t.Fatal("a record of 64 KiB without room for its newline was read")
	}
	if _, err := read(strings.Repeat("x", MaxLine), Controller); err == nil {
		t.Fatal("an unterminated line of 64 KiB was read")
	}
	if _, err := read("{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\r\n", Lifecycle); err == nil {
		t.Fatal("a record ending in a carriage return was read")
	}
}

func TestReadEndsOnTheConsumersShapeRefusal(t *testing.T) {
	out := make(chan Record, 4)
	refused := Read(strings.NewReader("{\"ack\":\"0123456789abcdef\",\"phase\":\"loaded\"}\n{\"phase\":\"native\"}\n{\"ack\":\"13579bdf2468ace0\",\"phase\":\"continue\"}\n"), Controller, func(record Record) error {
		if record.Phase == "native" {
			return errRecord
		}
		return nil
	}, out)
	close(out)
	if refused == nil || len(out) != 1 {
		t.Fatalf("the read ended with %v after %d records, want the shape's refusal after one", refused, len(out))
	}
}

// Each line is what controller_channel.canonical writes for one record:
// json.dumps with sort_keys, compact separators and ensure_ascii.
func TestDecodeAcceptsWhatThePluginsEmit(t *testing.T) {
	accepts(t, Lifecycle,
		`{"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"group":"pull-image","phase":"group","status":"running"}`,
		`{"evidence":{"absent":false,"answers":[{"address":"192.0.2.10","answer":"artifacts.example.test","port":53}],"container":"bootwright-dns","contentRoot":true,"postcondition":true,"request":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","startedAfterFiles":true,"unit":"active"},"outcome":"changed","phase":"completed"}`,
		`{"phase":"refused","reason":"identity-mismatch"}`,
	)
	records := accepts(t, Controller,
		`{"ack":"0123456789abcdef","phase":"loaded"}`,
		`{"ack":"fedcba9876543210","phase":"prepared","preparation":{"addedSources":["native-one"],"afterInventorySHA256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","inventorySHA256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","planDigest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","transitionsSHA256":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}}`,
		`{"phase":"native"}`,
		`{"ack":"13579bdf2468ace0","phase":"continue"}`,
		`{"phase":"refused","reason":"timeout","source":"tool-helm"}`,
		`{"evidence":{"added":[],"after":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","before":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","note":"caf\u00e9 <b>","planDigest":"","postcondition":true,"request":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","tools":[]},"outcome":"unchanged","phase":"completed"}`,
	)
	if len(records) != 6 || records[5].Outcome != "unchanged" || !strings.Contains(string(records[5].Evidence), `"note":"caf\u00e9 <b>"`) {
		t.Fatalf("records = %+v, want the evidence bytes as written", records)
	}
}

// canonicalVectors is shared with the collection's test_canonical_json.py: each
// line is the exact bytes module_utils/canonical_json.py writes for a record.
const canonicalVectors = "../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens/canonical_json_records.json"

// Proves: ARCHITECTURE-17
func TestDecodeAcceptsTheCanonicalVectorsThePythonEncoderWrites(t *testing.T) {
	data, err := os.ReadFile(canonicalVectors)
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct{ Admission, Line string }
	if err := json.Unmarshal(data, &vectors); err != nil || len(vectors) == 0 {
		t.Fatalf("read %s: %v", canonicalVectors, err)
	}
	for _, vector := range vectors {
		admission := map[string]Admission{"lifecycle": Lifecycle, "controller": Controller}[vector.Admission]
		accepts(t, admission, vector.Line)
	}
}

func TestDecodeReadsAGroupsByteProgressForALifecycleRunOnly(t *testing.T) {
	records := accepts(t, Lifecycle,
		`{"group":"zero and read back sda","phase":"group","progress":{"completed":0,"total":4096},"status":"running"}`,
		`{"group":"zero and read back sda","phase":"group","progress":{"completed":4096,"total":4096},"status":"ok"}`,
		`{"group":"zero and read back sda","phase":"group","progress":{"completed":9223372036854775807,"total":9223372036854775807},"status":"running"}`,
		`{"group":"zero and read back sda","phase":"group","status":"running"}`,
	)
	if got := records[0].Progress; got == nil || *got != (Progress{Completed: 0, Total: 4096}) {
		t.Fatalf("progress = %+v, want 0 of 4096", got)
	}
	if got := records[2].Progress; got == nil || got.Total != 1<<63-1 {
		t.Fatalf("progress = %+v, want the largest int64 total", got)
	}
	if records[3].Progress != nil {
		t.Fatalf("a group without progress decoded %+v", records[3].Progress)
	}
	refuses(t, Controller, `{"group":"x","phase":"group","progress":{"completed":0,"total":1},"status":"running"}`)
}

func TestDecodeReadsARunningGroupsClosedDetailForALifecycleRunOnly(t *testing.T) {
	records := accepts(t, Lifecycle,
		`{"detail":"unanswered:refused:3min","group":"erase-1","phase":"group","status":"running"}`,
		`{"detail":"unanswered:host-key:1min","group":"erase-2","phase":"group","progress":{"completed":0,"total":2},"status":"running"}`,
	)
	if records[0].Detail != "unanswered:refused:3min" || records[1].Detail != "unanswered:host-key:1min" || records[1].Progress == nil {
		t.Fatalf("records = %+v", records)
	}
	refuses(t, Controller, `{"detail":"unanswered:refused:3min","group":"erase-1","phase":"group","status":"running"}`)
	refuses(t, Lifecycle,
		`{"detail":"unanswered:refused:3min","group":"erase-1","phase":"group","status":"ok"}`,
		`{"detail":"","group":"erase-1","phase":"group","status":"running"}`,
		`{"detail":"waiting for 3 min","group":"erase-1","phase":"group","status":"running"}`,
		`{"detail":"`+strings.Repeat("a", 161)+`","group":"erase-1","phase":"group","status":"running"}`,
		`{"detail":1,"group":"erase-1","phase":"group","status":"running"}`,
	)
}

func TestDecodeRefusesAMalformedByteProgressLikeAnyMalformedMember(t *testing.T) {
	for _, progress := range []string{
		`null`, `[]`, `1`, `"1"`, `{}`,
		`{"completed":1}`, `{"total":1}`,
		`{"completed":1,"total":2,"extra":0}`,
		`{"completed":2,"total":1}`,
		`{"completed":-1,"total":1}`,
		`{"completed":0,"total":-1}`,
		`{"completed":1.5,"total":2}`,
		`{"completed":1,"total":2.0}`,
		`{"completed":1e1,"total":20}`,
		`{"completed":"1","total":2}`,
		`{"completed":true,"total":2}`,
		`{"completed":null,"total":2}`,
		`{"completed":01,"total":2}`,
		`{"completed":0,"total":9223372036854775808}`,
		`{"completed":0,"total":99999999999999999999}`,
	} {
		refuses(t, Lifecycle, `{"group":"x","phase":"group","progress":`+progress+`,"status":"running"}`)
	}
	refuses(t, Lifecycle,
		`{"group":"x","phase":"loaded","progress":{"completed":0,"total":1}}`,
		`{"phase":"refused","progress":{"completed":0,"total":1},"reason":"identity-mismatch"}`,
		`{"group":"x","phase":"group","progress":{"total":1,"completed":0},"status":"running"}`,
	)
}

func TestDecodeAdmitsALifecycleRefusalDetailOfTheClosedGrammarOnly(t *testing.T) {
	records := accepts(t, Lifecycle,
		`{"detail":"native-refusal:fixture-session-expired","phase":"refused","reason":"remote-refusal"}`,
		`{"detail":"OSError@ceph_package_sources.stream:142","phase":"refused","reason":"adapter-exception"}`,
		`{"detail":"native-refusal:packages@ceph_package_sources.metadata_member:207","phase":"refused","reason":"remote-refusal"}`,
	)
	if records[0].Detail != "native-refusal:fixture-session-expired" || records[1].Reason != "adapter-exception" ||
		records[2].Detail != "native-refusal:packages@ceph_package_sources.metadata_member:207" {
		t.Fatalf("records = %+v", records)
	}
	refuses(t, Lifecycle,
		`{"detail":"","phase":"refused","reason":"remote-refusal"}`,
		`{"detail":"a value with spaces","phase":"refused","reason":"remote-refusal"}`,
		`{"detail":"`+strings.Repeat("a", 161)+`","phase":"refused","reason":"remote-refusal"}`,
		`{"detail":1,"phase":"refused","reason":"remote-refusal"}`,
		`{"detail":"cause","phase":"loaded"}`,
		`{"detail":"cause","phase":"refused","reason":"remote-refusal","source":"tool-helm"}`,
	)
	refuses(t, Controller, `{"detail":"cause","phase":"refused","reason":"timeout"}`)
}

func TestNativeErrorIsExactLifecycleRefusalData(t *testing.T) {
	line := `{"nativeError":{"cause":"package not found","coordinate":"ceph-operator-selection"},"phase":"refused","reason":"native"}`
	records := accepts(t, Lifecycle, line)
	if len(records) != 1 || records[0].NativeError == nil || records[0].NativeError.Coordinate.Render() != "ceph-operator-selection" || records[0].NativeError.Cause.Render() != "package not found" {
		t.Fatalf("%+v", records)
	}
	refuses(t, Controller, line)
	refuses(t, Lifecycle,
		`{"nativeError":{"cause":"failure","coordinate":"selected"},"phase":"loaded"}`,
		`{"evidence":{"ready":true},"nativeError":{"cause":"failure","coordinate":"selected"},"outcome":"changed","phase":"completed"}`,
		`{"nativeError":null,"phase":"refused","reason":"native"}`,
		`{"nativeError":{"cause":"failure"},"phase":"refused","reason":"native"}`,
		`{"nativeError":{"cause":"failure","coordinate":"selected","extra":"x"},"phase":"refused","reason":"native"}`,
		`{"nativeError":{"Cause":"failure","coordinate":"selected"},"phase":"refused","reason":"native"}`,
		`{"nativeError":{"coordinate":"selected","cause":"failure"},"phase":"refused","reason":"native"}`,
		`{"nativeError":{"cause":"failure","coordinate":"selected","coordinate":"other"},"phase":"refused","reason":"native"}`,
	)
}
func TestNativeErrorWithholdsOutOfBoundTextAndKeepsTheRefusal(t *testing.T) {
	record := func(cause, coordinate string) string {
		return `{"nativeError":{"cause":` + cause + `,"coordinate":` + coordinate + `},"phase":"refused","reason":"native"}`
	}
	kept := accepts(t, Lifecycle, record(`"`+strings.Repeat("x", MaxNativeCause)+`"`, `"`+strings.Repeat("y", MaxNativeCoordinate)+`"`), record(`"`+strings.Repeat(`\u00e9`, MaxNativeCause/2)+`"`, `"selected"`), record(`"\ud83d\ude00"`, `"selected"`), record(`"\ufffd"`, `"selected"`))
	for _, got := range kept {
		if got.Reason != "native" || got.NativeError == nil || got.NativeError.Cause.Withheld() || got.NativeError.Coordinate.Withheld() {
			t.Fatalf("an in-bound value was withheld: %+v", got)
		}
	}
	withheld := map[string]string{
		`"` + strings.Repeat("x", MaxNativeCause+1) + `"`:        "<withheld: 1025 bytes>",
		`"` + strings.Repeat(`\u00e9`, MaxNativeCause/2+1) + `"`: "<withheld: 1026 bytes>",
		`"line\nnext"`: "<withheld: 9 bytes>", `"tab\tvalue"`: "<withheld: 9 bytes>", `"\u0000"`: "<withheld: 1 bytes>",
		`"\u001b[31m"`: "<withheld: 5 bytes>", `"\u007f"`: "<withheld: 1 bytes>", `"\u202e"`: "<withheld: 3 bytes>",
		`"\ud800"`: "<withheld: 3 bytes>", `"\udc00"`: "<withheld: 3 bytes>",
	}
	for value, rendered := range withheld {
		got := accepts(t, Lifecycle, record(value, `"selected"`))[0]
		if got.Reason != "native" || got.NativeError.Cause.Render() != rendered || got.NativeError.Coordinate.Render() != "selected" {
			t.Fatalf("cause %s = %+v, want %s", value, got.NativeError, rendered)
		}
		got = accepts(t, Lifecycle, record(`"cause"`, value))[0]
		if got.NativeError.Cause.Render() != "cause" || !got.NativeError.Coordinate.Withheld() {
			t.Fatalf("coordinate %s = %+v", value, got.NativeError)
		}
	}
	for _, value := range []string{`""`, `"   "`, `null`, `12`, `true`, `{}`, `["x"]`} {
		refuses(t, Lifecycle, record(value, `"selected"`), record(`"cause"`, value))
	}
	accepts(t, Lifecycle, record(`"literal \\ud800"`, `"selected"`))
}

func TestWarningsAreBoundedRegisteredLifecycleCompletionData(t *testing.T) {
	completion := func(warnings string) string {
		return `{"evidence":{"ready":true},"outcome":"changed","phase":"completed","warnings":` + warnings + `}`
	}
	shadow := `{"code":"providers.network-shadowed","message":"route 10.0.0.0/8 via 192.0.2.1 dev eth0 covers 10.20.0.0/24"}`
	records := accepts(t, Lifecycle,
		completion(`[`+shadow+`]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider","name":"lab-host.example"}}]`),
		completion(`[`+strings.TrimSuffix(strings.Repeat(shadow+",", MaxWarnings), ",")+`]`),
		completion(`[{"code":"providers.network-shadowed","message":"`+strings.Repeat("x", MaxWarningMessage)+`"}]`),
	)
	if len(records) != 4 || len(records[0].Warnings) != 1 || records[0].Warnings[0].Code != "providers.network-shadowed" ||
		records[0].Warnings[0].Message != "route 10.0.0.0/8 via 192.0.2.1 dev eth0 covers 10.20.0.0/24" || records[0].Warnings[0].Object != nil ||
		records[1].Warnings[0].Object == nil || *records[1].Warnings[0].Object != (WarningObject{Kind: "InfraProvider", Name: "lab-host.example"}) ||
		len(records[2].Warnings) != MaxWarnings {
		t.Fatalf("records = %+v", records)
	}
	refuses(t, Controller, completion(`[`+shadow+`]`))
	refuses(t, Lifecycle,
		`{"ack":"0123456789abcdef","phase":"loaded","warnings":[`+shadow+`]}`,
		`{"phase":"refused","reason":"remote-refusal","warnings":[`+shadow+`]}`,
		completion(`[]`),
		completion(`null`),
		completion(shadow),
		completion(`[null]`),
		completion(`["providers.network-shadowed"]`),
		completion(`[`+strings.TrimSuffix(strings.Repeat(shadow+",", MaxWarnings+1), ",")+`]`),
		completion(`[{"code":"substrate.unregistered","message":"m"}]`),
		completion(`[{"code":"SUBSTRATE.SHADOWED-ROUTE","message":"m"}]`),
		completion(`[{"code":"providers.network-shadowed"}]`),
		completion(`[{"message":"m"}]`),
		completion(`[{"code":"providers.network-shadowed","message":""}]`),
		completion(`[{"code":"providers.network-shadowed","message":"   "}]`),
		completion(`[{"code":"providers.network-shadowed","message":1}]`),
		completion(`[{"code":"providers.network-shadowed","message":"`+strings.Repeat("x", MaxWarningMessage+1)+`"}]`),
		completion(`[{"code":"providers.network-shadowed","message":"line\nnext"}]`),
		completion(`[{"code":"providers.network-shadowed","message":"\u001b[31m"}]`),
		completion(`[{"code":"providers.network-shadowed","message":"café"}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","remedy":"r"}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":null}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider"}}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"infraProvider","name":"lab"}}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider","name":"Lab"}}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider","name":"-lab"}}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider","name":"`+strings.Repeat("a", 254)+`"}}]`),
		completion(`[{"code":"providers.network-shadowed","message":"m","object":{"kind":"InfraProvider","name":"lab","uid":"x"}}]`),
		completion(`[{"message":"m","code":"providers.network-shadowed"}]`),
	)
	if got := WarningCodes(); !slices.Equal(got, []string{"ceph.unhealthy", "ceph.unready", "providers.network-shadowed"}) {
		t.Fatalf("registered warning codes = %v", got)
	}
}

const pythonDispatch = "../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/adapter_protocol.py"

// The collection's dispatch clips warnings to exactly what this decoder
// admits, so a valid warning is never refused here and an invalid one is
// dropped there first.
func TestThePythonDispatchBoundsWarningsAsTheDecoderDoes(t *testing.T) {
	data, err := os.ReadFile(pythonDispatch)
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	constant := func(name string) string {
		match := regexp.MustCompile(`(?m)^` + name + ` = (.+)$`).FindStringSubmatch(source)
		if match == nil {
			t.Fatalf("%s declares no %s", pythonDispatch, name)
		}
		return match[1]
	}
	for name, want := range map[string]int{"MAX_WARNINGS": MaxWarnings, "MAX_WARNING_MESSAGE": MaxWarningMessage,
		"MAX_WARNING_KIND": maxWarningKind, "MAX_WARNING_NAME": maxWarningName, "MAX_LINE": MaxLine} {
		if got := constant(name); got != strconv.Itoa(want) {
			t.Errorf("%s = %s in the dispatch, %d in the decoder", name, got, want)
		}
	}
	var codes []string
	for _, quoted := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(constant("WARNING_CODES"), -1) {
		codes = append(codes, quoted[1])
	}
	if !slices.Equal(codes, warningCodes) {
		t.Errorf("WARNING_CODES = %q in the dispatch, %q in the decoder", codes, warningCodes)
	}
	if got := constant("NAME"); got != `frozenset("abcdefghijklmnopqrstuvwxyz0123456789-.")` {
		t.Errorf("the dispatch's object name alphabet is %s", got)
	}
}

func TestAnAcknowledgedPhaseWithoutAnAckIsRefused(t *testing.T) {
	for _, phase := range []string{"loaded", "prepared", "continue"} {
		t.Run(phase, func(t *testing.T) {
			body := `"phase":"` + phase + `"`
			if phase == "prepared" {
				body += `,"preparation":{"owner":"synthetic"}`
			}
			refuses(t, Controller, "{"+body+"}")
			for _, bad := range []string{`null`, `12`, `""`, `"0123456789ABCDEf"`, `"0123456789abcdeg"`,
				`"0123456789abcde"`, `"0123456789abcdef0"`, `"0123456789abcde\u0066"`} {
				refuses(t, Controller, `{"ack":`+bad+","+body+"}")
			}
			result := accepts(t, Controller, `{"ack":"0123456789abcdef",`+body+"}")[0]
			if result.Ack != "0123456789abcdef" {
				t.Fatalf("the decoded %s token is %q", phase, result.Ack)
			}
		})
	}
	refuses(t, Lifecycle,
		`{"ack":"0123456789abcdef","group":"boot","phase":"group","status":"running"}`,
		`{"ack":"0123456789abcdef","evidence":{"postcondition":true},"outcome":"unchanged","phase":"completed"}`,
	)
	refuses(t, Controller, `{"ack":"0123456789abcdef","phase":"native"}`)
}
