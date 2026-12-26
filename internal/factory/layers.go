package factory

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type Origin string

const (
	OriginProgram Origin = "program"
	OriginFolder  Origin = "folder"
)

var ErrFolderMissing = errors.New("does not exist")

// Folder is the factory folder. NamedBy is the setting or the flag with which a
// person named it, and is empty for the default folder, which can be missing.
type Folder struct {
	Path    string
	NamedBy string
}

// FolderFiles is what the factory folder changes, with sorted paths.
type FolderFiles struct {
	Path     string
	Exists   bool
	Replaces []string
	Adds     []string
}

// Layers are the files in effect, also when they do not parse.
type Layers struct {
	Sources map[string]string
	Origins map[string]Origin
	Folder  FolderFiles
	builtIn map[string]string
	unread  []string
}

// ReadLayers returns the files that it could read together with an error. It
// leaves out a built-in file whose path in the folder is unreadable or in another
// case. Beside another wrong name, such as default.yml, the built-in file stays.
func ReadLayers(builtIn fs.FS, folder Folder) (Layers, error) {
	shipped, err := readShippedFiles(builtIn)
	if err != nil {
		return Layers{}, err
	}
	read, err := readFolder(folder)
	if err != nil {
		return Layers{}, err
	}
	layers := Layers{Sources: map[string]string{}, Origins: map[string]Origin{}, Folder: FolderFiles{Path: folder.Path, Exists: read.exists}, builtIn: map[string]string{}, unread: read.unread}
	all := maps.Clone(read.files)
	inFolder := map[string]bool{}
	for path := range read.files {
		inFolder[strings.ToLower(path)] = true
	}
	for path, body := range shipped {
		if _, found := kindOf(path); !found {
			continue
		}
		layers.builtIn[path] = string(body)
		if hides(read.unread, path) {
			continue
		}
		all[path] = string(body)
		if _, same := read.files[path]; same || !inFolder[strings.ToLower(path)] {
			layers.Sources[path] = string(body)
			layers.Origins[path] = OriginProgram
		}
	}
	for _, path := range slices.Sorted(maps.Keys(read.files)) {
		if layers.Origins[path] == OriginProgram {
			layers.Folder.Replaces = append(layers.Folder.Replaces, path)
		} else {
			layers.Folder.Adds = append(layers.Folder.Adds, path)
		}
		layers.Sources[path] = read.files[path]
		layers.Origins[path] = OriginFolder
	}
	return layers, errors.Join(append(read.problems, checkSharedCase(all))...)
}

const maxNamedFiles = 5

func (f FolderFiles) Summary() string {
	count := len(f.Replaces) + len(f.Adds)
	switch {
	case !f.Exists:
		return fmt.Sprintf("only the built-in files are in effect: %s does not exist", f.Path)
	case count == 0:
		return fmt.Sprintf("only the built-in files are in effect: %s has no factory files", f.Path)
	}
	noun := "files"
	if count == 1 {
		noun = "file"
	}
	var parts []string
	for _, part := range []struct {
		verb  string
		paths []string
	}{{"replaces", f.Replaces}, {"adds", f.Adds}} {
		if len(part.paths) == 0 {
			continue
		}
		names := strings.Join(part.paths, ", ")
		if count > maxNamedFiles {
			names = strconv.Itoa(len(part.paths))
		}
		parts = append(parts, part.verb+" "+names)
	}
	separator := "; "
	if count > maxNamedFiles {
		separator = ", "
	}
	return fmt.Sprintf("%d %s from %s: %s", count, noun, f.Path, strings.Join(parts, separator))
}

type folderRead struct {
	directory string
	exists    bool
	files     map[string]string
	size      int
	// unread are the paths of files and folders that have a problem.
	unread   []string
	problems []error
}

func readFolder(folder Folder) (*folderRead, error) {
	read := &folderRead{directory: folder.Path, files: map[string]string{}}
	if _, err := os.Lstat(folder.Path); errors.Is(err, fs.ErrNotExist) {
		return read, folder.missing()
	}
	entries, err := os.ReadDir(folder.Path)
	if err != nil {
		return nil, fmt.Errorf("read the factory folder: %w", err)
	}
	read.exists = true
	for _, entry := range entries {
		name := entry.Name()
		if leftOut(name) || leftOutAtTop(name) || name == ManifestName {
			continue
		}
		index := slices.IndexFunc(sourceKinds, func(kind sourceKind) bool { return name == cmp.Or(kind.file, kind.directory) })
		if index < 0 {
			read.problem(name, fmt.Errorf("%s: nothing reads this name: the factory folder holds only %s", name, topLevel()))
			continue
		}
		switch kind := sourceKinds[index]; {
		case kind.file != "":
			err = read.file(kind, name)
		case kind.nested:
			err = read.tree(kind)
		default:
			err = read.flat(kind)
		}
		if err != nil {
			return nil, err
		}
	}
	return read, nil
}

func (f Folder) missing() error {
	switch {
	case f.NamedBy == "":
		return nil
	case strings.HasPrefix(f.NamedBy, "--"):
		return fmt.Errorf("%s: the factory folder %s %w", f.NamedBy, f.Path, ErrFolderMissing)
	}
	return fmt.Errorf("%s: the factory folder %s %w: correct the path or create the folder, or remove %s from the configuration to use the default folder", f.NamedBy, f.Path, ErrFolderMissing, f.NamedBy)
}

// leftOut are the names that people and their tools keep beside factory files.
func leftOut(relative string) bool {
	base := path.Base(relative)
	if strings.HasPrefix(base, ".") {
		return true
	}
	if base != "README.md" {
		return false
	}
	shared := relative
	if strings.HasPrefix(relative, projectsKind.directory+"/") {
		_, shared, _ = overlayPath(relative)
	}
	kind, _ := kindOf(shared)
	return kind != skillsKind
}

// leftOutAtTop are the names of a repository that nobody writes by mistake for
// a name that Tsune reads.
func leftOutAtTop(name string) bool {
	name = strings.ToLower(name)
	if slices.Contains([]string{"codeowners", "agents.md", "claude.md"}, name) {
		return true
	}
	stem, _, _ := strings.Cut(name, ".")
	return stem == "license" || stem == "readme"
}

func topLevel() string {
	var names []string
	for _, kind := range sourceKinds {
		if kind.file != "" {
			names = append(names, kind.file)
		} else {
			names = append(names, kind.directory+"/")
		}
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// hides ignores case, because a disk can take the two names for one file.
func hides(unread []string, relative string) bool {
	relative = strings.ToLower(relative)
	return slices.ContainsFunc(unread, func(unread string) bool {
		unread = strings.ToLower(unread)
		return relative == unread || strings.HasPrefix(relative, unread+"/")
	})
}

func (r *folderRead) problem(relative string, err error) {
	r.unread = append(r.unread, relative)
	if text := err.Error(); strings.Contains(text, "\n") {
		// A newline in a file name could forge a line of a log or of a check.
		err = errors.New(strings.ReplaceAll(text, "\n", `\n`))
	}
	r.problems = append(r.problems, err)
}

func (r *folderRead) flat(kind sourceKind) error {
	entries, err := os.ReadDir(filepath.Join(r.directory, kind.directory))
	if err != nil {
		r.problem(kind.directory, kind.problem(kind.directory, err))
		return nil
	}
	for _, entry := range entries {
		relative := kind.directory + "/" + entry.Name()
		switch {
		case leftOut(relative):
		case entry.IsDir() || !kind.holds(entry.Name()):
			r.problem(relative, kind.unknown(relative))
		default:
			if err := r.file(kind, relative); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *folderRead) tree(kind sourceKind) error {
	return filepath.WalkDir(filepath.Join(r.directory, kind.directory), func(target string, entry fs.DirEntry, err error) error {
		// The walk only visits paths under the directory, so Rel cannot fail.
		relative, _ := filepath.Rel(r.directory, target)
		relative = filepath.ToSlash(relative)
		switch {
		case leftOut(relative):
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		case err != nil:
			r.problem(relative, kind.problem(relative, err))
			return nil
		case entry.IsDir():
			return nil
		case entry.Type()&fs.ModeSymlink != 0 || relative == kind.directory:
			r.problem(relative, fmt.Errorf("%s: must be a folder or a regular file, and not a link", relative))
			return nil
		case !kind.holds(strings.TrimPrefix(relative, kind.directory+"/")):
			r.problem(relative, kind.unknown(relative))
			return nil
		}
		return r.file(kind, relative)
	})
}

// file returns an error only when the folder has too much to read on.
func (r *folderRead) file(kind sourceKind, relative string) error {
	if err := checkName(kind, relative); err != nil {
		r.problem(relative, err)
		return nil
	}
	body, err := readFile(filepath.Join(r.directory, filepath.FromSlash(relative)))
	if err != nil {
		r.problem(relative, kind.problem(relative, err))
		return nil
	}
	if kind.carried {
		if r.size += len(body); r.size > maxFactoryFiles {
			return errFilesTooBig
		}
	}
	r.files[relative] = body
	return nil
}

func (k sourceKind) unknown(relative string) error {
	form := strings.Replace(k.pattern, "*", "<name>", 1)
	switch k {
	case skillsKind:
		form = "<skill>/<file>"
	case projectsKind:
		form = "<repo>/<file>"
	}
	return fmt.Errorf("%s: nothing reads this name: a file in %s/ is %s/%s", relative, k.directory, k.directory, form)
}
