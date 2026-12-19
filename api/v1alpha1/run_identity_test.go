package v1alpha1

import "testing"

// Proves: BINDINGS-4
func TestBindingRenamePreservesRun(t *testing.T) {
	objects, packages := exampleDocuments(t)
	ids := func(name string) map[string]string {
		d, err := ResolveDependencies(objects, packages)
		if err != nil {
			t.Fatal(err)
		}
		result := map[string]string{}
		for _, b := range d.Bindings {
			if b.BindingRef != name {
				continue
			}
			r := d.Runs[b.ID()]
			if r.Package.Repeatable != nil && *r.Package.Repeatable {
				t.Fatal("fixture needs a non-repeatable package")
			}
			result[r.Target.Identity()] = b.ID()
		}
		return result
	}
	before := ids("ceph-tuning")
	for i, o := range objects {
		if o.Identity() == "AddonBinding/ceph-tuning" {
			objects[i].Metadata.Name = "renamed"
		}
	}
	after := ids("renamed")
	if len(before) == 0 || len(before) != len(after) {
		t.Fatal("different targets")
	}
	changed := 0
	for key, id := range before {
		if after[key] == "" {
			t.Fatal("lost target")
		}
		if id != after[key] {
			changed++
		}
	}
	if changed > 0 {
		t.Errorf("rename changed %d of %d run IDs", changed, len(before))
	}
}
