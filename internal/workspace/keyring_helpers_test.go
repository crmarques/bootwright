package workspace

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: SECRETS-22.
func TestCurrentReadsMatchWholeKeyring(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := &api.SecretSpec{Type: "token"}
	first, err := c.Set("login", spec, "", "", []byte("synthetic-first"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := c.Set("login", spec, "", "", []byte("synthetic-second"), first, false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.Set("other", spec, "", "", []byte("synthetic-other"), "", false)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := c.Keyring()
	if err != nil {
		t.Fatal(err)
	}
	wantPins := map[string]string{}
	for name := range ring {
		wantPins[name] = ring.Current(name).ID
	}
	if !maps.Equal(wantPins, map[string]string{"login": latest, "other": other}) {
		t.Fatal("whole-keyring read changed", wantPins)
	}
	pins, err := c.CurrentPins()
	if err != nil || !maps.Equal(pins, wantPins) {
		t.Fatal("pins differ from the whole-keyring read", err, pins)
	}
	for _, name := range []string{"login", "other", "absent"} {
		v, err := c.Current(name)
		want := ring.Current(name)
		if err != nil || v.ID != want.ID || !v.Expires.Equal(want.Expires) || v.Type != want.Type || !maps.EqualFunc(v.Parts, want.Parts, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatal("version differs from the whole-keyring read", name, err)
		}
	}
	if v, _ := c.Current("absent"); v.ID != "" {
		t.Fatal("absent name resolved")
	}
	empty, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "empty", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := empty.CurrentPins(); err != nil || p == nil || len(p) != 0 {
		t.Fatal("empty keyring pins", err, p)
	}
}

// Proves: SECRETS-22.
func TestCurrentReadsFailClosed(t *testing.T) {
	c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(t.Context(), "example", nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.dir, "keyring")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Current("login"); err == nil || v.ID != "" {
		t.Fatal("tampered keyring read by Current")
	}
	if p, err := c.CurrentPins(); err == nil || p != nil {
		t.Fatal("tampered keyring read by CurrentPins")
	}
}

// Proves: SECRETS-22.
func TestAuthorityPinCodec(t *testing.T) {
	for _, tc := range []struct{ phase, old, next, pin string }{
		{"overlap", "v-old", "v-new", "overlap/v-old/v-new"},
		{"switch", "0123abcd", "4567ef01", "switch/0123abcd/4567ef01"},
	} {
		if got := EncodeAuthorityPin(tc.phase, tc.old, tc.next); got != tc.pin {
			t.Fatalf("encoded %q, want %q", got, tc.pin)
		}
		phase, old, next := AuthorityPin(tc.pin)
		if phase != tc.phase || old != tc.old || next != tc.next {
			t.Fatal("round trip", tc.pin)
		}
	}
	if phase, _, _ := AuthorityPin(EncodeAuthorityPin("retire", "a", "b")); phase != "" {
		t.Fatal("retire is not a pin phase")
	}
}
