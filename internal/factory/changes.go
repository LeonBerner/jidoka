package factory

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Change string

const (
	ChangeChanged Change = "changed"
	ChangeNew     Change = "new"
	ChangeEqual   Change = "equal"
)

// Change is empty for a file that comes from the program.
func (l Layers) Change(path string) Change {
	if l.Origins[path] != OriginFolder {
		return ""
	}
	switch builtIn, found := l.builtIn[path]; {
	case !found:
		return ChangeNew
	case builtIn == l.Sources[path]:
		return ChangeEqual
	}
	return ChangeChanged
}

// IsOverlay says that a file changes the shared files for one project only.
func IsOverlay(path string) bool {
	kind, _ := kindOf(path)
	return kind == projectsKind
}

func (l Layers) Diff(path string) string {
	if l.Change(path) != ChangeChanged {
		return ""
	}
	return UnifiedDiff("program/"+path, "folder/"+path, l.builtIn[path], l.Sources[path])
}

// CouldNotRead says that the folder has a problem at the path, so that nobody
// can tell what is in effect there.
func (l Layers) CouldNotRead(path string) bool {
	_, inEffect := l.Sources[path]
	_, builtIn := l.builtIn[path]
	return !inEffect && (builtIn || hides(l.unread, path))
}

var (
	ErrNotBuiltIn   = errors.New("there is no built-in file")
	ErrAlreadyThere = errors.New("already exists in the factory folder, and eject never replaces a file")
)

// Eject never replaces a file and never writes through a link in the folder.
func Eject(builtIn fs.FS, folder Folder, name string) (string, error) {
	shipped, err := readShippedFiles(builtIn)
	if err != nil {
		return "", err
	}
	body, found := shipped[name]
	if _, known := kindOf(name); !found || !known {
		return "", fmt.Errorf("%w %q", ErrNotBuiltIn, name)
	}
	if _, err := os.Lstat(folder.Path); errors.Is(err, fs.ErrNotExist) {
		if err := folder.missing(); err != nil {
			return "", err
		}
		if err := os.Mkdir(folder.Path, 0o700); err != nil {
			return "", fmt.Errorf("make the factory folder: %w", err)
		}
	}
	root, err := os.OpenRoot(folder.Path)
	if err != nil {
		return "", fmt.Errorf("open the factory folder: %w", err)
	}
	defer root.Close()
	parts := strings.Split(name, "/")
	for index := range parts[:len(parts)-1] {
		if err := ejectFolder(root, strings.Join(parts[:index+1], "/")); err != nil {
			return "", err
		}
	}
	return filepath.Join(folder.Path, filepath.FromSlash(name)), ejectFile(root, name, body, root.Link)
}

func ejectFolder(root *os.Root, relative string) error {
	info, err := lstatExact(root, relative)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := root.Mkdir(relative, 0o700); err != nil {
			return fmt.Errorf("make a folder in the factory folder: %w", err)
		}
		return nil
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		return isLink(relative)
	case !info.IsDir():
		return fmt.Errorf("%s in the factory folder is not a folder, so nothing was copied", relative)
	}
	return nil
}

// ejectPrefix starts with a dot, so the loader leaves out a file that a killed
// eject did not finish.
const ejectPrefix = ".tsune-eject-"

func ejectFile(root *os.Root, name string, body []byte, link func(from, to string) error) error {
	info, err := lstatExact(root, name)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return isLink(name)
	case err == nil:
		return alreadyThere(name)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := removeUnfinished(root, path.Dir(name)); err != nil {
		return err
	}
	unfinished := path.Join(path.Dir(name), ejectPrefix+rand.Text())
	if err := writeNew(root, unfinished, shippedMode(name), bytes.NewReader(body)); err != nil {
		return err
	}
	err = link(unfinished, name)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		// Some disks have no hard links.
		err = writeNew(root, name, shippedMode(name), bytes.NewReader(body))
	}
	if errors.Is(err, fs.ErrExist) {
		err = alreadyThere(name)
	}
	// The next eject removes the unfinished file if this fails.
	_ = root.Remove(unfinished)
	return err
}

func removeUnfinished(root *os.Root, directory string) error {
	entries, err := fs.ReadDir(root.FS(), directory)
	if err != nil {
		return fmt.Errorf("read the factory folder: %w", err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ejectPrefix) || entry.IsDir() {
			continue
		}
		if err := root.Remove(path.Join(directory, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove an unfinished copy from the factory folder: %w", err)
		}
	}
	return nil
}

func writeNew(root *os.Root, name string, mode fs.FileMode, body io.Reader) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create a file in the factory folder: %w", err)
	}
	_, err = io.Copy(file, body)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		// A part of a file would replace the whole built-in one.
		return fmt.Errorf("write a file in the factory folder: %w", errors.Join(err, root.Remove(name)))
	}
	return nil
}

func isLink(relative string) error {
	return fmt.Errorf("%s in the factory folder is a link, so nothing was copied", relative)
}

func alreadyThere(name string) error {
	return fmt.Errorf("%s %w", name, ErrAlreadyThere)
}

// lstatExact refuses a name in another case, which some disks take for the same
// file and which does not load beside the built-in one.
func lstatExact(root *os.Root, relative string) (fs.FileInfo, error) {
	entries, err := fs.ReadDir(root.FS(), path.Dir(relative))
	if err != nil {
		return nil, fmt.Errorf("read the factory folder: %w", err)
	}
	base := path.Base(relative)
	for _, entry := range entries {
		if entry.Name() != base && strings.EqualFold(entry.Name(), base) {
			return nil, fmt.Errorf("the factory folder has %s, which differs from %s only in case: rename or remove it first", path.Join(path.Dir(relative), entry.Name()), relative)
		}
	}
	return root.Lstat(relative)
}
