package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"syscall"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/controller"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
	"github.com/crmarques/bootwright/internal/workspace/invokerfs"
)

func main() { os.Exit(run()) }

type operatorFiles struct{ opener *invokerfs.Opener }

func (f operatorFiles) Begin(ctx context.Context) (inputfs.FileSession, error) {
	return f.opener.Begin(ctx)
}

// An ordinary process already opens files with the caller's credentials.
// Only a privileged invocation may need to resolve a different account.
func invokingAccount(ctx context.Context) (privilege.Account, error) {
	if os.Geteuid() == 0 || os.Getuid() != os.Geteuid() {
		return (privilege.Resolver{}).Resolve(ctx)
	}
	u, err := user.Current()
	if err != nil {
		return privilege.Account{}, err
	}
	return privilege.Account{Name: u.Username, UID: os.Getuid(), GID: os.Getgid()}, nil
}
func run() int {
	if err := privilege.ConfirmSudoEnvironment(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	if handled, code := invokerfs.ServeOutput(os.Args[1:]); handled {
		return code
	}
	if handled, code := invokerfs.ServeHelper(os.Args[1:]); handled {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	account, err := invokingAccount(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controller.account-unverified: the invoking account cannot be verified; nothing was done")
		return 3
	}
	invoker := invokerfs.Account{UID: account.UID, GID: account.GID, Groups: account.Groups}
	opener := invokerfs.New(func(context.Context) (invokerfs.Account, error) {
		return invoker, nil
	})
	local := &runner.Ansible{}
	defer local.Close()
	store := workspace.Store{Root: "/var/lib/bootwright", Account: account.Name}
	app := cli.App{Controller: controller.New(store),
		Writer: invokerfs.Writer{Invoker: &invoker},
		Local:  local, Store: store,
		Reader: inputfs.Reader{Files: operatorFiles{opener}}, In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
	}
	if len(os.Args) > 1 && os.Args[1] == cli.DelegateEntry {
		return app.RunDelegated(ctx, account, os.Args[2:])
	}
	return app.Run(ctx, os.Args[1:])
}
