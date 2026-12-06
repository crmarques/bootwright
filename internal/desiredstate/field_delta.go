package desiredstate

import (
	"cmp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const DeltaLimit = 256

type DeltaAction string

const (
	DeltaAdd     DeltaAction = "add"
	DeltaRemove  DeltaAction = "remove"
	DeltaReplace DeltaAction = "replace"
	DeltaOpaque  DeltaAction = "opaque"
)

type FieldChange struct {
	Path   []string
	Action DeltaAction
	Member NamedListMember
}

type ObjectDelta struct {
	Kind   api.Kind
	Name   string
	Action DeltaAction
	Fields []FieldChange
}

type FieldDelta struct {
	Objects  []ObjectDelta
	Overflow bool
	Limit    int
}

func (c FieldChange) String() string {
	var text strings.Builder
	for index, segment := range c.Path {
		if index != 0 && !strings.HasPrefix(segment, "[") {
			text.WriteByte('.')
		}
		text.WriteString(segment)
	}
	return text.String()
}

func (o ObjectDelta) Identity() string {
	return string(o.Kind) + "/" + o.Name
}

func (d FieldDelta) Empty() bool {
	return len(d.Objects) == 0 && !d.Overflow
}

func MemberSegment(name string) string {
	return "[" + name + "]"
}

func Delta(before, after api.Catalog) FieldDelta {
	walk := deltaWalk{delta: FieldDelta{Limit: DeltaLimit}}
	for _, identity := range objectIdentities(before, after) {
		if walk.delta.Overflow {
			break
		}
		previous, had := before.Find(identity.kind, identity.name)
		next, has := after.Find(identity.kind, identity.name)
		object := ObjectDelta{Kind: identity.kind, Name: identity.name, Action: DeltaReplace}
		switch {
		case !had:
			object.Action = DeltaAdd
		case !has:
			object.Action = DeltaRemove
		}
		if object.Action != DeltaReplace {
			if walk.take() {
				walk.delta.Objects = append(walk.delta.Objects, object)
			}
			continue
		}
		shape := api.Schema(identity.kind)
		walk.object = &object
		walk.fields([]string{"spec"}, NamedListMember{}, Canonical(previous.Spec(), shape), Canonical(next.Spec(), shape), shape)
		walk.fields([]string{"metadata", "labels"}, NamedListMember{}, Canonical(previous.Labels(), nil), Canonical(next.Labels(), nil), nil)
		if len(object.Fields) != 0 {
			walk.delta.Objects = append(walk.delta.Objects, object)
		}
	}
	return walk.delta
}

type deltaWalk struct {
	delta  FieldDelta
	object *ObjectDelta
	count  int
}

func (w *deltaWalk) take() bool {
	if w.count == w.delta.Limit {
		w.delta.Overflow = true
		return false
	}
	w.count++
	return true
}

func (w *deltaWalk) note(path []string, member NamedListMember, action DeltaAction) {
	if w.take() {
		w.object.Fields = append(w.object.Fields, FieldChange{Path: slices.Clone(path), Action: action, Member: member})
	}
}

func (w *deltaWalk) fields(path []string, member NamedListMember, before, after api.Value, shape *api.Shape) {
	switch {
	case w.delta.Overflow || before.Equal(after):
	case !before.Present():
		w.note(path, member, DeltaAdd)
	case !after.Present():
		w.note(path, member, DeltaRemove)
	case before.Type() != after.Type():
		w.note(path, member, DeltaOpaque)
	case before.Type() == api.Mapping:
		w.mapping(path, member, before, after, shape)
	case before.Type() == api.Sequence:
		w.sequence(path, member, before, after, shape)
	default:
		w.note(path, member, DeltaReplace)
	}
}

func (w *deltaWalk) mapping(path []string, member NamedListMember, before, after api.Value, shape *api.Shape) {
	switch {
	case shape == nil:
		w.note(path, member, DeltaOpaque)
		return
	case shape.Atomic:
		w.note(path, member, DeltaReplace)
		return
	}
	for _, name := range memberNames(before, after) {
		w.fields(append(path, name), member, before.Get(name), after.Get(name), ChildShape(shape, name))
	}
}

func (w *deltaWalk) sequence(path []string, member NamedListMember, before, after api.Value, shape *api.Shape) {
	key := ""
	if shape != nil && shape.Type == api.Sequence {
		key = shape.NameKey
	}
	left, leftKeyed := keyedItems(before, key)
	right, rightKeyed := keyedItems(after, key)
	if key == "" || !leftKeyed || !rightKeyed {
		w.note(path, member, DeltaOpaque)
		return
	}
	names := make([]string, 0, len(left)+len(right))
	for name := range left {
		names = append(names, name)
	}
	for name := range right {
		if _, present := left[name]; !present {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		w.fields(append(path, MemberSegment(name)), NamedListMember{PathIndex: len(path), Key: key, Name: name}, left[name], right[name], shape.Element)
	}
}

func keyedItems(value api.Value, key string) (map[string]api.Value, bool) {
	items := map[string]api.Value{}
	if key == "" {
		return items, false
	}
	for _, item := range value.Items() {
		name := item.Get(key)
		if name.Type() != api.String || name.Text() == "" {
			return items, false
		}
		if _, repeated := items[name.Text()]; repeated {
			return items, false
		}
		items[name.Text()] = item
	}
	return items, true
}

func memberNames(values ...api.Value) []string {
	var names []string
	for _, value := range values {
		for _, field := range value.Fields() {
			if !slices.Contains(names, field.Name) {
				names = append(names, field.Name)
			}
		}
	}
	slices.Sort(names)
	return names
}

type deltaIdentity struct {
	kind api.Kind
	name string
}

func objectIdentities(catalogs ...api.Catalog) []deltaIdentity {
	var identities []deltaIdentity
	for _, catalog := range catalogs {
		for _, object := range catalog.Objects() {
			identity := deltaIdentity{kind: object.Kind(), name: object.Name()}
			if !slices.Contains(identities, identity) {
				identities = append(identities, identity)
			}
		}
	}
	slices.SortFunc(identities, func(first, second deltaIdentity) int {
		return cmp.Or(cmp.Compare(api.KindIndex(first.kind), api.KindIndex(second.kind)),
			strings.Compare(string(first.kind), string(second.kind)), strings.Compare(first.name, second.name))
	})
	return identities
}

func ChildShape(shape *api.Shape, name string) *api.Shape {
	if shape == nil {
		return nil
	}
	if field, found := shape.Field(name); found {
		return field.Shape
	}
	for _, alternative := range shape.Alternatives {
		if alternative == nil {
			continue
		}
		if field, found := alternative.Field(name); found {
			return field.Shape
		}
	}
	return nil
}

func Canonical(value api.Value, shape *api.Shape) api.Value {
	switch value.Type() {
	case api.Mapping:
		fields := make([]api.FieldValue, 0, value.Len())
		for _, field := range value.Fields() {
			if field.Value.Present() {
				fields = append(fields, api.FieldValue{Name: field.Name, Value: Canonical(field.Value, ChildShape(shape, field.Name))})
			}
		}
		return api.MapValue(fields...)
	case api.Sequence:
		var element *api.Shape
		if shape != nil {
			element = shape.Element
		}
		items := value.Items()
		for index, item := range items {
			items[index] = Canonical(item, element)
		}
		if shape != nil && shape.Type == api.Sequence && shape.NameKey != "" {
			slices.SortStableFunc(items, func(first, second api.Value) int {
				return strings.Compare(first.Get(shape.NameKey).Text(), second.Get(shape.NameKey).Text())
			})
		}
		if shape != nil && len(shape.ComparisonKeys) != 0 {
			items = comparisonItems(items, shape.ComparisonKeys)
		}
		return api.ListValue(items...)
	}
	return value
}

func comparisonItems(items []api.Value, keys []string) []api.Value {
	compare := func(first, second api.Value) int {
		for _, key := range keys {
			if order := strings.Compare(first.Get(key).Text(), second.Get(key).Text()); order != 0 {
				return order
			}
		}
		return 0
	}
	slices.SortStableFunc(items, compare)
	return slices.CompactFunc(items, func(first, second api.Value) bool { return compare(first, second) == 0 })
}
