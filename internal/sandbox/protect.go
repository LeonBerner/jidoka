package sandbox

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

const (
	maxLinks   = 255
	dataVolume = "/System/Volumes/Data"
)

// Follow lists and resolves the links in path, as far as it can when a part does not exist or on an error.
func Follow(path string) (resolved string, links []string, err error) {
	if !filepath.IsAbs(path) {
		directory, err := os.Getwd()
		if err != nil {
			return path, nil, err
		}
		path = directory + "/" + path
	}
	resolved = "/"
	rest := strings.Split(path, "/")
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		if name == ".." {
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, name)
		target, readErr := os.Readlink(next)
		if readErr == nil && len(links) == maxLinks {
			readErr = &fs.PathError{Op: "follow", Path: path, Err: syscall.ELOOP}
		}
		if readErr != nil {
			if err == nil && !errors.Is(readErr, syscall.EINVAL) && !errors.Is(readErr, fs.ErrNotExist) {
				err = readErr
			}
			resolved = next
			continue
		}
		links = append(links, next)
		if filepath.IsAbs(target) {
			resolved = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	for index, link := range links {
		links[index] = filepath.Join(usual(filepath.Dir(link)), filepath.Base(link))
	}
	return usual(resolved), links, err
}

// usual shortens a path on the data volume of a Mac, because Seatbelt knows only the short name.
func usual(path string) string {
	if runtime.GOOS != "darwin" || !within(path, dataVolume) {
		return path
	}
	short := path[len(dataVolume):]
	if onDataVolume(short) {
		return short
	}
	return path
}

func onDataVolume(path string) bool {
	for ; path != "" && path != "/"; path = filepath.Dir(path) {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real == path && sameFile(dataVolume+path, path)
		}
	}
	return false
}

func sameFile(a, b string) bool {
	first, firstErr := os.Stat(a)
	second, secondErr := os.Stat(b)
	return firstErr == nil && secondErr == nil && os.SameFile(first, second)
}

// A ClosedRead is a path in Options.Read that stays closed, because it is Protected or in it.
type ClosedRead struct{ Path, Protected string }

func (o Options) ClosedReads() []ClosedRead {
	var closed []ClosedRead
	for _, read := range follow(o.Read) {
		if protected := o.ClosedBy(read); protected != "" {
			closed = append(closed, ClosedRead{Path: read, Protected: protected})
		}
	}
	return closed
}

// ClosedBy gives the protected path that keeps each step from path, or nothing.
func (o Options) ClosedBy(path string) string {
	path, _, _ = Follow(path)
	for _, protected := range follow(append(slices.Clone(o.Protect), o.Agent)) {
		if holds(protected, path) {
			return protected
		}
	}
	return ""
}

func (o Options) checkWrite() error {
	for _, folder := range o.Write {
		if conflict := cmp.Or(o.Conflict(folder), conflict(folder, o.Unwritable, "which controls Tsune")); conflict != "" {
			return fmt.Errorf("sandbox.write: %s. Name another folder", conflict)
		}
	}
	return nil
}

// The sandbox closes a path by its name, so the folders above it and the links to it count too.
func (o Options) Conflict(folder string) string {
	return conflict(folder, o.Protect, "which the runner closes to every step")
}

func conflict(folder string, paths []string, reason string) string {
	folder, _, _ = Follow(folder)
	for _, path := range named(paths) {
		resolved, links, _ := Follow(path)
		closed := resolved + ", " + reason
		if _, err := os.Readlink(path); err == nil {
			closed = fmt.Sprintf("%s, which the link %s leads to and %s", resolved, path, reason)
		}
		if folder == resolved {
			return "it names " + closed
		}
		for _, link := range links {
			if holds(folder, link) {
				return fmt.Sprintf("%s contains %s, %s", folder, link, reason)
			}
		}
		if holds(folder, resolved) {
			return folder + " contains " + closed
		}
		if holds(resolved, folder) {
			return folder + " is in " + closed
		}
	}
	return ""
}

func (s *Sandbox) held() []string {
	if s.agent == "" {
		return nil
	}
	socket, links, _ := Follow(s.agent)
	return s.writable(slices.Concat(links, above(append(links, socket))))
}

func (s *Sandbox) kept(deny []string) []string {
	var links []string
	for _, path := range s.deny {
		_, found, _ := Follow(path)
		links = append(links, found...)
	}
	return s.writable(slices.Concat(links, above(slices.Concat(links, deny))))
}

func (s *Sandbox) writable(paths []string) []string {
	return slices.DeleteFunc(paths, func(path string) bool {
		return !slices.ContainsFunc(s.write, func(folder string) bool { return within(path, folder) })
	})
}

// above lists each folder above the paths once, and an outer folder before the folders in it.
func above(paths []string) []string {
	var found []string
	for _, path := range paths {
		for path != filepath.Dir(path) {
			path = filepath.Dir(path)
			found = append(found, path)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func (s *Sandbox) protected() []string { return follow(append(slices.Clone(s.protect), s.agent)) }

func named(paths []string) []string {
	return slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return path == "" })
}

// A step cannot follow a path that the runner cannot follow, so an error leaves the name itself.
func follow(paths []string) []string {
	followed := named(paths)
	for index, path := range followed {
		followed[index], _, _ = Follow(path)
	}
	return followed
}

// holds also compares files, because one folder can have two names, such as with a mount.
func holds(folder, path string) bool {
	if within(path, folder) || runtime.GOOS == "darwin" && within(dataVolume+path, folder) && onDataVolume(path) {
		return true
	}
	top, err := os.Stat(folder)
	if err != nil {
		return false
	}
	for ; ; path = filepath.Dir(path) {
		if info, err := os.Stat(path); err == nil && os.SameFile(top, info) {
			return true
		}
		if path == filepath.Dir(path) {
			return false
		}
	}
}
