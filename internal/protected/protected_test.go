package protected

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type probe struct {
	Context string     `json:"context"`
	Subject string     `json:"subject"`
	Checked time.Time  `json:"checked"`
	Expires *time.Time `json:"expires,omitempty"`
}

func write(t *testing.T, file string, doc any, mode os.FileMode) {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
}

// Proves: SAFETY-49, SAFETY-50, SAFETY-51.
func TestEveryKindAdmitsOnlyItsContract(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, k := range Kinds {
		t.Run(k.Dir+"/"+k.Sub, func(t *testing.T) {
			Sandbox(t)
			file := k.Path("ctx-a", "subject")
			valid := func() map[string]any {
				doc := map[string]any{"context": "ctx-a", "subject": "s", "checked": now.Add(-time.Minute)}
				if !k.Lasting {
					doc["expires"] = now.Add(k.lifetime() - time.Minute)
				}
				return doc
			}
			admit := func(at time.Time) (Admission, error) {
				var p probe
				return k.Admit(file, "ctx-a", at, &p, func() bool { return p.Subject == "s" })
			}
			for _, tc := range []struct {
				name  string
				edit  func(map[string]any)
				mode  os.FileMode
				want  error
				later time.Duration
			}{
				{"missing context", func(d map[string]any) { delete(d, "context") }, 0o600, ErrContext, 0},
				{"other context", func(d map[string]any) { d["context"] = "ctx-b" }, 0o600, ErrContext, 0},
				{"missing checked", func(d map[string]any) { delete(d, "checked") }, 0o600, ErrTime, 0},
				{"future checked", func(d map[string]any) { d["checked"] = now.Add(time.Minute) }, 0o600, ErrTime, 0},
				{"unknown member", func(d map[string]any) { d["password"] = "x" }, 0o600, ErrInvalid, 0},
				{"other subject", func(d map[string]any) { d["subject"] = "t" }, 0o600, ErrSubject, 0},
				{"group writable", func(map[string]any) {}, 0o620, ErrMissing, 0},
			} {
				doc := valid()
				tc.edit(doc)
				write(t, file, doc, tc.mode)
				if _, err := admit(now.Add(tc.later)); !errors.Is(err, tc.want) {
					t.Fatal(tc.name, err)
				}
			}
			if !k.Lasting {
				doc := valid()
				doc["expires"] = now.Add(k.lifetime())
				write(t, file, doc, 0o600)
				if _, err := admit(now); !errors.Is(err, ErrTime) {
					t.Fatal("outlives its lifetime", err)
				}
				doc = valid()
				delete(doc, "expires")
				write(t, file, doc, 0o600)
				if _, err := admit(now); !errors.Is(err, ErrTime) {
					t.Fatal("missing expires", err)
				}
				write(t, file, valid(), 0o600)
				if _, err := admit(now.Add(k.lifetime())); !errors.Is(err, ErrExpired) {
					t.Fatal("expired", err)
				}
			}
			write(t, file, valid(), 0o600)
			a, err := admit(now)
			if err != nil || len(a.SHA256) != 64 {
				t.Fatal("valid file", err)
			}
			if err = a.Recheck(); err != nil {
				t.Fatal("unchanged recheck", err)
			}
			doc := valid()
			doc["checked"] = now.Add(-2 * time.Minute)
			write(t, file, doc, 0o600)
			if err = a.Recheck(); !errors.Is(err, ErrChanged) {
				t.Fatal("changed after admission", err)
			}
			if err = os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err = a.Recheck(); !errors.Is(err, ErrMissing) {
				t.Fatal("removed after admission", err)
			}
		})
	}
}

// Proves: SAFETY-51.
func TestRecheckIgnoresExpiry(t *testing.T) {
	Sandbox(t)
	now := time.Now().UTC()
	file := Reviews.Path("ctx-a", "blueprint")
	write(t, file, map[string]any{"context": "ctx-a", "subject": "s", "checked": now, "expires": now.Add(time.Second)}, 0o600)
	var p probe
	a, err := Reviews.Admit(file, "ctx-a", now, &p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Reviews.Admit(file, "ctx-a", now.Add(time.Hour), &p, nil); !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
	if err = a.Recheck(); err != nil {
		t.Fatal("expiry stopped a recheck", err)
	}
}

// Proves: SAFETY-49.
func TestUnsafePaths(t *testing.T) {
	dir := Sandbox(t)
	for _, bad := range [][2]string{{"..", "x"}, {"ctx", "../x"}, {"ctx", "a/b"}, {"", "x"}} {
		if got := Reviews.Path(bad[0], bad[1]); got != "" {
			t.Fatal("unsafe path", got)
		}
	}
	if got := Reconstruction.Path("ctx-a", ""); got != filepath.Join(dir, "reconstruction", "ctx-a.json") {
		t.Fatal(got)
	}
	if got := ClusterRetirements.Path("ctx-a", "h"); got != filepath.Join(dir, "retirements", "ctx-a", "cluster", "h.json") {
		t.Fatal(got)
	}
	target := filepath.Join(dir, "real.json")
	now := time.Now().UTC()
	write(t, target, map[string]any{"context": "ctx-a", "checked": now, "expires": now.Add(time.Minute)}, 0o600)
	link := Reviews.Path("ctx-a", "linked")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	var p probe
	if _, err := Reviews.Admit(link, "ctx-a", now, &p, nil); !errors.Is(err, ErrMissing) {
		t.Fatal("followed a symbolic link", err)
	}
	if err := os.WriteFile(Reviews.Path("ctx-a", "trailing"), []byte(`{"context":"ctx-a"} {}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reviews.Admit(Reviews.Path("ctx-a", "trailing"), "ctx-a", now, &p, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("trailing data", err)
	}
	if err := os.WriteFile(Reviews.Path("ctx-a", "large"), []byte(strings.Repeat(" ", maxSize+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reviews.Admit(Reviews.Path("ctx-a", "large"), "ctx-a", now, &p, nil); !errors.Is(err, ErrMissing) {
		t.Fatal("oversized file", err)
	}
}

// Proves: SAFETY-54.
func TestAdministratorInput(t *testing.T) {
	dir := Sandbox(t)
	var out struct {
		Downloads map[string]string `json:"downloads"`
	}
	if err := Input("tools.json", &out); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("absent input", err)
	}
	write(t, filepath.Join(dir, "tools.json"), map[string]any{"downloads": map[string]string{"a": "b"}}, 0o600)
	if err := Input("tools.json", &out); err != nil || out.Downloads["a"] != "b" {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "tools.json"), map[string]any{"other": 1}, 0o600)
	if err := Input("tools.json", &out); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown member", err)
	}
	write(t, filepath.Join(dir, "tools.json"), map[string]any{}, 0o602)
	if err := Input("tools.json", &out); !errors.Is(err, ErrMissing) {
		t.Fatal("writable input", err)
	}
}
