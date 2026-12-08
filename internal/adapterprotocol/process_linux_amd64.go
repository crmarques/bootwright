//go:build linux && amd64

package adapterprotocol

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// parentDeath is the signal the kernel sends a lifecycle adapter when the
// thread that started it dies, and the one that stops an adapter's tree. The
// supervisor arms the same signal for itself and ends its whole tree on it.
const parentDeath = syscall.SIGTERM

// entrypoint refuses an interpreter that is not the isolated controller venv
// before any Ansible code loads; the venv's own site supplies its packages.
const entrypoint = `import sys
if not (sys.flags.isolated and sys.flags.dont_write_bytecode and sys.prefix != sys.base_prefix):
    sys.exit(2)
path = sys.argv.pop(1)
with open(path, 'rb') as stream:
    code = compile(stream.read(), path, 'exec')
exec(code, {'__name__': '__main__', '__file__': path})
`

// Run starts the adapter the invocation names, supervises it through the
// protocol its judge reads, and reports how the run ended. It returns only
// once the adapter is reaped and its result channel is closed or drained.
func Run(ctx context.Context, invocation Invocation, judge Judge) Ending {
	command := compose(invocation)
	output, childOutput, err := os.Pipe()
	if err != nil {
		return Ending{Kind: ResultChannel}
	}
	defer output.Close()
	defer childOutput.Close()
	childInput, input, err := os.Pipe()
	if err != nil {
		return Ending{Kind: AuthorizationChannel}
	}
	defer childInput.Close()
	defer input.Close()
	tree, err := treeLock()
	if err != nil {
		return Ending{Kind: NotStarted}
	}
	defer tree.Close()
	command.ExtraFiles = []*os.File{childOutput, childInput, tree}
	for _, lock := range []*os.File{invocation.Lock, invocation.AutomationLock} {
		if lock != nil {
			command.ExtraFiles = append(command.ExtraFiles, lock)
		}
	}
	command.Stdout, command.Stderr = invocation.Output, invocation.Output
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A descendant that inherited the adapter's own output would hold Wait
	// until it exits; the longest drain bounds it, and the output it still
	// held is cut.
	command.WaitDelay = judge.Drain(true)
	if invocation.Lifecycle {
		command.SysProcAttr.Pdeathsig = parentDeath
	}
	if invocation.Starting != nil {
		if err := invocation.Starting(); err != nil {
			return Ending{Kind: Aborted, Failure: err}
		}
	}
	started, gone, waited, reap := start(command)
	if err := <-started; err != nil {
		return Ending{Kind: NotStarted}
	}
	childOutput.Close()
	childInput.Close()
	closeOutsideForks(tree)
	run := &session{invocation: invocation, judge: judge, command: command, input: input, output: output, gone: gone, waited: waited, reap: reap}
	return run.supervise(ctx)
}

// compose builds the one adapter command line. -u is what makes the retained
// output readable while the run is still going: a child whose stdout is a pipe
// holds roughly eight kilobytes back until it exits, and -E is implied by -I,
// so PYTHONUNBUFFERED cannot do this. Only a lifecycle run passes the marker
// that ties the supervisor to its invocation.
func compose(invocation Invocation) *exec.Cmd {
	collection := filepath.Join(invocation.Automation, "collections/ansible_collections/bootwright/core")
	arguments := append(slices.Clone(invocation.Arguments), "-u", "-I", "-B", "-c", entrypoint,
		filepath.Join(collection, "plugins/module_utils/controller_supervisor.py"))
	if invocation.Lifecycle {
		arguments = append(arguments, "--lifecycle")
	}
	arguments = append(arguments, "--tree-lock", strconv.Itoa(treeLockDescriptor),
		"--termination", seconds(TerminationCeiling))
	if invocation.Grace > 0 {
		arguments = append(arguments, "--grace", seconds(invocation.Grace))
	}
	if invocation.Forks > 1 {
		arguments = append(arguments, "--forks", strconv.Itoa(invocation.Forks))
	}
	if invocation.Check {
		arguments = append(arguments, "--check")
	}
	arguments = append(arguments, "-i", invocation.Inventory, "--extra-vars", "@"+invocation.Variables,
		filepath.Join(collection, "playbooks", invocation.Playbook))
	command := invocation.Command(invocation.Program, arguments...)
	command.Dir = invocation.Automation
	command.Env = append(slices.Clone(invocation.Environment),
		"ANSIBLE_CONFIG="+filepath.Join(invocation.Automation, "ansible.cfg"),
		"ANSIBLE_COLLECTIONS_PATH="+filepath.Join(invocation.Automation, "collections"),
		"ANSIBLE_LOCAL_TEMP="+invocation.LocalTemp, "ANSIBLE_REMOTE_TEMP="+invocation.RemoteTemp,
		"ANSIBLE_NOCOLOR=1", "ANSIBLE_FORCE_COLOR=0", "ANSIBLE_LOAD_CALLBACK_PLUGINS=0",
		"TMPDIR="+invocation.Scratch, "PATH=/usr/bin:/usr/sbin")
	command.Env = append(command.Env, pluginEnvironment(collection)...)
	if invocation.Lifecycle {
		command.Env = append(command.Env, "BOOTWRIGHT_STOP_RECORD=1")
	}
	return command
}

func pluginEnvironment(collection string) []string {
	paths := []struct{ variable, directory string }{
		{"ACTION_PLUGINS", "action"}, {"BECOME_PLUGINS", "become"},
		{"CACHE_PLUGINS", "cache"}, {"CALLBACK_PLUGINS", "callback"},
		{"CLICONF_PLUGINS", "cliconf"}, {"CONNECTION_PLUGINS", "connection"},
		{"DOC_FRAGMENT_PLUGINS", "doc_fragments"}, {"FILTER_PLUGINS", "filter"},
		{"HTTPAPI_PLUGINS", "httpapi"}, {"INVENTORY_PLUGINS", "inventory"},
		{"LOOKUP_PLUGINS", "lookup"}, {"NETCONF_PLUGINS", "netconf"},
		{"STRATEGY_PLUGINS", "strategy"}, {"TERMINAL_PLUGINS", "terminal"},
		{"TEST_PLUGINS", "test"}, {"VARS_PLUGINS", "vars"},
		{"LIBRARY", "modules"}, {"MODULE_UTILS", "module_utils"},
	}
	environment := make([]string, 0, len(paths))
	for _, path := range paths {
		environment = append(environment, "ANSIBLE_"+path.variable+"="+filepath.Join(collection, "plugins", path.directory))
	}
	return environment
}

func seconds(bound time.Duration) string {
	return strconv.FormatFloat(bound.Seconds(), 'f', -1, 64)
}

func treeLock() (*os.File, error) {
	fd, err := unix.MemfdCreate("bootwright-tree", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "bootwright-tree")
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func closeOutsideForks(file *os.File) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	_ = file.Close()
}

// start forks the adapter from a goroutine locked to its OS thread until the
// adapter is reaped. The kernel sends Pdeathsig when the creating thread dies,
// not the process (syscall.SysProcAttr, https://go.dev/issue/27505), and the
// runtime ends a thread whose locked goroutine exits.
func start(command *exec.Cmd) (<-chan error, <-chan leaderExit, <-chan error, chan<- struct{}) {
	started, exited, waited, reap := make(chan error, 1), make(chan leaderExit, 1), make(chan error, 1), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := command.Start(); err != nil {
			started <- err
			return
		}
		started <- nil
		go observeExit(command.Process.Pid, exited)
		<-reap
		waited <- command.Wait()
	}()
	return started, exited, waited, reap
}

const (
	childExited = 1
	childKilled = 2
	childDumped = 3
)

// leaderExit is the adapter's end, read before its reap; unknown reads as a kill.
type leaderExit struct {
	status int
	signal syscall.Signal
	known  bool
}

func observeExit(pid int, exited chan<- leaderExit) {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			exited <- leaderExit{}
			return
		}
		exited <- exitOfChild(&info)
		return
	}
}

// exitedNow reports, without reaping, that the adapter already exited.
func exitedNow(pid int) bool {
	var info unix.Siginfo
	err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
	return err == nil && info.Signo == int32(syscall.SIGCHLD)
}

// exitOfChild reads si_status, unnamed in unix.Siginfo, after si_pid and si_uid.
func exitOfChild(info *unix.Siginfo) leaderExit {
	fields := reflect.ValueOf(info).Elem().Field(4)
	if fields.Kind() != reflect.Array || fields.Len() < 12 {
		return leaderExit{}
	}
	var raw [4]byte
	for i := range raw {
		raw[i] = byte(fields.Index(8 + i).Uint())
	}
	status := int(int32(binary.LittleEndian.Uint32(raw[:])))
	switch info.Code {
	case childExited:
		return leaderExit{status: status, known: true}
	case childKilled, childDumped:
		return leaderExit{signal: syscall.Signal(status), known: true}
	}
	return leaderExit{}
}

func (e leaderExit) failed() bool { return !e.known || e.signal != 0 || e.status != 0 }

func (e leaderExit) end() leaderEnd {
	switch {
	case !e.known || e.signal != 0 || e.status == terminationUnproven:
		return unprovenEnd
	case e.status == terminationProven:
		return provenEnd
	}
	return plainEnd
}

func (e leaderExit) describe() string {
	switch {
	case !e.known:
		return ""
	case e.signal != 0:
		return "signal " + signalName(e.signal)
	}
	return "exit status " + strconv.Itoa(e.status)
}

// session is one run's progress through the protocol: what the adapter
// reported and how far ending its process tree has gone.
type session struct {
	invocation Invocation
	judge      Judge
	command    *exec.Cmd
	input      io.WriteCloser
	output     *os.File
	gone       <-chan leaderExit
	waited     <-chan error
	reap       chan<- struct{}
	reaping    bool
	reading    bool
	cancelled  <-chan struct{}
	drain      <-chan time.Time
	timer      *time.Timer
	// drainDue is a drain deferred until an exited adapter is reaped.
	drainDue     bool
	backstop     <-chan time.Time
	ceiling      *time.Timer
	pastBackstop bool
	poll         <-chan time.Time
	ticker       *time.Ticker
	proving      bool
	exitSeen     bool
	signaled     bool
	leader       leaderEnd
	ending       Ending
	ended        bool
	// exited marks an ending that is only the adapter's failed exit. A
	// record written before that exit can be read after it, and is judged as
	// if it had been read first: the failure it names, or a record the judge
	// refuses, then replaces the failed exit.
	exited bool
	// undelivered marks an acknowledgement no adapter process could receive.
	// The protocol has ended, and what follows is judged as if the adapter
	// had exited first: it authorizes nothing and proves no result.
	undelivered bool
	canceled    bool
	timedOut    bool
	refused     bool
	completed   bool
	result      Record
	stopping    bool
	groupKilled bool
	unended     bool
}

func (s *session) supervise(ctx context.Context) Ending {
	records := make(chan Record, 8)
	readResult := make(chan error, 1)
	go func() {
		readResult <- Read(s.output, s.invocation.Admission, s.invocation.Shape, records)
		close(records)
	}()
	defer s.release()
	s.cancelled, s.reading = ctx.Done(), true
	for s.reading || s.waited != nil || s.proving {
		select {
		case <-s.cancelled:
			s.cancel(ctx)
		case <-s.drain:
			s.drained()
		case exit := <-s.gone:
			s.left(exit)
		case <-s.backstop:
			s.backstop, s.pastBackstop = nil, true
			s.unended = s.unended || !s.exitSeen || s.proving
			s.proving = false
			s.killGroup()
		case <-s.poll:
			s.probeGroup()
		case waitErr := <-s.waited:
			s.reaped(waitErr)
		case record, open := <-records:
			if open {
				s.receive(ctx, record)
			} else {
				records, s.reading = nil, false
				s.readEnded(<-readResult)
				s.decide()
			}
		}
	}
	return s.outcome()
}

func (s *session) release() {
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.ceiling != nil {
		s.ceiling.Stop()
	}
	if s.ticker != nil {
		s.ticker.Stop()
	}
}

// left keeps an unstopped adapter unreaped, so its group ID stays its own.
func (s *session) left(exit leaderExit) {
	s.gone, s.exitSeen, s.leader = nil, true, exit.end()
	if exit.known && exit.failed() && !s.ended {
		s.end(FailedExit, nil)
		if !s.stopping {
			s.ending.Exit = exit.describe()
		}
		s.exited = true
	}
	switch {
	case s.stopping:
		s.killGroup()
		s.reapLeader()
	case s.reading:
		s.arm(s.judge.Drain(s.canceled))
	default:
		s.reapLeader()
	}
}

func (s *session) decide() {
	if s.exitSeen && !s.stopping && !s.reading {
		s.reapLeader()
	}
}

func (s *session) reapLeader() {
	if !s.reaping {
		s.reaping = true
		close(s.reap)
	}
}

// settle: a signaled supervisor proves its tree ended only by its proven
// status; one that exited plainly before the stop, by its emptied group.
func (s *session) settle() {
	switch {
	case s.signaled:
		s.unended = s.unended || s.leader != provenEnd
	case s.leader == unprovenEnd || s.pastBackstop:
		s.unended = true
	case !s.unended:
		s.proving = true
		s.ticker = time.NewTicker(10 * time.Millisecond)
		s.poll = s.ticker.C
		s.probeGroup()
	}
}

// probeGroup: a group ID stays allocated while any member lives.
func (s *session) probeGroup() {
	if s.proving && errors.Is(syscall.Kill(-s.command.Process.Pid, 0), syscall.ESRCH) {
		s.proving, s.poll = false, nil
		s.ticker.Stop()
	}
}

// arm starts the one bounded drain. A descendant that inherited the result
// channel keeps it open after the adapter is gone, and without a drain the run
// would wait on it forever.
func (s *session) arm(grace time.Duration) {
	if s.timer == nil {
		s.timer = time.NewTimer(grace)
		s.drain = s.timer.C
	}
}

func (s *session) end(kind Kind, failure error) {
	s.ended, s.ending = true, Ending{Kind: kind, Failure: failure}
}

// cancel ends the protocol on cancellation or the deadline. It stops the
// adapter's whole tree unless its judge spares it, which only a run that does
// not stop on a breach may do; a spared tree only loses its acknowledgement
// channel and is drained.
func (s *session) cancel(ctx context.Context) {
	if s.canceled {
		return
	}
	s.canceled, s.cancelled = true, nil
	s.timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	if s.invocation.StopOnBreach || !s.judge.Spare() {
		s.stop()
		return
	}
	s.input.Close()
	s.arm(s.judge.Drain(true))
}

// breach ends the protocol on a refused record or an unreadable channel.
// Closing the acknowledgement channel releases whatever waits on it.
func (s *session) breach() {
	s.input.Close()
	if s.invocation.StopOnBreach {
		s.stop()
	}
}

// stop ends the adapter's whole tree. The adapter is signaled first: its
// supervisor ends every descendant on that signal, including an Ansible
// worker in a session of its own that a group kill never reaches, and a group
// kill first would end the supervisor before it could.
func (s *session) stop() {
	defer s.input.Close()
	if s.stopping {
		return
	}
	s.stopping = true
	s.ceiling = time.NewTimer(s.invocation.Grace + TerminationCeiling + terminationMargin)
	s.backstop = s.ceiling.C
	switch {
	case !s.exitSeen && !exitedNow(s.command.Process.Pid):
		s.signaled = true
		_ = s.command.Process.Signal(parentDeath)
	case !s.exitSeen:
	case !s.reaping:
		s.killGroup()
		s.reapLeader()
	case s.waited == nil:
		s.settle()
	}
}

func (s *session) killGroup() {
	if s.stopping && !s.groupKilled && !s.reaping {
		s.groupKilled = true
		_ = syscall.Kill(-s.command.Process.Pid, syscall.SIGKILL)
	}
}

func (s *session) drained() {
	s.drain = nil
	if s.exitSeen && s.waited != nil {
		s.drainDue = true
		s.reapLeader()
		return
	}
	s.output.Close()
	if !s.ended {
		s.end(Retained, nil)
	}
}

type leaderEnd uint8

const (
	plainEnd leaderEnd = iota
	provenEnd
	unprovenEnd
)

func (s *session) reaped(waitErr error) {
	s.waited = nil
	if s.stopping {
		s.settle()
	}
	s.arm(s.judge.Drain(s.canceled))
	defer func() {
		if s.drainDue {
			s.drainDue = false
			s.drained()
		}
	}()
	switch {
	case s.ended:
	case errors.Is(waitErr, exec.ErrWaitDelay):
		// Wait reports the cut output only for an adapter that exited zero,
		// and a result the adapter's descendants were still writing beside
		// is no proof.
		s.end(RetainedOutput, nil)
	case waitErr != nil:
		s.end(FailedExit, nil)
		if !s.stopping {
			s.ending.Exit = exitOf(waitErr)
		}
		s.exited = true
	}
}

func (s *session) readEnded(err error) {
	if err == nil {
		return
	}
	// A read the drain's close ends is the runner's own and no record the
	// adapter wrote, so it leaves the failed exit.
	if !s.ended || s.exited && !errors.Is(err, os.ErrClosed) {
		s.end(Incomplete, nil)
		s.ending.Reason = readFault(err)
		s.exited = false
	}
	s.breach()
}

func (s *session) receive(ctx context.Context, record Record) {
	if s.refused && record.Phase != "stopped" {
		return
	}
	verdict := s.judge.Judge(ctx, record, Moment{Open: (!s.ended || s.exited) && !s.canceled, Exited: s.exited || s.undelivered})
	if record.Phase == "stopped" {
		return
	}
	switch {
	case !verdict.Valid:
		// A refused record breaks the protocol whichever of it and the
		// failed exit is read first, so it replaces that failure.
		if !s.ended || s.exited {
			s.end(Invalid, nil)
			s.ending.Reason = "a " + record.Phase + " record this run does not admit at that point"
		}
		s.exited = false
	case verdict.Failure != nil:
		s.end(Named, verdict.Failure)
		s.exited = false
	case record.Phase == "completed":
		s.completed = true
		if !s.exited {
			s.result = record
		}
	}
	if ctx.Err() != nil {
		s.cancel(ctx)
	}
	if verdict.Valid && record.Phase == "refused" {
		// A refusal is the adapter's last record and waits for nothing: the
		// closed channel ends the protocol, and the adapter ends on its own.
		s.refused = s.invocation.Admission == Lifecycle
		s.input.Close()
		return
	}
	if s.ended || s.canceled || s.undelivered {
		s.breach()
		return
	}
	if verdict.Acknowledge {
		s.acknowledge(record)
	}
}

// acknowledge echoes the token before telling the judge. EPIPE proves no delivery and leaves the adapter's exit to decide.
// Other write failures leave delivery uncertain.
func (s *session) acknowledge(record Record) {
	_, err := s.input.Write([]byte("proceed " + record.Ack + "\n"))
	switch {
	case err == nil:
		s.judge.Acknowledged(record)
	case errors.Is(err, syscall.EPIPE):
		s.undelivered = true
		s.breach()
	default:
		s.end(Uncertain, nil)
	}
}

func readFault(err error) string {
	switch {
	case errors.Is(err, errCanonical):
		return "a record is not canonical JSON"
	case errors.Is(err, errPhase):
		return "a record names a phase this run does not admit"
	case errors.Is(err, errRecord):
		return "a record does not carry exactly its phase's members and values"
	case errors.Is(err, errLimit):
		return "the adapter wrote more records than a run admits"
	case errors.Is(err, bufio.ErrTooLong):
		return "a record is longer than its line bound"
	}
	return ""
}

func exitOf(err error) string {
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		return ""
	}
	if status, ok := exited.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return "signal " + signalName(status.Signal())
	}
	return "exit status " + strconv.Itoa(exited.ExitCode())
}

func signalName(signal syscall.Signal) string {
	names := map[syscall.Signal]string{syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGABRT: "SIGABRT",
		syscall.SIGKILL: "SIGKILL", syscall.SIGSEGV: "SIGSEGV", syscall.SIGPIPE: "SIGPIPE", syscall.SIGTERM: "SIGTERM"}
	if name, known := names[signal]; known {
		return name
	}
	return strconv.Itoa(int(signal))
}

func (s *session) outcome() Ending {
	switch {
	case s.unended:
		return Ending{Kind: Unended}
	case s.canceled && !(s.refused && s.timedOut && s.ending.Kind == Named):
		return Ending{Kind: Canceled}
	case s.ended:
		return s.ending
	case !s.completed || s.undelivered:
		return Ending{Kind: NoResult}
	}
	return Ending{Kind: Completed, Outcome: s.result.Outcome, Evidence: slices.Clone(s.result.Evidence), Projection: slices.Clone(s.result.Projection), Warnings: slices.Clone(s.result.Warnings)}
}
