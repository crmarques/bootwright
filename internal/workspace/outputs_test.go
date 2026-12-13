package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAttemptOutputs(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string][]byte{"private": []byte("test private material"), "domain": []byte("example.test")}
	if err = c.SaveOutputs("step", "attempt-a", parts); err != nil {
		t.Fatal(err)
	}
	if err = c.SaveOutputs("step", "attempt-a", parts); err != nil {
		t.Fatal(err)
	}
	original := parts["private"]
	parts["private"] = []byte("new private material")
	if err = c.SaveOutputs("step", "attempt-a", parts); err == nil {
		t.Fatal("replaced a retained output")
	}
	if err = c.SaveOutputs("step", "attempt-b", parts); err != nil {
		t.Fatal(err)
	}
	first, err := c.Outputs("step", "attempt-a")
	if err != nil || !bytes.Equal(first["private"], original) {
		t.Fatal("old output lost")
	}
	if unknown, err := c.Outputs("step", "missing"); err != nil || unknown != nil {
		t.Fatal("returned another attempt")
	}
	data, err := os.ReadFile(filepath.Join(c.dir, "keyring"))
	if err != nil || bytes.Contains(data, original) || bytes.Contains(data, parts["private"]) {
		t.Fatal("plaintext keyring")
	}
}
