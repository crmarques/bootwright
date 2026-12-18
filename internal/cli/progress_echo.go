package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// Echoed input would move the transcript cursor while the live area owns
// it. Touch only the echo flags of the caller's foreground terminal, never
// raw mode, signal handling, queued input or a redirected stream.
func (p *liveProgress) holdEcho() {
	if p.releaseEcho != nil {
		return
	}
	in, ok := p.cmd.In.(*os.File)
	if !ok || !sharedFile(in, p.cmd.Out) {
		return
	}
	fd := int(in.Fd())
	foreground := func() bool {
		group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		return err == nil && group == unix.Getpgrp()
	}
	if !foreground() {
		return
	}
	const echo = unix.ECHO | unix.ECHONL
	state, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || state.Lflag&echo == 0 {
		return
	}
	saved := state.Lflag & echo
	state.Lflag &^= echo
	if unix.IoctlSetTermios(fd, unix.TCSETS, state) != nil {
		return
	}
	p.releaseEcho = func() {
		if current, err := unix.IoctlGetTermios(fd, unix.TCGETS); err == nil && foreground() {
			current.Lflag = current.Lflag&^echo | saved
			_ = unix.IoctlSetTermios(fd, unix.TCSETS, current)
		}
		p.releaseEcho = nil
	}
}
