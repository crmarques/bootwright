package lifecycle

import (
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

func TestAnUnparseableMachineHostKeyRefusesNamingOnlyItsMachine(t *testing.T) {
	t.Parallel()
	secret := "not-a-key-secret-bytes"
	for _, pin := range []machineHostPin{
		{machine: "storage", ref: "storage-host-key"},
		{machine: "storage", ref: "storage-known-hosts", address: "192.0.2.10", port: 22},
	} {
		err := comparedMachineKeys{}.compare([]machineHostPin{pin}, func(machineHostPin) ([]byte, bool) { return []byte(secret), true })
		found := diagnostics.Of(err)
		if len(found) != 1 || found[0].Code != planHostKeyUnbound.Code {
			t.Fatalf("%+v: compare = %v", pin, err)
		}
		if text := found[0].Message + " " + found[0].Remediation; !strings.Contains(text, "Machine/storage") || strings.Contains(text, secret) {
			t.Errorf("%+v: the refusal must name the Machine and never its key bytes: %q", pin, text)
		}
	}
}
