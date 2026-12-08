package lifecycle

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

// killCloneSharedFields are the workspace fields a snapshot holds by
// reference because nothing writes through them: an error value. The content
// of a source file is shared likewise, being immutable.
var killCloneSharedFields = []string{"failPublish"}

var killCloneSharedContent = []string{".Files[].data", ".Markers[].data"}

// killCloneOmittedFields are the workspace fields a snapshot never carries:
// the hooks and the one-shot fault a rig arms for one run, and the flag of a
// callback in flight.
var killCloneOmittedFields = []string{"kill", "beforeMutation", "landThenFail", "transacting"}

// aliasedPaths lists where two values of one type hold the same map, slice or
// pointer target, which a deep copy never does.
func aliasedPaths(path string, original, copied reflect.Value, found *[]string) {
	switch original.Kind() {
	case reflect.Pointer:
		if original.IsNil() || copied.IsNil() {
			return
		}
		if original.Pointer() == copied.Pointer() {
			*found = append(*found, path)
			return
		}
		aliasedPaths(path, original.Elem(), copied.Elem(), found)
	case reflect.Map:
		if original.IsNil() || copied.IsNil() {
			return
		}
		if original.Pointer() == copied.Pointer() {
			*found = append(*found, path)
			return
		}
		for _, key := range original.MapKeys() {
			if member := copied.MapIndex(key); member.IsValid() {
				aliasedPaths(path+"["+key.String()+"]", original.MapIndex(key), member, found)
			}
		}
	case reflect.Slice:
		if original.Len() == 0 || copied.Len() == 0 {
			return
		}
		if original.Pointer() == copied.Pointer() {
			*found = append(*found, path)
			return
		}
		for index := range min(original.Len(), copied.Len()) {
			aliasedPaths(path+"[]", original.Index(index), copied.Index(index), found)
		}
	case reflect.Struct:
		for index := range original.NumField() {
			aliasedPaths(path+"."+original.Type().Field(index).Name, original.Field(index), copied.Field(index), found)
		}
	}
}

// A kill snapshot copies every field of the workspace it freezes: each is
// deep-copied, or named as shared by design or as one a snapshot never carries,
// so a field added to testWorkspace cannot leave a snapshot sharing state with
// the run it was taken from.
func TestKillCloneCopiesEveryWorkspaceField(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "alpha")
	if _, err := apply(h); err != nil {
		t.Fatal(err)
	}
	w := h.workspace
	w.foreign = []infrastructureservices.HostReservation{{Keys: []string{"host"}}}
	w.input = &InputCapacity{Selections: 1}
	w.runs = 1
	w.reservations = []infrastructureservices.HostReservation{{Keys: []string{"owned"}}}
	w.inputs.Markers = []desiredstate.SourceFile{desiredstate.NewSourceFile("/synthetic/marker", []byte("marker"))}
	w.inputs.SkippedSecrets = []string{"secret"}
	w.controller.Sources = w.inputs
	w.clientFiles = map[string][]byte{"area/file": []byte("kept")}
	w.revisions = map[string]desiredstate.Sources{"rev": {Roots: []string{"root"}}}
	w.areas = map[string]bool{"area": true}
	w.failPublish = errors.New("shared")
	w.landThenFail = errors.New("one shot")
	w.beforeMutation = func() {}
	w.kill = func(string) error { return nil }
	w.transacting = true
	w.retained = []prerequisites.DependencySource{{}}
	w.ownershipID = JourneyOwnershipID
	copied := killCloneWorkspace(w, w.area, w.area.files)
	fields := reflect.TypeFor[testWorkspace]()
	held, kept := reflect.ValueOf(w).Elem(), reflect.ValueOf(copied).Elem()
	for index := range fields.NumField() {
		name := fields.Field(index).Name
		original, clone := reflect.ValueOf(*w).Field(index), reflect.ValueOf(*copied).Field(index)
		shared, omitted := slices.Contains(killCloneSharedFields, name), slices.Contains(killCloneOmittedFields, name)
		switch {
		case original.IsZero():
			t.Errorf("the workspace field %s is not set by this test: set it, so its copy is checked", name)
		case omitted:
			if !clone.IsZero() {
				t.Errorf("the workspace field %s is named as one a snapshot never carries, and the copy holds it", name)
			}
		case !omitted && clone.IsZero() && !original.IsZero():
			t.Errorf("killCloneWorkspace drops the workspace field %s: copy it, or name it in killCloneOmittedFields", name)
		case shared:
			requireCopiedEqual(t, name, held.Field(index), kept.Field(index))
		default:
			requireCopiedEqual(t, name, held.Field(index), kept.Field(index))
			var found []string
			aliasedPaths(name, original, clone, &found)
			found = slices.DeleteFunc(found, func(path string) bool {
				return slices.ContainsFunc(killCloneSharedContent, func(content string) bool { return strings.HasSuffix(path, content) })
			})
			if len(found) != 0 {
				t.Errorf("killCloneWorkspace shares %v with the workspace it copies: deep-copy it, or name it in killCloneSharedFields", found)
			}
		}
	}
}

// requireCopiedEqual fails when the copy of a workspace field is not deeply
// equal to the field it copies, so a copy that is not aliased yet is wrong
// still fails. A function is only held, never compared.
func requireCopiedEqual(t *testing.T, name string, original, copied reflect.Value) {
	t.Helper()
	if original.Kind() == reflect.Func {
		return
	}
	held := reflect.NewAt(original.Type(), unsafe.Pointer(original.UnsafeAddr())).Elem().Interface()
	kept := reflect.NewAt(copied.Type(), unsafe.Pointer(copied.UnsafeAddr())).Elem().Interface()
	if !reflect.DeepEqual(held, kept) {
		t.Errorf("killCloneWorkspace copies the workspace field %s unequal to it: %+v, want %+v", name, kept, held)
	}
}
