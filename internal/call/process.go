package call

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	cgroupRoot = "/sys/fs/cgroup"
	// markName is in the environment of everything that a call starts. So its processes are found again without a cgroup.
	markName = "BOOTWRIGHT_CALL"
)

func cgroupName(id string) string { return "bootwright-" + id }

// group is all processes of one call: those in its cgroup, those with its mark in their environment, those in the
// session of the launcher, and the children of all these. So one that left the cgroup is found too, for example by
// `systemd-run --scope`. Only root can make a cgroup. Without one, a process is not found that has emptied its
// environment, has its own session and has lost its parent.
//
// Work that a module gives to systemd as a unit or to a container is not part of the group (CALLS-22).
type group struct {
	id     string
	leader int    // the launcher; 0 when nobody knows it any more
	began  int64  // when the launcher began, as in process
	cgroup string // "" when none could be made
}

// start runs the launcher in a new session. The channel closes when it has ended. It is not reaped then, so that its
// number stays its own until everything is ended: reap does it.
func (g *group) start(room *room, cgroup bool, command func() *exec.Cmd) (exited <-chan struct{}, reap func() *os.ProcessState, err error) {
	if cgroup {
		if folder, err := g.newCgroup(room.cgroupFile()); err == nil {
			exited, reap, err = g.launch(command(), folder)
			folder.Close()
			if err == nil {
				return exited, reap, nil
			}
			_ = g.removeCgroup()
		}
		g.cgroup = ""
		_ = os.Remove(room.cgroupFile()) // for CleanUp, it says where the launcher is
	}
	return g.launch(command(), nil)
}

func (g *group) launch(cmd *exec.Cmd, cgroup *os.File) (<-chan struct{}, func() *os.ProcessState, error) {
	// When the core is killed, the module still gets its SIGTERM.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGTERM}
	if cgroup != nil {
		cmd.SysProcAttr.UseCgroupFD, cmd.SysProcAttr.CgroupFD = true, int(cgroup.Fd())
	}
	started, exited := make(chan error), make(chan struct{})
	go func() {
		// For the kernel, the parent is this thread. It must live as long as the launcher.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err != nil {
			return
		}
		for unix.Waitid(unix.P_PID, cmd.Process.Pid, nil, unix.WEXITED|unix.WNOWAIT, nil) == unix.EINTR {
		}
		close(exited)
	}()
	if err := <-started; err != nil {
		return nil, nil, err
	}
	g.leader = cmd.Process.Pid
	if one, ok := readProcess(g.leader); ok {
		g.began = one.start
	}
	return exited, func() *os.ProcessState { _ = cmd.Wait(); return cmd.ProcessState }, nil
}

// newCgroup makes a cgroup below that of the core. It first writes the path to a file, so that CleanUp finds it.
func (g *group) newCgroup(file string) (*os.File, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, err
	}
	_, own, found := strings.Cut("\n"+string(data), "\n0::")
	own, _, _ = strings.Cut(own, "\n")
	if !found {
		return nil, errors.New("this host has no cgroups of version 2")
	}
	g.cgroup = filepath.Join(cgroupRoot, own, cgroupName(g.id))
	if err := os.WriteFile(file, []byte(g.cgroup), 0o600); err != nil {
		return nil, err
	}
	if err := os.Mkdir(g.cgroup, 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(g.cgroup + "/cgroup.kill"); err != nil {
		return nil, errors.Join(err, g.removeCgroup())
	}
	return os.Open(g.cgroup)
}

// end kills everything of the call, and gives the names of what it had to kill. After it, nothing of the call runs. When
// something does not go away within the limit, that is an error.
func (g *group) end(limit time.Duration) (names []string, err error) {
	// A process can start another one while they are looked for. So a look that is not complete counts only twice.
	for quiet, last := 0, time.Now().Add(limit); ; {
		members, complete := g.members()
		if len(members) == 0 && !g.populated() {
			if quiet++; complete || quiet == 2 {
				return names, nil
			}
			continue
		}
		quiet = 0
		if time.Now().After(last) {
			return names, fmt.Errorf("these processes of a call cannot be ended: %s", describe(members))
		}
		if g.cgroup != "" {
			_ = os.WriteFile(g.cgroup+"/cgroup.kill", []byte("1"), 0)
		}
		for _, one := range members {
			if name := describe([]process{one}); !slices.Contains(names, name) {
				names = append(names, name)
			}
			one.kill()
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (g *group) populated() bool {
	if g.cgroup == "" {
		return false
	}
	data, err := os.ReadFile(g.cgroup + "/cgroup.events")
	return err == nil && bytes.Contains(data, []byte("populated 1"))
}

func (g *group) removeCgroup() error {
	if g.cgroup == "" {
		return nil
	}
	var folders []string
	err := filepath.WalkDir(g.cgroup, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			folders = append(folders, path)
		}
		return nil
	})
	for _, folder := range slices.Backward(folders) {
		for range 100 {
			if err = os.Remove(folder); !errors.Is(err, unix.EBUSY) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

type process struct {
	pid, parent, session int
	start                int64 // in ticks since the start of the host
	name                 string
}

func describe(processes []process) string {
	var names []string
	for _, one := range processes {
		names = append(names, fmt.Sprintf("%s (%d)", one.name, one.pid))
	}
	return strings.Join(names, ", ")
}

// members lists the processes of the call that run now. complete says that no other one can have begun meanwhile,
// because no process of the host began while /proc was read.
func (g *group) members() (members []process, complete bool) {
	newest := newestProcess()
	inside := map[int]bool{} // the cgroup
	if g.cgroup != "" {
		_ = filepath.WalkDir(g.cgroup, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				pids, _ := os.ReadFile(path + "/cgroup.procs")
				for _, text := range strings.Fields(string(pids)) {
					pid, _ := strconv.Atoi(text)
					inside[pid] = true
				}
			}
			return nil
		})
	}
	entries, _ := os.ReadDir("/proc")
	mark := []byte("\x00" + markName + "=" + g.id + "\x00")
	var all []process
	found := map[int]bool{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		one, ok := readProcess(pid)
		if !ok {
			continue
		}
		var environment []byte
		if one.start >= g.began && !inside[pid] { // to read it takes long
			environment, _ = os.ReadFile("/proc/" + entry.Name() + "/environ")
		}
		if inside[pid] || g.leader != 0 && one.session == g.leader || bytes.Contains(append([]byte{0}, environment...), mark) {
			found[pid] = true
			members = append(members, one)
			continue
		}
		all = append(all, one)
	}
	for before := -1; before != len(found); {
		before = len(found)
		for _, one := range all {
			if found[one.parent] && !found[one.pid] {
				found[one.pid] = true
				members = append(members, one)
			}
		}
	}
	return members, newest != "" && newest == newestProcess()
}

// newestProcess gives the number that the host gave last.
func newestProcess() string {
	data, _ := os.ReadFile("/proc/loadavg")
	fields := strings.Fields(string(data))
	if len(fields) != 5 {
		return ""
	}
	return fields[4]
}

// readProcess gives false for a process that has ended, also when nobody has reaped it.
func readProcess(pid int) (process, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	open, end := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if err != nil || open < 0 || end < open {
		return process{}, false
	}
	fields := strings.Fields(string(data[end+1:])) // from the third one of proc(5) on
	// A zombie with more than one thread still works: only its first thread has ended.
	if len(fields) < 20 || fields[0] == "Z" && fields[17] == "1" || fields[0] == "X" {
		return process{}, false
	}
	parent, _ := strconv.Atoi(fields[1])
	session, _ := strconv.Atoi(fields[3])
	start, _ := strconv.ParseInt(fields[19], 10, 64)
	return process{pid: pid, parent: parent, session: session, start: start, name: string(data[open+1 : end])}, true
}

func (one process) kill() {
	fd, err := unix.PidfdOpen(one.pid, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	// Its number can belong to a new process by now.
	if now, ok := readProcess(one.pid); ok && now.start == one.start {
		_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
	}
}
