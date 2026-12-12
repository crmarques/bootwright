package v1alpha1

import (
	"strings"
	"testing"
)

func TestSecretGeneration(t *testing.T) {
	const header = "apiVersion: bootwright.io/v1alpha1\nkind: Secret\nmetadata: {name: example}\nspec: "
	secrets, err := Decode([]byte(header + "{type: token, generate: {}}\n---\n" + strings.Replace(header, "example", "manual", 1) + "{type: token}"))
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 2 || secrets[0].Spec.(*SecretSpec).Generate == nil || secrets[1].Spec.(*SecretSpec).Generate != nil {
		t.Fatal("generation must distinguish an empty mapping from omission")
	}
	for _, spec := range []string{
		"{type: token, data: {}}",
		"{type: token, generate: {bytes: 15}}",
		"{type: usernamePassword, generate: {authority: false}}",
		"{type: opaque, parts: [a, a]}",
		"{type: opaque, parts: [a], generate: {}}",
		"{type: tlsCertificate, generate: {commonName: example}}",
		"{type: tlsCertificate, generate: {commonName: example, authority: true, issuerRef: other}}",
	} {
		if _, err := Decode([]byte(header + spec)); err == nil {
			t.Errorf("accepted invalid declaration %s", spec)
		}
	}
}

func TestSessionGrant(t *testing.T) {
	const header = `apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata: {name: support}
spec:
  grants:
  - name: diagnostics
    subjects: [{group: support}]
    targets: [{kind: Machine, names: [node]}]
    remoteUser: lifecycle
    `
	if _, err := Decode([]byte(header + "exec: {commands: [[/usr/bin/uptime]]}")); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{
		"exec: {commands: [[uptime]]}",
		"exec: {commands: [[/usr/bin/../bin/uptime]]}",
		"exec: {commands: [[]]}",
		"exec: {commands: [[/usr/bin/uptime]]}\n    rsh: {}",
		"rsh: {commands: []}",
	} {
		if _, err := Decode([]byte(header + op)); err == nil {
			t.Errorf("accepted invalid grant %s", op)
		}
	}
}
