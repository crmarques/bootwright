package cli

import (
	"testing"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestDayTwoReleaseChoice(t *testing.T) {
	targets := []engine.ReleaseTarget{{Cluster: "one"}, {Cluster: "two"}}
	got, err := releaseChoices("one=direct,two=replay", targets)
	if err != nil || got["one"] != "direct" || got["two"] != "replay" {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"one=direct,one=replay", "other=direct", "two=unsafe", "=replay"} {
		if _, err = releaseChoices(bad, targets); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestCredentialInventoryWindow(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		until time.Time
		want  string
	}{
		{time.Time{}, "unknown"}, {now, "expired"}, {now.Add(30 * 24 * time.Hour), "expires-soon"}, {now.Add(30*24*time.Hour + time.Second), "unexpired"},
	} {
		row := map[string]any{}
		expiryFields(row, workspace.Version{ID: "opaque", Expires: tc.until, Parts: map[string][]byte{"token": []byte("private")}}, now)
		if row["expiry"] != tc.want || len(row) > 2 {
			t.Fatal("expiry classification", row)
		}
	}
}
