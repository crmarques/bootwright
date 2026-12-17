// Package nativegate lets a test that needs the locked runtime wheels, helm or
// kustomize skip in a fast tier and fail under make native.
package nativegate

import (
	"os"
	"testing"
)

const variable = "BOOTWRIGHT_NATIVE"

// Required reports whether a missing tool or wheel must fail the test.
func Required() bool { return os.Getenv(variable) != "" }

// Missing ends a test whose native prerequisite is absent.
func Missing(t testing.TB, need string) {
	t.Helper()
	if Required() {
		t.Fatalf("%s is required by make native", need)
		return
	}
	t.Skip(need)
}
