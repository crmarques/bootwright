//go:build linux && amd64

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// These capabilities are acquired lazily after command safeguards authorize
// confirmation or explicit secret input. Polling keeps cancellation synchronous.
func stdinTerminal() (bool, error) {
	return terminalDescriptor(os.Stdin.Fd())
}

func terminalDescriptor(fd uintptr) (bool, error) {
	var terminal syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&terminal)))
	if errno == syscall.ENOTTY {
		return false, nil
	}
	if errno != 0 {
		return false, errno
	}
	return true, nil
}

// A terminal that reports no size is treated as the classic 80 columns, which
// keeps a redrawn row within the narrowest width an operator is likely to use.
const defaultTerminalColumns = 80

// terminalColumns creates a width reader without probing the descriptor. Its
// first call admits a terminal; subsequent calls measure it again for resizes.
// A stream that is not a terminal reports zero and receives appended output.
func terminalColumns(writer io.Writer) func() int {
	size := terminalSize(writer)
	if size == nil {
		return nil
	}
	return func() int {
		_, columns := size()
		return columns
	}
}

func terminalSize(writer io.Writer) func() (rows, columns int) {
	file, ok := writer.(*os.File)
	if !ok {
		return nil
	}
	var once sync.Once
	var terminal bool
	return func() (int, int) {
		once.Do(func() { terminal, _ = terminalDescriptor(file.Fd()) })
		if !terminal {
			return 0, 0
		}
		var window struct{ Rows, Columns, XPixels, YPixels uint16 }
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&window)))
		if errno != 0 || window.Columns == 0 {
			return 0, defaultTerminalColumns
		}
		return int(window.Rows), int(window.Columns)
	}
}

// terminalFile reports a stream an elevated child can inherit as the same
// terminal descriptor; every other writer is copied through the supervisor.
func terminalFile(writer io.Writer) (*os.File, bool) {
	file, ok := writer.(*os.File)
	if !ok {
		return nil, false
	}
	terminal, err := terminalDescriptor(file.Fd())
	if err != nil || !terminal {
		return nil, false
	}
	return file, true
}

func readStdin(ctx context.Context, buffer []byte) (int, error) {
	return readInputFD(ctx, int(os.Stdin.Fd()), buffer)
}

// secretTerminal is the terminal behind standard input, at which a token or
// password is typed with echo off after a prompt on the error stream.
type secretTerminal struct {
	fd     int
	prompt io.Writer
}

func newSecretTerminal(input *os.File, prompt io.Writer) secretTerminal {
	return secretTerminal{fd: int(input.Fd()), prompt: prompt}
}

func promptStream(input *os.File, errOut io.Writer) io.Writer {
	if _, shown := terminalFile(errOut); shown {
		return errOut
	}
	if terminal, err := terminalDescriptor(input.Fd()); err != nil || !terminal {
		return errOut
	}
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, input.Fd(), syscall.F_GETFL, 0)
	if errno != 0 || flags&syscall.O_ACCMODE == syscall.O_RDONLY {
		return errOut
	}
	return input
}

func (t secretTerminal) Interactive() (bool, error) { return terminalDescriptor(uintptr(t.fd)) }

// ReadHidden turns echo off and reads one line a byte at a time so nothing
// past it is consumed. It ends the prompt on its own stream and restores the
// saved settings on every return.
func (t secretTerminal) ReadHidden(ctx context.Context, prompt string, buffer []byte) (n int, err error) {
	var saved syscall.Termios
	if err := termiosControl(t.fd, syscall.TCGETS, &saved); err != nil {
		return 0, err
	}
	hidden := saved
	hidden.Lflag &^= syscall.ECHO | syscall.ECHOE | syscall.ECHOK | syscall.ECHONL
	if err := termiosControl(t.fd, syscall.TCSETS, &hidden); err != nil {
		return 0, err
	}
	defer func() {
		if restored := termiosControl(t.fd, syscall.TCSETS, &saved); restored != nil && err == nil {
			err = restored
		}
	}()
	if _, err := io.WriteString(t.prompt, prompt); err != nil {
		return 0, err
	}
	defer func() {
		if _, endErr := io.WriteString(t.prompt, "\n"); err == nil {
			err = endErr
		}
	}()
	for n < len(buffer) {
		read, err := readInputFD(ctx, t.fd, buffer[n:n+1])
		n += read
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		if read == 1 && buffer[n-1] == '\n' {
			return n, nil
		}
	}
	return n, nil
}

// termiosControl gets or sets terminal settings, repeating a call a signal
// interrupted; job control stops a background process here as at a read.
func termiosControl(fd int, request uintptr, settings *syscall.Termios) error {
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), request, uintptr(unsafe.Pointer(settings)))
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return errno
		}
		return nil
	}
}

func readInputFD(ctx context.Context, fd int, buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if n, err := requestBackgroundTerminal(fd, buffer); n != 0 || err != nil {
		return n, err
	}
	descriptor := struct {
		FD       int32
		Events   int16
		Returned int16
	}{FD: int32(fd), Events: 1}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		descriptor.Returned = 0
		count, _, errno := syscall.Syscall(syscall.SYS_POLL, uintptr(unsafe.Pointer(&descriptor)), 1, 100)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return 0, errno
		}
		if count == 0 {
			continue
		}
		if descriptor.Returned&(1|16) == 0 {
			return 0, errors.New("standard input is unavailable")
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := readReadyInput(fd, buffer)
		if err == syscall.EINTR || err == syscall.EAGAIN {
			continue
		}
		if n == 0 && err == nil {
			return 0, io.EOF
		}
		return n, err
	}
}

// A process group behind its controlling terminal receives nothing until job
// control grants the terminal, and poll never asks for it. One real read from
// the background raises SIGTTIN, so a foreground sudo or a shell's fg can hand
// the terminal over before polling starts; an orphaned group reads EIO instead.
func requestBackgroundTerminal(fd int, buffer []byte) (int, error) {
	var foreground int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&foreground))); errno != 0 || int(foreground) == syscall.Getpgrp() {
		return 0, nil
	}
	n, err := readReadyInput(fd, buffer)
	if err == syscall.EINTR || err == syscall.EAGAIN {
		return 0, nil
	}
	if n == 0 && err == nil {
		return 0, io.EOF
	}
	return n, err
}

// A terminal can flush a ready byte when Ctrl-C arrives. A nonblocking read
// closes that race; restore the invocation's original descriptor flags before
// returning. Bootwright has exactly one reader during ordinary confirmation.
func readReadyInput(fd int, buffer []byte) (int, error) {
	flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFL, 0)
	if errno != 0 {
		return 0, errno
	}
	changed := flags&syscall.O_NONBLOCK == 0
	if changed {
		if _, _, errno = syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFL, flags|syscall.O_NONBLOCK); errno != 0 {
			return 0, errno
		}
	}
	n, err := syscall.Read(fd, buffer)
	if changed {
		for {
			_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFL, flags)
			if errno == syscall.EINTR {
				continue
			}
			if errno != 0 {
				return 0, errors.New("standard input flags could not be restored")
			}
			break
		}
	}
	return n, err
}
