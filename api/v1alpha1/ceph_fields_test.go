package v1alpha1

import (
	"os"
	"strings"
	"testing"
)

const cephExampleFile = "../../examples/cloud-platform/input-files/clusters/ceph-stretch/cluster.yaml"

func decodeCephExample(t *testing.T, edit func(string) string) (*CephClusterSpec, error) {
	t.Helper()
	b, err := os.ReadFile(cephExampleFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	edited := edit(text)
	if edited == text {
		t.Fatal("the edit changed nothing")
	}
	objects, err := Decode([]byte(edited))
	if err != nil {
		return nil, err
	}
	return objects[0].Spec.(*CephClusterSpec), nil
}

// Proves: CEPH-81
func TestCephXKeyType(t *testing.T) {
	spec, err := decodeCephExample(t, func(s string) string {
		return strings.Replace(s, "  security:\n    fips: true\n", "  security:\n    fips: true\n\n    cephx:\n      keyType: aes256k\n", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if x := spec.Security.CephX; x == nil || x.KeyType != "aes256k" {
		t.Fatal("lost the declared key type")
	}
	for _, block := range []string{"      keyType: aes\n", "      keyType: \"\"\n", "      other: x\n"} {
		if _, err := decodeCephExample(t, func(s string) string {
			return strings.Replace(s, "  security:\n    fips: true\n", "  security:\n    fips: true\n\n    cephx:\n"+block, 1)
		}); err == nil {
			t.Errorf("accepted a CephX block %q", block)
		}
	}
}
