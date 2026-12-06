package desiredstate

import (
	"slices"
	"strconv"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func deltaNetwork(name, description string, labels ...string) api.Object {
	spec := api.MapValue()
	if description != "" {
		spec = spec.With("description", api.StringValue(description))
	}
	fields := make([]api.FieldValue, 0, len(labels))
	for _, label := range labels {
		fields = append(fields, api.FieldValue{Name: label, Value: api.StringValue("x")})
	}
	return api.NewObject(api.Network, name, api.MapValue(fields...), spec)
}

func deltaCatalog(t *testing.T, objects ...api.Object) api.Catalog {
	t.Helper()
	return api.NewCatalog(objects)
}

func deltaPaths(delta FieldDelta) []string {
	var paths []string
	for _, object := range delta.Objects {
		if len(object.Fields) == 0 {
			paths = append(paths, string(object.Action)+" "+object.Identity())
		}
		for _, field := range object.Fields {
			paths = append(paths, string(field.Action)+" "+object.Identity()+" "+field.String())
		}
	}
	return paths
}

// A catalog compared with itself, or with a copy whose keyed lists are
// reordered, has an empty delta.
func TestFieldDeltaOfACatalogWithItselfIsEmpty(t *testing.T) {
	text := &api.Shape{Type: api.String}
	shape := &api.Shape{Type: api.Sequence, NameKey: "name", Element: &api.Shape{Type: api.Mapping, Fields: []api.Field{{Name: "name", Shape: text}, {Name: "size", Shape: text}}}}
	item := func(name, size string) api.Value {
		return api.MapValue().With("name", api.StringValue(name)).With("size", api.StringValue(size))
	}
	before := api.ListValue(item("a", "1"), item("b", "2"))
	if !Canonical(before, shape).Equal(Canonical(api.ListValue(item("b", "2"), item("a", "1")), shape)) {
		t.Fatal("a reordered keyed list is not canonically equal")
	}
	catalog := deltaCatalog(t, deltaNetwork("a", "one", "x"), deltaNetwork("b", "two"))
	if delta := Delta(catalog, catalog); !delta.Empty() || delta.Limit != DeltaLimit {
		t.Fatalf("a catalog differs from itself by %+v", delta)
	}
}

// Each object and field is named by its identity, its canonical path and its
// action; a list member is named by its key.
func TestFieldDeltaNamesObjectsFieldsAndKeyedMembers(t *testing.T) {
	before := deltaCatalog(t, deltaNetwork("gone", ""), deltaNetwork("kept", "old"), deltaNetwork("labelled", "same", "a"))
	after := deltaCatalog(t, deltaNetwork("added", ""), deltaNetwork("kept", "new"), deltaNetwork("labelled", "same", "b"))
	want := []string{"add Network/added", "remove Network/gone", "replace Network/kept spec.description", "opaque Network/labelled metadata.labels"}
	if got := deltaPaths(Delta(before, after)); !slices.Equal(got, want) {
		t.Fatalf("the delta is %v, want %v", got, want)
	}
	walk := deltaWalk{delta: FieldDelta{Limit: DeltaLimit}, object: &ObjectDelta{}}
	text := &api.Shape{Type: api.String}
	shape := &api.Shape{Type: api.Sequence, NameKey: "name", Element: &api.Shape{Type: api.Mapping, Fields: []api.Field{{Name: "name", Shape: text}, {Name: "size", Shape: text}}}}
	item := func(name, size string) api.Value {
		return api.MapValue().With("name", api.StringValue(name)).With("size", api.StringValue(size))
	}
	walk.fields([]string{"disks"}, NamedListMember{}, api.ListValue(item("a", "1"), item("b", "2"), item("gone", "5")), api.ListValue(item("b", "3"), item("a", "1"), item("added", "9")), shape)
	var got []string
	for _, field := range walk.object.Fields {
		got = append(got, string(field.Action)+" "+field.String())
	}
	if want := []string{"add disks[added]", "replace disks[b].size", "remove disks[gone]"}; !slices.Equal(got, want) {
		t.Fatalf("the keyed list delta is %v, want %v", got, want)
	}
	if member := walk.object.Fields[1].Member; member != (NamedListMember{PathIndex: 1, Key: "name", Name: "b"}) {
		t.Fatalf("the changed member is %+v", member)
	}
	repeated := deltaWalk{delta: FieldDelta{Limit: DeltaLimit}, object: &ObjectDelta{}}
	repeated.fields([]string{"disks"}, NamedListMember{}, api.ListValue(item("a", "1"), item("a", "2")), api.ListValue(item("a", "1")), shape)
	if len(repeated.object.Fields) != 1 || repeated.object.Fields[0].Action != DeltaOpaque || repeated.object.Fields[0].String() != "disks" {
		t.Fatalf("a list it cannot key safely gives %+v", repeated.object.Fields)
	}
}

// A delta larger than its limit says so: it never ends silently short.
func TestFieldDeltaOverflowIsNeverSilent(t *testing.T) {
	var before, after []api.Object
	for index := range DeltaLimit + 1 {
		name := "n" + strconv.Itoa(index)
		before = append(before, deltaNetwork(name, "old"))
		after = append(after, deltaNetwork(name, "new"))
	}
	delta := Delta(deltaCatalog(t, before...), deltaCatalog(t, after...))
	if !delta.Overflow || len(delta.Objects) != DeltaLimit || delta.Empty() {
		t.Fatalf("an overflowing delta reports %d objects, overflow %t", len(delta.Objects), delta.Overflow)
	}
	exact := Delta(deltaCatalog(t, before[:DeltaLimit]...), deltaCatalog(t, after[:DeltaLimit]...))
	if exact.Overflow || len(exact.Objects) != DeltaLimit {
		t.Fatalf("a delta at its limit reports %d objects, overflow %t", len(exact.Objects), exact.Overflow)
	}
}

// Review of WP7.2 step 1 (minor1): a change inside a mapping the schema
// replaces whole (Atomic) is one replace of that mapping, as the schema
// applies it, never a change of one of its members.
func TestFieldDeltaReplacesAnAtomicMappingWhole(t *testing.T) {
	walk := deltaWalk{delta: FieldDelta{Limit: DeltaLimit}, object: &ObjectDelta{}}
	shape := &api.Shape{Type: api.Mapping, Open: true, Atomic: true, Element: &api.Shape{Type: api.String}}
	before := api.MapValue().With("rack", api.StringValue("r1")).With("row", api.StringValue("a"))
	after := api.MapValue().With("rack", api.StringValue("r2")).With("row", api.StringValue("a")).With("zone", api.StringValue("z"))
	walk.fields([]string{"spec", "attributes"}, NamedListMember{}, before, after, shape)
	if len(walk.object.Fields) != 1 || walk.object.Fields[0].Action != DeltaReplace || walk.object.Fields[0].String() != "spec.attributes" {
		t.Fatalf("the atomic mapping delta is %+v, want one replace of spec.attributes", walk.object.Fields)
	}
}
