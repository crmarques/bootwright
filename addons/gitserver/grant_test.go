package gitserver

import (
	"maps"
	"testing"
	"time"
)

func sameParts(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, func(x, y []byte) bool { return string(x) == string(y) })
}

func parts(kv ...string) map[string][]byte {
	out := map[string][]byte{}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i]] = []byte(kv[i+1])
	}
	return out
}

// Proves: GIT-61, GIT-62
func TestControllerGrantRoundTrip(t *testing.T) {
	for name, stored := range map[string]map[string][]byte{
		"gitea":  parts("username", "bw-reader-aaaaaaaaaaaaaaaaaaaaaaaa", "password", "synthetic-password-aA1!", "id", "101", "namespace", "7", "team", "20", "expires", "2027-03-01"),
		"gitlab": parts("id", "101", "token", "synthetic-token", "namespace", "2", "expires", "2027-03-01"),
	} {
		t.Run(name, func(t *testing.T) {
			g, err := DecodeControllerGrant(stored)
			if err != nil {
				t.Fatal(err)
			}
			if again := g.Encode(); !sameParts(again, stored) {
				t.Fatalf("re-encoded %q, stored %q", again, stored)
			}
			if name == "gitea" && (g.ID != 101 || g.Namespace != 7 || g.Expires.Format(time.DateOnly) != "2027-03-01" || string(g.Extra["team"]) != "20" || g.Username == "" || len(g.Password) == 0) {
				t.Fatalf("decoded %+v", g)
			}
			if name == "gitlab" && (len(g.Token) == 0 || len(g.Extra) != 0) {
				t.Fatalf("decoded %+v", g)
			}
		})
	}
}

// Proves: GIT-61, GIT-66
func TestReaderGrantRoundTrip(t *testing.T) {
	for name, stored := range map[string]map[string][]byte{
		"issued": parts("username", "reader", "password", "synthetic-password", "id", "99", "expires", "2027-03-01T10:20:30Z"),
		"bound":  parts("username", "reader", "password", "synthetic-password", "id", "99", "expires", "2027-03-01T10:20:30Z", "project", "15", "identity", "abc", "private", "kept"),
	} {
		t.Run(name, func(t *testing.T) {
			g, err := DecodeReaderGrant(stored)
			if err != nil {
				t.Fatal(err)
			}
			if again := g.Encode(); !sameParts(again, stored) {
				t.Fatalf("re-encoded %q, stored %q", again, stored)
			}
			if g.ID != 99 || g.Username != "reader" || g.Expires.Format(time.RFC3339) != "2027-03-01T10:20:30Z" {
				t.Fatalf("decoded %+v", g)
			}
		})
	}
}

// A value that the canonical form would change is refused, so a grant that
// decodes always re-encodes byte for byte.
func TestGrantRefusesNoncanonicalValues(t *testing.T) {
	for _, bad := range []map[string][]byte{
		parts("id", "007"),
		parts("id", "+7"),
		parts("id", "0"),
		parts("id", "-1"),
		parts("id", "x"),
		parts("namespace", "7 "),
		parts("expires", "2027-3-1"),
		parts("expires", "2027-03-01T00:00:00Z"),
		parts("token", ""),
	} {
		if _, err := DecodeControllerGrant(bad); err == nil {
			t.Errorf("controller grant accepted %q", bad)
		}
	}
	for _, bad := range []map[string][]byte{
		parts("id", "007"),
		parts("expires", "2027-03-01"),
		parts("expires", "2027-03-01T10:20:30.5Z"),
		parts("expires", "2027-03-01T10:20:30+00:00"),
		parts("password", ""),
	} {
		if _, err := DecodeReaderGrant(bad); err == nil {
			t.Errorf("reader grant accepted %q", bad)
		}
	}
}

func TestGrantAbsentKeysStayAbsent(t *testing.T) {
	g, err := DecodeControllerGrant(nil)
	if err != nil || len(g.Encode()) != 0 {
		t.Fatal("empty grant changed", err)
	}
	if _, err := g.Expiry(); err == nil {
		t.Fatal("grant with no date accepted")
	}
}

func TestControllerGrantExpiry(t *testing.T) {
	for _, days := range []int{-1, 0, 20, 90} {
		date := time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly)
		g, err := DecodeControllerGrant(parts("expires", date))
		if err != nil {
			t.Fatal(err)
		}
		soon, err := g.Expiry()
		if days <= 0 {
			if err == nil || err.Error() != "secrets.expired" {
				t.Fatal("accepted expired grant", err)
			}
		} else if err != nil || soon != (days <= 30) {
			t.Fatal("incorrect expiry warning", days, soon, err)
		}
	}
}
