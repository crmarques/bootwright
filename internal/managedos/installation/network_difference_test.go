package installation

import (
	"encoding/json"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const lanInterface = "enp1s0"

func lanDifference(attribute NetworkAttribute, observed, declared string) NetworkDifference {
	return NetworkDifference{Attribute: attribute, Declared: NewNetworkValue(declared), Object: NetworkObject("interface/" + lanInterface), Observed: NewNetworkValue(observed)}
}

func settledEvidence(t *testing.T, request Request, change func(*Evidence)) []byte {
	t.Helper()
	marker, _ := MarkerFor(request, fixtureDigest)
	var evidence Evidence
	if err := json.Unmarshal(completeEvidence(request, fixtureDigest, string(marker)), &evidence); err != nil {
		t.Fatal(err)
	}
	evidence.NetworkReading = NetworkCompared
	if change != nil {
		change(&evidence)
	}
	return encode(t, evidence)
}

func withDifferences(t *testing.T, request Request, records any) []byte {
	t.Helper()
	var document map[string]any
	if err := json.Unmarshal(settledEvidence(t, request, nil), &document); err != nil {
		t.Fatal(err)
	}
	document["networkDifferences"] = records
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func record(fields map[string]any) map[string]any {
	base := map[string]any{"attribute": "mtu", "declared": "9000", "object": "interface/" + lanInterface, "observed": "1500"}
	for key, value := range fields {
		base[key] = value
	}
	return base
}

func TestNetworkDifferenceDecodeIsStrict(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	many := make([]any, 17)
	for index := range many {
		many[index] = record(nil)
	}
	for name, records := range map[string]any{
		"an unknown attribute":           []any{record(map[string]any{"attribute": "bond.speed"})},
		"no attribute":                   []any{record(map[string]any{"attribute": ""})},
		"a malformed object":             []any{record(map[string]any{"object": "interface/bad name"})},
		"an unknown object family":       []any{record(map[string]any{"object": "firewall"})},
		"an option on a plain attribute": []any{record(map[string]any{"object": "interface/" + lanInterface + "/option/miimon"})},
		"a route on an interface":        []any{record(map[string]any{"attribute": "route"})},
		"an extra member":                []any{record(map[string]any{"extra": "x"})},
		"a number value":                 []any{record(map[string]any{"observed": 1500})},
		"a sentence":                     []any{"interface enp1s0 mtu is 1500, declared 9000"},
		"seventeen records":              many,
		"a bare string":                  "interface enp1s0 mtu is 1500",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeEvidence(withDifferences(t, request, records), fixtureDigest); err == nil {
				t.Fatal("the evidence decoded")
			}
		})
	}
	decoded, err := decodeEvidence(withDifferences(t, request, many[:16]), fixtureDigest)
	if err != nil || len(decoded.NetworkDifferences) != 16 {
		t.Fatalf("sixteen records = %d, %v", len(decoded.NetworkDifferences), diagnostics.Of(err))
	}
}

func TestNetworkDifferenceHostileValuesAreWithheldAndTheAttributeKept(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	for name, hostile := range map[string]string{
		"thirty-two kibibytes": strings.Repeat("x", 32<<10),
		"a terminal escape":    "\x1b[31mred\x1b[0m",
		"a newline":            "1500\n9000",
		"a nul":                "15\x00",
		"non-ascii":            "mtu é",
		"one byte over":        strings.Repeat("y", 201),
	} {
		t.Run(name, func(t *testing.T) {
			decoded, err := decodeEvidence(withDifferences(t, request, []any{record(map[string]any{"observed": hostile})}), fixtureDigest)
			if err != nil {
				t.Fatalf("hostile text refused the evidence: %v", diagnostics.Of(err))
			}
			difference := decoded.NetworkDifferences[0]
			if !difference.Observed.Withheld() || difference.Attribute != "mtu" || difference.Declared.Render() != "9000" {
				t.Fatalf("record = %+v", difference)
			}
			if got := difference.statement(); strings.ContainsAny(got, "\x1b\n\x00") || !strings.Contains(got, "<withheld: ") {
				t.Fatalf("statement = %q", got)
			}
		})
	}
	if _, err := decodeEvidence(withDifferences(t, request, []any{record(map[string]any{"observed": strings.Repeat("x", 1<<20)})}), fixtureDigest); err == nil {
		t.Fatal("evidence beyond its total bound decoded")
	}
	kept := strings.Repeat("k", 200)
	decoded, err := decodeEvidence(withDifferences(t, request, []any{record(map[string]any{"observed": kept})}), fixtureDigest)
	if err != nil || decoded.NetworkDifferences[0].Observed.Render() != kept {
		t.Fatalf("a value at the bound = %+v, %v", decoded.NetworkDifferences, diagnostics.Of(err))
	}
}

func TestAnEmptyDifferenceSetStillCompletes(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	if err := ValidatePresence(settledEvidence(t, request, nil), request, fixtureDigest, string(marker)); err != nil {
		t.Fatalf("an empty set refused: %v", diagnostics.Of(err))
	}
}

func TestAnyDifferenceRefusesCompletion(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	data := settledEvidence(t, request, func(e *Evidence) { e.NetworkDifferences = []NetworkDifference{lanDifference("mtu", "1500", "9000")} })
	err := ValidatePresence(data, request, fixtureDigest, string(marker))
	expectRefusal(t, err, "install.postcondition-unmet")
}

func TestUnreadableRunningNetworkReadsUnknown(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	unreadable := func(e *Evidence) {
		e.Network, e.NetworkReading, e.Postcondition = false, NetworkUnreadable, false
	}
	if effect, _ := installationEffect(reconciliation.Apply, settledEvidence(t, request, unreadable), request, fixtureDigest, string(marker)); effect != reconciliation.EffectUnknown {
		t.Fatalf("an unreadable running network reads as %s, want unknown", effect)
	}
	unmatched := func(e *Evidence) {
		e.Network, e.Postcondition = false, false
		e.NetworkDifferences = []NetworkDifference{lanDifference("mtu", "1500", "9000")}
	}
	if effect, _ := installationEffect(reconciliation.Apply, settledEvidence(t, request, unmatched), request, fixtureDigest, string(marker)); effect != reconciliation.EffectPartial {
		t.Fatalf("a drifted network reads as %s, want partial", effect)
	}
	contradiction := func(e *Evidence) {
		unreadable(e)
		e.NetworkDifferences = []NetworkDifference{lanDifference("mtu", "1500", "9000")}
	}
	if _, err := decodeEvidence(settledEvidence(t, request, contradiction), fixtureDigest); err == nil {
		t.Fatal("an unreadable listing that also names differences decoded")
	}
}

func bondCatalog(extra ...api.Object) api.Catalog {
	bond := declaredInterface("bond0", "bond", field("mtu", api.IntegerValue("9000")),
		field("link-aggregation", api.MapValue(text("mode", "active-backup"), field("port", api.StringList("enp1s0")))))
	return labCatalog(append([]api.Object{networkWith(declaredInterface("enp1s0", "ethernet"), bond)}, extra...)...)
}

func projectDrift(t *testing.T, applied, declared api.Catalog, machine string, differences []NetworkDifference) []string {
	t.Helper()
	request := pinnedRequest(t, declared)
	digest := strings.Repeat("1", 64)
	marker, _ := MarkerFor(request, digest)
	var evidence Evidence
	if err := json.Unmarshal(completeEvidence(request, digest, string(marker)), &evidence); err != nil {
		t.Fatal(err)
	}
	evidence.Network, evidence.Postcondition, evidence.NetworkReading, evidence.NetworkDifferences = false, false, NetworkCompared, differences
	projections, err := New(nil).Project(applied, releaseBlock(t, request, machine, digest), encode(t, evidence), nil)
	if err != nil {
		t.Fatalf("project = %v", diagnostics.Of(err))
	}
	var rendered []string
	for _, projection := range projections {
		if projection.Kind == api.MachineInstallProfile {
			continue
		}
		holder := "none"
		if projection.Holder != nil {
			holder = string(projection.Holder.Kind) + "/" + projection.Holder.Name + " " + projection.Holder.Field
		}
		fields := "no field"
		if !projection.Observed.Equal(api.MapValue()) {
			fields = "fields"
		}
		rendered = append(rendered, string(projection.Kind)+"/"+projection.Name+" held by "+holder+" observing "+fields)
		rendered = append(rendered, projection.Notes...)
	}
	return rendered
}

func bondMTUDrift() NetworkDifference {
	return NetworkDifference{Attribute: "mtu", Declared: NewNetworkValue("9000"), Object: "interface/bond0", Observed: NewNetworkValue("1500")}
}

func TestDriftedBondMTUProjectsAGoWrittenDifference(t *testing.T) {
	got := projectDrift(t, bondCatalog(), bondCatalog(), "rhel-01", []NetworkDifference{bondMTUDrift()})
	matchesTextGolden(t, "projection-drifted-bond-mtu", []byte(strings.Join(got, "\n")+"\n"))
	want := "rhel-01: interface bond0 mtu is 1500, declared 9000"
	if len(got) != 2 || got[1] != want {
		t.Fatalf("projection = %q, want a note %q", got, want)
	}
}

func TestADriftedInlineNetworkProjectsOnItsMachine(t *testing.T) {
	inline := api.NewObject(api.Machine, "rhel-01", api.Value{}, guest().Spec().With("network", guest().Spec().Get("network").Without("configRef").With("inline", networkConfig().Spec())))
	got := projectDrift(t, labCatalog(inline), labCatalog(inline), "rhel-01", []NetworkDifference{lanDifference("ipv4.addresses", "[198.51.100.12/24]", "[198.51.100.11/24]")})
	if len(got) != 2 || !strings.HasPrefix(got[0], "Machine/rhel-01 held by none") || got[1] != "rhel-01: interface enp1s0 ipv4 addresses is [198.51.100.12/24], declared [198.51.100.11/24]" {
		t.Fatalf("projection = %q", got)
	}
}

func TestTwoMachinesSharingOneNetworkConfigNameTheirOwnDifferences(t *testing.T) {
	second := api.NewObject(api.Machine, "rhel-02", api.Value{}, guest().Spec())
	applied := labCatalog(second)
	first := projectDrift(t, applied, labCatalog(), "rhel-01", []NetworkDifference{lanDifference("mtu", "1500", "9000")})
	other := projectDrift(t, applied, labCatalog(), "rhel-02", []NetworkDifference{lanDifference("state", "down", "up")})
	if first[1] != "rhel-01: interface enp1s0 mtu is 1500, declared 9000" || other[1] != "rhel-02: interface enp1s0 state is down, declared up" ||
		!strings.Contains(first[0], "NetworkConfig/lab-guests held by Machine/rhel-01") || !strings.Contains(other[0], "held by Machine/rhel-02") {
		t.Fatalf("projections = %q and %q", first, other)
	}
}

func TestEveryDifferenceAttributeHasAGoTemplateAndNoDriftProjectsNothing(t *testing.T) {
	for _, attribute := range NetworkAttribute("").Values() {
		difference := NetworkDifference{Attribute: NetworkAttribute(attribute), Declared: NewNetworkValue("d"), Object: "interface/enp1s0", Observed: NewNetworkValue("o")}
		switch {
		case attribute == "route":
			difference.Object = "routes"
		case strings.HasPrefix(attribute, "dns."):
			difference.Object = "dns"
		}
		if statement := difference.statement(); !strings.Contains(statement, "o") || !strings.Contains(statement, "d") || strings.Contains(statement, "\n") {
			t.Errorf("%s: statement %q", attribute, statement)
		}
	}
	if got := projectDrift(t, bondCatalog(), bondCatalog(), "rhel-01", nil); len(got) != 0 {
		t.Fatalf("no drift projected %q", got)
	}
}

func TestADifferenceOnAnUndeclaredObjectIsRefusedAndTheNotesStayWithinTheirBounds(t *testing.T) {
	applied := bondCatalog()
	request := pinnedRequest(t, applied)
	digest := strings.Repeat("1", 64)
	marker, _ := MarkerFor(request, digest)
	var evidence Evidence
	if err := json.Unmarshal(completeEvidence(request, digest, string(marker)), &evidence); err != nil {
		t.Fatal(err)
	}
	evidence.NetworkDifferences = []NetworkDifference{{Attribute: "mtu", Declared: NewNetworkValue("9000"), Object: "interface/invented0", Observed: NewNetworkValue("1500")}}
	if _, err := New(nil).Project(applied, releaseBlock(t, request, "rhel-01", digest), encode(t, evidence), nil); err == nil {
		t.Fatal("a difference on an object the request does not declare was projected")
	}
	long := strings.Repeat("v", 200)
	many := make([]NetworkDifference, 16)
	for index := range many {
		many[index] = lanDifference("dns", long, long)
		many[index].Attribute = "ipv4.addresses"
	}
	notes := differenceNotes("rhel-01", many)
	if len(notes) != 8 || !strings.HasSuffix(notes[7], "9 more network differences") {
		t.Fatalf("notes = %q", notes)
	}
	for _, note := range notes {
		if len(note) > maxDifferenceNote || strings.ContainsFunc(note, func(r rune) bool { return r < ' ' }) {
			t.Fatalf("note %q is out of bounds", note)
		}
	}
}

func TestACompletionRequiresTheRunningNetworkToHaveBeenCompared(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	for _, reading := range []NetworkReading{"", NetworkUnreadable} {
		data := settledEvidence(t, request, func(e *Evidence) { e.NetworkReading = reading })
		expectRefusal(t, ValidatePresence(data, request, fixtureDigest, string(marker)), "install.postcondition-unmet")
	}
}

func TestAnUnreadableNetworkIsNeverAPartialInstallation(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	data := settledEvidence(t, request, func(e *Evidence) { e.Network, e.Postcondition, e.NetworkReading = false, false, NetworkUnreadable })
	expectRefusal(t, ValidatePartial(data, fixtureDigest, string(marker)), "install.postcondition-unmet")
}

func TestAWithheldMarkerIsUnprovedNotForeign(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	marker, _ := MarkerFor(request, fixtureDigest)
	data := settledEvidence(t, request, func(e *Evidence) {
		e.Network, e.Postcondition, e.Marker = false, false, NewGuestText(strings.Repeat("m", 5000))
	})
	expectRefusal(t, ValidatePartial(data, fixtureDigest, string(marker)), "install.postcondition-unmet")
}

func TestAnUndeclaredNetworkObjectIsRefusedForEveryVerb(t *testing.T) {
	request := pinnedRequest(t, labCatalog())
	ghost := NetworkDifference{Attribute: "mtu", Declared: NewNetworkValue("9000"), Object: NetworkObject("interface/ghost0"), Observed: NewNetworkValue("1500")}
	data := settledEvidence(t, request, func(e *Evidence) {
		e.Network, e.Postcondition, e.NetworkDifferences = false, false, []NetworkDifference{ghost}
	})
	block := releaseBlock(t, request, "rhel-01", fixtureDigest)
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		if err := New(nil).ValidateEvidence(block, verb, data); err == nil {
			t.Fatalf("%s accepted evidence naming an interface the request does not declare", verb)
		}
	}
	declared := settledEvidence(t, request, func(e *Evidence) {
		e.Network, e.Postcondition, e.NetworkDifferences = false, false, []NetworkDifference{lanDifference("mtu", "1500", "9000")}
	})
	if err := New(nil).ValidateEvidence(block, reconciliation.Apply, declared); err != nil {
		t.Fatalf("a declared interface refused: %v", diagnostics.Of(err))
	}
}
