//go:build linux && amd64

package main

import (
	"encoding"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type evidenceRoot struct {
	name string
	root reflect.Type
}

func registeredEvidenceRoots() []evidenceRoot {
	var roots []evidenceRoot
	for _, version := range append(contractVersions(), operationContractVersions()...) {
		roots = append(roots, evidenceRoot{version.implementation, version.evidence})
	}
	return append(roots, evidenceRoot{"adapter native error", reflect.TypeFor[adapterprotocol.NativeError]()})
}

var pendingRetype = map[string]string{
	"addon-instance-online-removal-v1":    "parked by owner decision",
	"addon-instance-v1":                   "parked by owner decision",
	"cluster-network-online-removal-v1":   "parked by owner decision",
	"cluster-network-v1":                  "parked by owner decision",
	"substrate-host-libvirt-v1":           "retype in progress",
	"machine-libvirt-v1":                  "retype in progress",
	"machine-vsphere-root-reset-v1":       "shares the vSphere Machine receipt pending retype",
	"machine-vsphere-v1":                  "retype in progress",
	"machine-baremetal-v1":                "retype in progress",
	"os-package-tree-v1":                  "retype in progress",
	"os-disk-discovery-v1":                "retype in progress",
	"physical-erase-v1":                   "retype in progress",
	"os-provided-update-v1":               "retype in progress",
	"os-provided-hostname-v1":             "retype in progress",
	"os-provided-registration-v1":         "retype in progress",
	"os-provided-time-v1":                 "retype in progress",
	"os-host-firewall-v1":                 "retype in progress",
	"cluster-media-agent-v1":              "retype in progress",
	"cluster-install-agent-v1":            "retype in progress",
	"mirror-files-v1":                     "retype in progress",
	"machine-hardware-v1":                 "retype in progress",
	"mirror-images-v1":                    "retype in progress",
	"mirror-release-v1":                   "retype in progress",
	"storage-ceph-core-v1":                "retype in progress",
	"storage-ceph-image-v1":               "retype in progress",
	"storage-ceph-host-v1":                "retype in progress",
	"storage-ceph-physical-retirement-v1": "retype in progress",
	"storage-ceph-smb-v1":                 "retype in progress",
	"storage-ceph-signon-v1":              "retype in progress",
	"storage-ceph-replication-v1":         "retype in progress",
	"ceph-export-v1":                      "retype in progress",
	"machine-libvirt-root-reset-v1":       "retype in progress",
	"storage-ceph-kept-teardown-v1":       "retype in progress",
	"storage-ceph-host-kept-release-v1":   "retype in progress",
}

var (
	textReader = reflect.TypeFor[encoding.TextUnmarshaler]()
	jsonReader = reflect.TypeFor[json.Unmarshaler]()
)

func checkedString(t reflect.Type) bool {
	return reflect.PointerTo(t).Implements(textReader) || reflect.PointerTo(t).Implements(jsonReader)
}

func freeTextFields(path string, t reflect.Type, visiting map[reflect.Type]bool) []string {
	switch {
	case adapterprotocol.IsHostText(reflect.Zero(t).Interface()):
		return nil
	case t == reflect.TypeFor[json.RawMessage]() || t.Kind() == reflect.Interface:
		return []string{path + " opaque " + t.String()}
	case t.Kind() == reflect.String && (t == reflect.TypeFor[string]() || !checkedString(t)):
		return []string{path + " " + t.String()}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return freeTextFields(path, t.Elem(), visiting)
	case reflect.Slice, reflect.Array:
		return freeTextFields(path+"[]", t.Elem(), visiting)
	case reflect.Map:
		return append(freeTextFields(path+"{key}", t.Key(), visiting), freeTextFields(path+"{}", t.Elem(), visiting)...)
	case reflect.Struct:
		if visiting[t] || checkedString(t) {
			return nil
		}
		visiting[t] = true
		defer delete(visiting, t)
		var found []string
		for index := range t.NumField() {
			field := t.Field(index)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "-" || !field.IsExported() {
				continue
			}
			if name == "" {
				name = field.Name
			}
			if field.Anonymous && field.Tag.Get("json") == "" {
				found = append(found, freeTextFields(path, field.Type, visiting)...)
				continue
			}
			found = append(found, freeTextFields(path+"."+name, field.Type, visiting)...)
		}
		return found
	}
	return nil
}

func TestEveryEvidenceTypeHoldsNoFreeHostText(t *testing.T) {
	t.Parallel()
	offending := map[string]bool{}
	for _, root := range registeredEvidenceRoots() {
		found := freeTextFields("", root.root, map[reflect.Type]bool{})
		_, pending := pendingRetype[root.name]
		switch {
		case len(found) != 0 && !pending:
			t.Errorf("%s holds free host text; retype each as an enum, a validated identifier or HostText:\n  %s", root.name, strings.Join(found, "\n  "))
		case len(found) != 0:
			offending[root.name] = true
		}
	}
	for name, reason := range pendingRetype {
		if !offending[name] {
			t.Errorf("%s is listed as pending (%s) and no longer offends; remove it from pendingRetype", name, reason)
		}
	}
}

func TestTheFreeTextWalkerNamesEveryPlantedOffender(t *testing.T) {
	t.Parallel()
	type unchecked string
	type nested struct {
		Names []string `json:"names"`
	}
	type planted struct {
		Plain     string                  `json:"plain"`
		List      []string                `json:"list"`
		Mapped    map[string]string       `json:"mapped"`
		Loose     unchecked               `json:"loose"`
		Elements  []nested                `json:"elements"`
		Raw       json.RawMessage         `json:"raw"`
		Any       any                     `json:"any"`
		Kept      adapterprotocol.Text    `json:"kept"`
		Hidden    string                  `json:"-"`
		Validated adapterprotocol.UID     `json:"validated"`
		Origin    *adapterprotocol.Origin `json:"origin"`
	}
	found := strings.Join(freeTextFields("", reflect.TypeFor[planted](), map[reflect.Type]bool{}), "\n")
	for _, want := range []string{".plain string", ".list[] string", ".mapped{key} string", ".mapped{} string", ".loose", ".elements[].names[] string", ".raw opaque", ".any opaque"} {
		if !strings.Contains(found, want) {
			t.Errorf("the walker missed %q in:\n%s", want, found)
		}
	}
	for _, clean := range []string{".kept", ".validated", ".origin", "Hidden"} {
		if strings.Contains(found, clean) {
			t.Errorf("the walker refused the checked field %q:\n%s", clean, found)
		}
	}
}
