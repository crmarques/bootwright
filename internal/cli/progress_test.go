package cli

import (
	"bytes"
	"regexp"
	"strconv"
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
		p.size = func() (int, int) { return width, 6 }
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
		if len(p.frame.rows) != 2 || !strings.Contains(p.frame.rows[1], "50%") || uniseg.StringWidth(p.frame.rows[0]) >= width || !strings.HasSuffix(p.frame.rows[0], "  3s") {
			t.Fatal(p.frame.rows)
		}
		second(false)
		for _, want := range []string{"[RUNNING]  [1/2] Apply Machine/a  2s", "[RUNNING]  [2/2] Apply Machine/b  2s", "[DONE]     [1/2] Apply Machine/a  2s"} {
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
		if out.Len() != n || p.timer != nil || len(p.frame.rows) != 0 || !strings.Contains(out.String(), "[STOPPED]  [2/2] Apply Machine/b  3s\n") || !strings.Contains(out.String(), "100%") {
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
			if c.progress(2).tracker() != nil {
				t.Fatal(mode)
			}
		}
		c.dry = false
		track := c.progress(2).tracker()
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

// Proves: OUTPUT-4, OUTPUT-5, OUTPUT-26, OUTPUT-32.
func TestProgressLargeBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		c := command{App: App{Out: &out}, path: "apply", options: options{output: "text", color: "always"}}
		p := c.progress(100)
		width, height := 80, 6
		p.size = func() (int, int) { return width, height }
		ends := make([]func(bool), p.total)
		for i := range ends {
			_, ends[i] = p.begin(t.Context(), i, "Apply", "Machine/世界-e\u0301-😀-node-"+strconv.Itoa(i), false)
		}
		strip := regexp.MustCompile("\x1b\\[[0-9;]*m")
		snapshot := func() string { return strip.ReplaceAllString(strings.Join(p.frame.rows, "\n"), "") }
		if got := snapshot(); !strings.Contains(got, "98 more running") || !strings.Contains(got, "0/100 steps finished") || !strings.Contains(got, "[  1/100]") {
			t.Fatal(got)
		}
		for i := 99; i >= 50; i-- {
			ends[i](i != 80)
		}
		if got := snapshot(); !strings.Contains(got, "■■■■■□□□□□ 50%") || !strings.Contains(got, "1 stopped") || !strings.Contains(got, "48 more running") {
			t.Fatal(got)
		}
		for _, height = range []int{1, 2, 4, 12, 6} {
			for w := 1; w <= 95; w++ {
				width = w
				p.draw(time.Now())
				if height == 2 && width == 24 && !strings.Contains(snapshot(), "50 running") {
					t.Fatal(snapshot())
				}
				if len(p.frame.rows) > height || len(p.frame.rows) == 0 {
					t.Fatalf("height %d: %q", height, snapshot())
				}
				for _, line := range strings.Split(snapshot(), "\n") {
					if uniseg.StringWidth(line) >= width || strings.Contains(line, "\x1b") {
						t.Fatalf("width %d: %q", width, line)
					}
				}
			}
		}
		n := out.Len()
		p.draw(time.Now())
		if out.Len() != n {
			t.Fatal("stable frame was redrawn")
		}
		for _, finish := range ends[:50] {
			finish(true)
		}
		if len(p.frame.rows) != 0 || p.timer != nil || !strings.Contains(out.String(), "100%") {
			t.Fatal("last frame did not settle")
		}
	})
}
