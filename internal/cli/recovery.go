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

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) checkController(point *workspace.Point) error {
	if point == nil {
		return nil
	}
	review := c.reviewController
	if review == nil {
		review = providers.ReviewController
	}
	evidence, err := review(point)
	if err != nil {
		return err
	}
	if c.isolation != nil && *c.isolation != evidence {
		return diagnostics.ErrRecoveryIncomplete.Detail("controller isolation evidence changed during review")
	}
	c.isolation = &evidence
	return nil
}

func (c *command) terminal() bool {
	return c.output == "text" && isTTY(c.In) && isTTY(c.Out)
}

func (c *command) password() ([]byte, error) {
	if c.In == nil {
		return nil, errors.New("backup passphrase required")
	}
	if isTTY(c.In) && !c.terminal() {
		return nil, invalid("pipe the backup passphrase on standard input when output is redirected or structured")
	}
	if c.terminal() {
		fmt.Fprint(c.Err, "  Backup passphrase: ")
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

func (c *command) exportGit(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	hash, err := active.ExportPublished(ctx, c.name, c.synced, func(data []byte) error { return c.Writer.File(ctx, c.outputFile, data) })
	if err != nil {
		return err
	}
	c.result = map[string]any{"repository": c.name, "commit": hash, "outputFile": c.outputFile}
	return nil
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
	p, err := c.Store.WriteBackup(ctx, active, pass, evidence, providers.ObserveBackup, func(data []byte) error { return c.Writer.File(ctx, c.outputFile, data) })
	if err != nil {
		return err
	}
	c.result = map[string]any{"point": p, "independentlyVerified": false}
	return nil
}

// SAFETY-19, SAFETY-47, SAFETY-48. The id covers the pins, so a merged
// commit invalidates an earlier --accept. A plan without sensitive effects
// shows an id only when the command takes --accept (SAFETY-47).
func (c *command) sensitive(owner, scope string, p *workspace.Point, pins map[string]string, effects []map[string]any, preview map[string]any) error {
	selected := c.disposition
	if p != nil {
		selected = p.ID
	}
	var repositories [][2]string
	for _, name := range slices.Sorted(maps.Keys(pins)) {
		if name != api.Blueprint {
			repositories = append(repositories, [2]string{name, pins[name]})
		}
	}
	plan := [][2]any{{"context", owner}, {"command", c.path}, {"scope", scope}, {"withBindings", c.bindings}, {"selected", selected},
		{"blueprint", pins[api.Blueprint]}, {"repositories", repositories}}
	if c.expectedOperation != "" {
		plan = append(plan, [2]any{"operationId", c.expectedOperation})
	}
	if tools, ok := preview["tools"]; ok {
		plan = append(plan, [2]any{"tools", tools})
	}
	if closed, ok := preview["supersedes"]; ok {
		plan = append(plan, [2]any{"supersedes", closed})
	}
	if p != nil {
		if c.isolation != nil {
			plan = append(plan, [2]any{"controllerReview", c.isolation})
			preview["controllerReview"] = c.isolation
		}
		preview["point"] = p
	}
	plan = append(plan, [2]any{"effects", effects})
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(data))[:12]
	if len(effects) == 0 {
		if c.takesAccept {
			c.operationInfo = &operationInfo{AcceptanceID: id}
			if c.output == "text" {
				preview["acceptanceId"] = id
			}
		}
		if c.dry || c.accept == "" {
			return c.authorize(preview)
		}
		c.result = preview
		if c.accept != id {
			return errors.New("safety.acceptance-required")
		}
		return c.previewText(preview)
	}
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
		return c.previewText(preview)
	}
	if !c.terminal() {
		return errors.New("safety.acceptance-required: review --dry-run and provide --accept")
	}
	if err = c.previewText(preview); err != nil {
		return err
	}
	fmt.Fprintf(c.Err, "\n  Enter the acceptance ID for %s%s: ", c.path, c.promptScope())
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
		return diagnostics.ErrRecoveryIncomplete.Detail("unknown destination")
	}
	p := restore.Point()
	effects := []map[string]any{{"class": "trust", "object": p.Name, "identity": p.Owner, "archiveSHA256": fmt.Sprintf("%x", sha256.Sum256(data)), "controller": host, "requires": "Previous controller fenced or rehearsal fully isolated"}}
	if replacement := restore.Replacement(); replacement != nil {
		effects = append(effects, map[string]any{"class": "data-loss", "object": p.Name, "replacement": replacement})
	}
	if err = c.sensitive(p.Owner, p.Name, &p, p.Selected, effects, map[string]any{}); err != nil || c.dry {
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
	if err = c.authorize(map[string]any{"context": active, "action": "rekey"}); err != nil || c.dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return active.RotateKey()
}
