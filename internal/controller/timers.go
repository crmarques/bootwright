package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/nativefs"
)

const unitOwner = "# Managed by Bootwright v1alpha1\n"
const timerTemplate = "bootwright-sync@.timer"
const serviceTemplate = "bootwright-sync@.service"

func (h *Host) templates() map[string]string {
	return map[string]string{
		serviceTemplate: unitOwner + `[Unit]
Description=Fetch the recorded Bootwright branch for %i
After=network-online.target

[Service]
Type=oneshot
UMask=0077
EnvironmentFile=` + h.syncRoot() + `/%i
ExecStart=` + h.exe + ` git sync --context ${BW_CONTEXT} --name ${BW_REPO} --yes
`,
		timerTemplate: unitOwner + `[Unit]
Description=Refresh the Bootwright copy for %i

[Timer]
OnActiveSec=10min
OnUnitInactiveSec=10min
AccuracySec=1s

[Install]
WantedBy=timers.target
`}
}

// syncRoot holds one environment file per sync instance; the service unit and
// SyncTimers must name the same directory.
func (h *Host) syncRoot() string { return filepath.Join(h.store.Root, "sync") }

func (h *Host) unitContent(path string) (string, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 || h.guard.AdmitsInfo(info) != nativefs.Admitted {
		return "", foreign
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), unitOwner) {
		return "", foreign
	}
	return string(data), nil
}

func (h *Host) inspectUnits(p *Changes) error {
	if info, err := h.guard.Walk(h.units); err != nil || !info.IsDir() {
		return foreign
	}
	templates := h.templates()
	for _, name := range []string{serviceTemplate, timerTemplate} {
		content, err := h.unitContent(filepath.Join(h.units, name))
		if err != nil {
			return err
		}
		if p.Remove && content != "" || !p.Remove && content != templates[name] {
			p.Units = append(p.Units, name)
		}
	}
	return nil
}

func (h *Host) writeUnits(ctx context.Context, p Changes) error {
	for _, name := range p.Units {
		path := filepath.Join(h.units, name)
		if _, err := h.unitContent(path); err != nil {
			return err
		}
		if p.Remove {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if err := publish(ctx, h.units, name, []byte(h.templates()[name]), 0644); err != nil {
			return err
		}
	}
	return h.run(ctx, "systemctl", "daemon-reload")
}

var instance = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// One instance per recorded branch avoids polling slower repositories at
// another branch's frequency. Only validated names enter the unit instance.
func (h *Host) SyncTimers(ctx context.Context, name string, intervals map[string]time.Duration) error {
	if !instance.MatchString(name) {
		return foreign
	}
	root := h.syncRoot()
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	prefix := name + ":"
	for _, entry := range entries {
		repo, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || intervals[repo] > 0 {
			continue
		}
		if !instance.MatchString(repo) || entry.IsDir() {
			return foreign
		}
		timer := "bootwright-sync@" + entry.Name() + ".timer"
		if err = h.run(ctx, "systemctl", "disable", "--now", timer); err != nil {
			return err
		}
		dir := filepath.Join(h.units, timer+".d")
		path := filepath.Join(dir, "interval.conf")
		if _, err = h.unitContent(path); err != nil {
			return err
		}
		if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err = os.Remove(dir); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err = os.Remove(filepath.Join(root, entry.Name())); err != nil {
			return err
		}
		if err = h.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	for repo, interval := range intervals {
		if !instance.MatchString(repo) || interval <= 0 {
			return errors.New("git.invalid: sync interval")
		}
		id := prefix + repo
		timer := "bootwright-sync@" + id + ".timer"
		dir := filepath.Join(h.units, timer+".d")
		if err = os.MkdirAll(root, 0700); err != nil {
			return err
		}
		if err = os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if _, err = h.guard.Walk(dir); err != nil {
			return foreign
		}
		old, err := h.unitContent(filepath.Join(dir, "interval.conf"))
		if err != nil {
			return err
		}
		value := fmt.Sprintf("%dus", max(1, interval.Microseconds()))
		content := unitOwner + "[Timer]\nOnActiveSec=\nOnActiveSec=" + value + "\nOnUnitInactiveSec=" + value + "\n"
		vars := fmt.Sprintf("BW_CONTEXT=%s\nBW_REPO=%s\n", name, repo)
		data, err := os.ReadFile(filepath.Join(root, id))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if string(data) != vars {
			if err = publish(ctx, root, id, []byte(vars), 0600); err != nil {
				return err
			}
		}
		if old != content {
			if err = publish(ctx, dir, "interval.conf", []byte(content), 0644); err != nil {
				return err
			}
			if err = h.run(ctx, "systemctl", "daemon-reload"); err != nil {
				return err
			}
			if err = h.run(ctx, "systemctl", "enable", timer); err != nil {
				return err
			}
			if err = h.run(ctx, "systemctl", "restart", timer); err != nil {
				return err
			}
		} else if h.run(ctx, "systemctl", "is-enabled", "--quiet", timer) != nil || h.run(ctx, "systemctl", "is-active", "--quiet", timer) != nil {
			if err = h.run(ctx, "systemctl", "daemon-reload"); err != nil {
				return err
			}
			if err = h.run(ctx, "systemctl", "enable", "--now", timer); err != nil {
				return err
			}
		}
	}
	return nil
}
