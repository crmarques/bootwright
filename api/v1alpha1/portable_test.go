package v1alpha1

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Proves: INPUT-27, INPUT-26, OBJECTS-24
func TestPortableAdmission(t *testing.T) {
	_, packages := exampleDocuments(t)
	files := exampleInputs(t, "cloud-platform/input-files")
	b, err := Admit(files, packages, AdmissionChecks{})
	if err != nil {
		t.Fatal(err)
	}
	portable, err := b.Portable()
	if err != nil {
		t.Fatal(err)
	}
	exported := map[string][]byte{}
	for _, o := range portable {
		data, err := o.YAML()
		if err != nil {
			t.Fatal(err)
		}
		exported[o.Identity()+".yaml"] = data
	}
	again, err := Admit(exported, packages, AdmissionChecks{})
	if err != nil || !reflect.DeepEqual(b.Objects, again.Objects) || !reflect.DeepEqual(b.Bindings, again.Bindings) {
		t.Fatal("changed effective intent", err)
	}
	const id = "MachineInstallProfile/rhel-ceph-node"
	if origin, ok := again.Origin(id, "spec.egressProfileRef"); !ok || !origin.Suppressed {
		t.Fatal("lost explicit suppression")
	}
	path := b.File(id)
	changed, err := b.EditSource(path, func(data []byte) ([]byte, error) { return append(data, []byte("# edited\n")...), nil })
	if err != nil || !bytes.Equal(b.Source(path), files[path]) || !bytes.HasPrefix(changed[path], files[path]) {
		t.Fatal("source unexpectedly changed", err)
	}
}

// Proves: BINDINGS-8, BINDINGS-9, INPUT-9, INPUT-11
func TestDormantInputs(t *testing.T) {
	objects, packages := exampleDocuments(t)
	idx := objectIndex(objects)
	a := idx["AddonBinding/ceph-tuning"].Spec.(*AddonBindingSpec)
	a.Targets.Selector.MatchLabels["role"] = "absent"
	if err := ValidateBlueprint(objects, packages); err != nil {
		t.Fatal(err)
	}
	a.Inputs.Values["typo"] = true
	a.Overrides = []BindingOverride{{Targets: Selection{Selector: a.Targets.Selector}, Inputs: BindingInputs{Values: map[string]any{"profile": 42}}}}
	idx["Machine/ceph-dc1-01"].Spec.(*MachineSpec).SiteRef = "absent"
	err := ValidateBlueprint(objects, packages)
	var issue *InputIssue
	if !errors.As(err, &issue) || strings.Count(err.Error(), "mistyped") != 2 || !strings.Contains(err.Error(), "Environment site") {
		t.Fatal(err)
	}
	delete(a.Inputs.Values, "typo")
	a.Overrides = nil
	a.Inputs.Secrets = map[string]string{"unknown": "missing"}
	if err := ValidateBlueprint(objects, packages); err == nil || !strings.Contains(err.Error(), "no matching Secret") {
		t.Fatal(err)
	}
}
