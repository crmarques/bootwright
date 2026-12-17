package nativegate

import "testing"

type recorder struct {
	testing.TB
	fatal, skip string
}

func (r *recorder) Helper()                        {}
func (r *recorder) Fatalf(format string, a ...any) { r.fatal = format }
func (r *recorder) Skip(a ...any)                  { r.skip = "skipped" }

func TestMissing(t *testing.T) {
	t.Setenv(variable, "")
	r := &recorder{}
	Missing(r, "wheels")
	if r.skip == "" || r.fatal != "" {
		t.Fatal("fast tiers must skip", *r)
	}
	t.Setenv(variable, "1")
	r = &recorder{}
	Missing(r, "wheels")
	if r.fatal == "" || r.skip != "" {
		t.Fatal("make native must fail", *r)
	}
}
