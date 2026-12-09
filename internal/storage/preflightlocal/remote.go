package preflightlocal

import (
	"bytes"
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/storage/preflight"
)

const MaxOutput = 64 << 10

type RemoteCommands interface {
	Run(ctx context.Context, contextName, machine string, argv []string, bound int) ([]byte, int, error)
}

const (
	remoteDomainDirectories = 2
	remoteEntryBound        = 1024
	remotePathDepthBound    = 32
	remotePathBound         = 4096
	remoteNameBound         = 255
	remoteFactBound         = 64 << 10
	remoteListingBound      = remoteDomainDirectories * remoteEntryBound * (remotePathBound + 1)
	remoteDomainReadBound   = 16 << 20
	remoteMissing           = 1
	remoteReuseUnproved     = "remote reuse credit is not observed"
	remoteInventoryFailure  = "the libvirt domain inventory of the remote host could not be read"
	remoteFactsFailure      = "one or more bounded remote capacity facts could not be read"
)

var remoteDomainRoots = [remoteDomainDirectories]string{"/etc/libvirt/qemu", "/run/libvirt/qemu"}

func observeRemote(ctx context.Context, remote RemoteCommands, target preflight.Target) (preflight.Facts, error) {
	facts := preflight.Facts{Reusable: map[string]preflight.Quantities{}, Unproved: map[string]string{}}
	if target.Context == "" || target.Host == "" {
		facts.Reason = remoteUnobservable(target.Host)
		return facts, ctx.Err()
	}
	run := func(bound int, argv ...string) ([]byte, int, error) {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		return remote.Run(ctx, target.Context, target.Host, argv, bound)
	}
	if target.DiskOnly {
		if disk, identity, ok := remoteWriteFilesystem(run, target.Pool); ok {
			facts.Available.Disk, facts.DiskIdentity, facts.DiskKnown = disk, "ssh/"+target.Host+"/"+identity, true
		} else {
			facts.Reason = remoteFactsFailure
		}
		return facts, ctx.Err()
	}
	inventoryFailed := false
	if out, status, err := run(remoteFactBound, "/usr/bin/nproc"); err == nil && status == 0 {
		if cpus, ok := parseCPUCount(out); ok {
			facts.Available.CPU, facts.CPUKnown = cpus, true
		}
	}
	meminfo, status, err := run(remoteFactBound, "/usr/bin/cat", "/proc/meminfo")
	if err == nil && status == 0 {
		facts.Available.Memory, facts.MemoryKnown = parseMemory(meminfo)
	}
	if disk, identity, ok := remoteDisk(ctx, run, target); ok {
		facts.Available.Disk, facts.DiskIdentity, facts.DiskKnown = disk, "ssh/"+target.Host+"/"+identity, true
	}
	if facts.CPUKnown || facts.MemoryKnown {
		foreign, err := remoteForeignDomains(ctx, run, target.Allocations)
		if err != nil {
			facts.CPUKnown, facts.MemoryKnown, inventoryFailed = false, false, true
		} else {
			observeDomainBudget(&facts, meminfo, foreign)
		}
	}
	for _, allocation := range target.Allocations {
		if allocation.Allocated {
			facts.Unproved[allocation.Machine] = remoteReuseUnproved
		}
	}
	switch {
	case facts.CPUKnown && facts.MemoryKnown && facts.DiskKnown:
	case !facts.CPUKnown && !facts.MemoryKnown && !facts.DiskKnown && !inventoryFailed:
		facts.Reason = remoteUnobservable(target.Host)
	case inventoryFailed && facts.DiskKnown:
		facts.Reason = remoteInventoryFailure
	default:
		facts.Reason = remoteFactsFailure
	}
	return facts, ctx.Err()
}

func remoteUnobservable(host string) string {
	return "verified remote capacity observation of " + host + " is unavailable"
}

func parseCPUCount(out []byte) (int64, bool) {
	text, found := strings.CutSuffix(string(out), "\n")
	if !found || text == "" || strings.TrimLeft(text, "0123456789") != "" {
		return 0, false
	}
	count, err := strconv.ParseInt(text, 10, 64)
	return count, err == nil && count > 0
}

type remoteRun func(bound int, argv ...string) ([]byte, int, error)

// Walk through directory descriptors, then give stat the retained descriptor.
// Only FileNotFoundError permits using the nearest existing ancestor.
const remoteWriteProbe = `import os
import stat
import subprocess
import sys

flags = os.O_PATH | os.O_NOFOLLOW
descriptor = os.open("/", flags | os.O_DIRECTORY)
parts = sys.argv[1].split("/")[1:] if sys.argv[1] != "/" else []
try:
    for index, part in enumerate(parts):
        try:
            child = os.open(part, flags, dir_fd=descriptor)
        except FileNotFoundError:
            break
        os.close(descriptor)
        descriptor = child
        mode = os.fstat(descriptor).st_mode
        if not stat.S_ISDIR(mode) and not (index == len(parts) - 1 and stat.S_ISREG(mode)):
            sys.exit(1)
    result = subprocess.run(
        ["/usr/bin/stat", "--file-system", "--format=%a %S %i", "--", f"/proc/self/fd/{descriptor}"],
        pass_fds=(descriptor,),
    )
    sys.exit(result.returncode)
except OSError:
    sys.exit(1)
finally:
    os.close(descriptor)
`

func remoteWriteFilesystem(run remoteRun, path string) (int64, string, bool) {
	if !remotePathUsable(path) || strings.Count(path, "/") > remotePathDepthBound {
		return 0, "", false
	}
	program := "exec(" + strconv.Quote(remoteWriteProbe) + ")"
	out, status, err := run(remoteFactBound, "/usr/bin/python3", "-I", "-B", "-S", "-c", program, path)
	if err != nil || status != 0 {
		return 0, "", false
	}
	return parseFilesystem(out)
}

func remoteDisk(ctx context.Context, run remoteRun, target preflight.Target) (int64, string, bool) {
	path := target.Pool
	if !remotePathUsable(path) || strings.Count(path, "/") > remotePathDepthBound {
		return 0, "", false
	}
	for {
		out, status, err := run(remoteFactBound, "/usr/bin/stat", "--file-system", "--format=%a %S %i", "--", path)
		if err == nil && status == 0 {
			return parseFilesystem(out)
		}
		if err != nil || status != remoteMissing || path == "/" || ctx.Err() != nil {
			return 0, "", false
		}
		path = filepath.Dir(path)
	}
}

func remotePathUsable(path string) bool {
	return len(path) <= remotePathBound && utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		!strings.ContainsFunc(path, unicode.IsControl)
}

func parseFilesystem(out []byte) (int64, string, bool) {
	text, found := strings.CutSuffix(string(out), "\n")
	fields := strings.Split(text, " ")
	if !found || len(fields) != 3 {
		return 0, "", false
	}
	blocks, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil || strings.TrimLeft(fields[0], "0123456789") != "" {
		return 0, "", false
	}
	size, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || size <= 0 || strings.TrimLeft(fields[1], "0123456789") != "" || blocks > uint64(math.MaxInt64)/uint64(size) {
		return 0, "", false
	}
	if id := fields[2]; id == "" || len(id) > 32 || strings.TrimLeft(id, "0123456789abcdef") != "" {
		return 0, "", false
	}
	return int64(blocks) * size, fields[2], true
}

func remoteForeignDomains(ctx context.Context, run remoteRun, allocations []preflight.Allocation) (preflight.Quantities, error) {
	listing, err := remoteDomainListing(ctx, run)
	if err != nil {
		return preflight.Quantities{}, err
	}
	paths, err := parseDomainListing(listing)
	if err != nil {
		return preflight.Quantities{}, err
	}
	domains := map[string]domainXML{}
	if len(paths) > 0 {
		read, status, err := run(remoteDomainReadBound, append([]string{"/usr/bin/tail", "-v", "-n", "+1", "--"}, paths...)...)
		if err != nil || status != 0 {
			return preflight.Quantities{}, errors.New("the domain files did not read")
		}
		files, err := splitTail(read, paths)
		if err != nil {
			return preflight.Quantities{}, err
		}
		for _, data := range files {
			if err := ctx.Err(); err != nil {
				return preflight.Quantities{}, err
			}
			if mergeDomain(domains, data) != nil {
				return preflight.Quantities{}, errors.New("a domain file is not a proved domain")
			}
		}
	}
	return foreignBudget(domains, allocations)
}

func remoteDomainListing(ctx context.Context, run remoteRun) ([]byte, error) {
	listing, status, err := run(remoteListingBound, "/usr/bin/find", remoteDomainRoots[0], remoteDomainRoots[1], "-maxdepth", "1", "-type", "f", "-name", "*.xml", "-print")
	if err != nil {
		return nil, errors.New("the domain listing did not complete")
	}
	if status == 0 {
		if !remoteDirectories(run, remoteDomainRoots[:]...) {
			return nil, errors.New("the libvirt inventory roots are not proved directories")
		}
		return listing, nil
	}
	var combined []byte
	for _, root := range remoteDomainRoots {
		listing, status, err := run(remoteListingBound/remoteDomainDirectories, "/usr/bin/find", root, "-maxdepth", "1", "-type", "f", "-name", "*.xml", "-print")
		if err != nil {
			return nil, errors.New("the domain listing of " + root + " did not complete")
		}
		if status == 0 {
			if !remoteDirectories(run, root) {
				return nil, errors.New("the domain inventory root " + root + " is not a proved directory")
			}
			combined = append(combined, listing...)
			continue
		}
		if !remoteAbsent(ctx, run, root) {
			return nil, errors.New("the domain listing of " + root + " did not complete and its absence is not proved")
		}
	}
	return combined, nil
}

func remoteDirectories(run remoteRun, roots ...string) bool {
	out, status, err := run(remoteFactBound, append([]string{"/usr/bin/stat", "--format=%f", "--"}, roots...)...)
	text, terminated := strings.CutSuffix(string(out), "\n")
	lines := strings.Split(text, "\n")
	if err != nil || status != 0 || !terminated || len(lines) != len(roots) {
		return false
	}
	const directoryType, typeMask = 0x4000, 0xf000
	for _, line := range lines {
		mode, err := strconv.ParseUint(line, 16, 16)
		if err != nil || mode&typeMask != directoryType {
			return false
		}
	}
	return true
}

func remoteAbsent(ctx context.Context, run remoteRun, path string) bool {
	for child := path; child != "/" && ctx.Err() == nil; child = filepath.Dir(child) {
		parent := filepath.Dir(child)
		out, status, err := run(remoteFactBound, "/usr/bin/find", "-H", parent, "-mindepth", "1", "-maxdepth", "1", "-name", filepath.Base(child), "-print")
		if err != nil {
			return false
		}
		if status == 0 {
			return len(out) == 0
		}
	}
	return false
}

func parseDomainListing(out []byte) ([]string, error) {
	if len(out) == 0 {
		return nil, nil
	}
	text, found := strings.CutSuffix(string(out), "\n")
	if !found {
		return nil, errors.New("the domain listing is not line terminated")
	}
	var paths []string
	perDirectory := map[string]int{}
	for line := range strings.SplitSeq(text, "\n") {
		base, name := filepath.Split(line)
		base = strings.TrimSuffix(base, "/")
		if !slices.Contains(remoteDomainRoots[:], base) || !remoteDomainName(name) || line != base+"/"+name {
			return nil, errors.New("the domain listing names an unexpected path")
		}
		if perDirectory[base]++; perDirectory[base] > remoteEntryBound {
			return nil, errors.New("libvirt inventory exceeds its domain bound")
		}
		paths = append(paths, line)
	}
	slices.Sort(paths)
	if len(slices.Compact(slices.Clone(paths))) != len(paths) {
		return nil, errors.New("the domain listing repeats a path")
	}
	return paths, nil
}

func remoteDomainName(name string) bool {
	return len(name) > len(".xml") && len(name) <= remoteNameBound && strings.HasSuffix(name, ".xml") && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || unicode.IsControl(r) })
}

func splitTail(out []byte, paths []string) ([][]byte, error) {
	files := make([][]byte, 0, len(paths))
	rest := out
	for index, path := range paths {
		header := []byte("==> " + path + " <==\n")
		if index > 0 {
			header = append([]byte("\n"), header...)
		}
		if !bytes.HasPrefix(rest, header) {
			return nil, errors.New("the domain file output does not match its request")
		}
		rest = rest[len(header):]
		content := rest
		if index+1 < len(paths) {
			next := []byte("\n==> " + paths[index+1] + " <==\n")
			end := bytes.Index(rest, next)
			if end < 0 {
				return nil, errors.New("the domain file output does not match its request")
			}
			content, rest = rest[:end], rest[end:]
		}
		if len(content) > domainProofBound || bytes.Contains(content, []byte("\n==> ")) || bytes.HasPrefix(content, []byte("==> ")) {
			return nil, errors.New("the domain file output does not match its request")
		}
		files = append(files, content)
	}
	return files, nil
}
