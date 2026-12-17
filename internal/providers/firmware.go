package providers

import (
	"cmp"
	"errors"
	"math"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var firmwareUnfit = errors.New("machines.invalid: spec.hardware.firmware.biosAttributes holds a value the firmware step cannot carry")

// MACHINES-36, MACHINES-37: the pre-boot proof sets or only compares these.
func firmwareRequest(f *api.MachineFirmware) (object, error) {
	if f == nil {
		return nil, nil
	}
	request := object{"mode": cmp.Or(f.Mode, "enforce")}
	if f.SecureBoot != nil {
		request["secureBoot"] = *f.SecureBoot
	}
	names := make([]string, 0, len(f.BIOSAttributes))
	for name := range f.BIOSAttributes {
		names = append(names, name)
	}
	slices.Sort(names)
	attributes := make([]object, 0, len(names))
	for _, name := range names {
		entry := object{"name": name}
		switch v := f.BIOSAttributes[name].(type) {
		case string:
			entry["string"] = v
		case bool:
			entry["boolean"] = v
		case int:
			entry["integer"] = int64(v)
		case int64:
			entry["integer"] = v
		case uint64:
			if v > math.MaxInt64 {
				return nil, firmwareUnfit
			}
			entry["integer"] = int64(v)
		default:
			return nil, firmwareUnfit
		}
		attributes = append(attributes, entry)
	}
	if len(attributes) > 0 {
		request["biosAttributes"] = attributes
	}
	return request, nil
}
