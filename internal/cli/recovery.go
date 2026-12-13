package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) terminal() bool {
	f, ok := c.In.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func (c *command) password() ([]byte, error) {
	if c.In == nil {
		return nil, errors.New("backup passphrase required")
	}
	if c.terminal() {
		fmt.Fprint(c.Err, "Backup passphrase: ")
		pass, err := term.ReadPassword(int(c.In.(*os.File).Fd()))
		fmt.Fprintln(c.Err)
		return pass, err
	}
	data, err := io.ReadAll(io.LimitReader(c.In, 4097))
	pass := bytes.TrimSuffix(bytes.TrimSuffix(data, []byte("\n")), []byte("\r"))
	if err != nil || len(data) > 4096 || len(pass) == 0 || bytes.ContainsAny(pass, "\r\n") {
		clear(data)
		return nil, errors.New("provide a single nonempty passphrase on standard input")
	}
	return pass, nil
}

func (c *command) backup(ctx context.Context) error {
	if c.outputFile == "" {
		return invalid("--output-file required")
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	pass, err := c.password()
	if err != nil {
		return err
	}
	defer clear(pass)
	var evidence workspace.Evidence
	if c.evidence != "" {
		data, err := c.Reader.ReadFile(ctx, c.evidence, desiredstate.MaxFileBytes)
		if err != nil {
			return err
		}
		evidence, err = workspace.ParseEvidence(data, func(path string) ([]byte, error) { return c.Reader.ReadFile(ctx, path, desiredstate.MaxAllFileBytes) })
		if err != nil {
			return err
		}
	}
	p, err := c.Store.WriteBackup(ctx, active, pass, evidence, func(data []byte) error { return c.Writer.File(ctx, c.outputFile, data) })
	if err != nil {
		return err
	}
	c.result = map[string]any{"point": p, "independentlyVerified": false}
	return nil
}

func (c *command) sensitive(owner, scope string, p *workspace.Point, effects []map[string]any, preview map[string]any) error {
	plan := map[string]any{"context": owner, "command": c.path, "scope": scope, "effects": effects}
	if p != nil {
		plan["point"] = p.ID
		preview["point"] = p
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(data))[:12]
	if view, ok := preview["plan"].(*reviewPlan); ok {
		effects = slices.Clone(effects)
		for i, effect := range effects {
			effect = maps.Clone(effect)
			effects[i] = effect
			if subject, ok := effect["object"].(string); ok {
				if kind, name, found := strings.Cut(subject, "/"); found {
					effect["kind"], effect["name"] = kind, name
				}
			}
		}
		view.Effects = effects
	} else {
		preview["effects"] = effects
	}
	c.operationInfo = &operationInfo{AcceptanceID: id}
	if p != nil {
		c.operationInfo.RecoveryPoint = p.ID
	}
	if c.output == "text" {
		preview["acceptanceId"] = id
	}
	c.result = preview
	if c.dry {
		return nil
	}
	if c.accept != "" {
		if c.accept != id {
			return errors.New("safety.acceptance-required")
		}
		return nil
	}
	if c.output != "text" || !c.terminal() {
		return errors.New("safety.acceptance-required: review --dry-run and provide --accept")
	}
	if err = writeYAML(c.Out, preview); err != nil {
		return err
	}
	fmt.Fprint(c.Err, "Enter the acceptance id to proceed: ")
	var answer string
	if _, err = fmt.Fscanln(c.In, &answer); err != nil || answer != id {
		return errors.New("cli.not-confirmed")
	}
	return nil
}

func (c *command) restore(ctx context.Context) error {
	if c.file == "" {
		return invalid("--from-file required")
	}
	data, err := c.Reader.ReadFile(ctx, c.file, desiredstate.MaxAllFileBytes)
	if err != nil {
		return err
	}
	pass, err := c.password()
	if err != nil {
		return err
	}
	defer clear(pass)
	inspect := c.Store.InspectBackup
	if c.replace {
		inspect = c.Store.InspectReplacement
	}
	restore, err := inspect(ctx, data, pass)
	if err != nil {
		return err
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		return errors.New("state.recovery-incomplete: unknown destination")
	}
	p := restore.Point()
	effects := []map[string]any{{"class": "trust", "object": p.Name, "identity": p.Owner, "archiveSHA256": fmt.Sprintf("%x", sha256.Sum256(data)), "controller": host, "requires": "Previous controller fenced or rehearsal fully isolated"}}
	if replacement := restore.Replacement(); replacement != nil {
		effects = append(effects, map[string]any{"class": "data-loss", "object": p.Name, "replacement": replacement})
	}
	if err = c.sensitive(p.Owner, p.Name, &p, effects, map[string]any{}); err != nil || c.dry {
		return err
	}
	restored, err := restore.Activate(ctx)
	if err != nil {
		return err
	}
	c.result = map[string]any{"context": restored, "recoveryRequired": p.ID}
	return nil
}

func (c *command) rotateKey(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	if _, err = active.Keyring(); err != nil {
		return err
	}
	if err = c.authorize(map[string]any{"context": active, "action": "rotate-key"}); err != nil || c.dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return active.RotateKey()
}
