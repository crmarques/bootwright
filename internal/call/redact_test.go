package call

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"
)

func redactor(values ...Private) *Redactor {
	r := &Redactor{}
	for _, v := range values {
		r.Add(v)
	}
	return r
}

func secret(text string) Private { return Private{Value: []byte(text)} }

// pieces sends a text in the given pieces and gives what came out after each.
func pieces(r *Redactor, texts ...string) []string {
	var out bytes.Buffer
	w := r.Writer(&out)
	var seen []string
	for _, text := range texts {
		_, _ = w.Write([]byte(text))
		seen = append(seen, out.String())
	}
	_ = w.Close()
	return append(seen, out.String())
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// Proves: CALLS-14, SECRETS-12.
func TestRedactorCatchesValuesAcrossWrites(t *testing.T) {
	r := redactor(secret("fixture-password-0123\n"), secret("users:\n- user:\n    token: sha256~fixture-token-value-abcdef\n"))
	seen := pieces(r, "before fixture-pass", "word-0123 middle ", "token sha256~fixture-tok", "en-value-abcdef after", "fixture-pass")
	expect(t, seen[0], "before ")
	expect(t, seen[1], "before *** middle ")
	expect(t, seen[4], "before *** middle token *** after")
	expect(t, seen[5], "before *** middle token *** afterfixture-pass")
	expect(t, r.Text("short words stay"), "short words stay")
}

func TestRedactorCoversOverlappingValues(t *testing.T) {
	expect(t, redactor(secret("ghijklmnopqr"), secret("abcdefghij")).Text("<abcdefghijklmnopqr>"), "<***>")
	seen := pieces(redactor(secret("ghijklmnopqr"), secret("abcdefghij")), "<abcdefghij", "klmnop", "qr>")
	expect(t, strings.Join(seen, "|"), "<|<|<***>|<***>")
	// The shorter one is a part of the longer one, and only that arrives.
	seen = pieces(redactor(secret("fixture-one"), secret("fixture-one-more")), "fixture-one", " x")
	expect(t, strings.Join(seen, "|"), "|*** x|*** x")
}

// Proves: SECRETS-12.
func TestRedactorCatchesEachForm(t *testing.T) {
	const login = "p\"w\\é<&😀\tx"
	plain, _ := json.Marshal(login)
	forms := map[string]string{
		"raw":      login,
		"Go JSON":  string(plain[1 : len(plain)-1]),
		"JSON":     `p\"w\\é<&😀\tx`,
		"ASCII":    `p\"w\\\u00e9<&\ud83d\ude00\tx`,
		"base64":   base64.StdEncoding.EncodeToString([]byte(login)),
		"base64\n": base64.StdEncoding.EncodeToString([]byte(login + "\n")),
		"URL":      url.QueryEscape(login),
		"path":     url.PathEscape(login),
	}
	r := redactor(Private{Value: []byte(login + "\n")})
	for name, form := range forms {
		t.Run(name, func(t *testing.T) { expect(t, r.Text("x "+form+" y"), "x *** y") })
	}
	for _, user := range []string{"a", "ab", "abc", "admin"} {
		header := base64.StdEncoding.EncodeToString([]byte(user + ":fixture-password-0123"))
		got := redactor(secret("fixture-password-0123")).Text("Authorization: Basic " + header)
		start, end, found := strings.Cut(strings.TrimPrefix(got, "Authorization: Basic "), marker)
		shown, _ := base64.RawStdEncoding.DecodeString(start)
		if !found || len(shown) > len(user)+1 || len(strings.TrimRight(end, "=")) > 1 {
			t.Errorf("the header of a login shows its password: %s", got)
		}
	}
}

func TestRedactorAndShortValues(t *testing.T) {
	expect(t, redactor(Private{Value: []byte("ab1"), Hide: Always}).Text("ab1 xab1x ab"), "*** x***x ab")
	expect(t, redactor(secret("short")).Text("short"), "short")
	expect(t, redactor(Private{Value: []byte("administrator"), Hide: Shown}).Text("administrator"), "administrator")
	expect(t, redactor(Private{Hide: Always}, secret(" \n")).Text(" \n"), " \n")
}

// Proves: SECRETS-12: each line of a value.
func TestRedactorAndALongValue(t *testing.T) {
	key := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIfixtureline0123456789\n", 400) + "lastfixtureline==\n-----END PRIVATE KEY-----\n"
	kubeconfig := "clusters:\n- cluster:\n    certificate-authority-data: Zml4dHVyZS1hdXRob3JpdHk=\n    server: https://api.hub.example.test:6443\nusers:\n- name: a\n  user:\n    token: fixture-token-0123456789\n"
	r := redactor(secret(key), secret(kubeconfig))
	for _, line := range strings.Split(strings.TrimSpace(key), "\n") {
		expect(t, r.Text("> "+line+"\n"), "> ***\n")
	}
	expect(t, r.Text("token is fixture-token-0123456789."), "token is ***.")
	expect(t, r.Text("waits for https://api.hub.example.test:6443 and api.hub.example.test"), "waits for https://api.hub.example.test:6443 and api.hub.example.test")
	quoted, _ := json.Marshal(kubeconfig)
	if got := r.Text(string(quoted)); strings.Contains(got, "fixture") {
		t.Error(got)
	}
	// A line of the log is there at once, whatever it ends with.
	expect(t, pieces(r, "-----BEGIN PRIVATE KEY-----\n")[0], "***\n")
}

func TestRedactorTakesValuesWhileItWorks(t *testing.T) {
	r := redactor(secret("fixture-one"))
	var out bytes.Buffer
	w := r.Writer(&out)
	_, _ = w.Write([]byte("fixture-"))
	r.Add(secret("fixture-two"))
	_, _ = w.Write([]byte("two fixture-one"))
	_ = w.Close()
	expect(t, out.String(), "*** ***")
}

// Any cut into pieces gives the same as the whole text, and no value is ever seen.
func TestRedactorIsTheSameForEveryCut(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "ab"[random.IntN(2)]
		}
		return string(b)
	}
	for round := range 3000 {
		r := &Redactor{}
		var values []string
		for range 1 + random.IntN(4) {
			values = append(values, word(1+random.IntN(9)))
			r.Add(Private{Value: []byte(values[len(values)-1]), Hide: Always})
		}
		text, whole := word(random.IntN(40)), ""
		whole = r.Text(text)
		var cuts []string
		for rest := text; rest != ""; {
			n := 1 + random.IntN(min(len(rest), 7))
			cuts, rest = append(cuts, rest[:n]), rest[n:]
		}
		seen := pieces(r, cuts...)
		if got := seen[len(seen)-1]; got != whole {
			t.Fatalf("round %d: %q with %q in the pieces %q: got %q, want %q", round, text, values, cuts, got, whole)
		}
		for _, v := range values {
			for _, left := range strings.Split(whole, marker) {
				if strings.Contains(left, v) {
					t.Fatalf("round %d: %q shows %q in %q", round, text, v, whole)
				}
			}
		}
	}
}

func BenchmarkRedactor(b *testing.B) {
	r := &Redactor{}
	var state strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&state, "  \"name-%d\": \"fixture-value-%d\",\n", i, i*7919)
	}
	r.Add(secret(state.String()))
	line := []byte(strings.Repeat("level=info msg=\"Waiting for the cluster to answer\" ", 4) + "\n")
	w := r.Writer(&bytes.Buffer{})
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		_, _ = w.Write(line)
	}
}
