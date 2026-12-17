//go:build linux && amd64

package inputfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
)

const pathHandle = nativefs.PathOnly

type discoveredFile struct {
	path   string
	before syscall.Stat_t
}

type discovery struct {
	copyTree    bool
	all         bool
	ctx         context.Context
	session     FileSession
	listing     func(*os.File, int) ([]directoryEntry, error)
	root        *os.File
	rootReads   bool
	identities  map[string]syscall.Stat_t
	directories map[string]syscall.Stat_t
	files       map[string]discoveredFile
	entries     int
	filePaths   int
}

// ReadDirectory acquires exactly one directory through verified opened handles.
// It rejects other root types before reading candidate bytes.
func (r Reader) ReadDirectory(ctx context.Context, path string) (desiredstate.Sources, error) {
	return r.read(ctx, path, false)
}

// ReadFile acquires a single bounded regular input through the same verified
// handles as graph discovery, without scanning directories or companion files.
func (r Reader) ReadFile(ctx context.Context, path string, maximum int) ([]byte, error) {
	return r.singleFile(ctx, path, maximum, false)
}
func (r Reader) ReadPrivate(ctx context.Context, path string) ([]byte, error) {
	return r.singleFile(ctx, path, desiredstate.MaxFileBytes, true)
}
func (r Reader) singleFile(ctx context.Context, path string, maximum int, private bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" || maximum < 1 || maximum > desiredstate.MaxAllFileBytes {
		return nil, failure("input.read", "single-file input or byte limit is invalid", path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, failure("input.read", "input file path cannot be resolved", path)
	}
	session, err := r.begin(ctx, path)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	scan, err := discoverThrough(ctx, session)
	if err != nil {
		return nil, err
	}
	defer scan.root.Close()
	file, stat, err := scan.openPath(absolute, pathHandle)
	if err != nil {
		return nil, err
	}
	file.Close()
	if stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, failure("input.read", "input source must be a regular file without symbolic links", path)
	}
	if private && (stat.Mode&0077 != 0 || stat.Mode&0400 == 0) {
		return nil, errors.New("secrets.value-invalid: expected an owner-only readable file")
	}
	if err := scan.candidate(absolute, stat); err != nil {
		return nil, err
	}
	files, err := scan.readFiles(scan.files, maximum, maximum, "input file bytes", "input file bytes")
	if err != nil {
		return nil, err
	}
	if err := scan.verifyDirectories(); err != nil {
		return nil, err
	}
	if len(files) != 1 {
		return nil, failure("input.read", "single-file input was not acquired", path)
	}
	return files[0].Bytes(), nil
}

// Snapshot reads the whole Git tree, including documentation and native assets.
func (r Reader) Snapshot(ctx context.Context, path string) (desiredstate.Sources, error) {
	return r.read(ctx, path, true)
}

func (r Reader) read(ctx context.Context, path string, all bool) (desiredstate.Sources, error) {
	if path == "" {
		return desiredstate.Sources{}, failure("input.read", "input directory required", "")
	}
	named, err := filepath.Abs(path)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	session, err := r.begin(ctx, named)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	defer session.Close()
	scan, err := discoverThrough(ctx, session)
	if err != nil {
		return desiredstate.Sources{}, err
	}
	defer scan.root.Close()
	scan.all = all
	if err := scan.source(named); err != nil {
		return desiredstate.Sources{}, err
	}
	files, err := scan.readFiles(scan.files, desiredstate.MaxFileBytes, desiredstate.MaxAllFileBytes, "file bytes", "aggregate file bytes")
	if err != nil {
		return desiredstate.Sources{}, err
	}
	if err := scan.verifyDirectories(); err != nil {
		return desiredstate.Sources{}, err
	}

	for i, f := range files {
		rel, err := filepath.Rel(named, f.Path())
		if err != nil || !filepath.IsLocal(rel) {
			return desiredstate.Sources{}, failure("input.read", "invalid entry", f.Path())
		}
		files[i] = desiredstate.NewSourceFile(filepath.ToSlash(rel), f.Bytes()).WithMode(f.Mode())
	}
	return desiredstate.Sources{Files: files}, nil
}

// begin starts the one session every open of an acquisition goes through;
// the caller closes it only after the final re-walk.
func (r Reader) begin(ctx context.Context, path string) (FileSession, error) {
	if r.Files == nil {
		return nativefs.ProcessFiles{}, nil
	}
	session, err := r.Files.Begin(ctx)
	if err != nil || session == nil {
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, failure("input.read", "the input cannot be opened under the invoking account", path)
	}
	return session, nil
}

// newDiscovery opens with this process's own credentials, as a Reader bound to
// no opener does.
func newDiscovery(ctx context.Context) (*discovery, error) {
	return discoverThrough(ctx, nativefs.ProcessFiles{})
}

// discoverThrough takes "/" from the session and records whether this process
// reads as root: the session opens each descriptor, but every read through one
// runs with this process's credentials.
func discoverThrough(ctx context.Context, session FileSession) (*discovery, error) {
	root, err := session.Root()
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		if nativefs.Denied(err) {
			return nil, openDenied(err, "/")
		}
		return nil, failure("input.read", "input root cannot be opened safely", "")
	}
	return &discovery{
		ctx: ctx, session: session, listing: readDirectoryEntries, root: root, rootReads: syscall.Geteuid() == 0,
		identities: make(map[string]syscall.Stat_t), directories: make(map[string]syscall.Stat_t),
		files: make(map[string]discoveredFile),
	}, nil
}

func (s *discovery) source(path string) error {
	file, stat, err := s.walk(path, pathHandle, true)
	if err != nil {
		return err
	}
	defer file.Close()
	if stat.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		code := "input.not-directory"
		if stat.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			code = "input.symlink"
		}
		return failure(code, "input source must be a directory without symbolic links", path)
	}
	if err := s.rememberIdentity(path, stat); err != nil {
		return err
	}
	return s.directory(path, 0)
}

func (s *discovery) directory(path string, depth int) error {
	if _, visited := s.directories[path]; visited {
		return nil
	}
	file, before, err := s.openPath(path, syscall.O_RDONLY|syscall.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer file.Close()
	entries, err := s.listing(file, desiredstate.MaxEntries-s.entries+1)
	if err != nil {
		return s.enumerationFailure(err, path)
	}
	s.entries += len(entries)
	if s.entries > desiredstate.MaxEntries {
		return limit("filesystem entries enumerated", desiredstate.MaxEntries, path)
	}
	slices.SortFunc(entries, func(a, b directoryEntry) int { return strings.Compare(a.name, b.name) })
	for _, entry := range entries {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		child := filepath.Join(path, entry.name)
		if depth+1 > desiredstate.MaxPathDepth {
			return limit("descendant path depth", desiredstate.MaxPathDepth, child)
		}
		var handle *os.File
		var stat syscall.Stat_t
		isDir := entry.kind == syscall.DT_DIR
		if entry.kind == syscall.DT_UNKNOWN {
			handle, stat, err = s.openDirectoryChild(file, entry.name, child)
			if err != nil {
				return err
			}
			isDir = stat.Mode&syscall.S_IFMT == syscall.S_IFDIR
		}
		if isDir && !s.copyTree && desiredstate.SkippedDirectory(entry.name) || !isDir && !s.all && !yamlPath(child) {
			if handle != nil {
				handle.Close()
			}
			continue
		}
		if handle == nil {
			if isDir {
				handle, stat, err = s.openDirectoryChild(file, entry.name, child)
			} else {
				handle, stat, err = s.openChild(file, entry.name, pathHandle, child)
			}
			if err != nil {
				return err
			}
		}
		handle.Close()
		if stat.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			if !s.copyTree && desiredstate.SkippedDirectory(entry.name) {
				continue
			}
			if err := s.rememberIdentity(child, stat); err != nil {
				return err
			}
			if err := s.directory(child, depth+1); err != nil {
				return err
			}
		} else if s.all || yamlPath(child) {
			if err := s.candidate(child, stat); err != nil {
				return err
			}
		}
	}
	after, err := nativefs.Stat(file)
	if err != nil || !nativefs.SameStable(before, after) {
		return failure("input.read", "input directory changed during discovery", path)
	}
	s.directories[path] = before
	return nil
}

func (s *discovery) candidate(path string, stat syscall.Stat_t) error {
	if prior, exists := s.files[path]; exists {
		if !nativefs.SameStable(prior.before, stat) {
			return failure("input.read", "input changed during discovery", path)
		}
		return nil
	}
	s.filePaths++
	if s.filePaths > desiredstate.MaxFiles {
		return limit("candidate paths", desiredstate.MaxFiles, path)
	}
	if stat.Mode&syscall.S_IFMT == syscall.S_IFLNK {
		return diagnostics.NewFailureWithRemediation("input.symlink", "input candidate is a symbolic link", path, "replace the symbolic link with a copy of the file it names")
	}
	if stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return failure("input.read", "input candidate must be a regular file", path)
	}
	if stat.Nlink != 1 {
		return diagnostics.NewFailureWithRemediation("input.symlink", "input candidate has more than one hard link", path, "replace the hard link with a copy of the file")
	}
	s.files[path] = discoveredFile{path: path, before: stat}
	return nil
}

func (s *discovery) readFiles(candidates map[string]discoveredFile, maximum, aggregate int, singleName, aggregateName string) ([]desiredstate.SourceFile, error) {
	paths := make([]string, 0, len(candidates))
	for path := range candidates {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	result := make([]desiredstate.SourceFile, 0, len(paths))
	total := 0
	for _, path := range paths {
		data, err := s.readFile(candidates[path], maximum, aggregate-total, singleName, aggregateName, aggregate)
		if err != nil {
			return nil, err
		}
		total += len(data)
		result = append(result, desiredstate.NewSourceFile(path, data).WithMode(candidates[path].before.Mode))
	}
	return result, nil
}

func (s *discovery) readFile(candidate discoveredFile, maximum, remaining int, singleName, aggregateName string, aggregate int) ([]byte, error) {
	file, before, err := s.openPath(candidate.path, syscall.O_RDONLY|syscall.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if before.Mode&syscall.S_IFMT != syscall.S_IFREG || before.Nlink != 1 || !nativefs.SameStable(candidate.before, before) {
		return nil, failure("input.read", "input changed before reading", candidate.path)
	}
	if before.Size > int64(maximum) {
		return nil, limit(singleName, maximum, candidate.path)
	}
	data, err := nativefs.ReadBounded(s.ctx, file, min(maximum, remaining)+1)
	if err != nil {
		if s.ctx.Err() != nil {
			return nil, s.ctx.Err()
		}
		if nativefs.Denied(err) {
			return nil, readDenied(s.rootReads, candidate.path)
		}
		return nil, failure("input.read", "input bytes cannot be read safely", candidate.path)
	}
	if len(data) > maximum {
		return nil, limit(singleName, maximum, candidate.path)
	}
	if len(data) > remaining {
		return nil, limit(aggregateName, aggregate, candidate.path)
	}
	after, err := nativefs.Stat(file)
	if err != nil || !nativefs.SameStable(before, after) || int64(len(data)) != after.Size {
		return nil, failure("input.read", "input changed while reading", candidate.path)
	}
	current, identity, err := s.openPath(candidate.path, pathHandle)
	if err != nil {
		return nil, err
	}
	defer current.Close()
	if !nativefs.SameStable(after, identity) {
		return nil, failure("input.read", "input was replaced while reading", candidate.path)
	}
	return data, nil
}

func (s *discovery) openPath(path string, flags int) (*os.File, syscall.Stat_t, error) {
	return s.walk(path, flags, false)
}

// walk opens each ancestor of path as a directory and then path itself, as a
// directory too when directory is set; a directory open mounts an automounted
// directory before anything beneath it is looked up.
func (s *discovery) walk(path string, flags int, directory bool) (*os.File, syscall.Stat_t, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, syscall.Stat_t{}, err
	}
	parent := s.root
	owned := false
	defer func() {
		if owned {
			parent.Close()
		}
	}()
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if path == "/" {
		if directory {
			return s.openDirectoryChild(s.root, ".", path)
		}
		return s.openChild(s.root, ".", flags, path)
	}
	current := ""
	for index, name := range parts {
		if err := s.ctx.Err(); err != nil {
			return nil, syscall.Stat_t{}, err
		}
		current += "/" + name
		var file *os.File
		var stat syscall.Stat_t
		var err error
		if index != len(parts)-1 || directory {
			file, stat, err = s.openDirectoryChild(parent, name, current)
		} else {
			file, stat, err = s.openChild(parent, name, flags, current)
		}
		if err != nil {
			return nil, syscall.Stat_t{}, err
		}
		if index == len(parts)-1 {
			if err := s.checkDirectory(current, stat); err != nil {
				file.Close()
				return nil, syscall.Stat_t{}, err
			}
			return file, stat, nil
		}
		if stat.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			file.Close()
			if stat.Mode&syscall.S_IFMT == syscall.S_IFLNK {
				return nil, syscall.Stat_t{}, diagnostics.NewFailureWithRemediation("input.symlink", "input ancestor must be a directory without symbolic links", current, realPathRemedy)
			}
			return nil, syscall.Stat_t{}, diagnostics.NewFailureWithRemediation("input.not-directory", "input ancestor must be a directory without symbolic links", current, "check the path")
		}
		if err := s.rememberIdentity(current, stat); err != nil {
			file.Close()
			return nil, syscall.Stat_t{}, err
		}
		if owned {
			parent.Close()
		}
		parent = file
		owned = true
	}
	return nil, syscall.Stat_t{}, failure("input.read", "input path cannot be opened safely", path)
}

// openChild asks the session for one name; the session never follows a link
// at it, and the reader proves the descriptor it receives.
func (s *discovery) openChild(parent *os.File, name string, flags int, path string) (*os.File, syscall.Stat_t, error) {
	file, err := s.session.OpenAt(parent, name, flags)
	return s.prove(file, err, path)
}

// openDirectoryChild opens a name expected to be a directory as one, and opens
// it again as a path handle only when it is not, so the caller classifies a
// link or a file from the descriptor it receives.
func (s *discovery) openDirectoryChild(parent *os.File, name, path string) (*os.File, syscall.Stat_t, error) {
	file, err := s.session.OpenAt(parent, name, pathHandle|syscall.O_DIRECTORY)
	if errors.Is(err, syscall.ENOTDIR) {
		file, err = s.session.OpenAt(parent, name, pathHandle)
	}
	return s.prove(file, err, path)
}

func (s *discovery) prove(file *os.File, err error, path string) (*os.File, syscall.Stat_t, error) {
	if err != nil {
		if canceled := s.ctx.Err(); canceled != nil {
			return nil, syscall.Stat_t{}, canceled
		}
		return nil, syscall.Stat_t{}, openFailure(err, path)
	}
	stat, err := nativefs.Stat(file)
	if err != nil {
		file.Close()
		return nil, syscall.Stat_t{}, failure("input.read", "input handle cannot be verified", path)
	}
	return file, stat, nil
}

// enumerationFailure names why a directory's entries could not be listed: a
// denial names who was denied, as a read does.
func (s *discovery) enumerationFailure(err error, path string) error {
	if canceled := s.ctx.Err(); canceled != nil {
		return canceled
	}
	if nativefs.Denied(err) {
		return readDenied(s.rootReads, path)
	}
	reason := "read error"
	var errno syscall.Errno
	if errors.As(err, &errno) {
		reason = errno.Error()
	}
	return diagnostics.NewFailureWithRemediation("input.read", "input directory cannot be enumerated ("+reason+")", path,
		"check that the filesystem holding it is mounted and readable, or copy the input to a local directory and name the copy")
}

type directoryEntry struct {
	name string
	kind uint8
}

var errDirectoryRecord = errors.New("malformed directory record")

// readDirectoryEntries lists at most limit entries with the type the
// filesystem reports for each, and never stats one.
func readDirectoryEntries(file *os.File, limit int) ([]directoryEntry, error) {
	entries := []directoryEntry{}
	buffer := make([]byte, 32768)
	for len(entries) < limit {
		n, err := syscall.ReadDirent(int(file.Fd()), buffer)
		runtime.KeepAlive(file)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			break
		}
		entries, err = appendDirectoryEntries(buffer[:n], entries, limit)
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// appendDirectoryEntries parses linux_dirent64 records: d_ino at 0, d_reclen
// at 16, d_type at 18 and a NUL-terminated name from 19.
func appendDirectoryEntries(buf []byte, entries []directoryEntry, limit int) ([]directoryEntry, error) {
	const nameOffset = 19
	for len(buf) != 0 && len(entries) < limit {
		if len(buf) < nameOffset {
			return nil, errDirectoryRecord
		}
		length := int(binary.LittleEndian.Uint16(buf[16:18]))
		if length <= nameOffset || length > len(buf) {
			return nil, errDirectoryRecord
		}
		record := buf[:length]
		buf = buf[length:]
		name := record[nameOffset:]
		if end := bytes.IndexByte(name, 0); end >= 0 {
			name = name[:end]
		}
		if binary.LittleEndian.Uint64(record[0:8]) == 0 || len(name) == 0 || string(name) == "." || string(name) == ".." {
			continue
		}
		entries = append(entries, directoryEntry{name: string(name), kind: record[18]})
	}
	return entries, nil
}

const realPathRemedy = "pass a path with no symbolic link in it, such as the output of realpath"

func openFailure(err error, path string) error {
	switch {
	case errors.Is(err, syscall.ENOENT):
		return diagnostics.NewFailureWithRemediation("input.not-found", "input path does not exist", path, "check the path")
	case errors.Is(err, syscall.ELOOP):
		return diagnostics.NewFailureWithRemediation("input.symlink", "input path is a symbolic link", path, realPathRemedy)
	case errors.Is(err, syscall.ENOTDIR):
		return diagnostics.NewFailureWithRemediation("input.not-directory", "a component of the input path is not a directory", path, "check the path")
	case nativefs.Denied(err):
		return openDenied(err, path)
	}
	return failure("input.read", "input path cannot be opened safely", path)
}

func (s *discovery) rememberIdentity(path string, stat syscall.Stat_t) error {
	if prior, exists := s.identities[path]; exists && !nativefs.SameIdentity(prior, stat) {
		return failure("input.read", "input directory was replaced", path)
	}
	if err := s.checkDirectory(path, stat); err != nil {
		return err
	}
	s.identities[path] = stat
	return nil
}

func (s *discovery) checkDirectory(path string, stat syscall.Stat_t) error {
	if prior, exists := s.directories[path]; exists && !nativefs.SameStable(prior, stat) {
		return failure("input.read", "input directory changed after discovery", path)
	}
	if prior, exists := s.identities[path]; exists && !nativefs.SameIdentity(prior, stat) {
		return failure("input.read", "input directory was replaced", path)
	}
	return nil
}

func (s *discovery) verifyDirectories() error {
	paths := make([]string, 0, len(s.directories))
	for path := range s.directories {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		file, _, err := s.openPath(path, pathHandle|syscall.O_DIRECTORY)
		if err != nil {
			return err
		}
		file.Close()
	}
	return s.ctx.Err()
}

// openDenied names who the session's open was denied to: root only when the
// open ran as root, which a root invoking account alone does.
func openDenied(err error, path string) error {
	return readDenied(nativefs.DeniedToRoot(err), path)
}

func readDenied(root bool, path string) error {
	if root {
		return diagnostics.NewFailureWithRemediation("input.read", "root cannot read this input path (a network home with root squash?)", path,
			"copy it to a local directory and name the copy")
	}
	return diagnostics.NewFailureWithRemediation("input.read", "the invoking account cannot read this input path (permission denied)", path,
		"give the invoking account read access to it, or copy it to a directory that account can read")
}

func yamlPath(path string) bool {
	return strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")
}

func failure(code, message, path string) error {
	return diagnostics.NewFailure(code, message, path)
}

func limit(resource string, ceiling int, path string) error {
	return failure("input.limit", desiredstate.LimitMessage(resource, ceiling), path)
}

// CopyArtifact streams installation media independently of YAML file limits.
func (r Reader) CopyArtifact(ctx context.Context, path string, dst io.Writer) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	session, err := r.begin(ctx, path)
	if err != nil {
		return err
	}
	defer session.Close()
	scan, err := discoverThrough(ctx, session)
	if err != nil {
		return err
	}
	defer scan.root.Close()
	handle, stat, err := scan.openPath(absolute, pathHandle)
	if err != nil {
		return err
	}
	defer handle.Close()
	if stat.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return errors.New("expected regular artifact")
	}
	file, before, err := scan.openPath(absolute, syscall.O_RDONLY|syscall.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer file.Close()
	if !nativefs.SameStable(stat, before) {
		return errors.New("artifact changed before reading")
	}
	for remaining := stat.Size; remaining > 0; {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, err := io.CopyN(dst, file, min(remaining, 4<<20))
		if err != nil {
			return err
		}
		remaining -= n
	}
	after, err := nativefs.Stat(file)
	if err != nil || !nativefs.SameStable(before, after) {
		return errors.New("artifact changed during read")
	}
	return scan.verifyDirectories()
}
