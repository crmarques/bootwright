package lifecycle

import (
	"testing"
)

// An object carried by several hosts realizes no better than its worst host, an
// object with its own realization keeps it, and a carrier no host names adds
// nothing.
func TestACarriedObjectRealizesAsItsWorstHost(t *testing.T) {
	realized := map[string]RealizationStatus{
		"Host/done": RealizationDone, "Host/pending": RealizationPending, "Host/failed": RealizationFailed, "Host/unknown": RealizationUnknown, "Own/x": RealizationDone,
	}
	carriers := map[string][]string{
		"Obj/pending": {"Host/done", "Host/pending"},
		"Obj/failed":  {"Host/pending", "Host/failed", "Host/done"},
		"Obj/unknown": {"Host/done", "Host/unknown", "Host/failed"},
		"Obj/absent":  {"Host/not-named"},
		"Own/x":       {"Host/failed"},
	}
	got := carriedRealizations(realized, carriers)
	want := map[string]RealizationStatus{"Obj/pending": RealizationPending, "Obj/failed": RealizationFailed, "Obj/unknown": RealizationUnknown, "Own/x": RealizationDone}
	for identity, status := range want {
		if got[identity] != status {
			t.Errorf("%s realized as %q, want %q", identity, got[identity], status)
		}
	}
	if _, named := got["Obj/absent"]; named {
		t.Error("an object carried only by an unnamed host was given a realization")
	}
}
