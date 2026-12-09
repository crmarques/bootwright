package main

import (
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

func TestLifecycleConcurrencyBound(t *testing.T) {
	t.Parallel()
	service, ok := isolatedServices(t).Lifecycle.(lifecycle.Service)
	if !ok {
		t.Fatal("the composition root did not assemble the lifecycle engine")
	}
	if bound := service.Concurrency(); bound != lifecycle.MaxRunningBlocks {
		t.Fatalf("composition binds lifecycle concurrency %d, want %d", bound, lifecycle.MaxRunningBlocks)
	}
	key := ceph.ThrottleKey("example")
	if throttle := service.ThrottleCapacity(key); throttle != reconciliation.ThrottleCapacity(key) || throttle != 8 {
		t.Fatalf("composition binds a lifecycle throttle of %d, want the class capacity 8", throttle)
	}
}
