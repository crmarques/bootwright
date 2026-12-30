package store

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store/cut"
	"github.com/crmarques/bootwright/internal/store/git"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// The test program is also the process that dies: with BOOTWRIGHT_STORE_TEST it runs one action, and ends itself with
// SIGKILL at the given step of a write.
func TestMain(m *testing.M) {
	action := os.Getenv("BOOTWRIGHT_STORE_TEST")
	if action == "" {
		os.Exit(m.Run())
	}
	at, _ := strconv.Atoi(os.Getenv("BOOTWRIGHT_STORE_CUT"))
	var steps atomic.Int64
	cut.At = func(name string) {
		if steps.Add(1) == int64(at) {
			fmt.Println("cut at", name)
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	if err := actions[action](context.Background(), os.Args[1]); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("steps:", steps.Load())
	os.Exit(0)
}

func at(root string) Store {
	return Store{Base: filepath.Join(root, "base"), User: os.Getuid(), Build: "test"}
}

func locked(root string, do func(*Writer) error) error {
	c, err := at(root).Open("lab")
	if err != nil {
		return err
	}
	w, err := c.Lock("apply")
	if err != nil {
		return err
	}
	defer w.Unlock()
	return do(w)
}

var actions = map[string]func(context.Context, string) error{
	"init": func(ctx context.Context, root string) error {
		_, err := at(root).Init(ctx, "new", filepath.Join(root, "input"))
		return err
	},
	"put": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error {
			commit, err := w.Head(ctx)
			return errors.Join(err, w.Put(done("KubernetesCluster/hub", commit, "2")))
		})
	},
	"drop": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error { return w.Drop("KubernetesCluster/hub") })
	},
	"secret": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error {
			return w.ChangeKeyring(func(ring keyring.Ring) error {
				return ring.Set("Secret/given", keyring.Spec{Type: "token"}, map[string][]byte{"token": []byte("second")})
			})
		})
	},
	"mark": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error {
			first, err := w.States(ctx)
			if err != nil {
				return err
			}
			// State 1 goes from `incomplete` to `applied`.
			_, err = w.MarkApply(ctx, first[len(first)-1].Commit, map[string]string{"KubernetesCluster/hub": "1"})
			return err
		})
	},
	"capture": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error {
			commit, files, err := w.Input(ctx)
			if err != nil {
				return err
			}
			if data, err := fs.ReadFile(files, "input-files/env.yaml"); err != nil || string(data) != "a: 3\n" {
				commit, err = w.Commit(ctx, commit, "Capture", []git.Change{{Path: "input-files/env.yaml", Data: []byte("a: 3\n")}})
				if err != nil {
					return err
				}
			}
			if _, err = w.MarkCapture(ctx, commit, map[string]string{"KubernetesCluster/hub": "3"}); err != nil {
				return err
			}
			records, err := w.Records()
			r := records["KubernetesCluster/hub"]
			r.Known = Source{commit, "3"}
			return errors.Join(err, w.Put(r))
		})
	},
	"copy": func(ctx context.Context, root string) error {
		c, err := at(root).Open("lab")
		if err != nil {
			return err
		}
		from, err := git.Open(ctx, filepath.Join(root, "platform"))
		if err != nil {
			return err
		}
		was := ""
		if list, err := c.Copies(ctx); err != nil {
			return err
		} else if i := slices.IndexFunc(list, func(one Copy) bool { return one.Name == "base" }); i >= 0 {
			was = list[i].Commit
		}
		commit, err := from.Head(ctx)
		return errors.Join(err, c.KeepCopy(ctx, "base", was, commit, from, nil), c.KeepCopy(ctx, "second", "", commit, from, nil))
	},
	"delete": func(ctx context.Context, root string) error { return at(root).remove(ctx, "lab", true) },
	"export": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error { return w.Export(ctx, filepath.Join(root, "file"), passphrase) })
	},
	"import": func(ctx context.Context, root string) error {
		s := at(root)
		s.Base = filepath.Join(root, "base2")
		_, _, err := s.Import(ctx, filepath.Join(root, "before"), filepath.Join(root, "input2"), passphrase, nil)
		return err
	},
	"rebuild": func(ctx context.Context, root string) error {
		s := at(root)
		s.Base = filepath.Join(root, "base2")
		_, _, err := s.Import(ctx, filepath.Join(root, "before"), filepath.Join(root, "input2"), passphrase, again(0))
		return err
	},
	"hold": func(ctx context.Context, root string) error {
		return locked(root, func(w *Writer) error {
			fmt.Println("ready")
			_, err := bufio.NewReader(os.Stdin).ReadString('\n')
			return err
		})
	},
}

func helper(action, root string, step int) *exec.Cmd {
	cmd := exec.Command(os.Args[0], root)
	cmd.Env = append(os.Environ(), "BOOTWRIGHT_STORE_TEST="+action, "BOOTWRIGHT_STORE_CUT="+strconv.Itoa(step))
	return cmd
}

// Each action is killed at each of its steps, every time in a new copy. Then everything can still be read, as it was
// before or as it is after, and the same action ends well.
//
// Proves: CONTEXT-7, SECRETS-22, SECRETS-115, CONTEXT-15, COPIES-2
func TestEveryCutLeavesTheOldOrTheNew(t *testing.T) {
	s, c, repository, last := filled(t)
	root := filepath.Dir(repository)
	server, repo, first, newest := platform(t)
	ok(t, c.KeepCopy(t.Context(), "base", "", first, repo, nil))
	ok(t, os.CopyFS(filepath.Join(root, "platform"), os.DirFS(server)))
	before := export(t, c)
	ok(t, os.Rename(before, filepath.Join(root, "before")))
	if s.Base != at(root).Base {
		t.Fatal("the fixture has another layout")
	}
	value := func(c *Context) string {
		return string(must[keyring.Ring](t)(c.Keyring())["Secret/given"].Parts["token"])
	}
	// after says whether the action has had its effect, and fails when it is anything in between.
	after := map[string]func(t *testing.T, root string) bool{
		"init": func(t *testing.T, root string) bool {
			c, err := at(root).Open("new")
			if fail.Code(err) == "cli.unknown" {
				return false
			}
			ok(t, err)
			records, ring, states := content(t, c)
			if len(records)+len(ring)+len(states) != 0 {
				t.Fatal("not empty")
			}
			return true
		},
		"put": func(t *testing.T, root string) bool {
			records, _, _ := content(t, must[*Context](t)(at(root).Open("lab")))
			return records["KubernetesCluster/hub"].Built.Digest == "2"
		},
		"drop": func(t *testing.T, root string) bool {
			records, ring, _ := content(t, must[*Context](t)(at(root).Open("lab")))
			if len(records) == 0 && len(ring) != 2 {
				t.Fatal("a value of the unit is there without its record")
			}
			return len(records) == 0
		},
		"secret": func(t *testing.T, root string) bool {
			text := value(must[*Context](t)(at(root).Open("lab")))
			if text != "given" && text != "second" {
				t.Fatal(text)
			}
			return text == "second"
		},
		"mark": func(t *testing.T, root string) bool {
			c := must[*Context](t)(at(root).Open("lab"))
			_, _, states := content(t, c)
			if len(states) != 2 {
				t.Fatal(states)
			}
			names := tags(t, filepath.Join(root, "input"))
			if len(names) != 2 {
				t.Fatal(names)
			}
			return states[1].Name == Applied && slices.Contains(names, "bootwright/lab/1/applied")
		},
		"capture": func(t *testing.T, root string) bool {
			c := must[*Context](t)(at(root).Open("lab"))
			records, _, states := content(t, c)
			commit, files, err := c.Input(t.Context()) // so nothing is left uncommitted
			ok(t, err)
			known := records["KubernetesCluster/hub"].Known
			switch text := string(must[[]byte](t)(fs.ReadFile(files, "input-files/env.yaml"))); {
			case text == "a: 2\n" && commit == last && len(states) == 2 && known.Commit == last:
				return false
			case text != "a: 3\n" || plain(t, c.Repository, "rev-parse", "HEAD~1") != last:
				t.Fatal(text, commit)
			}
			return known.Commit == commit && states[0].Name == Captured && states[0].Commit == commit
		},
		"copy": func(t *testing.T, root string) bool {
			c := must[*Context](t)(at(root).Open("lab"))
			one, second := theCopy(t, c, "base"), theCopy(t, c, "second")
			if one.Commit != first && one.Commit != newest || one.Fetched.IsZero() || second.Commit != "" && one.Commit != newest {
				t.Fatal(one, second)
			}
			must[fs.FS](t)(c.CopyFiles(t.Context(), one.Commit))
			return second.Commit == newest && !second.Fetched.IsZero()
		},
		"delete": func(t *testing.T, root string) bool {
			c, err := at(root).Open("lab")
			if fail.Code(err) == "cli.unknown" {
				return true
			}
			ok(t, err)
			content(t, c)
			return false
		},
		"export": func(t *testing.T, root string) bool {
			file := filepath.Join(root, "file")
			if _, err := os.Lstat(file); err != nil {
				return false
			}
			must[*archive](t)(unpack(must[[]byte](t)(readExport(file, passphrase))))
			return true
		},
	}
	imported := func(rebuild bool) func(t *testing.T, root string) bool {
		return func(t *testing.T, root string) bool {
			s := at(root)
			s.Base = filepath.Join(root, "base2")
			got, err := s.Open("lab")
			if fail.Code(err) == "cli.unknown" {
				return false
			}
			ok(t, err)
			if commit, _, err := got.Input(t.Context()); err != nil || commit != last {
				t.Fatal(commit, err)
			}
			if rebuild {
				if records, ring, _ := content(t, got); len(records) != 0 || len(ring) != 2 {
					t.Fatal(len(records), len(ring))
				}
				return true
			}
			same(t, c, got)
			if one := theCopy(t, got, "base"); one.Commit != first || one.Fetched != theCopy(t, c, "base").Fetched {
				t.Fatal(one)
			}
			if names := tags(t, filepath.Join(root, "input2")); len(names) != 2 {
				t.Fatal(names)
			}
			return true
		}
	}
	after["import"], after["rebuild"] = imported(false), imported(true)
	run := func(action, root string, step int) (out string, err error) {
		data, err := helper(action, root, step).CombinedOutput()
		return string(data), err
	}
	// The context names the real path of its input repository, so each copy gets that path anew.
	copied := func(t *testing.T) string {
		work := t.TempDir()
		if out, err := exec.Command("/usr/bin/cp", "-a", root+"/.", work).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		about := filepath.Join(work, "base/contexts/lab/context.json")
		text := strings.Replace(string(must[[]byte](t)(os.ReadFile(about))), root, work, 1)
		ok(t, os.WriteFile(about, []byte(text), 0o600))
		return work
	}
	for action, isDone := range after {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			work, steps := copied(t), 0
			out, err := run(action, work, 0)
			if _, scanErr := fmt.Sscanf(out, "steps: %d", &steps); err != nil || scanErr != nil || steps == 0 || !isDone(t, work) {
				t.Fatal(err, steps, out)
			}
			for n := 1; n <= steps; n++ {
				t.Run(strconv.Itoa(n), func(t *testing.T) {
					t.Parallel()
					work := copied(t)
					out, err := run(action, work, n)
					if err == nil || !strings.HasPrefix(out, "cut at ") {
						t.Fatal("it was not cut:", err, out)
					}
					if !isDone(t, work) {
						if again, err := run(action, work, 0); err != nil || !isDone(t, work) {
							t.Fatal(out, "then:", err, again)
						}
					}
					if action == "copy" { // the next fetch takes away what a killed one left
						out, err := run(action, work, 0)
						if left := must[[]string](t)(filepath.Glob(filepath.Join(work, "base/contexts/lab/copies", unfinished+"*"))); err != nil || len(left) != 0 {
							t.Fatal(err, out, left)
						}
					}
					// The next commands take away what a killed one left.
					if action != "init" {
						if out, err := run("init", work, 0); err != nil {
							t.Fatal(err, out)
						}
					}
					if c, err := at(work).Open("lab"); err == nil {
						must[*Writer](t)(c.Lock("apply")).Unlock()
					}
					for _, pattern := range []string{"", "*/", "*/records/"} {
						if left := must[[]string](t)(filepath.Glob(filepath.Join(work, "base/contexts", pattern+unfinished+"*"))); len(left) != 0 {
							t.Fatal(left)
						}
					}
				})
			}
		})
	}
}

// Proves: CONTEXT-5
func TestTwoProcesses(t *testing.T) {
	_, c, repository, _ := filled(t)
	cmd := helper("hold", filepath.Dir(repository), 0)
	in := must[interface{ Close() error }](t)(cmd.StdinPipe())
	out := must[interface{ Read([]byte) (int, error) }](t)(cmd.StdoutPipe())
	ok(t, cmd.Start())
	defer cmd.Process.Kill()
	defer in.Close()
	if line := must[string](t)(bufio.NewReader(out).ReadString('\n')); line != "ready\n" {
		t.Fatal(line)
	}
	_, err := c.Lock("destroy")
	wantCode(t, err, "context.busy", fmt.Sprintf("`bootwright apply` (process %d)", cmd.Process.Pid))
	if command, since := c.Running(); command != "apply" || since.IsZero() {
		t.Fatal(command)
	}
	content(t, c) // reading goes on
	if _, _, err := c.Input(t.Context()); err != nil {
		t.Fatal(err)
	}
	ok(t, cmd.Process.Kill())
	cmd.Wait()
	if command, _ := c.Running(); command != "" {
		t.Fatal(command)
	}
	// A program that the killed one was just starting keeps its lock for a moment.
	late := must[*os.File](t)(os.Open(c.path("lock")))
	ok(t, unix.Flock(int(late.Fd()), unix.LOCK_EX))
	time.AfterFunc(400*time.Millisecond, func() { late.Close() })
	w := must[*Writer](t)(c.Lock("destroy"))
	_, err = c.Lock("apply")
	wantCode(t, err, "context.busy", "`bootwright destroy`")
	w.Unlock()
	must[*Writer](t)(c.Lock("apply")).Unlock()
}

func TestLockOfAReplacedContext(t *testing.T) {
	s, c, repository, _ := fixture(t)
	ok(t, s.remove(t.Context(), "lab", false))
	_, err := c.Lock("apply")
	wantCode(t, err, "context.damaged", "missing")
	must[*Context](t)(s.Init(t.Context(), "lab", repository))
	_, err = c.Lock("apply")
	wantCode(t, err, "cli.no-context", "another one")
	must[*Writer](t)(must[*Context](t)(s.Open("lab")).Lock("apply")).Unlock()
}
