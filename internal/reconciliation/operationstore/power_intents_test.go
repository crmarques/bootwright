package operationstore

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func testIntent(machine string) PowerIntent {
	return PowerIntent{Block: "machine-" + machine, Found: PowerFoundOff, Machine: machine, Operation: "op-" + strings.Repeat("ab", 16), Step: "firewall-" + machine}
}

func TestPowerIntentsPublishNeedsItsRead(t *testing.T) {
	ctx := context.Background()
	store, area := newStore(t)
	record := PowerIntents{Version: PowerIntentsVersion, Intents: []PowerIntent{testIntent("node-a")}}
	if err := store.PublishPowerIntents(ctx, record); err == nil {
		t.Fatal("a power intent record was written with no read guard")
	}
	if read, err := store.ReadPowerIntents(ctx); err != nil || len(read.Intents) != 0 {
		t.Fatalf("an absent record reads %+v (%v)", read, err)
	}
	if err := store.PublishPowerIntents(ctx, record); err != nil {
		t.Fatal(err)
	}
	want := `{"intents":[{"block":"machine-node-a","found":"off","machine":"node-a","operation":"op-` + strings.Repeat("ab", 16) + `","step":"firewall-node-a"}],"version":"power-intents-v1"}` + "\n"
	if string(area.files[PowerIntentsPath]) != want {
		t.Fatalf("the record is %s", area.files[PowerIntentsPath])
	}
	stale := New(area, area.logs, fixedClock())
	if _, err := stale.ReadPowerIntents(ctx); err != nil {
		t.Fatal(err)
	}
	record.Intents = append(record.Intents, testIntent("node-b"))
	if err := store.PublishPowerIntents(ctx, record); err != nil {
		t.Fatal(err)
	}
	if err := stale.PublishPowerIntents(ctx, PowerIntents{Version: PowerIntentsVersion}); err == nil {
		t.Fatal("a stale store removed a record another writer changed")
	}
	read, err := New(area, area.logs, fixedClock()).ReadPowerIntents(ctx)
	if err != nil || !reflect.DeepEqual(read, record) {
		t.Fatalf("the record reads back %+v (%v)", read, err)
	}
	if err := store.PublishPowerIntents(ctx, PowerIntents{Version: PowerIntentsVersion}); err != nil {
		t.Fatal(err)
	}
	if _, present := area.files[PowerIntentsPath]; present {
		t.Fatal("an empty intent set left its record")
	}
	if claimed, err := store.Claimed(ctx); err != nil || len(claimed) != 0 {
		t.Fatalf("the intent record counted as an operation claim: %v (%v)", claimed, err)
	}
}

func TestPowerIntentsRecordFailsClosed(t *testing.T) {
	ctx := context.Background()
	valid := `{"intents":[{"block":"machine-node-a","found":"off","machine":"node-a","operation":"op-` + strings.Repeat("ab", 16) + `","step":"firewall-node-a"}],"version":"power-intents-v1"}` + "\n"
	second := `{"block":"machine-node-b","found":"off","machine":"node-b","operation":"op-` + strings.Repeat("ab", 16) + `","step":"firewall-node-b"}`
	for name, data := range map[string]string{
		"an unknown member":  strings.Replace(valid, `"block"`, `"extra":1,"block"`, 1),
		"another version":    strings.Replace(valid, "power-intents-v1", "power-intents-v2", 1),
		"a found on":         strings.Replace(valid, `"found":"off"`, `"found":"on"`, 1),
		"no intent":          `{"intents":[],"version":"power-intents-v1"}` + "\n",
		"an invalid machine": strings.Replace(valid, `"machine":"node-a"`, `"machine":"node/a"`, 1),
		"an invalid op":      strings.Replace(valid, `"operation":"op-`, `"operation":"xx-`, 1),
		"unsorted":           strings.Replace(valid, `"intents":[{`, `"intents":[`+second+`,{`, 1),
		"duplicate":          strings.Replace(valid, `}],"version"`, `},`+strings.Replace(second, "node-b", "node-a", 2)+`],"version"`, 1),
		"not canonical":      strings.Replace(valid, `"found":"off"`, `"found": "off"`, 1),
		"trailing data":      valid + "{}",
		"oversized":          strings.Replace(valid, `"step":"firewall-node-a"`, `"step":"`+strings.Repeat("x", MaxPowerIntentsBytes)+`"`, 1),
	} {
		_, area := newStore(t)
		area.files[PowerIntentsPath] = []byte(data)
		if _, err := New(area, area.logs, fixedClock()).ReadPowerIntents(ctx); err == nil {
			t.Fatalf("a record with %s reads", name)
		}
	}
}

// The reserve every removal keeps free holds a full intent record beside the
// plan and record envelopes, so an intent write is never refused for room
// after registration.
func TestTheRemovalRoomHoldsThePowerIntents(t *testing.T) {
	full := PowerIntents{Version: PowerIntentsVersion}
	for i := range MaxPowerIntents {
		name := strings.Repeat("m", 59) + string(rune('a'+i/676%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i%26)) + "x"
		full.Intents = append(full.Intents, PowerIntent{Block: strings.Repeat("b", 63), Found: PowerFoundOff, Machine: name[:63],
			Operation: "op-" + strings.Repeat("ab", 16), Step: strings.Repeat("s", 63)})
	}
	if err := validatePowerIntents(full); err != nil {
		t.Fatal(err)
	}
	if _, err := encode(full, MaxPowerIntentsBytes); err != nil {
		t.Fatalf("a full intent record of the longest identifiers exceeds its bound: %v", err)
	}
	if needed := 2*MaxPlanBytes + 2*MaxOperationBytes + MaxIndexBytes + MaxPowerIntentsBytes; needed > ReservedBytes {
		t.Fatalf("the envelopes and a full intent record need %d bytes, the reserve holds %d", needed, ReservedBytes)
	}
}
