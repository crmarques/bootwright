package preflightlocal

import "testing"

func TestResolverRefusesUnsupportedCommandsBeforeExecution(t *testing.T) {
	for _, argv := range [][]string{nil, {"getent", "ahosts"}, {"other", "ahosts", "example.test"}, {"getent", "hosts", "example.test"}, {"getent", "ahosts", "example.test", "extra"}} {
		result, err := (Resolver{}).Read(t.Context(), argv)
		if result != nil || err == nil || err.Error() != "unsupported resolver command" {
			t.Fatalf("Read(%q) = %q, %v", argv, result, err)
		}
	}
}
