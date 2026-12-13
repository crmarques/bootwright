package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestOfflineHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	app := App{Out: &out, Err: &errOut}
	for _, tc := range []struct {
		args     []string
		exit     int
		contains string
	}{
		{nil, 2, "Usage:"},
		{[]string{"git", "repo"}, 2, "clone"},
		{[]string{"--help"}, 0, "apply"},
		{[]string{"help"}, 0, "apply"},
		{[]string{"version"}, 0, "bootwright.io/v1alpha1"},
		{[]string{"explain", "--code", "cli.empty-selection"}, 0, "bootwright get"},
		{[]string{"explain", "--code", "git.protection-required"}, 0, "revocation"},
		{[]string{"explain", "--code", "apply.interrupted"}, 0, "130"},
		{[]string{"explain", "--code", "not.a.code", "-o", "json"}, 2, "cli.usage"},
		{[]string{"explain", "--code", "apply.immutable-field-changed", "-o", "json"}, 0, "blocked"},
		{[]string{"context", "-o", "json"}, 2, "cli.usage"},
	} {
		out.Reset()
		errOut.Reset()
		exit := app.Run(t.Context(), tc.args)
		if exit != tc.exit || !strings.Contains(out.String(), tc.contains) {
			t.Errorf("%v exit %d: %s %s", tc.args, exit, out.String(), errOut.String())
		}
		if len(tc.args) > 0 && tc.args[len(tc.args)-1] == "json" && (!json.Valid(out.Bytes()) || errOut.Len() != 0) {
			t.Errorf("invalid document for %v", tc.args)
		}
	}
}
