package nativefs

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const maxLinkHops = 40

type resolution struct {
	rule     Ownership
	lstat    func(string) (fs.FileInfo, error)
	readlink func(string) (string, error)
	top      string
	resolved string
	rest     string
	hops     int
}

func (o Ownership) ResolveOwned(path string) (string, fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return "", nil, &OwnershipFault{Path: path, Verdict: Unavailable}
	}
	r := resolution{rule: o, lstat: o.Lstat, readlink: o.Readlink, resolved: "/", rest: path}
	if r.lstat == nil {
		r.lstat = os.Lstat
	}
	if r.readlink == nil {
		r.readlink = os.Readlink
	}
	if o.Top != "" {
		r.top = filepath.Clean(o.Top)
	}
	for {
		name, more := r.next()
		if name == "" {
			break
		}
		if err := r.step(name, more); err != nil {
			return "", nil, err
		}
	}
	leaf, err := Ownership{Owners: o.Owners, Sticky: o.Sticky, Top: o.Top, Lstat: r.lstat}.Walk(r.resolved)
	if err != nil {
		return "", nil, err
	}
	return r.resolved, leaf, nil
}

func (r *resolution) next() (string, bool) {
	for {
		r.rest = strings.TrimLeft(r.rest, "/")
		if r.rest == "" {
			return "", false
		}
		name, rest, _ := strings.Cut(r.rest, "/")
		r.rest = rest
		if name != "." {
			return name, strings.Trim(rest, "/") != ""
		}
	}
}

func (r *resolution) step(name string, more bool) error {
	if err := r.descend(r.resolved); err != nil {
		return err
	}
	if name == ".." {
		r.resolved = filepath.Dir(r.resolved)
		return nil
	}
	candidate := filepath.Join(r.resolved, name)
	info, err := r.lstat(candidate)
	if err != nil {
		return &OwnershipFault{Path: candidate, Verdict: Unavailable}
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return r.follow(candidate, info)
	}
	if more && !info.IsDir() {
		return &OwnershipFault{Path: candidate, Verdict: NotDirectory}
	}
	r.resolved = candidate
	return nil
}

func (r *resolution) descend(directory string) error {
	info, err := r.lstat(directory)
	if err != nil {
		return &OwnershipFault{Path: directory, Verdict: Unavailable}
	}
	if !info.IsDir() {
		return &OwnershipFault{Path: directory, Verdict: NotDirectory}
	}
	if r.top != "" && directory != r.top && (directory == "/" || strings.HasPrefix(r.top, directory+"/")) {
		return nil
	}
	return refusal(directory, info, r.rule.AdmitsInfo(info))
}

func (r *resolution) follow(link string, info fs.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return &OwnershipFault{Path: link, Verdict: Unavailable}
	}
	if r.rule.Owners == nil || !r.rule.Owners(stat.Uid) {
		return &OwnershipFault{Path: link, UID: stat.Uid, Verdict: ForeignOwner}
	}
	r.hops++
	if r.hops > maxLinkHops {
		return &OwnershipFault{Path: link, Verdict: LinkLoop}
	}
	target, err := r.readlink(link)
	if err != nil || target == "" {
		return &OwnershipFault{Path: link, Verdict: Unavailable}
	}
	if filepath.IsAbs(target) {
		r.resolved = "/"
	}
	r.rest = target + "/" + r.rest
	return nil
}

func refusal(path string, info fs.FileInfo, verdict Verdict) error {
	if verdict == Admitted {
		return nil
	}
	fault := &OwnershipFault{Path: path, Verdict: verdict}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		fault.UID = stat.Uid
	}
	return fault
}
