package build

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/build/probe"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// publication is the place for the files of one flow: private folders, and a part of an artifact server. Without a
// server it has only the folders. While it is there, `building/<random path>` beside `served/` names its unit.
type publication struct {
	*try
	folders []string // private ones
	server  string   // the folder of the artifact server
	path    string   // the random path (CALLS-25)
	url     string   // of this path
	trust   string   // the authority of the server as PEM; empty: those of the system
	log     string   // the access log of the server
}

// privateFolder is the beginning of the names of folders that hold the files of a flow, below call.Place.Large.
const privateFolder = "files-"

// publication takes a new random path on the artifact server that an object names.
func (t *try) publication(from *input.Object) (*publication, error) {
	p := &publication{try: t}
	server := t.model.Object("ArtifactServer", from.Text("spec.artifactServer.serverRef"))
	if server == nil {
		return p, nil
	}
	r, _ := t.record(server.ID())
	endpoint, urls := from.Text("spec.artifactServer.endpointRef"), asMap(r.Outputs["urls"])
	if endpoint == "" && len(urls) == 1 {
		endpoint = slices.Collect(maps.Keys(urls))[0]
	}
	address, _ := urls[endpoint].(string)
	if p.log, _ = r.Outputs["accessLog"].(string); address == "" || p.log == "" {
		return nil, fail.New("build.failed", "The record of %s has no address for the endpoint `%s`.", server.ID(), endpoint)
	}
	random := make([]byte, 32)
	rand.Read(random)
	p.server, p.path = t.folderOf(server.Name), hex.EncodeToString(random)
	p.url = strings.TrimSuffix(address, "/") + "/" + p.path
	p.trust = string(t.value(keyring.Name(server.Text("spec.tls.secretRef"))).Parts["ca.crt"])
	return p, nil
}

func asMap(value any) in {
	m, _ := value.(in)
	return m
}

// folderOf gives the folder of an artifact server (services.md).
func (b *Builder) folderOf(server string) string { return filepath.Join(b.Services, server) }

// private makes an empty folder that only this account can read.
func (p *publication) private() (string, error) {
	folder, err := os.MkdirTemp(p.Calls.Large, privateFolder)
	p.folders = append(p.folders, folder)
	return folder, err
}

// media lets an implementation make the media of an install, and publishes them.
func (p *publication) media(ctx context.Context, from service, inputs in) (map[string]in, error) {
	folder, err := p.private()
	if err != nil {
		return nil, err
	}
	inputs["folder"], inputs["baseURL"], inputs["trustBundle"] = folder, p.url, p.trust
	made, err := from.call(ctx, "media", inputs)
	if err != nil {
		return nil, err
	}
	return p.publish(ctx, made)
}

// report is where `wait` finds what an installer tells.
func (p *publication) report() in {
	if p.path == "" {
		return in{}
	}
	return in{"path": p.path, "accessLog": p.log}
}

// publish puts the files that `media` made on the server in one step (SERVICES-80), and gives the input `medium` of
// `start` for each machine. A medium for a provider that takes a file stays where it is.
func (p *publication) publish(ctx context.Context, made *call.Result) (map[string]in, error) {
	media, public := map[string]in{}, map[string]bool{}
	machines := plan.Members(p.model, p.Object)
	if p.Object.Kind.Name == "Machine" {
		machines = []*input.Object{p.Object}
	}
	list, _ := made.Outputs["media"].([]any)
	for _, machine := range machines {
		i := slices.IndexFunc(list, func(one any) bool { return asMap(one)["machine"] == machine.Name })
		if i < 0 {
			return nil, fail.New("calls.no-result", "`media` gave no medium for the machine `%s`.", machine.Name)
		}
		name := text(asMap(list[i])["file"])
		files, _ := asMap(list[i])["files"].([]any)
		for _, file := range append(slices.Clone(files), name) {
			if !filepath.IsLocal(text(file)) {
				return nil, fail.New("calls.no-result", "`media` gave the file `%v`, which is not in its folder.", file)
			}
		}
		media[machine.Name] = in{"file": filepath.Join(p.folders[0], name)}
		if machine.Implementation("MachineProvider").MediaBy == "url" {
			files = append(files, name)
			media[machine.Name] = in{"file": filepath.Join(p.server, "served", p.path, name), "url": p.url + "/" + name}
			if p.trust != "" {
				media[machine.Name]["trustBundle"] = p.trust
			}
		}
		for _, file := range files {
			public[text(file)] = true
		}
	}
	if len(public) == 0 {
		return media, nil
	}
	if p.path == "" {
		return nil, fail.New("calls.no-result", "`media` gave files to publish, but the input names no artifact server.")
	}
	names := slices.Sorted(maps.Keys(public))
	if err := p.place(ctx, names); err != nil {
		return nil, err
	}
	return media, p.served(ctx, names)
}

// place moves the files to the server: first beside `served/`, then all at once. An interrupt takes them away again before
// any call ends.
func (p *publication) place(ctx context.Context, names []string) error {
	served := filepath.Join(p.server, "served")
	like, err := labelOf(served)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(p.server, "building"), 0o700); err != nil {
		return err
	}
	building, err := os.MkdirTemp(filepath.Join(p.server, "building"), "")
	if err != nil {
		return err
	}
	defer os.RemoveAll(building)
	for _, name := range names {
		to := filepath.Join(building, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(p.folders[0], name), to); err != nil {
			return err
		}
	}
	err = filepath.WalkDir(building, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o640)
		if entry.IsDir() {
			mode = 0o711
		}
		return errors.Join(os.Lchown(path, os.Geteuid(), os.Getegid()), os.Chmod(path, mode), like(path))
	})
	if err != nil {
		return err
	}
	p.publishing.Lock()
	defer p.publishing.Unlock()
	if err := os.WriteFile(filepath.Join(p.server, "building", p.path), []byte(p.ID), 0o600); err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { p.withdraw() })
	return os.Rename(building, filepath.Join(served, p.path))
}

// withdraw takes the files off the server. No machine can start from them any more.
func (p *publication) withdraw() error {
	if p.path == "" {
		return nil
	}
	p.publishing.Lock()
	defer p.publishing.Unlock()
	return os.RemoveAll(filepath.Join(p.server, "served", p.path))
}

// labelOf gives a function that puts the SELinux label of a file on others. Without SELinux it does nothing.
func labelOf(file string) (func(path string) error, error) {
	const name = "security.selinux"
	label := make([]byte, 1024)
	n, err := unix.Lgetxattr(file, name, label)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
		return func(string) error { return nil }, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the SELinux label of %s: %w", file, err)
	}
	return func(path string) error { return unix.Lsetxattr(path, name, label[:n], 0) }, nil
}

// served fetches the first byte of each file through the declared endpoint (SERVICES-41).
func (p *publication) served(ctx context.Context, names []string) error {
	speaks := probe.Client(call.Proxy{}, probe.Authorities([]byte(p.trust), nil)) // no proxy: it is an address of the controller itself
	for _, name := range names {
		answer, body, err := probe.Get(ctx, speaks, p.url+"/"+name, map[string]string{"Range": "bytes=0-0"})
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err == nil && (answer.StatusCode/100 != 2 || len(body) == 0) {
			err = fmt.Errorf("it answers %s", answer.Status)
		}
		if err != nil {
			return fail.New("build.failed", "The artifact server does not give the file `%s` at its declared address: %s.", name,
				strings.ReplaceAll(err.Error(), p.path, "<random path>"))
		}
	}
	return nil
}

// told adds to a failure without any report of an installer what the check of the server does not prove (SERVICES-41).
func (p *publication) told(ctx context.Context, err error) error {
	if p.path == "" || ctx.Err() != nil {
		return err
	}
	if came, _ := requests(p.server, p.path+"/report/"); len(came) > 0 {
		return err
	}
	e := reason(p.ID, err)
	e.Detail = append(e.Detail, "The controller could read the files at the declared address. That proves the server, not the way from the "+
		"hardware controller or from the machine.")
	return e
}

// remove takes the publication and the private folders away, whatever the outcome of the flow (SERVICES-40). What it cannot
// do makes the flow fail. After an interrupt the installer can still work: then the next command reads what it told.
func (p *publication) remove(ctx context.Context, outcome *error) {
	errs := []error{*outcome, p.withdraw()}
	for _, folder := range p.folders {
		errs = append(errs, os.RemoveAll(folder))
	}
	if p.path != "" && ctx.Err() == nil {
		errs = append(errs, p.closed(p.server, p.path))
	}
	*outcome = errors.Join(errs...)
}

// closed ends a publication that is withdrawn: it saves the disk that the installer reported when `wait` did not see it
// any more. The last one empties the access log.
func (b *Builder) closed(server, path string) error {
	b.publishing.Lock()
	defer b.publishing.Unlock()
	note := filepath.Join(server, "building", path)
	unit, err := os.ReadFile(note)
	if err != nil {
		return missing(err) // it was never placed
	}
	disk, err := provedDisk(server, path)
	if r, known := b.record(string(unit)); err == nil && known && disk != nil && !reflect.DeepEqual(r.Outputs["rootDisk"], disk) {
		err = b.change(string(unit), func(r *store.Record) { r.Outputs["rootDisk"] = disk })
	}
	if err != nil {
		return err
	}
	return errors.Join(os.Remove(note), emptied(server))
}

// requests gives the query of each request in the access log whose path begins with this one (SERVICES-84). The program of
// the server can write in this folder, so a link there is not followed.
func requests(server, path string) (queries []string, err error) {
	log, err := os.OpenFile(accessLog(server), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, missing(err)
	}
	defer log.Close()
	data, err := io.ReadAll(log)
	for line := range bytes.Lines(data) {
		var request struct{ Path, Query string }
		if json.Unmarshal(line, &request) == nil && strings.HasPrefix(request.Path, "/"+path) {
			queries = append(queries, request.Query)
		}
	}
	return queries, err
}

// provedDisk gives what an installer reported last in its stage `proved`: the disk that it takes.
func provedDisk(server, path string) (disk any, err error) {
	queries, err := requests(server, path+"/report/proved")
	for _, query := range queries {
		message, _ := url.QueryUnescape(query)
		told, _ := definition.Decode([]byte(message))
		found := in{}
		for _, name := range []string{"serialNumber", "wwn", "sizeBytes"} {
			if value := asMap(told)[name]; value != nil && value != "" {
				found[name] = value
			}
		}
		if len(found) > 0 {
			disk = found
		}
	}
	return disk, err
}

func accessLog(server string) string { return filepath.Join(server, "log", "access.log") }

// emptied empties the access log of a server without a publication.
func emptied(server string) error {
	for _, name := range []string{"served", "building"} {
		if left, err := os.ReadDir(filepath.Join(server, name)); err != nil || len(left) > 0 {
			return missing(err)
		}
	}
	log, err := os.OpenFile(accessLog(server), os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return missing(err)
	}
	return log.Close()
}

// missing takes away the error that a file does not exist.
func missing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// cleared removes everything in a folder whose name begins with prefix.
func cleared(folder, prefix string) error {
	entries, err := os.ReadDir(folder)
	errs := []error{missing(err)}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			errs = append(errs, os.RemoveAll(filepath.Join(folder, entry.Name())))
		}
	}
	return errors.Join(errs...)
}

// servers does something for the folder of each artifact server.
func (b *Builder) servers(work func(server string) error) error {
	folders, err := os.ReadDir(b.Services)
	errs := []error{missing(err)}
	for _, folder := range folders {
		errs = append(errs, work(b.folderOf(folder.Name())))
	}
	return errors.Join(errs...)
}

// withdrawn takes away every publication that a killed command left.
func withdrawn(server string) error { return cleared(filepath.Join(server, "served"), "") }

// tidy removes the rest of what a killed command left: private folders and logins, and the notes about its publications.
func (b *Builder) tidy() error {
	return errors.Join(cleared(b.Calls.Large, privateFolder), cleared(b.Calls.Private, privateFolder), b.servers(func(server string) error {
		building := filepath.Join(server, "building")
		notes, err := os.ReadDir(building)
		errs := []error{missing(err)}
		for _, note := range notes {
			if note.Type().IsRegular() {
				errs = append(errs, b.closed(server, note.Name()))
			}
		}
		return errors.Join(append(errs, cleared(building, ""), emptied(server))...)
	}))
}

// artifactServer starts the server on a folder that belongs to the core.
func (t *try) artifactServer(ctx context.Context) error {
	served := filepath.Join(t.folderOf(t.Object.Name), "served")
	if err := os.MkdirAll(served, 0o711); err != nil {
		return err
	}
	if err := os.Chmod(served, 0o711); err != nil {
		return err
	}
	return t.own().do(ctx, "create", in{"served": served})
}

func (t *try) removeArtifactServer(ctx context.Context) error {
	if err := t.own().do(ctx, "remove", nil); err != nil {
		return err
	}
	folder := t.folderOf(t.Object.Name)
	err := errors.Join(os.RemoveAll(filepath.Join(folder, "served")), os.RemoveAll(filepath.Join(folder, "building")))
	_ = os.Remove(folder) // when nothing else is in it
	return err
}
