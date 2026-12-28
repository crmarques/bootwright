package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// These tests follow a runbook as a person does: they paste one block after the other into a bash on a terminal. Bash,
// Git, kubectl and helm are real. `democtl` is the tool of the made-up product, and `ssh` finds its machines. The program
// `unreliable` stands before them.

// MakeRunbook writes the runbook of an input. runbook_test.go sets it: the package `runbook` imports this one.
var MakeRunbook func(ctx context.Context, b *Builder, commit string, files fs.FS, model *input.Model) (map[string][]byte, error)

// handName is a variable of the environment with the folder of a world. With it, the test program is the `bootwright`
// that the pages call.
const handName = "BOOTWRIGHT_BUILD_HAND"

func init() {
	if folder := os.Getenv(handName); folder != "" {
		_, here, _, _ := runtime.Caller(0) // the person is in another folder
		lab.base = filepath.Dir(filepath.Dir(folder))
		if err := errors.Join(os.Chdir(filepath.Dir(here)), (core{name: filepath.Base(folder)}).byHand(os.Args[1:])); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", fail.Code(err), err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// byHand does what the pages want from `bootwright`.
func (c core) byHand(args []string) error {
	command, given := "", map[string][]string{}
	for ; len(args) > 0; args = args[1:] {
		switch name := args[0]; {
		case !strings.HasPrefix(name, "--"):
			command = strings.TrimSpace(command + " " + name)
		case name == "--yes" || name == "--from-runbook":
			given[name] = []string{""}
		default:
			given[name] = append(given[name], args[1])
			args = args[1:]
		}
	}
	about, err := c.store().Open(c.name)
	if err != nil {
		return err
	}
	if command == "context list" {
		fmt.Println(about.Name, about.ID)
		return nil
	}
	if given["--context"][0] != c.name {
		return fail.New("cli.unknown", "there is no such context")
	}
	name, parts := strings.Join(given["--name"], ""), given["--part"]
	if command == "secret reveal" {
		ring, err := about.Keyring()
		if err != nil {
			return err
		}
		value, ok := ring[name]
		if !ok {
			value = ring[keyring.Name(name)]
		}
		if len(parts) == 0 && len(value.Parts) == 1 {
			parts = slices.Collect(maps.Keys(value.Parts))
		}
		if len(parts) != 1 || value.Parts[parts[0]] == nil {
			return fail.New("cli.unknown", "%s has no such value", name)
		}
		_, err = os.Stdout.Write(value.Parts[parts[0]])
		return err
	}
	build, err := files()
	if err != nil {
		return err
	}
	in, err := present(context.Background(), &Builder{Settings: Settings{Context: about, Files: build}})
	if err != nil {
		return err
	}
	if command == "runbook" { // it only has to refuse here
		return Free(about, in.model)
	}
	if command == "context take" {
		taken, err := os.ReadFile(given["--from"][0])
		if err != nil {
			return err
		}
		commit, err := about.LastChange(context.Background(), in.commit)
		if err != nil {
			return err
		}
		b, end, err := c.open(command)
		if err != nil {
			return err
		}
		defer end()
		all, err := b.Take(context.Background(), commit, in.files, in.model, taken)
		for _, one := range fail.All(err) {
			err = fmt.Errorf("%w\n%s", err, strings.Join(one.Detail, "\n"))
		}
		for _, one := range all {
			if one.Err != nil {
				err = errors.Join(err, fmt.Errorf("%s: %s: %w %s", one.Unit, one.Err.Code, one.Err, strings.Join(one.Err.Detail, "\n")))
			}
		}
		return err
	}
	declared := map[string]keyring.Spec{}
	for _, o := range in.model.Objects("Secret") {
		if declared[o.Name], err = keyring.ParseSpec(o.Spec); err != nil {
			return err
		}
	}
	gives, err := Gives(in.model)
	if gift, ok := gives[name]; err != nil || command == "secret set" && (!ok || gift.Unit == "" || given["--from-runbook"] == nil) {
		return fmt.Errorf("no page stores %s: %v", name, err)
	}
	writer, err := about.Lock(command)
	if err != nil {
		return err
	}
	defer writer.Unlock()
	return writer.ChangeKeyring(func(ring keyring.Ring) error {
		if command == "secret generate" {
			_, err := ring.Generate(declared, slices.DeleteFunc(slices.Sorted(maps.Keys(declared)), func(name string) bool {
				return declared[name].Generate == nil || len(ring.Missing(keyring.Name(name), declared[name])) == 0
			})...)
			return err
		}
		values := map[string][]byte{}
		for i, file := range given["--from-file"] {
			part := ""
			if len(parts) > 0 {
				part = parts[i]
			}
			if values[part], err = os.ReadFile(file); err != nil {
				return err
			}
		}
		return ring.SetFor(gives[name].Unit, name, gives[name].Spec, values)
	})
}

// person follows the runbook of a world.
type person struct {
	*world
	folder               string   // of the runbook
	first, secrets, last string   // the blocks of the start page
	blocks               []string // those of the pages
	names, titles        []string // of the pages and of the steps, one for each block
	env                  []string
	shell                *exec.Cmd
	terminal             *os.File
	over                 chan struct{} // closed at the end of the terminal

	mu   sync.Mutex
	seen bytes.Buffer // on the terminal since the last block
}

var shellBlock = regexp.MustCompile("(?s)\n```sh\n(.*?)```\n")

// reads writes the runbook of the world into a new folder, and the person reads it.
func (p *person) reads(folder string) {
	p.Helper()
	p.folder, p.blocks, p.names, p.titles = p.path(folder), nil, nil, nil
	for name, data := range p.pages() {
		p.must(os.MkdirAll(filepath.Dir(filepath.Join(p.folder, name)), 0o755))
		p.must(os.WriteFile(filepath.Join(p.folder, name), data, 0o644))
	}
	read := func(path string) (blocks, titles []string) {
		data, err := os.ReadFile(path)
		p.must(err)
		for _, part := range strings.Split(string(data), "\n## ") {
			title, _, _ := strings.Cut(part, "\n")
			for _, found := range shellBlock.FindAllStringSubmatch(part, -1) {
				blocks, titles = append(blocks, found[1]), append(titles, title)
			}
		}
		return blocks, titles
	}
	start, _ := read(p.folder + "/README.md")
	// The programs are there already. TestTheBlockThatGetsPrograms runs the block that gets them.
	start = slices.DeleteFunc(start, func(block string) bool { return strings.Contains(block, "https://get.helm.sh/") })
	if len(start) != 3 {
		p.Fatalf("the start page has %d blocks", len(start))
	}
	p.first, p.secrets, p.last = start[0], start[1], start[2]
	pages, err := filepath.Glob(p.folder + "/[0-9]*.md")
	p.must(err)
	for _, page := range pages {
		blocks, titles := read(page)
		for i, block := range blocks {
			p.blocks, p.names, p.titles = append(p.blocks, block), append(p.names, filepath.Base(page)), append(p.titles, titles[i])
		}
	}
}

// follows gives somebody who has read the runbook of the world, with all the programs that it needs.
func (w *world) follows() *person {
	w.Helper()
	p := &person{world: w}
	p.reads("runbook")
	for _, folder := range []string{"bin", "programs", "unreliable", "home", "run"} {
		w.must(os.Mkdir(w.path(folder), 0o700))
	}
	unreliable, err := os.ReadFile("testdata/unreliable")
	w.must(err)
	w.at(-1, 0)
	tool := func(name, text string) {
		w.must(errors.Join(os.WriteFile(w.path("programs", name), []byte("#!/bin/bash\n"+text+"\n"), 0o755),
			os.WriteFile(w.path("bin", name), unreliable, 0o755)))
	}
	fake, err := filepath.Abs("testdata/democtl")
	w.must(err)
	unpacked := ""
	w.withBuilder("runbook", func(b *Builder) { unpacked = b.Calls.Files })
	tool("democtl", fmt.Sprintf("DEMO_WORLD=%s DEMO_FILES=%s exec python3 -I -B %s \"$@\"", w.path(), unpacked, fake))
	tool("bootwright", fmt.Sprintf("%s=%s exec %s \"$@\"", handName, w.path(), os.Args[0]))
	for _, name := range []string{"kubectl", "helm", "curl", "git"} {
		path, err := program(name)
		w.must(err)
		tool(name, fmt.Sprintf("exec %s \"$@\"", path))
	}
	for name, text := range map[string]string{"ssh": `exec democtl ssh "$@"`,
		"sudo": `[ "$1" != -n ] || shift; [ "$1" != -- ] || shift; exec unshare --user --map-root-user -- "$@"`} {
		w.must(os.WriteFile(w.path("bin", name), []byte("#!/bin/bash\n"+text+"\n"), 0o755))
	}
	p.env = []string{"PATH=" + w.path("bin") + ":/usr/bin:/bin", "HOME=" + w.path("home"), "XDG_RUNTIME_DIR=" + w.path("run"), "TERM=dumb", "PS1=", "PS2=",
		"RUNBOOK_PAUSE=0.05"}
	w.Cleanup(p.leaves)
	return p
}

// at tells the program `unreliable` at which block the person is, and that one of so many calls fails. 0 is none.
func (w *world) at(block, share int) {
	w.Helper()
	w.must(errors.Join(os.WriteFile(w.path("unreliable/block"), []byte(fmt.Sprintln(block, share)), 0o600),
		os.WriteFile(w.path("unreliable/now"), nil, 0o600), os.WriteFile(w.path("unreliable/after"), nil, 0o600),
		missing(os.Remove(w.path("unreliable/stopped")))))
}

func (w *world) withBuilder(command string, use func(*Builder)) {
	w.Helper()
	b, end, err := w.open(command)
	w.must(err)
	defer end()
	use(b)
}

// pages gives the files of the runbook.
func (w *world) pages() (files map[string][]byte) {
	w.Helper()
	w.withBuilder("runbook", func(b *Builder) {
		in, err := present(w.Context(), b)
		w.must(err)
		commit, err := b.Context.LastChange(w.Context(), in.commit)
		w.must(err)
		files, err = MakeRunbook(w.Context(), b, commit, in.files, in.model)
		w.must(err)
	})
	return files
}

// opens gives the person a new terminal with a bash.
func (p *person) opens() {
	p.Helper()
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	p.must(err)
	p.must(unix.IoctlSetPointerInt(int(terminal.Fd()), unix.TIOCSPTLCK, 0))
	number, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPTN)
	p.must(err)
	inside, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
	p.must(err)
	defer inside.Close()
	p.shell = exec.Command("bash", "--norc", "--noprofile", "-i")
	p.shell.Dir, p.shell.Env = p.folder, p.env
	p.shell.Stdin, p.shell.Stdout, p.shell.Stderr = inside, inside, inside
	p.shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	p.must(p.shell.Start())
	over := make(chan struct{})
	p.terminal, p.over = terminal, over
	go func() {
		defer close(over)
		data := make([]byte, 64<<10)
		for {
			n, err := terminal.Read(data)
			p.mu.Lock()
			p.seen.Write(data[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
}

// leaves ends the terminal with everything that runs in it, as a lost connection does.
func (p *person) leaves() {
	if p.shell != nil {
		_ = exec.Command("pkill", "-KILL", "-s", strconv.Itoa(p.shell.Process.Pid)).Run()
		_ = p.shell.Wait()
		p.terminal.Close()
		p.shell = nil
	}
}

var ended = regexp.MustCompile(`(?m)^=== (\d+) ===\r?$`)

// pastes gives a block to the shell. It gives what the terminal shows, and whether the block ended well.
func (p *person) pastes(block string) (said string, ok bool) {
	p.Helper()
	if p.shell == nil {
		p.opens()
	}
	p.mu.Lock()
	p.seen.Reset()
	p.mu.Unlock()
	_, err := p.terminal.WriteString(block + "echo \"===\" \"$?\" \"===\"\n")
	p.must(err)
	closed := false
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(2 * time.Millisecond) {
		p.mu.Lock()
		said = strings.ReplaceAll(p.seen.String(), "\r\n", "\n")
		p.mu.Unlock()
		if !closed && strings.Contains(said, "this terminal takes no more commands. Close it.") {
			closed = true
			_, err := p.terminal.WriteString("\x04") // the end of all that it reads
			p.must(err)
		}
		if found := ended.FindStringSubmatch(said); found != nil {
			return said, found[1] == "0"
		}
		select {
		case <-p.over:
			p.leaves()
			return said + "\nThe terminal is gone.", false
		default:
		}
		if time.Now().After(end) {
			p.Fatal(said + "\nThis block does not end.")
		}
	}
}
