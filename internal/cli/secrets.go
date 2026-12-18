package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) generate(ctx context.Context) error {
	var names []string
	if c.name != "" {
		for _, n := range strings.Split(c.name, ",") {
			if n == "" || strings.ContainsAny(n, " \t\n") || slices.Contains(names, n) {
				return invalid("invalid Secret names")
			}
			names = append(names, n)
		}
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
	if c.selector != "" {
		names, err = labelNames(b.Objects, api.Secret, c.selector, false)
		if err != nil {
			return err
		}
	}
	changes, err := active.GenerateContext(ctx, b.Objects, names, c.renew, true)
	if err != nil {
		return err
	}
	c.result = map[string]any{"commit": head, "generate": changes}
	if len(changes) == 0 {
		return nil
	}
	if err = c.authorize(c.result); err != nil || c.dry {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := active.Head(ctx)
	if err != nil {
		return err
	}
	if current != head {
		return errors.New("blueprint changed during review")
	}
	_, err = active.GenerateContext(ctx, b.Objects, names, c.renew, false)
	return err
}

func expiryFields(row map[string]any, v workspace.Version, now time.Time) {
	if v.ID == "" {
		return
	}
	if v.Expires.IsZero() {
		row["expiry"] = "unknown"
		return
	}
	row["expires"] = v.Expires
	switch {
	case v.Expired(now):
		row["expiry"] = "expired"
	case v.ExpiresSoon(now):
		row["expiry"] = "expires-soon"
	default:
		row["expiry"] = "unexpired"
	}
}

func (c *command) describeSecret(ctx context.Context) error {
	b, _, err := c.load(ctx)
	if err != nil {
		return err
	}
	name, spec, err := c.secretSpec(b.Objects)
	if err != nil {
		return err
	}
	a, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	ring, err := a.Keyring()
	if err != nil {
		return err
	}
	consumers := []string{}
	for id, refs := range b.Needs {
		if slices.Contains(refs, "Secret/"+name) {
			consumers = append(consumers, id)
		}
	}
	slices.Sort(consumers)
	versions := []map[string]any{}
	now := time.Now()
	for _, v := range ring[name] {
		row := map[string]any{"id": v.ID, "type": v.Type, "current": v.ID == ring.Current(name).ID}
		expiryFields(row, v, now)
		versions = append(versions, row)
	}
	c.result = map[string]any{"name": name, "type": spec.Type, "consumers": consumers, "versions": versions}
	return nil
}

func (c *command) rotateSecret(ctx context.Context) error {
	b, _, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, o := range b.Objects {
		if server, ok := o.Spec.(*api.GitServerSpec); ok && server.Managed != nil && server.Managed.ManagementTokenRef == c.name {
			c.rotationSecret, c.name, c.lifecycle = c.name, "", "apply"
			return c.apply(ctx)
		}
	}
	return invalid("select a managed GitServer management credential with --name")
}

func (c *command) listSecrets(ctx context.Context) error {
	b, _, err := c.load(ctx)
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	ring, err := active.Keyring()
	if err != nil {
		return err
	}
	now := time.Now()
	list := []map[string]any{}
	if c.produced {
		names := slices.Sorted(maps.Keys(ring))
		rows := make([]map[string]any, len(names))
		err = parallel.Each(ctx, len(names), func(_ context.Context, i int) error {
			name := names[i]
			prefix, rest, _ := strings.Cut(name, "/")
			object, _, ok := strings.Cut(rest, "/")
			if !ok || prefix == "outputs" {
				return nil
			}
			v := ring.Current(name)
			row := map[string]any{"object": prefix + "/" + object, "parts": slices.Sorted(maps.Keys(v.Parts)), "version": v.ID}
			expiryFields(row, v, now)
			rows[i] = row
			return nil
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row != nil {
				list = append(list, row)
			}
		}
		c.result = map[string]any{"produced": list}
		return nil
	}
	state, err := active.Records()
	if err != nil {
		return err
	}
	waiting := providers.PendingOwners(b, state, ring)
	used := map[string]bool{}
	for _, refs := range b.Needs {
		for _, ref := range refs {
			used[ref] = true
		}
	}
	var secrets []api.Object
	for _, o := range b.Objects {
		if o.Kind == api.Secret {
			secrets = append(secrets, o)
		}
	}
	list = make([]map[string]any, len(secrets))
	err = parallel.Each(ctx, len(secrets), func(_ context.Context, i int) error {
		o := secrets[i]
		spec := o.Spec.(*api.SecretSpec)
		status := "missing"
		v := ring.Current(o.Metadata.Name)
		if v.ID != "" {
			status = "present"
		} else if slices.Contains(waiting, o.Metadata.Name) {
			status = "waiting"
		}
		if !used[o.Identity()] {
			status = "unused"
		}
		row := map[string]any{"name": o.Metadata.Name, "type": spec.Type, "status": status, "parts": slices.Sorted(maps.Keys(v.Parts))}
		expiryFields(row, v, now)
		list[i] = row
		return nil
	})
	if err != nil {
		return err
	}
	c.result = map[string]any{"secrets": list}
	return nil
}

func (c *command) setSecret(ctx context.Context) error {
	if (c.name == "") == (c.of == "") {
		return invalid("select --name or --of")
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
	name, spec, err := c.secretSpec(b.Objects)
	if err != nil {
		return err
	}
	var data []byte
	if c.file != "" {
		data, err = c.Reader.ReadPrivate(ctx, c.file)
		if err != nil {
			return errors.New("secrets.value-invalid: cannot read owner-only file")
		}
	} else {
		if c.In == nil {
			return invalid("provide a private file or standard input")
		}
		if err = c.refuseLoggedInput(ctx, "the value on standard input. Use --from-file"); err != nil {
			return err
		}
		data, err = io.ReadAll(io.LimitReader(c.In, desiredstate.MaxFileBytes+1))
		if err != nil || len(data) > desiredstate.MaxFileBytes {
			return errors.New("secrets.value-invalid")
		}
	}
	defer clear(data)
	set := active.Set
	if login, err := c.pendingLogin(ctx, active, name); err != nil {
		return err
	} else if login {
		set = active.SetAccessLogin
	}
	prior, err := set(name, spec, c.part, c.expires, data, "", true)
	if err != nil {
		return err
	}
	if err = c.authorize(map[string]string{"set": name, "commit": head}); err != nil || c.dry {
		return err
	}
	current, err := active.Head(ctx)
	if err != nil {
		return err
	}
	if current != head {
		return errors.New("blueprint changed during review")
	}
	_, err = set(name, spec, c.part, c.expires, data, prior, false)
	c.result = map[string]string{"name": name, "status": "present"}
	return err
}

// SECRETS-71: judge the login by the unfinished plan and its pinned commit,
// never by a newer blueprint.
func (c *command) pendingLogin(ctx context.Context, active workspace.Context, name string) (bool, error) {
	state, err := active.Records()
	if err != nil || c.name == "" || state.Last == nil || state.Last.Complete || state.Last.Plan == nil {
		return false, err
	}
	files, err := active.Files(ctx, state.Last.Commit)
	if err != nil {
		return false, err
	}
	packages, err := c.Store.PackagesContext(ctx)
	if err != nil {
		return false, err
	}
	pinned, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return false, err
	}
	return providers.AccessLogin(pinned.Objects, pinned.Needs, state.Last.Plan, name), nil
}

func (c *command) secretSpec(objects []api.Object) (string, *api.SecretSpec, error) {
	for _, o := range objects {
		if o.Kind == api.Secret && c.name == o.Metadata.Name {
			return c.name, o.Spec.(*api.SecretSpec), nil
		}
		if c.of != o.Identity() {
			continue
		}
		contract, _ := plan.Contract(o.Kind)
		parts := contract.SettableParts()
		if spec, ok := o.Spec.(*api.MachineSpec); ok && spec.OS.Install == nil {
			parts = nil
		}
		if len(parts) == 1 && c.part == "" {
			c.part = parts[0]
		}
		if !slices.Contains(parts, c.part) {
			return "", nil, invalid("expected a produced part of the selected object")
		}
		// Produced parts can be recovered independently, one opaque value at a time.
		return c.of + "/" + c.part, &api.SecretSpec{Type: "opaque", Parts: []string{c.part}}, nil
	}
	return "", nil, errors.New("cli.unknown-object: undeclared credential")
}

func (c *command) showSecret(ctx context.Context) error {
	if (c.name == "") == (c.of == "") || c.part == "" {
		return invalid("select --name or --of and --part")
	}
	if c.outputFile == "" {
		if err := c.refuseLoggedOutput(ctx); err != nil {
			return err
		}
	}
	b, _, err := c.load(ctx)
	if err != nil {
		return err
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	name, spec, err := c.secretSpec(b.Objects)
	if err != nil {
		return err
	}
	data, err := active.Reveal(name, c.part, spec.Type)
	if err != nil {
		return err
	}
	defer clear(data)
	if c.outputFile != "" {
		if err = c.Writer.File(ctx, c.outputFile, data); err != nil {
			return outputError(err)
		}
		c.result = map[string]string{"part": c.part, "file": c.outputFile}
		return nil
	}
	if c.output == "text" {
		if _, err = c.Out.Write(data); err != nil {
			return errors.New("credential output failed")
		}
		c.path = ""
		return nil
	}
	content, encoding := string(data), "utf-8"
	if !utf8.Valid(data) {
		content, encoding = base64.StdEncoding.EncodeToString(data), "base64"
	}
	c.result = map[string]string{"content": content, "encoding": encoding}
	return nil
}
