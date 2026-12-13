package v1alpha1

import (
	"strings"
	"testing"
)

func TestSecretGeneration(t *testing.T) {
	const doc = `apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: example

spec:
  type: token
  generate: {}

---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: manual

spec:
  type: token
`
	secrets, err := Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 2 || secrets[0].Spec.(*SecretSpec).Generate == nil || secrets[1].Spec.(*SecretSpec).Generate != nil {
		t.Fatal("generation must distinguish an empty mapping from omission")
	}
	for _, spec := range []string{
		`type: token
data: {}`,
		`type: token

generate:
  bytes: 15`,
		`type: usernamePassword

generate:
  authority: false`,
		`type: opaque

parts:
  - a
  - a`,
		`type: opaque

parts:
  - a

generate: {}`,
		`type: tlsCertificate

generate:
  commonName: example`,
		`type: tlsCertificate

generate:
  commonName: example
  authority: true
  issuerRef: other`,
	} {
		if _, err := Decode(namedWire(Secret, "example", spec)); err == nil {
			t.Errorf("accepted invalid declaration %s", spec)
		}
	}
}

func TestSessionGrant(t *testing.T) {
	const grant = `apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: support

spec:
  grants:
    - name: diagnostics
      subjects:
        - group: support
      targets:
        - kind: Machine
          names:
            - node
      remoteUser: lifecycle
      exec:
        commands:
          - - /usr/bin/uptime
`
	if _, err := Decode([]byte(grant)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(grant, "/usr/bin/uptime", "uptime", 1),
		strings.Replace(grant, "/usr/bin/uptime", "/usr/bin/../bin/uptime", 1),
		strings.Replace(grant, "- /usr/bin/uptime", "[]", 1),
		grant + "\n      rsh: {}\n",
		grant + "\n      rsh: null\n",
		strings.Replace(grant, "- group: support", "- group: support\n          user: null", 1),
		strings.Replace(grant, `exec:
        commands:
          - - /usr/bin/uptime`, `rsh:
        commands: []`, 1),
	} {
		if _, err := Decode([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid grant %s", invalid)
		}
	}
}
