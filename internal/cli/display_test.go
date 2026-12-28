package cli

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
)

// Proves: OUTPUT-32
func TestProgressWithoutATerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		ctx, interrupt := context.WithCancel(t.Context())
		s := &session{ctx: ctx, err: &cleaner{to: &out}}
		d := s.display(3)
		d.started("Machine/store-01")
		d.started("AddonBinding/storage on KubernetesCluster/west")
		d.stepped("Machine/store-01", "installs the system\x1b[2J\nnow")
		d.stepped("Machine/store-01", "installs the system\x1b[2J\nnow")
		time.Sleep(61 * time.Second)
		d.ended("Machine/store-01", nil)
		d.ended("AddonBinding/storage on KubernetesCluster/west", fail.New("calls.failed", "it broke"))
		interrupt()
		synctest.Wait()
		d.close()
		time.Sleep(time.Hour) // nothing comes after the end
		times := regexp.MustCompile(`(?m)^[0-9]{2}:[0-9]{2}:[0-9]{2} `)
		if got, want := times.ReplaceAllString(out.String(), ""), `Machine/store-01: started
AddonBinding/storage@west: started
Machine/store-01: installs the system now
still working. 0 done, 2 running, 1 waiting, 0 failed; Machine/store-01 1m0s: installs the system now; AddonBinding/storage@west 1m0s
Machine/store-01: done after 1m1s
AddonBinding/storage@west: FAILED after 1m1s: it broke
Interrupted. The running work ends now. This can take 30 seconds.
`; got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	})
}

// Proves: OUTPUT-32
func TestProgressOfADownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		s := &session{ctx: t.Context(), err: &cleaner{to: &out}}
		d := s.display(2)
		ended := d.downloads("oc 4.22.22")
		time.Sleep(61 * time.Second)
		ended()
		d.started("Machine/store-01")
		time.Sleep(time.Minute)
		d.close()
		times := regexp.MustCompile(`(?m)^[0-9]{2}:[0-9]{2}:[0-9]{2} `)
		if got, want := times.ReplaceAllString(out.String(), ""), `downloads oc 4.22.22
still working. 0 done, 0 running, 2 waiting, 0 failed; downloads oc 4.22.22 1m0s
Machine/store-01: started
still working. 0 done, 1 running, 1 waiting, 0 failed; Machine/store-01 59s
`; got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
		var none *display // a command that only reads shows nothing
		none.downloads("oc 4.22.22")()
	})
}

// paint gives the lines on a screen after some output, as far as the display uses a terminal.
func paint(t *testing.T, output string, width int) []string {
	t.Helper()
	lines, row, column := []string{""}, 0, 0
	for len(output) > 0 {
		if m := regexp.MustCompile("^\x1b\\[([0-9]*)([AJ])").FindStringSubmatch(output); m != nil {
			output = output[len(m[0]):]
			if n, _ := strconv.Atoi(m[1]); m[2] == "A" {
				if row -= n; row < 0 {
					t.Fatal("the cursor goes above the first line")
				}
			} else {
				lines = lines[:row+1]
				lines[row] = lines[row][:min(column, len(lines[row]))]
			}
			continue
		}
		r := []rune(output)[0]
		output = output[len(string(r)):]
		switch r {
		case '\r':
			column = 0
		case '\n':
			if row++; row == len(lines) {
				lines = append(lines, "")
			}
		case 0x1b:
			t.Fatalf("an unknown sequence before %q", output)
		default:
			lines[row] += string(r)
			if column++; column > width {
				t.Fatalf("a line is too long: %q", lines[row])
			}
		}
	}
	return lines
}

// Proves: OUTPUT-32, OUTPUT-26
func TestProgressOnATerminal(t *testing.T) {
	person, program := pseudoTerminal(t)
	screen := watch(person)
	s := &session{Program: Program{In: program, Err: program}, ctx: t.Context(), err: &cleaner{to: program}}
	d := s.display(40)
	if d.terminal == nil {
		t.Fatal("the terminal is not seen")
	}
	for i := range 30 {
		d.started("Machine/store-" + strconv.Itoa(i))
	}
	d.stepped("Machine/store-0", "a step \x1b[31mwith a colour\r\n"+strings.Repeat("é long ", 20))
	d.ended("Machine/store-1", fail.New("calls.failed", "it broke"))
	screen.wait(t, "0 done, 29 running, 10 waiting, 1 failed")
	screen.wait(t, "Machine/store-9 1s") // the lines live
	shown := paint(t, screen.seen.String(), 79)
	if shown[0] != "Machine/store-1: FAILED after 0s: it broke" || !strings.HasPrefix(shown[2], "Machine/store-0 1s: a step with a colour ") || len([]rune(shown[2])) != 79 {
		t.Errorf("%q", shown)
	}
	if len(shown) != 1+23+1 {
		t.Errorf("%d lines: %q", len(shown), shown)
	}
	d.close()
	_, err := program.WriteString("the end")
	ok(t, err)
	screen.wait(t, "the end")
	if left := paint(t, screen.seen.String(), 79); len(left) != 2 || left[1] != "the end" {
		t.Errorf("%q", left)
	}
}

// Proves: OUTPUT-32
func TestTheTerminalIsAsBeforeAfterAnInterrupt(t *testing.T) {
	cmd, screen, program := newBench(t).onTerminal("show-progress")
	screen.wait(t, "Machine/store-01")
	_, err := screen.WriteString("x\x03")
	ok(t, err)
	_ = cmd.Wait()
	screen.wait(t, "Interrupted.")
	if cmd.ProcessState.ExitCode() != 130 || !echoes(t, program) {
		t.Error(cmd.ProcessState, "echo:", echoes(t, program))
	}
}

// showProgress is a command that works until an interrupt.
func showProgress(s *session) error {
	d := s.display(1)
	defer d.close()
	d.started("Machine/store-01")
	<-s.ctx.Done()
	return s.ctx.Err()
}
