package providers

import (
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/workspace"
)

func TestControllerReview(t *testing.T) {
	now := time.Now().UTC()
	p := &workspace.Point{ID: "point", Owner: "owner", Activation: "activation", Created: now.Add(-time.Hour)}
	proof := ControllerReview{Owner: p.Owner, Point: p.ID, Activation: p.Activation, Controller: "host", Mode: "fenced", Evidence: strings.Repeat("a", 64), Checked: now, Expires: now.Add(time.Minute)}
	if !proof.valid(p, "host", now) || proof.valid(p, "other", now) || proof.valid(p, "host", proof.Expires) {
		t.Fatal("controller/time check")
	}
	for _, mutate := range []func(*ControllerReview){
		func(r *ControllerReview) { r.Owner = "other" }, func(r *ControllerReview) { r.Point = "another" },
		func(r *ControllerReview) { r.Activation = "old" }, func(r *ControllerReview) { r.Mode = "unknown" },
		func(r *ControllerReview) { r.Checked = now.Add(time.Second) }, func(r *ControllerReview) { r.Evidence = "missing" },
		func(r *ControllerReview) { r.Expires = now.Add(time.Hour) },
	} {
		r := proof
		mutate(&r)
		if r.valid(p, "host", now) {
			t.Fatal("accepted unrelated or stale approval")
		}
	}
}
