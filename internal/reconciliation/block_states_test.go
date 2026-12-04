package reconciliation

import "testing"

func TestBlockStatesOfReadsAnAbsentOrEmptyEntryAsPending(t *testing.T) {
	states := BlockStates{"empty": "", "pending": BlockPending, "running": BlockRunning, "done": BlockDone, "failed": BlockFailed, "unknown": BlockUnknown}
	cases := []struct {
		id   string
		want BlockState
	}{
		{"absent", BlockPending},
		{"empty", BlockPending},
		{"pending", BlockPending},
		{"running", BlockRunning},
		{"done", BlockDone},
		{"failed", BlockFailed},
		{"unknown", BlockUnknown},
	}
	for _, tc := range cases {
		if got := states.Of(tc.id); got != tc.want {
			t.Errorf("Of(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
	if got := BlockStates(nil).Of("any"); got != BlockPending {
		t.Errorf("a nil map reads %q, want pending", got)
	}
}
