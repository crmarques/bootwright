// Package diskid validates the disk identities and sizes a declaration and an
// inventory carry, and derives the byte regions a metadata clear writes.
package diskid

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

var serial = regexp.MustCompile(`^[A-Za-z0-9._:+/=-]{1,256}$`)
var naa = regexp.MustCompile(`^0x(?:[0-9a-f]{16}|[0-9a-f]{32})$`)

func ValidSize(n int64) bool    { return n >= 4096 && n <= 64<<40 && n%4096 == 0 }
func ValidSerial(s string) bool { return serial.MatchString(s) }
func ValidWWN(s string) bool    { return naa.MatchString(s) && strings.Trim(s[2:], "0") != "" }

const MetadataClearWindow int64 = 128 << 20

var metadataClearReplicas = [...]int64{1 << 30, 10 << 30, 100 << 30, 1000 << 30}

type EraseRegion struct {
	Length int64 `json:"length"`
	Offset int64 `json:"offset"`
}

func MetadataClearRegions(size int64) []EraseRegion {
	if size <= 0 {
		return nil
	}
	spans := [][2]int64{{0, min(MetadataClearWindow, size)}, {max(size-MetadataClearWindow, 0), size}}
	for _, offset := range metadataClearReplicas {
		if offset < size {
			spans = append(spans, [2]int64{offset, min(offset+MetadataClearWindow, size)})
		}
	}
	slices.SortFunc(spans, func(a, b [2]int64) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	regions := []EraseRegion{}
	for _, span := range spans {
		if last := len(regions) - 1; last >= 0 && span[0] <= regions[last].Offset+regions[last].Length {
			regions[last].Length = max(regions[last].Offset+regions[last].Length, span[1]) - regions[last].Offset
			continue
		}
		regions = append(regions, EraseRegion{Offset: span[0], Length: span[1] - span[0]})
	}
	return regions
}
