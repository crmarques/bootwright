package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

func (c *command) prepareController(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	state, err := active.Records()
	if err != nil {
		return err
	}
	if state.Last != nil && !state.Last.Complete {
		return errors.New("apply.pending-object: restore the recorded tools before resuming the unfinished operation")
	}
	b, head, scope, err := c.selected(ctx)
	if err != nil {
		return err
	}
	p, err := plan.Build(b, scope, c.bindings)
	if err != nil {
		return err
	}
	commits, err := active.Pins(ctx, b.Objects, p, head)
	if err != nil {
		return err
	}
	if err = pinLocalContent(ctx, active, b, p, commits, state); err != nil {
		return err
	}
	op := &engine.Operation{Command: "apply", Plan: p, Commit: head, Commits: commits}
	_, err = c.prepareDependencies(ctx, active, b, op, state)
	return err
}

func fetchVendor(ctx context.Context, source providers.Acquisition, ca []byte, w io.Writer) (string, error) {
	u, err := artifactURL(source.Source, false)
	if err != nil {
		return "", err
	}
	final, err := downloadFrom(ctx, u, w, source.Proxy, ca, source.Reached)
	if err != nil {
		return "", err
	}
	return final.String(), nil
}

// Review controller changes separately. An infrastructure acceptance ID
// never authorizes a new download, DNF transaction or registry login.
func (c *command) prepareDependencies(ctx context.Context, active workspace.Context, b *blueprint.Admission, op *engine.Operation, state *engine.State) (bool, error) {
	release, err := active.Inspect()
	if err != nil {
		return true, err
	}
	defer release()
	if err = active.RequireActive(); err != nil {
		return true, err
	}
	inspect := func() (providers.Preparation, error) {
		return providers.PlanTools(ctx, c.Store, active, b, op, state, func(changed []engine.ReleaseTarget) (map[string]string, error) {
			choice, err := releaseChoices(c.releaseRebuild, changed)
			if err == nil && len(choice) != len(changed) {
				err = c.rebuildOptions(active.Name, changed)
			}
			return choice, err
		})
	}
	proposed, err := inspect()
	if err != nil {
		return true, err
	}
	for round := 0; ; round++ {
		if err = ctx.Err(); err != nil {
			return true, err
		}
		if proposed.Empty() {
			if c.path == "controller prepare" {
				if round == 0 {
					c.result = proposed
				}
				return true, nil
			}
			return false, nil
		}
		c.result = proposed
		if len(proposed.Blocked) > 0 {
			if c.dry {
				c.code = 1
				c.notes = append(c.notes, diagnostic{Code: "controller.not-ready", Class: "blocked", Message: "Resolve the listed prerequisites before preparing the controller."})
				return true, nil
			}
			return true, diagnostics.ErrContentUnavailable.Detail(strings.Join(proposed.Blocked, " / "))
		}
		if c.dry {
			return true, nil
		}
		if c.accept != "" {
			return true, errors.New("safety.acceptance-required: run bootwright controller prepare before reviewing the new apply")
		}
		if c.Controller == nil {
			return true, controller.NotInstalled
		}
		if err = c.authorize(proposed); err != nil {
			return true, err
		}
		head, e := active.Head(ctx)
		current, checkErr := inspect()
		if e != nil || head != op.Commit || checkErr != nil || !reflect.DeepEqual(current, proposed) {
			return true, diagnostics.ErrContentUnavailable.Detail("dependency plan changed, repeat the review")
		}
		if err = proposed.CheckAccess(active); err != nil {
			return true, err
		}
		offset := 0
		if len(proposed.Packages) > 0 {
			offset = 1
		}
		progress := c.progress(offset + len(proposed.Artifacts))
		if offset > 0 {
			step, finish := progress.begin(ctx, 0, "Install", "host packages", false)
			err = c.Controller.PreparePackages(step, proposed.Packages)
			finish(err == nil)
			if err != nil {
				return true, err
			}
		}
		track := func(ctx context.Context, i int, name string, checking bool) (context.Context, func(bool)) {
			return progress.begin(ctx, i+offset, fieldLabel(proposed.Artifacts[i].Action), name, checking)
		}
		if err = proposed.Acquire(ctx, c.Store, active, fetchVendor, track); err != nil {
			return true, c.acquisitionFailure(active.Name, err)
		}
		// A newly available renderer can reveal a Git-owned release target.
		next, e := inspect()
		if e != nil {
			return true, e
		}
		if len(next.Packages) > 0 || round > 0 && !next.Empty() || reflect.DeepEqual(proposed, next) {
			return true, incompletePreparation(next)
		}
		proposed = next
	}
}

func incompletePreparation(next providers.Preparation) error {
	items := next.Remaining()
	for i := range items {
		items[i] = strings.TrimRight(items[i], ".")
	}
	return diagnostics.NewFailureWithRemediation("controller.not-ready",
		"Still unavailable after preparation. "+strings.Join(items, ". ")+".",
		"", "bootwright controller check --context "+next.Context)
}

func (c *command) printPreparation(b *strings.Builder, v providers.Preparation) {
	c.section(b, "Controller preparation")
	gap(b)
	c.fields(b, 4, field{"Context", plain(v.Context)})
	if v.Empty() {
		c.headline(b, "All required tools are available.", 4)
		return
	}
	if len(v.Packages) > 0 {
		c.section(b, "Host packages")
		for _, name := range v.Packages {
			fmt.Fprintf(b, "    Install   %s (DNF)\n", plain(name))
			if name == "squashfs-tools" {
				b.WriteString("              Extract the SSH runtime for RAM inventory from the installer image.\n")
			}
		}
	}
	if len(v.Artifacts) > 0 {
		c.section(b, "Catalog artifacts")
		for _, a := range v.Artifacts {
			fmt.Fprintf(b, "    %-9s %s\n", fieldLabel(a.Action), plain(a.Name))
			fmt.Fprintf(b, "              %s\n", plain(a.Source))
			if a.EgressProfile != "" {
				fmt.Fprintf(b, "              Egress  %s\n", plain(a.EgressProfile))
			}
			if a.TrustBundle != "" {
				fmt.Fprintf(b, "              Proxy CA  %s\n", plain(a.TrustBundle))
			}
			if a.PullSecret != "" {
				fmt.Fprintf(b, "              Pull Secret  %s\n", plain(a.PullSecret))
			}
			if a.SHA256 != "" {
				fmt.Fprintf(b, "              SHA-256  %s\n", a.SHA256)
			}
			if a.Action == "extract" && a.Signer != "" {
				fmt.Fprintf(b, "              Digest  from the release.txt signed by signer %s\n", plain(a.Signer))
			}
		}
	}
	if len(v.Blocked) > 0 {
		c.section(b, "Blocked")
		for _, item := range v.Blocked {
			fmt.Fprintf(b, "    %s\n", plain(item))
		}
	}
	if c.path == "apply" && c.dry && len(v.Blocked) == 0 {
		gap(b)
		c.next(b, plain(c.prepareCommand(v.Context)))
	}
}

func (c *command) acquisitionFailure(name string, err error) error {
	const code = "trust.content-unavailable"
	message, ok := strings.CutPrefix(err.Error(), code+": ")
	if !ok {
		return err
	}
	return diagnostics.NewFailureWithRemediation(code, message, "", c.prepareCommand(name)+" --dry-run")
}

func (c *command) prepareCommand(name string) string {
	cmd := "bootwright controller prepare --context " + name + c.selectionFlags()
	if c.releaseRebuild != "" {
		cmd += " --release-rebuild " + c.releaseRebuild
	}
	return cmd
}
