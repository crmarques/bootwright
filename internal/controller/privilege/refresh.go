package privilege

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

const defaultRefresh = 30 * time.Second

// RefreshSudo runs alongside the elevated command using the same qualified
// sudo path. Report only a loss of previously successful refreshes. A policy
// may allow a command without a password but refuse validation altogether.
func RefreshSudo(ctx context.Context, sudo string) bool {
	command := nativeexec.Command{
		Path: sudo, Args: []string{"-n", "-ll"}, Foreground: true,
		Env: []string{"PATH=/usr/sbin:/usr/bin", "LANG=C", "LC_ALL=C"},
	}
	var report limitedOutput
	command.Stdout = &report
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	result := nativeexec.Run(probe, command)
	cancel()
	interval := defaultRefresh
	if result.Succeeded() && !report.overflow {
		interval = refreshInterval(string(report.data))
	}
	if interval == 0 {
		return false
	}

	command.Stdout = nil
	command.Args = []string{"-n", "-u", "#0", "-v"}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	refreshed := false
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			check, cancel := context.WithTimeout(ctx, 5*time.Second)
			result := nativeexec.Run(check, command)
			cancel()
			if !result.Succeeded() {
				return refreshed && ctx.Err() == nil
			}
			refreshed = true
			timer.Reset(interval)
		}
	}
}

// A sudo listing is only a scheduling hint. Leave authorization to sudo,
// especially when command-specific or directory defaults obscure the timeout.
func refreshInterval(report string) time.Duration {
	if strings.Contains(report, "Runas and Command-specific defaults") || strings.Contains(report, "LDAP Role:") {
		return defaultRefresh
	}
	_, tail, ok := strings.Cut(report, "Matching Defaults entries for ")
	if !ok {
		return defaultRefresh
	}
	_, tail, ok = strings.Cut(tail, ":\n")
	if !ok {
		return defaultRefresh
	}
	block, _, _ := strings.Cut(tail, "\n\n")
	fields, valid := defaultFields(block)
	if !valid {
		return defaultRefresh
	}
	interval := defaultRefresh
	for _, field := range fields {
		name, value, _ := strings.Cut(strings.TrimSpace(field), "=")
		switch strings.TrimSpace(name) {
		case "!timestamp_timeout":
			interval = 0
		case "timestamp_timeout":
			minutes, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || math.IsNaN(minutes) || math.IsInf(minutes, 0) {
				return defaultRefresh
			}
			interval = time.Duration(min(1, max(0, minutes)) * float64(time.Minute) / 2)
			// Avoid spawning processes in a tight loop for subsecond policies.
			if interval < 250*time.Millisecond {
				interval = 0
			}
		}
	}
	return interval
}
