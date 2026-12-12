package v1alpha1

import (
	"strings"
	"testing"
)

// PACKAGES-2, PACKAGES-5. All references below resolve within one descriptor.
func TestAddonReferences(t *testing.T) {
	const descriptor = `apiVersion: bootwright.io/v1alpha1
kind: Addon
metadata:
  name: example

spec:
  version: "1"

  target:
    kind: OpenShiftCluster

  inputs:
    values:
      - name: csv
        type: string

      - name: catalog
        type: string

    objects:
      - name: host
        kind: Machine

    secrets:
      - name: key
        type: token

  requires:
    - capability: prepared
      onInput: host

  flow:
    - name: install

      k8s:
        path: k8s/install

        values:
          - csv
          - catalog

      approve:
        - namespace: demo
          subscription: example

          expect:
            startingCSV: csv
            catalogSource: catalog

    - name: issue

      ansible:
        playbook: ansible/issue.yaml
        observe: ansible/read.yaml
        retry: manual

        hosts:
          - group: server
            inputRef: host

        secrets:
          - key

        outputs:
          - name: result
            secret: true

          - name: expiry
            expiryOf: key

    - name: place

      placeSecrets:
        - namespace: demo
          name: example

          fromStep:
            stepRef: issue
            outputRef: result

  delivers:
    - capability: configured

      outputs:
        - name: expiration

          fromStep:
            stepRef: issue
            outputRef: expiry
`
	docs, err := Decode([]byte(descriptor))
	if err != nil {
		t.Fatal(err)
	}
	t.Run("placement before producer", func(t *testing.T) {
		addon := docs[0].Spec.(*AddonSpec)
		addon.Flow[1], addon.Flow[2] = addon.Flow[2], addon.Flow[1]
		if err := addon.validate(); err == nil || !strings.Contains(err.Error(), "earlier step") {
			t.Fatalf("expected a forward reference error, got %v", err)
		}
	})
	for _, tc := range []struct{ name, before, after, want string }{
		{"duplicate across groups", "name: key", "name: csv", "unique across groups"},
		{"unknown input", "- catalog", "- catalog\n          - missing", "undeclared input"},
		{"wrong group", "- key", "- host", "wrong input group"},
		{"dual use", "- key", "- key\n\n        values:\n          - csv", "both Git and Bootwright"},
		{"unknown approval", "startingCSV: csv", "startingCSV: other", "approval must use"},
		{"wrong dependency", "onInput: host", "onInput: key", "object input"},
		{"wrong host", "inputRef: host", "inputRef: key", "host selection"},
		{"duplicate output", "name: expiry", "name: result", "step output names"},
		{"unknown expiry", "expiryOf: key", "expiryOf: other", "expiryOf"},
		{"nonsecret placement", "secret: true", "secret: false", "secret output of an earlier step"},
		{"unknown capability output", "outputRef: expiry", "outputRef: other", "unknown step output"},
		{"Git input exported", `name: expiration

          fromStep:
            stepRef: issue
            outputRef: expiry`, "name: expiration\n          inputRef: catalog", "outside Git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(strings.Replace(descriptor, tc.before, tc.after, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestAddonRequiredOutputs(t *testing.T) {
	for _, tc := range []struct{ pkg, field, expected string }{
		{"openshift-gitops", "namespace", "gitOpsEngine requires"},
		{"gitlab", "trustBundle", "gitServer requires"},
		{"gitlab", "readCredentials", "Git credentials require"},
	} {
		t.Run(tc.pkg+"/"+tc.field, func(t *testing.T) {
			docs, err := Decode(readFixture(t, "../../addons/"+tc.pkg+"/addon.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			addon := docs[0].Spec.(*AddonSpec)
			for i, out := range addon.Delivers[0].Outputs {
				if out.Name == tc.field {
					if tc.field == "readCredentials" {
						literal := "inline"
						addon.Delivers[0].Outputs[i] = CapabilityOutput{Name: tc.field, Value: &literal}
					} else {
						addon.Delivers[0].Outputs[i].Name = "other"
					}
				}
			}
			if err := addon.validate(); err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Fatalf("want %q, got %v", tc.expected, err)
			}
		})
	}
}
