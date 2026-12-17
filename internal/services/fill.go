package services

import (
	"context"
	"errors"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Writer is the login that a mirror fill pushes with. It reaches the
// Registry's endpoint alone, and only while the fill window is open.
type Writer struct{ Username, Password []byte }

// Writable reports whether the Registry can open a fill window.
func (d *Managed) Writable() bool { return d.writer != "" }

// Fill runs work while the Registry accepts the writer alone (SERVICES-65).
// The read-only configuration returns whether work succeeds, fails or the
// caller's context ends.
func (d *Managed) Fill(ctx context.Context, s plan.Step, r engine.Record, work func(Writer) error) error {
	if !d.Writable() || d.credentials == nil {
		return diagnostics.ErrContentUnavailable.Detail("the Registry declares no writer")
	}
	window := *d
	window.filling = true
	_, login, err := d.credentials(d.tls.SecretRef, d.writer)
	if err != nil {
		return err
	}
	writer := Writer{Username: login["username"], Password: login["password"]}
	if len(writer.Username) == 0 || len(writer.Password) == 0 {
		return unfit
	}
	_, err = window.invoke(ctx, s, r, "apply")
	if err == nil {
		err = work(writer)
	}
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
	defer cancel()
	_, restore := d.invoke(closing, s, r, "apply")
	return errors.Join(err, restore)
}
