package capability

import (
	"slices"
	"testing"
)

func TestMachinesListsEachHostOnceInOrder(t *testing.T) {
	t.Parallel()
	uses := []HostUse{{"b", Boot}, {"a", Placed}, {"b", Listens}}
	if got := Machines(uses); !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("Machines = %v", got)
	}
	if !KnownUse(Listens) || KnownUse("installed") {
		t.Fatal("the use set is not closed")
	}
}
