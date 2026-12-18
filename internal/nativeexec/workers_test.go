package nativeexec

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type table struct {
	t    *testing.T
	root string
}

func newTable(t *testing.T, boot string) table {
	p := table{t, t.TempDir()}
	p.write("sys/kernel/random/boot_id", boot+"\n")
	return p
}

func (p table) write(name, data string) {
	p.t.Helper()
	path := filepath.Join(p.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// process writes a stat line whose 22nd field is start, after a command name
// that holds a closing parenthesis and spaces.
func (p table) process(pid int, command, state string, start uint64, environ ...string) {
	dir := strconv.Itoa(pid)
	fields := []string{state, "1", strconv.Itoa(pid), strconv.Itoa(pid)}
	for len(fields) < 19 {
		fields = append(fields, "0")
	}
	fields = append(fields, strconv.FormatUint(start, 10), "0")
	p.write(dir+"/stat", dir+" ("+command+") x) "+strings.Join(fields, " ")+"\n")
	p.write(dir+"/comm", command+"\n")
	p.write(dir+"/environ", strings.Join(environ, "\x00")+"\x00")
}

// Proves: SAFETY-60
func TestSelfIdentifiesTheDispatchingProcess(t *testing.T) {
	p := newTable(t, "boot-1")
	p.process(os.Getpid(), "bootwright", "R", 4711)
	w, err := Processes{Root: p.root}.Self()
	if err != nil || w.Boot != "boot-1" || w.PID != os.Getpid() || w.Start != 4711 || w.UID != os.Geteuid() || len(w.Marker) != 32 {
		t.Fatal(w, err)
	}
	again, _ := Processes{Root: p.root}.Self()
	if again.Marker == w.Marker {
		t.Fatal("two attempts share a marker")
	}
	if _, err = (Processes{Root: t.TempDir()}).Self(); err == nil {
		t.Fatal("dispatched without a boot id")
	}
}

// Proves: SAFETY-60
func TestEveryToolOfAnAttemptCarriesItsMarker(t *testing.T) {
	process, _ := prepare(WithWorker(t.Context(), "m-1"), Command{Path: "/usr/bin/true", Env: []string{"PATH=/usr/bin"}})
	if strings.Join(process.Env, " ") != "PATH=/usr/bin "+WorkerVariable+"=m-1" {
		t.Fatal(process.Env)
	}
	if process, _ = prepare(t.Context(), Command{Path: "/usr/bin/true"}); len(process.Env) != 0 {
		t.Fatal("a process outside an attempt carries a marker", process.Env)
	}

	ctx := WithWorker(t.Context(), "m-2")
	closed := exec.Command("/usr/bin/true")
	closed.Env = []string{"PATH=/usr/bin"}
	if Marked(ctx, closed); strings.Join(closed.Env, " ") != "PATH=/usr/bin "+WorkerVariable+"=m-2" {
		t.Fatal("a closed environment lost the marker", closed.Env)
	}
	inherited := Marked(ctx, exec.Command("/usr/bin/true"))
	if len(inherited.Env) != len(os.Environ())+1 || inherited.Env[len(inherited.Env)-1] != WorkerVariable+"=m-2" {
		t.Fatal("an inherited environment must keep its variables and gain the marker", inherited.Env)
	}
	if outside := Marked(t.Context(), exec.Command("/usr/bin/true")); outside.Env != nil {
		t.Fatal("a process outside an attempt was given an environment", outside.Env)
	}
}

// Proves: SAFETY-61
func TestSurvivorsOfARecordedWorker(t *testing.T) {
	marker := "0123456789abcdef0123456789abcdef"
	w := Worker{Boot: "boot-1", PID: 900001, Start: 50, UID: os.Geteuid(), Marker: marker}
	mark := WorkerVariable + "=" + marker

	p := newTable(t, "boot-1")
	p.process(900002, "python3", "S", 60, "HOME=/x", WorkerVariable+"=other")
	p.process(900003, "ssh", "Z", 61, mark)
	p.process(900001, "bootwright", "S", 51)
	live, err := Processes{Root: p.root}.Survivors(w)
	if err != nil || len(live) != 0 {
		t.Fatal("a reused process id, another marker or a zombie kept the worker alive", live, err)
	}

	p.process(900004, "ssh", "S", 70, "PATH=/usr/bin", mark, "TMPDIR=/t")
	p.process(900001, "bootwright", "S", 50)
	live, err = Processes{Root: p.root}.Survivors(w)
	if err != nil || len(live) != 2 || live[0] != (Survivor{900001, "bootwright", 900001, 900001}) || live[1] != (Survivor{900004, "ssh", 900004, 900004}) {
		t.Fatal("the dispatching process and a marked descendant must be named", live, err)
	}

	p.process(900006, "ansible-playboo", "Z", 90)
	p.write("900006/task/900007/environ", mark+"\x00")
	if live, err = (Processes{Root: p.root}).Survivors(w); err != nil || len(live) != 3 || live[2].PID != 900006 {
		t.Fatal("a zombie leader whose marked threads still run must be named", live, err)
	}

	p.write("sys/kernel/random/boot_id", "boot-2\n")
	if live, err = (Processes{Root: p.root}).Survivors(w); err != nil || len(live) != 0 {
		t.Fatal("a reboot ended every process of the worker", live, err)
	}

	if _, err = (Processes{Root: p.root}).Survivors(Worker{Boot: "boot-2", PID: 1}); err == nil {
		t.Fatal("an identity without a marker proves nothing")
	}

	if os.Geteuid() != 0 {
		p.write("sys/kernel/random/boot_id", "boot-1\n")
		hidden := filepath.Join(p.root, "900005")
		p.process(900005, "ssh", "S", 80, mark)
		if err = os.Chmod(filepath.Join(hidden, "environ"), 0); err != nil {
			t.Fatal(err)
		}
		var unreadable UnreadableError
		if _, err = (Processes{Root: p.root}).Survivors(w); !errors.As(err, &unreadable) || unreadable.PID != 900005 {
			t.Fatal("an unreadable process of the worker's user proved its stop", err)
		}
		other := w
		other.UID = os.Geteuid() + 1
		root := Processes{Root: p.root, euid: func() int { return 0 }}
		if live, err := root.Survivors(other); err != nil || len(live) != 3 || slices.ContainsFunc(live, func(s Survivor) bool { return s.PID == 900005 }) {
			t.Fatal("root must skip an unreadable process of another user", live, err)
		}
		reader := Processes{Root: p.root, euid: func() int { return other.UID }}
		if _, err = reader.Survivors(other); !errors.As(err, &unreadable) {
			t.Fatal("a reader that is not root proved a stop past an environment it cannot read", err)
		}
	}
	if _, err = (Processes{Root: p.root, euid: func() int { return 4000 }}).Survivors(Worker{Boot: "boot-1", PID: 900001, Start: 50, UID: 0, Marker: marker}); err == nil || !strings.Contains(err.Error(), "runs as user 4000") {
		t.Fatal("a reader that is not root checked the processes of a root worker", err)
	}
}

// Proves: SAFETY-61
func TestSurvivorsNeedTwoAgreeingReads(t *testing.T) {
	marker := "0123456789abcdef0123456789abcdef"
	w := Worker{Boot: "boot-1", PID: 900001, Start: 50, UID: os.Geteuid(), Marker: marker}
	p := newTable(t, "boot-1")
	reads := 0
	flicker := func(pass int) {
		reads++
		if pass%2 == 0 {
			p.process(900020, "ssh", "S", 70, WorkerVariable+"="+marker)
			return
		}
		if err := os.RemoveAll(filepath.Join(p.root, "900020")); err != nil {
			t.Fatal(err)
		}
	}
	live, err := Processes{Root: p.root, pass: flicker}.Survivors(w)
	if err != nil || reads != scans || len(live) != 1 || live[0].PID != 900020 {
		t.Fatal("reads that never agree must name every process that any read found", reads, live, err)
	}

	reads = 0
	gone := func(pass int) {
		reads++
		if pass == 0 {
			p.process(900020, "ssh", "S", 70, WorkerVariable+"="+marker)
			return
		}
		if err := os.RemoveAll(filepath.Join(p.root, "900020")); err != nil {
			t.Fatal(err)
		}
	}
	if live, err = (Processes{Root: p.root, pass: gone}).Survivors(w); err != nil || len(live) != 0 || reads != 3 {
		t.Fatal("a process that ended during the first read must be read again before the stop is found", reads, live, err)
	}
}
