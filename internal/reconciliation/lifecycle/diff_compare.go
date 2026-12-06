package lifecycle

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

type objectChange struct {
	identity string
	change   reconciliation.Change
	fields   []string
}

func objectChanges(delta desiredstate.FieldDelta) []objectChange {
	changes := make([]objectChange, 0, len(delta.Objects))
	for _, object := range delta.Objects {
		change := objectChange{identity: object.Identity(), change: reconciliation.Changed}
		switch object.Action {
		case desiredstate.DeltaAdd:
			change.change = reconciliation.Added
		case desiredstate.DeltaRemove:
			change.change = reconciliation.Removed
		}
		for _, field := range object.Fields {
			change.fields = append(change.fields, field.String())
		}
		changes = append(changes, change)
	}
	return changes
}

type objectIdentity struct {
	kind api.Kind
	name string
}

func catalogIdentities(catalogs ...api.Catalog) []objectIdentity {
	var identities []objectIdentity
	for _, catalog := range catalogs {
		for _, object := range catalog.Objects() {
			identity := objectIdentity{kind: object.Kind(), name: object.Name()}
			if !slices.Contains(identities, identity) {
				identities = append(identities, identity)
			}
		}
	}
	slices.SortFunc(identities, compareIdentities)
	return identities
}

func compareIdentities(first, second objectIdentity) int {
	return cmp.Or(cmp.Compare(api.KindIndex(first.kind), api.KindIndex(second.kind)),
		strings.Compare(string(first.kind), string(second.kind)), strings.Compare(first.name, second.name))
}

func fieldNames(values ...api.Value) []string {
	var names []string
	for _, value := range values {
		for _, field := range value.Fields() {
			if !slices.Contains(names, field.Name) {
				names = append(names, field.Name)
			}
		}
	}
	return names
}

func itemsByKey(value api.Value, key string) map[string]api.Value {
	items := map[string]api.Value{}
	for _, item := range value.Items() {
		items[item.Get(key).Text()] = item
	}
	return items
}

const (
	maxNamedObjects = 5
	maxNamedFields  = 3
)

func describeChanges(changes []objectChange, overflow bool) string {
	var ordered []objectChange
	for _, kind := range []reconciliation.Change{reconciliation.Added, reconciliation.Changed, reconciliation.Removed} {
		for _, change := range changes {
			if change.change == kind {
				ordered = append(ordered, change)
			}
		}
	}
	named := ordered[:min(len(ordered), maxNamedObjects)]
	var groups []string
	for _, verb := range []struct {
		change reconciliation.Change
		word   string
	}{{reconciliation.Added, "adds"}, {reconciliation.Changed, "changes"}, {reconciliation.Removed, "removes"}} {
		var objects []string
		for _, change := range named {
			if change.change == verb.change {
				objects = append(objects, namedObject(change))
			}
		}
		if len(objects) != 0 {
			groups = append(groups, verb.word+" "+strings.Join(objects, ", "))
		}
	}
	described := "it " + joinLast(groups)
	if rest := len(ordered) - len(named); rest != 0 {
		described += ", and " + moreOf(rest, "more object", "more objects")
	}
	if overflow {
		described += ", and more than the comparison names"
	}
	return described
}

func namedObject(change objectChange) string {
	if change.change != reconciliation.Changed || len(change.fields) == 0 {
		return change.identity
	}
	fields := change.fields
	if len(fields) > maxNamedFields {
		fields = append(slices.Clone(fields[:maxNamedFields-1]), moreOf(len(change.fields)-maxNamedFields+1, "more field", "more fields"))
	}
	return change.identity + " (" + joinLast(fields) + ")"
}

func joinLast(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func moreOf(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return strconv.Itoa(count) + " " + many
}
