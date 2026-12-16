package runner

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func TestCopy(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "final")
	job := Copy{Destination: dst, Directories: []string{".", "empty"}, Files: []desiredstate.SourceFile{desiredstate.NewSourceFile("payload", []byte("complete"))}}
	file := filepath.Join(dst, "payload")
	open := func(h SSH, ctx context.Context) (*sftp.Client, func(), error) {
		a, b := net.Pipe()
		srv, err := sftp.NewServer(a)
		if err != nil {
			return nil, nil, err
		}
		go func() { defer srv.Close(); _ = srv.Serve() }()
		client, err := sftp.NewClientPipe(b, b)
		if err != nil {
			return nil, nil, err
		}
		return client, func() { client.Close() }, nil
	}
	all := map[string]SSH{"a": {Address: "a"}, "b": {Address: "b"}}
	_, err := job.transfer(t.Context(), all, []string{"a", "b"}, false, func(h SSH, ctx context.Context) (*sftp.Client, func(), error) {
		if h.Address == "b" {
			return nil, nil, Untrusted
		}
		return open(h, ctx)
	})
	if !errors.Is(err, Untrusted) {
		t.Fatal(err)
	}
	transfer := func(dry bool) error { _, err := job.transfer(t.Context(), all, []string{"a"}, dry, open); return err }
	if err = transfer(true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("preflight wrote files")
	}
	if err = transfer(false); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dst, "empty")); err != nil || !info.IsDir() {
		t.Fatal(err)
	}
	if err = transfer(false); !errors.Is(err, CopyRefused) {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	job.Overwrite = true
	if err = transfer(false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "complete" {
		t.Fatal(err)
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(dst, "other"), file); err != nil {
		t.Fatal(err)
	}
	if err = transfer(false); !errors.Is(err, CopyRefused) {
		t.Fatal("symlink", err)
	}
}
