package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/parallel"
)

// Streams belongs to the caller. Session output never enters operation records.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer
}

func (s Streams) run(ctx context.Context, cmd *exec.Cmd) (int, error) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.In, s.Out, s.Err
	err := cmd.Run()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	var status *exec.ExitError
	if errors.As(err, &status) && status.ExitCode() >= 0 {
		return status.ExitCode(), nil
	}
	if err != nil {
		return 0, InvalidAccess
	}
	return 0, nil
}

func (c Cluster) Session(ctx context.Context, args []string, s Streams) (int, error) {
	paths, cleanup, err := Lend(map[string][]byte{"kubeconfig": c.config})
	if err != nil {
		return 0, err
	}
	defer cleanup()
	home, err := os.MkdirTemp("/dev/shm", "bootwright-client-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(home)
	cmd := exec.CommandContext(ctx, c.binary, args...)
	// No plugin discovery, inherited proxy or persistent discovery cache.
	cmd.Env = []string{"LC_ALL=C", "HOME=" + home, "PATH=" + home, "KUBECONFIG=" + paths["kubeconfig"]}
	cmd.Dir = home
	return s.run(ctx, nativeexec.Marked(ctx, cmd))
}

// SSH transmits a command string. Keep the program constant and supply the
// vector as NUL-delimited data over stdin. The final sentinel and count
// prevent a short write from executing a partial command.
const dispatcher = `/usr/bin/bash --noprofile --norc -c 'IFS= read -r -d "" n && mapfile -d "" -t a && [[ $n == $((${#a[@]}-1)) && ${a[-1]} == complete ]] || exit 125
exec -- "${a[@]:0:n}"'`

func vector(args []string) io.Reader {
	return strings.NewReader(strconv.Itoa(len(args)) + "\x00" + strings.Join(args, "\x00") + "\x00complete\x00")
}

func (h SSH) session(ctx context.Context, args []string, s Streams) (int, error) {
	flags, cleanup, err := h.files()
	if err != nil {
		return 0, err
	}
	defer cleanup()
	tty := "-tt"
	if len(args) > 0 {
		tty = "-T"
	}
	flags = append(flags, "-e", "none", tty, "-p", strconv.Itoa(h.Port), "-l", h.User, "--", h.Address)
	if len(args) > 0 {
		flags = append(flags, dispatcher)
		s.In = vector(args)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", flags...)
	cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "LC_ALL=C", "TERM=xterm"}
	code, err := s.run(ctx, nativeexec.Marked(ctx, cmd))
	if code == 255 && !matchesHostKey(ctx, h) {
		return code, Untrusted
	}
	return code, err
}

type lineWriter struct {
	lock    *sync.Mutex
	dst     io.Writer
	name    string
	pending []byte
}

func (w *lineWriter) flush() error {
	if len(w.pending) == 0 {
		return nil
	}
	w.lock.Lock()
	defer w.lock.Unlock()
	if _, err := io.WriteString(w.dst, w.name+": "); err != nil {
		return err
	}
	if _, err := w.dst.Write(w.pending); err != nil {
		return err
	}
	if w.pending[len(w.pending)-1] != '\n' {
		if _, err := io.WriteString(w.dst, "\n"); err != nil {
			return err
		}
	}
	w.pending = w.pending[:0]
	return nil
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		size := min(len(p), (1<<20)-len(w.pending))
		newline := bytes.IndexByte(p[:size], '\n')
		if newline >= 0 {
			size = newline + 1
		}
		w.pending = append(w.pending, p[:size]...)
		p = p[size:]
		if newline >= 0 || len(w.pending) == 1<<20 {
			if err := w.flush(); err != nil {
				return n - len(p), err
			}
		}
	}
	return n, nil
}

func Sessions(ctx context.Context, hosts map[string]SSH, args []string, s Streams) (int, error) {
	return sessions(ctx, hosts, args, s, SSH.session)
}

func sessions(ctx context.Context, hosts map[string]SSH, args []string, s Streams, run func(SSH, context.Context, []string, Streams) (int, error)) (int, error) {
	if len(hosts) == 0 || len(args) == 0 && len(hosts) != 1 {
		return 0, InvalidAccess
	}
	for i, word := range args {
		if strings.ContainsRune(word, 0) || i == 0 && word == "" {
			return 0, InvalidAccess
		}
	}
	var lock sync.Mutex
	names := slices.Sorted(maps.Keys(hosts))
	var high int
	failure := parallel.Each(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		host := hosts[name]
		stream := s
		out, stderr := lineWriter{lock: &lock, dst: s.Out, name: name}, lineWriter{lock: &lock, dst: s.Err, name: name}
		if len(hosts) > 1 {
			stream.Out, stream.Err = &out, &stderr
		}
		code, err := run(host, ctx, args, stream)
		err = errors.Join(err, out.flush(), stderr.flush())
		lock.Lock()
		defer lock.Unlock()
		high = max(high, code)
		return err
	})
	return high, failure
}
