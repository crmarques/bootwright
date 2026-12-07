//go:build linux && amd64

package contextfs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

// worstCaseState is the controller record with exactly one counted part at its
// bound and every field of that part at its longest.
func worstCaseState(t *testing.T, part recordPart) (prerequisites.HostState, []controllerBundleReservation) {
	t.Helper()
	value, areas := syntheticControllerState(t), []controllerBundleReservation{}
	digest, _ := value.Host.PrivateDigest()
	switch part {
	case partReservations:
		for index := range maxControllerReservations {
			keys := make([]string, infrastructureservices.MaxPublishedReservationKeys)
			for key := range keys {
				prefix := fmt.Sprintf("path:/bytes/%03d/%03d/", index, key)
				keys[key] = prefix + strings.Repeat("a", 256-len(prefix))
			}
			value.Reservations = append(value.Reservations, infrastructureservices.HostReservation{
				Context: fmt.Sprintf("context-%03d", index/64), Kind: "substrate-machine", Service: fmt.Sprintf("machine-%03d", index), Keys: keys})
		}
	case partBindings:
		for index := range maxContexts {
			value.Bindings = append(value.Bindings, prerequisites.ControllerBinding{Context: fmt.Sprintf("%063d", index), Machine: strings.Repeat("m", 63), HostDigest: digest, Tools: strings.Repeat("t", 64)})
		}
	case partToolSources:
		for index := range maxControllerToolSources {
			id := fmt.Sprintf("%04d", index)
			value.ToolSources = append(value.ToolSources, prerequisites.DependencySource{
				ID: id + strings.Repeat("i", 256-len(id)), URL: "https://example.test/" + strings.Repeat("u", maxPath-len("https://example.test/")), SHA256: strings.Repeat("f", 64), Bytes: 4 << 30})
		}
	case partToolAreas:
		for index := range maxControllerBundles {
			areas = append(areas, controllerBundleReservation{ID: fmt.Sprintf("%064d", index), Mode: "sealed", DirectoryDevice: ^uint64(0), DirectoryInode: ^uint64(0), DirectoryBirth: "b1761490000.000000005"})
		}
	}
	return value, areas
}

// Each counted bound at its worst case either fits the 4 MiB record or refuses
// controller.conflict naming its part and the exit that part has, so the spec's
// statement of which bounds an operator can reach is held by the code.
func TestEachCountedBoundAtItsWorstCaseFitsOrRefusesWithItsPartsExit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		part     recordPart
		reaches  bool
		remedy   string
		contains string
	}{
		{part: partReservations, reaches: true, remedy: reservationsRemedy, contains: "host reservations held mostly by context-000 (64)"},
		{part: partToolSources, reaches: true, remedy: toolSourcesRemedy, contains: "tool sources that no command of this build frees"},
		{part: partBindings},
		{part: partToolAreas},
	} {
		t.Run(string(test.part), func(t *testing.T) {
			t.Parallel()
			value, areas := worstCaseState(t, test.part)
			data, err := encodeControllerRecord(value, areas, test.part)
			if !test.reaches {
				if err != nil || len(data) >= maxControllerState {
					t.Fatalf("%s at its bound is %d bytes (%v), which the record bound must leave room for", test.part, len(data), err)
				}
				return
			}
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Code != "controller.conflict" || reported[0].Remediation != test.remedy || !strings.Contains(reported[0].Message, test.contains) ||
				!strings.Contains(reported[0].Message, "past its 4194304-byte bound") {
				t.Fatalf("%s at its bound reported %#v (%v)", test.part, reported, err)
			}
		})
	}
}

// A part that cannot reach the byte bound alone can still be the publication
// that crosses it, so each part names its own exit.
func TestAPartThatCrossesTheByteBoundNamesItsOwnExit(t *testing.T) {
	t.Parallel()
	value, _ := worstCaseState(t, partReservations)
	for _, test := range []struct {
		part   recordPart
		remedy string
	}{{partBindings, reservationsRemedy}, {partToolAreas, clientBoundRemedy}, {partToolSources, toolSourcesRemedy}, {partReservations, reservationsRemedy}} {
		_, err := encodeControllerRecord(value, nil, test.part)
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "controller.conflict" || reported[0].Remediation != test.remedy || !strings.Contains(reported[0].Message, string(test.part)) {
			t.Fatalf("%s reported %#v", test.part, reported)
		}
	}
}
