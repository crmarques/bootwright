package cli

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rivo/uniseg"
)

// Proves: OUTPUT-7, OUTPUT-8, OUTPUT-26, OUTPUT-32.
func TestLiveTerminalProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		c := command{App: App{Out: &out}, path: "apply", options: options{output: "text"}}
		p := c.progress(2)
		width := 72
		p.size = func() (int, int) { return width, 3 }
		_, end := p.begin(t.Context(), 0, "Check", "Machine/a", true)
		end(false)
		if !strings.HasSuffix(out.String(), clearProgressArea) || strings.Contains(out.String(), "Progress") || c.progressShown {
			t.Fatal(out.String())
		}
		out.Reset()
		_, first := p.begin(t.Context(), 0, "Apply", "Machine/a", false)
		_, second := p.begin(t.Context(), 1, "Apply", "Machine/b", false)
		time.Sleep(2100 * time.Millisecond)
		synctest.Wait()
		first(true)
		p.mu.Lock()
		width = 32
		p.mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		if len(p.frame.rows) != 1 || uniseg.StringWidth(p.frame.rows[0]) >= width || !strings.HasSuffix(p.frame.rows[0], "  3s") {
			t.Fatal(p.frame.rows)
		}
		second(false)
		for _, want := range []string{"[RUNNING]  [1/2] Apply Machine/a  2s", "[RUNNING]  [2/2] Apply Machine/b  2s", "[DONE]  [1/2] Apply Machine/a  2s"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out.String())
			}
		}
		if strings.Count(out.String(), "  Progress") != 1 {
			t.Fatal(out.String())
		}
		n := out.Len()
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if out.Len() != n || p.timer != nil || len(p.frame.rows) != 0 || !strings.HasSuffix(out.String(), "[STOPPED]  [2/2] Apply Machine/b  3s\n") {
			t.Fatal(out.String())
		}
	})
}

// Proves: OUTPUT-4, OUTPUT-7, OUTPUT-26, OUTPUT-32.
func TestRedirectedProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		c := command{App: App{Out: &out}, path: "destroy"}
		for _, mode := range []string{"json", "yaml", "text"} {
			c.output = mode
			c.dry = mode == "text"
			if c.trackSteps(2) != nil {
				t.Fatal(mode)
			}
		}
		c.dry = false
		track := c.trackSteps(2)
		_, check := track(t.Context(), 0, "Machine/a", true)
		check(true)
		if out.Len() != 0 {
			t.Fatal(out.String())
		}
		_, done := track(t.Context(), 0, "Machine/a", false)
		time.Sleep(10500 * time.Millisecond)
		synctest.Wait()
		done(true)
		if strings.Count(out.String(), "[RUNNING]") != 2 || !strings.Contains(out.String(), "[RUNNING]  [1/2] Destroy Machine/a  10s\n") || strings.Contains(out.String(), "\x1b") {
			t.Fatal(out.String())
		}
		if groupDescription("\x1b[2Jprivate") != "" || groupDescription("read-state") == "" {
			t.Fatal("unsafe stage translation")
		}
	})
}

// Proves: OUTPUT-7, SECRETS-6
func TestProgressDuringCredentialPrompt(t *testing.T) {
	var out bytes.Buffer
	c := command{App: App{Out: &out}, path: "apply", options: options{output: "text"}}
	p := c.progress(2)
	p.size = func() (int, int) { return 80, 5 }
	_, finish := p.begin(t.Context(), 0, "Apply", "first", false)
	resume := p.pause()
	n := out.Len()
	_, end := p.begin(t.Context(), 1, "Check", "second", true)
	finish(true)
	end(true)
	if out.Len() != n {
		t.Fatal("progress interrupted credential entry")
	}
	resume()
	if !strings.Contains(out.String(), "[DONE]") {
		t.Fatal("completion lost")
	}
}
