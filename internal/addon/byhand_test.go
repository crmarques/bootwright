package addon_test

import (
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/kube"
	"github.com/crmarques/bootwright/internal/store"
)

// A record without one of the objects that the content has is found, whichever object it is. `destroy` would leave this one.
//
// Proves: CONTEXT-21, ADDONS-36
func TestUnlisted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// The Namespace `platform` belongs to others. So the record of the Secret in it does not name it.
	w.change("addons/sample/addon.yaml", "namespace: sample\n          name: login", "namespace: platform\n          name: login")
	w.mustApply()
	say := func(o *store.Object) string {
		if o == nil {
			return "nothing"
		}
		return o.Step + ": " + kube.Ref{APIVersion: o.APIVersion, Kind: o.Kind, Namespace: o.Namespace, Name: o.Name}.String()
	}
	all := w.record.Objects
	for i := range len(all) + 1 {
		var lacks *store.Object
		if w.record.Objects = all; i < len(all) {
			lacks, w.record.Objects = &all[i], slices.Delete(slices.Clone(all), i, i+1)
		}
		found, err := w.run().Unlisted(t.Context(), w.keeper())
		if err != nil || say(found) != say(lacks) {
			t.Errorf("want %s, got %s %v", say(lacks), say(found), err)
		}
	}
}
