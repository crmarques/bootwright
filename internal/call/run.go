package call

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

const (
	maxMessage = 16 << 20 // bytes of one event or result
	maxFile    = 64 << 20 // bytes of one secret output
)

var endGroup = (*group).end // a test plants a fault here

// running is one call while it runs.
type running struct {
	place *Place
	call  *Call
	room  *room
	hide  Redactor
	log   journal

	step  string         // the last one, as the operator saw it
	kept  map[string]any // the outputs of events, as Keep got them
	alive bool           // something of the call could not be ended, so CleanUp needs its folder
}

// Run starts the call and waits until nothing of it runs any more. Several can run at the same time.
//
// An error is a *fail.Error with the reason of the module or with one of the codes `calls.*`, the error of Keep, or, when
// ctx has ended, one that wraps context.Cause. A `read` that fails is no error: its answer is unknown. A call that was
// complete before it could be stopped counts as complete.
func (p *Place) Run(ctx context.Context, c *Call) (*Result, error) {
	if c.Limit <= 0 {
		return nil, fmt.Errorf("the call %s of %s has no time limit", c.Operation.Name, c.Unit)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	room, err := p.room()
	if err != nil {
		return nil, err
	}
	r := &running{place: p, call: c, room: room, kept: map[string]any{}}
	r.log.out = c.Log
	defer func() {
		if r.alive {
			room.lock.Close()
		} else if err := room.remove(); err != nil {
			r.log.note("not removed: %v", err)
		}
	}()
	if err := r.write(); err != nil {
		return nil, err
	}
	result, err := r.run(ctx)
	var known *fail.Error
	if errors.As(err, &known) {
		if known.Object == "" {
			known.Object = c.Unit
		}
		r.log.note("failed: %s (%s)", known.Message, known.Code)
		if c.Operation.Name == "read" {
			return &Result{Answer: "unknown", Reason: known}, nil
		}
	} else if err != nil {
		r.log.note("ended: %s", r.hide.Text(err.Error()))
	}
	return result, err
}

func (r *running) run(ctx context.Context) (*Result, error) {
	name, grace := r.call.Operation.Name, r.place.Grace
	if grace == 0 {
		grace = 30 * time.Second
	}
	var pipes [6]*os.File // reading and writing end of input, output and errors
	defer func() {
		for _, end := range pipes {
			if end != nil {
				end.Close()
			}
		}
	}()
	for i := range 3 {
		var err error
		if pipes[2*i], pipes[2*i+1], err = os.Pipe(); err != nil {
			return nil, err
		}
	}
	group := &group{id: r.room.id}
	exited, reap, err := group.start(r.room, !r.place.noCgroup, func() *exec.Cmd {
		cmd := r.command()
		cmd.Stdin, cmd.Stdout, cmd.Stderr = pipes[0], pipes[3], pipes[5]
		return cmd
	})
	if err != nil {
		return nil, err
	}
	for _, i := range []int{0, 3, 5} {
		pipes[i].Close()
	}
	broken := make(chan error, 1) // what is wrong with an event, or that its output could not be kept
	var readers sync.WaitGroup
	readers.Go(func() {
		if err := r.events(pipes[2], pipes[1]); err != nil {
			broken <- err
		}
		pipes[1].Close() // the module waits no longer
	})
	readers.Go(func() {
		out := r.hide.Writer(&r.log)
		_, _ = io.Copy(out, pipes[4])
		out.Close()
	})

	limit := time.NewTimer(r.call.Limit)
	defer limit.Stop()
	var early, fault error
	select {
	case <-exited:
	case fault = <-broken:
	case <-ctx.Done():
		early = fmt.Errorf("%s of %s was stopped: %w", name, r.call.Unit, context.Cause(ctx))
	case <-limit.C:
		early = fail.New("calls.time-limit", "`%s` did not end within %s.", name, short(r.call.Limit))
	}
	if early != nil || fault != nil {
		r.log.note("is told to end")
		_ = unix.Kill(-group.leader, unix.SIGTERM)
		select {
		case <-exited:
		case <-time.After(grace):
			r.log.note("did not end within %s and is killed", short(grace))
		}
	}
	left, endErr := endGroup(group, killed)
	if len(left) > 0 {
		r.log.note("had still running: %s", strings.Join(left, ", "))
	}
	if endErr != nil {
		r.alive = true
		return nil, endErr
	}
	state := reap()
	if err := group.removeCgroup(); err != nil {
		r.log.note("not removed: %v", err)
	}
	// A process that is not found (see group) can still hold this one.
	_ = pipes[4].SetReadDeadline(time.Now().Add(5 * time.Second))
	readers.Wait()
	if fault == nil {
		select {
		case fault = <-broken:
		default:
		}
	}
	if fault != nil {
		return nil, fault
	}
	if early != nil && !state.Success() {
		if known, ok := errors.AsType[*fail.Error](early); ok {
			known.Detail = evidence(r.log.last())
			if r.step != "" {
				known.Message += " Its last step was: " + r.step
			}
		}
		return nil, early
	}
	data, err := readFile(r.room.private, "result.json", maxMessage)
	if err != nil {
		known := fail.New("calls.no-result", "`%s` ended without a result (%s).", name, state)
		known.Detail = evidence(r.log.last())
		return nil, known
	}
	return r.result(data)
}

// command is that of CALLS-10.
func (r *running) command() *exec.Cmd {
	python := r.place.Python
	if python == "" {
		python = "/usr/bin/python3"
	}
	cmd := exec.Command(python, "-I", "-B", "-u", filepath.Join(r.place.Files, "runtime/launcher.py"), r.room.private)
	cmd.Dir = r.room.large + "/work"
	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin", "LANG=C.UTF-8", "HOME=" + r.room.large + "/home", "XDG_CACHE_HOME=" + r.room.large + "/cache",
		"TMPDIR=" + r.room.large + "/tmp", markName + "=" + r.room.id,
	}
	for name, value := range map[string]string{"http_proxy": r.place.Proxy.HTTP, "https_proxy": r.place.Proxy.HTTPS, "no_proxy": r.place.Proxy.Exceptions} {
		if value != "" {
			cmd.Env = append(cmd.Env, name+"="+value, strings.ToUpper(name)+"="+value)
		}
	}
	return cmd
}

// events takes the lines of the launcher. After an output it answers `saved`, and only then the module goes on. So an
// effect never comes before its record (CALLS-17).
func (r *running) events(from io.Reader, to io.Writer) error {
	lines := bufio.NewScanner(from)
	lines.Buffer(nil, maxMessage)
	for lines.Scan() {
		var event struct {
			Step   *string        `json:"step"`
			Output map[string]any `json:"output"`
			Note   *struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"note"`
		}
		err, fields := decode(lines.Bytes(), &event), 0
		for _, there := range []bool{event.Step != nil, event.Output != nil, event.Note != nil} {
			if there {
				fields++
			}
		}
		if err != nil || fields != 1 {
			return r.defect("it sent an event that is none")
		}
		if event.Note != nil {
			message := r.line(event.Note.Message)
			code := cmp.Or(event.Note.Code, "calls.note")
			if message == "" || !codeForm.MatchString(code) {
				return r.defect("it gave a note without a message or with no right code")
			}
			r.log.note("note: %s (%s)", message, code)
			if r.call.Note != nil {
				r.call.Note(code, cut(message, messageSize))
			}
			continue
		}
		if event.Step != nil {
			step := r.line(*event.Step)
			r.step = cut(step, stepSize)
			r.log.note("%s", step)
			if r.call.Step != nil {
				r.call.Step(r.step)
			}
			continue
		}
		outputs, err := r.outputs(event.Output)
		if err != nil {
			return err
		}
		if r.call.Keep == nil {
			return r.defect("it gave an output before its end")
		}
		if err := r.call.Keep(outputs); err != nil {
			return err
		}
		maps.Copy(r.kept, outputs)
		r.log.note("saved: %s", strings.Join(slices.Sorted(maps.Keys(outputs)), ", "))
		if _, err := io.WriteString(to, "saved\n"); err != nil {
			return nil // the launcher has ended, and says why
		}
	}
	if err := lines.Err(); err != nil {
		return r.defect("it sent an event that cannot be read: " + err.Error())
	}
	return nil
}

func (r *running) defect(what string) error {
	return fail.New("calls.no-result", "The module of `%s` has a defect: %s.", r.call.Operation.Name, r.hide.Text(what))
}

// outputs checks what an event or a result gives, and reads the files of the secret values.
func (r *running) outputs(given map[string]any) (map[string]any, error) {
	outputs := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		at := slices.IndexFunc(r.call.Operation.Outputs, func(o Output) bool { return o.Name == name })
		if at < 0 {
			return nil, r.defect(fmt.Sprintf("nothing declares its output `%s`", name))
		}
		output := r.call.Operation.Outputs[at]
		value, err := yamltext.Plain(given[name])
		if err != nil {
			return nil, r.defect(fmt.Sprintf("the output `%s`: %v", name, err))
		}
		if output.Secret {
			parts, err := r.secret(output, value)
			if err != nil {
				return nil, r.defect(fmt.Sprintf("the secret output `%s`: %v", name, err))
			}
			for _, part := range parts {
				r.hide.Add(part)
			}
			value = parts
		}
		if output.Check != nil {
			if err := output.Check(value); err != nil {
				return nil, r.defect(fmt.Sprintf("the output `%s`: %v", name, err))
			}
		}
		outputs[name] = value
	}
	return outputs, nil
}

func (r *running) secret(output Output, value any) (map[string]Private, error) {
	files, several := value.(map[string]any)
	if file, ok := value.(string); ok {
		name := ""
		if len(output.Parts) > 1 {
			return nil, errors.New("its type has several parts, so each one needs a file")
		}
		for name = range output.Parts {
		}
		files = map[string]any{name: file}
	} else if !several || len(files) == 0 {
		return nil, errors.New("it is no file and no list of parts with a file each")
	}
	parts := map[string]Private{}
	for part, file := range files {
		hide, known := output.Parts[part]
		if !known && len(output.Parts) > 0 {
			return nil, fmt.Errorf("its type has no part `%s`", part)
		}
		path, ok := file.(string)
		if !ok {
			return nil, fmt.Errorf("the part `%s` is no file", part)
		}
		data, err := r.moduleFile(path)
		if err != nil {
			return nil, err
		}
		parts[part] = Private{Value: data, Hide: hide}
	}
	return parts, nil
}

// moduleFile reads a file that the module wrote: below `work`, or below its private folder.
func (r *running) moduleFile(path string) ([]byte, error) {
	for _, folder := range []string{r.room.large + "/work", r.room.private + "/private"} {
		inside := path
		if filepath.IsAbs(path) {
			var err error
			if inside, err = filepath.Rel(folder, path); err != nil || !filepath.IsLocal(inside) {
				continue
			}
		}
		return readFile(folder, inside, maxFile)
	}
	return nil, fmt.Errorf("`%s` is not in the folder of the call", path)
}

// readFile reads a regular file. No symbolic link leads out of the folder.
func readFile(folder, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if about, err := f.Stat(); err != nil || !about.Mode().IsRegular() || about.Size() > limit {
		return nil, errors.Join(err, fmt.Errorf("`%s` is no file, or larger than %d MiB", name, limit>>20))
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// journal writes the log of a call: what it prints as it comes, and whole lines of the core between it. It keeps the
// last lines for a message.
type journal struct {
	mu   sync.Mutex
	out  io.Writer
	line []byte // the last one, when it has no end yet
	tail []string
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.write(p)
	return len(p), nil
}

func (j *journal) write(p []byte) {
	if j.out != nil {
		_, _ = j.out.Write(p)
	}
	for line := range strings.Lines(string(append(j.line, p...))) {
		j.line = nil
		if !strings.HasSuffix(line, "\n") {
			// A line without an end can be endless. Only its last part counts here.
			j.line = []byte(line[max(0, len(line)-4096):])
		} else if line = strings.TrimSpace(line); line != "" {
			j.tail = append(j.tail[max(0, len(j.tail)-19):], line)
		}
	}
}

func (j *journal) note(format string, args ...any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.line) > 0 {
		j.write([]byte("\n"))
	}
	tail := j.tail
	j.write(fmt.Appendf(nil, "# %s %s\n", time.Now().UTC().Format("15:04:05Z"), fmt.Sprintf(format, args...)))
	j.tail = tail
}

// last gives the last lines that the call printed itself.
func (j *journal) last() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.tail)
}

// short writes a time as people do: `30m`, not `30m0s`.
func short(d time.Duration) string {
	text := d.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// write makes the request and the files that it names.
func (r *running) write() error {
	c := r.call
	number := 0
	file := func(hint string, value Private) (string, error) {
		r.hide.Add(value)
		number++
		hint = strings.Trim(notInLabel.ReplaceAllString(hint, "-"), ".")
		path := fmt.Sprintf("%s/secrets/%d-%s", r.room.private, number, hint[:min(len(hint), 64)])
		return path, os.WriteFile(path, value.Value, 0o600)
	}
	for _, proxy := range []string{r.place.Proxy.HTTP, r.place.Proxy.HTTPS} {
		r.hideLogin(proxy)
	}
	var place func(hint string, value any) (any, error)
	place = func(hint string, value any) (any, error) {
		switch v := value.(type) {
		case Private:
			return file(hint, v)
		case map[string]Private:
			parts := map[string]any{}
			for name, part := range v {
				parts[name] = part
			}
			return place(hint, parts)
		case map[string]any:
			placed := map[string]any{}
			for _, name := range slices.Sorted(maps.Keys(v)) {
				inner, err := place(name, v[name])
				if err != nil {
					return nil, err
				}
				placed[name] = inner
			}
			return placed, nil
		case []any:
			placed := []any{}
			for _, inner := range v {
				inner, err := place(hint, inner)
				if err != nil {
					return nil, err
				}
				placed = append(placed, inner)
			}
			return placed, nil
		}
		return value, nil
	}
	secrets, hosts, tools := map[string]any{}, map[string]any{}, map[string]any{}
	for name, parts := range c.Secrets {
		secrets[name] = parts
	}
	for name, path := range c.Tools {
		tools[name] = path
	}
	for name, h := range c.Hosts {
		if h.Local {
			hosts[name] = map[string]any{"local": true}
			continue
		}
		hosts[name] = map[string]any{"address": h.Address, "port": h.Port, "user": h.User, "keyFile": h.Key, "hostKey": h.HostKey, "sudo": h.Sudo}
	}
	// The module stops waiting a little earlier than the core ends it. So it can say what it waited for.
	deadline := time.Now().Add(c.Limit - min(5*time.Second, c.Limit/10))
	request, err := place("value", map[string]any{
		"operation": c.Operation.Name, "unit": c.Unit, "context": r.place.Context, "mark": c.Mark, "deadline": deadline.UTC().Format(time.RFC3339Nano),
		"object": c.Object, "objects": c.Objects, "inputs": c.Inputs, "secrets": secrets, "hosts": hosts, "tools": tools, "record": c.Record,
		"work": r.room.large + "/work",
	})
	if err != nil {
		return err
	}
	launch := map[string][]string{"files": {}, "folders": {}}
	for _, module := range c.Modules {
		folder := module.Folder
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(r.place.Files, folder)
		}
		launch["folders"] = append(launch["folders"], folder)
		launch["files"] = append(launch["files"], filepath.Join(folder, module.File))
	}
	for name, value := range map[string]any{"request.json": request, "launch.json": launch} {
		data, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("the request of %s: %w", c.Unit, err)
		}
		if err := os.WriteFile(filepath.Join(r.room.private, name), data, 0o600); err != nil {
			return err
		}
	}
	return nil
}
