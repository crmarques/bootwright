package diskid

import (
	"slices"
	"testing"
)

func TestMetadataClearRegions(t *testing.T) {
	const window = MetadataClearWindow
	if MetadataClearRegions(0) != nil {
		t.Fatal("regions for an empty disk")
	}
	if got := MetadataClearRegions(window); !slices.Equal(got, []EraseRegion{{Offset: 0, Length: window}}) {
		t.Fatal("overlapping head and tail not merged", got)
	}
	size := int64(2 << 40)
	want := []EraseRegion{{Offset: 0, Length: window}, {Offset: 1 << 30, Length: window}, {Offset: 10 << 30, Length: window}, {Offset: 100 << 30, Length: window}, {Offset: 1000 << 30, Length: window}, {Offset: size - window, Length: window}}
	if got := MetadataClearRegions(size); !slices.Equal(got, want) {
		t.Fatal("regions", got)
	}
}

func TestIdentities(t *testing.T) {
	if !ValidSize(4096) || ValidSize(4095) || ValidSize(0) || ValidSize(64<<40+4096) {
		t.Fatal("size bounds")
	}
	if !ValidSerial("S3Z-01:a/b") || ValidSerial("") || ValidSerial("a b") || ValidSerial("x'y") {
		t.Fatal("serial grammar")
	}
	if !ValidWWN("0x5000000000000001") || ValidWWN("0x0000000000000000") || ValidWWN("0x5000") || ValidWWN("0X5000000000000001") {
		t.Fatal("WWN grammar")
	}
}
