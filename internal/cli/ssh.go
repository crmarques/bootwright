package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/call"
)

// sshConfig has the settings of runtime/bootwright/ssh.py, and says why there (TRUST-60). Only a terminal is new: a
// login has one, and a command has none.
const sshConfig = `Host *
  HostName %s
  Port %d
  User %s
  IdentityFile %s
  HostKeyAlias %s
  UserKnownHostsFile %s
  IdentitiesOnly yes
  IdentityAgent none
  PreferredAuthentications publickey
  BatchMode yes
  GlobalKnownHostsFile none
  StrictHostKeyChecking yes
  UpdateHostKeys no
  CheckHostIP no
  ClearAllForwardings yes
  ForwardAgent no
  ForwardX11 no
  ControlMaster no
  ControlPath none
  ConnectTimeout 15
  ServerAliveInterval 15
  ServerAliveCountMax 3
  LogLevel INFO
%s  Include /etc/crypto-policies/back-ends/openssh.config
`

// ssh opens a login on a machine, or runs one command there. The other program has the terminal, and its exit code is
// that of this command.
func ssh(s *session) error {
	k, machine, err := s.machine()
	if err != nil {
		return err
	}
	host, err := k.Login(k.model, machine)
	if err != nil {
		return err
	}
	command := strings.Join(s.words, " ") // the shell of the machine reads it, as with every `ssh`
	var line []string
	switch {
	case host.Local && command == "": // CONTROLLER-26
		line = []string{"/usr/bin/bash", "-l"}
	case host.Local:
		line = []string{"/usr/bin/bash", "-c", command}
	default:
		config, closeAll, err := sshFiles(machine.Name, host)
		defer closeAll()
		if err != nil {
			return err
		}
		line = []string{"/usr/bin/ssh", "-F", config, "--", machine.Name}
		if command != "" {
			line = append(line, command)
		}
	}
	cmd := exec.CommandContext(s.ctx, line[0], line[1:]...)
	cmd.Env = append(kept(os.Environ()), "PATH=/usr/sbin:/usr/bin", "HOME=/root") // CONTROLLER-41
	if host.Local {
		cmd.Env = append(cmd.Env, asVariables(k.Calls.Proxy)...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.In, s.Out, s.Err
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) } // so it gives the terminal back as it was
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	if s.ctx.Err() != nil {
		return context.Cause(s.ctx)
	}
	if ended, ok := errors.AsType[*exec.ExitError](err); ok && ended.ExitCode() > 0 {
		s.code, err = ended.ExitCode(), nil
	}
	if s.code == 255 && !host.Local {
		fmt.Fprintln(s.err, "ssh ended with 255. When it says that the host key changed, `bootwright explain --code calls.host-key` helps.")
	}
	return err
}

// sshFiles gives the configuration for one machine, with its private key and its one accepted host key (TRUST-36). They
// are in memory without a place in any folder. So they are gone with this process, also when it is killed.
func sshFiles(name string, host call.Host) (config string, closeAll func(), err error) {
	var open []*os.File
	closeAll = func() {
		for _, f := range open {
			f.Close()
		}
	}
	file := func(what string, text []byte) string {
		fd, wrong := unix.MemfdCreate(what, unix.MFD_CLOEXEC)
		if wrong != nil {
			err = errors.Join(err, wrong)
			return ""
		}
		f := os.NewFile(uintptr(fd), fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), fd))
		open = append(open, f)
		_, wrong = f.Write(text)
		err = errors.Join(err, wrong, f.Chmod(0o600))
		return f.Name()
	}
	more := ""
	if strings.HasPrefix(host.HostKey, "ssh-rsa ") {
		more = "  HostKeyAlgorithms rsa-sha2-512,rsa-sha2-256\n"
	}
	key, known := file("key", host.Key.Value), file("known_hosts", []byte(name+" "+host.HostKey+"\n"))
	return file("config", fmt.Appendf(nil, sshConfig, host.Address, host.Port, host.User, key, name, known, more)), closeAll, err
}
