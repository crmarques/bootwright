package contexts

import (
	"context"
	"errors"
	"strconv"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
)

type priorSelection struct {
	Transaction
	sources desiredstate.Sources
	err     error
}

func (p priorSelection) SelectedInputs(context.Context, string) (desiredstate.Sources, error) {
	return p.sources, p.err
}

type selectionCompiler struct {
	state *compilation.State
	err   error
}

func (s selectionCompiler) Compile(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	return s.state, nil, s.err
}

func TestSelectionSummaryCountsOnlyExistingDescriptionReplacements(t *testing.T) {
	network := func(name string, description api.Value) api.Object {
		return api.NewObject(api.Network, name, api.Value{}, api.MapValue(api.FieldValue{Name: "description", Value: description}))
	}
	old := api.StringValue("old")
	newValue := api.StringValue("new")
	before := api.NewCatalog([]api.Object{
		network("changed", old), network("same", old), network("removed", old),
		network("cleared", old), network("added-description", api.Value{}),
	})
	after := api.NewCatalog([]api.Object{
		network("changed", newValue), network("same", old), network("new-object", newValue),
		network("cleared", api.Value{}), network("added-description", newValue),
	})
	compiled := compilation.NewState(before, before, nil)
	sources := desiredstate.Sources{Roots: []string{"/synthetic"}}
	const revision = "rev-00000000000000000000000000000001"
	unavailable := errors.New("previous input unavailable")
	for _, tc := range []struct {
		name     string
		revision string
		prior    priorSelection
		compiler selectionCompiler
		want     SelectionSummary
	}{
		{name: "replacement", revision: revision, prior: priorSelection{sources: sources},
			compiler: selectionCompiler{state: compiled}, want: SelectionSummary{Compared: true, NetworkDescriptionsReplaced: 1}},
		{name: "initial"},
		{name: "unreadable", revision: revision, prior: priorSelection{err: unavailable}},
		{name: "uncompilable", revision: revision, prior: priorSelection{sources: sources}, compiler: selectionCompiler{err: unavailable}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := Service{compiler: tc.compiler}
			if got := service.summarizeSelection(t.Context(), tc.prior, Record{Name: "example", Revision: tc.revision}, after); got != tc.want {
				t.Fatalf("summary %+v, want %+v", got, tc.want)
			}
		})
	}
}

// WP7.2: the selection summary reads the field delta, so a description beside
// another changed field still counts, and a comparison past the delta's limit
// is no comparison.
func TestTheSelectionSummaryUsesTheFieldDelta(t *testing.T) {
	network := func(name, description string, mtu string) api.Object {
		return api.NewObject(api.Network, name, api.Value{}, api.MapValue(api.FieldValue{Name: "description", Value: api.StringValue(description)}, api.FieldValue{Name: "mtu", Value: api.IntegerValue(mtu)}))
	}
	before := api.NewCatalog([]api.Object{network("a", "old", "1500"), network("b", "same", "1500")})
	after := api.NewCatalog([]api.Object{network("a", "new", "9000"), network("b", "same", "9000")})
	if got := summarizeNetworkDescriptions(before, after); got != (SelectionSummary{Compared: true, NetworkDescriptionsReplaced: 1}) {
		t.Fatalf("summary %+v", got)
	}
	var many, changed []api.Object
	for index := range desiredstate.DeltaLimit + 1 {
		name := "n" + strconv.Itoa(index)
		many, changed = append(many, network(name, "old", "1500")), append(changed, network(name, "new", "1500"))
	}
	got := summarizeNetworkDescriptions(api.NewCatalog(many), api.NewCatalog(changed))
	if got.Compared || !got.Compared && got.NetworkDescriptionsReplaced != 0 {
		t.Fatalf("an overflowing comparison reports %+v, which a selection receipt refuses as unverifiable", got)
	}
}
