package factory

import (
	"errors"
	"fmt"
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

// CheckOverlays finds the project overlays that ReadLayers can read, but that do
// not load because two paths differ only in case.
func (l Layers) CheckOverlays() error {
	factory := &Factory{Files: map[string]string{}, Overlays: map[string]map[string]string{}}
	for path, body := range l.Sources {
		factory.carry(path, body)
	}
	projects, err := factory.overlaidProjects()
	problems := []error{err}
	for _, project := range projects {
		problems = append(problems, factory.checkOverlayCase(project))
	}
	return errors.Join(problems...)
}

// Eject never replaces a file and never writes through a link in the folder.
func Eject(builtIn fs.FS, folder Folder, name string) (string, error) {
	shipped, err := readShippedFiles(builtIn)
	if err != nil {
		return "", err
	}
	body, found := shipped[name]
	if _, known := kindOf(name); !found || !known {
		return "", fmt.Errorf("there is no built-in file %q. Run tsune setup show to list the files", name)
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
	return filepath.Join(folder.Path, filepath.FromSlash(name)), ejectFile(root, name, body)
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
	case !info.IsDir():
		return fmt.Errorf("%s in the factory folder is not a folder, so nothing was copied", relative)
	}
	return nil
}

func ejectFile(root *os.Root, name string, body []byte) error {
	info, err := lstatExact(root, name)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s in the factory folder is a link, so nothing was copied", name)
	case err == nil:
		return alreadyThere(name)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, shippedMode(name))
	if errors.Is(err, fs.ErrExist) {
		return alreadyThere(name)
	}
	if err != nil {
		return fmt.Errorf("create a file in the factory folder: %w", err)
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Close()); err != nil {
		// A part of a file would replace the whole built-in one.
		return fmt.Errorf("write a file in the factory folder: %w", errors.Join(err, root.Remove(name)))
	}
	return nil
}

func alreadyThere(name string) error {
	return fmt.Errorf("%s already exists in the factory folder, and eject never replaces a file. Run tsune setup diff %s to compare it with the built-in file", name, name)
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
