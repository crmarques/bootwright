package controller

import (
	"context"
	"fmt"
	"os"
	"strings"
)

type CheckItem struct {
	Item       string `json:"item"`
	OK         bool   `json:"ok"`
	CanPrepare bool   `json:"canPrepare,omitempty"`
	Problem    string `json:"problem,omitempty"`
	Remedy     string `json:"remedy,omitempty"`
}

type Check struct {
	Status
	Context string      `json:"context,omitempty"`
	Items   []CheckItem `json:"items"`
}

func (c *Check) Record(name string, ok bool, problem, remedy string) {
	item := CheckItem{Item: name, OK: ok}
	if !ok {
		item.Problem = problem
		item.Remedy = remedy
	}
	c.Items = append(c.Items, item)
}

func (c Check) Failed() []string {
	var failed []string
	for _, item := range c.Items {
		if !item.OK {
			failed = append(failed, item.Item+" ("+item.Problem+")")
		}
	}
	return failed
}

// Check keeps the shared installation lock across host and optional
// context inspection. Never inspect context files under an unsafe root.
func (h *Host) Check(ctx context.Context, inspect func(*Check)) (Check, error) {
	unlock, err := h.lockHost(false, false)
	if err != nil {
		return Check{}, err
	}
	defer unlock()
	const install = "Review bootwright controller install --dry-run, then run bootwright controller install."
	var result Check
	interpreter, err := h.platform()
	result.Record("host platform", err == nil, "unsupported OS, architecture or missing host utilities", "Use x86_64 Fedora or RHEL with dnf, rpm and systemctl.")
	for _, rpm := range basePackages(interpreter) {
		if ctx.Err() != nil {
			return Check{}, ctx.Err()
		}
		err = h.run(ctx, "rpm", "-q", "--quiet", rpm)
		result.Record("rpm "+rpm, err == nil, "package missing or RPM query failed", install)
	}
	result.Record("Python interpreter", interpreter != "" && h.python(ctx, interpreter) == nil, "unavailable or incompatible with this build", "Check the host Python packages and the supported runtime ABI.")
	store, err := h.directory(h.store.Root, false)
	trusted := err == nil && store
	result.Record("store directory", trusted, "missing or unsafe", install)
	logs, err := h.directory(h.logs, false)
	result.Record("log directory", err == nil && logs, "missing or unsafe", install)
	const private = "Verify the original file and its contents before restoring a root-owned, single-link regular file with mode 0600."
	if err == nil && logs {
		log, e := h.operationLog(false)
		if e == nil {
			log.Close()
		}
		result.Record("operation log", e == nil || os.IsNotExist(e), "unsafe or unreadable operations.jsonl", private)
	}
	if trusted {
		_, e := h.store.CheckClaims()
		result.Record("hardware claims", e == nil, "unsafe, busy or invalid claims.json", "Retry after active operations finish. "+private)
	}
	receiptProblem := "missing or unreadable"
	if trusted {
		result.Status, err = h.Status()
		if err != nil {
			receiptProblem = "invalid receipt or untrusted executable path"
		}
	}
	result.Record("installation receipt", result.Installed, receiptProblem, install)
	result.Record("executable", result.MatchesBuild, "unverified or different from the installed build", install)
	valid := false
	if result.Installed {
		_, err = h.runtimePath(result.Build)
		valid = err == nil
	}
	result.Record("runtime tree", valid, "missing, unsafe or differs from the receipt", install)
	var units Changes
	err = h.inspectUnits(&units)
	result.Record("sync timer units", err == nil && len(units.Units) == 0, "missing, unmanaged or different from this build", install)
	if trusted {
		missing, e := h.store.DefaultPackages(false)
		problem := "catalog unreadable or invalid"
		if e == nil {
			if len(missing) > 3 {
				problem = fmt.Sprintf("%d missing packages", len(missing))
			} else {
				problem = "missing " + strings.Join(missing, ", ")
			}
		}
		result.Record("default add-ons", e == nil && len(missing) == 0, problem, install)
		if inspect != nil {
			inspect(&result)
		}
	} else {
		result.Record("default add-ons", false, "store unavailable", install)
	}
	return result, ctx.Err()
}
