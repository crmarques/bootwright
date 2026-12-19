package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
)

// Field classes of a consumer step (PLAN-27, PLAN-29, PLAN-71).
const (
	ClassImmutable = "immutable"
	ClassInitial   = "initial"
)

// Object change kinds (PLAN-71).
const (
	ObjectChanged        = "changed"
	ObjectAdded          = "added"
	ObjectRemoved        = "removed"
	SecretVersionChanged = "version changed"
	PreviousUnavailable  = "previous input unavailable"
)

type FieldChange struct {
	Path  string `json:"path"`
	Class string `json:"class,omitempty"`
}

type ObjectChange struct {
	Object string        `json:"object"`
	Change string        `json:"change"`
	Fields []FieldChange `json:"fields,omitempty"`
}

// Explain compares the inputs that the step of consumer reads in two
// admissions. A Secret is never compared field by field.
func Explain(before, after *blueprint.Admission, consumer string) []ObjectChange {
	if IsSecret(consumer) {
		return []ObjectChange{{Object: consumer, Change: SecretVersionChanged}}
	}
	old, next := objects(before), objects(after)
	base, classified := probe(before, consumer, nil)
	var out []ObjectChange
	for i, id := range inputsOf(before, after, consumer) {
		a, had := old[id]
		b, has := next[id]
		change := ObjectChange{Object: id, Change: ObjectChanged}
		switch {
		case !had && !has:
			continue
		case IsSecret(id):
			if had && has && sameDocument(a, b) {
				continue
			}
			change.Change = SecretVersionChanged
		case !had:
			change.Change = ObjectAdded
		case !has:
			change.Change = ObjectRemoved
		default:
			left, right := document(a), document(b)
			var paths [][]string
			diffValues(nil, left, right, &paths)
			if len(paths) == 0 {
				continue
			}
			reliable := classified
			if reliable {
				same, ok := patched(a, left)
				reliable = ok && probeEqual(before, consumer, same, base)
			}
			for _, path := range paths {
				field := FieldChange{Path: fieldPath(path)}
				if reliable {
					field.Class = classify(before, consumer, a, left, right, path, base)
				}
				change.Fields = append(change.Fields, field)
			}
			// A dependency with its own step reaches this consumer only
			// through the classes that it moves.
			if i > 0 && !isDeclaration(after, id) && !slices.ContainsFunc(change.Fields, func(f FieldChange) bool { return f.Class != "" }) {
				continue
			}
		}
		out = append(out, change)
	}
	return out
}

func IsSecret(id string) bool {
	kind, _, _ := strings.Cut(id, "/")
	return api.Kind(kind) == api.Secret
}

func objects(b *blueprint.Admission) map[string]api.Object {
	index := map[string]api.Object{}
	if b == nil {
		return index
	}
	for _, o := range b.Objects {
		index[o.Identity()] = o
	}
	return index
}

// The consumer comes first, then its direct prerequisites and the
// declarations that its request folds in.
func inputsOf(before, after *blueprint.Admission, consumer string) []string {
	ids := []string{consumer}
	seen := map[string]bool{consumer: true}
	var expand func(*blueprint.Admission, string, bool)
	expand = func(b *blueprint.Admission, key string, direct bool) {
		for _, dep := range b.Needs[key] {
			if seen[dep] || !strings.Contains(dep, "/") || strings.Contains(dep, " ") {
				continue
			}
			if !direct && !isDeclaration(b, dep) {
				continue
			}
			seen[dep] = true
			ids = append(ids, dep)
			if isDeclaration(b, dep) {
				expand(b, dep, false)
			}
		}
	}
	for _, b := range []*blueprint.Admission{after, before} {
		if b != nil {
			expand(b, consumer, true)
		}
	}
	return ids
}

func isDeclaration(b *blueprint.Admission, id string) bool {
	if b == nil {
		return false
	}
	o, ok := objects(b)[id]
	if !ok {
		return false
	}
	g := scratch(b, nil)
	if g.builtin(o) != nil {
		return false
	}
	_, ok = g.declarations[id]
	return ok
}

func scratch(b *blueprint.Admission, replace *api.Object) *graph {
	g := &graph{b: b, index: map[string]api.Object{}, steps: map[string]Step{}, last: map[string]string{}, roots: map[string][]string{}, engines: map[string]string{}, declarations: map[string]api.Object{}}
	for _, o := range b.Objects {
		if replace != nil && o.Identity() == replace.Identity() {
			o = *replace
		}
		g.index[o.Identity()] = o
	}
	return g
}

type creation struct {
	immutable, initial string
	profile            *api.MachineProfile
}

func probe(b *blueprint.Admission, consumer string, replace *api.Object) (creation, bool) {
	if b == nil {
		return creation{}, false
	}
	g := scratch(b, replace)
	if _, ok := g.index[consumer]; !ok {
		return creation{}, false
	}
	// Declarations fold into the creation inputs of their consumers.
	for _, o := range b.Objects {
		if g.builtin(g.index[o.Identity()]) != nil {
			return creation{}, false
		}
	}
	if g.resolveDeclarations() != nil {
		return creation{}, false
	}
	s, ok := g.steps[consumer]
	if !ok {
		return creation{}, false
	}
	return creation{s.Immutable, s.Initial, s.Profile}, true
}

func probeEqual(b *blueprint.Admission, consumer string, replace api.Object, base creation) bool {
	got, ok := probe(b, consumer, &replace)
	return ok && got.immutable == base.immutable && got.initial == base.initial && reflect.DeepEqual(got.profile, base.profile)
}

// Apply only this change to the earlier object and see which creation
// digest of the consumer moves.
func classify(b *blueprint.Admission, consumer string, o api.Object, left, right any, path []string, base creation) string {
	value, present := lookup(right, path)
	tree, ok := setPath(cloneTree(left), path, value, present)
	if !ok {
		return ""
	}
	candidate, ok := patched(o, tree)
	if !ok {
		return ""
	}
	got, ok := probe(b, consumer, &candidate)
	switch {
	case !ok:
		return ""
	case got.immutable != base.immutable:
		return ClassImmutable
	case got.initial != base.initial || !reflect.DeepEqual(got.profile, base.profile):
		return ClassInitial
	}
	return ""
}

// Document is the compared form of an object: its metadata and spec as
// generic JSON values.
func document(o api.Object) any {
	o = canonical(o)
	data, err := json.Marshal(map[string]any{"metadata": o.Metadata, "spec": o.Spec})
	if err != nil {
		return nil
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return nil
	}
	return v
}

func sameDocument(a, b api.Object) bool { return reflect.DeepEqual(document(a), document(b)) }

func patched(o api.Object, tree any) (api.Object, bool) {
	t := reflect.TypeOf(o.Spec)
	doc, ok := tree.(map[string]any)
	if t == nil || t.Kind() != reflect.Pointer || !ok {
		return api.Object{}, false
	}
	data, err := json.Marshal(doc["metadata"])
	if err != nil {
		return api.Object{}, false
	}
	next := o
	next.Metadata = api.Metadata{}
	if json.Unmarshal(data, &next.Metadata) != nil {
		return api.Object{}, false
	}
	if data, err = json.Marshal(doc["spec"]); err != nil {
		return api.Object{}, false
	}
	spec := reflect.New(t.Elem())
	if json.Unmarshal(data, spec.Interface()) != nil {
		return api.Object{}, false
	}
	next.Spec = spec.Interface()
	return next, true
}

// Compare owned lists by stable identity. Positional changes matter for flows.
func diffValues(path []string, a, b any, out *[][]string) {
	if reflect.DeepEqual(a, b) {
		return
	}
	if am, ok := a.(map[string]any); ok {
		if bm, ok := b.(map[string]any); ok {
			keys := slices.Sorted(maps.Keys(am))
			for k := range bm {
				if _, ok := am[k]; !ok {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			for _, k := range keys {
				diffValues(append(path, k), am[k], bm[k], out)
			}
			return
		}
	}
	if al, ok := a.([]any); ok {
		if bl, ok := b.([]any); ok {
			key := fieldPath(path)
			ka, okA := named(key, al)
			kb, okB := named(key, bl)
			if okA && okB {
				names := slices.Sorted(maps.Keys(ka))
				for n := range kb {
					if _, ok := ka[n]; !ok {
						names = append(names, n)
					}
				}
				slices.Sort(names)
				for _, n := range names {
					diffValues(append(path, "["+n+"]"), ka[n], kb[n], out)
				}
				return
			}
			if len(al) == len(bl) {
				for i := range al {
					diffValues(append(path, "["+strconv.Itoa(i)+"]"), al[i], bl[i], out)
				}
				return
			}
		}
	}
	*out = append(*out, slices.Clone(path))
}

func memberName(path string, m map[string]any) string {
	field := func(k string) string { v, _ := m[k].(string); return v }
	switch path {
	case "spec.hardware.dataDisks":
		return "serialNumber=" + field("serialNumber")
	case "spec.topology.hosts":
		return "machineRef=" + field("machineRef")
	case "spec.orchestration.services":
		return "service=" + serviceKey(m)
	case "spec.orchestration.serviceSecrets":
		return "binding=" + field("serviceRef") + ":" + field("path")
	case "spec.network.interfaceMatches":
		return "interface=" + field("interface")
	}
	return field("name")
}

func named(path string, list []any) (map[string]any, bool) {
	if path == "spec.flow" || path == "spec.overrides" || path == "spec.releasePath" || strings.HasSuffix(path, ".resolvers") {
		return nil, false
	}
	items := map[string]any{}
	if len(list) == 0 {
		return items, false
	}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		name := memberName(path, m)
		if _, dup := items[name]; name == "" || dup {
			return nil, false
		}
		items[name] = item
	}
	return items, true
}

func fieldPath(path []string) string {
	var b strings.Builder
	for i, segment := range path {
		if i > 0 && !strings.HasPrefix(segment, "[") {
			b.WriteByte('.')
		}
		b.WriteString(segment)
	}
	return b.String()
}

func member(segment string) (string, int, bool) {
	if !strings.HasPrefix(segment, "[") || !strings.HasSuffix(segment, "]") {
		return "", 0, false
	}
	inner := segment[1 : len(segment)-1]
	if i, err := strconv.Atoi(inner); err == nil {
		return "", i, true
	}
	return inner, -1, true
}

func lookup(v any, path []string) (any, bool) {
	for _, segment := range path {
		switch node := v.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			name, index, ok := member(segment)
			if !ok {
				return nil, false
			}
			at := position(node, name, index)
			if at < 0 {
				return nil, false
			}
			v = node[at]
		default:
			return nil, false
		}
	}
	return v, true
}

func position(list []any, name string, index int) int {
	if name == "" {
		if index < len(list) {
			return index
		}
		return -1
	}
	return slices.IndexFunc(list, func(item any) bool {
		m, ok := item.(map[string]any)
		if !ok {
			return false
		}
		if m["name"] == name {
			return true
		}
		for _, path := range []string{"spec.hardware.dataDisks", "spec.topology.hosts", "spec.orchestration.services", "spec.orchestration.serviceSecrets", "spec.network.interfaceMatches"} {
			if memberName(path, m) == name {
				return true
			}
		}
		return false
	})
}

func setPath(v any, path []string, value any, present bool) (any, bool) {
	if len(path) == 0 {
		return value, present
	}
	switch node := v.(type) {
	case map[string]any:
		child, exists := node[path[0]]
		if len(path) == 1 {
			if present {
				node[path[0]] = value
			} else {
				delete(node, path[0])
			}
			return node, true
		}
		if !exists {
			return nil, false
		}
		next, ok := setPath(child, path[1:], value, present)
		node[path[0]] = next
		return node, ok
	case []any:
		name, index, ok := member(path[0])
		if !ok {
			return nil, false
		}
		at := position(node, name, index)
		if len(path) == 1 {
			switch {
			case at < 0 && present:
				return append(node, value), true
			case at < 0:
				return node, true
			case present:
				node[at] = value
				return node, true
			}
			return slices.Delete(node, at, at+1), true
		}
		if at < 0 {
			return nil, false
		}
		next, ok := setPath(node[at], path[1:], value, present)
		node[at] = next
		return node, ok
	}
	return nil, false
}

func cloneTree(v any) any {
	switch node := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(node))
		for k, item := range node {
			out[k] = cloneTree(item)
		}
		return out
	case []any:
		out := make([]any, len(node))
		for i, item := range node {
			out[i] = cloneTree(item)
		}
		return out
	}
	return v
}

// Bounded renders at most limit paths and says how many it left out.
func Bounded(fields []FieldChange, limit int) string {
	paths := make([]string, 0, len(fields))
	for _, f := range fields {
		paths = append(paths, f.Path)
	}
	if len(paths) <= limit {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:limit], ", "), len(paths)-limit)
}
