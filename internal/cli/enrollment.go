package cli

import (
	"bytes"
	"context"
	"errors"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/providers"
)

func enrollmentCommand(context, name string) string {
	return "bootwright secret enroll --context " + context + " --name " + name + " --user <user-id> --from-file <admin-token-file> --dry-run"
}

func (c *command) enrollmentNote(names []string) {
	if len(names) == 0 {
		return
	}
	note := diagnostic{Class: "note", Code: "git.enrollment-required", Message: "This phase installs the Git service and its prerequisites only. After installation, enroll the Owner credential and repeat apply."}
	if c.dry {
		note.Next = enrollmentCommand(c.context, names[0])
	} else {
		result := c.result.(map[string]any)
		result["pendingEnrollment"] = names
		result["next"] = enrollmentCommand(c.context, names[0])
	}
	c.notes = append(c.notes, note)
}

func (c *command) enrollSecret(ctx context.Context) error {
	user, err := strconv.ParseInt(c.user, 10, 64)
	if err != nil || user <= 0 || strconv.FormatInt(user, 10) != c.user {
		return invalid("use the numeric ID of the dedicated account for --user")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	b, head, err := c.load(ctx)
	if err != nil {
		return err
	}
	review, _, err := providers.PrepareEnrollment(active, b, head, c.name, user)
	if err != nil {
		return err
	}
	effects := []map[string]any{{"class": "access", "object": review.Server, "url": review.URL, "user": user, "secret": c.name, "expires": review.Expires, "tokenName": review.Marker, "trustVersion": review.Trust}}
	if err = c.sensitive(active.ID, c.name, nil, map[string]string{api.Blueprint: head}, effects, map[string]any{}); err != nil || c.dry {
		return err
	}
	raw, err := c.Reader.ReadPrivate(ctx, c.file)
	if err != nil {
		return errors.New("secrets.value-invalid: cannot read owner-only file")
	}
	defer clear(raw)
	admin := bytes.TrimSpace(raw)
	if len(admin) == 0 || bytes.ContainsAny(admin, " \t\r\n") {
		return errors.New("secrets.value-invalid: expected one temporary administrator API token")
	}
	err = active.EnrollToken(c.name, review.Marker, review.Expires, func(reserve func() error) ([]byte, error) {
		current, err := active.Head(ctx)
		if err != nil || current != head {
			return nil, errors.New("blueprint changed during review")
		}
		fresh, issuer, err := providers.PrepareEnrollment(active, b, head, c.name, user)
		if err != nil {
			return nil, err
		}
		if fresh != review {
			return nil, errors.New("installation changed during review")
		}
		return issuer(string(admin)).IssueOwner(ctx, user, review.Expires, reserve)
	})
	if err != nil {
		return err
	}
	c.result = map[string]string{"name": c.name, "status": "present", "expires": review.Expires, "next": "Revoke the temporary administrator token and run bootwright apply --context " + active.Name + " --dry-run"}
	return nil
}
